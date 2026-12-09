package application

import (
	"context"
	"fmt"
	"slices"
	"time"

	phy "go.idp.xyz/idp-cargo/internal/contexts/phy/internal/domain"
)

// The booking's load plan (V2.123; 验收标准 八.3, 八.3a): confirmed per booking of a CLOSED air consolidation
// (phy:ConfirmLoadPlan); viewed with what blocks it and what deserves attention.
const (
	ActionConfirmLoadPlan Action = "ConfirmLoadPlan"
	ActionHandOverULD     Action = "HandOverULD" // a completed ULD handed to the airline (V2.124)
)

// LoadPlanSources answers what the load plan reads of BOOK and FUL, through the composition root; PHY depends on
// neither. It is asked before PHY's transaction, never inside it (bento refuses a transaction inside another owner's).
type LoadPlanSources interface {
	// BookingCapacity is the booking's capacity in force for the consolidation, and how many bookings it has in force.
	BookingCapacity(ctx context.Context, tenant phy.TenantID, consolidation phy.ConsolidationID, booking string) (phy.BookingCapacity, error)
	// HouseLinks are the houses' current links to a booking's capacity for the consolidation; a house with none, or
	// whose link is for another consolidation, is absent.
	HouseLinks(ctx context.Context, tenant phy.TenantID, consolidation phy.ConsolidationID, shipments []phy.ShipmentID) (map[phy.ShipmentID]phy.HouseLink, error)
}

// LoadPlanStore keeps confirmations: Latest is a booking's latest on the consolidation (nil: none), Insert writes one
// with its ULDs and houses.
type LoadPlanStore interface {
	Latest(ctx context.Context, tenant phy.TenantID, consolidation phy.ConsolidationID, booking string) (*phy.LoadPlanConfirmation, error)
	Insert(ctx context.Context, p *phy.LoadPlanConfirmation) error
}

// loadPlanInput reads PHY's facts of the load plan: the live houses, the executions, the houses' lots.
func (d Deps) loadPlanInput(ctx context.Context, tenant phy.TenantID, consol *phy.Consolidation, b phy.BookingCapacity,
	links map[phy.ShipmentID]phy.HouseLink) (phy.LoadPlanInput, error) {
	in := phy.LoadPlanInput{Consolidation: consol, Houses: map[phy.ShipmentID]phy.Entry{}, Booking: b, Links: links,
		CargoLots: map[phy.CargoLotID]*phy.CargoLot{}}
	houses, err := d.Consolidations.LiveHouses(ctx, tenant, consol.ID())
	if err != nil {
		return in, err
	}
	for _, h := range houses {
		in.Houses[h.ShipmentID] = h.Entry
		lots, err := d.Lots.ByShipment(ctx, tenant, h.ShipmentID)
		if err != nil {
			return in, err
		}
		for _, r := range lots {
			in.CargoLots[r.Lot.ID()] = r.Lot
			m, _ := r.Lot.Measured()
			in.Lots = append(in.Lots, phy.LoadPlanLot{ID: r.Lot.ID(), ShipmentID: r.Lot.Shipment(), Received: r.Lot.Holds(), Weight: m.GrossWeight,
				MeasurementNo: m.No, StoredNo: r.Lot.LatestMeasurementNo()})
		}
	}
	xs, err := d.Executions.ByConsolidation(ctx, tenant, consol.ID())
	if err != nil {
		return in, err
	}
	for _, x := range xs {
		in.Executions = append(in.Executions, x.Execution)
	}
	return in, nil
}

// outside reads the booking's capacity and the links of the consolidation's live houses, before PHY's transaction:
// the houses are read in a transaction of their own first.
func (d Deps) outside(ctx context.Context, sources LoadPlanSources, tenant phy.TenantID, consolidation phy.ConsolidationID,
	booking string) (phy.BookingCapacity, map[phy.ShipmentID]phy.HouseLink, []phy.ShipmentID, error) {
	var shipments []phy.ShipmentID
	if err := d.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		if _, _, err := d.Consolidations.Read(txCtx, tenant, consolidation); err != nil {
			return err
		}
		houses, err := d.Consolidations.LiveHouses(txCtx, tenant, consolidation)
		for _, h := range houses {
			shipments = append(shipments, h.ShipmentID)
		}
		return err
	}); err != nil {
		return phy.BookingCapacity{}, nil, nil, err
	}
	b, err := sources.BookingCapacity(ctx, tenant, consolidation, booking)
	if err != nil {
		return phy.BookingCapacity{}, nil, nil, err
	}
	links, err := sources.HouseLinks(ctx, tenant, consolidation, shipments)
	return b, links, shipments, err
}

