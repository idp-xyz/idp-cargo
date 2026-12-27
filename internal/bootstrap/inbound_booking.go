package bootstrap

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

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
// Read against the published definition of 2.0.4 (V2.200; 验收标准_阶段12_试点准备.md 八): a leg's departure and arrival are
// dates, 1970-01-01 where none is known, and BOOK keeps a time, which nobody makes up; the booking id comes back as the
// customer's reference (CR); a request reference has up to 100 characters; and what became of an amendment or a
// cancellation asked for is in fields of its own, the booking's status staying CONFIRMED or PENDING_AMENDMENT.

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
	Amendment      string // amendedBookingStatus: what became of the amendment asked for last
	Cancellation   string // bookingCancellationStatus: of the cancellation asked for
	RequestRef     string // carrierBookingRequestReference
	BookingNumber  string // carrierBookingReference
	Forwarder      []string
	Reason         string
	CarrierTime    time.Time
	Equipment      []bookapi.Equipment
	Legs           []bookapi.ConfirmedLeg
	Stated         []statedLeg // when each leg departs and arrives, as the carrier wrote it
	Unusable       []string    // why the confirmation's details cannot be recorded as they are
	EquipmentGiven bool
	Content        bool // the notification carries the booking (a full one); a light one names it alone
}

// statedLeg is a leg's departure and arrival as the carrier states them.
type statedLeg struct{ Departs, Arrives statedTime }

// statedTime is a date, as DCSA Booking 2.0.4 has it, or a time with its offset; the zero value is neither.
type statedTime struct {
	Date string // YYYY-MM-DD, as written
	At   time.Time
	Raw  string // what is neither, as the carrier wrote it
}

// stated reads a planned departure or arrival; not ok is neither a date nor a time with its offset.
func stated(s string) (t statedTime, ok bool) {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasPrefix(s, "1970-01-01") { // 2.0.4: "in case no date is available, the date 1970-01-01 should be used"
		return statedTime{}, true
	}
	if at, err := time.Parse(time.RFC3339, s); err == nil {
		return statedTime{Date: at.Format(time.DateOnly), At: at}, true
	}
	if _, err := time.Parse(time.DateOnly, s); err == nil {
		return statedTime{Date: s}, true
	}
	return statedTime{Raw: strconv.Quote(cut(clean(s), 40))}, false
}

func (t statedTime) String() string {
	if t.At.IsZero() {
		return cmp.Or(t.Date, t.Raw, "none")
	}
	return t.At.Format(time.RFC3339)
}

// differs says whether the time BOOK holds is another. A date alone is compared with the port's day where its zone is known,
// else with any day the time held is on somewhere.
func (t statedTime) differs(held time.Time, zone string) bool {
	switch {
	case !t.At.IsZero():
		return !t.At.Equal(held)
	case t.Date == "" || held.IsZero():
		return t.Date != "" || !held.IsZero()
	case zone != "":
		if z, err := time.LoadLocation(zone); err == nil {
			return held.In(z).Format(time.DateOnly) != t.Date
		}
	}
	return t.Date < held.In(time.FixedZone("", -12*3600)).Format(time.DateOnly) || t.Date > held.In(time.FixedZone("", 14*3600)).Format(time.DateOnly)
}

type dcsaBookingData struct {
	BookingStatus                  string         `json:"bookingStatus"`
	AmendedBookingStatus           string         `json:"amendedBookingStatus"`
	BookingCancellationStatus      string         `json:"bookingCancellationStatus"`
	CarrierBookingRequestReference string         `json:"carrierBookingRequestReference"`
	CarrierBookingReference        string         `json:"carrierBookingReference"`
	Reason                         string         `json:"reason"`
	Feedbacks                      []dcsaFeedback `json:"feedbacks"`
	Booking                        *dcsaBooking   `json:"booking"`
	AmendedBooking                 struct {
		Feedbacks []dcsaFeedback `json:"feedbacks"`
	} `json:"amendedBooking"` // the change asked for, with why it was declined
}

