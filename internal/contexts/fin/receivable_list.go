package fin

import (
	"context"
	"fmt"
	"slices"
	"time"

	"go.idp.xyz/idp-cargo/internal/contexts/fin/api"
	"go.idp.xyz/idp-cargo/internal/contexts/fin/internal/adapters/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/fin/internal/domain"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
)

var _ api.ReceivableListQueries = (*Module)(nil)

// chinaTime is the time a debit note's due date is compared at, as the automatic credit hold compares it (V2.176).
var chinaTime = time.FixedZone("CST", 8*3600)

// listed answers a page of a V2.190 list: the rows read (one more than asked says there is a next page) and the id After
// takes for it. A state or kind not among the known ones is refused, not answered with nothing.
func listed[T any](ctx context.Context, m *Module, tenant string, limit int, ids []string, known map[string][]string,
	read func(context.Context, postgres.ReceivableLists, int) ([]T, error), id func(T) string) ([]T, string, error) {
	switch {
	case tenant == "":
		return nil, "", api.ErrUnauthenticated
	case limit < 0 || limit > 200:
		return nil, "", fmt.Errorf("%w: a page is 1 to 200 rows", api.ErrRejected)
	case slices.ContainsFunc(ids, func(s string) bool { return len(s) > 128 }):
		return nil, "", fmt.Errorf("%w: an id is at most 128 characters", api.ErrRejected)
	}
	for value, values := range known {
		if value != "" && !slices.Contains(values, value) {
			return nil, "", fmt.Errorf("%w: %q is not one of %v", api.ErrRejected, value, values)
		}
	}
	if limit == 0 {
		limit = 50
	}
	var rows []T
	if err := (bento.TenantTransactor{DB: m.db, Tenant: tenant, Snapshot: true}).WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		rows, err = read(txCtx, postgres.ReceivableLists{DB: m.db}, limit+1)
		return err
	}); err != nil {
		return nil, "", classify(err)
	}
	if len(rows) > limit {
		return rows[:limit], id(rows[limit-1]), nil
	}
	return append([]T{}, rows...), "", nil
}

// ListFreightJobSummaries answers a page of the tenant's jobs, the latest opened first (V2.190); the route authorizes
// "fin:Read".
func (m *Module) ListFreightJobSummaries(ctx context.Context, q api.ListFreightJobSummaries) (out api.FreightJobList, err error) {
	out.Items, out.Next, err = listed(ctx, m, q.TenantID, q.Limit, []string{q.LegalEntityID, q.CustomerPartyID, q.ShipmentID, q.After},
		map[string][]string{q.State: {domain.JobOpen, domain.JobClosed, domain.JobCancelled}},
		func(ctx context.Context, l postgres.ReceivableLists, limit int) ([]api.FreightJobSummary, error) {
			return l.Jobs(ctx, q, limit)
		}, func(j api.FreightJobSummary) string { return j.JobID })
	return out, err
}

// ListDebtorInvoiceSummaries answers a page of the tenant's debit and credit notes, the latest issued first (V2.190);
// the route authorizes "fin:Read".
func (m *Module) ListDebtorInvoiceSummaries(ctx context.Context, q api.ListDebtorInvoiceSummaries) (out api.DebtorInvoiceList, err error) {
	known := map[string][]string{q.State: {domain.NoteIssued, domain.NoteCancelled}}
	if q.Kind != "" {
		known[q.Kind] = []string{domain.KindDebitNote, domain.KindCreditNote}
	}
	today := m.clock.Now().In(chinaTime).Format(time.DateOnly)
	out.Items, out.Next, err = listed(ctx, m, q.TenantID, q.Limit, []string{q.LegalEntityID, q.DebtorPartyID, q.ShipmentID, q.After}, known,
		func(ctx context.Context, l postgres.ReceivableLists, limit int) ([]api.DebtorInvoiceSummary, error) {
			return l.Notes(ctx, q, today, limit)
		}, func(n api.DebtorInvoiceSummary) string { return n.InvoiceID })
	return out, err
}

// ListFapiaoSummaries answers a page of the tenant's fapiao records, the latest asked for first (V2.190); the route
// authorizes "fin:Read".
func (m *Module) ListFapiaoSummaries(ctx context.Context, q api.ListFapiaoSummaries) (out api.FapiaoList, err error) {
	out.Items, out.Next, err = listed(ctx, m, q.TenantID, q.Limit, []string{q.LegalEntityID, q.DebtorPartyID, q.After},
		map[string][]string{q.State: {domain.FapiaoRequested, domain.FapiaoIssued, domain.FapiaoFailed, domain.FapiaoRedLettered}},
		func(ctx context.Context, l postgres.ReceivableLists, limit int) ([]api.FapiaoSummary, error) {
			return l.Fapiao(ctx, q, limit)
		}, func(r api.FapiaoSummary) string { return r.FapiaoID })
	return out, err
}
