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
	"go.idp.xyz/idp-cargo/internal/kernel"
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
// handed over is not reworked, and packs are taken back from it (V2.125).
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
		OccurredAt: at.Add(time.Hour)}); err != nil {
		t.Fatalf("2 cartons taken back from a ULD the airline holds (V2.125): %v", err)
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
	unconfirmed := "'" + f.at.Add(4*time.Hour+30*time.Minute).Format(time.RFC3339Nano) + "'" // after the completion, before the confirmation
	toBK2 := `INSERT INTO cargo_phy.planned_load_unit_assignment (tenant_id,consolidation_id,unit_no,assignment_no,booking_id,capacity_version,
          capacity_line,assigned_by,assigned_at,entered_at) VALUES ($1,'C-1',1,1,'BK-2',1,1,'ops-1',now(),now())`
	reopen := `INSERT INTO cargo_phy.build_up_reopen (tenant_id,execution_id,completion_no,reason,reopened_by,reopened_at,entered_at,tag_reference,
          tag_sha256,tag_occurred_at,closed_by,closed_at,closed_entered_at) SELECT tenant_id,execution_id,1,'rework','sup-1',now(),now(),
          close_evidence_reference,close_evidence_sha256,close_evidence_occurred_at,closed_by,closed_at,closed_entered_at FROM cargo_phy.load_execution
          WHERE tenant_id=$1 AND execution_id='X-B1'`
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
		"a receipt before the completion":          {[]string{handOver("X-B1", 1, "now()", before)}, "23514 build_up_handover_rules"},
		"a hand-over before the confirmation":      {[]string{handOver("X-B1", 1, unconfirmed, unconfirmed)}, "23514 build_up_handover_load_plan"},
		"a hand-over once the unit is BK-2's":      {[]string{toBK2, handOver("X-B1", 1, "now()", "now()")}, "23514 build_up_handover_load_plan"},
		"a tender closed before the confirmation": {[]string{strings.ReplaceAll(closeTender, "closed_at=now()", "closed_at="+unconfirmed)},
			"23514 load_execution_tender_load_plan"},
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
		"a hand-over again":                                 {[]string{handOver("X-B1", 1, "now()", "now()")}, "23505"},
		"a ULD handed over reopened for rework":             {[]string{reopen}, "23514 build_up_reopen_rules"},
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

// The review of V2.124 (H1, M1, L3): a delivery is not dated before the confirmation that gates it, nor the terminal's
// receipt before the completion. SH-2's lot is measured again after the confirmation (八.3c): the plan is confirmed
// again on the new measure, and the PMC is handed over and the loose tender closed behind it, the database counting
// the loose cargo by its packs and the re-measure by when it was entered (the loose weight is the domain's).
func TestADeliveryAfterALotIsMeasuredAgain(t *testing.T) {
	ctx := context.Background()
	f := looseDay(t)
	at := f.at.Add(5 * time.Hour)
	ok(t, 4)(f.module.ConfirmBookingLoadPlan(ctx, f.confirmPlan("confirm-1", at)))
	early := f.handOver("hand-early", "X-B1", 7, at.Add(-time.Minute))
	if _, err := f.module.HandOverULD(ctx, early); !errors.Is(err, api.ErrRejected) || !strings.Contains(err.Error(), "before booking BK-1's confirmation 1") {
		t.Fatalf("handed over before the confirmation: %v", err)
	}
	closing := func(command string, expected int64, at time.Time) api.CloseLoadExecution {
		return api.CloseLoadExecution{CommandID: command, TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-T", ExpectedRevision: expected,
			Evidence: api.Evidence{Source: "PVG-TERMINAL", Reference: "JJD-" + command, OccurredAt: at}, OccurredAt: at}
	}
	if _, err := f.module.CloseLoadExecution(ctx, closing("close-early", 3, at.Add(-time.Minute))); !errors.Is(err, api.ErrRejected) ||
		!strings.Contains(err.Error(), "PHY_LOAD_PLAN_NOT_CONFIRMED") {
		t.Fatalf("the tender closed before the confirmation: %v", err)
	}
	stale := f.handOver("hand-stale", "X-B1", 7, at)
	stale.Evidence.OccurredAt = f.at.Add(3 * time.Hour)
	if _, err := f.module.HandOverULD(ctx, stale); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("a receipt dated before the completion: %v", err)
	}
	lot, err := f.module.GetCargoLot(ctx, api.GetCargoLot{TenantID: f.tenant, LotID: "L-2"})
	if err != nil {
		t.Fatal(err)
	}
	again := at.Add(10 * time.Minute)
	ok(t, lot.Revision+1)(f.module.RecordCargoMeasurement(ctx, api.RecordCargoMeasurement{CommandID: "measure-again", TenantID: f.tenant, ActorID: "ops-1",
		LotID: "L-2", ExpectedRevision: lot.Revision, GrossWeight: kgm(310), Volume: kernel.Quantity{Unit: "MTQ", Amount: 1}, Method: api.MethodScale,
		Evidence: evidence("measure-again", again), OccurredAt: again}))
	if _, err = f.module.HandOverULD(ctx, f.handOver("hand-stale-plan", "X-B1", 7, again)); !errors.Is(err, api.ErrRejected) ||
		!strings.Contains(err.Error(), "PHY_LOAD_PLAN_NOT_CONFIRMED") {
		t.Fatalf("handed over on a confirmation the re-measure changed: %v", err)
	}
	ok(t, 4)(f.module.ConfirmBookingLoadPlan(ctx, f.confirmPlan("confirm-2", again.Add(time.Minute))))
	ok(t, 8)(f.module.HandOverULD(ctx, f.handOver("hand-1", "X-B1", 7, again.Add(2*time.Minute))))
	// the loose tender's line took its share of the lot's new measure (V2.141): its record moved by one revision
	ok(t, 5)(f.module.CloseLoadExecution(ctx, closing("close-1", 4, again.Add(2*time.Minute))))
}

