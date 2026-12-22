// Package bootstrap is Cargo's composition root. It owns the connection pool and gives every bounded
// context, and the Outbox relay, an IDP-Bento-Go transaction owner of its own (rule T1). A call from
// one context into another inside a transaction then fails with application.ErrTransactionConflict
// instead of silently joining that transaction.
package bootstrap

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.idp.xyz/idp-bento-go/eventing"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	bentooutbox "go.idp.xyz/idp-bento-go/postgres/outbox"
	"go.idp.xyz/idp-cargo/internal/contexts/air"
	airapi "go.idp.xyz/idp-cargo/internal/contexts/air/api"
	"go.idp.xyz/idp-cargo/internal/contexts/book"
	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
	"go.idp.xyz/idp-cargo/internal/contexts/com"
	comapi "go.idp.xyz/idp-cargo/internal/contexts/com/api"
	"go.idp.xyz/idp-cargo/internal/contexts/cus"
	cusapi "go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	"go.idp.xyz/idp-cargo/internal/contexts/doc"
	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	"go.idp.xyz/idp-cargo/internal/contexts/evt"
	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	"go.idp.xyz/idp-cargo/internal/contexts/fin"
	finapi "go.idp.xyz/idp-cargo/internal/contexts/fin/api"
	"go.idp.xyz/idp-cargo/internal/contexts/ful"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	"go.idp.xyz/idp-cargo/internal/contexts/org"
	orgapi "go.idp.xyz/idp-cargo/internal/contexts/org/api"
	"go.idp.xyz/idp-cargo/internal/contexts/phy"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	"go.idp.xyz/idp-cargo/internal/contexts/rate"
	rateapi "go.idp.xyz/idp-cargo/internal/contexts/rate/api"
	"go.idp.xyz/idp-cargo/internal/contexts/sea"
	seaapi "go.idp.xyz/idp-cargo/internal/contexts/sea/api"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
	"go.idp.xyz/idp-cargo/internal/foundation/messaging"
	"go.idp.xyz/idp-cargo/internal/reference/equipment"
	"go.idp.xyz/idp-cargo/internal/reference/locations"
	"go.idp.xyz/idp-cargo/internal/reference/measures"
)

// Config is what every Cargo process needs to reach PostgreSQL.
type Config struct {
	PostgresDSN string
	BentoSchema string // empty means bentopg.DefaultSchema
}

// Platform holds the connection pool that all transaction owners share.
type Platform struct {
	pool     *pgxpool.Pool
	locks    *pgxpool.Pool // the run locks of one-step operations (V2.114): a small pool of their own, never the modules
	schema   string
	bookings bookQueries                // the BOOK module assembled last on this platform, for FUL (V2.110)
	orgs     atomic.Pointer[org.Module] // the ORG module assembled last on this platform, for a ULD's airline data (V2.121)
}

// Open connects to PostgreSQL and checks the Bento schema.
func Open(ctx context.Context, cfg Config) (*Platform, error) {
	if cfg.PostgresDSN == "" {
		return nil, errors.New("bootstrap: PostgreSQL DSN is required")
	}
	schema := cfg.BentoSchema
	if schema == "" {
		schema = bentopg.DefaultSchema
	}
	pool, err := pgxpool.New(ctx, cfg.PostgresDSN)
	if err != nil {
		return nil, err
	}
	// one-step operations hold their run locks on connections of their own, at most runLockConns at once, so that they
	// never take the modules' connections (V2.114)
	lockCfg := pool.Config().Copy()
	lockCfg.MaxConns, lockCfg.MinConns = runLockConns, 0
	locks, err := pgxpool.NewWithConfig(ctx, lockCfg)
	if err != nil {
		pool.Close()
		return nil, err
	}
	p := &Platform{pool: pool, locks: locks, schema: schema}
	db, err := p.newDB()
	if err == nil {
		err = db.CheckSchema(ctx)
	}
	if err != nil {
		pool.Close()
		locks.Close()
		return nil, err
	}
	return p, nil
}

// Close releases the connection pools.
func (p *Platform) Close() {
	p.pool.Close()
	p.locks.Close()
}

// ORG assembles the ORG bounded context.
func (p *Platform) ORG(auth orgapi.Authorizer, opts ...org.Option) (*org.Module, error) {
	db, err := p.newDB()
	if err != nil {
		return nil, err
	}
	m, err := org.New(db, auth, opts...)
	if err == nil {
		p.orgs.Store(m)
	}
	return m, err
}

