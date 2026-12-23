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

// OrderFilter narrows an order list; an empty field does not narrow it.
type OrderFilter struct {
	Status, Customer, Entity, IDPrefix string
	RecordedFrom, RecordedUntil        time.Time
}

// List answers at most limit orders, the newest first (recorded_at, then order_id, both descending), after the order
// after when given, narrowed by f.
func (s OrderListing) List(ctx context.Context, tenant string, f OrderFilter, after string, limit int) ([]OrderSummaryRecord, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	prefix := likePrefix(f.IDPrefix)
	rows, err := q.Query(ctx, `SELECT o.order_id,o.legal_entity_id,o.customer_party_id,o.customer_legal_name,o.quote_id,o.status,
          o.recorded_by,o.recorded_at,o.revision
      FROM cargo_com.customer_order o
      WHERE o.tenant_id=$1 AND ($2='' OR o.status=$2) AND ($3='' OR o.customer_party_id=$3) AND ($4='' OR o.legal_entity_id=$4)
        AND ($5='' OR o.order_id LIKE $5) AND ($8::timestamptz IS NULL OR o.recorded_at >= $8) AND ($9::timestamptz IS NULL OR o.recorded_at < $9)
        AND ($6='' OR (o.recorded_at, o.order_id) < (SELECT a.recorded_at, a.order_id FROM cargo_com.customer_order a
                                                       WHERE a.tenant_id=$1 AND a.order_id=$6))
      ORDER BY o.recorded_at DESC, o.order_id DESC LIMIT $7`, tenant, f.Status, f.Customer, f.Entity, prefix, after, limit,
		optionalTime(f.RecordedFrom), optionalTime(f.RecordedUntil))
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

// likePrefix is a LIKE pattern for ids that start with prefix, its wildcards escaped; empty for no prefix.
func likePrefix(prefix string) string {
	if prefix = strings.TrimSpace(prefix); prefix == "" {
		return ""
	}
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(prefix) + "%"
}

// optionalTime is nil for the zero time, so that the query does not narrow by it.
func optionalTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t
}
