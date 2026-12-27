package bootstrap

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
	"go.idp.xyz/idp-cargo/internal/kernel"
	refapi "go.idp.xyz/idp-cargo/internal/reference/api"
)

type fakeBOOK struct {
	bookings map[string]bookapi.CarrierBooking
	refs     map[string]string // type/value -> booking
	commands []string
	confirm  bookapi.RecordCarrierConfirmation
	refuse   error
}

func (f *fakeBOOK) GetCarrierBooking(_ context.Context, q bookapi.GetCarrierBooking) (bookapi.CarrierBooking, error) {
	if b, ok := f.bookings[q.BookingID]; ok {
		return b, nil
	}
	return bookapi.CarrierBooking{}, bookapi.ErrNotFound
}

func (f *fakeBOOK) FindBookingByCarrierReference(_ context.Context, q bookapi.FindBookingByCarrierReference) (bookapi.CarrierBooking, error) {
	if id, ok := f.refs[q.Type+"/"+q.Value]; ok && f.bookings[id].CarrierPartyID == q.CarrierPartyID {
		return f.bookings[id], nil
	}
	return bookapi.CarrierBooking{}, bookapi.ErrNotFound
}

func (f *fakeBOOK) record(kind, booking string, a bookapi.Answer) (bookapi.Receipt, error) {
	if f.refuse != nil {
		return bookapi.Receipt{}, f.refuse
	}
	refs := ""
	for _, r := range a.References {
		refs += " " + r.Type + "=" + r.Value
	}
	f.commands = append(f.commands, fmt.Sprintf("%s %s%s %s|%s|%s", kind, booking, refs, a.Channel, a.Evidence.StorageID, a.ReasonText))
	return bookapi.Receipt{}, nil
}

func (f *fakeBOOK) RecordCarrierAcknowledgement(_ context.Context, c bookapi.RecordCarrierAcknowledgement) (bookapi.Receipt, error) {
	return f.record("ACK", c.BookingID, c.Answer)
}
func (f *fakeBOOK) RecordCarrierConfirmation(_ context.Context, c bookapi.RecordCarrierConfirmation) (bookapi.Receipt, error) {
	f.confirm = c
	return f.record("CONFIRM", c.BookingID, c.Answer)
}
func (f *fakeBOOK) RecordCarrierRejection(_ context.Context, c bookapi.RecordCarrierRejection) (bookapi.Receipt, error) {
	return f.record("REJECT", c.BookingID, c.Answer)
}
func (f *fakeBOOK) RecordCarrierDecline(_ context.Context, c bookapi.RecordCarrierDecline) (bookapi.Receipt, error) {
	return f.record("DECLINE", c.BookingID, c.Answer)
}

