package phy

import (
	"context"

	"go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	"go.idp.xyz/idp-cargo/internal/contexts/phy/internal/application"
	"go.idp.xyz/idp-cargo/internal/contexts/phy/internal/domain"
)

var _ api.BuildUpCommands = (*Module)(nil)

// The build-up's commands (V2.122).

func (m *Module) RecordBuildUpULD(ctx context.Context, cmd api.RecordBuildUpULD) (api.Receipt, error) {
	r, err := application.RecordBuildUpULD{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx, application.RecordBuildUpULDCommand{
		ExecutionCommand: executionCommand(cmd.CommandID, cmd.TenantID, cmd.ActorID, cmd.ExecutionID, cmd.ExpectedRevision, cmd.OccurredAt),
		ULDNumber:        cmd.ULDNumber, Owner: cmd.Owner, TareKg: cmd.TareKg, TareIncludesNets: cmd.TareIncludesNets, NetsKg: cmd.NetsKg,
		StrapsKg: cmd.StrapsKg, MarkedMaxGrossKg: cmd.MarkedMaxGrossKg})
	return toReceipt(r, err)
}

func (m *Module) RecordServiceabilityCheck(ctx context.Context, cmd api.RecordServiceabilityCheck) (api.Receipt, error) {
	r, err := application.RecordServiceabilityCheck{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx, application.RecordServiceabilityCheckCommand{
		ExecutionCommand: executionCommand(cmd.CommandID, cmd.TenantID, cmd.ActorID, cmd.ExecutionID, cmd.ExpectedRevision, cmd.OccurredAt),
		Passed:           cmd.Passed, Note: cmd.Note, Evidence: evidence(cmd.Evidence)})
	return toReceipt(r, err)
}

func (m *Module) WeighBuildUp(ctx context.Context, cmd api.WeighBuildUp) (api.Receipt, error) {
	r, err := application.WeighBuildUp{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx, application.WeighBuildUpCommand{
		ExecutionCommand: executionCommand(cmd.CommandID, cmd.TenantID, cmd.ActorID, cmd.ExecutionID, cmd.ExpectedRevision, cmd.OccurredAt),
		GrossKg:          cmd.GrossKg, Scale: cmd.Scale, Ticket: evidence(cmd.Ticket)})
	return toReceipt(r, err)
}

func (m *Module) AcceptBuildUpWeighing(ctx context.Context, cmd api.AcceptBuildUpWeighing) (api.Receipt, error) {
	r, err := application.AcceptBuildUpWeighing{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx, application.AcceptBuildUpWeighingCommand{
		ExecutionCommand: executionCommand(cmd.CommandID, cmd.TenantID, cmd.ActorID, cmd.ExecutionID, cmd.ExpectedRevision, cmd.OccurredAt),
		WeighingNo:       cmd.WeighingNo, Reason: cmd.Reason})
	return toReceipt(r, err)
}

func (m *Module) AcceptUnloadWeighing(ctx context.Context, cmd api.AcceptUnloadWeighing) (api.Receipt, error) {
	r, err := application.AcceptUnloadWeighing{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx, application.AcceptUnloadWeighingCommand{
		ExecutionCommand: executionCommand(cmd.CommandID, cmd.TenantID, cmd.ActorID, cmd.ExecutionID, cmd.ExpectedRevision, cmd.OccurredAt),
		ReversalNo:       cmd.ReversalNo, Reason: cmd.Reason})
	return toReceipt(r, err)
}

func (m *Module) ReopenBuildUp(ctx context.Context, cmd api.ReopenBuildUp) (api.Receipt, error) {
	r, err := application.ReopenBuildUp{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx, application.ReopenBuildUpCommand{
		ExecutionCommand: executionCommand(cmd.CommandID, cmd.TenantID, cmd.ActorID, cmd.ExecutionID, cmd.ExpectedRevision, cmd.OccurredAt),
		Reason:           cmd.Reason})
	return toReceipt(r, err)
}

