package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	airapi "go.idp.xyz/idp-cargo/internal/contexts/air/api"
	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	seaapi "go.idp.xyz/idp-cargo/internal/contexts/sea/api"
	refapi "go.idp.xyz/idp-cargo/internal/reference/api"
)

// fakeInbound stands for SEA, AIR, PHY and EVT: two ocean movements of two lines, two air masters of two airlines.
type fakeInbound struct {
	commands []string
}

func (f *fakeInbound) FindLiveContainerVisit(_ context.Context, q seaapi.FindLiveContainerVisit) (seaapi.ContainerVisit, error) {
	switch q.ContainerNumber {
	case "CSQU3054383":
		return seaapi.ContainerVisit{VisitID: "CV-1", MovementID: "OM-1", Revision: 3}, nil
	case "TEMU1234565":
		return seaapi.ContainerVisit{VisitID: "CV-9", MovementID: "OM-9", Revision: 1}, nil
	}
	return seaapi.ContainerVisit{}, seaapi.ErrNotFound
}

func (f *fakeInbound) GetOceanMovement(_ context.Context, q seaapi.GetOceanMovement) (seaapi.OceanMovement, error) {
	carrier := map[string]string{"OM-1": "line-1", "OM-9": "line-2"}[q.MovementID]
	return seaapi.OceanMovement{MovementID: q.MovementID, CarrierPartyID: carrier, Revision: 5, Origin: unlocode("CNSHG"), Destination: unlocode("DEHAM"),
		Legs: []seaapi.VoyageLeg{{Leg: 1, Vessel: "EVER GIVEN", VesselIMO: "9811000", Voyage: "0123W", From: unlocode("CNSHG"), To: unlocode("CNNBG"), Current: true},
			{Leg: 2, Vessel: "EVER GLORY", Voyage: "0456W", From: unlocode("CNNBG"), To: unlocode("DEHAM"), Current: true}}}, nil
}

func (f *fakeInbound) FindOceanMovementByMasterBill(_ context.Context, q seaapi.FindOceanMovementByMasterBill) (seaapi.OceanMovement, error) {
	if q.IssuerPartyID == "line-1" && q.Number == "LINU2611000457" {
		return f.GetOceanMovement(context.Background(), seaapi.GetOceanMovement{MovementID: "OM-1"})
	}
	return seaapi.OceanMovement{}, seaapi.ErrNotFound
}

func (f *fakeInbound) RecordContainerEvent(_ context.Context, cmd seaapi.RecordContainerEvent) (seaapi.Receipt, error) {
	f.commands = append(f.commands, "SEA event "+cmd.Kind+" "+cmd.VisitID+" "+cmd.Location.Code)
	return seaapi.Receipt{}, nil
}

func (f *fakeInbound) RecordOceanCarrierFact(_ context.Context, cmd seaapi.RecordOceanCarrierFact) (seaapi.Receipt, error) {
	f.commands = append(f.commands, "SEA fact "+cmd.Kind+" "+cmd.MovementID+" "+cmd.Vessel+" "+cmd.Voyage)
	return seaapi.Receipt{}, nil
}

func (f *fakeInbound) FindAirMovementByMAWB(_ context.Context, q airapi.FindAirMovementByMAWB) (airapi.AirMovement, error) {
	switch q.MAWB {
	case "781-12345675":
		return airapi.AirMovement{MovementID: "AM-1", ConsolidationID: "C-1", AirlinePartyID: "airline-mu"}, nil
	case "160-12345675":
		return airapi.AirMovement{MovementID: "AM-2", ConsolidationID: "C-2", AirlinePartyID: "airline-cx"}, nil
	}
	return airapi.AirMovement{}, airapi.ErrNotFound
}

func (f *fakeInbound) ListLoadExecutions(_ context.Context, q phyapi.ListLoadExecutions) ([]phyapi.LoadExecution, error) {
	return []phyapi.LoadExecution{{ExecutionID: "X-1", Mode: phyapi.ModeAir, State: phyapi.ExecutionClosed, Revision: 2}}, nil
}

func (f *fakeInbound) RecordCarrierLoadEvidence(_ context.Context, cmd phyapi.RecordCarrierLoadEvidence) (phyapi.Receipt, error) {
	f.commands = append(f.commands, "PHY "+cmd.Fact+" "+cmd.ExecutionID)
	return phyapi.Receipt{}, nil
}

func (f *fakeInbound) RecordEvidence(_ context.Context, cmd evtapi.RecordEvidence) (evtapi.Receipt, error) {
	f.commands = append(f.commands, "EVT "+cmd.Code+" "+cmd.SubjectKind+" "+cmd.SubjectID+" "+cmd.Location)
	return evtapi.Receipt{}, nil
}

