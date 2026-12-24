// Package ful assembles the FUL (Freight Fulfillment) bounded context. Code outside FUL uses it through
// package api; everything under internal/ is private to FUL.
package ful

import (
	"context"
	"errors"
	"fmt"
	fulhttp "go.idp.xyz/idp-cargo/internal/contexts/ful/internal/adapters/http"
	"go.idp.xyz/idp-cargo/internal/foundation/httpapi"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	bentooutbox "go.idp.xyz/idp-bento-go/postgres/outbox"
	bentorepo "go.idp.xyz/idp-bento-go/repository"
	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
	comapi "go.idp.xyz/idp-cargo/internal/contexts/com/api"
	"go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	bookacl "go.idp.xyz/idp-cargo/internal/contexts/ful/internal/adapters/book"
	comacl "go.idp.xyz/idp-cargo/internal/contexts/ful/internal/adapters/com"
	phyacl "go.idp.xyz/idp-cargo/internal/contexts/ful/internal/adapters/phy"
	"go.idp.xyz/idp-cargo/internal/contexts/ful/internal/adapters/postgres"
	refacl "go.idp.xyz/idp-cargo/internal/contexts/ful/internal/adapters/reference"
	"go.idp.xyz/idp-cargo/internal/contexts/ful/internal/application"
	"go.idp.xyz/idp-cargo/internal/contexts/ful/internal/domain"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
	"go.idp.xyz/idp-cargo/internal/kernel"
	refapi "go.idp.xyz/idp-cargo/internal/reference/api"
)

// Module wires FUL's use cases to PostgreSQL through IDP-Bento-Go and to COM's query side.
type Module struct {
	db        *bentopg.DB
	outbox    *bentooutbox.Store
	com       comapi.Queries
	auth      api.Authorizer
	clock     bento.SystemClock
	window    kernel.RecordWindow
	locations application.Locations         // location reference data (F2); nil until wired
	consols   application.ConsolMemberships // PHY's ConsolMembership v1 (V0.4); nil until wired
	evidence  application.PhysicalEvidence  // PHY's PhysicalLoadEvidence v1 (V0.4); nil until wired
	bookings  application.CarrierCapacity   // BOOK's CarrierBooking v1 (V2.110); nil until wired
}

// WithCarrierBookings gives FUL BOOK's CarrierBooking v1, which it reads before linking a shipment's main carriage
// to a booking's capacity (V2.110). Without it LinkCarrierCapacity is refused.
func WithCarrierBookings(q bookapi.Queries) Option {
	return func(m *Module) {
		if q != nil {
			m.bookings = bookacl.Capacity{BOOK: q}
		}
	}
}

// WithPhysicalEvidence gives FUL PHY's PhysicalLoadEvidence v1 (relationship 8), which it reads before
// recording a shipment's verified load evidence. Without it that command is refused.
func WithPhysicalEvidence(q phyapi.PhysicalLoadEvidenceQueries) Option {
	return func(m *Module) {
		if q != nil {
			m.evidence = phyacl.Evidence{PHY: q}
		}
	}
}

// Option configures a Module.
type Option func(*Module)

// WithRecordWindow sets how far a command's business time may lie before the time FUL records it, and how
// much clock skew after it is tolerated (T1). The default is kernel.DefaultRecordWindow.
func WithRecordWindow(w kernel.RecordWindow) Option { return func(m *Module) { m.window = w } }

// WithLocations gives FUL the location reference data that routes are resolved against (F2). Without it a
// plan cannot name locations.
func WithLocations(l refapi.Locations) Option {
	return func(m *Module) {
		if l != nil {
			m.locations = refacl.Locations{Ref: l}
		}
	}
}

// WithConsolMemberships gives FUL PHY's ConsolMembership v1 (relationship 8), which it reads before recording a
// consol attachment or detachment. Without it those commands are refused.
func WithConsolMemberships(q phyapi.ConsolMembershipQueries) Option {
	return func(m *Module) {
		if q != nil {
			m.consols = phyacl.Memberships{PHY: q}
		}
	}
}

var (
	_ api.Commands                  = (*Module)(nil)
	_ api.ConsolAttachmentCommands  = (*Module)(nil)
	_ api.LoadEvidenceCommands      = (*Module)(nil)
	_ api.Queries                   = (*Module)(nil)
	_ api.LoadIntentQueries         = (*Module)(nil)
	_ api.AirOperationPlanQueries   = (*Module)(nil)
	_ api.OceanOperationPlanQueries = (*Module)(nil)
	_ api.OceanEvidenceQueries      = (*Module)(nil)
	_ api.OceanOperationQueries     = (*Module)(nil)
	_ api.CapacityCommands          = (*Module)(nil)
	_ api.ExecutionQueries          = (*Module)(nil)
	_ api.DepartureQueries          = (*Module)(nil)
)