type dcsaFeedback struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type dcsaBooking struct {
	BookingStatus                  string         `json:"bookingStatus"`
	AmendedBookingStatus           string         `json:"amendedBookingStatus"`
	BookingCancellationStatus      string         `json:"bookingCancellationStatus"`
	CarrierBookingRequestReference string         `json:"carrierBookingRequestReference"`
	CarrierBookingReference        string         `json:"carrierBookingReference"`
	Feedbacks                      []dcsaFeedback `json:"feedbacks"`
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
		BookingNumber: strings.TrimSpace(cmp.Or(d.CarrierBookingReference, b.CarrierBookingReference)),
		Amendment:     strings.ToUpper(strings.TrimSpace(cmp.Or(d.AmendedBookingStatus, b.AmendedBookingStatus))),
		Cancellation:  strings.ToUpper(strings.TrimSpace(cmp.Or(d.BookingCancellationStatus, b.BookingCancellationStatus))),
		Content:       d.Booking != nil}
	if t, err := time.Parse(time.RFC3339, envelope.Time); err == nil {
		r.CarrierTime = t
	}
	var why []string
	if s := strings.TrimSpace(d.Reason); s != "" {
		why = append(why, s)
	}
	for _, f := range slices.Concat(d.Feedbacks, d.AmendedBooking.Feedbacks, b.Feedbacks) {
		if s := strings.TrimSpace(f.Code + " " + f.Message); s != "" && !slices.Contains(why, s) {
			why = append(why, s)
		}
	}
	r.Reason = cut(clean(strings.Join(why, "; ")), 480)
	for _, ref := range b.References {
		// 2.0.4 brings back the customer's references (CR); FF, the forwarder's, is not among its types and is read as before
		if (strings.EqualFold(ref.Type, "CR") || strings.EqualFold(ref.Type, "FF")) && strings.TrimSpace(ref.Value) != "" {
			r.Forwarder = append(r.Forwarder, strings.TrimSpace(ref.Value))
		}
	}
	summary := strings.Join(slices.DeleteFunc([]string{"booking", cmp.Or(r.BookingNumber, r.RequestRef, strings.Join(r.Forwarder, ","), "without a reference"),
		cmp.Or(r.Status, "without a status"), r.Amendment, r.Cancellation}, func(s string) bool { return s == "" }), " ")
	it := inboundItem{Summary: cut(summary, 200), Do: itemBookingReply, Booking: r}
	switch r.Status {
	case "RECEIVED", "REJECTED", "DECLINED", "CONFIRMED", "PENDING_AMENDMENT", "CANCELLED":
	case "PENDING_UPDATE":
		return inboundItem{Summary: it.Summary, Invalid: r.asksForUpdate("")}
	case "UPDATE_RECEIVED": // what it means for a cancellation asked for is seen with the booking
	case "COMPLETED":
		return inboundItem{Summary: it.Summary, Recorded: "the carrier's " + r.Status + " changes nothing in BOOK: recorded only"}
	default:
		return inboundItem{Summary: it.Summary, Invalid: fmt.Sprintf("the booking status %q is not DCSA Booking 2.0's", r.Status)}
	}
	switch r.Amendment {
	case "", "AMENDMENT_RECEIVED", "AMENDMENT_CONFIRMED", "AMENDMENT_DECLINED", "AMENDMENT_CANCELLED":
	default:
		return inboundItem{Summary: it.Summary, Invalid: fmt.Sprintf("the amended booking status %q is not DCSA Booking 2.0's", r.Amendment)}
	}
	switch r.Cancellation {
	case "", "CANCELLATION_RECEIVED", "CANCELLATION_DECLINED", "CANCELLATION_CONFIRMED":
	default:
		return inboundItem{Summary: it.Summary, Invalid: fmt.Sprintf("the booking cancellation status %q is not DCSA Booking 2.0's", r.Cancellation)}
	}
	if r.Status != "CONFIRMED" && r.Status != "PENDING_AMENDMENT" {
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
		mode := strings.TrimSpace(s.ModeOfTransport)
		if !strings.EqualFold(mode, "VESSEL") && (mode != "" || !strings.EqualFold(s.Stage, "MNC") && strings.TrimSpace(s.VesselName+s.VesselIMONumber) == "") {
			continue // pre- and on-carriage by truck, rail or barge: not the booking's ocean legs. The mode may be left out: the main stage and one that names a vessel are legs
		}
		leg := bookapi.ConfirmedLeg{Loading: unlocode(s.LoadLocation.UNLocationCode), Discharge: unlocode(s.DischargeLocation.UNLocationCode),
			Vessel: strings.TrimSpace(s.VesselName), VesselIMO: strings.TrimSpace(s.VesselIMONumber), Voyage: strings.TrimSpace(s.ExportVoyage)}
		departs, ok1 := stated(s.PlannedDeparture)
		arrives, ok2 := stated(s.PlannedArrival)
		if !ok1 || !ok2 {
			r.Unusable = append(r.Unusable, fmt.Sprintf("leg %s-%s's %s is neither a date nor a date and time with its offset", s.LoadLocation.UNLocationCode, s.DischargeLocation.UNLocationCode,
				strings.Join(slices.DeleteFunc([]string{departs.Raw, arrives.Raw}, func(s string) bool { return s == "" }), " or ")))
		}
		leg.ETD, leg.ETA = departs.At, arrives.At
		r.Legs, r.Stated = append(r.Legs, leg), append(r.Stated, statedLeg{departs, arrives})
	}
	if len(r.Legs) == 0 {
		r.Unusable = append(r.Unusable, "no vessel leg in the transport plan")
	}
	seen := map[string]bool{}
	for _, c := range b.CutOffs {
		kind, known := dcsaCutOffs[strings.ToUpper(c.Code)]
		if seen[strings.ToUpper(c.Code)] { // a kind given twice hides which time holds (the second recheck's N5)
			r.Unusable = append(r.Unusable, fmt.Sprintf("cut-off %s given twice", c.Code))
			continue
		}
		seen[strings.ToUpper(c.Code)] = true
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
	for i, l := range r.Legs {
		vessel := l.Vessel
		if l.VesselIMO != "" { // a track-and-trace event may name the vessel by it alone: to be entered with the leg
			vessel = strings.TrimSpace(vessel + " IMO " + l.VesselIMO)
		}
		s := fmt.Sprintf("%s-%s %s %s ETD %s", l.Loading.Code, l.Discharge.Code, vessel, l.Voyage, r.Stated[i].Departs)
		if r.Stated[i].Arrives != (statedTime{}) {
			s += fmt.Sprintf(" ETA %s", r.Stated[i].Arrives)
		}
		for _, c := range l.CutOffs {
			s += fmt.Sprintf(" %s %s", c.Kind, c.At.Format(time.RFC3339))
		}
		legs = append(legs, s)
	}
	return fmt.Sprintf("the carrier confirms booking number %s, equipment %s, legs %s", cmp.Or(r.BookingNumber, "(none)"),
		cmp.Or(strings.Join(eq, " "), "(none)"), cmp.Or(strings.Join(legs, "; "), "(none)"))
}

