package bootstrap

import (
	"fmt"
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

// said prints facts as "CODE classifier @hour pieces/total transport [reference]", one a line, to compare.
func said(facts []evtapi.Fact) string {
	out := ""
	for _, f := range facts {
		out += fmt.Sprintf("%s %s @%g %d/%d %q [%s]\n", f.Code, f.Classifier, f.At.Sub(evtDay).Hours(), f.Pieces, f.TotalPieces, f.Transport, f.Reference)
	}
	return out
}

func sameFacts(t *testing.T, name string, got []evtapi.Fact, want string) {
	t.Helper()
	if s := said(got); s != want {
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
	sameFacts(t, "a plan confirmed twice", planFacts(plan), "PLAN_CONFIRMED ACTUAL @1 0/0 \"\" [plan 1 confirmed]\nPLAN_CONFIRMED ACTUAL @9 0/0 \"\" [plan 3 confirmed]\n")
}

// Two lots: the lines received at one time are one receipt; a line transferred in from the shipment's other lot is no
// receipt again, one from another shipment's lot is; a lot passed is screened by the pieces it holds, a lot whose
// latest result failed is not.
func TestALotsReceiptsAndScreening(t *testing.T) {
	line := func(no int, packs int64, h int, from string) phyapi.ReceiptLine {
		return phyapi.ReceiptLine{LineNo: no, Packs: packs, ReceivedAt: evtHour(h), EnteredAt: evtHour(h), TransferFromLotID: from}
	}
	screening := func(no int, outcome string, h int) phyapi.Screening {
		return phyapi.Screening{ResultNo: no, Outcome: outcome, RecordedAt: evtHour(h + 1), Evidence: phyapi.Evidence{OccurredAt: evtHour(h)}}
	}
	lots := []phyapi.CargoLot{
		{LotID: "L-1", HeldPacks: 4, Screening: phyapi.ScreeningPassed, Lines: []phyapi.ReceiptLine{line(1, 2, 3, ""), line(2, 2, 3, ""), line(3, 1, 5, "")},
			Screenings: []phyapi.Screening{screening(1, "FAILED", 6), screening(2, phyapi.ScreeningPassed, 7)}},
		{LotID: "L-2", HeldPacks: 2, Screening: "FAILED", Lines: []phyapi.ReceiptLine{line(1, 1, 5, "L-1"), line(2, 1, 8, "L-9")},
			Screenings: []phyapi.Screening{screening(1, "FAILED", 9)}},
	}
	sameFacts(t, "two lots", lotFacts(lots, 6), `RECEIVED ACTUAL @3 4/6 "" [lot L-1 line 1; lot L-1 line 2]
RECEIVED ACTUAL @5 1/6 "" [lot L-1 line 3]
RECEIVED ACTUAL @8 1/6 "" [lot L-2 line 2]
SCREENED ACTUAL @7 4/6 "" [lot L-1 screening 2 PASSED]
`)
	// no planned pieces (a cancelled plan): a receipt says the milestone whole; the screening is of what the lots hold
	sameFacts(t, "no planned pieces", lotFacts(lots[:1], 0), `RECEIVED ACTUAL @3 0/0 "" [lot L-1 line 1; lot L-1 line 2]
RECEIVED ACTUAL @5 0/0 "" [lot L-1 line 3]
SCREENED ACTUAL @7 4/4 "" [lot L-1 screening 2 PASSED]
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
	sameFacts(t, "attached", facts, "ATTACHED ACTUAL @12 0/0 \"\" [membership entry 3 in C-2]\n")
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

func carrier(no int, fact, shipment, transport string, pieces int64, h int) phyapi.CarrierEvidence {
	return phyapi.CarrierEvidence{EvidenceNo: no, Fact: fact, ShipmentID: shipment, Transport: transport, Pieces: pieces,
		Evidence: phyapi.Evidence{OccurredAt: evtHour(h)}, RecordedAt: evtHour(h + 1), EnteredAt: evtHour(h + 1)}
}

// A house with 6 pieces in two loads of C-1: 4 flew on MU587 and 2 on MU589, as PHY attributes them; a cancelled load
// and a load all of whose pieces were taken back say nothing.
func TestAHousesOwnDepartureAndArrival(t *testing.T) {
	lines := func(live int64) []phyapi.LoadLine { return []phyapi.LoadLine{{LineNo: 1, Packs: 3, LivePacks: live}} }
	e := phyapi.PhysicalLoadEvidence{ReceivedPacks: 6, Tenders: []phyapi.TenderEvidence{
		{ExecutionID: "X-1", ConsolidationID: "C-1", State: phyapi.ExecutionClosed, Lines: lines(3),
			Flights:         []phyapi.FlightPieces{{Transport: "MU587", Departed: 3, Arrived: 3}},
			CarrierEvidence: []phyapi.CarrierEvidence{carrier(1, phyapi.CarrierDeparted, "", "MU587", 3, 20), carrier(2, phyapi.CarrierArrived, "", "MU587", 3, 34)}},
		{ExecutionID: "X-2", ConsolidationID: "C-1", State: phyapi.ExecutionClosed, Lines: lines(3),
			Flights: []phyapi.FlightPieces{{Transport: "MU587", Departed: 1}, {Transport: "MU589", Departed: 2}},
			CarrierEvidence: []phyapi.CarrierEvidence{carrier(1, phyapi.CarrierDeparted, "", "MU587", 1, 21), carrier(2, phyapi.CarrierOffloaded, "", "MU587", 2, 21),
				carrier(3, phyapi.CarrierDeparted, "", "MU589", 2, 44)}},
		{ExecutionID: "X-3", ConsolidationID: "C-0", State: phyapi.ExecutionCancelled, Lines: lines(3), Flights: []phyapi.FlightPieces{{Transport: "MU001", Departed: 3}}},
		{ExecutionID: "X-4", ConsolidationID: "C-9", State: phyapi.ExecutionClosed, Lines: lines(0)},
	}}
	facts, loaded := houseLoadFacts(e, 6)
	sameFacts(t, "the house's flights", facts, `DEPARTED ACTUAL @20 4/6 "MU587" [execution X-1 on MU587; execution X-2 on MU587]
DEPARTED ACTUAL @44 2/6 "MU589" [execution X-2 on MU589]
ARRIVED ACTUAL @34 3/6 "MU587" [execution X-1 on MU587]
`)
	if len(loaded) != 1 || !loaded["C-1"] {
		t.Errorf("the consolidations it has pieces loaded in: %v", loaded)
	}
	// PHY holds 5 of the 6 planned: the pieces are of what it holds
	e.ReceivedPacks, e.Tenders = 5, e.Tenders[:1]
	if facts, _ = houseLoadFacts(e, 6); len(facts) != 2 || facts[0].Pieces != 3 || facts[0].TotalPieces != 5 {
		t.Errorf("3 of the 5 it holds: %+v", facts)
	}
	e.ReceivedPacks = 0
	if facts, _ = houseLoadFacts(e, 6); facts[0].TotalPieces != 3 {
		t.Errorf("nothing in its lots: of the pieces on its loads: %+v", facts)
	}
}

// A consolidation's loads: two ULDs on one flight add up; the houses' own reports count when they state more than the
// master's; a build-up is built up by its completion in force and handed over unless taken back; a tender of loose
// cargo by its close; a stuffing by its close and its seal; a cancelled execution says nothing.
func TestAConsolidationsLoads(t *testing.T) {
	lines := func(live ...int64) (out []phyapi.LoadLine) {
		for n, l := range live {
			out = append(out, phyapi.LoadLine{LineNo: n + 1, Packs: l, LivePacks: l})
		}
		return out
	}
	completion := &phyapi.BuildUpCompletion{No: 2, At: evtHour(10), EnteredAt: evtHour(10)}
	air := []phyapi.LoadExecution{
		{ExecutionID: "U-1", Kind: phyapi.ExecutionBuildUp, State: phyapi.ExecutionClosed, Lines: lines(4, 2),
			BuildUp: &phyapi.BuildUp{Completion: completion, HandOvers: []phyapi.ULDHandOver{{CompletionNo: 1, At: evtHour(8)}, {CompletionNo: 2, At: evtHour(12), EnteredAt: evtHour(12)}},
				TakeBacks: []phyapi.ULDTakeBack{{CompletionNo: 1, At: evtHour(9)}}},
			CarrierEvidence: []phyapi.CarrierEvidence{carrier(1, phyapi.CarrierAccepted, "", "MU587", 6, 14), carrier(2, phyapi.CarrierDeparted, "", "MU587", 4, 20),
				carrier(3, phyapi.CarrierDeparted, "", "MU587", 6, 22), carrier(4, phyapi.CarrierOffloaded, "", "MU587", 1, 20)}},
		{ExecutionID: "U-2", Kind: phyapi.ExecutionBuildUp, State: phyapi.ExecutionClosed, Lines: lines(5),
			BuildUp: &phyapi.BuildUp{Completion: &phyapi.BuildUpCompletion{No: 1, At: evtHour(11)}, HandOvers: []phyapi.ULDHandOver{{CompletionNo: 1, At: evtHour(12)}},
				TakeBacks: []phyapi.ULDTakeBack{{CompletionNo: 1, At: evtHour(13)}}},
			CarrierEvidence: []phyapi.CarrierEvidence{carrier(1, phyapi.CarrierDeparted, "SH-A", "MU587", 2, 21), carrier(2, phyapi.CarrierDeparted, "SH-B", "MU587", 1, 21),
				carrier(3, phyapi.CarrierDeparted, "", "MU587", 2, 21)}},
		{ExecutionID: "T-1", Kind: phyapi.ExecutionTender, State: phyapi.ExecutionClosed, Lines: lines(1), ClosedAt: evtHour(13),
			CloseEvidence: phyapi.Evidence{Reference: "RCPT-7", OccurredAt: evtHour(12)}},
		{ExecutionID: "T-2", Kind: phyapi.ExecutionTender, State: phyapi.ExecutionCancelled, Lines: lines(9), ClosedAt: evtHour(1)},
		{ExecutionID: "T-3", Kind: phyapi.ExecutionTender, State: phyapi.ExecutionLoading, Lines: lines(2)},
	}
	sameFacts(t, "an air consolidation's loads", executionFacts(air), `BUILT_UP ACTUAL @10 6/14 "" [execution U-1 completion 2]
BUILT_UP ACTUAL @11 5/14 "" [execution U-2 completion 1]
BUILT_UP ACTUAL @13 1/14 "" [execution T-1 closed]
HANDED_OVER ACTUAL @12 7/14 "" [execution T-1 tendered RCPT-7; execution U-1 hand-over of completion 2]
ACCEPTED ACTUAL @14 6/14 "MU587" [execution U-1 carrier evidence 1]
DEPARTED ACTUAL @20 9/14 "MU587" [execution U-1 carrier evidence 2, 3; execution U-2 carrier evidence 1, 2, 3]
`)
	sea := []phyapi.LoadExecution{{ExecutionID: "S-1", Kind: phyapi.ExecutionStuffing, State: phyapi.ExecutionClosed, Lines: lines(7, 3), ClosedAt: evtHour(30),
		CloseEvidence: phyapi.Evidence{Source: phyapi.EvidenceSeal, Reference: "SL123", OccurredAt: evtHour(29)}},
		{ExecutionID: "S-2", Kind: phyapi.ExecutionStuffing, State: phyapi.ExecutionRework, Lines: lines(4)}}
	sameFacts(t, "a sea consolidation's loads", executionFacts(sea), `STUFFED ACTUAL @30 10/14 "" [execution S-1 closed]
SEALED ACTUAL @29 10/14 "" [execution S-1 seal SL123]
`)
	if got := executionFacts(nil); len(got) != 0 {
		t.Errorf("no executions: %+v", got)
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
		References: []bookapi.CarrierReference{{Type: "CARRIER_BOOKING", Value: "781-12345675", StatedAt: evtHour(1)},
			{Type: bookapi.ReferenceMAWBNumber, Value: "781-12345675", StatedAt: evtHour(2), RecordedAt: evtHour(3)},
			{Type: bookapi.ReferenceMAWBNumber, Value: "781-00000011", StatedAt: evtHour(1)}}}
	b.Capacity = b.CapacityHistory[1]
	sameFacts(t, "a booking", bookingFacts([]bookapi.CarrierBooking{b, {BookingID: "BK-2"}}), `BOOKING_CONFIRMED ACTUAL @2 0/0 "" [booking BK-1 capacity 1]
DEPARTED PLANNED @24 0/0 "MU587" [booking BK-1 capacity 1 line 1 ETD]
ARRIVED PLANNED @38 0/0 "MU587A" [booking BK-1 capacity 1 line 1 ETA]
DEPARTED ESTIMATED @48 0/0 "MU589" [booking BK-1 capacity 2 line 1 ETD]
ARRIVED ESTIMATED @62 0/0 "MU589A" [booking BK-1 capacity 2 line 1 ETA]
MASTER_NUMBER_ASSIGNED ACTUAL @2 0/0 "" [booking BK-1 MAWB 781-12345675]
`)
}

// A consolidation's ocean movement with two containers: the empty pick-up, the gate-in and the VGM are the
// consolidation's once both containers have them; the carrier's reports and the master bill in force are read as they
// stand, and a roll is no milestone.
func TestAnOceanMovementsMilestones(t *testing.T) {
	event := func(no int, kind string, h int) seaapi.ContainerEvent {
		return seaapi.ContainerEvent{EventNo: no, Kind: kind, HappenedAt: evtHour(h), RecordedAt: evtHour(h + 1)}
	}
	one := seaapi.ContainerVisit{ContainerNumber: "MSKU1111111", Events: []seaapi.ContainerEvent{event(3, seaapi.EventGateIn, 40), event(2, seaapi.EventEmptyPickedUp, 12),
		event(1, seaapi.EventEmptyPickedUp, 10)}, Assertions: []seaapi.VgmAssertion{{Version: 2, SubmittedAt: evtHour(36)}, {Version: 1, SubmittedAt: evtHour(33)}}}
	two := seaapi.ContainerVisit{ContainerNumber: "MSKU2222222", Events: []seaapi.ContainerEvent{event(1, seaapi.EventEmptyPickedUp, 11)}}
	m := seaapi.OceanMovement{MovementID: "OM-1", Containers: []seaapi.ContainerVisit{one, two},
		CarrierFacts: []seaapi.OceanCarrierFact{{FactNo: 1, Kind: seaapi.CarrierLoaded, ContainerNumber: "MSKU1111111", Vessel: "EVER GIVEN", Voyage: "012E", OccurredAt: evtHour(50)},
			{FactNo: 2, Kind: seaapi.CarrierRolled, ContainerNumber: "MSKU2222222", OccurredAt: evtHour(50)},
			{FactNo: 3, Kind: seaapi.CarrierDeparted, BillNumber: "MB-1", Vessel: "EVER GIVEN", Voyage: "012E", OccurredAt: evtHour(55)},
			{FactNo: 4, Kind: seaapi.CarrierDischarged, ContainerNumber: "MSKU1111111", Vessel: "EVER GIVEN", Voyage: "012E", OccurredAt: evtHour(400)}},
		MasterBills: []seaapi.MasterBill{{BillNo: 2, Number: "MB-1", Status: seaapi.MasterBillCurrent, RecordedAt: evtHour(45)}, {BillNo: 1, Number: "MB-0", Status: "SUPERSEDED", RecordedAt: evtHour(44)}}}
	sameFacts(t, "one container behind", oceanFacts([]seaapi.OceanMovement{m}), `LOADED_ON_BOARD ACTUAL @50 0/0 "EVER GIVEN 012E" [movement OM-1 carrier fact 1 LOADED_ON_BOARD MSKU1111111]
DEPARTED ACTUAL @55 0/0 "EVER GIVEN 012E" [movement OM-1 carrier fact 3 DEPARTED MB-1]
ARRIVED ACTUAL @400 0/0 "EVER GIVEN 012E" [movement OM-1 carrier fact 4 DISCHARGED MSKU1111111]
MASTER_NUMBER_ASSIGNED ACTUAL @45 0/0 "" [movement OM-1 master bill MB-1]
EMPTY_PICKED_UP ACTUAL @10 0/0 "" [container MSKU1111111 event 1 EMPTY_PICKED_UP]
EMPTY_PICKED_UP ACTUAL @11 0/0 "" [container MSKU2222222 event 1 EMPTY_PICKED_UP]
`)
	m.Containers[1].Events = append(m.Containers[1].Events, event(2, seaapi.EventGateIn, 41), event(3, seaapi.EventLoaded, 49))
	m.Containers[1].Assertions = []seaapi.VgmAssertion{{Version: 1, SubmittedAt: evtHour(37)}}
	m.CarrierFacts, m.MasterBills = nil, nil
	sameFacts(t, "both containers", oceanFacts([]seaapi.OceanMovement{m}), `EMPTY_PICKED_UP ACTUAL @10 0/0 "" [container MSKU1111111 event 1 EMPTY_PICKED_UP]
EMPTY_PICKED_UP ACTUAL @11 0/0 "" [container MSKU2222222 event 1 EMPTY_PICKED_UP]
GATED_IN ACTUAL @40 0/0 "" [container MSKU1111111 event 3 GATE_IN_TERMINAL]
GATED_IN ACTUAL @41 0/0 "" [container MSKU2222222 event 2 GATE_IN_TERMINAL]
VGM_SUBMITTED ACTUAL @36 0/0 "" [container MSKU1111111 VGM version 2]
VGM_SUBMITTED ACTUAL @37 0/0 "" [container MSKU2222222 VGM version 1]
LOADED_ON_BOARD ACTUAL @49 0/0 "" [container MSKU2222222 event 3 LOADED_ON_BOARD]
`)
	if got := oceanFacts(nil); len(got) != 0 {
		t.Errorf("no movement: %+v", got)
	}
}

func TestAHouseDocumentsIssues(t *testing.T) {
	d := docapi.TransportDocument{Kind: docapi.KindHAWB, Number: "SHA0000001", Versions: []docapi.VersionSummary{{Version: 1, IssuedAt: evtHour(30)}, {Version: 2},
		{Version: 3, IssuedAt: evtHour(50)}}}
	sameFacts(t, "a HAWB amended once", documentFacts(d), "HOUSE_DOCUMENT_ISSUED ACTUAL @30 0/0 \"\" [HAWB SHA0000001 version 1]\nHOUSE_DOCUMENT_ISSUED ACTUAL @50 0/0 \"\" [HAWB SHA0000001 version 3]\n")
	if !houseDocument(docapi.KindHBL) || !houseDocument(docapi.KindHouseSeaWaybill) || houseDocument(docapi.KindMAWB) {
		t.Error("the house documents are the HAWB, the HBL and the house sea waybill")
	}
}
