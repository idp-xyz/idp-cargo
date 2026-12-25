//go:build integration

package integration

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"go.idp.xyz/idp-cargo/internal/contexts/fin/api"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
)

// Lines of one container on PostgreSQL (V2.104), over containerBasis: SH-A has 4 packs in unit 1, SH-B 2 packs in unit 2,
// and SH-C 1 pack in unit 1 and 2 in unit 2.

func (u usedWorld) recordIn(id, code, method string, unitNo int, amount int64) error {
	_, err := u.module.RecordConsolCost(u.ctx, api.RecordConsolCost{CommandID: id, TenantID: u.tenant, ActorID: "fin-1", PoolID: u.pool,
		ExpectedRevision: u.revision(), ChargeCode: code, Method: method, Cost: api.ChargeSide{PartyID: "airline-mu", Amount: cny(amount)},
		Reason: "the container's freight", OccurredAt: u.hours(3), LoadUnitNo: unitNo})
	return err
}

// unitShare is what a share of a line of one container should be: the house, its quantity in the container, its
// amount, whether it took part, and whether it was in the container.
type unitShare struct {
	house    string
	quantity int64
	amount   int64
	used, in bool
}

func (u usedWorld) checkUnitLine(name string, a api.PoolApportionment, line int, want ...unitShare) {
	u.t.Helper()
	for _, la := range a.Lines {
		if la.LineNo != line {
			continue
		}
		if len(la.Shares) != len(want) {
			u.t.Fatalf("%s: line %d has %d shares: %+v", name, line, len(la.Shares), la.Shares)
		}
		for i, w := range want {
			s := la.Shares[i]
			if s.ShipmentID != "SH-"+w.house || s.Quantity != w.quantity || s.Amount != cny(w.amount) || s.NotUsed == w.used || s.InUnit == nil || *s.InUnit != w.in {
				in := "nil"
				if s.InUnit != nil {
					in = map[bool]string{true: "in", false: "out"}[*s.InUnit]
				}
				u.t.Errorf("%s: line %d share %d is %+v (in the container: %s), want %+v", name, line, i+1, s, in, w)
			}
		}
		return
	}
	u.t.Fatalf("%s: line %d is not in apportionment %d", name, line, a.ApportionmentNo)
}