// New assembles FUL. com answers which obligation versions a shipment may plan; the composition root
// passes COM's module. FUL never writes to COM: the caller reserves and releases obligations through
// COM's ObligationReservation v1 (rule T6 in S1).
func New(db *bentopg.DB, com comapi.Queries, auth api.Authorizer, opts ...Option) (*Module, error) {
	if db == nil || com == nil || auth == nil {
		return nil, errors.New("ful: module needs a database, COM queries and an authorizer")
	}
	outbox, err := bentooutbox.NewStore(db)
	if err != nil {
		return nil, err
	}
	m := &Module{db: db, outbox: outbox, com: com, auth: auth, window: kernel.DefaultRecordWindow}
	for _, opt := range opts {
		opt(m)
	}
	if !m.window.Valid() {
		return nil, errors.New("ful: the record window must not be negative")
	}
	return m, nil
}

func (m *Module) CreateShipmentFromObligation(ctx context.Context, cmd api.CreateShipmentFromObligation) (api.Receipt, error) {
	receipt, err := application.CreateShipmentFromObligation{Deps: m.deps(cmd.TenantID, cmd.CommandID), Obligations: m.obligations()}.Handle(ctx,
		application.CreateShipmentFromObligationCommand{
			CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID), ShipmentID: domain.ShipmentID(cmd.ShipmentID),
			ObligationID: domain.ObligationID(cmd.ObligationID), ObligationVersion: cmd.ObligationVersion,
			Part: part(cmd.Packs, cmd.GrossWeight, cmd.Volume), OccurredAt: stored(cmd.OccurredAt),
		})
	return toReceipt(receipt, err)
}

func (m *Module) AddObligationToShipment(ctx context.Context, cmd api.AddObligationToShipment) (api.Receipt, error) {
	receipt, err := application.AddObligationToShipment{Deps: m.deps(cmd.TenantID, cmd.CommandID), Obligations: m.obligations()}.Handle(ctx,
		application.AddObligationToShipmentCommand{
			CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID), ShipmentID: domain.ShipmentID(cmd.ShipmentID),
			ExpectedRevision: cmd.ExpectedRevision, ObligationID: domain.ObligationID(cmd.ObligationID), ObligationVersion: cmd.ObligationVersion,
			Part: part(cmd.Packs, cmd.GrossWeight, cmd.Volume), OccurredAt: stored(cmd.OccurredAt),
		})
	return toReceipt(receipt, err)
}

func (m *Module) ChangeShipmentPart(ctx context.Context, cmd api.ChangeShipmentPart) (api.Receipt, error) {
	receipt, err := application.ChangeShipmentPart{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx, application.ChangeShipmentPartCommand{
		CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID), ShipmentID: domain.ShipmentID(cmd.ShipmentID),
		ExpectedRevision: cmd.ExpectedRevision, ObligationID: domain.ObligationID(cmd.ObligationID), ObligationVersion: cmd.ObligationVersion,
		Part: part(cmd.Packs, cmd.GrossWeight, cmd.Volume), Reason: cmd.Reason, OccurredAt: stored(cmd.OccurredAt),
	})
	return toReceipt(receipt, err)
}

func (m *Module) AmendShipmentPlan(ctx context.Context, cmd api.AmendShipmentPlan) (api.Receipt, error) {
	route := domain.Route{Mode: domain.TransportMode(cmd.TransportMode), ContainerMode: domain.ContainerMode(cmd.ContainerMode),
		Origin: cmd.Origin, Destination: cmd.Destination,
		Departure: kernel.ValidityInterval{From: stored(cmd.DepartureWindow.From), Until: stored(cmd.DepartureWindow.Until)}}
	receipt, err := application.AmendShipmentPlan{Deps: m.deps(cmd.TenantID, cmd.CommandID), Locations: m.locations, Modes: comacl.Obligations{COM: m.com}}.Handle(ctx, application.AmendShipmentPlanCommand{
		CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID), ShipmentID: domain.ShipmentID(cmd.ShipmentID),
		ExpectedRevision: cmd.ExpectedRevision, Route: route, Reason: cmd.Reason, OccurredAt: stored(cmd.OccurredAt),
	})
	return toReceipt(receipt, err)
}

func (m *Module) ConfirmShipmentPlan(ctx context.Context, cmd api.ConfirmShipmentPlan) (api.Receipt, error) {
	receipt, err := application.ConfirmShipmentPlan{Deps: m.deps(cmd.TenantID, cmd.CommandID), Obligations: m.obligations()}.Handle(ctx,
		application.ConfirmShipmentPlanCommand{
			CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID), ShipmentID: domain.ShipmentID(cmd.ShipmentID),
			ExpectedRevision: cmd.ExpectedRevision, OccurredAt: stored(cmd.OccurredAt),
		})
	return toReceipt(receipt, err)
}

func (m *Module) ReleaseObligationFromShipment(ctx context.Context, cmd api.ReleaseObligationFromShipment) (api.Receipt, error) {
	receipt, err := application.ReleaseObligationFromShipment{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx,
		application.ReleaseObligationFromShipmentCommand{
			CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID), ShipmentID: domain.ShipmentID(cmd.ShipmentID),
			ExpectedRevision: cmd.ExpectedRevision, ObligationID: domain.ObligationID(cmd.ObligationID), ObligationVersion: cmd.ObligationVersion,
			OccurredAt: stored(cmd.OccurredAt),
		})
	return toReceipt(receipt, err)
}

