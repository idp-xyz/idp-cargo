package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// FUL V0.4, plan versus actual: what PHY verified of the shipment's cargo (PhysicalLoadEvidence v1,
// relationship 8) is kept next to the plan, never in it (UL-13). FUL records a new version only when PHY's
// facts changed, derives the execution status from it alone, and relays the measures to AIR (decision N1-PHY
// OD-2, option A). FUL never writes physical facts back.

var (
	ErrShipmentCancelled = errors.New("ful: SHIPMENT_CANCELLED: a cancelled shipment records no load evidence")
	ErrDeparted          = errors.New("ful: FUL_DEPARTED: packs of the shipment have departed; departed quantity is final for planning")
	ErrInvalidEvidence   = errors.New("ful: FUL_INVALID_EVIDENCE: invalid load evidence")
)

// ExecutionStatus is a shipment's execution status, derived only from PHY's verified evidence; plan versions,
// attachments, bookings and carrier estimates never set it (UL-17).
type ExecutionStatus string

const (
	ExecutionNotStarted        ExecutionStatus = "NOT_STARTED"
	ExecutionPartiallyDeparted ExecutionStatus = "PARTIALLY_DEPARTED"
	ExecutionDeparted          ExecutionStatus = "DEPARTED"
	ExecutionPartiallyArrived  ExecutionStatus = "PARTIALLY_ARRIVED"
	ExecutionArrived           ExecutionStatus = "ARRIVED"
)

func (e ExecutionStatus) valid() bool {
	switch e {
	case ExecutionNotStarted, ExecutionPartiallyDeparted, ExecutionDeparted, ExecutionPartiallyArrived, ExecutionArrived:
		return true
	}
	return false
}

// Security is the screening state of an AIR shipment's cargo as its lots report it: CLEARED when every lot's
// latest result is PASSED or NOT_REQUIRED, FAILED when one failed, PENDING otherwise; empty for other modes or
// before any cargo is received.
type Security string

const (
	SecurityPending Security = "PENDING"
	SecurityCleared Security = "CLEARED"
	SecurityFailed  Security = "FAILED"
)

func (s Security) valid() bool {
	return s == "" || s == SecurityPending || s == SecurityCleared || s == SecurityFailed
}

// Measure bases FUL relays to AIR.
const (
	BasisReceived = "RECEIVED" // the lots' latest measures once every lot completed receipt
	BasisTendered = "TENDERED" // what was tendered in the consolidation, at the lots' latest measures
)

// LoadEvidence is what FUL takes from PhysicalLoadEvidence v1 for a shipment, summed over its lots and over
// the tenders of the consolidation it is attached to. Received gross weight and volume are the lots' latest
// measures; they are zero when not measured, or when lots measured in different units.
type LoadEvidence struct {
	Lots              int
	ReceiptComplete   bool
	Received          CargoScope
	ConsolidationID   string // the consolidation the tendered, departed and arrived pieces belong to
	Tendered          CargoScope
	Departed          int64
	Arrived           int64
	Offloaded         int64
	Security          Security
	OpenDiscrepancies int
	// Screenings are the latest screening result of each lot of AIR cargo, as external evidence of the screening
	// party; DOC needs who screened, how and when. Left out of the digest while empty, so that versions recorded
	// before FUL kept them keep their digests.
	Screenings []Screening `json:",omitempty"`
	// Stuffings are the sealed containers of the attached consolidation with packs of the shipment (PHY V0.3), for
	// SEA's OceanOperationPlan v1. Left out of the digest while empty, as Screenings are.
	Stuffings []Stuffing `json:",omitempty"`
	// Flights (V2.111) are the shipment's pieces on each flight or voyage of the consolidation's tenders, in the order PHY
	// first reported them; Departed, Arrived and Offloaded are their sums. Left out of the digest while empty, as
	// Screenings are.
	Flights []Flight `json:",omitempty"`
	// ULDs (V2.130; 验收标准 八.6, 八.6c 1, 八.6e) are the completed ULDs of the attached consolidation with packs of the
	// shipment, for AIR's master. Left out of the digest while empty, as Screenings are.
	ULDs []ULDLoad `json:",omitempty"`
	// OpenULDPacks (V2.130; 八.6e 1) are the shipment's live packs on ULDs of the attached consolidation that are being
	// built, reopened or reworked: the master is not finalized on them, nor are they loose. Left out of the digest at zero.
	OpenULDPacks int64 `json:",omitempty"`
}

