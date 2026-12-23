package ful

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	"go.idp.xyz/idp-cargo/internal/contexts/ful/internal/adapters/postgres"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
)

var shipmentStatuses = map[string]bool{"DRAFT": true, "PLANNED": true, "CANCELLED": true}

// ListShipments answers a page of the tenant's shipments, the newest first (V2.181); the route authorizes "ful:Read".
func (m *Module) ListShipments(ctx context.Context, q api.ListShipments) (api.ShipmentList, error) {
	switch {
	case q.TenantID == "":
		return api.ShipmentList{}, api.ErrUnauthenticated
	case q.Limit < 0 || q.Limit > 200:
		return api.ShipmentList{}, fmt.Errorf("%w: a page is 1 to 200 shipments", api.ErrRejected)
	case q.Status != "" && !shipmentStatuses[q.Status]:
		return api.ShipmentList{}, fmt.Errorf("%w: status %q is DRAFT, PLANNED or CANCELLED", api.ErrRejected, q.Status)
	case len(q.IDStartsWith) > 128 || len(q.After) > 128 || len(q.OrderID) > 128 || len(q.Origin) > 128 || len(q.Destination) > 128:
		return api.ShipmentList{}, fmt.Errorf("%w: an id or a location code is at most 128 characters", api.ErrRejected)
	case !q.DepartsFrom.IsZero() && !q.DepartsUntil.IsZero() && !q.DepartsFrom.Before(q.DepartsUntil):
		return api.ShipmentList{}, fmt.Errorf("%w: departs_from is before departs_until", api.ErrRejected)
	}
	limit := q.Limit
	if limit == 0 {
		limit = 50
	}
	var rows []postgres.ShipmentSummaryRecord
	err := (bento.TenantTransactor{DB: m.db, Tenant: q.TenantID}).WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		rows, err = postgres.ShipmentListing{DB: m.db}.List(txCtx, q.TenantID, postgres.ShipmentFilter{Status: q.Status,
			Customer: q.CustomerPartyID, Entity: q.LegalEntityID, IDPrefix: q.IDStartsWith, Order: q.OrderID, Origin: strings.ToUpper(strings.TrimSpace(q.Origin)),
			Destination: strings.ToUpper(strings.TrimSpace(q.Destination)), DepartsFrom: q.DepartsFrom, DepartsUntil: q.DepartsUntil}, q.After, limit+1)
		return err
	})
	if err != nil {
		return api.ShipmentList{}, classify(err)
	}
	unset := func(t time.Time) time.Time {
		if t.Unix() == 0 {
			return time.Time{}
		}
		return t.UTC()
	}
	out := api.ShipmentList{Items: []api.ShipmentSummary{}}
	for i, r := range rows {
		if i == limit {
			out.Next = rows[limit-1].ShipmentID
			break
		}
		out.Items = append(out.Items, api.ShipmentSummary{ShipmentID: r.ShipmentID, CustomerPartyID: r.CustomerPartyID, LegalEntityID: r.LegalEntityID,
			Status: r.Status, TransportMode: r.TransportMode, Origin: r.Origin, Destination: r.Destination, DepartureFrom: unset(r.DepartureFrom),
			DepartureUntil: unset(r.DepartureUntil), Packs: r.Packs, PlanVersion: r.PlanNo, Confirmed: r.Confirmed, CreatedAt: r.CreatedAt.UTC(),
			Revision: r.Revision})
	}
	return out, nil
}
