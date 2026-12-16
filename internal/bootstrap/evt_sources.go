package bootstrap

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
	comapi "go.idp.xyz/idp-cargo/internal/contexts/com/api"
	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	seaapi "go.idp.xyz/idp-cargo/internal/contexts/sea/api"
)

// EVT's sources (stage 6, V2.143; 验收标准_阶段6_跟踪与里程碑.md 三.3 and 四): what the other contexts hold that bears
// on a milestone of a shipment or a consolidation, read from their own queries at every view and put into EVT's words.
// EVT imports no other context and keeps no copy; the platform reads for it, as it does for the workbench. Nothing is
// written, and nothing is worked out that a context does not itself say: a time is a context's time, pieces are a
// context's count.
//
// Of a shipment:
//
//   - FUL: its mode and planned pieces; PLAN_CONFIRMED, each confirmation of its plan.
//   - COM: the service scope its orders state, which decides the two ends: a door at the origin when any order starts
//     at a door, a door at the destination when any ends at one.
//   - PHY: RECEIVED, the receipt lines of its lots, by pieces of the planned pieces; SCREENED, a lot whose latest
//     screening result is PASSED or NOT_REQUIRED, by the pieces the lot holds; ATTACHED and the intervals it was in
//     each consolidation, from its membership history (an entry refreshed continues its interval), each with whether
//     the shipment has live pieces in a load of that consolidation; its own DEPARTED and ARRIVED, the pieces PHY
//     attributes to it on each flight or voyage from the carrier evidence of its loads, of the pieces PHY holds of it.
//     An air shipment's departure and arrival are counted so (Counted): its consolidation's report of the flight is
//     not the shipment's.
//   - DOC: HOUSE_DOCUMENT_ISSUED, each issued version of its house document that is not cancelled.
//
// Of a consolidation:
//
//   - PHY: its mode and the houses in it; of its load executions that are not cancelled, the carrier evidence
//     (ACCEPTED, MANIFESTED, DEPARTED, ARRIVED, LOADED_ON_BOARD) by flight or voyage, the pieces of each execution
//     added up, of the live pieces of all its loads; BUILT_UP and HANDED_OVER of a ULD's build-up (its completion in
//     force, its hand-over not taken back) and of a tender of loose cargo (its close); STUFFED and SEALED of a stuffing
//     (its close, its seal), each by the live pieces of the execution.
//   - BOOK: of the bookings whose capacity is allocated to it, BOOKING_CONFIRMED (the first capacity version's answer);
//     the planned departure and arrival (the first capacity version's legs) and the estimated ones (the legs in
//     force); MASTER_NUMBER_ASSIGNED, when the carrier first stated the MAWB number.
//   - SEA: of its ocean movements, the carrier's reports LOADED_ON_BOARD, DEPARTED and DISCHARGED (ARRIVED: the
//     template's "arrived or discharged"); the terminal's LOADED_ON_BOARD of a container; EMPTY_PICKED_UP, GATED_IN and
//     VGM_SUBMITTED once every live container of the consolidation has it; MASTER_NUMBER_ASSIGNED, the master bill in
//     force.
//
// A carrier's offload or roll is no milestone: it is an exception (V2.144).

// The modules' queries EVT's sources read.
type (
	EVTSourcesPHY interface {
		GetConsolidation(context.Context, phyapi.GetConsolidation) (phyapi.Consolidation, error)
		GetConsolMembership(context.Context, phyapi.GetConsolMembership) (phyapi.ConsolMembership, error)
		ListShipmentCargoLots(context.Context, phyapi.ListShipmentCargoLots) ([]phyapi.CargoLot, error)
		GetPhysicalLoadEvidence(context.Context, phyapi.GetPhysicalLoadEvidence) (phyapi.PhysicalLoadEvidence, error)
		ListLoadExecutions(context.Context, phyapi.ListLoadExecutions) ([]phyapi.LoadExecution, error)
	}
	EVTSourcesFUL interface {
		GetShipmentPlanSnapshotV2(context.Context, fulapi.GetShipmentPlanSnapshot) (fulapi.ShipmentPlanSnapshotV2, error)
	}
	EVTSourcesCOM interface {
		GetCustomerOrder(context.Context, comapi.GetCustomerOrder) (comapi.CustomerOrder, error)
	}
	EVTSourcesBOOK interface {
		ListCapacityForConsumer(context.Context, bookapi.ListCapacityForConsumer) ([]bookapi.CarrierBooking, error)
	}
	EVTSourcesSEA interface {
		ListOceanMovementsByConsolidation(context.Context, seaapi.ListOceanMovementsByConsolidation) ([]seaapi.OceanMovement, error)
	}
	EVTSourcesDOC interface {
		ListDocumentsForShipment(context.Context, docapi.ListDocumentsForShipment) ([]docapi.DocumentSummary, error)
		GetTransportDocument(context.Context, docapi.GetTransportDocument) (docapi.TransportDocument, error)
	}
)

