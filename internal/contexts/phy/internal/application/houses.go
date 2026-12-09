package application

import (
	"context"
	"fmt"
	"time"

	phy "go.idp.xyz/idp-cargo/internal/contexts/phy/internal/domain"
)

type AttachHouseCommand struct {
	CommandID          string
	Scope              Scope
	ConsolidationID    phy.ConsolidationID
	ShipmentID         phy.ShipmentID
	ExpectedMembership int64
	OccurredAt         time.Time
}

// AttachHouse reads FUL's LoadIntent v1 before PHY's transaction (T3) and attaches the shipment under the
// consolidation's FOR SHARE lock, which a concurrent close waits for.
type AttachHouse struct {
	Deps
	Intents LoadIntents
}

func (h AttachHouse) Handle(ctx context.Context, c AttachHouseCommand) (Receipt, error) {
	if h.Intents == nil {
		return Receipt{}, ErrMissingDependency
	}
	hash, entered, stored, replayed, err := h.begin(ctx, c.Scope, c.CommandID, c.OccurredAt, c)
	if err != nil || replayed {
		return stored, err
	}
	if err = h.authorize(ctx, c.Scope, ActionAttachHouse, c.ConsolidationID); err != nil {
		return Receipt{}, err
	}
	intent, err := h.Intents.LoadIntent(ctx, c.Scope.TenantID, c.ShipmentID)
	if err != nil {
		return Receipt{}, err
	}
	return h.changeHouse(ctx, c.Scope, c.CommandID, hash, entered, c.ShipmentID, c.ExpectedMembership, []phy.ConsolidationID{c.ConsolidationID},
		func(_ context.Context, m *phy.Membership, consols []*phy.Consolidation) error {
			return m.Attach(consols[0], intent, c.Scope.ActorID, c.OccurredAt)
		})
}

type AttachSplitHouseCommand struct {
	CommandID          string
	Scope              Scope
	ConsolidationID    phy.ConsolidationID
	ShipmentID         phy.ShipmentID
	FromShipmentID     phy.ShipmentID
	FromEntryNo        int
	ExpectedMembership int64
	OccurredAt         time.Time
}

// AttachSplitHouse attaches a shipment split from a house of a CLOSED air consolidation that plans ULDs (V2.127): the
// house's latest refresh gave up the packs the shipment plans, read from its membership before the shipment's is
// locked (a refresh of the house changes its membership's revision; the database checks the split again at commit).
type AttachSplitHouse struct {
	Deps
	Intents LoadIntents
}

func (h AttachSplitHouse) Handle(ctx context.Context, c AttachSplitHouseCommand) (Receipt, error) {
	if h.Intents == nil {
		return Receipt{}, ErrMissingDependency
	}
	hash, entered, stored, replayed, err := h.begin(ctx, c.Scope, c.CommandID, c.OccurredAt, c)
	if err != nil || replayed {
		return stored, err
	}
	if err = h.authorize(ctx, c.Scope, ActionAttachHouse, c.ConsolidationID); err != nil {
		return Receipt{}, err
	}
	intent, err := h.Intents.LoadIntent(ctx, c.Scope.TenantID, c.ShipmentID)
	if err != nil {
		return Receipt{}, err
	}
	return h.changeHouse(ctx, c.Scope, c.CommandID, hash, entered, c.ShipmentID, c.ExpectedMembership, []phy.ConsolidationID{c.ConsolidationID},
		func(txCtx context.Context, m *phy.Membership, consols []*phy.Consolidation) error {
			source, _, err := h.Memberships.Read(txCtx, c.Scope.TenantID, c.FromShipmentID)
			if err != nil {
				return err
			}
			from, err := source.SplitSource(consols[0], c.FromEntryNo)
			if err != nil {
				return err
			}
			return m.AttachSplit(consols[0], intent, from, c.Scope.ActorID, c.OccurredAt)
		})
}

