//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	bentopg "go.idp.xyz/idp-bento-go/postgres"

	"go.idp.xyz/idp-cargo/internal/contexts/phy/api"
)

// V2.142 (验收标准_阶段5收尾_状况组合.md 十, the owner's twenty-fourth decision; the review of V2.141, L2): a measurement
// is of the packs the lot had received when it was made, and packs received after the lot's latest measurement are not
// loaded by share of it.

// With the real commands. A lot of 6 cartons, 600 kg and 600 cm3 (12 planned, still receiving): 2 go into container 1
// by share, 200 kg. 2 more cartons are received, at the same business time as the measurement: the lot says it was
// measured before its latest receipt, by the order the two were recorded in. A load by share is refused, into either
// container, and writes nothing; cartons weighed for themselves are loaded, and container 1's line keeps its 200 kg (the
// owner's twenty-fifth decision: nothing is divided by a measure older than the lot's latest receipt; V2.141 would have
// given it (600 - 150) x 2/6 = 150 kg). Measured again at 800 kg, every line takes its share and the lot is loaded by
// share again.
func TestPacksReceivedAfterTheMeasurementAreNotLoadedByShareOnPostgres(t *testing.T) {
	ctx := context.Background()
	s := newRunOf(t, 2, 12, 6, 600, cmq(600), false)
	f := s.f
	s.open("X-1", 1)
	s.open("X-2", 2)
	s.loadAs("ops-1", "X-1", "L-M", 2, 0, 0, 4)
	lot := f.lot(t, "L-M")
	if lot.MeasuredBeforeReceipt || len(lot.Measurements) != 1 || lot.Measurements[0].ReceiptLines != 1 {
		t.Fatalf("the lot measured after its only receipt: %+v", lot)
	}
	more := f.receive("rcv-more", "L-M", "SH-M", 2, 2, api.ConditionGood, f.hoursIn(3)) // the business time of the measurement
	more.Facility = cfsShanghai
	ok(t, 3)(f.module.ReceiveCargo(ctx, more))
	if lot = f.lot(t, "L-M"); !lot.MeasuredBeforeReceipt || lot.Measurements[0].ReceiptLines != 1 || len(lot.Lines) != 2 {
		t.Fatalf("2 cartons received after the measurement: %+v", lot)
	}
	events := len(f.outboxTypes(t))
	for _, x := range []string{"X-1", "X-2"} {
		before := f.execution(t, x)
		_, err := f.module.RecordCargoLoaded(ctx, f.load("share-"+x, x, before.Revision, "L-M", 1, f.hoursIn(5)))
		if !errors.Is(err, api.ErrRejected) || !strings.Contains(err.Error(), "PHY_LOT_MEASURED_BEFORE_RECEIPT") ||
			!strings.Contains(err.Error(), "measure it again, or weigh these packs for themselves") {
			t.Fatalf("a load by share into %s of a lot measured before its latest receipt: %v", x, err)
		}
		if after := f.execution(t, x); after.Revision != before.Revision || len(after.Lines) != len(before.Lines) || len(f.outboxTypes(t)) != events {
			t.Fatalf("the refused load wrote: %+v", after)
		}
	}
	x1 := f.execution(t, "X-1").Revision
	s.loadAs("ops-1", "X-2", "L-M", 2, 150, 150, 5)
	if x := f.execution(t, "X-1"); x.Lines[0].LiveGrossWeight != kgm(200) || len(x.Lines[0].Allotments) != 0 || x.Revision != x1 {
		t.Fatalf("container 1 after the weighed load into container 2: %+v at revision %d (want its 200 kg, not written, revision %d)", x.Lines[0],
			x.Revision, x1)
	}
	at := f.hoursIn(6)
	ok(t, 4)(f.module.RecordCargoMeasurement(ctx, api.RecordCargoMeasurement{CommandID: "measure-again", TenantID: f.tenant, ActorID: "ops-1", LotID: "L-M",
		ExpectedRevision: 3, GrossWeight: kgm(800), Volume: cmq(800), Method: api.MethodScale, Evidence: evidence("measure-again", at), OccurredAt: at}))
	if lot = f.lot(t, "L-M"); lot.MeasuredBeforeReceipt || lot.Measurements[1].ReceiptLines != 2 {
		t.Fatalf("the lot measured again: %+v", lot.Measurements)
	}
	if l := f.execution(t, "X-1").Lines[0]; l.LiveGrossWeight != kgm(216) || len(l.Allotments) != 1 || l.Allotments[0].Cause != api.AllotmentOfMeasurement {
		t.Fatalf("container 1's line once the lot is measured again: %+v", l)
	}
	s.loadAs("ops-1", "X-2", "L-M", 1, 0, 0, 7)
	// the measurement gave container 1's 2 cartons (800 - 150) x 2/6 = 216.67, 216 kg; the new carton takes (800 - 150) x 3/6 = 325 less 216
	if a, b := f.execution(t, "X-1").Lines[0], f.execution(t, "X-2").Lines[1]; a.LiveGrossWeight != kgm(216) || b.LiveGrossWeight != kgm(109) {
		t.Fatalf("by share once measured again: container 1 %v, the new carton %v; want 216 and 109 kg", a.LiveGrossWeight, b.LiveGrossWeight)
	}
}