// EVTSources implements EVT's Sources port over the modules.
type EVTSources struct {
	phy  EVTSourcesPHY
	ful  EVTSourcesFUL
	com  EVTSourcesCOM
	book EVTSourcesBOOK
	sea  EVTSourcesSEA
	doc  EVTSourcesDOC
}

var _ evtapi.Sources = (*EVTSources)(nil)

// NewEVTSources assembles EVT's sources.
func NewEVTSources(phy EVTSourcesPHY, ful EVTSourcesFUL, com EVTSourcesCOM, book EVTSourcesBOOK, sea EVTSourcesSEA, doc EVTSourcesDOC) (*EVTSources, error) {
	if phy == nil || ful == nil || com == nil || book == nil || sea == nil || doc == nil {
		return nil, errors.New("bootstrap: EVT's sources need PHY, FUL, COM, BOOK, SEA and DOC")
	}
	return &EVTSources{phy: phy, ful: ful, com: com, book: book, sea: sea, doc: doc}, nil
}

// The contexts, as a fact names its source.
const (
	sourceFUL  = "FUL"
	sourcePHY  = "PHY"
	sourceBOOK = "BOOK"
	sourceSEA  = "SEA"
	sourceDOC  = "DOC"
)

// ShipmentFacts answers what the contexts hold of a shipment. A shipment FUL does not know is EVT's ErrNotFound.
func (s *EVTSources) ShipmentFacts(ctx context.Context, tenant, id string) (evtapi.ShipmentFacts, error) {
	plan, err := s.ful.GetShipmentPlanSnapshotV2(ctx, fulapi.GetShipmentPlanSnapshot{TenantID: tenant, ShipmentID: id})
	if errors.Is(err, fulapi.ErrNotFound) {
		return evtapi.ShipmentFacts{}, fmt.Errorf("%w: %w", evtapi.ErrNotFound, err)
	}
	if err != nil {
		return evtapi.ShipmentFacts{}, err
	}
	out := evtapi.ShipmentFacts{ShipmentID: id, Mode: plan.TransportMode, Packs: plan.Packs, Facts: planFacts(plan)}
	var movements []string
	for _, order := range ordersOf(plan) {
		o, err := s.com.GetCustomerOrder(ctx, comapi.GetCustomerOrder{TenantID: tenant, OrderID: order})
		if err != nil {
			return evtapi.ShipmentFacts{}, err
		}
		movements = append(movements, o.Transport.Movement)
	}
	out.ServiceScope = serviceScope(movements)
	lots, err := s.phy.ListShipmentCargoLots(ctx, phyapi.ListShipmentCargoLots{TenantID: tenant, ShipmentID: id})
	if err != nil {
		return evtapi.ShipmentFacts{}, err
	}
	out.Facts = append(out.Facts, lotFacts(lots, plan.Packs)...)
	evidence, err := s.phy.GetPhysicalLoadEvidence(ctx, phyapi.GetPhysicalLoadEvidence{TenantID: tenant, ShipmentID: id})
	if err != nil {
		return evtapi.ShipmentFacts{}, err
	}
	flown, loaded := houseLoadFacts(evidence, plan.Packs)
	out.Facts = append(out.Facts, flown...)
	if plan.TransportMode == fulapi.ModeAir {
		out.Counted = []string{evtapi.Departed, evtapi.Arrived}
	}
	membership, err := s.phy.GetConsolMembership(ctx, phyapi.GetConsolMembership{TenantID: tenant, ShipmentID: id})
	switch {
	case errors.Is(err, phyapi.ErrNotFound): // never in a consolidation
	case err != nil:
		return evtapi.ShipmentFacts{}, err
	default:
		attachments, attached := membershipFacts(membership)
		for i := range attachments {
			attachments[i].Loaded = loaded[attachments[i].ConsolidationID]
		}
		out.Attachments, out.Facts = attachments, append(out.Facts, attached...)
	}
	summaries, err := s.doc.ListDocumentsForShipment(ctx, docapi.ListDocumentsForShipment{TenantID: tenant, ShipmentID: id})
	if err != nil {
		return evtapi.ShipmentFacts{}, err
	}
	for _, d := range summaries {
		if !houseDocument(d.Kind) || d.State == docapi.StateCancelled {
			continue
		}
		document, err := s.doc.GetTransportDocument(ctx, docapi.GetTransportDocument{TenantID: tenant, DocumentID: d.DocumentID})
		if err != nil {
			return evtapi.ShipmentFacts{}, err
		}
		out.Facts = append(out.Facts, documentFacts(document)...)
	}
	return out, nil
}

