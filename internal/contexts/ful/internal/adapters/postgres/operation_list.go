package postgres

import (
	"context"
	"time"
)

// OperationFilter narrows an operation list; an empty field does not narrow it.
type OperationFilter struct {
	Kind, State, RequestedBy, Consolidation, Booking, Shipment string
	Open                                                       bool
}

// OperationSummaryRecord is one operation's row; the step is the first not done, empty when every step is.
type OperationSummaryRecord struct {
	OperationID, Kind, State, RequestedBy, ConsolidationID, ToConsolidationID, BookingID, ToBookingID string
	RequestedAt, ChangedAt                                                                            time.Time
	Shipments                                                                                         []string
	Steps, StepsDone, StepNo                                                                          int
	StepModule, StepCommand, StepSubject, StepState, Refusal                                          string
	HasRequest                                                                                        bool
	Revision                                                                                          int64
}

// Summaries answers at most limit operations, the latest asked first (requested_at, then operation_id, both descending),
// after the operation after when given (V2.189).
func (s OperationStore) Summaries(ctx context.Context, tenant string, f OperationFilter, after string, limit int) ([]OperationSummaryRecord, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT o.operation_id,o.kind,o.state,o.requested_by,o.requested_at,coalesce(o.consolidation_id,''),coalesce(o.to_consolidation_id,''),
          coalesce(o.booking_id,''),coalesce(o.to_booking_id,''),
          ARRAY(SELECT x.shipment_id FROM cargo_ful.execution_operation_shipment x WHERE x.tenant_id=o.tenant_id AND x.operation_id=o.operation_id
                ORDER BY x.shipment_id),
          c.steps,c.done,coalesce(n.step_no,0),coalesce(n.module,''),coalesce(n.command,''),coalesce(n.subject,''),coalesce(n.state,''),coalesce(n.refusal,''),
          greatest(o.requested_at,c.changed_at,coalesce(o.abandoned_at,o.requested_at)),o.request IS NOT NULL,o.revision
      FROM cargo_ful.execution_operation o
      CROSS JOIN LATERAL (SELECT count(*)::int AS steps, (count(*) FILTER (WHERE s.state='DONE'))::int AS done, max(s.changed_at) AS changed_at
                            FROM cargo_ful.execution_operation_step s WHERE s.tenant_id=o.tenant_id AND s.operation_id=o.operation_id) c
      LEFT JOIN LATERAL (SELECT s.step_no,s.module,s.command,s.subject,s.state,s.refusal FROM cargo_ful.execution_operation_step s
                          WHERE s.tenant_id=o.tenant_id AND s.operation_id=o.operation_id AND s.state<>'DONE' ORDER BY s.step_no LIMIT 1) n ON true
      WHERE o.tenant_id=$1 AND ($2='' OR o.kind=$2) AND ($3='' OR o.state=$3) AND (NOT $4 OR o.state IN ('RUNNING','STOPPED'))
        AND ($5='' OR o.requested_by=$5) AND ($6='' OR o.consolidation_id=$6 OR o.to_consolidation_id=$6)
        AND ($7='' OR o.booking_id=$7 OR o.to_booking_id=$7)
        AND ($8='' OR EXISTS (SELECT 1 FROM cargo_ful.execution_operation_shipment x WHERE x.tenant_id=o.tenant_id AND x.operation_id=o.operation_id
                                AND x.shipment_id=$8))
        AND ($9='' OR (o.requested_at,o.operation_id) < (SELECT a.requested_at,a.operation_id FROM cargo_ful.execution_operation a
                                                           WHERE a.tenant_id=$1 AND a.operation_id=$9))
      ORDER BY o.requested_at DESC, o.operation_id DESC LIMIT $10`,
		tenant, f.Kind, f.State, f.Open, f.RequestedBy, f.Consolidation, f.Booking, f.Shipment, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OperationSummaryRecord
	for rows.Next() {
		var r OperationSummaryRecord
		if err = rows.Scan(&r.OperationID, &r.Kind, &r.State, &r.RequestedBy, &r.RequestedAt, &r.ConsolidationID, &r.ToConsolidationID, &r.BookingID, &r.ToBookingID,
			&r.Shipments, &r.Steps, &r.StepsDone, &r.StepNo, &r.StepModule, &r.StepCommand, &r.StepSubject, &r.StepState, &r.Refusal, &r.ChangedAt, &r.HasRequest,
			&r.Revision); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
