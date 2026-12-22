//go:build integration

package integration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	evt "go.idp.xyz/idp-cargo/internal/contexts/evt/internal/domain"
)

// The exception cases of V2.144 on PostgreSQL: the platform's reconciliation and a person's handling, with the real
// commands; the database's rules by hand; races; and the domain and the database judging the same events alike.

func offloadTrigger(active bool) api.Trigger {
	return api.Trigger{Key: "PHY:X-1:1", Kind: api.CaseOffload, Severity: api.SeverityHigh, Role: "ops", SubjectKind: api.SubjectConsolidation,
		SubjectID: "C-1", ConsolidationID: "C-1", Shipments: []string{"SH-1"}, Why: "the airline carried 8 of 10 pieces", Since: time.Now().Add(-20 * time.Hour),
		Where: "POST /v1/load-executions/X-1/discrepancies/1/resolve", Active: active, Resolution: map[bool]string{false: "the offloaded pieces departed"}[active]}
}

func changeTrigger(severity string) api.Trigger {
	return api.Trigger{Key: "BOOK:BK-1:2", Kind: api.CaseCapacityChange, Severity: severity, Role: "ops", SubjectKind: api.SubjectConsolidation,
		SubjectID: "C-1", ConsolidationID: "C-1", Shipments: []string{"SH-1"}, Why: "the carrier delayed MU587 a day", Since: time.Now().Add(-10 * time.Hour),
		Where: "GET /v1/consolidations/C-1/workbench", Active: true}
}

func (f *fixture) reconcile(t *testing.T, scopeKind, scopeID string, triggers ...api.Trigger) api.Reconciled {
	t.Helper()
	out, err := f.module.ReconcileCases(context.Background(), api.ReconcileCases{TenantID: f.tenant, ActorID: "platform", ScopeKind: scopeKind, ScopeID: scopeID,
		Triggers: triggers, OccurredAt: f.hours(21)})
	if err != nil {
		t.Fatalf("reconcile %s %s: %v", scopeKind, scopeID, err)
	}
	return out
}

func (f *fixture) caseOf(t *testing.T, id string) api.ExceptionCase {
	t.Helper()
	k, err := f.module.GetExceptionCase(context.Background(), api.GetExceptionCase{TenantID: f.tenant, CaseID: id})
	if err != nil {
		t.Fatalf("case %s: %v", id, err)
	}
	return k
}

