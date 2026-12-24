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
