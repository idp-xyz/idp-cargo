// Package phy assembles the PHY (Physical Logistics) bounded context for consolidations and their houses
// (PHY V0.1) and their physical facts, cargo lots and tender load executions (PHY V0.2). Code outside PHY uses
// it through package api; everything under internal/ is private to PHY.
package phy

import (
	"context"
	"errors"
	"fmt"
	phyhttp "go.idp.xyz/idp-cargo/internal/contexts/phy/internal/adapters/http"
	"go.idp.xyz/idp-cargo/internal/foundation/httpapi"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	bentooutbox "go.idp.xyz/idp-bento-go/postgres/outbox"
	bentorepo "go.idp.xyz/idp-bento-go/repository"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	"go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	fulacl "go.idp.xyz/idp-cargo/internal/contexts/phy/internal/adapters/ful"
	"go.idp.xyz/idp-cargo/internal/contexts/phy/internal/adapters/postgres"
	refacl "go.idp.xyz/idp-cargo/internal/contexts/phy/internal/adapters/reference"
	"go.idp.xyz/idp-cargo/internal/contexts/phy/internal/application"
	"go.idp.xyz/idp-cargo/internal/contexts/phy/internal/domain"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
	"go.idp.xyz/idp-cargo/internal/foundation/settings"
	"go.idp.xyz/idp-cargo/internal/kernel"
	refapi "go.idp.xyz/idp-cargo/internal/reference/api"
)

// Module wires PHY's use cases to PostgreSQL through IDP-Bento-Go, to FUL's LoadIntent v1 and to the
// location and equipment reference data.
type Module struct {
	db         *bentopg.DB
	outbox     *bentooutbox.Store
	intents    application.LoadIntents
	operations application.TransferOperations // nil until wired (V2.141): a transfer is then refused
	auth       api.Authorizer
	clock      bento.SystemClock
	window     kernel.RecordWindow
	locations  application.Locations       // nil until wired
	equipment  application.Equipment       // nil until wired
	ulds       application.ULDLimits       // nil until wired (V2.121)
	plans      application.LoadPlanSources // nil until wired (V2.123)
	attempts   int                         // 0: the default of the command path
	backoff    time.Duration               // 0: the default of the command path
	retrySet   bool                        // WithConflictRetry was given
}

// Option configures a Module.
type Option func(*Module)

// WithOperations wires FUL's record of one-step operations (V2.141; LT-5): a transfer of a lot's packs names the
// re-plan operation it is a step of, and PHY asks FUL for it. Without it TransferLotPacks is refused.
func WithOperations(q fulapi.ExecutionOperationQueries) Option {
	return func(m *Module) {
		if q != nil {
			m.operations = fulacl.TransferOperations{FUL: q}
		}
	}
}

// WithRecordWindow sets how far a command's business time may lie before the time PHY records it (T1). The
// default is kernel.DefaultRecordWindow.
func WithRecordWindow(w kernel.RecordWindow) Option { return func(m *Module) { m.window = w } }

// WithConflictRetry sets how a command that finds a stuffing busy, or the stuffings loading a lot changed, is run
// again: attempts is the number of runs in all, at least 1 (1: no retry), and backoff the first wait between them, not
// negative (0: the default of 5 ms), doubled for each next one, to at most a second, with up to its own length added at
// random. The defaults, without this option, are 6 attempts and 5 ms. New refuses an attempts below 1, 0 included, so
// that 0 cannot silently mean six, and a negative backoff. A stale revision is never retried.
func WithConflictRetry(attempts int, backoff time.Duration) Option {
	return func(m *Module) { m.attempts, m.backoff, m.retrySet = attempts, backoff, true }
}

// WithLocations gives PHY the location reference data that consolidation routes are resolved against (F2).
// Without it no consolidation can be created.
func WithLocations(l refapi.Locations) Option {
	return func(m *Module) {
		if l != nil {
			m.locations = refacl.Locations{Ref: l}
		}
	}
}

// WithULDLimits gives PHY the source of a ULD's limits (V2.121): the composition root's, which reads the reference
// data, BOOK and ORG. Without it no ULD can be planned.
func WithULDLimits(s api.ULDLimitSource) Option {
	return func(m *Module) {
		if s != nil {
			m.ulds = uldLimits{s}
		}
	}
}

// uldLimits puts the composition root's answer into PHY's domain: the source is trusted as the reference adapter is,
// and the consolidation checks the plan's form.
type uldLimits struct{ api.ULDLimitSource }