// ConsolidationFacts answers what the contexts hold of a consolidation. One PHY does not know is EVT's ErrNotFound.
func (s *EVTSources) ConsolidationFacts(ctx context.Context, tenant, id string) (evtapi.ConsolidationFacts, error) {
	c, err := s.phy.GetConsolidation(ctx, phyapi.GetConsolidation{TenantID: tenant, ConsolidationID: id})
	if errors.Is(err, phyapi.ErrNotFound) {
		return evtapi.ConsolidationFacts{}, fmt.Errorf("%w: %w", evtapi.ErrNotFound, err)
	}
	if err != nil {
		return evtapi.ConsolidationFacts{}, err
	}
	out := evtapi.ConsolidationFacts{ConsolidationID: id, Mode: c.Mode}
	for _, m := range c.Members {
		out.Shipments = append(out.Shipments, m.ShipmentID)
	}
	executions, err := s.phy.ListLoadExecutions(ctx, phyapi.ListLoadExecutions{TenantID: tenant, ConsolidationID: id})
	if err != nil {
		return evtapi.ConsolidationFacts{}, err
	}
	out.Facts = executionFacts(executions)
	bookings, err := s.book.ListCapacityForConsumer(ctx, bookapi.ListCapacityForConsumer{TenantID: tenant, ConsolidationID: id})
	if err != nil {
		return evtapi.ConsolidationFacts{}, err
	}
	out.Facts = append(out.Facts, bookingFacts(bookings)...)
	if c.Mode == phyapi.ModeSea {
		movements, err := s.sea.ListOceanMovementsByConsolidation(ctx, seaapi.ListOceanMovementsByConsolidation{TenantID: tenant, ConsolidationID: id})
		if err != nil {
			return evtapi.ConsolidationFacts{}, err
		}
		out.Facts = append(out.Facts, oceanFacts(movements)...)
	}
	return out, nil
}

// part is pieces of a milestone that happened at one time, or on one flight or voyage, as one record of a context
// says it.
type part struct {
	at        time.Time
	recorded  time.Time
	transport string
	location  string
	pieces    int64
	reference string
}