// ULDLoad is a completed ULD as PHY reports it: its number, type and owner, its tare and nets, the gross weighed with
// them and the cargo weight in force, its chargeable weight on that weighing, whether that weighing covers its content,
// its live pieces of every house, and the shipment's pieces, allotted weight and volume on it (empty when none: a share
// that rounds to zero has no unit, as the database keeps it).
type ULDLoad struct {
	ExecutionID  string
	Number       string
	Type         string
	Owner        string
	TareKg       int64
	NetsKg       int64
	GrossKg      int64
	CargoKg      int64
	ChargeableKg int64
	WeightCovers bool
	Pieces       int64
	HousePieces  int64
	HouseWeight  kernel.Quantity
	HouseVolume  kernel.Quantity `json:",omitzero"`
	// HandedOver is set once the ULD is handed to the airline: until then its packs are not in Tendered, and AIR's master
	// takes them with it (MasterMeasured; the check of V2.130's corrections, H2).
	HandedOver bool
}

// maxULDKg bounds a ULD's weights (PHY's limit).
const maxULDKg = 100_000

func (u ULDLoad) valid() bool {
	kg := func(n int64) bool { return n >= 0 && n <= maxULDKg }
	return identifier(u.ExecutionID) && text(u.Number) && kg(u.TareKg) && kg(u.NetsKg) && u.GrossKg > 0 && kg(u.GrossKg) && kg(u.CargoKg) &&
		kg(u.ChargeableKg) && u.HousePieces > 0 && u.Pieces >= u.HousePieces && u.HouseWeight.Amount >= 0 && u.HouseVolume.Amount >= 0 &&
		(u.HouseWeight.Unit == "") == (u.HouseWeight.Amount == 0) && (u.HouseVolume.Unit == "") == (u.HouseVolume.Amount == 0)
}

// Flight is the shipment's departed, arrived and offloaded pieces on one flight or voyage, as PHY attributes the
// carrier's evidence (an air flight with its date, such as MU587/02DEC).
type Flight struct {
	Transport string
	Departed  int64
	Arrived   int64
	Offloaded int64
}

func (e LoadEvidence) flightsAddUp() bool {
	if len(e.Flights) == 0 {
		return true
	}
	var dep, arr, off int64
	seen := map[string]bool{}
	for _, f := range e.Flights {
		if !flightForm.MatchString(f.Transport) || seen[f.Transport] || f.Departed < 0 || f.Arrived < 0 || f.Offloaded < 0 || f.Departed+f.Arrived+f.Offloaded == 0 {
			return false
		}
		seen[f.Transport] = true
		dep, arr, off = dep+f.Departed, arr+f.Arrived, off+f.Offloaded
	}
	return dep == e.Departed && arr == e.Arrived && off == e.Offloaded
}

// AwaitingLaterFlight is the pieces offloaded from the shipment that have not departed (or arrived) since: the airline
// flies them on a later flight under the same master, or the forwarder re-plans them (V2.111). It counts what was
// tendered and is planned, so none once those have all departed or arrived.
func (s *Shipment) AwaitingLaterFlight() int64 {
	v, ok := s.LatestEvidence()
	if !ok || s.state.Status == ShipmentCancelled || v.Evidence.Offloaded == 0 {
		return 0
	}
	done := max(v.Evidence.Departed, v.Evidence.Arrived)
	return max(0, min(v.Evidence.Offloaded, v.Evidence.Tendered.Packs-done, s.Latest().Scope.Packs-done))
}

// flightForm is PHY's form of a flight or voyage reference.
var flightForm = regexp.MustCompile(`^[0-9A-Z][0-9A-Z /._-]{0,34}$`)

