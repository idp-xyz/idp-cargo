//go:build integration

// Package integration runs BOOK against PostgreSQL 16 with stand-ins for ORG and the location reference data.
// The real ORG and BOOK together are tested by the composition root.
package integration

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	bookmodule "go.idp.xyz/idp-cargo/internal/contexts/book"
	"go.idp.xyz/idp-cargo/internal/contexts/book/api"
	orgapi "go.idp.xyz/idp-cargo/internal/contexts/org/api"
	scope "go.idp.xyz/idp-cargo/internal/foundation/bento"
	"go.idp.xyz/idp-cargo/internal/kernel"
	refapi "go.idp.xyz/idp-cargo/internal/reference/api"
)

func testDB(t *testing.T) *bentopg.DB {
	t.Helper()
	dsn := os.Getenv("IDP_CARGO_POSTGRES_DSN")
	if dsn == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("IDP_CARGO_POSTGRES_DSN required in CI; skipping forbidden")
		}
		t.Skip("set IDP_CARGO_POSTGRES_DSN to a PostgreSQL 16 application role")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	var major int
	var bypass, super bool
	if err = pool.QueryRow(ctx, `SELECT current_setting('server_version_num')::int / 10000, rolbypassrls, rolsuper
        FROM pg_roles WHERE rolname = current_user`).Scan(&major, &bypass, &super); err != nil {
		t.Fatal(err)
	}
	if major != 16 || bypass || super {
		t.Fatalf("need PostgreSQL 16 and an application role without BYPASSRLS or superuser (major %d, bypass %v, super %v)", major, bypass, super)
	}
	db, err := bentopg.NewDB(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.CheckSchema(ctx); err != nil {
		t.Fatal(err)
	}
	return db
}

// orgStub confirms MU as a CARRIER with its IATA designator and AWB prefix, COSCO as a CARRIER without airline
// codes, and CL as a CO_LOADER; it refuses anything else.
type orgStub struct{}

func (orgStub) ResolvePartyRole(_ context.Context, q orgapi.ResolvePartyRole) (orgapi.PartyRole, error) {
	role := map[string]string{"MU": orgapi.RoleCarrier, "COSCO": orgapi.RoleCarrier, "CL": orgapi.RoleCoLoader}[q.PartyID]
	if role == "" || role != q.RoleCode || q.LegalEntityID != "LE" {
		return orgapi.PartyRole{}, fmt.Errorf("%w: stub", orgapi.ErrRejected)
	}
	answer := orgapi.PartyRole{Ref: orgapi.PartyRef{TenantID: q.TenantID, PartyID: q.PartyID, PartyRevision: 4, IdentitySource: orgapi.IdentitySource},
		RoleCode: role, Validity: kernel.ValidityInterval{From: q.At.Add(-time.Hour)}, EvidenceRef: "contract"}
	if q.PartyID == "MU" {
		answer.Identifiers = []orgapi.PartyIdentifier{{Type: orgapi.IdentifierIATAAirline, Country: "ZZ", Value: "MU"},
			{Type: orgapi.IdentifierIATAAWBPrefix, Country: "ZZ", Value: "781"}}
	}
	return answer, nil
}

// locationStub resolves every well-formed UN/LOCODE to itself, with its last three letters as IATA code for AIR.
type locationStub struct{}

func (locationStub) ResolveLocation(_ context.Context, q refapi.ResolveLocation) (refapi.Location, error) {
	if q.Scheme != refapi.SchemeUNLOCODE || len(q.Code) != 5 {
		return refapi.Location{}, refapi.ErrUnknownLocation
	}
	loc := refapi.Location{UNLocode: q.Code, CountryCode: q.Code[:2], Edition: "TEST-EDITION", Via: refapi.ViaUNLOCODE}
	if q.Mode == refapi.ModeAir {
		loc.IATAAirport = q.Code[2:]
	}
	return loc, nil
}

type allow struct{}

func (allow) AuthorizeBookingAction(_ context.Context, _, actor, _, _ string) error {
	if actor == "intruder" {
		return errors.New("forbidden")
	}
	return nil
}

type fixture struct {
	module *bookmodule.Module
	db     *bentopg.DB
	tenant string
	at     time.Time
	etd    time.Time
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	at := time.Now().UTC().Add(-24 * time.Hour).Truncate(time.Microsecond)
	f := &fixture{db: testDB(t), at: at, etd: at.Add(72 * time.Hour), tenant: "cargo-book-" + time.Now().UTC().Format("20060102T150405.000000000")}
	m, err := bookmodule.New(f.db, orgStub{}, allow{}, bookmodule.WithLocations(locationStub{}))
	if err != nil {
		t.Fatal(err)
	}
	f.module = m
	return f
}

func unlocode(code string) kernel.LocationCode {
	return kernel.LocationCode{Scheme: kernel.UNLOCODE, Code: code}
}

var evidence = api.Evidence{SHA256: strings.Repeat("0f", 32), StorageID: "obj/booking.pdf", MediaType: "application/pdf"}

func (f *fixture) evidence(hours float64) api.Evidence {
	e := evidence
	e.CapturedAt = f.at.Add(time.Duration(hours * float64(time.Hour)))
	return e
}

func (f *fixture) answer(hours float64, refs ...api.CarrierReference) api.Answer {
	return api.Answer{Channel: api.ChannelEmail, Evidence: f.evidence(hours), CarrierTime: f.at.Add(time.Duration(hours * float64(time.Hour))), References: refs}
}

