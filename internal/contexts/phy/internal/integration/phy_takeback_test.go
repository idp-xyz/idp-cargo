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

// V2.125, stage 5: take-back after the hand-over and the airline's re-weighing (验收标准 八.5), on PostgreSQL.

// handedOverPMCs is twoULDs confirmed on BK-1 at 5h and both PMCs handed over (revisions 8).
func handedOverPMCs(t *testing.T) (*fixture, time.Time) {
	t.Helper()
	ctx := context.Background()
	f := twoULDs(t)
	at := f.at.Add(5 * time.Hour)
	ok(t, 4)(f.module.ConfirmBookingLoadPlan(ctx, f.confirmPlan("confirm-1", at)))
	for _, x := range []string{"X-B1", "X-B2"} {
		ok(t, 8)(f.module.HandOverULD(ctx, f.handOver("hand-"+x, x, 7, at)))
	}
	return f, at
}

func (f *fixture) reweigh(command, x string, expected, gross int64, at time.Time) api.RecordULDReweighing {
	return api.RecordULDReweighing{CommandID: command, TenantID: f.tenant, ActorID: "ops-1", ExecutionID: x, ExpectedRevision: expected, GrossKg: gross,
		WeighedBy: api.ReweighedByAirline, Evidence: api.Evidence{Source: "MU-CARGO", Reference: command, OccurredAt: at}, OccurredAt: at}
}