func (m *Module) CancelShipment(ctx context.Context, cmd api.CancelShipment) (api.Receipt, error) {
	receipt, err := application.CancelShipment{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx, application.CancelShipmentCommand{
		CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID), ShipmentID: domain.ShipmentID(cmd.ShipmentID),
		ExpectedRevision: cmd.ExpectedRevision, Reason: cmd.Reason, OccurredAt: stored(cmd.OccurredAt),
	})
	return toReceipt(receipt, err)
}

func (m *Module) RecordConsolAttachment(ctx context.Context, cmd api.RecordConsolAttachment) (api.Receipt, error) {
	receipt, err := application.RecordConsolAttachment{Deps: m.deps(cmd.TenantID, cmd.CommandID), Memberships: m.consols}.Handle(ctx,
		application.RecordConsolAttachmentCommand{
			CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID), ShipmentID: domain.ShipmentID(cmd.ShipmentID),
			ExpectedRevision: cmd.ExpectedRevision, ConsolidationID: cmd.ConsolidationID, OccurredAt: stored(cmd.OccurredAt),
		})
	return toReceipt(receipt, err)
}

func (m *Module) RecordVerifiedLoadEvidence(ctx context.Context, cmd api.RecordVerifiedLoadEvidence) (api.Receipt, error) {
	receipt, err := application.RecordVerifiedLoadEvidence{Deps: m.deps(cmd.TenantID, cmd.CommandID), Evidence: m.evidence}.Handle(ctx,
		application.RecordVerifiedLoadEvidenceCommand{CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID),
			ShipmentID: domain.ShipmentID(cmd.ShipmentID), ExpectedRevision: cmd.ExpectedRevision, OccurredAt: stored(cmd.OccurredAt)})
	return toReceipt(receipt, err)
}

func (m *Module) RecordConsolDetachment(ctx context.Context, cmd api.RecordConsolDetachment) (api.Receipt, error) {
	receipt, err := application.RecordConsolDetachment{Deps: m.deps(cmd.TenantID, cmd.CommandID), Memberships: m.consols}.Handle(ctx,
		application.RecordConsolDetachmentCommand{
			CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID), ShipmentID: domain.ShipmentID(cmd.ShipmentID),
			ExpectedRevision: cmd.ExpectedRevision, ConsolidationID: cmd.ConsolidationID, OccurredAt: stored(cmd.OccurredAt),
		})
	return toReceipt(receipt, err)
}

func (m *Module) LinkCarrierCapacity(ctx context.Context, cmd api.LinkCarrierCapacity) (api.Receipt, error) {
	receipt, err := application.LinkCarrierCapacity{Deps: m.deps(cmd.TenantID, cmd.CommandID), Bookings: m.bookings}.Handle(ctx,
		application.LinkCarrierCapacityCommand{CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID),
			ShipmentID: domain.ShipmentID(cmd.ShipmentID), ExpectedRevision: cmd.ExpectedRevision, BookingID: cmd.BookingID, Line: cmd.Line,
			OccurredAt: stored(cmd.OccurredAt)})
	return toReceipt(receipt, err)
}

func (m *Module) RecordCustomerDateAnswer(ctx context.Context, cmd api.RecordCustomerDateAnswer) (api.Receipt, error) {
	receipt, err := application.RecordCustomerDateAnswer{Deps: m.deps(cmd.TenantID, cmd.CommandID)}.Handle(ctx,
		application.RecordCustomerDateAnswerCommand{CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID),
			ShipmentID: domain.ShipmentID(cmd.ShipmentID), ExpectedRevision: cmd.ExpectedRevision, LinkNo: cmd.LinkNo, Answer: cmd.Answer,
			EvidenceRef: cmd.EvidenceRef, OccurredAt: stored(cmd.OccurredAt)})
	return toReceipt(receipt, err)
}

