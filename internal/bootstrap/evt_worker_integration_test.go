//go:build integration

package bootstrap

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-bento-go/eventing"
	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
)

// outboxOf reads a tenant's events from Bento's outbox, in the order they were enqueued.
func outboxOf(t *testing.T, p *Platform, tenant string) []eventing.Envelope {
	t.Helper()
	db, err := p.newDB()
	if err != nil {
		t.Fatal(err)
	}
	q, err := db.ReadExecutor(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	rows, err := q.Query(context.Background(), `SELECT event_id, source, event_type, scope, subject, payload FROM bento.outbox WHERE scope = $1
        ORDER BY enqueued_seq`, tenant)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []eventing.Envelope
	for rows.Next() {
		var e eventing.Envelope
		var id, typ string
		if err = rows.Scan(&id, &e.Source, &typ, &e.Scope, &e.Subject, &e.Payload); err != nil {
			t.Fatal(err)
		}
		e.ID, e.Type = eventing.EventID(id), eventing.EventType(typ)
		out = append(out, e)
	}
	return out
}

// 验收标准 V2.145 2 (V2.146): the worker refreshes the cases of what each module's event names, once per event, and
// checks the subjects events named on its schedule at its clock, until they are done.
func TestTheWorkerRefreshesTheCasesOfEvents(t *testing.T) {
	ctx := context.Background()
	p := openPlatform(t)
	cfg := APIConfig{TokenKey: []byte("api-test-key-of-thirty-two-bytes!!"), TokenIssuer: "idp-cargo-test", TokenAudience: "idp-cargo-api",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), MarginFloorBP: 2000}
	h, err := p.API(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	tenant := uniqueTenant("worker-")
	var out strings.Builder
	w := &Walk{Base: srv.URL, Tenant: tenant, At: time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Second), Out: &out, Keys: "worker-",
		Mint: func(person string, roles []string) (string, error) {
			perms, err := RolePermissions(roles, nil)
			if err != nil {
				return "", err
			}
			return MintDevToken(cfg, tenant, person, perms, 24*time.Hour)
		}}
	// an offload's handling limit of a minute, then the first day: 2 of HA1's cartons offloaded
	w.post(w.as("lee", "ops-supervisor"), "/v1/evt-settings-changes", "", M{"change_id": "LIMIT", "reason": "the operators' agreed limit",
		"entries": []M{{"scope_kind": "TENANT", "key": evtapi.SettingLimitOffload, "value": evtapi.SettingWithin, "param": 1}}})
	w.airWorld(true, airHouses[:2]...)
	// a consolidation made and cancelled the same day
	ops := w.as("otto", "ops")
	departs := w.departs().Format(time.RFC3339)
	w.post(ops, "/v1/consolidations", "", M{"consolidation_id": "C-X", "mode": "AIR", "kind": "AIR_CONSOL", "operating_legal_entity_id": "LE",
		"origin": iataAt("PVG"), "destination": iataAt("JFK"), "planned_departure": departs, "house_cut_off": departs, "occurred_at": w.hours(12)})
	w.post(ops, "/v1/consolidations/C-X/cancel", "GET /v1/consolidations/C-X", M{"reason": "booked twice", "occurred_at": w.hours(12)})
	w.dayOne()
	if err := w.Done(); err != nil {
		t.Log(out.String())
		t.Fatal(err)
	}

	worker, err := p.CaseWorker(slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	worker.now = func() time.Time { return now }
	events := outboxOf(t, p, tenant)
	if len(events) < 20 {
		t.Fatalf("the walk's events: %d", len(events))
	}
	// a worker that serves another tenant alone (V2.147, the trial's) passes this tenant's events over: nothing recorded,
	// no case
	elsewhere, err := p.CaseWorker(slog.New(slog.NewTextHandler(io.Discard, nil)), "trial-elsewhere")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if err := elsewhere.Publish(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	if done, err := worker.evt.EventRefreshed(ctx, evtapi.EventRefreshed{TenantID: tenant, EventID: string(events[len(events)-1].ID)}); err != nil || done {
		t.Fatalf("another tenant's worker recorded an event: %v %v", done, err)
	}
	if k, err := worker.evt.ListExceptionCases(ctx, evtapi.ListExceptionCases{TenantID: tenant, ConsolidationID: "C-A1", All: true}); err != nil || len(k) != 0 {
		t.Fatalf("another tenant's worker refreshed: %+v %v", k, err)
	}
	for _, e := range events {
		if err := worker.Publish(ctx, e); err != nil {
			t.Fatalf("event %s %s: %v", e.Source, e.Type, err)
		}
	}
	cases, err := worker.evt.ListExceptionCases(ctx, evtapi.ListExceptionCases{TenantID: tenant, ConsolidationID: "C-A1", All: true})
	if err != nil || len(cases) != 1 || cases[0].Kind != evtapi.CaseOffload || cases[0].Events[0].Actor != WorkerActor || cases[0].DueAt == nil {
		t.Fatalf("the offload's case, opened by the worker on the events: %+v %v", cases, err)
	}
	offload := cases[0]
	db, err := p.newDB()
	if err != nil {
		t.Fatal(err)
	}
	count := func(sql string) int { // in the tenant's transaction: the records are under its row security
		var n int
		if err := (bento.TenantTransactor{DB: db, Tenant: tenant, Snapshot: true}).WithinTransaction(ctx, func(txCtx context.Context) error {
			q, err := db.ReadExecutor(txCtx)
			if err != nil {
				return err
			}
			return q.QueryRow(txCtx, sql, tenant).Scan(&n)
		}); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return n
	}
	records := `SELECT count(*) FROM cargo_evt.event_refreshed WHERE tenant_id = $1`
	if n := count(`SELECT count(*) FROM cargo_evt.check_tenant WHERE tenant_id = $1`); n != 1 {
		t.Fatalf("the tenant checked: %d", n)
	}
	first := count(records)
	// BOOK's confirmation names no consolidation in its payload: its booking's is read (the review of V2.146, M3)
	if n := count(`SELECT count(*) FROM cargo_evt.event_refreshed WHERE tenant_id = $1 AND source = 'idp-cargo.book' AND event_type = 'BookingConfirmed.v1'
        AND subject_kind = 'CONSOLIDATION' AND subject_id = 'C-A1'`); n != 1 {
		t.Fatalf("BK-1's confirmation refreshed C-A1: %d", n)
	}
	watched, err := worker.evt.ListWatchedSubjects(ctx, evtapi.ListWatchedSubjects{TenantID: tenant})
	if err != nil || len(watched) == 0 {
		t.Fatalf("the subjects watched: %+v %v", watched, err)
	}
	// the same events delivered again: none refreshed again (the case is as it was, nothing recorded twice)
	for _, e := range events {
		subjects, booking := casesOf(e) // a booking's events are recorded for its consolidation, which every booking here has
		if done, err := worker.evt.EventRefreshed(ctx, evtapi.EventRefreshed{TenantID: tenant, EventID: string(e.ID)}); err != nil ||
			done != (len(subjects) > 0 || booking != "") {
			t.Fatalf("event %s %s recorded: %v %v", e.Source, e.Type, done, err)
		}
	}
	worker.now = func() time.Time { return now.Add(time.Hour) } // a refresh would be dated an hour on
	for _, e := range events {
		if err := worker.Publish(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	if again, _ := worker.evt.ListExceptionCases(ctx, evtapi.ListExceptionCases{TenantID: tenant, ConsolidationID: "C-A1", All: true}); len(again) != 1 ||
		again[0].Revision != offload.Revision || count(records) != first || first == 0 {
		t.Fatalf("an event delivered twice refreshed again: %+v, %d records after %d", again, count(records), first)
	}

	// another tenant's worker sweeps none of this tenant's subjects: none done, the case not marked
	elsewhere.now = func() time.Time { return now.Add(2 * time.Minute) }
	if err := elsewhere.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if n := count(`SELECT count(*) FROM cargo_evt.subject_done WHERE tenant_id = $1`); n != 0 {
		t.Fatalf("another tenant's worker swept: %d done", n)
	}
	if k, _ := worker.evt.ListExceptionCases(ctx, evtapi.ListExceptionCases{TenantID: tenant, ConsolidationID: "C-A1", All: true}); len(k) != 1 || k[0].DuePassed {
		t.Fatalf("another tenant's worker marked the case: %+v", k)
	}

	// the schedule, two minutes on: the offload's case past its limit is marked; C-A1 is not done (its pieces fly
	// tomorrow), so it stays watched
	worker.now = func() time.Time { return now.Add(2 * time.Minute) }
	if err := worker.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if k, _ := worker.evt.ListExceptionCases(ctx, evtapi.ListExceptionCases{TenantID: tenant, ConsolidationID: "C-A1", All: true}); len(k) != 1 ||
		!k[0].DuePassed || k[0].Events[len(k[0].Events)-1].Kind != evtapi.EventDuePassed || k[0].Events[len(k[0].Events)-1].Actor != WorkerActor {
		t.Fatalf("marked past its limit on the schedule: %+v", k)
	}
	// C-X, cancelled, is done; the others are not
	after, _ := worker.evt.ListWatchedSubjects(ctx, evtapi.ListWatchedSubjects{TenantID: tenant})
	if len(after) != len(watched)-1 || slices.Contains(after, evtapi.WatchedSubject{Kind: evtapi.SubjectConsolidation, ID: "C-X"}) ||
		!slices.Contains(watched, evtapi.WatchedSubject{Kind: evtapi.SubjectConsolidation, ID: "C-X"}) {
		t.Fatalf("the cancelled consolidation done, the others watched: %+v after %+v", after, watched)
	}
	watched = after

	// a subject that no longer is: the event refreshes nothing, the schedule finds it done and stops checking it
	gone := eventing.Envelope{ID: "worker-gone-1", Source: "idp-cargo.phy", Type: "ConsolidationCreated.v1", Scope: tenant,
		Payload: []byte(`{"consolidation_id":"C-NONE"}`)}
	if err := worker.Publish(ctx, gone); err != nil {
		t.Fatal(err)
	}
	if list, _ := worker.evt.ListWatchedSubjects(ctx, evtapi.ListWatchedSubjects{TenantID: tenant}); len(list) != len(watched)+1 {
		t.Fatalf("watched: %+v", list)
	}
	worker.now = func() time.Time { return now.Add(3 * time.Minute) }
	if err := worker.Sweep(ctx); err != nil {
		t.Fatal(err)
	}
	if list, _ := worker.evt.ListWatchedSubjects(ctx, evtapi.ListWatchedSubjects{TenantID: tenant}); len(list) != len(watched) {
		t.Fatalf("a subject gone is done: %+v", list)
	}
	tenants, err := worker.evt.ListCheckTenants(ctx)
	if err != nil || !strings.Contains(strings.Join(tenants, " "), tenant) {
		t.Fatalf("the tenants checked: %v %v", tenants, err)
	}
}