type DetachHouseCommand struct {
	CommandID          string
	Scope              Scope
	ConsolidationID    phy.ConsolidationID
	ShipmentID         phy.ShipmentID
	ExpectedMembership int64
	Reason             phy.Reason
	ReasonText         string
	OccurredAt         time.Time
}

// DetachHouse takes a house out of an open consolidation, or out of a closed one when it has no live packs in it: it
// was unloaded whole in the rework of one of its sealed containers (V2.86), or, in a sea consolidation, it was shut out
// before stuffing or taken out by ordinary reversals (V2.87).
type DetachHouse struct{ Deps }

func (h DetachHouse) Handle(ctx context.Context, c DetachHouseCommand) (Receipt, error) {
	hash, entered, stored, replayed, err := h.begin(ctx, c.Scope, c.CommandID, c.OccurredAt, c)
	if err != nil || replayed {
		return stored, err
	}
	if err = h.authorize(ctx, c.Scope, ActionDetachHouse, c.ConsolidationID); err != nil {
		return Receipt{}, err
	}
	return h.changeHouse(ctx, c.Scope, c.CommandID, hash, entered, c.ShipmentID, c.ExpectedMembership, []phy.ConsolidationID{c.ConsolidationID},
		func(txCtx context.Context, m *phy.Membership, consols []*phy.Consolidation) error {
			if err := h.unloaded(txCtx, c.Scope.TenantID, consols[0].ID(), c.ShipmentID); err != nil {
				return err
			}
			rework, lastReversed, err := h.leavingFacts(txCtx, c.Scope.TenantID, consols[0], c.ShipmentID)
			if err != nil {
				return err
			}
			if rework != nil {
				return m.DetachAfterRework(consols[0], *rework, c.Reason, c.ReasonText, c.Scope.ActorID, c.OccurredAt)
			}
			return m.DetachAfterReversals(consols[0], lastReversed, c.Reason, c.ReasonText, c.Scope.ActorID, c.OccurredAt)
		})
}

type TransferHouseCommand struct {
	CommandID          string
	Scope              Scope
	From               phy.ConsolidationID
	To                 phy.ConsolidationID
	ShipmentID         phy.ShipmentID
	ExpectedMembership int64
	Reason             phy.Reason
	ReasonText         string
	OccurredAt         time.Time
}

// TransferHouse moves a house between two open consolidations in one transaction, or from a closed one when it has no
// live packs in it, on the same terms as DetachHouse (V2.86, V2.87); FUL's plan is read first for the attach checks on
// the target.
type TransferHouse struct {
	Deps
	Intents LoadIntents
}

func (h TransferHouse) Handle(ctx context.Context, c TransferHouseCommand) (Receipt, error) {
	if h.Intents == nil {
		return Receipt{}, ErrMissingDependency
	}
	hash, entered, stored, replayed, err := h.begin(ctx, c.Scope, c.CommandID, c.OccurredAt, c)
	if err != nil || replayed {
		return stored, err
	}
	if err = h.authorize(ctx, c.Scope, ActionTransferHouse, c.From, c.To); err != nil {
		return Receipt{}, err
	}
	intent, err := h.Intents.LoadIntent(ctx, c.Scope.TenantID, c.ShipmentID)
	if err != nil {
		return Receipt{}, err
	}
	ids := []phy.ConsolidationID{c.From, c.To}
	if c.From == c.To {
		ids = ids[:1]
	}
	return h.changeHouse(ctx, c.Scope, c.CommandID, hash, entered, c.ShipmentID, c.ExpectedMembership, ids,
		func(txCtx context.Context, m *phy.Membership, consols []*phy.Consolidation) error {
			if err := h.unloaded(txCtx, c.Scope.TenantID, consols[0].ID(), c.ShipmentID); err != nil {
				return err
			}
			rework, lastReversed, err := h.leavingFacts(txCtx, c.Scope.TenantID, consols[0], c.ShipmentID)
			if err != nil {
				return err
			}
			if rework != nil {
				return m.TransferAfterRework(consols[0], consols[len(consols)-1], intent, *rework, c.Reason, c.ReasonText, c.Scope.ActorID, c.OccurredAt)
			}
			return m.TransferAfterReversals(consols[0], consols[len(consols)-1], intent, lastReversed, c.Reason, c.ReasonText, c.Scope.ActorID, c.OccurredAt)
		})
}