// RATE assembles the RATE bounded context. org is used only through its query side.
func (p *Platform) RATE(org orgapi.Queries, auth rateapi.Authorizer, margins rateapi.MarginPolicy) (*rate.Module, error) {
	db, err := p.newDB()
	if err != nil {
		return nil, err
	}
	locations, err := p.Locations()
	if err != nil {
		return nil, err
	}
	return rate.New(db, org, auth, margins, rate.WithLocations(locations))
}

// ORGForCOM is what COM asks ORG: role confirmations, party identity and address books (C9).
type ORGForCOM interface {
	orgapi.Queries
	orgapi.PartyIdentityQueries
	orgapi.AddressBookQueries
}

// COM assembles the COM bounded context. org and rate are used only through their query sides; opts configure
// COM, such as its clock or how long it retains the contacts of closed and cancelled orders.
func (p *Platform) COM(org ORGForCOM, rate rateapi.Queries, auth comapi.Authorizer, opts ...com.Option) (*com.Module, error) {
	db, err := p.newDB()
	if err != nil {
		return nil, err
	}
	return com.New(db, org, rate, auth, append([]com.Option{com.WithPartyDirectory(org, org)}, opts...)...)
}

// FUL assembles the FUL bounded context. com is used only through its query side; routes are resolved
// against the location reference data (F2), read on a transaction owner of its own. opts configure FUL; use
// FULAndPHY for a FUL that records consol attachments.
func (p *Platform) FUL(com comapi.Queries, auth fulapi.Authorizer, opts ...ful.Option) (*ful.Module, error) {
	db, err := p.newDB()
	if err != nil {
		return nil, err
	}
	locations, err := p.Locations()
	if err != nil {
		return nil, err
	}
	return ful.New(db, com, auth, append([]ful.Option{ful.WithLocations(locations)}, opts...)...)
}

// PHY assembles the PHY bounded context for consolidations. ful is used only through LoadIntent v1
// (relationship 7); routes are resolved against the location reference data (F2), load units against the
// equipment reference data (PB8).
func (p *Platform) PHY(ful fulapi.LoadIntentQueries, auth phyapi.Authorizer, opts ...phy.Option) (*phy.Module, error) {
	db, err := p.newDB()
	if err != nil {
		return nil, err
	}
	locations, err := p.Locations()
	if err != nil {
		return nil, err
	}
	equipment, err := p.Equipment()
	if err != nil {
		return nil, err
	}
	ulds := &uldLimits{ulds: equipment, bookings: &p.bookings, orgs: &p.orgs} // a ULD's limits (V2.121): reference data, BOOK, ORG
	plans := &loadPlanSource{bookings: &p.bookings}                           // a booking's load plan (V2.123): BOOK and FUL
	if f, ok := ful.(shipmentExecutions); ok {
		plans.ful = f
	}
	wired := []phy.Option{phy.WithLocations(locations), phy.WithEquipment(equipment), phy.WithULDLimits(ulds), phy.WithLoadPlanSource(plans)}
	if q, ok := ful.(fulapi.ExecutionOperationQueries); ok { // a transfer names its re-plan operation, which FUL records (V2.141)
		wired = append(wired, phy.WithOperations(q))
	}
	return phy.New(db, ful, auth, append(wired, opts...)...)
}

// FULAndPHY assembles FUL and PHY, which read each other's query sides: PHY reads FUL's LoadIntent v1 before it
// attaches or closes (relationship 7), and FUL reads PHY's ConsolMembership v1 before it records an attachment
// and PhysicalLoadEvidence v1 before it records load evidence (relationship 8). Neither writes to the other; the
// API client runs the steps (T6). Since V2.110 FUL reads BOOK's CarrierBooking v1 before it links a shipment's main
// carriage to a booking's capacity: from the BOOK module assembled on this platform, which may come after FUL (all of
// them read the same database). opts configure FUL further.
func (p *Platform) FULAndPHY(com comapi.Queries, fulAuth fulapi.Authorizer, phyAuth phyapi.Authorizer, opts ...ful.Option) (*ful.Module, *phy.Module, error) {
	forward := &phyQueries{}
	fulModule, err := p.FUL(com, fulAuth, append([]ful.Option{ful.WithConsolMemberships(forward), ful.WithPhysicalEvidence(forward),
		ful.WithCarrierBookings(&p.bookings)}, opts...)...)
	if err != nil {
		return nil, nil, err
	}
	phyModule, err := p.PHY(fulModule, phyAuth)
	if err != nil {
		return nil, nil, err
	}
	forward.phy = phyModule
	return fulModule, phyModule, nil
}

