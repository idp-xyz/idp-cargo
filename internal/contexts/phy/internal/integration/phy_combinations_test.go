//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-cargo/internal/contexts/phy/api"
)

// V2.139 (验收标准_阶段5收尾_状况组合.md 三 1, 2; the owner's seventeenth decision C; the V2.138 review's M1) on PostgreSQL:
// SH-1's lot holds 4 good cartons, 1 damaged, 1 wet and 1 damaged and wet; 2 good and the wet one are tendered, each line
// naming its combination; SH-1B takes 4 by a re-plan: the wet one is loaded, so 2 good, the damaged one and the damaged
// and wet one move (two combinations not good, the V2.138 review's M1), the new lot a line per combination. Then the
// database's rules of phy/000023 by raw writes.
func TestTransfersAndLoadsByCombinationOnPostgres(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	at := f.at.Add(time.Hour)
	f.ful.replan("SH-1", 7)
	f.create(t, "C-1")
	ok(t, 1)(f.module.AttachHouse(ctx, f.attach("attach-SH-1", "C-1", "SH-1", 0)))
	ok(t, 1)(f.module.ReceiveCargo(ctx, f.receive("rcv-1", "L-1", "SH-1", 0, 4, api.ConditionGood, at)))
	ok(t, 2)(f.module.ReceiveCargo(ctx, f.receive("rcv-2", "L-1", "SH-1", 1, 1, api.ConditionDamaged, at)))
	ok(t, 3)(f.module.ReceiveCargo(ctx, f.receive("rcv-3", "L-1", "SH-1", 2, 1, "WET", at)))
	ok(t, 4)(f.module.ReceiveCargo(ctx, f.receive("rcv-4", "L-1", "SH-1", 3, 1, "DAMAGED+WET", at)))
	ok(t, 5)(f.module.RecordCargoMeasurement(ctx, api.RecordCargoMeasurement{CommandID: "measure-1", TenantID: f.tenant, ActorID: "ops-1",
		LotID: "L-1", ExpectedRevision: 4, GrossWeight: kgm(350), Method: api.MethodScale, Evidence: evidence("measure-1", at), OccurredAt: at}))
	f.tender(t, "X-1", "C-1", at)
	load := func(id string, expected int64, packs int64, condition string) api.RecordCargoLoaded {
		l := f.load(id, "X-1", expected, "L-1", packs, at)
		l.Condition = condition
		return l
	}
	if _, err := f.module.RecordCargoLoaded(ctx, load("load-none", 2, 2, "")); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("no combination named of three: %v", err)
	}
	if _, err := f.module.RecordCargoLoaded(ctx, load("load-wet-2", 2, 2, "WET")); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("2 wet of 1: %v", err)
	}
	ok(t, 3)(f.module.RecordCargoLoaded(ctx, load("load-good", 2, 2, api.ConditionGood)))
	ok(t, 4)(f.module.RecordCargoLoaded(ctx, load("load-wet", 3, 1, "WET")))
	if x, err := f.module.GetLoadExecution(ctx, api.GetLoadExecution{TenantID: f.tenant, ExecutionID: "X-1"}); err != nil || len(x.Lines) != 2 ||
		x.Lines[0].Condition != api.ConditionGood || x.Lines[1].Condition != "WET" {
		t.Fatalf("the lines: %+v %v", x.Lines, err)
	}

	// past PHY, while SH-1 plans its 7: a line of a combination beyond what the lot holds in it (1 wet, loaded)
	f.refused(t, "a combination loaded beyond what the lot holds in it", "23514", "lot_condition_loads",
		`INSERT INTO cargo_phy.load_line (tenant_id,execution_id,line_no,consolidation_id,shipment_id,lot_id,entry_no,packs,gross_weight_unit,gross_weight,
            basis,evidence_source,evidence_reference,evidence_occurred_at,loaded_by,loaded_at,entered_at,condition) SELECT tenant_id,execution_id,9,
            consolidation_id,shipment_id,lot_id,entry_no,1,gross_weight_unit,1,'MEASURED',evidence_source,'x',evidence_occurred_at,loaded_by,loaded_at,now(),
            'WET' FROM cargo_phy.load_line WHERE tenant_id=$1 AND execution_id='X-1' AND line_no=1`)
	f.ful.split("SH-1B", "SH-1", 4)
	f.ful.replan("SH-1", 3)
	move := at.Add(time.Hour)
	transfer := func(id string, parts ...api.ConditionCount) api.TransferLotPacks {
		var packs int64
		for _, p := range parts {
			packs += p.Packs
		}
		return api.TransferLotPacks{CommandID: id, TenantID: f.tenant, ActorID: "ops-1", LotID: "L-1", ExpectedRevision: 5, ToLotID: "L-1B",
			ToShipmentID: "SH-1B", Packs: packs, Conditions: parts, LabelReference: "LBL-SH-1B", Evidence: evidence("relabel-"+id, move), OccurredAt: move,
			Weighing: &api.Weighing{GrossWeight: kgm(200), Method: api.MethodScale, Evidence: evidence("weigh-"+id, move)}}
	}
	if _, err := f.module.TransferLotPacks(ctx, transfer("move-wet", api.ConditionCount{Condition: api.ConditionGood, Packs: 1},
		api.ConditionCount{Condition: api.ConditionDamaged, Packs: 1}, api.ConditionCount{Condition: "WET", Packs: 1})); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("the loaded wet carton moved: %v", err)
	}
	ok(t, 6)(f.module.TransferLotPacks(ctx, transfer("move", api.ConditionCount{Condition: api.ConditionGood, Packs: 2},
		api.ConditionCount{Condition: api.ConditionDamaged, Packs: 1}, api.ConditionCount{Condition: "DAMAGED+WET", Packs: 1})))
	src, dst := f.lot(t, "L-1"), f.lot(t, "L-1B")
	if got := fmt.Sprint(src.Conditions); got != "[{GOOD 2} {WET 1}]" || len(src.Transfers) != 1 || src.Transfers[0].DamagedCondition != "" ||
		src.Transfers[0].DamagedPacks != 2 || fmt.Sprint(src.Transfers[0].Conditions) != "[{GOOD 2} {DAMAGED 1} {DAMAGED+WET 1}]" {
		t.Fatalf("the source: %s %+v", got, src.Transfers)
	}
	if got := fmt.Sprint(dst.Conditions); got != "[{GOOD 2} {DAMAGED 1} {DAMAGED+WET 1}]" || len(dst.Lines) != 3 || dst.Lines[2].Condition != "DAMAGED+WET" {
		t.Fatalf("the new lot: %s %+v", got, dst.Lines)
	}

	f.countsAgree(t, "L-1") // the domain's count is the database's, of the source and the new lot
	f.countsAgree(t, "L-1B")
	// the database's rules of phy/000023
	f.refused(t, "a load line with no combination", "23514", "load_line_condition_stated",
		`INSERT INTO cargo_phy.load_line (tenant_id,execution_id,line_no,consolidation_id,shipment_id,lot_id,entry_no,packs,gross_weight_unit,gross_weight,
            basis,evidence_source,evidence_reference,evidence_occurred_at,loaded_by,loaded_at,entered_at) SELECT tenant_id,execution_id,9,consolidation_id,
            shipment_id,lot_id,entry_no,1,gross_weight_unit,1,'MEASURED',evidence_source,'x',evidence_occurred_at,loaded_by,loaded_at,now()
            FROM cargo_phy.load_line WHERE tenant_id=$1 AND execution_id='X-1' AND line_no=1`)
	f.refused(t, "a statement of a line that states its combination", "23514", "load_line_condition_unstated",
		`INSERT INTO cargo_phy.load_line_condition (tenant_id,execution_id,line_no,condition,packs,stated_by,stated_at,entered_at)
            VALUES ($1,'X-1',1,'GOOD',2,'x',now(),now())`)
	f.refused(t, "a transfer's combinations not its lines", "23514", "lot_transfer_conservation",
		`INSERT INTO cargo_phy.lot_transfer_condition (tenant_id,lot_id,transfer_no,condition,packs) VALUES ($1,'L-1',1,'WET',1)`)
	f.refused(t, "a transfer's combination rewritten", "42501", "",
		`UPDATE cargo_phy.lot_transfer_condition SET packs=1 WHERE tenant_id=$1`)
}