// timeless says which legs have no departure time to record: BOOK keeps a time, and the carrier stated a date, as DCSA
// Booking 2.0.4 has it, or nothing. Nobody makes one up; the operator enters it.
func (r *bookingReply) timeless() []string {
	var why []string
	for i, s := range r.Stated {
		from, to := r.Legs[i].Loading.Code, r.Legs[i].Discharge.Code
		switch {
		case s.Departs.Raw != "" || s.Arrives.Raw != "": // said already, as what cannot be read
		case s.Departs == (statedTime{}):
			why = append(why, fmt.Sprintf("leg %s-%s has no departure date", from, to))
		case s.Departs.At.IsZero() || s.Arrives.Date != "" && s.Arrives.At.IsZero():
			why = append(why, fmt.Sprintf("leg %s-%s has dates without times: enter the times by hand", from, to))
		}
	}
	return why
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

// otherThanAsked says where the confirmed legs are not what the request asked: a vessel, a voyage or a departure date the
// request named, leg by leg in order (the review's M2). Legs are matched by their place, not their ports' codes: BOOK
// keeps the request's ports in its location edition's codes, which may be another alias of the carrier's (CNSHA, CNSHG);
// the ports themselves BOOK checks when it records the confirmation.
func (r *bookingReply) otherThanAsked(asked []bookapi.ResolvedLeg) []string {
	var why []string
	for i, a := range asked {
		if i >= len(r.Legs) {
			if a.Vessel != "" || a.Voyage != "" || a.DepartureDate != "" {
				why = append(why, fmt.Sprintf("no confirmed leg %d, whose vessel, voyage or date the request named", i+1))
			}
			continue
		}
		l := r.Legs[i]
		switch {
		case a.Vessel != "" && !strings.EqualFold(strings.TrimSpace(a.Vessel), l.Vessel):
			why = append(why, fmt.Sprintf("the leg from %s on %s, the request named %s", a.Loading.Code.Code, l.Vessel, a.Vessel))
		case a.Voyage != "" && !strings.EqualFold(strings.TrimSpace(a.Voyage), l.Voyage):
			why = append(why, fmt.Sprintf("the leg from %s on voyage %s, the request named %s", a.Loading.Code.Code, l.Voyage, a.Voyage))
		case a.DepartureDate != "" && r.Stated[i].Departs.Date != "" && r.Stated[i].Departs.Date != a.DepartureDate: // a time's date at its own offset, the port's
			why = append(why, fmt.Sprintf("the leg from %s departs %s, the request asked %s", a.Loading.Code.Code, r.Stated[i].Departs.Date, a.DepartureDate))
		}
	}
	return why
}

// differsFrom says how a confirmation differs from the capacity in force; "" when it is the same: one line, the same
// booking number, equipment, and legs (their number, vessel, voyage, departure, arrival, and cut-offs: each kind's
// instant, the same kinds; the recheck's N1), and the ports, by what the carrier's codes are in the location data, as BOOK
// keeps them (V2.200's review, M5); notRead says that this data did not answer. A departure or arrival stated as a date is compared by its day (V2.200).
func (in *Inbound) differsFrom(ctx context.Context, r *bookingReply, b bookapi.CarrierBooking) (differs, notRead string) {
	samePort := ""
	lines := b.Capacity.Lines
	switch {
	case len(lines) != 1:
		return fmt.Sprintf("the capacity in force has %d lines", len(lines)), notRead
	case !strings.EqualFold(r.BookingNumber, lines[0].CarrierReference) && !slices.ContainsFunc(b.References, func(ref bookapi.StatedReference) bool {
		return ref.Type == bookapi.ReferenceBookingNumber && strings.EqualFold(ref.Value, r.BookingNumber)
	}):
		return "another booking number", notRead
	case !r.EquipmentGiven || !sameEquipment(r.Equipment, lines[0].Capacity.Equipment):
		return "other equipment", notRead
	case len(r.Unusable) > 0:
		return strings.Join(r.Unusable, "; "), notRead
	case len(r.Legs) != len(lines[0].Legs):
		return fmt.Sprintf("%d legs against %d", len(r.Legs), len(lines[0].Legs)), notRead
	}
	for i, l := range r.Legs {
		h := lines[0].Legs[i]
		for _, port := range []struct{ stated, held string }{{l.Loading.Code, h.Loading.Code.Code}, {l.Discharge.Code, h.Discharge.Code.Code}} {
			if in.Ports == nil || port.stated == port.held || port.stated == "" { // 2.0.4 lets a carrier give a facility or an address in place of the code
				continue
			}
			got, err := in.port(ctx, port.stated)
			switch {
			case err != nil && unread(err):
				notRead = cmp.Or(notRead, fmt.Sprintf("the port %s is not looked up, the location data does not answer (%v)", port.stated, err))
				continue
			case err != nil:
				return fmt.Sprintf("leg %d: the port %s: %v", i+1, port.stated, err), notRead
			case got.Code == port.held:
				continue
			}
			differs := fmt.Sprintf("leg %d: %s-%s, in force %s-%s", i+1, l.Loading.Code, l.Discharge.Code, h.Loading.Code.Code, h.Discharge.Code.Code)
			if len(port.held) < 2 || !strings.HasPrefix(port.stated, port.held[:2]) {
				return differs, notRead
			}
			// said when nothing else differs (the recheck's N3)
			samePort = cmp.Or(samePort, differs+", which may be the same port under another code: if it is, dismiss the message")
		}
		if !strings.EqualFold(l.Vessel, h.Vessel) || !strings.EqualFold(l.Voyage, h.Voyage) || r.Stated[i].Departs.differs(h.ETD, portZone(h)) {
			return fmt.Sprintf("leg %d: %s-%s %s %s ETD %s, in force %s-%s %s %s ETD %s", i+1, l.Loading.Code, l.Discharge.Code, l.Vessel, l.Voyage,
				r.Stated[i].Departs, h.Loading.Code.Code, h.Discharge.Code.Code, h.Vessel, h.Voyage, h.ETD.Format(time.RFC3339)), notRead
		}
		if r.Stated[i].Arrives.differs(h.ETA, zoneAt(h.Discharge.Code.Code)) {
			return fmt.Sprintf("leg %d: ETA %s, in force %s", i+1, r.Stated[i].Arrives, timeOrNone(h.ETA)), notRead
		}
		if d := cutOffsDiffer(l.CutOffs, h.CutOffs); d != "" {
			return fmt.Sprintf("leg %d: %s", i+1, d), notRead
		}
	}
	return samePort, notRead
}

// zoneAt is a port's time zone, where Cargo knows it: a Chinese one's.
func zoneAt(port string) string {
	if strings.HasPrefix(port, "CN") {
		return "Asia/Shanghai"
	}
	return ""
}

// portZone is the time zone of a leg's port of loading, where it is known: a Chinese port's, else the zone all its
// cut-offs are in, unless that is UTC: a carrier that states its times so does not say the port's (V2.200's review, L10).
func portZone(l bookapi.CapacityLeg) string {
	if zone := zoneAt(l.Loading.Code.Code); zone != "" {
		return zone
	}
	zone := ""
	for _, c := range l.CutOffs {
		if c.TimeZone == "Etc/UTC" {
			return ""
		}
		if zone != "" && zone != c.TimeZone {
			return ""
		}
		zone = c.TimeZone
	}
	return zone
}

func timeOrNone(t time.Time) string {
	if t.IsZero() {
		return "none"
	}
	return t.Format(time.RFC3339)
}

// cutOffsDiffer says how a leg's cut-offs differ: the same kinds, each at the same instant.
func cutOffsDiffer(got, held []bookapi.CutOff) string {
	at := func(cs []bookapi.CutOff) map[string]time.Time {
		m := map[string]time.Time{}
		for _, c := range cs {
			m[c.Kind] = c.At
		}
		return m
	}
	g, h := at(got), at(held)
	for kind, t := range h {
		if u, ok := g[kind]; !ok || !u.Equal(t) {
			return fmt.Sprintf("cut-off %s %s, in force %s", kind, timeOrNone(u), t.Format(time.RFC3339))
		}
	}
	for kind, t := range g {
		if _, ok := h[kind]; !ok {
			return fmt.Sprintf("cut-off %s %s, none in force", kind, t.Format(time.RFC3339))
		}
	}
	return ""
}

// bookingOf finds the booking a reply answers among the connection carrier's own; why when none.
func (in *Inbound) bookingOf(ctx context.Context, tenant, carrier string, r *bookingReply) (bookapi.CarrierBooking, string, error) {
	for _, ref := range []struct{ kind, value string }{{bookapi.ReferenceBookingNumber, r.BookingNumber}, {bookapi.ReferenceRequestAck, r.RequestRef}} {
		if ref.value == "" {
			continue
		}
		// BOOK keeps references in capitals (the review's L1)
		b, err := in.BOOK.FindBookingByCarrierReference(ctx, bookapi.FindBookingByCarrierReference{TenantID: tenant, CarrierPartyID: carrier, Type: ref.kind,
			Value: strings.ToUpper(ref.value)})
		switch {
		case err == nil && b.CarrierPartyID == carrier:
			return b, "", nil
		case err != nil && !errors.Is(err, bookapi.ErrNotFound):
			return bookapi.CarrierBooking{}, "", err
		}
	}
	other := ""
	for _, id := range r.Forwarder {
		b, err := in.BOOK.GetCarrierBooking(ctx, bookapi.GetCarrierBooking{TenantID: tenant, BookingID: id})
		switch {
		case errors.Is(err, bookapi.ErrNotFound):
			continue
		case err != nil:
			return bookapi.CarrierBooking{}, "", err
		case b.CarrierPartyID != carrier: // another forwarder's reference may follow (the review's L3)
			other = cmp.Or(other, fmt.Sprintf("booking %s is carrier %s's, not this connection's carrier %s", id, b.CarrierPartyID, carrier))
			continue
		}
		return b, "", nil
	}
	if other != "" {
		return bookapi.CarrierBooking{}, other, nil
	}
	return bookapi.CarrierBooking{}, fmt.Sprintf("BOOK has no booking of carrier %s under booking number %q, request reference %q or customer's reference %q",
		carrier, r.BookingNumber, r.RequestRef, strings.Join(r.Forwarder, ",")), nil
}

// asksForUpdate is the to-do of a carrier that asks for more, with its feedbacks.
func (r *bookingReply) asksForUpdate(more string) string {
	return cutWithin("the carrier asks for an update of the booking request: ", cmp.Or(r.Reason, "no reason given")+more, "; send it through the carrier's channel", 900)
}

// answers is what a CONFIRMED or PENDING_AMENDMENT of a booking says beyond its content (V2.200): what became of the change
// or the cancellation asked for, while BOOK still waits for that answer; that the carrier asks for more; and that a light
// notification brings no booking to compare. "" leaves the confirmation to its content: a booking not waiting has had the
// answer, which stays in every later notification. differs is how the content differs from the capacity in force, which is
// said along with the answer (V2.200's review, M2 to M4).
func (r *bookingReply) answers(b bookapi.CarrierBooking, differs string) (outcome, reason string) {
	words, asks := "", ""
	if r.Reason != "" {
		words = " (" + r.Reason + ")"
	}
	if r.Status == "PENDING_AMENDMENT" {
		asks = "; the carrier also asks for an update: send it through the carrier's channel"
	}
	// a notification older than the request may be the answer to an earlier one (L5)
	if since := b.AwaitingCarrierSince; !since.IsZero() && !r.CarrierTime.IsZero() && r.CarrierTime.Before(since) {
		words += fmt.Sprintf("; the notification is of %s, before the request was sent (%s): it may answer an earlier one", r.CarrierTime.Format(time.RFC3339), since.Format(time.RFC3339))
	}
	held := "capacity version " + strconv.Itoa(b.Capacity.Version)
	if differs != "" {
		words += "; what it confirms differs from " + held + " (" + differs + ")"
	}
	also := func(step string) string { // the content that moved is a second thing to record
		if differs == "" {
			return ""
		}
		return ", and what differs (POST /v1/bookings/" + b.BookingID + step + ")"
	}
	path := "POST /v1/bookings/" + b.BookingID
	changing, cancelling := b.Status == bookapi.StatusChangeRequested, b.Status == bookapi.StatusCancellationRequested
	switch {
	case r.Amendment == "AMENDMENT_DECLINED" && changing:
		return InboundToDo, cutWithin(fmt.Sprintf("the carrier declines the change asked for on booking %s", b.BookingID), words,
			"; record the refusal by hand ("+path+"/change-refused)"+also("/carrier-change")+asks, 990)
	case r.Amendment == "AMENDMENT_CANCELLED" && changing:
		return InboundToDo, cutWithin(fmt.Sprintf("the carrier states the change asked for on booking %s cancelled", b.BookingID), words,
			"; record it by hand as the change's refusal ("+path+"/change-refused)"+also("/carrier-change")+asks, 990)
	case r.Amendment == "AMENDMENT_CONFIRMED" && changing:
		switch {
		case !r.Content:
			words += "; the notification does not carry the booking: compare what the carrier shows"
		case differs == "":
			words += "; what it confirms compares the same as " + held + ": the change is of something else"
		default:
			words += ": " + r.confirmed()
		}
		return InboundToDo, cutWithin(fmt.Sprintf("the carrier confirms the change asked for on booking %s", b.BookingID), words,
			"; record it by hand ("+path+"/change-confirmed)"+asks, 990)
	case r.Cancellation == "CANCELLATION_DECLINED" && cancelling: // V2.201: BOOK has the step
		if r.Content && b.Capacity.Version == 0 { // the refusal recorded, BOOK takes the confirmation the message brings too
			asks = ", then replay the message: it confirms the booking" + asks
		}
		return InboundToDo, cutWithin(fmt.Sprintf("the carrier declines the cancellation asked for on booking %s", b.BookingID), words,
			"; record the refusal by hand ("+path+"/cancellation-refused)"+also("/carrier-change")+asks, 990)
	case (b.Capacity.Version > 0 || cancelling) && (r.Amendment == "AMENDMENT_RECEIVED" || r.Cancellation == "CANCELLATION_RECEIVED") &&
		(!r.Content || differs == "" && (asks != "" || b.Capacity.Version == 0)):
		return InboundRecorded, fmt.Sprintf("the carrier has received what was asked for on booking %s and has not answered yet: recorded only", b.BookingID)
	case r.Status == "PENDING_AMENDMENT":
		if differs != "" {
			differs = "; what it confirms differs from " + held + " (" + differs + ")"
		}
		return InboundToDo, r.asksForUpdate(differs)
	case cancelling && (differs != "" || b.Capacity.Version == 0 || !r.Content): // BOOK takes neither a confirmation nor a change from there (the recheck's N2)
		if r.Content && b.Capacity.Version == 0 {
			words += ": " + r.confirmed()
		}
		return InboundToDo, cutWithin(fmt.Sprintf("booking %s waits for its cancellation, and the carrier confirms it", b.BookingID), words,
			"; settle the cancellation with the carrier and record what became of it first ("+path+"/cancellation-confirmed or /cancellation-refused), then replay the message", 990)
	case (changing || cancelling) && r.Content && differs == "" && r.Amendment == "" && r.Cancellation == "" && r.CarrierTime.After(b.AwaitingCarrierSince) && !b.AwaitingCarrierSince.IsZero():
		// UC5: a carrier that confirms again drops the amendment and the cancellation asked for (the recheck's N4)
		asked := "change"
		if cancelling {
			asked = "cancellation"
		}
		return InboundToDo, cutWithin(fmt.Sprintf("the carrier confirms booking %s again as it was, after the %s was asked for, and does not mention it", b.BookingID, asked), words,
			": it may have dropped the request; compare what the carrier shows", 990)
	case r.Content:
		return "", ""
	case b.Capacity.Version == 0: // M1: what cannot be compared is not said to differ
		return InboundToDo, cutWithin(fmt.Sprintf("the carrier confirms booking %s in a notification without the booking's content", b.BookingID), words,
			": enter what the carrier shows; record the confirmation by hand ("+path+"/confirmation)", 990)
	}
	return InboundToDo, cutWithin(fmt.Sprintf("the carrier confirms booking %s in a notification without the booking's content", b.BookingID), words,
		": compare what the carrier shows with "+held, 990)
}

// cancelled is what a booking the carrier states cancelled says: recorded only when BOOK has its end already (V2.200's
// review, L3), else the step a person records.
func (r *bookingReply) cancelled(b bookapi.CarrierBooking) (outcome, reason string) {
	words := ""
	if r.Reason != "" {
		words = " (" + r.Reason + ")"
	}
	path := "POST /v1/bookings/" + b.BookingID
	switch b.Status {
	case bookapi.StatusCancelled, bookapi.StatusDeclinedByCarrier, bookapi.StatusRejected:
		return InboundRecorded, fmt.Sprintf("booking %s is %s already: the carrier's CANCELLED is recorded only", b.BookingID, b.Status)
	case bookapi.StatusCancellationRequested:
		return InboundToDo, cutWithin(fmt.Sprintf("the carrier confirms the cancellation of booking %s", b.BookingID), words, "; record it by hand ("+path+"/cancellation-confirmed)", 990)
	case bookapi.StatusConfirmed, bookapi.StatusChangeRequested:
		return InboundToDo, cutWithin(fmt.Sprintf("the carrier states booking %s cancelled, and BOOK has no cancellation asked for", b.BookingID), words,
			"; record the carrier's decline by hand ("+path+"/decline), or the cancellation if it was asked for outside Cargo", 990)
	}
	return InboundToDo, cutWithin(fmt.Sprintf("the carrier states booking %s cancelled, and BOOK has no cancellation asked for", b.BookingID), words,
		"; record the carrier's rejection by hand ("+path+"/rejection), or the cancellation if it was asked for outside Cargo", 990)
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
	case r.Status == "UPDATE_RECEIVED" && (why != "" || b.Status != bookapi.StatusCancellationRequested):
		return InboundRecorded, "", "the carrier's UPDATE_RECEIVED changes nothing in BOOK: recorded only"
	case why != "" && r.Status == "PENDING_AMENDMENT": // what the carrier asks for is to be seen all the same
		return InboundToDo, "", cut(r.asksForUpdate("")+"; "+why, 990)
	case why != "":
		return InboundToDo, "", why
	}
	if r.Status == "CANCELLED" || r.Cancellation == "CANCELLATION_CONFIRMED" {
		outcome, reason := r.cancelled(b)
		return outcome, "", reason
	}
	target = "BOOK booking " + b.BookingID
	answer := bookapi.Answer{Channel: bookapi.ChannelCarrierPortal, Evidence: evidence, CarrierTime: r.CarrierTime}
	reason = cmp.Or(r.Reason, "the carrier gave no reason (DCSA "+r.Status+")")
	if (r.Status == "RECEIVED" || r.Status == "UPDATE_RECEIVED") && b.Status == bookapi.StatusCancellationRequested {
		if r.Cancellation == "CANCELLATION_RECEIVED" {
			return InboundRecorded, "", fmt.Sprintf("the carrier has received what was asked for on booking %s and has not answered yet: recorded only", b.BookingID)
		}
		// 2.0.4 has a carrier that does not cancel an unconfirmed booking state it as it was, with the reason (V2.200's review, L4;
		// the recheck's N1)
		sent := ""
		if r.Reason != "" {
			sent = " (" + r.Reason + ")"
		}
		if since := b.AwaitingCarrierSince; !since.IsZero() && !r.CarrierTime.IsZero() && r.CarrierTime.Before(since) {
			sent += fmt.Sprintf("; the notification is of %s, before the cancellation was asked for (%s)", r.CarrierTime.Format(time.RFC3339), since.Format(time.RFC3339))
		}
		return InboundToDo, "", cutWithin(fmt.Sprintf("booking %s waits for its cancellation, and the carrier states it %s", b.BookingID, r.Status), sent,
			"; the carrier may have declined the cancellation: compare what the carrier shows, and if so record the refusal by hand (POST /v1/bookings/"+
				b.BookingID+"/cancellation-refused)", 990)
	}
	already := map[string]string{"RECEIVED": bookapi.StatusAcknowledged, "REJECTED": bookapi.StatusRejected, "DECLINED": bookapi.StatusDeclinedByCarrier}[r.Status]
	if b.Status == already || r.Status == "RECEIVED" && b.Status != bookapi.StatusRequested && b.Status != bookapi.StatusDraft {
		return InboundRecorded, "", fmt.Sprintf("booking %s is %s already: the carrier's %s is recorded only", b.BookingID, b.Status, r.Status)
	}
	byHand := "; record the confirmation by hand (POST /v1/bookings/" + b.BookingID + "/confirmation)"
	refused := func(err error) (string, string, string) {
		s := fmt.Sprintf("BOOK refused it on booking %s: %v", b.BookingID, err)
		if r.Status == "CONFIRMED" {
			return InboundToDo, "", cutWithin("", s+"; "+r.confirmed(), byHand, 990)
		}
		return InboundToDo, "", cut(s, 990)
	}
	switch r.Status {
	case "RECEIVED":
		if r.RequestRef != "" && utf8.RuneCountInString(r.RequestRef) <= 100 { // as long as DCSA's and BOOK's may be (V2.200; the review's L2)
			answer.References = []bookapi.CarrierReference{{Type: bookapi.ReferenceRequestAck, Value: r.RequestRef}}
		} else if r.RequestRef != "" && in.Logger != nil { // the review's L11: a later reply that carries it alone does not find the booking
			in.Logger.WarnContext(ctx, "inbound: a carrier's request reference is longer than 100 characters and was left out", "booking_id", b.BookingID,
				"characters", utf8.RuneCountInString(r.RequestRef))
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
	case "CONFIRMED", "PENDING_AMENDMENT":
		switch b.Status {
		case bookapi.StatusRejected, bookapi.StatusDeclinedByCarrier, bookapi.StatusCancelled: // the recheck's N2
			if r.Status == "PENDING_AMENDMENT" {
				return InboundToDo, "", r.asksForUpdate("")
			}
			return InboundToDo, "", cut(fmt.Sprintf("booking %s is %s, and the carrier confirms it: %s; a booking the carrier takes back is booked "+
				"again (a new booking), or the message dismissed", b.BookingID, b.Status, r.confirmed()), 990)
		}
		differs, notRead := "", ""
		if r.Content && b.Capacity.Version > 0 {
			differs, notRead = in.differsFrom(ctx, r, b)
		}
		if notRead != "" && differs == "" { // before the answers, which would take the content for the same (the second recheck's N10)
			return InboundToDo, "", cut(notRead+": replay the message once it does", 990)
		}
		if outcome, reason := r.answers(b, differs); outcome != "" {
			return outcome, "", reason
		}
		if b.Capacity.Version > 0 {
			// the booking holds capacity: the same confirmation again is recorded only; another is the carrier's change, for a
			// person to record (the review's M1)
			if differs != "" {
				how := "the carrier's change (POST /v1/bookings/" + b.BookingID + "/carrier-change)"
				if b.Status == bookapi.StatusChangeRequested && r.Amendment != "AMENDMENT_RECEIVED" { // most likely the answer to the change asked for
					how = "the requested change's confirmation (POST /v1/bookings/" + b.BookingID + "/change-confirmed), or the carrier's change"
				}
				return InboundToDo, "", cutWithin(fmt.Sprintf("booking %s holds capacity version %d, and the carrier's confirmation differs ", b.BookingID, b.Capacity.Version),
					"("+differs+"): "+r.confirmed(), "; record it by hand as "+how, 990)
			}
			return InboundRecorded, "", fmt.Sprintf("booking %s holds this confirmation already (capacity version %d): recorded only", b.BookingID, b.Capacity.Version)
		}
		var lineUp []string
		switch {
		case b.Kind != bookapi.KindSeaLCLConsolEquipment:
			lineUp = append(lineUp, fmt.Sprintf("booking %s is a %s booking, not a container booking", b.BookingID, b.Kind))
		}
		if r.BookingNumber == "" {
			lineUp = append(lineUp, "no carrier booking number")
		}
		if !r.EquipmentGiven || !sameEquipment(r.Equipment, b.Request.Capacity.Equipment) {
			lineUp = append(lineUp, "the equipment confirmed is not the equipment asked for")
		}
		lineUp = append(lineUp, r.otherThanAsked(b.Request.Legs)...) // the review's M2
		lineUp = append(append(lineUp, r.timeless()...), r.Unusable...)
		if len(lineUp) > 0 {
			return InboundToDo, "", cutWithin("", strings.Join(lineUp, "; ")+"; "+r.confirmed(), byHand, 990)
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