// GetShipmentExecution answers a shipment's execution next to its plan (V2.110).
func (m *Module) GetShipmentExecution(ctx context.Context, q api.GetShipmentExecution) (api.ShipmentExecution, error) {
	shipment, revision, err := m.shipment(ctx, api.GetShipmentPlanSnapshot{TenantID: q.TenantID, ShipmentID: q.ShipmentID})
	if err != nil {
		return api.ShipmentExecution{}, err
	}
	st, plan := shipment.State(), shipment.Latest()
	out := api.ShipmentExecution{TenantID: string(st.TenantID), ShipmentID: string(st.ShipmentID), Revision: revision, Status: string(st.Status),
		PlanVersion: plan.No, TransportMode: string(plan.Route.Mode), DepartureWindow: plan.Route.Departure, AgreedWindow: shipment.AgreedWindow(),
		ExecutionStatus: string(shipment.Execution())}
	if st.Status != domain.ShipmentCancelled {
		out.PlannedPacks = plan.Scope.Packs
	}
	if a, ok := shipment.Attachment(domain.StageMain); ok {
		out.ConsolidationID = a.ConsolidationID
	}
	for _, l := range shipment.Links() {
		link := api.CapacityLink{LinkNo: l.No, PlanVersion: l.PlanNo, BookingID: l.BookingID, BookingRevision: l.BookingRevision,
			ConsolidationID: l.ConsolidationID, CapacityVersion: l.CapacityVersion, Line: l.Line, CarrierReference: l.CarrierReference,
			OutsideWindow: !plan.Route.Departure.Contains(l.Departure()), LinkedBy: l.By, LinkedAt: l.At}
		for _, g := range l.Legs {
			link.Legs = append(link.Legs, api.CapacityLeg{Loading: g.Loading, Discharge: g.Discharge, Flight: g.Flight, Vessel: g.Vessel, Voyage: g.Voyage,
				ETD: g.ETD, ETA: g.ETA})
		}
		counting, _ := shipment.Answer(l.No)
		for _, a := range shipment.Answers() {
			if a.LinkNo == l.No {
				link.Answers = append(link.Answers, api.DateAnswer{AnswerNo: a.No, Answer: a.Answer, EvidenceRef: a.EvidenceRef, Window: a.Window,
					Counts: a.No == counting.No, AnsweredBy: a.By, AnsweredAt: a.At})
			}
		}
		out.Links = append(out.Links, link)
		out.CurrentLink = l.No
	}
	_, out.Refused, out.AwaitingCustomer = shipment.AwaitingAnswer()
	if v, ok := shipment.LatestEvidence(); ok {
		out.EvidenceVersion, out.DepartedPacks, out.ArrivedPacks, out.OffloadedPacks = v.No, v.Evidence.Departed, v.Evidence.Arrived, v.Evidence.Offloaded
		out.Flights = flightPieces(v.Evidence.Flights)
	}
	out.AwaitingLaterFlight = shipment.AwaitingLaterFlight()
	return out, nil
}

func flightPieces(flights []domain.Flight) []api.FlightPieces {
	var out []api.FlightPieces
	for _, f := range flights {
		out = append(out, api.FlightPieces{Transport: f.Transport, Departed: f.Departed, Arrived: f.Arrived, Offloaded: f.Offloaded})
	}
	return out
}

// ListShipmentsToDepart answers the planned shipments of which nothing has departed yet, with their orders (V2.148).
func (m *Module) ListShipmentsToDepart(ctx context.Context, q api.ListShipmentsToDepart) ([]api.ShipmentToDepart, error) {
	if q.TenantID == "" {
		return nil, api.ErrUnauthenticated
	}
	if q.Limit < 0 || q.Limit > 100 || len(q.After) > 128 || len(q.ShipmentIDs) > 100 {
		return nil, fmt.Errorf("%w: limit is 1 to 100, after a shipment id", api.ErrRejected)
	}
	if q.Limit == 0 {
		q.Limit = 100
	}
	var rows []postgres.ToDepart
	err := (bento.TenantTransactor{DB: m.db, Tenant: q.TenantID, Snapshot: true}).WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		rows, err = postgres.ShipmentStore{DB: m.db}.ShipmentsToDepart(txCtx, domain.TenantID(q.TenantID), q.ShipmentIDs, q.After, q.Limit)
		return err
	})
	if err != nil {
		return nil, classify(err)
	}
	out := make([]api.ShipmentToDepart, 0, len(rows))
	for _, r := range rows {
		out = append(out, api.ShipmentToDepart{ShipmentID: r.ShipmentID, LegalEntityID: r.LegalEntityID, OrderIDs: r.OrderIDs})
	}
	return out, nil
}

// ListPiecesAwaitingFlight answers the shipments with pieces offloaded and not departed since, for a work list (V2.111).
func (m *Module) ListPiecesAwaitingFlight(ctx context.Context, q api.ListPiecesAwaitingFlight) ([]api.PiecesAwaitingFlight, error) {
	got, err := application.ListPiecesAwaitingFlight{Tx: bento.TenantTransactor{DB: m.db, Tenant: q.TenantID}, Shipments: postgres.ShipmentStore{DB: m.db},
		Offloaded: postgres.ShipmentStore{DB: m.db}}.Handle(ctx, domain.TenantID(q.TenantID), q.ConsolidationID)
	if err != nil {
		return nil, classify(err)
	}
	out := []api.PiecesAwaitingFlight{}
	for _, a := range got {
		row := api.PiecesAwaitingFlight{ShipmentID: string(a.Shipment.ID()), Revision: a.Revision, Pieces: a.Pieces, PlannedPacks: a.Shipment.Latest().Scope.Packs}
		if at, ok := a.Shipment.Attachment(domain.StageMain); ok {
			row.ConsolidationID = at.ConsolidationID
		}
		if v, ok := a.Shipment.LatestEvidence(); ok {
			row.DepartedPacks, row.OffloadedPacks, row.Flights = v.Evidence.Departed, v.Evidence.Offloaded, flightPieces(v.Evidence.Flights)
		}
		out = append(out, row)
	}
	return out, nil
}

