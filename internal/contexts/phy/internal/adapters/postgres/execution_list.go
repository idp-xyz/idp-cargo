package postgres

import (
	"context"
	"strings"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
)

// ExecutionListing reads pages of a tenant's load executions for the loading desk (V2.185).
type ExecutionListing struct{ DB *bentopg.DB }

// ExecutionFilter narrows an execution list; an empty field does not narrow it.
type ExecutionFilter struct {
	Kind, State, Consolidation, Facility, IDPrefix string
}

// ExecutionSummaryRecord is one execution's row: its live packs (loaded less unloaded), whether a hold is unreleased and
// its open discrepancies.
type ExecutionSummaryRecord struct {
	ExecutionID, Kind, State, ConsolidationID, Mode, FacilityLocation, FacilityCode string
	LoadUnitNo                                                                      int
	LoadedPacks                                                                     int64
	OnHold                                                                          bool
	OpenDiscrepancies                                                               int
	Revision                                                                        int64
	CreatedAt, UpdatedAt                                                            time.Time
}

// List answers at most limit executions, the newest first (created_at, then execution_id, both descending), after the
// execution after when given, narrowed by f.
func (s ExecutionListing) List(ctx context.Context, tenant string, f ExecutionFilter, after string, limit int) ([]ExecutionSummaryRecord, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	prefix := ""
	if p := strings.TrimSpace(f.IDPrefix); p != "" {
		prefix = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(p) + "%"
	}
	rows, err := q.Query(ctx, `SELECT x.execution_id,x.kind,x.state,x.consolidation_id,x.transport_mode,x.facility_location,x.facility_code,
          coalesce(x.load_unit_no,0),
          coalesce((SELECT sum(l.packs) FROM cargo_phy.load_line l WHERE l.tenant_id=x.tenant_id AND l.execution_id=x.execution_id),0)
            - coalesce((SELECT sum(r.packs) FROM cargo_phy.reversal_line r WHERE r.tenant_id=x.tenant_id AND r.execution_id=x.execution_id),0),
          EXISTS (SELECT 1 FROM cargo_phy.hold_entry h WHERE h.tenant_id=x.tenant_id AND h.execution_id=x.execution_id AND h.released_at IS NULL),
          (SELECT count(*) FROM cargo_phy.loading_discrepancy d WHERE d.tenant_id=x.tenant_id AND d.execution_id=x.execution_id AND d.resolved_at IS NULL),
          x.revision,x.created_at,x.updated_at
      FROM cargo_phy.load_execution x
      WHERE x.tenant_id=$1 AND ($2='' OR x.kind=$2) AND ($3='' OR x.state=$3) AND ($4='' OR x.consolidation_id=$4)
        AND ($5='' OR x.facility_location=$5) AND ($6='' OR x.execution_id LIKE $6)
        AND ($7='' OR (x.created_at, x.execution_id) < (SELECT a.created_at, a.execution_id FROM cargo_phy.load_execution a
                                                         WHERE a.tenant_id=$1 AND a.execution_id=$7))
      ORDER BY x.created_at DESC, x.execution_id DESC LIMIT $8`,
		tenant, f.Kind, f.State, f.Consolidation, f.Facility, prefix, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ExecutionSummaryRecord
	for rows.Next() {
		var r ExecutionSummaryRecord
		if err = rows.Scan(&r.ExecutionID, &r.Kind, &r.State, &r.ConsolidationID, &r.Mode, &r.FacilityLocation, &r.FacilityCode, &r.LoadUnitNo,
			&r.LoadedPacks, &r.OnHold, &r.OpenDiscrepancies, &r.Revision, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// CarrierEvidenceFilter narrows a carrier evidence list; an empty field does not narrow it, a zero Since neither.
type CarrierEvidenceFilter struct {
	Fact, Consolidation, Shipment, TransportPrefix string
	Since                                          time.Time
}

// CarrierEvidenceRecord is one carrier evidence's row.
type CarrierEvidenceRecord struct {
	ExecutionID                             string
	EvidenceNo                              int
	Kind, ConsolidationID, Fact, ShipmentID string
	Pieces                                  int64
	WeightUnit                              string
	Weight                                  int64
	Transport, Source, Reference, By        string
	EvidenceAt, RecordedAt                  time.Time
}

// CarrierEvidence answers at most limit carrier evidence rows, the latest recorded first (recorded_at, execution_id,
// evidence_no, all descending), after the row (afterExecution, afterNo) when given (V2.187).
func (s ExecutionListing) CarrierEvidence(ctx context.Context, tenant string, f CarrierEvidenceFilter, afterExecution string, afterNo, limit int) ([]CarrierEvidenceRecord, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	prefix := ""
	if p := strings.TrimSpace(f.TransportPrefix); p != "" {
		prefix = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.ToUpper(p)) + "%"
	}
	var since *time.Time
	if !f.Since.IsZero() {
		since = &f.Since
	}
	rows, err := q.Query(ctx, `SELECT e.execution_id,e.evidence_no,x.kind,x.consolidation_id,e.fact,coalesce(e.shipment_id,''),e.pieces,
          coalesce(e.gross_weight_unit,''),coalesce(e.gross_weight,0),e.transport_ref,e.evidence_source,e.evidence_reference,e.evidence_occurred_at,
          e.recorded_by,e.recorded_at
      FROM cargo_phy.carrier_load_evidence e
      JOIN cargo_phy.load_execution x ON x.tenant_id=e.tenant_id AND x.execution_id=e.execution_id
      WHERE e.tenant_id=$1 AND ($2='' OR e.fact=$2) AND ($3='' OR x.consolidation_id=$3) AND ($4='' OR e.shipment_id=$4)
        AND ($5='' OR e.transport_ref LIKE $5) AND ($6::timestamptz IS NULL OR e.recorded_at >= $6)
        AND ($7='' OR (e.recorded_at, e.execution_id, e.evidence_no) < (SELECT a.recorded_at, a.execution_id, a.evidence_no FROM cargo_phy.carrier_load_evidence a
                                                                       WHERE a.tenant_id=$1 AND a.execution_id=$7 AND a.evidence_no=$8))
      ORDER BY e.recorded_at DESC, e.execution_id DESC, e.evidence_no DESC LIMIT $9`,
		tenant, f.Fact, f.Consolidation, f.Shipment, prefix, since, afterExecution, afterNo, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CarrierEvidenceRecord
	for rows.Next() {
		var r CarrierEvidenceRecord
		if err = rows.Scan(&r.ExecutionID, &r.EvidenceNo, &r.Kind, &r.ConsolidationID, &r.Fact, &r.ShipmentID, &r.Pieces, &r.WeightUnit, &r.Weight,
			&r.Transport, &r.Source, &r.Reference, &r.EvidenceAt, &r.By, &r.RecordedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
