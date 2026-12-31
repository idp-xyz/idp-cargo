package bootstrap

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	seaapi "go.idp.xyz/idp-cargo/internal/contexts/sea/api"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
)

// The exception cases' triggers (V2.144), each mapping on its own, without a database.

func toldTriggers(ts []evtapi.Trigger) string {
	out := ""
	for _, t := range ts {
		state := "active"
		if !t.Active {
			state = "resolved: " + t.Resolution
		}
		out += fmt.Sprintf("%s %s %s %v (%s)\n", t.Key, t.Kind, t.Severity, t.Shipments, state)
	}
	return out
}

// A tender of SH-A (6) and SH-B (4): the airline offloads 2 of SH-A's; a second tender's offload was resolved in PHY.
// The case waits until SH-A has departed the 6 pieces it had on the tender when the offload was raised. Taking the 2
// back to re-plan them is no departure: the case waits for PHY's conclusion (九 3; the review's H1).
func TestOffloadTriggers(t *testing.T) {
	x := phyapi.LoadExecution{ExecutionID: "X-1", Kind: phyapi.ExecutionTender, State: phyapi.ExecutionClosed, Lines: append(loadLines("SH-A", 6), loadLines("SH-B", 4)...),
		Discrepancies: []phyapi.LoadingDiscrepancy{{DiscrepancyNo: 1, Kind: phyapi.LoadOffloaded, ShipmentID: "SH-A", Expected: 6, Observed: 2, RaisedAt: evtHour(20)},
			{DiscrepancyNo: 2, Kind: phyapi.LoadConflict, Expected: 10, Observed: 12, RaisedAt: evtHour(20)}}}
	x.Lines[1].ShipmentID, x.Lines[1].LineNo = "SH-B", 2
	y := phyapi.LoadExecution{ExecutionID: "X-2", Kind: phyapi.ExecutionTender, State: phyapi.ExecutionClosed, Lines: loadLines("SH-C", 5),
		Discrepancies: []phyapi.LoadingDiscrepancy{{DiscrepancyNo: 1, Kind: phyapi.LoadOffloaded, Expected: 5, Observed: 2, RaisedAt: evtHour(20),
			Resolution: phyapi.ResolvedByAccepted, Reason: "the airline flew them the next day"}}}
	departed, live := map[string]int64{"SH-A": 4}, map[string]int64{"SH-A": 6, "SH-C": 5}
	evidence := func(h string) (phyapi.PhysicalLoadEvidence, error) {
		return phyapi.PhysicalLoadEvidence{Tenders: []phyapi.TenderEvidence{{ExecutionID: map[string]string{"SH-A": "X-1", "SH-C": "X-2"}[h],
			Lines: loadLines(h, live[h]), Departed: departed[h]}}}, nil
	}
	got, err := offloadTriggers("C-1", []phyapi.LoadExecution{x, y}, evidence)
	if err != nil {
		t.Fatal(err)
	}
	if s := toldTriggers(got); s != "PHY:X-1:1 OFFLOAD HIGH [SH-A] (active)\nPHY:X-2:1 OFFLOAD HIGH [SH-C] (resolved: PHY resolved the discrepancy: ACCEPTED the airline flew them the next day)\n" {
		t.Fatalf("the offloads:\n%s", s)
	}
	if got[0].Where != "POST /v1/load-executions/X-1/discrepancies/1/resolve" || got[0].Why != "the carrier offloaded 2 of SH-A's 6 pieces in X-1" {
		t.Errorf("why and where: %+v", got[0])
	}
	// the 2 taken back to be re-planned: SH-A has 4 on the tender, 4 departed; the discrepancy is open
	live["SH-A"] = 4
	x.Reversals = []phyapi.Reversal{{ReversalNo: 1, LineNo: 1, Packs: 2, Reason: phyapi.ReversalOffloadedByForwarder, ReversedAt: evtHour(22)}}
	if got, _ = offloadTriggers("C-1", []phyapi.LoadExecution{x}, evidence); !got[0].Active {
		t.Fatalf("taken back, not re-planned: %+v", got[0])
	}
	// the other 2 depart after all
	live["SH-A"], departed["SH-A"], x.Reversals = 6, 6, nil
	if got, _ = offloadTriggers("C-1", []phyapi.LoadExecution{x}, evidence); got[0].Active || got[0].Resolution != "the pieces on the load when it was raised all departed" {
		t.Errorf("the other 2 departed: %+v", got[0])
	}
	// an offload of the master: the houses on the tender when it was raised; the text names what was offloaded
	x.Discrepancies = []phyapi.LoadingDiscrepancy{{DiscrepancyNo: 3, Kind: phyapi.LoadOffloaded, Expected: 10, Observed: 2, RaisedAt: evtHour(20)}}
	departed["SH-B"], live["SH-B"] = 4, 4
	got, _ = offloadTriggers("C-1", []phyapi.LoadExecution{x}, func(h string) (phyapi.PhysicalLoadEvidence, error) {
		return phyapi.PhysicalLoadEvidence{Tenders: []phyapi.TenderEvidence{{ExecutionID: "X-1", Lines: loadLines(h, live[h]), Departed: departed[h]}}}, nil
	})
	if fmt.Sprint(got[0].Shipments) != "[SH-A SH-B]" || got[0].Why != "the carrier offloaded 2 of the 10 pieces tendered in X-1" || got[0].Active {
		t.Errorf("the master's offload: %+v", got[0])
	}
}