// partFacts makes the facts of a milestone from its parts. Parts on one flight or voyage, or, where none is named, at
// one time, are one event: their pieces are added up into one fact, at the earliest of their times, naming every
// record. total is what the pieces are of; with none known, each event says the milestone whole.
func partFacts(code, source string, total int64, parts []part) []evtapi.Fact {
	type key struct {
		transport string
		at        time.Time
	}
	events := map[key]*part{}
	references := map[key][]string{}
	var keys []key
	for _, p := range parts {
		if p.at.IsZero() || p.pieces <= 0 {
			continue
		}
		k := key{transport: p.transport}
		if p.transport == "" {
			k.at = p.at.UTC()
		}
		e, seen := events[k]
		if !seen {
			event := p
			event.pieces = 0
			e, events[k] = &event, &event
			keys = append(keys, k)
		}
		e.pieces += p.pieces
		if p.at.Before(e.at) {
			e.at, e.location = p.at, p.location
		}
		if p.recorded.After(e.recorded) {
			e.recorded = p.recorded
		}
		references[k] = append(references[k], p.reference)
	}
	slices.SortFunc(keys, func(a, b key) int { return cmp.Or(cmp.Compare(a.transport, b.transport), a.at.Compare(b.at)) })
	var out []evtapi.Fact
	for _, k := range keys {
		e := events[k]
		slices.Sort(references[k])
		f := evtapi.Fact{Code: code, Classifier: evtapi.Actual, At: e.at.UTC(), Source: source, Reference: strings.Join(slices.Compact(references[k]), "; "),
			RecordedAt: e.recorded.UTC(), Transport: e.transport, Location: e.location}
		if total > 0 {
			f.Pieces, f.TotalPieces = min(e.pieces, total), total
		}
		out = append(out, f)
	}
	return out
}

func firstTime(times ...time.Time) time.Time {
	for _, t := range times {
		if !t.IsZero() {
			return t
		}
	}
	return time.Time{}
}

// planFacts are the confirmations of a shipment's plan.
func planFacts(plan fulapi.ShipmentPlanSnapshotV2) []evtapi.Fact {
	var out []evtapi.Fact
	for _, c := range plan.Confirmations {
		out = append(out, evtapi.Fact{Code: evtapi.PlanConfirmed, Classifier: evtapi.Actual, At: c.ConfirmedAt.UTC(), Source: sourceFUL,
			Reference: fmt.Sprintf("plan %d confirmed", c.PlanVersion), RecordedAt: c.EnteredAt.UTC()})
	}
	return out
}

// ordersOf are the orders a shipment's plan takes parts of, each once.
func ordersOf(plan fulapi.ShipmentPlanSnapshotV2) []string {
	var out []string
	for _, p := range plan.Parts {
		if p.OrderID != "" && !slices.Contains(out, p.OrderID) {
			out = append(out, p.OrderID)
		}
	}
	return out
}

// serviceScope is the scope the orders' movements state together: a door at the origin when any starts at a door, a
// door at the destination when any ends at one; empty when none states a movement.
func serviceScope(movements []string) string {
	var stated, originDoor, destinationDoor bool
	for _, m := range movements {
		switch m {
		case comapi.DoorToDoor:
			stated, originDoor, destinationDoor = true, true, true
		case comapi.DoorToPort:
			stated, originDoor = true, true
		case comapi.PortToDoor:
			stated, destinationDoor = true, true
		case comapi.PortToPort:
			stated = true
		}
	}
	switch {
	case !stated:
		return ""
	case originDoor && destinationDoor:
		return evtapi.DoorToDoor
	case originDoor:
		return evtapi.DoorToPort
	case destinationDoor:
		return evtapi.PortToDoor
	}
	return evtapi.PortToPort
}

// lotFacts are RECEIVED and SCREENED of a shipment's lots. A receipt line is a receipt; a line transferred in from
// another lot of the shipment is not one again, and one transferred in from another shipment's lot is this shipment's
// receipt of those packs. total is the shipment's planned pieces.
func lotFacts(lots []phyapi.CargoLot, total int64) []evtapi.Fact {
	mine := map[string]bool{}
	var held int64
	for _, l := range lots {
		mine[l.LotID] = true
		held += l.HeldPacks
	}
	var received, screened []part
	for _, l := range lots {
		for _, line := range l.Lines {
			if line.TransferFromLotID != "" && mine[line.TransferFromLotID] {
				continue
			}
			received = append(received, part{at: line.ReceivedAt, recorded: line.EnteredAt, pieces: line.Packs, location: l.Facility.Code,
				reference: fmt.Sprintf("lot %s line %d", l.LotID, line.LineNo)})
		}
		if n := len(l.Screenings); n > 0 && (l.Screening == phyapi.ScreeningPassed || l.Screening == phyapi.ScreeningNotRequired) {
			s := l.Screenings[n-1]
			screened = append(screened, part{at: firstTime(s.Evidence.OccurredAt, s.RecordedAt), recorded: s.EnteredAt, pieces: l.HeldPacks, location: l.Facility.Code,
				reference: fmt.Sprintf("lot %s screening %d %s", l.LotID, s.ResultNo, s.Outcome)})
		}
	}
	return append(partFacts(evtapi.Received, sourcePHY, total, received), partFacts(evtapi.Screened, sourcePHY, max(total, held), screened)...)
}