// V2.139 (三 6; the owner's twentieth decision, 3): a line loaded before V2.139 states no combination (made so here by the
// migrator, as such lines are). While its lot holds one combination the line is that one; once the lot holds two, the
// line is listed to be stated. Loading goes on as usual meanwhile, but the lot's free packs by combination cannot be told:
// a change of condition waits, as a transfer does. Stated, once, within what the lot holds, the lot is whole again.
func TestALineLoadedBeforeV2139IsStatedOnceOnPostgres(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	conn := f.migrator(t)
	if conn == nil {
		t.Skip("set IDP_CARGO_MIGRATOR_DSN: a line loaded before V2.139 is written by the migrator")
	}
	at := f.at.Add(time.Hour)
	f.create(t, "C-1")
	ok(t, 1)(f.module.AttachHouse(ctx, f.attach("attach-SH-1", "C-1", "SH-1", 0)))
	ok(t, 1)(f.module.ReceiveCargo(ctx, f.receive("rcv-1", "L-1", "SH-1", 0, 6, api.ConditionGood, at)))
	ok(t, 2)(f.module.RecordCargoMeasurement(ctx, api.RecordCargoMeasurement{CommandID: "measure-1", TenantID: f.tenant, ActorID: "ops-1",
		LotID: "L-1", ExpectedRevision: 1, GrossWeight: kgm(300), Method: api.MethodScale, Evidence: evidence("measure-1", at), OccurredAt: at}))
	f.tender(t, "X-1", "C-1", at)
	ok(t, 3)(f.module.RecordCargoLoaded(ctx, f.load("load-1", "X-1", 2, "L-1", 3, at)))
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `SET LOCAL session_replication_role = replica`); err == nil {
		_, err = tx.Exec(ctx, `UPDATE cargo_phy.load_line SET condition = NULL WHERE tenant_id = $1 AND execution_id = 'X-1' AND line_no = 1`, f.tenant)
	}
	if err = errors.Join(err, tx.Commit(ctx)); err != nil {
		t.Fatalf("a line loaded before V2.139: %v", err)
	}
	unstated := func() []api.UnstatedLoadLine {
		t.Helper()
		list, err := f.module.ListUnstatedLoadLines(ctx, api.ListUnstatedLoadLines{TenantID: f.tenant, ConsolidationID: "C-1"})
		if err != nil {
			t.Fatal(err)
		}
		return list
	}
	if l := unstated(); len(l) != 0 {
		t.Fatalf("listed while the lot holds one combination: %+v", l)
	}
	change := func(id string, revision, packs int64, from, to string) api.RecordConditionChange {
		return api.RecordConditionChange{CommandID: id, TenantID: f.tenant, ActorID: "wh-1", LotID: "L-1", ExpectedRevision: revision, Packs: packs,
			From: from, To: to, FoundAt: "WH-1", Evidence: evidence(id, at), OccurredAt: at}
	}
	// a carton not loaded found wet: the lot holds two combinations, and the old line states none
	ok(t, 3)(f.module.RecordConditionChange(ctx, change("wet", 2, 1, api.ConditionGood, "WET")))
	if l := unstated(); len(l) != 1 || l[0].ExecutionID != "X-1" || l[0].LineNo != 1 || l[0].ConsolidationID != "C-1" || l[0].LivePacks != 3 || fmt.Sprint(l[0].Conditions) != "[GOOD WET]" {
		t.Fatalf("the line to state: %+v", l)
	}
	wet := f.load("load-wet", "X-1", 3, "L-1", 1, at)
	wet.Condition = "WET"
	ok(t, 4)(f.module.RecordCargoLoaded(ctx, wet)) // loading goes on as usual
	// a change of condition is not held back, taking packs certainly not loaded (the twenty-first decision, 3): of 5 good,
	// 3 loaded stating none, 2; a transfer waits for the statement (the twentieth decision, 3)
	if _, err = f.module.RecordConditionChange(ctx, change("damaged-3", 3, 3, api.ConditionGood, api.ConditionDamaged)); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("3 good changed, 2 certainly not loaded: %v", err)
	}
	ok(t, 4)(f.module.RecordConditionChange(ctx, change("damaged-early", 3, 1, api.ConditionGood, api.ConditionDamaged)))
	if err = f.module.CheckLotTransfer(ctx, api.CheckLotTransfer{TenantID: f.tenant, ActorID: "ops-1", LotID: "L-1", ToLotID: "L-1B", ToShipmentID: "SH-1B",
		ToPlanPacks: 1, SourcePlanPacks: 5, ObligationID: "OB-SH-1", Packs: 1, Conditions: []api.ConditionCount{{Condition: api.ConditionDamaged, Packs: 1}},
		PackageType: "CT", Weighing: &api.Weighing{GrossWeight: kgm(49), Method: api.MethodScale, Evidence: evidence("weigh-1B", at)}, LabelReference: "LBL-1B",
		Evidence: evidence("relabel-1B", at), OccurredAt: at}); !errors.Is(err, api.ErrRejected) || !strings.Contains(err.Error(), "state no combination") {
		t.Fatalf("a transfer while loaded packs state no combination: %v", err)
	}
	state := func(id string, expected int64, condition string) api.StateLoadLineCondition {
		return api.StateLoadLineCondition{CommandID: id, TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-1", ExpectedRevision: expected, LineNo: 1,
			Condition: condition, OccurredAt: at}
	}
	if _, err = f.module.StateLoadLineCondition(ctx, state("state-wet", 4, "WET")); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("3 live packs stated wet, the lot holding 1 so: %v", err)
	}
	ok(t, 5)(f.module.StateLoadLineCondition(ctx, state("state-good", 4, api.ConditionGood)))
	if _, err = f.module.StateLoadLineCondition(ctx, state("state-again", 5, api.ConditionGood)); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("stated twice: %v", err)
	}
	if l := unstated(); len(l) != 0 {
		t.Fatalf("listed once stated: %+v", l)
	}
	if x, err := f.module.GetLoadExecution(ctx, api.GetLoadExecution{TenantID: f.tenant, ExecutionID: "X-1"}); err != nil || x.Lines[0].Condition != api.ConditionGood ||
		x.Lines[1].Condition != "WET" {
		t.Fatalf("the line read back: %+v %v", x.Lines, err)
	}
	ok(t, 5)(f.module.RecordConditionChange(ctx, change("damaged", 4, 1, api.ConditionGood, api.ConditionDamaged)))
	f.countsAgree(t, "L-1")
	if x, err := f.module.GetLoadExecution(ctx, api.GetLoadExecution{TenantID: f.tenant, ExecutionID: "X-1"}); err != nil || x.Lines[0].ConditionStatedBy != "ops-1" ||
		x.Lines[0].ConditionStatedAt == nil || x.Lines[1].ConditionStatedBy != "" {
		t.Fatalf("who stated the line and when: %+v %v", x.Lines, err)
	}
	// past PHY: a second statement of the line; a statement beyond what the lot holds in its combination, not of all the
	// line's packs, dated before its line (the wet line made old too: 3 good held, 3 loaded so); a change confirmed that
	// takes packs maybe loaded
	tx, err = conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `SET LOCAL session_replication_role = replica`); err == nil {
		_, err = tx.Exec(ctx, `UPDATE cargo_phy.load_line SET condition = NULL WHERE tenant_id = $1 AND execution_id = 'X-1' AND line_no = 2`, f.tenant)
	}
	if err = errors.Join(err, tx.Commit(ctx)); err != nil {
		t.Fatalf("the wet line made old: %v", err)
	}
	statement := func(line, packs int, condition, at string) string {
		return fmt.Sprintf(`INSERT INTO cargo_phy.load_line_condition (tenant_id,execution_id,line_no,condition,packs,stated_by,stated_at,entered_at)
            VALUES ($1,'X-1',%d,'%s',%d,'x',%s,now())`, line, condition, packs, at)
	}
	f.refused(t, "a statement beyond what the lot holds in it", "23514", "lot_condition_loads", statement(2, 1, "GOOD", "now()"))
	f.refused(t, "a line stated again", "23514", "load_line_condition_unstated", statement(1, 3, "WET", "now()"))
	f.refused(t, "a statement of part of the line", "23514", "load_line_statement_whole", statement(2, 2, "WET", "now()"))
	f.refused(t, "a statement dated before its line", "23514", "load_line_statement_whole", statement(2, 1, "WET", "'2000-01-01T00:00:00Z'"))
	f.refused(t, "a change confirmed taking packs maybe loaded", "23514", "lot_condition_unstated_loads",
		`INSERT INTO cargo_phy.lot_condition_change (tenant_id,lot_id,change_no,packs,from_condition,to_condition,found_at,evidence_source,evidence_reference,
            evidence_occurred_at,recorded_by,recorded_at,entered_at) VALUES ($1,'L-1',4,2,'DAMAGED','GOOD','WH-1','WMS','RAW',now(),'wh-1',now(),now())`,
		`UPDATE cargo_phy.lot_condition_change SET reviewed_by='y',reviewed_at=now(),review_entered_at=now(),rejected=false WHERE tenant_id=$1 AND change_no=4`)
	f.refused(t, "a statement removed", "42501", "", `DELETE FROM cargo_phy.load_line_condition WHERE tenant_id=$1`)
	// the wet line, now stating none, is listed while its lot is open, and not once it is closed: a closed lot takes no
	// transfer (written so by the migrator; the upgrade's data held 56 such closed lots)
	if l := unstated(); len(l) != 1 || l[0].LineNo != 2 {
		t.Fatalf("the wet line to state: %+v", l)
	}
	if tx, err = conn.Begin(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `SET LOCAL session_replication_role = replica`); err == nil {
		_, err = tx.Exec(ctx, `UPDATE cargo_phy.cargo_lot SET state = 'CLOSED', closed_by = 'ops-1', closed_at = now(), closed_entered_at = now()
            WHERE tenant_id = $1 AND lot_id = 'L-1'`, f.tenant)
	}
	if err = errors.Join(err, tx.Commit(ctx)); err != nil {
		t.Fatalf("the lot closed: %v", err)
	}
	if l := unstated(); len(l) != 0 {
		t.Fatalf("a closed lot's line listed: %+v", l)
	}
}
