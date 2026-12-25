package domain

import (
	"fmt"
	"slices"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// State is an air movement's state: OPEN; FINAL once its facts are finalized for DOC (AirDocFacts v1), until a
// change returns it to OPEN; CANCELLED.
type State string

const (
	StateOpen      State = "OPEN"
	StateFinal     State = "FINAL"
	StateCancelled State = "CANCELLED"
)

// MAWB is the movement's master air waybill number, taken from the airline's booking confirmation (OD-7); it is
// voided only with the movement, since another MAWB is another movement.
type MAWB struct {
	Number          string
	Voided          bool
	BookingID       string
	CapacityVersion int
}

// Booking is what AIR reads of a CarrierBooking v1 to link a movement to it (T3).
type Booking struct {
	BookingID       string
	Revision        int64
	AirConsol       bool
	InForce         bool // CONFIRMED, CHANGE_REQUESTED or CANCELLATION_REQUESTED, with capacity
	ConsumerID      string
	LegalEntityID   string
	Airline         Airline
	Origin          Airport
	Destination     Airport
	Edition         string
	MAWB            string
	CapacityVersion int
	Lines           []BookingLine // its confirmed lines with their flights (V2.129: one or more)
}

// Link is one immutable link to a capacity version of the booking, with its flights; the latest is current.
type Link struct {
	No              int
	BookingID       string
	BookingRevision int64
	CapacityVersion int
	Lines           []LinkLine // its lines with their flights (V2.129)
	By              string
	At              time.Time
	EnteredAt       time.Time
}

// Plan is what AIR reads of FUL's AirOperationPlan v1 for a house (T3).
type Plan struct {
	ShipmentID      string
	Revision        int64
	Status          string // DRAFT, PLANNED or CANCELLED
	PlanVersion     int
	LegalEntityID   string
	Mode            string
	Origin          kernel.LocationCode
	Destination     kernel.LocationCode
	Window          kernel.ValidityInterval
	Pieces          int64
	GrossWeight     kernel.Quantity
	Volume          kernel.Quantity
	Parts           []Part
	ConsolidationID string
	// PHY's verified measures as FUL relays them (AirOperationPlan v1); MeasuredBasis is empty while none.
	EvidenceVersion int
	MeasuredBasis   string
	MeasuredPieces  int64
	MeasuredWeight  kernel.Quantity
	MeasuredVolume  kernel.Quantity
	Security        string
	Screenings      []Screening // the lots' latest screening results
	// BookingID, CapacityVersion and Line are the booking line FUL links the house's main carriage to (V2.129); empty
	// when FUL links it to none.
	BookingID       string
	CapacityVersion int
	Line            int
	// ULDs are the completed ULDs with packs of the house, from FUL's latest evidence (V2.130); OpenULDPieces its pieces
	// on ULDs being built, reopened or reworked (八.6e 1).
	ULDs          []HouseULD
	OpenULDPieces int64
	// EvidenceDue is set by Finalize's read: FUL's latest evidence of the house is behind PHY's (八.6e 1).
	EvidenceDue bool
	// Measure is the rule in force the house's chargeable weight is computed by (V2.118), set by whoever reads the plan.
	Measure Measure
}

// Facts are a house's frozen quantities with its documented chargeable weight in grams.
type Facts struct {
	Pieces          int64
	GrossWeight     kernel.Quantity
	Volume          kernel.Quantity
	ChargeableGrams int64
	Rule            string
	Basis           string
	Evidence        int         // FUL's evidence version the measures came from; 0 for PLANNED
	Security        string      // the security state FUL relayed with them
	Screenings      []Screening // the screening evidence FUL relayed with them
	Parts           []Part
	ULDs            []HouseULD // the completed ULDs with packs of the house, frozen with its measures (V2.130)
	OpenULDPieces   int64      // its pieces on ULDs being built, reopened or reworked (八.6e 1)
}

// Start and end kinds of an entry.
const (
	StartAssociated = "ASSOCIATED"
	StartRefreshed  = "REFRESHED"
	EndRefreshed    = "REFRESHED"
	EndDetached     = "DETACHED"
	EndTransferred  = "TRANSFERRED"
	EndCancelled    = "SHIPMENT_CANCELLED"
)

// Entry is one immutable house air waybill entry; only its end is written later, once. A refresh ends one entry
// and starts the next with the same HAWB.
type Entry struct {
	No          int
	ShipmentID  string
	HAWB        string
	FULRevision int64
	PlanVersion int
	Window      kernel.ValidityInterval
	Facts       Facts
	// BookingID, CapacityVersion and Line are the booking line the house flies on (V2.129, from FUL's link); empty for a
	// house FUL linked to no line, which flies on the MAWB booking's first line.
	BookingID       string
	CapacityVersion int
	Line            int
	Start           string
	Predecessor     int
	By              string
	At              time.Time
	EnteredAt       time.Time
	End             string
	EndedBy         string
	EndedAt         time.Time
	EndEnteredAt    time.Time
	Successor       int
}

// Live reports whether the entry has not ended.
func (e Entry) Live() bool { return e.End == "" }

// MovementState is a stored movement, for persistence.
type MovementState struct {
	TenantID        TenantID
	MovementID      MovementID
	ConsolidationID string
	LegalEntityID   string
	Airline         Airline
	Origin          Airport
	Destination     Airport
	Edition         string
	State           State
	MAWB            MAWB
	Links           []Link
	Unlinks         []Unlink // bookings taken off the movement (V2.129)
	Entries         []Entry
	DocFacts        []DocFactsVersion
	CancelReason    string
	CancelledBy     string
	CancelledAt     time.Time
}

// Movement is the aggregate root (AirMovement). Links and entries are only added; an entry ends once.
type Movement struct {
	state   MovementState
	links   int
	unlinks int
	entries int
	docs    int
	ended   []int
	pending []Event
}

// Event carries identifiers only.
type Event struct {
	Type            string
	At              time.Time
	TenantID        TenantID
	SubjectID       string
	ConsolidationID string
	ShipmentID      string
	EntryNo         int
	BookingID       string
	CapacityVersion int
	Reason          string
	FactsVersion    int
}

const (
	eventOpened     = "AirMovementOpened.v1"
	eventLinked     = "FlightSegmentsLinked.v1"
	eventAssigned   = "MawbAssigned.v1"
	eventVoided     = "MawbVoided.v1"
	eventAssociated = "HouseWaybillAssociated.v1"
	eventRefreshed  = "HouseWaybillFactsRefreshed.v1"
	eventEnded      = "HouseWaybillAssociationEnded.v1"
	eventCancelled  = "AirMovementCancelled.v1"
	eventUnlinked   = "CarrierBookingUnlinked.v1"
	eventFinalized  = "AirDocFactsFinalized.v1"
	eventSuperseded = "AirDocFactsSuperseded.v1"
)

// OpenMovement opens the air movement of a consolidation from its booking: an air consolidation booking in force,
// allocated to the consolidation, with one capacity line and a MAWB of the airline's prefix. The movement takes the
// airline, operating legal entity, route, MAWB and flights from it.
func OpenMovement(tenant TenantID, id MovementID, consolidation string, b Booking, by string, at time.Time) (*Movement, error) {
	if !identifier(string(tenant)) || !identifier(string(id)) || !identifier(consolidation) || blank(by) || at.IsZero() {
		return nil, ErrInvalidMovement
	}
	if err := b.check(consolidation); err != nil {
		return nil, err
	}
	m := &Movement{state: MovementState{TenantID: tenant, MovementID: id, ConsolidationID: consolidation, LegalEntityID: b.LegalEntityID,
		Airline: b.Airline, Origin: b.Origin, Destination: b.Destination, Edition: b.Edition, State: StateOpen,
		MAWB: MAWB{Number: b.MAWB, BookingID: b.BookingID, CapacityVersion: b.CapacityVersion}}}
	m.addLink(b, by, at)
	m.record(eventOpened, at, "", 0, "")
	m.record(eventAssigned, at, "", 0, "")
	m.record(eventLinked, at, "", 0, "")
	return m, nil
}

// check validates a booking for a consolidation.
func (b Booking) check(consolidation string) error {
	bad := func(what string) error { return fmt.Errorf("%w: %s", ErrInvalidBooking, what) }
	switch {
	case !b.AirConsol || !b.InForce:
		return bad("an air consolidation booking with confirmed capacity in force")
	case b.ConsumerID != consolidation:
		return bad("allocated to another consolidation")
	case !identifier(b.BookingID) || b.Revision < 1 || b.CapacityVersion < 1 || !identifier(b.LegalEntityID) || !b.Airline.valid():
		return bad("booking, capacity version, legal entity and airline codes")
	case !ValidMAWB(b.MAWB) || b.MAWB[:3] != b.Airline.AWBPrefix:
		return bad("a MAWB number of the airline's prefix")
	case len(b.Lines) < 1 || len(b.Lines) > 20:
		return bad("one to twenty capacity lines")
	case !b.Origin.valid() || !b.Destination.valid() || b.Origin.Code == b.Destination.Code || !editionForm.MatchString(b.Edition):
		return bad("a resolved airport route")
	}
	for i, l := range b.Lines {
		if l.No != i+1 {
			return bad(fmt.Sprintf("line %d numbered in order", i+1))
		}
		if err := checkSegments(l.Segments, b.Origin, b.Destination, b.Airline.Designator); err != nil {
			return fmt.Errorf("%w (line %d)", err, l.No)
		}
	}
	return nil
}

func checkSegments(segments []Segment, origin, destination Airport, designator string) error {
	bad := func(format string, args ...any) error {
		return fmt.Errorf("%w: %s", ErrInvalidBooking, fmt.Sprintf(format, args...))
	}
	if len(segments) == 0 || len(segments) > 9 {
		return bad("one to nine flights")
	}
	for i, s := range segments {
		switch {
		case !flightForm.MatchString(s.Flight) || s.Flight[:2] != designator:
			return bad("flight %d %q of the airline %s", i+1, s.Flight, designator)
		case !s.From.valid() || !s.To.valid() || s.From.Code == s.To.Code:
			return bad("flight %d airports", i+1)
		case i == 0 && s.From.Code != origin.Code, i == len(segments)-1 && s.To.Code != destination.Code:
			return bad("the flights run from the movement's origin to its destination")
		case i > 0 && (s.From.Code != segments[i-1].To.Code || s.ETD.Before(segments[i-1].ETD)):
			return bad("flight %d does not follow flight %d", i+1, i)
		case s.ETD.IsZero() || (!s.ETA.IsZero() && !s.ETA.After(s.ETD)):
			return bad("flight %d estimated times", i+1)
		}
	}
	return nil
}

// LinkBooking takes a newer capacity version of a booking the movement links, or links another booking of the
// consolidation holding its MAWB (V2.129; 八.6a): same airline, consolidation, route, legal entity and MAWB; a booking's
// flights are replaced and the old ones kept. Houses stay as they are.
func (m *Movement) LinkBooking(b Booking, by string, at time.Time) error {
	if !m.open() {
		return ErrInvalidTransition
	}
	if err := b.check(m.state.ConsolidationID); err != nil {
		return err
	}
	current, linked := m.Linked(b.BookingID)
	switch {
	case linked && b.CapacityVersion <= current.CapacityVersion:
		return fmt.Errorf("%w: capacity version %d is linked already", ErrInvalidChange, current.CapacityVersion)
	case b.MAWB != m.state.MAWB.Number || b.Airline.PartyID != m.state.Airline.PartyID || b.Origin.Code != m.state.Origin.Code ||
		b.Destination.Code != m.state.Destination.Code || b.LegalEntityID != m.state.LegalEntityID:
		return fmt.Errorf("%w: another MAWB, airline, route or legal entity is another movement", ErrInvalidBooking)
	}
	// a newer version may drop a house's line: the house then flies on no line of the movement until FUL links it on the
	// new version and AIR refreshes it; Finalize refuses it meanwhile (八.6d 2; the check of the corrections, N1)
	if err := m.changeable(by, at); err != nil {
		return err
	}
	m.reopen(at)
	m.addLink(b, by, at)
	m.record(eventLinked, at, "", 0, "")
	m.pending[len(m.pending)-1].BookingID, m.pending[len(m.pending)-1].CapacityVersion = b.BookingID, b.CapacityVersion // the booking linked
	return nil
}

func (m *Movement) addLink(b Booking, by string, at time.Time) {
	var lines []LinkLine
	for _, l := range b.Lines {
		segments := append([]Segment(nil), l.Segments...)
		for i := range segments {
			segments[i].ETD, segments[i].ETA = segments[i].ETD.UTC(), utc(segments[i].ETA)
		}
		lines = append(lines, LinkLine{No: l.No, Segments: segments})
	}
	m.state.Links = append(m.state.Links, Link{No: len(m.state.Links) + 1, BookingID: b.BookingID, BookingRevision: b.Revision,
		CapacityVersion: b.CapacityVersion, Lines: lines, By: by, At: at.UTC()})
}

// admits checks a house's plan against the movement.
func (m *Movement) admits(p Plan) error {
	switch {
	case !m.open():
		return ErrInvalidTransition
	case p.Status != "PLANNED" || p.Mode != "AIR" || p.ConsolidationID != m.state.ConsolidationID || p.LegalEntityID != m.state.LegalEntityID ||
		p.Origin != m.state.Origin.Code || p.Destination != m.state.Destination.Code:
		return fmt.Errorf("%w: %s is %s %s in %q of %s, %s-%s", ErrNotAttached, p.ShipmentID, p.Status, p.Mode, p.ConsolidationID, p.LegalEntityID,
			p.Origin.Code, p.Destination.Code)
	case !identifier(p.ShipmentID) || p.Revision < 1 || p.PlanVersion < 1 || p.Pieces < 1 || len(p.Parts) == 0:
		return fmt.Errorf("%w: plan of %s", ErrInvalidChange, p.ShipmentID)
	}
	if p.BookingID != "" { // the house flies on a line of a booking the movement links (V2.129)
		l, ok := m.Linked(p.BookingID)
		if !ok {
			return fmt.Errorf("%w: %s is on booking %s, which the movement does not link", ErrInvalidBooking, p.ShipmentID, p.BookingID)
		}
		// the house by booking, capacity version and line, as FUL links it (八.6d 2)
		if l.CapacityVersion != p.CapacityVersion {
			return fmt.Errorf("%w: %s is on %s v%d; the movement links v%d: link the booking's version first", ErrInvalidBooking, p.ShipmentID,
				p.BookingID, p.CapacityVersion, l.CapacityVersion)
		}
		if _, ok = l.line(p.Line); !ok {
			return fmt.Errorf("%w: %s is on line %d of %s v%d, which has no such line: link the house to a line of it in FUL first", ErrInvalidBooking,
				p.ShipmentID, p.Line, p.BookingID, p.CapacityVersion)
		}
	}
	return nil
}

// facts are the quantities AIR freezes for a house: PHY's measures when FUL relays them, else FUL's plan; the
// parts stay as planned (PHY counts a house's packs, not its parts').
func facts(p Plan) (Facts, error) {
	if !p.Measure.valid() {
		return Facts{}, fmt.Errorf("%w: no measure rule for %s", ErrInvalidChange, p.ShipmentID)
	}
	f := Facts{Pieces: p.Pieces, GrossWeight: p.GrossWeight, Volume: p.Volume, Basis: BasisPlanned, Security: p.Security, Rule: p.Measure.Code,
		Parts: append([]Part(nil), p.Parts...)}
	for _, s := range p.Screenings {
		if !s.valid() {
			return Facts{}, fmt.Errorf("%w: screening of %s", ErrInvalidChange, p.ShipmentID)
		}
		s.ScreenedAt = s.ScreenedAt.UTC()
		f.Screenings = append(f.Screenings, s)
	}
	for _, part := range f.Parts {
		if part.GoodsDescription != "" && !text(part.GoodsDescription) {
			return Facts{}, fmt.Errorf("%w: goods description of %s", ErrInvalidChange, p.ShipmentID)
		}
	}
	seen := map[string]bool{}
	var onULDs, gramsOn, cm3On int64
	if p.OpenULDPieces < 0 {
		return Facts{}, fmt.Errorf("%w: pieces of %s on open ULDs", ErrInvalidChange, p.ShipmentID)
	}
	f.OpenULDPieces = p.OpenULDPieces
	for _, u := range p.ULDs { // one row a ULD, its pieces, weight and volume within the house's
		if u.HouseWeight.Amount == 0 { // a share that rounds to zero has no unit (the review's M1)
			u.HouseWeight = kernel.Quantity{}
		}
		if u.HouseVolume.Amount == 0 {
			u.HouseVolume = kernel.Quantity{}
		}
		if !u.valid() || seen[u.ExecutionID] {
			return Facts{}, fmt.Errorf("%w: ULD %s of %s", ErrInvalidChange, u.Number, p.ShipmentID)
		}
		g, _ := Grams(u.HouseWeight)
		v, _ := CubicCentimetres(u.HouseVolume)
		seen[u.ExecutionID], onULDs, gramsOn, cm3On = true, onULDs+u.HousePieces, gramsOn+g, cm3On+v
		f.ULDs = append(f.ULDs, u)
	}
	if p.MeasuredBasis != "" {
		if !basisValid(p.MeasuredBasis) || p.MeasuredBasis == BasisPlanned || p.EvidenceVersion < 1 || p.MeasuredPieces < 1 {
			return Facts{}, fmt.Errorf("%w: measures of %s", ErrInvalidChange, p.ShipmentID)
		}
		f.Pieces, f.GrossWeight, f.Volume, f.Basis, f.Evidence = p.MeasuredPieces, p.MeasuredWeight, p.MeasuredVolume, p.MeasuredBasis, p.EvidenceVersion
	}
	if !securityValid(f.Security) || f.Evidence < 0 {
		return Facts{}, fmt.Errorf("%w: security %q", ErrInvalidChange, f.Security)
	}
	if f.Volume.Amount == 0 {
		f.Volume = kernel.Quantity{}
	}
	if onULDs > f.Pieces || (len(f.ULDs) > 0 && f.Basis == BasisPlanned) { // pieces on open ULDs: Weights refuses them (八.6e 1)
		return Facts{}, fmt.Errorf("%w: %s has %d pieces on ULDs of its %d %s", ErrInvalidChange, p.ShipmentID, onULDs, f.Pieces, f.Basis)
	}
	grams, err := Grams(f.GrossWeight)
	if err != nil {
		return Facts{}, err
	}
	cm3, err := CubicCentimetres(f.Volume)
	if err != nil {
		return Facts{}, err
	}
	if grams < 1 {
		return Facts{}, fmt.Errorf("%w: a house needs its gross weight", ErrInvalidChange)
	}
	if gramsOn > grams || cm3On > cm3 && cm3 > 0 {
		return Facts{}, fmt.Errorf("%w: %s has more weight or volume on ULDs than its own", ErrInvalidChange, p.ShipmentID)
	}
	var ok bool
	if f.ChargeableGrams, ok = p.Measure.Chargeable(grams, cm3); !ok {
		return Facts{}, fmt.Errorf("%w: the chargeable weight of %s is past the largest figure", ErrInvalidChange, p.ShipmentID)
	}
	return f, nil
}

// sameMeasures reports whether two facts document the same quantities, security state and screening evidence.
// sameMeasures reports whether two facts are the same measures under the same rule: a house measured under a rule no
// longer in force is refreshed onto the rule in force (V2.118), so that a master and its houses are under one rule.
func sameMeasures(a, b Facts) bool {
	return a.Pieces == b.Pieces && a.GrossWeight == b.GrossWeight && a.Volume == b.Volume && a.Basis == b.Basis && a.Security == b.Security &&
		a.Rule == b.Rule && sameScreenings(a.Screenings, b.Screenings) && slices.Equal(a.ULDs, b.ULDs) && a.OpenULDPieces == b.OpenULDPieces
}

// Associate associates a house that FUL reports attached to the consolidation, with its HAWB number.
func (m *Movement) Associate(p Plan, hawb, by string, at time.Time) error {
	if err := m.admits(p); err != nil {
		return err
	}
	if !ValidHAWB(hawb) {
		return ErrInvalidHAWB
	}
	for _, e := range m.state.Entries {
		if e.Live() && (e.ShipmentID == p.ShipmentID || e.HAWB == hawb) {
			return fmt.Errorf("%w: %s / %s", ErrAlreadyAssociated, e.ShipmentID, e.HAWB)
		}
	}
	f, err := facts(p)
	if err != nil {
		return err
	}
	if err = m.changeable(by, at); err != nil {
		return err
	}
	m.reopen(at)
	no := m.addEntry(p, hawb, f, StartAssociated, 0, by, at)
	m.record(eventAssociated, at, p.ShipmentID, no, "")
	return nil
}

// Refresh takes FUL's newer plan version of a live house, or the measures FUL newly relays from PHY, into a new
// entry with the same HAWB.
func (m *Movement) Refresh(p Plan, by string, at time.Time) error {
	i, err := m.live(p.ShipmentID)
	if err != nil {
		return err
	}
	if err = m.admits(p); err != nil {
		return err
	}
	f, err := facts(p)
	if err != nil {
		return err
	}
	if e := m.state.Entries[i]; p.PlanVersion == e.PlanVersion && sameMeasures(f, e.Facts) && sameWindow(p.Window, e.Window) &&
		p.BookingID == e.BookingID && p.Line == e.Line && p.CapacityVersion == e.CapacityVersion {
		return ErrNothingToRefresh
	}
	if err = m.changeable(by, at); err != nil {
		return err
	}
	m.reopen(at)
	old := m.state.Entries[i]
	m.end(i, EndRefreshed, len(m.state.Entries)+1, by, at) // entries are numbered across the movement
	no := m.addEntry(p, old.HAWB, f, StartRefreshed, old.No, by, at)
	m.record(eventRefreshed, at, p.ShipmentID, no, "")
	return nil
}

// EndAssociation ends a house's entry once FUL no longer reports the shipment attached to the consolidation:
// TRANSFERRED when attached to another, DETACHED when to none, SHIPMENT_CANCELLED when cancelled.
func (m *Movement) EndAssociation(p Plan, by string, at time.Time) error {
	if !m.open() {
		return ErrInvalidTransition
	}
	i, err := m.live(p.ShipmentID)
	if err != nil {
		return err
	}
	kind := EndDetached
	switch {
	case p.Status == "CANCELLED":
		kind = EndCancelled
	case p.ConsolidationID == m.state.ConsolidationID:
		return ErrStillAttached
	case p.ConsolidationID != "":
		kind = EndTransferred
	}
	if err = m.changeable(by, at); err != nil {
		return err
	}
	m.reopen(at)
	m.end(i, kind, 0, by, at)
	m.record(eventEnded, at, p.ShipmentID, m.state.Entries[i].No, kind)
	return nil
}

// Cancel cancels an open movement without houses and voids its MAWB.
func (m *Movement) Cancel(reason, by string, at time.Time) error {
	if m.state.State != StateOpen {
		return ErrInvalidTransition
	}
	if len(m.Houses()) > 0 {
		return ErrHousesLive
	}
	if !text(reason) {
		return fmt.Errorf("%w: a cancellation needs a reason", ErrInvalidChange)
	}
	if err := m.changeable(by, at); err != nil {
		return err
	}
	m.state.State, m.state.MAWB.Voided = StateCancelled, true
	m.state.CancelReason, m.state.CancelledBy, m.state.CancelledAt = reason, by, at.UTC()
	m.record(eventVoided, at, "", 0, "")
	m.record(eventCancelled, at, "", 0, "")
	return nil
}

func (m *Movement) live(shipment string) (int, error) {
	for i, e := range m.state.Entries {
		if e.Live() && e.ShipmentID == shipment {
			return i, nil
		}
	}
	return -1, fmt.Errorf("%w: %s", ErrNotAssociated, shipment)
}

func (m *Movement) addEntry(p Plan, hawb string, f Facts, start string, predecessor int, by string, at time.Time) int {
	no := len(m.state.Entries) + 1
	m.state.Entries = append(m.state.Entries, Entry{No: no, ShipmentID: p.ShipmentID, HAWB: hawb, FULRevision: p.Revision, PlanVersion: p.PlanVersion,
		Window: kernel.ValidityInterval{From: p.Window.From.UTC(), Until: utc(p.Window.Until)}, Facts: f, BookingID: p.BookingID,
		CapacityVersion: p.CapacityVersion, Line: p.Line, Start: start, Predecessor: predecessor, By: by, At: at.UTC()})
	return no
}

func (m *Movement) end(i int, kind string, successor int, by string, at time.Time) {
	e := &m.state.Entries[i]
	e.End, e.Successor, e.EndedBy, e.EndedAt = kind, successor, by, at.UTC()
	if i < m.entries {
		m.ended = append(m.ended, i)
	}
}

func (m *Movement) changeable(by string, at time.Time) error {
	if blank(by) || at.IsZero() || at.Before(m.lastChange()) {
		return fmt.Errorf("%w: author and business time not before the movement's last change", ErrInvalidChange)
	}
	return nil
}

// LastChange is the business time of the movement's last change: the next one is not dated before it.
func (m *Movement) LastChange() time.Time { return m.lastChange() }

func (m *Movement) lastChange() time.Time {
	last := m.state.CancelledAt
	for _, l := range m.state.Links {
		last = later(last, l.At)
	}
	for _, u := range m.state.Unlinks {
		last = later(last, u.At)
	}
	for _, e := range m.state.Entries {
		last = later(later(last, e.At), e.EndedAt)
	}
	for _, v := range m.state.DocFacts {
		last = later(last, v.At)
	}
	return last
}

func (m *Movement) record(kind string, at time.Time, shipment string, entry int, reason string) {
	current := m.Current()
	m.pending = append(m.pending, Event{Type: kind, At: at.UTC(), TenantID: m.state.TenantID, SubjectID: string(m.state.MovementID),
		ConsolidationID: m.state.ConsolidationID, ShipmentID: shipment, EntryNo: entry, BookingID: current.BookingID,
		CapacityVersion: current.CapacityVersion, Reason: reason})
}

// Current returns the current link of the booking that gave the movement its MAWB.
func (m *Movement) Current() Link {
	l, _ := m.Linked(m.state.MAWB.BookingID)
	return l
}

// Houses returns the live entries.
func (m *Movement) Houses() []Entry {
	var out []Entry
	for _, e := range m.state.Entries {
		if e.Live() {
			out = append(out, e)
		}
	}
	return out
}

// Totals returns the master totals of the live houses, in grams and cubic centimetres, and the master
// chargeable weight computed on them under the rule.
func (m *Movement) Totals(rule Measure) (pieces, grams, cm3, chargeable int64) {
	w, _ := m.Weights(rule) // the figures as they stand; Finalize refuses those that cannot be relied on (V2.130)
	return w.Pieces, w.Grams, w.CubicCm, w.Chargeable
}

// sameWindow reports whether FUL's window is the one the entry froze: the window the customer agreed to changes when
// the customer accepts a departure outside it (FUL V2.110), and a refresh takes it.
func sameWindow(a, b kernel.ValidityInterval) bool {
	return a.From.Equal(b.From) && a.Until.Equal(b.Until)
}

// WindowDrift reports whether a house's departure window (the one the customer agreed to, since V2.110) no longer
// contains the current first flight's ETD.
func (m *Movement) WindowDrift(e Entry) bool {
	segments := m.flightsOf(e) // the house's own line (V2.129)
	return len(segments) > 0 && !e.Window.Contains(segments[0].ETD)
}

// Stamp records when AIR entered what was added or ended since the movement was loaded (T1).
func (m *Movement) Stamp(entered time.Time) {
	for i := m.links; i < len(m.state.Links); i++ {
		m.state.Links[i].EnteredAt = entered.UTC()
	}
	for i := m.unlinks; i < len(m.state.Unlinks); i++ {
		m.state.Unlinks[i].EnteredAt = entered.UTC()
	}
	for i := range m.state.Entries {
		e := &m.state.Entries[i]
		if e.EnteredAt.IsZero() {
			e.EnteredAt = entered.UTC()
		}
		if !e.Live() && e.EndEnteredAt.IsZero() {
			e.EndEnteredAt = entered.UTC()
		}
	}
	for i := m.docs; i < len(m.state.DocFacts); i++ {
		m.state.DocFacts[i].EnteredAt = entered.UTC()
	}
}

// RestoreMovement rebuilds a stored movement without emitting events.
func RestoreMovement(st MovementState) (*Movement, error) {
	st.Links = append([]Link(nil), st.Links...)
	st.Unlinks = append([]Unlink(nil), st.Unlinks...)
	st.Entries = append([]Entry(nil), st.Entries...)
	st.DocFacts = append([]DocFactsVersion(nil), st.DocFacts...)
	m := &Movement{state: st, links: len(st.Links), unlinks: len(st.Unlinks), entries: len(st.Entries), docs: len(st.DocFacts)}
	if err := m.validate(); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidMovement, err)
	}
	return m, nil
}

