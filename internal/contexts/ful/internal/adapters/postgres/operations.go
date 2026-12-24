package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	bentorepo "go.idp.xyz/idp-bento-go/repository"
	ful "go.idp.xyz/idp-cargo/internal/contexts/ful/internal/domain"
)

// OperationStore loads and writes the records of one-step operations (V2.114). Load locks the operation for a change;
// Read does not.
type OperationStore struct{ DB *bentopg.DB }

func (s OperationStore) Load(ctx context.Context, tenant ful.TenantID, id ful.OperationID) (*ful.Operation, int64, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return nil, 0, err
	}
	var one int
	err = q.QueryRow(ctx, `SELECT 1 FROM cargo_ful.execution_operation WHERE tenant_id=$1 AND operation_id=$2 FOR NO KEY UPDATE`,
		string(tenant), string(id)).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, bentorepo.ErrNotFound
	}
	if err != nil {
		return nil, 0, err
	}
	return readOperation(ctx, q, tenant, id)
}

func (s OperationStore) Read(ctx context.Context, tenant ful.TenantID, id ful.OperationID) (*ful.Operation, int64, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, 0, err
	}
	return readOperation(ctx, q, tenant, id)
}

type operationStepRow struct {
	No        int             `json:"step_no"`
	Module    string          `json:"module"`
	Command   string          `json:"command"`
	Subject   string          `json:"subject"`
	State     string          `json:"state"`
	Attempt   int             `json:"attempt"`
	CommandID *string         `json:"command_id"`
	Payload   json.RawMessage `json:"payload"`
	IssuedBy  *string         `json:"issued_by"`
	IssuedAt  *time.Time      `json:"issued_at"`
	Refusal   *string         `json:"refusal"`
	ChangedAt time.Time       `json:"changed_at"`
	EnteredAt time.Time       `json:"entered_at"`
}

func readOperation(ctx context.Context, q queryRower, tenant ful.TenantID, id ful.OperationID) (*ful.Operation, int64, error) {
	st := ful.OperationRecord{TenantID: tenant, OperationID: id}
	var kind, state string
	var consolidation, to, booking, toBooking, abandonedBy, abandonReason *string
	var abandonedAt, abandonEntered *time.Time
	var revision int64
	var onBehalf bool
	var requestJSON, shipmentJSON, stepJSON []byte
	err := q.QueryRow(ctx, `SELECT o.kind, o.request_sha256, o.requested_by, o.requested_at, o.entered_at, o.consolidation_id, o.to_consolidation_id,
        o.booking_id, o.to_booking_id, o.state, o.abandoned_by, o.abandon_reason, o.abandoned_at, o.abandon_entered_at, o.revision, o.abandoned_on_behalf, o.request,
        (SELECT coalesce(json_agg(x.shipment_id ORDER BY x.shipment_id), '[]') FROM cargo_ful.execution_operation_shipment x
          WHERE x.tenant_id=o.tenant_id AND x.operation_id=o.operation_id),
        (SELECT coalesce(json_agg(s ORDER BY s.step_no), '[]') FROM cargo_ful.execution_operation_step s
          WHERE s.tenant_id=o.tenant_id AND s.operation_id=o.operation_id)
      FROM cargo_ful.execution_operation o WHERE o.tenant_id=$1 AND o.operation_id=$2`, string(tenant), string(id)).Scan(
		&kind, &st.RequestSHA256, &st.RequestedBy, &st.RequestedAt, &st.EnteredAt, &consolidation, &to, &booking, &toBooking, &state, &abandonedBy,
		&abandonReason, &abandonedAt, &abandonEntered, &revision, &onBehalf, &requestJSON, &shipmentJSON, &stepJSON)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, bentorepo.ErrNotFound
	}
	if err != nil {
		return nil, 0, err
	}
	st.Kind, st.State, st.OnBehalf = ful.OperationKind(kind), ful.OperationState(state), onBehalf
	st.ConsolidationID, st.ToConsolidation, st.BookingID, st.AbandonedBy, st.AbandonReason = deref(consolidation), deref(to), deref(booking),
		deref(abandonedBy), deref(abandonReason)
	st.ToBooking, st.Request = deref(toBooking), string(requestJSON)
	if abandonedAt != nil {
		st.AbandonedAt = abandonedAt.UTC()
	}
	if abandonEntered != nil {
		st.AbandonEntered = abandonEntered.UTC()
	}
	st.RequestedAt, st.EnteredAt = st.RequestedAt.UTC(), st.EnteredAt.UTC()
	var shipments []string
	if err = json.Unmarshal(shipmentJSON, &shipments); err != nil {
		return nil, 0, err
	}
	for _, s := range shipments {
		st.Shipments = append(st.Shipments, ful.ShipmentID(s))
	}
	var steps []operationStepRow
	if err = json.Unmarshal(stepJSON, &steps); err != nil {
		return nil, 0, err
	}
	for _, r := range steps {
		step := ful.OperationStep{No: r.No, Module: r.Module, Command: r.Command, Subject: r.Subject, State: ful.StepState(r.State), Attempt: r.Attempt,
			CommandID: deref(r.CommandID), IssuedBy: deref(r.IssuedBy), Refusal: deref(r.Refusal), ChangedAt: utc(r.ChangedAt), EnteredAt: utc(r.EnteredAt)}
		if len(r.Payload) > 0 && string(r.Payload) != "null" {
			step.Payload = string(r.Payload)
		}
		if r.IssuedAt != nil {
			step.IssuedAt = utc(*r.IssuedAt)
		}
		st.Steps = append(st.Steps, step)
	}
	o, err := ful.RestoreOperation(st)
	return o, revision, err
}