// 验收标准 V2.144, 1 and 2.
func TestExceptionCasesOnPostgres(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	r := f.reconcile(t, api.SubjectConsolidation, "C-1", offloadTrigger(true), changeTrigger(api.SeverityMedium),
		api.Trigger{Key: "EVT:CONSOLIDATION:C-1:ARRIVED:x", Kind: api.CaseEvidenceConflict, Active: false, Resolution: "agree"})
	if len(r.Opened) != 2 || len(r.Resolved) != 0 {
		t.Fatalf("the first reconciliation: %+v", r)
	}
	offload, change := r.Opened[0], r.Opened[1]
	if f.caseOf(t, offload).Kind != api.CaseOffload {
		offload, change = change, offload
	}
	k := f.caseOf(t, offload)
	if k.Status != api.CasePending || k.Severity != api.SeverityHigh || k.Revision != 1 || k.Events[0].Kind != api.EventOpened || k.Events[0].Actor != "platform" ||
		k.ConsolidationID != "C-1" || !slices.Equal(k.Shipments, []string{"SH-1"}) || k.ClosedAt != nil {
		t.Fatalf("the offload case: %+v", k)
	}
	// the same triggers again: nothing to do
	if again := f.reconcile(t, api.SubjectConsolidation, "C-1", offloadTrigger(true), changeTrigger(api.SeverityMedium)); len(again.Opened)+len(again.Raised)+len(again.Resolved) != 0 {
		t.Fatalf("the same triggers again: %+v", again)
	}
	list, err := f.module.ListExceptionCases(ctx, api.ListExceptionCases{TenantID: f.tenant, ConsolidationID: "C-1"})
	if err != nil || len(list) != 2 {
		t.Fatalf("the open cases of C-1: %d %v", len(list), err)
	}
	if list, _ = f.module.ListExceptionCases(ctx, api.ListExceptionCases{TenantID: f.tenant, ShipmentID: "SH-1", Role: "warehouse"}); len(list) != 0 {
		t.Fatalf("the warehouse's cases of SH-1: %d", len(list))
	}

	// otto takes it, notes, assigns it to mia; lee takes it from mia
	take := api.TakeCase{CommandID: "take-1", TenantID: f.tenant, ActorID: "otto", CaseID: offload, ExpectedRevision: 1, OccurredAt: f.hours(22)}
	receipt, err := f.module.TakeCase(ctx, take)
	if err != nil || receipt.NewRevision != 2 || receipt.CaseID != offload {
		t.Fatalf("taken: %+v %v", receipt, err)
	}
	if again, err := f.module.TakeCase(ctx, take); err != nil || again != receipt {
		t.Fatalf("the same command again: %+v %v", again, err)
	}
	changed := take
	changed.Reason = "something else"
	if _, err = f.module.TakeCase(ctx, changed); !errors.Is(err, api.ErrIdempotencyConflict) {
		t.Fatalf("the command id with another payload: %v", err)
	}
	cancelSameID := api.CancelCase{CommandID: "take-1", TenantID: f.tenant, ActorID: "otto", CaseID: offload, ExpectedRevision: 1, OccurredAt: f.hours(22)}
	if _, err = f.module.CancelCase(ctx, cancelSameID); !errors.Is(err, api.ErrIdempotencyConflict) {
		t.Fatalf("the command id of a take, for a cancellation: %v", err)
	}
	stale := api.NoteCase{CommandID: "note-0", TenantID: f.tenant, ActorID: "otto", CaseID: offload, ExpectedRevision: 1, Note: "x", OccurredAt: f.hours(22)}
	if _, err = f.module.NoteCase(ctx, stale); !errors.Is(err, api.ErrConflict) {
		t.Fatalf("a note at a revision read before the take: %v", err)
	}
	steps := []func(rev int64) error{
		func(rev int64) error {
			_, err := f.module.NoteCase(ctx, api.NoteCase{CommandID: "note-1", TenantID: f.tenant, ActorID: "otto", CaseID: offload, ExpectedRevision: rev,
				Note: "asked the airline for the next flight", OccurredAt: f.hours(23)})
			return err
		},
		func(rev int64) error {
			_, err := f.module.AssignCase(ctx, api.AssignCase{CommandID: "assign-1", TenantID: f.tenant, ActorID: "otto", CaseID: offload, ExpectedRevision: rev,
				Assignee: "mia", Reason: "mia books the next flight", OccurredAt: f.hours(23)})
			return err
		},
		func(rev int64) error {
			_, err := f.module.TakeCase(ctx, api.TakeCase{CommandID: "take-2", TenantID: f.tenant, ActorID: "lee", CaseID: offload, ExpectedRevision: rev,
				Reason: "mia is away today", OccurredAt: f.hours(24)})
			return err
		},
	}
	for i, step := range steps {
		if err := step(int64(i + 2)); err != nil {
			t.Fatalf("step %d: %v", i+1, err)
		}
	}
	for name, tc := range map[string]struct {
		call  func() error
		words string
	}{
		"taken from lee without a reason": {func() error {
			_, err := f.module.TakeCase(ctx, api.TakeCase{CommandID: "bad-1", TenantID: f.tenant, ActorID: "otto", CaseID: offload, ExpectedRevision: 5, OccurredAt: f.hours(24)})
			return err
		}, "EVT_CASE_CHANGE_REFUSED"},
		"assigned without a reason": {func() error {
			_, err := f.module.AssignCase(ctx, api.AssignCase{CommandID: "bad-2", TenantID: f.tenant, ActorID: "lee", CaseID: offload, ExpectedRevision: 5, Assignee: "otto",
				OccurredAt: f.hours(24)})
			return err
		}, "EVT_CASE_CHANGE_REFUSED"},
		"cancelled without a reason": {func() error {
			_, err := f.module.CancelCase(ctx, api.CancelCase{CommandID: "bad-3", TenantID: f.tenant, ActorID: "lee", CaseID: offload, ExpectedRevision: 5, Reason: " ",
				OccurredAt: f.hours(24)})
			return err
		}, "EVT_CASE_CHANGE_REFUSED"},
		"a case of eight days ago": {func() error {
			_, err := f.module.NoteCase(ctx, api.NoteCase{CommandID: "bad-5", TenantID: f.tenant, ActorID: "lee", CaseID: offload, ExpectedRevision: 5, Note: "x",
				OccurredAt: time.Now().Add(-8 * 24 * time.Hour)})
			return err
		}, "outside the window"},
	} {
		rejected(t, name, tc.call(), tc.words)
	}
	if _, err = f.module.NoteCase(ctx, api.NoteCase{CommandID: "bad-6", TenantID: f.tenant, ActorID: "lee", CaseID: "EC-0000", ExpectedRevision: 1, Note: "x",
		OccurredAt: f.hours(24)}); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("a case that does not exist: %v", err)
	}
	if _, err = f.module.NoteCase(ctx, api.NoteCase{CommandID: "bad-7", TenantID: f.tenant, ActorID: "nobody", CaseID: offload, ExpectedRevision: 5, Note: "x",
		OccurredAt: f.hours(24)}); !errors.Is(err, api.ErrUnauthorized) {
		t.Errorf("an actor not allowed: %v", err)
	}
	if k = f.caseOf(t, offload); k.Status != api.CaseInProgress || k.Assignee != "lee" || k.Revision != 5 {
		t.Fatalf("held by lee: %+v", k)
	}

	// the carrier's change now exceeds a customer's window: raised; the pieces departed: the offload case resolved
	r = f.reconcile(t, api.SubjectConsolidation, "C-1", offloadTrigger(false), changeTrigger(api.SeverityHigh))
	if !slices.Equal(r.Resolved, []string{offload}) || !slices.Equal(r.Raised, []string{change}) {
		t.Fatalf("raised and resolved: %+v", r)
	}
	if k = f.caseOf(t, offload); k.Status != api.CaseResolved || k.ClosedAt == nil || k.Events[5].Reason != "the offloaded pieces departed" || k.Assignee != "lee" {
		t.Fatalf("resolved: %+v", k)
	}
	if c := f.caseOf(t, change); c.Severity != api.SeverityHigh || c.Events[1].Kind != api.EventSeverityRaised {
		t.Fatalf("raised: %+v", c)
	}
	// a resolved case's trigger still resolved changes nothing, and a severity is not lowered (a resolved case's trigger
	// active again is its next occurrence: TestTheNextOccurrence)
	if again := f.reconcile(t, api.SubjectConsolidation, "C-1", offloadTrigger(false), changeTrigger(api.SeverityMedium)); len(again.Opened)+len(again.Raised)+len(again.Resolved) != 0 {
		t.Fatalf("a closed case's trigger again: %+v", again)
	}
	// the change cancelled: raised in error; then a reconciliation of C-1 that no longer finds anything resolves nothing closed
	// a note dated before the case's last event (a clock behind the refresh's) is recorded at that event's time
	if _, err = f.module.NoteCase(ctx, api.NoteCase{CommandID: "note-behind", TenantID: f.tenant, ActorID: "otto", CaseID: change, ExpectedRevision: 2,
		Note: "the carrier is asked to withdraw it", OccurredAt: f.hours(20)}); err != nil {
		t.Fatalf("a note dated before the raise: %v", err)
	}
	if c := f.caseOf(t, change); !c.Events[2].At.Equal(c.Events[1].At) {
		t.Fatalf("dated at the raise: %+v", c.Events)
	}
	if _, err = f.module.CancelCase(ctx, api.CancelCase{CommandID: "cancel-1", TenantID: f.tenant, ActorID: "otto", CaseID: change, ExpectedRevision: 3,
		Reason: "the carrier withdrew the change the same hour", OccurredAt: f.hours(24)}); err != nil {
		t.Fatal(err)
	}
	// a case whose occurrence is no longer found in its scope is resolved as such
	conflict := api.Trigger{Key: "EVT:SHIPMENT:SH-9:DELIVERED:abc", Kind: api.CaseEvidenceConflict, Severity: api.SeverityLow, Role: "ops", SubjectKind: api.SubjectShipment,
		SubjectID: "SH-9", Why: "two sources disagree on DELIVERED", Where: "GET /v1/shipments/SH-9/milestones", Since: time.Now().Add(-time.Hour), Active: true}
	opened := f.reconcile(t, api.SubjectShipment, "SH-9", conflict).Opened
	gone := f.reconcile(t, api.SubjectShipment, "SH-9")
	if len(opened) != 1 || !slices.Equal(gone.Resolved, opened) || f.caseOf(t, opened[0]).Events[1].Reason != "the sources agree, or the evidence that disagreed was corrected or retracted" {
		t.Fatalf("no longer found: %+v %+v", opened, gone)
	}
	if list, _ = f.module.ListExceptionCases(ctx, api.ListExceptionCases{TenantID: f.tenant, All: true}); len(list) != 3 {
		t.Fatalf("all the cases: %d", len(list))
	}
	if list, _ = f.module.ListExceptionCases(ctx, api.ListExceptionCases{TenantID: f.tenant}); len(list) != 0 {
		t.Fatalf("open cases left: %+v", list)
	}
	var kinds []string
	for _, e := range f.events(t) {
		if strings.HasPrefix(e, "ExceptionCase") {
			kinds = append(kinds, strings.TrimSuffix(strings.TrimPrefix(e, "ExceptionCase"), ".v1"))
		}
	}
	if fmt.Sprint(kinds) != "[Opened Opened Changed Changed Changed Changed Closed Changed Changed Closed Opened Closed]" {
		t.Fatalf("the cases' events in the Outbox: %v", kinds)
	}
}

