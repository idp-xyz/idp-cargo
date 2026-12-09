//go:build integration

package integration

import (
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-cargo/internal/contexts/fin/api"
)

// V2.137, the owner's control 3 (answer to Q2, 验收标准_阶段5收尾_低项.md 二): the carrier's final invoice below the
// accrual closes it as an ACCRUAL_TO_ACTUAL_ADJUSTMENT naming the invoice and its line, and the lower cost reaches the
// line's bearers by the line's rules, the house that left the consolidation still one of them.
//
// The line is CNY 1,000.00 over SH-A, SH-B and SH-C (300,000 : 200,000 : 150,000 grams); SH-C leaves and its share is
// stated as its loss, CNY 230.77; the carrier's final invoice is CNY 900.00, and the line is previewed again with nothing
// stated. F9 (the tenant's setting for an attribution whose line's cost changed) decides SH-C's part of the difference:
// KEEP_RATIO scales its loss to 207.69 (SH-C bears its part of the CNY 100.00 less), KEEP_AMOUNT (the default) keeps
// 230.77 (SH-A and SH-B take the whole difference), RECONFIRM asks a person to state it again.
func TestAFinalInvoiceBelowTheAccrualReachesTheBearersTheLineHadOnPostgres(t *testing.T) {
	for _, c := range []struct {
		f9      string
		refusal string
		loss    int64
		ratio   bool
		houses  [2]int64 // SH-A and SH-B, the remainder on 300,000 : 200,000
	}{
		{"KEEP_RATIO", "", 20_769, true, [2]int64{41_539, 27_692}},
		{"KEEP_AMOUNT", "", 23_077, false, [2]int64{40_154, 26_769}},
		{"RECONFIRM", "FIN_ATTRIBUTION_RECONFIRM", 0, false, [2]int64{}},
	} {
		u := formerWorld(t)
		u.configure(time0, le("fin.F9", c.f9))
		u.depart()
		u.attribute("attribute-1", 6, statementOf("C", 23_077, 0, ""))
		u.must(u.module.RecordCreditorInvoice(u.ctx, api.RecordCreditorInvoice{CommandID: "invoice", TenantID: u.tenant, ActorID: "ap-1", InvoiceID: "CI-X",
			LegalEntityID: "LE", CreditorPartyID: "airline-mu", SupplierInvoiceNo: "X-1", InvoiceDate: u.hours(7).Format(time.DateOnly), Currency: "CNY",
			Lines: []api.CreditorInvoiceLine{{ChargeCode: "AIR_FREIGHT", Amount: 90_000}}, OccurredAt: u.hours(7)}))
		u.must(u.module.MatchCreditorInvoice(u.ctx, u.match("CI-X", "ap-1", 7, onPool(u.pool, 1, 1, 90_000, true))))
		line := u.ap.pool(u.pool).Lines[0]
		want := api.AccrualAdjustment{Type: api.ChangeAccrualToActual, InvoiceID: "CI-X", InvoiceLineNo: 1, Variance: cny(-10_000), VarianceLocal: cny(-10_000)}
		if line.Adjustment == nil || *line.Adjustment != want || line.Cost != cny(90_000) || line.Status != api.StatusMatched {
			t.Fatalf("%s: the line closed by the final invoice: %+v (adjustment %+v)", c.f9, line, line.Adjustment)
		}
		if c.refusal != "" {
			_, err := u.module.PreviewConsolCostApportionment(u.ctx, u.attributeCmd("again", "ops-2", 8))
			u.refusedWith(c.f9, err, c.refusal)
			for _, part := range []string{"house SH-C", "line 1", "CNY 1,000.00", "CNY 900.00"} {
				if !strings.Contains(err.Error(), part) {
					t.Fatalf("%s: the refusal does not say %q: %v", c.f9, part, err)
				}
			}
			continue
		}
		if _, err := u.attributeBy("again", "ops-2", "fin-2", 8); err != nil {
			t.Fatalf("%s: %v", c.f9, err)
		}
		a := u.lastApportionment()
		la := lineOf(a, 1)
		x := la.Attributions[0]
		if x.ShipmentID != "SH-C" || !x.Carried || x.ByRatio != c.ratio || x.Loss.Minor != c.loss || x.Exception.Minor != 0 || la.Amount.Minor != 90_000 ||
			u.shareOf(a, "SH-A") != c.houses[0] || u.shareOf(a, "SH-B") != c.houses[1] {
			t.Fatalf("%s: %+v", c.f9, a)
		}
		conservedLine(t, c.f9, la)
		// SH-C's job bears its loss, the departed house still a bearer of the line
		if j := u.jobProfit("JOB-C"); j.ReroutingLoss.Minor != c.loss {
			t.Fatalf("%s: the profit of JOB-C: %+v", c.f9, j)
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
