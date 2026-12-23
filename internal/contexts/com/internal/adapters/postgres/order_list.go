package postgres

import (
	"context"
	"strings"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
)

// OrderListing reads pages of a tenant's orders for the order list (V2.181).
type OrderListing struct{ DB *bentopg.DB }

// OrderSummaryRecord is one order's row.
type OrderSummaryRecord struct {
	OrderID, LegalEntityID, CustomerPartyID, CustomerLegalName, QuoteID, Status, RecordedBy string
	RecordedAt                                                                              time.Time
	Revision                                                                                int64
}

// List answers at most limit orders, the newest first (recorded_at, then order_id, both descending), after the order
// after when given, narrowed by status, customer, legal entity and the start of the order id.
func (s OrderListing) List(ctx context.Context, tenant, status, customer, entity, idPrefix, after string, limit int) ([]OrderSummaryRecord, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	prefix := ""
	if idPrefix = strings.TrimSpace(idPrefix); idPrefix != "" {
		prefix = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(idPrefix) + "%"
	}
	rows, err := q.Query(ctx, `SELECT o.order_id,o.legal_entity_id,o.customer_party_id,o.customer_legal_name,o.quote_id,o.status,
          o.recorded_by,o.recorded_at,o.revision
      FROM cargo_com.customer_order o
      WHERE o.tenant_id=$1 AND ($2='' OR o.status=$2) AND ($3='' OR o.customer_party_id=$3) AND ($4='' OR o.legal_entity_id=$4)
        AND ($5='' OR o.order_id LIKE $5)
        AND ($6='' OR (o.recorded_at, o.order_id) < (SELECT a.recorded_at, a.order_id FROM cargo_com.customer_order a
                                                       WHERE a.tenant_id=$1 AND a.order_id=$6))
      ORDER BY o.recorded_at DESC, o.order_id DESC LIMIT $7`, tenant, status, customer, entity, prefix, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OrderSummaryRecord
	for rows.Next() {
		var r OrderSummaryRecord
		if err = rows.Scan(&r.OrderID, &r.LegalEntityID, &r.CustomerPartyID, &r.CustomerLegalName, &r.QuoteID, &r.Status, &r.RecordedBy,
			&r.RecordedAt, &r.Revision); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