// TestPacksAreTakenBackFromAULDTheAirlineHoldsOnPostgres: 2 cartons taken back from the first PMC, which the airline
// keeps (取回部分货物), weighed at 100 kg: the PMC stays handed over with 4 cartons, its weighing no longer covers it and
// the plan blocks; the airline re-weighs it at 400 kg (275 kg of cargo against 200 expected), a variance accepted with a
// reason; the consolidation is not reconciled before it; the 2 cartons go loose and the plan is confirmed again on the
// re-weighing, which its ULD row names; the loose tender closes behind it. FUL counts 4 cartons tendered on the PMC;
// FIN's basis shows nothing taken back, the cartons still flying in the consolidation (八.10).
func TestPacksAreTakenBackFromAULDTheAirlineHoldsOnPostgres(t *testing.T) {
	ctx := context.Background()
	f, at := handedOverPMCs(t)
	back := at.Add(time.Hour)
	unload := api.RecordCargoUnloaded{CommandID: "back-1", TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-B1", ExpectedRevision: 8, LineNo: 1,
		Packs: 2, Reason: "MISLOADED", GrossWeight: kgm(100), Evidence: evidence("back-1", back), OccurredAt: back}
	if _, err := f.module.RecordCargoUnloaded(ctx, unload); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("unloaded from a ULD the airline holds other than taken back: %v", err)
	}
	unload.CommandID, unload.Reason = "back-2", "OFFLOADED_BY_FORWARDER"
	ok(t, 9)(f.module.RecordCargoUnloaded(ctx, unload))
	x := f.execution(t, "X-B1")
	if e := x.BuildUp.Effective; e == nil || e.Covers || e.EstimatedCargoGrams != 200_000 || len(x.BuildUp.HandOvers) != 1 {
		t.Fatalf("the PMC after the take-back: %+v", x.BuildUp.Effective)
	}
	p := f.loadPlan(t)
	if p.Holds || p.Confirmable || !strings.Contains(strings.Join(p.Blocks, "; "), "packs were taken back from the ULD of unit 1, which the airline holds") {
		t.Fatalf("the plan after the take-back: %+v", p.Blocks)
	}
	// both PMCs handed over, nothing else open: only the PMC not re-weighed keeps the consolidation from being reconciled
	if _, err := f.module.ReconcileConsolidation(ctx, api.ReconcileConsolidation{CommandID: "reconcile-1", TenantID: f.tenant, ActorID: "ops-1",
		ConsolidationID: "C-1", ExpectedRevision: 4, OccurredAt: back}); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("reconciled with a PMC not re-weighed: %v", err)
	}
	// past PHY too (the audit of V2.132, TB-L3): a reconciliation written raw is refused by the re-weighing's rule
	rawReconcile := func(when string) {
		t.Helper()
		err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
			_, err := e.Exec(ctx, `INSERT INTO cargo_phy.consolidation_version (tenant_id,consolidation_id,version_no,change,state,origin_code,
            origin_iata,destination_code,destination_iata,location_edition,planned_departure,house_cut_off,reason,written_by,written_at,entered_at)
            SELECT tenant_id,consolidation_id,version_no+1,'RECONCILED','RECONCILED',origin_code,origin_iata,destination_code,destination_iata,
              location_edition,planned_departure,house_cut_off,NULL,'ops-1',now(),now() FROM cargo_phy.consolidation_version
            WHERE tenant_id=$1 AND consolidation_id='C-1' ORDER BY version_no DESC LIMIT 1`, f.tenant)
			return err
		})
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.ConstraintName != "consolidation_reconcile_after_reweighing" {
			t.Fatalf("a reconciliation written past PHY %s: %v", when, err)
		}
	}
	rawReconcile("before the re-weighing")
	// and the confirmation's ULD row of the PMC whose weighing no longer covers its content (TB-L3): a copy of the first
	// confirmation, numbered 2, is refused on that row
	err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
		for _, s := range []string{
			`INSERT INTO cargo_phy.load_plan_confirmation (tenant_id,consolidation_id,booking_id,confirmation_no,capacity_version,allowance_g,uld_g,loose_g,
            pieces,basis,confirmed_by,confirmed_at,entered_at) SELECT tenant_id,consolidation_id,booking_id,2,capacity_version,allowance_g,uld_g,loose_g,
            pieces,basis,confirmed_by,now(),now() FROM cargo_phy.load_plan_confirmation WHERE tenant_id=$1 AND confirmation_no=1`,
			`INSERT INTO cargo_phy.load_plan_confirmation_line (tenant_id,consolidation_id,booking_id,confirmation_no,line_no,allowance_g,uld_g,loose_g)
            SELECT tenant_id,consolidation_id,booking_id,2,line_no,allowance_g,uld_g,loose_g FROM cargo_phy.load_plan_confirmation_line
            WHERE tenant_id=$1 AND confirmation_no=1`,
			`INSERT INTO cargo_phy.load_plan_confirmation_uld (tenant_id,consolidation_id,booking_id,confirmation_no,execution_id,completion_no,cargo_kg,
            line_no,reweighing_no) SELECT tenant_id,consolidation_id,booking_id,2,execution_id,completion_no,cargo_kg,line_no,reweighing_no
            FROM cargo_phy.load_plan_confirmation_uld WHERE tenant_id=$1 AND confirmation_no=1`,
			`INSERT INTO cargo_phy.load_plan_confirmation_house (tenant_id,consolidation_id,booking_id,confirmation_no,shipment_id,entry_no,link_no,line_no,
            planned_packs,uld_packs,loose_packs,loose_g) SELECT tenant_id,consolidation_id,booking_id,2,shipment_id,entry_no,link_no,line_no,planned_packs,
            uld_packs,loose_packs,loose_g FROM cargo_phy.load_plan_confirmation_house WHERE tenant_id=$1 AND confirmation_no=1`,
		} {
			if _, err := e.Exec(ctx, s, f.tenant); err != nil {
				return err
			}
		}
		return nil
	})
	var rowErr *pgconn.PgError
	if !errors.As(err, &rowErr) || rowErr.ConstraintName != "load_plan_confirmation_uld_rules" {
		t.Fatalf("a confirmation counting a PMC whose weighing no longer covers it, past PHY: %v", err)
	}
	weighed := back.Add(time.Hour)
	if r := ok(t, 10)(f.module.RecordULDReweighing(ctx, f.reweigh("rwg-1", "X-B1", 9, 400, weighed))); r.ItemNo != 1 {
		t.Fatalf("the re-weighing's receipt: %+v", r)
	}
	x = f.execution(t, "X-B1")
	if w := x.BuildUp.Reweighings; len(w) != 1 || w[0].CargoKg != 275 || w[0].ExpectedGrams != 200_000 || !w[0].Variance ||
		x.BuildUp.Effective.ReweighingNo != 1 || !x.BuildUp.Effective.Covers {
		t.Fatalf("the re-weighing: %+v %+v", x.BuildUp.Reweighings, x.BuildUp.Effective)
	}
	if n := f.outboxCount(t, api.ULDReweighed); n != 1 {
		t.Fatalf("re-weighed published %d times", n)
	}
	if _, err := f.module.ReconcileConsolidation(ctx, api.ReconcileConsolidation{CommandID: "reconcile-2", TenantID: f.tenant, ActorID: "ops-1",
		ConsolidationID: "C-1", ExpectedRevision: 4, OccurredAt: weighed}); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("reconciled with the re-weighing's variance open: %v", err)
	}
	rawReconcile("with the re-weighing's variance open")
	if p = f.loadPlan(t); !strings.Contains(strings.Join(p.Blocks, "; "), "re-weighing 1 of the ULD of unit 1 finds 275 kg of cargo against 200 kg expected") {
		t.Fatalf("the plan with the variance open: %+v", p.Blocks)
	}
	ok(t, 11)(f.module.AcceptULDReweighing(ctx, api.AcceptULDReweighing{CommandID: "accept-rwg-1", TenantID: f.tenant, ActorID: "sup-1",
		ExecutionID: "X-B1", ExpectedRevision: 10, ReweighingNo: 1, Reason: "the airline's certified scale", OccurredAt: weighed}))
	f.tender(t, "X-T", "C-1", weighed)
	ok(t, 3)(f.module.RecordCargoLoaded(ctx, f.load("load-x-t", "X-T", 2, "L-1", 2, weighed)))
	// V2.134 (the audit of V2.132, TB-L3): the first confirmation no longer holds since the partial take-back, so the
	// loose tender is not closed on it past PHY either (load_plan_confirmation_holds in the tender's gate)
	f.refused(t, "the loose tender closed on a confirmation the take-back broke", "23514", "load_execution_tender_load_plan",
		`UPDATE cargo_phy.load_execution SET state='CLOSED',closed_by='raw-1',closed_at=(SELECT max(l.loaded_at) FROM cargo_phy.load_line l
          WHERE l.tenant_id=$1 AND l.execution_id='X-T'),closed_entered_at=now(),close_evidence_source='PVG-TERMINAL',close_evidence_reference='JJD-RAW',
          close_evidence_occurred_at=(SELECT max(l.loaded_at) FROM cargo_phy.load_line l WHERE l.tenant_id=$1 AND l.execution_id='X-T')
          WHERE tenant_id=$1 AND execution_id='X-T'`)
	confirmed := weighed.Add(time.Minute)
	if r, err := f.module.ConfirmBookingLoadPlan(ctx, f.confirmPlan("confirm-2", confirmed)); err != nil || r.ItemNo != 2 {
		t.Fatalf("confirmed again: %+v %v", r, err)
	}
	p = f.loadPlan(t)
	if !p.Holds || p.Latest == nil || len(p.Latest.ULDs) != 2 || p.Latest.ULDs[0].ReweighingNo != 1 || p.Latest.ULDs[0].CargoKg != 275 ||
		p.ULDGrams != 575_000 || p.LooseGrams != 100_000 {
		t.Fatalf("the plan confirmed on the re-weighing: %+v", p)
	}
	ok(t, 4)(f.module.CloseLoadExecution(ctx, api.CloseLoadExecution{CommandID: "close-x-t", TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-T",
		ExpectedRevision: 3, Evidence: api.Evidence{Source: "PVG-TERMINAL", Reference: "JJD-1", OccurredAt: confirmed}, OccurredAt: confirmed}))
	got, err := f.module.GetPhysicalLoadEvidence(ctx, api.GetPhysicalLoadEvidence{TenantID: f.tenant, ShipmentID: "SH-1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, tx := range got.Tenders {
		if tx.ExecutionID == "X-B1" && (tx.LoadedPacks != 4 || tx.HandedOverAt.IsZero()) {
			t.Fatalf("the PMC in FUL's evidence: %+v", tx)
		}
	}
	basis, err := f.module.GetPhysicalCostBasis(ctx, api.GetPhysicalCostBasis{TenantID: f.tenant, ConsolidationID: "C-1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range basis.Houses {
		if h.ShipmentID == "SH-1" && h.TakenBack != nil {
			t.Fatalf("SH-1's cartons taken back and tendered loose in the consolidation left nothing (八.10): %+v", h.TakenBack)
		}
	}
	// V2.132: the ULD consolidation is reconciled now (the audit's TB-N2); take-backs and re-weighings stay recordable after
	// it (the owner's sixteenth decision, 八.10a 1 corrected: a reconciliation is not reopened yet)
	reconciled := confirmed.Add(time.Minute)
	ok(t, 5)(f.module.ReconcileConsolidation(ctx, api.ReconcileConsolidation{CommandID: "reconcile-3", TenantID: f.tenant, ActorID: "ops-1",
		ConsolidationID: "C-1", ExpectedRevision: 4, OccurredAt: reconciled}))
	late := reconciled.Add(time.Hour)
	ok(t, 12)(f.module.RecordCargoUnloaded(ctx, api.RecordCargoUnloaded{CommandID: "back-late", TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-B1",
		ExpectedRevision: 11, LineNo: 1, Packs: 1, Reason: "OFFLOADED_BY_FORWARDER", GrossWeight: kgm(50), Evidence: evidence("back-late", late),
		OccurredAt: late}))
}

// TestAULDIsTakenBackWholeOnPostgres: the airline offloads the first PMC and returns it (整板取回): the take-back reopens
// it, so its packs are no longer tendered, it takes no carrier's evidence and the consolidation is not reconciled; a
// carton comes off it as taken back and goes loose, the PMC is weighed and completed again, the plan confirmed again,
// and it is handed over on its new completion.
func TestAULDIsTakenBackWholeOnPostgres(t *testing.T) {
	ctx := context.Background()
	f, at := handedOverPMCs(t)
	ok(t, 9)(f.module.RecordCarrierLoadEvidence(ctx, f.carrierReport("fsu-ofld", "X-B1", 8, api.CarrierOffloaded, 6, "MU587/02DEC", at)))
	back := at.Add(time.Hour)
	take := api.TakeBackULD{CommandID: "take-1", TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-B1", ExpectedRevision: 9,
		Reason: "the flight is cancelled; the PMC comes back", Evidence: api.Evidence{Source: "PVG-TERMINAL", Reference: "RET-1", OccurredAt: back},
		OccurredAt: back}
	if r := ok(t, 10)(f.module.TakeBackULD(ctx, take)); r.ItemNo != 1 {
		t.Fatalf("the take-back's receipt: %+v", r)
	}
	if _, err := f.module.TakeBackULD(ctx, api.TakeBackULD{CommandID: "take-2", TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-B1",
		ExpectedRevision: 10, Reason: "again", Evidence: api.Evidence{Source: "PVG-TERMINAL", Reference: "RET-2", OccurredAt: back}, OccurredAt: back}); !errors.Is(err,
		api.ErrRejected) {
		t.Fatalf("taken back twice: %v", err)
	}
	x := f.execution(t, "X-B1")
	if x.State != api.ExecutionLoading || len(x.BuildUp.TakeBacks) != 1 || len(x.BuildUp.Reopens) != 1 || x.BuildUp.Completion != nil ||
		x.BuildUp.Effective != nil {
		t.Fatalf("taken back: %s %+v", x.State, x.BuildUp)
	}
	if n := f.outboxCount(t, api.ULDTakenBack); n != 1 {
		t.Fatalf("taken back published %d times", n)
	}
	got, err := f.module.GetPhysicalLoadEvidence(ctx, api.GetPhysicalLoadEvidence{TenantID: f.tenant, ShipmentID: "SH-1"})
	if err != nil || len(got.Tenders) != 1 || !got.Tenders[0].HandedOverAt.IsZero() {
		t.Fatalf("the PMC returned in FUL's evidence: %+v %v", got.Tenders, err)
	}
	if _, err = f.module.RecordCarrierLoadEvidence(ctx, f.carrierReport("fsu-dep", "X-B1", 10, api.CarrierDeparted, 6, "MU589/03DEC", back)); !errors.Is(err,
		api.ErrRejected) {
		t.Fatalf("the carrier's evidence on a PMC returned: %v", err)
	}
	if _, err = f.module.ReconcileConsolidation(ctx, api.ReconcileConsolidation{CommandID: "reconcile-1", TenantID: f.tenant, ActorID: "ops-1",
		ConsolidationID: "C-1", ExpectedRevision: 4, OccurredAt: back}); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("reconciled with a PMC returned: %v", err)
	}
	if p := f.loadPlan(t); p.Holds || !strings.Contains(strings.Join(p.Blocks, "; "), "the ULD of unit 1 holds cargo and is not completed") {
		t.Fatalf("the plan with a PMC returned: %+v", p.Blocks)
	}
	ok(t, 11)(f.module.RecordCargoUnloaded(ctx, api.RecordCargoUnloaded{CommandID: "off-1", TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-B1",
		ExpectedRevision: 10, LineNo: 1, Packs: 1, Reason: "OFFLOADED_BY_FORWARDER", GrossWeight: kgm(50), Evidence: evidence("off-1", back), OccurredAt: back}))
	again := back.Add(time.Hour)
	ok(t, 12)(f.module.WeighBuildUp(ctx, api.WeighBuildUp{CommandID: "weigh-again", TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-B1",
		ExpectedRevision: 11, GrossKg: 375, Scale: "WH-1 platform scale", Ticket: evidence("weigh-again", again), OccurredAt: again}))
	complete := f.completeULD("complete-again", "X-B1", 12)
	complete.Tag.OccurredAt, complete.OccurredAt = again, again
	ok(t, 13)(f.module.CompleteBuildUp(ctx, complete))
	f.tender(t, "X-T", "C-1", again) // the carton taken back goes loose
	ok(t, 3)(f.module.RecordCargoLoaded(ctx, f.load("load-x-t", "X-T", 2, "L-1", 1, again)))
	ok(t, 4)(f.module.ConfirmBookingLoadPlan(ctx, f.confirmPlan("confirm-2", again)))
	hand := f.handOver("hand-again", "X-B1", 13, again)
	ok(t, 14)(f.module.HandOverULD(ctx, hand))
	x = f.execution(t, "X-B1")
	if len(x.BuildUp.HandOvers) != 2 || x.BuildUp.HandOvers[1].CompletionNo != 2 || x.BuildUp.Effective == nil || x.BuildUp.Effective.CargoKg != 250 {
		t.Fatalf("handed over again: %+v %+v", x.BuildUp.HandOvers, x.BuildUp.Effective)
	}
	ok(t, 15)(f.module.RecordCarrierLoadEvidence(ctx, f.carrierReport("fsu-dep-2", "X-B1", 14, api.CarrierDeparted, 5, "MU589/03DEC", again)))
	// V2.135 (TB-L1; the review's M2): the airline holds the PMC on its second hand-over; packs taken back from it past PHY
	// are dated not before that hand-over, though one before it (the first) is earlier still
	between := "'" + at.Add(30*time.Minute).Format(time.RFC3339Nano) + "'"
	f.refused(t, "packs taken back dated between the two hand-overs", "23514", "reversal_line_build_up_taken_back",
		`INSERT INTO cargo_phy.reversal_line (tenant_id,execution_id,reversal_no,line_no,packs,gross_weight,reason,evidence_source,evidence_reference,
          evidence_occurred_at,reversed_by,reversed_at,entered_at,weighed_weight) SELECT $1,'X-B1',(SELECT max(r.reversal_no)+1 FROM cargo_phy.reversal_line r
          WHERE r.tenant_id=$1 AND r.execution_id='X-B1'),1,1,50,'OFFLOADED_BY_FORWARDER','x','x',`+between+`,'ops-1',`+between+`,now(),50`)
}