type RefreshHouseIntentCommand struct {
	CommandID          string
	Scope              Scope
	ConsolidationID    phy.ConsolidationID
	ShipmentID         phy.ShipmentID
	ExpectedMembership int64
	OccurredAt         time.Time
}

// RefreshHouseIntent takes FUL's changed plan into the house's membership.
type RefreshHouseIntent struct {
	Deps
	Intents LoadIntents
}

func (h RefreshHouseIntent) Handle(ctx context.Context, c RefreshHouseIntentCommand) (Receipt, error) {
	if h.Intents == nil {
		return Receipt{}, ErrMissingDependency
	}
	hash, entered, stored, replayed, err := h.begin(ctx, c.Scope, c.CommandID, c.OccurredAt, c)
	if err != nil || replayed {
		return stored, err
	}
	if err = h.authorize(ctx, c.Scope, ActionRefreshHouseIntent, c.ConsolidationID); err != nil {
		return Receipt{}, err
	}
	intent, err := h.Intents.LoadIntent(ctx, c.Scope.TenantID, c.ShipmentID)
	if err != nil {
		return Receipt{}, err
	}
	return h.changeHouse(ctx, c.Scope, c.CommandID, hash, entered, c.ShipmentID, c.ExpectedMembership, []phy.ConsolidationID{c.ConsolidationID},
		func(txCtx context.Context, m *phy.Membership, consols []*phy.Consolidation) error {
			loaded, err := h.Executions.HouseLoaded(txCtx, c.Scope.TenantID, consols[0].ID(), c.ShipmentID)
			if err != nil {
				return err
			}
			if consols[0].Current().State == phy.StateClosed { // V2.112: pieces taken back from the carrier after the tender
				taken, err := h.Executions.HouseTakenBack(txCtx, c.Scope.TenantID, consols[0].ID(), c.ShipmentID)
				if err != nil {
					return err
				}
				if err = h.offULDWeighingSettled(txCtx, c.Scope.TenantID, consols[0].ID(), c.ShipmentID); err != nil {
					return err
				}
				if consols[0].PlansULDs() { // not dated before the house's latest reversal (V2.126's review of the rework, L8)
					last, _, err := h.Executions.HouseLastReversal(txCtx, c.Scope.TenantID, consols[0].ID(), c.ShipmentID)
					if err != nil {
						return err
					}
					if c.OccurredAt.Before(last) {
						return fmt.Errorf("%w: the refresh is dated before %s's latest unload in the consolidation", phy.ErrInvalidChange, c.ShipmentID)
					}
				}
				return m.RefreshAfterOffload(consols[0], intent, loaded, taken, c.Scope.ActorID, c.OccurredAt)
			}
			if err = phy.Replannable(intent, loaded); err != nil {
				return err
			}
			return m.Refresh(consols[0], intent, c.Scope.ActorID, c.OccurredAt)
		})
}

type EndMembershipCommand struct {
	CommandID          string
	Scope              Scope
	ConsolidationID    phy.ConsolidationID
	ShipmentID         phy.ShipmentID
	ExpectedMembership int64
	OccurredAt         time.Time
}

// EndMembershipForCancelledShipment ends the membership of a shipment FUL reports cancelled.
type EndMembershipForCancelledShipment struct {
	Deps
	Intents LoadIntents
}