func (u uldLimits) ULDLimits(ctx context.Context, tenant domain.TenantID, consolidation domain.ConsolidationID, ask application.ULDAsk) (domain.ULDPlan, error) {
	uldType := ask.Type
	got, err := u.ResolveULDLimits(ctx, api.ResolveULDLimits{TenantID: string(tenant), ConsolidationID: string(consolidation), ULDType: ask.Type,
		Deck: ask.Deck, Contour: ask.Contour, BookingID: ask.BookingID, CapacityLine: ask.CapacityLine})
	if err != nil {
		if errors.Is(err, api.ErrRejected) || errors.Is(err, api.ErrNotFound) {
			return domain.ULDPlan{}, fmt.Errorf("%w: %v", application.ErrULDRefused, err)
		}
		return domain.ULDPlan{}, err
	}
	// the deck and contour asked for, else the booking's entry's
	plan := domain.ULDPlan{Type: uldType, Deck: got.Deck, Contour: got.Contour, Edition: got.Edition, BookingID: got.BookingID, CapacityVersion: got.CapacityVersion,
		CapacityLine: got.CapacityLine, AirlinePartyID: got.AirlinePartyID, AirlineVersion: got.AirlineVersion}
	for _, f := range got.Figures {
		plan.Figures = append(plan.Figures, domain.ULDFigure(f))
	}
	return plan, nil
}

// WithEquipment gives PHY the equipment reference data that planned load units are resolved against (PB8).
// Without it no load unit can be planned.
func WithEquipment(e refapi.Equipment) Option {
	return func(m *Module) {
		if e != nil {
			m.equipment = refacl.Equipment{Ref: e}
		}
	}
}

var (
	_ api.Commands             = (*Module)(nil)
	_ api.Queries              = (*Module)(nil)
	_ api.LotListQueries       = (*Module)(nil)
	_ api.ExecutionListQueries = (*Module)(nil)
)

// New assembles PHY. ful answers LoadIntent v1 for the shipments PHY attaches and closes (relationship 7);
// the composition root passes FUL's module. PHY never writes to FUL: the caller records the attachment in
// FUL after PHY committed it (rule T6 in S1).
func New(db *bentopg.DB, ful fulapi.LoadIntentQueries, auth api.Authorizer, opts ...Option) (*Module, error) {
	if db == nil || ful == nil || auth == nil {
		return nil, errors.New("phy: module needs a database, FUL's load intents and an authorizer")
	}
	m := &Module{db: db, intents: fulacl.LoadIntents{FUL: ful}, auth: auth, window: kernel.DefaultRecordWindow}
	for _, opt := range opts {
		opt(m)
	}
	if !m.window.Valid() {
		return nil, errors.New("phy: the record window must not be negative")
	}
	if m.retrySet && (m.attempts < 1 || m.backoff < 0) {
		return nil, fmt.Errorf("phy: WithConflictRetry takes at least 1 attempt and a backoff that is not negative, not %d and %v", m.attempts, m.backoff)
	}
	outbox, err := bentooutbox.NewStore(db)
	if err != nil {
		return nil, err
	}
	m.outbox = outbox
	return m, nil
}

func (m *Module) CreateConsolidation(ctx context.Context, cmd api.CreateConsolidation) (api.Receipt, error) {
	r, err := application.CreateConsolidation{Deps: m.deps(cmd.TenantID, cmd.CommandID), Locations: m.locations}.Handle(ctx,
		application.CreateConsolidationCommand{CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID),
			ConsolidationID: domain.ConsolidationID(cmd.ConsolidationID), Mode: domain.Mode(cmd.Mode), Kind: domain.Kind(cmd.Kind),
			Operator: cmd.OperatingLegalEntityID, Origin: cmd.Origin, Destination: cmd.Destination,
			PlannedDeparture: stored(cmd.PlannedDeparture), HouseCutOff: stored(cmd.HouseCutOff), OccurredAt: stored(cmd.OccurredAt)})
	return toReceipt(r, err)
}

func (m *Module) AmendConsolidation(ctx context.Context, cmd api.AmendConsolidation) (api.Receipt, error) {
	r, err := application.AmendConsolidation{Deps: m.deps(cmd.TenantID, cmd.CommandID), Locations: m.locations}.Handle(ctx,
		application.AmendConsolidationCommand{CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID),
			ConsolidationID: domain.ConsolidationID(cmd.ConsolidationID), ExpectedRevision: cmd.ExpectedRevision, Origin: cmd.Origin,
			Destination: cmd.Destination, PlannedDeparture: stored(cmd.PlannedDeparture), HouseCutOff: stored(cmd.HouseCutOff),
			Reason: cmd.Reason, OccurredAt: stored(cmd.OccurredAt)})
	return toReceipt(r, err)
}

