//go:build integration

// Package integration runs EVT against PostgreSQL 16 with a stand-in for what the other contexts hold of a subject.
// The real contexts and EVT together are tested by the composition root.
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

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	evtmodule "go.idp.xyz/idp-cargo/internal/contexts/evt"
	"go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	scope "go.idp.xyz/idp-cargo/internal/foundation/bento"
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

// sources is what the other contexts hold, as the test sets it.
type sources struct {
	shipments map[string]api.ShipmentFacts
	consols   map[string]api.ConsolidationFacts
}

func (s *sources) ShipmentFacts(_ context.Context, _, id string) (api.ShipmentFacts, error) {
	f, ok := s.shipments[id]
	if !ok {
		return api.ShipmentFacts{}, fmt.Errorf("%w: shipment %s", api.ErrNotFound, id)
	}
	return f, nil
}

func (s *sources) ConsolidationFacts(_ context.Context, _, id string) (api.ConsolidationFacts, error) {
	f, ok := s.consols[id]
	if !ok {
		return api.ConsolidationFacts{}, fmt.Errorf("%w: consolidation %s", api.ErrNotFound, id)
	}
	return f, nil
}

type allow struct{ deny string }

func (a allow) AuthorizeEvidenceAction(_ context.Context, _, actor, _, _, _ string) error {
	if actor == a.deny {
		return errors.New("not allowed")
	}
	return nil
}

type fixture struct {
	db     *bentopg.DB
	module *evtmodule.Module
	src    *sources
	tenant string
	at     time.Time // a day ago: business times lie in the past (T1)
}

func (f *fixture) hours(n int) time.Time { return f.at.Add(time.Duration(n) * time.Hour) }

// newFixture is an air shipment SH-1 (port to door, 6 packs) in consolidation C-1 since hour 5, and an ocean shipment
// SH-S (door to port) in C-S.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	at := time.Now().UTC().Add(-24 * time.Hour).Truncate(time.Microsecond)
	f := &fixture{db: testDB(t), at: at, tenant: "cargo-evt-" + time.Now().UTC().Format("20060102T150405.000000000"), src: &sources{}}
	f.src.shipments = map[string]api.ShipmentFacts{
		"SH-1": {ShipmentID: "SH-1", Mode: api.ModeAir, ServiceScope: api.PortToDoor, Packs: 6,
			Attachments: []api.Attachment{{ConsolidationID: "C-1", From: f.hours(5), Loaded: true}},
			Facts: []api.Fact{{Code: api.PlanConfirmed, Classifier: api.Actual, At: f.hours(1), Source: "FUL", Reference: "plan 1", RecordedAt: f.hours(1)},
				{Code: api.Received, Classifier: api.Actual, At: f.hours(3), Source: "PHY", Reference: "L-1 line 1", RecordedAt: f.hours(3), Pieces: 6, TotalPieces: 6}}},
		"SH-S": {ShipmentID: "SH-S", Mode: api.ModeSea, ServiceScope: api.DoorToPort, Packs: 4, Attachments: []api.Attachment{{ConsolidationID: "C-S", From: f.hours(5)}}},
		"SH-R": {ShipmentID: "SH-R", Mode: "RAIL"},
	}
	f.src.consols = map[string]api.ConsolidationFacts{
		"C-1": {ConsolidationID: "C-1", Mode: api.ModeAir, Shipments: []string{"SH-1"}, Facts: []api.Fact{
			{Code: api.Departed, Classifier: api.Actual, At: f.hours(10), Source: "PHY", Reference: "X-1 carrier evidence 1", RecordedAt: f.hours(11),
				Transport: "MU587", Pieces: 6, TotalPieces: 6},
			{Code: api.Arrived, Classifier: api.Estimated, At: f.hours(22), Source: "BOOK", Reference: "BK-1 capacity 1", RecordedAt: f.hours(2), Transport: "MU587"}}},
		"C-S": {ConsolidationID: "C-S", Mode: api.ModeSea, Shipments: []string{"SH-S"}},
	}
	m, err := evtmodule.New(f.db, f.src, allow{deny: "nobody"})
	if err != nil {
		t.Fatal(err)
	}
	f.module = m
	return f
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

