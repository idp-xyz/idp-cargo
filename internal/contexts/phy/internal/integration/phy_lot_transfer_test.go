//go:build integration

package integration

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/phy/api"
)

// V2.128, stage 5 (验收标准 八.7c): received cartons a re-plan moves to a new shipment move to its lot, not received
// again; PHY's part, on PostgreSQL.

// TestReceivedCartonsMoveToANewLotOnPostgres: SH-1's 6 cartons are received at the warehouse, weighed at 300 kg and
// screened PASSED; 2 move to SH-1B's new lot L-SH-1B, weighed at 98 kg: L-SH-1 received 6 and holds 4, measured 202 kg
// (derived); L-SH-1B holds 2, measured 98 kg, screened PASSED (inherited). Refused through PHY: part of the lot moved
// unweighed, more than it holds. Refused past PHY: a transfer of more than the source holds free, a transfer of part of
// a lot with no weighing, a new lot that does not carry the source's screening. The short carton arriving for SH-1B is
// received on its lot.
func TestReceivedCartonsMoveToANewLotOnPostgres(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	at := f.at.Add(time.Hour)
	f.create(t, "C-1") // SH-1 is a house of C-1, whose entry plans its 6 until the re-plan refreshes it (八.7d 4, N1)
	ok(t, 1)(f.module.AttachHouse(ctx, f.attach("attach-SH-1", "C-1", "SH-1", 0)))
	ok(t, 1)(f.module.ReceiveCargo(ctx, f.receive("rcv-L-SH-1", "L-SH-1", "SH-1", 0, 6, api.ConditionGood, at)))
	ok(t, 2)(f.module.RecordCargoMeasurement(ctx, api.RecordCargoMeasurement{CommandID: "measure-L-SH-1", TenantID: f.tenant, ActorID: "ops-1",
		LotID: "L-SH-1", ExpectedRevision: 1, GrossWeight: kgm(300), Method: api.MethodScale, Evidence: evidence("measure-L-SH-1", at), OccurredAt: at}))
	ok(t, 3)(f.module.RecordScreeningResult(ctx, api.RecordScreeningResult{CommandID: "screen-L-SH-1", TenantID: f.tenant, ActorID: "ops-1",
		LotID: "L-SH-1", ExpectedRevision: 2, Outcome: api.ScreeningPassed, Screener: "PVG security station", Method: "XRAY", Reference: "SC-1",
		Evidence: api.Evidence{Source: "PVG-SECURITY", Reference: "SC-1", OccurredAt: at}, OccurredAt: at}))
	f.ful.split("SH-1B", "SH-1", 3) // 2 received cartons and 1 short
	f.ful.replan("SH-1", 3)         // the re-plan cut SH-1 first (八.7d 4)
	move := at.Add(time.Hour)
	transfer := func(command string, packs int64, weighing *api.Weighing) api.TransferLotPacks {
		return api.TransferLotPacks{CommandID: command, TenantID: f.tenant, ActorID: "ops-1", LotID: "L-SH-1", ExpectedRevision: 3, ToLotID: "L-SH-1B",
			ToShipmentID: "SH-1B", Packs: packs, Weighing: weighing, LabelReference: "LBL-SH-1B", Evidence: evidence("relabel-"+command, move),
			OccurredAt: move}
	}
	weighed := &api.Weighing{GrossWeight: kgm(98), Method: api.MethodScale, Evidence: evidence("weigh-SH-1B", move)}
	if _, err := f.transferLot(ctx, transfer("move-unweighed", 2, nil)); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("part of the lot moved unweighed: %v", err)
	}
	if _, err := f.transferLot(ctx, transfer("move-7", 7, weighed)); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("7 of 6 packs moved: %v", err)
	}
	ok(t, 4)(f.transferLot(ctx, transfer("move-2", 2, weighed)))
	src, dst := f.lot(t, "L-SH-1"), f.lot(t, "L-SH-1B")
	last := src.Measurements[len(src.Measurements)-1]
	if src.ReceivedPacks != 6 || src.HeldPacks != 4 || len(src.Transfers) != 1 || src.Transfers[0].ToLotID != "L-SH-1B" || last.Method != "DERIVED" ||
		last.GrossWeight != kgm(202) || last.TransferNo != 1 {
		t.Fatalf("the source after the transfer: %+v", src)
	}
	if dst.ShipmentID != "SH-1B" || dst.HeldPacks != 2 || dst.Lines[0].TransferFromLotID != "L-SH-1" || dst.Measurements[0].GrossWeight != kgm(98) ||
		dst.Screening != api.ScreeningPassed || dst.Screenings[0].InheritedFromLotID != "L-SH-1" || dst.State != "RECEIVING" {
		t.Fatalf("the new lot: %+v", dst)
	}
	// the short carton arrives for SH-1B
	ok(t, 2)(f.module.ReceiveCargo(ctx, f.receive("rcv-L-SH-1B", "L-SH-1B", "SH-1B", 1, 1, api.ConditionGood, move.Add(time.Hour))))
	if dst = f.lot(t, "L-SH-1B"); dst.HeldPacks != 3 || dst.ReceivedPacks != 3 {
		t.Fatalf("the short carton received on the new lot: %+v", dst)
	}

	// past PHY: a second transfer of L-SH-1 to a lot L-SH-1C written by hand, which rolls back
	var pgErr *pgconn.PgError
	dgFirst := false // V2.175's review, M1: the source holds dangerous goods the raw transfer does not carry
	raw := func(name string, packs int64, weighing bool, outcome string, entered string, measured any, constraint string) {
		t.Helper()
		err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
			type stmt struct {
				sql  string
				args []any
			}
			if dgFirst {
				if _, err := e.Exec(ctx, `INSERT INTO cargo_phy.dangerous_goods_record (tenant_id,lot_id,record_no,items,evidence_source,evidence_reference,
                  evidence_occurred_at,recorded_by,recorded_at,entered_at) VALUES ($1,'L-SH-1',1,'[{"un_number":"UN1203","class":"3","subsidiary":[],
                  "packing_group":"II","cargo_aircraft_only":false}]','DGD','D-1',now(),'wh-1',now(),now())`, f.tenant); err != nil {
					return err
				}
			}
			for _, s := range []stmt{
				{`INSERT INTO cargo_phy.cargo_lot (tenant_id,lot_id,shipment_id,facility_location,facility_code,transport_mode,state,expected_ful_revision,
                  expected_plan_version,expected_packs,expected_weight_unit,expected_gross_weight) SELECT tenant_id,'L-SH-1C','SH-1C',facility_location,
                  facility_code,transport_mode,'RECEIVING',1,1,$2::bigint,'KGM',50*$2::bigint FROM cargo_phy.cargo_lot WHERE tenant_id=$1 AND lot_id='L-SH-1'`,
					[]any{f.tenant, packs}},
				{`INSERT INTO cargo_phy.lot_transfer (tenant_id,lot_id,transfer_no,to_lot_id,to_shipment_id,packs,label_reference,evidence_source,
                  evidence_reference,evidence_occurred_at,transferred_by,transferred_at,entered_at,package_type,receipt_lines,measurement_no,
                  screening_no,operation_id) VALUES ($1,'L-SH-1',2,'L-SH-1C','SH-1C',$2::bigint,'LBL','WMS','RAW',now(),'ops-1',now(),$3::timestamptz,'CT',1,
                  $4,1,'OP-RAW')`, []any{f.tenant, packs, entered, measured}},
				{`INSERT INTO cargo_phy.receipt_line (tenant_id,lot_id,line_no,packs,package_type,condition,evidence_source,evidence_reference,
                  evidence_occurred_at,received_by,received_at,entered_at,transfer_lot_id,transfer_no,transfer_whole)
                  VALUES ($1,'L-SH-1C',1,$2::bigint,'CT','GOOD','WMS','RAW',now(),'ops-1',now(),now(),'L-SH-1',2,
                  cargo_phy.lot_transfer_whole($1,'L-SH-1',2))`, []any{f.tenant, packs}},
				{`INSERT INTO cargo_phy.screening_result (tenant_id,lot_id,result_no,outcome,screener,method,screening_reference,evidence_source,
                  evidence_reference,evidence_occurred_at,recorded_by,recorded_at,entered_at,inherited_from_lot_id,inherited_from_no)
                  VALUES ($1,'L-SH-1C',1,$2,'PVG','XRAY','SC-1','PVG-SECURITY','SC-1',now(),'ops-1',now(),now(),'L-SH-1',1)`, []any{f.tenant, outcome}},
			} {
				if _, err := e.Exec(ctx, s.sql, s.args...); err != nil {
					return err
				}
			}
			if !weighing {
				return nil
			}
			for _, s := range []string{
				`INSERT INTO cargo_phy.measurement_version (tenant_id,lot_id,version_no,gross_weight_unit,gross_weight,method,evidence_source,
                  evidence_reference,evidence_occurred_at,measured_by,measured_at,entered_at) VALUES ($1,'L-SH-1C',1,'KGM',49,'SCALE','WMS','RAW',now(),
                  'ops-1',now(),now())`,
				`INSERT INTO cargo_phy.measurement_version (tenant_id,lot_id,version_no,gross_weight_unit,gross_weight,method,evidence_source,
                  evidence_reference,evidence_occurred_at,measured_by,measured_at,entered_at,transfer_no) VALUES ($1,'L-SH-1',3,'KGM',153,'DERIVED','WMS',
                  'RAW',now(),'ops-1',now(),now(),2)`,
			} {
				if _, err := e.Exec(ctx, s, f.tenant); err != nil {
					return err
				}
			}
			return nil
		})
		if !errors.As(err, &pgErr) || pgErr.Code+" "+pgErr.ConstraintName != constraint {
			t.Fatalf("%s past PHY: %v", name, err)
		}
	}
	now, early := time.Now().UTC().Format(time.RFC3339Nano), "2000-01-01T00:00:00Z"
	raw("5 packs moved, 4 held", 5, true, api.ScreeningPassed, now, 2, "23514 lot_transfer_conservation")
	raw("1 pack moved unweighed", 1, false, api.ScreeningPassed, now, 2, "23514 lot_transfer_weighing")
	raw("a new lot not carrying the screening", 1, true, "FAILED", now, 2, "23514 lot_transfer_screening")
	dgFirst = true
	raw("a new lot not carrying the dangerous goods", 1, true, api.ScreeningPassed, now, 2, "23514 lot_transfer_dangerous_goods")
	dgFirst = false
	// the review of V2.128 (H2): the facts decide, not the dates: a transfer dated long ago, recording the source as never
	// measured, is refused for the state it records; dated so with the true state, it still needs its weighing
	raw("a transfer backdated as of a source never measured", 1, false, api.ScreeningPassed, early, nil, "23514 lot_transfer_source_state")
	raw("a backdated transfer unweighed", 1, false, api.ScreeningPassed, early, 2, "23514 lot_transfer_weighing")
	// the check of the corrections, N4: SH-3's lot, never measured, gives 1 of its 4 cartons to SH-3B, weighed; a measure
	// derived for it written later is refused, as at the transfer
	ok(t, 1)(f.module.AttachHouse(ctx, f.attach("attach-SH-3", "C-1", "SH-3", 0)))
	f.ful.replan("SH-3", 4)
	ok(t, 1)(f.module.ReceiveCargo(ctx, f.receive("rcv-L-SH-3", "L-SH-3", "SH-3", 0, 4, api.ConditionGood, at)))
	f.ful.split("SH-3B", "SH-3", 1)
	f.ful.replan("SH-3", 3)
	// V2.175's recheck, N3: the lot holds dangerous goods, recorded through PHY; its carton keeps them on the new lot
	ok(t, 2)(f.module.RecordDangerousGoods(ctx, api.RecordDangerousGoods{CommandID: "dg-SH-3", TenantID: f.tenant, ActorID: "wh-1", LotID: "L-SH-3",
		ExpectedRevision: 1, Items: []api.DangerousGoodsItem{{UNNumber: "UN3480", Class: "9", PackingGroup: "II", CargoAircraftOnly: true}},
		Evidence: evidence("dgd-SH-3", at), OccurredAt: at}))
	ok(t, 3)(f.transferLot(ctx, api.TransferLotPacks{CommandID: "move-SH-3", TenantID: f.tenant, ActorID: "ops-1", LotID: "L-SH-3",
		ExpectedRevision: 2, ToLotID: "L-SH-3B", ToShipmentID: "SH-3B", Packs: 1, Weighing: weighed, LabelReference: "LBL-SH-3B",
		Evidence: evidence("relabel-SH-3", move), OccurredAt: move}))
	if dst := f.lot(t, "L-SH-3B"); len(dst.DangerousGoods) != 1 || !dst.DangerousGoods[0].CargoAircraftOnly || len(dst.DangerousGoodsRecords) != 1 {
		t.Fatalf("the new lot's dangerous goods: %+v", dst.DangerousGoodsRecords)
	}
	err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
		_, err := e.Exec(ctx, `INSERT INTO cargo_phy.measurement_version (tenant_id,lot_id,version_no,gross_weight_unit,gross_weight,method,evidence_source,
              evidence_reference,evidence_occurred_at,measured_by,measured_at,entered_at,transfer_no) VALUES ($1,'L-SH-3',1,'KGM',5,'DERIVED','WMS','RAW',
              now(),'ops-1',now(),now(),1)`, f.tenant)
		return err
	})
	if !errors.As(err, &pgErr) || pgErr.Code+" "+pgErr.ConstraintName != "23514 lot_transfer_weighing" {
		t.Fatalf("a measure derived later for a source never measured, past PHY: %v", err)
	}
	// the check of N1-N5: a second line, of 5 damaged cartons, written later naming SH-3's transfer, which moved 1 good one
	err = f.within(t, func(ctx context.Context, e bentopg.Executor) error {
		_, err := e.Exec(ctx, `INSERT INTO cargo_phy.receipt_line (tenant_id,lot_id,line_no,packs,package_type,condition,evidence_source,evidence_reference,
              evidence_occurred_at,received_by,received_at,entered_at,transfer_lot_id,transfer_no,transfer_whole) VALUES ($1,'L-SH-3B',2,5,'CT','DAMAGED',
              'WMS','RAW',now(),'ops-1',now(),now(),'L-SH-3',1,cargo_phy.lot_transfer_whole($1,'L-SH-3',1))`, f.tenant)
		return err
	})
	if !errors.As(err, &pgErr) || pgErr.Code+" "+pgErr.ConstraintName != "23514 lot_opened_by_transfer" {
		t.Fatalf("a damaged line written later for the transfer, past PHY: %v", err)
	}
	// M2: a second DERIVED for the first transfer, a CARRIED measure as a later version
	for name, c := range map[string]struct{ sql, constraint string }{
		"a second derived measure": {`INSERT INTO cargo_phy.measurement_version (tenant_id,lot_id,version_no,gross_weight_unit,gross_weight,method,evidence_source,
              evidence_reference,evidence_occurred_at,measured_by,measured_at,entered_at,transfer_no) VALUES ($1,'L-SH-1',3,'KGM',5,'DERIVED','WMS','RAW',now(),
              'ops-1',now(),now(),1)`, "23505 measurement_version_one_derived"},
		"a carried measure as version 2": {`INSERT INTO cargo_phy.measurement_version (tenant_id,lot_id,version_no,gross_weight_unit,gross_weight,method,
              evidence_source,evidence_reference,evidence_occurred_at,measured_by,measured_at,entered_at) VALUES ($1,'L-SH-1B',2,'KGM',1,'CARRIED','WMS',
              'RAW',now(),'ops-1',now(),now())`, "23514 measurement_version_carried_first"},
	} {
		err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
			_, err := e.Exec(ctx, c.sql, f.tenant)
			return err
		})
		if !errors.As(err, &pgErr) || pgErr.Code+" "+pgErr.ConstraintName != c.constraint {
			t.Fatalf("%s past PHY: %v", name, err)
		}
	}
}