func (m *Module) CloseConsolidation(ctx context.Context, cmd api.CloseConsolidation) (api.Receipt, error) {
	r, err := application.CloseConsolidation{Deps: m.deps(cmd.TenantID, cmd.CommandID), Intents: m.intents}.Handle(ctx,
		application.CloseConsolidationCommand{CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID),
			ConsolidationID: domain.ConsolidationID(cmd.ConsolidationID), ExpectedRevision: cmd.ExpectedRevision, OverrunReason: cmd.OverrunReason,
			OccurredAt: stored(cmd.OccurredAt)})
	return toReceipt(r, err)
}

func (m *Module) ReopenConsolidation(ctx context.Context, cmd api.ReopenConsolidation) (api.Receipt, error) {
	r, err := application.ReopenConsolidation{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx,
		application.ReopenConsolidationCommand{CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID),
			ConsolidationID: domain.ConsolidationID(cmd.ConsolidationID), ExpectedRevision: cmd.ExpectedRevision, Reason: cmd.Reason,
			OccurredAt: stored(cmd.OccurredAt)})
	return toReceipt(r, err)
}

func (m *Module) ReopenReconciliation(ctx context.Context, cmd api.ReopenReconciliation) (api.Receipt, error) {
	r, err := application.ReopenReconciliation{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx,
		application.ReopenReconciliationCommand{CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID),
			ConsolidationID: domain.ConsolidationID(cmd.ConsolidationID), ExpectedRevision: cmd.ExpectedRevision, Reason: cmd.Reason,
			OccurredAt: stored(cmd.OccurredAt)})
	return toReceipt(r, err)
}

func (m *Module) CancelConsolidation(ctx context.Context, cmd api.CancelConsolidation) (api.Receipt, error) {
	r, err := application.CancelConsolidation{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx,
		application.CancelConsolidationCommand{CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID),
			ConsolidationID: domain.ConsolidationID(cmd.ConsolidationID), ExpectedRevision: cmd.ExpectedRevision, Reason: cmd.Reason,
			OccurredAt: stored(cmd.OccurredAt)})
	return toReceipt(r, err)
}

func (m *Module) AttachHouse(ctx context.Context, cmd api.AttachHouse) (api.Receipt, error) {
	r, err := application.AttachHouse{Deps: m.deps(cmd.TenantID, cmd.CommandID), Intents: m.intents}.Handle(ctx,
		application.AttachHouseCommand{CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID),
			ConsolidationID: domain.ConsolidationID(cmd.ConsolidationID), ShipmentID: domain.ShipmentID(cmd.ShipmentID),
			ExpectedMembership: cmd.ExpectedMembershipRevision, OccurredAt: stored(cmd.OccurredAt)})
	return toReceipt(r, err)
}

func (m *Module) AttachSplitHouse(ctx context.Context, cmd api.AttachSplitHouse) (api.Receipt, error) {
	r, err := application.AttachSplitHouse{Deps: m.deps(cmd.TenantID, cmd.CommandID), Intents: m.intents}.Handle(ctx,
		application.AttachSplitHouseCommand{CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID),
			ConsolidationID: domain.ConsolidationID(cmd.ConsolidationID), ShipmentID: domain.ShipmentID(cmd.ShipmentID),
			FromShipmentID: domain.ShipmentID(cmd.FromShipmentID), FromEntryNo: cmd.FromEntryNo, ExpectedMembership: cmd.ExpectedMembershipRevision,
			OccurredAt: stored(cmd.OccurredAt)})
	return toReceipt(r, err)
}

func (m *Module) DetachHouse(ctx context.Context, cmd api.DetachHouse) (api.Receipt, error) {
	r, err := application.DetachHouse{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx,
		application.DetachHouseCommand{CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID),
			ConsolidationID: domain.ConsolidationID(cmd.ConsolidationID), ShipmentID: domain.ShipmentID(cmd.ShipmentID),
			ExpectedMembership: cmd.ExpectedMembershipRevision, Reason: domain.Reason(cmd.Reason), ReasonText: cmd.ReasonText,
			OccurredAt: stored(cmd.OccurredAt)})
	return toReceipt(r, err)
}

func (m *Module) TransferHouse(ctx context.Context, cmd api.TransferHouse) (api.Receipt, error) {
	r, err := application.TransferHouse{Deps: m.deps(cmd.TenantID, cmd.CommandID), Intents: m.intents}.Handle(ctx,
		application.TransferHouseCommand{CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID),
			From: domain.ConsolidationID(cmd.ConsolidationID), To: domain.ConsolidationID(cmd.ToConsolidationID),
			ShipmentID: domain.ShipmentID(cmd.ShipmentID), ExpectedMembership: cmd.ExpectedMembershipRevision,
			Reason: domain.Reason(cmd.Reason), ReasonText: cmd.ReasonText, OccurredAt: stored(cmd.OccurredAt)})
	return toReceipt(r, err)
}

