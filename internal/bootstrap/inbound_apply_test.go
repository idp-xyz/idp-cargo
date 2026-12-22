package bootstrap

import (
	"context"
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
	"go.idp.xyz/idp-cargo/internal/kernel"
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
	return seaapi.OceanMovement{MovementID: q.MovementID, CarrierPartyID: carrier, Revision: 5, Origin: kernel.LocationCode{Scheme: kernel.UNLOCODE, Code: "CNSHG"}}, nil
}

func (f *fakeInbound) FindOceanMovementByMasterBill(_ context.Context, q seaapi.FindOceanMovementByMasterBill) (seaapi.OceanMovement, error) {
	if q.IssuerPartyID == "line-1" && q.Number == "LINU2611000457" {
		return seaapi.OceanMovement{MovementID: "OM-1", CarrierPartyID: "line-1", Revision: 5}, nil
	}
	return seaapi.OceanMovement{}, seaapi.ErrNotFound
}

func (f *fakeInbound) RecordContainerEvent(_ context.Context, cmd seaapi.RecordContainerEvent) (seaapi.Receipt, error) {
	f.commands = append(f.commands, "SEA event "+cmd.Kind+" "+cmd.VisitID)
	return seaapi.Receipt{}, nil
}

func (f *fakeInbound) RecordOceanCarrierFact(_ context.Context, cmd seaapi.RecordOceanCarrierFact) (seaapi.Receipt, error) {
	f.commands = append(f.commands, "SEA fact "+cmd.Kind+" "+cmd.MovementID)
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
	got := in.convert(context.Background(), "T1", line1, "M-1", strings.Repeat("a", 64), 1, items, nil)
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
	got = in.convert(context.Background(), "T1", mu, "F-1", strings.Repeat("b", 64), 1, items, nil)
	if got[0].Outcome != InboundApplied || got[1].Outcome != InboundToDo || !strings.Contains(got[1].Reason, "airline airline-cx's") || got[2].Outcome != InboundApplied ||
		got[2].Target != "EVT consolidation C-1" {
		t.Errorf("the air statuses: %+v", got)
	}
	wantCommands := []string{"SEA event GATE_IN_TERMINAL CV-1", "SEA fact DEPARTED OM-1", "PHY DEPARTED X-1", "EVT RECEIVED_FROM_FLIGHT CONSOLIDATION C-1 LAX"}
	if strings.Join(f.commands, "|") != strings.Join(wantCommands, "|") {
		t.Errorf("the commands run: %v", f.commands)
	}
}

// 五之四 1 (V2.170's recheck, N1): requests that fail spend their address's failure budget, which then holds the address
// off before any reading; another address is not held; a connection's own budget is charged only once its signature holds
// (here: never, no request is signed).
func TestTheReceivingEndsFailureBudget(t *testing.T) {
	in := &Inbound{Now: func() time.Time { return time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC) }}
	send := func(remote string) int {
		r := httptest.NewRequest(http.MethodPost, "/v1/inbound/x/messages", strings.NewReader("{}"))
		r.SetPathValue("connection_id", "not-a-connection-id")
		r.RemoteAddr = remote + ":40000"
		w := httptest.NewRecorder()
		in.ServeHTTP(w, r)
		return w.Code
	}
	for i := range 100 {
		if code := send("203.0.113.7"); code != http.StatusUnauthorized {
			t.Fatalf("request %d: %d", i+1, code)
		}
	}
	if code := send("203.0.113.7"); code != http.StatusTooManyRequests {
		t.Fatalf("the 101st failing request: %d", code)
	}
	if code := send("198.51.100.9"); code != http.StatusUnauthorized {
		t.Fatalf("another address: %d", code)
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
