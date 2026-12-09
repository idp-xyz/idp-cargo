package application

import (
	"context"
	"fmt"
	"time"

	phy "go.idp.xyz/idp-cargo/internal/contexts/phy/internal/domain"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

type CreateConsolidationCommand struct {
	CommandID        string
	Scope            Scope
	ConsolidationID  phy.ConsolidationID
	Mode             phy.Mode
	Kind             phy.Kind
	Operator         string
	Origin           kernel.LocationCode
	Destination      kernel.LocationCode
	PlannedDeparture time.Time
	HouseCutOff      time.Time
	OccurredAt       time.Time
}

// CreateConsolidation opens a consolidation on a route resolved against the location reference data.
type CreateConsolidation struct {
	Deps
	Locations Locations
}

func (h CreateConsolidation) Handle(ctx context.Context, c CreateConsolidationCommand) (Receipt, error) {
	hash, entered, stored, replayed, err := h.begin(ctx, c.Scope, c.CommandID, c.OccurredAt, c)
	if err != nil || replayed {
		return stored, err
	}
	if err = h.authorize(ctx, c.Scope, ActionCreateConsolidation, c.ConsolidationID); err != nil {
		return Receipt{}, err
	}
	route, err := resolveRoute(ctx, h.Locations, c.Mode, c.Origin, c.Destination)
	if err != nil {
		return Receipt{}, err
	}
	return h.write(ctx, c.Scope, c.CommandID, hash, func(txCtx context.Context) (Receipt, aggregate, error) {
		consol, err := phy.CreateConsolidation(c.Scope.TenantID, c.ConsolidationID, c.Mode, c.Kind, c.Operator, route,
			c.PlannedDeparture, c.HouseCutOff, c.Scope.ActorID, c.OccurredAt)
		if err != nil {
			return Receipt{}, nil, err
		}
		consol.Stamp(entered)
		revision, err := h.Consolidations.Insert(txCtx, consol)
		return Receipt{ConsolidationID: c.ConsolidationID, NewRevision: revision}, consol, err
	})
}

type AmendConsolidationCommand struct {
	CommandID        string
	Scope            Scope
	ConsolidationID  phy.ConsolidationID
	ExpectedRevision int64
	Origin           kernel.LocationCode `json:",omitzero"`
	Destination      kernel.LocationCode `json:",omitzero"`
	PlannedDeparture time.Time
	HouseCutOff      time.Time
	Reason           string
	OccurredAt       time.Time
}

// AmendConsolidation writes a new consolidation version; a new route is resolved first, and refused while
// houses are attached.
type AmendConsolidation struct {
	Deps
	Locations Locations
}

func (h AmendConsolidation) Handle(ctx context.Context, c AmendConsolidationCommand) (Receipt, error) {
	hash, entered, stored, replayed, err := h.begin(ctx, c.Scope, c.CommandID, c.OccurredAt, c)
	if err != nil || replayed {
		return stored, err
	}
	if err = h.authorize(ctx, c.Scope, ActionAmendConsolidation, c.ConsolidationID); err != nil {
		return Receipt{}, err
	}
	var route phy.Route
	if !c.Origin.IsZero() || !c.Destination.IsZero() {
		mode, err := h.mode(ctx, c.Scope.TenantID, c.ConsolidationID)
		if err != nil {
			return Receipt{}, err
		}
		if route, err = resolveRoute(ctx, h.Locations, mode, c.Origin, c.Destination); err != nil {
			return Receipt{}, err
		}
	}
	return h.changeConsolidation(ctx, c.Scope, c.CommandID, hash, entered, c.ConsolidationID, c.ExpectedRevision,
		func(txCtx context.Context, consol *phy.Consolidation) error {
			houses, err := h.Consolidations.LiveHouses(txCtx, c.Scope.TenantID, c.ConsolidationID)
			if err != nil {
				return err
			}
			return consol.Amend(route, c.PlannedDeparture, c.HouseCutOff, c.Reason, c.Scope.ActorID, c.OccurredAt, len(houses))
		})
}

// mode reads a consolidation's mode, which never changes, to resolve a new route for it.
func (h AmendConsolidation) mode(ctx context.Context, tenant phy.TenantID, id phy.ConsolidationID) (phy.Mode, error) {
	var mode phy.Mode
	err := h.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		c, _, err := h.Consolidations.Read(txCtx, tenant, id)
		if err == nil {
			mode = c.Mode()
		}
		return err
	})
	return mode, err
}

