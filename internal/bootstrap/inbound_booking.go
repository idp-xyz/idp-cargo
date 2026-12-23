package bootstrap

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// The carriers' booking replies (V2.174; 验收标准_阶段10_收尾余项.md 四 1): a connection of format DCSA_BOOKING takes
// DCSA Booking 2.0 notifications, as a CloudEvent with the notification in data or the notification alone, one or an
// array. Each finds the booking it answers among the connection carrier's own (五之三 1), by the carrier's booking
// number, its request reference, or Cargo's booking id given as the forwarder's reference (FF), and records:
//   - RECEIVED: the acknowledgement;
//   - REJECTED: the rejection with the carrier's reason;
//   - DECLINED: the carrier's decline with its reason;
//   - CONFIRMED: the confirmation, only when it lines up with the request (a container booking, one line, the
//     equipment confirmed exactly as asked, every leg's vessel, voyage and departure time, every cut-off of a kind BOOK
//     knows at a whole-hour offset); otherwise it waits for the operator with what the carrier confirmed.
//
// The field names are DCSA Booking 2.0's as Cargo reads them: not checked against the published definition, which could
// not be reached when this was written (the external confirmations list).

// FormatDCSABooking is a connection's format of DCSA Booking 2.0 notifications.
const FormatDCSABooking = "DCSA_BOOKING"

// itemBookingReply is what a booking notification does: BOOK's command of the booking it answers.
const itemBookingReply = "BOOK_CARRIER_REPLY"

// inboundBOOK is what the inbound conversion asks of BOOK.
type inboundBOOK interface {
	GetCarrierBooking(ctx context.Context, q bookapi.GetCarrierBooking) (bookapi.CarrierBooking, error)
	FindBookingByCarrierReference(ctx context.Context, q bookapi.FindBookingByCarrierReference) (bookapi.CarrierBooking, error)
	RecordCarrierAcknowledgement(ctx context.Context, cmd bookapi.RecordCarrierAcknowledgement) (bookapi.Receipt, error)
	RecordCarrierConfirmation(ctx context.Context, cmd bookapi.RecordCarrierConfirmation) (bookapi.Receipt, error)
	RecordCarrierRejection(ctx context.Context, cmd bookapi.RecordCarrierRejection) (bookapi.Receipt, error)
	RecordCarrierDecline(ctx context.Context, cmd bookapi.RecordCarrierDecline) (bookapi.Receipt, error)
}

// bookingReply is what Cargo reads of a booking notification.
type bookingReply struct {
	Status         string
	RequestRef     string // carrierBookingRequestReference
	BookingNumber  string // carrierBookingReference
	Forwarder      []string
	Reason         string
	CarrierTime    time.Time
	Equipment      []bookapi.Equipment
	Legs           []bookapi.ConfirmedLeg
	Unusable       []string // why the confirmation's details cannot be recorded as they are
	EquipmentGiven bool
}