// TestULDTakeBackDatabaseRules writes take-backs, re-weighings and reversals past PHY, each refused by its rule, and
// each written as PHY writes it.
func TestULDTakeBackDatabaseRules(t *testing.T) {
	f, _ := handedOverPMCs(t)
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
	takeBack := func(x string, at string) string {
		return fmt.Sprintf(`INSERT INTO cargo_phy.build_up_takeback (tenant_id,execution_id,completion_no,reason,evidence_source,evidence_reference,
          evidence_occurred_at,taken_back_by,taken_back_at,entered_at) VALUES ($1,'%s',1,'returned','PVG-TERMINAL','RET',%s,'ops-1',%s,now())`, x, at, at)
	}
	reopen := `INSERT INTO cargo_phy.build_up_reopen (tenant_id,execution_id,completion_no,reason,reopened_by,reopened_at,entered_at,tag_reference,
          tag_sha256,tag_occurred_at,closed_by,closed_at,closed_entered_at) SELECT tenant_id,execution_id,1,'returned','ops-1',now(),now(),
          close_evidence_reference,close_evidence_sha256,close_evidence_occurred_at,closed_by,closed_at,closed_entered_at FROM cargo_phy.load_execution
          WHERE tenant_id=$1 AND execution_id='X-B1'`
	toLoading := `UPDATE cargo_phy.load_execution SET state='LOADING',closed_by=NULL,closed_at=NULL,closed_entered_at=NULL,close_evidence_source=NULL,
          close_evidence_reference=NULL,close_evidence_sha256=NULL,close_evidence_occurred_at=NULL WHERE tenant_id=$1 AND execution_id='X-B1'`
	// X-B1: 425 kg gross, tare 110, nets 15, 300 kg of cargo, nothing off it yet: expected 300,000 g
	reweighing := func(no, seen int, gross, expected int64, variance bool, accepted string) string {
		cargo := gross - 125
		tol := max(expected*200/10000, 5000)
		return fmt.Sprintf(`INSERT INTO cargo_phy.build_up_reweighing (tenant_id,execution_id,reweighing_no,completion_no,reversals_seen,weighed_by_party,
          evidence_source,evidence_reference,evidence_occurred_at,gross_kg,tare_kg,nets_kg,cargo_kg,expected_g,tolerance_bp,tolerance_floor_kg,
          settings_version,tolerance_g,variance,recorded_by,recorded_at,entered_at,accepted_by,accepted_at,accept_entered_at,accept_reason)
          VALUES ($1,'X-B1',%d,1,%d,'AIRLINE','MU-CARGO','RWG',now(),%d,110,15,%d,%d,200,5,1,%d,%t,'ops-1',now(),now(),%s)`, no, seen, gross, cargo,
			expected, tol, variance, accepted)
	}
	open := "NULL,NULL,NULL,NULL"
	takenBack := func(packs, weight int64) string {
		return fmt.Sprintf(`INSERT INTO cargo_phy.reversal_line (tenant_id,execution_id,reversal_no,line_no,packs,gross_weight,reason,evidence_source,
          evidence_reference,evidence_occurred_at,reversed_by,reversed_at,entered_at,weighed_weight) VALUES ($1,'X-B1',1,1,%d,%d,'%%s','x','x',now(),
          'ops-1',now(),now(),%d)`, packs, weight, weight)
	}
	beforeHandOver := "'" + f.at.Add(4*time.Hour+30*time.Minute).Format(time.RFC3339Nano) + "'"
	handOverAt := "'" + f.at.Add(5*time.Hour).Format(time.RFC3339Nano) + "'"
	takenEarly := `INSERT INTO cargo_phy.reversal_line (tenant_id,execution_id,reversal_no,line_no,packs,gross_weight,reason,evidence_source,
          evidence_reference,evidence_occurred_at,reversed_by,reversed_at,entered_at,weighed_weight) VALUES ($1,'X-B1',1,1,2,100,'OFFLOADED_BY_FORWARDER',
          'x','x',` + beforeHandOver + `,'ops-1',` + beforeHandOver + `,now(),100)`
	for name, tc := range map[string]struct {
		stmts []string
		want  string
	}{
		"a take-back without its reopening":      {[]string{takeBack("X-B1", "now()")}, "23514 build_up_takeback_reopened"},
		"a take-back dated before the hand-over": {[]string{takeBack("X-B1", beforeHandOver)}, "23514 build_up_takeback_rules"},
		// V2.135 (RP-L11): not at the hand-over's instant either
		"a take-back at the hand-over's instant": {[]string{takeBack("X-B1", handOverAt), reopen, toLoading}, "23514 build_up_takeback_rules"},
		"a take-back's receipt before the hand-over": {[]string{strings.Replace(takeBack("X-B1", "now()"), "'RET',now()", "'RET',"+beforeHandOver, 1), reopen,
			toLoading}, "23514 build_up_takeback_rules"},
		"packs taken back dated before the hand-over": {[]string{takenEarly}, "23514 reversal_line_build_up_taken_back"},
		"a take-back of a ULD never handed over":      {[]string{strings.Replace(takeBack("X-B1", "now()"), "'X-B1',1", "'X-B1',2", 1)}, "23503|23514 build_up_takeback_rules"},
		"a re-weighing expecting another cargo":       {[]string{reweighing(1, 0, 425, 290_000, false, open)}, "23514 build_up_reweighing_rules"},
		"a re-weighing seeing no reversal":            {[]string{reweighing(1, 1, 425, 300_000, false, open)}, "23514 build_up_reweighing_rules"},
		"a re-weighing numbered out of order":         {[]string{reweighing(2, 0, 425, 300_000, false, open)}, "23514 build_up_reweighing_rules"},
		"a re-weighing hiding its variance":           {[]string{reweighing(1, 0, 500, 300_000, false, open)}, "23514 build_up_reweighing_variance"},
		"a re-weighing written accepted":              {[]string{reweighing(1, 0, 500, 300_000, true, "'sup-1',now(),now(),'ok'")}, "23514 build_up_reweighing_rules"},
		"a reversal off a held ULD not taken back":    {[]string{fmt.Sprintf(takenBack(2, 100), "MISLOADED")}, "23514"},
		"another tenant's re-weighing": {[]string{strings.Replace(reweighing(1, 0, 425, 300_000, false, open), "($1,", "($1 || '-x',", 1)},
			"42501|23503|23514"},
	} {
		if got := refused(run(tc.stmts...)); !matches(got, tc.want) {
			t.Errorf("%s: refused as %q, want %q", name, got, tc.want)
		}
	}
	// as PHY writes them: 2 cartons taken back weighed at 100 kg, the re-weighing at 325 kg (200 kg as expected), a second
	// one at 400 kg (a variance) and its acceptance
	if err := run(fmt.Sprintf(takenBack(2, 100), "OFFLOADED_BY_FORWARDER")); err != nil {
		t.Fatalf("2 cartons taken back from a ULD the airline holds: %v", err)
	}
	// V2.135 (TB-L1): a take-back is not dated before the packs taken back off the ULD (nor the acceptances of its weighings)
	if got := refused(run(takeBack("X-B1", "'"+f.at.Add(6*time.Hour).Format(time.RFC3339Nano)+"'"), reopen, toLoading)); !matches(got,
		"23514 build_up_takeback_rules") {
		t.Errorf("a take-back dated before the packs taken back: refused as %q", got)
	}
	if err := run(reweighing(1, 1, 325, 200_000, false, open)); err != nil {
		t.Fatalf("a re-weighing as PHY writes it: %v", err)
	}
	if err := run(reweighing(2, 1, 400, 200_000, true, open),
		`UPDATE cargo_phy.build_up_reweighing SET accepted_by='sup-1',accepted_at=now(),accept_entered_at=now(),accept_reason='ok'
          WHERE tenant_id=$1 AND execution_id='X-B1' AND reweighing_no=2`); err != nil {
		t.Fatalf("a variance written and accepted: %v", err)
	}
	for name, tc := range map[string]struct {
		stmts []string
		want  string
	}{
		"a re-weighing changed": {[]string{`UPDATE cargo_phy.build_up_reweighing SET gross_kg=1 WHERE tenant_id=$1 AND reweighing_no=1`}, "42501|23001|23514"},
		"a re-weighing deleted": {[]string{`DELETE FROM cargo_phy.build_up_reweighing WHERE tenant_id=$1`}, "42501|23001"},
	} {
		if got := refused(run(tc.stmts...)); !matches(got, tc.want) {
			t.Errorf("%s: refused as %q, want %q", name, got, tc.want)
		}
	}
	if got := refused(run(strings.Replace(reweighing(3, 1, 400, 275_000, false, open), "'RWG',now()", "'RWG',"+beforeHandOver, 1))); !matches(got,
		"23514 build_up_reweighing_rules") {
		t.Errorf("a re-weighing's ticket before the packs taken back: refused as %q", got)
	}
	if err := run(takeBack("X-B1", "now()"), reopen, toLoading); err != nil {
		t.Fatalf("a take-back as PHY writes it: %v", err)
	}
	if got := refused(run(`UPDATE cargo_phy.build_up_takeback SET reason='x' WHERE tenant_id=$1`)); !matches(got, "42501|23001") {
		t.Errorf("a take-back changed: refused as %q", got)
	}
	if got := refused(run(reweighing(3, 1, 400, 275_000, false, open))); !matches(got, "23514 build_up_reweighing_rules") {
		t.Errorf("a re-weighing of a ULD returned: refused as %q", got)
	}
	if x := f.execution(t, "X-B1"); x.State != api.ExecutionLoading || len(x.BuildUp.TakeBacks) != 1 || len(x.BuildUp.Reweighings) != 2 {
		t.Fatalf("written past PHY, read back: %s %+v", x.State, x.BuildUp)
	}
}

