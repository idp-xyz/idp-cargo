package postgres

import (
	"context"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/fin/api"
)

// ReceivableLists reads the lists of V2.190. Each answers at most limit rows, the latest first (its time, then its id,
// both descending), after the row after when given.
type ReceivableLists struct{ DB *bentopg.DB }

// unbilled counts the lines of an open job whose latest sell side is an estimate that is not zero: what a debit note may
// bill (domain.FreightJob.IssueDebitNote).
const unbilled = `(SELECT count(*)::int FROM (SELECT DISTINCT ON (s.line_no) s.status, s.amount_minor FROM cargo_fin.charge_side_version s
          WHERE s.tenant_id=j.tenant_id AND s.job_id=j.job_id AND s.side='SELL' ORDER BY s.line_no, s.version_no DESC) l
        WHERE j.state='OPEN' AND l.status='ESTIMATED' AND l.amount_minor<>0)`

func (s ReceivableLists) Jobs(ctx context.Context, f api.ListFreightJobSummaries, limit int) ([]api.FreightJobSummary, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT j.job_id,j.kind,j.shipment_id,j.legal_entity_id,j.customer_party_id,j.functional_currency,j.state,j.opened_at,u.lines,j.revision
      FROM cargo_fin.freight_job j CROSS JOIN LATERAL (SELECT `+unbilled+` AS lines) u
      WHERE j.tenant_id=$1 AND ($2='' OR j.legal_entity_id=$2) AND ($3='' OR j.customer_party_id=$3) AND ($4='' OR j.shipment_id=$4)
        AND ($5='' OR j.state=$5) AND (NOT $6 OR u.lines>0)
        AND ($7='' OR (j.opened_at,j.job_id) < (SELECT a.opened_at,a.job_id FROM cargo_fin.freight_job a WHERE a.tenant_id=$1 AND a.job_id=$7))
      ORDER BY j.opened_at DESC, j.job_id DESC LIMIT $8`,
		f.TenantID, f.LegalEntityID, f.CustomerPartyID, f.ShipmentID, f.State, f.Unbilled, f.After, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (r api.FreightJobSummary, err error) {
		err = row.Scan(&r.JobID, &r.Kind, &r.ShipmentID, &r.LegalEntityID, &r.CustomerPartyID, &r.FunctionalCurrency, &r.State, &r.OpenedAt, &r.UnbilledLines, &r.Revision)
		r.OpenedAt = r.OpenedAt.UTC()
		return r, err
	})
}

// Notes answers debit and credit notes; today is the date they are overdue at. What a debit note has open is
// readSettlementNotes's: its total and its credit notes', less the allocations in force.
func (s ReceivableLists) Notes(ctx context.Context, f api.ListDebtorInvoiceSummaries, today string, limit int) ([]api.DebtorInvoiceSummary, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT n.invoice_id,n.kind,n.number,n.job_id,j.shipment_id,n.legal_entity_id,n.debtor_party_id,n.invoice_date::text,coalesce(n.due_date::text,''),
          n.currency,n.total_minor,o.open,CASE WHEN o.open>0 AND n.due_date<$8::date THEN $8::date-n.due_date ELSE 0 END,n.state,coalesce(n.document_number,''),
          coalesce(n.credits_invoice_id,''),n.write_off,n.issued_at
      FROM cargo_fin.debtor_invoice n JOIN cargo_fin.freight_job j ON j.tenant_id=n.tenant_id AND j.job_id=n.job_id
      CROSS JOIN LATERAL (SELECT CASE WHEN n.kind<>'DEBIT_NOTE' THEN 0 ELSE n.total_minor
          + coalesce((SELECT sum(c.total_minor) FROM cargo_fin.debtor_invoice c WHERE c.tenant_id=n.tenant_id AND c.job_id=n.job_id AND c.credits_invoice_id=n.invoice_id), 0)
          - coalesce((SELECT sum(a.amount_minor) FROM cargo_fin.debtor_receipt_allocation a WHERE a.tenant_id=n.tenant_id AND a.invoice_id=n.invoice_id
                        AND a.reversed_at IS NULL), 0) END::bigint AS open) o
      WHERE n.tenant_id=$1 AND ($2='' OR n.legal_entity_id=$2) AND ($3='' OR n.debtor_party_id=$3) AND ($4='' OR j.shipment_id=$4)
        AND ($5='' OR n.kind=$5) AND ($6='' OR n.state=$6) AND (NOT $7 OR n.state='ISSUED' AND o.open<>0)
        AND (NOT $9 OR n.state='ISSUED' AND o.open>0 AND n.due_date<$8::date)
        AND ($10='' OR (n.issued_at,n.invoice_id) < (SELECT a.issued_at,a.invoice_id FROM cargo_fin.debtor_invoice a WHERE a.tenant_id=$1 AND a.invoice_id=$10))
      ORDER BY n.issued_at DESC, n.invoice_id DESC LIMIT $11`,
		f.TenantID, f.LegalEntityID, f.DebtorPartyID, f.ShipmentID, f.Kind, f.State, f.Open, today, f.Overdue, f.After, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (r api.DebtorInvoiceSummary, err error) {
		err = row.Scan(&r.InvoiceID, &r.Kind, &r.Number, &r.JobID, &r.ShipmentID, &r.LegalEntityID, &r.DebtorPartyID, &r.InvoiceDate, &r.DueDate,
			&r.Total.Currency, &r.Total.Minor, &r.Open.Minor, &r.DaysOverdue, &r.State, &r.DocumentNumber, &r.CreditsInvoiceID, &r.WriteOff, &r.IssuedAt)
		r.Open.Currency, r.IssuedAt = r.Total.Currency, r.IssuedAt.UTC()
		return r, err
	})
}

func (s ReceivableLists) Fapiao(ctx context.Context, f api.ListFapiaoSummaries, limit int) ([]api.FapiaoSummary, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT r.fapiao_id,r.fapiao_type,r.legal_entity_id,r.debtor_party_id,r.buyer_title,r.currency,r.gross_minor,r.vat_minor,r.state,r.requested_at,
          coalesce(r.issued_number,''),coalesce(r.failed_reason,''),r.revision
      FROM cargo_fin.fapiao_record r
      WHERE r.tenant_id=$1 AND ($2='' OR r.legal_entity_id=$2) AND ($3='' OR r.debtor_party_id=$3) AND ($4='' OR r.state=$4)
        AND ($5='' OR (r.requested_at,r.fapiao_id) < (SELECT a.requested_at,a.fapiao_id FROM cargo_fin.fapiao_record a WHERE a.tenant_id=$1 AND a.fapiao_id=$5))
      ORDER BY r.requested_at DESC, r.fapiao_id DESC LIMIT $6`, f.TenantID, f.LegalEntityID, f.DebtorPartyID, f.State, f.After, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (r api.FapiaoSummary, err error) {
		err = row.Scan(&r.FapiaoID, &r.Type, &r.LegalEntityID, &r.DebtorPartyID, &r.BuyerTitle, &r.Gross.Currency, &r.Gross.Minor, &r.VAT.Minor, &r.State,
			&r.RequestedAt, &r.Number, &r.FailReason, &r.Revision)
		r.VAT.Currency, r.RequestedAt = r.Gross.Currency, r.RequestedAt.UTC()
		return r, err
	})
}