// The carrier rolls container MSKU2222222 of OM-1 (十 2: a capacity change): H04's; HIGH while H04's customer's answer
// is awaited. It waits until the container is reported on board later, or was moved to another movement with no
// answer awaited. A co-loader's roll by its bill is of every house of the movement, and ends with its later report by
// the same bill.
func TestRollTriggers(t *testing.T) {
	roll := seaapi.OceanCarrierFact{FactNo: 3, Kind: seaapi.CarrierRolled, ContainerNumber: "MSKU2222222", Vessel: "EVER GIVEN", Voyage: "012E", OccurredAt: evtHour(50)}
	m := seaapi.OceanMovement{MovementID: "OM-1", CarrierFacts: []seaapi.OceanCarrierFact{roll},
		Houses: []seaapi.House{{ShipmentID: "H04", HBL: "HBL-4", Containers: []seaapi.HouseContainer{{ContainerNumber: "MSKU2222222"}}}, {ShipmentID: "H01", HBL: "HBL-1",
			Containers: []seaapi.HouseContainer{{ContainerNumber: "MSKU1111111"}}}},
		Containers: []seaapi.ContainerVisit{{ContainerNumber: "MSKU2222222"}}}
	awaiting := map[string]fulapi.ShipmentExecution{"H04": {Links: []fulapi.CapacityLink{{BookingID: "BK-1", OutsideWindow: true}}, CurrentLink: 1, AwaitingCustomer: true}}
	if s := toldTriggers(rollTriggers("C-1", []seaapi.OceanMovement{m}, awaiting)); s != "SEA:OM-1:3 CAPACITY_CHANGE HIGH [H04] (active)\n" {
		t.Fatalf("rolled:\n%s", s)
	}
	moved := m
	moved.Containers = nil
	om2 := seaapi.OceanMovement{MovementID: "OM-2", Containers: []seaapi.ContainerVisit{{ContainerNumber: "MSKU2222222",
		Rolls: []seaapi.ContainerRoll{{ToMovementID: "OM-2", At: evtHour(52)}}}}}
	if got := rollTriggers("C-1", []seaapi.OceanMovement{moved, om2}, awaiting); !got[0].Active {
		t.Fatalf("moved to OM-2, H04's customer not answered: %+v", got[0])
	}
	if s := toldTriggers(rollTriggers("C-1", []seaapi.OceanMovement{moved, om2}, nil)); s != "SEA:OM-1:3 CAPACITY_CHANGE MEDIUM [H04] (resolved: the container was moved to movement OM-2 and no customer's answer is awaited)\n" {
		t.Fatalf("moved to OM-2, answered:\n%s", s)
	}
	// reported loaded later, which an operator found wrong and released (V2.202): it goes on; not released, it ends
	loaded := m
	loaded.CarrierFacts = append([]seaapi.OceanCarrierFact{roll}, seaapi.OceanCarrierFact{FactNo: 4, Kind: seaapi.CarrierLoaded, ContainerNumber: "MSKU2222222",
		Vessel: "EVER GLORY", Voyage: "044W", OccurredAt: evtHour(60), Released: true})
	if got := rollTriggers("C-1", []seaapi.OceanMovement{loaded}, awaiting); !got[0].Active {
		t.Fatalf("loaded later, released: %+v", got[0])
	}
	loaded.CarrierFacts[1].Released = false
	if got := rollTriggers("C-1", []seaapi.OceanMovement{loaded}, awaiting); got[0].Active {
		t.Fatalf("loaded later: %+v", got[0])
	}
	m.CarrierFacts = append(m.CarrierFacts, seaapi.OceanCarrierFact{FactNo: 4, Kind: seaapi.CarrierDeparted, ContainerNumber: "msku2222222", Vessel: "EVER GLORY",
		Voyage: "044W", OccurredAt: evtHour(200)})
	if got := rollTriggers("C-1", []seaapi.OceanMovement{m}, awaiting); got[0].Active || !strings.Contains(got[0].Resolution, "departed on EVER GLORY 044W") {
		t.Fatalf("departed later: %+v", got[0])
	}
	// a co-load: rolled by the master bill, then loaded and departed by the same bill
	co := seaapi.OceanMovement{MovementID: "OM-C", MasterBills: []seaapi.MasterBill{{Number: "COSU1", Status: seaapi.MasterBillCurrent}},
		Houses:       []seaapi.House{{ShipmentID: "H01", HBL: "HBL-1"}, {ShipmentID: "H02", HBL: "HBL-2"}},
		CarrierFacts: []seaapi.OceanCarrierFact{{FactNo: 1, Kind: seaapi.CarrierRolled, BillNumber: "cosu1", Vessel: "EVER GIVEN", Voyage: "012E", OccurredAt: evtHour(50)}}}
	if s := toldTriggers(rollTriggers("C-2", []seaapi.OceanMovement{co}, nil)); s != "SEA:OM-C:1 CAPACITY_CHANGE MEDIUM [H01 H02] (active)\n" {
		t.Fatalf("a co-load rolled:\n%s", s)
	}
	co.CarrierFacts = append(co.CarrierFacts, seaapi.OceanCarrierFact{FactNo: 2, Kind: seaapi.CarrierDeparted, BillNumber: "COSU1", Vessel: "EVER GLORY", Voyage: "044W",
		OccurredAt: evtHour(200)})
	if got := rollTriggers("C-2", []seaapi.OceanMovement{co}, nil); got[0].Active {
		t.Fatalf("a co-load departed later by its bill: %+v", got[0])
	}
}