// The database's two rules, by hand. The same lot: 6 cartons, 600 kg, 2 by share in container 1, then 2 more received.
func TestTheDatabaseRulesOfAMeasurementAndItsReceiptLines(t *testing.T) {
	ctx := context.Background()
	s := newRunOf(t, 2, 12, 6, 600, cmq(600), false)
	f := s.f
	s.open("X-1", 1)
	s.open("X-2", 2)
	s.loadAs("ops-1", "X-1", "L-M", 2, 0, 0, 4)
	line := func(x string, no int, basis string, measurement string) string {
		return fmt.Sprintf(`INSERT INTO cargo_phy.load_line (tenant_id,execution_id,line_no,consolidation_id,shipment_id,lot_id,entry_no,packs,
            gross_weight_unit,gross_weight,volume_unit,volume,basis,measurement_no,evidence_source,evidence_reference,evidence_occurred_at,loaded_by,loaded_at,
            entered_at,condition) VALUES ($1,'%s',%d,'C-S','SH-M','L-M',1,1,'KGM',100,'CMQ',100,'%s',%s,'WMS','RAW',now(),'ops-1',now(),now(),'GOOD')`,
			x, no, basis, measurement)
	}
	measure := func(no int, kilos int64, lines string) string {
		return fmt.Sprintf(`INSERT INTO cargo_phy.measurement_version (tenant_id,lot_id,version_no,gross_weight_unit,gross_weight,volume_unit,volume,method,
            evidence_source,evidence_reference,evidence_occurred_at,measured_by,measured_at,entered_at,receipt_lines) VALUES ($1,'L-M',%d,'KGM',%d,'CMQ',%d,
            'SCALE','WMS','RAW',now(),'ops-1',now(),now(),%s)`, no, kilos, kilos, lines)
	}
	allot := func(no, measurement int, kilos int64) string {
		return fmt.Sprintf(`INSERT INTO cargo_phy.load_line_allotment (tenant_id,execution_id,line_no,allotment_no,measurement_no,cause,gross_weight_unit,
            gross_weight,volume_unit,volume,reversals_seen,allotted_at,entered_at) VALUES ($1,'X-1',1,%d,%d,'MEASUREMENT','KGM',%d,'CMQ',%d,0,now(),now())`,
			no, measurement, kilos, kilos)
	}
	rollback := errors.New("rolled back")
	accepted := func(name string, statements ...string) {
		t.Helper()
		if err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
			for _, s := range append(statements, `SET CONSTRAINTS ALL IMMEDIATE`) {
				var args []any
				if strings.Contains(s, "$1") {
					args = append(args, f.tenant)
				}
				if _, err := e.Exec(ctx, s, args...); err != nil {
					return err
				}
			}
			return rollback
		}); !errors.Is(err, rollback) {
			t.Errorf("%s: %v, want it accepted", name, err)
		}
	}
	// before the second receipt: a line by share is written, and a measurement says how many receipt lines it is of
	accepted("a line by share of a lot measured after its receipts", line("X-2", 1, "APPORTIONED", "1"))
	f.refused(t, "a measurement that says it is of 2 receipt lines, the lot having 1", "23514", "measurement_version_receipt_lines",
		measure(2, 660, "2"), allot(1, 2, 220))
	accepted("a measurement of the lot's 1 receipt line", measure(2, 660, "1"), allot(1, 2, 220))
	more := f.receive("rcv-more", "L-M", "SH-M", 2, 2, api.ConditionGood, f.hoursIn(3))
	more.Facility = cfsShanghai
	ok(t, 3)(f.module.ReceiveCargo(ctx, more))
	const refusal = "load_line_share_measured_before_receipt"
	f.refused(t, "a line by share of a lot that received packs after its measurement", "23514", refusal, line("X-2", 1, "APPORTIONED", "1"))
	f.refused(t, "the same into the container that holds the lot already", "23514", refusal, line("X-1", 2, "APPORTIONED", "1"))
	// the same line once the lot is measured again in the transaction; the database fills the number of receipt lines
	// when the measurement gives none (container 1's 2 cartons take 660 x 2/8 = 165 kg of it)
	if err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
		for _, s := range []string{measure(2, 660, "NULL"), allot(1, 2, 165)} {
			if _, err := e.Exec(ctx, s, f.tenant); err != nil {
				return err
			}
		}
		var lines int
		if err := e.QueryRow(ctx, `SELECT receipt_lines FROM cargo_phy.measurement_version WHERE tenant_id=$1 AND lot_id='L-M' AND version_no=2`,
			f.tenant).Scan(&lines); err != nil || lines != 2 {
			return fmt.Errorf("the measurement written without its receipt lines is of %d (%v), want 2", lines, err)
		}
		if _, err := e.Exec(ctx, line("X-2", 1, "APPORTIONED", "2"), f.tenant); err != nil {
			return fmt.Errorf("a line by share after the measurement: %w", err)
		}
		return rollback
	}); !errors.Is(err, rollback) {
		t.Errorf("measured again, then loaded by share, in one transaction: %v", err)
	}
	f.refused(t, "a measurement that says it is of 1 receipt line, the lot having 2", "23514", "measurement_version_receipt_lines",
		measure(2, 660, "1"), allot(1, 2, 165))
	// while the lot has received since its measurement (the twenty-fifth decision): a line weighed for itself is written
	// and the lines on board are not checked against a share; an allotment is refused
	accepted("a line weighed for itself, the line on board left as it is", line("X-2", 1, "MEASURED", "NULL"))
	f.refused(t, "an allotment by a measure older than the lot's latest receipt", "23514", "load_line_allotment_of_measurement",
		line("X-2", 1, "MEASURED", "NULL"), strings.Replace(allot(1, 1, 150), "'MEASUREMENT'", "'WEIGHED_LINE'", 1))
	// the re-check's N1: a measurement and the line's share of it, then a receipt line in the same transaction, which
	// would leave the allotment unchecked and the lot measured before its latest receipt
	f.refused(t, "an allotment in a transaction that ends with a receipt after the measurement", "23514", "load_line_allotment_of_measurement",
		measure(2, 660, "2"), allot(1, 2, 165), `INSERT INTO cargo_phy.receipt_line (tenant_id,lot_id,line_no,packs,package_type,condition,
            evidence_source,evidence_reference,evidence_occurred_at,received_by,received_at,entered_at) VALUES ($1,'L-M',3,1,'CT','GOOD','WMS','RAW',
            now(),'ops-1',now(),now())`)
	f.refused(t, "a measurement of no receipt line", "23514", "", measure(2, 660, "0"))
}