type CloseConsolidationCommand struct {
	CommandID        string
	Scope            Scope
	ConsolidationID  phy.ConsolidationID
	ExpectedRevision int64
	OverrunReason    string `json:",omitzero"` // left out of the hash when empty, as before PHY V0.3
	OccurredAt       time.Time
}

// CloseConsolidation closes a consolidation after FUL re-confirmed every live house as PHY verified it (T3).
// The houses are read again under the consolidation's FOR UPDATE lock; if they changed meanwhile, the close
// is a conflict and the caller tries again.
type CloseConsolidation struct {
	Deps
	Intents LoadIntents
}

func (h CloseConsolidation) Handle(ctx context.Context, c CloseConsolidationCommand) (Receipt, error) {
	if h.Intents == nil {
		return Receipt{}, ErrMissingDependency
	}
	hash, entered, stored, replayed, err := h.begin(ctx, c.Scope, c.CommandID, c.OccurredAt, c)
	if err != nil || replayed {
		return stored, err
	}
	if err = h.authorize(ctx, c.Scope, ActionCloseConsolidation, c.ConsolidationID); err != nil {
		return Receipt{}, err
	}
	var checked []House
	if err = h.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		checked, err = h.Consolidations.LiveHouses(txCtx, c.Scope.TenantID, c.ConsolidationID)
		return err
	}); err != nil {
		return Receipt{}, err
	}
	for _, house := range checked {
		intent, err := h.Intents.LoadIntent(ctx, c.Scope.TenantID, house.ShipmentID)
		if err != nil {
			return Receipt{}, err
		}
		if err = house.Entry.Confirm(intent); err != nil {
			return Receipt{}, err
		}
	}
	return h.changeConsolidation(ctx, c.Scope, c.CommandID, hash, entered, c.ConsolidationID, c.ExpectedRevision,
		func(txCtx context.Context, consol *phy.Consolidation) error {
			houses, err := h.Consolidations.LiveHouses(txCtx, c.Scope.TenantID, c.ConsolidationID)
			if err != nil {
				return err
			}
			if !sameHouses(checked, houses) {
				return fmt.Errorf("%w: the houses changed while FUL was asked; try again", phy.ErrConflict)
			}
			var last time.Time
			scopes := make([]phy.CargoScope, 0, len(houses))
			for _, house := range houses {
				if house.Entry.At.After(last) {
					last = house.Entry.At
				}
				scopes = append(scopes, house.Entry.Scope)
			}
			return consol.Close(scopes, last, c.OverrunReason, c.Scope.ActorID, c.OccurredAt)
		})
}

func sameHouses(a, b []House) bool {
	if len(a) != len(b) {
		return false
	}
	entries := map[phy.ShipmentID]int{}
	for _, h := range a {
		entries[h.ShipmentID] = h.Entry.No
	}
	for _, h := range b {
		if no, ok := entries[h.ShipmentID]; !ok || no != h.Entry.No {
			return false
		}
	}
	return true
}

type ReopenConsolidationCommand struct {
	CommandID        string
	Scope            Scope
	ConsolidationID  phy.ConsolidationID
	ExpectedRevision int64
	Reason           string
	OccurredAt       time.Time
}

// ReopenConsolidation reopens a closed consolidation with a reason.
type ReopenConsolidation struct{ Deps }

func (h ReopenConsolidation) Handle(ctx context.Context, c ReopenConsolidationCommand) (Receipt, error) {
	hash, entered, stored, replayed, err := h.begin(ctx, c.Scope, c.CommandID, c.OccurredAt, c)
	if err != nil || replayed {
		return stored, err
	}
	if err = h.authorize(ctx, c.Scope, ActionReopenConsolidation, c.ConsolidationID); err != nil {
		return Receipt{}, err
	}
	return h.changeConsolidation(ctx, c.Scope, c.CommandID, hash, entered, c.ConsolidationID, c.ExpectedRevision,
		func(txCtx context.Context, consol *phy.Consolidation) error {
			_, tendered, stuffed, err := h.executions(txCtx, c.Scope.TenantID, c.ConsolidationID)
			if err != nil {
				return err
			}
			return consol.Reopen(c.Reason, c.Scope.ActorID, c.OccurredAt, tendered, stuffed)
		})
}

