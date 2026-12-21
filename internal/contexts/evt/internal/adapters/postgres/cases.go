package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	app "go.idp.xyz/idp-cargo/internal/contexts/evt/internal/application"
	evt "go.idp.xyz/idp-cargo/internal/contexts/evt/internal/domain"
)

// CaseStore reads and writes cargo_evt.exception_case and cargo_evt.case_event.
type CaseStore struct{ DB *bentopg.DB }

var _ app.CaseStore = CaseStore{}

const selectCase = `SELECT c.case_id, c.trigger_key, c.occurrence, c.kind, c.role, c.subject_kind, c.subject_id, coalesce(c.consolidation_id, ''), c.shipments, c.why,
    c.where_to, c.since, c.due_at FROM cargo_evt.exception_case c WHERE c.tenant_id = $1 AND `

// cases reads the cases a condition selects, with their events, in the order the condition gives.
func (s CaseStore) cases(ctx context.Context, tenant, where string, args ...any) ([]evt.Case, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, selectCase+where, append([]any{tenant}, args...)...)
	if err != nil {
		return nil, err
	}
	var out []evt.Case
	for rows.Next() {
		k := evt.Case{TenantID: tenant}
		var due *time.Time
		if err := rows.Scan(&k.ID, &k.Key, &k.Occurrence, &k.Kind, &k.Role, &k.SubjectKind, &k.SubjectID, &k.ConsolidationID, &k.Shipments, &k.Why, &k.Where,
			&k.Since, &due); err != nil {
			rows.Close()
			return nil, err
		}
		k.Since = k.Since.UTC()
		if due != nil {
			k.DueAt = due.UTC()
		}
		out = append(out, k)
	}
	rows.Close()
	if err := rows.Err(); err != nil || len(out) == 0 {
		return out, err
	}
	ids := make([]string, len(out))
	at := map[string]int{}
	for i, k := range out {
		ids[i], at[k.ID] = k.ID, i
	}
	events, err := q.Query(ctx, `SELECT case_id, event_no, kind, actor, coalesce(assignee, ''), coalesce(severity, ''), coalesce(reason, ''), at, entered_at
        FROM cargo_evt.case_event WHERE tenant_id = $1 AND case_id = ANY($2) ORDER BY case_id, event_no`, tenant, ids)
	if err != nil {
		return nil, err
	}
	defer events.Close()
	for events.Next() {
		var id string
		var e evt.CaseEvent
		if err := events.Scan(&id, &e.No, &e.Kind, &e.Actor, &e.Assignee, &e.Severity, &e.Reason, &e.At, &e.EnteredAt); err != nil {
			return nil, err
		}
		e.At, e.EnteredAt = e.At.UTC(), e.EnteredAt.UTC()
		out[at[id]].Events = append(out[at[id]].Events, e)
	}
	if err := events.Err(); err != nil {
		return nil, err
	}
	for i, k := range out {
		if out[i], err = evt.Restore(k); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s CaseStore) Get(ctx context.Context, tenant, id string) (evt.Case, bool, error) {
	list, err := s.cases(ctx, tenant, `c.case_id = $2`, id)
	if err != nil || len(list) == 0 {
		return evt.Case{}, false, err
	}
	return list[0], true, nil
}

func (s CaseStore) ByKeys(ctx context.Context, tenant string, keys []string) ([]evt.Case, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	return s.cases(ctx, tenant, `c.trigger_key = ANY($2) ORDER BY c.trigger_key, c.occurrence`, keys) // every occurrence
}

// OfScope reads a scope's cases: a consolidation's (its offloads, its capacity changes, its own conflicts), or a
// shipment's own (its conflicts), wherever the shipment is (V2.144; the owner's twenty-ninth decision, 1).
func (s CaseStore) OfScope(ctx context.Context, tenant, kind, id string) ([]evt.Case, error) {
	if kind == api.SubjectConsolidation {
		return s.cases(ctx, tenant, `c.consolidation_id = $2 ORDER BY c.case_id`, id)
	}
	return s.cases(ctx, tenant, `c.subject_kind = 'SHIPMENT' AND c.subject_id = $2 ORDER BY c.case_id`, id)
}