func (m *Module) RefreshHouseIntent(ctx context.Context, cmd api.RefreshHouseIntent) (api.Receipt, error) {
	r, err := application.RefreshHouseIntent{Deps: m.deps(cmd.TenantID, cmd.CommandID), Intents: m.intents}.Handle(ctx,
		application.RefreshHouseIntentCommand{CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID),
			ConsolidationID: domain.ConsolidationID(cmd.ConsolidationID), ShipmentID: domain.ShipmentID(cmd.ShipmentID),
			ExpectedMembership: cmd.ExpectedMembershipRevision, OccurredAt: stored(cmd.OccurredAt)})
	return toReceipt(r, err)
}

func (m *Module) EndMembershipForCancelledShipment(ctx context.Context, cmd api.EndMembershipForCancelledShipment) (api.Receipt, error) {
	r, err := application.EndMembershipForCancelledShipment{Deps: m.deps(cmd.TenantID, cmd.CommandID), Intents: m.intents}.Handle(ctx,
		application.EndMembershipCommand{CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID),
			ConsolidationID: domain.ConsolidationID(cmd.ConsolidationID), ShipmentID: domain.ShipmentID(cmd.ShipmentID),
			ExpectedMembership: cmd.ExpectedMembershipRevision, OccurredAt: stored(cmd.OccurredAt)})
	return toReceipt(r, err)
}

func (m *Module) ReconcileConsolidation(ctx context.Context, cmd api.ReconcileConsolidation) (api.Receipt, error) {
	r, err := application.ReconcileConsolidation{Deps: m.deps(cmd.TenantID, cmd.CommandID), Intents: m.intents}.Handle(ctx,
		application.ReconcileConsolidationCommand{CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID),
			ConsolidationID: domain.ConsolidationID(cmd.ConsolidationID), ExpectedRevision: cmd.ExpectedRevision, OccurredAt: stored(cmd.OccurredAt)})
	return toReceipt(r, err)
}

func (m *Module) PlanLoadUnit(ctx context.Context, cmd api.PlanLoadUnit) (api.Receipt, error) {
	r, err := application.PlanLoadUnit{Deps: m.deps(cmd.TenantID, cmd.CommandID), Equipment: m.equipment, ULDs: m.ulds}.Handle(ctx,
		application.PlanLoadUnitCommand{CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID),
			ConsolidationID: domain.ConsolidationID(cmd.ConsolidationID), ExpectedRevision: cmd.ExpectedRevision,
			Kind: domain.LoadUnitKind(cmd.Kind), TypeCode: cmd.TypeCode, Deck: cmd.Deck, Contour: cmd.Contour, BookingID: cmd.BookingID,
			CapacityLine: cmd.CapacityLine, OccurredAt: stored(cmd.OccurredAt)})
	return toReceipt(r, err)
}

func (m *Module) RemovePlannedLoadUnit(ctx context.Context, cmd api.RemovePlannedLoadUnit) (api.Receipt, error) {
	r, err := application.RemovePlannedLoadUnit{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx,
		application.RemovePlannedLoadUnitCommand{CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID),
			ConsolidationID: domain.ConsolidationID(cmd.ConsolidationID), ExpectedRevision: cmd.ExpectedRevision, UnitNo: cmd.UnitNo,
			Reason: cmd.Reason, OccurredAt: stored(cmd.OccurredAt)})
	return toReceipt(r, err)
}

func (m *Module) GetConsolidation(ctx context.Context, q api.GetConsolidation) (api.Consolidation, error) {
	c, revision, houses, uses, err := m.reads(q.TenantID).Consolidation(ctx, domain.TenantID(q.TenantID), domain.ConsolidationID(q.ConsolidationID))
	if err != nil {
		return api.Consolidation{}, classify(err)
	}
	st := c.State()
	out := api.Consolidation{TenantID: string(st.TenantID), ConsolidationID: string(st.ConsolidationID), Revision: revision,
		Mode: string(st.Mode), Kind: string(st.Kind), OperatingLegalEntityID: st.OperatingLegalEntityID, State: string(st.State),
		Current: version(c.Current())}
	for _, v := range st.Versions {
		out.Versions = append(out.Versions, version(v))
	}
	for _, h := range houses {
		e := h.Entry
		out.Members = append(out.Members, api.Member{ShipmentID: string(h.ShipmentID), EntryNo: e.No, MembershipRevision: h.MembershipRevision,
			FULRevision: e.FULRevision, PlanVersion: e.PlanVersion, Packs: e.Scope.Packs, GrossWeight: e.Scope.GrossWeight,
			Volume: e.Scope.Volume, AttachedAt: e.At})
	}
	for _, u := range st.LoadUnits {
		out.LoadUnits = append(out.LoadUnits, loadUnit(u, uses))
	}
	return out, nil
}

