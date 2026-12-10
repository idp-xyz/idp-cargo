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

	phymodule "go.idp.xyz/idp-cargo/internal/contexts/phy"
	"go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// V2.141: a load line apportioned from its lot's measure carries one figure, written on the line: what it took when it
// was loaded, or its last re-apportionment (验收标准_阶段5收尾_状况组合.md 八, V2.141; the owner's twenty-second and
// twenty-third decisions).

// The owner's twenty-second decision, 2, with the real commands: SH-1's 6 cartons of 300 kg are on a PMC of 110 kg with
// 15 kg of nets, weighed at 425 kg. The lot is weighed again at 320 kg: the ULD's line takes it (the view shows the 300
// kg it was loaded with, the 320 kg it carries and the allotment), the build-up's record moves by one revision, and its
// completion is refused until the ULD is weighed again, against 445 kg. The database refuses a weighing that does not
// count the allotment, by hand.
func TestAULDIsWeighedAgainAfterItsLotIsMeasuredAgain(t *testing.T) {
	ctx := context.Background()
	f := buildUpDay(t, 0)
	f.readyULD(t, "X-B1", "PMC12345MU", 425)
	at := f.at.Add(at4h)
	ok(t, 5)(f.module.RecordCargoMeasurement(ctx, api.RecordCargoMeasurement{CommandID: "measure-again", TenantID: f.tenant, ActorID: "ops-1", LotID: "L-1",
		ExpectedRevision: 4, GrossWeight: kgm(320), Volume: kernel.Quantity{Unit: "MTQ", Amount: 1}, Method: api.MethodScale, Evidence: evidence("measure-again", at),
		OccurredAt: at}))
	x := f.execution(t, "X-B1")
	if x.Revision != 7 || len(x.Lines) != 1 {
		t.Fatalf("the build-up after the lot is measured again: revision %d, %d lines; want revision 7", x.Revision, len(x.Lines))
	}
	l := x.Lines[0]
	if l.GrossWeight != kgm(300) || l.MeasurementNo != 1 || l.LiveGrossWeight != kgm(320) || len(l.Allotments) != 1 {
		t.Fatalf("the line: loaded with %v at measurement %d, carries %v, allotments %+v", l.GrossWeight, l.MeasurementNo, l.LiveGrossWeight, l.Allotments)
	}
	if a := l.Allotments[0]; a.AllotmentNo != 1 || a.MeasurementNo != 2 || a.Cause != api.AllotmentOfMeasurement || a.GrossWeight != kgm(320) ||
		!a.AllottedAt.Equal(at) || a.EnteredAt.IsZero() {
		t.Fatalf("the allotment: %+v", a)
	}
	_, err := f.module.CompleteBuildUp(ctx, f.completeULD("complete-stale", "X-B1", 7))
	if !errors.Is(err, api.ErrRejected) || !strings.Contains(err.Error(), "took their share of their lots' new measure; weigh it again") {
		t.Fatalf("completed on the weighing made before the lot was measured again: %v", err)
	}
	ok(t, 8)(f.module.WeighBuildUp(ctx, f.weighULD("weigh-again", "X-B1", 7, 445)))
	// by hand: a third weighing that counts no allotment is refused, one that counts it is accepted
	third := func(seen int) string {
		return fmt.Sprintf(`INSERT INTO cargo_phy.build_up_weighing (tenant_id,execution_id,weighing_no,lines_seen,reversals_seen,uld_record_no,gross_kg,
          scale,ticket_source,ticket_reference,ticket_occurred_at,expected_g,tolerance_bp,tolerance_floor_kg,settings_version,tolerance_g,estimated,variance,
          weighed_by,weighed_at,entered_at,allotments_seen) SELECT tenant_id,execution_id,3,lines_seen,reversals_seen,uld_record_no,gross_kg,scale,
          ticket_source,'RAW',ticket_occurred_at,expected_g,tolerance_bp,tolerance_floor_kg,settings_version,tolerance_g,estimated,variance,weighed_by,
          weighed_at,now(),%d FROM cargo_phy.build_up_weighing WHERE tenant_id=$1 AND execution_id='X-B1' AND weighing_no=2`, seen)
	}
	f.refused(t, "a weighing that counts no allotment", "23514", "build_up_weighing_record", third(0))
	if err = f.rawTx(t, third(1)); err != nil {
		t.Fatalf("a weighing that counts the allotment, by hand: %v", err)
	}
	ok(t, 9)(f.module.CompleteBuildUp(ctx, f.completeULD("complete", "X-B1", 8)))
	if w := f.execution(t, "X-B1").BuildUp.Weighings; len(w) != 3 || w[1].ExpectedKg != 445 || w[1].Variance {
		t.Fatalf("the weighings: %+v", w)
	}
}