// Two people take a case read at the same revision: one holds it, the other is told it changed. A reconciliation that
// races a person's change of a case is run again and does what is left.
func TestExceptionCaseRaces(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	id := f.reconcile(t, api.SubjectConsolidation, "C-1", offloadTrigger(true)).Opened[0]
	const n = 6
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = f.module.TakeCase(ctx, api.TakeCase{CommandID: fmt.Sprintf("take-%d", i), TenantID: f.tenant, ActorID: fmt.Sprintf("ops-%d", i), CaseID: id,
				ExpectedRevision: 1, OccurredAt: f.hours(22)})
		}()
	}
	wg.Wait()
	won := 0
	for _, err := range errs {
		switch {
		case err == nil:
			won++
		case !errors.Is(err, api.ErrConflict):
			t.Errorf("a take that lost: %v", err)
		}
	}
	if k := f.caseOf(t, id); won != 1 || k.Revision != 2 {
		t.Fatalf("%d takes won, revision %d", won, k.Revision)
	}
	for i := range n {
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, _ = f.module.NoteCase(ctx, api.NoteCase{CommandID: fmt.Sprintf("note-%d", i), TenantID: f.tenant, ActorID: "ops-x", CaseID: id,
				ExpectedRevision: int64(2 + i), Note: "a note", OccurredAt: f.hours(23)})
		}()
		go func() {
			defer wg.Done()
			if _, err := f.module.ReconcileCases(ctx, api.ReconcileCases{TenantID: f.tenant, ActorID: "platform", ScopeKind: api.SubjectConsolidation,
				ScopeID: "C-1", Triggers: []api.Trigger{offloadTrigger(i < n-1)}, OccurredAt: f.hours(21)}); err != nil {
				t.Errorf("a reconciliation: %v", err)
			}
		}()
	}
	wg.Wait()
	if k := f.caseOf(t, id); k.Status != api.CaseResolved {
		t.Fatalf("resolved by the last reconciliation, whatever came between: %+v", k)
	}
	// the same, dated now on both sides (the review's H4): people's notes and a refresh that resolves, at once; and a
	// person's clock two minutes ahead of the server
	trigger := offloadTrigger(true)
	trigger.Key = "PHY:X-2:1"
	now := func() time.Time { return time.Now() }
	opened, err := f.module.ReconcileCases(ctx, api.ReconcileCases{TenantID: f.tenant, ActorID: "platform", ScopeKind: api.SubjectConsolidation, ScopeID: "C-1",
		Triggers: []api.Trigger{offloadTrigger(false), trigger}, OccurredAt: now()})
	if err != nil || len(opened.Opened) != 1 {
		t.Fatalf("opened now: %+v %v", opened, err)
	}
	second := opened.Opened[0]
	ahead := api.TakeCase{CommandID: "take-ahead", TenantID: f.tenant, ActorID: "ops-a", CaseID: second, ExpectedRevision: 1, OccurredAt: now().Add(2 * time.Minute)}
	if _, err := f.module.TakeCase(ctx, ahead); err != nil {
		t.Fatalf("a take dated two minutes ahead: %v", err)
	}
	for i := range n {
		wg.Add(2)
		go func() {
			defer wg.Done()
			k, err := f.module.GetExceptionCase(ctx, api.GetExceptionCase{TenantID: f.tenant, CaseID: second})
			if err == nil {
				_, err = f.module.NoteCase(ctx, api.NoteCase{CommandID: fmt.Sprintf("note-now-%d", i), TenantID: f.tenant, ActorID: "ops-a", CaseID: second,
					ExpectedRevision: k.Revision, Note: "a note", OccurredAt: now()})
			}
			if err != nil && !errors.Is(err, api.ErrConflict) && !strings.Contains(err.Error(), "EVT_CASE_CLOSED") {
				t.Errorf("a note now: %v", err)
			}
		}()
		go func() {
			defer wg.Done()
			if _, err := f.module.ReconcileCases(ctx, api.ReconcileCases{TenantID: f.tenant, ActorID: "platform", ScopeKind: api.SubjectConsolidation,
				ScopeID: "C-1", Triggers: []api.Trigger{offloadTrigger(false), func() api.Trigger { tr := trigger; tr.Active = i < n-1; return tr }()},
				OccurredAt: now()}); err != nil {
				t.Errorf("a refresh now: %v", err)
			}
		}()
	}
	wg.Wait()
	if k := f.caseOf(t, second); k.Status != api.CaseResolved {
		t.Fatalf("resolved now: %+v", k)
	}
}