func (m *Movement) validate() error {
	st := m.state
	cancelled := st.State == StateCancelled
	switch {
	case !identifier(string(st.TenantID)) || !identifier(string(st.MovementID)) || !identifier(st.ConsolidationID) || !identifier(st.LegalEntityID) ||
		!st.Airline.valid() || !st.Origin.valid() || !st.Destination.valid():
		return fmt.Errorf("identity")
	case st.State != StateOpen && st.State != StateFinal && !cancelled:
		return fmt.Errorf("state %s", st.State)
	case !ValidMAWB(st.MAWB.Number) || st.MAWB.Number[:3] != st.Airline.AWBPrefix || st.MAWB.Voided != cancelled:
		return fmt.Errorf("MAWB")
	case cancelled != text(st.CancelReason) || cancelled == blank(st.CancelledBy):
		return fmt.Errorf("cancellation")
	case len(st.Links) == 0:
		return fmt.Errorf("no booking link")
	}
	// a booking's capacity versions in order, the same again only after it was taken off; the MAWB's booking first (V2.129)
	latest, lastLink := map[string]int{}, map[string]int{}
	for i, l := range st.Links {
		relinked := false
		for _, u := range st.Unlinks {
			relinked = relinked || (u.BookingID == l.BookingID && u.LinkNo == lastLink[l.BookingID] && u.LinkNo > 0)
		}
		if l.No != i+1 || (i == 0 && l.BookingID != st.MAWB.BookingID) || l.CapacityVersion < latest[l.BookingID] ||
			(l.CapacityVersion == latest[l.BookingID] && !relinked) || len(l.Lines) == 0 {
			return fmt.Errorf("link %d", i+1)
		}
		latest[l.BookingID], lastLink[l.BookingID] = l.CapacityVersion, l.No
		for j, x := range l.Lines {
			if x.No != j+1 || checkSegments(x.Segments, st.Origin, st.Destination, st.Airline.Designator) != nil {
				return fmt.Errorf("link %d line %d", i+1, j+1)
			}
		}
	}
	for i, u := range st.Unlinks {
		if u.BookingID == st.MAWB.BookingID || u.LinkNo < 1 || u.LinkNo > len(st.Links) || st.Links[u.LinkNo-1].BookingID != u.BookingID ||
			!text(u.Reason) || blank(u.By) || u.At.IsZero() {
			return fmt.Errorf("unlink %d", i+1)
		}
	}
	live := map[string]bool{}
	for i, e := range st.Entries {
		if (e.BookingID == "") != (e.Line == 0) || (e.BookingID != "" && (e.Line < 1 || e.CapacityVersion < 1)) {
			return fmt.Errorf("entry %d booking line", i+1)
		}
		if e.No != i+1 || !identifier(e.ShipmentID) || !ValidHAWB(e.HAWB) || e.FULRevision < 1 || e.PlanVersion < 1 || e.Facts.Pieces < 1 ||
			e.Facts.ChargeableGrams < 1 || blank(e.By) || e.At.IsZero() || !basisValid(e.Facts.Basis) || e.Facts.Evidence < 0 ||
			(e.Facts.Basis != BasisPlanned && e.Facts.Evidence < 1) || !securityValid(e.Facts.Security) {
			return fmt.Errorf("entry %d", i+1)
		}
		for _, s := range e.Facts.Screenings {
			if !s.valid() {
				return fmt.Errorf("entry %d screening", i+1)
			}
		}
		switch e.Start {
		case StartAssociated:
			if e.Predecessor != 0 {
				return fmt.Errorf("entry %d predecessor", i+1)
			}
		case StartRefreshed:
			if e.Predecessor < 1 || e.Predecessor > i || st.Entries[e.Predecessor-1].Successor != e.No || st.Entries[e.Predecessor-1].HAWB != e.HAWB ||
				st.Entries[e.Predecessor-1].ShipmentID != e.ShipmentID {
				return fmt.Errorf("entry %d predecessor", i+1)
			}
		default:
			return fmt.Errorf("entry %d start", i+1)
		}
		if e.Live() {
			if live[e.ShipmentID] || live["hawb:"+e.HAWB] || cancelled || e.Successor != 0 {
				return fmt.Errorf("entry %d live", i+1)
			}
			live[e.ShipmentID], live["hawb:"+e.HAWB] = true, true
			continue
		}
		switch e.End {
		case EndRefreshed:
			if e.Successor <= e.No || e.Successor > len(st.Entries) || st.Entries[e.Successor-1].Predecessor != e.No {
				return fmt.Errorf("entry %d successor", i+1)
			}
		case EndDetached, EndTransferred, EndCancelled:
			if e.Successor != 0 {
				return fmt.Errorf("entry %d successor", i+1)
			}
		default:
			return fmt.Errorf("entry %d end", i+1)
		}
		if blank(e.EndedBy) || e.EndedAt.Before(e.At) {
			return fmt.Errorf("entry %d end", i+1)
		}
	}
	return m.readDocFacts()
}