func TestLinesOfOneContainerOnPostgres(t *testing.T) {
	u := containerWorld(t, true)
	f := u.fixture
	u.must(api.Receipt{}, u.recordIn("cost-1", "SEA_FREIGHT", api.MethodPieces, 1, 5_000)) // unit 1: SH-A 4, SH-C 1
	u.must(api.Receipt{}, u.recordIn("cost-2", "SEA_FREIGHT", api.MethodPieces, 2, 4_000)) // unit 2: SH-B 2, SH-C 2
	u.record("cost-3", "DOCS", api.MethodShipment, 300)                                    // the whole consolidation
	p := u.ap.pool(u.pool)
	if p.Lines[0].LoadUnitNo != 1 || p.Lines[0].Versions[0].LoadUnitNo != 1 || p.Lines[1].LoadUnitNo != 2 || p.Lines[2].LoadUnitNo != 0 {
		t.Fatalf("lines: %+v", p.Lines)
	}
	// what a line of one container cannot be
	u.refusedWith("by container count", u.recordIn("count", "THC", api.MethodContainerCount, 1, 100), "divide it by SHIPMENT")
	u.refusedWith("container 1000", u.recordIn("far", "THC", api.MethodPieces, 1_000, 100), "numbered 1 to 999")

	a := u.apportion("apportion-1", 4, nil)
	u.checkUnitLine("unit 1", a, 1, unitShare{"A", 4, 4_000, true, true}, unitShare{"B", 0, 0, false, false}, unitShare{"C", 1, 1_000, true, true})
	u.checkUnitLine("unit 2", a, 2, unitShare{"A", 0, 0, false, false}, unitShare{"B", 2, 2_000, true, true}, unitShare{"C", 2, 2_000, true, true})
	u.checkLine("the whole consolidation", a, 3, api.MethodShipment, share(1, "A", 1, "SHP", 100), share(2, "B", 1, "SHP", 100), share(3, "C", 1, "SHP", 100))
	for job, want := range map[string]int64{"JOB-A": 4_100, "JOB-B": 2_100, "JOB-C": 3_100} {
		if got := u.poolCost(job); got != want {
			t.Errorf("pool cost of %s is %d, want %d", job, got, want)
		}
	}

	// finance leaves SH-C out of unit 1's line; SH-B, not in it, changes nothing there
	a = u.apportion("apportion-2", 5, []int{1}, "SH-B", "SH-C")
	u.checkUnitLine("SH-C left out", a, 1, unitShare{"A", 4, 5_000, true, true}, unitShare{"B", 0, 0, false, false}, unitShare{"C", 0, 0, false, true})

	// a container not sealed is refused, and nothing is stored
	loading := containerBasis(f, true)
	loading.LoadUnits[1].Status = phyapi.UnitStatusInUse
	f.w.costBases["CONSOL-K"] = loading
	before := u.revision()
	_, err := previewAndSubmit(u.ctx, f.module, u.apportionCmd("unsealed", 6, []int{2}))
	u.refusedWith("unit 2 loading", err, "FIN_POOL_NO_BASIS")
	if err != nil && !strings.Contains(err.Error(), "seal the container first") {
		t.Errorf("the refusal names no way out: %v", err)
	}
	if u.revision() != before {
		t.Fatal("a refused apportionment changed the pool")
	}
	f.w.costBases["CONSOL-K"] = containerBasis(f, true)

	// SH-C moves to unit 2 with all its 3 packs: by default its share follows its cargo, and the shares record the move
	moved := containerBasis(f, true)
	moved.Revision = 8
	moved.Houses[2].Units = []phyapi.HouseUnitLoad{{UnitNo: 2, LoadedPacks: 3}}
	f.w.costBases["CONSOL-K"] = moved
	if items := u.pending(); !hasPending(items, 2, "LINE_NOT_ON_CURRENT_BASIS") {
		t.Errorf("unit 2's line on the old containers is not pending: %+v", items)
	}
	// the pool tells who a preview would take up: SH-C is in unit 2 now, and on the whole consolidation's line
	if l := u.ap.pool(u.pool).LineHouses; len(l) != 3 || !slices.Equal(l[0].InScope, []string{"SH-A"}) || !slices.Equal(l[1].InScope, []string{"SH-B", "SH-C"}) ||
		!slices.Equal(l[2].InScope, []string{"SH-A", "SH-B", "SH-C"}) || len(l[0].Moved) != 0 {
		t.Fatalf("the houses of the lines after the move: %+v", l)
	}
	// SH-C was left out of unit 1's line by finance: AllHouses takes the line's houses as they are now
	a = u.apportionAll("apportion-4", 8, []int{1, 2})
	u.checkUnitLine("unit 1 after the move", a, 1, unitShare{"A", 4, 5_000, true, true}, unitShare{"B", 0, 0, false, false}, unitShare{"C", 0, 0, false, false})
	u.checkUnitLine("unit 2 after the move", a, 2, unitShare{"A", 0, 0, false, false}, unitShare{"B", 2, 1_600, true, true}, unitShare{"C", 3, 2_400, true, true})
	// the record of the move is on SH-C's share of unit 1's line: it was there, it is in unit 2 now; FIN reads it back
	if m := a.Lines[0].Shares[2].LeftTo; m == nil || len(m.ToUnits) != 1 || m.ToUnits[0] != 2 || a.Lines[0].Shares[0].LeftTo != nil || a.Lines[1].Shares[2].LeftTo != nil {
		t.Fatalf("the record of SH-C's move: %+v / %+v", a.Lines[0].Shares, a.Lines[1].Shares)
	}

	// finance may instead attribute SH-C's former share of unit 1's line (the 1,000 it bore there) as its own loss
	f.w.costBases["CONSOL-K"] = containerBasis(f, true)
	u.apportionAll("back", 9, []int{1})
	if l := u.ap.pool(u.pool).LineHouses[0]; !slices.Equal(l.InScope, []string{"SH-A", "SH-C"}) || len(l.LeftOut) != 0 {
		t.Fatalf("SH-C is back in unit 1: %+v", l)
	}
	f.w.costBases["CONSOL-K"] = moved
	if l := u.ap.pool(u.pool).LineHouses[0]; len(l.Moved) != 1 || l.Moved[0].ShipmentID != "SH-C" || l.Moved[0].Amount != cny(1_000) || l.Moved[0].End != "" {
		t.Fatalf("SH-C moved, with the share it held: %+v", l)
	}
	c := u.attributeCmd("attribute", "fin-1", 10, api.AttributionStatement{LineNo: 1, ShipmentID: "SH-C", Loss: 1_000, Voucher: "MOVE-1", Reason: "moved at the shipper's request"})
	u.must(previewAndSubmit(u.ctx, f.module, c))
	last := u.ap.pool(u.pool).Apportionments
	la := last[len(last)-1].Lines[0]
	if len(la.Attributions) != 1 || la.Attributions[0].ShipmentID != "SH-C" || la.Attributions[0].Loss != cny(1_000) || la.Attributions[0].JobID != "JOB-C" {
		t.Fatalf("the attribution: %+v", la.Attributions)
	}
	u.checkUnitLine("unit 1 with SH-C's loss", last[len(last)-1], 1, unitShare{"A", 4, 4_000, true, true}, unitShare{"B", 0, 0, false, false},
		unitShare{"C", 0, 0, false, false})

	// a line moved to another container is a revision, and is divided there
	u.must(f.module.ReviseConsolCost(u.ctx, api.ReviseConsolCost{CommandID: "move", TenantID: f.tenant, ActorID: "fin-1", PoolID: u.pool, ExpectedRevision: u.revision(),
		LineNo: 3, ExpectedVersion: 1, Value: api.ChargeSide{Amount: cny(300)}, Reason: "unit 2's documents", MoveToLoadUnit: true, LoadUnitNo: 2,
		OccurredAt: u.hours(11)}))
	if l := u.ap.pool(u.pool).Lines[2]; l.LoadUnitNo != 2 || len(l.Versions) != 2 || l.Versions[1].LoadUnitNo != 2 || l.Versions[0].LoadUnitNo != 0 {
		t.Fatalf("line 3 moved: %+v", l)
	}
	a = u.apportion("apportion-5", 12, []int{3})
	u.checkUnitLine("line 3 in unit 2", a, 3, unitShare{"A", 0, 0, false, false}, unitShare{"B", 1, 150, true, true}, unitShare{"C", 1, 150, true, true})
}

