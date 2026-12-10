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
// container, and writes nothing; cartons weighed for themselves are loaded (and container 1's line takes its share of
// the rest, as after any weighed load). Measured again at 800 kg, the lot is loaded by share again.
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
	s.loadAs("ops-1", "X-2", "L-M", 2, 150, 150, 5)
	// container 1's 2 cartons take their share of the rest: (600 - 150) x 2/6 = 150 kg
	if l := f.execution(t, "X-1").Lines[0]; l.LiveGrossWeight != kgm(150) || len(l.Allotments) != 1 {
		t.Fatalf("container 1's line after the weighed load: %+v", l)
	}
	at := f.hoursIn(6)
	ok(t, 4)(f.module.RecordCargoMeasurement(ctx, api.RecordCargoMeasurement{CommandID: "measure-again", TenantID: f.tenant, ActorID: "ops-1", LotID: "L-M",
		ExpectedRevision: 3, GrossWeight: kgm(800), Volume: cmq(800), Method: api.MethodScale, Evidence: evidence("measure-again", at), OccurredAt: at}))
	if lot = f.lot(t, "L-M"); lot.MeasuredBeforeReceipt || lot.Measurements[1].ReceiptLines != 2 {
		t.Fatalf("the lot measured again: %+v", lot.Measurements)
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