// ListDateChangesAwaitingCustomer answers the shipments whose current capacity link departs outside the window the
// customer agreed to, for a work list (V2.110).
func (m *Module) ListDateChangesAwaitingCustomer(ctx context.Context, q api.ListDateChangesAwaitingCustomer) ([]api.DateChangeAwaitingCustomer, error) {
	got, err := application.ListDateChangesAwaitingCustomer{Tx: bento.TenantTransactor{DB: m.db, Tenant: q.TenantID},
		Shipments: postgres.ShipmentStore{DB: m.db}, Linked: postgres.ShipmentStore{DB: m.db}}.Handle(ctx, domain.TenantID(q.TenantID), q.ConsolidationID)
	if err != nil {
		return nil, classify(err)
	}
	out := []api.DateChangeAwaitingCustomer{}
	for _, a := range got {
		out = append(out, api.DateChangeAwaitingCustomer{ShipmentID: string(a.Shipment.ID()), Revision: a.Revision, ConsolidationID: a.Link.ConsolidationID,
			LinkNo: a.Link.No, BookingID: a.Link.BookingID, Departure: a.Link.Departure(), AgreedWindow: a.Shipment.AgreedWindow(), Refused: a.Refused})
	}
	return out, nil
}

// GetLoadIntent answers LoadIntent v1 for PHY: the shipment's current plan with the package type of every part
// and its current consol attachment on the main carriage.
func (m *Module) GetLoadIntent(ctx context.Context, q api.GetShipmentPlanSnapshot) (api.LoadIntent, error) {
	shipment, revision, err := m.shipment(ctx, q)
	if err != nil {
		return api.LoadIntent{}, err
	}
	return loadIntent(shipment, revision), nil
}

// loadIntent is LoadIntent v1 of a shipment read at a revision.
func loadIntent(shipment *domain.Shipment, revision int64) api.LoadIntent {
	st, plan := shipment.State(), shipment.Latest()
	intent := api.LoadIntent{
		TenantID: string(st.TenantID), ShipmentID: string(st.ShipmentID), Revision: revision, Status: string(st.Status),
		PlanVersion: plan.No, CustomerPartyID: st.CustomerPartyID, LegalEntityID: st.LegalEntityID,
		TransportMode: string(plan.Route.Mode), ContainerMode: string(plan.Route.ContainerMode), Origin: plan.Route.Origin,
		Destination: plan.Route.Destination, OriginIATA: plan.Route.OriginIATA, DestinationIATA: plan.Route.DestinationIATA,
		LocationEdition: plan.Route.LocationEdition, DepartureWindow: plan.Route.Departure, AgreedWindow: shipment.AgreedWindow(), Stage: api.StageMain,
	}
	if n := len(st.Confirmations); n > 0 {
		intent.ConfirmedVersion, intent.ConfirmedAt = st.Confirmations[n-1].PlanNo, st.Confirmations[n-1].At
	}
	if v, ok := shipment.LatestEvidence(); ok {
		intent.MeasuredAt = v.At
	}
	if st.Status != domain.ShipmentCancelled {
		intent.Packs, intent.GrossWeight, intent.Volume = plan.Scope.Packs, plan.Scope.GrossWeight, plan.Scope.Volume
		for _, p := range shipment.Parts() {
			intent.Parts = append(intent.Parts, api.LoadIntentPart{ObligationID: string(p.ObligationID), ObligationVersion: p.ObligationVersion,
				OrderID: p.OrderID, Packs: p.Part.Packs, PackageType: p.PackageType, GrossWeight: p.Part.GrossWeight, Volume: p.Part.Volume,
				GoodsDescription: p.Description})
		}
	}
	if a, ok := shipment.Attachment(domain.StageMain); ok {
		intent.ConsolidationID, intent.MembershipEntryNo = a.ConsolidationID, a.MembershipEntryNo
	}
	return intent
}

// GetAirOperationPlan answers AirOperationPlan v1 for AIR: the LoadIntent of the shipment with the PHY membership
// revision of its current attachment.
func (m *Module) GetAirOperationPlan(ctx context.Context, q api.GetShipmentPlanSnapshot) (api.AirOperationPlan, error) {
	shipment, revision, err := m.shipment(ctx, q)
	if err != nil {
		return api.AirOperationPlan{}, err
	}
	intent := loadIntent(shipment, revision)
	plan := api.AirOperationPlan{TenantID: intent.TenantID, ShipmentID: intent.ShipmentID, Revision: intent.Revision, Status: intent.Status,
		PlanVersion: intent.PlanVersion, CustomerPartyID: intent.CustomerPartyID, LegalEntityID: intent.LegalEntityID, TransportMode: intent.TransportMode,
		Origin: intent.Origin, Destination: intent.Destination, OriginIATA: intent.OriginIATA, DestinationIATA: intent.DestinationIATA,
		LocationEdition: intent.LocationEdition, DepartureWindow: intent.DepartureWindow, AgreedWindow: shipment.AgreedWindow(), Packs: intent.Packs,
		GrossWeight: intent.GrossWeight, Volume: intent.Volume, Parts: intent.Parts, Stage: intent.Stage, ConsolidationID: intent.ConsolidationID,
		MembershipEntryNo: intent.MembershipEntryNo}
	if a, ok := shipment.Attachment(domain.StageMain); ok && a.ConsolidationID == intent.ConsolidationID {
		plan.MembershipRevision = a.MembershipRevision
	}
	if l, ok := shipment.CurrentLink(); ok && l.ConsolidationID == intent.ConsolidationID && intent.ConsolidationID != "" {
		plan.CarrierBookingID, plan.CarrierCapacityVersion, plan.CarrierLine = l.BookingID, l.CapacityVersion, l.Line
	}
	plan.ExecutionStatus = string(shipment.Execution())
	if v, ok := shipment.LatestEvidence(); ok {
		plan.EvidenceVersion, plan.SecurityStatus = v.No, string(v.Evidence.Security)
		for _, s := range v.Evidence.Screenings {
			plan.Screenings = append(plan.Screenings, api.SecurityScreening{LotID: s.LotID, Outcome: s.Outcome, Screener: s.Screener, Method: s.Method,
				Reference: s.Reference, ScreenedAt: s.ScreenedAt})
		}
		if basis, measured, ok := shipment.MasterMeasured(); ok { // with the completed ULDs not handed over yet (V2.130)
			plan.MeasuredBasis, plan.MeasuredPacks, plan.MeasuredGrossWeight, plan.MeasuredVolume = basis, measured.Packs, measured.GrossWeight, measured.Volume
		}
		ulds, open := shipment.MasterULDs(intent.ConsolidationID) // the ULDs for AIR's master, on measures (V2.130)
		plan.OpenULDPieces = open
		for _, u := range ulds {
			plan.ULDs = append(plan.ULDs, api.HouseULD{ExecutionID: u.ExecutionID, Number: u.Number, Type: u.Type, Owner: u.Owner, TareKg: u.TareKg,
				NetsKg: u.NetsKg, GrossKg: u.GrossKg, CargoKg: u.CargoKg, ChargeableKg: u.ChargeableKg, WeightCovers: u.WeightCovers, Pieces: u.Pieces,
				HousePieces: u.HousePieces, HouseWeight: u.HouseWeight, HouseVolume: u.HouseVolume})
		}
	}
	return plan, nil
}

