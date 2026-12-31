package bootstrap

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
	comapi "go.idp.xyz/idp-cargo/internal/contexts/com/api"
	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	seaapi "go.idp.xyz/idp-cargo/internal/contexts/sea/api"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// How EVT's sources put the contexts' answers into facts (V2.143): each mapping on its own, without a database.

var evtDay = time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)

func evtHour(n int) time.Time { return evtDay.Add(time.Duration(n) * time.Hour) }

// saidFacts prints facts as "CODE classifier @hour pieces/total transport <part> [reference]", one a line, to compare.
func saidFacts(facts []evtapi.Fact) string {
	out := ""
	for _, f := range facts {
		out += fmt.Sprintf("%s %s @%g %d/%d %q <%s> [%s]\n", f.Code, f.Classifier, f.At.Sub(evtDay).Hours(), f.Pieces, f.TotalPieces, f.Transport, f.Part, f.Reference)
	}
	return out
}

func onlyCodes(facts []evtapi.Fact, codes ...string) (out []evtapi.Fact) {
	for _, f := range facts {
		for _, c := range codes {
			if f.Code == c {
				out = append(out, f)
			}
		}
	}
	return out
}

func carrier(no int, fact, shipment, transport string, pieces int64, h int) phyapi.CarrierEvidence {
	return phyapi.CarrierEvidence{EvidenceNo: no, Fact: fact, ShipmentID: shipment, Transport: transport, Pieces: pieces,
		Evidence: phyapi.Evidence{OccurredAt: evtHour(h)}, RecordedAt: evtHour(h + 1), EnteredAt: evtHour(h + 1)}
}

func loadLines(house string, live ...int64) (out []phyapi.LoadLine) {
	for n, l := range live {
		out = append(out, phyapi.LoadLine{LineNo: n + 1, ShipmentID: house, Packs: l, LivePacks: l})
	}
	return out
}

// sameFacts compares facts with what they are to say, whatever their order: a view sorts them itself.
func sameFacts(t *testing.T, name string, got []evtapi.Fact, want string) {
	t.Helper()
	sorted := func(s string) string {
		lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
		slices.Sort(lines)
		return strings.Join(lines, "\n")
	}
	if s := saidFacts(got); sorted(s) != sorted(want) {
		t.Errorf("%s:\n%swant:\n%s", name, s, want)
	}
}

func TestTheServiceScopeOfAShipmentsOrders(t *testing.T) {
	for want, movements := range map[string][]string{
		"":                {},
		evtapi.PortToPort: {comapi.PortToPort, ""},
		evtapi.DoorToPort: {comapi.DoorToPort, comapi.PortToPort},
		evtapi.PortToDoor: {comapi.PortToDoor},
		evtapi.DoorToDoor: {comapi.DoorToPort, comapi.PortToDoor},
	} {
		if got := serviceScope(movements); got != want {
			t.Errorf("%v: %q, want %q", movements, got, want)
		}
	}
	if got := serviceScope([]string{""}); got != "" {
		t.Errorf("no movement stated: %q", got)
	}
	plan := fulapi.ShipmentPlanSnapshotV2{Parts: []fulapi.PlannedPart{{OrderID: "O-1"}, {OrderID: "O-2"}, {OrderID: "O-1"}},
		Confirmations: []fulapi.PlanConfirmation{{PlanVersion: 1, ConfirmedAt: evtHour(1), EnteredAt: evtHour(2)}, {PlanVersion: 3, ConfirmedAt: evtHour(9)}}}
	if got := ordersOf(plan); fmt.Sprint(got) != "[O-1 O-2]" {
		t.Errorf("the orders of a plan: %v", got)
	}
	sameFacts(t, "a plan confirmed twice", planFacts(plan), "PLAN_CONFIRMED ACTUAL @1 0/0 \"\" <> [plan 1 confirmed]\nPLAN_CONFIRMED ACTUAL @9 0/0 \"\" <> [plan 3 confirmed]\n")
}

// Two lots: each receipt line is a receipt and a part of its own; a line transferred in from the shipment's other lot
// is no receipt again, one from another shipment's lot is; a lot passed is screened by the pieces it holds, a lot whose
// latest result failed is not. Cartons transferred out to another shipment are no longer received by this one.
func TestALotsReceiptsAndScreening(t *testing.T) {
	line := func(no int, packs int64, h int, from string) phyapi.ReceiptLine {
		return phyapi.ReceiptLine{LineNo: no, Packs: packs, ReceivedAt: evtHour(h), EnteredAt: evtHour(h), TransferFromLotID: from}
	}
	screening := func(no int, outcome string, h int) phyapi.Screening {
		return phyapi.Screening{ResultNo: no, Outcome: outcome, RecordedAt: evtHour(h + 1), Evidence: phyapi.Evidence{OccurredAt: evtHour(h)}}
	}
	lots := []phyapi.CargoLot{
		{LotID: "L-1", HeldPacks: 5, Screening: phyapi.ScreeningPassed, Lines: []phyapi.ReceiptLine{line(1, 2, 3, ""), line(2, 2, 3, ""), line(3, 1, 5, "")},
			Screenings: []phyapi.Screening{screening(1, "FAILED", 6), screening(2, phyapi.ScreeningPassed, 7)}},
		{LotID: "L-2", HeldPacks: 1, Screening: "FAILED", Lines: []phyapi.ReceiptLine{line(1, 1, 5, "L-1"), line(2, 1, 8, "L-9")},
			Screenings: []phyapi.Screening{screening(1, "FAILED", 9)}},
	}
	sameFacts(t, "two lots", lotFacts(lots, 6), `RECEIVED ACTUAL @3 2/6 "" <lot L-1 line 1> [lot L-1 line 1]
RECEIVED ACTUAL @3 2/6 "" <lot L-1 line 2> [lot L-1 line 2]
RECEIVED ACTUAL @5 1/6 "" <lot L-1 line 3> [lot L-1 line 3]
RECEIVED ACTUAL @8 1/6 "" <lot L-2 line 2> [lot L-2 line 2]
SCREENED ACTUAL @7 5/6 "" <lot L-1> [lot L-1 screening 2 PASSED]
`)
	// planned 10, received 8 in one lot, 4 of them transferred out to a split shipment, the plan now 6: 4 of 6 received
	split := []phyapi.CargoLot{{LotID: "L-1", HeldPacks: 4, Screening: phyapi.ScreeningPassed, Lines: []phyapi.ReceiptLine{line(1, 5, 3, ""), line(2, 3, 4, "")},
		Screenings: []phyapi.Screening{screening(1, phyapi.ScreeningPassed, 7)}}}
	sameFacts(t, "4 of 8 transferred out", lotFacts(split, 6), `RECEIVED ACTUAL @3 4/6 "" <lot L-1 line 1> [lot L-1 line 1]
SCREENED ACTUAL @7 4/6 "" <lot L-1> [lot L-1 screening 1 PASSED]
`)
	// no planned pieces (a cancelled plan): a receipt says the milestone whole; the screening is of what the lots hold
	sameFacts(t, "no planned pieces", lotFacts(lots[:1], 0), `RECEIVED ACTUAL @3 0/0 "" <> [lot L-1 line 1]
RECEIVED ACTUAL @3 0/0 "" <> [lot L-1 line 2]
RECEIVED ACTUAL @5 0/0 "" <> [lot L-1 line 3]
SCREENED ACTUAL @7 5/5 "" <lot L-1> [lot L-1 screening 2 PASSED]
`)
}

