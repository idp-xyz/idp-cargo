package domain

import (
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"slices"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// PHY V0.2: receipt of a house's cargo into a cargo lot, its measurement and screening, and the differences
// against FUL's plan. Received and measured quantities are facts with their source; plans never create them and
// they never change a plan (C4): a difference is a discrepancy that FUL resolves by changing parts (F1).

type CargoLotID string

// LotState is a cargo lot's state.
type LotState string

const (
	LotReceiving LotState = "RECEIVING"
	LotReceived  LotState = "RECEIVED"
	LotClosed    LotState = "CLOSED"
)

var (
	ErrInvalidLot      = errors.New("phy: PHY_INVALID_LOT: invalid cargo lot")
	ErrLotClosed       = errors.New("phy: PHY_LOT_CLOSED: the cargo lot is closed; its packs stay as loaded")
	ErrLotInForce      = errors.New("phy: PHY_LOT_IN_FORCE: the shipment has a cargo lot in force at the facility")
	ErrInvalidEvidence = errors.New("phy: PHY_INVALID_EVIDENCE: a physical fact needs its evidence: source, reference and time, with a SHA-256 of the raw payload where there is one")
	ErrInvalidReceipt  = errors.New("phy: PHY_INVALID_RECEIPT: invalid receipt, measurement or screening")
	ErrNoMeasurement   = errors.New("phy: PHY_NO_MEASUREMENT: the lot has no measurement")
	// ErrMeasuredBeforeReceipt (V2.142): the lot received packs after its latest measurement; none is loaded by share of it.
	ErrMeasuredBeforeReceipt = errors.New("phy: PHY_LOT_MEASURED_BEFORE_RECEIPT: the lot's measurement is older than its latest receipt")
	ErrOpenDiscrepancy       = errors.New("phy: PHY_OPEN_DISCREPANCY: the lot has an open discrepancy")
	ErrUnaccounted           = errors.New("phy: PHY_UNACCOUNTED: received packs are neither loaded nor accounted for by FUL's plan")
	ErrScreeningForAir       = errors.New("phy: PHY_SCREENING_FOR_AIR: screening results are recorded for AIR cargo only")
	ErrNotResolvable         = errors.New("phy: PHY_NOT_RESOLVABLE: the discrepancy cannot be resolved so")
	ErrLiveLoadLines         = errors.New("phy: PHY_LIVE_LOAD_LINES: the house has live load lines in the consolidation; unload them first")
	ErrConservation          = errors.New("phy: CONSERVATION_VIOLATION: loaded packs would exceed received packs or the plan")
	ErrExecutionsClosed      = errors.New("phy: PHY_EXECUTIONS_CLOSED: a load execution of the consolidation is closed; it cannot reopen")
	ErrNotReconciled         = errors.New("phy: PHY_NOT_RECONCILED: the consolidation's houses are not reconciled")
	ErrLotTenderPending      = errors.New("phy: PHY_LOT_TENDER_PENDING: the lot's packs are tendered to the airline in a consolidation not reconciled yet; the airline may still offload them, so the lot closes once the consolidation is reconciled")
)

// Facility is a place cargo is received or tendered at: the UN/LOCODE of the place and the facility's code
// there (the forwarder's warehouse, a CFS, an airline terminal). PHY has no relationship to ORG, so it is a
// reference, not a party.
type Facility struct {
	Location kernel.LocationCode
	Code     string
}

var (
	facilityForm = regexp.MustCompile(`^[0-9A-Z][0-9A-Z./-]{0,34}$`)
	hexForm      = regexp.MustCompile(`^[0-9a-f]{64}$`)
	codeForm     = regexp.MustCompile(`^[0-9A-Z][0-9A-Z_-]{0,34}$`)
)

func (f Facility) valid() bool {
	return f.Location.Scheme == kernel.UNLOCODE && f.Location.Valid() && facilityForm.MatchString(f.Code)
}

// Evidence is the external evidence of a physical fact: the source (a scan device, a CFS tally, the airline
// terminal, the airport security station), its reference, when it occurred, and the SHA-256 of the raw payload
// where there is one (EvidenceRef).
type Evidence struct {
	Source     string
	Reference  string
	SHA256     string
	OccurredAt time.Time
}

func (e Evidence) valid(at time.Time) bool {
	return text(e.Source) && len([]rune(e.Source)) <= 64 && text(e.Reference) && len([]rune(e.Reference)) <= 128 &&
		(e.SHA256 == "" || hexForm.MatchString(e.SHA256)) && !e.OccurredAt.IsZero() && !e.OccurredAt.After(at)
}

// Condition of received packs: GOOD or a combination of anomalies (since V2.138; condition.go).
type Condition string

const (
	ConditionGood    Condition = "GOOD"
	ConditionDamaged Condition = "DAMAGED"
	ConditionWet     Condition = "WET"
	ConditionOpened  Condition = "OPENED"
)

// ReceiptLine is one immutable receipt of packs into the lot. A lot opened by a transfer of packs from another lot
// (V2.128, 验收标准 八.7c) has the transfer as its first line: TransferFrom names the source lot and TransferNo its
// transfer out; it is not a physical receipt. TransferWhole (since V2.141; LT-3) says the transfer took all the source
// then held: only then may the new lot carry the source's measure (CARRIED), which the lot can tell on its own when it is
// restored, as the database tells it from the source.
type ReceiptLine struct {
	No            int
	Packs         int64
	PackageType   string
	Condition     Condition
	Evidence      Evidence
	By            string
	At            time.Time
	EnteredAt     time.Time
	TransferFrom  CargoLotID
	TransferNo    int
	TransferWhole bool
}

// Transferred reports whether the line is a transfer in from another lot.
func (r ReceiptLine) Transferred() bool { return r.TransferFrom != "" }

// Method of a measurement.
type Method string

const (
	MethodScale          Method = "SCALE"
	MethodDimensioner    Method = "DIMENSIONER"
	MethodCFSTally       Method = "CFS_TALLY"
	MethodTerminalWeight Method = "TERMINAL_WEIGHT"
	// MethodDerived is a source lot's measure of what stays after a transfer: its latest measurement less the
	// weighing of the packs that moved (V2.128); MethodCarried is a lot opened by a transfer of all the source held,
	// carrying the source's latest measurement. Neither is a weighing; PHY writes them, no command gives them.
	MethodDerived Method = "DERIVED"
	MethodCarried Method = "CARRIED"
)

// measured reports whether the method is a measurement of the cargo itself.
func (m Method) measured() bool {
	return m == MethodScale || m == MethodDimensioner || m == MethodCFSTally || m == MethodTerminalWeight
}

func (m Method) valid() bool { return m.measured() || m == MethodDerived || m == MethodCarried }

// PackageGroup is a count of packages of one type and size, in millimetres.
type PackageGroup struct {
	Count       int64
	PackageType string
	LengthMM    int64
	WidthMM     int64
	HeightMM    int64
}

// Measurement is one immutable measurement version of the whole lot; a later measurement adds a version.
type Measurement struct {
	No          int
	GrossWeight kernel.Quantity
	Volume      kernel.Quantity
	Groups      []PackageGroup
	Method      Method
	Evidence    Evidence
	By          string
	At          time.Time
	EnteredAt   time.Time
	TransferNo  int // a DERIVED measurement's transfer out of the lot
	// ReceiptLines (since V2.142; the owner's twenty-fourth decision) is how many receipt lines the lot had when it was
	// measured: a measurement is of the packs received until then. Packs received after the lot's latest measurement
	// are not loaded by share until it is measured again (ReceivedSinceMeasured).
	ReceiptLines int
}

// Outcome of a screening.
type Outcome string

const (
	ScreeningPassed      Outcome = "PASSED"
	ScreeningFailed      Outcome = "FAILED"
	ScreeningPending     Outcome = "PENDING"
	ScreeningNotRequired Outcome = "NOT_REQUIRED"
)

func (o Outcome) valid() bool {
	return o == ScreeningPassed || o == ScreeningFailed || o == ScreeningPending || o == ScreeningNotRequired
}

// Cleared reports whether the outcome lets AIR cargo be tendered.
func (o Outcome) Cleared() bool { return o == ScreeningPassed || o == ScreeningNotRequired }

// Screening is an immutable screening result: external evidence of the airport security station or another
// screening party (CN-7); AIR never marks cargo secure on its own.
type Screening struct {
	No        int
	Outcome   Outcome
	Screener  string // the screening party's reference
	Method    string
	Reference string
	Evidence  Evidence
	By        string
	At        time.Time
	EnteredAt time.Time
	// InheritedFromLot and InheritedFromNo name the source lot's screening a lot opened by a transfer carries
	// (V2.128, 八.7c 4): the cartons keep their screening, whatever its outcome.
	InheritedFromLot CargoLotID
	InheritedFromNo  int
}

// DiscrepancyKind is a kind of difference against the plan.
type DiscrepancyKind string

const (
	DiscrepancyShort          DiscrepancyKind = "SHORT"
	DiscrepancyOver           DiscrepancyKind = "OVER"
	DiscrepancyDamaged        DiscrepancyKind = "DAMAGED"
	DiscrepancyWeightVariance DiscrepancyKind = "WEIGHT_VARIANCE"
	DiscrepancyVolumeVariance DiscrepancyKind = "VOLUME_VARIANCE"
)

// Resolution of a discrepancy.
type Resolution string

const (
	ResolvedByReplan   Resolution = "FUL_REPLANNED" // FUL changed the parts so that the plan equals what was received
	ResolvedByAccepted Resolution = "ACCEPTED"      // accepted by the customer service owner, with a reason
	ResolvedByClaim    Resolution = "CLAIM_OPENED"  // a claim, with its reference
)

// ReceivingTolerances are how far the measured weight and volume may differ from the plan before a variance is
// recorded, in basis points of the plan's (1% = 100; 0 records any difference). Since V2.120 they are PHY's settings
// phy.P1 and phy.P2; DefaultReceivingTolerances are their defaults, PHY V0.2's 5% and 10%.
type ReceivingTolerances struct {
	WeightBP int64
	VolumeBP int64
}

// MaxToleranceBP is the largest tolerance, 100%.
const MaxToleranceBP = 10_000

var DefaultReceivingTolerances = ReceivingTolerances{WeightBP: 500, VolumeBP: 1_000}

// Discrepancy is a difference against the plan found at receipt; only its resolution is written later, once.
type Discrepancy struct {
	No         int
	Kind       DiscrepancyKind
	Expected   int64
	Observed   int64
	Unit       string // PCS for packs, else the quantity's unit
	RaisedAt   time.Time
	Resolution Resolution
	Reference  string
	Text       string
	ResolvedBy string
	ResolvedAt time.Time
	EnteredAt  time.Time // when PHY recorded the discrepancy
	// ResolutionEnteredAt is when PHY recorded the resolution.
	ResolutionEnteredAt time.Time
}

// Open reports whether the discrepancy is unresolved.
func (d Discrepancy) Open() bool { return d.Resolution == "" }

// Expected is what FUL planned for the shipment when PHY last compared (LoadIntent v1).
type Expected struct {
	Revision    int64
	PlanVersion int
	Scope       CargoScope
}

// LotReopen records that a closed lot was opened again by the unloading of its house from a container in rework (the
// stuffing's execution and the number of its rework), the first reversal of the lot's packs in that unloading, and the
// closing it undid: who closed the lot and when. A lot is reopened by nothing else.
type LotReopen struct {
	No                int
	ExecutionID       LoadExecutionID
	ReworkNo          int
	ReversalNo        int
	ClosedBy          string
	ClosedAt          time.Time
	ClosedEnteredAt   time.Time
	ReopenedBy        string
	ReopenedAt        time.Time
	ReopenedEnteredAt time.Time
}

// CargoLotState is a stored cargo lot, for persistence.
type CargoLotState struct {
	TenantID           TenantID
	LotID              CargoLotID
	ShipmentID         ShipmentID
	Facility           Facility
	Mode               Mode
	Expected           Expected
	State              LotState
	Lines              []ReceiptLine
	Measurements       []Measurement
	Screenings         []Screening
	Discrepancies      []Discrepancy
	CompletedBy        string
	CompletedAt        time.Time
	CompletedEnteredAt time.Time
	ClosedBy           string
	ClosedAt           time.Time
	ClosedEnteredAt    time.Time
	Reopens            []LotReopen   // each time the lot was closed and opened again, in order
	Transfers          []LotTransfer // packs transferred out to lots of other shipments, in order (V2.128)
	// ConditionChanges are the changes of condition recorded on the lot's packs, in order (V2.138).
	ConditionChanges []ConditionChange
	// DangerousGoods are the records of the lot's dangerous goods, in order; the latest is in force (V2.175).
	DangerousGoods []DangerousGoodsRecord
}

// CargoLot is the aggregate root of a house's cargo at a facility: one lot per shipment and facility in force.
type CargoLot struct {
	state    CargoLotState
	stored   [4]int // lines, measurements, screenings, discrepancies persisted
	reopens  int    // reopens persisted
	moved    int    // transfers out persisted
	resolved []int  // persisted discrepancies resolved since, by index
	pending  []Event
	changes  int   // condition changes persisted (V2.138)
	settled  []int // persisted condition changes reviewed or given a claim decision since, by number
	dg       int   // dangerous goods records persisted (V2.175)
}

// ReceiveCargo opens a lot for a shipment FUL reports PLANNED, with its first receipt line. Cargo may arrive
// before its house is attached to a consolidation.
func ReceiveCargo(tenant TenantID, id CargoLotID, facility Facility, i LoadIntent, line ReceiptLine, by string, at time.Time) (*CargoLot, error) {
	if !identifier(string(tenant)) || !identifier(string(id)) || !facility.valid() || !i.Mode.Valid() || !identifier(string(i.ShipmentID)) {
		return nil, ErrInvalidLot
	}
	if i.Status != IntentPlanned || !i.Scope.valid() {
		return nil, fmt.Errorf("%w: %s", ErrIntentNotPlanned, i.ShipmentID)
	}
	l := &CargoLot{state: CargoLotState{TenantID: tenant, LotID: id, ShipmentID: i.ShipmentID, Facility: facility, Mode: i.Mode, State: LotReceiving,
		Expected: Expected{Revision: i.Revision, PlanVersion: i.PlanVersion, Scope: i.Scope}}}
	if err := l.Receive(line, by, at); err != nil {
		return nil, err
	}
	return l, nil
}

// Receive adds a receipt line while the lot is receiving.
func (l *CargoLot) Receive(line ReceiptLine, by string, at time.Time) error {
	if l.state.State != LotReceiving {
		return ErrInvalidTransition
	}
	if line.Packs < 1 || !packageType(line.PackageType) || !line.Condition.valid() {
		return fmt.Errorf("%w: packs, package type and condition", ErrInvalidReceipt)
	}
	if !line.Evidence.valid(at) {
		return ErrInvalidEvidence
	}
	if err := l.changeable(by, at); err != nil {
		return err
	}
	line.No, line.By, line.At, line.EnteredAt = len(l.state.Lines)+1, by, at.UTC(), time.Time{}
	line.Evidence.OccurredAt = line.Evidence.OccurredAt.UTC()
	l.state.Lines = append(l.state.Lines, line)
	l.record(eventCargoReceived, at, line.No)
	return nil
}

// Measure adds a measurement version of the whole lot, in the plan's weight unit and, where the plan declares a
// volume, its volume unit.
func (l *CargoLot) Measure(m Measurement, by string, at time.Time) error {
	if l.state.State == LotClosed {
		return ErrInvalidTransition
	}
	expected := l.state.Expected.Scope
	switch {
	case m.GrossWeight.Unit != expected.GrossWeight.Unit || m.GrossWeight.Amount < 1:
		return fmt.Errorf("%w: gross weight in %s", ErrInvalidReceipt, expected.GrossWeight.Unit)
	case m.Volume != (kernel.Quantity{}) && (!m.Volume.Unit.Valid() || m.Volume.Amount < 1 ||
		(expected.Volume.Unit != "" && m.Volume.Unit != expected.Volume.Unit)):
		return fmt.Errorf("%w: volume in the plan's unit", ErrInvalidReceipt)
	case !m.Method.measured():
		return fmt.Errorf("%w: method", ErrInvalidReceipt)
	case !m.Evidence.valid(at):
		return ErrInvalidEvidence
	}
	for _, g := range m.Groups {
		if g.Count < 1 || !packageType(g.PackageType) || g.LengthMM < 1 || g.WidthMM < 1 || g.HeightMM < 1 {
			return fmt.Errorf("%w: package group", ErrInvalidReceipt)
		}
	}
	if err := l.changeable(by, at); err != nil {
		return err
	}
	m.No, m.By, m.At, m.EnteredAt, m.Groups = len(l.state.Measurements)+1, by, at.UTC(), time.Time{}, append([]PackageGroup(nil), m.Groups...)
	m.ReceiptLines = len(l.state.Lines)
	m.Evidence.OccurredAt = m.Evidence.OccurredAt.UTC()
	l.state.Measurements = append(l.state.Measurements, m)
	l.record(eventCargoMeasured, at, m.No)
	return nil
}

// Screen records a screening result of AIR cargo, as external evidence.
func (l *CargoLot) Screen(s Screening, by string, at time.Time) error {
	if l.state.State == LotClosed {
		return ErrInvalidTransition
	}
	if l.state.Mode != ModeAir {
		return ErrScreeningForAir
	}
	if !s.Outcome.valid() || !text(s.Screener) || !codeForm.MatchString(s.Method) || !text(s.Reference) {
		return fmt.Errorf("%w: outcome, screener, method code and reference", ErrInvalidReceipt)
	}
	if !s.Evidence.valid(at) {
		return ErrInvalidEvidence
	}
	if err := l.changeable(by, at); err != nil {
		return err
	}
	s.No, s.By, s.At, s.EnteredAt = len(l.state.Screenings)+1, by, at.UTC(), time.Time{}
	s.Evidence.OccurredAt = s.Evidence.OccurredAt.UTC()
	l.state.Screenings = append(l.state.Screenings, s)
	l.record(eventScreeningResultRecorded, at, s.No)
	return nil
}

// Complete ends receiving against FUL's current plan under the default tolerances.
func (l *CargoLot) Complete(i LoadIntent, by string, at time.Time) error {
	return l.CompleteUnder(i, DefaultReceivingTolerances, by, at)
}

// CompleteUnder ends receiving against FUL's current plan under the tolerances given: differences are recorded as
// discrepancies, never as a change of the plan (C4).
func (l *CargoLot) CompleteUnder(i LoadIntent, tol ReceivingTolerances, by string, at time.Time) error {
	if tol.WeightBP < 0 || tol.WeightBP > MaxToleranceBP || tol.VolumeBP < 0 || tol.VolumeBP > MaxToleranceBP {
		return fmt.Errorf("%w: tolerances of %d and %d basis points", ErrInvalidChange, tol.WeightBP, tol.VolumeBP)
	}
	if l.state.State != LotReceiving {
		return ErrInvalidTransition
	}
	m, ok := l.Measured()
	if !ok {
		return ErrNoMeasurement
	}
	if i.ShipmentID != l.state.ShipmentID || i.Status != IntentPlanned || !i.Scope.valid() || i.Scope.GrossWeight.Unit != m.GrossWeight.Unit {
		return fmt.Errorf("%w: %s", ErrIntentNotPlanned, i.ShipmentID)
	}
	if err := l.changeable(by, at); err != nil {
		return err
	}
	l.state.Expected = Expected{Revision: i.Revision, PlanVersion: i.PlanVersion, Scope: i.Scope}
	raise := func(kind DiscrepancyKind, expected, observed int64, unit string) {
		l.state.Discrepancies = append(l.state.Discrepancies, Discrepancy{No: len(l.state.Discrepancies) + 1, Kind: kind, Expected: expected,
			Observed: observed, Unit: unit, RaisedAt: at.UTC()})
		l.record(eventCargoDiscrepancyRecorded, at, len(l.state.Discrepancies))
	}
	received, damaged := l.Holds(), l.damagedHeld() // net of the cartons transferred out (八.7d 1)
	switch {
	case received < i.Scope.Packs:
		raise(DiscrepancyShort, i.Scope.Packs, received, "PCS")
	case received > i.Scope.Packs:
		raise(DiscrepancyOver, i.Scope.Packs, received, "PCS")
	}
	if damaged > 0 {
		raise(DiscrepancyDamaged, 0, damaged, "PCS")
	}
	if beyond(m.GrossWeight.Amount, i.Scope.GrossWeight.Amount, tol.WeightBP) {
		raise(DiscrepancyWeightVariance, i.Scope.GrossWeight.Amount, m.GrossWeight.Amount, string(m.GrossWeight.Unit))
	}
	if m.Volume != (kernel.Quantity{}) && i.Scope.Volume.Unit == m.Volume.Unit && beyond(m.Volume.Amount, i.Scope.Volume.Amount, tol.VolumeBP) {
		raise(DiscrepancyVolumeVariance, i.Scope.Volume.Amount, m.Volume.Amount, string(m.Volume.Unit))
	}
	l.state.State, l.state.CompletedBy, l.state.CompletedAt = LotReceived, by, at.UTC()
	l.record(eventCargoReceiptCompleted, at, 0)
	return nil
}

// beyond reports whether observed differs from expected by more than bp basis points of expected (V0.2's 5% and 10%
// are 500 and 1,000: diff×10,000 > expected×bp says what diff×100 > expected×percent said). The products are taken in
// 128 bits, so no amount overflows them.
func beyond(observed, expected int64, bp int64) bool {
	diff := new(big.Int).Abs(new(big.Int).Sub(big.NewInt(observed), big.NewInt(expected)))
	return diff.Mul(diff, big.NewInt(MaxToleranceBP)).Cmp(new(big.Int).Mul(big.NewInt(expected), big.NewInt(bp))) > 0
}

// Resolve resolves an open discrepancy: FUL_REPLANNED when FUL's current plan now equals what was received (for
// a short or over receipt), ACCEPTED with a reason, or CLAIM_OPENED with the claim's reference.
func (l *CargoLot) Resolve(no int, r Resolution, reference, reason string, i LoadIntent, by string, at time.Time) error {
	if no < 1 || no > len(l.state.Discrepancies) || !l.state.Discrepancies[no-1].Open() || l.state.State == LotClosed {
		return fmt.Errorf("%w: discrepancy %d", ErrNotResolvable, no)
	}
	d := &l.state.Discrepancies[no-1]
	switch r {
	case ResolvedByReplan:
		if (d.Kind != DiscrepancyShort && d.Kind != DiscrepancyOver) || i.ShipmentID != l.state.ShipmentID || i.Status != IntentPlanned ||
			i.Scope.Packs != l.Holds() {
			return fmt.Errorf("%w: FUL's plan does not equal the %d packs the lot holds", ErrNotResolvable, l.Holds())
		}
	case ResolvedByAccepted:
		if !text(reason) {
			return fmt.Errorf("%w: a reason", ErrNotResolvable)
		}
	case ResolvedByClaim:
		if !text(reference) {
			return fmt.Errorf("%w: the claim's reference", ErrNotResolvable)
		}
	default:
		return fmt.Errorf("%w: %q", ErrNotResolvable, r)
	}
	if !optionalText(reference) || !optionalText(reason) {
		return fmt.Errorf("%w: a reference and a reason of at most %d characters", ErrNotResolvable, maxText)
	}
	if err := l.changeable(by, at); err != nil {
		return err
	}
	d.Resolution, d.Reference, d.Text, d.ResolvedBy, d.ResolvedAt = r, reference, reason, by, at.UTC()
	if no-1 < l.stored[3] {
		l.resolved = append(l.resolved, no-1)
	}
	l.record(eventCargoDiscrepancyResolved, at, no)
	return nil
}

// Close closes a received lot without open discrepancies once every received pack is loaded, or the packs not
// loaded are accounted for by FUL: the shipment's plan equals what was loaded of it (the rest went to another
// shipment, F1), or the shipment is cancelled and nothing of it is loaded. A cancelled shipment's lot closes so
// while still receiving, too (the cargo goes back to the shipper). loaded counts this lot's live load lines;
// shipmentLoaded the shipment's in its consolidation.
func (l *CargoLot) Close(loaded, shipmentLoaded int64, i LoadIntent, by string, at time.Time) error {
	if i.ShipmentID != l.state.ShipmentID {
		return ErrInvalidIntent
	}
	cancelled := i.Status == IntentCancelled && shipmentLoaded == 0
	// a lot a transfer emptied while receiving closes with nothing to complete (the check of the corrections, N3)
	emptied := l.state.State == LotReceiving && len(l.state.Transfers) > 0 && l.Holds() == 0 && loaded == 0
	if l.state.State != LotReceived && !(l.state.State == LotReceiving && cancelled && loaded == 0) && !emptied {
		return ErrInvalidTransition
	}
	if l.OpenDiscrepancies() > 0 {
		return ErrOpenDiscrepancy
	}
	accounted := (i.Status == IntentPlanned && shipmentLoaded == i.Scope.Packs) || cancelled
	if received := l.Holds(); loaded != received && !(loaded < received && accounted) {
		return fmt.Errorf("%w: %d received, %d loaded; FUL plans %d of the shipment (%s), %d loaded", ErrUnaccounted, received, loaded,
			i.Scope.Packs, i.Status, shipmentLoaded)
	}
	if err := l.changeable(by, at); err != nil {
		return err
	}
	l.state.State, l.state.ClosedBy, l.state.ClosedAt = LotClosed, by, at.UTC()
	l.record(eventCargoLotClosed, at, 0)
	return nil
}

// TenderPending refuses closing a lot whose packs are loaded in an air consolidation that is CLOSED, its tender handed to
// the airline and not yet reconciled (V2.112): the airline may still offload some, and the forwarder takes them back
// from the terminal into the lot.
func TenderPending(c *Consolidation, loaded int64) error {
	if c != nil && loaded > 0 && c.state.Kind == KindAirConsol && c.Current().State == StateClosed {
		return fmt.Errorf("%w: %s", ErrLotTenderPending, c.ID())
	}
	return nil
}

// reopenable reports whether the lot can be opened again by the command of an actor at a time: a lot that is not closed
// needs nothing, and a closed one is changed by someone, at a time not before its last change.
func (l *CargoLot) reopenable(by string, at time.Time) error {
	if l.state.State != LotClosed {
		return nil
	}
	return l.changeable(by, at)
}

// reopenForRework opens a closed lot again, back to the state it had before it was closed (RECEIVED once its receipt
// was completed, RECEIVING otherwise), and records who and when, the execution that caused it and its rework, the first
// reversal of the lot's packs in it, and the closing it undid. It is not exported: only the unloading of a house from a
// container in rework (LoadExecution.UnloadHouse) reopens a lot, which a general command never does.
func (l *CargoLot) reopenForRework(execution LoadExecutionID, reworkNo, reversalNo int, by string, at time.Time) {
	st := &l.state
	st.Reopens = append(st.Reopens, LotReopen{No: len(st.Reopens) + 1, ExecutionID: execution, ReworkNo: reworkNo, ReversalNo: reversalNo,
		ClosedBy: st.ClosedBy, ClosedAt: st.ClosedAt, ClosedEnteredAt: st.ClosedEnteredAt, ReopenedBy: by, ReopenedAt: at.UTC()})
	st.State = LotReceived
	if !l.Completed() {
		st.State = LotReceiving
	}
	st.ClosedBy, st.ClosedAt, st.ClosedEnteredAt = "", time.Time{}, time.Time{}
	l.record(eventCargoLotReopened, at, len(st.Reopens))
	l.pending[len(l.pending)-1].ExecutionID = execution // the event names the stuffing whose rework caused it
}

// Reopens returns the reopens of the lot, in order.
func (l *CargoLot) Reopens() []LotReopen { return append([]LotReopen(nil), l.state.Reopens...) }

// AddedReopens returns the reopens written since the lot was loaded.
func (l *CargoLot) AddedReopens() []LotReopen { return l.state.Reopens[l.reopens:] }

// AddedDangerousGoods returns the dangerous goods records not yet persisted (V2.175).
func (l *CargoLot) AddedDangerousGoods() []DangerousGoodsRecord { return l.state.DangerousGoods[l.dg:] }

// Received returns the packs of the lot's receipt lines, a transfer in included.
func (l *CargoLot) Received() int64 {
	var n int64
	for _, line := range l.state.Lines {
		n += line.Packs
	}
	return n
}

// Holds returns the packs the lot holds: its receipt lines' less its transfers out (V2.128). Its latest
// measurement is of what it holds.
func (l *CargoLot) Holds() int64 {
	n := l.Received()
	for _, x := range l.state.Transfers {
		n -= x.Packs
	}
	return n
}

// Transfers returns the lot's transfers out, in order.
func (l *CargoLot) Transfers() []LotTransfer { return append([]LotTransfer(nil), l.state.Transfers...) }

// AddedTransfers returns the transfers out written since the lot was loaded.
func (l *CargoLot) AddedTransfers() []LotTransfer { return l.state.Transfers[l.moved:] }

// Measured returns the latest measurement version of what the lot holds: none when every measurement is older than a
// transfer that took all it held (八.7d 1).
func (l *CargoLot) Measured() (Measurement, bool) {
	if len(l.state.Measurements) == 0 {
		return Measurement{}, false
	}
	m := l.state.Measurements[len(l.state.Measurements)-1]
	if m.No <= l.emptiedAfter() {
		return Measurement{}, false
	}
	return m, true
}

// LatestMeasurementNo is the number of the lot's latest measurement version as stored, 0 when it was never measured: the
// number the database's load plan gates compare (V2.135, HO-N1; the review's H1), which Measured hides once a transfer
// took all the lot held.
func (l *CargoLot) LatestMeasurementNo() int {
	if n := len(l.state.Measurements); n > 0 {
		return l.state.Measurements[n-1].No
	}
	return 0
}

// ReceivedSinceMeasured reports whether the lot received packs after its latest measurement (V2.142; the owner's
// twenty-fourth decision), by the order the two were recorded in, not by their business times: its measure is then of
// fewer packs than it holds, and no pack is loaded by share of it until the lot is measured again. A lot with no measure
// in force (never measured, or emptied by a transfer of all it held since) answers false: it has no measure to share
// (the re-check of V2.142's review, N2).
func (l *CargoLot) ReceivedSinceMeasured() bool {
	m, ok := l.Measured()
	return ok && m.ReceiptLines < len(l.state.Lines)
}

// emptiedAfter is the latest measurement version a transfer taking all the lot held left behind; 0 when none did.
func (l *CargoLot) emptiedAfter() int {
	cut := 0
	for _, x := range l.state.Transfers {
		if l.wholeTransfer(x) {
			cut = max(cut, x.MeasurementNo)
		}
	}
	return cut
}

// wholeTransfer reports whether a transfer took all the lot then held: its receipt lines up to the count the transfer
// recorded, less the transfers before it.
func (l *CargoLot) wholeTransfer(x LotTransfer) bool {
	var held int64
	for _, line := range l.state.Lines {
		if line.No <= x.ReceiptLines {
			held += line.Packs
		}
	}
	for _, y := range l.state.Transfers {
		if y.No < x.No {
			held -= y.Packs
		}
	}
	return x.Packs == held
}

// Screened returns the latest screening outcome; empty when none was recorded.
func (l *CargoLot) Screened() Outcome {
	if len(l.state.Screenings) == 0 {
		return ""
	}
	return l.state.Screenings[len(l.state.Screenings)-1].Outcome
}

func (l *CargoLot) changeable(by string, at time.Time) error {
	if blank(by) || at.IsZero() || at.Before(l.lastChange()) {
		return fmt.Errorf("%w: author and business time not before the lot's last change", ErrInvalidChange)
	}
	return nil
}

func (l *CargoLot) lastChange() time.Time {
	last := later(l.state.CompletedAt, l.state.ClosedAt)
	for _, x := range l.state.Reopens {
		last = later(last, x.ReopenedAt)
	}
	for _, x := range l.state.Lines {
		last = later(last, x.At)
	}
	for _, x := range l.state.Measurements {
		last = later(last, x.At)
	}
	for _, x := range l.state.Screenings {
		last = later(last, x.At)
	}
	for _, x := range l.state.DangerousGoods { // the review's L1
		last = later(last, x.At)
	}
	for _, x := range l.state.Discrepancies {
		last = later(later(last, x.RaisedAt), x.ResolvedAt)
	}
	for _, x := range l.state.Transfers {
		last = later(last, x.At)
	}
	for _, x := range l.state.ConditionChanges {
		last = later(later(later(last, x.At), x.ReviewedAt), x.ClaimAt)
	}
	return last
}

func (l *CargoLot) record(kind string, at time.Time, item int) {
	l.pending = append(l.pending, Event{Type: kind, At: at.UTC(), TenantID: l.state.TenantID, SubjectID: string(l.state.LotID),
		ShipmentID: l.state.ShipmentID, LotID: l.state.LotID, ItemNo: item})
}

// Cargo lot event types, as package api publishes them.
const (
	eventCargoReceived            = "CargoReceived.v1"
	eventCargoMeasured            = "CargoMeasured.v1"
	eventScreeningResultRecorded  = "ScreeningResultRecorded.v1"
	eventDangerousGoodsRecorded   = "DangerousGoodsRecorded.v1" // V2.175
	eventCargoReceiptCompleted    = "CargoReceiptCompleted.v1"
	eventCargoDiscrepancyRecorded = "CargoDiscrepancyRecorded.v1"
	eventCargoDiscrepancyResolved = "CargoDiscrepancyResolved.v1"
	eventCargoLotClosed           = "CargoLotClosed.v1"
	eventCargoLotReopened         = "CargoLotReopened.v1"
	eventCargoLotPacksTransferred = "CargoLotPacksTransferred.v1"
	eventCargoConditionChanged    = "CargoConditionChanged.v1" // since V2.138: a change in effect
)

// Stamp records when PHY entered what was added, completed, resolved or closed since the lot was loaded (T1).
func (l *CargoLot) Stamp(entered time.Time) {
	entered = entered.UTC()
	st := &l.state
	stamp := func(t *time.Time, happened time.Time) {
		if t.IsZero() && !happened.IsZero() {
			*t = entered
		}
	}
	stamp(&st.CompletedEnteredAt, st.CompletedAt)
	stamp(&st.ClosedEnteredAt, st.ClosedAt)
	for i := range st.Reopens {
		stamp(&st.Reopens[i].ReopenedEnteredAt, st.Reopens[i].ReopenedAt)
	}
	for i := range st.Lines {
		stamp(&st.Lines[i].EnteredAt, st.Lines[i].At)
	}
	for i := range st.Measurements {
		stamp(&st.Measurements[i].EnteredAt, st.Measurements[i].At)
	}
	for i := range st.Screenings {
		stamp(&st.Screenings[i].EnteredAt, st.Screenings[i].At)
	}
	for i := range st.DangerousGoods {
		stamp(&st.DangerousGoods[i].EnteredAt, st.DangerousGoods[i].At)
	}
	for i := range st.Discrepancies {
		stamp(&st.Discrepancies[i].EnteredAt, st.Discrepancies[i].RaisedAt)
		stamp(&st.Discrepancies[i].ResolutionEnteredAt, st.Discrepancies[i].ResolvedAt)
	}
	for i := range st.Transfers {
		stamp(&st.Transfers[i].EnteredAt, st.Transfers[i].At)
	}
	for i := range st.ConditionChanges {
		c := &st.ConditionChanges[i]
		stamp(&c.EnteredAt, c.At)
		stamp(&c.ReviewEnteredAt, c.ReviewedAt)
		stamp(&c.ClaimEnteredAt, c.ClaimAt)
	}
}

// RestoreCargoLot rebuilds a stored lot without emitting events.
func RestoreCargoLot(st CargoLotState) (*CargoLot, error) {
	st.Lines = append([]ReceiptLine(nil), st.Lines...)
	st.Measurements = append([]Measurement(nil), st.Measurements...)
	st.Screenings = append([]Screening(nil), st.Screenings...)
	st.Discrepancies = append([]Discrepancy(nil), st.Discrepancies...)
	st.Reopens = append([]LotReopen(nil), st.Reopens...)
	st.Transfers = append([]LotTransfer(nil), st.Transfers...)
	st.ConditionChanges = append([]ConditionChange(nil), st.ConditionChanges...)
	st.DangerousGoods = append([]DangerousGoodsRecord(nil), st.DangerousGoods...)
	l := &CargoLot{state: st, stored: [4]int{len(st.Lines), len(st.Measurements), len(st.Screenings), len(st.Discrepancies)}, reopens: len(st.Reopens),
		moved: len(st.Transfers), changes: len(st.ConditionChanges), dg: len(st.DangerousGoods)}
	if err := l.conditionChangesWhole(); err != nil {
		return nil, err
	}
	bad := func(what string) (*CargoLot, error) { return nil, fmt.Errorf("%w: %s", ErrInvalidLot, what) }
	if !identifier(string(st.TenantID)) || !identifier(string(st.LotID)) || !identifier(string(st.ShipmentID)) || !st.Facility.valid() ||
		!st.Mode.Valid() || !st.Expected.Scope.valid() || len(st.Lines) == 0 {
		return bad("identity")
	}
	switch st.State {
	case LotReceiving:
		if !st.CompletedAt.IsZero() || !st.ClosedAt.IsZero() || len(st.Discrepancies) > 0 {
			return bad("receiving")
		}
	case LotReceived, LotClosed:
		completed := !st.CompletedAt.IsZero()
		if (st.State == LotReceived && !completed) || (completed && (blank(st.CompletedBy) || len(st.Measurements) == 0)) ||
			(!completed && len(st.Discrepancies) > 0) || (st.State == LotClosed) == st.ClosedAt.IsZero() {
			return bad(string(st.State))
		}
	default:
		return bad("state")
	}
	opened := st.Lines[0].TransferFrom // the source lot of a lot opened by a transfer
	for i, x := range st.Lines {
		// a lot opened by a transfer has its lines first: one per combination that moved, in the combinations' order (since
		// V2.139; before, the good cartons and those not good on the second)
		moved := i > 0 && x.Transferred() && x.TransferFrom == opened && x.TransferNo == st.Lines[0].TransferNo && st.Lines[i-1].Transferred() &&
			slices.Index(Conditions, x.Condition) > slices.Index(Conditions, st.Lines[i-1].Condition)
		if x.No != i+1 || x.Packs < 1 || !packageType(x.PackageType) || !x.Condition.valid() || blank(x.By) ||
			(x.TransferFrom == "") != (x.TransferNo == 0) || x.TransferNo < 0 || (i > 0 && x.Transferred() && !moved) || x.TransferFrom == st.LotID ||
			(x.TransferWhole && !x.Transferred()) || (x.Transferred() && x.TransferWhole != st.Lines[0].TransferWhole) {
			return bad(fmt.Sprintf("line %d", i+1))
		}
	}
	var out int64
	for i, x := range st.Transfers {
		out += x.Packs
		if x.No != i+1 || x.Packs < 1 || !identifier(string(x.ToLotID)) || x.ToLotID == st.LotID || !identifier(string(x.ToShipmentID)) ||
			x.ToShipmentID == st.ShipmentID || !text(x.LabelReference) || blank(x.By) || x.At.IsZero() || x.Damaged < 0 || x.Damaged > x.Packs ||
			(len(x.Conditions) == 0 && (x.Damaged > 0) != (x.DamagedCondition != "")) || !transferConditionsWhole(x) ||
			x.DamagedCondition == ConditionGood || (x.DamagedCondition != "" && !x.DamagedCondition.valid()) ||
			!packageType(x.PackageType) || x.ReceiptLines < 1 || x.ReceiptLines > len(st.Lines) || x.MeasurementNo < 0 ||
			x.MeasurementNo > len(st.Measurements) || x.ScreeningNo < 0 || x.ScreeningNo > len(st.Screenings) ||
			(x.OperationID != "" && !identifier(x.OperationID)) {
			return bad(fmt.Sprintf("transfer %d", i+1))
		}
	}
	covered := 1
	for i, x := range st.Measurements {
		// a measurement is of the receipt lines the lot had then: at least one, no fewer than the one before, no more than it has
		if x.ReceiptLines < covered || x.ReceiptLines > len(st.Lines) {
			return bad(fmt.Sprintf("measurement %d's receipt lines", i+1))
		}
		covered = x.ReceiptLines
	}
	derived := map[int]bool{}
	if out > l.Received() {
		return bad("transfers out")
	}
	for i, x := range st.Measurements {
		if x.No != i+1 || x.GrossWeight.Amount < 1 || !x.Method.valid() || blank(x.By) || (x.Method == MethodDerived) != (x.TransferNo > 0) ||
			x.TransferNo > len(st.Transfers) || (x.Method == MethodCarried && (opened == "" || x.No != 1 || !st.Lines[0].TransferWhole)) ||
			derived[x.TransferNo] {
			return bad(fmt.Sprintf("measurement %d", i+1))
		}
		if x.Method == MethodDerived {
			derived[x.TransferNo] = true // one per transfer (八.7d 2)
			// of a transfer of part of what the lot held, from a measure it had, after it (the check of the corrections, N4)
			if tr := st.Transfers[x.TransferNo-1]; l.wholeTransfer(tr) || tr.MeasurementNo < 1 || x.No <= tr.MeasurementNo {
				return bad(fmt.Sprintf("measurement %d", i+1))
			}
		}
	}
	for i, x := range st.Screenings {
		if x.No != i+1 || !x.Outcome.valid() || st.Mode != ModeAir || blank(x.By) || (x.InheritedFromLot == "") != (x.InheritedFromNo == 0) ||
			(x.InheritedFromLot != "" && (x.InheritedFromLot != opened || i > 0)) {
			return bad(fmt.Sprintf("screening %d", i+1))
		}
	}
	for i, x := range st.Discrepancies {
		if x.No != i+1 || x.Open() != x.ResolvedAt.IsZero() || (st.State == LotClosed && x.Open()) {
			return bad(fmt.Sprintf("discrepancy %d", i+1))
		}
	}
	for i, x := range st.Reopens {
		if x.No != i+1 || !identifier(string(x.ExecutionID)) || x.ReworkNo < 1 || x.ReversalNo < 1 || blank(x.ClosedBy) || x.ClosedAt.IsZero() ||
			blank(x.ReopenedBy) || x.ReopenedAt.IsZero() || x.ReopenedAt.Before(x.ClosedAt) || (i > 0 && x.ClosedAt.Before(st.Reopens[i-1].ReopenedAt)) || (i == len(st.Reopens)-1 && st.State == LotClosed && st.ClosedAt.Before(x.ReopenedAt)) {
			return bad(fmt.Sprintf("reopen %d", i+1))
		}
	}
	return l, nil
}

// State returns a copy of the lot for persistence and read models.
func (l *CargoLot) State() CargoLotState {
	st := l.state
	st.Lines = append([]ReceiptLine(nil), st.Lines...)
	st.Measurements = append([]Measurement(nil), st.Measurements...)
	st.Screenings = append([]Screening(nil), st.Screenings...)
	st.Discrepancies = append([]Discrepancy(nil), st.Discrepancies...)
	st.Reopens = append([]LotReopen(nil), st.Reopens...)
	st.Transfers = append([]LotTransfer(nil), st.Transfers...)
	st.ConditionChanges = append([]ConditionChange(nil), st.ConditionChanges...)
	return st
}

func (l *CargoLot) ID() CargoLotID       { return l.state.LotID }
func (l *CargoLot) Shipment() ShipmentID { return l.state.ShipmentID }
func (l *CargoLot) Current() LotState    { return l.state.State }

// Completed reports whether the lot's receipt was completed (a cancelled shipment's lot may close without).
func (l *CargoLot) Completed() bool  { return !l.state.CompletedAt.IsZero() }
func (l *CargoLot) Pending() []Event { return append([]Event(nil), l.pending...) }

// OpenDiscrepancies returns the number of unresolved discrepancies.
func (l *CargoLot) OpenDiscrepancies() int {
	n := 0
	for _, d := range l.state.Discrepancies {
		if d.Open() {
			n++
		}
	}
	return n
}

// Added returns what was written since the lot was loaded, and the stored discrepancies resolved since.
func (l *CargoLot) Added() (lines []ReceiptLine, measurements []Measurement, screenings []Screening, discrepancies []Discrepancy, resolved []Discrepancy) {
	st := l.state
	for _, i := range l.resolved {
		resolved = append(resolved, st.Discrepancies[i])
	}
	return st.Lines[l.stored[0]:], st.Measurements[l.stored[1]:], st.Screenings[l.stored[2]:], st.Discrepancies[l.stored[3]:], resolved
}

// Acknowledge is permitted only after the transaction holding the lot and its Outbox events commits.
func (l *CargoLot) Acknowledge() {
	l.pending, l.resolved = nil, nil
	l.stored = [4]int{len(l.state.Lines), len(l.state.Measurements), len(l.state.Screenings), len(l.state.Discrepancies)}
	l.reopens = len(l.state.Reopens)
	l.moved = len(l.state.Transfers)
	l.changes, l.settled = len(l.state.ConditionChanges), nil
	l.dg = len(l.state.DangerousGoods)
}
