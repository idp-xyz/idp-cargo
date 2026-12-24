package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"
)

// AIR V0.3: the movement's facts finalized for DOC (AirDocFacts v1, relationship 11). Finalizing freezes a
// version of the master and its houses that DOC builds the MAWB and HAWBs on; any later change returns the
// movement to OPEN, and the next finalization publishes the next version, which marks documents built on an
// older one stale (DOC design 24). Issuing, numbering as a legal instrument and parties stay with DOC.

var ErrNotFinalizable = errors.New("air: AIR_NOT_FINALIZABLE: the movement's facts are not complete for DOC")

// SecuritySPX is the consignment security status of cargo screened by the screening party (CLEARED): secure for
// passenger, all-cargo and all-mail aircraft. AIR never sets it without PHY's screening evidence (G07-03).
const SecuritySPX = "SPX"

// MAWBSourceBooking says the MAWB number came from the airline's booking confirmation (OD-7).
const MAWBSourceBooking = "BOOKING_CONFIRMATION"

// DocFacts is the content of AirDocFacts v1 as published: the master with its airline, MAWB, route, flights,
// totals and security status, and every live house in HAWB order. It carries no parties, contacts, charges or declared
// values (DOC takes parties from COM and ORG). Its JSON form is the published contract and is frozen: a change is
// a new contract version. A version keeps the exact bytes it was published with; they, not this type, are what
// its SHA-256 covers, so stored versions stay readable whatever this code becomes.
type DocFacts struct {
	Version                int         `json:"version"`
	MovementID             string      `json:"movement_id"`
	ConsolidationID        string      `json:"consolidation_id"`
	OperatingLegalEntityID string      `json:"operating_legal_entity_id"`
	Airline                DocAirline  `json:"airline"`
	MAWB                   string      `json:"mawb"`
	MAWBSource             string      `json:"mawb_source"`
	BookingID              string      `json:"booking_id"`
	CapacityVersion        int         `json:"capacity_version"`
	Origin                 DocAirport  `json:"origin"`
	Destination            DocAirport  `json:"destination"`
	LocationEdition        string      `json:"location_edition"`
	Flights                []DocFlight `json:"flights"`
	// FlightParts (V2.129; 八.6c 2) list, when the cargo flies on more than one routing, each routing's flights with the
	// pieces and weights of the houses on it; omitted for a master on one routing, so earlier versions keep their bytes.
	FlightParts []DocFlightPart `json:"flight_parts,omitempty"`
	// ULDs (V2.130; 八.6c 1) are the master's ULDs, each with its number, type, tare and the gross weighed with the tare
	// and nets; the master's gross weight is the cargo's only and does not add them. Omitted for a master with none, so
	// earlier versions keep their bytes.
	ULDs                   []DocULD   `json:"ulds,omitempty"`
	Pieces                 int64      `json:"pieces"`
	GrossWeightGrams       int64      `json:"gross_weight_grams"`
	VolumeCubicCentimetres int64      `json:"volume_cubic_centimetres"`
	ChargeableGrams        int64      `json:"chargeable_grams"`
	ChargeableRule         string     `json:"chargeable_rule"`
	SecurityStatus         string     `json:"security_status"`
	Houses                 []DocHouse `json:"houses"`
}

// DocULD is a ULD of the master (V2.130): its number and type, its tare and the gross weighed with it (in grams, a basis
// other than the master's gross), its houses (HAWBs) and their pieces on it, said to contain (SLAC).
type DocULD struct {
	Number     string   `json:"number"`
	Type       string   `json:"type,omitempty"`
	TareGrams  int64    `json:"tare_grams"`
	GrossGrams int64    `json:"gross_grams"`
	Pieces     int64    `json:"pieces"`
	Houses     []string `json:"houses"`
}

// DocFlightPart is the cargo of a master flying on one routing: its flights, and its houses' pieces and weights (八.6c 2).
// It carries no chargeable weight: the master's is the rule applied to all its cargo, which parts would not add up to.
type DocFlightPart struct {
	Flights                []DocFlight `json:"flights"`
	Houses                 []string    `json:"houses"` // HAWBs
	Pieces                 int64       `json:"pieces"`
	GrossWeightGrams       int64       `json:"gross_weight_grams"`
	VolumeCubicCentimetres int64       `json:"volume_cubic_centimetres"`
}