type dcsaBookingData struct {
	BookingStatus                  string `json:"bookingStatus"`
	CarrierBookingRequestReference string `json:"carrierBookingRequestReference"`
	CarrierBookingReference        string `json:"carrierBookingReference"`
	Reason                         string `json:"reason"`
	Feedbacks                      []struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"feedbacks"`
	Booking *dcsaBooking `json:"booking"`
}

type dcsaBooking struct {
	BookingStatus                  string `json:"bookingStatus"`
	CarrierBookingRequestReference string `json:"carrierBookingRequestReference"`
	CarrierBookingReference        string `json:"carrierBookingReference"`
	References                     []struct {
		Type  string `json:"type"`
		Value string `json:"value"`
	} `json:"references"`
	ConfirmedEquipments []struct {
		ISOEquipmentCode string `json:"ISOEquipmentCode"`
		Units            int64  `json:"units"`
	} `json:"confirmedEquipments"`
	TransportPlan []dcsaStage `json:"transportPlan"`
	CutOffs       []struct {
		Code string `json:"cutOffDateTimeCode"`
		At   string `json:"cutOffDateTime"`
	} `json:"shipmentCutOffTimes"`
}

// dcsaStage is a stage of a booking's transport plan.
type dcsaStage struct {
	Stage             string       `json:"transportPlanStage"`
	Sequence          int          `json:"transportPlanStageSequenceNumber"`
	LoadLocation      dcsaLocation `json:"loadLocation"`
	DischargeLocation dcsaLocation `json:"dischargeLocation"`
	PlannedDeparture  string       `json:"plannedDepartureDate"`
	PlannedArrival    string       `json:"plannedArrivalDate"`
	ModeOfTransport   string       `json:"modeOfTransport"`
	VesselName        string       `json:"vesselName"`
	VesselIMONumber   string       `json:"vesselIMONumber"`
	ExportVoyage      string       `json:"carrierExportVoyageNumber"`
}

type dcsaLocation struct {
	UNLocationCode string `json:"UNLocationCode"`
}

// dcsaCutOffs are the DCSA cut-off codes BOOK has a kind for; another code leaves the confirmation to the operator.
var dcsaCutOffs = map[string]string{
	"DCO": bookapi.CutOffDocuments,         // documentation cut-off
	"VCO": bookapi.CutOffVGM,               // VGM cut-off
	"FCO": bookapi.CutOffCYFullContainer,   // FCL delivery cut-off
	"EFC": bookapi.CutOffReceivingCommence, // earliest full-container delivery
}

// dcsaBookingItem reads one notification.
func dcsaBookingItem(raw json.RawMessage) inboundItem {
	var envelope struct {
		Time string           `json:"time"`
		Data *dcsaBookingData `json:"data"`
	}
	var d dcsaBookingData
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return inboundItem{Summary: "a booking notification", Invalid: fmt.Sprintf("not a DCSA booking notification: %v", err)}
	}
	if envelope.Data != nil {
		d = *envelope.Data
	} else if err := json.Unmarshal(raw, &d); err != nil {
		return inboundItem{Summary: "a booking notification", Invalid: fmt.Sprintf("not a DCSA booking notification: %v", err)}
	}
	b := d.Booking
	if b == nil {
		b = &dcsaBooking{}
	}
	r := &bookingReply{Status: strings.ToUpper(strings.TrimSpace(cmp.Or(d.BookingStatus, b.BookingStatus))),
		RequestRef:    strings.TrimSpace(cmp.Or(d.CarrierBookingRequestReference, b.CarrierBookingRequestReference)),
		BookingNumber: strings.TrimSpace(cmp.Or(d.CarrierBookingReference, b.CarrierBookingReference))}
	if t, err := time.Parse(time.RFC3339, envelope.Time); err == nil {
		r.CarrierTime = t
	}
	var why []string
	if s := strings.TrimSpace(d.Reason); s != "" {
		why = append(why, s)
	}
	for _, f := range d.Feedbacks {
		if s := strings.TrimSpace(strings.TrimSpace(f.Code + " " + f.Message)); s != "" {
			why = append(why, s)
		}
	}
	r.Reason = cut(clean(strings.Join(why, "; ")), 480)
	for _, ref := range b.References {
		if strings.EqualFold(ref.Type, "FF") && strings.TrimSpace(ref.Value) != "" {
			r.Forwarder = append(r.Forwarder, strings.TrimSpace(ref.Value))
		}
	}
	summary := fmt.Sprintf("booking %s %s", cmp.Or(r.BookingNumber, r.RequestRef, strings.Join(r.Forwarder, ","), "without a reference"), cmp.Or(r.Status, "without a status"))
	it := inboundItem{Summary: cut(summary, 200), Do: itemBookingReply, Booking: r}
	switch r.Status {
	case "RECEIVED", "REJECTED", "DECLINED", "CONFIRMED":
	case "PENDING_UPDATE", "PENDING_AMENDMENT":
		return inboundItem{Summary: it.Summary, Invalid: cut("the carrier asks for an update of the booking request: "+cmp.Or(r.Reason, "no reason given")+"; send it through the carrier's channel", 900)}
	case "CANCELLED":
		return inboundItem{Summary: it.Summary, Invalid: "the carrier states the booking cancelled: record the cancellation's confirmation or the carrier's decline in BOOK by hand"}
	case "UPDATE_RECEIVED", "COMPLETED":
		return inboundItem{Summary: it.Summary, Recorded: "the carrier's " + r.Status + " changes nothing in BOOK: recorded only"}
	default:
		return inboundItem{Summary: it.Summary, Invalid: fmt.Sprintf("the booking status %q is not DCSA Booking 2.0's", r.Status)}
	}
	if r.Status != "CONFIRMED" {
		return it
	}
	// what was confirmed; what does not fit BOOK's capacity line is said, and the confirmation waits
	for _, e := range b.ConfirmedEquipments {
		r.EquipmentGiven = true
		if e.Units <= 0 || strings.TrimSpace(e.ISOEquipmentCode) == "" {
			r.Unusable = append(r.Unusable, "an equipment line without its ISO code or units")
			continue
		}
		r.Equipment = append(r.Equipment, bookapi.Equipment{SizeType: strings.ToUpper(strings.TrimSpace(e.ISOEquipmentCode)), Count: e.Units})
	}
	plan := slices.Clone(b.TransportPlan)
	slices.SortStableFunc(plan, func(a, b dcsaStage) int {
		return a.Sequence - b.Sequence
	})
	for _, s := range plan {
		if !strings.EqualFold(s.ModeOfTransport, "VESSEL") {
			continue // pre- and on-carriage by truck, rail or barge: not the booking's ocean legs
		}
		leg := bookapi.ConfirmedLeg{Loading: unlocode(s.LoadLocation.UNLocationCode), Discharge: unlocode(s.DischargeLocation.UNLocationCode),
			Vessel: strings.TrimSpace(s.VesselName), VesselIMO: strings.TrimSpace(s.VesselIMONumber), Voyage: strings.TrimSpace(s.ExportVoyage)}
		etd, err1 := time.Parse(time.RFC3339, s.PlannedDeparture)
		var err2 error
		if s.PlannedArrival != "" {
			leg.ETA, err2 = time.Parse(time.RFC3339, s.PlannedArrival)
		}
		leg.ETD = etd
		if err1 != nil || err2 != nil {
			r.Unusable = append(r.Unusable, fmt.Sprintf("leg %s-%s's departure or arrival is not a date and time with its offset", s.LoadLocation.UNLocationCode, s.DischargeLocation.UNLocationCode))
		}
		r.Legs = append(r.Legs, leg)
	}
	if len(r.Legs) == 0 {
		r.Unusable = append(r.Unusable, "no vessel leg in the transport plan")
	}
	for _, c := range b.CutOffs {
		kind, known := dcsaCutOffs[strings.ToUpper(c.Code)]
		at, err := time.Parse(time.RFC3339, c.At)
		zone := offsetZone(at)
		switch {
		case !known:
			r.Unusable = append(r.Unusable, fmt.Sprintf("cut-off %s, which BOOK has no kind for", c.Code))
		case err != nil || zone == "":
			r.Unusable = append(r.Unusable, fmt.Sprintf("cut-off %s is not a date and time at a whole-hour offset", c.Code))
		case len(r.Legs) > 0:
			r.Legs[0].CutOffs = append(r.Legs[0].CutOffs, bookapi.CutOff{Kind: kind, At: at, TimeZone: zone})
		}
	}
	return it
}

// offsetZone is the IANA zone of a whole-hour offset, the time as the carrier stated it (Etc/GMT-8 is UTC+8).
func offsetZone(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	_, offset := t.Zone()
	if offset%3600 != 0 || offset > 14*3600 || offset < -12*3600 {
		return ""
	}
	h := offset / 3600
	switch {
	case h == 0:
		return "Etc/UTC"
	case h > 0:
		return fmt.Sprintf("Etc/GMT-%d", h)
	}
	return fmt.Sprintf("Etc/GMT+%d", -h)
}

func unlocode(code string) kernel.LocationCode {
	return kernel.LocationCode{Scheme: kernel.UNLOCODE, Code: strings.ToUpper(strings.TrimSpace(code))}
}

// confirmed says what the carrier confirmed, for the operator.
func (r *bookingReply) confirmed() string {
	var eq []string
	for _, e := range r.Equipment {
		eq = append(eq, fmt.Sprintf("%dx%s", e.Count, e.SizeType))
	}
	var legs []string
	for _, l := range r.Legs {
		s := fmt.Sprintf("%s-%s %s %s ETD %s", l.Loading.Code, l.Discharge.Code, l.Vessel, l.Voyage, l.ETD.Format(time.RFC3339))
		for _, c := range l.CutOffs {
			s += fmt.Sprintf(" %s %s", c.Kind, c.At.Format(time.RFC3339))
		}
		legs = append(legs, s)
	}
	return fmt.Sprintf("the carrier confirms booking number %s, equipment %s, legs %s", cmp.Or(r.BookingNumber, "(none)"),
		cmp.Or(strings.Join(eq, " "), "(none)"), cmp.Or(strings.Join(legs, "; "), "(none)"))
}

// sameEquipment: the equipment confirmed is the equipment asked for, line by size-type.
func sameEquipment(a, b []bookapi.Equipment) bool {
	sum := func(xs []bookapi.Equipment) map[string]int64 {
		m := map[string]int64{}
		for _, x := range xs {
			m[strings.ToUpper(x.SizeType)] += x.Count
		}
		return m
	}
	x, y := sum(a), sum(b)
	if len(x) != len(y) {
		return false
	}
	for k, v := range x {
		if y[k] != v {
			return false
		}
	}
	return true
}

// bookingOf finds the booking a reply answers among the connection carrier's own; why when none.
func (in *Inbound) bookingOf(ctx context.Context, tenant, carrier string, r *bookingReply) (bookapi.CarrierBooking, string, error) {
	for _, ref := range []struct{ kind, value string }{{bookapi.ReferenceBookingNumber, r.BookingNumber}, {bookapi.ReferenceRequestAck, r.RequestRef}} {
		if ref.value == "" {
			continue
		}
		b, err := in.BOOK.FindBookingByCarrierReference(ctx, bookapi.FindBookingByCarrierReference{TenantID: tenant, CarrierPartyID: carrier, Type: ref.kind, Value: ref.value})
		switch {
		case err == nil && b.CarrierPartyID == carrier:
			return b, "", nil
		case err != nil && !errors.Is(err, bookapi.ErrNotFound):
			return bookapi.CarrierBooking{}, "", err
		}
	}
	for _, id := range r.Forwarder {
		b, err := in.BOOK.GetCarrierBooking(ctx, bookapi.GetCarrierBooking{TenantID: tenant, BookingID: id})
		switch {
		case errors.Is(err, bookapi.ErrNotFound):
			continue
		case err != nil:
			return bookapi.CarrierBooking{}, "", err
		case b.CarrierPartyID != carrier:
			return bookapi.CarrierBooking{}, fmt.Sprintf("booking %s is carrier %s's, not this connection's carrier %s", id, b.CarrierPartyID, carrier), nil
		}
		return b, "", nil
	}
	return bookapi.CarrierBooking{}, fmt.Sprintf("BOOK has no booking of carrier %s under booking number %q, request reference %q or forwarder's reference %q",
		carrier, r.BookingNumber, r.RequestRef, strings.Join(r.Forwarder, ",")), nil
}

// applyBookingReply records a reply on its booking: the outcome, the booking reached (only when applied: the event's
// target is written for APPLIED alone), and why when it did not.
func (in *Inbound) applyBookingReply(ctx context.Context, tenant, carrier, actor, command string, evidence bookapi.Evidence, r *bookingReply,
	now time.Time) (outcome, target, reason string) {
	if in.BOOK == nil {
		return InboundToDo, "", "BOOK is not composed here"
	}
	b, why, err := in.bookingOf(ctx, tenant, carrier, r)
	switch {
	case err != nil:
		return InboundToDo, "", fmt.Sprintf("BOOK refused it: %v", err)
	case why != "":
		return InboundToDo, "", why
	}
	target = "BOOK booking " + b.BookingID
	answer := bookapi.Answer{Channel: bookapi.ChannelCarrierPortal, Evidence: evidence, CarrierTime: r.CarrierTime}
	reason = cmp.Or(r.Reason, "the carrier gave no reason (DCSA "+r.Status+")")
	already := map[string]string{"RECEIVED": bookapi.StatusAcknowledged, "REJECTED": bookapi.StatusRejected, "DECLINED": bookapi.StatusDeclinedByCarrier,
		"CONFIRMED": bookapi.StatusConfirmed}[r.Status]
	if b.Status == already || r.Status == "RECEIVED" && b.Status != bookapi.StatusRequested && b.Status != bookapi.StatusDraft {
		return InboundRecorded, "", fmt.Sprintf("booking %s is %s already: the carrier's %s is recorded only", b.BookingID, b.Status, r.Status)
	}
	refused := func(err error) (string, string, string) {
		s := fmt.Sprintf("BOOK refused it on booking %s: %v", b.BookingID, err)
		if r.Status == "CONFIRMED" {
			s += "; " + r.confirmed() + "; record the confirmation by hand (POST /v1/bookings/" + b.BookingID + "/confirmation)"
		}
		return InboundToDo, "", cut(s, 990)
	}
	switch r.Status {
	case "RECEIVED":
		if r.RequestRef != "" {
			answer.References = []bookapi.CarrierReference{{Type: bookapi.ReferenceRequestAck, Value: r.RequestRef}}
		}
		_, err = in.BOOK.RecordCarrierAcknowledgement(ctx, bookapi.RecordCarrierAcknowledgement{CommandID: command, TenantID: tenant, ActorID: actor,
			BookingID: b.BookingID, ExpectedRevision: b.Revision, Answer: answer, OccurredAt: now})
	case "REJECTED":
		answer.ReasonText = reason
		_, err = in.BOOK.RecordCarrierRejection(ctx, bookapi.RecordCarrierRejection{CommandID: command, TenantID: tenant, ActorID: actor,
			BookingID: b.BookingID, ExpectedRevision: b.Revision, Answer: answer, OccurredAt: now})
	case "DECLINED":
		answer.ReasonText = reason
		_, err = in.BOOK.RecordCarrierDecline(ctx, bookapi.RecordCarrierDecline{CommandID: command, TenantID: tenant, ActorID: actor,
			BookingID: b.BookingID, ExpectedRevision: b.Revision, Answer: answer, OccurredAt: now})
	case "CONFIRMED":
		var lineUp []string
		switch {
		case b.Capacity.Version > 0:
			lineUp = append(lineUp, fmt.Sprintf("booking %s holds capacity version %d already: a confirmation with other details is the carrier's change", b.BookingID, b.Capacity.Version))
		case b.Kind != bookapi.KindSeaLCLConsolEquipment:
			lineUp = append(lineUp, fmt.Sprintf("booking %s is a %s booking, not a container booking", b.BookingID, b.Kind))
		}
		if r.BookingNumber == "" {
			lineUp = append(lineUp, "no carrier booking number")
		}
		if !r.EquipmentGiven || !sameEquipment(r.Equipment, b.Request.Capacity.Equipment) {
			lineUp = append(lineUp, "the equipment confirmed is not the equipment asked for")
		}
		lineUp = append(lineUp, r.Unusable...)
		if len(lineUp) > 0 {
			return InboundToDo, "", cut(strings.Join(lineUp, "; ")+"; "+r.confirmed()+"; record the confirmation by hand (POST /v1/bookings/"+b.BookingID+"/confirmation)", 990)
		}
		answer.References = []bookapi.CarrierReference{{Type: bookapi.ReferenceBookingNumber, Value: r.BookingNumber}}
		_, err = in.BOOK.RecordCarrierConfirmation(ctx, bookapi.RecordCarrierConfirmation{CommandID: command, TenantID: tenant, ActorID: actor,
			BookingID: b.BookingID, ExpectedRevision: b.Revision, Answer: answer, OccurredAt: now,
			Lines: []bookapi.CapacityLine{{Legs: r.Legs, Capacity: bookapi.Capacity{Equipment: r.Equipment}, CarrierReference: r.BookingNumber}}})
	}
	if err != nil {
		return refused(err)
	}
	return InboundApplied, target, ""
}