func (h EndMembershipForCancelledShipment) Handle(ctx context.Context, c EndMembershipCommand) (Receipt, error) {
	if h.Intents == nil {
		return Receipt{}, ErrMissingDependency
	}
	hash, entered, stored, replayed, err := h.begin(ctx, c.Scope, c.CommandID, c.OccurredAt, c)
	if err != nil || replayed {
		return stored, err
	}
	if err = h.authorize(ctx, c.Scope, ActionEndMembershipForCancelledShipment, c.ConsolidationID); err != nil {
		return Receipt{}, err
	}
	intent, err := h.Intents.LoadIntent(ctx, c.Scope.TenantID, c.ShipmentID)
	if err != nil {
		return Receipt{}, err
	}
	return h.changeHouse(ctx, c.Scope, c.CommandID, hash, entered, c.ShipmentID, c.ExpectedMembership, []phy.ConsolidationID{c.ConsolidationID},
		func(txCtx context.Context, m *phy.Membership, consols []*phy.Consolidation) error {
			if err := h.unloaded(txCtx, c.Scope.TenantID, consols[0].ID(), c.ShipmentID); err != nil {
				return err
			}
			return m.EndForCancelledShipment(consols[0], intent, c.Scope.ActorID, c.OccurredAt)
		})
}

// unloaded checks, under the house's ledger lock, that nothing of the house is loaded in the consolidation it
// leaves: it is unloaded first (reversal lines), so that conservation holds (PHY V0.2).
func (d Deps) unloaded(ctx context.Context, tenant phy.TenantID, consolidation phy.ConsolidationID, shipment phy.ShipmentID) error {
	loaded, err := d.Executions.HouseLoaded(ctx, tenant, consolidation, shipment)
	if err != nil {
		return err
	}
	return phy.Leavable(loaded)
}

// leavingFacts finds, under the house's ledger lock and inside the command's transaction, what a house leaving a CLOSED
// consolidation is checked against: the rework that unloaded it, or, when no rework of this consolidation did, the
// business time of its latest reversal here (the zero time when it was never loaded; V2.87). A rework also exists in
// the history of a consolidation that was emptied, its container given up and the consolidation reopened (OPEN again),
// and of a RECONCILED one; neither lets a house go for it. It returns nothing for any other state. A rework of another
// consolidation, or of another house, is not looked at: HouseRework reads this house's reversals in this consolidation.
//
// A house of a CLOSED consolidation also waits for any weighing of its packs unloaded from a ULD that is a discrepancy
// not accepted (V2.126's review, M2).
func (d Deps) leavingFacts(ctx context.Context, tenant phy.TenantID, c *phy.Consolidation, shipment phy.ShipmentID) (*phy.ReworkRef, time.Time, error) {
	if c.Current().State != phy.StateClosed {
		return nil, time.Time{}, nil
	}
	if err := d.offULDWeighingSettled(ctx, tenant, c.ID(), shipment); err != nil {
		return nil, time.Time{}, err
	}
	rework, found, err := d.Executions.HouseRework(ctx, tenant, c.ID(), shipment)
	if err != nil {
		return nil, time.Time{}, err
	}
	if found {
		return &rework, time.Time{}, nil
	}
	last, _, err := d.Executions.HouseLastReversal(ctx, tenant, c.ID(), shipment)
	return nil, last, err
}

// offULDWeighingSettled refuses while a weighing of the house's packs unloaded from the consolidation's ULDs is a
// discrepancy not accepted (V2.126's review, M2): what moves has its weight settled first.
func (d Deps) offULDWeighingSettled(ctx context.Context, tenant phy.TenantID, c phy.ConsolidationID, shipment phy.ShipmentID) error {
	open, err := d.Executions.HouseOffULDWeighingOpen(ctx, tenant, c, shipment)
	if err == nil && open {
		err = fmt.Errorf("%w: a weighing of %s's packs off a ULD is a discrepancy not accepted: accept it before the re-plan", phy.ErrInvalidLoad, shipment)
	}
	return err
}