type ConfirmBookingLoadPlanCommand struct {
	Scope           Scope
	CommandID       string
	ConsolidationID phy.ConsolidationID
	BookingID       string
	OccurredAt      time.Time
}

// ConfirmBookingLoadPlan confirms a booking's load plan, or refuses with every reason that blocks it (八.3). The
// booking's capacity and the houses' links are read first, outside PHY's transaction; then, under the consolidation's
// FOR UPDATE lock, which every execution, house and lot command waits for (they take it FOR SHARE first), PHY's facts
// are read and checked, and the confirmation is written numbered after the booking's latest. A house attached or
// detached between the two reads is a conflict: the caller checks again.
type ConfirmBookingLoadPlan struct {
	Deps
	Sources LoadPlanSources
}

func (h ConfirmBookingLoadPlan) Handle(ctx context.Context, c ConfirmBookingLoadPlanCommand) (Receipt, error) {
	hash, entered, stored, replayed, err := h.begin(ctx, c.Scope, c.CommandID, c.OccurredAt, c)
	if err != nil || replayed {
		return stored, err
	}
	if h.Sources == nil || h.LoadPlans == nil {
		return Receipt{}, fmt.Errorf("%w: the load plan's sources", ErrMissingDependency)
	}
	if err = h.authorize(ctx, c.Scope, ActionConfirmLoadPlan, c.ConsolidationID); err != nil {
		return Receipt{}, err
	}
	tenant := c.Scope.TenantID
	b, links, seen, err := h.outside(ctx, h.Sources, tenant, c.ConsolidationID, c.BookingID)
	if err != nil {
		return Receipt{}, err
	}
	return h.write(ctx, c.Scope, c.CommandID, hash, func(txCtx context.Context) (Receipt, aggregate, error) {
		consol, revision, err := h.Consolidations.Load(txCtx, tenant, c.ConsolidationID)
		if err != nil {
			return Receipt{}, nil, err
		}
		in, err := h.loadPlanInput(txCtx, tenant, consol, b, links)
		if err != nil {
			return Receipt{}, nil, err
		}
		if len(in.Houses) != len(seen) {
			return Receipt{}, nil, fmt.Errorf("%w: the consolidation's houses changed while the links were read; check again", phy.ErrConflict)
		}
		for _, s := range seen {
			if _, ok := in.Houses[s]; !ok {
				return Receipt{}, nil, fmt.Errorf("%w: the consolidation's houses changed while the links were read; check again", phy.ErrConflict)
			}
		}
		previous, err := h.LoadPlans.Latest(txCtx, tenant, c.ConsolidationID, c.BookingID)
		if err != nil {
			return Receipt{}, nil, err
		}
		p, err := phy.ConfirmLoadPlan(tenant, consol, phy.CheckLoadPlan(in), previous, c.Scope.ActorID, c.OccurredAt)
		if err != nil {
			return Receipt{}, nil, err
		}
		p.Stamp(entered)
		if err = h.LoadPlans.Insert(txCtx, p); err != nil {
			return Receipt{}, nil, err
		}
		// the consolidation is not changed: the receipt carries its revision as it is
		return Receipt{ConsolidationID: c.ConsolidationID, NewRevision: revision, ItemNo: p.No}, p, nil
	})
}

// LoadPlanView is a booking's load plan as it stands, with its latest confirmation (nil: none) and whether that still
// holds.
type LoadPlanView struct {
	Check  phy.LoadPlanCheck
	Latest *phy.LoadPlanConfirmation
	Holds  bool
}

// GetBookingLoadPlan checks a booking's load plan now, reading the booking's capacity and the houses' links first.
type GetBookingLoadPlan struct {
	Deps
	Sources LoadPlanSources
}