// phyQueries forwards FUL's questions to PHY (ConsolMembership v1 and PhysicalLoadEvidence v1), which is
// assembled after FUL.
type phyQueries struct {
	phy *phy.Module
}

func (c *phyQueries) GetConsolMembership(ctx context.Context, q phyapi.GetConsolMembership) (phyapi.ConsolMembership, error) {
	if c.phy == nil {
		return phyapi.ConsolMembership{}, errors.New("bootstrap: PHY is not assembled")
	}
	return c.phy.GetConsolMembership(ctx, q)
}

func (c *phyQueries) GetPhysicalLoadEvidence(ctx context.Context, q phyapi.GetPhysicalLoadEvidence) (phyapi.PhysicalLoadEvidence, error) {
	if c.phy == nil {
		return phyapi.PhysicalLoadEvidence{}, errors.New("bootstrap: PHY is not assembled")
	}
	return c.phy.GetPhysicalLoadEvidence(ctx, q)
}

// EVT assembles the EVT bounded context (V2.143): the evidence recorded of a shipment or a consolidation that no other
// context holds, and the milestones read from it and from what the other contexts hold, which sources answers. EVT
// imports no other context.
func (p *Platform) EVT(sources evtapi.Sources, auth evtapi.Authorizer, opts ...evt.Option) (*evt.Module, error) {
	db, err := p.newDB()
	if err != nil {
		return nil, err
	}
	return evt.New(db, sources, auth, opts...)
}

// CUS assembles the CUS bounded context (V2.148): a legal entity's filing capability and a shipment's customs case,
// with what FUL, COM and ORG hold, which sources answers. CUS imports no other context.
func (p *Platform) CUS(sources cusapi.Sources, auth cusapi.Authorizer, opts ...cus.Option) (*cus.Module, error) {
	db, err := p.newDB()
	if err != nil {
		return nil, err
	}
	return cus.New(db, sources, auth, opts...)
}

// BOOK assembles the BOOK bounded context. org confirms carriers through its query side (relationship 30);
// legs are resolved against the location reference data (F2).
func (p *Platform) BOOK(org orgapi.Queries, auth bookapi.Authorizer, opts ...book.Option) (*book.Module, error) {
	db, err := p.newDB()
	if err != nil {
		return nil, err
	}
	locations, err := p.Locations()
	if err != nil {
		return nil, err
	}
	m, err := book.New(db, org, auth, append([]book.Option{book.WithLocations(locations)}, opts...)...)
	if err == nil {
		p.bookings.module.Store(m)
	}
	return m, err
}

// bookQueries forwards FUL's reads of CarrierBooking v1 to the BOOK module assembled on the platform, which may come
// after FUL.
type bookQueries struct {
	module atomic.Pointer[book.Module]
}

var errBookNotAssembled = errors.New("bootstrap: BOOK is not assembled")

func (b *bookQueries) get() (*book.Module, error) {
	if m := b.module.Load(); m != nil {
		return m, nil
	}
	return nil, errBookNotAssembled
}

func (b *bookQueries) GetCarrierBooking(ctx context.Context, q bookapi.GetCarrierBooking) (bookapi.CarrierBooking, error) {
	m, err := b.get()
	if err != nil {
		return bookapi.CarrierBooking{}, err
	}
	return m.GetCarrierBooking(ctx, q)
}

func (b *bookQueries) ListCapacityForConsumer(ctx context.Context, q bookapi.ListCapacityForConsumer) ([]bookapi.CarrierBooking, error) {
	m, err := b.get()
	if err != nil {
		return nil, err
	}
	return m.ListCapacityForConsumer(ctx, q)
}

func (b *bookQueries) FindBookingByCarrierReference(ctx context.Context, q bookapi.FindBookingByCarrierReference) (bookapi.CarrierBooking, error) {
	m, err := b.get()
	if err != nil {
		return bookapi.CarrierBooking{}, err
	}
	return m.FindBookingByCarrierReference(ctx, q)
}