// 验收标准_阶段10 四 1 (V2.174): a carrier's DCSA booking notification reaches only a booking of the connection's carrier,
// found by its booking number, its request reference or Cargo's booking id as the forwarder's reference; RECEIVED,
// REJECTED and DECLINED are recorded with the message as their evidence; CONFIRMED is recorded only when it lines up
// with the request, and otherwise waits with what the carrier confirmed; a reply the booking has had already is recorded
// only; the statuses that ask something of the operator wait.
func TestTheCarriersBookingReplies(t *testing.T) {
	request := bookapi.RequestVersion{Capacity: bookapi.Capacity{Equipment: []bookapi.Equipment{{SizeType: "22G1", Count: 2}, {SizeType: "45G1", Count: 1}}}}
	f := &fakeBOOK{bookings: map[string]bookapi.CarrierBooking{
		"BK-1": {BookingID: "BK-1", CarrierPartyID: "line-1", Kind: bookapi.KindSeaLCLConsolEquipment, Status: bookapi.StatusRequested, Revision: 2, Request: request},
		"BK-2": {BookingID: "BK-2", CarrierPartyID: "line-1", Kind: bookapi.KindSeaLCLConsolEquipment, Status: bookapi.StatusAcknowledged, Revision: 3, Request: request},
		"BK-3": {BookingID: "BK-3", CarrierPartyID: "line-1", Kind: bookapi.KindSeaLCLConsolEquipment, Status: bookapi.StatusConfirmed, Revision: 4, Request: request,
			Capacity: bookapi.CapacityVersion{Version: 1, Lines: []bookapi.CapacityLineView{{Line: 1, CarrierReference: "LINU-3",
				Capacity: bookapi.Capacity{Equipment: []bookapi.Equipment{{SizeType: "22G1", Count: 2}, {SizeType: "45G1", Count: 1}}},
				Legs: []bookapi.CapacityLeg{{Loading: bookapi.ResolvedLocation{Code: unlocode("CNSHA")}, Discharge: bookapi.ResolvedLocation{Code: unlocode("DEHAM")},
					Vessel: "EVER GIVEN", Voyage: "0123W", ETD: time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC), ETA: time.Date(2027, 1, 30, 5, 0, 0, 0, time.UTC),
					CutOffs: []bookapi.CutOff{{Kind: bookapi.CutOffVGM, At: time.Date(2026, 12, 29, 4, 0, 0, 0, time.UTC), TimeZone: "Etc/GMT-8"}}}}}}}},
		"BK-9": {BookingID: "BK-9", CarrierPartyID: "line-2", Kind: bookapi.KindSeaLCLConsolEquipment, Status: bookapi.StatusRequested, Revision: 2, Request: request},
	}, refs: map[string]string{"CARRIER_REQUEST_ACK/REQ-2": "BK-2", "BOOKING_NUMBER/LINU-3": "BK-3"}}
	in := &Inbound{BOOK: f, Now: func() time.Time { return time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC) }}
	line1 := inboundConnectionRow{InboundConnection: InboundConnection{ConnectionID: "IC-B", CarrierPartyID: "line-1", Format: FormatDCSABooking}}
	confirmed := func(ref, equipment, cutOffs, etd string) string {
		return `{"bookingStatus":"CONFIRMED","carrierBookingReference":"` + ref + `","booking":{"references":[{"type":"FF","value":"BK-2"}],
		  "confirmedEquipments":[` + equipment + `],
		  "transportPlan":[{"transportPlanStage":"PRC","transportPlanStageSequenceNumber":1,"modeOfTransport":"TRUCK","loadLocation":{"UNLocationCode":"CNNBO"},"dischargeLocation":{"UNLocationCode":"CNSHA"}},
		    {"transportPlanStage":"MNC","transportPlanStageSequenceNumber":2,"modeOfTransport":"VESSEL","loadLocation":{"UNLocationCode":"CNSHA"},"dischargeLocation":{"UNLocationCode":"DEHAM"},
		     "plannedDepartureDate":"` + etd + `","plannedArrivalDate":"2027-01-30T06:00:00+01:00","vesselName":"EVER GIVEN","carrierExportVoyageNumber":"0123W"}],
		  "shipmentCutOffTimes":[` + cutOffs + `]}}`
	}
	two := `{"ISOEquipmentCode":"22G1","units":2},{"ISOEquipmentCode":"45G1","units":1}`
	vgm := `{"cutOffDateTimeCode":"VCO","cutOffDateTime":"2026-12-29T12:00:00+08:00"}`
	body := `[{"specversion":"1.0","type":"org.dcsa.booking.v2","time":"2026-12-22T09:00:00Z","data":{"bookingStatus":"RECEIVED","carrierBookingRequestReference":"REQ-1",
	     "booking":{"references":[{"type":"FF","value":"BK-1"}]}}},
	  {"bookingStatus":"RECEIVED","booking":{"references":[{"type":"FF","value":"BK-9"}]}},
	  {"bookingStatus":"REJECTED","carrierBookingRequestReference":"REQ-2","feedbacks":[{"code":"NO_SPACE","message":"no space on the vessel"}]},
	  {"bookingStatus":"DECLINED","carrierBookingReference":"LINU-3","reason":"vessel omitted"},
	  {"bookingStatus":"RECEIVED","carrierBookingRequestReference":"REQ-2"},
	  ` + confirmed("LINU-2", two, vgm, "2026-12-30T18:00:00+08:00") + `,
	  ` + confirmed("LINU-2", `{"ISOEquipmentCode":"22G1","units":1}`, vgm, "2026-12-30T18:00:00+08:00") + `,
	  ` + confirmed("LINU-2", two, `{"cutOffDateTimeCode":"ECP","cutOffDateTime":"2026-12-25T12:00:00+08:00"}`, "2026-12-30T18:00:00+08:00") + `,
	  ` + confirmed("LINU-2", two, vgm, "2026-12-30") + `,
	  ` + confirmed("LINU-2", two, vgm+","+vgm, "2026-12-30T18:00:00+08:00") + `,
	  {"bookingStatus":"PENDING_UPDATE","carrierBookingRequestReference":"REQ-2","feedbacks":[{"message":"the commodity's HS code"}]},
	  {"bookingStatus":"COMPLETED","carrierBookingReference":"LINU-3"},
	  {"bookingStatus":"MAYBE","carrierBookingReference":"LINU-3"},
	  {"bookingStatus":"RECEIVED","booking":{"references":[{"type":"FF","value":"BK-404"}]}}]`
	items, err := parseInbound(FormatDCSABooking, []byte(body))
	if err != nil {
		t.Fatal(err)
	}
	got := in.convert(context.Background(), "T1", line1, "M-1", strings.Repeat("c", 64), "STORE-1", time.Date(2026, 12, 22, 9, 1, 0, 0, time.UTC), 1, items, nil)
	want := []struct{ outcome, has string }{
		{InboundApplied, "BOOK booking BK-1"},
		{InboundToDo, "booking BK-9 is carrier line-2's"},
		{InboundApplied, "BOOK booking BK-2"},
		{InboundApplied, "BOOK booking BK-3"},
		{InboundRecorded, "booking BK-2 is ACKNOWLEDGED already"},
		{InboundApplied, "BOOK booking BK-2"},
		{InboundToDo, "the equipment confirmed is not the equipment asked for; the carrier confirms booking number LINU-2, equipment 1x22G1"},
		{InboundToDo, "cut-off ECP, which BOOK has no kind for"},
		{InboundToDo, "leg CNSHA-DEHAM has dates without times: enter the times by hand; the carrier confirms booking number LINU-2, equipment 2x22G1 1x45G1, legs CNSHA-DEHAM EVER GIVEN 0123W ETD 2026-12-30 ETA"},
		{InboundToDo, "cut-off VCO given twice"},
		{InboundToDo, "the carrier asks for an update of the booking request: the commodity's HS code"},
		{InboundRecorded, "COMPLETED changes nothing"},
		{InboundToDo, `"MAYBE" is not DCSA Booking 2.0's`},
		{InboundToDo, "BOOK has no booking of carrier line-1"},
	}
	if len(got) != len(want) {
		t.Fatalf("%d events: %+v", len(got), got)
	}
	for i, w := range want {
		if got[i].Outcome != w.outcome || !strings.Contains(got[i].Target+got[i].Reason, w.has) || (got[i].Outcome != InboundApplied) != (got[i].Target == "") {
			t.Errorf("event %d: %+v, want %s %q", i+1, got[i], w.outcome, w.has)
		}
	}
	if strings.Join(f.commands, "\n") != strings.Join([]string{
		"ACK BK-1 CARRIER_REQUEST_ACK=REQ-1 CARRIER_PORTAL|STORE-1|",
		"REJECT BK-2 CARRIER_PORTAL|STORE-1|NO_SPACE no space on the vessel",
		"DECLINE BK-3 CARRIER_PORTAL|STORE-1|vessel omitted",
		"CONFIRM BK-2 BOOKING_NUMBER=LINU-2 CARRIER_PORTAL|STORE-1|",
	}, "\n") {
		t.Fatalf("BOOK's commands:\n%s", strings.Join(f.commands, "\n"))
	}
	c := f.confirm
	if len(c.Lines) != 1 || len(c.Lines[0].Legs) != 1 || c.Lines[0].CarrierReference != "LINU-2" || c.ExpectedRevision != 3 || c.Answer.Evidence.SHA256 != strings.Repeat("c", 64) ||
		!c.Answer.Evidence.CapturedAt.Equal(time.Date(2026, 12, 22, 9, 1, 0, 0, time.UTC)) {
		t.Fatalf("the confirmation: %+v", c)
	}
	leg := c.Lines[0].Legs[0]
	if leg.Loading != (kernel.LocationCode{Scheme: kernel.UNLOCODE, Code: "CNSHA"}) || leg.Vessel != "EVER GIVEN" || leg.Voyage != "0123W" ||
		!leg.ETD.Equal(time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)) || len(leg.CutOffs) != 1 || leg.CutOffs[0].Kind != bookapi.CutOffVGM ||
		leg.CutOffs[0].TimeZone != "Etc/GMT-8" || !leg.CutOffs[0].At.Equal(time.Date(2026, 12, 29, 4, 0, 0, 0, time.UTC)) {
		t.Fatalf("the confirmed leg: %+v", leg)
	}

	// a refusal of BOOK's waits with what the carrier confirmed; the same confirmation of a booking confirmed already is
	// recorded only, another waits as the carrier's change (the review's M1)
	f.refuse, f.commands = errors.New("book: invalid capacity: line 1 runs from CNSHA to DEHAM, the request from CNSHA to NLRTM"), nil
	items, _ = parseInbound(FormatDCSABooking, []byte(confirmed("LINU-2", two, vgm, "2026-12-30T18:00:00+08:00")))
	got = in.convert(context.Background(), "T1", line1, "M-2", strings.Repeat("d", 64), "STORE-2", time.Now(), 1, items, nil)
	if got[0].Outcome != InboundToDo || !strings.Contains(got[0].Reason, "BOOK refused it on booking BK-2: book: invalid capacity") ||
		!strings.Contains(got[0].Reason, "legs CNSHA-DEHAM EVER GIVEN 0123W") || !strings.Contains(got[0].Reason, "POST /v1/bookings/BK-2/confirmation") {
		t.Fatalf("BOOK's refusal: %+v", got[0])
	}
	// however long the answer is, what it is about and what a person has to do stay whole (V2.195's review, L2)
	f.refuse = errors.New("book: invalid capacity: " + strings.Repeat("要求", 400))
	items, _ = parseInbound(FormatDCSABooking, []byte(confirmed("LINU-2", two, vgm, "2026-12-30T18:00:00+08:00")))
	got = in.convert(context.Background(), "T1", line1, "M-2b", strings.Repeat("d", 64), "STORE-2b", time.Now(), 1, items, nil)
	if x := got[0].Reason; len(x) > 990 || len(x) < 900 || !utf8.ValidString(x) || !strings.HasPrefix(x, "BOOK refused it on booking BK-2: book: invalid capacity") ||
		!strings.HasSuffix(x, "; record the confirmation by hand (POST /v1/bookings/BK-2/confirmation)") {
		t.Fatalf("a long refusal, %d bytes: %s", len(x), x)
	}
	f.refuse = nil
	items, _ = parseInbound(FormatDCSABooking, []byte(strings.Replace(confirmed("LINU-3", two, vgm, "2026-12-30T18:00:00+08:00"), `"value":"BK-2"`, `"value":"BK-3"`, 1)))
	got = in.convert(context.Background(), "T1", line1, "M-3", strings.Repeat("e", 64), "STORE-3", time.Now(), 1, items, nil)
	if got[0].Outcome != InboundRecorded || len(f.commands) != 0 {
		t.Fatalf("the same confirmation of a confirmed booking: %+v %v", got[0], f.commands)
	}
	rolled := strings.Replace(strings.Replace(confirmed("LINU-3", two, vgm, "2027-01-06T18:00:00+08:00"), `"value":"BK-2"`, `"value":"BK-3"`, 1), "EVER GIVEN", "EVER GLORY", 1)
	items, _ = parseInbound(FormatDCSABooking, []byte(rolled))
	got = in.convert(context.Background(), "T1", line1, "M-4", strings.Repeat("f", 64), "STORE-4", time.Now(), 1, items, nil)
	if got[0].Outcome != InboundToDo || !strings.Contains(got[0].Reason, "the carrier's confirmation differs (leg 1") || !strings.Contains(got[0].Reason, "carrier-change") ||
		len(f.commands) != 0 {
		t.Fatalf("a rolled confirmation of a confirmed booking: %+v %v", got[0], f.commands)
	}

	// the recheck's N1: the same booking number, equipment, vessel, voyage and departure, but the cut-off or the arrival moved
	for body, want := range map[string]string{
		strings.Replace(strings.Replace(confirmed("LINU-3", two, `{"cutOffDateTimeCode":"VCO","cutOffDateTime":"2026-12-28T12:00:00+08:00"}`, "2026-12-30T18:00:00+08:00"),
			`"value":"BK-2"`, `"value":"BK-3"`, 1), "", "", 0): "cut-off VGM 2026-12-28T12:00:00+08:00, in force 2026-12-29T04:00:00Z",
		strings.Replace(strings.Replace(confirmed("LINU-3", two, vgm, "2026-12-30T18:00:00+08:00"), `"value":"BK-2"`, `"value":"BK-3"`, 1),
			"2027-01-30T06:00:00+01:00", "2027-02-04T06:00:00+01:00", 1): "ETA 2027-02-04T06:00:00+01:00, in force 2027-01-30T05:00:00Z",
	} {
		items, _ = parseInbound(FormatDCSABooking, []byte(body))
		got = in.convert(context.Background(), "T1", line1, "M-4b", strings.Repeat("e", 64), "STORE-4b", time.Now(), 1, items, nil)
		if got[0].Outcome != InboundToDo || !strings.Contains(got[0].Reason, want) || !strings.Contains(got[0].Reason, "/carrier-change") {
			t.Errorf("a confirmation that moved: %+v, want %q", got[0], want)
		}
	}
	// the recheck's N2: a confirmation of a booking asked to change names the change's confirmation; of a terminal one it waits
	held := f.bookings["BK-3"]
	held.Status = bookapi.StatusChangeRequested
	f.bookings["BK-3"] = held
	items, _ = parseInbound(FormatDCSABooking, []byte(rolled))
	if got = in.convert(context.Background(), "T1", line1, "M-4c", strings.Repeat("d", 64), "STORE-4c", time.Now(), 1, items, nil); got[0].Outcome != InboundToDo ||
		!strings.Contains(got[0].Reason, "/change-confirmed") {
		t.Fatalf("a confirmation of a booking asked to change: %+v", got[0])
	}
	held.Status = bookapi.StatusDeclinedByCarrier
	f.bookings["BK-3"] = held
	items, _ = parseInbound(FormatDCSABooking, []byte(strings.Replace(confirmed("LINU-3", two, vgm, "2026-12-30T18:00:00+08:00"), `"value":"BK-2"`, `"value":"BK-3"`, 1)))
	if got = in.convert(context.Background(), "T1", line1, "M-4d", strings.Repeat("c", 64), "STORE-4d", time.Now(), 1, items, nil); got[0].Outcome != InboundToDo ||
		!strings.Contains(got[0].Reason, "is DECLINED_BY_CARRIER, and the carrier confirms it") {
		t.Fatalf("a confirmation of a declined booking: %+v", got[0])
	}

	// the review's M2: a first confirmation on another vessel, voyage or date than the request named waits
	asked := f.bookings["BK-2"]
	asked.Request.Legs = []bookapi.ResolvedLeg{{Loading: bookapi.ResolvedLocation{Code: unlocode("CNSHA")}, Discharge: bookapi.ResolvedLocation{Code: unlocode("DEHAM")},
		Vessel: "EVER GIVEN", Voyage: "0123W", DepartureDate: "2026-12-30"}}
	f.bookings["BK-2"] = asked
	for body, want := range map[string]string{
		strings.Replace(confirmed("LINU-2", two, vgm, "2026-12-30T18:00:00+08:00"), "EVER GIVEN", "EVER GLORY", 1): "on EVER GLORY, the request named EVER GIVEN",
		strings.Replace(confirmed("LINU-2", two, vgm, "2026-12-30T18:00:00+08:00"), "0123W", "0130W", 1):           "on voyage 0130W, the request named 0123W",
		confirmed("LINU-2", two, vgm, "2026-12-31T01:00:00+08:00"):                                                 "departs 2026-12-31, the request asked 2026-12-30",
	} {
		items, _ = parseInbound(FormatDCSABooking, []byte(body))
		got = in.convert(context.Background(), "T1", line1, "M-5", strings.Repeat("a", 64), "STORE-5", time.Now(), 1, items, nil)
		if got[0].Outcome != InboundToDo || !strings.Contains(got[0].Reason, want) {
			t.Errorf("a confirmation other than asked: %+v, want %q", got[0], want)
		}
	}
	items, _ = parseInbound(FormatDCSABooking, []byte(confirmed("LINU-2", two, vgm, "2026-12-30T18:00:00+08:00")))
	if got = in.convert(context.Background(), "T1", line1, "M-6", strings.Repeat("b", 64), "STORE-6", time.Now(), 1, items, nil); got[0].Outcome != InboundApplied {
		t.Fatalf("the confirmation as asked: %+v", got[0])
	}

	// the review's L1, L2, L3: a lower-case reference found; a request reference past 100 characters left off; an FF of
	// another carrier's booking does not end the search
	f.commands = nil
	f.refs["CARRIER_REQUEST_ACK/REQ-7"] = "BK-1"
	b1 := f.bookings["BK-1"]
	b1.Status = bookapi.StatusRequested
	f.bookings["BK-1"] = b1
	items, _ = parseInbound(FormatDCSABooking, []byte(`[{"bookingStatus":"RECEIVED","carrierBookingRequestReference":"req-7"},
	  {"bookingStatus":"RECEIVED","carrierBookingRequestReference":"`+strings.Repeat("R", 101)+`","booking":{"references":[{"type":"FF","value":"BK-9"},{"type":"FF","value":"BK-1"}]}}]`))
	got = in.convert(context.Background(), "T1", line1, "M-7", strings.Repeat("c", 64), "STORE-7", time.Now(), 1, items, nil)
	if got[0].Outcome != InboundApplied || got[1].Outcome != InboundApplied || len(f.commands) != 2 || strings.Contains(f.commands[1], "RRRR") {
		t.Fatalf("lower case, a long reference, another carrier's FF first: %+v %v", got, f.commands)
	}
	if z := offsetZone(time.Date(2026, 1, 1, 0, 0, 0, 0, time.FixedZone("IST", 5*3600+1800))); z != "" {
		t.Fatalf("a half-hour offset: %q", z)
	}
	if z := offsetZone(time.Date(2026, 1, 1, 0, 0, 0, 0, time.FixedZone("", -5*3600))); z != "Etc/GMT+5" {
		t.Fatalf("UTC-5: %q", z)
	}
}