func (h GetBookingLoadPlan) Handle(ctx context.Context, s Scope, consolidation phy.ConsolidationID, booking string) (LoadPlanView, error) {
	if h.Sources == nil || h.LoadPlans == nil {
		return LoadPlanView{}, fmt.Errorf("%w: the load plan's sources", ErrMissingDependency)
	}
	b, links, _, err := h.outside(ctx, h.Sources, s.TenantID, consolidation, booking)
	if err != nil {
		return LoadPlanView{}, err
	}
	var out LoadPlanView
	err = h.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		consol, _, err := h.Consolidations.Read(txCtx, s.TenantID, consolidation)
		if err != nil {
			return err
		}
		in, err := h.loadPlanInput(txCtx, s.TenantID, consol, b, links)
		if err != nil {
			return err
		}
		out.Check = phy.CheckLoadPlan(in)
		if out.Latest, err = h.LoadPlans.Latest(txCtx, s.TenantID, consolidation, booking); err != nil {
			return err
		}
		out.Holds = out.Latest.Holds(out.Check)
		return nil
	})
	return out, err
}

// uldBookingLink reads, before PHY's transaction, the link of the house of a lot loaded onto a build-up whose unit is
// planned against a booking (八.3a 4): nil for any other load, or when the sources are not wired.
func (d Deps) uldBookingLink(ctx context.Context, sources LoadPlanSources, tenant phy.TenantID, execution phy.LoadExecutionID,
	lot phy.CargoLotID) (*phy.HouseLink, phy.ShipmentID, error) {
	if sources == nil {
		return nil, "", nil
	}
	var shipment phy.ShipmentID
	var consolidation phy.ConsolidationID
	booked := false
	if err := d.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		x, _, err := d.Executions.Read(txCtx, tenant, execution)
		if err != nil || x.State().Kind != phy.ExecutionBuildUp {
			return err
		}
		consol, _, err := d.Consolidations.Read(txCtx, tenant, x.State().ConsolidationID)
		if err != nil {
			return err
		}
		if booking, _, _ := consol.ULDBooking(x.State().LoadUnitNo); booking == "" { // its assignment's, else its plan's (八.3c)
			return nil
		}
		l, _, err := d.Lots.Read(txCtx, tenant, lot)
		if err != nil {
			return err
		}
		shipment, consolidation, booked = l.Shipment(), x.State().ConsolidationID, true
		return nil
	}); err != nil || !booked {
		return nil, "", err
	}
	links, err := sources.HouseLinks(ctx, tenant, consolidation, []phy.ShipmentID{shipment})
	if err != nil {
		return nil, "", err
	}
	link := links[shipment]
	return &link, shipment, nil
}

type AssignULDCommand struct {
	Scope            Scope
	CommandID        string
	ConsolidationID  phy.ConsolidationID
	ExpectedRevision int64
	UnitNo           int
	BookingID        string
	CapacityLine     int
	OccurredAt       time.Time
}

// AssignULD assigns a planned ULD, built or not, to a line of its booking's capacity version in force (V2.123; 验收标准
// 八.3c): the booking's capacity is read first, outside PHY's transaction, and the line must confirm the ULD's type.
type AssignULD struct {
	Deps
	Sources LoadPlanSources
}

func (h AssignULD) Handle(ctx context.Context, c AssignULDCommand) (Receipt, error) {
	hash, entered, stored, replayed, err := h.begin(ctx, c.Scope, c.CommandID, c.OccurredAt, c)
	if err != nil || replayed {
		return stored, err
	}
	if h.Sources == nil {
		return Receipt{}, fmt.Errorf("%w: the load plan's sources", ErrMissingDependency)
	}
	if err = h.authorize(ctx, c.Scope, ActionPlanLoadUnit, c.ConsolidationID); err != nil {
		return Receipt{}, err
	}
	var uldType, deck string
	if err = h.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		consol, _, err := h.Consolidations.Read(txCtx, c.Scope.TenantID, c.ConsolidationID)
		if err == nil {
			if plan := consol.UnitULD(c.UnitNo); plan != nil {
				uldType, deck = plan.Type, plan.Deck
			}
		}
		return err
	}); err != nil {
		return Receipt{}, err
	}
	b, err := h.Sources.BookingCapacity(ctx, c.Scope.TenantID, c.ConsolidationID, c.BookingID)
	if err != nil {
		return Receipt{}, err
	}
	// the line confirms the ULD's type on a deck it can stand on (its planned deck; any while it names none)
	confirms := false
	for _, l := range b.Lines {
		for _, u := range l.ULDs {
			confirms = confirms || l.Line == c.CapacityLine && u.Type == uldType && (deck == "" || u.Deck == "" || u.Deck == deck)
		}
	}
	switch {
	case !b.InForce:
		return Receipt{}, fmt.Errorf("%w: booking %s has no capacity in force for the consolidation", phy.ErrInvalidLoadUnit, c.BookingID)
	case uldType != "" && !confirms:
		return Receipt{}, fmt.Errorf("%w: line %d of booking %s's capacity version %d confirms no %s on the deck it is planned on (%s): plan a ULD of "+
			"the line's deck", phy.ErrInvalidLoadUnit, c.CapacityLine, c.BookingID, b.CapacityVersion, uldType, orNoDeck(deck))
	}
	return h.changeConsolidationItem(ctx, c.Scope, c.CommandID, hash, entered, c.ConsolidationID, c.ExpectedRevision,
		func(_ context.Context, consol *phy.Consolidation) (int, error) {
			return consol.AssignULD(c.UnitNo, c.BookingID, b.CapacityVersion, c.CapacityLine, c.Scope.ActorID, c.OccurredAt)
		})
}