func (b *bookQueries) ListBookingsAwaitingCarrier(ctx context.Context, q bookapi.ListBookingsAwaitingCarrier) ([]bookapi.BookingSummary, error) {
	m, err := b.get()
	if err != nil {
		return nil, err
	}
	return m.ListBookingsAwaitingCarrier(ctx, q)
}

func (b *bookQueries) ListCutOffsDue(ctx context.Context, q bookapi.ListCutOffsDue) ([]bookapi.CutOffDue, error) {
	m, err := b.get()
	if err != nil {
		return nil, err
	}
	return m.ListCutOffsDue(ctx, q)
}

// AIR assembles the AIR bounded context. book answers CarrierBooking v1 (relationship 5) and ful AirOperationPlan
// v1 (relationship 9), each through its query side.
func (p *Platform) AIR(book bookapi.Queries, ful fulapi.AirOperationPlanQueries, auth airapi.Authorizer, opts ...air.Option) (*air.Module, error) {
	db, err := p.newDB()
	if err != nil {
		return nil, err
	}
	measures, err := measures.New(db)
	if err != nil {
		return nil, err
	}
	return air.New(db, book, ful, auth, append([]air.Option{air.WithMeasures(measures)}, opts...)...)
}

// SEA assembles the SEA bounded context. book answers CarrierBooking v1 (relationship 6) and ful OceanOperationPlan
// v1 and OceanEvidenceCurrency v1 (relationship 10), each through its query side.
func (p *Platform) SEA(book bookapi.Queries, ful fulapi.OceanOperationQueries, auth seaapi.Authorizer, opts ...sea.Option) (*sea.Module, error) {
	db, err := p.newDB()
	if err != nil {
		return nil, err
	}
	return sea.New(db, book, ful, auth, opts...)
}

// ORGForDOC is what DOC reads of ORG: legal entities, party roles, address books, party identities and the contact
// transfer register.
type ORGForDOC interface {
	orgapi.Queries
	orgapi.LegalEntityQueries
	orgapi.AddressBookQueries
	orgapi.PartyIdentityQueries
	orgapi.ContactTransferRegisterQueries
	RecordContactTransferOutcome(ctx context.Context, cmd orgapi.RecordContactTransferOutcome) (orgapi.TransferReceipt, error) // V2.159, 七之二 2
	GetContactTransferOutcome(ctx context.Context, q orgapi.GetContactTransferOutcome) (orgapi.ContactTransferOutcome, error)
}

// DOC assembles the DOC bounded context. air answers AirDocFacts v1 (relationship 11), com OrderParties v1, org
// LegalEntityRef v1, PartyRef v1 and ContactTransferRegister v1, and fin CreditStatus v1, each through its query side.
func (p *Platform) DOC(air airapi.AirDocFactsQueries, sea doc.OceanFactsReader, com comapi.OrderPartyQueries, org ORGForDOC, credit finapi.CreditStatusQueries, auth docapi.Authorizer,
	opts ...doc.Option) (*doc.Module, error) {
	db, err := p.newDB()
	if err != nil {
		return nil, err
	}
	return doc.New(db, air, sea, com, org, credit, auth, opts...)
}

// ORGForFIN is what FIN reads of ORG: party roles, legal entities and party identities.
type ORGForFIN interface {
	orgapi.Queries
	orgapi.LegalEntityQueries
	orgapi.PartyIdentityQueries
}

// FIN assembles the FIN bounded context. org answers LegalEntityRef v1, PartyRef v1 and party identities, rate
// PricingBasis v1 (and rates shipments and consolidations into it when FIN asks, RATE V0.5), ful CostDriver v1, doc
// TransportDocumentSnapshot v1 and phy PhysicalCostBasis v1, each through its query side. DOC asks FIN for
// CreditStatus v1 in turn, so FIN is assembled first with a DocumentSnapshots that is bound to DOC once DOC exists.
func (p *Platform) FIN(org ORGForFIN, rate fin.RATE, ful fulapi.CostDriverQueries, doc docapi.TransportDocumentSnapshotQueries,
	phy phyapi.PhysicalCostBasisQueries, auth finapi.Authorizer, opts ...fin.Option) (*fin.Module, error) {
	db, err := p.newDB()
	if err != nil {
		return nil, err
	}
	return fin.New(db, org, rate, ful, doc, phy, auth, opts...)
}

