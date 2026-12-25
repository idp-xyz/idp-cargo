package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"
	"go.idp.xyz/idp-cargo/internal/contexts/fin/api"
)

// Receipts answers debtor receipts, the latest recorded first (V2.193). What one has on account is receiptView's: what the
// debtor is credited with (the amount and the bank charges) less its allocations in force, 0 once cancelled.
func (s ReceivableLists) Receipts(ctx context.Context, f api.ListDebtorReceiptSummaries, limit int) ([]api.DebtorReceiptSummary, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT r.receipt_id,r.legal_entity_id,r.debtor_party_id,r.currency,r.amount_minor,r.bank_charges_minor,o.left_minor,r.received_on::text,
          r.evidence_source,r.evidence_ref,r.state,r.recorded_at,r.revision
      FROM cargo_fin.debtor_receipt r
      CROSS JOIN LATERAL (SELECT CASE WHEN r.state='CANCELLED' THEN 0 ELSE r.amount_minor + r.bank_charges_minor
          - coalesce((SELECT sum(a.amount_minor) FROM cargo_fin.debtor_receipt_allocation a WHERE a.tenant_id=r.tenant_id AND a.receipt_id=r.receipt_id
                        AND a.reversed_at IS NULL), 0) END::bigint AS left_minor) o
      WHERE r.tenant_id=$1 AND ($2='' OR r.legal_entity_id=$2) AND ($3='' OR r.debtor_party_id=$3) AND ($4='' OR r.state=$4)
        AND (NOT $5 OR o.left_minor>0) AND ($6='' OR r.received_on>=nullif($6,'')::date) AND ($7='' OR r.received_on<=nullif($7,'')::date)
        AND ($8='' OR (r.recorded_at,r.receipt_id) < (SELECT a.recorded_at,a.receipt_id FROM cargo_fin.debtor_receipt a WHERE a.tenant_id=$1 AND a.receipt_id=$8))
      ORDER BY r.recorded_at DESC, r.receipt_id DESC LIMIT $9`,
		f.TenantID, f.LegalEntityID, f.DebtorPartyID, f.State, f.OnAccount, f.From, f.To, f.After, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (r api.DebtorReceiptSummary, err error) {
		err = row.Scan(&r.ReceiptID, &r.LegalEntityID, &r.DebtorPartyID, &r.Amount.Currency, &r.Amount.Minor, &r.BankCharges.Minor, &r.Unallocated.Minor, &r.ReceivedOn,
			&r.EvidenceSource, &r.EvidenceRef, &r.State, &r.RecordedAt, &r.Revision)
		r.BankCharges.Currency, r.Unallocated.Currency, r.RecordedAt = r.Amount.Currency, r.Amount.Currency, r.RecordedAt.UTC()
		return r, err
	})
}

// Payments answers creditor payments, the latest recorded first (V2.193). What one has on account is paymentView's: its
// amount less its allocations in force, 0 once cancelled.
func (s ReceivableLists) Payments(ctx context.Context, f api.ListCreditorPaymentSummaries, limit int) ([]api.CreditorPaymentSummary, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT p.payment_id,p.legal_entity_id,p.creditor_party_id,p.currency,p.amount_minor,o.left_minor,p.paid_on::text,
          p.evidence_source,p.evidence_ref,p.state,p.recorded_at,p.revision
      FROM cargo_fin.creditor_payment p
      CROSS JOIN LATERAL (SELECT CASE WHEN p.state='CANCELLED' THEN 0 ELSE p.amount_minor
          - coalesce((SELECT sum(a.amount_minor) FROM cargo_fin.creditor_payment_allocation a WHERE a.tenant_id=p.tenant_id AND a.payment_id=p.payment_id
                        AND a.reversed_at IS NULL), 0) END::bigint AS left_minor) o
      WHERE p.tenant_id=$1 AND ($2='' OR p.legal_entity_id=$2) AND ($3='' OR p.creditor_party_id=$3) AND ($4='' OR p.state=$4)
        AND (NOT $5 OR o.left_minor>0) AND ($6='' OR p.paid_on>=nullif($6,'')::date) AND ($7='' OR p.paid_on<=nullif($7,'')::date)
        AND ($8='' OR (p.recorded_at,p.payment_id) < (SELECT a.recorded_at,a.payment_id FROM cargo_fin.creditor_payment a WHERE a.tenant_id=$1 AND a.payment_id=$8))
      ORDER BY p.recorded_at DESC, p.payment_id DESC LIMIT $9`,
		f.TenantID, f.LegalEntityID, f.CreditorPartyID, f.State, f.OnAccount, f.From, f.To, f.After, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (p api.CreditorPaymentSummary, err error) {
		err = row.Scan(&p.PaymentID, &p.LegalEntityID, &p.CreditorPartyID, &p.Amount.Currency, &p.Amount.Minor, &p.Unallocated.Minor, &p.PaidOn,
			&p.EvidenceSource, &p.EvidenceRef, &p.State, &p.RecordedAt, &p.Revision)
		p.Unallocated.Currency, p.RecordedAt = p.Amount.Currency, p.RecordedAt.UTC()
		return p, err
	})
}

// NoteNumbers answers the numbers of a tenant's debtor invoices by their ids (V2.193): an allocation keeps the id only.
func (s ReceivableLists) NoteNumbers(ctx context.Context, tenant string, ids []string) (map[string]string, error) {
	return s.numbers(ctx, `SELECT invoice_id, number FROM cargo_fin.debtor_invoice WHERE tenant_id=$1 AND invoice_id=ANY($2)`, tenant, ids)
}

// SupplierInvoiceNumbers answers the suppliers' numbers of a tenant's creditor invoices by their ids (V2.193).
func (s ReceivableLists) SupplierInvoiceNumbers(ctx context.Context, tenant string, ids []string) (map[string]string, error) {
	return s.numbers(ctx, `SELECT invoice_id, supplier_invoice_no FROM cargo_fin.creditor_invoice WHERE tenant_id=$1 AND invoice_id=ANY($2)`, tenant, ids)
}

func (s ReceivableLists) numbers(ctx context.Context, sql, tenant string, ids []string) (map[string]string, error) {
	out := map[string]string{}
	if len(ids) == 0 {
		return out, nil
	}
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, sql, tenant, ids)
	if err != nil {
		return nil, err
	}
	var id, number string
	_, err = pgx.ForEachRow(rows, []any{&id, &number}, func() error { out[id] = number; return nil })
	return out, err
}
