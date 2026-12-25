//go:build integration

package integration

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"go.idp.xyz/idp-cargo/internal/contexts/fin/api"
)

// payables lays the ground of the lists' test in a tenant of its own, under the same ids in each: creditorWorld, MU's
// freight invoiced in two (CI-MU-1 paid in part, CI-MU-2 beyond the threshold), the trucker's invoice disputed and one
// recorded by mistake cancelled; P-2 on CONSOL-2 with a line never apportioned and one released.
func payables(t *testing.T) ap {
	t.Helper()
	a := creditorWorld(t)
	m, ctx := a.module, a.ctx
	a.must(m.RecordCreditorInvoice(ctx, a.record("CI-MU-1", "airline-mu", "MU-0001", 3, "USD", line("AIR_FREIGHT", 60_000))))
	a.must(m.MatchCreditorInvoice(ctx, a.match("CI-MU-1", "ap-1", 4, onPool("P-1", 1, 1, 60_000, false))))
	a.must(m.RecordCreditorInvoice(ctx, a.record("CI-MU-2", "airline-mu", "MU-0002", 5, "USD", line("AIR_FREIGHT", 45_000))))
	a.must(m.MatchCreditorInvoice(ctx, a.match("CI-MU-2", "ap-1", 5, onPool("P-1", 1, 1, 45_000, true))))
	a.must(m.RecordCreditorInvoice(ctx, a.record("CI-TR-1", "trucker", "TR-88", 6, "CNY", line("PICKUP", 150_000))))
	a.must(m.DisputeCreditorInvoice(ctx, api.DisputeCreditorInvoice{CommandID: "dispute", TenantID: a.tenant, ActorID: "ap-1", InvoiceID: "CI-TR-1",
		ExpectedRevision: 1, Reason: "the pickup was not asked for", OccurredAt: a.hours(7)}))
	a.must(m.RecordCreditorInvoice(ctx, a.record("CI-X", "trucker", "TR-89", 6, "CNY", line("DELIVERY", 1))))
	a.must(m.CancelCreditorInvoice(ctx, api.CancelCreditorInvoice{CommandID: "cancel", TenantID: a.tenant, ActorID: "ap-1", InvoiceID: "CI-X",
		ExpectedRevision: 1, Reason: "keyed twice", OccurredAt: a.hours(7), Kind: api.CancelDataCorrection}))
	a.must(m.RecordCreditorPayment(ctx, a.pay("PAY-1", "airline-mu", "MT103-1", 8, usd(50_000))))
	a.must(m.AllocateCreditorPayment(ctx, a.allocate("PAY-1", 8, paying("CI-MU-1", usd(20_000)))))
	more := a.allocate("PAY-1", 9, paying("CI-MU-1", usd(5_000)))
	more.CommandID = "allocate-more"
	a.must(m.AllocateCreditorPayment(ctx, more))
	a.must(m.ReverseCreditorPaymentAllocation(ctx, api.ReverseCreditorPaymentAllocation{CommandID: "reverse", TenantID: a.tenant, ActorID: "ap-1", PaymentID: "PAY-1",
		ExpectedRevision: 3, AllocationNo: 2, Reason: "for another invoice", Date: a.day(9), OccurredAt: a.hours(9)}))
	a.must(m.OpenConsolCostPool(ctx, api.OpenConsolCostPool{CommandID: "pool-2", TenantID: a.tenant, ActorID: "fin-1", PoolID: "P-2", ConsolidationID: "CONSOL-2",
		OccurredAt: a.hours(3)}))
	for i, amount := range []int64{70_000, 9_000} {
		a.must(m.RecordConsolCost(ctx, api.RecordConsolCost{CommandID: fmt.Sprint("cost-", i), TenantID: a.tenant, ActorID: "fin-1", PoolID: "P-2", ExpectedRevision: int64(i + 1),
			ChargeCode: "CFS_HANDLING", Method: api.MethodPieces, Cost: api.ChargeSide{PartyID: "trucker", Amount: cny(amount)}, Reason: "CFS tariff", OccurredAt: a.hours(3)}))
	}
	a.must(m.ReleasePoolAccrual(ctx, api.ReleasePoolAccrual{CommandID: "release", TenantID: a.tenant, ActorID: "fin-1", PoolID: "P-2", ExpectedRevision: 3, LineNo: 2,
		ExpectedVersion: 1, Reason: "not charged", OccurredAt: a.hours(4)}))
	return a
}

