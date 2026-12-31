package postgres

import (
	"context"
	"strings"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
)

// Listing reads pages of a tenant's ocean movements and container visits for the lists (V2.183).
type Listing struct{ DB *bentopg.DB }

// MovementFilter narrows a movement list; an empty field does not narrow it.
type MovementFilter struct {
	State, Kind, Consolidation, Entity, Carrier, Origin, Destination, IDPrefix, MasterPrefix string
}

// MovementSummaryRecord is one movement's row: its current master bill, its booking's latest first leg, its live houses
// and containers and its latest doc facts version.
type MovementSummaryRecord struct {
	MovementID, Kind, State, ConsolidationID, LegalEntityID, CarrierPartyID, CarrierRole, OriginCode, DestinationCode string
	BookingID, MasterBillNumber, MasterBillKind, Vessel, Voyage                                                       string
	ETD                                                                                                               *time.Time
	LiveHouses, LiveContainers, DocFactsVersion                                                                       int
	Revision                                                                                                          int64
	CreatedAt, UpdatedAt                                                                                              time.Time
}

// VisitFilter narrows a visit list.
type VisitFilter struct {
	Status, Movement, Consolidation, Entity, ContainerPrefix string
}

// VisitSummaryRecord is one visit's row, with its movement's legal entity.
type VisitSummaryRecord struct {
	VisitID, MovementID, ConsolidationID, LegalEntityID, ContainerNumber, SizeType, Status string
	LoadUnitNo                                                                             int
	StuffedAt, ReleasedAt                                                                  *time.Time
	Revision                                                                               int64
	CreatedAt, UpdatedAt                                                                   time.Time
}

// likePrefix is a LIKE pattern matching what starts with p, its wildcards escaped; "" for none.
func likePrefix(p string) string {
	if p = strings.TrimSpace(p); p == "" {
		return ""
	}
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(p) + "%"
}