// The rules of phy/000025 for an allotment, by hand. A lot of 6 packs, 600 kg and 600 cm3: 4 packs by share in
// container 1 (400 kg), then 1 pack weighed for itself at 80 kg and 80 cm3 in container 2, which has container 1's line
// take 520 x 4/5 = 416 kg (allotment 1, WEIGHED_LINE). Measured at 660 kg and 660 cm3 the line's share is 580 x 4/5 =
// 464.
func TestTheAllotmentRulesOfTheDatabase(t *testing.T) {
	s := newSplitRun(t, 600, 600)
	f := s.f
	s.open("X-1", 1)
	s.open("X-2", 2)
	s.load("X-1", 4, 0, 0)
	s.load("X-2", 1, 80, 80)
	s.rev["X-1"]++
	x := f.execution(t, "X-1")
	if l := x.Lines[0]; x.Revision != s.rev["X-1"] || l.LiveGrossWeight != kgm(416) || l.LiveVolume != cmq(416) || len(l.Allotments) != 1 ||
		l.Allotments[0].Cause != api.AllotmentOfWeighedLine || l.Allotments[0].MeasurementNo != 1 || l.GrossWeight != kgm(400) {
		t.Fatalf("container 1 after the weighed load into container 2: revision %d, %+v", x.Revision, l)
	}
	measure := `INSERT INTO cargo_phy.measurement_version (tenant_id,lot_id,version_no,gross_weight_unit,gross_weight,volume_unit,volume,method,
        evidence_source,evidence_reference,evidence_occurred_at,measured_by,measured_at,entered_at) VALUES ($1,'L-M',2,'KGM',660,'CMQ',660,'SCALE','WMS',
        'RAW',now(),'ops-1',now(),now())`
	allot := func(x string, no, measurement int, cause string, kilos, cm3 int64, seen int) string {
		return fmt.Sprintf(`INSERT INTO cargo_phy.load_line_allotment (tenant_id,execution_id,line_no,allotment_no,measurement_no,cause,gross_weight_unit,
            gross_weight,volume_unit,volume,reversals_seen,allotted_at,entered_at) VALUES ($1,'%s',1,%d,%d,'%s','KGM',%d,'CMQ',%d,%d,now(),now())`,
			x, no, measurement, cause, kilos, cm3, seen)
	}
	const written = "load_line_allotment_of_measurement"
	f.refused(t, "an allotment of a measurement not made in its transaction", "23514", written, allot("X-1", 2, 1, "MEASUREMENT", 416, 416, 0))
	f.refused(t, "an allotment for a weighed line not loaded in its transaction", "23514", written, allot("X-1", 2, 1, "WEIGHED_LINE", 416, 416, 0))
	f.refused(t, "an allotment not numbered next", "23514", written, measure, allot("X-1", 3, 2, "MEASUREMENT", 464, 464, 0))
	f.refused(t, "an allotment at an older measurement", "23514", written, measure, allot("X-1", 2, 1, "MEASUREMENT", 464, 464, 0))
	f.refused(t, "an allotment that counts a reversal there is not", "23514", written, measure, allot("X-1", 2, 2, "MEASUREMENT", 464, 464, 1))
	f.refused(t, "an allotment of a line weighed for itself", "23514", written, measure, allot("X-2", 1, 2, "MEASUREMENT", 80, 80, 0))
	f.refused(t, "a measurement that leaves a line on board at the older measure", "23514", "load_line_allotment_due", measure)
	f.refused(t, "an allotment that is not the line's share", "23514", "load_line_allotment_share", measure, allot("X-1", 2, 2, "MEASUREMENT", 465, 464, 0))
	f.refused(t, "an allotment whose volume is not the line's share", "23514", "load_line_allotment_share", measure,
		allot("X-1", 2, 2, "MEASUREMENT", 464, 463, 0))
	for name, change := range map[string]string{
		"changed": `UPDATE cargo_phy.load_line_allotment SET gross_weight=1 WHERE tenant_id=$1`,
		"deleted": `DELETE FROM cargo_phy.load_line_allotment WHERE tenant_id=$1`,
	} {
		var pgErr *pgconn.PgError
		if err := f.rawTx(t, change); !errors.As(err, &pgErr) {
			t.Errorf("an allotment %s: %v, want a refusal", name, err)
		}
	}
	// the measurement with the line's share is accepted, and read as the line's figure
	if err := f.rawTx(t, measure, allot("X-1", 2, 2, "MEASUREMENT", 464, 464, 0)); err != nil {
		t.Fatalf("the measurement with the line's share, by hand: %v", err)
	}
	l := f.execution(t, "X-1").Lines[0]
	if l.LiveGrossWeight != kgm(464) || l.LiveVolume != cmq(464) || len(l.Allotments) != 2 || l.Allotments[1].Cause != api.AllotmentOfMeasurement ||
		l.Allotments[1].MeasurementNo != 2 || l.GrossWeight != kgm(400) || l.MeasurementNo != 1 {
		t.Fatalf("container 1's line after the measurement: %+v", l)
	}
	s.expect("after the measurement at 660 kg", figure{5, 544, 544}, map[int]figure{1: {4, 464, 464}, 2: {1, 80, 80}})
}

// The same through the commands: a line's history, an unload after an allotment, and a second measurement. A lot of 6
// packs, 600 kg and 600 cm3, 4 packs by share in container 1 (400 kg). Measured at 660 kg: 440 kg. One pack unloaded
// takes a quarter, 110 kg: 330 kg on board. Measured at 720 kg: the 3 packs take 360 kg, by an allotment that counts the
// reversal. The 2 packs not loaded then go into container 2 by share and take what the measure leaves: 720 x 5/6 = 600
// less 360 = 240 kg.
func TestALinesAllotmentsThroughTheCommands(t *testing.T) {
	ctx := context.Background()
	s := newSplitRun(t, 600, 600)
	f := s.f
	s.open("X-1", 1)
	s.open("X-2", 2)
	line := s.load("X-1", 4, 0, 0)
	again := func(command string, hour int, expected, kilos int64) {
		t.Helper()
		at := f.hoursIn(hour)
		ok(t, expected+1)(f.module.RecordCargoMeasurement(ctx, api.RecordCargoMeasurement{CommandID: command, TenantID: f.tenant, ActorID: "weigher-1",
			LotID: "L-M", ExpectedRevision: expected, GrossWeight: kgm(kilos), Volume: cmq(600), Method: api.MethodScale, Evidence: evidence(command, at),
			OccurredAt: at}))
		s.rev["X-1"]++
	}
	again("measure-2", 5, 3, 660)
	s.expect("measured at 660 kg", figure{4, 440, 400}, map[int]figure{1: {4, 440, 400}})
	at := f.hoursIn(6)
	ok(t, s.rev["X-1"]+1)(f.module.RecordCargoUnloaded(ctx, api.RecordCargoUnloaded{CommandID: "unload", TenantID: f.tenant, ActorID: "ops-1",
		ExecutionID: "X-1", ExpectedRevision: s.rev["X-1"], LineNo: line, Packs: 1, Reason: api.ReversalMisloaded, Evidence: evidence("tally", at), OccurredAt: at}))
	s.rev["X-1"]++
	s.expect("one pack unloaded", figure{3, 330, 300}, map[int]figure{1: {3, 330, 300}})
	if r := f.execution(t, "X-1").Reversals; len(r) != 1 || r[0].GrossWeight != kgm(110) || r[0].Volume != cmq(100) {
		t.Fatalf("the reversal takes a quarter of the figure in force: %+v", r)
	}
	again("measure-3", 6, 4, 720)
	s.expect("measured at 720 kg", figure{3, 360, 300}, map[int]figure{1: {3, 360, 300}})
	l := f.execution(t, "X-1").Lines[0]
	if len(l.Allotments) != 2 || l.Allotments[0].GrossWeight != kgm(440) || l.Allotments[1].GrossWeight != kgm(360) || l.Allotments[1].MeasurementNo != 3 ||
		l.GrossWeight != kgm(400) || l.LivePacks != 3 || l.LiveGrossWeight != kgm(360) {
		t.Fatalf("the line's history: %+v", l)
	}
	s.load("X-2", 2, 0, 0)
	s.expect("the 2 packs not loaded into container 2", figure{5, 600, 500}, map[int]figure{1: {3, 360, 300}, 2: {2, 240, 200}})
}