// membershipFacts are the intervals a shipment was in each consolidation, and ATTACHED while it is in one: an entry
// that began by a refresh continues the interval of the entry before it.
func membershipFacts(m phyapi.ConsolMembership) ([]evtapi.Attachment, []evtapi.Fact) {
	var out []evtapi.Attachment
	var began phyapi.MembershipEntry // the entry the last interval began with
	for _, e := range m.History {
		if n := len(out); n > 0 && e.Start == phyapi.EntryRefreshed && out[n-1].ConsolidationID == e.ConsolidationID {
			out[n-1].Until = e.EndedAt.UTC()
			continue
		}
		out = append(out, evtapi.Attachment{ConsolidationID: e.ConsolidationID, From: e.AttachedAt.UTC(), Until: e.EndedAt.UTC()})
		began = e
	}
	if n := len(out); !m.Live || n == 0 || !out[n-1].Until.IsZero() {
		return out, nil
	}
	return out, []evtapi.Fact{{Code: evtapi.Attached, Classifier: evtapi.Actual, At: began.AttachedAt.UTC(), Source: sourcePHY,
		Reference: fmt.Sprintf("membership entry %d in %s", began.EntryNo, began.ConsolidationID), RecordedAt: began.EnteredAt.UTC()}}
}

// carrierCodes are the milestones PHY's carrier evidence bears on. An offload is no milestone.
var carrierCodes = map[string]string{phyapi.CarrierAccepted: evtapi.Accepted, phyapi.CarrierManifested: evtapi.Manifested,
	phyapi.CarrierDeparted: evtapi.Departed, phyapi.CarrierArrived: evtapi.Arrived, phyapi.CarrierLoadedOnBoard: evtapi.LoadedOnBoard}

// reported is when the carrier says a fact of a flight or voyage happened, as the earliest evidence of it in an
// execution states it, and when PHY recorded that; of the fact on another flight when none names this one.
func reported(evidence []phyapi.CarrierEvidence, fact, transport string) (at, recorded time.Time) {
	for _, exact := range []bool{true, false} {
		for _, e := range evidence {
			if e.Transport != transport || (exact && e.Fact != fact) {
				continue
			}
			if t := firstTime(e.Evidence.OccurredAt, e.RecordedAt); at.IsZero() || t.Before(at) {
				at, recorded = t, e.EnteredAt
			}
		}
		if !at.IsZero() {
			break
		}
	}
	return at, recorded
}

func livePacks(lines []phyapi.LoadLine) (n int64) {
	for _, l := range lines {
		n += l.LivePacks
	}
	return n
}

// houseLoadFacts are a shipment's own DEPARTED and ARRIVED: the pieces PHY attributes to it on each flight or voyage,
// in every load it has lines in, of the pieces PHY holds of it (those in its lots and those loaded; the planned pieces
// when PHY holds none). loaded names the consolidations it has live pieces in a load of.
func houseLoadFacts(e phyapi.PhysicalLoadEvidence, planned int64) ([]evtapi.Fact, map[string]bool) {
	loaded := map[string]bool{}
	var departed, arrived []part
	var onLoads int64
	for _, t := range e.Tenders {
		if t.State == phyapi.ExecutionCancelled {
			continue
		}
		if live := livePacks(t.Lines); live > 0 {
			loaded[t.ConsolidationID] = true
			onLoads += live
		}
		for _, f := range t.Flights {
			reference := fmt.Sprintf("execution %s on %s", t.ExecutionID, f.Transport)
			if at, recorded := reported(t.CarrierEvidence, phyapi.CarrierDeparted, f.Transport); f.Departed > 0 {
				departed = append(departed, part{at: at, recorded: recorded, transport: f.Transport, pieces: f.Departed, reference: reference})
			}
			if at, recorded := reported(t.CarrierEvidence, phyapi.CarrierArrived, f.Transport); f.Arrived > 0 {
				arrived = append(arrived, part{at: at, recorded: recorded, transport: f.Transport, pieces: f.Arrived, reference: reference})
			}
		}
	}
	total := max(e.ReceivedPacks, onLoads)
	if total == 0 {
		total = planned
	}
	return append(partFacts(evtapi.Departed, sourcePHY, total, departed), partFacts(evtapi.Arrived, sourcePHY, total, arrived)...), loaded
}

