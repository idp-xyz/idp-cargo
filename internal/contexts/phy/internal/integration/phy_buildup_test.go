//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	phymodule "go.idp.xyz/idp-cargo/internal/contexts/phy"
	"go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// V2.122, stage 5: the build-up of a ULD and its completion on PostgreSQL.

func (f *fixture) buildUpModule(t *testing.T, lowerDeckKg int64) *phymodule.Module {
	t.Helper()
	f.plans = newPlanStub()
	m, err := phymodule.New(f.db, f.ful, policy{}, phymodule.WithLocations(locationStub{}), phymodule.WithEquipment(equipmentStub{}),
		phymodule.WithULDLimits(uldStub{f: f, t: t, booked: true, lowerDeckKg: lowerDeckKg}), phymodule.WithLoadPlanSource(f.plans))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// buildUpDay is the air consolidation C-1 (PVG-JFK) with two PMCs planned against the booking BK-1 (units 1 and 2,
// main deck: the airline's 6,804 kg, the booking's 6,800 kg gross and 6,680 kg cargo), SH-1 and SH-2 attached and C-1
// CLOSED at revision 4; their lots L-1 and L-2 of 6 cartons received at the warehouse, weighed at 300 kg and 1 m³,
// screened and completed; and the build-up X-B1 of unit 1 loading L-1's 6 cartons (revision 3). lowerDeckKg is the
// booking's gross limit on the lower deck too (0: none).
func buildUpDay(t *testing.T, lowerDeckKg int64) *fixture {
	t.Helper()
	ctx := context.Background()
	f := newFixture(t)
	f.module = f.buildUpModule(t, lowerDeckKg)
	f.create(t, "C-1")
	for i := range 2 {
		ok(t, int64(2+i))(f.module.PlanLoadUnit(ctx, api.PlanLoadUnit{CommandID: fmt.Sprint("plan-", i), TenantID: f.tenant, ActorID: "ops-1",
			ConsolidationID: "C-1", ExpectedRevision: int64(1 + i), Kind: api.LoadUnitULD, TypeCode: "PMC", OccurredAt: f.at.Add(time.Hour)}))
	}
	for i, shipment := range []string{"SH-1", "SH-2"} {
		if _, err := f.module.AttachHouse(ctx, f.attach(fmt.Sprint("attach-", i), "C-1", shipment, 0)); err != nil {
			t.Fatal(err)
		}
		f.ful.allocate(shipment, "C-1")
	}
	ok(t, 4)(f.module.CloseConsolidation(ctx, f.closeCmd("close", "C-1", 3)))
	at := f.at.Add(3 * time.Hour)
	for i, lot := range []string{"L-1", "L-2"} {
		ok(t, 1)(f.module.ReceiveCargo(ctx, f.receive("rcv-"+lot, lot, fmt.Sprint("SH-", i+1), 0, 6, api.ConditionGood, at)))
		ok(t, 2)(f.module.RecordCargoMeasurement(ctx, api.RecordCargoMeasurement{CommandID: "measure-" + lot, TenantID: f.tenant, ActorID: "ops-1",
			LotID: lot, ExpectedRevision: 1, GrossWeight: kgm(300), Volume: kernel.Quantity{Unit: "MTQ", Amount: 1}, Method: api.MethodScale,
			Evidence: evidence("measure-"+lot, at), OccurredAt: at}))
		ok(t, 3)(f.module.RecordScreeningResult(ctx, api.RecordScreeningResult{CommandID: "screen-" + lot, TenantID: f.tenant, ActorID: "ops-1", LotID: lot,
			ExpectedRevision: 2, Outcome: api.ScreeningPassed, Screener: "PVG security station", Method: "XRAY", Reference: "SC-" + lot,
			Evidence: api.Evidence{Source: "PVG-SECURITY", Reference: "SC-" + lot, OccurredAt: at}, OccurredAt: at}))
		ok(t, 4)(f.module.CompleteReceipt(ctx, api.CompleteReceipt{CommandID: "complete-" + lot, TenantID: f.tenant, ActorID: "ops-1", LotID: lot,
			ExpectedRevision: 3, OccurredAt: at.Add(10 * time.Minute)}))
	}
	f.openBuildUp(t, "X-B1", 1, "L-1")
	return f
}

var at4h = 4 * time.Hour

// openBuildUp opens the build-up of a unit at the warehouse, starts it and loads all 6 cartons of a lot (revision 3).
func (f *fixture) openBuildUp(t *testing.T, x string, unit int, lot string) {
	t.Helper()
	ctx, at := context.Background(), f.at.Add(at4h)
	ok(t, 1)(f.module.OpenLoadExecution(ctx, api.OpenLoadExecution{CommandID: "open-" + x, TenantID: f.tenant, ActorID: "ops-1", ExecutionID: x,
		ConsolidationID: "C-1", Kind: api.ExecutionBuildUp, Facility: warehouse, LoadUnitNo: unit, OccurredAt: at}))
	ok(t, 2)(f.module.StartLoading(ctx, api.StartLoading{CommandID: "start-" + x, TenantID: f.tenant, ActorID: "ops-1", ExecutionID: x,
		ExpectedRevision: 1, OccurredAt: at}))
	if lot != "" {
		ok(t, 3)(f.module.RecordCargoLoaded(ctx, f.load("load-"+x, x, 2, lot, 6, at)))
	}
}

func (f *fixture) recordULD(command, x string, expected int64, number string) api.RecordBuildUpULD {
	return api.RecordBuildUpULD{CommandID: command, TenantID: f.tenant, ActorID: "ops-1", ExecutionID: x, ExpectedRevision: expected, ULDNumber: number,
		Owner: api.ULDOwnerAirline, TareKg: 110, NetsKg: 15, OccurredAt: f.at.Add(at4h)}
}

func (f *fixture) checkULD(command, x string, expected int64, passed bool, note string) api.RecordServiceabilityCheck {
	return api.RecordServiceabilityCheck{CommandID: command, TenantID: f.tenant, ActorID: "ops-1", ExecutionID: x, ExpectedRevision: expected,
		Passed: passed, Note: note, Evidence: evidence(command, f.at.Add(at4h)), OccurredAt: f.at.Add(at4h)}
}

func (f *fixture) weighULD(command, x string, expected, gross int64) api.WeighBuildUp {
	return api.WeighBuildUp{CommandID: command, TenantID: f.tenant, ActorID: "ops-1", ExecutionID: x, ExpectedRevision: expected, GrossKg: gross,
		Scale: "WH-1 platform scale", Ticket: evidence(command, f.at.Add(at4h)), OccurredAt: f.at.Add(at4h)}
}

// completeULD completes X with its position waiting for the airline.
func (f *fixture) completeULD(command, x string, expected int64) api.CompleteBuildUp {
	return api.CompleteBuildUp{CommandID: command, TenantID: f.tenant, ActorID: "ops-1", ExecutionID: x, ExpectedRevision: expected, ContourPassed: true,
		Contour: "Q7", PositionPending: true, TagDestination: "JFK", Tag: api.Evidence{Source: "PHOTO", Reference: "TAG-" + x, OccurredAt: f.at.Add(at4h)},
		OccurredAt: f.at.Add(at4h)}
}

// readyULD records X's PMC (PMC12345MU or the number given), a passed check and a weighing of gross from revision 3.
func (f *fixture) readyULD(t *testing.T, x, number string, gross int64) {
	t.Helper()
	ctx := context.Background()
	ok(t, 4)(f.module.RecordBuildUpULD(ctx, f.recordULD("uld-"+x, x, 3, number)))
	ok(t, 5)(f.module.RecordServiceabilityCheck(ctx, f.checkULD("check-"+x, x, 4, true, "")))
	ok(t, 6)(f.module.WeighBuildUp(ctx, f.weighULD("weigh-"+x, x, 5, gross)))
}

// TestBuildUpOnPostgres builds up a PMC with SH-1's 6 cartons: its ULD, check and weighing (425 kg against 425 kg
// expected, within PHY's default tolerance of 2% and 5 kg), and its completion under the booking's 6,800 kg: the
// execution CLOSED with the ULD tag, the completion read back, the events published, and the consolidation no longer
// reopened.
func TestBuildUpOnPostgres(t *testing.T) {
	ctx := context.Background()
	f := buildUpDay(t, 0)
	if _, err := f.module.OpenLoadExecution(ctx, api.OpenLoadExecution{CommandID: "open-again", TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-B9",
		ConsolidationID: "C-1", Kind: api.ExecutionBuildUp, Facility: warehouse, LoadUnitNo: 1, OccurredAt: f.at.Add(at4h)}); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("a second build-up of unit 1: %v", err)
	}
	if _, err := f.module.WeighBuildUp(ctx, f.weighULD("weigh-early", "X-B1", 3, 425)); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("weighed before the ULD is recorded: %v", err)
	}
	if _, err := f.module.CompleteBuildUp(ctx, f.completeULD("complete-early", "X-B1", 3)); !errors.Is(err, api.ErrRejected) ||
		!strings.Contains(err.Error(), "the ULD is not recorded") || !strings.Contains(err.Error(), "serviceability check is not made") ||
		!strings.Contains(err.Error(), "not weighed") {
		t.Fatalf("a draft completed: %v", err)
	}
	if r := ok(t, 4)(f.module.RecordBuildUpULD(ctx, f.recordULD("uld-1", "X-B1", 3, "PMC12345MU"))); r.ItemNo != 1 {
		t.Fatalf("the ULD record: %+v", r)
	}
	if replay, err := f.module.RecordBuildUpULD(ctx, f.recordULD("uld-1", "X-B1", 3, "PMC12345MU")); err != nil || replay.NewRevision != 4 {
		t.Fatalf("replay: %+v %v", replay, err)
	}
	if _, err := f.module.RecordBuildUpULD(ctx, f.recordULD("uld-ake", "X-B1", 4, "AKE12345MU")); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("an AKE's number on a PMC: %v", err)
	}
	ok(t, 5)(f.module.RecordServiceabilityCheck(ctx, f.checkULD("check-1", "X-B1", 4, true, "")))
	ok(t, 6)(f.module.WeighBuildUp(ctx, f.weighULD("weigh-1", "X-B1", 5, 425)))
	x := f.execution(t, "X-B1")
	w := x.BuildUp.Weighings[0]
	if w.ExpectedKg != 425 || w.ToleranceKg != 8 || w.Variance || w.Estimated || w.SettingsVersion != 0 || w.EnteredAt.IsZero() {
		t.Fatalf("the weighing: %+v", w)
	}
	if _, err := f.module.ReopenConsolidation(ctx, api.ReopenConsolidation{CommandID: "reopen-0", TenantID: f.tenant, ActorID: "ops-1", ConsolidationID: "C-1",
		ExpectedRevision: 4, Reason: "a late house", OccurredAt: f.at.Add(3 * time.Hour)}); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("a reopen dated before the build-up's changes: %v", err)
	}
	ok(t, 7)(f.module.CompleteBuildUp(ctx, f.completeULD("complete-1", "X-B1", 6)))
	x = f.execution(t, "X-B1")
	c := x.BuildUp.Completion
	if x.State != api.ExecutionClosed || x.CloseEvidence.Source != api.EvidenceULDTag || x.CloseEvidence.Reference != "PMC12345MU" || c == nil ||
		c.GrossKg != 425 || c.CargoKg != 300 || c.ChargeableKg != 300 || c.DeductedTareKg != 110 || c.LimitKg != 6800 || c.LimitSource != "BOOKING" ||
		!c.PositionPending || c.TagDestination != "JFK" || c.EnteredAt.IsZero() {
		t.Fatalf("the completion: %+v %+v", x, c)
	}
	for _, e := range []string{api.BuildUpULDRecorded, api.ServiceabilityCheckRecorded, api.BuildUpWeighed, api.LoadExecutionClosed} {
		if n := f.outboxCount(t, e); n != 1 {
			t.Errorf("%s published %d times", e, n)
		}
	}
	if _, err := f.module.ReopenConsolidation(ctx, api.ReopenConsolidation{CommandID: "reopen-1", TenantID: f.tenant, ActorID: "ops-1", ConsolidationID: "C-1",
		ExpectedRevision: 4, Reason: "a late house", OccurredAt: f.at.Add(5 * time.Hour)}); !errors.Is(err, api.ErrRejected) ||
		!strings.Contains(err.Error(), "ULDs are built up") {
		t.Fatalf("a consolidation with a built ULD reopened: %v", err)
	}
	if _, err := f.module.CancelLoadExecution(ctx, f.cancelCmd("cancel-1", "X-B1", 7, "not needed", f.at.Add(5*time.Hour))); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("a completed build-up given up: %v", err)
	}
	if _, err := f.module.RecordCargoUnloaded(ctx, api.RecordCargoUnloaded{CommandID: "unload-1", TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-B1",
		ExpectedRevision: 7, LineNo: 1, Packs: 1, Reason: "MISLOADED", Evidence: evidence("unload-1", f.at.Add(5*time.Hour)),
		OccurredAt: f.at.Add(5 * time.Hour)}); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("a completed ULD unloaded: %v", err)
	}
	// not handed over yet: the evidence shows the build-up, which FUL does not count as tendered (V2.123 hands it over)
	got, err := f.module.GetPhysicalLoadEvidence(ctx, api.GetPhysicalLoadEvidence{TenantID: f.tenant, ShipmentID: "SH-1"})
	if err != nil || len(got.Tenders) != 1 || got.Tenders[0].Kind != api.ExecutionBuildUp || got.Tenders[0].LoadedPacks != 6 {
		t.Fatalf("the evidence: %+v %v", got.Tenders, err)
	}
}

