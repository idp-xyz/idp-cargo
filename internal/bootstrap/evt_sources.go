package bootstrap

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
	comapi "go.idp.xyz/idp-cargo/internal/contexts/com/api"
	cusapi "go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	seaapi "go.idp.xyz/idp-cargo/internal/contexts/sea/api"
)

// EVT's sources (stage 6, V2.143; 验收标准_阶段6_跟踪与里程碑.md 三.3, 四, 七 and 八): what the other contexts hold that
// bears on a milestone of a shipment or a consolidation, read from their own queries at every view and put into EVT's
// words. EVT imports no other context and keeps no copy; the platform reads for it, as it does for the workbench.
// Nothing is written, and nothing is worked out that a context does not itself say: a time is a context's time, pieces
// are a context's count.
//
// A consolidation's cargo is on its loads: a tender of loose cargo, a ULD's build-up, a container's stuffing, a tender
// to a co-loader's CFS. What happens to a load (it is built up, sealed, gated in, departed) is a fact of that load, and
// every such fact names its load as its part: the consolidation's milestone adds up the pieces of the loads it
// happened to, of the planned pieces of the houses in it (or of the live pieces on its loads, when those are more),
// and a shipment's milestone the pieces the shipment has on those loads, of its planned pieces (or of what PHY holds
// of it, when that is more). So a house in the container that sailed has departed and one in the container that was
// rolled has not; and a house that was received short, or left in the warehouse, keeps its milestone and its
// consolidation's partly achieved (the owner's twenty-seventh decision, 3). What SEA holds of a container and what PHY
// holds of its stuffing are of one load, the planned unit.
//
// Of a load:
//
//   - PHY: BUILT_UP and HANDED_OVER of a ULD's build-up (its completion in force, its hand-over not taken back) and of
//     a closed tender (of loose cargo to the airline; of a co-load's houses to the co-loader's CFS); STUFFED and SEALED
//     of a closed stuffing (its close, its seal); the carrier evidence (ACCEPTED, MANIFESTED, DEPARTED, ARRIVED,
//     LOADED_ON_BOARD) by flight or voyage, the most the master's reports state, or the houses' own added up when they
//     state more.
//   - SEA, of the container on the unit: GATED_IN (the latest gate-in not followed by a gate-out) and LOADED_ON_BOARD
//     (the terminal's events), VGM_SUBMITTED (its latest assertion), and the carrier's reports LOADED_ON_BOARD,
//     DEPARTED and DISCHARGED (ARRIVED: the template's "arrived or discharged"), but no report of a loading an
//     operator released, the container not loaded (V2.202): a report that names a container of
//     the movement is of its unit, one that names a house's bill of the units that house is in, one that names a
//     master bill of the movement of every container of the movement; a report that names anything else (a container
//     rolled to another movement since) is of no load. A co-load's movement has no containers: a report by the
//     master bill is of every tender of the consolidation, one by a house's bill of the tenders that house is on.
//
// A transit (the owner's twenty-seventh decision, 2, until the carrier's reports carry the place): a departure, an
// acceptance, a manifest and a loading on board count on the first leg of the capacity in force, an arrival on the
// last; a report on a flight or voyage that is none of the booking's legs counts for both.
//
// A load's fact counts for a shipment on it when it covers the whole load, or names the shipment (the airline's RCS of
// a house); where it covers a part and names nobody (8 of a tender's 10 pieces accepted), nobody says whose pieces
// those are, and the shipment's own milestone waits. A flight's departure and arrival are the exception: PHY
// attributes the pieces of each flight to the houses, and that count is used on a flight whose leg counts. PHY counts
// a house's pieces once, on the first flight that reports them: the pieces it puts on a leg that does not count (the
// arrival at a transit point) are the house's once the load's reports on the legs that count cover the load. Of one
// milestone a load counts its pieces once, however many flights or voyages report it.
//
// Of a shipment besides:
//
//   - FUL: its mode and planned pieces; PLAN_CONFIRMED, each confirmation of its plan.
//   - COM: the service scope its orders state, which decides the two ends: a door at the origin when any order starts
//     at a door, a door at the destination when any ends at one.
//   - PHY: RECEIVED, the receipt lines of its lots, each its own part, as far as its lots still hold them (cartons
//     transferred out to another shipment are that shipment's); SCREENED, a lot whose latest screening result is
//     PASSED or NOT_REQUIRED, by the pieces the lot holds; ATTACHED and the intervals it was in each consolidation,
//     from its membership history (an entry refreshed continues its interval), each with whether the shipment has live
//     pieces on a load of that consolidation; whether the consolidation it is in is a co-loader's.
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
	// EVTSourcesCUS is what CUS holds of a shipment's export customs (V2.151): its case, the case's receipts and release
	// evidence, and its declarations with their filings.
	EVTSourcesCUS interface {
		ListCustomsCasesOfShipments(context.Context, cusapi.ListCustomsCasesOfShipments) ([]cusapi.CaseOfShipment, error)
		ListCustomsReceipts(context.Context, cusapi.ListCustomsReceipts) (cusapi.CaseReceipts, error)
		ListDeclarationsOfCase(context.Context, cusapi.ListDeclarationsOfCase) ([]cusapi.ExportDeclaration, error)
		ListHouseManifestsOfShipments(context.Context, cusapi.ListHouseManifestsOfShipments) ([]cusapi.HouseManifest, error) // V2.153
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
	cus  EVTSourcesCUS
	fin  EVTSourcesFIN // V2.164; nil: no finance step or cost dispute
}

