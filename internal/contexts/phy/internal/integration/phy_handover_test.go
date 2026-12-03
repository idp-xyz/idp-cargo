//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/phy/api"
)

// V2.124, stage 5: a completed ULD handed to the airline whole and the loose tender closed, both behind the booking's
// load plan (验收标准 八.3, 八.3b), on PostgreSQL.

func (f *fixture) handOver(command, x string, expected int64, at time.Time) api.HandOverULD {
	return api.HandOverULD{CommandID: command, TenantID: f.tenant, ActorID: "ops-1", ExecutionID: x, ExpectedRevision: expected,
		Evidence: api.Evidence{Source: "PVG-TERMINAL", Reference: "ULD-RCV-" + x, OccurredAt: at}, OccurredAt: at}
}

func (f *fixture) carrierReport(command, x string, expected int64, fact string, pieces int64, flight string, at time.Time) api.RecordCarrierLoadEvidence {
	return api.RecordCarrierLoadEvidence{CommandID: command, TenantID: f.tenant, ActorID: "ops-1", ExecutionID: x, ExpectedRevision: expected, Fact: fact,
		Pieces: pieces, Transport: flight, Evidence: api.Evidence{Source: "MU-CARGO", Reference: command, OccurredAt: at}, OccurredAt: at}
}

// TestAULDIsHandedOverBehindTheLoadPlan: the PMCs are not handed over before BK-1's load plan is confirmed, nor the
// carrier's evidence recorded before the hand-over. Confirmed, the first PMC is handed over once; the confirmation
// still holds for the second (分批交货), until the airline changes the booking. The airline offloads the first PMC whole
// (every house on it offloaded) and flies it the next day. Reconciliation waits for the second PMC's hand-over; a PMC
// handed over is not reworked nor unloaded (its take-back is V2.125's).
func TestAULDIsHandedOverBehindTheLoadPlan(t *testing.T) {
	ctx := context.Background()
	f := twoULDs(t)
	at := f.at.Add(5 * time.Hour)
	if _, err := f.module.HandOverULD(ctx, f.handOver("hand-early", "X-B1", 7, at)); !errors.Is(err, api.ErrRejected) ||
		!strings.Contains(err.Error(), "PHY_LOAD_PLAN_NOT_CONFIRMED") {
		t.Fatalf("handed over before the load plan is confirmed: %v", err)
	}
	if _, err := f.module.RecordCarrierLoadEvidence(ctx, f.carrierReport("fsu-early", "X-B1", 7, api.CarrierDeparted, 6, "MU587/02DEC", at)); !errors.Is(err,
		api.ErrRejected) {
		t.Fatalf("the carrier's evidence before the hand-over: %v", err)
	}
	ok(t, 4)(f.module.ConfirmBookingLoadPlan(ctx, f.confirmPlan("confirm-1", at)))
	if r := ok(t, 8)(f.module.HandOverULD(ctx, f.handOver("hand-1", "X-B1", 7, at))); r.ItemNo != 1 {
		t.Fatalf("the hand-over's receipt names the unit: %+v", r)
	}
	if _, err := f.module.HandOverULD(ctx, f.handOver("hand-1b", "X-B1", 8, at)); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("handed over twice: %v", err)
	}
	if x := f.execution(t, "X-B1"); len(x.BuildUp.HandOvers) != 1 || x.BuildUp.HandOvers[0].CompletionNo != 1 ||
		x.BuildUp.HandOvers[0].Evidence.Reference != "ULD-RCV-X-B1" || x.BuildUp.HandOvers[0].EnteredAt.IsZero() {
		t.Fatalf("the hand-over: %+v", x.BuildUp.HandOvers)
	}
	if n := f.outboxCount(t, api.ULDHandedOver); n != 1 {
		t.Fatalf("hand-over published %d times", n)
	}
	got, err := f.module.GetPhysicalLoadEvidence(ctx, api.GetPhysicalLoadEvidence{TenantID: f.tenant, ShipmentID: "SH-1"})
	if err != nil || len(got.Tenders) != 1 || got.Tenders[0].HandedOverAt.IsZero() || got.Tenders[0].LoadUnitNo != 1 {
		t.Fatalf("the evidence of a ULD handed over: %+v %v", got.Tenders, err)
	}
	if p := f.loadPlan(t); !p.Holds {
		t.Fatalf("the confirmation after the first hand-over: %+v", p)
	}
	reconcile := api.ReconcileConsolidation{CommandID: "reconcile-1", TenantID: f.tenant, ActorID: "ops-1", ConsolidationID: "C-1", ExpectedRevision: 4,
		OccurredAt: at.Add(3 * time.Hour)}
	if _, err = f.module.ReconcileConsolidation(ctx, reconcile); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("reconciled with a ULD not handed over: %v", err)
	}
	f.plans.set(func(c *api.BookingCapacity, _ map[string]api.HouseLink) { c.CapacityVersion = 2 })
	if _, err = f.module.HandOverULD(ctx, f.handOver("hand-2-changed", "X-B2", 7, at)); !errors.Is(err, api.ErrRejected) ||
		!strings.Contains(err.Error(), "PHY_LOAD_PLAN_NOT_CONFIRMED") {
		t.Fatalf("handed over after the airline changed the booking: %v", err)
	}
	f.plans.set(func(c *api.BookingCapacity, _ map[string]api.HouseLink) { c.CapacityVersion = 1 })
	ok(t, 8)(f.module.HandOverULD(ctx, f.handOver("hand-2", "X-B2", 7, at)))
	// the airline offloads the first PMC whole, then flies it on the next day's flight
	ok(t, 9)(f.module.RecordCarrierLoadEvidence(ctx, f.carrierReport("fsu-ofld", "X-B1", 8, api.CarrierOffloaded, 6, "MU587/02DEC", at)))
	got, _ = f.module.GetPhysicalLoadEvidence(ctx, api.GetPhysicalLoadEvidence{TenantID: f.tenant, ShipmentID: "SH-1"})
	if tx := got.Tenders[0]; tx.Offloaded != 6 || tx.Departed != 0 {
		t.Fatalf("a ULD offloaded whole: %+v", tx)
	}
	ok(t, 10)(f.module.RecordCarrierLoadEvidence(ctx, f.carrierReport("fsu-dep", "X-B1", 9, api.CarrierDeparted, 6, "MU589/03DEC", at.Add(time.Hour))))
	got, _ = f.module.GetPhysicalLoadEvidence(ctx, api.GetPhysicalLoadEvidence{TenantID: f.tenant, ShipmentID: "SH-1"})
	if tx := got.Tenders[0]; tx.Departed != 6 || len(tx.Flights) != 2 {
		t.Fatalf("carried on the next flight: %+v", tx)
	}
	if _, err = f.module.ReopenBuildUp(ctx, api.ReopenBuildUp{CommandID: "reopen-handed", TenantID: f.tenant, ActorID: "sup-1", ExecutionID: "X-B2",
		ExpectedRevision: 8, Reason: "rework", OccurredAt: at.Add(time.Hour)}); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("a ULD handed over reworked: %v", err)
	}
	if _, err = f.module.RecordCargoUnloaded(ctx, api.RecordCargoUnloaded{CommandID: "back-1", TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-B2",
		ExpectedRevision: 8, LineNo: 1, Packs: 2, Reason: "OFFLOADED_BY_FORWARDER", GrossWeight: kgm(100), Evidence: evidence("back-1", at.Add(time.Hour)),
		OccurredAt: at.Add(time.Hour)}); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("taken back from a ULD before V2.125: %v", err)
	}
}