func (f *fixture) count(t *testing.T, sql string) int {
	t.Helper()
	var n int
	if err := f.within(t, func(ctx context.Context, e bentopg.Executor) error { return e.QueryRow(ctx, sql, f.tenant).Scan(&n) }); err != nil {
		t.Fatal(err)
	}
	return n
}

func (f *fixture) events(t *testing.T) []string {
	t.Helper()
	var types []string
	if err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
		rows, err := e.Query(ctx, `SELECT event_type FROM bento.outbox WHERE scope=$1 AND source=$2 ORDER BY enqueued_seq`, f.tenant, api.Source)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var kind string
			if err = rows.Scan(&kind); err != nil {
				return err
			}
			types = append(types, kind)
		}
		return rows.Err()
	}); err != nil {
		t.Fatal(err)
	}
	return types
}

// record is a release at the destination of SH-1 as the agent's e-mail reports it, at the hour given, recorded an hour later.
func (f *fixture) record(command, id string, hour int) api.RecordEvidence {
	return api.RecordEvidence{CommandID: command, TenantID: f.tenant, ActorID: "ops-1", EvidenceID: id, SubjectKind: api.SubjectShipment, SubjectID: "SH-1",
		Code: api.DestinationReleased, EventAt: f.hours(hour), Document: api.Document{Source: "destination agent e-mail", Reference: "MAIL-" + id},
		OccurredAt: f.hours(hour + 1)}
}

func (f *fixture) milestone(t *testing.T, shipment, code string) api.Milestone {
	t.Helper()
	v, err := f.module.GetShipmentMilestones(context.Background(), api.GetShipmentMilestones{TenantID: f.tenant, ShipmentID: shipment})
	if err != nil {
		t.Fatalf("milestones of %s: %v", shipment, err)
	}
	for _, m := range v.Milestones {
		if m.Code == code {
			return m
		}
	}
	t.Fatalf("no %s among the milestones of %s", code, shipment)
	return api.Milestone{}
}

func rejected(t *testing.T, name string, err error, words string) {
	t.Helper()
	if !errors.Is(err, api.ErrRejected) || !strings.Contains(err.Error(), words) {
		t.Errorf("%s: %v, want a refusal saying %q", name, err, words)
	}
}