// Stuffing is a sealed container of the consolidation FUL records the shipment attached to, with the shipment's
// live packs in it as PHY measures them (lines measured for themselves as measured, apportioned lines at their
// lot's latest measurement), PHY's load lines of the shipment with live packs in it (the evidence ids, with the
// stuffing), and the seal PHY recorded as its closing evidence: its number, the digest of its document when given,
// and when it was applied. The container's number and plate are SEA's; PHY gives the planned unit's number and ISO
// 6346 size-type.
type Stuffing struct {
	ExecutionID string
	LoadUnitNo  int
	TypeCode    string
	Scope       CargoScope
	Lines       []int
	Seal        string
	SealSHA256  string `json:",omitempty"`
	SealedAt    time.Time
}

func (s Stuffing) valid() bool {
	for _, no := range s.Lines {
		if no < 1 {
			return false
		}
	}
	return identifier(s.ExecutionID) && s.LoadUnitNo > 0 && identifier(s.TypeCode) && s.Scope.Packs > 0 && s.Scope.GrossWeight.Amount >= 0 &&
		s.Scope.Volume.Amount >= 0 && len(s.Lines) > 0 && text(s.Seal) && (s.SealSHA256 == "" || sha256Form.MatchString(s.SealSHA256)) &&
		!s.SealedAt.IsZero()
}

var sha256Form = regexp.MustCompile(`^[0-9a-f]{64}$`)

// Screening is a lot's latest screening result as PHY records it.
type Screening struct {
	LotID      string
	Outcome    string
	Screener   string
	Method     string
	Reference  string
	ScreenedAt time.Time
}

func (s Screening) valid() bool {
	return identifier(s.LotID) && identifier(s.Outcome) && text(s.Screener) && identifier(s.Method) && text(s.Reference) && !s.ScreenedAt.IsZero()
}

// Digest is the SHA-256 of the facts, so that the same facts are recorded once.
func (e LoadEvidence) Digest() string {
	blob, _ := json.Marshal(e)
	sum := sha256.Sum256(blob)
	return hex.EncodeToString(sum[:])
}

func (e LoadEvidence) valid() bool {
	for _, s := range e.Screenings {
		if !s.valid() {
			return false
		}
	}
	for _, s := range e.Stuffings {
		if !s.valid() || e.ConsolidationID == "" {
			return false
		}
	}
	seen := map[string]bool{}
	for _, u := range e.ULDs {
		if !u.valid() || e.ConsolidationID == "" || seen[u.ExecutionID] {
			return false
		}
		seen[u.ExecutionID] = true
	}
	if !e.flightsAddUp() || (len(e.Flights) > 0 && e.ConsolidationID == "") || e.OpenULDPacks < 0 || (e.OpenULDPacks > 0 && e.ConsolidationID == "") {
		return false
	}
	nonNegative := e.Lots >= 0 && e.Received.Packs >= 0 && e.Received.GrossWeight.Amount >= 0 && e.Received.Volume.Amount >= 0 &&
		e.Tendered.Packs >= 0 && e.Tendered.GrossWeight.Amount >= 0 && e.Tendered.Volume.Amount >= 0 && e.Departed >= 0 &&
		e.Arrived >= 0 && e.Offloaded >= 0 && e.OpenDiscrepancies >= 0
	return nonNegative && e.Security.valid() && (e.Lots > 0 || (e.Received == CargoScope{} && !e.ReceiptComplete)) &&
		(e.ConsolidationID == "" || identifier(e.ConsolidationID)) && (e.ConsolidationID != "" || (e.Tendered == CargoScope{} &&
		e.Departed == 0 && e.Arrived == 0 && e.Offloaded == 0))
}

// EvidenceVersion is one immutable version of the load evidence FUL recorded, with the execution status it
// derived and the departed packs final for planning: those departed, up to what the plan held then.
type EvidenceVersion struct {
	No        int
	Digest    string
	Evidence  LoadEvidence
	Execution ExecutionStatus
	Final     int64
	By        string
	At        time.Time
	EnteredAt time.Time
}