// BK-1's capacity version 2 is the carrier's delay; SH-A and SH-B are linked to the booking. The case waits until both
// follow version 2 (or another booking) and no customer's answer on its link to BK-1 is awaited; it is HIGH while a
// link to BK-1 departs outside its customer's window unaccepted.
func TestCapacityTriggers(t *testing.T) {
	b := bookapi.CarrierBooking{BookingID: "BK-1", CapacityHistory: []bookapi.CapacityVersion{{Version: 1, Reason: bookapi.CapacityInitial},
		{Version: 2, Reason: bookapi.CapacityScheduleChange, ConfirmedAt: evtHour(30)}, {Version: 3, Reason: bookapi.CapacityRequestedChange, ConfirmedAt: evtHour(31)}}}
	link := func(booking string, version int, outside bool, answers ...string) fulapi.CapacityLink {
		l := fulapi.CapacityLink{BookingID: booking, CapacityVersion: version, OutsideWindow: outside}
		for i, a := range answers {
			l.Answers = append(l.Answers, fulapi.DateAnswer{AnswerNo: i + 1, Answer: a, Counts: i == len(answers)-1})
		}
		return l
	}
	executions := map[string]fulapi.ShipmentExecution{
		"SH-A": {Links: []fulapi.CapacityLink{link("BK-1", 1, false)}, CurrentLink: 1},
		"SH-B": {Links: []fulapi.CapacityLink{link("BK-1", 1, false), link("BK-1", 2, true)}, CurrentLink: 2, AwaitingCustomer: true},
		"SH-C": {Links: []fulapi.CapacityLink{link("BK-9", 1, false)}, CurrentLink: 1},
	}
	if s := toldTriggers(capacityTriggers("C-1", []bookapi.CarrierBooking{b}, executions)); s != "BOOK:BK-1:2 CAPACITY_CHANGE HIGH [SH-A SH-B] (active)\n" {
		t.Fatalf("the delay:\n%s", s)
	}
	executions["SH-A"] = fulapi.ShipmentExecution{Links: []fulapi.CapacityLink{link("BK-1", 1, false), link("BK-1", 2, false)}, CurrentLink: 2}
	executions["SH-B"] = fulapi.ShipmentExecution{Links: []fulapi.CapacityLink{link("BK-1", 1, false), link("BK-1", 2, true, fulapi.AnswerAccepted)}, CurrentLink: 2}
	got := capacityTriggers("C-1", []bookapi.CarrierBooking{b}, executions)
	if got[0].Active || got[0].Severity != evtapi.SeverityMedium {
		t.Fatalf("both follow, SH-B's customer accepted its link outside the window: %+v", got[0])
	}
	// SH-B left BK-1 for BK-2 before the delay, and awaits its customer's answer on BK-2: not this booking's to wait for
	executions["SH-B"] = fulapi.ShipmentExecution{Links: []fulapi.CapacityLink{link("BK-1", 1, false), link("BK-2", 1, true)}, CurrentLink: 2, AwaitingCustomer: true}
	if got = capacityTriggers("C-1", []bookapi.CarrierBooking{b}, executions); got[0].Active || got[0].Severity != evtapi.SeverityMedium {
		t.Fatalf("SH-A follows v2, SH-B awaits an answer on BK-2: %+v", got[0])
	}
	executions["SH-A"] = fulapi.ShipmentExecution{Links: []fulapi.CapacityLink{link("BK-1", 1, false)}, CurrentLink: 1}
	if got = capacityTriggers("C-1", []bookapi.CarrierBooking{b}, executions); !got[0].Active {
		t.Fatalf("SH-A still on version 1: %+v", got[0])
	}
}