// 验收标准 V2.143, 2, 5, 6, 10: evidence recorded, read in the views, corrected and retracted, with the real commands.
func TestEvidenceOnPostgres(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	if m := f.milestone(t, "SH-1", api.DestinationReleased); m.Status != api.StatusPending || !m.Enterable || m.Derivation != api.Direct {
		t.Fatalf("before anything is recorded: %+v", m)
	}
	r, err := f.module.RecordEvidence(ctx, f.record("rec-1", "E-1", 20))
	if err != nil || r.EvidenceID != "E-1" {
		t.Fatalf("recorded: %+v %v", r, err)
	}
	m := f.milestone(t, "SH-1", api.DestinationReleased)
	if m.Status != api.StatusAchieved || m.Actual == nil || !m.Actual.Equal(f.hours(20)) || len(m.Evidence) != 1 || m.Evidence[0].Origin != api.OriginOperator ||
		m.Evidence[0].EvidenceID != "E-1" || m.Evidence[0].By != "ops-1" || m.Evidence[0].Reference != "MAIL-E-1" || m.Evidence[0].Code != api.DestinationReleased {
		t.Fatalf("the release in the view: %+v", m)
	}
	// the same command again is answered as before; the same fact under another command and id is the evidence recorded first
	if again, err := f.module.RecordEvidence(ctx, f.record("rec-1", "E-1", 20)); err != nil || again != r {
		t.Fatalf("replayed: %+v %v", again, err)
	}
	same := f.record("rec-2", "E-2", 20)
	same.Document.Reference, same.Note = "MAIL-E-1", "entered by the night shift too"
	if dup, err := f.module.RecordEvidence(ctx, same); err != nil || dup.EvidenceID != "E-1" {
		t.Fatalf("the same fact entered again: %+v %v", dup, err)
	}
	if n, ev := f.count(t, `SELECT count(*) FROM cargo_evt.evidence WHERE tenant_id=$1`), f.events(t); n != 1 || !slices.Equal(ev, []string{api.EvidenceRecorded}) {
		t.Fatalf("%d evidence rows, events %v; want 1 and one EvidenceRecorded", n, ev)
	}
	changed := f.record("rec-1", "E-1", 21)
	if _, err = f.module.RecordEvidence(ctx, changed); !errors.Is(err, api.ErrIdempotencyConflict) {
		t.Fatalf("the command id with another payload: %v", err)
	}
	// refusals, each writing nothing
	for name, tc := range map[string]struct {
		change func(*api.RecordEvidence)
		words  string
	}{
		"a milestone another part of the system holds":  {func(c *api.RecordEvidence) { c.Code = api.Departed }, "EVT_MILESTONE_NOT_ENTERABLE"},
		"a pick-up of a shipment that starts at a port": {func(c *api.RecordEvidence) { c.Code = api.PickedUp }, "does not apply"},
		"a shipment of a mode with no template":         {func(c *api.RecordEvidence) { c.SubjectID = "SH-R" }, "EVT_NO_TEMPLATE"},
		"a fact dated after it is recorded":             {func(c *api.RecordEvidence) { c.EventAt = c.OccurredAt.Add(time.Minute) }, "EVT_EVIDENCE_INVALID"},
		"a fact of eight days ago":                      {func(c *api.RecordEvidence) { c.EventAt = time.Now().Add(-8 * 24 * time.Hour) }, "outside the window"},
		"no document":                                   {func(c *api.RecordEvidence) { c.Document = api.Document{} }, "EVT_EVIDENCE_INVALID"},
	} {
		c := f.record("bad-"+name, "E-9", 20)
		tc.change(&c)
		_, err := f.module.RecordEvidence(ctx, c)
		rejected(t, name, err, tc.words)
	}
	unknownSubject := f.record("bad-subject", "E-9", 20)
	unknownSubject.SubjectID = "SH-0"
	if _, err = f.module.RecordEvidence(ctx, unknownSubject); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("a shipment no context knows: %v", err)
	}
	denied := f.record("bad-actor", "E-9", 20)
	denied.ActorID = "nobody"
	if _, err = f.module.RecordEvidence(ctx, denied); !errors.Is(err, api.ErrUnauthorized) {
		t.Errorf("an actor not allowed: %v", err)
	}
	taken := f.record("bad-id", "E-1", 19)
	taken.Document.Reference = "MAIL-OTHER"
	if _, err = f.module.RecordEvidence(ctx, taken); !errors.Is(err, api.ErrConflict) {
		t.Errorf("an evidence id that is taken: %v", err)
	}
	if n := f.count(t, `SELECT count(*) FROM cargo_evt.evidence WHERE tenant_id=$1`); n != 1 {
		t.Fatalf("the refused commands wrote: %d evidence rows", n)
	}

	// corrected: the agent wrote the wrong hour
	fix := api.SupersedeEvidence{CommandID: "fix-1", TenantID: f.tenant, ActorID: "ops-2", EvidenceID: "E-1", NewID: "E-3", Reason: "the agent wrote the wrong hour",
		Correction: &api.Correction{EventAt: f.hours(18), Document: api.Document{Source: "destination agent e-mail", Reference: "MAIL-FIX"}},
		OccurredAt: f.hours(22)}
	if r, err = f.module.SupersedeEvidence(ctx, fix); err != nil || r.EvidenceID != "E-3" {
		t.Fatalf("corrected: %+v %v", r, err)
	}
	if m = f.milestone(t, "SH-1", api.DestinationReleased); !m.Actual.Equal(f.hours(18)) || len(m.Evidence) != 1 || m.Evidence[0].EvidenceID != "E-3" {
		t.Fatalf("the view after the correction: %+v", m)
	}
	list, err := f.module.ListEvidence(ctx, api.ListEvidence{TenantID: f.tenant, SubjectKind: api.SubjectShipment, SubjectID: "SH-1"})
	if err != nil || len(list) != 2 || list[0].EvidenceID != "E-1" || list[0].SupersededBy != "E-3" || list[0].SupersedeReason == "" || list[0].Retracted ||
		list[1].EvidenceID != "E-3" || list[1].SupersededBy != "" || list[1].By != "ops-2" {
		t.Fatalf("everything recorded of SH-1: %+v %v", list, err)
	}
	again := fix
	again.CommandID, again.NewID = "fix-2", "E-4"
	_, err = f.module.SupersedeEvidence(ctx, again)
	rejected(t, "evidence corrected twice", err, "EVT_EVIDENCE_SUPERSEDED")
	// retracted: it was another shipment's
	gone := api.SupersedeEvidence{CommandID: "gone-1", TenantID: f.tenant, ActorID: "ops-2", EvidenceID: "E-3", Reason: "it was another shipment's",
		OccurredAt: f.hours(23)}
	if _, err = f.module.SupersedeEvidence(ctx, gone); err != nil {
		t.Fatalf("retracted: %v", err)
	}
	if m = f.milestone(t, "SH-1", api.DestinationReleased); m.Status != api.StatusPending || len(m.Evidence) != 0 {
		t.Fatalf("the view after the retraction: %+v", m)
	}
	if list, _ = f.module.ListEvidence(ctx, api.ListEvidence{TenantID: f.tenant, SubjectKind: api.SubjectShipment, SubjectID: "SH-1"}); len(list) != 2 ||
		!list[1].Retracted {
		t.Fatalf("the retracted evidence stays readable: %+v", list)
	}
	// the fact first recorded, entered once more, is refused: its correction stands
	once := f.record("rec-3", "E-5", 20)
	once.Document.Reference = "MAIL-E-1"
	_, err = f.module.RecordEvidence(ctx, once)
	rejected(t, "a fact corrected since, entered again", err, "EVT_EVIDENCE_RECORDED_BEFORE")
	missing := gone
	missing.CommandID, missing.EvidenceID = "gone-2", "E-0"
	if _, err = f.module.SupersedeEvidence(ctx, missing); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("evidence that does not exist: %v", err)
	}
	if ev := f.events(t); !slices.Equal(ev, []string{api.EvidenceRecorded, api.EvidenceSuperseded, api.EvidenceSuperseded}) {
		t.Fatalf("events: %v", ev)
	}
}