var _ evtapi.Sources = (*EVTSources)(nil)

// NewEVTSources assembles EVT's sources.
func NewEVTSources(phy EVTSourcesPHY, ful EVTSourcesFUL, com EVTSourcesCOM, book EVTSourcesBOOK, sea EVTSourcesSEA, doc EVTSourcesDOC,
	cus EVTSourcesCUS) (*EVTSources, error) {
	if phy == nil || ful == nil || com == nil || book == nil || sea == nil || doc == nil || cus == nil {
		return nil, errors.New("bootstrap: EVT's sources need PHY, FUL, COM, BOOK, SEA, DOC and CUS")
	}
	return &EVTSources{phy: phy, ful: ful, com: com, book: book, sea: sea, doc: doc, cus: cus}, nil
}

// The contexts, as a fact names its source.
const (
	sourceFUL  = "FUL"
	sourcePHY  = "PHY"
	sourceBOOK = "BOOK"
	sourceSEA  = "SEA"
	sourceDOC  = "DOC"
	sourceCUS  = "CUS"
)

// shipment reads a shipment's plan and, from its orders, its service scope. A shipment FUL does not know is EVT's
// ErrNotFound.
func (s *EVTSources) shipment(ctx context.Context, tenant, id string) (plan fulapi.ShipmentPlanSnapshotV2, scope string, customs bool, err error) {
	plan, err = s.ful.GetShipmentPlanSnapshotV2(ctx, fulapi.GetShipmentPlanSnapshot{TenantID: tenant, ShipmentID: id})
	if errors.Is(err, fulapi.ErrNotFound) {
		return plan, "", false, fmt.Errorf("%w: %w", evtapi.ErrNotFound, err)
	}
	if err != nil {
		return plan, "", false, err
	}
	var movements []string
	for _, order := range ordersOf(plan) {
		o, err := s.com.GetCustomerOrder(ctx, comapi.GetCustomerOrder{TenantID: tenant, OrderID: order})
		if err != nil {
			return plan, "", false, err
		}
		movements = append(movements, o.Transport.Movement)
		// V2.151: the customs steps apply when an order says who files the export declaration (十三 1)
		customs = customs || o.ExportCustoms != nil && (o.ExportCustoms.Arrangement == comapi.CustomsByBroker || o.ExportCustoms.Arrangement == comapi.CustomsByExporter)
	}
	if !customs { // or when the shipment has a case, opened with its filer named (the review of V2.151, M2)
		cases, err := s.cus.ListCustomsCasesOfShipments(ctx, cusapi.ListCustomsCasesOfShipments{TenantID: tenant, ShipmentIDs: []string{id}})
		if err != nil {
			return plan, "", false, err
		}
		customs = len(cases) > 0
	}
	return plan, serviceScope(movements), customs, nil
}

// membership reads a shipment's membership; found is false when it was never in a consolidation.
func (s *EVTSources) membership(ctx context.Context, tenant, id string) (m phyapi.ConsolMembership, found bool, err error) {
	m, err = s.phy.GetConsolMembership(ctx, phyapi.GetConsolMembership{TenantID: tenant, ShipmentID: id})
	if errors.Is(err, phyapi.ErrNotFound) {
		return m, false, nil
	}
	return m, err == nil, err
}

// coLoad reports whether the consolidation a shipment is in now is a co-loader's.
func coLoad(m phyapi.ConsolMembership, found bool) bool {
	return found && m.Live && m.Consolidation.Kind == phyapi.KindSeaLCLCoload
}

