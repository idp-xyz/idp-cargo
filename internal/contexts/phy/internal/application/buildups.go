package application

import (
	"context"
	"slices"

	phy "go.idp.xyz/idp-cargo/internal/contexts/phy/internal/domain"
)

// The build-up of a ULD (V2.122, stage 5): opened with OpenLoadExecution (kind BUILD_UP, the ULD's unit), started,
// loaded and unloaded as a stuffing is, and recorded and completed by the commands here. Recording the ULD, its check
// and its weighings is part of the work on the floor (phy:RecordBuildUp); accepting a weight discrepancy is a decision
// (phy:AcceptBuildUpWeighing); the completion closes the build-up (phy:CompleteBuildUp), and reopening a completed ULD
// to rework it undoes that (phy:ReopenBuildUp).
const (
	ActionRecordBuildUp         Action = "RecordBuildUp"
	ActionAcceptBuildUpWeighing Action = "AcceptBuildUpWeighing"
	ActionCompleteBuildUp       Action = "CompleteBuildUp"
	ActionReopenBuildUp         Action = "ReopenBuildUp"
)

type RecordBuildUpULDCommand struct {
	ExecutionCommand
	ULDNumber        string
	Owner            string
	TareKg           int64
	TareIncludesNets bool
	NetsKg           int64
	StrapsKg         int64
	MarkedMaxGrossKg int64
}

// RecordBuildUpULD records the ULD a build-up fills; the receipt's item is the record's number.
type RecordBuildUpULD struct{ Deps }

func (h RecordBuildUpULD) Handle(ctx context.Context, c RecordBuildUpULDCommand) (Receipt, error) {
	return h.execute(ctx, c.ExecutionCommand, c, ActionRecordBuildUp, func(_ context.Context, consol *phy.Consolidation, x *phy.LoadExecution) (int, error) {
		return x.RecordBuildUp(consol, phy.BuildUpULD{Number: c.ULDNumber, Owner: c.Owner, TareKg: c.TareKg, TareIncludesNets: c.TareIncludesNets,
			NetsKg: c.NetsKg, StrapsKg: c.StrapsKg, MarkedMaxGrossKg: c.MarkedMaxGrossKg}, c.Scope.ActorID, c.OccurredAt)
	})
}

type RecordServiceabilityCheckCommand struct {
	ExecutionCommand
	Passed   bool
	Note     string
	Evidence phy.Evidence
}

// RecordServiceabilityCheck records the check of the ULD before use; the receipt's item is the check's number.
type RecordServiceabilityCheck struct{ Deps }

func (h RecordServiceabilityCheck) Handle(ctx context.Context, c RecordServiceabilityCheckCommand) (Receipt, error) {
	return h.execute(ctx, c.ExecutionCommand, c, ActionRecordBuildUp, func(_ context.Context, _ *phy.Consolidation, x *phy.LoadExecution) (int, error) {
		return x.RecordServiceabilityCheck(c.Passed, c.Note, c.Evidence, c.Scope.ActorID, c.OccurredAt)
	})
}

type WeighBuildUpCommand struct {
	ExecutionCommand
	GrossKg int64
	Scale   string
	Ticket  phy.Evidence
}

// WeighBuildUp records a weighing of the built ULD under the tolerance in force when PHY records it (phy.P3 and
// phy.P4, V2.120): the settings lock is taken in shared mode before the consolidation's and the execution's, as a
// receipt's completion takes it before the lot's, and the weighing is entered at the time read under it. The receipt's
// item is the weighing's number.
type WeighBuildUp struct{ Deps }

func (h WeighBuildUp) Handle(ctx context.Context, c WeighBuildUpCommand) (Receipt, error) {
	hash, entered, consolidation, stored, replayed, err := h.executionCommand(ctx, c.Scope, c.CommandID, c.OccurredAt, c, ActionRecordBuildUp, c.ExecutionID)
	if err != nil || replayed {
		return stored, err
	}
	return h.write(ctx, c.Scope, c.CommandID, hash, func(txCtx context.Context) (Receipt, aggregate, error) {
		tol, at, err := h.TolerancesNow(txCtx, c.Scope.TenantID, entered)
		if err != nil {
			return Receipt{}, nil, err
		}
		if _, _, err = h.Consolidations.LoadShared(txCtx, c.Scope.TenantID, consolidation); err != nil {
			return Receipt{}, nil, err
		}
		x, revision, err := h.Executions.Load(txCtx, c.Scope.TenantID, c.ExecutionID)
		if err != nil {
			return Receipt{}, nil, err
		}
		if revision != c.ExpectedRevision {
			return Receipt{}, nil, phy.ErrConflict
		}
		lots, err := h.buildUpLots(txCtx, c.Scope.TenantID, x)
		if err != nil {
			return Receipt{}, nil, err
		}
		no, err := x.WeighBuildUp(c.GrossKg, c.Scale, c.Ticket, phy.WeighingTolerance{BasisPoints: tol.BuildUpPercent, FloorKg: tol.BuildUpFloorKg,
			Version: tol.Version}, lots, c.Scope.ActorID, c.OccurredAt)
		if err != nil {
			return Receipt{}, nil, err
		}
		x.Stamp(at)
		if revision, err = h.Executions.Save(txCtx, x, revision); err != nil {
			return Receipt{}, nil, err
		}
		return Receipt{ExecutionID: c.ExecutionID, ConsolidationID: consolidation, NewRevision: revision, ItemNo: no}, x, nil
	})
}