// RecordEvidence records PHY's verified evidence of the shipment as a new version when it, or what it means for
// the current plan (the execution status, the packs final for planning), differs from the latest one: after a
// plan change the same facts are derived again. The tendered pieces must belong to the consolidation FUL
// records the shipment attached to. It reports whether a version was added.
func (s *Shipment) RecordEvidence(e LoadEvidence, by string, at time.Time) (bool, error) {
	digest, execution, final, changed, err := s.evidenceChange(e)
	if err != nil || !changed {
		return false, err
	}
	if err := s.changeable(by, at); err != nil {
		return false, err
	}
	before := s.Execution()
	s.state.Evidence = append(s.state.Evidence, EvidenceVersion{No: len(s.state.Evidence) + 1, Digest: digest, Evidence: e,
		Execution: execution, Final: final, By: by, At: at.UTC()})
	s.recordEvidence(eventLoadEvidenceRecorded, at, e.ConsolidationID)
	if execution != before {
		s.recordEvidence(eventExecutionStatusChanged, at, e.ConsolidationID)
	}
	return true, nil
}

// WouldRecordEvidence reports whether RecordEvidence would add a version for e now, by the very comparison it makes,
// and changes nothing. A shipment with no evidence yet takes any valid evidence as its first version, an empty one
// too. A cancelled shipment takes none: it reports false with ErrShipmentCancelled.
func (s *Shipment) WouldRecordEvidence(e LoadEvidence) (bool, error) {
	_, _, _, changed, err := s.evidenceChange(e)
	return changed, err
}

// evidenceChange is the comparison of RecordEvidence: the evidence's digest, the execution status and the packs
// final for planning it derives, and whether they differ from the latest version's.
func (s *Shipment) evidenceChange(e LoadEvidence) (digest string, execution ExecutionStatus, final int64, changed bool, err error) {
	if s.state.Status == ShipmentCancelled {
		return "", "", 0, false, ErrShipmentCancelled
	}
	if !e.valid() {
		return "", "", 0, false, ErrInvalidEvidence
	}
	if e.ConsolidationID != "" {
		if a, ok := s.Attachment(StageMain); !ok || a.ConsolidationID != e.ConsolidationID {
			return "", "", 0, false, fmt.Errorf("%w: %s", ErrNotAttached, e.ConsolidationID)
		}
	}
	digest, planned := e.Digest(), s.Latest().Scope.Packs
	execution, final = derive(planned, e), min(e.Departed, planned)
	if v, ok := s.LatestEvidence(); ok && v.Digest == digest && v.Execution == execution && v.Final == final {
		return digest, execution, final, false, nil
	}
	return digest, execution, final, true, nil
}

// derive is the execution status of planned packs with the evidence's departed and arrived pieces, each
// capped at the plan: ARRIVED or PARTIALLY_ARRIVED once pieces arrived, else DEPARTED or PARTIALLY_DEPARTED once
// pieces departed, else NOT_STARTED.
func derive(planned int64, e LoadEvidence) ExecutionStatus {
	departed, arrived := min(e.Departed, planned), min(e.Arrived, planned)
	switch {
	case planned > 0 && arrived == planned:
		return ExecutionArrived
	case arrived > 0:
		return ExecutionPartiallyArrived
	case planned > 0 && departed == planned:
		return ExecutionDeparted
	case departed > 0:
		return ExecutionPartiallyDeparted
	}
	return ExecutionNotStarted
}

// LatestEvidence returns the latest evidence version.
func (s *Shipment) LatestEvidence() (EvidenceVersion, bool) {
	if n := len(s.state.Evidence); n > 0 {
		return s.state.Evidence[n-1], true
	}
	return EvidenceVersion{}, false
}

// Execution returns the execution status, NOT_STARTED until evidence is recorded.
func (s *Shipment) Execution() ExecutionStatus {
	if v, ok := s.LatestEvidence(); ok {
		return v.Execution
	}
	return ExecutionNotStarted
}

// Departed returns the packs PHY's latest evidence shows departed, up to what the plan held when FUL recorded
// it; they are final for planning.
func (s *Shipment) Departed() int64 {
	if v, ok := s.LatestEvidence(); ok {
		return v.Final
	}
	return 0
}

// Measured returns what FUL relays to AIR: what was tendered in the consolidation the shipment is attached to,
// once tendered and weighed; else the received measures once every lot completed receipt; else nothing.
func (s *Shipment) Measured() (string, CargoScope, bool) {
	v, ok := s.LatestEvidence()
	if !ok {
		return "", CargoScope{}, false
	}
	e := v.Evidence
	if a, attached := s.Attachment(StageMain); attached && e.ConsolidationID == a.ConsolidationID && e.Tendered.Packs > 0 &&
		e.Tendered.GrossWeight.Amount > 0 {
		return BasisTendered, e.Tendered, true
	}
	if e.ReceiptComplete && e.Received.Packs > 0 && e.Received.GrossWeight.Amount > 0 {
		return BasisReceived, e.Received, true
	}
	return "", CargoScope{}, false
}