// The review of V2.124 (H2): a hold counts only where the booking still has live packs. SH-2's PMC is held for damage,
// its cartons weighed off and the build-up given up while held (its hold can no longer be released); the cartons go
// loose. The plan is confirmed, and the PMC of SH-1 is handed over and the tender closed behind it.
func TestAHoldOnABuildUpGivenUpKeepsNoDelivery(t *testing.T) {
	ctx := context.Background()
	f := buildUpDay(t, 0)
	f.readyULD(t, "X-B1", "PMC12345MU", 425)
	ok(t, 7)(f.module.CompleteBuildUp(ctx, f.completeULD("complete-X-B1", "X-B1", 6)))
	f.openBuildUp(t, "X-B2", 2, "L-2")
	at := f.at.Add(at4h + 10*time.Minute)
	ok(t, 4)(f.module.PlaceLoadExecutionOnHold(ctx, api.PlaceLoadExecutionOnHold{CommandID: "hold-x-b2", TenantID: f.tenant, ActorID: "ops-1",
		ExecutionID: "X-B2", ExpectedRevision: 3, Reason: api.HoldDamage, Text: "the PMC's base is bent", Evidence: evidence("hold-x-b2", at), OccurredAt: at}))
	ok(t, 5)(f.module.RecordCargoUnloaded(ctx, api.RecordCargoUnloaded{CommandID: "off-x-b2", TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-B2",
		ExpectedRevision: 4, LineNo: 1, Packs: 6, Reason: "MISLOADED", GrossWeight: kgm(300), Evidence: evidence("off-x-b2", at), OccurredAt: at}))
	ok(t, 6)(f.module.CancelLoadExecution(ctx, f.cancelCmd("cancel-x-b2", "X-B2", 5, "another PMC is built", at)))
	f.tender(t, "X-T", "C-1", at)
	ok(t, 3)(f.module.RecordCargoLoaded(ctx, f.load("load-x-t", "X-T", 2, "L-2", 6, at)))
	confirmed := f.at.Add(5 * time.Hour)
	ok(t, 4)(f.module.ConfirmBookingLoadPlan(ctx, f.confirmPlan("confirm-1", confirmed)))
	ok(t, 8)(f.module.HandOverULD(ctx, f.handOver("hand-1", "X-B1", 7, confirmed)))
	ok(t, 4)(f.module.CloseLoadExecution(ctx, api.CloseLoadExecution{CommandID: "close-1", TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-T",
		ExpectedRevision: 3, Evidence: api.Evidence{Source: "PVG-TERMINAL", Reference: "JJD-1", OccurredAt: confirmed}, OccurredAt: confirmed}))
}

