//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/phy/api"
)

// V2.140 (验收标准_阶段5收尾_状况组合.md 八; the owner's twentieth decision 4, twenty-first decision 2, twenty-second
// decision 1) on PostgreSQL: SH-1's lot of 6 good and 2 wet cartons is tendered on two lines (4 good, 1 wet). A good
// carton on line 1 is found wet (a change on board, in effect at once); the wet one on line 2 is found dry (reviewed by
// another person with its line); 2 of line 1's cartons come off, named 1 good and 1 wet; a correction of line 1 waits
// for another person. The lot's counts, the lines' and the database's agree throughout. After the tender's receipt a
// change on board says it was found after the hand-over. Then the database's rules of phy/000024 by raw writes.
func TestConditionsOnBoardOnPostgres(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	at := f.at.Add(time.Hour)
	f.ful.replan("SH-1", 8)
	f.create(t, "C-1")
	ok(t, 1)(f.module.AttachHouse(ctx, f.attach("attach-SH-1", "C-1", "SH-1", 0)))
	ok(t, 1)(f.module.ReceiveCargo(ctx, f.receive("rcv-1", "L-1", "SH-1", 0, 6, api.ConditionGood, at)))
	ok(t, 2)(f.module.ReceiveCargo(ctx, f.receive("rcv-2", "L-1", "SH-1", 1, 2, "WET", at)))
	ok(t, 3)(f.module.RecordCargoMeasurement(ctx, api.RecordCargoMeasurement{CommandID: "measure-1", TenantID: f.tenant, ActorID: "ops-1",
		LotID: "L-1", ExpectedRevision: 2, GrossWeight: kgm(400), Method: api.MethodScale, Evidence: evidence("measure-1", at), OccurredAt: at}))
	f.tender(t, "X-1", "C-1", at)
	load := func(id string, expected, packs int64, condition string) api.RecordCargoLoaded {
		l := f.load(id, "X-1", expected, "L-1", packs, at)
		l.Condition = condition
		return l
	}
	ok(t, 3)(f.module.RecordCargoLoaded(ctx, load("load-good", 2, 4, api.ConditionGood)))
	ok(t, 4)(f.module.RecordCargoLoaded(ctx, load("load-wet", 3, 1, "WET")))
	lines := func() string {
		t.Helper()
		x, err := f.module.GetLoadExecution(ctx, api.GetLoadExecution{TenantID: f.tenant, ExecutionID: "X-1"})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, l := range x.Lines {
			out = append(out, fmt.Sprint(l.Conditions))
		}
		return fmt.Sprint(out)
	}
	whole := func(lot, board string) {
		t.Helper()
		if got := fmt.Sprint(f.lot(t, "L-1").Conditions); got != lot || lines() != board {
			t.Fatalf("the lot %s, want %s; the lines %s, want %s", got, lot, lines(), board)
		}
		f.countsAgree(t, "L-1")
	}
	whole("[{GOOD 6} {WET 2}]", "[[{GOOD 4}] [{WET 1}]]")
	// the review's L4: two reversals of line 1 written in one statement, 1 pack and then the 3 left: the database takes each
	// off the line's combination by the reversals before it (rolled back)
	errRollback := errors.New("rolled back")
	var two error
	if err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
		for _, s := range []string{`UPDATE cargo_phy.load_execution SET revision = revision + 1 WHERE tenant_id = $1 AND execution_id = 'X-1'`,
			`INSERT INTO cargo_phy.reversal_line (tenant_id,execution_id,reversal_no,line_no,packs,gross_weight,reason,evidence_source,evidence_reference,
                evidence_occurred_at,reversed_by,reversed_at,entered_at) VALUES ($1,'X-1',1,1,1,50,'MISLOADED','x','x',now(),'x',now(),now()),
                ($1,'X-1',2,1,3,150,'MISLOADED','x','x',now(),'x',now(),now())`} {
			if _, two = e.Exec(ctx, s, f.tenant); two != nil {
				return errRollback
			}
		}
		if _, two = e.Exec(ctx, `SET CONSTRAINTS ALL IMMEDIATE`); two == nil {
			var parts string
			two = e.QueryRow(ctx, `SELECT string_agg(reversal_no || ' ' || condition || ' ' || packs, ', ' ORDER BY reversal_no)
                FROM cargo_phy.reversal_line_condition WHERE tenant_id = $1 AND execution_id = 'X-1'`, f.tenant).Scan(&parts)
			if two == nil && parts != "1 GOOD 1, 2 GOOD 3" {
				two = fmt.Errorf("the packs taken off: %s", parts)
			}
		}
		return errRollback
	}); !errors.Is(err, errRollback) || two != nil {
		t.Fatalf("two reversals of one line in one statement: %v %v", err, two)
	}
	change := func(id string, revision, packs int64, from, to string, line int) api.RecordConditionChange {
		c := api.RecordConditionChange{CommandID: id, TenantID: f.tenant, ActorID: "wh-1", LotID: "L-1", ExpectedRevision: revision, Packs: packs, From: from,
			To: to, FoundAt: "PVG terminal, on the pallet", Evidence: evidence(id, at), OccurredAt: at}
		if line > 0 {
			c.ExecutionID, c.LineNo = "X-1", line
		}
		return c
	}
	// a change on board: of what its line holds
	if _, err := f.module.RecordConditionChange(ctx, change("wet-5", 3, 5, api.ConditionGood, "WET", 1)); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("5 good of line 1's 4: %v", err)
	}
	if _, err := f.module.RecordConditionChange(ctx, change("wet-line-2", 3, 1, api.ConditionGood, "WET", 2)); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("a good carton of line 2, which holds none: %v", err)
	}
	missing := change("wet-nowhere", 3, 1, api.ConditionGood, "WET", 1)
	missing.ExecutionID = "X-none"
	if _, err := f.module.RecordConditionChange(ctx, missing); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("a change on a line of an execution that does not exist (the review's L3): %v", err)
	}
	// all the lot's free cartons: 2 good and 1 wet; with no line named a change takes only those
	if _, err := f.module.RecordConditionChange(ctx, change("wet-free-3", 3, 3, api.ConditionGood, "WET", 0)); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("3 good changed with no line named, 2 not loaded: %v", err)
	}
	ok(t, 4)(f.module.RecordConditionChange(ctx, change("wet-on-board", 3, 1, api.ConditionGood, "WET", 1)))
	whole("[{GOOD 5} {WET 3}]", "[[{GOOD 3} {WET 1}] [{WET 1}]]")
	if c := f.lot(t, "L-1").ConditionChanges[0]; c.ExecutionID != "X-1" || c.LineNo != 1 || c.FoundAfterHandOver == nil || *c.FoundAfterHandOver ||
		c.State != api.ConditionChangeInEffect || !c.AwaitingClaim {
		t.Fatalf("the change on board: %+v", c)
	}
	// dried on board: another person confirms it with the line
	ok(t, 5)(f.module.RecordConditionChange(ctx, change("dry-on-board", 4, 1, "WET", api.ConditionGood, 2)))
	whole("[{GOOD 5} {WET 3}]", "[[{GOOD 3} {WET 1}] [{WET 1}]]")
	review := api.ReviewConditionChange{CommandID: "dry-review", TenantID: f.tenant, ActorID: "wh-1", LotID: "L-1", ExpectedRevision: 5, ChangeNo: 2,
		Confirm: true, OccurredAt: at}
	if _, err := f.module.ReviewConditionChange(ctx, review); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("reviewed by its recorder: %v", err)
	}
	review.CommandID, review.ActorID = "dry-review-2", "ops-2"
	ok(t, 6)(f.module.ReviewConditionChange(ctx, review))
	whole("[{GOOD 6} {WET 2}]", "[[{GOOD 3} {WET 1}] [{GOOD 1}]]")
	// packs come off line 1 by combination
	unload := func(id string, expected, packs int64, parts ...api.ConditionCount) api.RecordCargoUnloaded {
		return api.RecordCargoUnloaded{CommandID: id, TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-1", ExpectedRevision: expected, LineNo: 1,
			Packs: packs, Reason: api.ReversalMisloaded, Evidence: evidence(id, at), Conditions: parts, OccurredAt: at}
	}
	if _, err := f.module.RecordCargoUnloaded(ctx, unload("off-unnamed", 4, 2)); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("a part of a line of two combinations, none named: %v", err)
	}
	if _, err := f.module.RecordCargoUnloaded(ctx, unload("off-2-wet", 4, 2, api.ConditionCount{Condition: "WET", Packs: 2})); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("2 wet of line 1's 1: %v", err)
	}
	ok(t, 5)(f.module.RecordCargoUnloaded(ctx, unload("off", 4, 2, api.ConditionCount{Condition: api.ConditionGood, Packs: 1},
		api.ConditionCount{Condition: "WET", Packs: 1})))
	whole("[{GOOD 6} {WET 2}]", "[[{GOOD 2}] [{GOOD 1}]]")
	x, err := f.module.GetLoadExecution(ctx, api.GetLoadExecution{TenantID: f.tenant, ExecutionID: "X-1"})
	if err != nil || fmt.Sprint(x.Reversals[0].Conditions) != "[{GOOD 1} {WET 1}]" || x.Lines[0].Condition != api.ConditionGood {
		t.Fatalf("the reversal's combinations: %+v %v", x.Reversals, err)
	}
	// a correction of line 1 waits for another person; the lot's counts do not move
	correct := api.CorrectLoadLineCondition{CommandID: "correct", TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-1", ExpectedRevision: 5, LineNo: 1,
		Packs: 1, From: api.ConditionGood, To: "WET", Reason: "counted again on the pallet", OccurredAt: at}
	if r := ok(t, 6)(f.module.CorrectLoadLineCondition(ctx, correct)); r.ItemNo != 1 {
		t.Fatalf("the correction's number: %+v", r)
	}
	whole("[{GOOD 6} {WET 2}]", "[[{GOOD 2}] [{GOOD 1}]]")
	waiting, err := f.module.ListLineCorrectionsToReview(ctx, api.ListLineCorrectionsToReview{TenantID: f.tenant, ShipmentID: "SH-1"})
	if err != nil || len(waiting) != 1 || waiting[0].ExecutionID != "X-1" || waiting[0].CorrectionNo != 1 || waiting[0].ConsolidationID != "C-1" ||
		waiting[0].LotID != "L-1" || waiting[0].From != api.ConditionGood || waiting[0].To != "WET" || waiting[0].RecordedBy != "ops-1" {
		t.Fatalf("the correction to review: %+v %v", waiting, err)
	}
	confirm := api.ReviewLoadLineCorrection{CommandID: "confirm", TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-1", ExpectedRevision: 6,
		CorrectionNo: 1, Confirm: true, OccurredAt: at}
	if _, err = f.module.ReviewLoadLineCorrection(ctx, confirm); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("confirmed by its recorder: %v", err)
	}
	confirm.CommandID, confirm.ActorID = "confirm-2", "ops-2"
	ok(t, 7)(f.module.ReviewLoadLineCorrection(ctx, confirm))
	whole("[{GOOD 6} {WET 2}]", "[[{GOOD 1} {WET 1}] [{GOOD 1}]]")
	if waiting, err = f.module.ListLineCorrectionsToReview(ctx, api.ListLineCorrectionsToReview{TenantID: f.tenant}); err != nil || len(waiting) != 0 {
		t.Fatalf("listed once reviewed: %+v %v", waiting, err)
	}
	if x, err = f.module.GetLoadExecution(ctx, api.GetLoadExecution{TenantID: f.tenant, ExecutionID: "X-1"}); err != nil || len(x.Corrections) != 1 ||
		x.Corrections[0].State != api.ConditionChangeInEffect || x.Corrections[0].ReviewedBy != "ops-2" {
		t.Fatalf("the correction read back: %+v %v", x.Corrections, err)
	}

	// the database's rules of phy/000024 (line 1 holds 1 good and 1 wet; line 2 one good; the lot 6 good and 2 wet)
	reversal := func(no, line int, packs int64) string {
		return fmt.Sprintf(`INSERT INTO cargo_phy.reversal_line (tenant_id,execution_id,reversal_no,line_no,packs,gross_weight,reason,evidence_source,
            evidence_reference,evidence_occurred_at,reversed_by,reversed_at,entered_at) VALUES ($1,'X-1',%d,%d,%d,50,'MISLOADED','x','x',now(),'x',now(),now())`,
			no, line, packs)
	}
	part := func(no int, condition string, packs int64) string {
		return fmt.Sprintf(`INSERT INTO cargo_phy.reversal_line_condition (tenant_id,execution_id,reversal_no,condition,packs) VALUES ($1,'X-1',%d,'%s',%d)`,
			no, condition, packs)
	}
	bump := `UPDATE cargo_phy.load_execution SET revision = revision + 1 WHERE tenant_id = $1 AND execution_id = 'X-1'`
	f.refused(t, "a part of a line of two combinations unloaded naming none", "23514", "load_line_conditions_whole", bump, reversal(2, 1, 1))
	f.refused(t, "a pack unloaded in a combination the line does not hold", "23514", "load_line_conditions_whole", bump, reversal(2, 1, 1),
		part(2, "DAMAGED", 1))
	f.refused(t, "more packs named than the reversal takes", "23514", "reversal_line_condition_stated", bump, reversal(2, 1, 1), part(2, "WET", 2))
	f.refused(t, "a reversal's combination rewritten", "42501", "", `UPDATE cargo_phy.reversal_line_condition SET packs = 2 WHERE tenant_id = $1`)
	if err = f.rawTx(t, bump, reversal(2, 1, 1), part(2, "WET", 1)); err != nil {
		t.Fatalf("a part unloaded naming its combination, as PHY writes it: %v", err)
	}
	// line 1 holds 1 good now; the database took the whole of line 2 off its combination itself
	if err = f.rawTx(t, bump, reversal(3, 2, 1)); err != nil {
		t.Fatalf("the whole of a line unloaded: %v", err)
	}
	whole("[{GOOD 6} {WET 2}]", "[[{GOOD 1}] []]")
	correction := func(no int, packs int64, from, to, extra, values string) string {
		return fmt.Sprintf(`INSERT INTO cargo_phy.load_line_correction (tenant_id,execution_id,correction_no,line_no,packs,from_condition,to_condition,reason,
            recorded_by,recorded_at,entered_at%s) VALUES ($1,'X-1',%d,1,%d,'%s','%s','x','x',now(),now()%s)`, extra, no, packs, from, to, values)
	}
	reviewed := func(no int, by string) string {
		return fmt.Sprintf(`UPDATE cargo_phy.load_line_correction SET reviewed_by='%s',reviewed_at=now(),review_entered_at=now(),rejected=false
            WHERE tenant_id=$1 AND execution_id='X-1' AND correction_no=%d`, by, no)
	}
	f.refused(t, "a correction out of turn", "23514", "load_line_correction_order", correction(9, 1, "GOOD", "WET", "", ""))
	f.refused(t, "a correction written reviewed", "23514", "load_line_correction_order", correction(2, 1, "GOOD", "WET",
		",reviewed_by,reviewed_at,review_entered_at,rejected", ",'y',now(),now(),false"))
	f.refused(t, "a correction to the same combination", "23514", "load_line_correction_conditions", correction(2, 1, "GOOD", "GOOD", "", ""))
	f.refused(t, "a correction confirmed by its recorder, spaced", "23514", "load_line_correction_reviewer", correction(2, 1, "GOOD", "WET", "", ""),
		reviewed(2, "x "))
	f.refused(t, "a correction confirmed of packs the line does not hold", "23514", "load_line_conditions_whole", correction(2, 2, "GOOD", "WET", "", ""),
		reviewed(2, "y"))
	f.refused(t, "a correction reviewed twice", "23001", "load_line_correction_reviewed_once", reviewed(1, "z"))
	f.refused(t, "a correction removed", "42501", "", `DELETE FROM cargo_phy.load_line_correction WHERE tenant_id = $1`)
	onBoard := func(no int, packs int64, from, to, execution string, line int) string {
		return fmt.Sprintf(`INSERT INTO cargo_phy.lot_condition_change (tenant_id,lot_id,change_no,packs,from_condition,to_condition,found_at,
            evidence_source,evidence_reference,evidence_occurred_at,recorded_by,recorded_at,entered_at,execution_id,line_no,found_after_handover)
            VALUES ($1,'L-1',%d,%d,'%s','%s','x','WMS','R-1',now(),'x',now(),now(),'%s',%d,false)`, no, packs, from, to, execution, line)
	}
	f.refused(t, "a change on board of more than its line holds", "23514", "load_line_conditions_whole", onBoard(3, 2, "GOOD", "WET", "X-1", 1))
	f.refused(t, "a change on board waiting for its review, of more than its line holds", "23514", "lot_condition_change_line",
		onBoard(3, 1, "WET", "GOOD", "X-1", 1))
	f.refused(t, "a change on board naming no line of the lot", "23514", "lot_condition_change_line", onBoard(3, 1, "GOOD", "WET", "X-9", 1))
	f.refused(t, "a change naming an execution and no line", "23514", "lot_condition_change_line",
		`INSERT INTO cargo_phy.lot_condition_change (tenant_id,lot_id,change_no,packs,from_condition,to_condition,found_at,evidence_source,evidence_reference,
            evidence_occurred_at,recorded_by,recorded_at,entered_at,execution_id) VALUES ($1,'L-1',3,1,'GOOD','WET','x','WMS','R-1',now(),'x',now(),now(),'X-1')`)
	f.refused(t, "a change of packs not on board said to be found after a hand-over", "23514", "lot_condition_change_on_board",
		`INSERT INTO cargo_phy.lot_condition_change (tenant_id,lot_id,change_no,packs,from_condition,to_condition,found_at,evidence_source,evidence_reference,
            evidence_occurred_at,recorded_by,recorded_at,entered_at,found_after_handover) VALUES ($1,'L-1',3,1,'GOOD','WET','x','WMS','R-1',now(),'x',now(),
            now(),true)`)
	if err = f.rawTx(t, onBoard(3, 1, "GOOD", "WET", "X-1", 1)); err != nil {
		t.Fatalf("a change on board as PHY writes it: %v", err)
	}
	whole("[{GOOD 5} {WET 3}]", "[[{WET 1}] []]")

	// after the tender's receipt, a change on board says it was found after the hand-over
	closed := time.Now().UTC() // the raw writes above are dated now
	x, err = f.module.GetLoadExecution(ctx, api.GetLoadExecution{TenantID: f.tenant, ExecutionID: "X-1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.module.CloseLoadExecution(ctx, api.CloseLoadExecution{CommandID: "receipt", TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-1",
		ExpectedRevision: x.Revision, Evidence: api.Evidence{Source: "PVG-TERMINAL", Reference: "RCV-1", OccurredAt: closed}, OccurredAt: closed}); err != nil {
		t.Fatal(err)
	}
	later := change("damaged-after", f.lot(t, "L-1").Revision, 1, "WET", "DAMAGED+WET", 1)
	found := time.Now().UTC()
	later.FoundAt, later.Evidence, later.OccurredAt = "JFK, on arrival", evidence("damaged-after", found), found
	if _, err = f.module.RecordConditionChange(ctx, later); err != nil {
		t.Fatal(err)
	}
	changes := f.lot(t, "L-1").ConditionChanges
	if c := changes[len(changes)-1]; c.FoundAfterHandOver == nil || !*c.FoundAfterHandOver || c.ExecutionID != "X-1" || !c.AwaitingClaim {
		t.Fatalf("found after the hand-over: %+v", c)
	}
	whole("[{GOOD 5} {WET 2} {DAMAGED+WET 1}]", "[[{DAMAGED+WET 1}] []]")
}