// TestABuildUpStaysADraft: a weighing beyond the tolerance (500 kg against 425 kg) is a discrepancy; the completion is
// refused with it and a failed check, the reasons listed; accepted and checked again, the ULD completes.
func TestABuildUpStaysADraft(t *testing.T) {
	ctx := context.Background()
	f := buildUpDay(t, 0)
	ok(t, 4)(f.module.RecordBuildUpULD(ctx, f.recordULD("uld-1", "X-B1", 3, "PMC12345MU")))
	ok(t, 5)(f.module.RecordServiceabilityCheck(ctx, f.checkULD("check-1", "X-B1", 4, false, "a torn net")))
	if r := ok(t, 6)(f.module.WeighBuildUp(ctx, f.weighULD("weigh-1", "X-B1", 5, 500))); r.ItemNo != 1 {
		t.Fatalf("the weighing: %+v", r)
	}
	_, err := f.module.CompleteBuildUp(ctx, f.completeULD("complete-1", "X-B1", 6))
	for _, says := range []string{"PHY_BUILD_UP_INCOMPLETE", "the serviceability check failed: a torn net", "weighing 1: 500 kg against 425 kg expected"} {
		if !errors.Is(err, api.ErrRejected) || !strings.Contains(err.Error(), says) {
			t.Errorf("%q in %v", says, err)
		}
	}
	ok(t, 7)(f.module.AcceptBuildUpWeighing(ctx, api.AcceptBuildUpWeighing{CommandID: "accept-1", TenantID: f.tenant, ActorID: "sup-1", ExecutionID: "X-B1",
		ExpectedRevision: 6, WeighingNo: 1, Reason: "the shipper's pallets are heavier than declared", OccurredAt: f.at.Add(at4h)}))
	ok(t, 8)(f.module.RecordServiceabilityCheck(ctx, f.checkULD("check-2", "X-B1", 7, true, "")))
	ok(t, 9)(f.module.CompleteBuildUp(ctx, f.completeULD("complete-2", "X-B1", 8)))
	x := f.execution(t, "X-B1")
	if w := x.BuildUp.Weighings[0]; !w.Variance || w.AcceptedBy != "sup-1" || x.BuildUp.Completion.CargoKg != 375 || len(x.BuildUp.Checks) != 2 {
		t.Fatalf("accepted and completed: %+v", x.BuildUp)
	}
	if n := f.outboxCount(t, api.BuildUpWeighingAccepted); n != 1 {
		t.Fatalf("acceptance published %d times", n)
	}
}