// looseDay is buildUpDay with X-B1's PMC (SH-1) completed and SH-2's cartons on the tender X-T (revision 3).
func looseDay(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	f := buildUpDay(t, 0)
	f.readyULD(t, "X-B1", "PMC12345MU", 425)
	ok(t, 7)(f.module.CompleteBuildUp(ctx, f.completeULD("complete-X-B1", "X-B1", 6)))
	f.tender(t, "X-T", "C-1", f.at.Add(at4h))
	ok(t, 3)(f.module.RecordCargoLoaded(ctx, f.load("load-x-t", "X-T", 2, "L-2", 6, f.at.Add(at4h))))
	return f
}

// TestALooseTenderClosesBehindTheLoadPlan (八.3b): a consolidation that plans a ULD closes its loose tender only once
// the booking's load plan is confirmed as it stands.
func TestALooseTenderClosesBehindTheLoadPlan(t *testing.T) {
	ctx := context.Background()
	f := looseDay(t)
	at := f.at.Add(5 * time.Hour)
	closing := func(command string) api.CloseLoadExecution {
		return api.CloseLoadExecution{CommandID: command, TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-T", ExpectedRevision: 3,
			Evidence: api.Evidence{Source: "PVG-TERMINAL", Reference: "JJD-" + command, OccurredAt: at}, OccurredAt: at}
	}
	if _, err := f.module.CloseLoadExecution(ctx, closing("close-early")); !errors.Is(err, api.ErrRejected) ||
		!strings.Contains(err.Error(), "PHY_LOAD_PLAN_NOT_CONFIRMED") {
		t.Fatalf("closed before the load plan is confirmed: %v", err)
	}
	ok(t, 4)(f.module.ConfirmBookingLoadPlan(ctx, f.confirmPlan("confirm-1", at)))
	ok(t, 4)(f.module.CloseLoadExecution(ctx, closing("close-1")))
	if p := f.loadPlan(t); !p.Holds {
		t.Fatalf("the confirmation after the loose cargo's delivery: %+v", p)
	}
}