// MasterMeasured is Measured as AIR's master takes it (V2.130; 八.6e 2: a completed ULD reaches the master before its
// hand-over): on the TENDERED basis, the house's shares on completed ULDs not handed over yet are added, which Tendered
// leaves out. False when a share is in another unit than the tendered measures, which are then not complete.
func (s *Shipment) MasterMeasured() (string, CargoScope, bool) {
	basis, m, ok := s.Measured()
	if !ok || basis != BasisTendered {
		return basis, m, ok
	}
	v, _ := s.LatestEvidence()
	volumeKnown := m.Volume.Amount > 0
	for _, u := range v.Evidence.ULDs {
		if u.HandedOver {
			continue
		}
		w, err := m.GrossWeight.Add(u.HouseWeight)
		if u.HouseWeight == (kernel.Quantity{}) {
			w, err = m.GrossWeight, nil
		}
		if err != nil {
			return "", CargoScope{}, false
		}
		vol := m.Volume
		switch {
		case !volumeKnown: // a volume unknown stays so
		case u.HouseVolume == (kernel.Quantity{}): // a share without volume makes the volume unknown, never added as none (V2.136, UW-1; 八.8 2)
			vol, volumeKnown = kernel.Quantity{}, false
		default:
			if vol, err = m.Volume.Add(u.HouseVolume); err != nil {
				return "", CargoScope{}, false
			}
		}
		m = CargoScope{Packs: m.Packs + u.HousePieces, GrossWeight: w, Volume: vol}
	}
	return basis, m, true
}

// MasterULDs are what AIR's master takes of the house's ULDs from the latest evidence of the consolidation: its completed
// ULDs and its packs on ULDs being built or reopened (V2.130). None while the master has no measures of the house
// (MasterMeasured), as AIR takes ULDs on measures only: a house associated on planned quantities stays refreshable until
// its measures come (the check of V2.130's corrections, M5).
func (s *Shipment) MasterULDs(consolidation string) ([]ULDLoad, int64) {
	v, ok := s.LatestEvidence()
	if _, _, measured := s.MasterMeasured(); !ok || !measured || consolidation == "" || v.Evidence.ConsolidationID != consolidation {
		return nil, 0
	}
	return slices.Clone(v.Evidence.ULDs), v.Evidence.OpenULDPacks
}

// stillPlannable refuses a change that would take departed packs out of the plan.
func (s *Shipment) stillPlannable(packs int64) error {
	if departed := s.Departed(); packs < departed {
		return fmt.Errorf("%w: %d departed, the plan would keep %d", ErrDeparted, departed, packs)
	}
	return nil
}

func (s *Shipment) recordEvidence(kind string, at time.Time, consolidation string) {
	s.pending = append(s.pending, Event{Type: kind, At: at.UTC(), TenantID: s.state.TenantID, SubjectID: string(s.state.ShipmentID),
		Stage: StageMain, ConsolidationID: consolidation, EvidenceNo: len(s.state.Evidence)})
}

func (s *Shipment) validateEvidence() error {
	for i, v := range s.state.Evidence {
		if v.No != i+1 || len(v.Digest) != 64 || v.Digest != v.Evidence.Digest() || !v.Evidence.valid() || !v.Execution.valid() ||
			v.Final < 0 || v.Final > v.Evidence.Departed ||
			blank(v.By) || v.At.IsZero() || (i > 0 && v.At.Before(s.state.Evidence[i-1].At)) {
			return fmt.Errorf("%w: load evidence %d", ErrInvalidShipment, i+1)
		}
	}
	return nil
}

// AddedEvidence returns the evidence versions recorded since the shipment was restored, for persistence.
func (s *Shipment) AddedEvidence() []EvidenceVersion {
	return append([]EvidenceVersion(nil), s.state.Evidence[s.evidence:]...)
}