// 验收标准 V2.144, 4: the database's rules, by hand, and the domain and the database judging the same events alike.
func TestTheCaseRulesOfTheDatabase(t *testing.T) {
	f := newFixture(t)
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
	caseRow := func(key string) string {
		return fmt.Sprintf(`INSERT INTO cargo_evt.exception_case (tenant_id,case_id,trigger_key,occurrence,kind,role,subject_kind,subject_id,why,where_to,since,entered_at)
            VALUES ($1,'%s','%s',1,'OFFLOAD','ops','CONSOLIDATION','C-1','why','where',now(),now())`, evt.CaseID(f.tenant, key), key)
	}
	event := func(key string, no int, kind, actor, assignee, severity, reason string, at string) string {
		q := func(s string) string {
			if s == "" {
				return "NULL"
			}
			return "'" + s + "'"
		}
		id := evt.CaseID(f.tenant, key)
		if base, ok := strings.CutSuffix(key, "#2"); ok {
			id = evt.OccurrenceID(f.tenant, base, 2)
		}
		return fmt.Sprintf(`INSERT INTO cargo_evt.case_event (tenant_id,case_id,event_no,kind,actor,assignee,severity,reason,at,entered_at)
            VALUES ($1,'%s',%d,'%s',%s,%s,%s,%s,%s,now())`, id, no, kind, q(actor), q(assignee), q(severity), q(reason), at)
	}
	ago := func(h int) string { return fmt.Sprintf("now() - interval '%d hours'", h) }
	opened := func(key string) []string {
		return []string{caseRow(key), event(key, 1, "OPENED", "platform", "", "MEDIUM", "", ago(10))}
	}
	// a case with a handling limit due at a time (V2.145)
	dueRow := func(key, due string) string {
		return strings.Replace(strings.Replace(caseRow(key), "since,entered_at)", "since,entered_at,due_at)", 1), "now(),now())", "now(),now(),"+due+")", 1)
	}
	openedDue := func(key, due string) []string {
		return []string{dueRow(key, due), event(key, 1, "OPENED", "platform", "", "MEDIUM", "", ago(10))}
	}
	with := func(base []string, more ...string) []string { return append(slices.Clone(base), more...) }
	// a key's second occurrence; its events are written as event(key+"#2", ...)
	second := func(key string) string {
		return fmt.Sprintf(`INSERT INTO cargo_evt.exception_case (tenant_id,case_id,trigger_key,occurrence,kind,role,subject_kind,subject_id,why,where_to,since,entered_at)
            VALUES ($1,'%s','%s',2,'OFFLOAD','ops','CONSOLIDATION','C-1','why','where',now(),now())`, evt.OccurrenceID(f.tenant, key, 2), key)
	}
	k := "K-1"
	for name, tc := range map[string]struct {
		want       string
		statements []string
	}{
		"a case without its opening":                  {"23514 exception_case_opened", []string{caseRow(k)}},
		"a case whose id is not its key's":            {"23514 exception_case_id", []string{strings.Replace(caseRow(k), "'"+evt.CaseID(f.tenant, k)+"'", "'EC-0'", 1)}},
		"two cases of one key":                        {"23505 exception_case_pkey", with(opened(k), caseRow(k))},
		"opened with an assignee":                     {"23514 case_event_first", []string{caseRow(k), event(k, 1, "OPENED", "platform", "otto", "LOW", "", ago(10))}},
		"opened without a severity":                   {"23514 case_event_severity", []string{caseRow(k), event(k, 1, "OPENED", "platform", "", "", "", ago(10))}},
		"first a note":                                {"23514 case_event_first", []string{caseRow(k), event(k, 1, "NOTED", "otto", "", "", "x", ago(10))}},
		"opened twice":                                {"23514 case_event_first", with(opened(k), event(k, 2, "OPENED", "platform", "", "LOW", "", ago(9)))},
		"an event skipping a number":                  {"23514 case_event_sequence", with(opened(k), event(k, 3, "NOTED", "otto", "", "", "x", ago(9)))},
		"two events of one number":                    {"23505 case_event_pkey", with(opened(k), event(k, 2, "NOTED", "otto", "", "", "x", ago(9)), event(k, 2, "NOTED", "lee", "", "", "y", ago(9)))},
		"an event after the resolution":               {"23514 case_event_closed", with(opened(k), event(k, 2, "RESOLVED", "platform", "", "", "departed", ago(9)), event(k, 3, "NOTED", "otto", "", "", "x", ago(8)))},
		"an event after the cancellation":             {"23514 case_event_closed", with(opened(k), event(k, 2, "CANCELLED", "otto", "", "", "error", ago(9)), event(k, 3, "TAKEN", "lee", "lee", "", "", ago(8)))},
		"dated before the event before it":            {"23514 case_event_time", with(opened(k), event(k, 2, "NOTED", "otto", "", "", "x", ago(11)))},
		"taken for another":                           {"23514 case_event_take", with(opened(k), event(k, 2, "TAKEN", "otto", "lee", "", "", ago(9)))},
		"taken by its holder":                         {"23514 case_event_take", with(opened(k), event(k, 2, "TAKEN", "otto", "otto", "", "", ago(9)), event(k, 3, "TAKEN", "otto", "otto", "", "x", ago(8)))},
		"taken from another without a reason":         {"23514 case_event_take", with(opened(k), event(k, 2, "TAKEN", "otto", "otto", "", "", ago(9)), event(k, 3, "TAKEN", "lee", "lee", "", "", ago(8)))},
		"assigned without a reason":                   {"23514 case_event_assign", with(opened(k), event(k, 2, "ASSIGNED", "otto", "lee", "", "", ago(9)))},
		"assigned to its holder":                      {"23514 case_event_assign", with(opened(k), event(k, 2, "TAKEN", "otto", "otto", "", "", ago(9)), event(k, 3, "ASSIGNED", "lee", "otto", "", "x", ago(8)))},
		"assigned to no one":                          {"23514 case_event_assign", with(opened(k), event(k, 2, "ASSIGNED", "otto", "", "", "x", ago(9)))},
		"a note without its text":                     {"23514 case_event_text", with(opened(k), event(k, 2, "NOTED", "otto", "", "", "", ago(9)))},
		"resolved without the fact":                   {"23514 case_event_text", with(opened(k), event(k, 2, "RESOLVED", "platform", "", "", "", ago(9)))},
		"cancelled without a reason":                  {"23514 case_event_text", with(opened(k), event(k, 2, "CANCELLED", "otto", "", "", "", ago(9)))},
		"a note that assigns":                         {"23514 case_event_text", with(opened(k), event(k, 2, "NOTED", "otto", "lee", "", "x", ago(9)))},
		"a raise that lowers":                         {"23514 case_event_raise", with(opened(k), event(k, 2, "SEVERITY_RAISED", "platform", "", "LOW", "", ago(9)))},
		"a raise to the same":                         {"23514 case_event_raise", with(opened(k), event(k, 2, "SEVERITY_RAISED", "platform", "", "MEDIUM", "", ago(9)))},
		"a note with a severity":                      {"23514 case_event_severity", with(opened(k), event(k, 2, "NOTED", "otto", "", "HIGH", "x", ago(9)))},
		"an event of a case that is not there":        {"23503 case_event_of", []string{event(k, 1, "OPENED", "platform", "", "LOW", "", ago(10))}},
		"an event without its actor":                  {"23502 ", with(opened(k), event(k, 2, "NOTED", "", "", "", "x", ago(9)))},
		"a case of another tenant":                    {"42501 ", []string{strings.Replace(caseRow(k), "VALUES ($1,", "VALUES ($1 || '-other',", 1)}},
		"a case changed":                              {"42501 ", with(opened(k), `UPDATE cargo_evt.exception_case SET why='x' WHERE tenant_id=$1`)},
		"an actor of a tab":                           {"23514 case_event_actor", with(opened(k), event(k, 2, "NOTED", "\t", "", "", "x", ago(9)))},
		"a reason of a no-break space":                {"23514 case_event_reason", with(opened(k), event(k, 2, "NOTED", "otto", "", "", "\u00a0", ago(9)))},
		"dated more than a day after it was recorded": {"23514 case_event_not_ahead", with(opened(k), event(k, 2, "NOTED", "otto", "", "", "x", "now() + interval '25 hours'"))},
		"a reason of a newline":                       {"23514 case_event_reason", with(opened(k), event(k, 2, "NOTED", "otto", "", "", "\n", ago(9)))},
		"an assignee of a tab":                        {"23514 case_event_assignee", with(opened(k), event(k, 2, "ASSIGNED", "otto", "\t", "", "x", ago(9)))},
		"a house that is no one":                      {"23514 exception_case_shipments", []string{strings.Replace(strings.Replace(caseRow(k), "since,entered_at)", "since,entered_at,shipments)", 1), "now(),now())", "now(),now(),ARRAY['SH-1',NULL])", 1)}},
		"a receipt of a case without its revision": {"23514 command_receipt_result", []string{`INSERT INTO cargo_evt.command_receipt (tenant_id,command_id,request_sha256,result_type,result_id)
            VALUES ($1,'raw-1',repeat('a',64),'Case','EC-1')`}},
		"a receipt of evidence with a revision": {"23514 command_receipt_result", []string{`INSERT INTO cargo_evt.command_receipt (tenant_id,command_id,request_sha256,result_type,result_id,result_revision)
            VALUES ($1,'raw-2',repeat('a',64),'Evidence','E-1',2)`}},
		"an event deleted": {"42501 ", with(opened(k), `DELETE FROM cargo_evt.case_event WHERE tenant_id=$1`)},
		// V2.145: the time checks' kinds, the handling limit and its mark, a settings command's receipt
		"a kind that is not one": {"23514 exception_case_kind_check", with([]string{strings.Replace(caseRow(k), "'OFFLOAD'", "'LATE'", 1)})},
		// a key's next occurrence (十二 1): only after the one before was resolved
		"a second occurrence while the first is open": {"23514 exception_case_follows", with(opened(k), second(k), event(k+"#2", 1, "OPENED", "platform", "", "MEDIUM", "", ago(8)))},
		"a second occurrence after a cancellation": {"23514 exception_case_follows", with(opened(k), event(k, 2, "CANCELLED", "otto", "", "", "raised in error", ago(9)), second(k),
			event(k+"#2", 1, "OPENED", "platform", "", "MEDIUM", "", ago(8)))},
		"a second occurrence with no first": {"23514 exception_case_follows", []string{second(k), event(k+"#2", 1, "OPENED", "platform", "", "MEDIUM", "", ago(8))}},
		"an occurrence of 0": {"23514 exception_case_occurrence", []string{strings.Replace(strings.Replace(caseRow(k), "',1,'OFFLOAD'", "',0,'OFFLOAD'", 1),
			"'"+evt.CaseID(f.tenant, k)+"'", "'"+occurrenceZero(f.tenant, k)+"'", 1)}},
		"a second occurrence under the first's id": {"23514 exception_case_id", with(opened(k), event(k, 2, "RESOLVED", "platform", "", "", "departed", ago(9)),
			strings.Replace(caseRow(k), "',1,'OFFLOAD'", "',2,'OFFLOAD'", 1))},
		"marked with no limit":        {"23514 case_event_due", with(opened(k), event(k, 2, "DUE_PASSED", "platform", "", "", "", ago(9)))},
		"marked before it is due":     {"23514 case_event_due", with(openedDue(k, ago(5)), event(k, 2, "DUE_PASSED", "platform", "", "", "", ago(6)))},
		"marked twice":                {"23514 case_event_due", with(openedDue(k, ago(5)), event(k, 2, "DUE_PASSED", "platform", "", "", "", ago(5)), event(k, 3, "DUE_PASSED", "platform", "", "", "", ago(4)))},
		"a mark that assigns":         {"23514 case_event_due", with(openedDue(k, ago(5)), event(k, 2, "DUE_PASSED", "platform", "otto", "", "", ago(4)))},
		"a mark with a severity":      {"23514 case_event_severity", with(openedDue(k, ago(5)), event(k, 2, "DUE_PASSED", "platform", "", "HIGH", "", ago(4)))},
		"due at its opening":          {"23514 case_event_due", openedDue(k, ago(10))},
		"marked after its resolution": {"23514 case_event_closed", with(openedDue(k, ago(5)), event(k, 2, "RESOLVED", "platform", "", "", "x", ago(6)), event(k, 3, "DUE_PASSED", "platform", "", "", "", ago(4)))},
		"a receipt of evidence with a settings version": {"23514 command_receipt_result", []string{`INSERT INTO cargo_evt.command_receipt (tenant_id,command_id,request_sha256,result_type,result_id,result_settings_version)
            VALUES ($1,'raw-3',repeat('a',64),'Evidence','E-1',1)`}},
		"a settings receipt without its records": {"23514 command_receipt_result", []string{`INSERT INTO cargo_evt.command_receipt (tenant_id,command_id,request_sha256,result_type,result_id)
            VALUES ($1,'raw-4',repeat('a',64),'EvtSettings','CH-1')`}},
		"a settings receipt of four records": {"23514 command_receipt_result", []string{`INSERT INTO cargo_evt.command_receipt (tenant_id,command_id,request_sha256,result_type,result_id,result_revision)
            VALUES ($1,'raw-5',repeat('a',64),'EvtSettings','CH-1',4)`}},
		"a settings version of 0": {"23514 command_receipt_settings_version", []string{`INSERT INTO cargo_evt.command_receipt (tenant_id,command_id,request_sha256,result_type,result_id,result_revision,result_settings_version)
            VALUES ($1,'raw-6',repeat('a',64),'EvtSettings','CH-1',2,0)`}},
	} {
		if got := raw(tc.statements...); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
	if got := raw(with(opened(k), event(k, 2, "TAKEN", "otto", "otto", "", "", ago(9)), event(k, 3, "ASSIGNED", "otto", "lee", "", "x", ago(8)),
		event(k, 4, "TAKEN", "mia", "mia", "", "lee is away", ago(7)), event(k, 5, "SEVERITY_RAISED", "platform", "", "HIGH", "", ago(6)),
		event(k, 6, "RESOLVED", "platform", "", "", "departed", ago(5)))...); got != "" {
		t.Fatalf("a case's life, by hand: %q", got)
	}
	if got := raw(with([]string{strings.Replace(dueRow("K-2", ago(6)), "'OFFLOAD'", "'DEADLINE'", 1), event("K-2", 1, "OPENED", "platform", "", "MEDIUM", "", ago(10))},
		event("K-2", 2, "SEVERITY_RAISED", "platform", "", "HIGH", "missed", ago(7)), event("K-2", 3, "DUE_PASSED", "platform", "", "", "", ago(6)),
		event("K-2", 4, "NOTED", "otto", "", "", "the carrier accepts it late", ago(5)), event("K-2", 5, "RESOLVED", "platform", "", "", "handed over", ago(4)))...); got != "" {
		t.Fatalf("a cut-off's case past its limit, by hand: %q", got)
	}
	if got := raw(with(opened("K-3"), event("K-3", 2, "RESOLVED", "platform", "", "", "departed", ago(9)), second("K-3"),
		event("K-3#2", 1, "OPENED", "platform", "", "HIGH", "", ago(8)))...); got != "" {
		t.Fatalf("a second occurrence after a resolution, by hand: %q", got)
	}

	// the same random events, judged by the domain and by the database
	r := rand.New(rand.NewSource(20261216))
	people := []string{"otto", "lee", "mia", ""}
	kinds := []string{evt.EventTaken, evt.EventTaken, evt.EventAssigned, evt.EventNoted, evt.EventSeverityRaised, evt.EventResolved, evt.EventCancelled, evt.EventOpened,
		evt.EventDuePassed, evt.EventDuePassed}
	severities := []string{"LOW", "MEDIUM", "HIGH", ""}
	agree, accepted, marks, refusedMarks := 0, 0, 0, 0
	base := time.Now().Add(-12 * time.Hour).Truncate(time.Hour).UTC()
	stamp := func(at time.Time) string { return "'" + at.Format(time.RFC3339) + "'" }
	for run := range 60 {
		key := fmt.Sprintf("R-%d", run)
		c := evt.Case{TenantID: f.tenant, ID: evt.CaseID(f.tenant, key), Events: []evt.CaseEvent{{No: 1, Kind: evt.EventOpened, Actor: "platform", Severity: "MEDIUM", At: base}}}
		row := caseRow(key)
		if run%2 == 1 { // half the cases have a handling limit, due after one to eight hours
			c.DueAt = base.Add(time.Duration(1+r.Intn(8)) * time.Hour)
			row = dueRow(key, stamp(c.DueAt))
		}
		if got := raw(row, event(key, 1, "OPENED", "platform", "", "MEDIUM", "", stamp(base))); got != "" {
			t.Fatal(got)
		}
		hour := 0
		for range 12 {
			switch {
			case r.Intn(6) == 0 && hour > 0:
				hour-- // an event dated before the last one, now and then
			case r.Intn(3) > 0 && hour < 11:
				hour++
			}
			e := evt.CaseEvent{Kind: kinds[r.Intn(len(kinds))], Actor: people[r.Intn(len(people))], At: base.Add(time.Duration(hour) * time.Hour)}
			if e.Kind == evt.EventDuePassed && !c.DueAt.IsZero() && r.Intn(3) > 0 { // most marks of a case with a limit come once it is due
				if h := int(c.DueAt.Sub(base) / time.Hour); h > hour {
					hour = h
				}
				e.At, e.Actor = base.Add(time.Duration(hour)*time.Hour), "platform"
			}
			switch e.Kind {
			case evt.EventTaken:
				e.Assignee = e.Actor
				if r.Intn(5) == 0 {
					e.Assignee = people[r.Intn(3)]
				}
			case evt.EventAssigned:
				e.Assignee = people[r.Intn(len(people))]
			case evt.EventSeverityRaised, evt.EventOpened:
				e.Severity = severities[r.Intn(len(severities))]
			}
			switch r.Intn(6) {
			case 0, 1, 2, 3:
				e.Reason = "because"
			case 4:
				e.Reason = []string{"\t", "\n", " ", "\u00a0", "\u3000"}[r.Intn(5)] // text the store never writes: both refuse it
			}
			if r.Intn(12) == 0 {
				e.Assignee = "\t"
			}
			if e.Kind == evt.EventDuePassed && r.Intn(2) == 0 {
				e.Reason = "" // a mark states no text, or one
			}
			if r.Intn(8) == 0 && e.Kind != evt.EventSeverityRaised && e.Kind != evt.EventOpened {
				e.Severity = severities[r.Intn(3)]
			}
			next, derr := c.Next(e)
			if e.Actor == "" { // NOT NULL in the database: the domain refuses it as well
				if derr == nil {
					t.Fatalf("the domain accepts an event without its actor: %+v", e)
				}
				continue
			}
			got := raw(event(key, len(c.Events)+1, e.Kind, e.Actor, e.Assignee, e.Severity, e.Reason, stamp(e.At)))
			if (derr == nil) != (got == "") {
				t.Fatalf("run %d, event %+v after %+v: the domain says %v, the database %q", run, e, c.Events, derr, got)
			}
			agree++
			if derr == nil {
				accepted++
				c.Events = append(c.Events, next)
			}
			if e.Kind == evt.EventDuePassed && derr == nil {
				marks++
			} else if e.Kind == evt.EventDuePassed {
				refusedMarks++
			}
		}
	}
	if accepted < 60 || agree-accepted < 60 || marks < 5 || refusedMarks < 5 {
		t.Fatalf("the random events: %d judged, %d accepted, %d marks accepted, %d refused: not enough of each", agree, accepted, marks, refusedMarks)
	}
	t.Logf("%d events judged alike, %d of them accepted; %d marks past the limit accepted, %d refused", agree, accepted, marks, refusedMarks)
}

// 十二 1 (V2.145): a case the platform resolved is followed by the next occurrence's case when the same thing happens
// again; one a person cancelled is not; one open is not doubled. A reconciliation of some kinds leaves the others alone.
func TestTheNextOccurrence(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	change := changeTrigger(api.SeverityMedium)
	first := f.reconcile(t, api.SubjectConsolidation, "C-1", change)
	if len(first.Opened) != 1 {
		t.Fatalf("opened: %+v", first)
	}
	done := change
	done.Active, done.Resolution = false, "the houses follow version 2"
	if r := f.reconcile(t, api.SubjectConsolidation, "C-1", done); len(r.Resolved) != 1 {
		t.Fatalf("resolved: %+v", r)
	}
	again := f.reconcile(t, api.SubjectConsolidation, "C-1", change)
	if len(again.Opened) != 1 || again.Opened[0] == first.Opened[0] {
		t.Fatalf("the next occurrence: %+v after %+v", again, first)
	}
	next := f.caseOf(t, again.Opened[0])
	if next.Occurrence != 2 || next.Key != change.Key || next.Status != api.CasePending || f.caseOf(t, first.Opened[0]).Status != api.CaseResolved {
		t.Fatalf("the second occurrence: %+v", next)
	}
	if r := f.reconcile(t, api.SubjectConsolidation, "C-1", change); len(r.Opened)+len(r.Resolved)+len(r.Raised) != 0 {
		t.Fatalf("an open case is not doubled: %+v", r)
	}
	if _, err := f.module.CancelCase(ctx, api.CancelCase{CommandID: "cancel-next", TenantID: f.tenant, ActorID: "otto", CaseID: next.CaseID,
		ExpectedRevision: 1, Reason: "the carrier's change was sent in error", OccurredAt: f.hours(21)}); err != nil {
		t.Fatal(err)
	}
	if r := f.reconcile(t, api.SubjectConsolidation, "C-1", change); len(r.Opened) != 0 {
		t.Fatalf("after a person's cancellation, nothing: %+v", r)
	}
	// a reconciliation of the time checks' kinds only leaves an offload alone; a trigger of another kind is refused
	offload := api.Trigger{Key: "PHY:X-1:1", Kind: api.CaseOffload, Severity: api.SeverityHigh, Role: "ops", SubjectKind: api.SubjectConsolidation,
		SubjectID: "C-1", ConsolidationID: "C-1", Why: "the airline carried 8 of 10 pieces", Where: "PHY", Since: f.hours(20), Active: true}
	opened := f.reconcile(t, api.SubjectConsolidation, "C-1", offload)
	timeKinds := []string{api.CaseDeadline, api.CaseOverdue, api.CaseBookingUnanswered}
	r, err := f.module.ReconcileCases(ctx, api.ReconcileCases{TenantID: f.tenant, ActorID: "platform", ScopeKind: api.SubjectConsolidation, ScopeID: "C-1",
		OccurredAt: f.hours(21), Kinds: timeKinds})
	if err != nil || len(r.Resolved) != 0 || f.caseOf(t, opened.Opened[0]).Status != api.CasePending {
		t.Fatalf("other kinds left alone: %+v %v", r, err)
	}
	if _, err := f.module.ReconcileCases(ctx, api.ReconcileCases{TenantID: f.tenant, ActorID: "platform", ScopeKind: api.SubjectConsolidation, ScopeID: "C-1",
		OccurredAt: f.hours(21), Kinds: timeKinds, Triggers: []api.Trigger{offload}}); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("a trigger of a kind not judged: %v", err)
	}
}