type DocAirline struct {
	PartyID       string `json:"party_id"`
	PartyRevision int64  `json:"party_revision"`
	Designator    string `json:"designator"`
	AWBPrefix     string `json:"awb_prefix"`
}

type DocAirport struct {
	Code string `json:"code"` // UN/LOCODE
	IATA string `json:"iata"`
}

type DocFlight struct {
	Flight string     `json:"flight"`
	From   DocAirport `json:"from"`
	To     DocAirport `json:"to"`
	ETD    time.Time  `json:"etd"`
	ETA    time.Time  `json:"eta"`
}

// DocHouse is a live house of the published facts: its HAWB, the FUL plan and evidence versions its facts came
// from, PHY's measures with the documented chargeable weight, the security status with the screening evidence,
// and its parts with the goods description of their order lines.
type DocHouse struct {
	ShipmentID             string      `json:"shipment_id"`
	HAWB                   string      `json:"hawb"`
	PlanVersion            int         `json:"plan_version"`
	EvidenceVersion        int         `json:"evidence_version"`
	Basis                  string      `json:"basis"`
	Pieces                 int64       `json:"pieces"`
	GrossWeightGrams       int64       `json:"gross_weight_grams"`
	VolumeCubicCentimetres int64       `json:"volume_cubic_centimetres"`
	ChargeableGrams        int64       `json:"chargeable_grams"`
	SecurityStatus         string      `json:"security_status"`
	Screenings             []Screening `json:"screenings"`
	Parts                  []DocPart   `json:"parts"`
	// WindowDrift (V2.110): the first flight's ETD lies outside the window the customer agreed to. Since V2.110 the
	// movement is finalized with it (until then a house drifting refused the finalization) and DOC issues no HAWB of the
	// house until the customer's answer is recorded in FUL and the house refreshed. Left out when false, so that
	// versions published before keep their content.
	WindowDrift bool `json:"window_drift,omitempty"`
}

type DocPart struct {
	ObligationID      string `json:"obligation_id"`
	ObligationVersion int64  `json:"obligation_version"`
	OrderID           string `json:"order_id"`
	Packs             int64  `json:"packs"`
	PackageType       string `json:"package_type"`
	GoodsDescription  string `json:"goods_description"`
}

