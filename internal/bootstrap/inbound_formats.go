package bootstrap

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"

	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	seaapi "go.idp.xyz/idp-cargo/internal/contexts/sea/api"
)

// The inbound formats (V2.170; 验收标准_阶段9_试点前.md 五 2 and 五之二 2, 3): a message read into the items Cargo acts on,
// each what a context's command takes, or recorded only with why, or unreadable with why.

// Inbound formats.
const (
	FormatDCSA      = "DCSA_TNT"   // DCSA Track and Trace 2.2 events, one or an array
	FormatAirStatus = "AIR_STATUS" // Cargo's air status, one or an array: FSU's status codes
)

// What an item does.
const (
	itemVisitEvent  = "SEA_CONTAINER_EVENT"  // SEA's RecordContainerEvent of the container's live visit
	itemCarrierFact = "SEA_CARRIER_FACT"     // SEA's RecordOceanCarrierFact, of a container of its movement or of a master bill
	itemAirEvidence = "PHY_CARRIER_EVIDENCE" // PHY's RecordCarrierLoadEvidence of the MAWB's closed execution
	itemEVTEvidence = "EVT_EVIDENCE"         // EVT's RecordEvidence of the MAWB's consolidation (五之三 7: RCF)
)

// clean drops the control characters a carrier's text may carry (五之三 L1): PostgreSQL refuses NUL in text.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
}

// inboundItem is one thing a message says.
type inboundItem struct {
	Summary  string
	Do       string // what Cargo does with it; "" when it is recorded only or unreadable
	Recorded string // why it is recorded only
	Invalid  string // why it is not read; the item waits for an operator

	Container, Bill, AWB string
	Kind                 string // SEA's event or fact kind, PHY's fact, or EVT's milestone
	OriginOnly           bool   // a gate event converted only at the movement's port of loading (五之三 4)
	Location             string // a UN/LOCODE
	Vessel, Voyage       string
	Flight               string
	Pieces               int64
	WeightKg             int64 // whole kilograms, rounded; 0 when none was given
	HappenedAt           time.Time
	Booking              *bookingReply // a carrier's booking reply (V2.174)
}

const maxInboundItems = 200

// parseInbound reads a message of a format; an error is a message that cannot be read at all.
func parseInbound(format string, body []byte) ([]inboundItem, error) {
	parts, err := oneOrMany(body)
	if err != nil {
		return nil, err
	}
	var out []inboundItem
	for i, raw := range parts {
		var items []inboundItem
		switch format {
		case FormatDCSA:
			items = dcsaItems(raw)
		case FormatAirStatus:
			items = []inboundItem{airStatusItem(raw)}
		case FormatDCSABooking:
			items = []inboundItem{dcsaBookingItem(raw)}
		default:
			return nil, fmt.Errorf("the format %q", format)
		}
		for _, it := range items {
			it.Summary = clean(fmt.Sprintf("#%d %s", i+1, it.Summary))
			it.Invalid, it.Recorded = clean(it.Invalid), clean(it.Recorded)
			out = append(out, it)
		}
	}
	if len(out) > maxInboundItems {
		return nil, fmt.Errorf("more than %d events", maxInboundItems)
	}
	return out, nil
}

// oneOrMany answers a JSON object, or each object of a JSON array.
func oneOrMany(body []byte) ([]json.RawMessage, error) {
	t := bytes.TrimSpace(body)
	switch {
	case len(t) == 0:
		return nil, errors.New("an empty message")
	case t[0] == '[':
		var many []json.RawMessage
		if err := json.Unmarshal(t, &many); err != nil {
			return nil, fmt.Errorf("not a JSON array of events: %v", err)
		}
		if len(many) == 0 {
			return nil, errors.New("no event")
		}
		if len(many) > maxInboundItems {
			return nil, fmt.Errorf("more than %d events", maxInboundItems)
		}
		return many, nil
	case t[0] == '{':
		return []json.RawMessage{t}, nil
	}
	return nil, errors.New("not a JSON event or array of events")
}

// dcsaEvent is what Cargo reads of a DCSA Track and Trace 2.2 event; the other fields are left.
type dcsaEvent struct {
	EventID                string    `json:"eventID"`
	EventType              string    `json:"eventType"`
	EventClassifierCode    string    `json:"eventClassifierCode"`
	EventDateTime          time.Time `json:"eventDateTime"`
	EquipmentEventTypeCode string    `json:"equipmentEventTypeCode"`
	EquipmentReference     string    `json:"equipmentReference"`
	EmptyIndicatorCode     string    `json:"emptyIndicatorCode"`
	TransportEventTypeCode string    `json:"transportEventTypeCode"`
	ShipmentEventTypeCode  string    `json:"shipmentEventTypeCode"`
	EventLocation          *struct {
		UNLocationCode string `json:"UNLocationCode"`
	} `json:"eventLocation"`
	TransportCall *struct {
		UNLocationCode            string `json:"UNLocationCode"`
		ExportVoyageNumber        string `json:"exportVoyageNumber"`
		CarrierExportVoyageNumber string `json:"carrierExportVoyageNumber"`
		ImportVoyageNumber        string `json:"importVoyageNumber"`
		CarrierImportVoyageNumber string `json:"carrierImportVoyageNumber"`
		Vessel                    *struct {
			VesselName string `json:"vesselName"`
		} `json:"vessel"`
	} `json:"transportCall"`
	DocumentReferences []struct {
		Type  string `json:"documentReferenceType"`
		Value string `json:"documentReferenceValue"`
	} `json:"documentReferences"`
}