// occurrenceZero is the id the database's check derives for an occurrence 0, so that only the occurrence's own check
// refuses such a row.
func occurrenceZero(tenant, key string) string {
	sum := sha256.Sum256([]byte(tenant + "\x1f" + key + "\x1f0"))
	return "EC-" + strings.ToUpper(hex.EncodeToString(sum[:8]))
}

// 十二 1 under races (V2.145): six refreshes find the same thing again at once after its case was resolved; one opens the
// key's next occurrence, the others find it open; none fails.
func TestTheNextOccurrenceRaces(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	change := changeTrigger(api.SeverityMedium)
	f.reconcile(t, api.SubjectConsolidation, "C-1", change)
	done := change
	done.Active, done.Resolution = false, "the houses follow version 2"
	f.reconcile(t, api.SubjectConsolidation, "C-1", done)
	var wg sync.WaitGroup
	opened := make([][]string, 6)
	errs := make([]error, 6)
	for i := range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := f.module.ReconcileCases(ctx, api.ReconcileCases{TenantID: f.tenant, ActorID: "platform", ScopeKind: api.SubjectConsolidation, ScopeID: "C-1",
				Triggers: []api.Trigger{change}, OccurredAt: f.hours(21)})
			opened[i], errs[i] = r.Opened, err
		}()
	}
	wg.Wait()
	var all []string
	for i := range 6 {
		if errs[i] != nil {
			t.Fatalf("refresh %d: %v", i, errs[i])
		}
		all = append(all, opened[i]...)
	}
	if len(all) != 1 {
		t.Fatalf("one next occurrence opened: %v", all)
	}
	if k := f.caseOf(t, all[0]); k.Occurrence != 2 || k.Status != api.CasePending {
		t.Fatalf("the next occurrence: %+v", k)
	}
	if n := f.count(t, `SELECT count(*) FROM cargo_evt.exception_case WHERE tenant_id = $1 AND trigger_key = 'BOOK:BK-1:2'`); n != 2 {
		t.Fatalf("cases of the key: %d", n)
	}
}

