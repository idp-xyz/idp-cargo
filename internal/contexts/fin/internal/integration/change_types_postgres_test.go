//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/fin/api"
	fin "go.idp.xyz/idp-cargo/internal/contexts/fin/internal/domain"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// V2.137, the owner's control 3 (answer to Q2, 验收标准_阶段5收尾_低项.md 二; the nineteenth decision, M1, 五): the
// carrier's final invoice closes the accrual as an ACCRUAL_TO_ACTUAL_ADJUSTMENT naming the invoice and its line, and the
// difference reaches the line's bearers by their ratio, the house that left the consolidation still one of them, whatever
// F9 says; F9 governs only a change a person made by hand.
//
// The line is CNY 1,000.00 over SH-A, SH-B and SH-C (300,000 : 200,000 : 150,000 grams); SH-C leaves and its share is
// stated as its loss, CNY 230.77; the line is previewed again with nothing stated once the carrier's final invoice closed
// it.
//   - The final invoice is CNY 900.00: SH-C's loss is 207.69 under every F9 (the CNY 100.00 less by the ratio).
//   - The line is revised by hand to CNY 1,200.00 first, and the final invoice is CNY 1,080.00: F9 takes the change by
//     hand (KEEP_AMOUNT keeps 230.77 at 1,200.00, KEEP_RATIO scales it to the cost, RECONFIRM asks for it again) and the
//     ratio the rest: KEEP_AMOUNT 230.77 x 1,080 / 1,200 = 207.69, KEEP_RATIO 230.77 x 1,080 / 1,000 = 249.23.
func TestAFinalInvoiceReachesTheBearersTheLineHadByItsRatioOnPostgres(t *testing.T) {
	for _, c := range []struct {
		name, f9         string
		revised, invoice int64 // the line revised by hand first (0: not), and the carrier's final invoice
		refusal          string
		loss             int64
		houses           [2]int64 // SH-A and SH-B, the remainder on 300,000 : 200,000
	}{
		{"KEEP_RATIO", "KEEP_RATIO", 0, 90_000, "", 20_769, [2]int64{41_539, 27_692}},
		{"KEEP_AMOUNT", "KEEP_AMOUNT", 0, 90_000, "", 20_769, [2]int64{41_539, 27_692}},
		{"RECONFIRM", "RECONFIRM", 0, 90_000, "", 20_769, [2]int64{41_539, 27_692}},
		{"KEEP_AMOUNT, revised by hand", "KEEP_AMOUNT", 120_000, 108_000, "", 20_769, [2]int64{52_339, 34_892}},
		{"KEEP_RATIO, revised by hand", "KEEP_RATIO", 120_000, 108_000, "", 24_923, [2]int64{49_846, 33_231}},
		{"RECONFIRM, revised by hand", "RECONFIRM", 120_000, 108_000, "FIN_ATTRIBUTION_RECONFIRM", 0, [2]int64{}},
	} {
		u := formerWorld(t)
		u.configure(time0, le("fin.F9", c.f9))
		u.depart()
		u.attribute("attribute-1", 6, statementOf("C", 23_077, 0, ""))
		accrual := int64(100_000)
		if c.revised > 0 {
			u.reviseLine("revise-1", 1, c.revised, 6)
			accrual = c.revised
		}
		u.must(u.module.RecordCreditorInvoice(u.ctx, api.RecordCreditorInvoice{CommandID: "invoice", TenantID: u.tenant, ActorID: "ap-1", InvoiceID: "CI-X",
			LegalEntityID: "LE", CreditorPartyID: "airline-mu", SupplierInvoiceNo: "X-1", InvoiceDate: u.hours(7).Format(time.DateOnly), Currency: "CNY",
			Lines: []api.CreditorInvoiceLine{{ChargeCode: "AIR_FREIGHT", Amount: c.invoice}}, OccurredAt: u.hours(7)}))
		u.must(u.module.MatchCreditorInvoice(u.ctx, u.match("CI-X", "ap-1", 7, onPool(u.pool, 1, 1, c.invoice, true))))
		line := u.ap.pool(u.pool).Lines[0]
		want := api.AccrualAdjustment{Type: api.ChangeAccrualToActual, InvoiceID: "CI-X", InvoiceLineNo: 1, Variance: cny(c.invoice - accrual),
			VarianceLocal: cny(c.invoice - accrual)}
		if line.Adjustment == nil || *line.Adjustment != want || line.Cost != cny(c.invoice) || line.Status != api.StatusMatched {
			t.Fatalf("%s: the line closed by the final invoice: %+v (adjustment %+v)", c.name, line, line.Adjustment)
		}
		if c.refusal != "" {
			_, err := u.module.PreviewConsolCostApportionment(u.ctx, u.attributeCmd("again", "ops-2", 8))
			u.refusedWith(c.name, err, c.refusal)
			for _, part := range []string{"house SH-C", "line 1", "CNY 1,000.00", "CNY 1,200.00"} {
				if !strings.Contains(err.Error(), part) {
					t.Fatalf("%s: the refusal does not say %q: %v", c.name, part, err)
				}
			}
			continue
		}
		if _, err := u.attributeBy("again", "ops-2", "fin-2", 8); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		a := u.lastApportionment()
		la := lineOf(a, 1)
		x := la.Attributions[0]
		if x.ShipmentID != "SH-C" || !x.Carried || !x.ByRatio || x.Loss.Minor != c.loss || x.Exception.Minor != 0 || la.Amount.Minor != c.invoice ||
			u.shareOf(a, "SH-A") != c.houses[0] || u.shareOf(a, "SH-B") != c.houses[1] {
			t.Fatalf("%s: %+v", c.name, a)
		}
		conservedLine(t, c.name, la)
		// SH-C's job bears its loss, the departed house still a bearer of the line
		if j := u.jobProfit("JOB-C"); j.ReroutingLoss.Minor != c.loss {
			t.Fatalf("%s: the profit of JOB-C: %+v", c.name, j)
		}
		// apportioned once more with nothing changed, the rescale is not taken twice
		if _, err := u.attributeBy("once-more", "ops-2", "fin-2", 9); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if x := lineOf(u.lastApportionment(), 1).Attributions[0]; x.Loss.Minor != c.loss {
			t.Fatalf("%s: rescaled again: %+v", c.name, x)
		}
	}
}

