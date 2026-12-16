package bootstrap

import (
	"context"
	"fmt"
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
// The case waits until SH-A's pieces left on the tender have all departed.
func TestOffloadTriggers(t *testing.T) {
	x := phyapi.LoadExecution{ExecutionID: "X-1", Kind: phyapi.ExecutionTender, State: phyapi.ExecutionClosed, Lines: append(loadLines("SH-A", 6), loadLines("SH-B", 4)...),
		Discrepancies: []phyapi.LoadingDiscrepancy{{DiscrepancyNo: 1, Kind: phyapi.LoadOffloaded, ShipmentID: "SH-A", Expected: 6, Observed: 2, RaisedAt: evtHour(20)},
			{DiscrepancyNo: 2, Kind: phyapi.LoadConflict, Expected: 10, Observed: 12, RaisedAt: evtHour(20)}}}
	y := phyapi.LoadExecution{ExecutionID: "X-2", Kind: phyapi.ExecutionTender, State: phyapi.ExecutionClosed, Lines: loadLines("SH-C", 5),
		Discrepancies: []phyapi.LoadingDiscrepancy{{DiscrepancyNo: 1, Kind: phyapi.LoadOffloaded, Expected: 5, Observed: 3, RaisedAt: evtHour(20),
			Resolution: phyapi.ResolvedByAccepted, Reason: "the airline flew them the next day"}}}
	departed := map[string]int64{"SH-A": 4}
	evidence := func(h string) (phyapi.PhysicalLoadEvidence, error) {
		lines := map[string][]phyapi.LoadLine{"SH-A": loadLines("SH-A", 6), "SH-C": loadLines("SH-C", 5)}[h]
		return phyapi.PhysicalLoadEvidence{Tenders: []phyapi.TenderEvidence{{ExecutionID: map[string]string{"SH-A": "X-1", "SH-C": "X-2"}[h], Lines: lines,
			Departed: departed[h]}}}, nil
	}
	got, err := offloadTriggers("C-1", []phyapi.LoadExecution{x, y}, evidence)
	if err != nil {
		t.Fatal(err)
	}
	if s := toldTriggers(got); s != "PHY:X-1:1 OFFLOAD HIGH [SH-A] (active)\nPHY:X-2:1 OFFLOAD HIGH [SH-C] (resolved: PHY resolved the discrepancy: ACCEPTED the airline flew them the next day)\n" {
		t.Fatalf("the offloads:\n%s", s)
	}
	if got[0].Where != "POST /v1/load-executions/X-1/discrepancies/1/resolve" || !strings.Contains(got[0].Why, "offloaded 2 pieces of SH-A") {
		t.Errorf("why and where: %+v", got[0])
	}
	departed["SH-A"] = 6
	if got, _ = offloadTriggers("C-1", []phyapi.LoadExecution{x}, evidence); got[0].Active || got[0].Resolution != "the pieces left on the load departed" {
		t.Errorf("the other 2 departed: %+v", got[0])
	}
}

// The carrier rolls container MSKU2222222 of OM-1; the case waits until it is reported on board later, or moved to
// another movement.
func TestRollTriggers(t *testing.T) {
	roll := seaapi.OceanCarrierFact{FactNo: 3, Kind: seaapi.CarrierRolled, ContainerNumber: "MSKU2222222", Vessel: "EVER GIVEN", Voyage: "012E", OccurredAt: evtHour(50)}
	m := seaapi.OceanMovement{MovementID: "OM-1", CarrierFacts: []seaapi.OceanCarrierFact{roll},
		Houses: []seaapi.House{{ShipmentID: "H04", Containers: []seaapi.HouseContainer{{ContainerNumber: "MSKU2222222"}}}, {ShipmentID: "H01",
			Containers: []seaapi.HouseContainer{{ContainerNumber: "MSKU1111111"}}}},
		Containers: []seaapi.ContainerVisit{{ContainerNumber: "MSKU2222222"}}}
	if s := toldTriggers(rollTriggers("C-1", []seaapi.OceanMovement{m})); s != "SEA:OM-1:3 OFFLOAD HIGH [H04] (active)\n" {
		t.Fatalf("rolled:\n%s", s)
	}
	moved := m
	moved.Containers = nil
	om2 := seaapi.OceanMovement{MovementID: "OM-2", Containers: []seaapi.ContainerVisit{{ContainerNumber: "MSKU2222222",
		Rolls: []seaapi.ContainerRoll{{ToMovementID: "OM-2", At: evtHour(52)}}}}}
	if s := toldTriggers(rollTriggers("C-1", []seaapi.OceanMovement{moved, om2})); s != "SEA:OM-1:3 OFFLOAD HIGH [H04] (resolved: the container was moved to movement OM-2)\n" {
		t.Fatalf("moved to OM-2:\n%s", s)
	}
	m.CarrierFacts = append(m.CarrierFacts, seaapi.OceanCarrierFact{FactNo: 4, Kind: seaapi.CarrierDeparted, ContainerNumber: "msku2222222", Vessel: "EVER GLORY",
		Voyage: "044W", OccurredAt: evtHour(200)})
	if got := rollTriggers("C-1", []seaapi.OceanMovement{m}); got[0].Active || !strings.Contains(got[0].Resolution, "departed on EVER GLORY 044W") {
		t.Fatalf("departed later: %+v", got[0])
	}
}

// BK-1's capacity version 2 is the carrier's delay; SH-A and SH-B are linked to the booking. The case waits until both
// follow version 2 (or another booking) and no customer's answer is awaited; it is HIGH while a house departs outside
// its customer's window.
func TestCapacityTriggers(t *testing.T) {
	b := bookapi.CarrierBooking{BookingID: "BK-1", CapacityHistory: []bookapi.CapacityVersion{{Version: 1, Reason: bookapi.CapacityInitial},
		{Version: 2, Reason: bookapi.CapacityScheduleChange, ConfirmedAt: evtHour(30)}, {Version: 3, Reason: bookapi.CapacityRequestedChange, ConfirmedAt: evtHour(31)}}}
	link := func(booking string, version int, outside bool) fulapi.CapacityLink {
		return fulapi.CapacityLink{BookingID: booking, CapacityVersion: version, OutsideWindow: outside}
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
	executions["SH-B"] = fulapi.ShipmentExecution{Links: []fulapi.CapacityLink{link("BK-1", 1, false), link("BK-1", 2, true)}, CurrentLink: 2}
	got := capacityTriggers("C-1", []bookapi.CarrierBooking{b}, executions)
	if got[0].Active || got[0].Severity != evtapi.SeverityHigh {
		t.Fatalf("both follow, SH-B's customer answered (its link stays outside its old window): %+v", got[0])
	}
	executions["SH-A"] = fulapi.ShipmentExecution{Links: []fulapi.CapacityLink{link("BK-1", 1, false), link("BK-2", 1, false)}, CurrentLink: 2}
	executions["SH-B"] = fulapi.ShipmentExecution{Links: []fulapi.CapacityLink{link("BK-1", 1, false)}, CurrentLink: 1}
	if got = capacityTriggers("C-1", []bookapi.CarrierBooking{b}, executions); !got[0].Active || got[0].Severity != evtapi.SeverityMedium {
		t.Fatalf("SH-A moved to BK-2, SH-B still on version 1: %+v", got[0])
	}
}

func TestConflictTriggers(t *testing.T) {
	view := evtapi.MilestoneView{SubjectKind: evtapi.SubjectShipment, SubjectID: "SH-1", Milestones: []evtapi.Milestone{
		{Code: evtapi.DestinationReleased, Conflict: true, Evidence: []evtapi.Evidence{{Origin: evtapi.OriginOperator, Source: "mail", Reference: "M-1",
			EvidenceID: "E-1", Classifier: evtapi.Actual, EventAt: evtHour(40), RecordedAt: evtHour(41)}, {Origin: evtapi.OriginOperator, Source: "call",
			Reference: "C-1", EvidenceID: "E-2", Classifier: evtapi.Actual, EventAt: evtHour(45), RecordedAt: evtHour(46)}}},
		{Code: evtapi.Delivered}}}
	got := conflictTriggers(view, "C-1", "GET /v1/shipments/SH-1/milestones")
	if len(got) != 1 || !strings.HasPrefix(got[0].Key, "EVT:SHIPMENT:SH-1:DESTINATION_RELEASED:") || !got[0].Since.Equal(evtHour(46)) ||
		got[0].Severity != evtapi.SeverityLow || got[0].ConsolidationID != "C-1" || got[0].Shipments[0] != "SH-1" {
		t.Fatalf("the conflict: %+v", got)
	}
	view.Milestones[0].Evidence[1].EvidenceID = "E-3"
	if again := conflictTriggers(view, "C-1", ""); again[0].Key == got[0].Key {
		t.Fatal("another disagreement is another occurrence")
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
	got, err := w.withCases(r, ListToDos{TenantID: "T"}, "C-1", items)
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
}