// ErrDocumentsUnbound is returned while a DocumentSnapshots is not bound to DOC.
var ErrDocumentsUnbound = errors.New("bootstrap: DOC's document snapshots are not bound yet")

// DocumentSnapshots forwards TransportDocumentSnapshot v1 to DOC once bound: FIN and DOC ask each other (CreditStatus
// v1 one way, TransportDocumentSnapshot v1 the other), so the one assembled first holds this until the other exists.
// Bind it once, before serving.
type DocumentSnapshots struct {
	mu  sync.RWMutex
	doc docapi.TransportDocumentSnapshotQueries
}

// Bind connects the snapshots to DOC.
func (s *DocumentSnapshots) Bind(doc docapi.TransportDocumentSnapshotQueries) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.doc = doc
}

func (s *DocumentSnapshots) GetHouseDocumentSnapshot(ctx context.Context, q docapi.GetHouseDocumentSnapshot) (docapi.TransportDocumentSnapshot, error) {
	s.mu.RLock()
	doc := s.doc
	s.mu.RUnlock()
	if doc == nil {
		return docapi.TransportDocumentSnapshot{}, ErrDocumentsUnbound
	}
	return doc.GetHouseDocumentSnapshot(ctx, q)
}

// Locations assembles the read-only location reference data (repository structure baseline §11).
func (p *Platform) Locations() (locations.Directory, error) {
	db, err := p.newDB()
	if err != nil {
		return locations.Directory{}, err
	}
	return locations.New(db)
}

// Equipment assembles the read-only equipment reference data (PB8).
func (p *Platform) Equipment() (equipment.Directory, error) {
	db, err := p.newDB()
	if err != nil {
		return equipment.Directory{}, err
	}
	return equipment.New(db)
}

// Measures assembles the read-only measure rules (V2.118).
func (p *Platform) Measures() (measures.Directory, error) {
	db, err := p.newDB()
	if err != nil {
		return measures.Directory{}, err
	}
	return measures.New(db)
}

// RelayConfig configures the Outbox relay that publishes to an HTTP sink.
type RelayConfig struct {
	SinkURL string // the webhook each event is posted to; empty: none (since V2.146)
	// Publishers receive each event before the webhook, in order (V2.146: the exception cases' refresh); a failure of
	// one is the delivery's failure, delivered again later
	Publishers     []eventing.Publisher
	Batch          int
	LeaseFor       time.Duration
	PublishTimeout time.Duration
	MaxAttempts    uint32
	MaxFailures    uint32
	RetryBase      time.Duration
	RetryMax       time.Duration
	IdleWait       time.Duration
	Logger         *slog.Logger
}

// Relay assembles the Outbox relay.
func (p *Platform) Relay(cfg RelayConfig) (messaging.Relay, error) {
	db, err := p.newDB()
	if err != nil {
		return messaging.Relay{}, err
	}
	store, err := bentooutbox.NewStore(db)
	if err != nil {
		return messaging.Relay{}, err
	}
	return messaging.Relay{
		Outbox: store, Publisher: publishers(cfg), Clock: bento.SystemClock{},
		Batch: cfg.Batch, LeaseFor: cfg.LeaseFor, PublishTimeout: cfg.PublishTimeout,
		MaxAttempts: cfg.MaxAttempts, MaxFailures: cfg.MaxFailures,
		RetryBase: cfg.RetryBase, RetryMax: cfg.RetryMax, IdleWait: cfg.IdleWait, Logger: cfg.Logger,
	}, nil
}

// publishers is the relay's publisher: the others, in order, then the webhook when a sink is given, so that the
// webhook's rejection cannot skip them (the review of V2.146).
func publishers(cfg RelayConfig) eventing.Publisher {
	all := slices.Clone(cfg.Publishers)
	if cfg.SinkURL != "" {
		all = append(all, messaging.Webhook{URL: cfg.SinkURL})
	}
	if len(all) == 1 {
		return all[0]
	}
	return eventing.PublisherFunc(func(ctx context.Context, e eventing.Envelope) error {
		for _, p := range all {
			if err := p.Publish(ctx, e); err != nil {
				return err
			}
		}
		return nil
	})
}

// newDB creates a new transaction owner on the shared pool.
func (p *Platform) newDB() (*bentopg.DB, error) {
	return bentopg.NewDB(p.pool, bentopg.WithSchema(p.schema))
}