// The verification of V2.124's review (N3): past PHY, the database's gate sees what PHY's would. After SH-2's lot is
// measured again, and again while a hold is placed on the loose tender (its cartons live there), a hand-over and the
// tender's close written directly are refused; the hold released and the plan confirmed again, they are written.
func TestTheDatabaseGateSeesARemeasureAndAHold(t *testing.T) {
	ctx := context.Background()
	f := looseDay(t)
	at := f.at.Add(5 * time.Hour)
	ok(t, 4)(f.module.ConfirmBookingLoadPlan(ctx, f.confirmPlan("confirm-1", at)))
	write := func(stmts ...string) string {
		err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
			for _, s := range stmts {
				if _, err := e.Exec(ctx, s, f.tenant); err != nil {
					return err
				}
			}
			return nil
		})
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			return pgErr.Code + " " + pgErr.ConstraintName
		}
		if err != nil {
			return err.Error()
		}
		return ""
	}
	handOver := `INSERT INTO cargo_phy.build_up_handover (tenant_id,execution_id,completion_no,evidence_source,evidence_reference,evidence_occurred_at,
      handed_over_by,handed_over_at,entered_at) VALUES ($1,'X-B1',1,'PVG-TERMINAL','RCV',now(),'ops-1',now(),now())`
	closeTender := `UPDATE cargo_phy.load_execution SET state='CLOSED',closed_by='ops-1',closed_at=now(),closed_entered_at=now(),
      close_evidence_source='PVG-TERMINAL',close_evidence_reference='JJD-1',close_evidence_occurred_at=now() WHERE tenant_id=$1 AND execution_id='X-T'`
	lot, err := f.module.GetCargoLot(ctx, api.GetCargoLot{TenantID: f.tenant, LotID: "L-2"})
	if err != nil {
		t.Fatal(err)
	}
	// V2.135 (HO-N1): the confirmation records L-2's measurement; a re-measure whose entry is dated before the confirmation's
	// (as one committed concurrently with it could be) is seen by its number, not passed by its time
	if got := write(`SELECT 1/count(*)::int FROM cargo_phy.load_plan_confirmation_lot WHERE tenant_id=$1 AND lot_id='L-2' AND confirmation_no=1
        AND measurement_no=1`); got != "" {
		t.Errorf("confirmation 1 records L-2 at measurement 1: %q", got)
	}
	remeasured := `INSERT INTO cargo_phy.measurement_version (tenant_id,lot_id,version_no,gross_weight_unit,gross_weight,volume_unit,volume,method,
        evidence_source,evidence_reference,evidence_sha256,evidence_occurred_at,measured_by,measured_at,entered_at,transfer_no)
        SELECT tenant_id,lot_id,version_no+1,gross_weight_unit,gross_weight+10,volume_unit,volume,method,evidence_source,'RAW',evidence_sha256,
          evidence_occurred_at,measured_by,measured_at,(SELECT p.entered_at - interval '1 second' FROM cargo_phy.load_plan_confirmation p
          WHERE p.tenant_id=$1 AND p.confirmation_no=1),NULL FROM cargo_phy.measurement_version WHERE tenant_id=$1 AND lot_id='L-2'
        ORDER BY version_no DESC LIMIT 1`
	// the review of V2.135, L5: a confirmation written past PHY without its loose lots' rows is refused at commit
	copyOf := func(table, columns string) string {
		return `INSERT INTO cargo_phy.` + table + ` (tenant_id,consolidation_id,booking_id,confirmation_no,` + columns + `) SELECT tenant_id,consolidation_id,
          booking_id,2,` + columns + ` FROM cargo_phy.` + table + ` WHERE tenant_id=$1 AND confirmation_no=1`
	}
	if got := write(copyOf("load_plan_confirmation", "capacity_version,allowance_g,uld_g,loose_g,pieces,basis,confirmed_by,confirmed_at,entered_at"),
		copyOf("load_plan_confirmation_line", "line_no,allowance_g,uld_g,loose_g"),
		copyOf("load_plan_confirmation_uld", "execution_id,completion_no,cargo_kg,line_no,reweighing_no"),
		copyOf("load_plan_confirmation_house", "shipment_id,entry_no,link_no,line_no,planned_packs,uld_packs,loose_packs,loose_g")); got !=
		"23514 load_plan_confirmation_lots" {
		t.Errorf("a confirmation without its loose lots' rows: %q", got)
	}
	if got := write(remeasured, closeTender); got != "23514 load_execution_tender_load_plan" {
		t.Errorf("the tender closed after a re-measure entered as of before the confirmation: %q", got)
	}
	if got := write(`INSERT INTO cargo_phy.load_plan_confirmation_lot (tenant_id,consolidation_id,booking_id,confirmation_no,lot_id,measurement_no)
        SELECT tenant_id,consolidation_id,booking_id,confirmation_no,'L-1',0 FROM cargo_phy.load_plan_confirmation WHERE tenant_id=$1 AND confirmation_no=1`); got != "23514 load_plan_confirmation_lot_rules" {
		t.Errorf("a lot added to a confirmation written before: %q", got)
	}
	again := at.Add(10 * time.Minute)
	ok(t, lot.Revision+1)(f.module.RecordCargoMeasurement(ctx, api.RecordCargoMeasurement{CommandID: "measure-again", TenantID: f.tenant, ActorID: "ops-1",
		LotID: "L-2", ExpectedRevision: lot.Revision, GrossWeight: kgm(310), Volume: kernel.Quantity{Unit: "MTQ", Amount: 1}, Method: api.MethodScale,
		Evidence: evidence("measure-again", again), OccurredAt: again}))
	if got := write(handOver); got != "23514 build_up_handover_load_plan" {
		t.Errorf("a hand-over after the re-measure: %q", got)
	}
	if got := write(closeTender); got != "23514 load_execution_tender_load_plan" {
		t.Errorf("the tender closed after the re-measure: %q", got)
	}
	ok(t, 4)(f.module.ConfirmBookingLoadPlan(ctx, f.confirmPlan("confirm-2", again.Add(time.Minute))))
	held := again.Add(2 * time.Minute)
	// the loose tender's line took its share of the lot's new measure (V2.141): X-T is at revision 4
	ok(t, 5)(f.module.PlaceLoadExecutionOnHold(ctx, api.PlaceLoadExecutionOnHold{CommandID: "hold-x-t", TenantID: f.tenant, ActorID: "ops-1",
		ExecutionID: "X-T", ExpectedRevision: 4, Reason: api.HoldDamage, Text: "a carton is crushed", Evidence: evidence("hold-x-t", held), OccurredAt: held}))
	if got := write(handOver); got != "23514 build_up_handover_load_plan" {
		t.Errorf("a hand-over with the loose cartons held: %q", got)
	}
	ok(t, 6)(f.module.ReleaseLoadExecutionHold(ctx, api.ReleaseLoadExecutionHold{CommandID: "release-x-t", TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-T",
		ExpectedRevision: 5, HoldNo: 1, Evidence: evidence("release-x-t", held), OccurredAt: held}))
	if got := write(handOver, closeTender); got != "" {
		t.Errorf("written once the hold is released: %q", got)
	}
}
