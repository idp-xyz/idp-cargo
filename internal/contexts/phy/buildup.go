package phy

import (
	"context"
	"errors"
	"fmt"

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

func (m *Module) CompleteBuildUp(ctx context.Context, cmd api.CompleteBuildUp) (api.Receipt, error) {
	r, err := application.CompleteBuildUp{Deps: m.deps(cmd.TenantID, cmd.CommandID), ULDs: m.ulds}.Handle(ctx, application.CompleteBuildUpCommand{
		ExecutionCommand: executionCommand(cmd.CommandID, cmd.TenantID, cmd.ActorID, cmd.ExecutionID, cmd.ExpectedRevision, cmd.OccurredAt),
		ContourPassed:    cmd.ContourPassed, Contour: cmd.Contour, PositionPending: cmd.PositionPending, SecuritySeal: cmd.SecuritySeal,
		TagDestination: cmd.TagDestination, Tag: evidence(cmd.Tag)})
	return toReceipt(r, err)
}

// BookingAllowance asks the composition root for a booking's allowance; a refusal or a booking it does not find is the
// booking not in force.
func (u uldLimits) BookingAllowance(ctx context.Context, tenant domain.TenantID, consolidation domain.ConsolidationID,
	booking string) (application.BookingAllowance, error) {
	got, err := u.ResolveBookingAllowance(ctx, api.ResolveBookingAllowance{TenantID: string(tenant), ConsolidationID: string(consolidation),
		BookingID: booking})
	if errors.Is(err, api.ErrNotFound) {
		return application.BookingAllowance{}, nil
	}
	if err != nil {
		return application.BookingAllowance{}, fmt.Errorf("booking %s's allowance: %w", booking, err)
	}
	return application.BookingAllowance{InForce: got.InForce, Allowance: got.Allowance, Bookings: got.Bookings}, nil
}

// buildUpView is a build-up's records, nil for another execution.
func buildUpView(st domain.LoadExecutionState) *api.BuildUp {
	if st.Kind != domain.ExecutionBuildUp {
		return nil
	}
	b := st.BuildUp
	out := &api.BuildUp{ULDs: []api.BuildUpULD{}, Checks: []api.ServiceabilityCheck{}, Weighings: []api.BuildUpWeighing{}}
	for _, u := range b.ULDs {
		out.ULDs = append(out.ULDs, api.BuildUpULD{No: u.No, ULDNumber: u.Number, Owner: u.Owner, TareKg: u.TareKg, TareIncludesNets: u.TareIncludesNets,
			NetsKg: u.NetsKg, StrapsKg: u.StrapsKg, MarkedMaxGrossKg: u.MarkedMaxGrossKg, By: u.By, At: u.At, EnteredAt: u.EnteredAt})
	}
	for _, c := range b.Checks {
		out.Checks = append(out.Checks, api.ServiceabilityCheck{No: c.No, Passed: c.Passed, Note: c.Note, Evidence: evidenceView(c.Evidence), By: c.By,
			At: c.At, EnteredAt: c.EnteredAt})
	}
	for _, w := range b.Weighings {
		out.Weighings = append(out.Weighings, api.BuildUpWeighing{No: w.No, GrossKg: w.GrossKg, Scale: w.Scale, Ticket: evidenceView(w.Ticket),
			ExpectedKg: w.ExpectedKg, ToleranceKg: w.ToleranceKg, Estimated: w.Estimated, Variance: w.Variance, SettingsVersion: w.SettingsVersion,
			By: w.By, At: w.At, EnteredAt: w.EnteredAt, AcceptedBy: w.AcceptedBy, AcceptedAt: w.AcceptedAt, AcceptReason: w.AcceptReason})
	}
	if c := b.Completion; c != nil {
		out.Completion = &api.BuildUpCompletion{ContourPassed: c.ContourPassed, Contour: c.Contour, PositionPending: c.PositionPending,
			SecuritySeal: c.SecuritySeal, TagDestination: c.TagDestination, GrossKg: c.GrossKg, CargoKg: c.CargoKg, ChargeableKg: c.ChargeableKg,
			DeductedTareKg: c.DeductedTareKg, AllowanceUnverified: c.AllowanceUnverified, LimitKg: c.LimitKg, LimitSource: c.LimitSource, By: c.By,
			At: c.At, EnteredAt: c.EnteredAt}
	}
	return out
}
