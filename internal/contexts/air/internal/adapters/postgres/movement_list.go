package postgres

import (
	"context"
	"strings"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
)

// MovementListing reads pages of a tenant's air movements for the movement list (V2.183).
type MovementListing struct{ DB *bentopg.DB }

// MovementFilter narrows a movement list; an empty field does not narrow it.
type MovementFilter struct {
	State, Consolidation, Entity, Airline, Origin, Destination, IDPrefix, MAWBPrefix string
}

// MovementSummaryRecord is one movement's row: its MAWB booking's latest first flight, its live houses and its latest
// doc facts version.
type MovementSummaryRecord struct {
	MovementID, State, ConsolidationID, LegalEntityID, AirlinePartyID, AirlineDesignator, MAWB, MAWBStatus string
	OriginCode, OriginIATA, DestinationCode, DestinationIATA, BookingID, Flight                            string
	FlightETD                                                                                              *time.Time
	LiveHouses, DocFactsVersion                                                                            int
	Revision                                                                                               int64
	CreatedAt, UpdatedAt                                                                                   time.Time
}

// likePrefix is a LIKE pattern matching what starts with p, its wildcards escaped; "" for none.
func likePrefix(p string) string {
	if p = strings.TrimSpace(p); p == "" {
		return ""
	}
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(p) + "%"
}

// List answers at most limit movements, the newest first (created_at, then movement_id, both descending: a cursor that
// does not move when a movement changes), after the movement after when given, narrowed by f.
func (s MovementListing) List(ctx context.Context, tenant string, f MovementFilter, after string, limit int) ([]MovementSummaryRecord, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT m.movement_id,m.state,m.consolidation_id,m.operating_legal_entity_id,m.airline_party_id,m.airline_designator,
          m.mawb_number,m.mawb_status,m.origin_code,m.origin_iata,m.destination_code,m.destination_iata,m.mawb_booking_id,
          coalesce(fl.flight,''),fl.etd,
          (SELECT count(*) FROM cargo_air.house_waybill h WHERE h.tenant_id=m.tenant_id AND h.movement_id=m.movement_id AND h.ended_at IS NULL),
          coalesce((SELECT max(d.version_no) FROM cargo_air.air_doc_facts_version d WHERE d.tenant_id=m.tenant_id AND d.movement_id=m.movement_id),0),
          m.revision,m.created_at,m.updated_at
      FROM cargo_air.air_movement m
      LEFT JOIN LATERAL (SELECT f.flight, f.etd FROM cargo_air.flight_segment f
                           JOIN cargo_air.booking_link l ON l.tenant_id=f.tenant_id AND l.movement_id=f.movement_id AND l.link_no=f.link_no
                          WHERE f.tenant_id=m.tenant_id AND f.movement_id=m.movement_id AND l.booking_id=m.mawb_booking_id
                          ORDER BY f.link_no DESC, f.line_no, f.segment_no LIMIT 1) fl ON true
      WHERE m.tenant_id=$1 AND ($2='' OR m.state=$2) AND ($3='' OR m.consolidation_id=$3) AND ($4='' OR m.operating_legal_entity_id=$4)
        AND ($5='' OR m.airline_party_id=$5) AND ($6='' OR m.origin_code=$6 OR m.origin_iata=$6)
        AND ($7='' OR m.destination_code=$7 OR m.destination_iata=$7) AND ($8='' OR m.movement_id LIKE $8) AND ($9='' OR m.mawb_number LIKE $9)
        AND ($10='' OR (m.created_at, m.movement_id) < (SELECT a.created_at, a.movement_id FROM cargo_air.air_movement a
                                                         WHERE a.tenant_id=$1 AND a.movement_id=$10))
      ORDER BY m.created_at DESC, m.movement_id DESC LIMIT $11`,
		tenant, f.State, f.Consolidation, f.Entity, f.Airline, f.Origin, f.Destination, likePrefix(f.IDPrefix), likePrefix(f.MAWBPrefix), after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MovementSummaryRecord
	for rows.Next() {
		var r MovementSummaryRecord
		if err = rows.Scan(&r.MovementID, &r.State, &r.ConsolidationID, &r.LegalEntityID, &r.AirlinePartyID, &r.AirlineDesignator, &r.MAWB,
			&r.MAWBStatus, &r.OriginCode, &r.OriginIATA, &r.DestinationCode, &r.DestinationIATA, &r.BookingID, &r.Flight, &r.FlightETD,
			&r.LiveHouses, &r.DocFactsVersion, &r.Revision, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
