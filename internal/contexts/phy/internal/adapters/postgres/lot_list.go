package postgres

import (
	"context"
	"strings"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
)

// LotListing reads pages of a tenant's cargo lots for the receiving desk (V2.184).
type LotListing struct{ DB *bentopg.DB }

// LotFilter narrows a lot list; an empty field does not narrow it.
type LotFilter struct {
	State, Mode, Shipment, Consolidation, Facility, IDPrefix string
}

// LotSummaryRecord is one lot's row: its shipment's live consolidation, its received packs, its latest screening outcome
// and its open discrepancies.
type LotSummaryRecord struct {
	LotID, ShipmentID, ConsolidationID, FacilityLocation, FacilityCode, Mode, State, Screening string
	ExpectedPacks, ReceivedPacks                                                               int64
	OpenDiscrepancies                                                                          int
	Revision                                                                                   int64
	CreatedAt, UpdatedAt                                                                       time.Time
}

// List answers at most limit lots, the newest first (created_at, then lot_id, both descending: a cursor that does not
// move when a lot changes), after the lot after when given, narrowed by f.
func (s LotListing) List(ctx context.Context, tenant string, f LotFilter, after string, limit int) ([]LotSummaryRecord, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	prefix := ""
	if p := strings.TrimSpace(f.IDPrefix); p != "" {
		prefix = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(p) + "%"
	}
	rows, err := q.Query(ctx, `SELECT l.lot_id,l.shipment_id,coalesce(m.consolidation_id,''),l.facility_location,l.facility_code,l.transport_mode,l.state,
          coalesce((SELECT s.outcome FROM cargo_phy.screening_result s WHERE s.tenant_id=l.tenant_id AND s.lot_id=l.lot_id ORDER BY s.result_no DESC LIMIT 1),''),
          l.expected_packs,
          coalesce((SELECT sum(r.packs) FROM cargo_phy.receipt_line r WHERE r.tenant_id=l.tenant_id AND r.lot_id=l.lot_id),0),
          (SELECT count(*) FROM cargo_phy.cargo_discrepancy d WHERE d.tenant_id=l.tenant_id AND d.lot_id=l.lot_id AND d.resolved_at IS NULL),
          l.revision,l.created_at,l.updated_at
      FROM cargo_phy.cargo_lot l
      LEFT JOIN LATERAL (SELECT e.consolidation_id FROM cargo_phy.membership_entry e
                          WHERE e.tenant_id=l.tenant_id AND e.shipment_id=l.shipment_id AND e.ended_at IS NULL
                          ORDER BY e.entry_no DESC LIMIT 1) m ON true
      WHERE l.tenant_id=$1 AND ($2='' OR l.state=$2) AND ($3='' OR l.transport_mode=$3) AND ($4='' OR l.shipment_id=$4)
        AND ($5='' OR m.consolidation_id=$5) AND ($6='' OR l.facility_location=$6) AND ($7='' OR l.lot_id LIKE $7)
        AND ($8='' OR (l.created_at, l.lot_id) < (SELECT a.created_at, a.lot_id FROM cargo_phy.cargo_lot a WHERE a.tenant_id=$1 AND a.lot_id=$8))
      ORDER BY l.created_at DESC, l.lot_id DESC LIMIT $9`,
		tenant, f.State, f.Mode, f.Shipment, f.Consolidation, f.Facility, prefix, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LotSummaryRecord
	for rows.Next() {
		var r LotSummaryRecord
		if err = rows.Scan(&r.LotID, &r.ShipmentID, &r.ConsolidationID, &r.FacilityLocation, &r.FacilityCode, &r.Mode, &r.State, &r.Screening,
			&r.ExpectedPacks, &r.ReceivedPacks, &r.OpenDiscrepancies, &r.Revision, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