var unlocodeForm = regexp.MustCompile(`^[A-Z]{2}[A-Z2-9]{3}$`)

var airportCode = regexp.MustCompile(`^[A-Z]{3}$`)

func dcsaItems(raw json.RawMessage) []inboundItem {
	var e dcsaEvent
	if err := json.Unmarshal(raw, &e); err != nil {
		return []inboundItem{{Summary: "an event", Invalid: "not a DCSA event: " + err.Error()}}
	}
	code := e.EquipmentEventTypeCode + e.TransportEventTypeCode + e.ShipmentEventTypeCode
	it := inboundItem{Summary: strings.TrimSpace(fmt.Sprintf("%s %s %s %s", e.EventType, e.EventClassifierCode, code, e.EquipmentReference)),
		HappenedAt: e.EventDateTime.UTC()}
	if e.EventLocation != nil {
		it.Location = e.EventLocation.UNLocationCode
	}
	if e.TransportCall != nil {
		if it.Location == "" {
			it.Location = e.TransportCall.UNLocationCode
		}
		it.Voyage = cmpOr(e.TransportCall.CarrierExportVoyageNumber, e.TransportCall.ExportVoyageNumber)
		if code == "DISC" { // the discharge is of the voyage it arrives by (the review's L2), else the one given (五之四 2)
			it.Voyage = cmpOr(cmpOr(e.TransportCall.CarrierImportVoyageNumber, e.TransportCall.ImportVoyageNumber), it.Voyage)
		}
		if e.TransportCall.Vessel != nil {
			it.Vessel = strings.TrimSpace(e.TransportCall.Vessel.VesselName)
		}
	}
	switch { // what Cargo cannot read waits for an operator; it is never recorded as read (五之三 3)
	case e.EventType != "EQUIPMENT" && e.EventType != "TRANSPORT" && e.EventType != "SHIPMENT":
		it.Invalid = fmt.Sprintf("eventType %q is not EQUIPMENT, TRANSPORT or SHIPMENT", e.EventType)
		return []inboundItem{it}
	case e.EventClassifierCode == "PLN" || e.EventClassifierCode == "EST":
		it.Recorded = fmt.Sprintf("a planned or estimated event (%s): only actual events (ACT) are applied", e.EventClassifierCode)
		return []inboundItem{it}
	case e.EventClassifierCode != "ACT":
		it.Invalid = fmt.Sprintf("eventClassifierCode %q is not ACT, PLN or EST", e.EventClassifierCode)
		return []inboundItem{it}
	case e.EventDateTime.IsZero():
		it.Invalid = "the event has no eventDateTime"
		return []inboundItem{it}
	}
	switch e.EventType {
	case "EQUIPMENT":
		it.Container = strings.ToUpper(strings.TrimSpace(e.EquipmentReference))
		if (code == "GTIN" || code == "GTOT" || code == "PICK") && e.EmptyIndicatorCode != "EMPTY" && e.EmptyIndicatorCode != "LADEN" {
			it.Invalid = fmt.Sprintf("emptyIndicatorCode %q is not EMPTY or LADEN", e.EmptyIndicatorCode) // 五之四 2
			return []inboundItem{it}
		}
		switch code {
		case "GTIN", "GTOT": // a laden container at the port of loading (五之三 4); the movement's origin is checked when it is applied
			it.Do, it.Kind, it.OriginOnly = itemVisitEvent, map[string]string{"GTIN": seaapi.EventGateIn, "GTOT": seaapi.EventGateOut}[code], true
			if e.EmptyIndicatorCode != "LADEN" {
				it.Do, it.Recorded = "", fmt.Sprintf("an empty container's gate event (emptyIndicatorCode %q): recorded only", e.EmptyIndicatorCode)
			}
		case "PICK":
			it.Do, it.Kind = itemVisitEvent, seaapi.EventEmptyPickedUp
			if e.EmptyIndicatorCode != "EMPTY" {
				it.Do, it.Recorded = "", "a laden container picked up: no command in Cargo takes it"
			}
		case "LOAD", "DISC":
			it.Do, it.Kind = itemCarrierFact, map[string]string{"LOAD": seaapi.CarrierLoaded, "DISC": seaapi.CarrierDischarged}[code]
		default:
			it.Recorded = fmt.Sprintf("equipment event %q: no command in Cargo takes it", code)
		}
		if it.Do != "" && !kernel.ValidContainerNumber(it.Container) {
			it.Do, it.Invalid = "", fmt.Sprintf("the equipment reference %q is not a container number of ISO 6346", e.EquipmentReference)
		}
	case "TRANSPORT":
		if code != "DEPA" {
			it.Recorded = fmt.Sprintf("transport event %q: no command in Cargo takes it", code)
			return []inboundItem{it}
		}
		var out []inboundItem
		seen := map[string]bool{}
		for _, d := range e.DocumentReferences {
			bill := strings.ToUpper(strings.TrimSpace(d.Value))
			if d.Type == "TRD" && bill != "" && !seen[bill] { // a bill named twice departs once (the review's L2)
				seen[bill] = true
				b := it
				b.Do, b.Kind, b.Bill = itemCarrierFact, seaapi.CarrierDeparted, bill
				b.Summary += " " + b.Bill
				if b.Vessel == "" || b.Voyage == "" {
					b.Do, b.Kind, b.Invalid = "", "", "the event names no vessel or voyage (transportCall)"
				}
				out = append(out, b)
			}
		}
		if len(out) == 0 {
			it.Invalid = "the departure names no transport document (documentReferenceType TRD)"
			return []inboundItem{it}
		}
		return out
	case "SHIPMENT":
		it.Recorded = "shipment events are recorded only: the carrier's booking replies come through the booking channel"
	}
	if it.Do == itemVisitEvent && !unlocodeForm.MatchString(it.Location) {
		it.Do, it.Invalid = "", "the event names no UN/LOCODE (eventLocation or transportCall)"
	}
	if it.Do == itemCarrierFact && (it.Vessel == "" || it.Voyage == "") {
		it.Do, it.Invalid = "", "the event names no vessel or voyage (transportCall)"
	}
	if it.Do == "" {
		it.Kind = "" // nothing converts it
	}
	return []inboundItem{it}
}