// LT-5 and LT-3 (V2.141) on PostgreSQL. SH-1's lot of 6 cartons, 300 kg; the re-plan operation OP-SH-1B cut SH-1 for
// SH-1B (3 cartons).
//   - A transfer that names no operation, one FUL does not know, one whose transfer step is issued for another command
//     or for another lot, and one that cut the house for another shipment, are refused and write nothing.
//   - The operation's own step moves 2 cartons, weighed: the transfer records the operation, the new lot's line says the
//     transfer took part of what the source held, and the lot is restored so.
//   - A second transfer of the same operation is refused by PHY (its step is issued for one command) and, by hand, by the
//     database: an operation has one transfer. By hand as well: a transfer that names no operation; a transfer line
//     that says its transfer took all the source held when it took part, or says nothing.
//   - Another operation, OP-SH-1C, moves all the source still holds, unweighed: the new lot carries the source's measure
//     and its line says the transfer took all.
func TestATransferNamesItsOperationAndSaysWhetherItTookAll(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.create(t, "C-1")
	ok(t, 1)(f.module.AttachHouse(ctx, f.attach("attach", "C-1", "SH-1", 0)))
	at := f.hoursIn(3)
	ok(t, 1)(f.module.ReceiveCargo(ctx, f.receive("rcv", "L-SH-1", "SH-1", 0, 6, api.ConditionGood, at)))
	ok(t, 2)(f.module.RecordCargoMeasurement(ctx, api.RecordCargoMeasurement{CommandID: "weigh", TenantID: f.tenant, ActorID: "ops-1", LotID: "L-SH-1",
		ExpectedRevision: 1, GrossWeight: kgm(300), Method: api.MethodScale, Evidence: evidence("weigh", at), OccurredAt: at}))
	f.ful.split("SH-1B", "SH-1", 3)
	f.ful.replan("SH-1", 3)
	move := f.hoursIn(4)
	weighed := &api.Weighing{GrossWeight: kgm(98), Method: api.MethodScale, Evidence: evidence("weigh-moved", move)}
	transfer := func(command, operation string) api.TransferLotPacks {
		return api.TransferLotPacks{CommandID: command, TenantID: f.tenant, ActorID: "ops-1", LotID: "L-SH-1", ExpectedRevision: 2, ToLotID: "L-SH-1B",
			ToShipmentID: "SH-1B", Packs: 2, Weighing: weighed, LabelReference: "LBL-SH-1B", Evidence: evidence("relabel-"+command, move), OccurredAt: move,
			OperationID: operation}
	}
	refused := func(name string, err error, words string) {
		t.Helper()
		if !errors.Is(err, api.ErrRejected) || !strings.Contains(err.Error(), words) {
			t.Fatalf("%s: %v, want a refusal saying %q", name, err, words)
		}
		if lot := f.lot(t, "L-SH-1"); len(lot.Transfers) != 0 || lot.Revision != 2 {
			t.Fatalf("%s: the refused transfer wrote: %+v", name, lot)
		}
	}
	_, err := f.module.TransferLotPacks(ctx, transfer("no-operation", ""))
	refused("a transfer that names no operation", err, "names the re-plan operation")
	_, err = f.module.TransferLotPacks(ctx, transfer("unknown-operation", "OP-NONE"))
	refused("a transfer naming an operation FUL does not know", err, "FUL does not know it")
	f.ful.issue("SH-1B", "L-SH-1", "another-command")
	_, err = f.module.TransferLotPacks(ctx, transfer("not-its-step", "OP-SH-1B"))
	refused("a transfer that is not the operation's issued step", err, "no transfer of lot L-SH-1 issued as command not-its-step")
	f.ful.issue("SH-1B", "L-OTHER", "other-lot")
	_, err = f.module.TransferLotPacks(ctx, transfer("other-lot", "OP-SH-1B"))
	refused("a transfer of a lot the operation's step does not move", err, "no transfer of lot L-SH-1 issued")
	// an operation that cut the house for another shipment: OP-SH-1C's step issued for this command, the packs to SH-1B
	f.ful.split("SH-1C", "SH-1", 1)
	f.ful.replan("SH-1", 2)
	f.ful.issue("SH-1C", "L-SH-1", "other-shipment")
	_, err = f.module.TransferLotPacks(ctx, transfer("other-shipment", "OP-SH-1C"))
	refused("a transfer to another shipment than the operation's", err, "operation OP-SH-1C cut SH-1 for SH-1C")

	ok(t, 3)(f.transferLot(ctx, transfer("move", "")))
	src, dst := f.lot(t, "L-SH-1"), f.lot(t, "L-SH-1B")
	if len(src.Transfers) != 1 || src.Transfers[0].OperationID != "OP-SH-1B" || src.HeldPacks != 4 {
		t.Fatalf("the source after the transfer: %+v", src)
	}
	if len(dst.Lines) != 1 || dst.Lines[0].TransferFromLotID != "L-SH-1" || dst.Lines[0].TransferWhole == nil || *dst.Lines[0].TransferWhole {
		t.Fatalf("the new lot's line says the transfer took part: %+v", dst.Lines)
	}
	// the operation's step is done with: a second command of it is not its issued step
	again := transfer("move-again", "OP-SH-1B")
	again.ExpectedRevision, again.ToLotID, again.Packs = 3, "L-SH-1B2", 1
	if _, err = f.module.TransferLotPacks(ctx, again); !errors.Is(err, api.ErrRejected) || !strings.Contains(err.Error(), "issued as command move-again") {
		t.Fatalf("a second transfer of the operation: %v", err)
	}
	// by hand: a second transfer of L-SH-1, of 1 carton weighed at 49 kg to a lot L-SH-1D of SH-1D
	second := func(operation, whole string) []string {
		return []string{
			`INSERT INTO cargo_phy.cargo_lot (tenant_id,lot_id,shipment_id,facility_location,facility_code,transport_mode,state,expected_ful_revision,
              expected_plan_version,expected_packs,expected_weight_unit,expected_gross_weight) SELECT tenant_id,'L-SH-1D','SH-1D',facility_location,
              facility_code,transport_mode,'RECEIVING',1,1,1,'KGM',50 FROM cargo_phy.cargo_lot WHERE tenant_id=$1 AND lot_id='L-SH-1'`,
			`INSERT INTO cargo_phy.lot_transfer (tenant_id,lot_id,transfer_no,to_lot_id,to_shipment_id,packs,label_reference,evidence_source,
              evidence_reference,evidence_occurred_at,transferred_by,transferred_at,entered_at,package_type,receipt_lines,measurement_no,operation_id)
              VALUES ($1,'L-SH-1',2,'L-SH-1D','SH-1D',1,'LBL','WMS','RAW',now(),'ops-1',now(),now(),'CT',1,2,` + operation + `)`,
			`INSERT INTO cargo_phy.receipt_line (tenant_id,lot_id,line_no,packs,package_type,condition,evidence_source,evidence_reference,
              evidence_occurred_at,received_by,received_at,entered_at,transfer_lot_id,transfer_no,transfer_whole)
              VALUES ($1,'L-SH-1D',1,1,'CT','GOOD','WMS','RAW',now(),'ops-1',now(),now(),'L-SH-1',2,` + whole + `)`,
			`INSERT INTO cargo_phy.measurement_version (tenant_id,lot_id,version_no,gross_weight_unit,gross_weight,method,evidence_source,
              evidence_reference,evidence_occurred_at,measured_by,measured_at,entered_at) VALUES ($1,'L-SH-1D',1,'KGM',49,'SCALE','WMS','RAW',now(),
              'ops-1',now(),now())`,
			`INSERT INTO cargo_phy.measurement_version (tenant_id,lot_id,version_no,gross_weight_unit,gross_weight,method,evidence_source,
              evidence_reference,evidence_occurred_at,measured_by,measured_at,entered_at,transfer_no) VALUES ($1,'L-SH-1',3,'KGM',153,'DERIVED','WMS',
              'RAW',now(),'ops-1',now(),now(),2)`,
		}
	}
	f.refused(t, "a transfer that names no operation, by hand", "23514", "lot_transfer_operation", second("NULL", "false")...)
	f.refused(t, "a second transfer of one operation, by hand", "23505", "lot_transfer_one_per_operation", second("'OP-SH-1B'", "false")...)
	f.refused(t, "a transfer line that says its transfer took all, when it took 1 of 4", "23514", "receipt_line_transfer_whole_fact",
		second("'OP-RAW'", "true")...)
	f.refused(t, "a transfer line that does not say whether its transfer took all", "23514", "receipt_line_transfer_whole", second("'OP-RAW'", "NULL")...)
	// the same rows with the operation named and the line saying what is so are accepted: the refusals above were of
	// what each changed (rolled back, so that the lot is as the commands left it)
	rollback := errors.New("rolled back")
	if err = f.within(t, func(ctx context.Context, e bentopg.Executor) error {
		for _, s := range second("'OP-RAW'", "false") {
			if _, err := e.Exec(ctx, s, f.tenant); err != nil {
				return err
			}
		}
		if _, err := e.Exec(ctx, `SET CONSTRAINTS ALL IMMEDIATE`); err != nil {
			return err
		}
		return rollback
	}); !errors.Is(err, rollback) {
		t.Fatalf("the second transfer written whole, by hand: %v", err)
	}

	// another operation moves all the source still holds, unweighed: its measure goes with it (FUL plans for SH-1 the 2
	// cartons it expects still; its entry in PHY plans 6)
	f.ful.split("SH-1C", "SH-1", 4)
	all := api.TransferLotPacks{CommandID: "move-all", TenantID: f.tenant, ActorID: "ops-1", LotID: "L-SH-1", ExpectedRevision: 3, ToLotID: "L-SH-1C",
		ToShipmentID: "SH-1C", Packs: 4, LabelReference: "LBL-SH-1C", Evidence: evidence("relabel-all", move), OccurredAt: move}
	ok(t, 4)(f.transferLot(ctx, all))
	carried := f.lot(t, "L-SH-1C")
	if len(carried.Lines) != 1 || carried.Lines[0].TransferWhole == nil || !*carried.Lines[0].TransferWhole || len(carried.Measurements) != 1 ||
		carried.Measurements[0].Method != "CARRIED" || carried.Measurements[0].GrossWeight != kgm(202) {
		t.Fatalf("the lot that took all its source held: %+v", carried)
	}
	if src = f.lot(t, "L-SH-1"); len(src.Transfers) != 2 || src.Transfers[1].OperationID != "OP-SH-1C" || src.HeldPacks != 0 {
		t.Fatalf("the source after both transfers: %+v", src)
	}
}