func (f *fixture) draft(t *testing.T, id, consolidation string) {
	t.Helper()
	if _, err := f.module.DraftCarrierBooking(context.Background(), api.DraftCarrierBooking{CommandID: "draft-" + id, TenantID: f.tenant, ActorID: "ops-1",
		BookingID: id, Kind: api.KindAirConsol, LegalEntityID: "LE", CarrierPartyID: "MU", ConsolidationID: consolidation,
		Request: api.Request{Legs: []api.RequestedLeg{{Loading: unlocode("CNPVG"), Discharge: unlocode("USJFK"), Flight: "MU587",
			DepartureDate: f.etd.Format(time.DateOnly)}}, Capacity: api.Capacity{Pieces: 20, GrossWeight: kernel.Quantity{Unit: "KGM", Amount: 1000}}},
		OccurredAt: f.at}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.module.RecordBookingRequestSent(context.Background(), api.RecordBookingRequestSent{CommandID: "sent-" + id, TenantID: f.tenant,
		ActorID: "ops-1", BookingID: id, ExpectedRevision: 1, Channel: api.ChannelCarrierPortal, Evidence: f.evidence(1), OccurredAt: f.at.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) lines(pieces int64, etd time.Time) []api.CapacityLine {
	return []api.CapacityLine{{Capacity: api.Capacity{Pieces: pieces, GrossWeight: kernel.Quantity{Unit: "KGM", Amount: pieces * 50}},
		Legs: []api.ConfirmedLeg{{Loading: unlocode("CNPVG"), Discharge: unlocode("USJFK"), Flight: "MU587", ETD: etd, ETA: etd.Add(14 * time.Hour),
			CutOffs: []api.CutOff{{Kind: api.CutOffCargoAcceptance, At: etd.Add(-6 * time.Hour), TimeZone: "Asia/Shanghai"}}}}}}
}

func (f *fixture) confirm(id, mawb string, revision int64) api.RecordCarrierConfirmation {
	return api.RecordCarrierConfirmation{CommandID: "confirm-" + id, TenantID: f.tenant, ActorID: "ops-2", BookingID: id, ExpectedRevision: revision,
		Answer: f.answer(2, api.CarrierReference{Type: api.ReferenceMAWBNumber, Value: mawb}), Lines: f.lines(20, f.etd), OccurredAt: f.at.Add(2 * time.Hour)}
}

func (f *fixture) get(t *testing.T, id string) api.CarrierBooking {
	t.Helper()
	b, err := f.module.GetCarrierBooking(context.Background(), api.GetCarrierBooking{TenantID: f.tenant, BookingID: id})
	if err != nil {
		t.Fatalf("booking %s: %v", id, err)
	}
	return b
}

func (f *fixture) within(t *testing.T, fn func(context.Context, bentopg.Executor) error) error {
	t.Helper()
	return (scope.TenantTransactor{DB: f.db, Tenant: f.tenant}).WithinTransaction(context.Background(), func(txCtx context.Context) error {
		e, err := f.db.RequireExecutor(txCtx)
		if err != nil {
			return err
		}
		return fn(txCtx, e)
	})
}

func (f *fixture) outboxTypes(t *testing.T) []string {
	t.Helper()
	q, err := f.db.ReadExecutor(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	rows, err := q.Query(context.Background(), `SELECT event_type FROM bento.outbox WHERE scope=$1 AND source=$2 ORDER BY enqueued_seq`, f.tenant, api.Source)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var types []string
	for rows.Next() {
		var kind string
		if err = rows.Scan(&kind); err != nil {
			t.Fatal(err)
		}
		types = append(types, kind)
	}
	return types
}

func sqlState(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}

func TestAirBookingOnPostgres(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	if _, err := f.module.DraftCarrierBooking(ctx, api.DraftCarrierBooking{CommandID: "draft-cosco", TenantID: f.tenant, ActorID: "ops-1", BookingID: "B-X",
		Kind: api.KindAirConsol, LegalEntityID: "LE", CarrierPartyID: "COSCO", ConsolidationID: "C-1", Request: api.Request{Legs: []api.RequestedLeg{{
			Loading: unlocode("CNPVG"), Discharge: unlocode("USJFK"), DepartureDate: "2026-11-20"}}, Capacity: api.Capacity{Pieces: 1,
			GrossWeight: kernel.Quantity{Unit: "KGM", Amount: 1}}}, OccurredAt: f.at}); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("an AIR booking with a carrier without airline codes: %v", err)
	}
	if _, err := f.module.DraftCarrierBooking(ctx, api.DraftCarrierBooking{CommandID: "draft-unknown", TenantID: f.tenant, ActorID: "ops-1", BookingID: "B-X",
		Kind: api.KindSeaLCLCoLoad, LegalEntityID: "LE", CarrierPartyID: "COSCO", ConsolidationID: "C-1", Request: api.Request{Legs: []api.RequestedLeg{{
			Loading: unlocode("CNSHG"), Discharge: unlocode("DEHAM"), DepartureDate: "2026-11-20"}}, Capacity: api.Capacity{
			GrossWeight: kernel.Quantity{Unit: "KGM", Amount: 1}, Volume: kernel.Quantity{Unit: "DMQ", Amount: 1}}}, OccurredAt: f.at}); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("a co-load with a carrier ORG does not know as CO_LOADER: %v", err)
	}
	f.draft(t, "B-1", "C-1")
	if b := f.get(t, "B-1"); b.Status != api.StatusRequested || b.AwaitingCarrierSince.IsZero() || b.CarrierAWBPrefix != "781" || b.Request.Legs[0].Loading.IATA != "PVG" {
		t.Fatalf("sent: %+v", b)
	}
	awaiting, err := f.module.ListBookingsAwaitingCarrier(ctx, api.ListBookingsAwaitingCarrier{TenantID: f.tenant, SentBefore: f.at.Add(90 * time.Minute)})
	if err != nil || len(awaiting) != 1 || awaiting[0].BookingID != "B-1" {
		t.Fatalf("awaiting: %+v %v", awaiting, err)
	}
	for consumer, want := range map[string]int{"C-1": 1, "C-2": 0} { // one consolidation's (V2.145)
		if mine, err := f.module.ListBookingsAwaitingCarrier(ctx, api.ListBookingsAwaitingCarrier{TenantID: f.tenant, SentBefore: f.at.Add(90 * time.Minute),
			ConsumerID: consumer}); err != nil || len(mine) != want {
			t.Fatalf("awaiting for %s: %+v %v", consumer, mine, err)
		}
	}
	bad := f.confirm("B-1", "781-12345674", 2)
	bad.CommandID = "confirm-bad"
	if _, err = f.module.RecordCarrierConfirmation(ctx, bad); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("a MAWB with a wrong check digit: %v", err)
	}
	r, err := f.module.RecordCarrierConfirmation(ctx, f.confirm("B-1", "78112345675", 2))
	if err != nil || r.NewRevision != 3 {
		t.Fatalf("confirm: %+v %v", r, err)
	}
	if again, err := f.module.RecordCarrierConfirmation(ctx, f.confirm("B-1", "78112345675", 2)); err != nil || again != r {
		t.Fatalf("replay: %+v %v", again, err)
	}
	b := f.get(t, "B-1")
	if b.Status != api.StatusConfirmed || b.MAWBNumber != "781-12345675" || b.Capacity.Version != 1 || b.Capacity.Reason != api.CapacityInitial ||
		b.ConsumerID != "C-1" || len(b.Capacity.Lines) != 1 || b.Capacity.Lines[0].Legs[0].CutOffs[0].Location != unlocode("CNPVG") ||
		b.ConfirmationLevel != api.VerificationOperatorEntered || !b.AwaitingCarrierSince.IsZero() {
		t.Fatalf("confirmed: %+v", b)
	}
	found, err := f.module.FindBookingByCarrierReference(ctx, api.FindBookingByCarrierReference{TenantID: f.tenant, CarrierPartyID: "MU",
		Type: api.ReferenceMAWBNumber, Value: "781 1234 5675"})
	if err != nil || found.BookingID != "B-1" {
		t.Fatalf("find by MAWB: %+v %v", found, err)
	}
	later := f.etd.Add(24 * time.Hour)
	if _, err = f.module.RecordCarrierChange(ctx, api.RecordCarrierChange{CommandID: "change", TenantID: f.tenant, ActorID: "ops-1", BookingID: "B-1",
		ExpectedRevision: 3, Reason: api.CapacityScheduleChange, Answer: f.answer(3), Lines: f.lines(20, later), OccurredAt: f.at.Add(3 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	b = f.get(t, "B-1")
	if b.Capacity.Version != 2 || !slices.Equal(b.SupersededCapacity, []int{1}) || !b.Capacity.Lines[0].Legs[0].ETD.Equal(later) {
		t.Fatalf("schedule change: %+v", b.Capacity)
	}
	consol, err := f.module.ListCapacityForConsumer(ctx, api.ListCapacityForConsumer{TenantID: f.tenant, ConsolidationID: "C-1"})
	if err != nil || len(consol) != 1 || consol[0].Capacity.Version != 2 {
		t.Fatalf("capacity for C-1: %+v %v", consol, err)
	}
	due, err := f.module.ListCutOffsDue(ctx, api.ListCutOffsDue{TenantID: f.tenant, From: f.at, Until: later})
	if err != nil || len(due) != 1 || due[0].CapacityVersion != 2 || due[0].Flight != "MU587" || due[0].CutOff.TimeZone != "Asia/Shanghai" {
		t.Fatalf("cut-offs due: %+v %v", due, err)
	}
	if _, err = f.module.RequestBookingCancellation(ctx, api.RequestBookingCancellation{CommandID: "cancel", TenantID: f.tenant, ActorID: "ops-1",
		BookingID: "B-1", ExpectedRevision: 4, Reason: "consolidation cancelled", Channel: api.ChannelEmail, Evidence: f.evidence(4),
		OccurredAt: f.at.Add(4 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	// V2.201: the carrier refuses to cancel, with its reason: confirmed again, with its capacity; asked for once more
	refused := api.RecordCancellationRefused{CommandID: "cancel-refused", TenantID: f.tenant, ActorID: "ops-1", BookingID: "B-1", ExpectedRevision: 5,
		Answer: f.answer(4.2), OccurredAt: f.at.Add(252 * time.Minute)}
	if _, err = f.module.RecordCancellationRefused(ctx, refused); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("a refusal without the carrier's reason: %v", err)
	}
	refused.Answer.ReasonText = "the containers are gated in"
	if _, err = f.module.RecordCancellationRefused(ctx, refused); err != nil {
		t.Fatal(err)
	}
	if b = f.get(t, "B-1"); b.Status != api.StatusConfirmed || b.ConsumerID != "C-1" || b.Capacity.Version != 2 || b.MAWBNumber != "781-12345675" || !b.AwaitingCarrierSince.IsZero() {
		t.Fatalf("the cancellation refused: %+v", b)
	}
	if _, err = f.module.RequestBookingCancellation(ctx, api.RequestBookingCancellation{CommandID: "cancel-again", TenantID: f.tenant, ActorID: "ops-1",
		BookingID: "B-1", ExpectedRevision: 6, Reason: "consolidation cancelled", Channel: api.ChannelEmail, Evidence: f.evidence(4.5),
		OccurredAt: f.at.Add(270 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if _, err = f.module.RecordCancellationConfirmed(ctx, api.RecordCancellationConfirmed{CommandID: "cancelled", TenantID: f.tenant, ActorID: "ops-1",
		BookingID: "B-1", ExpectedRevision: 7, Answer: f.answer(5), OccurredAt: f.at.Add(5 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if b = f.get(t, "B-1"); b.Status != api.StatusCancelled || b.ConsumerID != "" || len(b.References) != 0 {
		t.Fatalf("cancelled: %+v", b)
	}
	if _, err = f.module.FindBookingByCarrierReference(ctx, api.FindBookingByCarrierReference{TenantID: f.tenant, CarrierPartyID: "MU",
		Type: api.ReferenceMAWBNumber, Value: "781-12345675"}); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("a cancelled booking's MAWB is no longer live: %v", err)
	}
	f.draft(t, "B-2", "C-1")
	if _, err = f.module.RecordCarrierConfirmation(ctx, f.confirm("B-2", "781-12345675", 2)); err != nil {
		t.Fatalf("the MAWB of a cancelled booking may be booked again: %v", err)
	}
	want := []string{api.CarrierBookingDrafted, api.BookingRequested, api.BookingConfirmed, api.BookingCapacityAllocated, api.BookingCapacityChanged,
		api.BookingCancellationRequested, api.BookingCancellationRefused, api.BookingCancellationRequested, api.CarrierBookingCancelled, api.BookingCapacityReleased,
		api.CarrierBookingDrafted, api.BookingRequested, api.BookingConfirmed, api.BookingCapacityAllocated}
	if got := f.outboxTypes(t); !slices.Equal(got, want) {
		t.Fatalf("outbox %v", got)
	}
}

// TestDatabaseRules writes past BOOK on the application role: request versions, answers and capacity are
// immutable, a reference never comes back to life, an ended booking does not change, and the commit check refuses
// a second active allocation.
func TestDatabaseRules(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.draft(t, "B-1", "C-1")
	if _, err := f.module.RecordCarrierConfirmation(ctx, f.confirm("B-1", "781-12345675", 2)); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		sql   string
		state string
	}{
		"request immutable":  {`UPDATE cargo_book.booking_request_version SET reason='x' WHERE tenant_id=$1`, "42501|23001"},
		"response immutable": {`UPDATE cargo_book.carrier_response SET reason_text='x' WHERE tenant_id=$1`, "42501|23001"},
		"capacity immutable": {`UPDATE cargo_book.capacity_leg SET flight='MU588' WHERE tenant_id=$1`, "42501|23001"},
		"no delete":          {`DELETE FROM cargo_book.capacity_allocation WHERE tenant_id=$1`, "42501|23001"},
		"carrier fixed":      {`UPDATE cargo_book.carrier_booking SET carrier_party_id='CA' WHERE tenant_id=$1`, "42501|23001"},
		"second allocation": {`INSERT INTO cargo_book.capacity_allocation (tenant_id,booking_id,allocation_no,version_no,capacity_version,consumer_kind,
            consumer_id,status,reason,written_by,written_at,entered_at) VALUES ($1,'B-1',2,1,1,'CONSOL','C-9','ACTIVE','x','x',now(),now());
            UPDATE cargo_book.carrier_booking SET revision=revision+1 WHERE tenant_id=$1`, "23514"},
	} {
		err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
			for _, stmt := range strings.Split(tc.sql, ";") {
				if _, err := e.Exec(ctx, stmt, f.tenant); err != nil {
					return err
				}
			}
			return nil
		})
		if state := sqlState(err); state == "" || !strings.Contains(tc.state, state) {
			t.Errorf("%s: %v (state %s), want %s", name, err, state, tc.state)
		}
		t.Logf("%s refused: %v", name, err)
	}
	if err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
		_, err := e.Exec(ctx, `UPDATE cargo_book.carrier_reference SET live=false WHERE tenant_id=$1`, f.tenant)
		if err != nil {
			return err
		}
		_, err = e.Exec(ctx, `UPDATE cargo_book.carrier_reference SET live=true WHERE tenant_id=$1`, f.tenant)
		return err
	}); sqlState(err) != "23001" {
		t.Errorf("a reference comes back to life: %v", err)
	}
}

// 验收标准_阶段12 八 4 (V2.200): the reference a carrier gives the request is kept up to DCSA's 100 characters and finds the
// booking, however written; a longer one is refused by BOOK and by the database, which keeps the other references at 35.
func TestARequestReferenceOfAHundredCharactersOnPostgres(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.draft(t, "B-1", "C-1")
	ack := func(command, value string) error {
		_, err := f.module.RecordCarrierAcknowledgement(ctx, api.RecordCarrierAcknowledgement{CommandID: command, TenantID: f.tenant, ActorID: "ops-1", BookingID: "B-1",
			ExpectedRevision: 2, Answer: f.answer(2, api.CarrierReference{Type: api.ReferenceRequestAck, Value: value}), OccurredAt: f.at.Add(2 * time.Hour)})
		return err
	}
	long := strings.Repeat("24595eb0-5cfc-4381-9c3a-", 4) + "cedc" // 100
	if err := ack("ack-101", long+"x"); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("101 characters: %v", err)
	}
	if err := ack("ack-100", long); err != nil {
		t.Fatal(err)
	}
	if b, err := f.module.FindBookingByCarrierReference(ctx, api.FindBookingByCarrierReference{TenantID: f.tenant, CarrierPartyID: "MU", Type: api.ReferenceRequestAck,
		Value: strings.ToUpper(long)}); err != nil || b.BookingID != "B-1" || b.Status != api.StatusAcknowledged {
		t.Fatalf("found by it: %+v %v", b, err)
	}
	for kind, length := range map[string]int{api.ReferenceRequestAck: 101, api.ReferenceBookingNumber: 36, api.ReferenceCoLoad: 36} {
		err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
			_, err := e.Exec(ctx, `INSERT INTO cargo_book.carrier_reference (tenant_id,booking_id,ref_type,value,carrier_party_id,first_step,live)
              SELECT tenant_id, booking_id, $2, repeat('A',$3), carrier_party_id, first_step, true FROM cargo_book.carrier_reference WHERE tenant_id=$1`, f.tenant, kind, length)
			return err
		})
		if sqlState(err) != "23514" {
			t.Errorf("%s of %d characters written past BOOK: %v", kind, length, err)
		}
	}
}

// TestBookingsRaceForOneMAWB confirms eight bookings of one airline with the same MAWB number at once: one
// commits, the others are refused because a live booking holds it.
func TestBookingsRaceForOneMAWB(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	const workers = 8
	for i := range workers {
		f.draft(t, fmt.Sprintf("B-%d", i), fmt.Sprintf("C-%d", i))
	}
	errs := make([]error, workers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, errs[i] = f.module.RecordCarrierConfirmation(ctx, f.confirm(fmt.Sprintf("B-%d", i), "781-12345675", 2))
		}()
	}
	close(start)
	wg.Wait()
	committed, refused := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			committed++
		case errors.Is(err, api.ErrRejected):
			refused++
		}
	}
	if committed != 1 || refused != workers-1 {
		t.Fatalf("%d committed, %d refused: %v", committed, refused, errs)
	}
}