// 验收标准 V2.143, 2, 3, 4, 7: the views, with what the stand-in holds: the consolidation's departure inherited, the
// two ends by the service scope, evidence recorded for the consolidation read by the house, and a delivery in two parts.
func TestTheViewsOnPostgres(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	v, err := f.module.GetShipmentMilestones(ctx, api.GetShipmentMilestones{TenantID: f.tenant, ShipmentID: "SH-1"})
	if err != nil || v.Template != api.TemplateAirExportConsol || v.ServiceScope != api.PortToDoor || len(v.Milestones) != 20 || v.SubjectKind != api.SubjectShipment {
		t.Fatalf("the air shipment's view: %+v %v", v, err)
	}
	status := map[string]string{}
	for _, m := range v.Milestones {
		status[m.Code] = m.Status
	}
	for code, want := range map[string]string{api.PickedUp: api.StatusNotApplicable, api.PlanConfirmed: api.StatusAchieved, api.Received: api.StatusAchieved,
		api.Departed: api.StatusAchieved, api.Arrived: api.StatusEstimated, api.Delivered: api.StatusPending, api.Screened: api.StatusPending} {
		if status[code] != want {
			t.Errorf("%s is %s, want %s", code, status[code], want)
		}
	}
	if m := f.milestone(t, "SH-1", api.Departed); m.Derivation != api.Inherited || m.Pieces != 6 || len(m.Evidence) != 1 || m.Evidence[0].ConsolidationID != "C-1" ||
		m.Evidence[0].Origin != api.OriginContext || m.Evidence[0].Source != "PHY" {
		t.Errorf("the departure inherited from C-1: %+v", m)
	}
	// a receipt from the flight recorded for the consolidation is the house's too
	rcf := api.RecordEvidence{CommandID: "rcf", TenantID: f.tenant, ActorID: "ops-1", EvidenceID: "E-C1", SubjectKind: api.SubjectConsolidation, SubjectID: "C-1",
		Code: api.ReceivedFromFlight, EventAt: f.hours(21), Document: api.Document{Source: "airline tracking page", Reference: "RCF-1"}, OccurredAt: f.hours(22)}
	if _, err = f.module.RecordEvidence(ctx, rcf); err != nil {
		t.Fatal(err)
	}
	if m := f.milestone(t, "SH-1", api.ReceivedFromFlight); m.Status != api.StatusAchieved || m.Derivation != api.Inherited || m.Evidence[0].ConsolidationID != "C-1" {
		t.Errorf("the receipt from the flight inherited: %+v", m)
	}
	c, err := f.module.GetConsolidationMilestones(ctx, api.GetConsolidationMilestones{TenantID: f.tenant, ConsolidationID: "C-1"})
	if err != nil || len(c.Milestones) != 9 || c.SubjectKind != api.SubjectConsolidation {
		t.Fatalf("the consolidation's view: %+v %v", c, err)
	}
	shipmentOnly := rcf
	shipmentOnly.CommandID, shipmentOnly.EvidenceID, shipmentOnly.Code = "bad-level", "E-C2", api.Delivered
	_, err = f.module.RecordEvidence(ctx, shipmentOnly)
	rejected(t, "a shipment's milestone recorded on a consolidation", err, "recorded on the shipment")
	// a delivery in two parts
	deliver := func(command, id string, hour int, pieces int64) {
		t.Helper()
		if _, err := f.module.RecordEvidence(ctx, api.RecordEvidence{CommandID: command, TenantID: f.tenant, ActorID: "ops-1", EvidenceID: id,
			SubjectKind: api.SubjectShipment, SubjectID: "SH-1", Code: api.Delivered, EventAt: f.hours(hour), Pieces: pieces, TotalPieces: 6,
			Document: api.Document{Source: "POD", Reference: "POD-" + id, SHA256: strings.Repeat("ab", 32)}, OccurredAt: f.hours(hour)}); err != nil {
			t.Fatal(err)
		}
	}
	deliver("pod-1", "E-D1", 22, 4)
	if m := f.milestone(t, "SH-1", api.Delivered); m.Status != api.StatusPartiallyAchieved || m.Pieces != 4 || m.TotalPieces != 6 || m.Evidence[0].DocumentSHA == "" {
		t.Errorf("4 of 6 delivered: %+v", m)
	}
	deliver("pod-2", "E-D2", 23, 2)
	if m := f.milestone(t, "SH-1", api.Delivered); m.Status != api.StatusAchieved || m.Pieces != 6 || !m.Actual.Equal(f.hours(22)) {
		t.Errorf("the other 2 delivered: %+v", m)
	}
	// the ocean shipment that starts at a door and ends at a port
	s, err := f.module.GetShipmentMilestones(ctx, api.GetShipmentMilestones{TenantID: f.tenant, ShipmentID: "SH-S"})
	if err != nil || s.Template != api.TemplateOceanLCLExport || len(s.Milestones) != 21 {
		t.Fatalf("the ocean shipment's view: %+v %v", s, err)
	}
	if a, b := f.milestone(t, "SH-S", api.PickedUp), f.milestone(t, "SH-S", api.Delivered); a.Status != api.StatusPending || !a.Enterable ||
		b.Status != api.StatusNotApplicable || b.Enterable {
		t.Errorf("door to port: picked up %+v, delivered %+v", a, b)
	}
	if _, err = f.module.GetShipmentMilestones(ctx, api.GetShipmentMilestones{TenantID: f.tenant, ShipmentID: "SH-0"}); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("the view of a shipment no context knows: %v", err)
	}
	if _, err = f.module.GetShipmentMilestones(ctx, api.GetShipmentMilestones{TenantID: f.tenant, ShipmentID: "SH-R"}); !errors.Is(err, api.ErrRejected) {
		t.Errorf("the view of a rail shipment: %v", err)
	}
}