// loadUnit is a unit as published: PLANNED, IN_USE while its stuffing is open, CLOSED once it is closed, or REMOVED. A
// stuffing given up (CANCELLED) is not a use of the unit: uses holds the unit's stuffing that is not cancelled, so the
// unit is PLANNED again without one.
func loadUnit(u domain.PlannedLoadUnit, uses map[int]application.UnitUse) api.PlannedLoadUnit {
	l := u.Limits
	out := api.PlannedLoadUnit{UnitNo: u.No, Kind: string(u.Kind), TypeCode: l.TypeCode, TEUTenths: l.TEUTenths, MaxGrossKg: l.MaxGrossKg,
		TareKg: l.TareKg, CapacityCM3: l.CapacityCM3, EquipmentEdition: l.Edition, Status: string(u.Status), PlannedAt: u.PlannedAt,
		RemoveReason: u.RemoveReason, RemovedAt: u.RemovedAt}
	if p := u.ULD; p != nil {
		out.TypeCode = p.Type
		out.ULD = &api.PlannedULD{Deck: p.Deck, Contour: p.Contour, Edition: p.Edition, BookingID: p.BookingID, CapacityVersion: p.CapacityVersion,
			CapacityLine: p.CapacityLine, AirlinePartyID: p.AirlinePartyID, AirlineVersion: p.AirlineVersion, Figures: []api.ULDFigure{},
			Assignments: []api.ULDAssignment{}}
		for _, f := range p.Figures {
			out.ULD.Figures = append(out.ULD.Figures, api.ULDFigure(f))
		}
		for _, a := range u.Assignments {
			out.ULD.Assignments = append(out.ULD.Assignments, api.ULDAssignment{No: a.No, BookingID: a.BookingID, CapacityVersion: a.CapacityVersion,
				CapacityLine: a.CapacityLine, By: a.By, At: a.At, EnteredAt: a.EnteredAt})
		}
	}
	if use, ok := uses[u.No]; ok && u.Status == domain.UnitPlanned {
		out.ExecutionID, out.ExecutionState, out.ExecutionRevision = string(use.ExecutionID), string(use.State), use.Revision
		out.Status = api.UnitStatusInUse
		if use.State == domain.ExecutionClosed {
			out.Status = api.UnitStatusClosed
		}
	}
	return out
}

func (m *Module) GetConsolMembership(ctx context.Context, q api.GetConsolMembership) (api.ConsolMembership, error) {
	ms, revision, c, consolRevision, err := m.reads(q.TenantID).Membership(ctx, domain.TenantID(q.TenantID), domain.ShipmentID(q.ShipmentID))
	if err != nil {
		return api.ConsolMembership{}, classify(err)
	}
	st := ms.State()
	out := api.ConsolMembership{TenantID: string(st.TenantID), ShipmentID: string(st.ShipmentID), Stage: st.Stage, Revision: revision}
	for _, e := range st.Entries {
		out.History = append(out.History, entry(e))
	}
	if live, ok := ms.Live(); ok && c != nil {
		cs, v := c.State(), c.Current()
		out.Live, out.Entry = true, entry(live)
		out.Consolidation = api.ConsolidationSnapshot{ConsolidationID: string(cs.ConsolidationID), Revision: consolRevision, Mode: string(cs.Mode),
			Kind: string(cs.Kind), OperatingLegalEntityID: cs.OperatingLegalEntityID, State: string(cs.State), Origin: v.Route.Origin,
			Destination: v.Route.Destination, OriginIATA: v.Route.OriginIATA, DestinationIATA: v.Route.DestinationIATA,
			LocationEdition: v.Route.LocationEdition, PlannedDeparture: v.PlannedDeparture, HouseCutOff: v.HouseCutOff}
	}
	return out, nil
}

