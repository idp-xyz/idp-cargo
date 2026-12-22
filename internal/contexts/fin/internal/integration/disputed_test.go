//go:build integration

package integration

import (
	"errors"
	"testing"

	"go.idp.xyz/idp-cargo/internal/contexts/fin/api"
)

// 验收标准_阶段8 十二 1 (V2.164): the creditor invoices in dispute with a match to a shipment's jobs or to a
// consolidation's pools, which tracking opens its cost dispute cases of; resolved, none.
func TestDisputedInvoicesOfAShipmentAndAConsolidation(t *testing.T) {
	a := creditorWorld(t)
	ctx, f := a.ctx, a.fixture
	a.must(f.module.RecordCreditorInvoice(ctx, a.record("CI-TR", "trucker", "TR-9", 3, "CNY", line("PICKUP", 150_000), line("CFS_HANDLING", 50_000))))
	a.must(f.module.MatchCreditorInvoice(ctx, a.match("CI-TR", "ap-1", 3, onJob("JOB-A", 1, 1, 150_000, true), onPool("P-1", 2, 2, 50_000, true))))
	disputed := func(q api.ListDisputedCreditorInvoices) []api.DisputedInvoice {
		t.Helper()
		q.TenantID = f.tenant
		out, err := f.module.ListDisputedCreditorInvoices(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := disputed(api.ListDisputedCreditorInvoices{ShipmentID: "SH-A"}); len(got) != 0 {
		t.Fatalf("none in dispute: %+v", got)
	}
	a.must(f.module.DisputeCreditorInvoice(ctx, api.DisputeCreditorInvoice{CommandID: "dispute-tr", TenantID: f.tenant, ActorID: "ap-1", InvoiceID: "CI-TR",
		ExpectedRevision: a.invoice("CI-TR").Revision, Reason: "waiting time not agreed", OccurredAt: a.hours(4)}))
	for name, q := range map[string]api.ListDisputedCreditorInvoices{"its job's shipment": {ShipmentID: "SH-A"}, "its pool's consolidation": {ConsolidationID: "CONSOL-1"}} {
		if got := disputed(q); len(got) != 1 || got[0].InvoiceID != "CI-TR" || len(got[0].OpenDisputes) != 1 || got[0].OpenDisputes[0].DisputeNo != 1 ||
			len(got[0].Shipments) != 1 || got[0].Shipments[0] != "SH-A" || len(got[0].Consolidations) != 1 || got[0].Consolidations[0] != "CONSOL-1" {
			t.Errorf("%s: %+v", name, got)
		}
	}
	if got := disputed(api.ListDisputedCreditorInvoices{ShipmentID: "SH-B"}); len(got) != 0 {
		t.Fatalf("another shipment: %+v", got)
	}
	if scopes, err := f.module.GetCreditorInvoiceScopes(ctx, api.GetCreditorInvoiceScopes{TenantID: f.tenant, InvoiceID: "CI-TR"}); err != nil ||
		len(scopes.Shipments) != 1 || len(scopes.Consolidations) != 1 || scopes.Consolidations[0] != "CONSOL-1" {
		t.Fatalf("the invoice's scopes: %+v %v", scopes, err)
	}
	if _, err := f.module.GetCreditorInvoiceScopes(ctx, api.GetCreditorInvoiceScopes{TenantID: f.tenant, InvoiceID: "CI-NONE"}); !errors.Is(err, api.ErrNotFound) {
		t.Fatalf("an unknown invoice: %v", err)
	}
	if _, err := f.module.ListDisputedCreditorInvoices(ctx, api.ListDisputedCreditorInvoices{TenantID: f.tenant}); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("neither a shipment nor a consolidation: %v", err)
	}
	a.must(f.module.ResolveCreditorInvoiceDispute(ctx, api.ResolveCreditorInvoiceDispute{CommandID: "resolve-tr", TenantID: f.tenant, ActorID: "ap-1",
		InvoiceID: "CI-TR", ExpectedRevision: a.invoice("CI-TR").Revision, Reason: "agreed with the trucker", OccurredAt: a.hours(5)}))
	if got := disputed(api.ListDisputedCreditorInvoices{ConsolidationID: "CONSOL-1"}); len(got) != 0 {
		t.Fatalf("resolved: %+v", got)
	}
}