// TestULDHandOverDatabaseRules writes hand-overs, the carrier's evidence and a tender's close past PHY, each refused by
// its rule, and a hand-over written as PHY writes it.
func TestULDHandOverDatabaseRules(t *testing.T) {
	ctx := context.Background()
	f := looseDay(t)
	at := f.at.Add(5 * time.Hour)
	run := func(stmts ...string) error {
		return f.within(t, func(ctx context.Context, e bentopg.Executor) error {
			for _, s := range stmts {
				var args []any
				if strings.Contains(s, "$1") {
					args = append(args, f.tenant)
				}
				if _, err := e.Exec(ctx, s, args...); err != nil {
					return err
				}
			}
			return nil
		})
	}
	refused := func(err error) string {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			return strings.TrimSpace(pgErr.Code + " " + pgErr.ConstraintName)
		}
		if err != nil {
			return "not a database refusal: " + err.Error()
		}
		return ""
	}
	matches := func(got, want string) bool {
		for _, w := range strings.Split(want, "|") {
			if got == w || !strings.Contains(w, " ") && strings.HasPrefix(got, w) {
				return true
			}
		}
		return false
	}
	handOver := func(execution string, completion int, at, evidenceAt string) string {
		return fmt.Sprintf(`INSERT INTO cargo_phy.build_up_handover (tenant_id,execution_id,completion_no,evidence_source,evidence_reference,
          evidence_occurred_at,handed_over_by,handed_over_at,entered_at) VALUES ($1,'%s',%d,'PVG-TERMINAL','RCV',%s,'ops-1',%s,now())`, execution, completion,
			evidenceAt, at)
	}
	carrier := func(at string) string {
		return `INSERT INTO cargo_phy.carrier_load_evidence (tenant_id,execution_id,evidence_no,fact,pieces,transport_ref,evidence_source,evidence_reference,
          evidence_occurred_at,recorded_by,recorded_at,entered_at) VALUES ($1,'X-B1',1,'DEPARTED',6,'MU587/02DEC','FSU','FSU-1',` + at + `,'ops-1',` + at + `,now())`
	}
	closeTender := `UPDATE cargo_phy.load_execution SET state='CLOSED',closed_by='ops-1',closed_at=now(),closed_entered_at=now(),
          close_evidence_source='PVG-TERMINAL',close_evidence_reference='JJD-1',close_evidence_occurred_at=now() WHERE tenant_id=$1 AND execution_id='X-T'`
	before := "'" + f.at.Add(3*time.Hour).Format(time.RFC3339Nano) + "'"
	for name, tc := range map[string]struct {
		stmts []string
		want  string
	}{
		"a hand-over without a confirmed load plan":     {[]string{handOver("X-B1", 1, "now()", "now()")}, "23514 build_up_handover_load_plan"},
		"a tender closed without a confirmed load plan": {[]string{closeTender}, "23514 load_execution_tender_load_plan"},
		"the carrier's evidence before the hand-over":   {[]string{carrier("now()")}, "23514 carrier_load_evidence_build_up"},
	} {
		if got := refused(run(tc.stmts...)); !matches(got, tc.want) {
			t.Errorf("%s: refused as %q, want %q", name, got, tc.want)
		}
	}
	ok(t, 4)(f.module.ConfirmBookingLoadPlan(ctx, f.confirmPlan("confirm-1", at)))
	for name, tc := range map[string]struct {
		stmts []string
		want  string
	}{
		"a hand-over of a completion not in force": {[]string{handOver("X-B1", 2, "now()", "now()")}, "23503|23514 build_up_handover_rules"},
		"a hand-over of a tender":                  {[]string{handOver("X-T", 1, "now()", "now()")}, "23503|23514 build_up_handover_rules"},
		"a hand-over dated before the completion":  {[]string{handOver("X-B1", 1, before, before)}, "23514 build_up_handover_rules"},
		"a receipt after the hand-over":            {[]string{handOver("X-B1", 1, "now()", "now() + interval '1 hour'")}, "23514 build_up_handover_evidence_time"},
		"another tenant's hand-over":               {[]string{strings.Replace(handOver("X-B1", 1, "now()", "now()"), "($1,", "($1 || '-x',", 1)}, "42501|23503|23514"},
	} {
		if got := refused(run(tc.stmts...)); !matches(got, tc.want) {
			t.Errorf("%s: refused as %q, want %q", name, got, tc.want)
		}
	}
	if err := run(handOver("X-B1", 1, "now()", "now()")); err != nil {
		t.Fatalf("a hand-over as PHY writes it: %v", err)
	}
	for name, tc := range map[string]struct {
		stmts []string
		want  string
	}{
		"a hand-over again": {[]string{handOver("X-B1", 1, "now()", "now()")}, "23505"},
		"the carrier's evidence dated before the hand-over": {[]string{carrier(before)}, "23514 carrier_load_evidence_build_up"},
		"a hand-over changed":                               {[]string{`UPDATE cargo_phy.build_up_handover SET evidence_reference='x' WHERE tenant_id=$1`}, "42501|23001"},
	} {
		if got := refused(run(tc.stmts...)); !matches(got, tc.want) {
			t.Errorf("%s: refused as %q, want %q", name, got, tc.want)
		}
	}
	if err := run(carrier("now()")); err != nil {
		t.Fatalf("the carrier's evidence after the hand-over: %v", err)
	}
	if x := f.execution(t, "X-B1"); len(x.BuildUp.HandOvers) != 1 {
		t.Fatalf("the hand-over written past PHY reads back: %+v", x.BuildUp)
	}
	if err := run(closeTender); err != nil {
		t.Fatalf("a tender closed as PHY closes it, its plan confirmed: %v", err)
	}
}