// A membership: attached to C-1, refreshed there (one interval), transferred to C-2, where it is now.
func TestAShipmentsIntervalsInItsConsolidations(t *testing.T) {
	entry := func(no int, consolidation, start string, from int, end string, until int) phyapi.MembershipEntry {
		e := phyapi.MembershipEntry{EntryNo: no, ConsolidationID: consolidation, Start: start, AttachedAt: evtHour(from), EnteredAt: evtHour(from), End: end}
		if end != "" {
			e.EndedAt = evtHour(until)
		}
		return e
	}
	m := phyapi.ConsolMembership{Live: true, History: []phyapi.MembershipEntry{
		entry(1, "C-1", phyapi.EntryAttached, 5, phyapi.EntryRefreshed, 7), entry(2, "C-1", phyapi.EntryRefreshed, 7, phyapi.EntryTransferred, 12),
		entry(3, "C-2", phyapi.EntryTransferred, 12, phyapi.EntryRefreshed, 14), entry(4, "C-2", phyapi.EntryRefreshed, 14, "", 0)}}
	attachments, facts := membershipFacts(m)
	if len(attachments) != 2 || attachments[0] != (evtapi.Attachment{ConsolidationID: "C-1", From: evtHour(5), Until: evtHour(12)}) ||
		attachments[1] != (evtapi.Attachment{ConsolidationID: "C-2", From: evtHour(12)}) {
		t.Fatalf("the intervals: %+v", attachments)
	}
	sameFacts(t, "attached", facts, "ATTACHED ACTUAL @12 0/0 \"\" <> [membership entry 3 in C-2]\n")
	// detached: no longer attached; its interval stays
	m.Live, m.History = false, []phyapi.MembershipEntry{entry(1, "C-1", phyapi.EntryAttached, 5, phyapi.EntryDetached, 9)}
	if attachments, facts = membershipFacts(m); len(attachments) != 1 || !attachments[0].Until.Equal(evtHour(9)) || len(facts) != 0 {
		t.Fatalf("detached: %+v %+v", attachments, facts)
	}
	// attached to the same consolidation again after a detachment: two intervals
	m.Live, m.History = true, []phyapi.MembershipEntry{entry(1, "C-1", phyapi.EntryAttached, 5, phyapi.EntryDetached, 9), entry(2, "C-1", phyapi.EntryAttached, 11, "", 0)}
	if attachments, facts = membershipFacts(m); len(attachments) != 2 || !attachments[1].From.Equal(evtHour(11)) || len(facts) != 1 || !facts[0].At.Equal(evtHour(11)) {
		t.Fatalf("attached again: %+v %+v", attachments, facts)
	}
}

// A house with 6 pieces on two tenders of C-1: 4 flew on MU587 and 2 on MU589, as PHY attributes them, each count the
// part of its tender on its flight; a cancelled load and a load all of whose pieces were taken back say nothing. Its
// pieces are of its planned pieces, or of what PHY holds of it when that is more (the owner's twenty-seventh decision,
// 3): planned 6, received 5, all 5 flown is 5 of 6.
func TestAHousesOwnDepartureAndArrival(t *testing.T) {
	e := phyapi.PhysicalLoadEvidence{ReceivedPacks: 6, Tenders: []phyapi.TenderEvidence{
		{ExecutionID: "X-1", ConsolidationID: "C-1", State: phyapi.ExecutionClosed, Lines: loadLines("SH-A", 3),
			Flights:         []phyapi.FlightPieces{{Transport: "MU587", Departed: 3, Arrived: 3}},
			CarrierEvidence: []phyapi.CarrierEvidence{carrier(1, phyapi.CarrierDeparted, "", "MU587", 3, 20), carrier(2, phyapi.CarrierArrived, "", "MU587", 3, 34)}},
		{ExecutionID: "X-2", ConsolidationID: "C-1", State: phyapi.ExecutionClosed, Lines: loadLines("SH-A", 3),
			Flights: []phyapi.FlightPieces{{Transport: "MU587", Departed: 1}, {Transport: "MU589", Departed: 2}},
			CarrierEvidence: []phyapi.CarrierEvidence{carrier(1, phyapi.CarrierDeparted, "", "MU587", 1, 21), carrier(2, phyapi.CarrierOffloaded, "", "MU587", 2, 21),
				carrier(3, phyapi.CarrierDeparted, "", "MU589", 2, 44)}},
		{ExecutionID: "X-3", ConsolidationID: "C-0", State: phyapi.ExecutionCancelled, Lines: loadLines("SH-A", 3), Flights: []phyapi.FlightPieces{{Transport: "MU001", Departed: 3}}},
		{ExecutionID: "X-4", ConsolidationID: "C-9", State: phyapi.ExecutionClosed, Lines: loadLines("SH-A", 0)},
	}}
	house := houseOnLoads("SH-A", e, 6)
	sameFacts(t, "the house's flights", house.factsOf("C-1", consolidationRead{}), `DEPARTED ACTUAL @20 3/6 "MU587" <execution X-1> [execution X-1 on MU587]
ARRIVED ACTUAL @34 3/6 "MU587" <execution X-1> [execution X-1 on MU587]
DEPARTED ACTUAL @21 1/6 "MU587" <execution X-2> [execution X-2 on MU587]
DEPARTED ACTUAL @44 2/6 "MU589" <execution X-2> [execution X-2 on MU589]
`)
	if fmt.Sprint(house.pieces) != "map[C-1:map[execution X-1:3 execution X-2:3]]" || house.total != 6 || len(house.factsOf("C-0", consolidationRead{})) != 0 {
		t.Errorf("the loads it has pieces on: %v of %d", house.pieces, house.total)
	}
	for name, c := range map[string]struct{ planned, received, want int64 }{"planned 6, 5 received": {6, 5, 6}, "planned 4, 6 received": {4, 6, 6},
		"nothing in its lots": {2, 0, 6}, "nothing planned": {0, 0, 6}} {
		e.ReceivedPacks = c.received
		if got := houseOnLoads("SH-A", e, c.planned).total; got != c.want {
			t.Errorf("%s: of %d, want %d", name, got, c.want)
		}
	}
	e.Tenders = nil
	if house = houseOnLoads("SH-A", e, 6); house.total != 6 || len(house.pieces) != 0 {
		t.Errorf("PHY holds nothing of it: of the planned pieces: %+v", house)
	}
}