// buildUpLots reads the lots with live packs on the execution, without locking them: their received packs and their
// latest screening. A lot's receipt lines and screenings are only added to, and a screening that fails after the read
// holds the execution (HoldForScreening) in its own transaction, which waits for this one's lock on the execution.
func (d Deps) buildUpLots(ctx context.Context, tenant phy.TenantID, x *phy.LoadExecution) (map[phy.CargoLotID]phy.BuildUpLot, error) {
	out := map[phy.CargoLotID]phy.BuildUpLot{}
	for _, id := range x.LiveLots() {
		lot, _, err := d.Lots.Read(ctx, tenant, id)
		if err != nil {
			return nil, err
		}
		out[id] = phy.BuildUpLotOf(lot)
	}
	return out, nil
}

type ReopenBuildUpCommand struct {
	ExecutionCommand
	Reason string
}

// ReopenBuildUp reopens a completed ULD not handed over, to rework it (改装; 验收标准 八.3a 7): it is loaded and unloaded
// again, weighed and completed again; its completion stays as history. The receipt's item is the completion reopened.
type ReopenBuildUp struct{ Deps }

func (h ReopenBuildUp) Handle(ctx context.Context, c ReopenBuildUpCommand) (Receipt, error) {
	return h.execute(ctx, c.ExecutionCommand, c, ActionReopenBuildUp, func(_ context.Context, consol *phy.Consolidation, x *phy.LoadExecution) (int, error) {
		done, _ := x.State().BuildUp.Completed()
		return done.No, x.ReopenBuildUp(consol, c.Reason, c.Scope.ActorID, c.OccurredAt)
	})
}

type AcceptUnloadWeighingCommand struct {
	ExecutionCommand
	ReversalNo int
	Reason     string
}

// AcceptUnloadWeighing accepts, with a reason, the weighing discrepancy of the whole of a line unloaded from a ULD
// (验收标准 八.4), a decision as a build-up weighing's acceptance is (phy:AcceptBuildUpWeighing).
type AcceptUnloadWeighing struct{ Deps }

func (h AcceptUnloadWeighing) Handle(ctx context.Context, c AcceptUnloadWeighingCommand) (Receipt, error) {
	return h.execute(ctx, c.ExecutionCommand, c, ActionAcceptBuildUpWeighing, func(_ context.Context, _ *phy.Consolidation, x *phy.LoadExecution) (int, error) {
		return c.ReversalNo, x.AcceptUnloadWeighing(c.ReversalNo, c.Reason, c.Scope.ActorID, c.OccurredAt)
	})
}

type AcceptBuildUpWeighingCommand struct {
	ExecutionCommand
	WeighingNo int
	Reason     string
}

// AcceptBuildUpWeighing accepts the latest weighing's weight discrepancy with a reason.
type AcceptBuildUpWeighing struct{ Deps }

func (h AcceptBuildUpWeighing) Handle(ctx context.Context, c AcceptBuildUpWeighingCommand) (Receipt, error) {
	return h.execute(ctx, c.ExecutionCommand, c, ActionAcceptBuildUpWeighing, func(_ context.Context, _ *phy.Consolidation, x *phy.LoadExecution) (int, error) {
		return c.WeighingNo, x.AcceptBuildUpWeighing(c.WeighingNo, c.Reason, c.Scope.ActorID, c.OccurredAt)
	})
}

type CompleteBuildUpCommand struct {
	ExecutionCommand
	ContourPassed   bool
	Contour         string
	PositionPending bool
	SecuritySeal    string
	TagDestination  string
	Tag             phy.Evidence
	// CargoAircraftOnly: the ULD flies on a cargo aircraft (V2.175)
	CargoAircraftOnly bool
}

// CompleteBuildUp completes a build-up, or refuses with every reason it stays a draft. It checks the ULD itself (the
// owner's decision of 2026-12-03, 验收标准 八.2): the booking's whole allowance is the booking's load plan's, so nothing
// outside PHY is read. Under the consolidation's FOR SHARE and the execution's FOR UPDATE locks it locks the shipments
// of the lots on the ULD (as reconciliation does), so that a screening result does not land between its read and the
// close, and reads the lots.
type CompleteBuildUp struct{ Deps }

func (h CompleteBuildUp) Handle(ctx context.Context, c CompleteBuildUpCommand) (Receipt, error) {
	return h.execute(ctx, c.ExecutionCommand, c, ActionCompleteBuildUp, func(txCtx context.Context, consol *phy.Consolidation, x *phy.LoadExecution) (int, error) {
		tenant := c.Scope.TenantID
		var shipments []phy.ShipmentID
		for _, l := range x.Lines() {
			if packs, _, _ := x.LineLive(l.No); packs > 0 && !slices.Contains(shipments, l.ShipmentID) {
				shipments = append(shipments, l.ShipmentID)
			}
		}
		if err := h.Lots.LockShipments(txCtx, tenant, shipments); err != nil {
			return 0, err
		}
		lots, err := h.buildUpLots(txCtx, tenant, x)
		if err != nil {
			return 0, err
		}
		return 0, x.CompleteBuildUp(consol, phy.CompletionInput{CargoAircraftOnly: c.CargoAircraftOnly, ContourPassed: c.ContourPassed, Contour: c.Contour, PositionPending: c.PositionPending,
			SecuritySeal: c.SecuritySeal, TagDestination: c.TagDestination, Tag: c.Tag}, lots, c.Scope.ActorID, c.OccurredAt)
	})
}