// V2.146: a cancelled scope's open cases are resolved with the reason; a closing with triggers is refused.
func TestACancelledScopesCasesAreClosed(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	opened := f.reconcile(t, api.SubjectConsolidation, "C-1", changeTrigger(api.SeverityMedium))
	r, err := f.module.ReconcileCases(ctx, api.ReconcileCases{TenantID: f.tenant, ActorID: "cargo-worker", ScopeKind: api.SubjectConsolidation, ScopeID: "C-1",
		OccurredAt: f.hours(21), CloseReason: "the consolidation was cancelled"})
	if err != nil || len(r.Resolved) != 1 || r.Resolved[0] != opened.Opened[0] {
		t.Fatalf("closed: %+v %v", r, err)
	}
	if k := f.caseOf(t, opened.Opened[0]); k.Status != api.CaseResolved || k.Events[1].Reason != "the consolidation was cancelled" {
		t.Fatalf("its reason: %+v", k)
	}
	if _, err := f.module.ReconcileCases(ctx, api.ReconcileCases{TenantID: f.tenant, ActorID: "cargo-worker", ScopeKind: api.SubjectConsolidation, ScopeID: "C-1",
		OccurredAt: f.hours(21), CloseReason: "cancelled", Triggers: []api.Trigger{changeTrigger(api.SeverityMedium)}}); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("a closing with triggers: %v", err)
	}
}