// SubjectProfile answers what decides a subject's template and entries, without its facts.
func (s *EVTSources) SubjectProfile(ctx context.Context, tenant, kind, id string) (evtapi.Profile, error) {
	if kind == evtapi.SubjectConsolidation {
		c, err := s.phy.GetConsolidation(ctx, phyapi.GetConsolidation{TenantID: tenant, ConsolidationID: id})
		if errors.Is(err, phyapi.ErrNotFound) {
			return evtapi.Profile{}, fmt.Errorf("%w: %w", evtapi.ErrNotFound, err)
		}
		return evtapi.Profile{Mode: c.Mode, CoLoad: c.Kind == phyapi.KindSeaLCLCoload}, err
	}
	plan, scope, customs, err := s.shipment(ctx, tenant, id)
	if err != nil {
		return evtapi.Profile{}, err
	}
	m, found, err := s.membership(ctx, tenant, id)
	return evtapi.Profile{Mode: plan.TransportMode, ServiceScope: scope, CoLoad: coLoad(m, found), ExportCustoms: customs}, err
}

// ShipmentFacts answers what the contexts hold of a shipment. A shipment FUL does not know is EVT's ErrNotFound.
func (s *EVTSources) ShipmentFacts(ctx context.Context, tenant, id string) (evtapi.ShipmentFacts, error) {
	plan, scope, customs, err := s.shipment(ctx, tenant, id)
	if err != nil {
		return evtapi.ShipmentFacts{}, err
	}
	out := evtapi.ShipmentFacts{ShipmentID: id, Mode: plan.TransportMode, ServiceScope: scope, Packs: plan.Packs, Facts: planFacts(plan),
		Counted: countedOnLoads[plan.TransportMode], ExportCustoms: customs}
	if customs {
		c, err := s.customsOf(ctx, tenant, id)
		if err != nil {
			return evtapi.ShipmentFacts{}, err
		}
		out.Facts = append(out.Facts, c.facts()...)
	}
	manifests, err := s.manifestsOf(ctx, tenant, id) // V2.153: its house manifests' step
	if err != nil {
		return evtapi.ShipmentFacts{}, err
	}
	out.Facts = append(out.Facts, manifests.facts()...)
	settled, err := s.settledFacts(ctx, tenant, id) // V2.164: its charges settled
	if err != nil {
		return evtapi.ShipmentFacts{}, err
	}
	out.Facts = append(out.Facts, settled...)
	lots, err := s.phy.ListShipmentCargoLots(ctx, phyapi.ListShipmentCargoLots{TenantID: tenant, ShipmentID: id})
	if err != nil {
		return evtapi.ShipmentFacts{}, err
	}
	out.Facts = append(out.Facts, lotFacts(lots, plan.Packs)...)
	evidence, err := s.phy.GetPhysicalLoadEvidence(ctx, phyapi.GetPhysicalLoadEvidence{TenantID: tenant, ShipmentID: id})
	if err != nil {
		return evtapi.ShipmentFacts{}, err
	}
	house := houseOnLoads(id, evidence, plan.Packs)
	for _, consolidation := range slices.Sorted(maps.Keys(house.pieces)) {
		c, err := s.consolidation(ctx, tenant, consolidation)
		if err != nil {
			return evtapi.ShipmentFacts{}, err
		}
		out.Facts = append(out.Facts, house.factsOf(consolidation, c)...)
	}
	m, found, err := s.membership(ctx, tenant, id)
	if err != nil {
		return evtapi.ShipmentFacts{}, err
	}
	if found {
		attachments, attached := membershipFacts(m)
		for i := range attachments {
			attachments[i].Loaded = len(house.pieces[attachments[i].ConsolidationID]) > 0
		}
		out.Attachments, out.Facts, out.CoLoad = attachments, append(out.Facts, attached...), coLoad(m, found)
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
	c, err := s.consolidation(ctx, tenant, id)
	if err != nil {
		return evtapi.ConsolidationFacts{}, err
	}
	out := evtapi.ConsolidationFacts{ConsolidationID: id, Mode: c.mode, CoLoad: c.coLoad, Shipments: c.members}
	out.Facts = append(append(c.facts(), oceanFacts(c.movements)...), bookingFacts(c.bookings)...)
	return out, nil
}

// consolidationRead is what was read of a consolidation: its mode and kind, the houses in it with their planned
// pieces, its loads, its ocean movements and its bookings.
type consolidationRead struct {
	mode      string
	coLoad    bool
	members   []string
	planned   int64 // the planned pieces of the houses in it
	loads     []*load
	movements []seaapi.OceanMovement
	bookings  []bookapi.CarrierBooking
	// executions are its load executions as PHY answers them (the exception cases read their discrepancies, V2.144)
	executions []phyapi.LoadExecution
}

// consolidation reads a consolidation from PHY, BOOK and, when it is a sea consolidation, SEA. One PHY does not know
// is EVT's ErrNotFound.
func (s *EVTSources) consolidation(ctx context.Context, tenant, id string) (consolidationRead, error) {
	c, err := s.phy.GetConsolidation(ctx, phyapi.GetConsolidation{TenantID: tenant, ConsolidationID: id})
	if errors.Is(err, phyapi.ErrNotFound) {
		return consolidationRead{}, fmt.Errorf("%w: %w", evtapi.ErrNotFound, err)
	}
	if err != nil {
		return consolidationRead{}, err
	}
	out := consolidationRead{mode: c.Mode, coLoad: c.Kind == phyapi.KindSeaLCLCoload}
	for _, m := range c.Members {
		out.members, out.planned = append(out.members, m.ShipmentID), out.planned+m.Packs
	}
	executions, err := s.phy.ListLoadExecutions(ctx, phyapi.ListLoadExecutions{TenantID: tenant, ConsolidationID: id})
	if err != nil {
		return consolidationRead{}, err
	}
	if out.bookings, err = s.book.ListCapacityForConsumer(ctx, bookapi.ListCapacityForConsumer{TenantID: tenant, ConsolidationID: id}); err != nil {
		return consolidationRead{}, err
	}
	if c.Mode == phyapi.ModeSea {
		if out.movements, err = s.sea.ListOceanMovementsByConsolidation(ctx, seaapi.ListOceanMovementsByConsolidation{TenantID: tenant, ConsolidationID: id}); err != nil {
			return consolidationRead{}, err
		}
	}
	out.loads, out.executions = loadsOf(executions, out.movements, legsOf(out.bookings)), executions
	return out, nil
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

// lotFacts are RECEIVED and SCREENED of a shipment's lots. A receipt line is a receipt and a part of its own; a line
// transferred in from another lot of the shipment is not one again, and one transferred in from another shipment's
// lot is this shipment's receipt of those packs. Cartons transferred out to another shipment are no longer this
// shipment's: the receipts count as far as its lots still hold them, the latest receipts giving way first. total is
// the shipment's planned pieces; with none, a receipt says the milestone whole.
func lotFacts(lots []phyapi.CargoLot, total int64) []evtapi.Fact {
	mine := map[string]bool{}
	var held int64
	for _, l := range lots {
		mine[l.LotID] = true
		held += l.HeldPacks
	}
	var out []evtapi.Fact
	for _, l := range lots {
		for _, line := range l.Lines {
			if line.TransferFromLotID != "" && mine[line.TransferFromLotID] {
				continue
			}
			out = append(out, evtapi.Fact{Code: evtapi.Received, Classifier: evtapi.Actual, At: line.ReceivedAt.UTC(), Source: sourcePHY,
				Reference: fmt.Sprintf("lot %s line %d", l.LotID, line.LineNo), RecordedAt: line.EnteredAt.UTC(), Location: l.Facility.Code,
				Pieces: line.Packs, TotalPieces: total, Part: fmt.Sprintf("lot %s line %d", l.LotID, line.LineNo)})
		}
	}
	slices.SortStableFunc(out, func(a, b evtapi.Fact) int { return cmp.Or(a.At.Compare(b.At), cmp.Compare(a.Reference, b.Reference)) })
	kept := out[:0]
	for _, f := range out {
		f.Pieces = min(f.Pieces, held)
		if held -= f.Pieces; f.Pieces <= 0 {
			continue
		}
		if total <= 0 {
			f.Pieces, f.TotalPieces, f.Part = 0, 0, ""
		}
		kept = append(kept, f)
	}
	out = kept
	held = 0
	for _, l := range lots {
		held += l.HeldPacks
	}
	for _, l := range lots {
		if n := len(l.Screenings); n > 0 && l.HeldPacks > 0 && (l.Screening == phyapi.ScreeningPassed || l.Screening == phyapi.ScreeningNotRequired) {
			s := l.Screenings[n-1]
			out = append(out, evtapi.Fact{Code: evtapi.Screened, Classifier: evtapi.Actual, At: firstTime(s.Evidence.OccurredAt, s.RecordedAt).UTC(), Source: sourcePHY,
				Reference: fmt.Sprintf("lot %s screening %d %s", l.LotID, s.ResultNo, s.Outcome), RecordedAt: s.EnteredAt.UTC(), Location: l.Facility.Code,
				Pieces: l.HeldPacks, TotalPieces: max(total, held), Part: "lot " + l.LotID})
		}
	}
	return out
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

// oceanCodes are the milestones SEA's carrier reports bear on: a discharge is the template's "arrived or discharged".
// A roll is no milestone.
var oceanCodes = map[string]string{seaapi.CarrierLoaded: evtapi.LoadedOnBoard, seaapi.CarrierDeparted: evtapi.Departed, seaapi.CarrierDischarged: evtapi.Arrived}

// countedOnLoads are the milestones of a consolidation's loads, which are counted for a shipment by the loads its
// pieces are on, by mode.
var countedOnLoads = map[string][]string{
	evtapi.ModeAir: {evtapi.BuiltUp, evtapi.HandedOver, evtapi.Accepted, evtapi.Manifested, evtapi.Departed, evtapi.Arrived},
	evtapi.ModeSea: {evtapi.HandedOver, evtapi.Stuffed, evtapi.Sealed, evtapi.VGMSubmitted, evtapi.GatedIn, evtapi.LoadedOnBoard, evtapi.Departed, evtapi.Arrived},
}

// legs are the legs of the capacity in force of a consolidation's bookings, a line each: the flight, or the vessel and
// voyage, of each leg in order.
type legs [][]string

func legsOf(bookings []bookapi.CarrierBooking) legs {
	var out legs
	for _, b := range bookings {
		for _, line := range b.Capacity.Lines {
			var ids []string
			for _, leg := range line.Legs {
				ids = append(ids, transportOf(leg.Flight, leg.Vessel, leg.Voyage))
			}
			out = append(out, ids)
		}
	}
	return out
}

func alphanumeric(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToUpper(r)
		}
		return -1
	}, s)
}