// 验收标准_阶段12 八 1-6 (V2.200): a notification as DCSA Booking 2.0.4 defines it, its dates without times, the booking id
// back as the customer's reference (CR), a request reference of 100 characters, the main carriage without its mode; what
// became of an amendment or a cancellation asked for, once, while BOOK waits for it; a light notification.
func TestTheCarriersBookingRepliesAsTheStandardHasThem(t *testing.T) {
	asked := bookapi.RequestVersion{Capacity: bookapi.Capacity{Equipment: []bookapi.Equipment{{SizeType: "22G1", Count: 2}}},
		Legs: []bookapi.ResolvedLeg{{Loading: bookapi.ResolvedLocation{Code: unlocode("CNSHG")}, Discharge: bookapi.ResolvedLocation{Code: unlocode("DEHAM")}, DepartureDate: "2026-12-30"}}}
	// 23:30 on 30 December in Shanghai; 05:00 UTC on 30 January
	inForce := bookapi.CapacityVersion{Version: 1, Lines: []bookapi.CapacityLineView{{Line: 1, CarrierReference: "LINU-3", Capacity: asked.Capacity,
		Legs: []bookapi.CapacityLeg{{Loading: bookapi.ResolvedLocation{Code: unlocode("CNSHG")}, Discharge: bookapi.ResolvedLocation{Code: unlocode("DEHAM")}, Vessel: "EVER GIVEN", Voyage: "0123W",
			ETD: time.Date(2026, 12, 30, 15, 30, 0, 0, time.UTC), ETA: time.Date(2027, 1, 30, 5, 0, 0, 0, time.UTC)}}}}}
	f := &fakeBOOK{bookings: map[string]bookapi.CarrierBooking{
		"BK-1": {BookingID: "BK-1", CarrierPartyID: "line-1", Kind: bookapi.KindSeaLCLConsolEquipment, Status: bookapi.StatusRequested, Revision: 2, Request: asked},
		"BK-3": {BookingID: "BK-3", CarrierPartyID: "line-1", Kind: bookapi.KindSeaLCLConsolEquipment, Status: bookapi.StatusConfirmed, Revision: 4, Request: asked, Capacity: inForce},
	}, refs: map[string]string{"BOOKING_NUMBER/LINU-3": "BK-3"}}
	var log bytes.Buffer
	in := &Inbound{BOOK: f, Ports: fakePorts{}, Now: func() time.Time { return time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC) }, Logger: slog.New(slog.NewTextHandler(&log, nil))}
	line1 := inboundConnectionRow{InboundConnection: InboundConnection{ConnectionID: "IC-B", CarrierPartyID: "line-1", Format: FormatDCSABooking}}
	send := func(body string) InboundEvent {
		t.Helper()
		items, err := parseInbound(FormatDCSABooking, []byte(body))
		if err != nil || len(items) != 1 {
			t.Fatalf("%v: %s", err, body)
		}
		return in.convert(context.Background(), "T1", line1, "M-1", strings.Repeat("c", 64), "STORE-1", time.Now(), 1, items, nil)[0]
	}
	note := func(more, booking string) string {
		return `{"specversion":"1.0","type":"org.dcsa.booking.v2","time":"2026-12-22T09:00:00Z","data":{"bookingStatus":"CONFIRMED","carrierBookingReference":"LINU-3"` + more + booking + `}}`
	}
	full := func(etd, eta string) string {
		return `,"booking":{"references":[{"type":"CR","value":"BK-1"}],"confirmedEquipments":[{"ISOEquipmentCode":"22G1","units":2}],
		  "transportPlan":[{"transportPlanStage":"MNC","transportPlanStageSequenceNumber":1,"loadLocation":{"UNLocationCode":"CNSHA"},"dischargeLocation":{"UNLocationCode":"DEHAM"},
		    "plannedDepartureDate":"` + etd + `","plannedArrivalDate":"` + eta + `","vesselName":"EVER GIVEN","carrierExportVoyageNumber":"0123W"}]}`
	}
	want := func(name string, got InboundEvent, outcome, has string) {
		t.Helper()
		if got.Outcome != outcome || !strings.Contains(got.Target+got.Reason, has) {
			t.Errorf("%s: %+v, want %s %q", name, got, outcome, has)
		}
	}

	long := strings.Repeat("24595eb0-5cfc-4381-9c3a-", 4) + "cedc"
	want("received", send(`{"bookingStatus":"RECEIVED","carrierBookingRequestReference":"`+long+`","booking":{"references":[{"type":"CR","value":"BK-1"}]}}`), InboundApplied, "BOOK booking BK-1")
	if len(long) != 100 || len(f.commands) != 1 || !strings.Contains(f.commands[0], "CARRIER_REQUEST_ACK="+long) {
		t.Fatalf("a request reference of %d characters: %v", len(long), f.commands)
	}
	f.commands = nil

	// a first confirmation: the dates are said, and nobody makes a time up
	first := strings.Replace(note("", full("2026-12-30", "2027-01-30")), "LINU-3", "LINU-1", 1)
	want("a first confirmation", send(first), InboundToDo, "leg CNSHA-DEHAM has dates without times: enter the times by hand; the carrier confirms booking number LINU-1, "+
		"equipment 2x22G1, legs CNSHA-DEHAM EVER GIVEN 0123W ETD 2026-12-30 ETA 2027-01-30; record the confirmation by hand (POST /v1/bookings/BK-1/confirmation)")
	want("another day than asked", send(strings.Replace(first, "2026-12-30", "2026-12-31", 1)), InboundToDo, "departs 2026-12-31, the request asked 2026-12-30")
	want("no date", send(strings.Replace(first, "2026-12-30", "1970-01-01", 1)), InboundToDo, "leg CNSHA-DEHAM has no departure date; ")

	// in force: the same days are the same confirmation, another day the carrier's change
	want("the same days", send(note("", full("2026-12-30", "2027-01-30"))), InboundRecorded, "holds this confirmation already")
	want("the next day", send(note("", full("2026-12-31", "2027-01-30"))), InboundToDo, "ETD 2026-12-31, in force CNSHG-DEHAM EVER GIVEN 0123W ETD 2026-12-30T15:30:00Z")
	want("the arrival a week later", send(note("", full("2026-12-30", "2027-02-06"))), InboundToDo, "ETA 2027-02-06, in force 2027-01-30T05:00:00Z")
	want("no date any more", send(note("", full("1970-01-01", "1970-01-01"))), InboundToDo, "ETD none, in force")

	// the answers to what was asked for, once each: while BOOK waits
	booking := f.bookings["BK-3"]
	at := func(status string) {
		booking.Status = status
		f.bookings["BK-3"] = booking
	}
	declined := note(`,"amendedBookingStatus":"AMENDMENT_DECLINED","feedbacks":[{"severity":"ERROR","code":"PROPERTY_VALUE_MUST_CHANGE","message":"no 45G1 left"}]`, full("2026-12-30", "2027-01-30"))
	at(bookapi.StatusChangeRequested)
	want("an amendment declined", send(declined), InboundToDo, "the carrier declines the change asked for on booking BK-3 (PROPERTY_VALUE_MUST_CHANGE no 45G1 left); "+
		"record the refusal by hand (POST /v1/bookings/BK-3/change-refused)")
	want("an amendment received", send(note(`,"amendedBookingStatus":"AMENDMENT_RECEIVED"`, "")), InboundRecorded, "has not answered yet")
	at(bookapi.StatusCancellationRequested)
	want("a cancellation declined", send(note(`,"bookingCancellationStatus":"CANCELLATION_DECLINED"`, "")), InboundToDo,
		"the carrier declines the cancellation asked for on booking BK-3; record the refusal by hand (POST /v1/bookings/BK-3/cancellation-refused)")
	want("a cancellation confirmed", send(note(`,"bookingCancellationStatus":"CANCELLATION_CONFIRMED"`, "")), InboundToDo,
		"the carrier confirms the cancellation of booking BK-3; record it by hand (POST /v1/bookings/BK-3/cancellation-confirmed)")
	at(bookapi.StatusConfirmed)
	want("the refusal recorded already", send(declined), InboundRecorded, "holds this confirmation already")
	want("a light notification", send(note("", "")), InboundToDo, "a notification without the booking's content: compare what the carrier shows with capacity version 1")
	want("an unknown amendment status", send(note(`,"amendedBookingStatus":"AMENDMENT_LOST"`, "")), InboundToDo, `"AMENDMENT_LOST" is not DCSA Booking 2.0's`)

	// the review's M1: a first confirmation without the booking is not one that differs
	light := `{"bookingStatus":"CONFIRMED","carrierBookingRequestReference":"REQ-1"}`
	f.refs["CARRIER_REQUEST_ACK/REQ-1"] = "BK-1"
	got := send(light)
	want("a light first confirmation", got, InboundToDo, "the carrier confirms booking BK-1 in a notification without the booking's content: enter what the carrier shows; "+
		"record the confirmation by hand (POST /v1/bookings/BK-1/confirmation)")
	if strings.Contains(got.Reason, "equipment") {
		t.Errorf("a light first confirmation: %+v", got)
	}

	// M2: an amendment confirmed is said also when its content compares the same; one cancelled as well
	at(bookapi.StatusChangeRequested)
	want("an amendment confirmed, the same content", send(note(`,"amendedBookingStatus":"AMENDMENT_CONFIRMED"`, full("2026-12-30", "2027-01-30"))), InboundToDo, "the carrier confirms the change asked for on booking BK-3; "+
		"what it confirms compares the same as capacity version 1: the change is of something else; record it by hand (POST /v1/bookings/BK-3/change-confirmed)")
	want("an amendment confirmed", send(note(`,"amendedBookingStatus":"AMENDMENT_CONFIRMED"`, full("2027-01-06", "2027-02-06"))), InboundToDo, "(leg 1: CNSHA-DEHAM EVER GIVEN 0123W ETD 2027-01-06, in force")
	want("an amendment confirmed, light", send(note(`,"amendedBookingStatus":"AMENDMENT_CONFIRMED"`, "")), InboundToDo, "the notification does not carry the booking: compare what the carrier shows; record it by hand")
	want("an amendment cancelled", send(note(`,"amendedBookingStatus":"AMENDMENT_CANCELLED"`, full("2026-12-30", "2027-01-30"))), InboundToDo,
		"the carrier states the change asked for on booking BK-3 cancelled; record it by hand as the change's refusal (POST /v1/bookings/BK-3/change-refused)")
	want("an amendment received, the carrier's own change", send(note(`,"amendedBookingStatus":"AMENDMENT_RECEIVED"`, full("2026-12-31", "2027-01-30"))), InboundToDo, "record it by hand as the carrier's change")

	// M3: PENDING_AMENDMENT carries the answers too, and L2: the reason may be with the amended booking
	pending := func(s string) string { return strings.Replace(s, `"CONFIRMED"`, `"PENDING_AMENDMENT"`, 1) }
	want("declined and more asked for", send(pending(note(`,"amendedBookingStatus":"AMENDMENT_DECLINED","amendedBooking":{"feedbacks":[{"code":"X","message":"no space"}]}`, full("2026-12-30", "2027-01-30")))), InboundToDo,
		"the carrier declines the change asked for on booking BK-3 (X no space); record the refusal by hand (POST /v1/bookings/BK-3/change-refused); the carrier also asks for an update: send it through the carrier's channel")
	want("the amendment asked for received", send(pending(note(`,"amendedBookingStatus":"AMENDMENT_RECEIVED"`, full("2026-12-30", "2027-01-30")))), InboundRecorded, "has not answered yet")
	want("an unknown answer", send(pending(note(`,"amendedBookingStatus":"AMENDMENT_LOST"`, ""))), InboundToDo, `"AMENDMENT_LOST" is not DCSA Booking 2.0's`)
	at(bookapi.StatusCancellationRequested)
	want("the cancellation received", send(pending(note(`,"bookingCancellationStatus":"CANCELLATION_RECEIVED"`, ""))), InboundRecorded, "has not answered yet")
	at(bookapi.StatusConfirmed)
	want("an update asked for", send(pending(note(`,"feedbacks":[{"message":"the HS code"}]`, full("2026-12-31", "2027-01-30")))), InboundToDo,
		"the carrier asks for an update of the booking request: the HS code; what it confirms differs from capacity version 1 (leg 1: CNSHA-DEHAM EVER GIVEN 0123W ETD 2026-12-31")
	want("an update of a booking nobody knows", send(`{"bookingStatus":"PENDING_AMENDMENT","carrierBookingReference":"LINU-404","feedbacks":[{"message":"the HS code"}]}`), InboundToDo,
		"the HS code; send it through the carrier's channel; BOOK has no booking of carrier line-1")

	// M4: what else moved is said with the refusal; L5: a notification older than the request says so
	at(bookapi.StatusChangeRequested)
	booking.AwaitingCarrierSince = time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	at(bookapi.StatusChangeRequested)
	got = send(note(`,"amendedBookingStatus":"AMENDMENT_DECLINED"`, full("2026-12-31", "2027-01-30")))
	want("declined, and another day", got, InboundToDo, "the notification is of 2026-12-22T09:00:00Z, before the request was sent (2026-12-22T10:00:00Z): it may answer an earlier one; "+
		"what it confirms differs from capacity version 1 (leg 1: CNSHA-DEHAM EVER GIVEN 0123W ETD 2026-12-31, in force")
	want("declined, and another day", got, InboundToDo, "record the refusal by hand (POST /v1/bookings/BK-3/change-refused), and what differs (POST /v1/bookings/BK-3/carrier-change)")
	booking.AwaitingCarrierSince = time.Time{}
	at(bookapi.StatusCancellationRequested)
	want("the cancellation declined, and another day", send(note(`,"bookingCancellationStatus":"CANCELLATION_DECLINED"`, full("2026-12-31", "2027-01-30"))), InboundToDo,
		"record the refusal by hand (POST /v1/bookings/BK-3/cancellation-refused), and what differs (POST /v1/bookings/BK-3/carrier-change)")
	for _, status := range []string{"RECEIVED", "UPDATE_RECEIVED"} { // L4; the recheck's N1: with the reason
		want("the booking as it was while its cancellation waits", send(`{"bookingStatus":"`+status+`","carrierBookingReference":"LINU-3","feedbacks":[{"message":"gated in already"}]}`), InboundToDo,
			"booking BK-3 waits for its cancellation, and the carrier states it "+status+" (gated in already); the carrier may have declined the cancellation: compare what the carrier shows, and if so record the refusal by hand (POST /v1/bookings/BK-3/cancellation-refused)")
	}
	// the recheck's N2: BOOK takes neither a confirmation nor a carrier's change from there
	want("another day while its cancellation waits", send(note("", full("2026-12-31", "2027-01-30"))), InboundToDo, "settle the cancellation with the carrier and record what became of it first (POST /v1/bookings/BK-3/cancellation-confirmed or /cancellation-refused), then replay the message")
	want("without the booking while its cancellation waits", send(note("", "")), InboundToDo, "booking BK-3 waits for its cancellation, and the carrier confirms it; settle the cancellation with the carrier")
	unconfirmed := booking
	unconfirmed.Capacity = bookapi.CapacityVersion{}
	f.bookings["BK-3"] = unconfirmed
	want("the first confirmation while its cancellation waits", send(note("", full("2026-12-30", "2027-01-30"))), InboundToDo, "settle the cancellation with the carrier and record what became of it first (POST /v1/bookings/BK-3/cancellation-confirmed or /cancellation-refused), then replay the message")
	want("a first confirmation, the cancellation received", send(note(`,"bookingCancellationStatus":"CANCELLATION_RECEIVED"`, full("2026-12-30", "2027-01-30"))), InboundRecorded, "has not answered yet")
	want("a first confirmation, the cancellation declined", send(note(`,"bookingCancellationStatus":"CANCELLATION_DECLINED"`, full("2026-12-30", "2027-01-30"))), InboundToDo,
		"record the refusal by hand (POST /v1/bookings/BK-3/cancellation-refused), then replay the message: it confirms the booking")
	want("unconfirmed, declined and more asked for", send(pending(note(`,"bookingCancellationStatus":"CANCELLATION_DECLINED"`, ""))), InboundToDo, "the carrier declines the cancellation asked for on booking BK-3")
	at(bookapi.StatusCancellationRequested)
	// the recheck's N4: a carrier that confirms again drops what was asked for
	booking.AwaitingCarrierSince = time.Date(2026, 12, 22, 8, 0, 0, 0, time.UTC)
	at(bookapi.StatusCancellationRequested)
	want("confirmed again as it was", send(note("", full("2026-12-30", "2027-01-30"))), InboundToDo, "confirms booking BK-3 again as it was, after the cancellation was asked for, and does not mention it")
	at(bookapi.StatusChangeRequested)
	want("confirmed again as it was", send(note("", full("2026-12-30", "2027-01-30"))), InboundToDo, "again as it was, after the change was asked for, and does not mention it: it may have dropped the request")
	booking.AwaitingCarrierSince = time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	at(bookapi.StatusChangeRequested)
	want("an older confirmation", send(note("", full("2026-12-30", "2027-01-30"))), InboundRecorded, "holds this confirmation already")
	booking.AwaitingCarrierSince = time.Time{}
	at(bookapi.StatusCancellationRequested)

	// L3: the end a booking has already is recorded only; L4
	cancelled := `{"bookingStatus":"CANCELLED","carrierBookingReference":"LINU-3","reason":"by the shipper"}`
	want("cancelled as asked", send(cancelled), InboundToDo, "the carrier confirms the cancellation of booking BK-3 (by the shipper); record it by hand")
	at(bookapi.StatusConfirmed)
	want("cancelled by the carrier", send(cancelled), InboundToDo, "BOOK has no cancellation asked for (by the shipper); record the carrier's decline by hand (POST /v1/bookings/BK-3/decline)")
	at(bookapi.StatusCancelled)
	want("an update received", send(`{"bookingStatus":"UPDATE_RECEIVED","carrierBookingReference":"LINU-3"}`), InboundRecorded, "UPDATE_RECEIVED changes nothing in BOOK")
	want("an update received of a booking nobody knows", send(`{"bookingStatus":"UPDATE_RECEIVED","carrierBookingReference":"LINU-404"}`), InboundRecorded, "UPDATE_RECEIVED changes nothing in BOOK")
	want("cancelled before it was confirmed", send(`{"bookingStatus":"CANCELLED","carrierBookingRequestReference":"REQ-1"}`), InboundToDo, "record the carrier's rejection by hand (POST /v1/bookings/BK-1/rejection)")
	want("cancelled already", send(cancelled), InboundRecorded, "booking BK-3 is CANCELLED already: the carrier's CANCELLED is recorded only")
	at(bookapi.StatusConfirmed)

	// M5: a day is the port's where its zone is known, on arrival too; another port is another confirmation
	home := f.bookings["BK-3"]
	line := home.Capacity.Lines[0]
	leg := line.Legs[0]
	leg.Loading, leg.Discharge = leg.Discharge, leg.Loading // DEHAM to CNSHG, arriving on 30 January at 13:00 in Shanghai
	line.Legs = []bookapi.CapacityLeg{leg}
	home.Capacity.Lines = []bookapi.CapacityLineView{line}
	f.bookings["BK-3"] = home
	inbound := func(etd, eta string) string {
		return strings.NewReplacer(`"loadLocation":{"UNLocationCode":"CNSHA"}`, `"loadLocation":{"UNLocationCode":"DEHAM"}`, `"dischargeLocation":{"UNLocationCode":"DEHAM"}`, `"dischargeLocation":{"UNLocationCode":"CNSHA"}`).Replace(note("", full(etd, eta)))
	}
	want("the same day at the port of discharge", send(inbound("2026-12-30", "2027-01-30")), InboundRecorded, "holds this confirmation already")
	want("the day before at the port of discharge", send(inbound("2026-12-30", "2027-01-29")), InboundToDo, "ETA 2027-01-29, in force")
	f.bookings["BK-3"] = booking
	want("another port alone", send(strings.Replace(note("", full("2026-12-30", "2027-01-30")), `"DEHAM"`, `"NLRTM"`, 1)), InboundToDo, "(leg 1: CNSHA-NLRTM, in force CNSHG-DEHAM): the carrier confirms")
	// the recheck's N3: perhaps the same port; no code; the location data down
	want("perhaps the same port", send(strings.Replace(note("", full("2026-12-30", "2027-01-30")), `"CNSHA"`, `"CNSGH"`, 1)), InboundToDo,
		"(leg 1: CNSGH-DEHAM, in force CNSHG-DEHAM, which may be the same port under another code: if it is, dismiss the message)")
	want("perhaps the same port, and another day", send(strings.Replace(note("", full("2026-12-31", "2027-01-30")), `"CNSHA"`, `"CNSGH"`, 1)), InboundToDo, "ETD 2026-12-31, in force")
	want("a place without its code", send(strings.Replace(note("", full("2026-12-30", "2027-01-30")), `{"UNLocationCode":"CNSHA"}`, `{"facilityCode":"X"}`, 1)), InboundRecorded, "holds this confirmation already")
	in.Ports = fakePorts{err: errors.New("connection refused")}
	want("the location data down", send(note("", full("2026-12-30", "2027-01-30"))), InboundToDo, "the port CNSHA is not looked up, the location data does not answer (connection refused): replay the message once it does")
	at(bookapi.StatusChangeRequested) // the second recheck's N10: an answer whose content could not be compared waits too
	want("the location data down, the change confirmed", send(note(`,"amendedBookingStatus":"AMENDMENT_CONFIRMED"`, full("2026-12-30", "2027-01-30"))), InboundToDo, "the port CNSHA is not looked up")
	want("the location data down, the change received", send(pending(note(`,"amendedBookingStatus":"AMENDMENT_RECEIVED"`, full("2026-12-30", "2027-01-30")))), InboundToDo, "the port CNSHA is not looked up")
	at(bookapi.StatusConfirmed)
	want("the location data down, and another day", send(note("", full("2026-12-31", "2027-01-30"))), InboundToDo, "ETD 2026-12-31, in force")
	in.Ports = fakePorts{err: fmt.Errorf("%w: UNLOCODE code %q", refapi.ErrInvalidQuery, "CN SHA")} // the second recheck's N9: no replay helps
	want("a code that is none", send(strings.Replace(note("", full("2026-12-30", "2027-01-30")), `"CNSHA"`, `"CN SHA"`, 1)), InboundToDo, "(leg 1: the port CN SHA: reference: invalid location query")
	in.Ports = fakePorts{}
	want("a port nobody knows", send(strings.Replace(note("", full("2026-12-30", "2027-01-30")), `"DEHAM"`, `"DEZZZ"`, 1)), InboundToDo, "(leg 1: the port DEZZZ: ")

	// L1: a stage that names a vessel is a leg whatever its stage; L9: what cannot be read is quoted, once
	feeder := strings.Replace(first, `"transportPlanStage":"MNC"`, `"transportPlanStage":"PRC"`, 1)
	want("a feeder without its mode", send(feeder), InboundToDo, "leg CNSHA-DEHAM has dates without times")
	got = send(strings.Replace(first, `"2026-12-30"`, `"30 Dec 2026"`, 1))
	want("an unreadable departure", got, InboundToDo, `leg CNSHA-DEHAM's "30 Dec 2026" is neither a date nor a date and time with its offset; the carrier confirms`)
	want("an unreadable departure", got, InboundToDo, `ETD "30 Dec 2026" ETA 2027-01-30`)
	want("the vessel's number", send(strings.Replace(first, `"vesselName":"EVER GIVEN"`, `"vesselName":"EVER GIVEN","vesselIMONumber":"9811000"`, 1)), InboundToDo, "EVER GIVEN IMO 9811000 0123W ETD")
	if len(f.commands) != 0 {
		t.Errorf("recorded: %v", f.commands)
	}

	// L10: a carrier that states its cut-offs in UTC does not say the port's zone
	if z := portZone(bookapi.CapacityLeg{Loading: bookapi.ResolvedLocation{Code: unlocode("USLAX")}, CutOffs: []bookapi.CutOff{{TimeZone: "Etc/UTC"}}}); z != "" {
		t.Errorf("cut-offs in UTC: %q", z)
	}
	if z := portZone(bookapi.CapacityLeg{Loading: bookapi.ResolvedLocation{Code: unlocode("USLAX")}, CutOffs: []bookapi.CutOff{{TimeZone: "Etc/GMT+8"}}}); z != "Etc/GMT+8" {
		t.Errorf("cut-offs at the port's offset: %q", z)
	}
	// L11: a reference left out is logged
	want("a reference of 101 characters", send(`{"bookingStatus":"RECEIVED","carrierBookingRequestReference":"`+strings.Repeat("R", 101)+`","booking":{"references":[{"type":"CR","value":"BK-1"}]}}`), InboundApplied, "BK-1")
	if !strings.Contains(log.String(), "left out") || !strings.Contains(log.String(), "characters=101") {
		t.Errorf("a reference left out: %s", log.String())
	}
}