func (m *Module) CompleteBuildUp(ctx context.Context, cmd api.CompleteBuildUp) (api.Receipt, error) {
	r, err := application.CompleteBuildUp{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx, application.CompleteBuildUpCommand{
		ExecutionCommand: executionCommand(cmd.CommandID, cmd.TenantID, cmd.ActorID, cmd.ExecutionID, cmd.ExpectedRevision, cmd.OccurredAt),
		ContourPassed:    cmd.ContourPassed, Contour: cmd.Contour, PositionPending: cmd.PositionPending, SecuritySeal: cmd.SecuritySeal,
		TagDestination: cmd.TagDestination, Tag: evidence(cmd.Tag), CargoAircraftOnly: cmd.CargoAircraftOnly})
	return toReceipt(r, err)
}

func (m *Module) TakeBackULD(ctx context.Context, cmd api.TakeBackULD) (api.Receipt, error) {
	r, err := application.TakeBackULD{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx, application.TakeBackULDCommand{
		ExecutionCommand: executionCommand(cmd.CommandID, cmd.TenantID, cmd.ActorID, cmd.ExecutionID, cmd.ExpectedRevision, cmd.OccurredAt),
		Reason:           cmd.Reason, Evidence: evidence(cmd.Evidence)})
	return toReceipt(r, err)
}

func (m *Module) RecordULDReweighing(ctx context.Context, cmd api.RecordULDReweighing) (api.Receipt, error) {
	r, err := application.RecordULDReweighing{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx, application.RecordULDReweighingCommand{
		ExecutionCommand: executionCommand(cmd.CommandID, cmd.TenantID, cmd.ActorID, cmd.ExecutionID, cmd.ExpectedRevision, cmd.OccurredAt),
		GrossKg:          cmd.GrossKg, WeighedBy: cmd.WeighedBy, Evidence: evidence(cmd.Evidence)})
	return toReceipt(r, err)
}

func (m *Module) AcceptULDReweighing(ctx context.Context, cmd api.AcceptULDReweighing) (api.Receipt, error) {
	r, err := application.AcceptULDReweighing{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx, application.AcceptULDReweighingCommand{
		ExecutionCommand: executionCommand(cmd.CommandID, cmd.TenantID, cmd.ActorID, cmd.ExecutionID, cmd.ExpectedRevision, cmd.OccurredAt),
		ReweighingNo:     cmd.ReweighingNo, Reason: cmd.Reason})
	return toReceipt(r, err)
}