// A view names its disagreements: one case per milestone and event, only of the subject whose own evidence disagrees.
func TestConflictTriggers(t *testing.T) {
	view := evtapi.MilestoneView{SubjectKind: evtapi.SubjectShipment, SubjectID: "SH-1", Milestones: []evtapi.Milestone{
		{Code: evtapi.DestinationReleased, Conflict: true, Disagreements: []string{"the milestone"}, Evidence: []evtapi.Evidence{{Classifier: evtapi.Actual,
			RecordedAt: evtHour(41)}, {Classifier: evtapi.Actual, RecordedAt: evtHour(46)}}},
		{Code: evtapi.Departed, Conflict: true}, // inherited from its consolidation alone
		{Code: evtapi.Delivered}}}
	got := conflictTriggers(view, "GET /v1/shipments/SH-1/milestones")
	if len(got) != 1 || got[0].Key != "EVT:SHIPMENT:SH-1:DESTINATION_RELEASED:the milestone" || !got[0].Since.Equal(evtHour(46)) ||
		got[0].Severity != evtapi.SeverityLow || got[0].ConsolidationID != "" || got[0].Shipments[0] != "SH-1" {
		t.Fatalf("the conflict: %+v", got)
	}
	c := evtapi.MilestoneView{SubjectKind: evtapi.SubjectConsolidation, SubjectID: "C-1", Milestones: []evtapi.Milestone{{Code: evtapi.Departed, Conflict: true,
		Disagreements: []string{"part execution X-1", "on MU587"}}}}
	if got = conflictTriggers(c, ""); len(got) != 2 || got[0].ConsolidationID != "C-1" || got[1].Key != "EVT:CONSOLIDATION:C-1:DEPARTED:on MU587" {
		t.Fatalf("two disagreements of a consolidation: %+v", got)
	}
}