// Digest is the SHA-256 of a version's published bytes, in hexadecimal.
func Digest(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// DocFactsVersion is one immutable published version: Content is the JSON as published, SHA256 its digest, and
// Facts the content read back.
type DocFactsVersion struct {
	No        int
	Content   []byte
	Facts     DocFacts
	SHA256    string
	By        string
	At        time.Time
	EnteredAt time.Time
}

// Finalize publishes the next AirDocFacts version of an OPEN movement with at least one live house. current is
// FUL's AirOperationPlan of every live house as read just before (T3): each must still report the house attached
// with the plan version and measures AIR froze (else the house is refreshed or ended first). Every house must be
// on PHY's measures (RECEIVED or TENDERED), cleared by screening (SPX) with the evidence, with the goods
// description of every part, and depart within its window (else FUL re-plans first). The movement becomes FINAL.
func (m *Movement) Finalize(current []Plan, by string, at time.Time) error {
	if m.state.State != StateOpen {
		return ErrInvalidTransition
	}
	houses := m.Houses()
	if len(houses) == 0 {
		return fmt.Errorf("%w: no house", ErrNotFinalizable)
	}
	plans := map[string]Plan{}
	var rule Measure // the rule in force, which every house's facts are found fresh under
	for _, p := range current {
		plans[p.ShipmentID] = p
		if rule == (Measure{}) {
			rule = p.Measure
		} else if p.Measure != rule {
			return fmt.Errorf("%w: FUL's plans were read under two measure rules (%s, %s); finalize again", ErrNotFinalizable, rule.Code, p.Measure.Code)
		}
	}
	if !rule.valid() {
		return fmt.Errorf("%w: the reference data has no measure rule in force for AIR, which the master's chargeable weight is computed by", ErrNotFinalizable)
	}
	for _, h := range houses {
		p, ok := plans[h.ShipmentID]
		if !ok {
			return fmt.Errorf("%w: FUL's plan of %s was not read", ErrNotFinalizable, h.ShipmentID)
		}
		if p.EvidenceDue { // FUL's evidence is PHY's current one (八.6e 1; the review of V2.130, H1)
			return fmt.Errorf("%w: EVIDENCE_NOT_IN_STEP: FUL's evidence of %s %s is behind PHY's (cargo loaded, unloaded or weighed since); FUL records it "+
				"again and the house is refreshed first", ErrNotFinalizable, h.HAWB, h.ShipmentID)
		}
		if h.Facts.Rule != rule.Code { // the freshness check below says so too; a master and its houses are under one rule
			return fmt.Errorf("%w: STALE_HOUSE: %s %s is measured under %s, the rule in force is %s; refresh it first", ErrNotFinalizable, h.HAWB, h.ShipmentID,
				h.Facts.Rule, rule.Code)
		}
		if err := m.admits(p); err != nil {
			return fmt.Errorf("%w: STALE_HOUSE: FUL no longer reports %s %s as AIR froze it (%v); once FUL's plan is confirmed, refresh the house, or end its association",
				ErrNotFinalizable, h.HAWB, h.ShipmentID, err)
		}
		f, err := facts(p)
		if err != nil { // facts AIR cannot take: no refresh takes them either (the review of V2.130, L3)
			return fmt.Errorf("%w: FUL reports facts of %s %s that AIR cannot take: %v", ErrNotFinalizable, h.HAWB, h.ShipmentID, err)
		}
		if p.PlanVersion != h.PlanVersion || !sameMeasures(f, h.Facts) || !sameWindow(p.Window, h.Window) ||
			!m.sameLine(h, p) { // the booking line it flies on too (V2.129; 八.6d 2)
			return fmt.Errorf("%w: STALE_HOUSE: FUL reports newer facts of %s %s; refresh it first", ErrNotFinalizable, h.HAWB, h.ShipmentID)
		}
		f = h.Facts
		var onULDs int64
		for _, u := range f.ULDs {
			onULDs += u.HousePieces
		}
		switch {
		case f.Basis == BasisPlanned:
			return fmt.Errorf("%w: %s %s is on planned quantities; FUL relays PHY's measures first", ErrNotFinalizable, h.HAWB, h.ShipmentID)
		case f.Security != SecurityCleared:
			return fmt.Errorf("%w: %s %s is not cleared by screening (security %q)", ErrNotFinalizable, h.HAWB, h.ShipmentID, f.Security)
		case len(f.Screenings) == 0:
			return fmt.Errorf("%w: %s %s has no screening evidence; FUL records PHY's evidence again and the house is refreshed first", ErrNotFinalizable,
				h.HAWB, h.ShipmentID)
		case f.Volume.Amount < 1 && onULDs < f.Pieces: // a house wholly on ULDs is charged by them (the review of V2.130, L3)
			return fmt.Errorf("%w: %s %s has no measured volume, so neither it nor the master has a chargeable weight; PHY measures it first",
				ErrNotFinalizable, h.HAWB, h.ShipmentID)
		}
		for _, s := range f.Screenings {
			if s.Outcome != "PASSED" && s.Outcome != "NOT_REQUIRED" {
				return fmt.Errorf("%w: %s %s lot %s screening %s", ErrNotFinalizable, h.HAWB, h.ShipmentID, s.LotID, s.Outcome)
			}
		}
		for _, p := range f.Parts {
			if blank(p.GoodsDescription) {
				return fmt.Errorf("%w: %s %s has no goods description for %s (FUL planned the part before it kept COM's description)",
					ErrNotFinalizable, h.HAWB, h.ShipmentID, p.ObligationID)
			}
		}
	}
	if _, err := m.Weights(rule); err != nil { // the master's weights from the cargo in force (V2.130; 八.6)
		return err
	}
	if err := m.changeable(by, at); err != nil {
		return err
	}
	facts := m.docFacts(len(m.state.DocFacts)+1, rule)
	content, err := json.Marshal(facts)
	if err != nil {
		return err
	}
	m.state.DocFacts = append(m.state.DocFacts, DocFactsVersion{No: facts.Version, Content: content, Facts: facts, SHA256: Digest(content), By: by,
		At: at.UTC()})
	m.state.State = StateFinal
	m.record(eventFinalized, at, "", 0, "")
	m.pending[len(m.pending)-1].FactsVersion = facts.Version
	return nil
}

func docAirport(a Airport) DocAirport { return DocAirport{Code: a.Code.Code, IATA: a.IATA} }

func docFlights(segments []Segment) []DocFlight {
	var out []DocFlight
	for _, s := range segments {
		out = append(out, DocFlight{Flight: s.Flight, From: docAirport(s.From), To: docAirport(s.To), ETD: s.ETD.UTC(), ETA: utc(s.ETA)})
	}
	return out
}

// routingKey identifies a routing by its flights and departures.
func routingKey(segments []Segment) string {
	var b strings.Builder
	for _, s := range segments {
		fmt.Fprintf(&b, "%s/%s/%s/%d;", s.Flight, s.From.Code.Code, s.To.Code.Code, s.ETD.Unix())
	}
	return b.String()
}

// docFacts builds the content of a version from the movement as it stands, the master's chargeable weight under the
// rule its houses' facts are under.
func (m *Movement) docFacts(version int, rule Measure) DocFacts {
	st, link := m.state, m.Current()
	w, _ := m.Weights(rule)
	pieces, grams, cm3, chargeable := w.Pieces, w.Grams, w.CubicCm, w.Chargeable
	f := DocFacts{Version: version, MovementID: string(st.MovementID), ConsolidationID: st.ConsolidationID, OperatingLegalEntityID: st.LegalEntityID,
		Airline: DocAirline{PartyID: st.Airline.PartyID, PartyRevision: st.Airline.PartyRevision, Designator: st.Airline.Designator,
			AWBPrefix: st.Airline.AWBPrefix},
		MAWB: st.MAWB.Number, MAWBSource: MAWBSourceBooking, BookingID: link.BookingID, CapacityVersion: link.CapacityVersion,
		Origin: docAirport(st.Origin), Destination: docAirport(st.Destination), LocationEdition: st.Edition, Pieces: pieces, GrossWeightGrams: grams,
		VolumeCubicCentimetres: cm3, ChargeableGrams: chargeable, ChargeableRule: rule.Code, SecurityStatus: SecuritySPX}
	for _, u := range w.ULDs {
		f.ULDs = append(f.ULDs, DocULD{Number: u.Number, Type: u.Type, TareGrams: u.TareKg * 1000, GrossGrams: u.GrossKg * 1000, Pieces: u.HousePieces,
			Houses: u.Houses})
	}
	houses := m.Houses()
	slices.SortFunc(houses, func(a, b Entry) int { return strings.Compare(a.HAWB, b.HAWB) }) // a stable order across versions
	// the master names the first-leg flight: the earliest first leg among the routings that carry houses, else the MAWB
	// booking's first line; each routing's cargo is listed apart when there are several (八.6c 2)
	var parts []DocFlightPart
	routing := map[string]int{}
	for _, h := range houses {
		segments := m.flightsOf(h)
		if len(segments) == 0 { // a house on no line of the movement: stale, which Finalize refuses first
			continue
		}
		key := routingKey(segments)
		i, ok := routing[key]
		if !ok {
			i, routing[key] = len(parts), len(parts)
			parts = append(parts, DocFlightPart{Flights: docFlights(segments)})
		}
		v, _ := CubicCentimetres(h.Facts.Volume)
		p := &parts[i]
		// the routing's gross is the cargo's as the master's: its houses' loose gross and its ULDs' cargo below (V2.130)
		p.Houses, p.Pieces, p.GrossWeightGrams, p.VolumeCubicCentimetres = append(p.Houses, h.HAWB), p.Pieces+h.Facts.Pieces,
			p.GrossWeightGrams+w.loose[h.ShipmentID], p.VolumeCubicCentimetres+v
	}
	for _, u := range w.ULDs {
		if i, ok := routing[u.routing]; ok {
			parts[i].GrossWeightGrams += u.CargoKg * 1000
		}
	}
	slices.SortStableFunc(parts, func(a, b DocFlightPart) int { return a.Flights[0].ETD.Compare(b.Flights[0].ETD) })
	f.Flights = docFlights(link.First())
	if len(parts) > 0 {
		f.Flights = parts[0].Flights // the earliest first leg
	}
	if len(parts) > 1 {
		f.FlightParts = parts
	}
	for _, h := range houses {
		g, _ := Grams(h.Facts.GrossWeight)
		v, _ := CubicCentimetres(h.Facts.Volume)
		d := DocHouse{ShipmentID: h.ShipmentID, HAWB: h.HAWB, PlanVersion: h.PlanVersion, EvidenceVersion: h.Facts.Evidence, Basis: h.Facts.Basis,
			Pieces: h.Facts.Pieces, GrossWeightGrams: g, VolumeCubicCentimetres: v, ChargeableGrams: h.Facts.ChargeableGrams, SecurityStatus: SecuritySPX,
			WindowDrift: m.WindowDrift(h)}
		for _, s := range h.Facts.Screenings {
			s.ScreenedAt = s.ScreenedAt.UTC()
			d.Screenings = append(d.Screenings, s)
		}
		for _, p := range h.Facts.Parts {
			d.Parts = append(d.Parts, DocPart{ObligationID: p.ObligationID, ObligationVersion: p.ObligationVersion, OrderID: p.OrderID, Packs: p.Packs,
				PackageType: p.PackageType, GoodsDescription: p.GoodsDescription})
		}
		f.Houses = append(f.Houses, d)
	}
	return f
}

// reopen returns a FINAL movement to OPEN on any change and says so (AirDocFactsSuperseded.v1): the published
// version stays as it was, DOC marks documents built on it stale, and the next finalization publishes the next one.
func (m *Movement) reopen(at time.Time) {
	if m.state.State == StateFinal {
		m.state.State = StateOpen
		m.record(eventSuperseded, at, "", 0, "")
		m.pending[len(m.pending)-1].FactsVersion = len(m.state.DocFacts)
	}
}

// open reports whether the movement takes changes: OPEN, or FINAL (which a change returns to OPEN).
func (m *Movement) open() bool { return m.state.State == StateOpen || m.state.State == StateFinal }

// readDocFacts reads each stored version's content back from its published bytes, which must match the digest.
// Only the bytes are checked, never a rendering by today's code, so a stored version always reads.
func (m *Movement) readDocFacts() error {
	for i := range m.state.DocFacts {
		v := &m.state.DocFacts[i]
		var f DocFacts
		if v.No != i+1 || len(v.Content) == 0 || Digest(v.Content) != v.SHA256 || json.Unmarshal(v.Content, &f) != nil {
			return fmt.Errorf("doc facts version %d content", i+1)
		}
		v.Facts = f
		if v.Facts.Version != v.No || v.Facts.MovementID != string(m.state.MovementID) || blank(v.By) || v.At.IsZero() ||
			(i > 0 && v.At.Before(m.state.DocFacts[i-1].At)) {
			return fmt.Errorf("doc facts version %d", i+1)
		}
	}
	if m.state.State == StateFinal && len(m.state.DocFacts) == 0 {
		return fmt.Errorf("FINAL without doc facts")
	}
	return nil
}

// describes reports whether a version names the movement's current booking link and exactly its live houses at
// their plan and evidence versions. The database holds a FINAL movement to its latest version; this guards reads.
func (m *Movement) describes(f DocFacts) bool {
	link, houses := m.Current(), m.Houses()
	if f.BookingID != link.BookingID || f.CapacityVersion != link.CapacityVersion || len(f.Houses) != len(houses) {
		return false
	}
	type key struct {
		shipment, hawb string
		plan, evidence int
	}
	live := map[key]bool{}
	for _, h := range houses {
		live[key{h.ShipmentID, h.HAWB, h.PlanVersion, h.Facts.Evidence}] = true
	}
	for _, h := range f.Houses {
		if !live[key{h.ShipmentID, h.HAWB, h.PlanVersion, h.EvidenceVersion}] {
			return false
		}
	}
	return true
}

// LatestDocFacts returns the latest published version and whether it is current: the movement is FINAL and has
// not changed since. A version that is not current is SUPERSEDED for DOC.
func (m *Movement) LatestDocFacts() (DocFactsVersion, bool, bool) {
	return m.DocFactsVersion(len(m.state.DocFacts))
}

// DocFactsVersion returns a published version by number and whether it is current.
func (m *Movement) DocFactsVersion(no int) (DocFactsVersion, bool, bool) {
	n := len(m.state.DocFacts)
	if no < 1 || no > n {
		return DocFactsVersion{}, false, false
	}
	v := m.state.DocFacts[no-1]
	return v, no == n && m.state.State == StateFinal && m.describes(v.Facts), true
}

func sameScreenings(a, b []Screening) bool {
	return len(a) == len(b) && (len(a) == 0 || reflect.DeepEqual(a, b))
}