func hasPending(items []api.PoolPendingItem, line int, kind string) bool {
	for _, i := range items {
		if i.LineNo == line && i.Kind == kind {
			return true
		}
	}
	return false
}

// The database's rules of a line of one container (fin/000024), each by a raw write on the application role that only
// that rule refuses.
func TestTheDatabaseKeepsTheRulesOfALineOfOneContainerOnPostgres(t *testing.T) {
	u := containerWorld(t, true)
	u.must(api.Receipt{}, u.recordIn("cost-1", "SEA_FREIGHT", api.MethodPieces, 1, 5_000))
	u.apportion("apportion-1", 4, []int{1})

	const bump = `UPDATE cargo_fin.consol_cost_pool SET revision=revision+1 WHERE tenant_id=$1 AND pool_id='P-K';
`
	version := func(line, unit string) string {
		return bump + `INSERT INTO cargo_fin.pool_cost_line (tenant_id,pool_id,line_no,charge_code,method,recorded_by,recorded_at,entered_at)
            VALUES ($1,'P-K',2,'X','` + line + `','x',now(),now());
INSERT INTO cargo_fin.pool_cost_version (tenant_id,pool_id,line_no,version_no,creditor_revision,currency,amount_minor,local_minor,status,recorded_by,
            recorded_at,entered_at,load_unit_no) VALUES ($1,'P-K',2,1,0,'CNY',0,0,'ACCRUED','x',now(),now(),` + unit + `)`
	}
	// an apportionment (no 2) of line 1, version 1 (unit 1, CNY 50.00), by method, with SH-A's and SH-C's shares as given
	const columns = `(tenant_id,pool_id,apportionment_no,line_no,share_no,shipment_id,job_id,used,quantity,unit,amount_minor,local_minor,in_unit)`
	apportionment := func(method, aIn, bIn string, bUsed bool) string {
		bAmount, bQuantity, bUnit, bUsedText := "0", "0", "NULL", "false"
		if bUsed {
			bAmount, bQuantity, bUnit, bUsedText = "1000", "1", "'PCS'", "true"
		}
		aAmount := "5000"
		if bUsed {
			aAmount = "4000"
		}
		return bump + `INSERT INTO cargo_fin.pool_apportionment (tenant_id,pool_id,apportionment_no,basis_revision,stage,made_by,made_at,entered_at)
            VALUES ($1,'P-K',2,7,'ACTUAL','x',now(),now());
INSERT INTO cargo_fin.pool_apportionment_line (tenant_id,pool_id,apportionment_no,line_no,line_version,method,amount_minor,local_minor)
            VALUES ($1,'P-K',2,1,1,'` + method + `',5000,5000);
INSERT INTO cargo_fin.pool_apportionment_share ` + columns + ` VALUES ($1,'P-K',2,1,1,'SH-A','JOB-A',true,4,'PCS',` + aAmount + `,` + aAmount + `,` + aIn + `);
INSERT INTO cargo_fin.pool_apportionment_share ` + columns + ` VALUES ($1,'P-K',2,1,2,'SH-B','JOB-B',` + bUsedText + `,` + bQuantity + `,` + bUnit + `,` + bAmount + `,` + bAmount + `,` + bIn + `)`
	}
	for name, tc := range map[string]struct{ sql, check string }{
		"container 0":                               {version("PIECES", "0"), "pool_cost_version_load_unit"},
		"container 1000":                            {version("PIECES", "1000"), "pool_cost_version_load_unit"},
		"a line by TEU in one container":            {version("TEU", "1"), "pool_cost_version_unit_method"},
		"divided by container count":                {apportionment("CONTAINER_COUNT", "true", "false", false), "pool_apportionment_line_unit_method"},
		"a share used that is not in the container": {apportionment("PIECES", "true", "false", true), "pool_apportionment_share_in_unit"},
		"a share that does not say":                 {apportionment("PIECES", "true", "NULL", false), "pool_share_in_unit_of_line"},
	} {
		err := u.rawRun(tc.sql)
		if state, constraint := sqlState(err); state != "23514" || constraint != tc.check {
			t.Errorf("%s: %v (state %s, constraint %s), want 23514 %s", name, err, state, constraint, tc.check)
		}
	}
	// a share of a line of the whole consolidation does not say either: line 2, of the whole consolidation, apportioned with a share that says
	whole := version("PIECES", "NULL") + `;
INSERT INTO cargo_fin.pool_apportionment (tenant_id,pool_id,apportionment_no,basis_revision,stage,made_by,made_at,entered_at) VALUES ($1,'P-K',2,7,'ACTUAL','x',now(),now());
INSERT INTO cargo_fin.pool_apportionment_line (tenant_id,pool_id,apportionment_no,line_no,line_version,method,amount_minor,local_minor) VALUES ($1,'P-K',2,2,1,'PIECES',0,0);
INSERT INTO cargo_fin.pool_apportionment_share ` + columns + ` VALUES ($1,'P-K',2,2,1,'SH-A','JOB-A',true,4,'PCS',0,0,true)`
	if state, constraint := sqlState(u.rawRun(whole)); state != "23514" || constraint != "pool_share_in_unit_of_line" {
		t.Errorf("a share of a whole line that says: state %s constraint %s", state, constraint)
	}
	// the record of a move (left_to_units): only on a share not used and out of the container, with containers 1 to 999
	withMove := func(aIn, bIn, bMove string) string {
		sql := apportionment("PIECES", aIn, bIn, false)
		sql = strings.ReplaceAll(sql, "amount_minor,local_minor,in_unit)", "amount_minor,local_minor,in_unit,left_to_units)")
		sql = strings.Replace(sql, ",5000,5000,"+aIn+");", ",5000,5000,"+aIn+",NULL);", 1)
		return strings.TrimSuffix(sql, ")") + "," + bMove + ")"
	}
	for name, tc := range map[string]struct{ sql, check string }{
		"a record on a house in the container": {withMove("true", "true", "'{2}'"), "pool_apportionment_share_left_to"},
		"a record naming container 1000":       {withMove("true", "false", "'{1000}'"), "pool_apportionment_share_left_to"},
		"a record of two dimensions":           {withMove("true", "false", "'{{2}}'"), "pool_apportionment_share_left_to"},
	} {
		if state, constraint := sqlState(u.rawRun(tc.sql)); state != "23514" || constraint != tc.check {
			t.Errorf("%s: state %s constraint %s, want 23514 %s", name, state, constraint, tc.check)
		}
	}
	// the same apportionment written right is accepted and reads back
	if err := u.rawRun(withMove("true", "false", "'{}'")); err != nil {
		t.Fatalf("written right: %v", err)
	}
	if a := u.ap.pool(u.pool).Apportionments[1]; a.Lines[0].Shares[0].InUnit == nil || !*a.Lines[0].Shares[0].InUnit || a.Lines[0].Shares[1].InUnit == nil ||
		*a.Lines[0].Shares[1].InUnit || a.Lines[0].Shares[0].LeftTo != nil || a.Lines[0].Shares[1].LeftTo == nil || len(a.Lines[0].Shares[1].LeftTo.ToUnits) != 0 {
		t.Fatalf("reads back as %+v", a.Lines[0].Shares)
	}
}