func orNoDeck(deck string) string {
	if deck == "" {
		return "none named"
	}
	return deck
}

// deliveryGate is what a delivery reads before PHY's transaction to check, in it, the booking's load plan (V2.124;
// 验收标准 八.3): whether the consolidation plans a ULD (else there is no gate, 八.3b), the links of its live houses as
// they were read, and the capacity of each booking of the cargo delivered.
type deliveryGate struct {
	needed   bool
	facts    gateFacts
	seen     []phy.ShipmentID
	links    map[phy.ShipmentID]phy.HouseLink
	bookings []phy.BookingCapacity
}

// gateFacts are PHY's facts a delivery's gate rests on: whether the consolidation plans a ULD, the ULD's booking in force
// (none for a tender) and the houses with live packs on the execution.
type gateFacts struct {
	needed      bool
	isULD       bool
	unitBooking string
	delivered   []phy.ShipmentID
}

func factsOfGate(consol *phy.Consolidation, x *phy.LoadExecution) gateFacts {
	var f gateFacts
	if f.needed = consol.PlansULDs() && x.State().Kind != phy.ExecutionStuffing; !f.needed {
		return f
	}
	if f.isULD = x.State().Kind == phy.ExecutionBuildUp; f.isULD {
		f.unitBooking, _, _ = consol.ULDBooking(x.State().LoadUnitNo) // its latest assignment's, else its plan's (八.3c)
	}
	for _, l := range x.Lines() {
		if packs, _, _ := x.LineLive(l.No); packs > 0 && !slices.Contains(f.delivered, l.ShipmentID) {
			f.delivered = append(f.delivered, l.ShipmentID)
		}
	}
	return f
}

// prepareGate reads what the gate of a delivery from the execution needs, before PHY's transaction: the bookings of
// the cargo delivered are a ULD's unit's booking, or a tender's houses' by their links; with none, the consolidation's
// only booking in force (several in force: refused, link first).
func (d Deps) prepareGate(ctx context.Context, sources LoadPlanSources, tenant phy.TenantID, execution phy.LoadExecutionID) (deliveryGate, error) {
	var g deliveryGate
	var consolidation phy.ConsolidationID
	if err := d.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		x, _, err := d.Executions.Read(txCtx, tenant, execution)
		if err != nil {
			return err
		}
		consolidation = x.State().ConsolidationID
		consol, _, err := d.Consolidations.Read(txCtx, tenant, consolidation)
		if err != nil {
			return err
		}
		if g.facts = factsOfGate(consol, x); !g.facts.needed {
			return nil
		}
		g.needed = true
		houses, err := d.Consolidations.LiveHouses(txCtx, tenant, consolidation)
		for _, h := range houses {
			g.seen = append(g.seen, h.ShipmentID)
		}
		return err
	}); err != nil || !g.needed {
		return g, err
	}
	if sources == nil {
		return g, fmt.Errorf("%w: the load plan's sources", ErrMissingDependency)
	}
	links, err := sources.HouseLinks(ctx, tenant, consolidation, g.seen)
	if err != nil {
		return g, err
	}
	g.links = links
	isULD, unitBooking, delivered := g.facts.isULD, g.facts.unitBooking, g.facts.delivered
	var wanted []string
	only := func() (string, error) {
		b, err := sources.BookingCapacity(ctx, tenant, consolidation, "")
		if err != nil {
			return "", err
		}
		if len(b.InForceIDs) != 1 {
			return "", fmt.Errorf("%w: the cargo names no booking and the consolidation has %d in force: link it first", phy.ErrLoadPlanNotConfirmed,
				len(b.InForceIDs))
		}
		return b.InForceIDs[0], nil
	}
	if isULD {
		if unitBooking == "" {
			if unitBooking, err = only(); err != nil {
				return g, err
			}
		}
		wanted = append(wanted, unitBooking)
	}
	for _, s := range delivered {
		if isULD {
			break
		}
		booking := links[s].BookingID
		if booking == "" {
			if booking, err = only(); err != nil {
				return g, err
			}
		}
		if !slices.Contains(wanted, booking) {
			wanted = append(wanted, booking)
		}
	}
	for _, b := range wanted {
		capacity, err := sources.BookingCapacity(ctx, tenant, consolidation, b)
		if err != nil {
			return g, err
		}
		g.bookings = append(g.bookings, capacity)
	}
	return g, nil
}

