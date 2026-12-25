package fin

import (
	"context"

	"go.idp.xyz/idp-cargo/internal/contexts/fin/api"
	"go.idp.xyz/idp-cargo/internal/contexts/fin/internal/adapters/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/fin/internal/domain"
)

var _ api.PayableListQueries = (*Module)(nil)

// ListCreditorInvoiceSummaries answers a page of the tenant's creditor invoices, the latest recorded first (V2.191); the
// route authorizes "fin:ReadProfit".
func (m *Module) ListCreditorInvoiceSummaries(ctx context.Context, q api.ListCreditorInvoiceSummaries) (out api.CreditorInvoiceList, err error) {
	out.Items, out.Next, err = listed(ctx, m, q.TenantID, q.Limit, []string{q.LegalEntityID, q.CreditorPartyID, q.After},
		map[string][]string{q.State: {domain.CreditorRecorded, domain.CreditorMatched, domain.CreditorDisputed, domain.CreditorCancelled}},
		func(ctx context.Context, l postgres.ReceivableLists, limit int) ([]api.CreditorInvoiceSummary, error) {
			return l.CreditorInvoices(ctx, q, limit)
		}, func(c api.CreditorInvoiceSummary) string { return c.InvoiceID })
	return out, err
}

// ListConsolCostPoolSummaries answers a page of the tenant's cost pools, the latest opened first (V2.191); the route
// authorizes "fin:ReadProfit".
func (m *Module) ListConsolCostPoolSummaries(ctx context.Context, q api.ListConsolCostPoolSummaries) (out api.ConsolCostPoolList, err error) {
	known := map[string][]string{q.State: {domain.PoolOpen, domain.PoolClosed}}
	if q.Mode != "" {
		known[q.Mode] = []string{domain.PoolModeAir, domain.PoolModeSeaLCL}
	}
	out.Items, out.Next, err = listed(ctx, m, q.TenantID, q.Limit, []string{q.LegalEntityID, q.ConsolidationID, q.After}, known,
		func(ctx context.Context, l postgres.ReceivableLists, limit int) ([]api.ConsolCostPoolSummary, error) {
			return l.Pools(ctx, q, limit)
		}, func(p api.ConsolCostPoolSummary) string { return p.PoolID })
	return out, err
}