// GetOceanOperationPlan answers OceanOperationPlan v1 for SEA: the LoadIntent of the shipment with the PHY membership
// revision of its current attachment, the measures relayed from PHY's evidence and the sealed containers with packs of
// it. Like AirOperationPlan v1 it answers any shipment, with its mode.
func (m *Module) GetOceanOperationPlan(ctx context.Context, q api.GetShipmentPlanSnapshot) (api.OceanOperationPlan, error) {
	shipment, revision, err := m.shipment(ctx, q)
	if err != nil {
		return api.OceanOperationPlan{}, err
	}
	intent := loadIntent(shipment, revision)
	plan := api.OceanOperationPlan{TenantID: intent.TenantID, ShipmentID: intent.ShipmentID, Revision: intent.Revision, Status: intent.Status,
		PlanVersion: intent.PlanVersion, CustomerPartyID: intent.CustomerPartyID, LegalEntityID: intent.LegalEntityID, TransportMode: intent.TransportMode,
		ContainerMode: intent.ContainerMode, Origin: intent.Origin, Destination: intent.Destination, LocationEdition: intent.LocationEdition,
		DepartureWindow: intent.DepartureWindow, AgreedWindow: shipment.AgreedWindow(), Packs: intent.Packs, GrossWeight: intent.GrossWeight,
		Volume: intent.Volume, Parts: intent.Parts, Stage: intent.Stage, ConsolidationID: intent.ConsolidationID, MembershipEntryNo: intent.MembershipEntryNo}
	if a, ok := shipment.Attachment(domain.StageMain); ok && a.ConsolidationID == intent.ConsolidationID {
		plan.MembershipRevision = a.MembershipRevision
	}
	plan.ExecutionStatus = string(shipment.Execution())
	if v, ok := shipment.LatestEvidence(); ok {
		plan.EvidenceVersion = v.No
		if basis, measured, ok := shipment.Measured(); ok {
			plan.MeasuredBasis, plan.MeasuredPacks, plan.MeasuredGrossWeight, plan.MeasuredVolume = basis, measured.Packs, measured.GrossWeight, measured.Volume
		}
		if v.Evidence.ConsolidationID == intent.ConsolidationID {
			for _, s := range v.Evidence.Stuffings {
				plan.Stuffings = append(plan.Stuffings, api.ContainerStuffing{ExecutionID: s.ExecutionID, LoadUnitNo: s.LoadUnitNo, TypeCode: s.TypeCode,
					Packs: s.Scope.Packs, GrossWeight: s.Scope.GrossWeight, Volume: s.Scope.Volume, LineNos: append([]int(nil), s.Lines...), Seal: s.Seal,
					SealSHA256: s.SealSHA256, SealedAt: s.SealedAt})
			}
		}
	}
	return plan, nil
}

// GetOceanEvidenceCurrency answers OceanEvidenceCurrency v1 for SEA: whether RecordVerifiedLoadEvidence would record
// a new evidence version of the shipment now. It reads PHY as that command does and writes nothing. Without PHY's
// evidence wired it is refused, as the command is.
func (m *Module) GetOceanEvidenceCurrency(ctx context.Context, q api.GetShipmentPlanSnapshot) (api.OceanEvidenceCurrency, error) {
	got, err := application.GetEvidenceCurrency{Tx: bento.TenantTransactor{DB: m.db, Tenant: q.TenantID}, Shipments: postgres.ShipmentStore{DB: m.db},
		Evidence: m.evidence}.Handle(ctx, domain.TenantID(q.TenantID), domain.ShipmentID(q.ShipmentID))
	if err != nil {
		return api.OceanEvidenceCurrency{}, classify(err)
	}
	return api.OceanEvidenceCurrency{TenantID: q.TenantID, ShipmentID: q.ShipmentID, Revision: got.Revision, Status: string(got.Status),
		EvidenceVersion: got.EvidenceVersion, NewVersionDue: got.NewVersionDue}, nil
}