// checkGate checks, in PHY's transaction, that each booking's latest confirmation holds against its load plan now and
// is dated not after the delivery at; PHY's facts the gate was prepared on (whether it is needed, the ULD's booking, the
// houses delivered and the consolidation's houses) must be as they were read, else the delivery is tried again (the
// review of V2.124, L1).
func (d Deps) checkGate(ctx context.Context, tenant phy.TenantID, consol *phy.Consolidation, x *phy.LoadExecution, g deliveryGate, at time.Time) error {
	now := factsOfGate(consol, x)
	if now.needed != g.facts.needed || now.unitBooking != g.facts.unitBooking || !slices.Equal(now.delivered, g.facts.delivered) {
		return fmt.Errorf("%w: the delivery's cargo or booking changed while its load plan was read; try again", phy.ErrConflict)
	}
	if !g.needed {
		return nil
	}
	if d.LoadPlans == nil {
		return fmt.Errorf("%w: the load plans", ErrMissingDependency)
	}
	for _, b := range g.bookings {
		in, err := d.loadPlanInput(ctx, tenant, consol, b, g.links)
		if err != nil {
			return err
		}
		if len(in.Houses) != len(g.seen) {
			return fmt.Errorf("%w: the consolidation's houses changed while the links were read; try again", phy.ErrConflict)
		}
		for _, s := range g.seen {
			if _, ok := in.Houses[s]; !ok {
				return fmt.Errorf("%w: the consolidation's houses changed while the links were read; try again", phy.ErrConflict)
			}
		}
		latest, err := d.LoadPlans.Latest(ctx, tenant, consol.ID(), b.BookingID)
		if err != nil {
			return err
		}
		if err = phy.DeliveryHolds(phy.CheckLoadPlan(in), latest, at); err != nil {
			return err
		}
	}
	return nil
}

type HandOverULDCommand struct {
	ExecutionCommand
	Evidence phy.Evidence
}

// HandOverULD hands a completed ULD to the airline whole (V2.124): its booking's load plan is read first and must be
// confirmed as it stands (the gate, 八.3); then, under the consolidation's FOR SHARE and the execution's FOR UPDATE
// locks, the ULD is handed over with the terminal's receipt.
type HandOverULD struct {
	Deps
	Sources LoadPlanSources
}

func (h HandOverULD) Handle(ctx context.Context, c HandOverULDCommand) (Receipt, error) {
	hash, entered, consolidation, stored, replayed, err := h.executionCommand(ctx, c.Scope, c.CommandID, c.OccurredAt, c, ActionHandOverULD, c.ExecutionID)
	if err != nil || replayed {
		return stored, err
	}
	if h.Sources == nil || h.LoadPlans == nil {
		return Receipt{}, fmt.Errorf("%w: the load plan's sources", ErrMissingDependency)
	}
	gate, err := h.prepareGate(ctx, h.Sources, c.Scope.TenantID, c.ExecutionID)
	if err != nil {
		return Receipt{}, err
	}
	return h.changeExecutionAlso(ctx, c.Scope, c.CommandID, hash, entered, consolidation, c.ExecutionID, c.ExpectedRevision, func(txCtx context.Context,
		consol *phy.Consolidation, x *phy.LoadExecution) (int, []ExecutionRead, error) {
		if err := h.checkGate(txCtx, c.Scope.TenantID, consol, x, gate, c.OccurredAt); err != nil {
			return 0, nil, err
		}
		return x.State().LoadUnitNo, nil, x.HandOverULD(consol, c.Evidence, c.Scope.ActorID, c.OccurredAt)
	})
}