// Commands racing: the same document entered by eight people at once is recorded once, and each is answered with that
// evidence, at once or when the command is sent again; evidence corrected by eight people at once is corrected once.
func TestEvidenceRacesOnPostgres(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	const n = 8
	answers := make([]string, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := f.record(fmt.Sprintf("race-%d", i), fmt.Sprintf("E-R%d", i), 20)
			c.Document.Reference = "MAIL-RACE"
			r, err := f.module.RecordEvidence(ctx, c)
			if errors.Is(err, api.ErrConflict) { // recorded by another meanwhile: the same command again is answered with it
				r, err = f.module.RecordEvidence(ctx, c)
			}
			if err != nil {
				answers[i] = "error: " + err.Error()
				return
			}
			answers[i] = r.EvidenceID
		}()
	}
	wg.Wait()
	for _, a := range answers {
		if a != answers[0] || strings.HasPrefix(a, "error") {
			t.Fatalf("the answers of the eight: %v", answers)
		}
	}
	if rows := f.count(t, `SELECT count(*) FROM cargo_evt.evidence WHERE tenant_id=$1`); rows != 1 {
		t.Fatalf("%d evidence rows, want 1", rows)
	}
	first := answers[0]
	outcomes := make([]error, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, outcomes[i] = f.module.SupersedeEvidence(ctx, api.SupersedeEvidence{CommandID: fmt.Sprintf("fix-%d", i), TenantID: f.tenant, ActorID: "ops-2",
				EvidenceID: first, NewID: fmt.Sprintf("E-F%d", i), Reason: "the agent wrote the wrong hour", OccurredAt: f.hours(22),
				Correction: &api.Correction{EventAt: f.hours(18 - i%2), Document: api.Document{Source: "destination agent e-mail", Reference: "MAIL-FIX"}}})
		}()
	}
	wg.Wait()
	done := 0
	for _, err := range outcomes {
		switch {
		case err == nil:
			done++
		case !errors.Is(err, api.ErrRejected) || !strings.Contains(err.Error(), "EVT_EVIDENCE_SUPERSEDED"):
			t.Errorf("a correction that lost: %v", err)
		}
	}
	if rows := f.count(t, `SELECT count(*) FROM cargo_evt.evidence_supersession WHERE tenant_id=$1`); done != 1 || rows != 1 ||
		f.count(t, `SELECT count(*) FROM cargo_evt.evidence WHERE tenant_id=$1`) != 2 {
		t.Fatalf("%d corrections done, %d supersession rows; want one of each and two evidence rows", done, rows)
	}
}