// 验收标准 八 (V2.141) 7: the domain and the database work out a line's share alike. A lot of 7 packs received in three
// containers: 3 packs by share in container 1 (one of them unloaded later), two lines of 1 pack by share in container 2,
// 1 pack weighed for itself at 123 kg and 77 cm3 in container 3, 1 pack not loaded. The lot is then measured again and
// again, at weights and volumes that divide with remainders, ties and nothing to divide: every measurement is the real
// command, whose allotments the database checks against its own division at commit (load_line_allotment_share), and
// after each the figure every line carries is compared with cargo_phy.lot_line_shares, line by line.
func TestTheDomainAndTheDatabaseAgreeOnALinesShare(t *testing.T) {
	ctx := context.Background()
	s := newRunOf(t, 3, 12, 7, 1000, cmq(1000), false)
	f := s.f
	for i := 1; i <= 3; i++ {
		s.open(fmt.Sprint("X-", i), i)
	}
	line := s.loadAs("ops-1", "X-1", "L-M", 3, 0, 0, 4)
	s.loadAs("ops-1", "X-2", "L-M", 1, 0, 0, 4)
	s.loadAs("ops-1", "X-2", "L-M", 1, 0, 0, 4)
	s.loadAs("ops-1", "X-3", "L-M", 1, 123, 77, 4)
	type share struct{ kilos, cm3 int64 }
	agree := func(when string) map[string]share {
		t.Helper()
		database := map[string]share{}
		if err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
			rows, err := e.Query(ctx, `SELECT execution_id, line_no, gross_weight, coalesce(volume, 0) FROM cargo_phy.lot_line_shares($1, 'L-M')`, f.tenant)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var x string
				var no int
				var sh share
				if err = rows.Scan(&x, &no, &sh.kilos, &sh.cm3); err != nil {
					return err
				}
				database[fmt.Sprint(x, "/", no)] = sh
			}
			return rows.Err()
		}); err != nil {
			t.Fatal(err)
		}
		domain := map[string]share{}
		for _, x := range []string{"X-1", "X-2", "X-3"} {
			for _, l := range f.execution(t, x).Lines {
				if l.Basis == "APPORTIONED" && l.LivePacks > 0 {
					domain[fmt.Sprint(x, "/", l.LineNo)] = share{l.LiveGrossWeight.Amount, l.LiveVolume.Amount}
				}
			}
		}
		if len(database) != 3 || fmt.Sprint(database) != fmt.Sprint(domain) {
			t.Fatalf("%s: the lines carry %v, the database divides %v", when, domain, database)
		}
		return domain
	}
	// the weighed load re-apportioned the lines on board: (1000 - 123) x 5/6 = 730.83, 730 kg over 3 + 1 + 1 packs, 438 +
	// 146 + 146; (1000 - 77) x 5/6 = 769.17, 769 cm3: 461.4 + 153.8 + 153.8, the floors leave 2 cm3 for the larger remainders
	if got := agree("after the weighed load"); got["X-1/1"] != (share{438, 461}) || got["X-2/1"] != (share{146, 154}) || got["X-2/2"] != (share{146, 154}) {
		t.Fatalf("after the weighed load: %v", got)
	}
	current, off := f.execution(t, "X-1").Revision, f.hoursIn(6) // the weighed load moved container 1's record
	ok(t, current+1)(f.module.RecordCargoUnloaded(ctx, api.RecordCargoUnloaded{CommandID: "unload", TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-1",
		ExpectedRevision: current, LineNo: line, Packs: 1, Reason: api.ReversalMisloaded, Evidence: evidence("tally", off), OccurredAt: off}))
	revision := int64(2)
	for i, m := range []share{{997, 1003}, {998, 1001}, {999, 1000}, {1000, 999}, {1001, 78}, {124, 77}, {123, 77}, {130, 5000}, {7, 7}, {100000, 123456}} {
		at := f.hoursIn(7)
		command := fmt.Sprint("measure-", i)
		if _, err := f.module.RecordCargoMeasurement(ctx, api.RecordCargoMeasurement{CommandID: command, TenantID: f.tenant, ActorID: "ops-1", LotID: "L-M",
			ExpectedRevision: revision, GrossWeight: kgm(m.kilos), Volume: cmq(m.cm3), Method: api.MethodScale, Evidence: evidence(command, at),
			OccurredAt: at}); err != nil {
			t.Fatalf("measured at %d kg and %d cm3: %v", m.kilos, m.cm3, err)
		}
		revision++
		got := agree(fmt.Sprintf("measured at %d kg and %d cm3", m.kilos, m.cm3))
		// the 4 packs on board by share take (measure - weighed line) x 4/6, rounded down, never below zero
		var kilos, cm3 int64
		for _, sh := range got {
			kilos, cm3 = kilos+sh.kilos, cm3+sh.cm3
		}
		if want := (share{max(m.kilos-123, 0) * 4 / 6, max(m.cm3-77, 0) * 4 / 6}); (share{kilos, cm3}) != want {
			t.Errorf("measured at %d kg and %d cm3: the lines by share carry %d kg and %d cm3 in all, want %d and %d", m.kilos, m.cm3, kilos, cm3, want.kilos,
				want.cm3)
		}
	}
}

