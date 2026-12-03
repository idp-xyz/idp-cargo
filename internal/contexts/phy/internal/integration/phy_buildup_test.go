//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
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

func (f *fixture) buildUpModule(t *testing.T, allowanceKg int64) *phymodule.Module {
	t.Helper()
	m, err := phymodule.New(f.db, f.ful, policy{}, phymodule.WithLocations(locationStub{}), phymodule.WithEquipment(equipmentStub{}),
		phymodule.WithULDLimits(uldStub{f: f, t: t, booked: true, allowanceKg: allowanceKg}))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// buildUpDay is the air consolidation C-1 (PVG-JFK) with two PMCs planned against the booking BK-1 (units 1 and 2,
// main deck: the airline's 6,804 kg, the booking's 6,800 kg gross and 6,680 kg cargo), SH-1 and SH-2 attached and C-1
// CLOSED at revision 4; their lots L-1 and L-2 of 6 cartons received at the warehouse, weighed at 300 kg and 1 m³,
// screened and completed; and the build-up X-B1 of unit 1 loading L-1's 6 cartons (revision 3). The booking's whole
// cargo allowance is allowanceKg.
func buildUpDay(t *testing.T, allowanceKg int64) *fixture {
	t.Helper()
	ctx := context.Background()
	f := newFixture(t)
	f.module = f.buildUpModule(t, allowanceKg)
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
	f := buildUpDay(t, 6000)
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
		ExpectedRevision: 7, LineNo: 1, Packs: 1, Reason: "OFFLOADED_BY_FORWARDER", Evidence: evidence("unload-1", f.at.Add(5*time.Hour)),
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
	f := buildUpDay(t, 6000)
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

// TestTheBookingsAllowance: the booking allows 550 kg of cargo in all. While SH-2 is still loose (300 kg planned), the
// PMC with SH-1 (300 kg) is refused: 300 on it and 300 loose. Once SH-2 is on the second PMC nothing is loose: the first
// completes, the second is refused (300 completed and 300 on it).
func TestTheBookingsAllowance(t *testing.T) {
	ctx := context.Background()
	f := buildUpDay(t, 550)
	f.readyULD(t, "X-B1", "PMC12345MU", 425)
	if _, err := f.module.CompleteBuildUp(ctx, f.completeULD("complete-1", "X-B1", 6)); !errors.Is(err, api.ErrRejected) ||
		!strings.Contains(err.Error(), "booking BK-1's cargo allowance of 550 kg: 0 kg on the ULDs completed, 300 kg on this one and 300 kg loose") {
		t.Fatalf("the allowance with the loose cargo: %v", err)
	}
	f.openBuildUp(t, "X-B2", 2, "L-2")
	f.readyULD(t, "X-B2", "PMC12346MU", 425)
	ok(t, 7)(f.module.CompleteBuildUp(ctx, f.completeULD("complete-1b", "X-B1", 6)))
	if _, err := f.module.CompleteBuildUp(ctx, f.completeULD("complete-2", "X-B2", 6)); !errors.Is(err, api.ErrRejected) ||
		!strings.Contains(err.Error(), "300 kg on the ULDs completed, 300 kg on this one and 0 kg loose") {
		t.Fatalf("the second PMC beyond the allowance: %v", err)
	}
}

// TestTwoULDsCompleteOneAtATime: the booking allows 500 kg; each PMC alone (300 kg) is within it, both are not. Two
// completions at once: the consolidation's lock lets one through and the other, waiting behind it, sees it and is refused.
func TestTwoULDsCompleteOneAtATime(t *testing.T) {
	ctx := context.Background()
	f := buildUpDay(t, 500)
	f.openBuildUp(t, "X-B2", 2, "L-2")
	f.readyULD(t, "X-B1", "PMC12345MU", 425)
	f.readyULD(t, "X-B2", "PMC12346MU", 425)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i, x := range []string{"X-B1", "X-B2"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = f.module.CompleteBuildUp(ctx, f.completeULD("complete-"+x, x, 6))
		}()
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) {
		t.Fatalf("exactly one completes: %v, %v", errs[0], errs[1])
	}
	for _, err := range errs {
		if err != nil && (!errors.Is(err, api.ErrRejected) || !strings.Contains(err.Error(), "300 kg on the ULDs completed")) {
			t.Fatalf("the second sees the first: %v", err)
		}
	}
}

// TestBuildUpDatabaseRules writes build-up rows past PHY on the application role, each refused by its rule, and one
// completion written as PHY writes it.
func TestBuildUpDatabaseRules(t *testing.T) {
	ctx := context.Background()
	f := buildUpDay(t, 6000)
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
			return strings.TrimSpace(pgErr.Code + " " + pgErr.ConstraintName)
		}
		return ""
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
          checked_by,checked_at,entered_at) VALUES ($1,'` + x + `',` + fmt.Sprint(no) + `,` + passed + `,` + note + `,'WMS','SVC',now(),'ops-1',now(),now())`
	}
	// X-B1 (6 cartons, 300 kg, one line, no reversal) with its ULD record 1: 425 kg expected, a tolerance of 2%: 8,500 g
	weighing := func(x string, no, lines, reversals int, expected, tolerance int64, variance bool) string {
		return fmt.Sprintf(`INSERT INTO cargo_phy.build_up_weighing (tenant_id,execution_id,weighing_no,lines_seen,reversals_seen,uld_record_no,gross_kg,
          scale,ticket_source,ticket_reference,ticket_occurred_at,expected_g,tolerance_bp,tolerance_floor_kg,settings_version,tolerance_g,estimated,variance,
          weighed_by,weighed_at,entered_at) VALUES ($1,'%s',%d,%d,%d,1,430,'scale','WMS','T',now(),%d,200,5,0,%d,false,%v,'ops-1',now(),now())`,
			x, no, lines, reversals, expected, tolerance, variance)
	}
	// completion is X-B1's completion as PHY writes it but for the cargo weight, completed at the SQL time given ("" now())
	completion := func(cargo int64, at string) string {
		if at == "" {
			at = "now()"
		}
		return fmt.Sprintf(`INSERT INTO cargo_phy.build_up_completion (tenant_id,execution_id,uld_record_no,check_no,weighing_no,contour_passed,contour,
          position_pending,tag_destination,gross_kg,cargo_kg,chargeable_kg,deducted_tare_kg,allowance_unverified,limit_kg,limit_source,booking_id,allowance_g,
          others_cargo_kg,loose_kg,completed_by,completed_at,entered_at) VALUES ($1,'X-B1',1,1,1,true,'Q7',true,'JFK',425,%d,%d,110,false,6800,'BOOKING',
          'BK-1',6000000,0,300,'ops-1',%s,now())`, cargo, cargo, at)
	}
	fixed := "'" + f.at.Add(at4h).Format(time.RFC3339Nano) + "'"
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
		"a failed check that says nothing":     {[]string{check("X-B2", 1, "false", "NULL")}, "23514 build_up_check_failed"},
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
		"a weighing deleted":                   {[]string{`DELETE FROM cargo_phy.build_up_weighing WHERE tenant_id=$1`}, "42501|23001"},
		"a ULD record changed":                 {[]string{`UPDATE cargo_phy.build_up_uld SET tare_kg=1 WHERE tenant_id=$1`}, "42501|23001"},
		"a completion of other weights":        {[]string{completion(299, "")}, "23514 build_up_completion_rules"},
		"a completion naming no booking":       {[]string{strings.Replace(completion(300, ""), "'BK-1',6000000,0,300", "NULL,NULL,0,0", 1)}, "23514 build_up_completion_rules"},
		"a completion beyond the allowance":    {[]string{strings.Replace(completion(300, ""), "6000000", "500000", 1)}, "23514 build_up_completion_rules"},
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
		got := refused(run(tc.stmts...))
		okay := false
		for _, w := range strings.Split(tc.want, "|") {
			okay = okay || got == w || !strings.Contains(w, " ") && strings.HasPrefix(got, w)
		}
		if !okay {
			t.Errorf("%s: refused as %q, want %q", name, got, tc.want)
		}
	}
	// written as PHY writes it: the completion and the close in one transaction
	if err := run(completion(300, fixed),
		closing("ULD_TAG", "PMC12345MU", fixed)); err != nil {
		t.Fatalf("a completion as PHY writes it: %v", err)
	}
	for name, tc := range map[string]struct {
		stmts []string
		want  string
	}{
		"a reversal on a completed ULD": {[]string{`INSERT INTO cargo_phy.reversal_line (tenant_id,execution_id,reversal_no,line_no,packs,gross_weight,reason,
          evidence_source,evidence_reference,evidence_occurred_at,reversed_by,reversed_at,entered_at) VALUES ($1,'X-B1',1,1,1,50000,'OFFLOADED_BY_FORWARDER',
          'x','x',now(),'ops-1',now(),now())`}, "23514"},
		"a completion changed": {[]string{`UPDATE cargo_phy.build_up_completion SET cargo_kg=1 WHERE tenant_id=$1`}, "42501|23001"},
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
		got := refused(run(tc.stmts...))
		okay := false
		for _, w := range strings.Split(tc.want, "|") {
			okay = okay || got == w || !strings.Contains(w, " ") && strings.HasPrefix(got, w)
		}
		if !okay {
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
	f := buildUpDay(t, 6000)
	f.openBuildUp(t, "X-B2", 2, "")
	ok(t, 5)(f.module.ReopenConsolidation(ctx, api.ReopenConsolidation{CommandID: "reopen", TenantID: f.tenant, ActorID: "ops-1", ConsolidationID: "C-1",
		ExpectedRevision: 4, Reason: "a late house", OccurredAt: f.at.Add(5 * time.Hour)}))
	if _, err := f.module.RecordCargoLoaded(ctx, f.load("load-late", "X-B2", 2, "L-2", 1, f.at.Add(6*time.Hour))); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("a line onto a ULD of an OPEN consolidation: %v", err)
	}
	err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
		_, err := e.Exec(ctx, `INSERT INTO cargo_phy.load_line (tenant_id,execution_id,line_no,consolidation_id,shipment_id,lot_id,entry_no,packs,
            gross_weight_unit,gross_weight,basis,evidence_source,evidence_reference,evidence_occurred_at,loaded_by,loaded_at,entered_at)
            SELECT $1,'X-B2',1,'C-1','SH-2','L-2',1,1,'KGM',50,'MEASURED','WMS','late',now(),'ops-1',now(),now()`, f.tenant)
		return err
	})
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.ConstraintName != "load_line_build_up_frozen" {
		t.Fatalf("a line written onto the ULD: %v", err)
	}
}