var flightZeros = regexp.MustCompile(`^([A-Z][A-Z0-9]|[0-9][A-Z])0+([1-9])`)

// onLeg reports whether a carrier's report names the leg: the leg's flight alone or followed by its date ("MU587",
// "MU0587", "MU587/01DEC"), or its vessel and voyage however they are spaced.
func onLeg(transport, leg string) bool {
	t, l := strings.ToUpper(strings.TrimSpace(transport)), strings.ToUpper(strings.TrimSpace(leg))
	t, l = flightZeros.ReplaceAllString(t, "$1$2"), flightZeros.ReplaceAllString(l, "$1$2")
	if l == "" || t == "" {
		return false
	}
	if rest, ok := strings.CutPrefix(t, l); ok {
		r, _ := utf8.DecodeRuneInString(rest)
		if rest == "" || !(unicode.IsLetter(r) || unicode.IsDigit(r)) {
			return true
		}
	}
	return alphanumeric(t) == alphanumeric(l)
}

// counts reports whether a carrier's report of the milestone on the flight or voyage counts for it: an arrival on a
// last leg, anything else on a first leg, and any report on a flight or voyage that is none of the legs.
func (l legs) counts(code, transport string) bool {
	known, first, last := false, false, false
	for _, line := range l {
		for i, leg := range line {
			if onLeg(transport, leg) {
				known, first, last = true, first || i == 0, last || i == len(line)-1
			}
		}
	}
	if code == evtapi.Arrived {
		return !known || last
	}
	return !known || first
}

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