// TestTheULDIsCheckedByItself (验收标准 八.2): the booking also limits a ULD on the lower deck to 400 kg. With its
// position waiting for the airline every deck's limit applies, and the PMC at 425 kg is refused; placed on the main
// deck it completes under 6,800 kg. The booking's whole allowance is not the completion's: the two PMCs complete at
// once. Until the ULDs are handed over (V2.124) the consolidation is not reconciled, by PHY or past it.
func TestTheULDIsCheckedByItself(t *testing.T) {
	ctx := context.Background()
	f := buildUpDay(t, 400)
	f.openBuildUp(t, "X-B2", 2, "L-2")
	f.readyULD(t, "X-B1", "PMC12345MU", 425)
	f.readyULD(t, "X-B2", "PMC12346MU", 425)
	if _, err := f.module.CompleteBuildUp(ctx, f.completeULD("complete-pending", "X-B1", 6)); !errors.Is(err, api.ErrRejected) ||
		!strings.Contains(err.Error(), "400 kg") {
		t.Fatalf("the lower deck's limit while the position waits: %v", err)
	}
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, x := range []string{"X-B1", "X-B2"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := f.completeULD("complete-"+x, x, 6)
			c.PositionPending = false
			_, errs[i] = f.module.CompleteBuildUp(ctx, c)
		}()
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil {
		t.Fatalf("each PMC within its own limits completes: %v, %v", errs[0], errs[1])
	}
	for _, x := range []string{"X-B1", "X-B2"} {
		if c := f.execution(t, x).BuildUp.Completion; c == nil || c.LimitKg != 6800 || c.PositionPending {
			t.Fatalf("%s: %+v", x, c)
		}
	}
	if _, err := f.module.ReconcileConsolidation(ctx, api.ReconcileConsolidation{CommandID: "reconcile", TenantID: f.tenant, ActorID: "ops-1",
		ConsolidationID: "C-1", ExpectedRevision: 4, OccurredAt: f.at.Add(5 * time.Hour)}); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("reconciled before the ULDs are handed over: %v", err)
	}
	err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
		_, err := e.Exec(ctx, `INSERT INTO cargo_phy.consolidation_version (tenant_id,consolidation_id,version_no,change,state,origin_code,
            origin_iata,destination_code,destination_iata,location_edition,planned_departure,house_cut_off,reason,written_by,written_at,entered_at)
            SELECT tenant_id,consolidation_id,version_no+1,'RECONCILED','RECONCILED',origin_code,origin_iata,destination_code,destination_iata,
              location_edition,planned_departure,house_cut_off,NULL,'ops-1',now(),now() FROM cargo_phy.consolidation_version
            WHERE tenant_id=$1 AND consolidation_id='C-1' ORDER BY version_no DESC LIMIT 1`, f.tenant)
		return err
	})
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.ConstraintName != "consolidation_reconcile_after_handover" {
		t.Fatalf("a reconciliation written past PHY: %v", err)
	}
}

// TestPacksUnloadedFromAULDAreWeighed (验收标准 八.4): 2 of the PMC's 6 cartons (300 kg) come off weighed at 110 kg,
// which they take, leaving 190 kg; the other 4 come off weighed at 200 kg: the line's ledger closes at the 190 kg it
// carried, the weighing kept against it, beyond PHY's tolerance (5 kg) a discrepancy, accepted with a reason. A tender's
// packs are not weighed off. Past PHY, each rule of the weighed reversal and of the unload weighing.
func TestPacksUnloadedFromAULDAreWeighed(t *testing.T) {
	ctx := context.Background()
	f := buildUpDay(t, 0)
	at := f.at.Add(5 * time.Hour)
	unload := func(command, x string, expected, packs, weighed int64) api.RecordCargoUnloaded {
		c := api.RecordCargoUnloaded{CommandID: command, TenantID: f.tenant, ActorID: "ops-1", ExecutionID: x, ExpectedRevision: expected, LineNo: 1,
			Packs: packs, Reason: "MISLOADED", Evidence: evidence(command, at), OccurredAt: at}
		if weighed > 0 {
			c.GrossWeight = kgm(weighed)
		}
		return c
	}
	if _, err := f.module.RecordCargoUnloaded(ctx, unload("unload-unweighed", "X-B1", 3, 2, 0)); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("a part unloaded unweighed: %v", err)
	}
	ok(t, 4)(f.module.RecordCargoUnloaded(ctx, unload("unload-2", "X-B1", 3, 2, 110)))
	ok(t, 5)(f.module.RecordCargoUnloaded(ctx, unload("unload-4", "X-B1", 4, 4, 200)))
	x := f.execution(t, "X-B1")
	if len(x.Reversals) != 2 || x.Reversals[0].GrossWeight != kgm(110) || x.Reversals[0].Weighed != kgm(110) || x.Reversals[0].Weighing != nil ||
		x.Reversals[1].GrossWeight != kgm(190) || x.Reversals[1].Weighed != kgm(200) || x.TenderedPacks != 0 {
		t.Fatalf("the reversals: %+v", x)
	}
	if w := x.Reversals[1].Weighing; w == nil || w.ExpectedGrams != 190_000 || w.WeighedGrams != 200_000 || w.ToleranceGrams != 5_000 || !w.Variance ||
		!w.Estimated {
		t.Fatalf("the unload weighing: %+v", w)
	}
	accept := func(command string, expected int64, no int) api.AcceptUnloadWeighing {
		return api.AcceptUnloadWeighing{CommandID: command, TenantID: f.tenant, ActorID: "sup-1", ExecutionID: "X-B1", ExpectedRevision: expected,
			ReversalNo: no, Reason: "the cartons took water in the rain", OccurredAt: at}
	}
	if _, err := f.module.AcceptUnloadWeighing(ctx, accept("accept-1", 5, 1)); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("a part's weighing accepted: %v", err)
	}
	ok(t, 6)(f.module.AcceptUnloadWeighing(ctx, accept("accept-2", 5, 2)))
	if w := f.execution(t, "X-B1").Reversals[1].Weighing; w.AcceptedBy != "sup-1" || w.AcceptReason == "" {
		t.Fatalf("accepted: %+v", w)
	}
	if n := f.outboxCount(t, api.UnloadWeighingAccepted); n != 1 {
		t.Fatalf("the acceptance published %d times", n)
	}
	f.openBuildUp(t, "X-B2", 2, "L-2")
	f.tender(t, "X-T", "C-1", f.at.Add(at4h))
	ok(t, 3)(f.module.RecordCargoLoaded(ctx, f.load("load-x-t", "X-T", 2, "L-1", 6, f.at.Add(at4h))))
	if _, err := f.module.RecordCargoUnloaded(ctx, unload("unload-t", "X-T", 3, 6, 300)); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("a tender's packs weighed off: %v", err)
	}
	reversal := func(x string, packs, gross int64, weighed string) string {
		return fmt.Sprintf(`INSERT INTO cargo_phy.reversal_line (tenant_id,execution_id,reversal_no,line_no,packs,gross_weight,reason,evidence_source,
          evidence_reference,evidence_occurred_at,reversed_by,reversed_at,entered_at,weighed_weight) VALUES ($1,'%s',1,1,%d,%d,'MISLOADED',
          'x','x',now(),'ops-1',now(),now(),%s)`, x, packs, gross, weighed)
	}
	// X-B2's whole line (6 cartons, 300 kg apportioned) weighed at 320 kg: PHY's default tolerance 2% and 5 kg gives 6,000 g
	weighing := func(expected, weighed, tolerance int64, variance bool, extra string) string {
		return fmt.Sprintf(`INSERT INTO cargo_phy.build_up_unload_weighing (tenant_id,execution_id,reversal_no,expected_g,weighed_g,tolerance_bp,
          tolerance_floor_kg,settings_version,tolerance_g,estimated,variance%s) VALUES ($1,'X-B2',1,%d,%d,200,5,0,%d,true,%t%s)`,
			strings.Split(extra+"|", "|")[0], expected, weighed, tolerance, variance, strings.Split(extra+"|", "|")[1])
	}
	exec := func(stmts ...string) error {
		return f.within(t, func(ctx context.Context, e bentopg.Executor) error {
			for _, s := range stmts {
				if _, err := e.Exec(ctx, s, f.tenant); err != nil {
					return err
				}
			}
			return nil
		})
	}
	for name, tc := range map[string]struct {
		stmts []string
		want  string
	}{
		"a part taking a share by pieces":                       {[]string{reversal("X-B2", 2, 100, "110")}, "reversal_line_build_up_weighed"},
		"a part unweighed":                                      {[]string{reversal("X-B2", 2, 100, "NULL")}, "reversal_line_build_up_weighed"},
		"a part weighing all the line":                          {[]string{reversal("X-B2", 2, 300, "300")}, "reversal_line_build_up_weighed"},
		"the whole line not its live weight":                    {[]string{reversal("X-B2", 6, 294, "294")}, "reversal_line_build_up_weighed"},
		"more packs than are live":                              {[]string{reversal("X-B2", 7, 300, "300")}, "reversal_line_build_up_weighed"},
		"a line from its lot's measure unloaded unweighed":      {[]string{reversal("X-B2", 6, 300, "NULL")}, "reversal_line_build_up_weighed"},
		"a tender's reversal weighed":                           {[]string{reversal("X-T", 6, 300, "300")}, "reversal_line_weighed"},
		"a whole line weighed otherwise, its weighing not kept": {[]string{reversal("X-B2", 6, 300, "320")}, "reversal_line_unload_weighing"},
		"an unload weighing of other weights": {[]string{reversal("X-B2", 6, 300, "320"), weighing(300_000, 330_000, 6_000, true, "")},
			"build_up_unload_weighing_rules"},
		"an unload weighing of a part": {[]string{reversal("X-B2", 2, 110, "110"), weighing(110_000, 110_000, 5_000, false, "")},
			"build_up_unload_weighing_rules"},
		"an unload weighing written accepted": {[]string{reversal("X-B2", 6, 300, "320"), weighing(300_000, 320_000, 6_000, true,
			",accepted_by,accepted_at,accept_entered_at,accept_reason|,'sup-1',now(),now(),'ok'")}, "build_up_unload_weighing_rules"},
		"an unload weighing of another tolerance": {[]string{reversal("X-B2", 6, 300, "320"), weighing(300_000, 320_000, 5_000, true, "")},
			"build_up_unload_weighing_tolerance"},
		"an unload weighing beyond its tolerance, said within": {[]string{reversal("X-B2", 6, 300, "320"), weighing(300_000, 320_000, 6_000, false, "")},
			"build_up_unload_weighing_variance"},
		"an unload weighing accepted again": {[]string{`UPDATE cargo_phy.build_up_unload_weighing SET accept_reason='again' WHERE tenant_id=$1`},
			"build_up_unload_weighing_rules"},
	} {
		var pgErr *pgconn.PgError
		err := exec(tc.stmts...)
		if !errors.As(err, &pgErr) || pgErr.ConstraintName != tc.want && !(tc.want == "build_up_unload_weighing_rules" && pgErr.Code == "23001") {
			t.Errorf("%s: %v, want %s", name, err, tc.want)
		}
	}
	// as PHY writes them, each on the whole line again (rolled back)
	rollback := errors.New("rolled back")
	for _, stmts := range [][]string{{reversal("X-B2", 2, 110, "110")}, {reversal("X-B2", 6, 300, "300")},
		{reversal("X-B2", 6, 300, "297"), weighing(300_000, 297_000, 6_000, false, "")}, {reversal("X-B2", 6, 300, "320"), weighing(300_000, 320_000, 6_000, true, "")}} {
		if err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
			for _, s := range stmts {
				if _, err := e.Exec(ctx, s, f.tenant); err != nil {
					return err
				}
			}
			return rollback
		}); !errors.Is(err, rollback) {
			t.Errorf("a weighed reversal as PHY writes it: %v", err)
		}
	}
}

