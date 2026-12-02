package application

import (
	"context"
	"fmt"

	"go.idp.xyz/idp-cargo/internal/kernel"

	phy "go.idp.xyz/idp-cargo/internal/contexts/phy/internal/domain"
)

// The build-up of a ULD (V2.122, stage 5): opened with OpenLoadExecution (kind BUILD_UP, the ULD's unit), started,
// loaded and unloaded as a stuffing is, and recorded and completed by the commands here. Recording the ULD, its check
// and its weighings is part of the work on the floor (phy:RecordBuildUp); accepting a weight discrepancy is a decision
// (phy:AcceptBuildUpWeighing); the completion closes the build-up (phy:CompleteBuildUp).
const (
	ActionRecordBuildUp         Action = "RecordBuildUp"
	ActionAcceptBuildUpWeighing Action = "AcceptBuildUpWeighing"
	ActionCompleteBuildUp       Action = "CompleteBuildUp"
)

// BookingAllowance is what the composition root answers of a booking a ULD was planned against: whether it is in force
// for the consolidation, the gross weights of its capacity lines in force (its whole cargo allowance; none: not stated),
// and how many bookings the consolidation has in force.
type BookingAllowance struct {
	InForce   bool
	Allowance []kernel.Quantity
	Bookings  int
}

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
}

// CompleteBuildUp completes a build-up, or refuses with every reason it stays a draft. It locks the consolidation FOR
// UPDATE, not FOR SHARE as the other execution commands do: completions of one consolidation's ULDs run one at a time,
// so that two do not each pass the booking's allowance without the other (the owner's rule 3; a booking is a
// consolidation's). Under that lock it reads the consolidation's executions, its live houses and the booking's
// allowance.
type CompleteBuildUp struct {
	Deps
	ULDs ULDLimits
}

func (h CompleteBuildUp) Handle(ctx context.Context, c CompleteBuildUpCommand) (Receipt, error) {
	hash, entered, consolidation, stored, replayed, err := h.executionCommand(ctx, c.Scope, c.CommandID, c.OccurredAt, c, ActionCompleteBuildUp, c.ExecutionID)
	if err != nil || replayed {
		return stored, err
	}
	return h.write(ctx, c.Scope, c.CommandID, hash, func(txCtx context.Context) (Receipt, aggregate, error) {
		tenant := c.Scope.TenantID
		consol, _, err := h.Consolidations.Load(txCtx, tenant, consolidation)
		if err != nil {
			return Receipt{}, nil, err
		}
		x, revision, err := h.Executions.Load(txCtx, tenant, c.ExecutionID)
		if err != nil {
			return Receipt{}, nil, err
		}
		if revision != c.ExpectedRevision {
			return Receipt{}, nil, phy.ErrConflict
		}
		lots, err := h.buildUpLots(txCtx, tenant, x)
		if err != nil {
			return Receipt{}, nil, err
		}
		booking, err := h.bookingUse(txCtx, tenant, consol, x)
		if err != nil {
			return Receipt{}, nil, err
		}
		if err = x.CompleteBuildUp(consol, phy.CompletionInput{ContourPassed: c.ContourPassed, Contour: c.Contour, PositionPending: c.PositionPending,
			SecuritySeal: c.SecuritySeal, TagDestination: c.TagDestination, Tag: c.Tag}, booking, lots, c.Scope.ActorID, c.OccurredAt); err != nil {
			return Receipt{}, nil, err
		}
		x.Stamp(entered)
		if revision, err = h.Executions.Save(txCtx, x, revision); err != nil {
			return Receipt{}, nil, err
		}
		return Receipt{ExecutionID: c.ExecutionID, ConsolidationID: consolidation, NewRevision: revision}, x, nil
	})
}

// bookingUse is what the build-up's completion reads of the booking its ULD was planned against: nothing when it was
// planned against none; else the booking's allowance from the composition root, the cargo of the consolidation's other
// completed ULDs of that booking, and, when the booking is the consolidation's only one in force, the loose cargo still
// planned (the live houses' planned weight not on a build-up).
func (h CompleteBuildUp) bookingUse(ctx context.Context, tenant phy.TenantID, consol *phy.Consolidation, x *phy.LoadExecution) (phy.BookingUse, error) {
	plan := consol.UnitULD(x.State().LoadUnitNo)
	if plan == nil || plan.BookingID == "" {
		return phy.BookingUse{}, nil
	}
	if h.ULDs == nil {
		return phy.BookingUse{}, fmt.Errorf("%w: the source of the booking's allowance is not wired", ErrMissingDependency)
	}
	got, err := h.ULDs.BookingAllowance(ctx, tenant, consol.ID(), plan.BookingID)
	if err != nil {
		return phy.BookingUse{}, err
	}
	out := phy.BookingUse{InForce: got.InForce, Allowance: got.Allowance}
	list, err := h.Executions.ByConsolidation(ctx, tenant, consol.ID())
	if err != nil {
		return phy.BookingUse{}, err
	}
	var buildUps []*phy.LoadExecution
	for _, r := range list {
		o := r.Execution
		if o.State().Kind != phy.ExecutionBuildUp {
			continue
		}
		buildUps = append(buildUps, o)
		if o.ID() == x.ID() {
			continue
		}
		if p := consol.UnitULD(o.State().LoadUnitNo); p != nil && p.BookingID == plan.BookingID {
			out.OthersCargoKg += o.BuildUpCargoKg()
		}
	}
	if got.Bookings == 1 {
		houses, err := h.Consolidations.LiveHouses(ctx, tenant, consol.ID())
		if err != nil {
			return phy.BookingUse{}, err
		}
		scopes := make([]phy.CargoScope, len(houses))
		for i, house := range houses {
			scopes[i] = house.Entry.Scope
		}
		loose, ok := phy.LooseKg(scopes, buildUps)
		if !ok {
			return phy.BookingUse{}, fmt.Errorf("%w: a house's or a line's weight is in a unit PHY does not convert", phy.ErrInvalidBuildUp)
		}
		out.LooseKg = loose
	}
	return out, nil
}
