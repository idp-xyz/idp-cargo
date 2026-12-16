//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	"go.idp.xyz/idp-cargo/internal/contexts/phy/internal/adapters/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/phy/internal/domain"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// V2.139 (验收标准_阶段5收尾_状况组合.md 三 7; the owner, 2026-12-10): the rules written both in PHY's domain and in the
// database agree on the same inputs. A condition: every candidate is valid to both or to neither; every pair of
// combinations takes an anomaly away to both or to neither (64 pairs).
func TestTheDomainAndTheDatabaseAgreeOnConditions(t *testing.T) {
	f := newFixture(t)
	candidates := append(slicesOf(domain.Conditions), "", "good", "WET+DAMAGED", "DAMAGED+DAMAGED", "DAMAGED+", "+WET", "GOOD+WET", "BROKEN", "DAMAGED WET",
		"OPENED+DAMAGED", "WET+OPENED+DAMAGED")
	err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
		for _, c := range candidates {
			var valid *bool
			if err := e.QueryRow(ctx, `SELECT cargo_phy.condition_valid($1)`, c).Scan(&valid); err != nil {
				return err
			}
			if (valid != nil && *valid) != domain.Condition(c).Valid() {
				t.Errorf("%q: the database %v, the domain %v", c, deref(valid), domain.Condition(c).Valid())
			}
		}
		for _, from := range domain.Conditions {
			for _, to := range domain.Conditions {
				var removes bool
				if err := e.QueryRow(ctx, `SELECT cargo_phy.condition_removes($1, $2)`, string(from), string(to)).Scan(&removes); err != nil {
					return err
				}
				if removes != to.Removes(from) {
					t.Errorf("%s to %s: the database takes an anomaly away %v, the domain %v", from, to, removes, to.Removes(from))
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// countsAgree checks that a lot's packs by combination read through PHY (the domain's count) are the database's
// (cargo_phy.lot_condition_packs).
func (f *fixture) countsAgree(t *testing.T, lot string) {
	t.Helper()
	var db string
	err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
		rows, err := e.Query(ctx, `SELECT condition, packs FROM cargo_phy.lot_condition_packs($1, $2) ORDER BY array_position(ARRAY['GOOD','DAMAGED',
            'OPENED','WET','DAMAGED+OPENED','DAMAGED+WET','OPENED+WET','DAMAGED+OPENED+WET'], condition)`, f.tenant, lot)
		if err != nil {
			return err
		}
		got, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (string, error) {
			var c string
			var n int64
			err := r.Scan(&c, &n)
			return fmt.Sprintf("{%s %d}", c, n), err
		})
		db = fmt.Sprint(got)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if view := fmt.Sprint(f.lot(t, lot).Conditions); view != db {
		t.Fatalf("lot %s by combination: the domain %s, the database %s", lot, view, db)
	}
}

func slicesOf(cs []domain.Condition) []string {
	out := make([]string, 0, len(cs))
	for _, c := range cs {
		out = append(out, string(c))
	}
	return out
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

// V2.139 (三 7; the review's M4): the same inputs to PHY's domain and to the database, each accepting or refusing alike.
// L-1 holds GOOD 4 (2 loaded on X-1, stating so), DAMAGED 2, WET 1 and DAMAGED+WET 1; L-2 holds GOOD 4 and WET 1, 3 of its
// packs loaded on X-1's line 2, which states no combination (written so by the migrator, as lines loaded before V2.139
// are); L-3 holds GOOD 2 and WET 3, 2 good and 1 wet of them on X-1's line 3 (loaded good, one found wet on board:
// V2.140). Each candidate transfer, change of condition in effect (on board too), statement (by combination too), load,
// unload by combination and confirmed correction is asked of the domain, which records nothing (the transfer's
// pre-check; the others on objects read from the store), and written raw to the database in a transaction whose deferred
// checks are run, then rolled back.
func TestTheDomainAndTheDatabaseAgreeOnWhatACombinationTakes(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	conn := f.migrator(t)
	if conn == nil {
		t.Skip("set IDP_CARGO_MIGRATOR_DSN: L-2's line loaded before V2.139 is written by the migrator")
	}
	at := f.at.Add(time.Hour)
	f.ful.replan("SH-1", 8)
	f.ful.replan("SH-2", 5)
	f.create(t, "C-1")
	ok(t, 1)(f.module.AttachHouse(ctx, f.attach("attach-SH-1", "C-1", "SH-1", 0)))
	ok(t, 1)(f.module.AttachHouse(ctx, f.attach("attach-SH-2", "C-1", "SH-2", 0)))
	for i, c := range []struct {
		packs     int64
		condition string
	}{{4, api.ConditionGood}, {2, api.ConditionDamaged}, {1, "WET"}, {1, "DAMAGED+WET"}} {
		ok(t, int64(i+1))(f.module.ReceiveCargo(ctx, f.receive(fmt.Sprint("rcv-1-", i), "L-1", "SH-1", int64(i), c.packs, c.condition, at)))
	}
	ok(t, 1)(f.module.ReceiveCargo(ctx, f.receive("rcv-2", "L-2", "SH-2", 0, 5, api.ConditionGood, at)))
	f.tender(t, "X-1", "C-1", at)
	load := func(id string, expected int64, lot string, packs int64, condition string) api.RecordCargoLoaded {
		l := f.load(id, "X-1", expected, lot, packs, at)
		l.GrossWeight, l.Condition = kgm(50*packs), condition
		return l
	}
	ok(t, 3)(f.module.RecordCargoLoaded(ctx, load("load-1", 2, "L-1", 2, api.ConditionGood)))
	ok(t, 4)(f.module.RecordCargoLoaded(ctx, load("load-2", 3, "L-2", 3, "")))
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `SET LOCAL session_replication_role = replica`); err == nil {
		_, err = tx.Exec(ctx, `UPDATE cargo_phy.load_line SET condition = NULL WHERE tenant_id = $1 AND execution_id = 'X-1' AND line_no = 2`, f.tenant)
	}
	if err = errors.Join(err, tx.Commit(ctx)); err != nil {
		t.Fatalf("a line loaded before V2.139: %v", err)
	}
	ok(t, 2)(f.module.RecordConditionChange(ctx, api.RecordConditionChange{CommandID: "wet-2", TenantID: f.tenant, ActorID: "wh-1", LotID: "L-2",
		ExpectedRevision: 1, Packs: 1, From: api.ConditionGood, To: "WET", FoundAt: "WH-1", Evidence: evidence("wet-2", at), OccurredAt: at}))
	// L-3 (V2.140): 3 good and 2 wet received, the 3 good on line 3, one of them found wet on board
	f.ful.replan("SH-3", 5)
	ok(t, 1)(f.module.AttachHouse(ctx, f.attach("attach-SH-3", "C-1", "SH-3", 0)))
	ok(t, 1)(f.module.ReceiveCargo(ctx, f.receive("rcv-3", "L-3", "SH-3", 0, 3, api.ConditionGood, at)))
	ok(t, 2)(f.module.ReceiveCargo(ctx, f.receive("rcv-3w", "L-3", "SH-3", 1, 2, "WET", at)))
	ok(t, 5)(f.module.RecordCargoLoaded(ctx, load("load-3", 4, "L-3", 3, api.ConditionGood)))
	ok(t, 3)(f.module.RecordConditionChange(ctx, api.RecordConditionChange{CommandID: "wet-3", TenantID: f.tenant, ActorID: "wh-1", LotID: "L-3",
		ExpectedRevision: 2, Packs: 1, From: api.ConditionGood, To: "WET", FoundAt: "PVG terminal", Evidence: evidence("wet-3", at), OccurredAt: at,
		ExecutionID: "X-1", LineNo: 3}))

	tenant, late := domain.TenantID(f.tenant), at.Add(time.Hour)
	ev := domain.Evidence{Source: "WMS", Reference: "CMP-1", OccurredAt: late}
	lots, executions := postgres.LotStore{DB: f.db}, postgres.ExecutionStore{DB: f.db}
	errRollback := errors.New("rolled back")
	// domain asks the domain within a transaction rolled back: nothing is written
	domainSays := func(ask func(context.Context) error) error {
		t.Helper()
		var verdict error
		if err := f.within(t, func(ctx context.Context, _ bentopg.Executor) error { verdict = ask(ctx); return errRollback }); !errors.Is(err, errRollback) {
			t.Fatalf("asking the domain: %v", err)
		}
		return verdict
	}
	read := func(ctx context.Context, lot string) (*domain.CargoLot, domain.LotLoad) {
		t.Helper()
		l, _, err := lots.Read(ctx, tenant, domain.CargoLotID(lot))
		if err != nil {
			t.Fatal(err)
		}
		loaded, err := lots.Loaded(ctx, tenant, domain.CargoLotID(lot), "")
		if err != nil {
			t.Fatal(err)
		}
		return l, loaded
	}
	transferAsked := func(lot string, parts ...api.ConditionCount) func(context.Context) error {
		var packs int64
		for _, p := range parts {
			packs += p.Packs
		}
		entry := map[string]int64{"L-1": 8, "L-2": 5}[lot]
		return func(ctx context.Context) error {
			return f.module.CheckLotTransfer(ctx, api.CheckLotTransfer{TenantID: f.tenant, ActorID: "ops-1", LotID: lot, ToLotID: "L-T", ToShipmentID: "SH-T",
				ToPlanPacks: packs, SourcePlanPacks: entry - packs, ObligationID: "OB-SH-" + lot[2:], Packs: packs, Conditions: parts, PackageType: "CT",
				Weighing: &api.Weighing{GrossWeight: kgm(49), Method: api.MethodScale, Evidence: evidence("weigh-T", late)}, LabelReference: "LBL-T",
				Evidence: evidence("relabel-T", late), OccurredAt: late})
		}
	}
	changeAsked := func(lot string, packs int64, from, to string) func(context.Context) error {
		return func(ctx context.Context) error {
			l, loaded := read(ctx, lot)
			_, err := l.RecordConditionChange(packs, domain.Condition(from), domain.Condition(to), "WH-1", ev, loaded, "wh-1", late)
			return err
		}
	}
	execution := func(ctx context.Context) *domain.LoadExecution {
		t.Helper()
		x, _, err := executions.Read(ctx, tenant, "X-1")
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	parts := func(in []api.ConditionCount) []domain.ConditionCount {
		var out []domain.ConditionCount
		for _, p := range in {
			out = append(out, domain.ConditionCount{Condition: domain.Condition(p.Condition), Packs: p.Packs})
		}
		return out
	}
	statedAsked := func(in ...api.ConditionCount) func(context.Context) error {
		return func(ctx context.Context) error {
			l, loaded := read(ctx, "L-2")
			return execution(ctx).StateLineCondition(2, parts(in), l, loaded, "ops-1", late)
		}
	}
	stateAsked := func(c string) func(context.Context) error {
		return statedAsked(api.ConditionCount{Condition: c, Packs: 3})
	}
	// V2.140: a change of condition on board, an unload naming combinations, a correction confirmed by another person
	boardAsked := func(lot string, line int, packs int64, from, to string) func(context.Context) error {
		return func(ctx context.Context) error {
			l, _ := read(ctx, lot)
			_, err := l.RecordConditionChangeOnBoard(packs, domain.Condition(from), domain.Condition(to), "PVG terminal", ev, domain.LineHolds{
				ExecutionID: "X-1", LineNo: line, LotID: l.ID(), Packs: execution(ctx).LineHolds(line, domain.Condition(from))}, "wh-1", late)
			return err
		}
	}
	lotOf := map[int]string{1: "L-1", 2: "L-2", 3: "L-3"}
	unloadAsked := func(line int, packs int64, in ...api.ConditionCount) func(context.Context) error {
		return func(ctx context.Context) error {
			l, _ := read(ctx, lotOf[line])
			return execution(ctx).UnloadNaming(parts(in), line, packs, kernel.Quantity{}, domain.WeighingTolerance{}, domain.ReversalMisloaded, ev, l, "ops-1", late)
		}
	}
	correctedAsked := func(line int, packs int64, from, to string) func(context.Context) error {
		return func(ctx context.Context) error {
			l, loaded := read(ctx, lotOf[line])
			x := execution(ctx)
			no, err := x.CorrectLineCondition(line, packs, domain.Condition(from), domain.Condition(to), "counted again", l, loaded, "ops-1", late)
			if err != nil {
				return err
			}
			return x.ReviewLineCorrection(no, true, "", l, loaded, "ops-2", late)
		}
	}
	loadAsked := func(lot string, packs int64, c string) func(context.Context) error {
		return func(ctx context.Context) error {
			l, loaded := read(ctx, lot)
			consol, _, err := postgres.ConsolidationStore{DB: f.db}.Read(ctx, tenant, "C-1")
			if err != nil {
				t.Fatal(err)
			}
			m, _, err := postgres.MembershipStore{DB: f.db}.Read(ctx, tenant, l.Shipment())
			if err != nil {
				t.Fatal(err)
			}
			live, _ := m.Live()
			house, err := executions.HouseLoaded(ctx, tenant, "C-1", l.Shipment())
			if err != nil {
				t.Fatal(err)
			}
			return execution(ctx).Load(domain.LoadLine{Packs: packs, GrossWeight: kgm(50 * packs), Evidence: ev, Condition: domain.Condition(c)}, consol, l,
				live, loaded, house, "ops-1", late)
		}
	}
	// the database's writes
	changeRow := func(lot string, no int, packs int64, from, to string) []string {
		return []string{fmt.Sprintf(`INSERT INTO cargo_phy.lot_condition_change (tenant_id,lot_id,change_no,packs,from_condition,to_condition,found_at,
            evidence_source,evidence_reference,evidence_occurred_at,recorded_by,recorded_at,entered_at) VALUES ($1,'%s',%d,%d,'%s','%s','WH-1','WMS','RAW',
            now(),'wh-1',now(),now())`, lot, no, packs, from, to)}
	}
	statedRows := func(in ...api.ConditionCount) []string {
		var out []string
		for _, p := range in {
			out = append(out, fmt.Sprintf(`INSERT INTO cargo_phy.load_line_condition (tenant_id,execution_id,line_no,condition,packs,stated_by,stated_at,
                entered_at) VALUES ($1,'X-1',2,'%s',%d,'ops-1',now(),'2026-12-10T00:00:00Z')`, p.Condition, p.Packs))
		}
		return out
	}
	statementRow := func(c string) []string { return statedRows(api.ConditionCount{Condition: c, Packs: 3}) }
	bump := `UPDATE cargo_phy.load_execution SET revision = revision + 1 WHERE tenant_id = $1 AND execution_id = 'X-1'`
	boardRow := func(lot string, no, line int, packs int64, from, to string) []string {
		return []string{fmt.Sprintf(`INSERT INTO cargo_phy.lot_condition_change (tenant_id,lot_id,change_no,packs,from_condition,to_condition,found_at,
            evidence_source,evidence_reference,evidence_occurred_at,recorded_by,recorded_at,entered_at,execution_id,line_no,found_after_handover)
            VALUES ($1,'%s',%d,%d,'%s','%s','PVG terminal','WMS','RAW',now(),'wh-1',now(),now(),'X-1',%d,false)`, lot, no, packs, from, to, line)}
	}
	unloadRows := func(line int, packs int64, in ...api.ConditionCount) []string {
		out := []string{bump, fmt.Sprintf(`INSERT INTO cargo_phy.reversal_line (tenant_id,execution_id,reversal_no,line_no,packs,gross_weight,reason,
            evidence_source,evidence_reference,evidence_occurred_at,reversed_by,reversed_at,entered_at) VALUES ($1,'X-1',1,%d,%d,%d,'MISLOADED','WMS','RAW',
            now(),'ops-1',now(),now())`, line, packs, 50*packs)}
		for _, p := range in {
			out = append(out, fmt.Sprintf(`INSERT INTO cargo_phy.reversal_line_condition (tenant_id,execution_id,reversal_no,condition,packs)
                VALUES ($1,'X-1',1,'%s',%d) ON CONFLICT DO NOTHING`, p.Condition, p.Packs))
		}
		return out
	}
	correctedRows := func(line int, packs int64, from, to string) []string {
		return []string{bump, fmt.Sprintf(`INSERT INTO cargo_phy.load_line_correction (tenant_id,execution_id,correction_no,line_no,packs,from_condition,
            to_condition,reason,recorded_by,recorded_at,entered_at) VALUES ($1,'X-1',1,%d,%d,'%s','%s','counted again','ops-1',now(),now())`, line, packs,
			from, to), `UPDATE cargo_phy.load_line_correction SET reviewed_by='ops-2',reviewed_at=now(),review_entered_at=now(),rejected=false
            WHERE tenant_id=$1 AND execution_id='X-1' AND correction_no=1`}
	}
	loadRow := func(lot string, packs int64, c string) []string {
		condition := "NULL"
		if c != "" {
			condition = "'" + c + "'"
		}
		return []string{`UPDATE cargo_phy.load_execution SET revision = revision + 1 WHERE tenant_id = $1 AND execution_id = 'X-1'`,
			fmt.Sprintf(`INSERT INTO cargo_phy.load_line (tenant_id,execution_id,line_no,consolidation_id,shipment_id,lot_id,entry_no,packs,gross_weight_unit,
            gross_weight,basis,evidence_source,evidence_reference,evidence_occurred_at,loaded_by,loaded_at,entered_at,condition) SELECT tenant_id,execution_id,4,
            consolidation_id,shipment_id,lot_id,entry_no,%d,gross_weight_unit,%d,'MEASURED',evidence_source,'RAW',evidence_occurred_at,loaded_by,now(),now(),%s
            FROM cargo_phy.load_line WHERE tenant_id = $1 AND execution_id = 'X-1' AND lot_id = '%s'`, packs, 50*packs, condition, lot)}
	}
	moved := func(lot string, parts ...api.ConditionCount) []string {
		return f.rawTransfer(lot, parts, parts, 1)
	}
	databaseSays := func(statements []string) error {
		t.Helper()
		var verdict error
		err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
			for _, s := range append(statements, `SET CONSTRAINTS ALL IMMEDIATE`) {
				if s == `SET CONSTRAINTS ALL IMMEDIATE` {
					_, verdict = e.Exec(ctx, s)
				} else {
					_, verdict = e.Exec(ctx, s, f.tenant)
				}
				if verdict != nil {
					break
				}
			}
			return errRollback
		})
		if !errors.Is(err, errRollback) {
			t.Fatalf("writing raw: %v", err)
		}
		return verdict
	}
	c := func(condition string, packs int64) api.ConditionCount {
		return api.ConditionCount{Condition: condition, Packs: packs}
	}
	counts := "lot_condition_packs lot_condition_loads lot_condition_unstated_loads load_line_conditions_whole lot_condition_change_line " +
		"reversal_line_condition_stated load_line_condition_unstated"
	accepted := 0
	for _, tc := range []struct {
		name    string
		domain  func(context.Context) error
		raw     []string
		refusal string // the rules a refusal may name
	}{
		{"L-1: a transfer of 2 good of the 2 not loaded", transferAsked("L-1", c("GOOD", 2)), moved("L-1", c("GOOD", 2)), counts},
		{"L-1: a transfer of 3 good, 2 loaded", transferAsked("L-1", c("GOOD", 3)), moved("L-1", c("GOOD", 3)), counts},
		{"L-1: a transfer of a damaged and the wet", transferAsked("L-1", c("DAMAGED", 1), c("WET", 1)), moved("L-1", c("DAMAGED", 1), c("WET", 1)), counts},
		{"L-1: a transfer of all not good", transferAsked("L-1", c("DAMAGED", 2), c("WET", 1), c("DAMAGED+WET", 1)),
			moved("L-1", c("DAMAGED", 2), c("WET", 1), c("DAMAGED+WET", 1)), counts},
		{"L-1: a transfer of all not loaded", transferAsked("L-1", c("GOOD", 2), c("DAMAGED", 2), c("WET", 1), c("DAMAGED+WET", 1)),
			moved("L-1", c("GOOD", 2), c("DAMAGED", 2), c("WET", 1), c("DAMAGED+WET", 1)), counts},
		{"L-1: a transfer of 2 wet of 1", transferAsked("L-1", c("WET", 2)), moved("L-1", c("WET", 2)), counts},
		{"L-1: a transfer of an opened carton, none held", transferAsked("L-1", c("OPENED", 1)), moved("L-1", c("OPENED", 1)), counts},
		{"L-2: a transfer of a good carton, a line stating none", transferAsked("L-2", c("GOOD", 1)), moved("L-2", c("GOOD", 1)), counts},
		{"L-2: a transfer of the wet carton, a line stating none", transferAsked("L-2", c("WET", 1)), moved("L-2", c("WET", 1)), counts},
		{"L-1: 2 good found wet, 2 not loaded", changeAsked("L-1", 2, "GOOD", "WET"), changeRow("L-1", 1, 2, "GOOD", "WET"), counts},
		{"L-1: 3 good found wet, 2 loaded", changeAsked("L-1", 3, "GOOD", "WET"), changeRow("L-1", 1, 3, "GOOD", "WET"), counts},
		{"L-1: the wet one found damaged too", changeAsked("L-1", 1, "WET", "DAMAGED+WET"), changeRow("L-1", 1, 1, "WET", "DAMAGED+WET"), counts},
		{"L-1: 2 wet found damaged too, 1 held", changeAsked("L-1", 2, "WET", "DAMAGED+WET"), changeRow("L-1", 1, 2, "WET", "DAMAGED+WET"), counts},
		{"L-1: an opened one found damaged, none held", changeAsked("L-1", 1, "OPENED", "DAMAGED+OPENED"), changeRow("L-1", 1, 1, "OPENED", "DAMAGED+OPENED"),
			counts},
		{"L-2: a good one found damaged, 1 certainly not loaded", changeAsked("L-2", 1, "GOOD", "DAMAGED"), changeRow("L-2", 2, 1, "GOOD", "DAMAGED"), counts},
		{"L-2: 2 good found damaged, 1 certainly not loaded", changeAsked("L-2", 2, "GOOD", "DAMAGED"), changeRow("L-2", 2, 2, "GOOD", "DAMAGED"), counts},
		{"L-2: the wet one found damaged too, maybe loaded", changeAsked("L-2", 1, "WET", "DAMAGED+WET"), changeRow("L-2", 2, 1, "WET", "DAMAGED+WET"), counts},
		{"X-1/2 stated good", stateAsked("GOOD"), statementRow("GOOD"), counts},
		{"X-1/2 stated wet, 1 held", stateAsked("WET"), statementRow("WET"), counts},
		{"X-1/2 stated damaged, none held", stateAsked("DAMAGED"), statementRow("DAMAGED"), counts},
		{"L-1: 2 good loaded of 2 not loaded", loadAsked("L-1", 2, "GOOD"), loadRow("L-1", 2, "GOOD"), counts},
		{"L-1: 3 good loaded, 2 not loaded", loadAsked("L-1", 3, "GOOD"), loadRow("L-1", 3, "GOOD"), counts},
		{"L-1: the damaged and wet one loaded", loadAsked("L-1", 1, "DAMAGED+WET"), loadRow("L-1", 1, "DAMAGED+WET"), counts},
		{"L-1: an opened one loaded, none held", loadAsked("L-1", 1, "OPENED"), loadRow("L-1", 1, "OPENED"), counts},
		{"L-1: a carton loaded naming no combination", loadAsked("L-1", 1, ""), loadRow("L-1", 1, ""), "load_line_condition_stated"},
		{"L-2: the wet one loaded, a line stating none", loadAsked("L-2", 1, "WET"), loadRow("L-2", 1, "WET"), counts},
		{"L-2: 2 wet loaded, 1 held", loadAsked("L-2", 2, "WET"), loadRow("L-2", 2, "WET"), counts},
		{"L-2: 2 good loaded, a line stating none", loadAsked("L-2", 2, "GOOD"), loadRow("L-2", 2, "GOOD"), counts},
		// V2.140: line 1 holds GOOD 2 of L-1; line 2 states none (L-2); line 3 holds GOOD 2 and WET 1 of L-3 (GOOD 2, WET 3)
		{"X-1/2 stated 2 good and the wet one", statedAsked(c("GOOD", 2), c("WET", 1)), statedRows(c("GOOD", 2), c("WET", 1)), counts},
		{"X-1/2 stated 1 good and 2 wet, 1 held", statedAsked(c("GOOD", 1), c("WET", 2)), statedRows(c("GOOD", 1), c("WET", 2)), counts},
		{"X-1/2 stated of 2 of its 3 packs", statedAsked(c("GOOD", 2)), statedRows(c("GOOD", 2)), counts},
		{"X-1/1: 2 good found wet on board", boardAsked("L-1", 1, 2, "GOOD", "WET"), boardRow("L-1", 1, 1, 2, "GOOD", "WET"), counts},
		{"X-1/1: 3 good found wet on board, the line holds 2", boardAsked("L-1", 1, 3, "GOOD", "WET"), boardRow("L-1", 1, 1, 3, "GOOD", "WET"), counts},
		{"X-1/1: a wet one found damaged too on board, the line holds none", boardAsked("L-1", 1, 1, "WET", "DAMAGED+WET"),
			boardRow("L-1", 1, 1, 1, "WET", "DAMAGED+WET"), counts},
		{"X-1/2: a good one found wet on board, the line stating none", boardAsked("L-2", 2, 1, "GOOD", "WET"), boardRow("L-2", 2, 2, 1, "GOOD", "WET"),
			counts},
		{"X-1/1: a pack off a line of one combination", unloadAsked(1, 1), unloadRows(1, 1), counts},
		{"X-1/1: a pack off named wet, the line holds none", unloadAsked(1, 1, c("WET", 1)), unloadRows(1, 1, c("WET", 1)), counts},
		{"X-1/3: 2 packs off a line of two combinations, none named", unloadAsked(3, 2), unloadRows(3, 2), counts},
		{"X-1/3: 2 packs off, a good and the wet one", unloadAsked(3, 2, c("GOOD", 1), c("WET", 1)), unloadRows(3, 2, c("GOOD", 1), c("WET", 1)), counts},
		{"X-1/3: 2 packs off named wet, the line holds 1", unloadAsked(3, 2, c("WET", 2)), unloadRows(3, 2, c("WET", 2)), counts},
		{"X-1/3: the whole line off", unloadAsked(3, 3), unloadRows(3, 3), counts},
		{"X-1/2: a pack off a line stating none, named good", unloadAsked(2, 1, c("GOOD", 1)), unloadRows(2, 1, c("GOOD", 1)), counts},
		{"X-1/3: a good one corrected to wet", correctedAsked(3, 1, "GOOD", "WET"), correctedRows(3, 1, "GOOD", "WET"), counts},
		{"X-1/3: 2 good corrected to wet, the lot holding 3", correctedAsked(3, 2, "GOOD", "WET"), correctedRows(3, 2, "GOOD", "WET"), counts},
		{"X-1/3: 2 wet corrected to good, the line holds 1", correctedAsked(3, 2, "WET", "GOOD"), correctedRows(3, 2, "WET", "GOOD"), counts},
		{"X-1/3: a good one corrected to damaged, the lot holding none", correctedAsked(3, 1, "GOOD", "DAMAGED"), correctedRows(3, 1, "GOOD", "DAMAGED"),
			counts},
		{"X-1/2: a correction of a line stating none", correctedAsked(2, 1, "GOOD", "WET"), correctedRows(2, 1, "GOOD", "WET"),
			counts + " load_line_correction_stated"},
	} {
		d, db := domainSays(tc.domain), databaseSays(tc.raw)
		if d != nil && !errors.Is(d, api.ErrRejected) && !isDomainRefusal(d) {
			t.Fatalf("%s: the domain failed: %v", tc.name, d)
		}
		if db != nil {
			state, constraint := sqlState(db), constraintOf(db)
			if state != "23514" || !strings.Contains(" "+tc.refusal+" ", " "+constraint+" ") {
				t.Errorf("%s: the database refused for another rule: %v", tc.name, db)
				continue
			}
		}
		if (d == nil) != (db == nil) {
			t.Errorf("%s: the domain says %v, the database %v", tc.name, d, db)
		}
		if d == nil {
			accepted++
		}
	}
	if accepted != 19 {
		t.Fatalf("the domain accepted %d of the candidates, want 19", accepted)
	}

	// past PHY, transfers whose lines are not what they record (the review's H1, L2, L3)
	for name, statements := range map[string][]string{
		"lines in a combination the transfer did not move": f.rawTransfer("L-1", []api.ConditionCount{c("GOOD", 2), c("WET", 1)},
			[]api.ConditionCount{c("GOOD", 2), c("DAMAGED", 1)}, 1),
		"the new lot's lines not its first": f.rawTransfer("L-1", []api.ConditionCount{c("GOOD", 2)}, []api.ConditionCount{c("GOOD", 2)}, 2),
		"the new lot's lines out of the combinations' order": f.rawTransfer("L-1", []api.ConditionCount{c("WET", 1), c("GOOD", 1)},
			[]api.ConditionCount{c("WET", 1), c("GOOD", 1)}, 1),
		"a damaged condition not the one combination moved":  f.rawTransferNaming("L-1", []api.ConditionCount{c("GOOD", 1), c("DAMAGED", 1)}, "WET"),
		"one damaged condition of two combinations not good": f.rawTransferNaming("L-1", []api.ConditionCount{c("DAMAGED", 1), c("WET", 1)}, "DAMAGED"),
	} {
		if db := databaseSays(statements); sqlState(db) != "23514" || constraintOf(db) != "lot_transfer_conservation" {
			t.Errorf("%s: %v", name, db)
		}
	}
	if db := databaseSays(f.rawTransferNaming("L-1", []api.ConditionCount{c("GOOD", 1), c("DAMAGED", 1)}, "DAMAGED")); db != nil {
		t.Errorf("the control, written as PHY writes a transfer: %v", db)
	}
}

// rawTransfer writes, as PHY would, a transfer (1) of the lot's packs to a new lot L-T of SH-T weighed at 49 kg: the
// new lot's lines (numbered from first), the transfer's combinations (rows), its damaged packs those not good of the
// rows, named when of one combination. The source is neither measured nor screened.
func (f *fixture) rawTransfer(lot string, lines, rows []api.ConditionCount, first int) []string {
	named, damaged, harmed := "NULL", int64(0), 0
	for _, r := range rows {
		if r.Condition != api.ConditionGood {
			damaged, harmed, named = damaged+r.Packs, harmed+1, "'"+r.Condition+"'"
		}
	}
	if harmed != 1 {
		named = "NULL"
	}
	return f.rawTransferAs(lot, lines, rows, first, damaged, named)
}

// rawTransferNaming is rawTransfer of the lines given, naming the damaged condition given.
func (f *fixture) rawTransferNaming(lot string, lines []api.ConditionCount, named string) []string {
	var damaged int64
	for _, r := range lines {
		if r.Condition != api.ConditionGood {
			damaged += r.Packs
		}
	}
	return f.rawTransferAs(lot, lines, lines, 1, damaged, "'"+named+"'")
}

func (f *fixture) rawTransferAs(lot string, lines, rows []api.ConditionCount, first int, damaged int64, named string) []string {
	var packs int64
	for _, l := range lines {
		packs += l.Packs
	}
	out := []string{
		fmt.Sprintf(`INSERT INTO cargo_phy.cargo_lot (tenant_id,lot_id,shipment_id,facility_location,facility_code,transport_mode,state,expected_ful_revision,
            expected_plan_version,expected_packs,expected_weight_unit,expected_gross_weight) SELECT tenant_id,'L-T','SH-T',facility_location,facility_code,
            transport_mode,'RECEIVING',1,1,%d,'KGM',%d FROM cargo_phy.cargo_lot WHERE tenant_id=$1 AND lot_id='%s'`, packs, 50*packs, lot),
		fmt.Sprintf(`INSERT INTO cargo_phy.lot_transfer (tenant_id,lot_id,transfer_no,to_lot_id,to_shipment_id,packs,damaged_packs,damaged_condition,
            label_reference,evidence_source,evidence_reference,evidence_occurred_at,transferred_by,transferred_at,entered_at,package_type,receipt_lines,
            measurement_no,screening_no,operation_id) SELECT $1,'%s',1,'L-T','SH-T',%d,%d,%s,'LBL-T','WMS','RAW',now(),'ops-1',now(),now(),'CT',count(*),NULL,
            NULL,'OP-RAW' FROM cargo_phy.receipt_line WHERE tenant_id=$1 AND lot_id='%s'`, lot, packs, damaged, named, lot),
	}
	for i, l := range lines {
		out = append(out, fmt.Sprintf(`INSERT INTO cargo_phy.receipt_line (tenant_id,lot_id,line_no,packs,package_type,condition,evidence_source,
            evidence_reference,evidence_occurred_at,received_by,received_at,entered_at,transfer_lot_id,transfer_no,transfer_whole) VALUES ($1,'L-T',%d,%d,
            'CT','%s','WMS','RAW',now(),'ops-1',now(),now(),'%s',1,cargo_phy.lot_transfer_whole($1,'%s',1))`, first+i, l.Packs, l.Condition, lot, lot))
	}
	// the new lot's measurement after its lines, as PHY writes them: a measurement is of the receipt lines its lot has (V2.142)
	out = append(out, `INSERT INTO cargo_phy.measurement_version (tenant_id,lot_id,version_no,gross_weight_unit,gross_weight,method,evidence_source,
        evidence_reference,evidence_occurred_at,measured_by,measured_at,entered_at) VALUES ($1,'L-T',1,'KGM',49,'SCALE','WMS','RAW',now(),'ops-1',now(),now())`)
	for _, r := range rows {
		out = append(out, fmt.Sprintf(`INSERT INTO cargo_phy.lot_transfer_condition (tenant_id,lot_id,transfer_no,condition,packs) VALUES ($1,'%s',1,'%s',%d)`,
			lot, r.Condition, r.Packs))
	}
	return out
}

// isDomainRefusal reports whether err is one of the domain's refusals.
func isDomainRefusal(err error) bool {
	for _, kind := range []error{domain.ErrConservation, domain.ErrInvalidLoad, domain.ErrConditionPacks, domain.ErrConditionUnstated, domain.ErrInvalidChange,
		domain.ErrInvalidTransfer, domain.ErrInvalidReceipt} {
		if errors.Is(err, kind) {
			return true
		}
	}
	return false
}

func constraintOf(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.ConstraintName
	}
	return ""
}