type ReopenReconciliationCommand struct {
	CommandID        string
	Scope            Scope
	ConsolidationID  phy.ConsolidationID
	ExpectedRevision int64
	Reason           string
	OccurredAt       time.Time
}

// ReopenReconciliation takes a RECONCILED consolidation back to CLOSED with a reason (V2.133, 验收标准_阶段5之后_重开对账
// R1): it asks for the same permission set as the reconciliation, and checks nothing of the executions, since a CLOSED
// consolidation's own rules govern what is done next and the next reconciliation checks it all again.
type ReopenReconciliation struct{ Deps }

func (h ReopenReconciliation) Handle(ctx context.Context, c ReopenReconciliationCommand) (Receipt, error) {
	hash, entered, stored, replayed, err := h.begin(ctx, c.Scope, c.CommandID, c.OccurredAt, c)
	if err != nil || replayed {
		return stored, err
	}
	if err = h.authorize(ctx, c.Scope, ActionReopenReconciliation, c.ConsolidationID); err != nil {
		return Receipt{}, err
	}
	return h.changeConsolidation(ctx, c.Scope, c.CommandID, hash, entered, c.ConsolidationID, c.ExpectedRevision,
		func(_ context.Context, consol *phy.Consolidation) error {
			return consol.ReopenReconciliation(c.Reason, c.Scope.ActorID, c.OccurredAt)
		})
}

type CancelConsolidationCommand struct {
	CommandID        string
	Scope            Scope
	ConsolidationID  phy.ConsolidationID
	ExpectedRevision int64
	Reason           string
	OccurredAt       time.Time
}

// CancelConsolidation cancels an open consolidation without houses.
type CancelConsolidation struct{ Deps }

func (h CancelConsolidation) Handle(ctx context.Context, c CancelConsolidationCommand) (Receipt, error) {
	hash, entered, stored, replayed, err := h.begin(ctx, c.Scope, c.CommandID, c.OccurredAt, c)
	if err != nil || replayed {
		return stored, err
	}
	if err = h.authorize(ctx, c.Scope, ActionCancelConsolidation, c.ConsolidationID); err != nil {
		return Receipt{}, err
	}
	return h.changeConsolidation(ctx, c.Scope, c.CommandID, hash, entered, c.ConsolidationID, c.ExpectedRevision,
		func(txCtx context.Context, consol *phy.Consolidation) error {
			houses, err := h.Consolidations.LiveHouses(txCtx, c.Scope.TenantID, c.ConsolidationID)
			if err != nil {
				return err
			}
			open, _, _, err := h.executions(txCtx, c.Scope.TenantID, c.ConsolidationID)
			if err != nil {
				return err
			}
			return consol.Cancel(c.Reason, c.Scope.ActorID, c.OccurredAt, len(houses), open)
		})
}

// executions counts a consolidation's load executions that are not closed (a cancelled one is ended, not open, and one
// in rework is open: it is neither sealed nor ended), the live packs its closed ones tendered (a completed build-up is
// not handed over yet), and the sealed stuffings, those in rework and the completed build-ups, which a reopen waits for. Under the consolidation's FOR UPDATE lock they do not change, since
// every execution command locks it FOR SHARE first.
func (d Deps) executions(ctx context.Context, tenant phy.TenantID, id phy.ConsolidationID) (open int, tendered int64, stuffed phy.Stuffed, err error) {
	list, err := d.Executions.ByConsolidation(ctx, tenant, id)
	if err != nil {
		return 0, 0, phy.Stuffed{}, err
	}
	for _, x := range list {
		kind := x.Execution.State().Kind
		switch x.Execution.Current() {
		case phy.ExecutionClosed:
			if kind != phy.ExecutionBuildUp { // a completed ULD is not handed over yet (V2.123 hands it over)
				tendered += x.Execution.Tendered()
			}
		case phy.ExecutionCancelled:
		default:
			open++
		}
		if kind == phy.ExecutionBuildUp {
			if x.Execution.Current() == phy.ExecutionClosed {
				stuffed.Built++
			}
			if last := x.Execution.LastChange(); last.After(stuffed.Last) {
				stuffed.Last = last
			}
		}
		if kind == phy.ExecutionStuffing {
			switch x.Execution.Current() {
			case phy.ExecutionClosed:
				stuffed.Sealed++
			case phy.ExecutionRework:
				stuffed.Reworking++
			}
			if last := x.Execution.LastChange(); last.After(stuffed.Last) {
				stuffed.Last = last
			}
		}
	}
	return open, tendered, stuffed, nil
}

