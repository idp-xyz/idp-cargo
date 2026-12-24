package domain

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// A one-step operation's record (V2.114): what it is started with, its steps in order, a refusal stopping it and the
// next attempt running it again, the end, and the abandonment by whoever asked for it.
func TestAOneStepOperationGoesStepByStep(t *testing.T) {
	at := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	sha := strings.Repeat("a", 64)
	request := OperationRequest{Kind: OperationChangeConsolidation, RequestSHA256: sha, Request: `{"ShipmentID":"SH-1"}`, ConsolidationID: "C-1", ToConsolidation: "C-2", Shipments: []ShipmentID{"SH-1"},
		Steps: []PlannedStep{{ModulePHY, "TransferHouse", "SH-1"}, {ModuleFUL, "RecordConsolAttachment", "SH-1"}}}
	for name, change := range map[string]func(*OperationRequest){
		"no steps":                                  func(r *OperationRequest) { r.Steps = nil },
		"an unknown module":                         func(r *OperationRequest) { r.Steps[0].Module = "DOC" },
		"a change without its target":               func(r *OperationRequest) { r.ToConsolidation = "" },
		"an attach with a target":                   func(r *OperationRequest) { r.Kind = OperationAttach },
		"a shipment twice":                          func(r *OperationRequest) { r.Shipments = []ShipmentID{"SH-1", "SH-1"} },
		"a short request digest":                    func(r *OperationRequest) { r.RequestSHA256 = "abc" },
		"a change naming a target booking (V2.136)": func(r *OperationRequest) { r.ToBooking = "BK-2" },
		"no request (V2.189)":                       func(r *OperationRequest) { r.Request = "" },
		"a request that is no JSON object":          func(r *OperationRequest) { r.Request = `["SH-1"]` },
		"a request that is null":                    func(r *OperationRequest) { r.Request = "null" },
	} {
		r := request
		r.Steps = append([]PlannedStep(nil), request.Steps...)
		change(&r)
		if _, err := StartOperation("T", "OP-1", r, "ops-1", at); !errors.Is(err, ErrInvalidOperation) {
			t.Errorf("%s: %v", name, err)
		}
	}
	o, err := StartOperation("T", "OP-1", request, "ops-1", at)
	if err != nil {
		t.Fatal(err)
	}
	if err = o.Same(OperationChangeConsolidation, strings.Repeat("b", 64)); !errors.Is(err, ErrOtherRequest) {
		t.Fatalf("another request: %v", err)
	}
	if err = o.Issue(2, "c-2", "{}", "ops-1", at); !errors.Is(err, ErrStepOutOfOrder) {
		t.Fatalf("step 2 first: %v", err)
	}
	if err = o.Complete(1, at); !errors.Is(err, ErrInvalidOperation) {
		t.Fatalf("done before issued: %v", err)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(o.Issue(1, "c-1", "{}", "ops-1", at))
	must(o.Complete(1, at))
	must(o.Issue(2, "c-2", "{}", "ops-2", at.Add(time.Minute)))
	if err = o.Refuse(2, " ", false, at); !errors.Is(err, ErrInvalidOperation) {
		t.Fatalf("a refusal without its reason: %v", err)
	}
	must(o.Refuse(2, "FUL: no live entry", false, at.Add(time.Minute)))
	if st := o.State(); st.State != OperationStopped || st.Steps[1].State != StepRefused || st.Steps[1].IssuedBy != "ops-2" {
		t.Fatalf("stopped: %+v", st)
	}
	if err = o.Issue(2, "c-2", "{}", "ops-1", at.Add(time.Minute)); !errors.Is(err, ErrInvalidOperation) {
		t.Fatalf("the next attempt under the same command: %v", err)
	}
	if err = o.Issue(2, "c-2b", "{}", "ops-1", at); !errors.Is(err, ErrInvalidOperation) {
		t.Fatalf("an attempt dated before the refusal: %v", err)
	}
	must(o.Issue(2, "c-2b", "{}", "ops-1", at.Add(2*time.Minute)))
	if st := o.State(); st.State != OperationRunning || st.Steps[1].Attempt != 2 || st.Steps[1].Refusal != "" {
		t.Fatalf("running again: %+v", st)
	}
	// refused, and its next attempt follows at once (V2.189's recheck, N3): nobody is told that the operation stopped
	must(o.Refuse(2, "FUL: the shipment changed meanwhile", true, at.Add(2*time.Minute)))
	if st, events := o.State(), o.Pending(); st.State != OperationStopped || st.Steps[1].State != StepRefused || len(events) != 1 {
		t.Fatalf("refused, to be tried again: %+v %+v", st, events)
	}
	must(o.Issue(2, "c-2c", "{}", "ops-1", at.Add(2*time.Minute)))
	must(o.Complete(2, at.Add(2*time.Minute)))
	if st, events := o.State(), o.Pending(); st.State != OperationDone || len(events) != 2 || events[1].Type != eventOperationDone {
		t.Fatalf("done: %+v %+v", st, events)
	}
	if err = o.Abandon("late", "ops-1", false, at.Add(3*time.Minute)); !errors.Is(err, ErrOperationClosed) {
		t.Fatalf("a done operation abandoned: %v", err)
	}

	p, _ := StartOperation("T", "OP-2", request, "ops-1", at)
	if err = p.Abandon("the customer cancelled", "ops-2", false, at); !errors.Is(err, ErrInvalidOperation) {
		t.Fatalf("abandoned by someone else: %v", err)
	}
	must(p.Abandon("the customer cancelled", "ops-1", false, at))
	if p.State().OnBehalf {
		t.Fatal("abandoned by whoever asked for it, on behalf")
	}
	q, _ := StartOperation("T", "OP-3", request, "ops-1", at)
	must(q.Abandon("ops-1 is away; the customer cancelled", "lead-1", true, at)) // a supervisor, whom the caller found allowed
	if st := q.State(); st.State != OperationAbandoned || st.AbandonedBy != "lead-1" || !st.OnBehalf {
		t.Fatalf("abandoned on behalf: %+v", st)
	}
	if err = p.Issue(1, "c-1", "{}", "ops-1", at); !errors.Is(err, ErrOperationClosed) {
		t.Fatalf("a step of an abandoned operation: %v", err)
	}
}

// The splits of a house (V2.115) may name the consolidation the rest goes to, never the one they act on; an attach or a
// booking change names none.
func TestASplitMayNameTheConsolidationTheRestGoesTo(t *testing.T) {
	at := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	request := func(kind OperationKind, to string) OperationRequest {
		return OperationRequest{Kind: kind, RequestSHA256: strings.Repeat("a", 64), Request: "{}", ConsolidationID: "C-1", ToConsolidation: to, Shipments: []ShipmentID{"SH-1", "SH-1B"},
			Steps: []PlannedStep{{ModuleFUL, "ChangeShipmentPart", "SH-1"}, {ModuleCOM, "ReserveObligationForFulfillment", "SH-1B"}}}
	}
	for _, kind := range []OperationKind{OperationShortShip, OperationReplanOffloaded} {
		for _, to := range []string{"", "C-2"} {
			if _, err := StartOperation("T", "OP-1", request(kind, to), "ops-1", at); err != nil {
				t.Errorf("%s to %q: %v", kind, to, err)
			}
		}
		if _, err := StartOperation("T", "OP-1", request(kind, "C-1"), "ops-1", at); !errors.Is(err, ErrInvalidOperation) {
			t.Errorf("%s to its own consolidation: %v", kind, err)
		}
	}
	if _, err := StartOperation("T", "OP-1", request(OperationAttach, "C-2"), "ops-1", at); !errors.Is(err, ErrInvalidOperation) {
		t.Errorf("an attach naming another consolidation: %v", err)
	}
}

// V2.136 (SP-L2): a split names the booking its rest is linked to, within the consolidation as to another one.
func TestASplitNamesTheBookingOfItsRest(t *testing.T) {
	at := time.Date(2026, 12, 9, 8, 0, 0, 0, time.UTC)
	r := OperationRequest{Kind: OperationReplanOffloaded, RequestSHA256: strings.Repeat("a", 64), Request: "{}", ConsolidationID: "C-1", ToBooking: "BK-2",
		Shipments: []ShipmentID{"SH-1", "SH-1B"}, Steps: []PlannedStep{{ModulePHY, "AttachSplitHouse", "SH-1B"}}}
	o, err := StartOperation("T", "OP-1", r, "ops-1", at)
	if err != nil || o.State().ToBooking != "BK-2" || o.State().ToConsolidation != "" {
		t.Fatalf("a split within the consolidation to BK-2: %+v %v", o, err)
	}
}
