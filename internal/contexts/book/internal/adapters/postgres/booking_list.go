package postgres

import (
	"context"
	"strings"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
)

// BookingListing reads pages of a tenant's bookings for the booking list (V2.182).
type BookingListing struct{ DB *bentopg.DB }

// BookingFilter narrows a booking list; an empty field does not narrow it.
type BookingFilter struct {
	Status, Kind, Mode, Carrier, Entity, Consolidation, IDPrefix string
}

// BookingSummaryRecord is one booking's row with its live MAWB number, when it has one.
type BookingSummaryRecord struct {
	BookingID, Kind, Status, LegalEntityID, CarrierPartyID, ConsolidationID, MAWBNumber string
	Revision                                                                            int64
	CreatedAt, UpdatedAt                                                                time.Time
}

// List answers at most limit bookings, the newest first (created_at, then booking_id, both descending: a cursor that
// does not move when a booking changes), after the booking after when given, narrowed by f.
func (s BookingListing) List(ctx context.Context, tenant string, f BookingFilter, after string, limit int) ([]BookingSummaryRecord, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	prefix := ""
	if p := strings.TrimSpace(f.IDPrefix); p != "" {
		prefix = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(p) + "%"
	}
	rows, err := q.Query(ctx, `SELECT b.booking_id,b.kind,b.status,b.legal_entity_id,b.carrier_party_id,b.consumer_id,
          coalesce((SELECT r.value FROM cargo_book.carrier_reference r
                     WHERE r.tenant_id=b.tenant_id AND r.booking_id=b.booking_id AND r.ref_type='MAWB_NUMBER' AND r.live LIMIT 1),''),
          b.revision,b.created_at,b.updated_at
      FROM cargo_book.carrier_booking b
      WHERE b.tenant_id=$1 AND ($2='' OR b.status=$2) AND ($3='' OR b.kind=$3) AND ($4='' OR b.carrier_party_id=$4)
        AND ($5='' OR b.legal_entity_id=$5) AND ($6='' OR b.consumer_id=$6) AND ($7='' OR b.booking_id LIKE $7)
        AND ($10='' OR ($10='AIR') = (b.kind='AIR_CONSOL'))
        AND ($8='' OR (b.created_at, b.booking_id) < (SELECT a.created_at, a.booking_id FROM cargo_book.carrier_booking a
                                                         WHERE a.tenant_id=$1 AND a.booking_id=$8))
      ORDER BY b.created_at DESC, b.booking_id DESC LIMIT $9`,
		tenant, f.Status, f.Kind, f.Carrier, f.Entity, f.Consolidation, prefix, after, limit, f.Mode)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []BookingSummaryRecord
	for rows.Next() {
		var r BookingSummaryRecord
		if err = rows.Scan(&r.BookingID, &r.Kind, &r.Status, &r.LegalEntityID, &r.CarrierPartyID, &r.ConsolidationID, &r.MAWBNumber,
			&r.Revision, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