// airStatus is Cargo's air status message: an FSU's status of a master air waybill.
type airStatus struct {
	AWB      string       `json:"awb"`
	Status   string       `json:"status"`
	At       time.Time    `json:"at"`
	Airport  string       `json:"airport"`
	Flight   string       `json:"flight"`
	Pieces   int64        `json:"pieces"`
	WeightKg *json.Number `json:"weight_kg"`
}

// fsuFacts are the FSU status codes a PHY fact takes; fsuRecorded those recorded only.
var (
	fsuFacts    = map[string]string{"RCS": phyapi.CarrierAccepted, "MAN": phyapi.CarrierManifested, "DEP": phyapi.CarrierDeparted, "ARR": phyapi.CarrierArrived}
	fsuRecorded = map[string]bool{"BKD": true, "FOH": true, "PRE": true, "RCT": true, "TFD": true, "NFD": true, "AWD": true, "CCD": true,
		"DLV": true, "DDL": true, "TGC": true, "DIS": true, "CRC": true, "AWR": true, "OFLD": true}
)

func airStatusItem(raw json.RawMessage) inboundItem {
	var s airStatus
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return inboundItem{Summary: "a status", Invalid: "not an air status: " + err.Error()}
	}
	it := inboundItem{Summary: strings.TrimSpace(fmt.Sprintf("%s %s %s %s", s.Status, s.AWB, s.Flight, s.Airport)), AWB: s.AWB, Flight: strings.TrimSpace(s.Flight),
		Pieces: s.Pieces, HappenedAt: s.At.UTC()}
	if s.WeightKg != nil {
		kg, err := s.WeightKg.Float64()
		if err != nil || kg <= 0 || kg > 1e7 {
			it.Invalid = "weight_kg is a number of kilograms above 0"
			return it
		}
		it.WeightKg = int64(math.Round(kg)) // whole kilograms as PHY keeps them; under half a kilogram, none (the review's L3)
	}
	fact, applied := fsuFacts[s.Status]
	switch {
	case !kernel.ValidMAWB(s.AWB):
		it.Invalid = fmt.Sprintf("awb %q is not a master air waybill number with its check digit", s.AWB)
	case s.At.IsZero():
		it.Invalid = "the status has no time (at)"
	case s.Status == "RCF": // received from the flight at destination: EVT's milestone of the consolidation (五之三 7)
		it.Do, it.Kind = itemEVTEvidence, "RECEIVED_FROM_FLIGHT"
		if it.Location = strings.TrimSpace(s.Airport); !airportCode.MatchString(it.Location) { // 五之四 2
			it.Do, it.Kind, it.Invalid = "", "", fmt.Sprintf("airport %q is not an IATA airport code", clean(s.Airport))
		}
	case fsuRecorded[s.Status]:
		it.Recorded = fmt.Sprintf("status %s: no command in Cargo takes it", s.Status)
	case !applied:
		it.Invalid = fmt.Sprintf("status %q is not an FSU status code Cargo knows", s.Status)
	case s.Pieces < 1 || it.Flight == "":
		it.Invalid = "the status names its pieces and the flight (the booked flight for RCS)"
	default:
		it.Do, it.Kind = itemAirEvidence, fact
	}
	return it
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
