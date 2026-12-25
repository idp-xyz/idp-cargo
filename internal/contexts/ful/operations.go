package ful

import (
	"context"

	"go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	"go.idp.xyz/idp-cargo/internal/contexts/ful/internal/application"
	"go.idp.xyz/idp-cargo/internal/contexts/ful/internal/domain"
)

// One-step operations' records (V2.114): see api.ExecutionOperationCommands.

var (
	_ api.ExecutionOperationCommands = (*Module)(nil)
	_ api.ExecutionOperationQueries  = (*Module)(nil)
)

func (m *Module) StartExecutionOperation(ctx context.Context, cmd api.StartExecutionOperation) (api.OperationReceipt, error) {
	r := domain.OperationRequest{Kind: domain.OperationKind(cmd.Kind), RequestSHA256: cmd.RequestSHA256, Request: cmd.Request, ConsolidationID: cmd.ConsolidationID,
		ToConsolidation: cmd.ToConsolidationID, BookingID: cmd.BookingID, ToBooking: cmd.ToBookingID}
	for _, s := range cmd.Shipments {
		r.Shipments = append(r.Shipments, domain.ShipmentID(s))
	}
	for _, s := range cmd.Steps {
		r.Steps = append(r.Steps, domain.PlannedStep{Module: s.Module, Command: s.Command, Subject: s.Subject})
	}
	receipt, err := m.deps(cmd.TenantID, cmd.CommandID).StartOperation(ctx, application.StartOperationCommand{CommandID: cmd.CommandID,
		Scope: scope(cmd.TenantID, cmd.ActorID), OperationID: domain.OperationID(cmd.OperationID), Request: r, OccurredAt: stored(cmd.OccurredAt)})
	return toOperationReceipt(receipt, err)
}

func (m *Module) IssueOperationStep(ctx context.Context, cmd api.IssueOperationStep) (api.OperationReceipt, error) {
	receipt, err := m.deps(cmd.TenantID, cmd.CommandID).RecordOperationStep(ctx, application.OperationStepCommand{CommandID: cmd.CommandID,
		Scope: scope(cmd.TenantID, cmd.ActorID), OperationID: domain.OperationID(cmd.OperationID), ExpectedRevision: cmd.ExpectedRevision,
		StepNo: cmd.StepNo, Issue: true, StepCommandID: cmd.StepCommandID, Payload: cmd.Payload, OccurredAt: stored(cmd.OccurredAt)})
	return toOperationReceipt(receipt, err)
}

func (m *Module) RecordOperationStepOutcome(ctx context.Context, cmd api.RecordOperationStepOutcome) (api.OperationReceipt, error) {
	receipt, err := m.deps(cmd.TenantID, cmd.CommandID).RecordOperationStep(ctx, application.OperationStepCommand{CommandID: cmd.CommandID,
		Scope: scope(cmd.TenantID, cmd.ActorID), OperationID: domain.OperationID(cmd.OperationID), ExpectedRevision: cmd.ExpectedRevision,
		StepNo: cmd.StepNo, Refusal: cmd.Refusal, Again: cmd.Again, OccurredAt: stored(cmd.OccurredAt)})
	return toOperationReceipt(receipt, err)
}

func (m *Module) AbandonExecutionOperation(ctx context.Context, cmd api.AbandonExecutionOperation) (api.OperationReceipt, error) {
	receipt, err := m.deps(cmd.TenantID, cmd.CommandID).AbandonOperation(ctx, application.AbandonOperationCommand{CommandID: cmd.CommandID,
		Scope: scope(cmd.TenantID, cmd.ActorID), OperationID: domain.OperationID(cmd.OperationID), ExpectedRevision: cmd.ExpectedRevision,
		Reason: cmd.Reason, OccurredAt: stored(cmd.OccurredAt)})
	return toOperationReceipt(receipt, err)
}

func (m *Module) GetExecutionOperation(ctx context.Context, q api.GetExecutionOperation) (api.ExecutionOperation, error) {
	if q.TenantID == "" || q.OperationID == "" {
		return api.ExecutionOperation{}, classify(application.ErrInvalidQuery)
	}
	o, revision, err := m.deps(q.TenantID, "").ReadOperation(ctx, domain.TenantID(q.TenantID), domain.OperationID(q.OperationID))
	if err != nil {
		return api.ExecutionOperation{}, classify(err)
	}
	return operationView(o, revision), nil
}

func (m *Module) ListExecutionOperations(ctx context.Context, q api.ListExecutionOperations) ([]api.ExecutionOperation, error) {
	if q.Limit == 0 {
		q.Limit = 50
	}
	if q.TenantID == "" {
		return nil, classify(application.ErrInvalidQuery)
	}
	ops, revisions, err := m.deps(q.TenantID, "").ListOperations(ctx, domain.TenantID(q.TenantID), q.State, q.ConsolidationID, q.ShipmentID,
		domain.OperationID(q.After), q.Limit)
	if err != nil {
		return nil, classify(err)
	}
	out := []api.ExecutionOperation{}
	for i, o := range ops {
		out = append(out, operationView(o, revisions[i]))
	}
	return out, nil
}

func operationView(o *domain.Operation, revision int64) api.ExecutionOperation {
	st := o.State()
	v := api.ExecutionOperation{TenantID: string(st.TenantID), OperationID: string(st.OperationID), Revision: revision, Kind: string(st.Kind),
		State: string(st.State), RequestSHA256: st.RequestSHA256, Request: st.Request, RequestedBy: st.RequestedBy, RequestedAt: st.RequestedAt,
		ConsolidationID: st.ConsolidationID, ToConsolidationID: st.ToConsolidation, BookingID: st.BookingID, ToBookingID: st.ToBooking, Shipments: []string{},
		AbandonedBy: st.AbandonedBy, AbandonedOnBehalf: st.OnBehalf, AbandonReason: st.AbandonReason, AbandonedAt: st.AbandonedAt}
	for _, s := range st.Shipments {
		v.Shipments = append(v.Shipments, string(s))
	}
	for _, s := range st.Steps {
		v.Steps = append(v.Steps, api.ExecutionOperationStep{No: s.No, Module: s.Module, Command: s.Command, Subject: s.Subject, State: string(s.State),
			Attempt: s.Attempt, CommandID: s.CommandID, Payload: s.Payload, IssuedBy: s.IssuedBy, IssuedAt: s.IssuedAt, Refusal: s.Refusal,
			ChangedAt: s.ChangedAt})
	}
	if next, more := o.Next(); more {
		v.NextStep = next.No
	}
	return v
}

func toOperationReceipt(r application.Receipt, err error) (api.OperationReceipt, error) {
	if err != nil {
		return api.OperationReceipt{}, classify(err)
	}
	return api.OperationReceipt{CommandID: r.CommandID, OperationID: string(r.OperationID), NewRevision: r.NewRevision}, nil
}