// TestACompletedULDIsReworked (改装, 验收标准 八.3a 7): the completed PMC (425 kg) is reopened; 2 of its cartons come
// off weighed at 100 kg; the old weighing no longer holds; weighed again at 325 kg (200 kg left with the tare and the
// nets) it completes again as completion 2, the first kept with its reopening.
func TestACompletedULDIsReworked(t *testing.T) {
	ctx := context.Background()
	f := buildUpDay(t, 0)
	f.readyULD(t, "X-B1", "PMC12345MU", 425)
	ok(t, 7)(f.module.CompleteBuildUp(ctx, f.completeULD("complete-1", "X-B1", 6)))
	at := f.at.Add(5 * time.Hour)
	reopen := api.ReopenBuildUp{CommandID: "reopen-1", TenantID: f.tenant, ActorID: "sup-1", ExecutionID: "X-B1", ExpectedRevision: 7,
		Reason: "the booking is 100 kg over", OccurredAt: at}
	if r := ok(t, 8)(f.module.ReopenBuildUp(ctx, reopen)); r.ItemNo != 1 {
		t.Fatalf("the receipt: %+v", r)
	}
	if replay, err := f.module.ReopenBuildUp(ctx, reopen); err != nil || replay.NewRevision != 8 {
		t.Fatalf("replay: %+v %v", replay, err)
	}
	x := f.execution(t, "X-B1")
	if x.State != api.ExecutionLoading || x.BuildUp.Completion != nil || len(x.BuildUp.Completions) != 1 || len(x.BuildUp.Reopens) != 1 ||
		x.BuildUp.Reopens[0].Tag.Reference != "PMC12345MU" || x.BuildUp.Reopens[0].ClosedBy != "ops-1" || x.CloseEvidence.Source != "" {
		t.Fatalf("reopened: %+v", x)
	}
	ok(t, 9)(f.module.RecordCargoUnloaded(ctx, api.RecordCargoUnloaded{CommandID: "unload-1", TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-B1",
		ExpectedRevision: 8, LineNo: 1, Packs: 2, Reason: "MISLOADED", GrossWeight: kgm(100), Evidence: evidence("unload-1", at), OccurredAt: at}))
	again := f.completeULD("complete-2", "X-B1", 9)
	again.OccurredAt, again.Tag.OccurredAt = at, at
	if _, err := f.module.CompleteBuildUp(ctx, again); !errors.Is(err, api.ErrRejected) || !strings.Contains(err.Error(), "weighing") {
		t.Fatalf("completed again on the old weighing: %v", err)
	}
	weigh := f.weighULD("weigh-2", "X-B1", 9, 325)
	weigh.OccurredAt, weigh.Ticket.OccurredAt = at, at
	ok(t, 10)(f.module.WeighBuildUp(ctx, weigh))
	again.CommandID, again.ExpectedRevision = "complete-3", 10
	ok(t, 11)(f.module.CompleteBuildUp(ctx, again))
	x = f.execution(t, "X-B1")
	if c := x.BuildUp.Completion; x.State != api.ExecutionClosed || c == nil || c.No != 2 || c.CargoKg != 200 || len(x.BuildUp.Completions) != 2 ||
		x.BuildUp.Completions[0].CargoKg != 300 || len(x.BuildUp.Weighings) != 2 {
		t.Fatalf("completed again: %+v", x.BuildUp)
	}
	if n := f.outboxCount(t, api.BuildUpReopened); n != 1 {
		t.Fatalf("the reopening published %d times", n)
	}
}