// A consolidation's loads, each fact its load's part: a build-up is built up by its completion in force and handed
// over unless taken back; a tender by its close; the carrier's reports by flight, the most the master's state, or the
// houses' own added up when they state more; a cancelled execution says nothing. The pieces are of the planned pieces
// of the houses in the consolidation: a house of 18 still in the warehouse keeps the consolidation partly achieved.
func TestAConsolidationsLoads(t *testing.T) {
	completion := &phyapi.BuildUpCompletion{No: 2, At: evtHour(10), EnteredAt: evtHour(10)}
	air := []phyapi.LoadExecution{
		{ExecutionID: "U-1", Kind: phyapi.ExecutionBuildUp, State: phyapi.ExecutionClosed, Lines: append(loadLines("SH-A", 4), loadLines("SH-B", 2)...),
			BuildUp: &phyapi.BuildUp{Completion: completion, HandOvers: []phyapi.ULDHandOver{{CompletionNo: 1, At: evtHour(8)}, {CompletionNo: 2, At: evtHour(12), EnteredAt: evtHour(12)}},
				TakeBacks: []phyapi.ULDTakeBack{{CompletionNo: 1, At: evtHour(9)}}},
			CarrierEvidence: []phyapi.CarrierEvidence{carrier(1, phyapi.CarrierAccepted, "", "MU587", 6, 14), carrier(2, phyapi.CarrierDeparted, "", "MU587", 4, 20),
				carrier(3, phyapi.CarrierDeparted, "", "MU587", 6, 22), carrier(4, phyapi.CarrierOffloaded, "", "MU587", 1, 20)}},
		{ExecutionID: "U-2", Kind: phyapi.ExecutionBuildUp, State: phyapi.ExecutionClosed, Lines: append(loadLines("SH-A", 2), loadLines("SH-C", 3)...),
			BuildUp: &phyapi.BuildUp{Completion: &phyapi.BuildUpCompletion{No: 1, At: evtHour(11)}, HandOvers: []phyapi.ULDHandOver{{CompletionNo: 1, At: evtHour(12)}},
				TakeBacks: []phyapi.ULDTakeBack{{CompletionNo: 1, At: evtHour(13)}}},
			CarrierEvidence: []phyapi.CarrierEvidence{carrier(1, phyapi.CarrierAccepted, "SH-A", "MU587", 2, 15), carrier(2, phyapi.CarrierDeparted, "SH-A", "MU587", 2, 21),
				carrier(3, phyapi.CarrierDeparted, "SH-C", "MU587", 1, 21), carrier(4, phyapi.CarrierDeparted, "", "MU587", 2, 21)}},
		{ExecutionID: "T-1", Kind: phyapi.ExecutionTender, State: phyapi.ExecutionClosed, Lines: loadLines("SH-D", 1), ClosedAt: evtHour(13),
			CloseEvidence: phyapi.Evidence{Reference: "RCPT-7", OccurredAt: evtHour(12)}},
		{ExecutionID: "T-2", Kind: phyapi.ExecutionTender, State: phyapi.ExecutionCancelled, Lines: loadLines("SH-D", 9), ClosedAt: evtHour(1)},
		{ExecutionID: "T-3", Kind: phyapi.ExecutionTender, State: phyapi.ExecutionLoading, Lines: loadLines("SH-A", 2)},
	}
	c := consolidationRead{planned: 32, loads: loadsOf(air, nil, nil)} // 14 on loads, and a house of 18 not loaded
	sameFacts(t, "an air consolidation's loads", c.facts(), `ACCEPTED ACTUAL @14 6/32 "MU587" <execution U-1> [execution U-1 carrier evidence 1]
DEPARTED ACTUAL @20 6/32 "MU587" <execution U-1> [execution U-1 carrier evidence 2, 3]
BUILT_UP ACTUAL @10 6/32 "" <execution U-1> [execution U-1 completion 2]
HANDED_OVER ACTUAL @12 6/32 "" <execution U-1> [execution U-1 hand-over of completion 2]
ACCEPTED ACTUAL @15 2/32 "MU587" <execution U-2> [execution U-2 carrier evidence 1]
DEPARTED ACTUAL @21 3/32 "MU587" <execution U-2> [execution U-2 carrier evidence 2, 3, 4]
BUILT_UP ACTUAL @11 5/32 "" <execution U-2> [execution U-2 completion 1]
BUILT_UP ACTUAL @13 1/32 "" <execution T-1> [execution T-1 closed]
HANDED_OVER ACTUAL @12 1/32 "" <execution T-1> [execution T-1 tendered RCPT-7]
`)
	c.planned = 9 // fewer planned than on the loads: of the 14 live pieces
	if got := c.facts(); got[0].TotalPieces != 14 {
		t.Errorf("the pieces are of the live pieces when those are more: %+v", got[0])
	}
	if got := (consolidationRead{loads: loadsOf(nil, nil, nil)}).facts(); len(got) != 0 {
		t.Errorf("no executions: %+v", got)
	}
	// SH-A, of 12 planned pieces, with 4 on U-1, 2 on U-2 and 2 on T-3: built up, handed over and accepted with U-1,
	// whose facts cover it whole; built up with U-2, and accepted there by the airline's report that names it (2 of
	// U-2's 5); nothing of T-3 yet. PHY's count of its flights is not taken from the loads.
	a := onLoads{shipment: "SH-A", pieces: map[string]map[string]int64{"C-1": {"execution U-1": 4, "execution U-2": 2, "execution T-3": 2}}, total: 12}
	sameFacts(t, "SH-A on U-1, U-2 and T-3", a.factsOf("C-1", c), `ACCEPTED ACTUAL @14 4/12 "MU587" <execution U-1> [execution U-1 carrier evidence 1]
BUILT_UP ACTUAL @10 4/12 "" <execution U-1> [execution U-1 completion 2]
HANDED_OVER ACTUAL @12 4/12 "" <execution U-1> [execution U-1 hand-over of completion 2]
ACCEPTED ACTUAL @15 2/12 "MU587" <execution U-2> [execution U-2 carrier evidence 1]
BUILT_UP ACTUAL @11 2/12 "" <execution U-2> [execution U-2 completion 1]
`)
	// SH-C on U-2, which no report of an acceptance names: nobody says whose the 2 accepted are
	sh := onLoads{shipment: "SH-C", pieces: map[string]map[string]int64{"C-1": {"execution U-2": 3}}, total: 3}
	sameFacts(t, "SH-C on U-2", sh.factsOf("C-1", c), "BUILT_UP ACTUAL @11 3/3 \"\" <execution U-2> [execution U-2 completion 1]\n")
}