// A lot opened by a transfer: its measurement, the weighing of the cartons that moved, is of its transfer's line, so it
// is loaded by share; a carton received after is not, until the lot is measured again. The source's measure of what
// stays is of the receipt lines its measure was of.
func TestALotOpenedByATransferIsMeasuredUntilItReceivesMore(t *testing.T) {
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
	ok(t, 3)(f.transferLot(ctx, api.TransferLotPacks{CommandID: "move", TenantID: f.tenant, ActorID: "ops-1", LotID: "L-SH-1", ExpectedRevision: 2,
		ToLotID: "L-SH-1B", ToShipmentID: "SH-1B", Packs: 2, Weighing: &api.Weighing{GrossWeight: kgm(98), Method: api.MethodScale,
			Evidence: evidence("weigh-moved", move)}, LabelReference: "LBL-SH-1B", Evidence: evidence("relabel", move), OccurredAt: move}))
	src, dst := f.lot(t, "L-SH-1"), f.lot(t, "L-SH-1B")
	if dst.MeasuredBeforeReceipt || len(dst.Measurements) != 1 || dst.Measurements[0].ReceiptLines != 1 || src.MeasuredBeforeReceipt ||
		src.Measurements[1].Method != "DERIVED" || src.Measurements[1].ReceiptLines != 1 {
		t.Fatalf("after the transfer: the new lot %+v, the source %+v", dst.Measurements, src.Measurements)
	}
	ok(t, 1)(f.module.AttachHouse(ctx, f.attach("attach-b", "C-1", "SH-1B", 0)))
	f.tender(t, "X-T", "C-1", move)
	ok(t, 3)(f.module.RecordCargoLoaded(ctx, f.load("load-1", "X-T", 2, "L-SH-1B", 1, move)))
	ok(t, 2)(f.module.ReceiveCargo(ctx, f.receive("rcv-short", "L-SH-1B", "SH-1B", 1, 1, api.ConditionGood, move)))
	if _, err := f.module.RecordCargoLoaded(ctx, f.load("load-2", "X-T", 3, "L-SH-1B", 1, move)); !errors.Is(err, api.ErrRejected) ||
		!strings.Contains(err.Error(), "PHY_LOT_MEASURED_BEFORE_RECEIPT") {
		t.Fatalf("a carton loaded by share after the short one was received: %v", err)
	}
	if dst = f.lot(t, "L-SH-1B"); !dst.MeasuredBeforeReceipt {
		t.Fatalf("the new lot after its short carton arrived: %+v", dst)
	}
}