func (m *Module) ListOpenConsolidations(ctx context.Context, q api.ListOpenConsolidations) ([]api.ConsolidationSummary, error) {
	list, err := m.reads(q.TenantID).Open(ctx, domain.TenantID(q.TenantID), application.ListFilter{Mode: domain.Mode(q.Mode), Origin: q.Origin,
		Destination: q.Destination, Operator: q.OperatingLegalEntityID, DepartureFrom: q.DepartureFrom, DepartureUntil: q.DepartureUntil, Limit: q.Limit,
		AndClosed: q.AndClosed, After: q.After})
	if err != nil {
		return nil, classify(err)
	}
	out := make([]api.ConsolidationSummary, 0, len(list))
	for _, s := range list {
		v := s.State.Versions[0]
		out = append(out, api.ConsolidationSummary{ConsolidationID: string(s.State.ConsolidationID), Revision: s.Revision, Mode: string(s.State.Mode),
			Kind: string(s.State.Kind), OperatingLegalEntityID: s.State.OperatingLegalEntityID, Origin: v.Route.Origin, Destination: v.Route.Destination,
			OriginIATA: v.Route.OriginIATA, DestinationIATA: v.Route.DestinationIATA, PlannedDeparture: v.PlannedDeparture, HouseCutOff: v.HouseCutOff,
			LiveHouses: s.LiveHouses})
	}
	return out, nil
}

func (m *Module) ListReopenedReconciliations(ctx context.Context, q api.ListReopenedReconciliations) ([]api.ReopenedReconciliation, error) {
	list, err := m.reads(q.TenantID).ReopenedReconciliations(ctx, domain.TenantID(q.TenantID), application.ReopenedFilter{
		ConsolidationID: domain.ConsolidationID(q.ConsolidationID), ShipmentID: domain.ShipmentID(q.ShipmentID), Limit: q.Limit})
	if err != nil {
		return nil, classify(err)
	}
	out := make([]api.ReopenedReconciliation, 0, len(list))
	for _, r := range list {
		out = append(out, api.ReopenedReconciliation{ConsolidationID: string(r.ConsolidationID), State: string(r.State), Version: r.Version.No,
			Reason: r.Version.Reason, ReopenedBy: r.Version.By, ReopenedAt: r.Version.At})
	}
	return out, nil
}

// ListConditionChangesToSettle lists the changes of condition waiting for a review or a claim decision (V2.138).
func (m *Module) ListConditionChangesToSettle(ctx context.Context, q api.ListConditionChangesToSettle) ([]api.ConditionToSettle, error) {
	list, err := m.reads(q.TenantID).ConditionChangesToSettle(ctx, domain.TenantID(q.TenantID), application.ReopenedFilter{
		ConsolidationID: domain.ConsolidationID(q.ConsolidationID), ShipmentID: domain.ShipmentID(q.ShipmentID), Limit: q.Limit})
	if err != nil {
		return nil, classify(err)
	}
	out := make([]api.ConditionToSettle, 0, len(list))
	for _, x := range list {
		awaiting := api.AwaitingConditionClaim
		if x.Review {
			awaiting = api.AwaitingConditionReview
		}
		out = append(out, api.ConditionToSettle{LotID: string(x.LotID), ShipmentID: string(x.ShipmentID), ChangeNo: x.Change.No, Packs: x.Change.Packs,
			From: string(x.Change.From), To: string(x.Change.To), FoundAt: x.Change.FoundAt, RecordedBy: x.Change.By, RecordedAt: x.Change.At, Awaiting: awaiting})
	}
	return out, nil
}

// ListLineCorrectionsToReview lists the corrections of load lines waiting for another person's review (V2.140).
func (m *Module) ListLineCorrectionsToReview(ctx context.Context, q api.ListLineCorrectionsToReview) ([]api.LineCorrectionToReview, error) {
	list, err := m.reads(q.TenantID).LineCorrectionsToReview(ctx, domain.TenantID(q.TenantID), application.ReopenedFilter{
		ConsolidationID: domain.ConsolidationID(q.ConsolidationID), ShipmentID: domain.ShipmentID(q.ShipmentID), Limit: q.Limit})
	if err != nil {
		return nil, classify(err)
	}
	out := make([]api.LineCorrectionToReview, 0, len(list))
	for _, x := range list {
		out = append(out, api.LineCorrectionToReview{ExecutionID: string(x.ExecutionID), CorrectionNo: x.CorrectionNo, LineNo: x.LineNo,
			ConsolidationID: string(x.ConsolidationID), LotID: string(x.LotID), ShipmentID: string(x.ShipmentID), Packs: x.Packs, From: string(x.From),
			To: string(x.To), Reason: x.Reason, RecordedBy: x.RecordedBy, RecordedAt: x.RecordedAt})
	}
	return out, nil
}