// A transit (the owner's twenty-seventh decision, 2, for now): KE1 from Shanghai to Seoul, KE2 on to New York. A
// departure counts on the first leg and an arrival on the last, so the same pieces are not counted twice and the
// transit point is not the destination. A flight that is none of the booking's legs counts for both.
func TestATransitCountsTheFirstDepartureAndTheLastArrival(t *testing.T) {
	booking := bookapi.CarrierBooking{BookingID: "BK-1", Capacity: bookapi.CapacityVersion{Version: 1, Lines: []bookapi.CapacityLineView{{Line: 1,
		Legs: []bookapi.CapacityLeg{{Flight: "KE1"}, {Flight: "KE2"}}}}}}
	on := legsOf([]bookapi.CarrierBooking{booking})
	for _, c := range []struct {
		code, transport string
		want            bool
	}{{evtapi.Departed, "KE1/01DEC", true}, {evtapi.Departed, "KE2/02DEC", false}, {evtapi.Arrived, "KE1/01DEC", false}, {evtapi.Arrived, "ke2", true},
		{evtapi.Departed, "KE10/01DEC", true}, {evtapi.Arrived, "KE10/01DEC", true}, {evtapi.Manifested, "KE2", false}, {evtapi.Accepted, "KE1", true}} {
		if got := on.counts(c.code, c.transport); got != c.want {
			t.Errorf("%s on %s counts: %v", c.code, c.transport, got)
		}
	}
	sea := legsOf([]bookapi.CarrierBooking{{Capacity: bookapi.CapacityVersion{Lines: []bookapi.CapacityLineView{{Legs: []bookapi.CapacityLeg{
		{Vessel: "EVER GIVEN", Voyage: "012E"}, {Vessel: "EVER GLORY", Voyage: "044W"}}}}}}})
	if !sea.counts(evtapi.Departed, "EVER GIVEN/012E") || sea.counts(evtapi.Arrived, "ever given 012e") || !sea.counts(evtapi.Arrived, "EVER GLORY 044W") ||
		sea.counts(evtapi.LoadedOnBoard, "EVER GLORY 044W") {
		t.Error("a transhipment: on board and departed on the first vessel, arrived on the second")
	}
	if !(legs{}).counts(evtapi.Arrived, "MU587") || !legsOf([]bookapi.CarrierBooking{{Capacity: bookapi.CapacityVersion{Lines: []bookapi.CapacityLineView{{
		Legs: []bookapi.CapacityLeg{{Flight: "MU587"}}}}}}}).counts(evtapi.Arrived, "MU587/01DEC") {
		t.Error("no booking, or one leg: every report counts")
	}
	x := phyapi.LoadExecution{ExecutionID: "T-1", Kind: phyapi.ExecutionTender, State: phyapi.ExecutionClosed, Lines: loadLines("SH-A", 6), ClosedAt: evtHour(10),
		CarrierEvidence: []phyapi.CarrierEvidence{carrier(1, phyapi.CarrierDeparted, "", "KE1/01DEC", 6, 20), carrier(2, phyapi.CarrierArrived, "", "KE1/01DEC", 6, 23),
			carrier(3, phyapi.CarrierDeparted, "", "KE2/02DEC", 6, 30), carrier(4, phyapi.CarrierArrived, "", "KE2/02DEC", 6, 44)}}
	ground := phyapi.LoadExecution{ExecutionID: "T-2", Kind: phyapi.ExecutionTender, State: phyapi.ExecutionLoading, Lines: loadLines("SH-B", 12)}
	c := consolidationRead{planned: 18, bookings: []bookapi.CarrierBooking{booking}, loads: loadsOf([]phyapi.LoadExecution{x, ground}, nil, on)}
	sameFacts(t, "6 of 18 flew both legs", onlyCodes(c.facts(), evtapi.Departed, evtapi.Arrived), `DEPARTED ACTUAL @20 6/18 "KE1/01DEC" <execution T-1> [execution T-1 carrier evidence 1]
ARRIVED ACTUAL @44 6/18 "KE2/02DEC" <execution T-1> [execution T-1 carrier evidence 4]
`)
	// PHY counts a house's pieces departed and arrived once, on the first flight that reports them: in a transit the
	// house's departure and arrival follow its load's facts, on the leg that counts
	house := houseOnLoads("SH-A", phyapi.PhysicalLoadEvidence{ReceivedPacks: 6, Tenders: []phyapi.TenderEvidence{{ExecutionID: "T-1", ConsolidationID: "C-1",
		State: phyapi.ExecutionClosed, Lines: loadLines("SH-A", 6), CarrierEvidence: x.CarrierEvidence,
		Flights: []phyapi.FlightPieces{{Transport: "KE1/01DEC", Departed: 6, Arrived: 6}}}}}, 6)
	sameFacts(t, "the house on both legs", onlyCodes(house.factsOf("C-1", c), evtapi.Departed, evtapi.Arrived), `DEPARTED ACTUAL @20 6/6 "KE1/01DEC" <execution T-1> [execution T-1 on KE1/01DEC]
ARRIVED ACTUAL @44 6/6 "KE2/02DEC" <execution T-1> [execution T-1 carrier evidence 4]
`)
	// before the last leg's arrival is reported the house has not arrived, although PHY counts it arrived at the transit point
	early := x
	early.CarrierEvidence = x.CarrierEvidence[:3]
	before := consolidationRead{planned: 18, bookings: []bookapi.CarrierBooking{booking}, loads: loadsOf([]phyapi.LoadExecution{early, ground}, nil, on)}
	if got := onlyCodes(house.factsOf("C-1", before), evtapi.Arrived); len(got) != 0 {
		t.Errorf("arrived at the transit point only: %s", saidFacts(got))
	}
	// a tender of SH-1 (6) and SH-2 (6) in the same transit that does not fly whole: 10 on the first day's KE1 (2 of
	// SH-1's offloaded), 2 on the next day's; they arrive on KE2 10 and then 2, and no arrival at the transit point is
	// reported. PHY's own count of each house on each flight stands (as PHY attributes it, by the reviewer's probe).
	split := phyapi.LoadExecution{ExecutionID: "X-1", Kind: phyapi.ExecutionTender, State: phyapi.ExecutionClosed, ClosedAt: evtHour(10),
		Lines: append(loadLines("SH-1", 6), loadLines("SH-2", 6)...),
		CarrierEvidence: []phyapi.CarrierEvidence{carrier(1, phyapi.CarrierDeparted, "", "KE1/02DEC", 10, 20), carrier(2, phyapi.CarrierOffloaded, "SH-1", "KE1/02DEC", 2, 20),
			carrier(3, phyapi.CarrierDeparted, "", "KE1/03DEC", 2, 44), carrier(4, phyapi.CarrierArrived, "", "KE2/03DEC", 10, 50), carrier(5, phyapi.CarrierArrived, "", "KE2/04DEC", 2, 70)}}
	sc := consolidationRead{planned: 12, bookings: []bookapi.CarrierBooking{booking}, loads: loadsOf([]phyapi.LoadExecution{split}, nil, on)}
	sameFacts(t, "a split tender in a transit", onlyCodes(sc.facts(), evtapi.Departed, evtapi.Arrived), `DEPARTED ACTUAL @20 10/12 "KE1/02DEC" <execution X-1> [execution X-1 carrier evidence 1]
DEPARTED ACTUAL @44 2/12 "KE1/03DEC" <execution X-1> [execution X-1 carrier evidence 3]
ARRIVED ACTUAL @50 10/12 "KE2/03DEC" <execution X-1> [execution X-1 carrier evidence 4]
ARRIVED ACTUAL @70 2/12 "KE2/04DEC" <execution X-1> [execution X-1 carrier evidence 5]
`)
	sh1 := houseOnLoads("SH-1", phyapi.PhysicalLoadEvidence{ReceivedPacks: 6, Tenders: []phyapi.TenderEvidence{{ExecutionID: "X-1", ConsolidationID: "C-1",
		State: phyapi.ExecutionClosed, Lines: loadLines("SH-1", 6), CarrierEvidence: split.CarrierEvidence, Flights: []phyapi.FlightPieces{
			{Transport: "KE1/02DEC", Departed: 4, Offloaded: 2}, {Transport: "KE1/03DEC", Departed: 2}, {Transport: "KE2/04DEC", Arrived: 6}}}}}, 6)
	sameFacts(t, "SH-1 of the split tender", onlyCodes(sh1.factsOf("C-1", sc), evtapi.Departed, evtapi.Arrived), `DEPARTED ACTUAL @20 4/6 "KE1/02DEC" <execution X-1> [execution X-1 on KE1/02DEC]
DEPARTED ACTUAL @44 2/6 "KE1/03DEC" <execution X-1> [execution X-1 on KE1/03DEC]
ARRIVED ACTUAL @70 6/6 "KE2/04DEC" <execution X-1> [execution X-1 on KE2/04DEC]
`)
	// the same tender when the first 10 are reported arrived at the transit point and all 12 arrive at the destination
	// in one report: PHY puts SH-1's 4 on the first leg and its other 2 on the last; the 4 follow the load, on the same
	// flight as the 2, and the two are one count (PHY's attribution as the reviewer's probe printed it)
	joined := split
	joined.CarrierEvidence = []phyapi.CarrierEvidence{carrier(1, phyapi.CarrierDeparted, "", "KE1/02DEC", 10, 20), carrier(2, phyapi.CarrierOffloaded, "SH-1", "KE1/02DEC", 2, 20),
		carrier(3, phyapi.CarrierArrived, "", "KE1/02DEC", 10, 23), carrier(4, phyapi.CarrierDeparted, "", "KE1/03DEC", 2, 44), carrier(5, phyapi.CarrierArrived, "", "KE2/03DEC", 12, 60)}
	jc := consolidationRead{planned: 12, bookings: []bookapi.CarrierBooking{booking}, loads: loadsOf([]phyapi.LoadExecution{joined}, nil, on)}
	sh1 = houseOnLoads("SH-1", phyapi.PhysicalLoadEvidence{ReceivedPacks: 6, Tenders: []phyapi.TenderEvidence{{ExecutionID: "X-1", ConsolidationID: "C-1",
		State: phyapi.ExecutionClosed, Lines: loadLines("SH-1", 6), CarrierEvidence: joined.CarrierEvidence, Flights: []phyapi.FlightPieces{
			{Transport: "KE1/02DEC", Departed: 4, Arrived: 4, Offloaded: 2}, {Transport: "KE1/03DEC", Departed: 2}, {Transport: "KE2/03DEC", Arrived: 2}}}}}, 6)
	sameFacts(t, "SH-1, 4 by the load and 2 by PHY on one flight", onlyCodes(sh1.factsOf("C-1", jc), evtapi.Arrived),
		"ARRIVED ACTUAL @60 6/6 \"KE2/03DEC\" <execution X-1> [execution X-1 on KE2/03DEC; execution X-1 carrier evidence 5]\n")
	// the same reports with no booking that names the legs: every report counts, but the load is there once for each
	// milestone, by the earliest report (the transit point's arrival; the per-leg version will carry the place)
	unbooked := consolidationRead{planned: 18, loads: loadsOf([]phyapi.LoadExecution{x, ground}, nil, nil)}
	sameFacts(t, "no booking", onlyCodes(unbooked.facts(), evtapi.Departed, evtapi.Arrived), `DEPARTED ACTUAL @20 6/18 "KE1/01DEC" <execution T-1> [execution T-1 carrier evidence 1]
ARRIVED ACTUAL @23 6/18 "KE1/01DEC" <execution T-1> [execution T-1 carrier evidence 2]
`)
	if !onLeg("MU0587/01DEC", "MU587") || !onLeg("mu587", "MU0587") || onLeg("MU5870", "MU587") || onLeg("MU58", "MU587") {
		t.Error("a flight number with or without its leading zero is one flight; another number is another")
	}
}