// The owner's twenty-fifth decision on PostgreSQL: packs do not leave, by a transfer, a lot that received packs after
// its measurement, unless all it holds moves weighed. SH-1 plans 10 cartons; its lot: 6 weighed at 300 kg, 2 more received.
//   - Part of it (2 cartons weighed) is refused, and all of it unweighed, each before anything is written; the
//     pre-check the one-step runs before it records an operation refuses the same.
//   - By hand, the measure derived for what would stay, and a measure carried to a new lot, are refused.
//   - All 8 cartons move weighed at 410 kg: the new lot's measure is that weighing.
func TestPacksDoNotLeaveALotMeasuredBeforeItsLatestReceiptUnlessAllMoveWeighed(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.ful.replan("SH-1", 10) // the house plans 10 cartons: 8 are received, 2 are expected still
	f.create(t, "C-1")
	ok(t, 1)(f.module.AttachHouse(ctx, f.attach("attach", "C-1", "SH-1", 0)))
	at := f.hoursIn(3)
	ok(t, 1)(f.module.ReceiveCargo(ctx, f.receive("rcv", "L-SH-1", "SH-1", 0, 6, api.ConditionGood, at)))
	ok(t, 2)(f.module.RecordCargoMeasurement(ctx, api.RecordCargoMeasurement{CommandID: "weigh", TenantID: f.tenant, ActorID: "ops-1", LotID: "L-SH-1",
		ExpectedRevision: 1, GrossWeight: kgm(300), Method: api.MethodScale, Evidence: evidence("weigh", at), OccurredAt: at}))
	ok(t, 3)(f.module.ReceiveCargo(ctx, f.receive("rcv-more", "L-SH-1", "SH-1", 2, 2, api.ConditionGood, at)))
	move := f.hoursIn(4)
	weighing := func(kilos int64) *api.Weighing {
		return &api.Weighing{GrossWeight: kgm(kilos), Method: api.MethodScale, Evidence: evidence("weigh-moved", move)}
	}
	transfer := func(command string, packs int64, w *api.Weighing) api.TransferLotPacks {
		return api.TransferLotPacks{CommandID: command, TenantID: f.tenant, ActorID: "ops-1", LotID: "L-SH-1", ExpectedRevision: 3, ToLotID: "L-SH-1B",
			ToShipmentID: "SH-1B", Packs: packs, Weighing: w, LabelReference: "LBL-SH-1B", Evidence: evidence("relabel-"+command, move), OccurredAt: move}
	}
	refused := func(name string, err error) {
		t.Helper()
		if !errors.Is(err, api.ErrRejected) || !strings.Contains(err.Error(), "PHY_LOT_MEASURED_BEFORE_RECEIPT") {
			t.Fatalf("%s: %v, want the refusal of a lot measured before its latest receipt", name, err)
		}
		if lot := f.lot(t, "L-SH-1"); len(lot.Transfers) != 0 || lot.Revision != 3 || len(lot.Measurements) != 1 {
			t.Fatalf("%s: the refused transfer wrote: %+v", name, lot)
		}
	}
	f.ful.split("SH-1B", "SH-1", 2)
	f.ful.replan("SH-1", 8)
	_, err := f.transferLot(ctx, transfer("move-part", 2, weighing(98)))
	refused("part of the lot, weighed", err)
	f.ful.split("SH-1B", "SH-1", 8)
	f.ful.replan("SH-1", 2)
	_, err = f.transferLot(ctx, transfer("move-all-unweighed", 8, nil))
	refused("all of the lot, unweighed", err)
	// by hand: a transfer of 2 cartons with the measure derived for what stays; a lot carrying the source's measure
	second := func(packs int, method, measurement string) []string {
		return []string{
			fmt.Sprintf(`INSERT INTO cargo_phy.cargo_lot (tenant_id,lot_id,shipment_id,facility_location,facility_code,transport_mode,state,expected_ful_revision,
              expected_plan_version,expected_packs,expected_weight_unit,expected_gross_weight) SELECT tenant_id,'L-RAW','SH-RAW',facility_location,
              facility_code,transport_mode,'RECEIVING',1,1,%d,'KGM',%d FROM cargo_phy.cargo_lot WHERE tenant_id=$1 AND lot_id='L-SH-1'`, packs, 50*packs),
			fmt.Sprintf(`INSERT INTO cargo_phy.lot_transfer (tenant_id,lot_id,transfer_no,to_lot_id,to_shipment_id,packs,label_reference,evidence_source,
              evidence_reference,evidence_occurred_at,transferred_by,transferred_at,entered_at,package_type,receipt_lines,measurement_no,operation_id)
              VALUES ($1,'L-SH-1',1,'L-RAW','SH-RAW',%d,'LBL','WMS','RAW',now(),'ops-1',now(),now(),'CT',2,1,'OP-RAW')`, packs),
			fmt.Sprintf(`INSERT INTO cargo_phy.receipt_line (tenant_id,lot_id,line_no,packs,package_type,condition,evidence_source,evidence_reference,
              evidence_occurred_at,received_by,received_at,entered_at,transfer_lot_id,transfer_no,transfer_whole)
              VALUES ($1,'L-RAW',1,%d,'CT','GOOD','WMS','RAW',now(),'ops-1',now(),now(),'L-SH-1',1,%t)`, packs, packs == 8),
			measurement,
		}
	}
	derived := `INSERT INTO cargo_phy.measurement_version (tenant_id,lot_id,version_no,gross_weight_unit,gross_weight,method,evidence_source,
        evidence_reference,evidence_occurred_at,measured_by,measured_at,entered_at,transfer_no) VALUES ($1,'L-SH-1',2,'KGM',202,'DERIVED','WMS','RAW',
        now(),'ops-1',now(),now(),1)`
	carried := `INSERT INTO cargo_phy.measurement_version (tenant_id,lot_id,version_no,gross_weight_unit,gross_weight,method,evidence_source,
        evidence_reference,evidence_occurred_at,measured_by,measured_at,entered_at) VALUES ($1,'L-RAW',1,'KGM',300,'CARRIED','WMS','RAW',now(),'ops-1',
        now(),now())`
	const stale = "measurement_version_of_stale_measure"
	f.refused(t, "a measure derived from one older than the lot's latest receipt", "23514", stale, append(second(2, "", `INSERT INTO
        cargo_phy.measurement_version (tenant_id,lot_id,version_no,gross_weight_unit,gross_weight,method,evidence_source,evidence_reference,
        evidence_occurred_at,measured_by,measured_at,entered_at) VALUES ($1,'L-RAW',1,'KGM',98,'SCALE','WMS','RAW',now(),'ops-1',now(),now())`), derived)...)
	f.refused(t, "a measure older than its lot's latest receipt carried to a new lot", "23514", stale, second(8, "", carried)...)

	ok(t, 4)(f.transferLot(ctx, transfer("move-all", 8, weighing(410))))
	dst := f.lot(t, "L-SH-1B")
	if len(dst.Measurements) != 1 || dst.Measurements[0].Method != api.MethodScale || dst.Measurements[0].GrossWeight != kgm(410) ||
		dst.Measurements[0].ReceiptLines != 1 || dst.MeasuredBeforeReceipt || dst.HeldPacks != 8 {
		t.Fatalf("the lot that took all its source held, weighed: %+v", dst)
	}
}
