package rate

import (
	"context"
	"fmt"

	"go.idp.xyz/idp-cargo/internal/contexts/rate/api"
	"go.idp.xyz/idp-cargo/internal/contexts/rate/internal/adapters/postgres"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
)

var quoteStatuses = map[string]bool{"AWAITING_APPROVAL": true, "PRICED": true, "ACCEPTED": true, "EXPIRED": true}

// ListQuotes answers a page of the tenant's quotes, the newest first (V2.181); the route authorizes "rate:Read".
func (m *Module) ListQuotes(ctx context.Context, q api.ListQuotes) (api.QuoteList, error) {
	switch {
	case q.TenantID == "":
		return api.QuoteList{}, api.ErrUnauthenticated
	case q.Limit < 0 || q.Limit > 200:
		return api.QuoteList{}, fmt.Errorf("%w: a page is 1 to 200 quotes", api.ErrRejected)
	case q.Status != "" && !quoteStatuses[q.Status]:
		return api.QuoteList{}, fmt.Errorf("%w: status %q is AWAITING_APPROVAL, PRICED, ACCEPTED or EXPIRED", api.ErrRejected, q.Status)
	case len(q.IDStartsWith) > 128 || len(q.After) > 128:
		return api.QuoteList{}, fmt.Errorf("%w: a quote id is at most 128 characters", api.ErrRejected)
	}
	limit := q.Limit
	if limit == 0 {
		limit = 50
	}
	var rows []postgres.QuoteSummaryRecord
	err := (bento.TenantTransactor{DB: m.db, Tenant: q.TenantID}).WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		rows, err = postgres.QuoteListing{DB: m.db}.List(txCtx, q.TenantID, q.Status, q.CustomerPartyID, q.LegalEntityID, q.IDStartsWith, q.After, limit+1)
		return err
	})
	if err != nil {
		return api.QuoteList{}, classify(err)
	}
	out := api.QuoteList{Items: []api.QuoteSummary{}}
	for i, r := range rows {
		if i == limit {
			out.Next = rows[limit-1].QuoteID
			break
		}
		out.Items = append(out.Items, api.QuoteSummary{QuoteID: r.QuoteID, LegalEntityID: r.LegalEntityID, CustomerPartyID: r.CustomerPartyID,
			Currency: r.Currency, Status: r.Status, ValidFrom: r.ValidFrom.UTC(), ValidUntil: r.ValidUntil.UTC(), Author: r.Author,
			CreatedAt: r.CreatedAt.UTC(), Revision: r.Revision})
	}
	return out, nil
}