// A booking confirmed at hour 2 on MU587, changed at hour 9 to MU589: confirmed at hour 2; planned by the first
// capacity version, estimated by the one in force; its MAWB number assigned when the carrier first stated it.
func TestABookingsMilestones(t *testing.T) {
	version := func(no int, flight string, etd, recorded int) bookapi.CapacityVersion {
		return bookapi.CapacityVersion{Version: no, ConfirmedAt: evtHour(recorded), RecordedAt: evtHour(recorded), Lines: []bookapi.CapacityLineView{{Line: 1,
			Legs: []bookapi.CapacityLeg{{Flight: flight, ETD: evtHour(etd), ETA: evtHour(etd + 3), Loading: bookapi.ResolvedLocation{Code: kernel.LocationCode{Code: "CNSHA"}}},
				{Flight: flight + "A", ETD: evtHour(etd + 5), ETA: evtHour(etd + 14), Discharge: bookapi.ResolvedLocation{Code: kernel.LocationCode{Code: "USNYC"}}}}}}}
	}
	b := bookapi.CarrierBooking{BookingID: "BK-1", MAWBNumber: "781-12345675", CapacityHistory: []bookapi.CapacityVersion{version(1, "MU587", 24, 2), version(2, "MU589", 48, 9)},
		References: []bookapi.StatedReference{{Type: "CARRIER_BOOKING", Value: "781-12345675", StatedAt: evtHour(1)},
			{Type: bookapi.ReferenceMAWBNumber, Value: "781-12345675", StatedAt: evtHour(2), RecordedAt: evtHour(3)},
			{Type: bookapi.ReferenceMAWBNumber, Value: "781-00000011", StatedAt: evtHour(1)}}}
	b.Capacity = b.CapacityHistory[1]
	sameFacts(t, "a booking", bookingFacts([]bookapi.CarrierBooking{b, {BookingID: "BK-2"}}), `BOOKING_CONFIRMED ACTUAL @2 0/0 "" <> [booking BK-1 capacity 1]
DEPARTED PLANNED @24 0/0 "MU587" <> [booking BK-1 capacity 1 line 1 ETD]
ARRIVED PLANNED @38 0/0 "MU587A" <> [booking BK-1 capacity 1 line 1 ETA]
DEPARTED ESTIMATED @48 0/0 "MU589" <> [booking BK-1 capacity 2 line 1 ETD]
ARRIVED ESTIMATED @62 0/0 "MU589A" <> [booking BK-1 capacity 2 line 1 ETA]
MASTER_NUMBER_ASSIGNED ACTUAL @2 0/0 "" <> [booking BK-1 MAWB 781-12345675]
`)
}

