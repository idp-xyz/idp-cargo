package bootstrap

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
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
// A consolidation's cargo is on its loads: a tender of loose cargo, a ULD's build-up, a container's stuffing. What
// happens to a load (it is built up, sealed, gated in, departed) is a fact of that load: the consolidation's milestone
// adds up the pieces of the loads it happened to, of the live pieces on all of them, and a shipment's milestone the
// pieces the shipment has on those loads, of the pieces PHY holds of it. So a house in the container that sailed has
// departed and one in the container that was rolled has not, whatever the consolidation's milestone says. What SEA
// holds of a container and what PHY holds of its stuffing are of one load, the planned unit.
//
// Of a load:
//
//   - PHY: BUILT_UP and HANDED_OVER of a ULD's build-up (its completion in force, its hand-over not taken back) and of
//     a closed tender of loose cargo; STUFFED and SEALED of a closed stuffing (its close, its seal); the carrier
//     evidence (ACCEPTED, MANIFESTED, DEPARTED, ARRIVED, LOADED_ON_BOARD) by flight or voyage, the most the master's
//     reports state, or the houses' own added up when they state more.
//   - SEA, of the container on the unit: GATED_IN and LOADED_ON_BOARD (the terminal's events), VGM_SUBMITTED (its
//     latest assertion), and the carrier's reports LOADED_ON_BOARD, DEPARTED and DISCHARGED (ARRIVED: the template's
//     "arrived or discharged"): a report that names the container is of its unit, one that names a house's bill of the
//     units that house is in, one that names the master bill of every container of the movement.
//
// A load's fact counts for a shipment on it when it covers the whole load; where it covers a part (8 of a tender's 10
// pieces accepted), nobody says whose pieces those are, and the shipment's own milestone waits. A flight's departure
// and arrival are the exception: PHY attributes the pieces of each flight to the houses, and that count is used.
//
// Of a shipment besides:
//
//   - FUL: its mode and planned pieces; PLAN_CONFIRMED, each confirmation of its plan.
//   - COM: the service scope its orders state, which decides the two ends: a door at the origin when any order starts
//     at a door, a door at the destination when any ends at one.
//   - PHY: RECEIVED, the receipt lines of its lots, by pieces of the planned pieces; SCREENED, a lot whose latest
//     screening result is PASSED or NOT_REQUIRED, by the pieces the lot holds; ATTACHED and the intervals it was in
//     each consolidation, from its membership history (an entry refreshed continues its interval), each with whether
//     the shipment has live pieces on a load of that consolidation.
//   - DOC: HOUSE_DOCUMENT_ISSUED, each issued version of its house document that is not cancelled.
//
// The milestones of the loads are counted for the shipment itself (Counted): the consolidation's own evidence of
// them is not the shipment's.
//
// Of a consolidation besides:
//
//   - BOOK: of the bookings whose capacity is allocated to it, BOOKING_CONFIRMED (the first capacity version's answer);
//     the planned departure and arrival (the first capacity version's legs) and the estimated ones (the legs in
//     force); MASTER_NUMBER_ASSIGNED, when the carrier first stated the MAWB number.
//   - SEA: EMPTY_PICKED_UP once every live container of its movements has been picked up; MASTER_NUMBER_ASSIGNED, the
//     master bill in force.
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
	house := houseOnLoads(evidence, plan.Packs)
	out.Facts = append(out.Facts, house.flights...)
	out.Counted = countedOnLoads[plan.TransportMode]
	for _, consolidation := range slices.Sorted(maps.Keys(house.loaded)) {
		loads, err := s.loads(ctx, tenant, consolidation, plan.TransportMode)
		if err != nil {
			return evtapi.ShipmentFacts{}, err
		}
		out.Facts = append(out.Facts, house.factsOf(loads)...)
	}
	membership, err := s.phy.GetConsolMembership(ctx, phyapi.GetConsolMembership{TenantID: tenant, ShipmentID: id})
	switch {
	case errors.Is(err, phyapi.ErrNotFound): // never in a consolidation
	case err != nil:
		return evtapi.ShipmentFacts{}, err
	default:
		attachments, attached := membershipFacts(membership)
		for i := range attachments {
			attachments[i].Loaded = house.loaded[attachments[i].ConsolidationID]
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
	executions, movements, err := s.read(ctx, tenant, id, c.Mode)
	if err != nil {
		return evtapi.ConsolidationFacts{}, err
	}
	out.Facts = append(consolidationLoadFacts(loadsOf(executions, movements)), oceanFacts(movements)...)
	bookings, err := s.book.ListCapacityForConsumer(ctx, bookapi.ListCapacityForConsumer{TenantID: tenant, ConsolidationID: id})
	if err != nil {
		return evtapi.ConsolidationFacts{}, err
	}
	out.Facts = append(out.Facts, bookingFacts(bookings)...)
	return out, nil
}

// read reads a consolidation's load executions and, of a sea consolidation, its ocean movements.
func (s *EVTSources) read(ctx context.Context, tenant, consolidation, mode string) ([]phyapi.LoadExecution, []seaapi.OceanMovement, error) {
	executions, err := s.phy.ListLoadExecutions(ctx, phyapi.ListLoadExecutions{TenantID: tenant, ConsolidationID: consolidation})
	if err != nil || mode != phyapi.ModeSea {
		return executions, nil, err
	}
	movements, err := s.sea.ListOceanMovementsByConsolidation(ctx, seaapi.ListOceanMovementsByConsolidation{TenantID: tenant, ConsolidationID: consolidation})
	return executions, movements, err
}

// loads reads a consolidation's loads.
func (s *EVTSources) loads(ctx context.Context, tenant, consolidation, mode string) ([]*load, error) {
	executions, movements, err := s.read(ctx, tenant, consolidation, mode)
	return loadsOf(executions, movements), err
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

// countedOnLoads are the milestones of a consolidation's loads, which are counted for a shipment by the loads its
// pieces are on, by mode.
var countedOnLoads = map[string][]string{
	evtapi.ModeAir: {evtapi.BuiltUp, evtapi.HandedOver, evtapi.Accepted, evtapi.Manifested, evtapi.Departed, evtapi.Arrived},
	evtapi.ModeSea: {evtapi.Stuffed, evtapi.Sealed, evtapi.VGMSubmitted, evtapi.GatedIn, evtapi.LoadedOnBoard, evtapi.Departed, evtapi.Arrived},
}

// load is one load of a consolidation: a tender of loose cargo, a ULD's build-up, a container's stuffing, named by
// its planned unit where it has one, with the live pieces PHY counts on it (none when PHY has no load of the unit) and
// what happened to it.
type load struct {
	key   string
	live  int64
	facts []loadFact
}

// loadFact is a milestone that happened to a load, as a context says it: of all the load (whole), or of the pieces the
// part states.
type loadFact struct {
	code, source string
	whole        bool
	part
}

func loadKey(execution string, unit int) string {
	if unit > 0 {
		return fmt.Sprintf("unit %d", unit)
	}
	return "execution " + execution
}

// add records a fact of the load. A context says a fact of a load once: said again (the terminal's event and the
// carrier's report of one container on board; two reports of one flight), the earlier time stands, the larger count,
// and both records are named. PHY's carrier evidence is by flight or voyage, each its own pieces.
func (l *load) add(f loadFact) {
	if f.at.IsZero() {
		return
	}
	for i, g := range l.facts {
		if g.code != f.code || g.source != f.source || (!f.whole && g.transport != f.transport) {
			continue
		}
		if f.at.Before(g.at) {
			g.at, g.location = f.at, f.location
		}
		if f.recorded.After(g.recorded) {
			g.recorded = f.recorded
		}
		g.transport, g.pieces = cmp.Or(g.transport, f.transport), max(g.pieces, f.pieces)
		g.reference += "; " + f.reference
		l.facts[i] = g
		return
	}
	l.facts = append(l.facts, f)
}

// oceanCodes are the milestones SEA's carrier reports bear on: a discharge is the template's "arrived or discharged".
// A roll is no milestone.
var oceanCodes = map[string]string{seaapi.CarrierLoaded: evtapi.LoadedOnBoard, seaapi.CarrierDeparted: evtapi.Departed, seaapi.CarrierDischarged: evtapi.Arrived}

// loadsOf are a consolidation's loads with what happened to each, from its load executions that are not cancelled
// and, of a sea consolidation, the containers and the carrier's reports of its ocean movements.
func loadsOf(executions []phyapi.LoadExecution, movements []seaapi.OceanMovement) []*load {
	var out []*load
	byKey := map[string]*load{}
	get := func(key string) *load {
		l, ok := byKey[key]
		if !ok {
			l = &load{key: key}
			byKey[key], out = l, append(out, l)
		}
		return l
	}
	for _, x := range executions {
		if x.State == phyapi.ExecutionCancelled {
			continue
		}
		l := get(loadKey(x.ExecutionID, x.LoadUnitNo))
		live := livePacks(x.Lines)
		l.live += live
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
			l.add(loadFact{code: carrierCodes[k.fact], source: sourcePHY, part: part{at: at, recorded: recorded, transport: k.transport,
				pieces: max(master[k], ofHouses), reference: fmt.Sprintf("execution %s carrier evidence %s", x.ExecutionID, strings.Join(numbers[k], ", "))}})
		}
		whole := func(code string, at, recorded time.Time, reference string) {
			l.add(loadFact{code: code, source: sourcePHY, whole: true, part: part{at: at, recorded: recorded, pieces: live, location: x.Facility.Code,
				reference: fmt.Sprintf("execution %s %s", x.ExecutionID, reference)}})
		}
		switch {
		case x.Kind == phyapi.ExecutionBuildUp && x.BuildUp != nil && x.BuildUp.Completion != nil:
			c := *x.BuildUp.Completion
			whole(evtapi.BuiltUp, c.At, c.EnteredAt, fmt.Sprintf("completion %d", c.No))
			for _, h := range x.BuildUp.HandOvers {
				takenBack := slices.ContainsFunc(x.BuildUp.TakeBacks, func(t phyapi.ULDTakeBack) bool { return t.CompletionNo == h.CompletionNo && !t.At.Before(h.At) })
				if h.CompletionNo == c.No && !takenBack {
					whole(evtapi.HandedOver, h.At, h.EnteredAt, fmt.Sprintf("hand-over of completion %d", h.CompletionNo))
				}
			}
		case x.Kind == phyapi.ExecutionTender && x.State == phyapi.ExecutionClosed:
			whole(evtapi.BuiltUp, x.ClosedAt, x.ClosedAt, "closed")
			whole(evtapi.HandedOver, firstTime(x.CloseEvidence.OccurredAt, x.ClosedAt), x.ClosedAt, strings.TrimSpace("tendered "+x.CloseEvidence.Reference))
		case x.Kind == phyapi.ExecutionStuffing && x.State == phyapi.ExecutionClosed:
			whole(evtapi.Stuffed, x.ClosedAt, x.ClosedAt, "closed")
			whole(evtapi.Sealed, firstTime(x.CloseEvidence.OccurredAt, x.ClosedAt), x.ClosedAt, strings.TrimSpace("seal "+x.CloseEvidence.Reference))
		}
	}
	for _, m := range movements {
		units := map[string]string{} // the load of each container of the movement
		var all []string
		for _, v := range m.Containers {
			key := loadKey("container "+v.ContainerNumber, v.LoadUnitNo)
			units[v.ContainerNumber], all = key, append(all, key)
			l := get(key)
			said := func(code string, at, recorded time.Time, location, reference string) {
				l.add(loadFact{code: code, source: sourceSEA, whole: true, part: part{at: at, recorded: recorded, pieces: l.live, location: location,
					reference: fmt.Sprintf("container %s %s", v.ContainerNumber, reference)}})
			}
			for _, e := range v.Events {
				switch e.Kind {
				case seaapi.EventGateIn:
					said(evtapi.GatedIn, e.HappenedAt, e.RecordedAt, e.Location.Code, fmt.Sprintf("event %d %s", e.EventNo, e.Kind))
				case seaapi.EventLoaded:
					said(evtapi.LoadedOnBoard, e.HappenedAt, e.RecordedAt, e.Location.Code, fmt.Sprintf("event %d %s", e.EventNo, e.Kind))
				}
			}
			if len(v.Assertions) > 0 && !v.Assertions[0].SubmittedAt.IsZero() { // latest first
				a := v.Assertions[0]
				said(evtapi.VGMSubmitted, a.SubmittedAt, a.RecordedAt, "", fmt.Sprintf("VGM version %d", a.Version))
			}
		}
		for _, f := range m.CarrierFacts {
			code := oceanCodes[f.Kind]
			if code == "" {
				continue
			}
			// the loads the report is of: its container's; its house's containers'; else (the master bill) every container's
			of := all
			if key, ok := units[f.ContainerNumber]; ok {
				of = []string{key}
			} else if i := slices.IndexFunc(m.Houses, func(h seaapi.House) bool { return f.BillNumber != "" && h.HBL == f.BillNumber }); i >= 0 {
				of = nil
				for _, c := range m.Houses[i].Containers {
					if key := loadKey("container "+c.ContainerNumber, c.LoadUnitNo); !slices.Contains(of, key) {
						of = append(of, key)
					}
				}
			}
			for _, key := range of {
				l := get(key)
				l.add(loadFact{code: code, source: sourceSEA, whole: true, part: part{at: f.OccurredAt, recorded: f.RecordedAt, pieces: l.live,
					transport: transportOf("", f.Vessel, f.Voyage), reference: strings.TrimSpace(fmt.Sprintf("movement %s carrier fact %d %s %s", m.MovementID,
						f.FactNo, f.Kind, cmp.Or(f.ContainerNumber, f.BillNumber)))}})
			}
		}
	}
	// PHY and SEA name one voyage each in its own words: where PHY reports a milestone of a load on one voyage, SEA's
	// report of that milestone of that load is of the same voyage, and the two count once
	for _, l := range out {
		for i, f := range l.facts {
			if f.source != sourceSEA {
				continue
			}
			var voyages []string
			for _, g := range l.facts {
				if g.source == sourcePHY && g.code == f.code && !slices.Contains(voyages, g.transport) {
					voyages = append(voyages, g.transport)
				}
			}
			if len(voyages) == 1 {
				l.facts[i].transport = voyages[0]
			}
		}
	}
	return out
}

// loadCodes are the milestones of loads, in the templates' order.
var loadCodes = []string{evtapi.BuiltUp, evtapi.HandedOver, evtapi.Accepted, evtapi.Manifested, evtapi.Stuffed, evtapi.Sealed, evtapi.VGMSubmitted,
	evtapi.GatedIn, evtapi.LoadedOnBoard, evtapi.Departed, evtapi.Arrived}

// loadFacts makes the facts of the loads' milestones for a subject: of each load's fact the pieces count says are the
// subject's (none: the fact is not the subject's), of total.
func loadFacts(loads []*load, total int64, count func(*load, loadFact) int64) []evtapi.Fact {
	var out []evtapi.Fact
	for _, code := range loadCodes {
		for _, source := range []string{sourcePHY, sourceSEA} {
			var parts []part
			for _, l := range loads {
				for _, f := range l.facts {
					if f.code != code || f.source != source {
						continue
					}
					p := f.part
					if p.pieces = count(l, f); p.pieces > 0 {
						parts = append(parts, p)
					}
				}
			}
			out = append(out, partFacts(code, source, total, parts)...)
		}
	}
	return out
}

// consolidationLoadFacts are a consolidation's milestones of its loads: the pieces of each load a fact covers, of the
// live pieces on all its loads. A fact of a load PHY counts no pieces on (a container gated in that PHY has no
// stuffing of) says the milestone without pieces.
func consolidationLoadFacts(loads []*load) []evtapi.Fact {
	var total int64
	for _, l := range loads {
		total += l.live
	}
	out := loadFacts(loads, total, func(l *load, f loadFact) int64 { return min(f.pieces, l.live) })
	for _, l := range loads {
		for _, f := range l.facts {
			if l.live > 0 || f.source != sourceSEA {
				continue
			}
			out = append(out, evtapi.Fact{Code: f.code, Classifier: evtapi.Actual, At: f.at.UTC(), Source: f.source, Reference: f.reference,
				RecordedAt: f.recorded.UTC(), Transport: f.transport, Location: f.location})
		}
	}
	return out
}

// onLoads is what PHY holds of a shipment's pieces on loads: the pieces it has live on each load, the consolidations
// those loads are of, its own DEPARTED and ARRIVED by flight or voyage as PHY attributes them, and the pieces PHY holds
// of it in all (those in its lots and those loaded; the planned pieces when PHY holds none), which its pieces are of.
type onLoads struct {
	pieces  map[string]map[string]int64 // by consolidation, by load
	loaded  map[string]bool
	flights []evtapi.Fact
	total   int64
}

func houseOnLoads(e phyapi.PhysicalLoadEvidence, planned int64) onLoads {
	out := onLoads{pieces: map[string]map[string]int64{}, loaded: map[string]bool{}}
	var departed, arrived []part
	var loaded int64
	for _, t := range e.Tenders {
		if t.State == phyapi.ExecutionCancelled {
			continue
		}
		if live := livePacks(t.Lines); live > 0 {
			if out.pieces[t.ConsolidationID] == nil {
				out.pieces[t.ConsolidationID] = map[string]int64{}
			}
			out.pieces[t.ConsolidationID][loadKey(t.ExecutionID, t.LoadUnitNo)] += live
			out.loaded[t.ConsolidationID] = true
			loaded += live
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
	if out.total = max(e.ReceivedPacks, loaded); out.total == 0 {
		out.total = planned
	}
	out.flights = append(partFacts(evtapi.Departed, sourcePHY, out.total, departed), partFacts(evtapi.Arrived, sourcePHY, out.total, arrived)...)
	return out
}

// factsOf are the shipment's milestones of the loads its pieces are on, among a consolidation's loads: a fact that
// covers a load whole is of the shipment's pieces on it. PHY's reports of a departure and an arrival are left out: PHY
// attributes those to the shipment by flight (flights).
func (h onLoads) factsOf(loads []*load) []evtapi.Fact {
	mine := map[string]int64{}
	for _, on := range h.pieces {
		for key, n := range on {
			mine[key] += n
		}
	}
	return loadFacts(loads, h.total, func(l *load, f loadFact) int64 {
		if f.source == sourcePHY && (f.code == evtapi.Departed || f.code == evtapi.Arrived) {
			return 0
		}
		if !f.whole && f.pieces < l.live {
			return 0
		}
		return mine[l.key]
	})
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

// oceanFacts are the milestones of a consolidation's ocean movements that are not of one load: the empty containers
// picked up, once every live container has been; the master bill in force.
func oceanFacts(movements []seaapi.OceanMovement) []evtapi.Fact {
	var out, picked []evtapi.Fact
	containers, every := 0, true
	for _, m := range movements {
		for _, b := range m.MasterBills {
			if b.Status == seaapi.MasterBillCurrent {
				out = append(out, evtapi.Fact{Code: evtapi.MasterNumberAssigned, Classifier: evtapi.Actual, At: b.RecordedAt.UTC(), Source: sourceSEA,
					Reference: fmt.Sprintf("movement %s master bill %s", m.MovementID, b.Number), RecordedAt: b.RecordedAt.UTC()})
			}
		}
		for _, c := range m.Containers {
			containers++
			var found seaapi.ContainerEvent
			for _, e := range c.Events { // the earliest pick-up
				if e.Kind == seaapi.EventEmptyPickedUp && (found.EventNo == 0 || e.HappenedAt.Before(found.HappenedAt)) {
					found = e
				}
			}
			if found.EventNo == 0 {
				every = false
				continue
			}
			picked = append(picked, evtapi.Fact{Code: evtapi.EmptyPickedUp, Classifier: evtapi.Actual, At: found.HappenedAt.UTC(), Source: sourceSEA,
				Reference: fmt.Sprintf("container %s event %d %s", c.ContainerNumber, found.EventNo, found.Kind), RecordedAt: found.RecordedAt.UTC(),
				Location: found.Location.Code})
		}
	}
	if containers > 0 && every {
		out = append(out, picked...)
	}
	return out
}