// load is one load of a consolidation: a tender, a ULD's build-up, a container's stuffing, named by its planned unit
// where it has one, with the live pieces PHY counts on it by house (none when PHY has no load of the unit) and what
// happened to it.
type load struct {
	key    string
	live   int64
	houses map[string]int64
	facts  []loadFact
}

// loadFact is a milestone that happened to a load, as a context says it: of all the load (whole), or of pieces of it,
// of which houses those the carrier named.
type loadFact struct {
	code, source string
	whole        bool
	at, recorded time.Time
	transport    string
	location     string
	pieces       int64
	houses       map[string]int64
	reference    string
}

func loadKey(execution string, unit int) string {
	if unit > 0 {
		return fmt.Sprintf("unit %d", unit)
	}
	return "execution " + execution
}

// add records a fact of the load. A context says a fact of a load once: said again (the terminal's event and the
// carrier's report of one container on board), the earlier time stands and both records are named. PHY's carrier
// evidence is by flight or voyage, each its own pieces.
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

// loadsOf are a consolidation's loads with what happened to each, from its load executions that are not cancelled
// and, of a sea consolidation, the containers and the carrier's reports of its ocean movements. on are the legs of the
// consolidation's bookings.
func loadsOf(executions []phyapi.LoadExecution, movements []seaapi.OceanMovement, on legs) []*load {
	var out []*load
	byKey := map[string]*load{}
	get := func(key string) *load {
		l, ok := byKey[key]
		if !ok {
			l = &load{key: key, houses: map[string]int64{}}
			byKey[key], out = l, append(out, l)
		}
		return l
	}
	for _, x := range executions {
		if x.State == phyapi.ExecutionCancelled {
			continue
		}
		l := get(loadKey(x.ExecutionID, x.LoadUnitNo))
		var live int64
		for _, line := range x.Lines {
			if live += line.LivePacks; line.LivePacks > 0 {
				l.houses[line.ShipmentID] += line.LivePacks
			}
		}
		l.live += live
		// the carrier's reports: of each fact on each flight or voyage, the most the master's reports state, or the
		// houses' own added up when they state more (PHY's own reading of them)
		type event struct{ fact, transport string }
		master, houses := map[event]int64{}, map[event]map[string]int64{}
		numbers := map[event][]string{}
		var events []event
		for _, e := range x.CarrierEvidence {
			if carrierCodes[e.Fact] == "" || !on.counts(carrierCodes[e.Fact], e.Transport) {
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
			l.add(loadFact{code: carrierCodes[k.fact], source: sourcePHY, at: at, recorded: recorded, transport: k.transport, pieces: max(master[k], ofHouses),
				houses: houses[k], reference: fmt.Sprintf("execution %s carrier evidence %s", x.ExecutionID, strings.Join(numbers[k], ", "))})
		}
		whole := func(code string, at, recorded time.Time, reference string) {
			l.add(loadFact{code: code, source: sourcePHY, whole: true, at: at, recorded: recorded, pieces: live, location: x.Facility.Code,
				reference: fmt.Sprintf("execution %s %s", x.ExecutionID, reference)})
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
	tenders := slices.Clone(out) // PHY's loads: what a co-load movement's reports are of
	for _, m := range movements {
		units := map[string]string{} // the load of each container of the movement
		var all []string
		for _, v := range m.Containers {
			key := loadKey("container "+v.ContainerNumber, v.LoadUnitNo)
			units[v.ContainerNumber], all = key, append(all, key)
			l := get(key)
			said := func(code string, at, recorded time.Time, location, reference string) {
				l.add(loadFact{code: code, source: sourceSEA, whole: true, at: at, recorded: recorded, pieces: l.live, location: location,
					reference: fmt.Sprintf("container %s %s", v.ContainerNumber, reference)})
			}
			// gated in: the latest gate-in not followed by a gate-out
			events := slices.Clone(v.Events)
			slices.SortStableFunc(events, func(a, b seaapi.ContainerEvent) int {
				return cmp.Or(a.HappenedAt.Compare(b.HappenedAt), cmp.Compare(a.EventNo, b.EventNo))
			})
			var in *seaapi.ContainerEvent
			for i, e := range events {
				switch e.Kind {
				case seaapi.EventGateIn:
					if in == nil {
						in = &events[i]
					}
				case seaapi.EventGateOut:
					in = nil
				case seaapi.EventLoaded:
					said(evtapi.LoadedOnBoard, e.HappenedAt, e.RecordedAt, e.Location.Code, fmt.Sprintf("event %d %s", e.EventNo, e.Kind))
				}
			}
			if in != nil {
				said(evtapi.GatedIn, in.HappenedAt, in.RecordedAt, in.Location.Code, fmt.Sprintf("event %d %s", in.EventNo, in.Kind))
			}
			if len(v.Assertions) > 0 && !v.Assertions[0].SubmittedAt.IsZero() { // latest first
				a := v.Assertions[0]
				said(evtapi.VGMSubmitted, a.SubmittedAt, a.RecordedAt, "", fmt.Sprintf("VGM version %d", a.Version))
			}
		}
		for _, f := range m.CarrierFacts {
			code, transport := oceanCodes[f.Kind], transportOf("", f.Vessel, f.Voyage)
			if code == "" || f.Released || !on.counts(code, transport) { // a report of a loading an operator released is none (V2.202)
				continue
			}
			// the loads the report is of
			var of []string
			house := slices.IndexFunc(m.Houses, func(h seaapi.House) bool { return f.BillNumber != "" && strings.EqualFold(h.HBL, f.BillNumber) })
			master := slices.ContainsFunc(m.MasterBills, func(b seaapi.MasterBill) bool { return f.BillNumber != "" && strings.EqualFold(b.Number, f.BillNumber) })
			switch key, named := units[f.ContainerNumber]; {
			case named:
				of = []string{key}
			case len(m.Containers) > 0 && house >= 0:
				for _, c := range m.Houses[house].Containers {
					if key := loadKey("container "+c.ContainerNumber, c.LoadUnitNo); !slices.Contains(of, key) {
						of = append(of, key)
					}
				}
			case len(m.Containers) > 0 && master:
				of = all
			case len(m.Containers) == 0 && master: // a co-load: every tender
				for _, l := range tenders {
					of = append(of, l.key)
				}
			case len(m.Containers) == 0 && house >= 0: // a co-load: the tenders the house is on
				for _, l := range tenders {
					if l.houses[m.Houses[house].ShipmentID] > 0 {
						of = append(of, l.key)
					}
				}
			}
			for _, key := range of {
				l := get(key)
				l.add(loadFact{code: code, source: sourceSEA, whole: true, at: f.OccurredAt, recorded: f.RecordedAt, pieces: l.live, transport: transport,
					reference: strings.TrimSpace(fmt.Sprintf("movement %s carrier fact %d %s %s", m.MovementID, f.FactNo, f.Kind, cmp.Or(f.ContainerNumber, f.BillNumber)))})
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
			if alike := slices.IndexFunc(voyages, func(v string) bool { return alphanumeric(v) == alphanumeric(f.transport) }); alike >= 0 {
				l.facts[i].transport = voyages[alike]
			} else if len(voyages) == 1 {
				l.facts[i].transport = voyages[0]
			}
		}
	}
	return out
}

// fact is a load's fact as EVT's: of pieces of total, the load its part; without pieces when none are known.
func (f loadFact) fact(l *load, pieces, total int64) evtapi.Fact {
	out := evtapi.Fact{Code: f.code, Classifier: evtapi.Actual, At: f.at.UTC(), Source: f.source, Reference: f.reference, RecordedAt: f.recorded.UTC(),
		Transport: f.transport, Location: f.location}
	if pieces > 0 && total > 0 {
		out.Pieces, out.TotalPieces, out.Part = min(pieces, total), total, l.key
	}
	return out
}

// counted makes the facts of a load for a subject: count says how many of the subject's pieces a fact is of; of one
// milestone a context's facts of the load count limit pieces at most, the earliest first (a load reported on two
// flights or voyages is not there twice).
func (l *load) counted(limit, total int64, count func(loadFact) int64) []evtapi.Fact {
	facts := slices.Clone(l.facts)
	slices.SortStableFunc(facts, func(a, b loadFact) int { return a.at.Compare(b.at) })
	type said struct{ code, source string }
	left := map[said]int64{}
	var out []evtapi.Fact
	for _, f := range facts {
		k := said{f.code, f.source}
		if _, seen := left[k]; !seen {
			left[k] = limit
		}
		n := min(count(f), left[k])
		if left[k] -= n; n > 0 {
			out = append(out, f.fact(l, n, total))
		}
	}
	return out
}

// facts are a consolidation's milestones of its loads: of each load's fact the pieces it covers, of the planned pieces
// of the houses in the consolidation, or of the live pieces on its loads when those are more. Where no pieces are
// known at all (nothing planned, nothing loaded), SEA's fact of a container says the milestone without pieces.
func (c consolidationRead) facts() []evtapi.Fact {
	var live int64
	for _, l := range c.loads {
		live += l.live
	}
	total := max(c.planned, live)
	var out []evtapi.Fact
	for _, l := range c.loads {
		out = append(out, l.counted(l.live, total, func(f loadFact) int64 { return f.pieces })...)
		for _, f := range l.facts {
			if total == 0 && f.source == sourceSEA {
				out = append(out, f.fact(l, 0, 0))
			}
		}
	}
	return out
}

// onLoads is what PHY holds of a shipment's pieces on loads: the pieces it has live on each load of each
// consolidation, its own DEPARTED and ARRIVED by flight or voyage as PHY attributes them in each execution, and the
// pieces its milestones are of: its planned pieces, or what PHY holds of it (in its lots, on loads) when that is more.
type onLoads struct {
	shipment string
	pieces   map[string]map[string]int64 // by consolidation, by load
	flights  map[string][]loadFact       // by consolidation; a fact's reference names its load
	keys     map[string][]string         // the load of each of flights, in step
	total    int64
}

func houseOnLoads(shipment string, e phyapi.PhysicalLoadEvidence, planned int64) onLoads {
	out := onLoads{shipment: shipment, pieces: map[string]map[string]int64{}, flights: map[string][]loadFact{}, keys: map[string][]string{}}
	var loaded int64
	for _, t := range e.Tenders {
		if t.State == phyapi.ExecutionCancelled {
			continue
		}
		key := loadKey(t.ExecutionID, t.LoadUnitNo)
		if live := livePacks(t.Lines); live > 0 {
			if out.pieces[t.ConsolidationID] == nil {
				out.pieces[t.ConsolidationID] = map[string]int64{}
			}
			out.pieces[t.ConsolidationID][key] += live
			loaded += live
		}
		for _, f := range t.Flights {
			for _, x := range []struct {
				fact   string
				pieces int64
			}{{phyapi.CarrierDeparted, f.Departed}, {phyapi.CarrierArrived, f.Arrived}} {
				if x.pieces <= 0 {
					continue
				}
				at, recorded := reported(t.CarrierEvidence, x.fact, f.Transport)
				out.flights[t.ConsolidationID] = append(out.flights[t.ConsolidationID], loadFact{code: carrierCodes[x.fact], source: sourcePHY, at: at,
					recorded: recorded, transport: f.Transport, pieces: x.pieces, reference: fmt.Sprintf("execution %s on %s", t.ExecutionID, f.Transport)})
				out.keys[t.ConsolidationID] = append(out.keys[t.ConsolidationID], key)
			}
		}
	}
	out.total = max(planned, e.ReceivedPacks, loaded)
	return out
}

func livePacks(lines []phyapi.LoadLine) (n int64) {
	for _, l := range lines {
		n += l.LivePacks
	}
	return n
}

// factsOf are the shipment's milestones of the loads its pieces are on, in a consolidation as read. Of a load's fact:
// its pieces on the load when the fact covers the load whole, the pieces the carrier named it for when it covers a
// part, and nothing when a part names nobody. A flight's departure and arrival are PHY's own count of its pieces on
// each flight, on a flight whose leg counts for the milestone. PHY counts a house's pieces once, on the first flight
// that reports them, so in a transit it puts the arrival on the first leg: those pieces are arrived once the load's
// reports on the legs that count cover the load, or as far as such a report names the house.
func (h onLoads) factsOf(consolidation string, c consolidationRead) []evtapi.Fact {
	var out []evtapi.Fact
	on := legsOf(c.bookings)
	type milestone struct{ load, code string }
	type flight struct{ load, code, transport string }
	elsewhere := map[milestone]int64{} // PHY's count on flights whose leg does not count for the milestone
	counted := map[flight]int{}        // PHY's count on a flight whose leg counts: where its fact is in out
	for i, f := range h.flights[consolidation] {
		key := h.keys[consolidation][i]
		switch {
		case f.at.IsZero():
		case on.counts(f.code, f.transport):
			counted[flight{key, f.code, f.transport}] = len(out)
			out = append(out, f.fact(&load{key: key}, f.pieces, h.total))
		default:
			elsewhere[milestone{key, f.code}] += f.pieces
		}
	}
	mine := h.pieces[consolidation]
	for _, l := range c.loads {
		if mine[l.key] <= 0 {
			continue
		}
		out = append(out, l.counted(mine[l.key], h.total, func(f loadFact) int64 {
			switch {
			case f.source == sourcePHY && (f.code == evtapi.Departed || f.code == evtapi.Arrived):
				return 0
			case !f.whole && f.pieces < l.live:
				return f.houses[h.shipment]
			}
			return mine[l.key]
		})...)
		for _, code := range []string{evtapi.Departed, evtapi.Arrived} {
			n := elsewhere[milestone{l.key, code}]
			var covered, named int64
			var last *loadFact
			for i, f := range l.facts { // PHY's reports of the milestone on the legs that count
				if f.source != sourcePHY || f.code != code {
					continue
				}
				covered, named = covered+f.pieces, named+f.houses[h.shipment]
				if last == nil || f.at.After(last.at) {
					last = &l.facts[i]
				}
			}
			if covered < l.live {
				n = min(n, named)
			}
			switch i, same := counted[flight{l.key, code, lastTransport(last)}]; {
			case n <= 0 || last == nil:
			case same: // PHY counts other pieces of the house on that flight already: the two are one count
				out[i].Pieces = min(out[i].Pieces+n, h.total)
				out[i].Reference += "; " + last.reference
			default:
				out = append(out, last.fact(l, n, h.total))
			}
		}
	}
	return out
}

func lastTransport(f *loadFact) string {
	if f == nil {
		return ""
	}
	return f.transport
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