// A sea consolidation of two boxes: unit 1 (18 pieces, stuffing S-1, container MSKU1111111) and unit 2 (12 pieces,
// S-2, MSKU2222222). What SEA holds of a container is of its unit: both have their VGM; the first was gated in, taken
// out and gated in again, the second gated in and taken out; the line reports the first on board and departed by its
// number, and the second rolled. The consolidation has departed 18 of 30; a house in the first box has departed, one
// in the second has not. The empty pick-up is the consolidation's once both boxes have it, and the master bill in
// force is read as it stands.
func TestASeaConsolidationsBoxes(t *testing.T) {
	event := func(no int, kind string, h int) seaapi.ContainerEvent {
		return seaapi.ContainerEvent{EventNo: no, Kind: kind, HappenedAt: evtHour(h), RecordedAt: evtHour(h + 1)}
	}
	stuffing := func(id string, unit int, live int64) phyapi.LoadExecution {
		return phyapi.LoadExecution{ExecutionID: id, Kind: phyapi.ExecutionStuffing, State: phyapi.ExecutionClosed, LoadUnitNo: unit, ClosedAt: evtHour(30),
			Lines: loadLines("SH-"+id, live), CloseEvidence: phyapi.Evidence{Reference: "SL-" + id, OccurredAt: evtHour(29)}}
	}
	executions := []phyapi.LoadExecution{stuffing("S-1", 1, 18), stuffing("S-2", 2, 12), {ExecutionID: "S-0", State: phyapi.ExecutionCancelled, LoadUnitNo: 1,
		Lines: loadLines("SH-X", 9)}}
	one := seaapi.ContainerVisit{ContainerNumber: "MSKU1111111", LoadUnitNo: 1, Events: []seaapi.ContainerEvent{event(6, seaapi.EventLoaded, 49), event(5, seaapi.EventGateIn, 46),
		event(4, seaapi.EventGateOut, 43), event(3, seaapi.EventGateIn, 40), event(2, seaapi.EventEmptyPickedUp, 12), event(1, seaapi.EventEmptyPickedUp, 10)},
		Assertions: []seaapi.VgmAssertion{{Version: 2, SubmittedAt: evtHour(36)}, {Version: 1, SubmittedAt: evtHour(33)}}}
	two := seaapi.ContainerVisit{ContainerNumber: "MSKU2222222", LoadUnitNo: 2, Events: []seaapi.ContainerEvent{event(2, seaapi.EventGateOut, 44), event(1, seaapi.EventGateIn, 41)},
		Assertions: []seaapi.VgmAssertion{{Version: 1, SubmittedAt: evtHour(37)}}}
	m := seaapi.OceanMovement{MovementID: "OM-1", Containers: []seaapi.ContainerVisit{one, two},
		Houses: []seaapi.House{{ShipmentID: "SH-S-2", HBL: "HBL-B", Containers: []seaapi.HouseContainer{{ContainerNumber: "MSKU2222222", LoadUnitNo: 2}}}},
		CarrierFacts: []seaapi.OceanCarrierFact{{FactNo: 1, Kind: seaapi.CarrierLoaded, ContainerNumber: "MSKU1111111", Vessel: "EVER GIVEN", Voyage: "012E", OccurredAt: evtHour(50)},
			{FactNo: 2, Kind: seaapi.CarrierRolled, ContainerNumber: "MSKU2222222", OccurredAt: evtHour(50)},
			{FactNo: 3, Kind: seaapi.CarrierDeparted, ContainerNumber: "MSKU1111111", Vessel: "EVER GIVEN", Voyage: "012E", OccurredAt: evtHour(55)}},
		MasterBills: []seaapi.MasterBill{{BillNo: 2, Number: "MB-1", Status: seaapi.MasterBillCurrent, RecordedAt: evtHour(45)}, {BillNo: 1, Number: "MB-0", Status: "SUPERSEDED", RecordedAt: evtHour(44)}}}
	movements := []seaapi.OceanMovement{m}
	read := func() consolidationRead {
		return consolidationRead{planned: 30, loads: loadsOf(executions, movements, nil), movements: movements}
	}
	sameFacts(t, "the consolidation's boxes", read().facts(), `STUFFED ACTUAL @30 18/30 "" <unit 1> [execution S-1 closed]
SEALED ACTUAL @29 18/30 "" <unit 1> [execution S-1 seal SL-S-1]
LOADED_ON_BOARD ACTUAL @49 18/30 "EVER GIVEN 012E" <unit 1> [container MSKU1111111 event 6 LOADED_ON_BOARD; movement OM-1 carrier fact 1 LOADED_ON_BOARD MSKU1111111]
GATED_IN ACTUAL @46 18/30 "" <unit 1> [container MSKU1111111 event 5 GATE_IN_TERMINAL]
VGM_SUBMITTED ACTUAL @36 18/30 "" <unit 1> [container MSKU1111111 VGM version 2]
DEPARTED ACTUAL @55 18/30 "EVER GIVEN 012E" <unit 1> [movement OM-1 carrier fact 3 DEPARTED MSKU1111111]
STUFFED ACTUAL @30 12/30 "" <unit 2> [execution S-2 closed]
SEALED ACTUAL @29 12/30 "" <unit 2> [execution S-2 seal SL-S-2]
VGM_SUBMITTED ACTUAL @37 12/30 "" <unit 2> [container MSKU2222222 VGM version 1]
`)
	sameFacts(t, "not of one box", oceanFacts(movements), "MASTER_NUMBER_ASSIGNED ACTUAL @45 0/0 \"\" <> [movement OM-1 master bill MB-1]\n")
	a := onLoads{shipment: "SH-S-1", pieces: map[string]map[string]int64{"C-1": {"unit 1": 6}}, total: 6}
	b := onLoads{shipment: "SH-S-2", pieces: map[string]map[string]int64{"C-1": {"unit 2": 6}}, total: 6}
	sameFacts(t, "a house in the first box", onlyCodes(a.factsOf("C-1", read()), evtapi.GatedIn, evtapi.LoadedOnBoard, evtapi.Departed),
		`LOADED_ON_BOARD ACTUAL @49 6/6 "EVER GIVEN 012E" <unit 1> [container MSKU1111111 event 6 LOADED_ON_BOARD; movement OM-1 carrier fact 1 LOADED_ON_BOARD MSKU1111111]
GATED_IN ACTUAL @46 6/6 "" <unit 1> [container MSKU1111111 event 5 GATE_IN_TERMINAL]
DEPARTED ACTUAL @55 6/6 "EVER GIVEN 012E" <unit 1> [movement OM-1 carrier fact 3 DEPARTED MSKU1111111]
`)
	sameFacts(t, "a house in the box that was rolled", b.factsOf("C-1", read()), `STUFFED ACTUAL @30 6/6 "" <unit 2> [execution S-2 closed]
SEALED ACTUAL @29 6/6 "" <unit 2> [execution S-2 seal SL-S-2]
VGM_SUBMITTED ACTUAL @37 6/6 "" <unit 2> [container MSKU2222222 VGM version 1]
`)
	// an operator released the carrier's report, the box not loaded (V2.202), and the terminal reported no loading: none
	released := m
	released.Containers, released.CarrierFacts = append([]seaapi.ContainerVisit(nil), m.Containers...), append([]seaapi.OceanCarrierFact(nil), m.CarrierFacts...)
	released.Containers[0].Events, released.CarrierFacts[0].Released = one.Events[1:], true
	loaded := func() []evtapi.Fact {
		movements := []seaapi.OceanMovement{released}
		return onlyCodes(consolidationRead{planned: 30, loads: loadsOf(executions, movements, nil), movements: movements}.facts(), evtapi.LoadedOnBoard)
	}
	if got := loaded(); len(got) != 0 {
		t.Errorf("a released report of a loading: %s", saidFacts(got))
	}
	released.CarrierFacts[0].Released = false
	if got := loaded(); len(got) != 1 {
		t.Errorf("the same report, not released: %s", saidFacts(got))
	}
	// the second box picked up too; the line reports the discharge by the master bill (both boxes) and, by the bill of
	// the house in the second box, a departure (that box)
	movements[0].Containers[1].Events = append(movements[0].Containers[1].Events, event(3, seaapi.EventEmptyPickedUp, 11))
	movements[0].CarrierFacts = []seaapi.OceanCarrierFact{{FactNo: 4, Kind: seaapi.CarrierDischarged, BillNumber: "mb-1", Vessel: "EVER GIVEN", Voyage: "012E", OccurredAt: evtHour(400)},
		{FactNo: 5, Kind: seaapi.CarrierDeparted, BillNumber: "HBL-B", Vessel: "EVER GLORY", Voyage: "044W", OccurredAt: evtHour(200)}}
	sameFacts(t, "both picked up", oceanFacts(movements), `MASTER_NUMBER_ASSIGNED ACTUAL @45 0/0 "" <> [movement OM-1 master bill MB-1]
EMPTY_PICKED_UP ACTUAL @10 0/0 "" <> [container MSKU1111111 event 1 EMPTY_PICKED_UP]
EMPTY_PICKED_UP ACTUAL @11 0/0 "" <> [container MSKU2222222 event 3 EMPTY_PICKED_UP]
`)
	sameFacts(t, "a house in the second box, later", onlyCodes(b.factsOf("C-1", read()), evtapi.Departed, evtapi.Arrived),
		`ARRIVED ACTUAL @400 6/6 "EVER GIVEN 012E" <unit 2> [movement OM-1 carrier fact 4 DISCHARGED mb-1]
DEPARTED ACTUAL @200 6/6 "EVER GLORY 044W" <unit 2> [movement OM-1 carrier fact 5 DEPARTED HBL-B]
`)
	// reports that name a box, or a house's bill, no longer in the movement (rolled to another since), or a bill that
	// is none of the movement's: of no load, not of the box that stayed
	movements[0].Containers, movements[0].Houses = movements[0].Containers[:1], nil
	movements[0].CarrierFacts = []seaapi.OceanCarrierFact{{FactNo: 6, Kind: seaapi.CarrierDeparted, ContainerNumber: "MSKU2222222", Vessel: "EVER GIVEN", Voyage: "012E", OccurredAt: evtHour(55)},
		{FactNo: 7, Kind: seaapi.CarrierDeparted, BillNumber: "HBL-B", Vessel: "EVER GIVEN", Voyage: "012E", OccurredAt: evtHour(55)},
		{FactNo: 8, Kind: seaapi.CarrierDeparted, BillNumber: "MB-9", Vessel: "EVER GIVEN", Voyage: "012E", OccurredAt: evtHour(55)}}
	if got := onlyCodes(read().facts(), evtapi.Departed); len(got) != 0 {
		t.Errorf("reports of a box that left the movement: %s", saidFacts(got))
	}
	// PHY reports the first box on board too, in its own words for the voyage, at another hour: one part, two sources
	executions[0].CarrierEvidence = []phyapi.CarrierEvidence{carrier(1, phyapi.CarrierLoadedOnBoard, "", "EVER GIVEN/012E", 18, 48)}
	movements[0].CarrierFacts = []seaapi.OceanCarrierFact{{FactNo: 1, Kind: seaapi.CarrierLoaded, ContainerNumber: "MSKU1111111", Vessel: "EVER GIVEN", Voyage: "012E", OccurredAt: evtHour(50)}}
	sameFacts(t, "PHY and SEA of one box on board", onlyCodes(read().facts(), evtapi.LoadedOnBoard),
		`LOADED_ON_BOARD ACTUAL @48 18/30 "EVER GIVEN/012E" <unit 1> [execution S-1 carrier evidence 1]
LOADED_ON_BOARD ACTUAL @49 18/30 "EVER GIVEN/012E" <unit 1> [container MSKU1111111 event 6 LOADED_ON_BOARD; movement OM-1 carrier fact 1 LOADED_ON_BOARD MSKU1111111]
`)
	// the first box reported by PHY on a feeder too, which the booking does not name: the box is there once
	executions[0].CarrierEvidence = []phyapi.CarrierEvidence{carrier(1, phyapi.CarrierDeparted, "", "FEEDER 7", 18, 52), carrier(2, phyapi.CarrierDeparted, "", "EVER GIVEN/012E", 18, 56)}
	movements[0].CarrierFacts = []seaapi.OceanCarrierFact{{FactNo: 3, Kind: seaapi.CarrierDeparted, ContainerNumber: "MSKU1111111", Vessel: "EVER GIVEN", Voyage: "012E", OccurredAt: evtHour(55)}}
	sameFacts(t, "one box on a feeder and on the vessel", onlyCodes(read().facts(), evtapi.Departed), `DEPARTED ACTUAL @52 18/30 "FEEDER 7" <unit 1> [execution S-1 carrier evidence 1]
DEPARTED ACTUAL @55 18/30 "EVER GIVEN/012E" <unit 1> [movement OM-1 carrier fact 3 DEPARTED MSKU1111111]
`)
	// a container PHY has no stuffing of, in a consolidation with no pieces known at all: gated in, without pieces
	sameFacts(t, "no stuffing", onlyCodes((consolidationRead{loads: loadsOf(nil, movements, nil)}).facts(), evtapi.GatedIn),
		"GATED_IN ACTUAL @46 0/0 \"\" <> [container MSKU1111111 event 5 GATE_IN_TERMINAL]\n")
	if got := onlyCodes((consolidationRead{planned: 30, loads: loadsOf(nil, movements, nil)}).facts(), evtapi.GatedIn); len(got) != 0 {
		t.Errorf("a container PHY has no stuffing of, beside planned pieces: %s", saidFacts(got))
	}
	if got := oceanFacts(nil); len(got) != 0 {
		t.Errorf("no movement: %+v", got)
	}
}