// The owner's decision of 2026-12-22 (验收标准_阶段7 十四): the documentation staff take, assign, note and cancel their
// own cases (role docs, the customs ones) alone; the operators every case.
func TestTheDocumentationStaffHandleTheirOwnCases(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	hold := api.Trigger{Key: "CUS:CC-1:HOLD:HO-1", Kind: api.CaseCustomsHold, Severity: api.SeverityHigh, Role: "docs", SubjectKind: api.SubjectShipment,
		SubjectID: "SH-1", Why: "customs holds HO-1", Since: time.Now().Add(-time.Hour), Where: "GET /v1/customs-cases/CC-1/receipts", Active: true}
	r := f.reconcile(t, api.SubjectShipment, "SH-1", hold)
	f.reconcile(t, api.SubjectConsolidation, "C-1", changeTrigger(api.SeverityMedium))
	ops := f.reconcile(t, api.SubjectConsolidation, "C-1", changeTrigger(api.SeverityMedium))
	list, err := f.module.ListExceptionCases(ctx, api.ListExceptionCases{TenantID: f.tenant, ConsolidationID: "C-1"})
	if err != nil || len(r.Opened) != 1 || len(list) != 1 || len(ops.Opened) != 0 {
		t.Fatalf("a docs case and an ops case: %+v %d %v", r, len(list), err)
	}
	take := func(command, actor, id string) error {
		_, err := f.module.TakeCase(ctx, api.TakeCase{CommandID: command, TenantID: f.tenant, ActorID: actor, CaseID: id, ExpectedRevision: 1, OccurredAt: f.hours(22)})
		return err
	}
	if err = take("docs-takes-ops", "docs", list[0].CaseID); !errors.Is(err, api.ErrUnauthorized) {
		t.Fatalf("the documentation staff took an operator's case: %v", err)
	}
	if err = take("docs-takes-own", "docs", r.Opened[0]); err != nil {
		t.Fatalf("the documentation staff took their own case: %v", err)
	}
	if err = take("ops-takes-ops", "otto", list[0].CaseID); err != nil {
		t.Fatalf("an operator took an operator's case: %v", err)
	}
	if err = take("docs-takes-unknown", "docs", "EC-NONE"); !errors.Is(err, api.ErrUnauthorized) {
		t.Fatalf("an unknown case: %v", err)
	}
}