// ListUnstatedLoadLines lists the live load lines that state no combination on lots holding packs in two or more (V2.139).
func (m *Module) ListUnstatedLoadLines(ctx context.Context, q api.ListUnstatedLoadLines) ([]api.UnstatedLoadLine, error) {
	list, err := m.reads(q.TenantID).UnstatedLoadLines(ctx, domain.TenantID(q.TenantID), application.ReopenedFilter{
		ConsolidationID: domain.ConsolidationID(q.ConsolidationID), ShipmentID: domain.ShipmentID(q.ShipmentID), Limit: q.Limit})
	if err != nil {
		return nil, classify(err)
	}
	out := make([]api.UnstatedLoadLine, 0, len(list))
	for _, x := range list {
		l := api.UnstatedLoadLine{ExecutionID: string(x.ExecutionID), LineNo: x.LineNo, ConsolidationID: string(x.ConsolidationID), LotID: string(x.LotID),
			ShipmentID: string(x.ShipmentID),
			LivePacks:  x.LivePacks}
		for _, c := range x.Conditions {
			l.Conditions = append(l.Conditions, string(c))
		}
		out = append(out, l)
	}
	return out, nil
}

func version(v domain.Version) api.ConsolidationVersion {
	return api.ConsolidationVersion{Version: v.No, Change: string(v.Change), State: string(v.State), Origin: v.Route.Origin,
		Destination: v.Route.Destination, OriginIATA: v.Route.OriginIATA, DestinationIATA: v.Route.DestinationIATA,
		LocationEdition: v.Route.LocationEdition, PlannedDeparture: v.PlannedDeparture, HouseCutOff: v.HouseCutOff, Reason: v.Reason,
		WrittenAt: v.At, EnteredAt: v.EnteredAt}
}

func entry(e domain.Entry) api.MembershipEntry {
	out := api.MembershipEntry{EntryNo: e.No, ConsolidationID: string(e.ConsolidationID), Start: string(e.Start), PredecessorNo: e.Predecessor,
		FULRevision: e.FULRevision, PlanVersion: e.PlanVersion, Packs: e.Scope.Packs, GrossWeight: e.Scope.GrossWeight, Volume: e.Scope.Volume,
		AttachedAt: e.At, EnteredAt: e.EnteredAt, End: string(e.End), Reason: string(e.Reason), EndedAt: e.EndedAt, SuccessorNo: e.Successor,
		ReworkExecutionID: string(e.ReworkExecutionID), ReworkNo: e.ReworkNo}
	out.SplitFromShipmentID, out.SplitFromEntryNo = string(e.SplitFromShipment), e.SplitFromEntry
	for _, p := range e.Parts {
		out.Parts = append(out.Parts, api.EntryPart{ObligationID: p.ObligationID, ObligationVersion: p.ObligationVersion, OrderID: p.OrderID,
			Packs: p.Packs, PackageType: p.PackageType, GrossWeight: p.GrossWeight, Volume: p.Volume})
	}
	return out
}

func (m *Module) reads(tenant string) application.Reads {
	return application.Reads{Tx: bento.TenantTransactor{DB: m.db, Tenant: tenant},
		Consolidations: postgres.ConsolidationStore{DB: m.db}, Memberships: postgres.MembershipStore{DB: m.db},
		Lots: postgres.LotStore{DB: m.db}, Executions: postgres.ExecutionStore{DB: m.db}, Discrepancies: postgres.Discrepancies{DB: m.db},
		Settings: postgres.SettingsStore{DB: m.db}, Clock: m.clock}
}

func (m *Module) deps(tenant, commandID string) application.Deps {
	return application.Deps{
		Tx:             bento.TenantTransactor{DB: m.db, Tenant: tenant},
		Consolidations: postgres.ConsolidationStore{DB: m.db},
		Memberships:    postgres.MembershipStore{DB: m.db},
		Lots:           postgres.LotStore{DB: m.db},
		Executions:     postgres.ExecutionStore{DB: m.db},
		Receipts:       postgres.CommandReceipts{DB: m.db},
		Outbox:         postgres.Outbox{Writer: m.outbox, CommandID: commandID, RecordedAt: m.clock.Now()},
		Auth:           authorizer{m.auth},
		Clock:          m.clock,
		Window:         m.window,
		Settings:       postgres.SettingsStore{DB: m.db},
		LoadPlans:      postgres.LoadPlanStore{DB: m.db},
		Attempts:       m.attempts,
		Backoff:        m.backoff,
	}
}

func scope(tenant, actor string) application.Scope {
	return application.Scope{TenantID: domain.TenantID(tenant), ActorID: actor}
}