// TestReassignmentsRaceOnOneBooking reassigns one booking to eight consolidations at the same revision: one
// commits, the others conflict, and one allocation stays active.
func TestReassignmentsRaceOnOneBooking(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.draft(t, "B-1", "C-1")
	if _, err := f.module.RecordCarrierConfirmation(ctx, f.confirm("B-1", "781-12345675", 2)); err != nil {
		t.Fatal(err)
	}
	const workers = 8
	errs := make([]error, workers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, errs[i] = f.module.ReassignBookingCapacity(ctx, api.ReassignBookingCapacity{CommandID: fmt.Sprintf("reassign-%d", i), TenantID: f.tenant,
				ActorID: "ops-1", BookingID: "B-1", ExpectedRevision: 3, ConsolidationID: fmt.Sprintf("C-N%d", i), Reason: "consolidation replaced",
				OccurredAt: f.at.Add(3 * time.Hour)})
		}()
	}
	close(start)
	wg.Wait()
	committed, conflicts := 0, 0
	for _, err := range errs {
		switch {
		case err == nil:
			committed++
		case errors.Is(err, api.ErrConflict):
			conflicts++
		}
	}
	if committed != 1 || conflicts != workers-1 {
		t.Fatalf("%d committed, %d conflicts: %v", committed, conflicts, errs)
	}
	var active int
	if err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
		return e.QueryRow(ctx, `SELECT count(*) FROM cargo_book.capacity_allocation a WHERE tenant_id=$1 AND status='ACTIVE'
            AND version_no=(SELECT max(version_no) FROM cargo_book.capacity_allocation x WHERE x.tenant_id=a.tenant_id AND x.booking_id=a.booking_id
              AND x.allocation_no=a.allocation_no)`, f.tenant).Scan(&active)
	}); err != nil || active != 1 {
		t.Fatalf("%d active allocations, %v", active, err)
	}
}