// GetAirEvidenceCurrency is GetOceanEvidenceCurrency for AIR's master (V2.130; 八.6e 1): the question is the same.
func (m *Module) GetAirEvidenceCurrency(ctx context.Context, q api.GetShipmentPlanSnapshot) (api.OceanEvidenceCurrency, error) {
	return m.GetOceanEvidenceCurrency(ctx, q)
}

func (m *Module) GetShipmentPlanSnapshot(ctx context.Context, q api.GetShipmentPlanSnapshot) (api.ShipmentPlanSnapshot, error) {
	shipment, revision, err := m.shipment(ctx, q)
	if err != nil {
		return api.ShipmentPlanSnapshot{}, err
	}
	st, plan := shipment.State(), shipment.Latest()
	snapshot := api.ShipmentPlanSnapshot{
		TenantID: string(st.TenantID), ShipmentID: string(st.ShipmentID), Revision: revision, Status: string(st.Status),
		PlanVersion: plan.No, CustomerPartyID: st.CustomerPartyID, LegalEntityID: st.LegalEntityID,
		TransportMode: string(plan.Route.Mode), Origin: plan.Route.Origin, Destination: plan.Route.Destination, DepartureWindow: plan.Route.Departure,
		PlannedAt: plan.At,
	}
	if n := len(st.Confirmations); n > 0 {
		snapshot.ConfirmedVersion = st.Confirmations[n-1].PlanNo
	}
	for _, ob := range shipment.Planned() {
		snapshot.Obligations = append(snapshot.Obligations, api.ObligationRef{ObligationID: string(ob.ObligationID),
			ObligationVersion: ob.ObligationVersion, OrderID: ob.OrderID})
	}
	if st.Status != domain.ShipmentCancelled {
		snapshot.Packs, snapshot.GrossWeight, snapshot.Volume = plan.Scope.Packs, plan.Scope.GrossWeight, plan.Scope.Volume
	}
	return snapshot, nil
}

func (m *Module) GetShipmentPlanSnapshotV2(ctx context.Context, q api.GetShipmentPlanSnapshot) (api.ShipmentPlanSnapshotV2, error) {
	shipment, revision, err := m.shipment(ctx, q)
	if err != nil {
		return api.ShipmentPlanSnapshotV2{}, err
	}
	st, plan := shipment.State(), shipment.Latest()
	snapshot := api.ShipmentPlanSnapshotV2{
		TenantID: string(st.TenantID), ShipmentID: string(st.ShipmentID), Revision: revision, Status: string(st.Status),
		PlanVersion: plan.No, CustomerPartyID: st.CustomerPartyID, LegalEntityID: st.LegalEntityID,
		TransportMode: string(plan.Route.Mode), ContainerMode: string(plan.Route.ContainerMode), Origin: plan.Route.Origin, Destination: plan.Route.Destination, DepartureWindow: plan.Route.Departure,
		PlannedAt: plan.At, OriginIATA: plan.Route.OriginIATA, DestinationIATA: plan.Route.DestinationIATA,
		LocationEdition: plan.Route.LocationEdition, EnteredAt: plan.EnteredAt,
	}
	if n := len(st.Confirmations); n > 0 {
		snapshot.ConfirmedVersion = st.Confirmations[n-1].PlanNo
	}
	for _, c := range st.Confirmations {
		snapshot.Confirmations = append(snapshot.Confirmations, api.PlanConfirmation{PlanVersion: c.PlanNo, ConfirmedAt: c.At, EnteredAt: c.EnteredAt})
	}
	for _, p := range shipment.Parts() {
		snapshot.Parts = append(snapshot.Parts, api.PlannedPart{ObligationID: string(p.ObligationID), ObligationVersion: p.ObligationVersion,
			OrderID: p.OrderID, Packs: p.Part.Packs, GrossWeight: p.Part.GrossWeight, Volume: p.Part.Volume,
			ObligationPacks: p.Packs, ObligationWeight: p.GrossWeight, ObligationVolume: p.Volume})
	}
	if st.Status != domain.ShipmentCancelled {
		snapshot.Packs, snapshot.GrossWeight, snapshot.Volume = plan.Scope.Packs, plan.Scope.GrossWeight, plan.Scope.Volume
	}
	return snapshot, nil
}

// shipment reads a shipment for a snapshot, without locking it.
func (m *Module) shipment(ctx context.Context, q api.GetShipmentPlanSnapshot) (*domain.Shipment, int64, error) {
	shipment, revision, err := application.GetShipmentPlan{
		Tx: bento.TenantTransactor{DB: m.db, Tenant: q.TenantID}, Shipments: postgres.ShipmentStore{DB: m.db},
	}.Handle(ctx, domain.TenantID(q.TenantID), domain.ShipmentID(q.ShipmentID))
	if err != nil {
		return nil, 0, classify(err)
	}
	return shipment, revision, nil
}