// TestBuildUpDatabaseRules writes build-up rows past PHY on the application role, each refused by its rule, and one
// completion written as PHY writes it.
func TestBuildUpDatabaseRules(t *testing.T) {
	ctx := context.Background()
	f := buildUpDay(t, 0)
	f.readyULD(t, "X-B1", "PMC12345MU", 425)
	f.openBuildUp(t, "X-B2", 2, "")
	f.tender(t, "X-T", "C-1", f.at.Add(at4h))
	f.create(t, "C-2")
	ok(t, 2)(f.module.PlanLoadUnit(ctx, api.PlanLoadUnit{CommandID: "plan-c2", TenantID: f.tenant, ActorID: "ops-1", ConsolidationID: "C-2",
		ExpectedRevision: 1, Kind: api.LoadUnitULD, TypeCode: "PMC", OccurredAt: f.at.Add(time.Hour)}))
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
			if pgErr.ConstraintName == "" {
				t.Logf("refused without a constraint: %s", pgErr.Message)
			}
			return strings.TrimSpace(pgErr.Code+" "+pgErr.ConstraintName) + ": " + pgErr.Message
		}
		return ""
	}
	// matches says whether a refusal is one wanted: "code constraint" exactly, "code constraint: words" with its message
	// saying the words, a bare code as a prefix; alternatives apart by |
	matches := func(got, want string) bool {
		code, _, _ := strings.Cut(got, ": ")
		for _, w := range strings.Split(want, "|") {
			head, words, said := strings.Cut(w, ": ")
			if code == w || said && code == head && strings.Contains(got, words) || !strings.Contains(w, " ") && strings.HasPrefix(got, w) {
				return true
			}
		}
		return false
	}
	open := func(consolidation, unit, at string) string {
		return `INSERT INTO cargo_phy.load_execution (tenant_id,execution_id,consolidation_id,kind,transport_mode,facility_location,facility_code,load_unit_no,
          state,opened_by,opened_at,opened_entered_at) VALUES ($1,'X-RAW','` + consolidation + `','BUILD_UP','AIR','CNPVG','WH-1',` + unit + `,'OPEN','ops-1',` +
			at + `,now())`
	}
	uld := func(x string, no int, number, extra string) string {
		return `INSERT INTO cargo_phy.build_up_uld (tenant_id,execution_id,record_no,uld_number,owner,tare_kg,tare_includes_nets,nets_kg,straps_kg,
          recorded_by,recorded_at,entered_at` + strings.Split(extra, "|")[0] + `) VALUES ($1,'` + x + `',` + fmt.Sprint(no) + `,'` + number +
			`','AIRLINE',110,false,15,0,'ops-1',now(),now()` + strings.Split(extra+"|", "|")[1] + `)`
	}
	check := func(x string, no int, passed, note string) string {
		return `INSERT INTO cargo_phy.build_up_check (tenant_id,execution_id,check_no,passed,note,evidence_source,evidence_reference,evidence_occurred_at,
          checked_by,checked_at,entered_at,uld_record_no) VALUES ($1,'` + x + `',` + fmt.Sprint(no) + `,` + passed + `,` + note + `,'WMS','SVC',now(),'ops-1',
          now(),now(),1)`
	}
	// X-B1 (6 cartons, 300 kg, one line, no reversal) with its ULD record 1: 425 kg expected, a tolerance of 2%: 8,500 g
	weighing := func(x string, no, lines, reversals int, expected, tolerance int64, variance bool) string {
		return fmt.Sprintf(`INSERT INTO cargo_phy.build_up_weighing (tenant_id,execution_id,weighing_no,lines_seen,reversals_seen,uld_record_no,gross_kg,
          scale,ticket_source,ticket_reference,ticket_occurred_at,expected_g,tolerance_bp,tolerance_floor_kg,settings_version,tolerance_g,estimated,variance,
          weighed_by,weighed_at,entered_at) VALUES ($1,'%s',%d,%d,%d,1,430,'scale','WMS','T',now(),%d,200,5,0,%d,false,%v,'ops-1',now(),now())`,
			x, no, lines, reversals, expected, tolerance, variance)
	}
	// dangerous is a dangerous goods record of a lot, its items those given (V2.175)
	dangerous := func(lot string, no int, items string) string {
		return fmt.Sprintf(`INSERT INTO cargo_phy.dangerous_goods_record (tenant_id,lot_id,record_no,items,evidence_source,evidence_reference,evidence_occurred_at,
          recorded_by,recorded_at,entered_at) VALUES ($1,'%s',%d,'[%s]','DGD','D-%d',now(),'wh-1',now(),now())`, lot, no, items, no)
	}
	// completion is X-B1's completion as PHY writes it but for the cargo weight, completed at the SQL time given ("" now())
	completion := func(cargo int64, at string) string {
		if at == "" {
			at = "now()"
		}
		return fmt.Sprintf(`INSERT INTO cargo_phy.build_up_completion (tenant_id,execution_id,uld_record_no,check_no,weighing_no,contour_passed,contour,
          position_pending,tag_destination,gross_kg,cargo_kg,chargeable_kg,deducted_tare_kg,allowance_unverified,limit_kg,limit_source,completed_by,
          completed_at,entered_at,completion_no) VALUES ($1,'X-B1',1,1,1,true,'Q7',true,'JFK',425,%d,%d,110,false,6800,'BOOKING','ops-1',%s,now(),1)`,
			cargo, cargo, at)
	}
	fixed := "'" + f.at.Add(at4h).Format(time.RFC3339Nano) + "'"
	// a reversal of a line of X-B1; the whole of line 1 (6 cartons, 300 kg apportioned) weighed at 320 kg, with its unload
	// weighing (2% and 5 kg: 6,000 g; a discrepancy); a line of SH-2's 6 cartons onto X-B1, measured for it or apportioned
	reversalOf := func(line, no int, packs, gross int64, weighed string) string {
		return fmt.Sprintf(`INSERT INTO cargo_phy.reversal_line (tenant_id,execution_id,reversal_no,line_no,packs,gross_weight,reason,evidence_source,
          evidence_reference,evidence_occurred_at,reversed_by,reversed_at,entered_at,weighed_weight) VALUES ($1,'X-B1',%d,%d,%d,%d,'MISLOADED',
          'x','x',now(),'ops-1',now(),now(),%s)`, no, line, packs, gross, weighed)
	}
	wholeOff := reversalOf(1, 1, 6, 300, "320")
	offWeighing := `INSERT INTO cargo_phy.build_up_unload_weighing (tenant_id,execution_id,reversal_no,expected_g,weighed_g,tolerance_bp,tolerance_floor_kg,
          settings_version,tolerance_g,estimated,variance) VALUES ($1,'X-B1',1,300000,320000,200,5,0,6000,true,true)`
	lineOfSH2 := func(basis string) string {
		return `INSERT INTO cargo_phy.load_line (tenant_id,execution_id,line_no,consolidation_id,shipment_id,lot_id,entry_no,packs,gross_weight_unit,
          gross_weight,basis,evidence_source,evidence_reference,evidence_occurred_at,loaded_by,loaded_at,entered_at,measurement_no,condition)
          SELECT $1,'X-B1',2,'C-1','SH-2','L-2',1,6,'KGM',300,'` + basis + `','WMS','late',now(),'ops-1',now(),now(),NULL,'GOOD'`
	}
	hold := `INSERT INTO cargo_phy.hold_entry (tenant_id,execution_id,hold_no,reason,hold_text,evidence_source,evidence_reference,evidence_occurred_at,
          placed_by,placed_at,entered_at) VALUES ($1,'X-B1',1,'DAMAGE','a crushed carton','WMS','H-1',now(),'ops-1',now(),now())`
	closing := func(source, reference, at string) string {
		return `UPDATE cargo_phy.load_execution SET state='CLOSED',closed_by='ops-1',closed_at=` + at + `,closed_entered_at=now(),close_evidence_source='` +
			source + `',close_evidence_reference='` + reference + `',close_evidence_occurred_at=now() WHERE tenant_id=$1 AND execution_id='X-B1'`
	}
	for name, tc := range map[string]struct {
		stmts []string
		want  string
	}{
		"a build-up of an OPEN consolidation":  {[]string{open("C-2", "1", "now()")}, "23514 load_execution_build_up"},
		"a build-up dated before the close":    {[]string{open("C-1", "2", "'"+f.at.Add(time.Hour).Format(time.RFC3339Nano)+"'")}, "23514 load_execution_build_up"},
		"a second build-up of the unit":        {[]string{open("C-1", "1", "now()")}, "23505 load_execution_one_per_unit"},
		"a build-up without its unit":          {[]string{open("C-1", "NULL", "now()")}, "23514"},
		"a ULD record not the next":            {[]string{uld("X-B2", 2, "PMC12346MU", "")}, "23514 build_up_uld_record"},
		"a ULD of another type":                {[]string{uld("X-B2", 1, "AKE12346MU", "")}, "23514 build_up_uld_record"},
		"nets apart from a tare with them":     {[]string{strings.Replace(uld("X-B2", 1, "PMC12346MU", ""), "false,15", "true,15", 1)}, "23514 build_up_uld_nets"},
		"a marked gross below the tare":        {[]string{uld("X-B2", 1, "PMC12346MU", ",marked_max_gross_kg|,100")}, "23514 build_up_uld_marked"},
		"a ULD on a tender":                    {[]string{uld("X-T", 1, "PMC12346MU", "")}, "23514 build_up_uld_building"},
		"a failed check that says nothing":     {[]string{uld("X-B2", 1, "PMC12346MU", ""), check("X-B2", 1, "false", "NULL")}, "23514 build_up_check_failed"},
		"a check not the next":                 {[]string{check("X-B2", 2, "true", "NULL")}, "23514 build_up_check_record"},
		"a weighing before its ULD":            {[]string{weighing("X-B2", 1, 0, 0, 125_000, 5_000, true)}, "23514 build_up_weighing_record"},
		"a weighing of another expected gross": {[]string{weighing("X-B1", 2, 1, 0, 400_000, 8_000, true)}, "23514 build_up_weighing_record"},
		"a weighing that counts no line":       {[]string{weighing("X-B1", 2, 0, 0, 425_000, 8_500, false)}, "23514 build_up_weighing_record"},
		"a weighing of another tolerance":      {[]string{weighing("X-B1", 2, 1, 0, 425_000, 5_000, false)}, "23514 build_up_weighing_tolerance"},
		"a weighing beyond its tolerance, said within": {[]string{strings.Replace(weighing("X-B1", 2, 1, 0, 425_000, 8_500, false), ",430,", ",500,", 1)},
			"23514 build_up_weighing_variance"},
		"an acceptance of a weighing within tolerance": {[]string{`UPDATE cargo_phy.build_up_weighing SET accepted_by='sup-1',accepted_at=now(),
          accept_entered_at=now(),accept_reason='ok' WHERE tenant_id=$1 AND execution_id='X-B1'`}, "23514 build_up_weighing_accepted"},
		"a weighing changed": {[]string{`UPDATE cargo_phy.build_up_weighing SET gross_kg=1 WHERE tenant_id=$1`}, "42501|23001"},
		"an earlier weighing accepted": {[]string{strings.Replace(weighing("X-B1", 2, 1, 0, 425_000, 8_500, true), ",430,", ",500,", 1),
			`UPDATE cargo_phy.build_up_weighing SET accepted_by='sup-1',accepted_at=now(),accept_entered_at=now(),accept_reason='ok'
            WHERE tenant_id=$1 AND execution_id='X-B1' AND weighing_no=1`}, "23001"},
		"a weighing deleted":            {[]string{`DELETE FROM cargo_phy.build_up_weighing WHERE tenant_id=$1`}, "42501|23001"},
		"a ULD record changed":          {[]string{`UPDATE cargo_phy.build_up_uld SET tare_kg=1 WHERE tenant_id=$1`}, "42501|23001"},
		"a completion of other weights": {[]string{completion(299, "")}, "23514 build_up_completion_rules"},
		// V2.175 (验收标准_阶段10 四之二): a lot's dangerous goods and what a ULD's completion takes of them
		"dangerous goods not the forwarder's to build up": {[]string{dangerous("L-1", 1, `{"un_number":"UN2915","class":"7","subsidiary":[],"packing_group":"","cargo_aircraft_only":false}`),
			completion(300, "")}, "23514 build_up_dangerous_goods"},
		"dangerous goods for cargo aircraft only, not stated": {[]string{dangerous("L-1", 1, `{"un_number":"UN3480","class":"9","subsidiary":[],"packing_group":"II","cargo_aircraft_only":true}`),
			completion(300, "")}, "23514 build_up_dangerous_goods: a lot on it holds dangerous goods for cargo aircraft only"},
		"two hazards that may not share a ULD": {[]string{lineOfSH2("MEASURED"),
			dangerous("L-1", 1, `{"un_number":"UN1203","class":"3","subsidiary":[],"packing_group":"II","cargo_aircraft_only":false}`),
			dangerous("L-2", 1, `{"un_number":"UN1479","class":"5.1","subsidiary":[],"packing_group":"II","cargo_aircraft_only":false}`), completion(300, "")},
			"23514 build_up_dangerous_goods: two hazards on it may not share a ULD"},
		"a subsidiary hazard that may not share a ULD": {[]string{lineOfSH2("MEASURED"),
			dangerous("L-1", 1, `{"un_number":"UN2924","class":"3","subsidiary":["8"],"packing_group":"II","cargo_aircraft_only":false}`),
			dangerous("L-2", 1, `{"un_number":"UN1428","class":"4.3","subsidiary":[],"packing_group":"I","cargo_aircraft_only":false}`), completion(300, "")},
			"23514 build_up_dangerous_goods: two hazards"},
		// V2.197: batteries shipped alone, whose class alone says nothing
		"batteries beside a hazard they may not share a ULD with": {[]string{lineOfSH2("MEASURED"),
			dangerous("L-1", 1, `{"un_number":"UN2734","class":"8","subsidiary":["3"],"packing_group":"II","cargo_aircraft_only":false}`),
			dangerous("L-2", 1, `{"un_number":"UN3480","class":"9","subsidiary":[],"packing_group":"","cargo_aircraft_only":true}`),
			strings.NewReplacer("completion_no)", "completion_no,cargo_aircraft_only)", ",now(),1)", ",now(),1,true)").Replace(completion(300, ""))},
			"23514 build_up_dangerous_goods: batteries shipped alone"},
		"batteries not recorded for cargo aircraft only": {[]string{dangerous("L-1", 1, `{"un_number":"UN3090","class":"9","subsidiary":[],"packing_group":"","cargo_aircraft_only":false}`),
			completion(300, "")}, "23514 build_up_dangerous_goods: a lot on it holds dangerous goods for cargo aircraft only"},
		"a dangerous goods record not well formed": {[]string{dangerous("L-1", 1, `{"un_number":"1203","class":"3","subsidiary":[],"packing_group":"II","cargo_aircraft_only":false}`)},
			"23514 dangerous_goods_items"},
		"a dangerous goods record of an unknown class": {[]string{dangerous("L-1", 1, `{"un_number":"UN1203","class":"10","subsidiary":[],"packing_group":"","cargo_aircraft_only":false}`)},
			"23514 dangerous_goods_items"},
		"a dangerous goods record not the next": {[]string{dangerous("L-1", 2, `{"un_number":"UN1203","class":"3","subsidiary":[],"packing_group":"II","cargo_aircraft_only":false}`)},
			"23514 dangerous_goods_record_numbered"},
		"a dangerous goods record changed": {[]string{dangerous("L-1", 1, ``), `UPDATE cargo_phy.dangerous_goods_record SET items='[]' WHERE tenant_id=$1`}, "42501|23001"},
		"a dangerous goods record deleted": {[]string{dangerous("L-1", 1, ``), `DELETE FROM cargo_phy.dangerous_goods_record WHERE tenant_id=$1`}, "42501|23001"},
		// the review of V2.175: M2, L2
		"dangerous goods recorded on a completed ULD": {[]string{completion(300, ""),
			dangerous("L-1", 1, `{"un_number":"UN1203","class":"3","subsidiary":[],"packing_group":"II","cargo_aircraft_only":false}`)},
			"23514 dangerous_goods_record_completed_uld"},
		"a dangerous goods item with a subsidiary hazard twice": {[]string{dangerous("L-1", 1, `{"un_number":"UN2924","class":"3","subsidiary":["8","8"],"packing_group":"II","cargo_aircraft_only":false}`)},
			"23514 dangerous_goods_items"},
		"a dangerous goods item with a key of its own": {[]string{dangerous("L-1", 1, `{"un_number":"UN1203","class":"3","subsidiary":[],"packing_group":"II","cargo_aircraft_only":false,"note":"x"}`)},
			"23514 dangerous_goods_items"},
		"a dangerous goods item whose class is a number": {[]string{dangerous("L-1", 1, `{"un_number":"UN1203","class":3,"subsidiary":[],"packing_group":"II","cargo_aircraft_only":false}`)},
			"23514 dangerous_goods_items"},
		"a dangerous goods item of UN0000": {[]string{dangerous("L-1", 1, `{"un_number":"UN0000","class":"9","subsidiary":[],"packing_group":"","cargo_aircraft_only":false}`)},
			"23514 dangerous_goods_items"},
		"a completion of its limit from another source": {[]string{strings.Replace(completion(300, ""), "6800,'BOOKING'", "6800,'REFERENCE'", 1)},
			"23514 build_up_completion_rules"},
		"a completion dated before its weighing": {[]string{completion(300, "'"+f.at.Add(at4h-time.Minute).Format(time.RFC3339Nano)+"'")},
			"23514 build_up_completion_rules"},
		"a forwarder's ULD with its nets in the tare": {[]string{strings.Replace(uld("X-B2", 1, "PMC12346MU", ""), "'AIRLINE',110,false,15", "'FORWARDER',110,true,0", 1)},
			"23514 build_up_uld_forwarder_nets"},
		"a ULD record dated before the opening": {[]string{strings.Replace(uld("X-B2", 1, "PMC12346MU", ""), "'ops-1',now(),now()",
			"'ops-1','"+f.at.Add(time.Hour).Format(time.RFC3339Nano)+"',now()", 1)}, "23514 build_up_uld_record"},
		"a weighing written accepted": {[]string{strings.Replace(strings.Replace(strings.Replace(weighing("X-B1", 2, 1, 0, 425_000, 8_500, true), ",430,", ",500,", 1),
			"weighed_by,weighed_at,entered_at)", "weighed_by,weighed_at,entered_at,accepted_by,accepted_at,accept_entered_at,accept_reason)", 1),
			"'ops-1',now(),now())", "'ops-1',now(),now(),'sup-1',now(),now(),'ok')", 1)}, "23514 build_up_weighing_record"},
		// nothing comes onto a build-up once its completion is written, in the same transaction before the close
		"a line after the completion": {[]string{completion(300, ""), `INSERT INTO cargo_phy.load_line (tenant_id,execution_id,line_no,consolidation_id,
          shipment_id,lot_id,entry_no,packs,gross_weight_unit,gross_weight,basis,evidence_source,evidence_reference,evidence_occurred_at,loaded_by,loaded_at,
          entered_at,condition) VALUES ($1,'X-B1',2,'C-1','SH-2','L-2',1,6,'KGM',300,'MEASURED','WMS','late',now(),'ops-1',now(),now(),'GOOD')`}, "23514 load_line_build_up"},
		"a reversal after the completion": {[]string{completion(300, ""), `INSERT INTO cargo_phy.reversal_line (tenant_id,execution_id,reversal_no,line_no,
          packs,gross_weight,reason,evidence_source,evidence_reference,evidence_occurred_at,reversed_by,reversed_at,entered_at) VALUES ($1,'X-B1',1,1,6,300,
          'MISLOADED','x','x',now(),'ops-1',now(),now())`}, "23514 reversal_line_build_up"},
		"a hold after the completion":       {[]string{completion(300, ""), hold}, "23514 hold_entry_build_up"},
		"a ULD record after the completion": {[]string{completion(300, ""), uld("X-B1", 2, "PMC12346MU", "")}, "23514 build_up_uld_building"},
		"a completion with an unload discrepancy open": {[]string{wholeOff, offWeighing, lineOfSH2("MEASURED"), completion(300, "")},
			"23514 build_up_completion_rules: weigh beyond the tolerance, not accepted"},
		"the rest of a measured line unweighed after a part": {[]string{lineOfSH2("MEASURED"), reversalOf(2, 1, 2, 100, "100"),
			reversalOf(2, 2, 4, 200, "NULL")}, "23514 reversal_line_build_up_weighed"},
		"a ULD given up with an unload discrepancy open": {[]string{wholeOff, offWeighing, `UPDATE cargo_phy.load_execution SET state='CANCELLED',
          cancelled_by='ops-1',cancelled_at=now(),cancelled_entered_at=now(),cancel_reason='nothing left' WHERE tenant_id=$1 AND execution_id='X-B1'`},
			"23514 load_execution_build_up_unload_open"},
		"a check of a ULD record not in force": {[]string{uld("X-B1", 2, "PMC54321MU", ""), check("X-B1", 2, "true", "NULL")},
			"23514 build_up_check_record"},
		"a completion on another ULD's check": {[]string{uld("X-B1", 2, "PMC54321MU", ""), strings.Replace(weighing("X-B1", 2, 1, 0, 425_000, 8_500, false),
			",0,1,430,", ",0,2,430,", 1), strings.Replace(completion(300, ""), "'X-B1',1,1,1,", "'X-B1',2,1,2,", 1)},
			"23514 build_up_completion_rules: its check was made on another ULD"},
		"a check after the completion":    {[]string{completion(300, ""), check("X-B1", 2, "true", "NULL")}, "23514 build_up_check_building"},
		"a weighing after the completion": {[]string{completion(300, ""), weighing("X-B1", 2, 1, 0, 425_000, 8_500, false)}, "23514 build_up_weighing_building"},
		"a completion of an empty ULD": {[]string{`INSERT INTO cargo_phy.reversal_line (tenant_id,execution_id,reversal_no,line_no,packs,gross_weight,reason,
          evidence_source,evidence_reference,evidence_occurred_at,reversed_by,reversed_at,entered_at,weighed_weight) VALUES ($1,'X-B1',1,1,6,300,
          'MISLOADED','x','x',now(),'ops-1',now(),now(),300)`, completion(300, "")}, "23514 build_up_completion_rules: nothing is on the ULD"},
		"a completion with a hold placed":      {[]string{hold, completion(300, "")}, "23514 build_up_completion_rules: a hold is placed"},
		"a completion of another limit":        {[]string{strings.Replace(completion(300, ""), "6800,'BOOKING'", "6804,'AIRLINE'", 1)}, "23514 build_up_completion_rules"},
		"a completion with the contour failed": {[]string{strings.Replace(completion(300, ""), "true,'Q7'", "false,'Q7'", 1)}, "23514 build_up_completion_contour_passed_check"},
		"a completion without its close":       {[]string{completion(300, "")}, "23514 build_up_completion_closed"},
		"a close without its completion":       {[]string{closing("ULD_TAG", "PMC12345MU", "now()")}, "23514 load_execution_build_up_completion"},
		"a close tagged with another number":   {[]string{completion(300, ""), closing("ULD_TAG", "PMC99999MU", "now()")}, "23514 load_execution_build_up_completion"},
		"a close sealed instead": {[]string{completion(300, fixed),
			closing("SEAL", "PMC12345MU", fixed)}, "23514 load_execution_build_up_tag"},
		"a close at another time":     {[]string{completion(300, ""), closing("ULD_TAG", "PMC12345MU", "now() + interval '1 second'")}, "23514 load_execution_build_up_completion"},
		"another tenant's ULD record": {[]string{`INSERT INTO cargo_phy.build_up_uld (tenant_id,execution_id,record_no,uld_number,owner,tare_kg,tare_includes_nets,nets_kg,straps_kg,recorded_by,recorded_at,entered_at) VALUES ($1 || '-x','X-B2',1,'PMC12346MU','AIRLINE',110,false,15,0,'ops-1',now(),now())`}, "42501|23503|23514"},
	} {
		if got := refused(run(tc.stmts...)); !matches(got, tc.want) {
			t.Errorf("%s: refused as %q, want %q", name, got, tc.want)
		}
	}
	// V2.197: the database's rule on batteries shipped alone and the domain's list the same: each battery beside each hazard,
	// primary or subsidiary, refused beside 2.1, 3, 4.1 and 5.1 alone, and only for cargo aircraft; the other battery too
	// when a record gives it a hazard it does not have
	cargoAircraft := strings.NewReplacer("completion_no)", "completion_no,cargo_aircraft_only)", ",now(),1)", ",now(),1,true)").Replace(completion(300, ""))
	battery := func(un, class, subsidiary string) string {
		return `{"un_number":"` + un + `","class":"` + class + `","subsidiary":[` + subsidiary + `],"packing_group":"","cargo_aircraft_only":true}`
	}
	for _, un := range []string{"UN3480", "UN3090", "UN3551", "UN3481"} {
		for _, hazard := range []string{"2.1", "2.2", "3", "4.1", "4.2", "4.3", "5.1", "5.2", "6.1", "8", "9"} {
			for name, other := range map[string]string{"primary": battery("UN1234", hazard, ""), "subsidiary": battery("UN1234", "6.1", `"`+hazard+`"`),
				"another battery's": battery("UN3090", "9", `"`+hazard+`"`)} {
				if name == "subsidiary" && hazard == "6.1" || name == "another battery's" && hazard == "9" {
					continue // a hazard is not its own class
				}
				alone, beside := un != "UN3481", slices.Contains([]string{"2.1", "3", "4.1", "5.1"}, hazard)
				want := alone && beside
				err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
					for _, s := range []string{lineOfSH2("MEASURED"), dangerous("L-1", 1, battery(un, "9", "")), dangerous("L-2", 1, other), cargoAircraft} {
						if _, err := e.Exec(ctx, s, f.tenant); err != nil {
							return err
						}
					}
					return errors.New("not refused")
				})
				// without that refusal the next rule speaks: the line came on after the weighing
				if got := strings.Contains(err.Error(), "batteries shipped alone"); got != want || !got && !strings.Contains(err.Error(), "its weighing is stale") {
					t.Errorf("%s beside %s as %s: %v, want refused %v", un, hazard, name, err, want)
				}
			}
		}
	}
	// written as PHY writes it: the completion and the close in one transaction
	if err := run(completion(300, fixed),
		closing("ULD_TAG", "PMC12345MU", fixed)); err != nil {
		t.Fatalf("a completion as PHY writes it: %v", err)
	}
	// a reopening as PHY writes it: the reopening first, then the execution back to LOADING with its close facts cleared
	reopening := `INSERT INTO cargo_phy.build_up_reopen (tenant_id,execution_id,completion_no,reason,reopened_by,reopened_at,entered_at,tag_reference,
          tag_sha256,tag_occurred_at,closed_by,closed_at,closed_entered_at) SELECT tenant_id,execution_id,1,'rework','sup-1',closed_at,now(),
          close_evidence_reference,close_evidence_sha256,close_evidence_occurred_at,closed_by,closed_at,closed_entered_at FROM cargo_phy.load_execution
          WHERE tenant_id=$1 AND execution_id='X-B1'`
	backToLoading := `UPDATE cargo_phy.load_execution SET state='LOADING',closed_by=NULL,closed_at=NULL,closed_entered_at=NULL,close_evidence_source=NULL,
          close_evidence_reference=NULL,close_evidence_sha256=NULL,close_evidence_occurred_at=NULL WHERE tenant_id=$1 AND execution_id='X-B1'`
	rollback := errors.New("rolled back")
	if err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
		for _, s := range []string{reopening, backToLoading} {
			if _, err := e.Exec(ctx, s, f.tenant); err != nil {
				return err
			}
		}
		return rollback
	}); !errors.Is(err, rollback) {
		t.Fatalf("a reopening as PHY writes it: %v", err)
	}
	for name, tc := range map[string]struct {
		stmts []string
		want  string
	}{
		"a reversal on a completed ULD": {[]string{`INSERT INTO cargo_phy.reversal_line (tenant_id,execution_id,reversal_no,line_no,packs,gross_weight,reason,
          evidence_source,evidence_reference,evidence_occurred_at,reversed_by,reversed_at,entered_at) VALUES ($1,'X-B1',1,1,1,50,'OFFLOADED_BY_FORWARDER',
          'x','x',now(),'ops-1',now(),now())`}, "23514 reversal_line_build_up"},
		"a completion changed": {[]string{`UPDATE cargo_phy.build_up_completion SET cargo_kg=1 WHERE tenant_id=$1`}, "42501|23001"},
		"a reopening keeping another tag": {[]string{strings.Replace(reopening, "close_evidence_reference,", "'PMC99999MU',", 1)},
			"23514 build_up_reopen_rules"},
		"a reopening of a completion not in force": {[]string{strings.Replace(reopening, "SELECT tenant_id,execution_id,1,", "SELECT tenant_id,execution_id,2,", 1)},
			"23503|23514 build_up_reopen_rules"},
		"a reopening with the ULD left closed":      {[]string{reopening}, "23514 build_up_reopen_loading"},
		"a ULD back to loading without a reopening": {[]string{backToLoading}, "23514 load_execution_build_up_reopen"},
		"a reversal while a reopened ULD is still closed": {[]string{reopening, `INSERT INTO cargo_phy.reversal_line (tenant_id,execution_id,reversal_no,line_no,
          packs,gross_weight,reason,evidence_source,evidence_reference,evidence_occurred_at,reversed_by,reversed_at,entered_at,weighed_weight)
          VALUES ($1,'X-B1',1,1,6,300,'OFFLOADED_BY_FORWARDER','x','x',now(),'ops-1',now(),now(),300)`}, "23514 reversal_line_build_up"},
		"a completion out of order after a reopening": {[]string{reopening, backToLoading, strings.Replace(completion(300, ""), "now(),1)", "now(),3)", 1)},
			"23514 build_up_completion_rules: not the next completion"},
		"a second completion in force": {[]string{strings.Replace(completion(300, ""), "now(),1)", "now(),2)", 1)}, "23514 build_up_completion_building"},
		"a reopening changed":          {[]string{reopening, backToLoading, `UPDATE cargo_phy.build_up_reopen SET reason='x' WHERE tenant_id=$1`}, "42501|23001"},
		"a carrier's report on a build-up": {[]string{`INSERT INTO cargo_phy.carrier_load_evidence (tenant_id,execution_id,evidence_no,fact,pieces,
          transport_ref,evidence_source,evidence_reference,evidence_occurred_at,recorded_by,recorded_at,entered_at) VALUES ($1,'X-B1',1,'DEPARTED',6,
          'MU587/02DEC','FSU','FSU-1',now(),'ops-1',now(),now())`}, "23514 carrier_load_evidence_build_up"},
		// a completed ULD holds live packs, so 000002's rule on tendered cargo refuses before the build-up's own
		"a reopen after the build-up": {[]string{`INSERT INTO cargo_phy.consolidation_version (tenant_id,consolidation_id,version_no,change,state,origin_code,
            origin_iata,destination_code,destination_iata,location_edition,planned_departure,house_cut_off,reason,written_by,written_at,entered_at)
            SELECT tenant_id,consolidation_id,version_no+1,'REOPENED','OPEN',origin_code,origin_iata,destination_code,destination_iata,location_edition,
              planned_departure,house_cut_off,'x','x',now(),now() FROM cargo_phy.consolidation_version WHERE tenant_id=$1 AND consolidation_id='C-1'
            ORDER BY version_no DESC LIMIT 1`}, "23514 consolidation_reopen_before_tender|23514 consolidation_reopen_after_build_up"},
	} {
		if got := refused(run(tc.stmts...)); !matches(got, tc.want) {
			t.Errorf("%s: refused as %q, want %q", name, got, tc.want)
		}
	}
	if x := f.execution(t, "X-B1"); x.State != api.ExecutionClosed || x.BuildUp.Completion == nil {
		t.Fatalf("the raw completion reads back: %+v", x)
	}
}