// V2.137: the change types through the commands and the views. A pool line raised, corrected as our own entry error
// (DataCorrection), lowered after its apportionment with a reason alone (no carrier's document before the carrier's
// invoice) and released; a job's cost side corrected as our own entry error; a data correction is not stated on a sell
// side.
func TestTheChangeTypesThroughTheCommandsOnPostgres(t *testing.T) {
	u := newUsedWorld(t)
	u.record("cost-1", "AIR_FREIGHT", api.MethodChargeable, 100_000)
	u.apportion("apportion-1", 4, []int{1})
	u.reviseLine("raise", 1, 120_000, 5)
	u.must(u.module.ReviseConsolCost(u.ctx, api.ReviseConsolCost{CommandID: "correct", TenantID: u.tenant, ActorID: "fin-1", PoolID: u.pool,
		ExpectedRevision: u.revision(), LineNo: 1, ExpectedVersion: 2, Value: api.ChargeSide{Amount: cny(102_000)}, Reason: "keyed 120,000 for 102,000",
		DataCorrection: true, OccurredAt: u.hours(5)}))
	u.reviseLine("lower", 3, 95_000, 6)
	u.must(u.module.ReleasePoolAccrual(u.ctx, api.ReleasePoolAccrual{CommandID: "release", TenantID: u.tenant, ActorID: "fin-2", PoolID: u.pool,
		ExpectedRevision: u.revision(), LineNo: 1, ExpectedVersion: 4, Reason: "the carrier waived it", OccurredAt: u.hours(7)}))
	versions := u.ap.pool(u.pool).Lines[0].Versions
	for i, want := range []string{"", api.ChangeAmountIncrease, api.ChangeDataCorrection, api.ChangeAmountDecrease, api.ChangeCancellation} {
		if versions[i].ChangeType != want {
			t.Fatalf("pool line version %d: %q, want %q (%+v)", i+1, versions[i].ChangeType, want, versions)
		}
	}
	u.must(u.module.RecordChargeLine(u.ctx, api.RecordChargeLine{CommandID: "line-truck", TenantID: u.tenant, ActorID: "fin-1", JobID: "JOB-A",
		ExpectedRevision: u.ap.job("JOB-A").Revision, ChargeCode: "TRUCKING", Description: "pickup", Cost: &api.ChargeSide{PartyID: "trucker", Amount: cny(60_000)},
		Reason: "pickup booked", OccurredAt: u.hours(5)}))
	no := len(u.ap.job("JOB-A").Lines)
	revise := api.ReviseChargeSide{CommandID: "correct-truck", TenantID: u.tenant, ActorID: "fin-1", JobID: "JOB-A", ExpectedRevision: u.ap.job("JOB-A").Revision,
		LineNo: no, Side: api.SideCost, ExpectedSideVersion: 1, Value: api.ChargeSide{PartyID: "trucker", Amount: cny(6_000)}, Reason: "keyed 60,000 for 6,000",
		DataCorrection: true, OccurredAt: u.hours(6)}
	u.must(u.module.ReviseChargeSide(u.ctx, revise))
	if c := u.ap.job("JOB-A").Lines[no-1].Cost; len(c) != 2 || c[0].ChangeType != "" || c[1].ChangeType != api.ChangeDataCorrection {
		t.Fatalf("the trucking cost: %+v", c)
	}
	sell := api.ReviseChargeSide{CommandID: "correct-sell", TenantID: u.tenant, ActorID: "fin-1", JobID: "JOB-A", ExpectedRevision: u.ap.job("JOB-A").Revision,
		LineNo: 1, Side: api.SideSell, ExpectedSideVersion: 0, Value: party(api.ChargeSide{Amount: cny(1)}), Reason: "x", DataCorrection: true,
		OccurredAt: u.hours(6)}
	_, err := u.module.ReviseChargeSide(u.ctx, sell)
	u.refusedWith("a data correction stated on a sell side", err, "cost side")
}