// V2.191 (验收标准_阶段11_界面.md 二十二 1): the tenant's creditor invoices and cost pools, the latest first, a page at a
// time, each with what the invoice and the pool themselves say; another tenant under the same ids is not counted.
func TestThePayableListsOnPostgres(t *testing.T) {
	other := payables(t)
	a := payables(t)
	ctx := a.ctx
	invoices := func(q api.ListCreditorInvoiceSummaries) (string, api.CreditorInvoiceList) {
		t.Helper()
		q.TenantID = a.tenant
		page, err := a.module.ListCreditorInvoiceSummaries(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, x := range page.Items {
			ids = append(ids, fmt.Sprintf("%s:%d", x.InvoiceID, x.Open.Minor))
		}
		return strings.Join(ids, " "), page
	}
	const all = "CI-X:0 CI-TR-1:150000 CI-MU-2:45000 CI-MU-1:40000" // CI-X and CI-TR-1 at one time: by their ids
	for name, c := range map[string]struct {
		q    api.ListCreditorInvoiceSummaries
		want string
	}{
		"all":               {api.ListCreditorInvoiceSummaries{}, all},
		"of a creditor":     {api.ListCreditorInvoiceSummaries{CreditorPartyID: "airline-mu"}, "CI-MU-2:45000 CI-MU-1:40000"},
		"of a legal entity": {api.ListCreditorInvoiceSummaries{LegalEntityID: "LE"}, all},
		"of another":        {api.ListCreditorInvoiceSummaries{LegalEntityID: "LE-2"}, ""},
		"matched":           {api.ListCreditorInvoiceSummaries{State: api.CreditorMatched}, "CI-MU-2:45000 CI-MU-1:40000"},
		"disputed":          {api.ListCreditorInvoiceSummaries{State: api.CreditorDisputed}, "CI-TR-1:150000"},
		"awaiting approval": {api.ListCreditorInvoiceSummaries{AwaitingApproval: true}, "CI-MU-2:45000"},
		"to pay":            {api.ListCreditorInvoiceSummaries{Open: true}, "CI-TR-1:150000 CI-MU-2:45000 CI-MU-1:40000"},
		"after the second":  {api.ListCreditorInvoiceSummaries{After: "CI-TR-1"}, "CI-MU-2:45000 CI-MU-1:40000"},
	} {
		if got, _ := invoices(c.q); got != c.want {
			t.Errorf("the invoices, %s: %q, want %q", name, got, c.want)
		}
	}
	_, page := invoices(api.ListCreditorInvoiceSummaries{CreditorPartyID: "airline-mu", Limit: 1})
	if page.Next != "CI-MU-2" || !reflect.DeepEqual(page.Items[0], api.CreditorInvoiceSummary{InvoiceID: "CI-MU-2", LegalEntityID: "LE", CreditorPartyID: "airline-mu",
		SupplierInvoiceNo: "MU-0002", InvoiceDate: a.day(5), Total: usd(45_000), Open: usd(45_000), State: api.CreditorMatched, AwaitingApproval: true,
		RecordedAt: a.hours(5), Revision: 2}) {
		t.Errorf("the first invoice's page: %+v", page)
	}
	// each as the invoice itself says
	_, page = invoices(api.ListCreditorInvoiceSummaries{})
	for _, x := range page.Items {
		if v := a.invoice(x.InvoiceID); v.Open != x.Open || v.Total != x.Total || v.State != x.State || v.AwaitingApproval != x.AwaitingApproval || v.Revision != x.Revision {
			t.Errorf("%s: the list says %+v, the invoice open %v, %s, awaiting %v, revision %d", x.InvoiceID, x, v.Open, v.State, v.AwaitingApproval, v.Revision)
		}
	}
	// a disputed invoice's variance waits for the dispute, not for an approval
	a.must(a.module.DisputeCreditorInvoice(ctx, api.DisputeCreditorInvoice{CommandID: "dispute-2", TenantID: a.tenant, ActorID: "ap-1", InvoiceID: "CI-MU-2",
		ExpectedRevision: 2, Reason: "the weight is wrong", OccurredAt: a.hours(10)}))
	if got, _ := invoices(api.ListCreditorInvoiceSummaries{AwaitingApproval: true}); got != "" {
		t.Errorf("awaiting approval while disputed: %q", got)
	}

	pools := func(q api.ListConsolCostPoolSummaries) (string, api.ConsolCostPoolList) {
		t.Helper()
		q.TenantID = a.tenant
		page, err := a.module.ListConsolCostPoolSummaries(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, x := range page.Items {
			ids = append(ids, fmt.Sprintf("%s:%d/%d/%d", x.PoolID, x.Lines, x.LinesAccrued, x.LinesNotApportioned))
		}
		return strings.Join(ids, " "), page
	}
	// P-1's freight is matched final and its handling accrued, both apportioned; P-2's first line neither
	for name, c := range map[string]struct {
		q    api.ListConsolCostPoolSummaries
		want string
	}{
		"all":                {api.ListConsolCostPoolSummaries{}, "P-2:2/1/1 P-1:2/1/0"},
		"of a consolidation": {api.ListConsolCostPoolSummaries{ConsolidationID: "CONSOL-1"}, "P-1:2/1/0"},
		"of a legal entity":  {api.ListConsolCostPoolSummaries{LegalEntityID: "LE-2"}, ""},
		"air":                {api.ListConsolCostPoolSummaries{Mode: "AIR", State: api.PoolOpen}, "P-2:2/1/1 P-1:2/1/0"},
		"sea":                {api.ListConsolCostPoolSummaries{Mode: "SEA_LCL"}, ""},
		"closed":             {api.ListConsolCostPoolSummaries{State: api.PoolClosed}, ""},
		"not apportioned":    {api.ListConsolCostPoolSummaries{Unapportioned: true}, "P-2:2/1/1"},
		"after the first":    {api.ListConsolCostPoolSummaries{After: "P-2"}, "P-1:2/1/0"},
	} {
		if got, _ := pools(c.q); got != c.want {
			t.Errorf("the pools, %s: %q, want %q", name, got, c.want)
		}
	}
	if _, page := pools(api.ListConsolCostPoolSummaries{ConsolidationID: "CONSOL-1", Limit: 1}); page.Next != "" || !reflect.DeepEqual(page.Items[0], api.ConsolCostPoolSummary{
		PoolID: "P-1", ConsolidationID: "CONSOL-1", LegalEntityID: "LE", Mode: "AIR", FunctionalCurrency: "CNY", State: api.PoolOpen, OpenedAt: a.hours(2), Lines: 2, LinesAccrued: 1,
		LastApportionment: 1, Revision: a.pool("P-1").Revision}) {
		t.Errorf("P-1's row: %+v", page.Items[0])
	}

	// refusals
	if _, err := a.module.ListCreditorInvoiceSummaries(ctx, api.ListCreditorInvoiceSummaries{TenantID: a.tenant, State: "PAID"}); !errors.Is(err, api.ErrRejected) {
		t.Errorf("an invoice state unknown: %v", err)
	}
	if _, err := a.module.ListConsolCostPoolSummaries(ctx, api.ListConsolCostPoolSummaries{TenantID: a.tenant, Mode: "SEA_FCL"}); !errors.Is(err, api.ErrRejected) {
		t.Errorf("a mode unknown: %v", err)
	}
	if _, err := a.module.ListConsolCostPoolSummaries(ctx, api.ListConsolCostPoolSummaries{TenantID: a.tenant, Limit: 201}); !errors.Is(err, api.ErrRejected) {
		t.Errorf("a page of 201: %v", err)
	}
	if page, err := other.module.ListCreditorInvoiceSummaries(ctx, api.ListCreditorInvoiceSummaries{TenantID: other.tenant, AwaitingApproval: true}); err != nil || len(page.Items) != 1 {
		t.Errorf("the other tenant's CI-MU-2 still awaits: %+v %v", page, err)
	}

	// an id taken is told from a consolidation with a pool already, and from another conflict (二十二 4)
	taken := api.OpenConsolCostPool{CommandID: "taken", TenantID: a.tenant, ActorID: "fin-1", PoolID: "P-3", ConsolidationID: "CONSOL-1", OccurredAt: a.hours(11)}
	if _, err := a.module.OpenConsolCostPool(ctx, taken); !errors.Is(err, api.ErrConflict) || !strings.Contains(err.Error(), "FIN_POOL_OPENED") || !strings.Contains(err.Error(), "CONSOL-1") {
		t.Errorf("a second pool of the consolidation: %v", err)
	}
	a.w.costBases["CONSOL-3"] = airConsol(a.fixture, "CONSOL-3")
	taken.CommandID, taken.PoolID, taken.ConsolidationID = "taken-2", "P-1", "CONSOL-3"
	if _, err := a.module.OpenConsolCostPool(ctx, taken); !errors.Is(err, api.ErrConflict) || !strings.Contains(err.Error(), "FIN_POOL_EXISTS") {
		t.Errorf("the pool id of another: %v", err)
	}
	if _, err := a.module.RecordCreditorInvoice(ctx, func() api.RecordCreditorInvoice {
		r := a.record("CI-MU-1", "trucker", "TR-90", 11, "CNY", line("DELIVERY", 1))
		r.CommandID = "taken-3"
		return r
	}()); !errors.Is(err, api.ErrConflict) || !strings.Contains(err.Error(), "FIN_INVOICE_EXISTS") {
		t.Errorf("the invoice id of another: %v", err)
	}
}