func houseDocument(kind string) bool {
	return kind == docapi.KindHAWB || kind == docapi.KindHBL || kind == docapi.KindHouseSeaWaybill
}

// documentFacts are the issued versions of a house document.
func documentFacts(d docapi.TransportDocument) []evtapi.Fact {
	var out []evtapi.Fact
	for _, v := range d.Versions {
		if v.IssuedAt.IsZero() {
			continue
		}
		out = append(out, evtapi.Fact{Code: evtapi.HouseDocumentIssued, Classifier: evtapi.Actual, At: v.IssuedAt.UTC(), Source: sourceDOC,
			Reference: strings.TrimSpace(fmt.Sprintf("%s %s version %d", d.Kind, d.Number, v.Version)), RecordedAt: v.IssuedAt.UTC()})
	}
	return out
}

// executionFacts are the milestones of a consolidation's loads, from its load executions that are not cancelled.
func executionFacts(executions []phyapi.LoadExecution) []evtapi.Fact {
	var total int64
	for _, x := range executions {
		if x.State != phyapi.ExecutionCancelled {
			total += livePacks(x.Lines)
		}
	}
	parts := map[string][]part{}
	for _, x := range executions {
		if x.State == phyapi.ExecutionCancelled {
			continue
		}
		// the carrier's reports: of each fact on each flight or voyage, the most the master's reports state, or the
		// houses' own added up when they state more (PHY's own reading of them)
		type event struct{ fact, transport string }
		master, houses := map[event]int64{}, map[event]map[string]int64{}
		numbers := map[event][]string{}
		var events []event
		for _, e := range x.CarrierEvidence {
			if carrierCodes[e.Fact] == "" {
				continue
			}
			k := event{e.Fact, e.Transport}
			if _, seen := numbers[k]; !seen {
				events = append(events, k)
			}
			numbers[k] = append(numbers[k], fmt.Sprint(e.EvidenceNo))
			if e.ShipmentID == "" {
				master[k] = max(master[k], e.Pieces)
				continue
			}
			if houses[k] == nil {
				houses[k] = map[string]int64{}
			}
			houses[k][e.ShipmentID] = max(houses[k][e.ShipmentID], e.Pieces)
		}
		for _, k := range events {
			var ofHouses int64
			for _, n := range houses[k] {
				ofHouses += n
			}
			at, recorded := reported(x.CarrierEvidence, k.fact, k.transport)
			parts[carrierCodes[k.fact]] = append(parts[carrierCodes[k.fact]], part{at: at, recorded: recorded, transport: k.transport,
				pieces: max(master[k], ofHouses), reference: fmt.Sprintf("execution %s carrier evidence %s", x.ExecutionID, strings.Join(numbers[k], ", "))})
		}
		live := livePacks(x.Lines)
		add := func(code string, at, recorded time.Time, reference string) {
			parts[code] = append(parts[code], part{at: at, recorded: recorded, pieces: live, location: x.Facility.Code,
				reference: fmt.Sprintf("execution %s %s", x.ExecutionID, reference)})
		}
		switch {
		case x.Kind == phyapi.ExecutionBuildUp && x.BuildUp != nil && x.BuildUp.Completion != nil:
			c := *x.BuildUp.Completion
			add(evtapi.BuiltUp, c.At, c.EnteredAt, fmt.Sprintf("completion %d", c.No))
			for _, h := range x.BuildUp.HandOvers {
				takenBack := slices.ContainsFunc(x.BuildUp.TakeBacks, func(t phyapi.ULDTakeBack) bool { return t.CompletionNo == h.CompletionNo && !t.At.Before(h.At) })
				if h.CompletionNo == c.No && !takenBack {
					add(evtapi.HandedOver, h.At, h.EnteredAt, fmt.Sprintf("hand-over of completion %d", h.CompletionNo))
				}
			}
		case x.Kind == phyapi.ExecutionTender && x.State == phyapi.ExecutionClosed:
			add(evtapi.BuiltUp, x.ClosedAt, x.ClosedAt, "closed")
			add(evtapi.HandedOver, firstTime(x.CloseEvidence.OccurredAt, x.ClosedAt), x.ClosedAt, strings.TrimSpace("tendered "+x.CloseEvidence.Reference))
		case x.Kind == phyapi.ExecutionStuffing && x.State == phyapi.ExecutionClosed:
			add(evtapi.Stuffed, x.ClosedAt, x.ClosedAt, "closed")
			add(evtapi.Sealed, firstTime(x.CloseEvidence.OccurredAt, x.ClosedAt), x.ClosedAt, strings.TrimSpace("seal "+x.CloseEvidence.Reference))
		}
	}
	var out []evtapi.Fact
	for _, code := range []string{evtapi.BuiltUp, evtapi.HandedOver, evtapi.Accepted, evtapi.Manifested, evtapi.Stuffed, evtapi.Sealed, evtapi.LoadedOnBoard,
		evtapi.Departed, evtapi.Arrived} {
		out = append(out, partFacts(code, sourcePHY, total, parts[code])...)
	}
	return out
}