// The review of V2.141, M1: a re-apportionment can change the unit a line carries (its lot comes to hold a line weighed
// in another unit, and the rest is worked out in grams), and a reversal's weight is in the unit its line carried when it
// was made. SH-2's 6 cartons weigh 300 KGM. 4 go on a PMC by share, 200 KGM; one is unloaded, weighed at 50 KGM. The
// line is then given, by the migrator's hand (a house whose plan changes its weight unit is not set up here), the
// allotment such a re-apportionment writes: 150,156 GRM for its 3 cartons, after 1 reversal. The 3 are unloaded whole,
// weighed at 150,300 g: a weight in kilograms is refused, the unload weighing expects the 150,156 g of the line, which
// the database reads in grams too (it read the reversal in the unit the line was loaded with, a thousand times as much,
// and refused), and the first reversal stays 50 KGM, read back so.
func TestAReversalIsInTheUnitItsLineCarriedThen(t *testing.T) {
	ctx := context.Background()
	f := buildUpDay(t, 0)
	conn := f.migrator(t)
	if conn == nil {
		t.Skip("set IDP_CARGO_MIGRATOR_DSN: the allotment in grams is written by the migrator")
	}
	at := f.at.Add(5 * time.Hour)
	f.openBuildUp(t, "X-B2", 2, "")
	ok(t, 3)(f.module.RecordCargoLoaded(ctx, f.load("load-b2", "X-B2", 2, "L-2", 4, f.at.Add(at4h))))
	unload := func(command string, expected, packs int64, weighed kernel.Quantity) api.RecordCargoUnloaded {
		return api.RecordCargoUnloaded{CommandID: command, TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-B2", ExpectedRevision: expected, LineNo: 1,
			Packs: packs, Reason: "MISLOADED", GrossWeight: weighed, Evidence: evidence(command, at), OccurredAt: at}
	}
	ok(t, 4)(f.module.RecordCargoUnloaded(ctx, unload("unload-1", 3, 1, kgm(50))))
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `SET LOCAL session_replication_role = replica`); err == nil {
		_, err = tx.Exec(ctx, `INSERT INTO cargo_phy.load_line_allotment (tenant_id,execution_id,line_no,allotment_no,measurement_no,cause,
            gross_weight_unit,gross_weight,reversals_seen,allotted_at,entered_at) VALUES ($1,'X-B2',1,1,1,'WEIGHED_LINE','GRM',150156,1,$2,now())`,
			f.tenant, at)
	}
	if err = errors.Join(err, tx.Commit(ctx)); err != nil {
		t.Fatalf("the allotment in grams: %v", err)
	}
	grams := func(n int64) kernel.Quantity { return kernel.Quantity{Unit: "GRM", Amount: n} }
	x := f.execution(t, "X-B2")
	if l := x.Lines[0]; l.LivePacks != 3 || l.LiveGrossWeight != grams(150156) || l.GrossWeight != kgm(200) || len(l.Allotments) != 1 ||
		x.Reversals[0].GrossWeight != kgm(50) {
		t.Fatalf("the PMC's line carrying grams: %+v, reversals %+v", l, x.Reversals)
	}
	if _, err := f.module.RecordCargoUnloaded(ctx, unload("unload-kg", 4, 3, kgm(150))); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("the rest unloaded weighed in kilograms, the line carrying grams: %v", err)
	}
	ok(t, 5)(f.module.RecordCargoUnloaded(ctx, unload("unload-rest", 4, 3, grams(150300))))
	x = f.execution(t, "X-B2")
	if r := x.Reversals; len(r) != 2 || r[0].GrossWeight != kgm(50) || r[0].Weighed != kgm(50) || r[1].GrossWeight != grams(150156) ||
		r[1].Weighed != grams(150300) {
		t.Fatalf("the reversals, each in the unit its line carried then: %+v", x.Reversals)
	}
	if w := x.Reversals[1].Weighing; w == nil || w.ExpectedGrams != 150_156 || w.WeighedGrams != 150_300 || w.Variance {
		t.Fatalf("the unload weighing: %+v", x.Reversals[1].Weighing)
	}
	// what came off the PMC since no reversal: 50 kg and 150,300 g, 200,300 g
	var cameOff, unit1, unit2 string
	if err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
		return e.QueryRow(ctx, `SELECT cargo_phy.uld_came_off_g($1,'X-B2',0)::text, cargo_phy.reversal_weight_unit($1,'X-B2',1,1),
            cargo_phy.reversal_weight_unit($1,'X-B2',1,2)`, f.tenant).Scan(&cameOff, &unit1, &unit2)
	}); err != nil || cameOff != "200300" || unit1 != "KGM" || unit2 != "GRM" {
		t.Fatalf("what came off the PMC: %s g, reversal 1 in %s, reversal 2 in %s (%v); want 200300, KGM, GRM", cameOff, unit1, unit2, err)
	}
}