// part is the part a command asks for; zero packs asks for all that other shipments leave.
func part(packs int64, weight, volume kernel.Quantity) domain.CargoScope {
	if packs == 0 && weight == (kernel.Quantity{}) && volume == (kernel.Quantity{}) {
		return domain.CargoScope{}
	}
	return domain.CargoScope{Packs: packs, GrossWeight: weight, Volume: volume}
}

func (m *Module) obligations() application.Obligations { return comacl.Obligations{COM: m.com} }

func (m *Module) deps(tenant, commandID string) application.Deps {
	return application.Deps{
		Tx:         bento.TenantTransactor{DB: m.db, Tenant: tenant},
		Shipments:  postgres.ShipmentStore{DB: m.db},
		Operations: postgres.OperationStore{DB: m.db},
		Receipts:   postgres.CommandReceipts{DB: m.db},
		Outbox:     postgres.Outbox{Writer: m.outbox, CommandID: commandID, RecordedAt: m.clock.Now()},
		Auth:       authorizer{m.auth},
		Clock:      m.clock,
		Window:     m.window,
	}
}

func scope(tenant, actor string) application.Scope {
	return application.Scope{TenantID: domain.TenantID(tenant), ActorID: actor}
}

// stored truncates to the microsecond precision of timestamptz, so a shipment reads back exactly as it was
// written.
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
	return api.Receipt{CommandID: r.CommandID, ShipmentID: string(r.ShipmentID), NewRevision: r.NewRevision}, nil
}

type authorizer struct{ api.Authorizer }

func (a authorizer) RequireShipmentAction(ctx context.Context, s application.Scope, action application.ShipmentAction, id domain.ShipmentID) error {
	return a.AuthorizeShipmentAction(ctx, string(s.TenantID), s.ActorID, string(action), string(id))
}

// classify wraps known FUL, kernel and Bento causes in their api error kind and passes anything else
// through.
func classify(err error) error {
	var kind error
	switch {
	case errors.Is(err, application.ErrUnauthenticated):
		kind = api.ErrUnauthenticated
	case errors.Is(err, application.ErrUnauthorized), errors.Is(err, bento.ErrTenantScopeConflict):
		kind = api.ErrUnauthorized
	case errors.Is(err, application.ErrIdempotencyConflict):
		kind = api.ErrIdempotencyConflict
	case errors.Is(err, domain.ErrConflict), errors.Is(err, bentorepo.ErrConflict), errors.Is(err, bentorepo.ErrAlreadyExists),
		errors.Is(err, application.ErrPlannedElsewhere):
		kind = api.ErrConflict
	case errors.Is(err, bentorepo.ErrNotFound):
		kind = api.ErrNotFound
	case errors.Is(err, domain.ErrInvalidShipment), errors.Is(err, domain.ErrInvalidObligation), errors.Is(err, domain.ErrInvalidPart),
		errors.Is(err, domain.ErrOtherCustomer),
		errors.Is(err, domain.ErrAlreadyPlanned), errors.Is(err, domain.ErrNotPlanned), errors.Is(err, domain.ErrLastObligation),
		errors.Is(err, domain.ErrInvalidPlan), errors.Is(err, domain.ErrIncompletePlan), errors.Is(err, domain.ErrInvalidTransition),
		errors.Is(err, domain.ErrInvalidChange), errors.Is(err, application.ErrNotPlannable), errors.Is(err, application.ErrInvalidQuery),
		errors.Is(err, kernel.ErrUnitMismatch), errors.Is(err, kernel.ErrAmountOverflow),
		errors.Is(err, domain.ErrUnresolvedRoute), errors.Is(err, domain.ErrModeMismatch), errors.Is(err, application.ErrLocationRefused),
		errors.Is(err, kernel.ErrOutsideRecordWindow),
		errors.Is(err, domain.ErrConsolPlanMismatch), errors.Is(err, domain.ErrNotAttached), errors.Is(err, application.ErrMembershipMismatch),
		errors.Is(err, domain.ErrShipmentCancelled), errors.Is(err, domain.ErrDeparted), errors.Is(err, domain.ErrInvalidEvidence),
		errors.Is(err, application.ErrEvidenceUnavailable),
		errors.Is(err, domain.ErrCapacityMismatch), errors.Is(err, domain.ErrNothingToAnswer), errors.Is(err, application.ErrCapacityUnavailable),
		errors.Is(err, domain.ErrInvalidOperation), errors.Is(err, domain.ErrOperationClosed), errors.Is(err, domain.ErrStepOutOfOrder):
		kind = api.ErrRejected
	case errors.Is(err, domain.ErrOtherRequest):
		kind = api.ErrIdempotencyConflict
	case errors.Is(err, domain.ErrOperationRunning):
		kind = api.ErrConflict
	default:
		return err
	}
	return fmt.Errorf("%w: %w", kind, err)
}

// RegisterHTTP registers FUL's inbound HTTP routes (since V2.107); the composition root calls it.
func (m *Module) RegisterHTTP(r *httpapi.Routes) { fulhttp.Register(r, m) }