// V2.127 (验收标准 八.6a): one air consolidation, one MAWB, several bookings: two bookings of C-1 share MU's MAWB; a
// booking of another consolidation, or of C-1 to another destination, is refused it (another master contract).
func TestBookingsOfOneConsolidationShareTheMAWB(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	for _, b := range []struct{ id, consolidation string }{{"B-1", "C-1"}, {"B-2", "C-1"}, {"B-3", "C-9"}} {
		f.draft(t, b.id, b.consolidation)
	}
	if _, err := f.module.DraftCarrierBooking(ctx, api.DraftCarrierBooking{CommandID: "draft-B-4", TenantID: f.tenant, ActorID: "ops-1",
		BookingID: "B-4", Kind: api.KindAirConsol, LegalEntityID: "LE", CarrierPartyID: "MU", ConsolidationID: "C-1",
		Request: api.Request{Legs: []api.RequestedLeg{{Loading: unlocode("CNPVG"), Discharge: unlocode("USLAX"), Flight: "MU583",
			DepartureDate: f.etd.Format(time.DateOnly)}}, Capacity: api.Capacity{Pieces: 20, GrossWeight: kernel.Quantity{Unit: "KGM", Amount: 1000}}},
		OccurredAt: f.at}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.module.RecordBookingRequestSent(ctx, api.RecordBookingRequestSent{CommandID: "sent-B-4", TenantID: f.tenant, ActorID: "ops-1",
		BookingID: "B-4", ExpectedRevision: 1, Channel: api.ChannelCarrierPortal, Evidence: f.evidence(1), OccurredAt: f.at.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"B-1", "B-2"} {
		if _, err := f.module.RecordCarrierConfirmation(ctx, f.confirm(id, "781-12345675", 2)); err != nil {
			t.Fatalf("%s of C-1 confirmed under the MAWB: %v", id, err)
		}
	}
	if _, err := f.module.RecordCarrierConfirmation(ctx, f.confirm("B-3", "781-12345675", 2)); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("a booking of another consolidation under C-1's MAWB: %v", err)
	}
	b4 := f.confirm("B-4", "781-12345675", 2)
	b4.Lines[0].Legs[0].Discharge, b4.Lines[0].Legs[0].Flight = unlocode("USLAX"), "MU583"
	if _, err := f.module.RecordCarrierConfirmation(ctx, b4); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("a booking of C-1 to another destination under its MAWB: %v", err)
	}
	// the review of V2.127 (H2, L6; 八.6b 2): the bookings sharing it are shown, and one of them does not move to another
	// consolidation or route on its own, through BOOK or past it
	b1, err := f.module.GetCarrierBooking(ctx, api.GetCarrierBooking{TenantID: f.tenant, BookingID: "B-1"})
	if err != nil || len(b1.MAWBSharedWith) != 1 || b1.MAWBSharedWith[0] != "B-2" {
		t.Fatalf("B-1 shares its MAWB with B-2: %+v %v", b1.MAWBSharedWith, err)
	}
	b2, err := f.module.GetCarrierBooking(ctx, api.GetCarrierBooking{TenantID: f.tenant, BookingID: "B-2"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.module.ReassignBookingCapacity(ctx, api.ReassignBookingCapacity{CommandID: "reassign-B-2", TenantID: f.tenant, ActorID: "ops-1",
		BookingID: "B-2", ExpectedRevision: b2.Revision, ConsolidationID: "C-9", Reason: "space", OccurredAt: f.at.Add(4 * time.Hour)}); !errors.Is(err,
		api.ErrRejected) {
		t.Fatalf("B-2 moved to C-9 with C-1's MAWB: %v", err)
	}
	lax := api.Request{Legs: []api.RequestedLeg{{Loading: unlocode("CNPVG"), Discharge: unlocode("USLAX"), Flight: "MU583",
		DepartureDate: f.etd.Format(time.DateOnly)}}, Capacity: api.Capacity{Pieces: 20, GrossWeight: kernel.Quantity{Unit: "KGM", Amount: 1000}}}
	if _, err = f.module.RequestBookingChange(ctx, api.RequestBookingChange{CommandID: "change-B-2", TenantID: f.tenant, ActorID: "ops-1", BookingID: "B-2",
		ExpectedRevision: b2.Revision, Request: lax, Reason: "to LAX", Channel: api.ChannelCarrierPortal, Evidence: f.evidence(5),
		OccurredAt: f.at.Add(4 * time.Hour)}); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("B-2 asked to LAX with C-1's MAWB: %v", err)
	}
	err = f.within(t, func(ctx context.Context, e bentopg.Executor) error { // a reassignment consistent but for the MAWB
		for _, s := range []string{`UPDATE cargo_book.carrier_booking SET consumer_id='C-9' WHERE tenant_id=$1 AND booking_id='B-2'`,
			`INSERT INTO cargo_book.capacity_allocation (tenant_id,booking_id,allocation_no,version_no,capacity_version,consumer_kind,consumer_id,status,
              reason,written_by,written_at,entered_at) SELECT tenant_id,booking_id,allocation_no,version_no+1,capacity_version,consumer_kind,consumer_id,
              'RELEASED','raw','ops-1',now(),now() FROM cargo_book.capacity_allocation WHERE tenant_id=$1 AND booking_id='B-2' AND status='ACTIVE'`,
			`INSERT INTO cargo_book.capacity_allocation (tenant_id,booking_id,allocation_no,version_no,capacity_version,consumer_kind,consumer_id,status,
              reason,written_by,written_at,entered_at) SELECT b.tenant_id,b.booking_id,(SELECT max(a.allocation_no)+1 FROM cargo_book.capacity_allocation a
              WHERE a.tenant_id=b.tenant_id AND a.booking_id=b.booking_id),1,b.current_capacity_version,'CONSOL','C-9','ACTIVE','raw','ops-1',now(),now()
              FROM cargo_book.carrier_booking b WHERE b.tenant_id=$1 AND b.booking_id='B-2'`} {
			if _, err := e.Exec(ctx, s, f.tenant); err != nil {
				return err
			}
		}
		return nil
	})
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code+" "+pgErr.ConstraintName != "23514 carrier_booking_shared_mawb" {
		t.Fatalf("B-2 moved to C-9 past BOOK: %v", err)
	}
	// V2.129 (八.6b 2): the MAWB is withdrawn from B-2, which then moves to C-9; B-1, alone, keeps it, through BOOK and past it
	withdraw := func(command, booking string, revision int64) error {
		_, err := f.module.WithdrawMAWB(ctx, api.WithdrawMAWB{CommandID: command, TenantID: f.tenant, ActorID: "ops-1", BookingID: booking,
			ExpectedRevision: revision, Reason: "B-2 leaves for C-9", OccurredAt: f.at.Add(4 * time.Hour)})
		return err
	}
	if err = withdraw("withdraw-B-2", "B-2", b2.Revision); err != nil {
		t.Fatal(err)
	}
	b1, err = f.module.GetCarrierBooking(ctx, api.GetCarrierBooking{TenantID: f.tenant, BookingID: "B-1"})
	if err != nil || len(b1.MAWBSharedWith) != 0 {
		t.Fatalf("B-1 holds the MAWB alone: %+v %v", b1.MAWBSharedWith, err)
	}
	if b2, err = f.module.GetCarrierBooking(ctx, api.GetCarrierBooking{TenantID: f.tenant, BookingID: "B-2"}); err != nil || b2.MAWBNumber != "" {
		t.Fatalf("B-2 holds no MAWB: %q %v", b2.MAWBNumber, err)
	}
	if _, err = f.module.ReassignBookingCapacity(ctx, api.ReassignBookingCapacity{CommandID: "reassign-B-2-after", TenantID: f.tenant, ActorID: "ops-1",
		BookingID: "B-2", ExpectedRevision: b2.Revision, ConsolidationID: "C-9", Reason: "space", OccurredAt: f.at.Add(5 * time.Hour)}); err != nil {
		t.Fatalf("B-2, its MAWB withdrawn, moves to C-9: %v", err)
	}
	if err = withdraw("withdraw-B-1", "B-1", b1.Revision); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("B-1's MAWB withdrawn while it holds it alone: %v", err)
	}
	// past BOOK (八.6d 1): B-1's MAWB does not stop being live with no withdrawal, nor by a withdrawal while B-1 holds it alone
	for name, c := range map[string]struct {
		sqls       []string
		constraint string
	}{
		"switched off with no withdrawal": {[]string{`UPDATE cargo_book.carrier_reference SET live=false WHERE tenant_id=$1 AND booking_id='B-1' AND live`},
			"23001 carrier_reference_mawb_kept"},
		"withdrawn alone": {[]string{`INSERT INTO cargo_book.booking_reference_withdrawal (tenant_id,booking_id,withdrawal_no,ref_type,value,reason,
              withdrawn_by,withdrawn_at,entered_at) VALUES ($1,'B-1',1,'MAWB_NUMBER','781-12345675','raw','ops-1',now(),now())`,
			`UPDATE cargo_book.carrier_reference SET live=false WHERE tenant_id=$1 AND booking_id='B-1' AND live`},
			"23514 booking_reference_withdrawal_rules"},
	} {
		err = f.within(t, func(ctx context.Context, e bentopg.Executor) error {
			for _, s := range c.sqls {
				if _, err := e.Exec(ctx, s, f.tenant); err != nil {
					return err
				}
			}
			return nil
		})
		if !errors.As(err, &pgErr) || pgErr.Code+" "+pgErr.ConstraintName != c.constraint {
			t.Fatalf("B-1's MAWB %s, past BOOK: %v", name, err)
		}
	}
	// the review's M3: B-2, its MAWB withdrawn and moved to C-9, is given a new MAWB by the carrier
	b2 = f.get(t, "B-2")
	if _, err = f.module.RecordCarrierChange(ctx, api.RecordCarrierChange{CommandID: "change-B-2-mawb", TenantID: f.tenant, ActorID: "ops-2",
		BookingID: "B-2", ExpectedRevision: b2.Revision, Reason: api.CapacityScheduleChange, Answer: f.answer(6, api.CarrierReference{
			Type: api.ReferenceMAWBNumber, Value: "781-23456786"}), Lines: f.lines(20, f.etd), OccurredAt: f.at.Add(6 * time.Hour)}); err != nil {
		t.Fatalf("a new MAWB for B-2 after the withdrawal: %v", err)
	}
	if b2 = f.get(t, "B-2"); b2.MAWBNumber != "781-23456786" {
		t.Fatalf("B-2 holds its new MAWB: %q", b2.MAWBNumber)
	}
}

