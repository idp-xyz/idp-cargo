package evt

import (
	"context"
	"slices"

	"go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	"go.idp.xyz/idp-cargo/internal/contexts/evt/internal/adapters/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/evt/internal/application"
	"go.idp.xyz/idp-cargo/internal/contexts/evt/internal/domain"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
)

// Exception cases (V2.144).

var (
	_ api.CaseCommands = (*Module)(nil)
	_ api.CaseQueries  = (*Module)(nil)
)

func (m *Module) caseDeps(tenant, commandID string) application.Deps {
	d := m.deps(tenant, commandID)
	d.Cases = postgres.CaseStore{DB: m.db}
	return d
}

func caseReceipt(r application.Receipt, err error) (api.CaseReceipt, error) {
	if err != nil {
		return api.CaseReceipt{}, wrap(err)
	}
	return api.CaseReceipt{CommandID: r.CommandID, CaseID: r.CaseID, NewRevision: int64(r.Revision)}, nil
}

func (m *Module) TakeCase(ctx context.Context, cmd api.TakeCase) (api.CaseReceipt, error) {
	return caseReceipt(m.caseDeps(cmd.TenantID, cmd.CommandID).TakeCase(ctx, cmd))
}

func (m *Module) AssignCase(ctx context.Context, cmd api.AssignCase) (api.CaseReceipt, error) {
	return caseReceipt(m.caseDeps(cmd.TenantID, cmd.CommandID).AssignCase(ctx, cmd))
}

func (m *Module) NoteCase(ctx context.Context, cmd api.NoteCase) (api.CaseReceipt, error) {
	return caseReceipt(m.caseDeps(cmd.TenantID, cmd.CommandID).NoteCase(ctx, cmd))
}

func (m *Module) CancelCase(ctx context.Context, cmd api.CancelCase) (api.CaseReceipt, error) {
	return caseReceipt(m.caseDeps(cmd.TenantID, cmd.CommandID).CancelCase(ctx, cmd))
}

// ReconcileCases brings a scope's cases to the triggers the platform found there (the platform's command, V2.144).
func (m *Module) ReconcileCases(ctx context.Context, cmd api.ReconcileCases) (api.Reconciled, error) {
	out, err := m.caseDeps(cmd.TenantID, "reconcile").ReconcileCases(ctx, cmd)
	return out, wrap(err)
}

func (m *Module) caseQueries(tenant string) application.CaseQueries {
	return application.CaseQueries{Tx: bento.TenantTransactor{DB: m.db, Tenant: tenant, Snapshot: true}, Cases: postgres.CaseStore{DB: m.db}}
}

func (m *Module) GetExceptionCase(ctx context.Context, q api.GetExceptionCase) (api.ExceptionCase, error) {
	k, err := m.caseQueries(q.TenantID).Get(ctx, q.TenantID, q.CaseID)
	if err != nil {
		return api.ExceptionCase{}, wrap(err)
	}
	return caseView(k), nil
}

func (m *Module) ListExceptionCases(ctx context.Context, q api.ListExceptionCases) ([]api.ExceptionCase, error) {
	list, err := m.caseQueries(q.TenantID).List(ctx, q)
	if err != nil {
		return nil, wrap(err)
	}
	out := make([]api.ExceptionCase, len(list))
	for i, k := range list {
		out[i] = caseView(k)
	}
	return out, nil
}

// caseView is a case as the api shows it.
func caseView(k domain.Case) api.ExceptionCase {
	out := api.ExceptionCase{TenantID: k.TenantID, CaseID: k.ID, Revision: int64(k.Revision()), Key: k.Key, Occurrence: k.Occurrence, Kind: k.Kind, Severity: k.Severity(),
		Status: k.Status(), Assignee: k.Assignee(), Role: k.Role, SubjectKind: k.SubjectKind, SubjectID: k.SubjectID, ConsolidationID: k.ConsolidationID,
		Shipments: slices.Clone(k.Shipments), Why: k.Why, Where: k.Where, Since: k.Since, OpenedAt: k.OpenedAt()}
	if at, closed := k.ClosedAt(); closed {
		out.ClosedAt = &at
	}
	if !k.DueAt.IsZero() {
		due := k.DueAt
		out.DueAt, out.DuePassed = &due, k.DuePassed()
	}
	for _, e := range k.Events {
		out.Events = append(out.Events, api.CaseEvent{No: e.No, Kind: e.Kind, Actor: e.Actor, Assignee: e.Assignee, Severity: e.Severity, Reason: e.Reason,
			At: e.At, EnteredAt: e.EnteredAt})
	}
	return out
}