// stored truncates to the microsecond precision of timestamptz, so a consolidation reads back exactly as it
// was written.
func stored(t time.Time) time.Time {
	if t.IsZero() {
		return t
	}
	return t.UTC().Truncate(time.Microsecond)
}

func toReceipt(r application.Receipt, err error) (api.Receipt, error) {
	if err != nil {
		return api.Receipt{}, classify(err)
	}
	return api.Receipt{CommandID: r.CommandID, ConsolidationID: string(r.ConsolidationID), ShipmentID: string(r.ShipmentID),
		LotID: string(r.LotID), ExecutionID: string(r.ExecutionID), NewRevision: r.NewRevision, EntryNo: r.EntryNo, ItemNo: r.ItemNo}, nil
}

type authorizer struct{ api.Authorizer }

func (a authorizer) RequireConsolidationAction(ctx context.Context, s application.Scope, action application.Action, id domain.ConsolidationID) error {
	return a.AuthorizeConsolidationAction(ctx, string(s.TenantID), s.ActorID, string(action), string(id))
}

func (a authorizer) RequireLotAction(ctx context.Context, s application.Scope, action application.Action, id domain.CargoLotID) error {
	return a.AuthorizeConsolidationAction(ctx, string(s.TenantID), s.ActorID, string(action), string(id))
}

// classify wraps known PHY, kernel and Bento causes in their api error kind and passes anything else through.
func classify(err error) error {
	var kind error
	if errors.Is(err, domain.ErrNothingToRefresh) { // a rejection a follower tells apart (V2.189)
		return fmt.Errorf("%w: %w", api.ErrNothingToRefresh, err)
	}
	switch {
	case errors.Is(err, application.ErrUnauthenticated):
		kind = api.ErrUnauthenticated
	case errors.Is(err, application.ErrUnauthorized), errors.Is(err, bento.ErrTenantScopeConflict):
		kind = api.ErrUnauthorized
	case errors.Is(err, application.ErrIdempotencyConflict):
		kind = api.ErrIdempotencyConflict
	case errors.Is(err, domain.ErrConflict), errors.Is(err, bentorepo.ErrConflict), errors.Is(err, bentorepo.ErrAlreadyExists), postgres.Conflict(err),
		errors.Is(err, settings.ErrDuplicate):
		kind = api.ErrConflict
	case errors.Is(err, bentorepo.ErrNotFound):
		kind = api.ErrNotFound
	case errors.Is(err, domain.ErrInvalidConsolidation), errors.Is(err, domain.ErrInvalidRoute), errors.Is(err, domain.ErrInvalidSchedule),
		errors.Is(err, domain.ErrInvalidTransition), errors.Is(err, domain.ErrInvalidChange), errors.Is(err, domain.ErrNotOpen),
		errors.Is(err, domain.ErrHousesAttached), errors.Is(err, domain.ErrNoHouses), errors.Is(err, domain.ErrInvalidIntent),
		errors.Is(err, domain.ErrIntentNotPlanned), errors.Is(err, domain.ErrModeMismatch), errors.Is(err, domain.ErrRouteMismatch),
		errors.Is(err, domain.ErrFCLHouse), errors.Is(err, domain.ErrOverEnvelope), errors.Is(err, domain.ErrInvalidLoadUnit), errors.Is(err, domain.ErrLoadUnitKind),
		errors.Is(err, application.ErrEquipmentRefused), errors.Is(err, application.ErrULDRefused),
		errors.Is(err, domain.ErrWindowMismatch), errors.Is(err, domain.ErrOtherLegalEntity), errors.Is(err, domain.ErrInvalidMembership),
		errors.Is(err, domain.ErrAlreadyAttached), errors.Is(err, domain.ErrNotAttached), errors.Is(err, domain.ErrSameConsolidation),
		errors.Is(err, domain.ErrInvalidReason), errors.Is(err, domain.ErrShipmentNotCancelled),
		errors.Is(err, domain.ErrMemberStale), errors.Is(err, domain.ErrMemberNotAllocated), errors.Is(err, application.ErrInvalidQuery),
		physicalRejection(err),
		errors.Is(err, application.ErrUnknownShipment), errors.Is(err, application.ErrUnknownOperation), errors.Is(err, application.ErrLocationRefused),
		errors.Is(err, kernel.ErrOutsideRecordWindow),
		errors.Is(err, settings.ErrRefused):
		kind = api.ErrRejected
	default:
		return err
	}
	return fmt.Errorf("%w: %w", kind, err)
}

// RegisterHTTP registers PHY's inbound HTTP routes (since V2.107); the composition root calls it.
func (m *Module) RegisterHTTP(r *httpapi.Routes) { phyhttp.Register(r, m) }
