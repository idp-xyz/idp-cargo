package postgres

import (
	"context"
	"strings"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
)

// QuoteListing reads pages of a tenant's quotes for the quote list (V2.181).
type QuoteListing struct{ DB *bentopg.DB }

// QuoteSummaryRecord is one quote's row.
type QuoteSummaryRecord struct {
	QuoteID, LegalEntityID, CustomerPartyID, Currency, Status, Author string
	ValidFrom, ValidUntil, CreatedAt                                  time.Time
	Revision                                                          int64
}

// List answers at most limit quotes, the newest first (created_at, then quote_id, both descending), after the quote
// after when given, narrowed by status, customer, legal entity and the start of the quote id.
func (s QuoteListing) List(ctx context.Context, tenant, status, customer, entity, idPrefix, after string, limit int) ([]QuoteSummaryRecord, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	prefix := ""
	if idPrefix = strings.TrimSpace(idPrefix); idPrefix != "" {
		prefix = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(idPrefix) + "%"
	}
	rows, err := q.Query(ctx, `SELECT q.quote_id,q.legal_entity_id,q.customer_party_id,q.currency,q.status,q.author,q.valid_from,q.valid_until,
          q.created_at,q.revision
      FROM cargo_rate.quote q
      WHERE q.tenant_id=$1 AND ($2='' OR q.status=$2) AND ($3='' OR q.customer_party_id=$3) AND ($4='' OR q.legal_entity_id=$4)
        AND ($5='' OR q.quote_id LIKE $5)
        AND ($6='' OR (q.created_at, q.quote_id) < (SELECT a.created_at, a.quote_id FROM cargo_rate.quote a WHERE a.tenant_id=$1 AND a.quote_id=$6))
      ORDER BY q.created_at DESC, q.quote_id DESC LIMIT $7`, tenant, status, customer, entity, prefix, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []QuoteSummaryRecord
	for rows.Next() {
		var r QuoteSummaryRecord
		if err = rows.Scan(&r.QuoteID, &r.LegalEntityID, &r.CustomerPartyID, &r.Currency, &r.Status, &r.Author, &r.ValidFrom, &r.ValidUntil,
			&r.CreatedAt, &r.Revision); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