type casesStub struct{ cases []evtapi.ExceptionCase }

func (s casesStub) ListExceptionCases(context.Context, evtapi.ListExceptionCases) ([]evtapi.ExceptionCase, error) {
	return s.cases, nil
}

// An open offload case of X-1/1 and SH-A, and a capacity change of SH-B: the to-do list shows the cases in place of
// PHY's discrepancy, FUL's pieces awaiting a flight of SH-A and FUL's date awaiting SH-B's customer; others stay.
func TestTheToDosShowACaseInPlaceOfWhatItStandsFor(t *testing.T) {
	w := &Workbench{}
	w.WithCases(casesStub{cases: []evtapi.ExceptionCase{
		{CaseID: "EC-1", Key: "PHY:X-1:1", Kind: evtapi.CaseOffload, Severity: evtapi.SeverityHigh, Status: evtapi.CaseInProgress, Assignee: "otto", Role: "ops",
			SubjectKind: evtapi.SubjectConsolidation, SubjectID: "C-1", ConsolidationID: "C-1", Shipments: []string{"SH-A"}, Why: "offloaded"},
		{CaseID: "EC-2", Key: "BOOK:BK-1:2", Kind: evtapi.CaseCapacityChange, Severity: evtapi.SeverityMedium, Status: evtapi.CasePending, Role: "ops",
			SubjectKind: evtapi.SubjectConsolidation, SubjectID: "C-1", ConsolidationID: "C-1", Shipments: []string{"SH-B"}, Why: "delayed"},
	}})
	items := []ToDo{{Module: "PHY", Kind: phyapi.LoadOffloaded, Subject: "X-1/1"}, {Module: "PHY", Kind: phyapi.LoadOffloaded, Subject: "X-2/1"},
		{Module: "FUL", Kind: "PIECES_AWAITING_FLIGHT", ShipmentID: "SH-A"}, {Module: "FUL", Kind: "PIECES_AWAITING_FLIGHT", ShipmentID: "SH-C"},
		{Module: "FUL", Kind: "DATE_CHANGE_AWAITING_CUSTOMER", ShipmentID: "SH-B"}, {Module: "FUL", Kind: "DATE_CHANGE_AWAITING_CUSTOMER", ShipmentID: "SH-A"},
		{Module: "PHY", Kind: phyapi.LoadConflict, Subject: "X-1/2"}}
	r := w.reading(identity.WithPrincipal(context.Background(), identity.Principal{TenantID: "T", ActorID: "otto", Permissions: []string{"evt:Read"}}), "T", "otto")
	got, err := w.withCases(r, ListToDos{TenantID: "T"}, "C-1", nil, items)
	if err != nil {
		t.Fatal(err)
	}
	var told []string
	for _, i := range got {
		told = append(told, strings.TrimSpace(fmt.Sprintf("%s:%s:%s%s %s %s %s", i.Module, i.Kind, i.Subject, i.ShipmentID, i.Severity, i.Status, i.Assignee)))
	}
	want := "[PHY:OFFLOADED:X-2/1 FUL:PIECES_AWAITING_FLIGHT:SH-C FUL:DATE_CHANGE_AWAITING_CUSTOMER:SH-A PHY:LOAD_CONFLICT:X-1/2 " +
		"EVT:OFFLOAD:EC-1 HIGH IN_PROGRESS otto EVT:CAPACITY_CHANGE:EC-2 MEDIUM PENDING]"
	if fmt.Sprint(told) != want {
		t.Fatalf("the to-dos:\n%v\nwant\n%s", told, want)
	}
	if !got[4].Blocking || got[5].Blocking {
		t.Error("a HIGH case blocks; a MEDIUM one does not")
	}
	// in a list of PHY's alone the case is not shown, so what it stands for is not left out
	if got, _ = w.withCases(r, ListToDos{TenantID: "T", Module: "PHY"}, "C-1", nil, items); !slices.ContainsFunc(got, func(i ToDo) bool { return i.Subject == "X-1/1" }) {
		t.Error("module PHY: the offload's discrepancy is listed")
	}
}

