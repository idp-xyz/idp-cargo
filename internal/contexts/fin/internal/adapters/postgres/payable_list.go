package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"
	"go.idp.xyz/idp-cargo/internal/contexts/fin/api"
)

// CreditorInvoices answers creditor invoices, the latest recorded first (V2.191). What one has open is creditorView's: its
// total less the allocations of payments in force, 0 once cancelled.
func (s ReceivableLists) CreditorInvoices(ctx context.Context, f api.ListCreditorInvoiceSummaries, limit int) ([]api.CreditorInvoiceSummary, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT i.invoice_id,i.legal_entity_id,i.creditor_party_id,i.supplier_invoice_no,i.invoice_date::text,i.currency,i.total_minor,o.open,i.state,
          w.waits,i.recorded_at,i.revision
      FROM cargo_fin.creditor_invoice i
      CROSS JOIN LATERAL (SELECT CASE WHEN i.state='CANCELLED' THEN 0 ELSE i.total_minor
          - coalesce((SELECT sum(a.amount_minor) FROM cargo_fin.creditor_payment_allocation a WHERE a.tenant_id=i.tenant_id AND a.invoice_id=i.invoice_id
                        AND a.reversed_at IS NULL), 0) END::bigint AS open) o
      CROSS JOIN LATERAL (SELECT i.state='MATCHED' AND coalesce(i.approval_required, false) AND i.approved_at IS NULL AS waits) w
      WHERE i.tenant_id=$1 AND ($2='' OR i.legal_entity_id=$2) AND ($3='' OR i.creditor_party_id=$3) AND ($4='' OR i.state=$4)
        AND (NOT $5 OR w.waits) AND (NOT $6 OR o.open>0)
        AND ($7='' OR (i.recorded_at,i.invoice_id) < (SELECT a.recorded_at,a.invoice_id FROM cargo_fin.creditor_invoice a WHERE a.tenant_id=$1 AND a.invoice_id=$7))
      ORDER BY i.recorded_at DESC, i.invoice_id DESC LIMIT $8`,
		f.TenantID, f.LegalEntityID, f.CreditorPartyID, f.State, f.AwaitingApproval, f.Open, f.After, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (r api.CreditorInvoiceSummary, err error) {
		err = row.Scan(&r.InvoiceID, &r.LegalEntityID, &r.CreditorPartyID, &r.SupplierInvoiceNo, &r.InvoiceDate, &r.Total.Currency, &r.Total.Minor, &r.Open.Minor, &r.State,
			&r.AwaitingApproval, &r.RecordedAt, &r.Revision)
		r.Open.Currency, r.RecordedAt = r.Total.Currency, r.RecordedAt.UTC()
		return r, err
	})
}

// Pools answers cost pools, the latest opened first (V2.191). A line costs something when an invoice matched some of it,
// or its accrual is above 0 and not released (accrual_cost); one that costs nothing needs no apportionment.
func (s ReceivableLists) Pools(ctx context.Context, f api.ListConsolCostPoolSummaries, limit int) ([]api.ConsolCostPoolSummary, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT p.pool_id,p.consolidation_id,p.legal_entity_id,p.mode,p.functional_currency,p.state,p.opened_at,l.lines,l.accrued,l.undivided,
          coalesce((SELECT max(a.apportionment_no) FROM cargo_fin.pool_apportionment a WHERE a.tenant_id=p.tenant_id AND a.pool_id=p.pool_id), 0),p.revision
      FROM cargo_fin.consol_cost_pool p
      CROSS JOIN LATERAL (SELECT count(*)::int AS lines,
            (count(*) FILTER (WHERE p.state='OPEN' AND v.status='ACCRUED' AND NOT c.final))::int AS accrued,
            (count(*) FILTER (WHERE p.state='OPEN' AND (c.amount>0 OR v.status='ACCRUED' AND NOT c.final AND v.amount>0) AND NOT EXISTS (
                SELECT 1 FROM cargo_fin.pool_apportionment_line d WHERE d.tenant_id=x.tenant_id AND d.pool_id=x.pool_id AND d.line_no=x.line_no)))::int AS undivided
          FROM cargo_fin.pool_cost_line x
          CROSS JOIN LATERAL cargo_fin.accrual_latest(x.tenant_id, 'POOL_COST', x.pool_id, x.line_no) v
          CROSS JOIN LATERAL cargo_fin.accrual_consumed(x.tenant_id, 'POOL_COST', x.pool_id, x.line_no) c
          WHERE x.tenant_id=p.tenant_id AND x.pool_id=p.pool_id) l
      WHERE p.tenant_id=$1 AND ($2='' OR p.legal_entity_id=$2) AND ($3='' OR p.consolidation_id=$3) AND ($4='' OR p.mode=$4) AND ($5='' OR p.state=$5)
        AND (NOT $6 OR l.undivided>0)
        AND ($7='' OR (p.opened_at,p.pool_id) < (SELECT a.opened_at,a.pool_id FROM cargo_fin.consol_cost_pool a WHERE a.tenant_id=$1 AND a.pool_id=$7))
      ORDER BY p.opened_at DESC, p.pool_id DESC LIMIT $8`,
		f.TenantID, f.LegalEntityID, f.ConsolidationID, f.Mode, f.State, f.Unapportioned, f.After, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (r api.ConsolCostPoolSummary, err error) {
		err = row.Scan(&r.PoolID, &r.ConsolidationID, &r.LegalEntityID, &r.Mode, &r.FunctionalCurrency, &r.State, &r.OpenedAt, &r.Lines, &r.LinesAccrued,
			&r.LinesNotApportioned, &r.LastApportionment, &r.Revision)
		r.OpenedAt = r.OpenedAt.UTC()
		return r, err
	})
}
