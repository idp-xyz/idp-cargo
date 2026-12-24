package postgres

import (
	"context"
	"time"
)

// CaseFilter narrows a case list; an empty field does not narrow it.
type CaseFilter struct {
	Kind, Status, Severity, Role, Assignee, Consolidation, Shipment string
	Open, Overdue                                                   bool
}

// CaseRowRecord is one case's row.
type CaseRowRecord struct {
	CaseID, Kind, Severity, Status, SubjectKind, SubjectID, ConsolidationID, Role, Assignee, Why, Where string
	OpenedAt                                                                                            time.Time
	DueAt                                                                                               *time.Time
	Overdue                                                                                             bool
	Occurrence                                                                                          int
	Revision                                                                                            int64
}

// CaseSummaries answers at most limit cases, the latest opened first (the first event's time, then case_id, both
// descending), after the case after when given (V2.188). A case's status, holder and severity are read from its events as
// the domain reads them (domain.Case: Status, Assignee, Severity); overdue is an open case whose limit is before now.
func (s CaseStore) CaseSummaries(ctx context.Context, tenant string, f CaseFilter, now time.Time, after string, limit int) ([]CaseRowRecord, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT x.case_id,x.kind,x.severity,x.status,x.subject_kind,x.subject_id,x.consolidation_id,x.role,x.assignee,x.why,x.where_to,
          x.opened_at,x.due_at,x.overdue,x.occurrence,x.revision
      FROM (SELECT c.case_id,c.kind,coalesce(sv.severity,'') AS severity,
                   CASE WHEN l.kind='RESOLVED' THEN 'RESOLVED' WHEN l.kind='CANCELLED' THEN 'CANCELLED'
                        WHEN coalesce(a.assignee,'')<>'' THEN 'IN_PROGRESS' ELSE 'PENDING' END AS status,
                   c.subject_kind,c.subject_id,coalesce(c.consolidation_id,'') AS consolidation_id,c.shipments,c.role,coalesce(a.assignee,'') AS assignee,
                   c.why,c.where_to,o.at AS opened_at,c.due_at,
                   (c.due_at IS NOT NULL AND c.due_at < $2 AND l.kind NOT IN ('RESOLVED','CANCELLED')) AS overdue,
                   c.occurrence,l.event_no::bigint AS revision
              FROM cargo_evt.exception_case c
              CROSS JOIN LATERAL (SELECT e.at FROM cargo_evt.case_event e WHERE e.tenant_id=c.tenant_id AND e.case_id=c.case_id AND e.event_no=1) o
              CROSS JOIN LATERAL (SELECT e.kind,e.event_no FROM cargo_evt.case_event e WHERE e.tenant_id=c.tenant_id AND e.case_id=c.case_id
                                  ORDER BY e.event_no DESC LIMIT 1) l
              LEFT JOIN LATERAL (SELECT e.assignee FROM cargo_evt.case_event e WHERE e.tenant_id=c.tenant_id AND e.case_id=c.case_id
                                 AND e.kind IN ('TAKEN','ASSIGNED') ORDER BY e.event_no DESC LIMIT 1) a ON true
              LEFT JOIN LATERAL (SELECT e.severity FROM cargo_evt.case_event e WHERE e.tenant_id=c.tenant_id AND e.case_id=c.case_id
                                 AND e.kind IN ('OPENED','SEVERITY_RAISED') ORDER BY e.event_no DESC LIMIT 1) sv ON true
             WHERE c.tenant_id=$1) x
      WHERE ($3='' OR x.kind=$3) AND ($4='' OR x.status=$4) AND (NOT $5 OR x.status IN ('PENDING','IN_PROGRESS')) AND ($6='' OR x.severity=$6)
        AND ($7='' OR x.role=$7) AND ($8='' OR x.assignee=$8) AND (NOT $9 OR x.overdue) AND ($10='' OR x.consolidation_id=$10)
        AND ($11='' OR (x.subject_kind='SHIPMENT' AND x.subject_id=$11) OR $11 = ANY(x.shipments))
        AND ($12='' OR (x.opened_at, x.case_id) < (SELECT e.at, e.case_id FROM cargo_evt.case_event e WHERE e.tenant_id=$1 AND e.case_id=$12 AND e.event_no=1))
      ORDER BY x.opened_at DESC, x.case_id DESC LIMIT $13`,
		tenant, now, f.Kind, f.Status, f.Open, f.Severity, f.Role, f.Assignee, f.Overdue, f.Consolidation, f.Shipment, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CaseRowRecord
	for rows.Next() {
		var r CaseRowRecord
		if err = rows.Scan(&r.CaseID, &r.Kind, &r.Severity, &r.Status, &r.SubjectKind, &r.SubjectID, &r.ConsolidationID, &r.Role, &r.Assignee, &r.Why, &r.Where,
			&r.OpenedAt, &r.DueAt, &r.Overdue, &r.Occurrence, &r.Revision); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
