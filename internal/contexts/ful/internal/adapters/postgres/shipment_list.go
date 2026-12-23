package postgres

import (
	"context"
	"strings"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
)

// ShipmentListing reads pages of a tenant's shipments for the shipment list (V2.181).
type ShipmentListing struct{ DB *bentopg.DB }

// ShipmentSummaryRecord is one shipment's row with its latest plan.
type ShipmentSummaryRecord struct {
	ShipmentID, CustomerPartyID, LegalEntityID, Status, TransportMode, Origin, Destination string
	DepartureFrom, DepartureUntil, CreatedAt                                               time.Time
	Packs, PlanNo, Revision                                                                int64
	Confirmed                                                                              bool
}

// ShipmentFilter narrows a shipment list; an empty field does not narrow it. Origin, Destination and the departure
// window are the latest plan's; Order is any part the shipment holds or held.
type ShipmentFilter struct {
	Status, Customer, Entity, IDPrefix, Order, Origin, Destination string
	DepartsFrom, DepartsUntil                                      time.Time
}

// List answers at most limit shipments, the newest first (created_at, then shipment_id, both descending), after the
// shipment after when given, narrowed by f; each with its latest plan and whether that plan is confirmed.
func (s ShipmentListing) List(ctx context.Context, tenant string, f ShipmentFilter, after string, limit int) ([]ShipmentSummaryRecord, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	prefix := ""
	if idPrefix := strings.TrimSpace(f.IDPrefix); idPrefix != "" {
		prefix = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(idPrefix) + "%"
	}
	optional := func(t time.Time) any {
		if t.IsZero() {
			return nil
		}
		return t
	}
	rows, err := q.Query(ctx, `SELECT s.shipment_id,s.customer_party_id,s.legal_entity_id,s.status,
          coalesce(p.transport_mode,''),coalesce(p.origin_code,''),coalesce(p.destination_code,''),
          coalesce(p.departure_from,'epoch'::timestamptz),coalesce(p.departure_until,'epoch'::timestamptz),coalesce(p.scope_packs,0),
          coalesce(p.plan_no,0),
          EXISTS (SELECT 1 FROM cargo_ful.shipment_plan_confirmation c WHERE c.tenant_id=s.tenant_id AND c.shipment_id=s.shipment_id AND c.plan_no=p.plan_no),
          s.created_at,s.revision
      FROM cargo_ful.shipment s
      LEFT JOIN LATERAL (SELECT * FROM cargo_ful.shipment_plan_version p WHERE p.tenant_id=s.tenant_id AND p.shipment_id=s.shipment_id
                         ORDER BY p.plan_no DESC LIMIT 1) p ON true
      WHERE s.tenant_id=$1 AND ($2='' OR s.status=$2) AND ($3='' OR s.customer_party_id=$3) AND ($4='' OR s.legal_entity_id=$4)
        AND ($5='' OR s.shipment_id LIKE $5)
        AND ($8='' OR EXISTS (SELECT 1 FROM cargo_ful.shipment_obligation e WHERE e.tenant_id=s.tenant_id AND e.shipment_id=s.shipment_id AND e.order_id=$8))
        AND ($9='' OR p.origin_code=$9) AND ($10='' OR p.destination_code=$10)
        AND ($11::timestamptz IS NULL OR p.departure_until > $11) AND ($12::timestamptz IS NULL OR p.departure_from < $12)
        AND ($6='' OR (s.created_at, s.shipment_id) < (SELECT a.created_at, a.shipment_id FROM cargo_ful.shipment a
                                                          WHERE a.tenant_id=$1 AND a.shipment_id=$6))
      ORDER BY s.created_at DESC, s.shipment_id DESC LIMIT $7`, tenant, f.Status, f.Customer, f.Entity, prefix, after, limit,
		f.Order, f.Origin, f.Destination, optional(f.DepartsFrom), optional(f.DepartsUntil))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ShipmentSummaryRecord
	for rows.Next() {
		var r ShipmentSummaryRecord
		if err = rows.Scan(&r.ShipmentID, &r.CustomerPartyID, &r.LegalEntityID, &r.Status, &r.TransportMode, &r.Origin, &r.Destination,
			&r.DepartureFrom, &r.DepartureUntil, &r.Packs, &r.PlanNo, &r.Confirmed, &r.CreatedAt, &r.Revision); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