// V2.140 (八 2; the owner's twenty-first decision, 1; the V2.139 review's M1) on PostgreSQL: a line loaded before V2.139
// (written so by the migrator) holds 5 cartons of a lot of 6 good and 2 damaged, 4 good and 1 damaged in truth. It could
// not be stated in one combination; it is stated by combination, once, and the lot takes a transfer again.
func TestAnOldLineIsStatedByCombinationOnPostgres(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	conn := f.migrator(t)
	if conn == nil {
		t.Skip("set IDP_CARGO_MIGRATOR_DSN: a line loaded before V2.139 is written by the migrator")
	}
	at := f.at.Add(time.Hour)
	f.ful.replan("SH-1", 8)
	f.create(t, "C-1")
	ok(t, 1)(f.module.AttachHouse(ctx, f.attach("attach-SH-1", "C-1", "SH-1", 0)))
	ok(t, 1)(f.module.ReceiveCargo(ctx, f.receive("rcv-1", "L-1", "SH-1", 0, 6, api.ConditionGood, at)))
	ok(t, 2)(f.module.ReceiveCargo(ctx, f.receive("rcv-2", "L-1", "SH-1", 1, 2, api.ConditionDamaged, at)))
	ok(t, 3)(f.module.RecordCargoMeasurement(ctx, api.RecordCargoMeasurement{CommandID: "measure-1", TenantID: f.tenant, ActorID: "ops-1",
		LotID: "L-1", ExpectedRevision: 2, GrossWeight: kgm(400), Method: api.MethodScale, Evidence: evidence("measure-1", at), OccurredAt: at}))
	f.tender(t, "X-1", "C-1", at)
	first := f.load("load-1", "X-1", 2, "L-1", 5, at)
	first.Condition = api.ConditionGood
	ok(t, 3)(f.module.RecordCargoLoaded(ctx, first))
	second := f.load("load-2", "X-1", 3, "L-1", 1, at)
	second.Condition = api.ConditionDamaged
	ok(t, 4)(f.module.RecordCargoLoaded(ctx, second))
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `SET LOCAL session_replication_role = replica`); err == nil {
		_, err = tx.Exec(ctx, `UPDATE cargo_phy.load_line SET condition = NULL WHERE tenant_id = $1 AND execution_id = 'X-1'`, f.tenant)
	}
	if err = errors.Join(err, tx.Commit(ctx)); err != nil {
		t.Fatalf("lines loaded before V2.139: %v", err)
	}
	unstated := func() int {
		t.Helper()
		l, err := f.module.ListUnstatedLoadLines(ctx, api.ListUnstatedLoadLines{TenantID: f.tenant, ConsolidationID: "C-1"})
		if err != nil {
			t.Fatal(err)
		}
		return len(l)
	}
	if unstated() != 2 {
		t.Fatalf("the lines to state: %d", unstated())
	}
	state := func(id string, expected int64, line int, one string, parts ...api.ConditionCount) api.StateLoadLineCondition {
		return api.StateLoadLineCondition{CommandID: id, TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-1", ExpectedRevision: expected, LineNo: line,
			Condition: one, Conditions: parts, OccurredAt: at}
	}
	c := func(condition string, packs int64) api.ConditionCount {
		return api.ConditionCount{Condition: condition, Packs: packs}
	}
	for name, cmd := range map[string]api.StateLoadLineCondition{
		"in one combination and by combination": state("s-both", 4, 1, api.ConditionGood, c("GOOD", 4), c("DAMAGED", 1)),
		"not adding up":                         state("s-short", 4, 1, "", c("GOOD", 3), c("DAMAGED", 1)),
		"3 damaged, the lot holding 2":          state("s-over", 4, 1, "", c("GOOD", 2), c("DAMAGED", 3)),
		"a combination twice":                   state("s-twice", 4, 1, "", c("GOOD", 4), c("GOOD", 1)),
	} {
		if _, err := f.module.StateLoadLineCondition(ctx, cmd); !errors.Is(err, api.ErrRejected) {
			t.Errorf("%s: %v", name, err)
		}
	}
	transfer := api.CheckLotTransfer{TenantID: f.tenant, ActorID: "ops-1", LotID: "L-1", ToLotID: "L-1B", ToShipmentID: "SH-1B", ToPlanPacks: 1,
		SourcePlanPacks: 7, ObligationID: "OB-SH-1", Packs: 1, Conditions: []api.ConditionCount{c("GOOD", 1)}, PackageType: "CT",
		Weighing: &api.Weighing{GrossWeight: kgm(49), Method: api.MethodScale, Evidence: evidence("weigh-1B", at)}, LabelReference: "LBL-1B",
		Evidence: evidence("relabel-1B", at), OccurredAt: at}
	if err = f.module.CheckLotTransfer(ctx, transfer); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("a transfer while the lines state none: %v", err)
	}
	ok(t, 5)(f.module.StateLoadLineCondition(ctx, state("s-1", 4, 1, "", c("DAMAGED", 1), c("GOOD", 4))))
	ok(t, 6)(f.module.StateLoadLineCondition(ctx, state("s-2", 5, 2, api.ConditionDamaged)))
	x, err := f.module.GetLoadExecution(ctx, api.GetLoadExecution{TenantID: f.tenant, ExecutionID: "X-1"})
	if err != nil || fmt.Sprint(x.Lines[0].Conditions) != "[{GOOD 4} {DAMAGED 1}]" || x.Lines[0].Condition != "" || x.Lines[0].ConditionStatedBy != "ops-1" ||
		fmt.Sprint(x.Lines[1].Conditions) != "[{DAMAGED 1}]" || x.Lines[1].Condition != api.ConditionDamaged {
		t.Fatalf("the lines stated: %+v %v", x.Lines, err)
	}
	if unstated() != 0 {
		t.Fatalf("listed once stated: %d", unstated())
	}
	f.countsAgree(t, "L-1")
	if err = f.module.CheckLotTransfer(ctx, transfer); err != nil {
		t.Fatalf("a transfer of a good carton not loaded, the lines stated: %v", err)
	}
	if _, err = f.module.StateLoadLineCondition(ctx, state("s-again", 6, 1, "", c("GOOD", 5))); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("stated twice: %v", err)
	}

	// past PHY: the lines made old again, their statements stay; another line's rows written raw
	row := func(line int, condition string, packs int64) string {
		return fmt.Sprintf(`INSERT INTO cargo_phy.load_line_condition (tenant_id,execution_id,line_no,condition,packs,stated_by,stated_at,entered_at)
            VALUES ($1,'X-1',%d,'%s',%d,'x',now(),now())`, line, condition, packs)
	}
	f.refused(t, "a row added to a line stated before", "23514", "load_line_condition_unstated", row(1, "WET", 1))
	third := f.load("load-3", "X-1", 6, "L-1", 2, at)
	third.Condition = api.ConditionGood
	ok(t, 7)(f.module.RecordCargoLoaded(ctx, third))
	if tx, err = conn.Begin(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `SET LOCAL session_replication_role = replica`); err == nil {
		_, err = tx.Exec(ctx, `UPDATE cargo_phy.load_line SET condition = NULL WHERE tenant_id = $1 AND execution_id = 'X-1' AND line_no = 3`, f.tenant)
	}
	if err = errors.Join(err, tx.Commit(ctx)); err != nil {
		t.Fatalf("line 3 loaded before V2.139: %v", err)
	}
	f.refused(t, "a statement of part of the line's packs", "23514", "load_line_conditions_whole", row(3, "GOOD", 1))
	f.refused(t, "a row added to line 1's statement, copying its author and times (the review's H1)", "23514", "load_line_condition_unstated",
		`INSERT INTO cargo_phy.load_line_condition (tenant_id,execution_id,line_no,condition,packs,stated_by,stated_at,entered_at)
            SELECT tenant_id,execution_id,line_no,'WET',1,stated_by,stated_at,entered_at FROM cargo_phy.load_line_condition
            WHERE tenant_id=$1 AND execution_id='X-1' AND line_no=1 LIMIT 1`)
	f.refused(t, "a statement of more than the line's packs in all", "23514", "load_line_conditions_whole", row(3, "GOOD", 2), row(3, "DAMAGED", 1))
	f.refused(t, "a row of more packs than the line holds", "23514", "load_line_statement_whole", row(3, "GOOD", 3))
	f.refused(t, "a row of no packs", "23514", "load_line_condition_packs_check", row(3, "GOOD", 0))
	f.refused(t, "a combination stated beyond what the lot holds in it", "23514", "lot_condition_loads", row(3, "GOOD", 1), row(3, "DAMAGED", 1))
	f.refused(t, "packs named off a line that states none", "23514", "reversal_line_condition_stated",
		`UPDATE cargo_phy.load_execution SET revision = revision + 1 WHERE tenant_id = $1 AND execution_id = 'X-1'`,
		`INSERT INTO cargo_phy.reversal_line (tenant_id,execution_id,reversal_no,line_no,packs,gross_weight,reason,evidence_source,evidence_reference,
            evidence_occurred_at,reversed_by,reversed_at,entered_at) VALUES ($1,'X-1',1,3,1,50,'MISLOADED','x','x',now(),'x',now(),now())`,
		`INSERT INTO cargo_phy.reversal_line_condition (tenant_id,execution_id,reversal_no,condition,packs) VALUES ($1,'X-1',1,'GOOD',1)`)
	// the re-check's N1: line 3 (2 packs) stated of 1 good pack in the transaction of a reversal of both: the line's
	// combinations add up to its packs on board (none), but the reversal takes 1 pack off them and reverses 2
	f.refused(t, "a reversal taking fewer packs off its line's combinations than it reverses", "23514", "reversal_line_condition_whole",
		`UPDATE cargo_phy.load_execution SET revision = revision + 1 WHERE tenant_id = $1 AND execution_id = 'X-1'`, row(3, "GOOD", 1),
		`INSERT INTO cargo_phy.reversal_line (tenant_id,execution_id,reversal_no,line_no,packs,gross_weight,reason,evidence_source,evidence_reference,
            evidence_occurred_at,reversed_by,reversed_at,entered_at) VALUES ($1,'X-1',1,3,2,100,'MISLOADED','x','x',now(),'x',now(),now())`)
	// a carton comes off line 3 while it states none, then the line is stated: packs are not named off that earlier
	// reversal afterwards (the review's H1)
	ok(t, 8)(f.module.RecordCargoUnloaded(ctx, api.RecordCargoUnloaded{CommandID: "off-3", TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-1",
		ExpectedRevision: 7, LineNo: 3, Packs: 1, Reason: api.ReversalMisloaded, Evidence: evidence("off-3", at), OccurredAt: at}))
	if err = f.rawTx(t, row(3, "GOOD", 1)); err != nil {
		t.Fatalf("a statement as PHY writes it: %v", err)
	}
	f.refused(t, "packs named off a reversal of an earlier transaction", "23514", "reversal_line_condition_stated",
		`INSERT INTO cargo_phy.reversal_line_condition (tenant_id,execution_id,reversal_no,condition,packs) VALUES ($1,'X-1',1,'GOOD',1)`)
	f.countsAgree(t, "L-1")
}