// A build-up not completed does not keep its consolidation from reopening (as an open stuffing does not); while it is
// OPEN again no line comes onto the ULD, from PHY or written past it.
func TestNoLineOntoAULDOfAReopenedConsolidation(t *testing.T) {
	ctx := context.Background()
	f := buildUpDay(t, 0)
	f.openBuildUp(t, "X-B2", 2, "")
	ok(t, 5)(f.module.ReopenConsolidation(ctx, api.ReopenConsolidation{CommandID: "reopen", TenantID: f.tenant, ActorID: "ops-1", ConsolidationID: "C-1",
		ExpectedRevision: 4, Reason: "a late house", OccurredAt: f.at.Add(5 * time.Hour)}))
	if _, err := f.module.RecordCargoLoaded(ctx, f.load("load-late", "X-B2", 2, "L-2", 1, f.at.Add(6*time.Hour))); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("a line onto a ULD of an OPEN consolidation: %v", err)
	}
	err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
		_, err := e.Exec(ctx, `INSERT INTO cargo_phy.load_line (tenant_id,execution_id,line_no,consolidation_id,shipment_id,lot_id,entry_no,packs,
            gross_weight_unit,gross_weight,basis,evidence_source,evidence_reference,evidence_occurred_at,loaded_by,loaded_at,entered_at,condition)
            SELECT $1,'X-B2',1,'C-1','SH-2','L-2',1,1,'KGM',50,'MEASURED','WMS','late',now(),'ops-1',now(),now(),'GOOD'`, f.tenant)
		return err
	})
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.ConstraintName != "load_line_build_up_frozen" {
		t.Fatalf("a line written onto the ULD: %v", err)
	}
}
