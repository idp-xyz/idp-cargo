package fin

import (
	"context"

	"go.idp.xyz/idp-cargo/internal/contexts/fin/api"
	"go.idp.xyz/idp-cargo/internal/contexts/fin/internal/adapters/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/fin/internal/domain"
)

var _ api.SettlementListQueries = (*Module)(nil)

// civilDates refuses a date that is none; one left out is no bound.
func civilDates(dates ...string) error {
	for _, d := range dates {
		if d == "" {
			continue
		}
		if _, err := domain.ParseDate(d); err != nil {
			return classify(err)
		}
	}
	return nil
}

// ListDebtorReceiptSummaries answers a page of the tenant's debtor receipts, the latest recorded first (V2.193); the route
// authorizes "fin:Read".
func (m *Module) ListDebtorReceiptSummaries(ctx context.Context, q api.ListDebtorReceiptSummaries) (out api.DebtorReceiptList, err error) {
	if err := civilDates(q.From, q.To); err != nil {
		return out, err
	}
	out.Items, out.Next, err = listed(ctx, m, q.TenantID, q.Limit, []string{q.LegalEntityID, q.DebtorPartyID, q.After},
		map[string][]string{q.State: {domain.ReceiptRecorded, domain.ReceiptCancelled}},
		func(ctx context.Context, l postgres.ReceivableLists, limit int) ([]api.DebtorReceiptSummary, error) {
			return l.Receipts(ctx, q, limit)
		}, func(r api.DebtorReceiptSummary) string { return r.ReceiptID })
	return out, err
}

// ListCreditorPaymentSummaries answers a page of the tenant's creditor payments, the latest recorded first (V2.193); the
// route authorizes "fin:ReadProfit".
func (m *Module) ListCreditorPaymentSummaries(ctx context.Context, q api.ListCreditorPaymentSummaries) (out api.CreditorPaymentList, err error) {
	if err := civilDates(q.From, q.To); err != nil {
		return out, err
	}
	out.Items, out.Next, err = listed(ctx, m, q.TenantID, q.Limit, []string{q.LegalEntityID, q.CreditorPartyID, q.After},
		map[string][]string{q.State: {domain.PaymentRecorded, domain.PaymentCancelled}},
		func(ctx context.Context, l postgres.ReceivableLists, limit int) ([]api.CreditorPaymentSummary, error) {
			return l.Payments(ctx, q, limit)
		}, func(p api.CreditorPaymentSummary) string { return p.PaymentID })
	return out, err
}

// numberNotes gives the receipts' allocations the numbers of the notes they settle, in the transaction that read them
// (V2.193's review, L6: the page asked for every note to show its number).
func (m *Module) numberNotes(ctx context.Context, tenant string, receipts []api.DebtorReceipt) error {
	var ids []string
	for _, r := range receipts {
		for _, a := range r.Allocations {
			ids = append(ids, a.InvoiceID)
		}
	}
	numbers, err := postgres.ReceivableLists{DB: m.db}.NoteNumbers(ctx, tenant, ids)
	for _, r := range receipts {
		for i, a := range r.Allocations {
			r.Allocations[i].InvoiceNumber = numbers[a.InvoiceID]
		}
	}
	return err
}

// numberInvoices gives the payments' allocations the suppliers' numbers of the invoices they pay, as numberNotes.
func (m *Module) numberInvoices(ctx context.Context, tenant string, payments []api.CreditorPayment) error {
	var ids []string
	for _, p := range payments {
		for _, a := range p.Allocations {
			ids = append(ids, a.InvoiceID)
		}
	}
	numbers, err := postgres.ReceivableLists{DB: m.db}.SupplierInvoiceNumbers(ctx, tenant, ids)
	for _, p := range payments {
		for i, a := range p.Allocations {
			p.Allocations[i].SupplierInvoiceNo = numbers[a.InvoiceID]
		}
	}
	return err
}