// V2.125's review (L3): the whole of a line taken back from a ULD the airline holds, weighed beyond the tolerance, is a
// discrepancy accepted while the airline holds the ULD.
func TestATakeBackDiscrepancyIsAcceptedWhileTheAirlineHoldsTheULD(t *testing.T) {
	ctx := context.Background()
	f, at := handedOverPMCs(t)
	back := at.Add(time.Hour)
	ok(t, 9)(f.module.RecordCargoUnloaded(ctx, api.RecordCargoUnloaded{CommandID: "back-all", TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-B2",
		ExpectedRevision: 8, LineNo: 1, Packs: 6, Reason: "OFFLOADED_BY_FORWARDER", GrossWeight: kgm(400), Evidence: evidence("back-all", back),
		OccurredAt: back}))
	if x := f.execution(t, "X-B2"); len(x.Reversals) != 1 || x.Reversals[0].Weighing == nil || !x.Reversals[0].Weighing.Variance {
		t.Fatalf("the whole line weighed off: %+v", x.Reversals)
	}
	ok(t, 10)(f.module.AcceptUnloadWeighing(ctx, api.AcceptUnloadWeighing{CommandID: "accept-back", TenantID: f.tenant, ActorID: "sup-1", ExecutionID: "X-B2",
		ExpectedRevision: 9, ReversalNo: 1, Reason: "the terminal's scale", OccurredAt: back}))
}
