package application

import (
	"context"
	"fmt"
	"time"

	phy "go.idp.xyz/idp-cargo/internal/contexts/phy/internal/domain"
)

// Equipment resolves a container size-type against the current edition of the equipment reference data (PB8) and
// answers its limits with the edition. It is called outside PHY's transactions.
type Equipment interface {
	ContainerType(ctx context.Context, code string) (phy.UnitLimits, error)
}

// ULDLimits answers the limits a ULD load unit of an air consolidation is planned under (V2.121): the reference data's
// figures of the type in the current edition, the booking's per-ULD limits of the consolidation's capacity (the entry of
// the type, deck and contour asked for) and the tenant's verified data of the booking's airline, each figure with its
// source. The composition root answers it from the reference data, BOOK and ORG, which PHY does not depend on; it is
// called outside PHY's transactions. An unknown type is refused (ErrULDRefused), and so are several entries of the
// booking that the deck and contour asked for do not tell apart.
type ULDLimits interface {
	ULDLimits(ctx context.Context, tenant phy.TenantID, consolidation phy.ConsolidationID, ask ULDAsk) (phy.ULDPlan, error)
	// BookingAllowance answers a booking's allowance when a ULD planned against it completes (V2.122).
	BookingAllowance(ctx context.Context, tenant phy.TenantID, consolidation phy.ConsolidationID, booking string) (BookingAllowance, error)
}

// ULDAsk is what a ULD's plan asks for: its type, and the deck, contour, booking and capacity line when named.
type ULDAsk struct {
	Type, Deck, Contour, BookingID string
	CapacityLine                   int
}

type PlanLoadUnitCommand struct {
	CommandID        string
	Scope            Scope
	ConsolidationID  phy.ConsolidationID
	ExpectedRevision int64
	Kind             phy.LoadUnitKind
	TypeCode         string
	// Deck and Contour are a ULD's, when known ("": to be confirmed); left out of the hash when empty, so that a
	// container's command hashes as before V2.121.
	Deck         string `json:",omitempty"`
	Contour      string `json:",omitempty"`
	BookingID    string `json:",omitempty"`
	CapacityLine int    `json:",omitempty"`
	OccurredAt   time.Time
}

// PlanLoadUnit plans a load unit for a consolidation, its limits frozen from the reference data with the edition.
// The receipt's item is the unit's number.
type PlanLoadUnit struct {
	Deps
	Equipment Equipment
	ULDs      ULDLimits // V2.121
}

func (h PlanLoadUnit) Handle(ctx context.Context, c PlanLoadUnitCommand) (Receipt, error) {
	hash, entered, stored, replayed, err := h.begin(ctx, c.Scope, c.CommandID, c.OccurredAt, c)
	if err != nil || replayed {
		return stored, err
	}
	if h.Equipment == nil {
		return Receipt{}, ErrMissingDependency
	}
	if err = h.authorize(ctx, c.Scope, ActionPlanLoadUnit, c.ConsolidationID); err != nil {
		return Receipt{}, err
	}
	// The consolidation is read first, so that an unknown one is not found whatever the type, and a ULD of another
	// kind of consolidation is refused before its limits are asked for.
	var kind phy.Kind
	if err = h.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		consol, _, err := h.Consolidations.Read(txCtx, c.Scope.TenantID, c.ConsolidationID)
		if err == nil {
			kind = consol.State().Kind
		}
		return err
	}); err != nil {
		return Receipt{}, err
	}
	var limits phy.UnitLimits
	var uld phy.ULDPlan
	switch {
	case c.Kind == phy.UnitContainer: // other kinds of consolidation are refused by the consolidation
		if c.Deck != "" || c.Contour != "" || c.BookingID != "" || c.CapacityLine != 0 {
			return Receipt{}, fmt.Errorf("%w: a container takes no deck, contour, booking or capacity line; they are a ULD's", phy.ErrInvalidLoadUnit)
		}
		if limits, err = h.Equipment.ContainerType(ctx, c.TypeCode); err != nil {
			return Receipt{}, err
		}
	case c.Kind == phy.UnitULD && kind == phy.KindAirConsol: // a ULD of another kind of consolidation is refused by it
		if h.ULDs == nil {
			return Receipt{}, ErrMissingDependency
		}
		if c.CapacityLine < 0 || c.CapacityLine > 0 && c.BookingID == "" {
			return Receipt{}, fmt.Errorf("%w: a capacity line (above 0) is named with its booking", phy.ErrInvalidLoadUnit)
		}
		if uld, err = h.ULDs.ULDLimits(ctx, c.Scope.TenantID, c.ConsolidationID, ULDAsk{Type: c.TypeCode, Deck: c.Deck, Contour: c.Contour,
			BookingID: c.BookingID, CapacityLine: c.CapacityLine}); err != nil {
			return Receipt{}, err
		}
	}
	return h.changeConsolidationItem(ctx, c.Scope, c.CommandID, hash, entered, c.ConsolidationID, c.ExpectedRevision,
		func(_ context.Context, consol *phy.Consolidation) (int, error) {
			if c.Kind == phy.UnitULD {
				return consol.PlanULD(uld, c.Scope.ActorID, c.OccurredAt)
			}
			return consol.PlanLoadUnit(c.Kind, limits, c.Scope.ActorID, c.OccurredAt)
		})
}

type RemovePlannedLoadUnitCommand struct {
	CommandID        string
	Scope            Scope
	ConsolidationID  phy.ConsolidationID
	ExpectedRevision int64
	UnitNo           int
	Reason           string
	OccurredAt       time.Time
}

// RemovePlannedLoadUnit removes a planned load unit with a reason, refused once a stuffing is opened on it (read
// under the consolidation's FOR UPDATE lock, which an opening's FOR SHARE lock waits for). The receipt's item is the
// unit's number.
type RemovePlannedLoadUnit struct{ Deps }

func (h RemovePlannedLoadUnit) Handle(ctx context.Context, c RemovePlannedLoadUnitCommand) (Receipt, error) {
	hash, entered, stored, replayed, err := h.begin(ctx, c.Scope, c.CommandID, c.OccurredAt, c)
	if err != nil || replayed {
		return stored, err
	}
	if err = h.authorize(ctx, c.Scope, ActionRemovePlannedLoadUnit, c.ConsolidationID); err != nil {
		return Receipt{}, err
	}
	return h.changeConsolidationItem(ctx, c.Scope, c.CommandID, hash, entered, c.ConsolidationID, c.ExpectedRevision,
		func(txCtx context.Context, consol *phy.Consolidation) (int, error) {
			uses, err := h.Executions.UnitUses(txCtx, c.Scope.TenantID, c.ConsolidationID)
			if err != nil {
				return 0, err
			}
			_, inUse := uses[c.UnitNo]
			cancelled, err := h.Executions.LastCancellations(txCtx, c.Scope.TenantID, c.ConsolidationID)
			if err != nil {
				return 0, err
			}
			return c.UnitNo, consol.RemovePlannedLoadUnitAfter(c.UnitNo, c.Reason, c.Scope.ActorID, c.OccurredAt, inUse, cancelled[c.UnitNo])
		})
}
