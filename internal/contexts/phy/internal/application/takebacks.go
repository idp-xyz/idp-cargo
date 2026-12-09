package application

import (
	"context"

	phy "go.idp.xyz/idp-cargo/internal/contexts/phy/internal/domain"
)

// ActionTakeBackULD is a ULD handed over and returned to the forwarder whole (V2.125).
const ActionTakeBackULD Action = "TakeBackULD"

type TakeBackULDCommand struct {
	ExecutionCommand
	Reason   string
	Evidence phy.Evidence
}

// TakeBackULD records a ULD handed over and returned to the forwarder whole, with the terminal's return receipt, and
// reopens it (验收标准 八.5 整板取回): it is weighed and completed again before it is handed over again. It is no delivery,
// so it has no gate; the confirmation it changes is checked again at the next one. The receipt's item is the completion
// whose hand-over it ends.
type TakeBackULD struct{ Deps }

func (h TakeBackULD) Handle(ctx context.Context, c TakeBackULDCommand) (Receipt, error) {
	return h.execute(ctx, c.ExecutionCommand, c, ActionTakeBackULD, func(_ context.Context, consol *phy.Consolidation, x *phy.LoadExecution) (int, error) {
		done, _ := x.State().BuildUp.Completed()
		return done.No, x.TakeBackULD(consol, c.Reason, c.Evidence, c.Scope.ActorID, c.OccurredAt)
	})
}

type RecordULDReweighingCommand struct {
	ExecutionCommand
	GrossKg   int64
	WeighedBy string
	Evidence  phy.Evidence
}

// RecordULDReweighing records the re-weighing of a ULD the airline holds, by the airline or its ground handler (验收标准
// 八.5 复磅), under PHY's tolerance in force when PHY records it, read under the settings' lock taken first, as
// WeighBuildUp does. The receipt's item is the re-weighing's number.
type RecordULDReweighing struct{ Deps }

func (h RecordULDReweighing) Handle(ctx context.Context, c RecordULDReweighingCommand) (Receipt, error) {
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
		no, err := x.RecordULDReweighing(c.GrossKg, c.WeighedBy, c.Evidence, phy.WeighingTolerance{BasisPoints: tol.BuildUpPercent, FloorKg: tol.BuildUpFloorKg,
			Version: tol.Version}, c.Scope.ActorID, c.OccurredAt)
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

type AcceptULDReweighingCommand struct {
	ExecutionCommand
	ReweighingNo int
	Reason       string
}

// AcceptULDReweighing accepts, with a reason, the variance of the airline's re-weighing, a decision as a build-up
// weighing's acceptance is (phy:AcceptBuildUpWeighing).
type AcceptULDReweighing struct{ Deps }

func (h AcceptULDReweighing) Handle(ctx context.Context, c AcceptULDReweighingCommand) (Receipt, error) {
	return h.execute(ctx, c.ExecutionCommand, c, ActionAcceptBuildUpWeighing, func(_ context.Context, _ *phy.Consolidation, x *phy.LoadExecution) (int, error) {
		return c.ReweighingNo, x.AcceptULDReweighing(c.ReweighingNo, c.Reason, c.Scope.ActorID, c.OccurredAt)
	})
}