// V2.136 (SP-C6; the owner's eighteenth decision; the review of V2.136, H2 and M1): a booking's route in force is the
// route of the request its capacity in force answers. B-1, alone under the MAWB, asks to go to LAX: while it waits, B-2
// (JFK) may not join the MAWB. The carrier refuses: B-2 joins; B-1 may then change on its route in force, not to LAX (a
// rejection, not a database error); a carrier's schedule change is checked against the route in force, not the request
// it refused.
func TestARefusedChangeDoesNotMoveTheBookingsRoute(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	for _, id := range []string{"B-1", "B-2"} {
		f.draft(t, id, "C-1")
	}
	if _, err := f.module.RecordCarrierConfirmation(ctx, f.confirm("B-1", "781-12345675", 2)); err != nil {
		t.Fatal(err)
	}
	request := func(discharge, flight string, pieces int64) api.Request {
		return api.Request{Legs: []api.RequestedLeg{{Loading: unlocode("CNPVG"), Discharge: unlocode(discharge), Flight: flight,
			DepartureDate: f.etd.Format(time.DateOnly)}}, Capacity: api.Capacity{Pieces: pieces, GrossWeight: kernel.Quantity{Unit: "KGM", Amount: pieces * 50}}}
	}
	change := func(command string, r api.Request, hours float64) error {
		_, err := f.module.RequestBookingChange(ctx, api.RequestBookingChange{CommandID: command, TenantID: f.tenant, ActorID: "ops-1", BookingID: "B-1",
			ExpectedRevision: f.get(t, "B-1").Revision, Request: r, Reason: "change", Channel: api.ChannelCarrierPortal, Evidence: f.evidence(hours),
			OccurredAt: f.at.Add(time.Duration(hours * float64(time.Hour)))})
		return err
	}
	if err := change("change-B-1", request("USLAX", "MU583", 20), 3); err != nil {
		t.Fatalf("B-1, alone under the MAWB, asks to go to LAX: %v", err)
	}
	b2 := f.confirm("B-2", "781-12345675", 2)
	b2.OccurredAt = f.at.Add(3 * time.Hour)
	if _, err := f.module.RecordCarrierConfirmation(ctx, b2); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("B-2 joins the MAWB while B-1 waits for the carrier on LAX: %v", err)
	}
	// V2.201: B-1's cancellation asked for and refused answers no change: B-1 waits on LAX again, since that was asked, and B-2
	// still may not join
	if _, err := f.module.RequestBookingCancellation(ctx, api.RequestBookingCancellation{CommandID: "cancel-B-1", TenantID: f.tenant, ActorID: "ops-1", BookingID: "B-1",
		ExpectedRevision: f.get(t, "B-1").Revision, Reason: "not needed", Channel: api.ChannelEmail, Evidence: f.evidence(3.2), OccurredAt: f.at.Add(192 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	refusal := f.answer(3.4)
	refusal.ReasonText = "accepted cargo is not cancelled"
	if _, err := f.module.RecordCancellationRefused(ctx, api.RecordCancellationRefused{CommandID: "cancel-refused-B-1", TenantID: f.tenant, ActorID: "ops-2", BookingID: "B-1",
		ExpectedRevision: f.get(t, "B-1").Revision, Answer: refusal, OccurredAt: f.at.Add(204 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if b := f.get(t, "B-1"); b.Status != api.StatusChangeRequested || !b.AwaitingCarrierSince.Equal(f.at.Add(3*time.Hour)) {
		t.Fatalf("B-1 waits for its change again: %s since %s", b.Status, b.AwaitingCarrierSince)
	}
	for _, c := range []struct {
		before time.Time
		n      int
	}{{f.at.Add(3 * time.Hour), 0}, {f.at.Add(190 * time.Minute), 1}} {
		waiting, err := f.module.ListBookingsAwaitingCarrier(ctx, api.ListBookingsAwaitingCarrier{TenantID: f.tenant, SentBefore: c.before, Limit: 10})
		n := 0
		for _, w := range waiting {
			if w.BookingID == "B-1" {
				n++
			}
		}
		if err != nil || n != c.n {
			t.Fatalf("B-1 among the bookings waiting since before %s: %d, want %d (%v)", c.before, n, c.n, err)
		}
	}
	b2.CommandID, b2.OccurredAt = "confirm-B-2-after-the-refusal", f.at.Add(210*time.Minute)
	if _, err := f.module.RecordCarrierConfirmation(ctx, b2); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("B-2 joins the MAWB while B-1 waits on LAX again: %v", err)
	}
	if _, err := f.module.RecordChangeRefused(ctx, api.RecordChangeRefused{CommandID: "refused-B-1", TenantID: f.tenant, ActorID: "ops-2", BookingID: "B-1",
		ExpectedRevision: f.get(t, "B-1").Revision, Answer: f.answer(4), OccurredAt: f.at.Add(4 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if b := f.get(t, "B-1"); b.RequestInForce.Version != 1 || b.Request.Version != 2 {
		t.Fatalf("B-1's request in force and latest: %d, %d", b.RequestInForce.Version, b.Request.Version)
	}
	b2.CommandID, b2.OccurredAt = "confirm-B-2-again", f.at.Add(5*time.Hour)
	if _, err := f.module.RecordCarrierConfirmation(ctx, b2); err != nil {
		t.Fatalf("B-2 shares the MAWB with B-1, whose change to LAX was refused: %v", err)
	}
	// H2 (a): B-1 changes on its route in force; to LAX it is rejected by BOOK
	if err := change("change-B-1-lax-again", request("USLAX", "MU583", 20), 6); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("B-1 asks LAX again while sharing B-2's MAWB: %v", err)
	}
	// H2 (b): the carrier's own change is checked against the route in force
	carrierChange := func(command string, lines []api.CapacityLine, hours float64) error {
		_, err := f.module.RecordCarrierChange(ctx, api.RecordCarrierChange{CommandID: command, TenantID: f.tenant, ActorID: "ops-2", BookingID: "B-1",
			ExpectedRevision: f.get(t, "B-1").Revision, Reason: api.CapacityScheduleChange, Answer: f.answer(hours), Lines: lines,
			OccurredAt: f.at.Add(time.Duration(hours * float64(time.Hour)))})
		return err
	}
	lax := f.lines(20, f.etd)
	lax[0].Legs[0].Discharge, lax[0].Legs[0].Flight = unlocode("USLAX"), "MU583"
	if err := carrierChange("carrier-lax", lax, 7); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("a carrier's change to the route of the request it refused: %v", err)
	}
	if err := carrierChange("carrier-jfk", f.lines(20, f.etd.Add(24*time.Hour)), 7); err != nil {
		t.Fatalf("a carrier's schedule change on the route in force: %v", err)
	}
	if err := change("change-B-1-jfk", request("USJFK", "MU587", 18), 8); err != nil {
		t.Fatalf("B-1 changes on its route in force while sharing: %v", err)
	}
	// past BOOK (the re-check of V2.136): a leg added to B-1's request in force, and an answer making the refused request the
	// one in force, are refused at commit
	raw := func(stmt string) string {
		t.Helper()
		err := f.within(t, func(ctx context.Context, e bentopg.Executor) error { _, err := e.Exec(ctx, stmt, f.tenant); return err })
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			return pgErr.Code + " " + pgErr.ConstraintName
		}
		if err != nil {
			return err.Error()
		}
		return ""
	}
	if got := raw(`INSERT INTO cargo_book.booking_request_leg (tenant_id,booking_id,version_no,leg_no,loading_code,discharge_code,flight)
        SELECT tenant_id,booking_id,1,2,'USJFK','USLAX','MU999' FROM cargo_book.carrier_booking WHERE tenant_id=$1 AND booking_id='B-1'`); got != "23514 booking_request_leg_with_version" {
		t.Errorf("a leg added to B-1's request in force: %q", got)
	}
	if got := raw(`INSERT INTO cargo_book.carrier_response (tenant_id,booking_id,step_no,kind,answers_request_version,channel,evidence_sha256,
        evidence_storage_id,evidence_media_type,evidence_captured_at,verification_level,carrier_time,recorded_by,recorded_at,entered_at,capacity_version)
        SELECT b.tenant_id,b.booking_id,(SELECT max(s.step_no)+1 FROM (SELECT step_no FROM cargo_book.carrier_response WHERE tenant_id=$1 AND booking_id='B-1'
          UNION ALL SELECT step_no FROM cargo_book.booking_submission WHERE tenant_id=$1 AND booking_id='B-1') s),'CHANGE_CONFIRMED',2,'EMAIL',
          repeat('a',64),'raw','message/rfc822',now(),'OPERATOR_ENTERED_WITH_EVIDENCE',now(),'ops-2',now(),now(),b.current_capacity_version
        FROM cargo_book.carrier_booking b WHERE b.tenant_id=$1 AND b.booking_id='B-1'`); got != "23514 carrier_booking_shared_mawb" {
		t.Errorf("an answer putting B-1's refused LAX request in force: %q", got)
	}
}