// 验收标准 V2.143, 9: the database's rules, by hand.
func TestTheEvidenceRulesOfTheDatabase(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	if _, err := f.module.RecordEvidence(ctx, f.record("rec-1", "E-1", 20)); err != nil {
		t.Fatal(err)
	}
	evidence := func(id, subject, code, classifier, reference, supersedes string) string {
		return fmt.Sprintf(`INSERT INTO cargo_evt.evidence (tenant_id,evidence_id,subject_kind,subject_id,code,classifier,event_at,document_source,
            document_reference,dedup_key,supersedes,recorded_by,recorded_at,entered_at) VALUES ($1,'%s','SHIPMENT','%s','%s','%s',now() - interval '2 hours',
            'e-mail','%s',encode(sha256('%s'::bytea),'hex'),%s,'raw',now(),now())`, id, subject, code, classifier, reference, id, supersedes)
	}
	supersession := func(id, by, at string) string {
		return fmt.Sprintf(`INSERT INTO cargo_evt.evidence_supersession (tenant_id,evidence_id,new_evidence_id,reason,superseded_by,superseded_at,entered_at)
            VALUES ($1,'%s',%s,'raw','raw',%s,now())`, id, by, at)
	}
	raw := func(statements ...string) string {
		err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
			for _, s := range statements {
				if _, err := e.Exec(ctx, s, f.tenant); err != nil {
					return err
				}
			}
			return nil
		})
		var pg *pgconn.PgError
		if errors.As(err, &pg) {
			return pg.Code + " " + pg.ConstraintName
		}
		if err != nil {
			return err.Error()
		}
		return ""
	}
	good := evidence("E-2", "SH-1", api.DestinationReleased, "ACTUAL", "R-2", "'E-1'")
	for name, tc := range map[string]struct {
		want       string
		statements []string
	}{
		// the application role holds no right to change or delete evidence; behind that, for a role that does, the
		// trigger (the migrator's attempt, below)
		"evidence changed":                               {"42501 ", []string{`UPDATE cargo_evt.evidence SET note='x' WHERE tenant_id=$1`}},
		"evidence deleted":                               {"42501 ", []string{`DELETE FROM cargo_evt.evidence WHERE tenant_id=$1`}},
		"the same fact twice":                            {"23505 evidence_once", []string{evidence("E-2", "SH-1", api.DestinationReleased, "ACTUAL", "R-2", "NULL"), strings.Replace(evidence("E-3", "SH-1", api.DestinationReleased, "ACTUAL", "R-2", "NULL"), "sha256('E-3'", "sha256('E-2'", 1)}},
		"a correction with no supersession":              {"23514 evidence_correction", []string{good}},
		"a supersession naming evidence that names none": {"23514 evidence_correction", []string{evidence("E-2", "SH-1", api.DestinationReleased, "ACTUAL", "R-2", "NULL"), supersession("E-1", "'E-2'", "now()")}},
		"a correction of another milestone":              {"23514 evidence_correction", []string{evidence("E-2", "SH-1", api.ArrivalNotified, "ACTUAL", "R-2", "'E-1'"), supersession("E-1", "'E-2'", "now()")}},
		"a correction of another subject":                {"23514 evidence_correction", []string{evidence("E-2", "SH-S", api.DestinationReleased, "ACTUAL", "R-2", "'E-1'"), supersession("E-1", "'E-2'", "now()")}},
		"a correction as an estimate":                    {"23514 evidence_correction", []string{evidence("E-2", "SH-1", api.DestinationReleased, "ESTIMATED", "R-2", "'E-1'"), supersession("E-1", "'E-2'", "now()")}},
		"a supersession dated before the evidence":       {"23514 evidence_supersession_time", []string{supersession("E-1", "NULL", "now() - interval '3 days'")}},
		"a supersession of evidence that is not there":   {"23503 evidence_supersession_of", []string{supersession("E-0", "NULL", "now()")}},
		"evidence that supersedes itself":                {"23514 evidence_supersedes_another", []string{evidence("E-2", "SH-1", api.DestinationReleased, "ACTUAL", "R-2", "'E-2'")}},
		"a fact that happened, dated after its record":   {"23514 evidence_actual_not_ahead", []string{strings.Replace(evidence("E-2", "SH-1", api.Collected, "ACTUAL", "R-2", "NULL"), "now() - interval '2 hours'", "now() + interval '2 hours'", 1)}},
		"pieces with no total": {"23514 evidence_pieces", []string{strings.Replace(strings.Replace(evidence("E-2", "SH-1", api.Delivered, "ACTUAL", "R-2", "NULL"),
			"dedup_key,supersedes", "dedup_key,pieces,supersedes", 1), ",'hex'),NULL", ",'hex'),2,NULL", 1)}},
	} {
		if got := raw(tc.statements...); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
	// as EVT writes a correction, by hand: accepted; then nothing supersedes E-1 again, and a second correction of it is refused
	if got := raw(good, supersession("E-1", "'E-2'", "now()")); got != "" {
		t.Fatalf("a correction with its supersession: %q", got)
	}
	if got := raw(supersession("E-1", "NULL", "now()")); got != "23505 evidence_supersession_pkey" {
		t.Errorf("evidence superseded twice: %q", got)
	}
	if got := raw(evidence("E-4", "SH-1", api.DestinationReleased, "ACTUAL", "R-4", "'E-1'")); got != "23505 evidence_corrects_once" {
		t.Errorf("evidence corrected twice: %q", got)
	}
	if got := raw(`UPDATE cargo_evt.evidence_supersession SET reason='x' WHERE tenant_id=$1`); got != "42501 " {
		t.Errorf("a supersession changed by the application role: %q", got)
	}
	// the migrator, which holds every right on the tables: the rows are immutable all the same
	if dsn := os.Getenv("IDP_CARGO_MIGRATOR_DSN"); dsn != "" {
		conn, err := pgx.Connect(ctx, dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close(ctx)
		for _, change := range []string{`UPDATE cargo_evt.evidence SET note='x' WHERE tenant_id=$1`, `DELETE FROM cargo_evt.evidence WHERE tenant_id=$1`,
			`UPDATE cargo_evt.evidence_supersession SET reason='x' WHERE tenant_id=$1`, `DELETE FROM cargo_evt.evidence_supersession WHERE tenant_id=$1`} {
			tx, err := conn.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = tx.Exec(ctx, `SELECT set_config('app.tenant_id',$1,true)`, f.tenant); err == nil {
				_, err = tx.Exec(ctx, change, f.tenant)
			}
			_ = tx.Rollback(ctx)
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.ConstraintName != "evidence_immutable" {
				t.Errorf("the migrator's %q: %v, want evidence_immutable", change[:40], err)
			}
		}
	}
	// another tenant sees none of it
	other := *f
	other.tenant = f.tenant + "-other"
	if n := other.count(t, `SELECT count(*) FROM cargo_evt.evidence WHERE $1 <> ''`); n != 0 {
		t.Errorf("another tenant reads %d evidence rows", n)
	}
}