// V2.139 (验收标准_阶段5收尾_状况组合.md 三 7; the owner, 2026-12-10): FIN's derivation of a cost version's change type and
// the database's (cost_change_type) agree. From a line at CNY 1,000.00, each candidate next version is offered with every
// change type (and none) in a transaction rolled back: the database takes exactly the types FIN would name it by (the
// derived one, or DATA_CORRECTION stated by a person, except on a release).
func TestTheDomainAndTheDatabaseAgreeOnChangeTypes(t *testing.T) {
	u := newUsedWorld(t)
	u.record("cost-1", "AIR_FREIGHT", api.MethodChargeable, 100_000)
	prev := kernel.Money{Currency: "CNY", Minor: 100_000}
	types := []string{"", fin.ChangeAmountIncrease, fin.ChangeAmountDecrease, fin.ChangeAmountUnchanged, fin.ChangeCurrency, fin.ChangeDataCorrection,
		fin.ChangeCancellation}
	errRollback := errors.New("rolled back")
	taken := 0
	for _, c := range []struct {
		next     kernel.Money
		released bool
	}{
		{kernel.Money{Currency: "CNY", Minor: 120_000}, false},
		{kernel.Money{Currency: "CNY", Minor: 90_000}, false},
		{kernel.Money{Currency: "CNY", Minor: 100_000}, false},
		{kernel.Money{Currency: "USD", Minor: 14_000}, false},
		{kernel.Money{Currency: "USD", Minor: 100_000}, false},
		{kernel.Money{Currency: "CNY", Minor: 0}, true},
	} {
		domainTakes := map[string]bool{fin.ChangeTypeOf(prev, c.next, c.released, false): true}
		if !c.released {
			domainTakes[fin.ChangeTypeOf(prev, c.next, false, true)] = true
		}
		status := "ACCRUED"
		if c.released {
			status = "RELEASED"
		}
		for _, ty := range types {
			change := "NULL"
			if ty != "" {
				change = "'" + ty + "'"
			}
			var inner error
			err := u.fixture.within(t, func(ctx context.Context, e bentopg.Executor) error {
				_, inner = e.Exec(ctx, fmt.Sprintf(`INSERT INTO cargo_fin.pool_cost_version (tenant_id,pool_id,line_no,version_no,creditor_revision,currency,
                    amount_minor,local_minor,status,reason,recorded_by,recorded_at,entered_at,change_type) VALUES ($1,'%s',1,2,0,'%s',%d,%d,'%s','x','x',now(),
                    now(),%s)`, u.pool, c.next.Currency, c.next.Minor, c.next.Minor, status, change), u.tenant)
				return errRollback
			})
			if !errors.Is(err, errRollback) && inner == nil {
				t.Fatalf("%v %s: %v", c.next, ty, err)
			}
			dbTakes := inner == nil
			if dbTakes {
				taken++
			}
			if inner != nil {
				if state, constraint := sqlState(inner); state != "23514" || constraint != "cost_change_type" {
					t.Fatalf("%v %s: refused for another rule: %v", c.next, ty, inner)
				}
			}
			if dbTakes != domainTakes[ty] {
				t.Errorf("%v (released %v) named %q: the database takes it %v, FIN %v", c.next, c.released, ty, dbTakes, domainTakes[ty])
			}
		}
	}
	if taken != 11 { // each revision its derived type or DATA_CORRECTION, the release only CHARGE_CANCELLATION
		t.Fatalf("the database took %d versions, want 11", taken)
	}
}