// The review of V2.141, M3: no allotment for a line with nothing on board. A lot of 6 packs and 600 kg: 4 by share in
// container 1, 1 by share in container 2, unloaded again. By hand, with a measurement at 660 kg and container 1's
// share of it (440 kg), an allotment of container 2's empty line is refused.
func TestNoAllotmentOfALineWithNothingOnBoard(t *testing.T) {
	s := newSplitRun(t, 600, 600)
	f := s.f
	s.open("X-1", 1)
	s.open("X-2", 2)
	s.load("X-1", 4, 0, 0)
	line := s.load("X-2", 1, 0, 0)
	s.unload("X-2", line, 1)
	measure := `INSERT INTO cargo_phy.measurement_version (tenant_id,lot_id,version_no,gross_weight_unit,gross_weight,volume_unit,volume,method,
        evidence_source,evidence_reference,evidence_occurred_at,measured_by,measured_at,entered_at) VALUES ($1,'L-M',2,'KGM',660,'CMQ',660,'SCALE','WMS',
        'RAW',now(),'ops-1',now(),now())`
	allot := func(x string, kilos, seen int64) string {
		return fmt.Sprintf(`INSERT INTO cargo_phy.load_line_allotment (tenant_id,execution_id,line_no,allotment_no,measurement_no,cause,gross_weight_unit,
            gross_weight,volume_unit,volume,reversals_seen,allotted_at,entered_at) VALUES ($1,'%s',1,1,2,'MEASUREMENT','KGM',%d,'CMQ',%d,%d,now(),now())`,
			x, kilos, kilos, seen)
	}
	f.refused(t, "an allotment of a line with nothing on board", "23514", "load_line_allotment_of_measurement", measure, allot("X-1", 440, 0),
		allot("X-2", 100, 1))
	if err := f.rawTx(t, measure, allot("X-1", 440, 0)); err != nil {
		t.Fatalf("the same without the empty line's allotment: %v", err)
	}
}