// 验收标准_阶段8 十二 (V2.164): a cost dispute is the finance team's case, opened and ended by the platform's refresh
// alone: cancelling it by hand is refused; the dispute resolved (its trigger gone), the case is resolved. The shipment's
// timeline has CHARGES_SETTLED in the finance group, achieved by FIN's fact.
func TestACostDisputeEndsOnlyFromFIN(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	dispute := api.Trigger{Key: "FIN:CI-1:DISPUTE:1", Kind: api.CaseCostDispute, Severity: api.SeverityMedium, Role: "finance", SubjectKind: api.SubjectShipment,
		SubjectID: "SH-1", Why: "supplier trucker's invoice TR-1 (CI-1) is disputed: wrong rate", Since: f.hours(20), Where: "GET /v1/fin/creditor-invoices/CI-1",
		Active: true}
	r := f.reconcile(t, api.SubjectShipment, "SH-1", dispute)
	if len(r.Opened) != 1 {
		t.Fatalf("opened: %+v", r)
	}
	k := f.caseOf(t, r.Opened[0])
	if k.Kind != api.CaseCostDispute || k.Role != "finance" || k.Severity != api.SeverityMedium {
		t.Fatalf("the case: %+v", k)
	}
	_, err := f.module.CancelCase(ctx, api.CancelCase{CommandID: "cancel-dispute", TenantID: f.tenant, ActorID: "otto", CaseID: k.CaseID,
		ExpectedRevision: int64(k.Revision), Reason: "raised in error", OccurredAt: f.hours(22)})
	if !errors.Is(err, api.ErrRejected) || !strings.Contains(err.Error(), "EVT_CASE_PLATFORM_ONLY") {
		t.Fatalf("a cost dispute cancelled by hand: %v", err)
	}
	if _, err = f.module.NoteCase(ctx, api.NoteCase{CommandID: "note-dispute", TenantID: f.tenant, ActorID: "otto", CaseID: k.CaseID,
		ExpectedRevision: int64(k.Revision), Note: "asked the trucker for the rate sheet", OccurredAt: f.hours(22)}); err != nil {
		t.Fatalf("a note: %v", err)
	}
	if r = f.reconcile(t, api.SubjectShipment, "SH-1"); len(r.Resolved) != 1 {
		t.Fatalf("the dispute resolved in FIN: %+v", r)
	}
	if k = f.caseOf(t, k.CaseID); k.Status != api.CaseResolved || !strings.Contains(k.Events[len(k.Events)-1].Reason, "dispute resolved") {
		t.Fatalf("resolved: %+v", k)
	}

	s := f.src.shipments["SH-1"]
	s.Facts = append(s.Facts, api.Fact{Code: api.ChargesSettled, Classifier: api.Actual, At: f.hours(23), Source: "FIN", Reference: "freight jobs JOB-1 closed",
		RecordedAt: f.hours(23)})
	f.src.shipments["SH-1"] = s
	v, err := f.module.GetShipmentMilestones(ctx, api.GetShipmentMilestones{TenantID: f.tenant, ShipmentID: "SH-1"})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range v.Milestones {
		if m.Code == api.ChargesSettled {
			found = m.Group == api.GroupFinance && m.Status == api.StatusAchieved
		}
	}
	if !found {
		t.Fatalf("the finance step: %+v", v.Milestones)
	}
}