type ReconcileConsolidationCommand struct {
	CommandID        string
	Scope            Scope
	ConsolidationID  phy.ConsolidationID
	ExpectedRevision int64
	OccurredAt       time.Time
}

// ReconcileConsolidation reconciles a closed consolidation on its physical facts. FUL's LoadIntent v1 of every
// live house is read first (T3); under the consolidation's FOR UPDATE lock the houses are read again (a change
// meanwhile is a conflict), with their live loaded packs, the load executions and, under their FOR SHARE locks,
// the open discrepancies of the houses' lots.
type ReconcileConsolidation struct {
	Deps
	Intents LoadIntents
}

func (h ReconcileConsolidation) Handle(ctx context.Context, c ReconcileConsolidationCommand) (Receipt, error) {
	if h.Intents == nil {
		return Receipt{}, ErrMissingDependency
	}
	hash, entered, stored, replayed, err := h.begin(ctx, c.Scope, c.CommandID, c.OccurredAt, c)
	if err != nil || replayed {
		return stored, err
	}
	if err = h.authorize(ctx, c.Scope, ActionReconcileConsolidation, c.ConsolidationID); err != nil {
		return Receipt{}, err
	}
	var checked []House
	if err = h.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		checked, err = h.Consolidations.LiveHouses(txCtx, c.Scope.TenantID, c.ConsolidationID)
		return err
	}); err != nil {
		return Receipt{}, err
	}
	intents := map[phy.ShipmentID]phy.LoadIntent{}
	for _, house := range checked {
		if intents[house.ShipmentID], err = h.Intents.LoadIntent(ctx, c.Scope.TenantID, house.ShipmentID); err != nil {
			return Receipt{}, err
		}
	}
	return h.changeConsolidation(ctx, c.Scope, c.CommandID, hash, entered, c.ConsolidationID, c.ExpectedRevision,
		func(txCtx context.Context, consol *phy.Consolidation) error {
			houses, err := h.Consolidations.LiveHouses(txCtx, c.Scope.TenantID, c.ConsolidationID)
			if err != nil {
				return err
			}
			if !sameHouses(checked, houses) {
				return fmt.Errorf("%w: the houses changed while FUL was asked; try again", phy.ErrConflict)
			}
			var members []phy.MemberCheck
			var shipments []phy.ShipmentID
			for _, house := range houses {
				loaded, err := h.Executions.HouseLoaded(txCtx, c.Scope.TenantID, c.ConsolidationID, house.ShipmentID)
				if err != nil {
					return err
				}
				members = append(members, phy.MemberCheck{Entry: house.Entry, Intent: intents[house.ShipmentID], Loaded: loaded})
				shipments = append(shipments, house.ShipmentID)
			}
			list, err := h.Executions.ByConsolidation(txCtx, c.Scope.TenantID, c.ConsolidationID)
			if err != nil {
				return err
			}
			open, discrepancies := 0, 0
			for _, x := range list {
				s := x.Execution.Current()
				// a completed ULD not handed over: reconciliation waits for its hand-over, as the database does
				// (check_reopen_after_build_up)
				waiting := s == phy.ExecutionClosed && x.Execution.State().Kind == phy.ExecutionBuildUp && !x.Execution.HandedOver()
				if _, covers := x.Execution.EffectiveWeight(); !waiting && x.Execution.HandedOver() && x.Execution.Tendered() > 0 &&
					(!covers || x.Execution.ReweighingOpen()) {
					// packs taken back from a ULD the airline holds, not re-weighed yet, or its re-weighing's variance open
					// (V2.125's review, L4; its verification, N2: a ULD emptied has nothing to weigh)
					waiting = true
				}
				if s != phy.ExecutionClosed && s != phy.ExecutionCancelled || waiting {
					open++
				}
				discrepancies += x.Execution.OpenDiscrepancies()
			}
			if err = h.Lots.LockShipments(txCtx, c.Scope.TenantID, shipments); err != nil {
				return err
			}
			n, err := h.Lots.OpenDiscrepancies(txCtx, c.Scope.TenantID, shipments)
			if err != nil {
				return err
			}
			return consol.Reconcile(members, open, discrepancies+n, c.Scope.ActorID, c.OccurredAt)
		})
}