// A co-loader's consolidation (the owner's twenty-seventh decision, 1): the houses are tendered to the co-loader's
// CFS, and its movement has no containers. The tender is the hand-over; the co-loader's reports by its master bill
// are of every tender, one by a house's bill of the tender that house is on.
func TestACoLoadersTenders(t *testing.T) {
	tender := func(id, house string, live int64, h int) phyapi.LoadExecution {
		return phyapi.LoadExecution{ExecutionID: id, Kind: phyapi.ExecutionTender, State: phyapi.ExecutionClosed, Lines: loadLines(house, live), ClosedAt: evtHour(h),
			CloseEvidence: phyapi.Evidence{Reference: "CFS-" + id, OccurredAt: evtHour(h)}}
	}
	executions := []phyapi.LoadExecution{tender("T-1", "SH-A", 6, 20), tender("T-2", "SH-B", 4, 22)}
	m := seaapi.OceanMovement{MovementID: "OM-1", Houses: []seaapi.House{{ShipmentID: "SH-A", HBL: "HBL-A"}, {ShipmentID: "SH-B", HBL: "HBL-B"}},
		MasterBills: []seaapi.MasterBill{{Number: "COLOAD-1", Status: seaapi.MasterBillCurrent, RecordedAt: evtHour(30)}},
		CarrierFacts: []seaapi.OceanCarrierFact{{FactNo: 1, Kind: seaapi.CarrierLoaded, BillNumber: "COLOAD-1", Vessel: "EVER GIVEN", Voyage: "012E", OccurredAt: evtHour(50)},
			{FactNo: 2, Kind: seaapi.CarrierDeparted, BillNumber: "COLOAD-1", Vessel: "EVER GIVEN", Voyage: "012E", OccurredAt: evtHour(55)},
			{FactNo: 3, Kind: seaapi.CarrierDischarged, BillNumber: "HBL-A", Vessel: "EVER GIVEN", Voyage: "012E", OccurredAt: evtHour(400)}}}
	c := consolidationRead{coLoad: true, planned: 10, movements: []seaapi.OceanMovement{m}, loads: loadsOf(executions, []seaapi.OceanMovement{m}, nil)}
	sameFacts(t, "a co-load", onlyCodes(c.facts(), evtapi.HandedOver, evtapi.LoadedOnBoard, evtapi.Departed, evtapi.Arrived), `HANDED_OVER ACTUAL @20 6/10 "" <execution T-1> [execution T-1 tendered CFS-T-1]
LOADED_ON_BOARD ACTUAL @50 6/10 "EVER GIVEN 012E" <execution T-1> [movement OM-1 carrier fact 1 LOADED_ON_BOARD COLOAD-1]
DEPARTED ACTUAL @55 6/10 "EVER GIVEN 012E" <execution T-1> [movement OM-1 carrier fact 2 DEPARTED COLOAD-1]
ARRIVED ACTUAL @400 6/10 "EVER GIVEN 012E" <execution T-1> [movement OM-1 carrier fact 3 DISCHARGED HBL-A]
HANDED_OVER ACTUAL @22 4/10 "" <execution T-2> [execution T-2 tendered CFS-T-2]
LOADED_ON_BOARD ACTUAL @50 4/10 "EVER GIVEN 012E" <execution T-2> [movement OM-1 carrier fact 1 LOADED_ON_BOARD COLOAD-1]
DEPARTED ACTUAL @55 4/10 "EVER GIVEN 012E" <execution T-2> [movement OM-1 carrier fact 2 DEPARTED COLOAD-1]
`)
	b := onLoads{shipment: "SH-B", pieces: map[string]map[string]int64{"C-1": {"execution T-2": 4}}, total: 4}
	sameFacts(t, "the house on the second tender", onlyCodes(b.factsOf("C-1", c), evtapi.HandedOver, evtapi.Departed, evtapi.Arrived),
		`HANDED_OVER ACTUAL @22 4/4 "" <execution T-2> [execution T-2 tendered CFS-T-2]
DEPARTED ACTUAL @55 4/4 "EVER GIVEN 012E" <execution T-2> [movement OM-1 carrier fact 2 DEPARTED COLOAD-1]
`)
	if !slicesContain(countedOnLoads[evtapi.ModeSea], evtapi.HandedOver) {
		t.Error("the tender to the co-loader's CFS is counted for the house by its tender")
	}
}

func slicesContain(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

func TestAHouseDocumentsIssues(t *testing.T) {
	d := docapi.TransportDocument{Kind: docapi.KindHAWB, Number: "SHA0000001", Versions: []docapi.VersionSummary{{Version: 1, IssuedAt: evtHour(30)}, {Version: 2},
		{Version: 3, IssuedAt: evtHour(50)}}}
	sameFacts(t, "a HAWB amended once", documentFacts(d), "HOUSE_DOCUMENT_ISSUED ACTUAL @30 0/0 \"\" <> [HAWB SHA0000001 version 1]\nHOUSE_DOCUMENT_ISSUED ACTUAL @50 0/0 \"\" <> [HAWB SHA0000001 version 3]\n")
	if !houseDocument(docapi.KindHBL) || !houseDocument(docapi.KindHouseSeaWaybill) || houseDocument(docapi.KindMAWB) {
		t.Error("the house documents are the HAWB, the HBL and the house sea waybill")
	}
}
