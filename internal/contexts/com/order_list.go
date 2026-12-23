package com

import (
	"context"
	"fmt"

	"go.idp.xyz/idp-cargo/internal/contexts/com/api"
	"go.idp.xyz/idp-cargo/internal/contexts/com/internal/adapters/postgres"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
)

// orderStatuses are the statuses an order list may be narrowed by.
var orderStatuses = map[string]bool{"RECORDED": true, "PARTIALLY_ALLOCATED": true, "ALLOCATED": true, "CANCELLED": true, "CLOSED": true}

// ListOrders answers a page of the tenant's orders, the newest first (V2.181); the route authorizes "com:Read".
func (m *Module) ListOrders(ctx context.Context, q api.ListOrders) (api.OrderList, error) {
	switch {
	case q.TenantID == "":
		return api.OrderList{}, api.ErrUnauthenticated
	case q.Limit < 0 || q.Limit > 200:
		return api.OrderList{}, fmt.Errorf("%w: a page is 1 to 200 orders", api.ErrRejected)
	case q.Status != "" && !orderStatuses[q.Status]:
		return api.OrderList{}, fmt.Errorf("%w: status %q is RECORDED, PARTIALLY_ALLOCATED, ALLOCATED, CANCELLED or CLOSED", api.ErrRejected, q.Status)
	case len(q.IDStartsWith) > 128 || len(q.After) > 128:
		return api.OrderList{}, fmt.Errorf("%w: an order id is at most 128 characters", api.ErrRejected)
	case !q.RecordedFrom.IsZero() && !q.RecordedUntil.IsZero() && !q.RecordedFrom.Before(q.RecordedUntil):
		return api.OrderList{}, fmt.Errorf("%w: recorded_from is before recorded_until", api.ErrRejected)
	}
	limit := q.Limit
	if limit == 0 {
		limit = 50
	}
	var rows []postgres.OrderSummaryRecord
	err := (bento.TenantTransactor{DB: m.db, Tenant: q.TenantID}).WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		rows, err = postgres.OrderListing{DB: m.db}.List(txCtx, q.TenantID, postgres.OrderFilter{Status: q.Status,
			Customer: q.CustomerPartyID, Entity: q.LegalEntityID, IDPrefix: q.IDStartsWith, RecordedFrom: q.RecordedFrom, RecordedUntil: q.RecordedUntil},
			q.After, limit+1)
		return err
	})
	if err != nil {
		return api.OrderList{}, classify(err)
	}
	out := api.OrderList{Items: []api.OrderSummary{}}
	for i, r := range rows {
		if i == limit {
			out.Next = rows[limit-1].OrderID
			break
		}
		out.Items = append(out.Items, api.OrderSummary{OrderID: r.OrderID, LegalEntityID: r.LegalEntityID, CustomerPartyID: r.CustomerPartyID,
			CustomerLegalName: r.CustomerLegalName, QuoteID: r.QuoteID, Status: r.Status, RecordedBy: r.RecordedBy, RecordedAt: r.RecordedAt.UTC(),
			Revision: r.Revision})
	}
	return out, nil
}