// 验收标准_阶段9 五之三 1, 4, 7 (V2.170's review): an event reaches only an object of the connection's own carrier; a laden
// gate event only at the movement's port of loading; an airline's RCF the master's consolidation in EVT.
func TestTheInboundConversionKeepsToTheCarrier(t *testing.T) {
	f := &fakeInbound{}
	in := &Inbound{SEA: f, AIR: f, PHY: f, EVT: f, Now: func() time.Time { return time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC) }}
	line1 := inboundConnectionRow{InboundConnection: InboundConnection{ConnectionID: "IC-1", CarrierPartyID: "line-1", Format: FormatDCSA}}
	call := `"transportCall":{"UNLocationCode":"CNSHG","carrierExportVoyageNumber":"0123W","vessel":{"vesselName":"EVER GIVEN"}}`
	gtin := func(container, at string) string {
		return `{"eventType":"EQUIPMENT","eventClassifierCode":"ACT","eventDateTime":"2026-12-20T08:00:00Z","equipmentEventTypeCode":"GTIN","equipmentReference":"` +
			container + `","emptyIndicatorCode":"LADEN","eventLocation":{"UNLocationCode":"` + at + `"}}`
	}
	items, err := parseInbound(FormatDCSA, []byte(`[`+gtin("CSQU3054383", "CNSHG")+`,`+gtin("CSQU3054383", "USLAX")+`,`+gtin("TEMU1234565", "CNSHG")+`,
	 {"eventType":"TRANSPORT","eventClassifierCode":"ACT","eventDateTime":"2026-12-20T12:00:00Z","transportEventTypeCode":"DEPA",`+call+`,"documentReferences":[{"documentReferenceType":"TRD","documentReferenceValue":"LINU2611000457"}]}]`))
	if err != nil {
		t.Fatal(err)
	}
	got := in.convert(context.Background(), "T1", line1, "M-1", strings.Repeat("a", 64), "S-1", time.Now(), 1, items, nil)
	want := []string{InboundApplied, InboundRecorded, InboundToDo, InboundApplied}
	for i, v := range got {
		if v.Outcome != want[i] {
			t.Errorf("event %d: %+v, want %s", i+1, v, want[i])
		}
	}
	if !strings.Contains(got[2].Reason, "carrier line-2's, not this connection's carrier line-1") || !strings.Contains(got[1].Reason, "port of loading CNSHG") {
		t.Errorf("the reasons: %q / %q", got[2].Reason, got[1].Reason)
	}

	mu := inboundConnectionRow{InboundConnection: InboundConnection{ConnectionID: "IC-2", CarrierPartyID: "airline-mu", Format: FormatAirStatus}}
	if items, err = parseInbound(FormatAirStatus, []byte(`[
	 {"awb":"781-12345675","status":"DEP","at":"2026-12-20T08:00:00Z","airport":"PVG","flight":"MU587/20DEC","pieces":10},
	 {"awb":"160-12345675","status":"DEP","at":"2026-12-20T08:00:00Z","airport":"HKG","flight":"CX101/20DEC","pieces":10},
	 {"awb":"781-12345675","status":"RCF","at":"2026-12-21T08:00:00Z","airport":"LAX","flight":"MU587/20DEC","pieces":10}]`)); err != nil {
		t.Fatal(err)
	}
	got = in.convert(context.Background(), "T1", mu, "F-1", strings.Repeat("b", 64), "S-2", time.Now(), 1, items, nil)
	if got[0].Outcome != InboundApplied || got[1].Outcome != InboundToDo || !strings.Contains(got[1].Reason, "airline airline-cx's") || got[2].Outcome != InboundApplied ||
		got[2].Target != "EVT consolidation C-1" {
		t.Errorf("the air statuses: %+v", got)
	}
	wantCommands := []string{"SEA event GATE_IN_TERMINAL CV-1 CNSHG", "SEA fact DEPARTED OM-1 EVER GIVEN 0123W", "PHY DEPARTED X-1", "EVT RECEIVED_FROM_FLIGHT CONSOLIDATION C-1 LAX"}
	if strings.Join(f.commands, "|") != strings.Join(wantCommands, "|") {
		t.Errorf("the commands run: %v", f.commands)
	}
}

// fakePorts stands for the location data: CNSHA is the airport, and the port of Shanghai for a line; CNSGH is a port of its
// own; CNSUZ has no port but a road terminal, CNTSN is an airport alone. err stands for data that does not answer.
type fakePorts struct{ err error }