// State returns a copy of the movement for persistence and read models.
func (m *Movement) State() MovementState {
	st := m.state
	st.Links = append([]Link(nil), st.Links...)
	st.Unlinks = append([]Unlink(nil), st.Unlinks...)
	st.Entries = append([]Entry(nil), st.Entries...)
	st.DocFacts = append([]DocFactsVersion(nil), st.DocFacts...)
	return st
}

func (m *Movement) ID() MovementID   { return m.state.MovementID }
func (m *Movement) Pending() []Event { return append([]Event(nil), m.pending...) }

// Added returns the links and entries written since the movement was loaded, and the stored entries ended since,
// by number.
func (m *Movement) Added() ([]Link, []Entry, map[int]Entry) {
	ended := map[int]Entry{}
	for _, i := range m.ended {
		ended[i+1] = m.state.Entries[i]
	}
	return m.state.Links[m.links:], m.state.Entries[m.entries:], ended
}

// AddedDocFacts returns the AirDocFacts versions published since the movement was loaded.
func (m *Movement) AddedDocFacts() []DocFactsVersion { return m.state.DocFacts[m.docs:] }

// Acknowledge is permitted only after the transaction holding the movement and its Outbox events commits.
func (m *Movement) Acknowledge() {
	m.pending, m.ended = nil, nil
	m.links, m.unlinks, m.entries, m.docs = len(m.state.Links), len(m.state.Unlinks), len(m.state.Entries), len(m.state.DocFacts)
}

func utc(t time.Time) time.Time {
	if t.IsZero() {
		return t
	}
	return t.UTC()
}