func transportOf(flight, vessel, voyage string) string {
	if flight != "" {
		return flight
	}
	return strings.TrimSpace(vessel + " " + voyage)
}

// bookingFacts are the milestones of the bookings whose capacity is allocated to a consolidation.
func bookingFacts(bookings []bookapi.CarrierBooking) []evtapi.Fact {
	var out []evtapi.Fact
	for _, b := range bookings {
		n := len(b.CapacityHistory)
		if n == 0 {
			continue
		}
		granted := b.CapacityHistory[0]
		out = append(out, evtapi.Fact{Code: evtapi.BookingConfirmed, Classifier: evtapi.Actual, At: granted.ConfirmedAt.UTC(), Source: sourceBOOK,
			Reference: fmt.Sprintf("booking %s capacity %d", b.BookingID, granted.Version), RecordedAt: granted.RecordedAt.UTC()})
		schedule := func(v bookapi.CapacityVersion, classifier string) {
			for _, line := range v.Lines {
				if len(line.Legs) == 0 {
					continue
				}
				reference := fmt.Sprintf("booking %s capacity %d line %d", b.BookingID, v.Version, line.Line)
				from, to := line.Legs[0], line.Legs[len(line.Legs)-1]
				if !from.ETD.IsZero() {
					out = append(out, evtapi.Fact{Code: evtapi.Departed, Classifier: classifier, At: from.ETD.UTC(), Source: sourceBOOK, Reference: reference + " ETD",
						RecordedAt: v.RecordedAt.UTC(), Transport: transportOf(from.Flight, from.Vessel, from.Voyage), Location: from.Loading.Code.Code})
				}
				if !to.ETA.IsZero() {
					out = append(out, evtapi.Fact{Code: evtapi.Arrived, Classifier: classifier, At: to.ETA.UTC(), Source: sourceBOOK, Reference: reference + " ETA",
						RecordedAt: v.RecordedAt.UTC(), Transport: transportOf(to.Flight, to.Vessel, to.Voyage), Location: to.Discharge.Code.Code})
				}
			}
		}
		schedule(granted, evtapi.Planned)
		schedule(b.CapacityHistory[n-1], evtapi.Estimated)
		for _, ref := range b.References {
			if b.MAWBNumber != "" && ref.Type == bookapi.ReferenceMAWBNumber && ref.Value == b.MAWBNumber && !ref.StatedAt.IsZero() {
				out = append(out, evtapi.Fact{Code: evtapi.MasterNumberAssigned, Classifier: evtapi.Actual, At: ref.StatedAt.UTC(), Source: sourceBOOK,
					Reference: fmt.Sprintf("booking %s MAWB %s", b.BookingID, ref.Value), RecordedAt: ref.RecordedAt.UTC()})
			}
		}
	}
	return out
}