// V2.131 (验收标准 八.8): an air consolidation's lines of one ULD and of its loose cargo on PostgreSQL: SH-A's 4 packs are on
// the PMC (unit 1, completed), SH-B's 2 loose. Through FIN, then the database's rules of fin/000028 by raw writes.
func TestAirLinesOfAULDAndTheLooseCargoOnPostgres(t *testing.T) {
	u := containerWorld(t, true)
	f := u.fixture
	b := airConsol(f, "CONSOL-AIR")
	b.LoadUnits = []phyapi.PlannedLoadUnit{{UnitNo: 1, Kind: phyapi.LoadUnitULD, TypeCode: "PMC", Status: phyapi.UnitStatusClosed, ExecutionID: "X-1",
		ExecutionState: "CLOSED"}}
	b.Houses[0].Units = []phyapi.HouseUnitLoad{{UnitNo: 1, ExecutionID: "X-1", LoadedPacks: 4, LoadedGrossWeight: kg(300), LoadedVolume: cc(1_200_000)}}
	b.Houses[1].LooseLoads = []phyapi.HouseLooseLoad{{ExecutionID: "X-T", State: "CLOSED", LoadedPacks: 2, LoadedGrossWeight: kg(100), LoadedVolume: cc(1_200_000)}}
	f.w.costBases["CONSOL-AIR"] = b
	u.must(f.module.OpenConsolCostPool(u.ctx, api.OpenConsolCostPool{CommandID: "air-pool", TenantID: f.tenant, ActorID: "fin-1", PoolID: "P-AIR",
		ConsolidationID: "CONSOL-AIR", OccurredAt: f.hours(2)}))
	air := u
	air.pool = "P-AIR"
	u.must(api.Receipt{}, air.recordIn("air-uld", "AIR_FREIGHT", api.MethodChargeable, 1, 2_400))
	_, err := f.module.RecordConsolCost(u.ctx, api.RecordConsolCost{CommandID: "air-loose", TenantID: f.tenant, ActorID: "fin-1", PoolID: "P-AIR",
		ExpectedRevision: air.revision(), ChargeCode: "AIR_FREIGHT", Method: api.MethodGrossWeight, Cost: api.ChargeSide{PartyID: "airline-mu", Amount: cny(500)},
		Reason: "the loose freight", OccurredAt: f.hours(3), Loose: true})
	u.must(api.Receipt{}, err)
	if l := air.ap.pool("P-AIR").Lines; l[0].LoadUnitNo != 1 || l[0].Loose || !l[1].Loose || !l[1].Versions[0].Loose || l[1].LoadUnitNo != 0 {
		t.Fatalf("the lines read back: %+v", l)
	}
	a := air.apportion("air-apportion", 4, nil)
	air.checkUnitLine("the PMC", a, 1, unitShare{"A", 300_000, 2_400, true, true}, unitShare{"B", 0, 0, false, false})
	air.checkUnitLine("the loose cargo", a, 2, unitShare{"A", 0, 0, false, false}, unitShare{"B", 100_000, 500, true, true})
	// 八.8 3: the PMC's line, apportioned, keeps its scope
	_, err = f.module.ReviseConsolCost(u.ctx, api.ReviseConsolCost{CommandID: "air-move", TenantID: f.tenant, ActorID: "fin-1", PoolID: "P-AIR",
		ExpectedRevision: air.revision(), LineNo: 1, ExpectedVersion: 1, Value: api.ChargeSide{Amount: cny(2_400)}, Reason: "to close the pool",
		MoveToLoadUnit: true, OccurredAt: f.hours(5)})
	u.refusedWith("the PMC's line moved to the whole consolidation", err, "keeps its scope")

	const bump = `UPDATE cargo_fin.consol_cost_pool SET revision=revision+1 WHERE tenant_id=$1 AND pool_id='%s';
`
	line := func(pool string, no int) string {
		return fmt.Sprintf(bump, pool) + fmt.Sprintf(`INSERT INTO cargo_fin.pool_cost_line (tenant_id,pool_id,line_no,charge_code,method,recorded_by,recorded_at,entered_at)
            VALUES ($1,'%s',%d,'X','PIECES','x',now(),now());
`, pool, no)
	}
	// versionTyped writes a version at nothing naming the change type given (V2.137); versionAs names the one FIN derives:
	// none for a first version, CHARGE_CANCELLATION for a release, AMOUNT_DECREASE for a revision (the lines are not at nothing)
	versionTyped := func(status, pool string, no, v int, unit, loose, change string) string {
		reason := "NULL" // a revision states one
		if v > 1 {
			reason = "'the carrier''s credit'"
		}
		return fmt.Sprintf(`INSERT INTO cargo_fin.pool_cost_version (tenant_id,pool_id,line_no,version_no,creditor_revision,currency,amount_minor,local_minor,status,
            reason,recorded_by,recorded_at,entered_at,load_unit_no,loose,change_type) VALUES ($1,'%s',%d,%d,0,'CNY',0,0,'%s',%s,'x',now(),now(),%s,%s,%s)`, pool,
			no, v, status, reason, unit, loose, change)
	}
	versionAs := func(status, pool string, no, v int, unit, loose string) string {
		change := "NULL"
		switch {
		case v > 1 && status == "RELEASED":
			change = "'CHARGE_CANCELLATION'"
		case v > 1:
			change = "'AMOUNT_DECREASE'"
		}
		return versionTyped(status, pool, no, v, unit, loose, change)
	}
	version := func(pool string, no, v int, unit, loose string) string {
		return versionAs("ACCRUED", pool, no, v, unit, loose)
	}
	for name, tc := range map[string]struct{ sql, check string }{
		"the loose cargo of a sea pool":           {line("P-K", 9) + version("P-K", 9, 1, "NULL", "true"), "pool_cost_version_loose_air"},
		"the loose cargo of a unit":               {line("P-AIR", 3) + version("P-AIR", 3, 1, "1", "true"), "pool_cost_version_loose"},
		"the apportioned PMC's line moved":        {fmt.Sprintf(bump, "P-AIR") + version("P-AIR", 1, 2, "NULL", "false"), "pool_cost_version_scope_kept"},
		"the apportioned loose line to the PMC":   {fmt.Sprintf(bump, "P-AIR") + version("P-AIR", 2, 2, "1", "false"), "pool_cost_version_scope_kept"},
		"a share of the loose line that says not": {looseShare(a.ApportionmentNo+1, "NULL"), "pool_share_in_unit_of_line"},
		// V2.137: a version names its change type (the credit note 八.8a 4 and 八.10a 3 asked for is no longer required)
		"the loose line released naming no change": {fmt.Sprintf(bump, "P-AIR") + versionTyped("RELEASED", "P-AIR", 2, 2, "NULL", "true", "NULL"),
			"cost_change_type"},
		"the PMC's line lowered as an increase": {fmt.Sprintf(bump, "P-AIR") + versionTyped("ACCRUED", "P-AIR", 1, 2, "1", "false", "'AMOUNT_INCREASE'"),
			"cost_change_type"},
		"the PMC's line lowered as a cancellation": {fmt.Sprintf(bump, "P-AIR") + versionTyped("ACCRUED", "P-AIR", 1, 2, "1", "false",
			"'CHARGE_CANCELLATION'"), "cost_change_type"},
		"the PMC's line written ahead of the version before it": {fmt.Sprintf(bump, "P-AIR") + versionTyped("ACCRUED", "P-AIR", 1, 3, "1", "false",
			"'AMOUNT_UNCHANGED'"), "cost_change_type"},
	} {
		if state, constraint := sqlState(u.rawRun(tc.sql)); state != "23514" || constraint != tc.check {
			t.Errorf("%s: state %s constraint %s, want 23514 %s", name, state, constraint, tc.check)
		}
	}
	// 八.8a 2: the PMC taken back whole and SH-A's cartons loaded loose; the carrier credits it all before its invoice:
	// released with a reason and no carrier's document (V2.137, the seventeenth decision, replacing 八.8a 4's credit note),
	// by two finance users since the PMC's line was apportioned and no cargo is left on it (the nineteenth decision, M2,
	// keeping 八.8): fin-2 asks, fin-1 confirms; the release is a CHARGE_CANCELLATION in the line's scope naming the request,
	// and the PMC's line is apportioned again at nothing, with no house, and the database takes it
	emptied := airConsol(f, "CONSOL-AIR")
	emptied.Revision = 8
	emptied.LoadUnits = []phyapi.PlannedLoadUnit{{UnitNo: 1, Kind: phyapi.LoadUnitULD, TypeCode: "PMC", Status: phyapi.UnitStatusInUse, ExecutionID: "X-1",
		ExecutionState: "LOADING"}}
	emptied.Houses[0].LooseLoads = []phyapi.HouseLooseLoad{{ExecutionID: "X-T", State: "CLOSED", LoadedPacks: 4, LoadedGrossWeight: kg(300), LoadedVolume: cc(1_200_000)}}
	emptied.Houses[0].UnitTakeBacks = []phyapi.HouseUnitTakeBack{{UnitNo: 1, ExecutionID: "X-1", Packs: 4, GrossWeight: kg(300), TakenBy: []string{"ops-1"},
		LastAt: f.hours(5)}}
	emptied.Houses[1].LooseLoads = b.Houses[1].LooseLoads
	f.w.costBases["CONSOL-AIR"] = emptied
	release := api.ReleasePoolAccrual{CommandID: "air-release", TenantID: f.tenant, ActorID: "fin-2", PoolID: "P-AIR", ExpectedRevision: air.revision(),
		LineNo: 1, ExpectedVersion: 1, Reason: "the airline did not fly the PMC", OccurredAt: f.hours(6)}
	_, err = f.module.ReleasePoolAccrual(u.ctx, release)
	u.refusedWith("the emptied PMC's line released by one person", err, "FIN_RELEASE_TO_CONFIRM")
	ask := api.RequestPoolAccrualRelease{CommandID: "air-ask", TenantID: f.tenant, ActorID: "fin-2", PoolID: "P-AIR", ExpectedRevision: air.revision(),
		LineNo: 1, ExpectedVersion: 1, Reason: "the airline did not fly the PMC", OccurredAt: f.hours(6)}
	if r := u.must(f.module.RequestPoolAccrualRelease(u.ctx, ask)); r.Version != 1 {
		t.Fatalf("the request: %+v", r)
	}
	items, err := f.module.GetConsolCostPoolPendingItems(u.ctx, api.GetConsolCostPoolPendingItems{TenantID: f.tenant, PoolID: "P-AIR"})
	if err != nil || !slices.ContainsFunc(items, func(i api.PoolPendingItem) bool { return i.Kind == api.PendingReleaseToConfirm && i.LineNo == 1 }) {
		t.Fatalf("the request is not pending: %+v %v", items, err)
	}
	confirm := api.ConfirmPoolAccrualRelease{CommandID: "air-confirm-own", TenantID: f.tenant, ActorID: "fin-2", PoolID: "P-AIR", ExpectedRevision: air.revision(),
		RequestNo: 1, OccurredAt: f.hours(6)}
	_, err = f.module.ConfirmPoolAccrualRelease(u.ctx, confirm)
	u.refusedWith("confirmed by the person who asked", err, "FIN_RELEASE_CONFIRMER")
	confirm.CommandID, confirm.ActorID = "air-confirm", "fin-1"
	if r := u.must(f.module.ConfirmPoolAccrualRelease(u.ctx, confirm)); r.Version != 2 {
		t.Fatalf("the confirmation: %+v", r)
	}
	pool := u.ap.pool("P-AIR")
	if v := pool.Lines[0].Versions; len(v) != 2 || v[1].ChangeType != api.ChangeCancellation || v[1].CreditVoucher != "" || v[1].LoadUnitNo != 1 ||
		v[1].ReleaseRequestNo != 1 || v[1].Reason != "the airline did not fly the PMC" {
		t.Fatalf("the release: %+v", v)
	}
	if r := pool.ReleaseRequests; len(r) != 1 || r[0].RequestedBy != "fin-2" || r[0].ConfirmedBy != "fin-1" || r[0].LineVersion != 1 {
		t.Fatalf("the request read back: %+v", r)
	}
	again := air.apportion("air-again", 7, []int{1})
	if len(again.Lines) != 1 || len(again.Lines[0].Shares) != 0 || again.Lines[0].Amount != cny(0) {
		t.Fatalf("the PMC's line at nothing: %+v", again.Lines)
	}
	// the database's rules of a release request (fin/000029) by raw writes; request 2 asks for the loose line's release
	ask2 := func(no int, extra string) string {
		return fmt.Sprintf(bump, "P-AIR") + fmt.Sprintf(`INSERT INTO cargo_fin.pool_cost_release_request (tenant_id,pool_id,request_no,line_no,line_version,reason,
            requested_by,requested_at,entered_at%s) VALUES ($1,'P-AIR',%d,2,1,'the carrier''s credit','w',now(),now()%s)`, map[bool]string{true: ",confirmed_by,confirmed_at,confirm_entered_at"}[extra != ""],
			no, extra)
	}
	confirm2 := func(by string) string {
		return fmt.Sprintf(`;
UPDATE cargo_fin.pool_cost_release_request SET confirmed_by='%s',confirmed_at=now(),confirm_entered_at=now() WHERE tenant_id=$1 AND pool_id='P-AIR' AND request_no=2`, by)
	}
	releaseOf := func(by string) string {
		return fmt.Sprintf(`;
INSERT INTO cargo_fin.pool_cost_version (tenant_id,pool_id,line_no,version_no,creditor_party_id,creditor_revision,currency,amount_minor,local_minor,status,
            reason,recorded_by,recorded_at,entered_at,load_unit_no,loose,change_type,release_request_no) SELECT $1,'P-AIR',2,2,v.creditor_party_id,v.creditor_revision,
            'CNY',0,0,'RELEASED','the carrier''s credit','%s',now(),now(),NULL,true,'CHARGE_CANCELLATION',2 FROM cargo_fin.pool_cost_version v
            WHERE v.tenant_id=$1 AND v.pool_id='P-AIR' AND v.line_no=2 AND v.version_no=1`, by)
	}
	for name, tc := range map[string]struct{ sql, state, check string }{
		"a request confirmed by the person who asked": {ask2(2, "") + confirm2("w"), "23514", "pool_release_request_another"},
		"a request out of turn":                       {ask2(5, ""), "23514", "pool_release_request_order"},
		"a request written confirmed":                 {ask2(2, ",'x',now(),now()"), "23514", "pool_release_request_order"},
		"a confirmed request confirmed again": {`UPDATE cargo_fin.pool_cost_release_request SET confirmed_by='z' WHERE tenant_id=$1 AND pool_id='P-AIR'
            AND request_no=1`, "23001", "pool_release_request_confirmed_once"},
		"a request's reason rewritten": {`UPDATE cargo_fin.pool_cost_release_request SET reason='another' WHERE tenant_id=$1 AND pool_id='P-AIR'
            AND request_no=1`, "42501", ""},
		"a request removed":                   {`DELETE FROM cargo_fin.pool_cost_release_request WHERE tenant_id=$1`, "42501", ""},
		"a request confirmed with no release": {ask2(2, "") + confirm2("x"), "23514", "pool_release_request_answered"},
		"a release naming an open request":    {ask2(2, "") + releaseOf("x"), "23514", "pool_release_request_answered"},
		"a release by another than the confirmer": {ask2(2, "") + confirm2("y") + releaseOf("x"), "23514",
			"pool_release_request_answered"},
		"a request answered twice": {fmt.Sprintf(bump, "P-AIR") + `INSERT INTO cargo_fin.pool_cost_version (tenant_id,pool_id,line_no,version_no,creditor_revision,
            currency,amount_minor,local_minor,status,reason,recorded_by,recorded_at,entered_at,load_unit_no,loose,change_type,release_request_no) VALUES ($1,'P-AIR',2,2,0,
            'CNY',0,0,'RELEASED','the airline did not fly the PMC','fin-1',now(),now(),NULL,true,'CHARGE_CANCELLATION',1)`, "23505",
			"pool_cost_version_release_request_once"},
	} {
		if state, constraint := sqlState(u.rawRun(tc.sql)); state != tc.state || constraint != tc.check {
			t.Errorf("%s: state %s constraint %s, want %s %s", name, state, constraint, tc.state, tc.check)
		}
	}
	// the control: the loose line's release asked for by w, confirmed by x and written by x as FIN writes it is taken
	if err := u.rawRun(ask2(2, "") + confirm2("x") + releaseOf("x")); err != nil {
		t.Fatalf("a release as FIN writes it: %v", err)
	}
}

// looseShare is an apportionment of P-AIR's loose line (line 2, version 1) with SH-B's share saying in as given.
func looseShare(no int, in string) string {
	return fmt.Sprintf(`UPDATE cargo_fin.consol_cost_pool SET revision=revision+1 WHERE tenant_id=$1 AND pool_id='P-AIR';
INSERT INTO cargo_fin.pool_apportionment (tenant_id,pool_id,apportionment_no,basis_revision,stage,made_by,made_at,entered_at)
            VALUES ($1,'P-AIR',%[1]d,7,'ACTUAL','x',now(),now());
INSERT INTO cargo_fin.pool_apportionment_line (tenant_id,pool_id,apportionment_no,line_no,line_version,method,amount_minor,local_minor)
            VALUES ($1,'P-AIR',%[1]d,2,1,'GROSS_WEIGHT',50000,50000);
INSERT INTO cargo_fin.pool_apportionment_share (tenant_id,pool_id,apportionment_no,line_no,share_no,shipment_id,job_id,used,quantity,unit,amount_minor,
            local_minor,in_unit) VALUES ($1,'P-AIR',%[1]d,2,1,'SH-B','JOB-B',true,100000,'GRM',50000,50000,%[2]s)`, no, in)
}