// Movements answers at most limit movements, the newest first (created_at, then movement_id, both descending), after
// the movement after when given, narrowed by f.
func (s Listing) Movements(ctx context.Context, tenant string, f MovementFilter, after string, limit int) ([]MovementSummaryRecord, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT m.movement_id,m.kind,m.state,m.consolidation_id,m.operating_legal_entity_id,m.carrier_party_id,m.carrier_role,
          m.origin_code,m.destination_code,m.booking_id,coalesce(mb.bill_number,''),coalesce(mb.kind,''),
          coalesce(vl.vessel,''),coalesce(vl.voyage,''),vl.etd,
          (SELECT count(*) FROM cargo_sea.house_bill h WHERE h.tenant_id=m.tenant_id AND h.movement_id=m.movement_id AND h.ended_at IS NULL),
          (SELECT count(*) FROM cargo_sea.container_visit c WHERE c.tenant_id=m.tenant_id AND c.movement_id=m.movement_id AND c.status<>'RELEASED'),
          coalesce((SELECT max(d.version_no) FROM cargo_sea.ocean_doc_facts_version d WHERE d.tenant_id=m.tenant_id AND d.movement_id=m.movement_id),0),
          m.revision,m.created_at,m.updated_at
      FROM cargo_sea.ocean_movement m
      LEFT JOIN LATERAL (SELECT b.bill_number, b.kind FROM cargo_sea.master_bill b
                          WHERE b.tenant_id=m.tenant_id AND b.movement_id=m.movement_id AND b.status='CURRENT' ORDER BY b.bill_no DESC LIMIT 1) mb ON true
      LEFT JOIN LATERAL (SELECT v.vessel, v.voyage, v.etd FROM cargo_sea.voyage_leg v
                           JOIN cargo_sea.booking_link l ON l.tenant_id=v.tenant_id AND l.movement_id=v.movement_id AND l.link_no=v.link_no
                          WHERE v.tenant_id=m.tenant_id AND v.movement_id=m.movement_id AND l.booking_id=m.booking_id
                          ORDER BY v.link_no DESC, v.leg_no LIMIT 1) vl ON true
      WHERE m.tenant_id=$1 AND ($2='' OR m.state=$2) AND ($3='' OR m.kind=$3) AND ($4='' OR m.consolidation_id=$4)
        AND ($5='' OR m.operating_legal_entity_id=$5) AND ($6='' OR m.carrier_party_id=$6) AND ($7='' OR m.origin_code=$7)
        AND ($8='' OR m.destination_code=$8) AND ($9='' OR m.movement_id LIKE $9) AND ($10='' OR mb.bill_number LIKE $10)
        AND ($11='' OR (m.created_at, m.movement_id) < (SELECT a.created_at, a.movement_id FROM cargo_sea.ocean_movement a
                                                         WHERE a.tenant_id=$1 AND a.movement_id=$11))
      ORDER BY m.created_at DESC, m.movement_id DESC LIMIT $12`,
		tenant, f.State, f.Kind, f.Consolidation, f.Entity, f.Carrier, f.Origin, f.Destination, likePrefix(f.IDPrefix), likePrefix(f.MasterPrefix),
		after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MovementSummaryRecord
	for rows.Next() {
		var r MovementSummaryRecord
		if err = rows.Scan(&r.MovementID, &r.Kind, &r.State, &r.ConsolidationID, &r.LegalEntityID, &r.CarrierPartyID, &r.CarrierRole,
			&r.OriginCode, &r.DestinationCode, &r.BookingID, &r.MasterBillNumber, &r.MasterBillKind, &r.Vessel, &r.Voyage, &r.ETD,
			&r.LiveHouses, &r.LiveContainers, &r.DocFactsVersion, &r.Revision, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// Visits answers at most limit container visits, the newest first (created_at, then visit_id, both descending), after
// the visit after when given, narrowed by f.
func (s Listing) Visits(ctx context.Context, tenant string, f VisitFilter, after string, limit int) ([]VisitSummaryRecord, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT c.visit_id,c.movement_id,c.consolidation_id,m.operating_legal_entity_id,c.container_number,c.size_type,c.status,
          c.load_unit_no,c.stuffed_at,c.released_at,c.revision,c.created_at,c.updated_at
      FROM cargo_sea.container_visit c
      JOIN cargo_sea.ocean_movement m ON m.tenant_id=c.tenant_id AND m.movement_id=c.movement_id
      WHERE c.tenant_id=$1 AND ($2='' OR c.status=$2) AND ($3='' OR c.movement_id=$3) AND ($4='' OR c.consolidation_id=$4)
        AND ($5='' OR m.operating_legal_entity_id=$5) AND ($6='' OR c.container_number LIKE $6)
        AND ($7='' OR (c.created_at, c.visit_id) < (SELECT a.created_at, a.visit_id FROM cargo_sea.container_visit a
                                                     WHERE a.tenant_id=$1 AND a.visit_id=$7))
      ORDER BY c.created_at DESC, c.visit_id DESC LIMIT $8`,
		tenant, f.Status, f.Movement, f.Consolidation, f.Entity, likePrefix(f.ContainerPrefix), after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []VisitSummaryRecord
	for rows.Next() {
		var r VisitSummaryRecord
		if err = rows.Scan(&r.VisitID, &r.MovementID, &r.ConsolidationID, &r.LegalEntityID, &r.ContainerNumber, &r.SizeType, &r.Status,
			&r.LoadUnitNo, &r.StuffedAt, &r.ReleasedAt, &r.Revision, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// CarrierFactFilter narrows a carrier fact list; an empty field does not narrow it, a zero Since neither.
type CarrierFactFilter struct {
	Kind, Movement, Consolidation, VesselPrefix string
	Since                                       time.Time
}

// CarrierFactRecord is one carrier fact's row.
type CarrierFactRecord struct {
	MovementID                                                                                string
	FactNo                                                                                    int
	Kind, ConsolidationID, ContainerNumber, BillNumber, Vessel, Voyage, Source, Reference, By string
	OccurredAt, RecordedAt                                                                    time.Time
	Released                                                                                  bool // an operator released it: no loading (V2.202)
}

// CarrierFacts answers at most limit carrier facts, the latest recorded first (recorded_at, movement_id, fact_no, all
// descending), after the fact (afterMovement, afterNo) when given (V2.187). The vessel's prefix is matched against the
// vessel and voyage as recorded, whatever their case (V2.187's review, M1).
func (s Listing) CarrierFacts(ctx context.Context, tenant string, f CarrierFactFilter, afterMovement string, afterNo, limit int) ([]CarrierFactRecord, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	var since *time.Time
	if !f.Since.IsZero() {
		since = &f.Since
	}
	rows, err := q.Query(ctx, `SELECT c.movement_id,c.fact_no,c.kind,m.consolidation_id,coalesce(c.container_number,''),coalesce(c.bill_number,''),
          coalesce(c.vessel,''),coalesce(c.voyage,''),c.source,c.reference,c.occurred_at,c.recorded_by,c.recorded_at,
          c.kind='LOADED_ON_BOARD' AND EXISTS (SELECT 1 FROM cargo_sea.carrier_conflict_release r WHERE `+releaseOf("c")+` AND r.fact_no=c.fact_no)
      FROM cargo_sea.ocean_carrier_fact c
      JOIN cargo_sea.ocean_movement m ON m.tenant_id=c.tenant_id AND m.movement_id=c.movement_id
      WHERE c.tenant_id=$1 AND ($2='' OR c.kind=$2) AND ($3='' OR c.movement_id=$3) AND ($4='' OR m.consolidation_id=$4)
        AND ($5='' OR upper(coalesce(c.vessel,'') || ' ' || coalesce(c.voyage,'')) LIKE $5) AND ($6::timestamptz IS NULL OR c.recorded_at >= $6)
        AND ($7='' OR (c.recorded_at, c.movement_id, c.fact_no) < (SELECT a.recorded_at, a.movement_id, a.fact_no FROM cargo_sea.ocean_carrier_fact a
                                                                   WHERE a.tenant_id=$1 AND a.movement_id=$7 AND a.fact_no=$8))
      ORDER BY c.recorded_at DESC, c.movement_id DESC, c.fact_no DESC LIMIT $9`,
		tenant, f.Kind, f.Movement, f.Consolidation, likePrefix(strings.ToUpper(f.VesselPrefix)), since, afterMovement, afterNo, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CarrierFactRecord
	for rows.Next() {
		var r CarrierFactRecord
		if err = rows.Scan(&r.MovementID, &r.FactNo, &r.Kind, &r.ConsolidationID, &r.ContainerNumber, &r.BillNumber, &r.Vessel, &r.Voyage,
			&r.Source, &r.Reference, &r.OccurredAt, &r.By, &r.RecordedAt, &r.Released); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