func (f fakePorts) ResolveLocation(_ context.Context, q refapi.ResolveLocation) (refapi.Location, error) {
	if f.err != nil {
		return refapi.Location{}, f.err
	}
	if functions := map[string]string{"CNSUZ": "--3-----", "CNTSN": "---4----"}[q.Code]; functions != "" && q.Mode == refapi.ModeRoad {
		return refapi.Location{UNLocode: q.Code, Functions: functions}, nil
	}
	switch q.Code {
	case "CNSHA", "CNSHG":
		return refapi.Location{UNLocode: "CNSHG"}, nil
	case "SGSIN", "DEHAM", "DEBRV", "NLRTM", "CNSGH", "CNNBG":
		return refapi.Location{UNLocode: q.Code}, nil
	case "CNSUZ", "CNTSN":
		return refapi.Location{}, refapi.ErrNotForMode
	}
	return refapi.Location{}, refapi.ErrUnknownLocation
}

// 验收标准_阶段12 八 7-10 (V2.200): the carriers' code of a port is that port; a loading and a departure count at the
// movement's port of loading and a discharge at its port of discharge, by the ocean vessel, and one at a code that may be
// that port's waits (the review's H1); a vessel given by its IMO
// number alone is the movement's; a master bill typed as 2.2.0's enumeration writes it is one.
func TestTheTrackAndTraceEventsAsTheStandardHasThem(t *testing.T) {
	f := &fakeInbound{}
	in := &Inbound{SEA: f, Ports: fakePorts{}, Now: func() time.Time { return time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC) }}
	line1 := inboundConnectionRow{InboundConnection: InboundConnection{ConnectionID: "IC-1", CarrierPartyID: "line-1", Format: FormatDCSA}}
	box := func(code, at, call string) string {
		return `{"eventType":"EQUIPMENT","eventClassifierCode":"ACT","eventDateTime":"2026-12-20T08:00:00Z","equipmentEventTypeCode":"` + code +
			`","equipmentReference":"CSQU3054383","emptyIndicatorCode":"LADEN","transportCall":{"UNLocationCode":"` + at + `",` + call + `}}`
	}
	leaves := func(at, call, document string) string {
		return `{"eventType":"TRANSPORT","eventClassifierCode":"ACT","eventDateTime":"2026-12-21T08:00:00Z","transportEventTypeCode":"DEPA","transportCall":{"location":{"UNLocationCode":"` + at + `"},` + call +
			`},"documentReferences":[{"documentReferenceType":"` + document + `","documentReferenceValue":"LINU2611000457"}]}`
	}
	const (
		vessel = `"modeOfTransport":"VESSEL","exportVoyageNumber":"0123W","vessel":{"vesselIMONumber":"9811000","vesselName":"EVER GIVEN"}`
		byIMO  = `"modeOfTransport":"VESSEL","carrierVoyageNumber":"0123W","vessel":{"vesselIMONumber":"9811000"}`
		other  = `"modeOfTransport":"VESSEL","exportVoyageNumber":"0123W","vessel":{"vesselIMONumber":"9811012"}`
		barge  = `"modeOfTransport":"BARGE","exportVoyageNumber":"B7","vessel":{"vesselName":"JIANG 7"}`
	)
	for _, c := range []struct{ name, event, outcome, has, command string }{
		{"the carriers' code of Shanghai", box("GTIN", "CNSHA", vessel), InboundApplied, "CV-1", "SEA event GATE_IN_TERMINAL CV-1 CNSHG"},
		{"an inland gate", box("GTIN", "CNSUZ", vessel), InboundRecorded, "at CNSUZ, not at the movement's port of loading CNSHG", ""},
		{"a gate at another port of the country", box("GTIN", "CNSGH", vessel), InboundToDo, "at CNSGH, another port in the country of the movement's port of loading CNSHG: if it is the same port, record it by hand on the container; then dismiss the message", ""},
		{"a gate at an airport's code", box("GTIN", "CNTSN", vessel), InboundToDo, "at CNTSN, which is no port in the location data", ""},
		{"a gate where the voyage calls", box("GTIN", "CNNBG", vessel), InboundRecorded, "at CNNBG, not at the movement's port of loading CNSHG", ""},
		{"loaded at Shanghai by another code", box("LOAD", "CNSGH", vessel), InboundToDo, "at CNSGH, another port in the country of the movement's port of loading CNSHG", ""},
		{"loaded at a code that serves no port", box("LOAD", "CNTSN", vessel), InboundToDo, "at CNTSN, which is no port in the location data, and the movement's port of loading is CNSHG", ""},
		{"loaded where the voyage calls", box("LOAD", "CNNBG", vessel), InboundRecorded, "at CNNBG, not at the movement's port of loading CNSHG", ""},
		{"discharged at another port of the country", box("DISC", "DEBRV", vessel), InboundToDo, "at DEBRV, another port in the country of the movement's port of discharge DEHAM", ""},
		{"departed from Shanghai by another code", leaves("CNSGH", vessel, "TRD"), InboundToDo, "at CNSGH, another port in the country", ""},
		{"departed from a code that serves no port", leaves("CNTSN", vessel, "TRD"), InboundToDo, "at CNTSN, which is no port", ""},
		{"a port nobody knows", box("GTIN", "CNZZZ", vessel), InboundToDo, "the port CNZZZ", ""},
		{"loaded", box("LOAD", "CNSHA", vessel), InboundApplied, "OM-1", "SEA fact LOADED_ON_BOARD OM-1 EVER GIVEN 0123W"},
		{"loaded on the barge", box("LOAD", "CNSHA", barge), InboundRecorded, "a movement by BARGE", ""},
		{"loaded at the transhipment", box("LOAD", "SGSIN", vessel), InboundRecorded, "at SGSIN, not at the movement's port of loading CNSHG", ""},
		{"loaded nobody says where", box("LOAD", "", vessel), InboundToDo, "names no UN/LOCODE", ""},
		{"discharged", box("DISC", "DEHAM", vessel), InboundApplied, "OM-1", "SEA fact DISCHARGED OM-1 EVER GIVEN 0123W"},
		{"discharged at the transhipment", box("DISC", "SGSIN", vessel), InboundRecorded, "not at the movement's port of discharge DEHAM", ""},
		{"a vessel by its number", box("LOAD", "CNSHG", byIMO), InboundApplied, "OM-1", "SEA fact LOADED_ON_BOARD OM-1 EVER GIVEN 0123W"},
		{"another vessel's number", box("LOAD", "CNSHG", other), InboundToDo, "its IMO number 9811012 alone, and no leg of movement OM-1", ""},
		{"departed", leaves("CNSHA", vessel, "TRD (Transport Document)"), InboundApplied, "OM-1", "SEA fact DEPARTED OM-1 EVER GIVEN 0123W"},
		{"the barge departed", leaves("CNSHA", barge, "TRD"), InboundRecorded, "a movement by BARGE", ""},
		{"departed from the transhipment", leaves("SGSIN", vessel, "TRD"), InboundRecorded, "not at the movement's port of loading CNSHG", ""},
	} {
		f.commands = nil
		items, err := parseInbound(FormatDCSA, []byte(c.event))
		if err != nil || len(items) != 1 {
			t.Fatalf("%s: %+v %v", c.name, items, err)
		}
		got := in.convert(context.Background(), "T1", line1, "M-1", strings.Repeat("a", 64), "S-1", time.Now(), 1, items, nil)[0]
		if got.Outcome != c.outcome || !strings.Contains(got.Target+got.Reason, c.has) || strings.Join(f.commands, "|") != c.command {
			t.Errorf("%s: %+v, ran %v; want %s %q %q", c.name, got, f.commands, c.outcome, c.has, c.command)
		}
	}
	// location data that does not answer is not a port nobody knows: the message is replayed (the recheck's N3)
	for _, err := range []error{fmt.Errorf("%w: no current edition of the location reference data", refapi.ErrUnknownLocation), errors.New("connection refused")} {
		in.Ports = fakePorts{err: err}
		items, _ := parseInbound(FormatDCSA, []byte(box("LOAD", "CNSHA", vessel)))
		if got := in.convert(context.Background(), "T1", line1, "M-2", strings.Repeat("a", 64), "S-2", time.Now(), 1, items, nil)[0]; got.Outcome != InboundToDo ||
			!strings.HasPrefix(got.Reason, "the port CNSHA is not looked up, the location data does not answer (") || !strings.HasSuffix(got.Reason, "replay the message once it does") {
			t.Errorf("the location data down: %+v", got)
		}
	}
}