// The re-check's corrections (V2.144): a roll is of its box, not of the other box of a house in two, nor ended by a
// report on the vessel it was rolled from; an answer awaited on a link made since the change is the change's; an
// offload recorded after the pieces were taken back is of the pieces on the load when it happened; a long label is
// kept short in a key.
func TestTheRecheckCorrections(t *testing.T) {
	roll := seaapi.OceanCarrierFact{FactNo: 1, Kind: seaapi.CarrierRolled, ContainerNumber: "AAAU1111111", Vessel: "EVER GIVEN", Voyage: "012E", OccurredAt: evtHour(50)}
	m := seaapi.OceanMovement{MovementID: "OM-1", CarrierFacts: []seaapi.OceanCarrierFact{roll},
		Houses: []seaapi.House{{ShipmentID: "H01", HBL: "HBL-1", Containers: []seaapi.HouseContainer{{ContainerNumber: "AAAU1111111"}, {ContainerNumber: "BBBU2222222"}}}}}
	later := func(kind, container, bill, vessel string) seaapi.OceanCarrierFact {
		return seaapi.OceanCarrierFact{FactNo: 9, Kind: kind, ContainerNumber: container, BillNumber: bill, Vessel: vessel, Voyage: "012E", OccurredAt: evtHour(60)}
	}
	for name, c := range map[string]struct {
		fact   seaapi.OceanCarrierFact
		active bool
	}{
		"the other box of the house on board":             {later(seaapi.CarrierLoaded, "BBBU2222222", "", "EVER GIVEN"), true},
		"the house's bill, of two boxes, departed":        {later(seaapi.CarrierDeparted, "", "HBL-1", "EVER GLORY"), true},
		"the rolled box on the vessel it was rolled from": {later(seaapi.CarrierDeparted, "AAAU1111111", "", "EVER GIVEN"), true},
		"the rolled box on the next vessel":               {later(seaapi.CarrierDeparted, "AAAU1111111", "", "EVER GLORY"), false},
	} {
		mv := m
		mv.CarrierFacts = []seaapi.OceanCarrierFact{roll, c.fact}
		if got := rollTriggers("C-1", []seaapi.OceanMovement{mv}, nil); got[0].Active != c.active {
			t.Errorf("%s: %+v", name, got[0])
		}
	}
	// SH-B moved to BK-2 because BK-1 was cut, and its customer has not answered
	b := bookapi.CarrierBooking{BookingID: "BK-1", CapacityHistory: []bookapi.CapacityVersion{{Version: 1}, {Version: 2, Reason: bookapi.CapacityCarrierReduced,
		ConfirmedAt: evtHour(30)}}}
	executions := map[string]fulapi.ShipmentExecution{"SH-B": {Links: []fulapi.CapacityLink{{BookingID: "BK-1", CapacityVersion: 1, LinkedAt: evtHour(10)},
		{BookingID: "BK-2", CapacityVersion: 1, LinkedAt: evtHour(31), OutsideWindow: true}}, CurrentLink: 2, AwaitingCustomer: true}}
	if got := capacityTriggers("C-1", []bookapi.CarrierBooking{b}, executions); !got[0].Active || got[0].Severity != evtapi.SeverityHigh {
		t.Errorf("moved because of the cut, not answered: %+v", got[0])
	}
	// the airline's offload of 2 of SH-A's, recorded after the 2 were taken back
	x := phyapi.LoadExecution{ExecutionID: "X-1", State: phyapi.ExecutionClosed, Lines: loadLines("SH-A", 6),
		Reversals:       []phyapi.Reversal{{LineNo: 1, Packs: 2, ReversedAt: evtHour(22)}},
		CarrierEvidence: []phyapi.CarrierEvidence{carrier(4, phyapi.CarrierOffloaded, "SH-A", "MU587", 2, 20)},
		Discrepancies:   []phyapi.LoadingDiscrepancy{{DiscrepancyNo: 1, Kind: phyapi.LoadOffloaded, ShipmentID: "SH-A", EvidenceNo: 4, Expected: 6, Observed: 2, RaisedAt: evtHour(23)}}}
	got, err := offloadTriggers("C-1", []phyapi.LoadExecution{x}, func(string) (phyapi.PhysicalLoadEvidence, error) {
		return phyapi.PhysicalLoadEvidence{Tenders: []phyapi.TenderEvidence{{ExecutionID: "X-1", Lines: loadLines("SH-A", 4), Departed: 4}}}, nil
	})
	if err != nil || !got[0].Active {
		t.Errorf("an offload recorded after the take-back: %+v %v", got, err)
	}
	// the airline states the day's flight time, before the lines were loaded: the pieces on the load at its close
	y := phyapi.LoadExecution{ExecutionID: "X-2", State: phyapi.ExecutionClosed, ClosedAt: evtHour(19), Lines: loadLines("SH-A", 6),
		CarrierEvidence: []phyapi.CarrierEvidence{carrier(1, phyapi.CarrierOffloaded, "SH-A", "MU587", 2, 10)},
		Discrepancies:   []phyapi.LoadingDiscrepancy{{DiscrepancyNo: 1, Kind: phyapi.LoadOffloaded, ShipmentID: "SH-A", EvidenceNo: 1, Expected: 6, Observed: 4, RaisedAt: evtHour(23)}}}
	y.Lines[0].LoadedAt = evtHour(15)
	got, err = offloadTriggers("C-1", []phyapi.LoadExecution{y}, func(string) (phyapi.PhysicalLoadEvidence, error) {
		return phyapi.PhysicalLoadEvidence{Tenders: []phyapi.TenderEvidence{{ExecutionID: "X-2", Lines: loadLines("SH-A", 6), Departed: 4}}}, nil
	})
	if err != nil || len(got) != 1 || !got[0].Active || fmt.Sprint(got[0].Shipments) != "[SH-A]" {
		t.Errorf("an offload dated before the lines were loaded: %+v %v", got, err)
	}
	long := "on " + strings.Repeat("长江之星", 40)
	if k := keyPart(long); len([]rune(k)) > 100 || keyPart(long) != k || keyPart("on MU587") != "on MU587" || keyPart(long+"x") == k {
		t.Errorf("a long label in a key: %q", k)
	}
	c := conflictTriggers(evtapi.MilestoneView{SubjectKind: evtapi.SubjectShipment, SubjectID: "SH-1", Milestones: []evtapi.Milestone{{Code: evtapi.Departed,
		Conflict: true, Disagreements: []string{long}}}}, "")
	if c[0].Code != evtapi.Departed || c[0].Event != long || len([]rune(c[0].Key)) > 400 {
		t.Errorf("a conflict's code and event: %+v", c[0])
	}
}