// buildUpView is a build-up's records, nil for another execution.
func buildUpView(st domain.LoadExecutionState) *api.BuildUp {
	if st.Kind != domain.ExecutionBuildUp {
		return nil
	}
	b := st.BuildUp
	out := &api.BuildUp{ULDs: []api.BuildUpULD{}, Checks: []api.ServiceabilityCheck{}, Weighings: []api.BuildUpWeighing{},
		Completions: []api.BuildUpCompletion{}, Reopens: []api.BuildUpReopen{}, HandOvers: []api.ULDHandOver{}, TakeBacks: []api.ULDTakeBack{},
		Reweighings: []api.ULDReweighing{}}
	for _, u := range b.ULDs {
		out.ULDs = append(out.ULDs, api.BuildUpULD{No: u.No, ULDNumber: u.Number, Owner: u.Owner, TareKg: u.TareKg, TareIncludesNets: u.TareIncludesNets,
			NetsKg: u.NetsKg, StrapsKg: u.StrapsKg, MarkedMaxGrossKg: u.MarkedMaxGrossKg, By: u.By, At: u.At, EnteredAt: u.EnteredAt})
	}
	for _, c := range b.Checks {
		out.Checks = append(out.Checks, api.ServiceabilityCheck{No: c.No, ULDNo: c.ULDNo, Passed: c.Passed, Note: c.Note, Evidence: evidenceView(c.Evidence), By: c.By,
			At: c.At, EnteredAt: c.EnteredAt})
	}
	for _, w := range b.Weighings {
		out.Weighings = append(out.Weighings, api.BuildUpWeighing{No: w.No, GrossKg: w.GrossKg, Scale: w.Scale, Ticket: evidenceView(w.Ticket),
			ExpectedKg: w.ExpectedKg, ToleranceKg: w.ToleranceKg, Estimated: w.Estimated, Variance: w.Variance, SettingsVersion: w.SettingsVersion,
			By: w.By, At: w.At, EnteredAt: w.EnteredAt, AcceptedBy: w.AcceptedBy, AcceptedAt: w.AcceptedAt, AcceptReason: w.AcceptReason})
	}
	for _, c := range b.Completions {
		out.Completions = append(out.Completions, api.BuildUpCompletion{No: c.No, CargoAircraftOnly: c.CargoAircraftOnly, ContourPassed: c.ContourPassed, Contour: c.Contour,
			PositionPending: c.PositionPending, SecuritySeal: c.SecuritySeal, TagDestination: c.TagDestination, GrossKg: c.GrossKg, CargoKg: c.CargoKg,
			ChargeableKg: c.ChargeableKg, DeductedTareKg: c.DeductedTareKg, AllowanceUnverified: c.AllowanceUnverified, LimitKg: c.LimitKg,
			LimitSource: c.LimitSource, By: c.By, At: c.At, EnteredAt: c.EnteredAt})
	}
	for _, r := range b.Reopens {
		out.Reopens = append(out.Reopens, api.BuildUpReopen{No: r.No, Reason: r.Reason, By: r.By, At: r.At, EnteredAt: r.EnteredAt,
			Tag: evidenceView(r.Tag), ClosedBy: r.ClosedBy, ClosedAt: r.ClosedAt})
	}
	for _, h := range b.HandOvers {
		out.HandOvers = append(out.HandOvers, api.ULDHandOver{CompletionNo: h.CompletionNo, Evidence: evidenceView(h.Evidence), By: h.By, At: h.At,
			EnteredAt: h.EnteredAt})
	}
	for _, k := range b.TakeBacks {
		out.TakeBacks = append(out.TakeBacks, api.ULDTakeBack{CompletionNo: k.CompletionNo, Reason: k.Reason, Evidence: evidenceView(k.Evidence), By: k.By,
			At: k.At, EnteredAt: k.EnteredAt})
	}
	for _, w := range b.Reweighings {
		out.Reweighings = append(out.Reweighings, api.ULDReweighing{No: w.No, CompletionNo: w.CompletionNo, WeighedBy: w.WeighedBy,
			Evidence: evidenceView(w.Evidence), GrossKg: w.GrossKg, TareKg: w.TareKg, NetsKg: w.NetsKg, CargoKg: w.CargoKg, ExpectedGrams: w.ExpectedGrams,
			ToleranceGrams: w.ToleranceGrams, Variance: w.Variance, SettingsVersion: w.SettingsVersion, By: w.By, At: w.At, EnteredAt: w.EnteredAt,
			AcceptedBy: w.AcceptedBy, AcceptedAt: w.AcceptedAt, AcceptReason: w.AcceptReason})
	}
	if _, completed := b.Completed(); completed {
		current := out.Completions[len(out.Completions)-1]
		out.Completion = &current
	}
	if x, err := domain.RestoreLoadExecution(st); err == nil {
		if w, covers := x.EffectiveWeight(); w.CompletionNo > 0 {
			out.Effective = &api.ULDEffectiveWeight{CompletionNo: w.CompletionNo, ReweighingNo: w.ReweighingNo, GrossKg: w.GrossKg, CargoKg: w.CargoKg,
				Covers: covers, EstimatedCargoGrams: x.EstimatedCargo()}
		}
	}
	return out
}