// oceanCodes are the milestones SEA's carrier reports bear on: a discharge is the template's "arrived or discharged".
// A roll is no milestone.
var oceanCodes = map[string]string{seaapi.CarrierLoaded: evtapi.LoadedOnBoard, seaapi.CarrierDeparted: evtapi.Departed, seaapi.CarrierDischarged: evtapi.Arrived}

// oceanFacts are the milestones of a consolidation's ocean movements.
func oceanFacts(movements []seaapi.OceanMovement) []evtapi.Fact {
	var out []evtapi.Fact
	var containers []seaapi.ContainerVisit
	for _, m := range movements {
		containers = append(containers, m.Containers...)
		for _, f := range m.CarrierFacts {
			if code := oceanCodes[f.Kind]; code != "" {
				of := cmp.Or(f.ContainerNumber, f.BillNumber)
				out = append(out, evtapi.Fact{Code: code, Classifier: evtapi.Actual, At: f.OccurredAt.UTC(), Source: sourceSEA,
					Reference:  strings.TrimSpace(fmt.Sprintf("movement %s carrier fact %d %s %s", m.MovementID, f.FactNo, f.Kind, of)),
					RecordedAt: f.RecordedAt.UTC(), Transport: transportOf("", f.Vessel, f.Voyage)})
			}
		}
		for _, b := range m.MasterBills {
			if b.Status == seaapi.MasterBillCurrent {
				out = append(out, evtapi.Fact{Code: evtapi.MasterNumberAssigned, Classifier: evtapi.Actual, At: b.RecordedAt.UTC(), Source: sourceSEA,
					Reference: fmt.Sprintf("movement %s master bill %s", m.MovementID, b.Number), RecordedAt: b.RecordedAt.UTC()})
			}
		}
	}
	// what every live container of the consolidation must have before the consolidation has it
	every := func(code string, of func(seaapi.ContainerVisit) (evtapi.Fact, bool)) {
		var facts []evtapi.Fact
		for _, c := range containers {
			f, ok := of(c)
			if !ok {
				return
			}
			f.Code, f.Classifier, f.Source = code, evtapi.Actual, sourceSEA
			facts = append(facts, f)
		}
		out = append(out, facts...)
	}
	event := func(kind string) func(seaapi.ContainerVisit) (evtapi.Fact, bool) {
		return func(c seaapi.ContainerVisit) (evtapi.Fact, bool) {
			var found seaapi.ContainerEvent
			for _, e := range c.Events { // the earliest of the kind
				if e.Kind == kind && (found.EventNo == 0 || e.HappenedAt.Before(found.HappenedAt)) {
					found = e
				}
			}
			return evtapi.Fact{At: found.HappenedAt.UTC(), Reference: fmt.Sprintf("container %s event %d %s", c.ContainerNumber, found.EventNo, kind),
				RecordedAt: found.RecordedAt.UTC(), Location: found.Location.Code}, found.EventNo != 0
		}
	}
	every(evtapi.EmptyPickedUp, event(seaapi.EventEmptyPickedUp))
	every(evtapi.GatedIn, event(seaapi.EventGateIn))
	every(evtapi.VGMSubmitted, func(c seaapi.ContainerVisit) (evtapi.Fact, bool) {
		if len(c.Assertions) == 0 || c.Assertions[0].SubmittedAt.IsZero() { // latest first
			return evtapi.Fact{}, false
		}
		a := c.Assertions[0]
		return evtapi.Fact{At: a.SubmittedAt.UTC(), Reference: fmt.Sprintf("container %s VGM version %d", c.ContainerNumber, a.Version),
			RecordedAt: a.RecordedAt.UTC()}, true
	})
	// the terminal's report of a container loaded on board
	for _, c := range containers {
		if f, ok := event(seaapi.EventLoaded)(c); ok {
			f.Code, f.Classifier, f.Source = evtapi.LoadedOnBoard, evtapi.Actual, sourceSEA
			out = append(out, f)
		}
	}
	return out
}