// Insert writes a new operation, its shipments and its steps planned.
func (s OperationStore) Insert(ctx context.Context, o *ful.Operation) (int64, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return 0, err
	}
	st := o.State()
	var revision int64
	err = q.QueryRow(ctx, `INSERT INTO cargo_ful.execution_operation (tenant_id,operation_id,kind,request_sha256,requested_by,requested_at,entered_at,
        consolidation_id,to_consolidation_id,booking_id,state,to_booking_id,request) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13::jsonb) RETURNING revision`,
		string(st.TenantID), string(st.OperationID), string(st.Kind), st.RequestSHA256, st.RequestedBy, st.RequestedAt, st.EnteredAt,
		orNull(st.ConsolidationID), orNull(st.ToConsolidation), orNull(st.BookingID), string(st.State), orNull(st.ToBooking), orNull(st.Request)).Scan(&revision)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "execution_operation_pkey" {
		return 0, bentorepo.ErrAlreadyExists
	}
	if err != nil {
		return 0, err
	}
	for _, sh := range st.Shipments {
		if _, err = q.Exec(ctx, `INSERT INTO cargo_ful.execution_operation_shipment (tenant_id,operation_id,shipment_id) VALUES ($1,$2,$3)`,
			string(st.TenantID), string(st.OperationID), string(sh)); err != nil {
			return 0, err
		}
	}
	for _, step := range st.Steps {
		if _, err = q.Exec(ctx, `INSERT INTO cargo_ful.execution_operation_step (tenant_id,operation_id,step_no,module,command,subject,state,attempt,
            changed_at,entered_at) VALUES ($1,$2,$3,$4,$5,$6,$7,0,$8,$9)`, string(st.TenantID), string(st.OperationID), step.No, step.Module,
			step.Command, step.Subject, string(step.State), step.ChangedAt, step.EnteredAt); err != nil {
			return 0, err
		}
	}
	return revision, nil
}

// Save writes the steps changed since the operation was loaded and its state and abandonment, if the stored revision is
// still the expected one (the transaction is refused otherwise).
func (s OperationStore) Save(ctx context.Context, o *ful.Operation, expected int64) (int64, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return 0, err
	}
	st := o.State()
	for _, step := range o.ChangedSteps() { // the steps first: their rules read the operation before it changes
		tag, err := q.Exec(ctx, `UPDATE cargo_ful.execution_operation_step SET state=$4,attempt=$5,command_id=$6,payload=$7::jsonb,issued_by=$8,issued_at=$9,
            refusal=$10,changed_at=$11,entered_at=$12 WHERE tenant_id=$1 AND operation_id=$2 AND step_no=$3`, string(st.TenantID), string(st.OperationID),
			step.No, string(step.State), step.Attempt, orNull(step.CommandID), orNull(step.Payload), orNull(step.IssuedBy), orNull(step.IssuedAt),
			orNull(step.Refusal), step.ChangedAt, step.EnteredAt)
		if err != nil {
			return 0, err
		}
		if tag.RowsAffected() != 1 {
			return 0, fmt.Errorf("%w: step %d of operation %s", bentorepo.ErrConflict, step.No, st.OperationID)
		}
	}
	var revision int64
	err = q.QueryRow(ctx, `UPDATE cargo_ful.execution_operation SET state=$3,abandoned_by=$5,abandon_reason=$6,abandoned_at=$7,abandon_entered_at=$8,
        abandoned_on_behalf=$9,revision=revision+1,updated_at=now() WHERE tenant_id=$1 AND operation_id=$2 AND revision=$4 RETURNING revision`,
		string(st.TenantID), string(st.OperationID), string(st.State), expected, orNull(st.AbandonedBy), orNull(st.AbandonReason),
		orNull(st.AbandonedAt), orNull(st.AbandonEntered), st.OnBehalf).Scan(&revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, bentorepo.ErrConflict
	}
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.ConstraintName == "execution_operation_not_running" {
		return 0, fmt.Errorf("%w: %s", ful.ErrOperationRunning, st.OperationID)
	}
	if err != nil {
		return 0, err
	}
	return revision, nil
}

// List lists operations by id after the given one, at most limit, optionally of one state, consolidation (either side of
// a change) or shipment.
func (s OperationStore) List(ctx context.Context, tenant ful.TenantID, state, consolidation, shipment string, after ful.OperationID,
	limit int) ([]ful.OperationID, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT o.operation_id FROM cargo_ful.execution_operation o WHERE o.tenant_id=$1 AND o.operation_id > $2
        AND ($3 = '' OR o.state = $3) AND ($4 = '' OR o.consolidation_id = $4 OR o.to_consolidation_id = $4)
        AND ($5 = '' OR EXISTS (SELECT 1 FROM cargo_ful.execution_operation_shipment x WHERE x.tenant_id=o.tenant_id AND x.operation_id=o.operation_id
          AND x.shipment_id=$5))
      ORDER BY o.operation_id LIMIT $6`, string(tenant), string(after), state, consolidation, shipment, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ful.OperationID
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, ful.OperationID(id))
	}
	return out, rows.Err()
}