// 五之四 1 and 五之五 (V2.170's rechecks): unsigned requests charge no connection's budget, and nothing holds off an
// address (the entrance limits floods): a hundred failures from one address leave the next request answered as itself.
func TestTheReceivingEndsLimits(t *testing.T) {
	in := &Inbound{Now: func() time.Time { return time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC) }}
	send := func(remote string) int {
		r := httptest.NewRequest(http.MethodPost, "/v1/inbound/x/messages", strings.NewReader("{}"))
		r.SetPathValue("connection_id", "not-a-connection-id")
		r.RemoteAddr = remote + ":40000"
		w := httptest.NewRecorder()
		in.ServeHTTP(w, r)
		return w.Code
	}
	for i := range 101 {
		if code := send("203.0.113.7"); code != http.StatusUnauthorized {
			t.Fatalf("request %d: %d", i+1, code)
		}
	}
	if len(in.limits.buckets) != 0 {
		t.Fatalf("a connection charged by unsigned requests: %v", in.limits.buckets)
	}
	var l inboundLimits
	now := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	for i := range 3 {
		l.take(fmt.Sprintf("k%d", i), now, 1, 1, 2)
	}
	if len(l.buckets) != 3 || l.buckets["\x00overflow"] == nil || l.buckets["k2"] != nil { // the cap's two, and the one they share past it
		t.Fatalf("the keys past the cap share a bucket: %v", l.buckets)
	}
}