// List reads cases: of a consolidation, of a shipment (as its subject or among its houses), of a role; open ones only
// unless All; the latest opened first.
func (s CaseStore) List(ctx context.Context, tenant string, f api.ListExceptionCases) ([]evt.Case, error) {
	var where []string
	args := []any{}
	arg := func(v any) string { args = append(args, v); return fmt.Sprintf("$%d", len(args)+1) }
	switch {
	case f.ConsolidationID != "" && len(f.Houses) > 0:
		where = append(where, fmt.Sprintf("(c.consolidation_id = %s OR (c.subject_kind = 'SHIPMENT' AND c.subject_id = ANY(%s)))", arg(f.ConsolidationID), arg(f.Houses)))
	case f.ConsolidationID != "":
		where = append(where, "c.consolidation_id = "+arg(f.ConsolidationID))
	}
	if f.ShipmentID != "" {
		p := arg(f.ShipmentID)
		where = append(where, fmt.Sprintf("((c.subject_kind = 'SHIPMENT' AND c.subject_id = %s) OR %s = ANY(c.shipments))", p, p))
	}
	if f.Role != "" {
		where = append(where, "c.role = "+arg(f.Role))
	}
	if !f.All {
		where = append(where, `NOT EXISTS (SELECT 1 FROM cargo_evt.case_event e WHERE e.tenant_id = c.tenant_id AND e.case_id = c.case_id
            AND e.kind IN ('RESOLVED','CANCELLED'))`)
	}
	if len(where) == 0 {
		where = append(where, "true")
	}
	return s.cases(ctx, tenant, strings.Join(where, " AND ")+` ORDER BY (SELECT e.at FROM cargo_evt.case_event e WHERE e.tenant_id = c.tenant_id
        AND e.case_id = c.case_id AND e.event_no = 1) DESC, c.case_id LIMIT `+arg(f.Limit), args...)
}

func nullText(s string) any {
	if s == "" {
		return nil
	}
	return s
}

// Insert writes a case with its opening. The case of a key written meanwhile is ErrWrittenMeanwhile.
func (s CaseStore) Insert(ctx context.Context, k evt.Case) error {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return err
	}
	shipments := k.Shipments
	if shipments == nil {
		shipments = []string{}
	}
	var due any
	if !k.DueAt.IsZero() {
		due = k.DueAt
	}
	_, err = q.Exec(ctx, `INSERT INTO cargo_evt.exception_case (tenant_id,case_id,trigger_key,kind,role,subject_kind,subject_id,consolidation_id,shipments,why,
        where_to,since,entered_at,due_at,occurrence) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`, k.TenantID, k.ID, k.Key, k.Kind, k.Role,
		k.SubjectKind, k.SubjectID, nullText(k.ConsolidationID), shipments, k.Why, k.Where, k.Since, k.Events[0].EnteredAt, due, max(k.Occurrence, 1))
	if violates(err, "23505", "exception_case_pkey") || violates(err, "23505", "exception_case_once") {
		return app.ErrWrittenMeanwhile
	}
	if err != nil {
		return err
	}
	return s.Append(ctx, k.TenantID, k.ID, k.Events[0])
}

// Append writes an event of a case. The number taken meanwhile by another event is ErrCaseRevision.
func (s CaseStore) Append(ctx context.Context, tenant, caseID string, e evt.CaseEvent) error {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `INSERT INTO cargo_evt.case_event (tenant_id,case_id,event_no,kind,actor,assignee,severity,reason,at,entered_at)
        VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, tenant, caseID, e.No, e.Kind, e.Actor, nullText(e.Assignee), nullText(e.Severity), nullText(e.Reason),
		e.At, e.EnteredAt)
	var pg *pgconn.PgError
	switch {
	case violates(err, "23505", "case_event_pkey"):
		return fmt.Errorf("%w: case %s, event %d", app.ErrCaseRevision, caseID, e.No)
	case errors.As(err, &pg) && pg.Code == "23514" && strings.HasPrefix(pg.ConstraintName, "case_event_"):
		return fmt.Errorf("%w: %s", evt.ErrCaseChange, pg.Message) // the domain's rules, held by the database too
	}
	return err
}