// lineShares reads what each line on board by share of the lot carries, as the executions' views give it, and what
// cargo_phy.lot_line_shares divides for it: weight and volume with their units, by "execution/line".
func (f *fixture) lineShares(t *testing.T, lot string, xs ...string) (domain, database map[string]string) {
	t.Helper()
	domain, database = map[string]string{}, map[string]string{}
	if err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
		rows, err := e.Query(ctx, `SELECT execution_id, line_no, gross_weight, gross_weight_unit, coalesce(volume, 0), coalesce(volume_unit, '')
            FROM cargo_phy.lot_line_shares($1, $2)`, f.tenant, lot)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var x, wu, vu string
			var no int
			var w, v int64
			if err = rows.Scan(&x, &no, &w, &wu, &v, &vu); err != nil {
				return err
			}
			database[fmt.Sprint(x, "/", no)] = fmt.Sprint(w, " ", wu, ", ", v, " ", vu)
		}
		return rows.Err()
	}); err != nil {
		t.Fatal(err)
	}
	for _, x := range xs {
		for _, l := range f.execution(t, x).Lines {
			if l.LotID == lot && l.Basis == "APPORTIONED" && l.LivePacks > 0 {
				domain[fmt.Sprint(x, "/", l.LineNo)] = fmt.Sprint(l.LiveGrossWeight.Amount, " ", l.LiveGrossWeight.Unit, ", ", l.LiveVolume.Amount, " ", l.LiveVolume.Unit)
			}
		}
	}
	return domain, database
}

// The re-check of V2.141's review, N2: the domain and the database agree where units are mixed, on PostgreSQL. A lot
// of 7 packs, 1,000 kg and 2 MTQ: 3 packs and 1 pack by share in containers 1 and 2 (no cubic metre to take: 2 x 3/7
// and 2 x 4/7 less it, rounded down). A pack weighed for itself at 123 kg and 77,000 CMQ goes into container 3: the
// lot's volume is worked out in cubic centimetres, (2,000,000 - 77,000) x 4/6 = 1,282,000 cm3 over 3 and 1 packs. Another
// pack weighed at 50 kg and 2 FTQ (56,633.69, 56,634 cm3) follows. The lot is then measured with volumes in MTQ, in CMQ,
// with none (the weighed lines keep theirs), and with one again: every command's allotments pass the database's own
// division at commit, and after each the lines carry what cargo_phy.lot_line_shares divides, units included.
func TestTheDomainAndTheDatabaseAgreeOnSharesInMixedVolumeUnits(t *testing.T) {
	ctx := context.Background()
	s := newRunOf(t, 3, 12, 7, 1000, kernel.Quantity{Unit: "MTQ", Amount: 2}, false)
	f := s.f
	for i := 1; i <= 3; i++ {
		s.open(fmt.Sprint("X-", i), i)
	}
	agree := func(when string, lines int) map[string]string {
		t.Helper()
		domain, database := f.lineShares(t, "L-M", "X-1", "X-2", "X-3")
		if len(database) != lines || fmt.Sprint(database) != fmt.Sprint(domain) {
			t.Fatalf("%s: the lines carry %v, the database divides %v", when, domain, database)
		}
		return domain
	}
	s.loadAs("ops-1", "X-1", "L-M", 3, 0, 0, 4)
	s.loadAs("ops-1", "X-2", "L-M", 1, 0, 0, 4)
	s.loadAs("ops-1", "X-3", "L-M", 1, 123, 77000, 4)
	if got := agree("a pack weighed with its volume in CMQ", 2); got["X-1/1"] != "438 KGM, 961500 CMQ" || got["X-2/1"] != "146 KGM, 320500 CMQ" {
		t.Fatalf("after the pack weighed with its volume in CMQ: %v", got)
	}
	feet := f.load("load-feet", "X-3", f.execution(t, "X-3").Revision, "L-M", 1, f.hoursIn(4))
	feet.GrossWeight, feet.Volume = kgm(50), kernel.Quantity{Unit: "FTQ", Amount: 2}
	if _, err := f.module.RecordCargoLoaded(ctx, feet); err != nil {
		t.Fatalf("a pack weighed with its volume in FTQ: %v", err)
	}
	// (2,000,000 - 77,000 - 56,634) x 4/5 = 1,493,092.8, 1,493,092 cm3: 1,119,819 + 373,273; (1000 - 173) x 4/5 = 661.6, 661 kg
	if got := agree("a pack weighed with its volume in FTQ", 2); got["X-1/1"] != "496 KGM, 1119819 CMQ" || got["X-2/1"] != "165 KGM, 373273 CMQ" {
		t.Fatalf("after the pack weighed with its volume in FTQ: %v", got)
	}
	revision := int64(2)
	for i, m := range []struct {
		kilos  int64
		volume kernel.Quantity
	}{{1000, kernel.Quantity{Unit: "MTQ", Amount: 3}}, {997, cmq(2500001)}, {998, kernel.Quantity{}}, {999, kernel.Quantity{Unit: "MTQ", Amount: 1}},
		{1001, kernel.Quantity{Unit: "DMQ", Amount: 2345}}, {173, cmq(133634)}, {100, cmq(1)}} {
		at, command := f.hoursIn(7), fmt.Sprint("measure-", i)
		if _, err := f.module.RecordCargoMeasurement(ctx, api.RecordCargoMeasurement{CommandID: command, TenantID: f.tenant, ActorID: "ops-1", LotID: "L-M",
			ExpectedRevision: revision, GrossWeight: kgm(m.kilos), Volume: m.volume, Method: api.MethodScale, Evidence: evidence(command, at),
			OccurredAt: at}); err != nil {
			t.Fatalf("measured at %d kg and %v: %v", m.kilos, m.volume, err)
		}
		revision++
		got := agree(fmt.Sprintf("measured at %d kg and %v", m.kilos, m.volume), 2)
		if m.volume == (kernel.Quantity{}) && (!strings.HasSuffix(got["X-1/1"], ", 0 ") || !strings.HasSuffix(got["X-2/1"], ", 0 ")) {
			t.Errorf("measured with no volume: the lines by share carry %v, want no volume", got)
		}
	}
}

// And in mixed weight units. The house is attached under a plan in KGM; FUL then plans in LBR, and the lot received
// after it is measured in pounds: 7 packs, 2,000 LBR (907,184.74, 907,185 g) and 1,000 cm3. 3 packs and 1 pack by share
// in containers 1 and 2 carry pounds. A pack weighed for itself, in the house entry's kilograms, 123 KGM, goes into
// container 3: the rest is worked out in grams, (907,185 - 123,000) x 4/6 = 522,790 g, 392,092.5 + 130,697.5, the gram
// left to the lower unit number (and (1,000 - 77) x 4/6 = 615 cm3, 461.25 + 153.75: 461 + 154). The lot is then measured again in pounds, at weights that convert with remainders.
func TestTheDomainAndTheDatabaseAgreeOnSharesInMixedWeightUnits(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	u := &unitFUL{fulStub: f.ful}
	module, err := phymodule.New(f.db, u, policy{}, phymodule.WithLocations(locationStub{}), phymodule.WithEquipment(equipmentStub{}))
	if err != nil {
		t.Fatal(err)
	}
	f.module = module
	f.ful.sea["SH-M"] = true
	f.ful.packs["SH-M"] = 12
	f.createSea(t, "C-S", api.KindSeaLCLOwn)
	for i := 1; i <= 3; i++ {
		ok(t, int64(i)+1)(f.module.PlanLoadUnit(ctx, f.planUnit(fmt.Sprint("plan-", i), "C-S", int64(i), "22G1")))
	}
	if _, err = f.module.AttachHouse(ctx, f.attach("attach", "C-S", "SH-M", 0)); err != nil {
		t.Fatal(err)
	}
	f.ful.allocate("SH-M", "C-S")
	ok(t, 5)(f.module.CloseConsolidation(ctx, f.closeCmd("close", "C-S", 4)))
	u.set("LBR")
	at := f.hoursIn(3)
	rcv := f.receive("rcv", "L-M", "SH-M", 0, 7, api.ConditionGood, at)
	rcv.Facility = cfsShanghai
	ok(t, 1)(f.module.ReceiveCargo(ctx, rcv))
	pounds := func(n int64) kernel.Quantity { return kernel.Quantity{Unit: "LBR", Amount: n} }
	measure := func(command string, expected, lb int64, at time.Time) {
		t.Helper()
		if _, err := f.module.RecordCargoMeasurement(ctx, api.RecordCargoMeasurement{CommandID: command, TenantID: f.tenant, ActorID: "ops-1", LotID: "L-M",
			ExpectedRevision: expected, GrossWeight: pounds(lb), Volume: cmq(1000), Method: api.MethodScale, Evidence: evidence(command, at),
			OccurredAt: at}); err != nil {
			t.Fatalf("measured at %d lb: %v", lb, err)
		}
	}
	measure("measure", 1, 2000, at)
	s := &splitRun{t: t, f: f, rev: map[string]int64{}, lot: 2}
	for i := 1; i <= 3; i++ {
		s.open(fmt.Sprint("X-", i), i)
	}
	agree := func(when string) map[string]string {
		t.Helper()
		domain, database := f.lineShares(t, "L-M", "X-1", "X-2", "X-3")
		if len(database) != 2 || fmt.Sprint(database) != fmt.Sprint(domain) {
			t.Fatalf("%s: the lines carry %v, the database divides %v", when, domain, database)
		}
		return domain
	}
	s.loadAs("ops-1", "X-1", "L-M", 3, 0, 0, 4)
	s.loadAs("ops-1", "X-2", "L-M", 1, 0, 0, 4)
	if got := agree("by share, in pounds"); got["X-1/1"] != "857 LBR, 428 CMQ" || got["X-2/1"] != "285 LBR, 143 CMQ" {
		t.Fatalf("by share, in pounds: %v", got)
	}
	s.loadAs("ops-1", "X-3", "L-M", 1, 123, 77, 4)
	if got := agree("a pack weighed in kilograms"); got["X-1/1"] != "392093 GRM, 461 CMQ" || got["X-2/1"] != "130697 GRM, 154 CMQ" {
		t.Fatalf("after the pack weighed in kilograms: %v", got)
	}
	for i, lb := range []int64{2001, 1999, 272, 271, 300, 100000} {
		measure(fmt.Sprint("measure-", i), int64(2+i), lb, f.hoursIn(7))
		agree(fmt.Sprintf("measured at %d lb", lb))
	}
}
