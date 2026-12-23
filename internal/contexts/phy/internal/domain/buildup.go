package domain

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// The build-up of a ULD (V2.122, stage 5; the owner's decisions of 2026-12-02 in 验收标准_阶段5_打板与ULD.md): a load
// execution of kind BUILD_UP fills a planned ULD of a CLOSED air consolidation, as a stuffing fills a container. It
// records the ULD (its number, whose it is, the tare used, the nets, straps and dunnage, a maximum gross marked on it),
// its serviceability check, its weighings against the expected gross within PHY's tolerance, and its completion: the
// contour check, the position, a security seal, the ULD tag. Completion closes it only when every check passes; else
// it is refused with every reason and the build-up stays a draft. Until whole ULDs are handed to the airline (V2.123)
// its lines are staging: the physical evidence, the cost basis and the reconciliation leave it out.
const (
	ExecutionBuildUp ExecutionKind = "BUILD_UP"

	// EvidenceULDTag is a completed build-up's close evidence: the ULD tag, its reference the ULD's number.
	EvidenceULDTag = "ULD_TAG"

	ULDOwnerAirline   = "AIRLINE"
	ULDOwnerForwarder = "FORWARDER"
	ULDOwnerOther     = "OTHER"

	// LimitMarked is the maximum gross marked on the ULD, a source of a total-gross limit besides the plan's.
	LimitMarked = "MARKED"
)

var (
	ErrInvalidBuildUp    = errors.New("phy: PHY_BUILD_UP_INVALID: invalid build-up")
	ErrBuildUpIncomplete = errors.New("phy: PHY_BUILD_UP_INCOMPLETE: the ULD is not complete; it stays a draft")
	ErrKindNotBuiltUp    = errors.New("phy: PHY_KIND_NOT_BUILT_UP: only an air consolidation's ULDs are built up")

	// a ULD's IATA number: its type, 4 or 5 digits, its owner's code
	uldNumber = regexp.MustCompile(`^([A-Z]{3})([0-9]{4,5})([A-Z0-9]{2})$`)
	iataCode  = regexp.MustCompile(`^[A-Z]{3}$`)
)

// BuildUpULD is the ULD a build-up fills as recorded: its IATA number, whose it is, the tare used and whether it
// includes the nets, the nets' weight, the straps and dunnage's weight, and the maximum gross marked on the ULD (0: none
// marked). The cargo weight is the gross less the tare and the nets (not again when the tare includes them); straps and
// dunnage count as cargo (the owner's rule, on training material until TACT's text is checked). It may be recorded
// again while the build-up is not complete; the latest is in force.
type BuildUpULD struct {
	No               int
	Number           string
	Owner            string
	TareKg           int64
	TareIncludesNets bool
	NetsKg           int64
	StrapsKg         int64
	MarkedMaxGrossKg int64
	By               string
	At               time.Time
	EnteredAt        time.Time
}

// ServiceabilityCheck is a check of the ULD's damage before use, who made it, its result and evidence.
type ServiceabilityCheck struct {
	No        int
	ULDNo     int // the ULD record in force when the check was made: a check is of that ULD (the review of V2.122, R2-M1)
	Passed    bool
	Note      string
	Evidence  Evidence
	By        string
	At        time.Time
	EnteredAt time.Time
}

// BuildUpWeighing is a weighing of the built ULD: the weighed gross, the scale and ticket; the expected gross (the live
// lines' weight, the tare and the nets once), the tolerance (PHY's settings, their version), whether a line's weight
// was estimated by pieces, and whether the difference is beyond the tolerance (a weight discrepancy), accepted with a
// reason or not. It counts what it weighed: the lines and reversals of the execution and the ULD record in force then;
// one that changed since is stale.
type BuildUpWeighing struct {
	No            int
	LinesSeen     int
	ReversalsSeen int
	// AllotmentsSeen (V2.141) counts the re-apportionments of the execution's lines the weighing saw: a line
	// re-apportioned since changes the expected gross, and the weighing is stale (the owner's twenty-second decision, 2)
	AllotmentsSeen  int
	ULDNo           int
	GrossKg         int64
	Scale           string
	Ticket          Evidence
	ExpectedKg      int64 // ExpectedGrams rounded up
	ToleranceKg     int64 // ToleranceGrams rounded down
	ExpectedGrams   int64
	ToleranceGrams  int64 // the greater of ToleranceBP of ExpectedGrams (rounded down) and FloorKg
	ToleranceBP     int64
	FloorKg         int64
	Estimated       bool
	Variance        bool
	SettingsVersion int
	By              string
	At              time.Time
	EnteredAt       time.Time
	AcceptedBy      string
	AcceptedAt      time.Time
	AcceptEnteredAt time.Time
	AcceptReason    string
}

// Open reports whether the weighing is a discrepancy not accepted.
func (w BuildUpWeighing) Open() bool { return w.Variance && w.AcceptedAt.IsZero() }

// BuildUpCompletion is what a completed build-up records: the contour check and contour, whether the position waits for
// the airline, a security seal (or tamper label), the tag's destination; the weighed gross, the cargo weight, the
// chargeable weight, the tare deducted for it and whether its allowance is unverified, and the total-gross limit applied
// with its source. It names what it read: the ULD record, the check and the weighing. It checks the ULD itself only:
// the booking's whole allowance is the booking's load plan's (the owner's decision of 2026-12-03, 验收标准 八.3).
type BuildUpCompletion struct {
	No                  int // 1 for the first completion, the next after each reopening (V2.122, 改装)
	ULDNo               int
	CheckNo             int
	WeighingNo          int
	ContourPassed       bool
	Contour             string
	PositionPending     bool
	SecuritySeal        string
	TagDestination      string
	CargoAircraftOnly   bool // V2.175
	GrossKg             int64
	CargoKg             int64
	ChargeableKg        int64
	DeductedTareKg      int64
	AllowanceUnverified bool
	LimitKg             int64
	LimitSource         string
	By                  string
	At                  time.Time
	EnteredAt           time.Time
}

// BuildUpReopen is a completed ULD reopened before it is handed over, to be reworked (改装; the owner's decision of
// 2026-12-03, 验收标准 八.3a 7): the completion it reopens (No), why, who and when; the ULD tag that closed the build-up
// and who closed it, kept here as the execution's close facts are cleared. The completion and the weighing it named stay
// as history: they no longer hold for the ULD's content once it changes, and the ULD is weighed and completed again.
type BuildUpReopen struct {
	No              int
	Reason          string
	By              string
	At              time.Time
	EnteredAt       time.Time
	Tag             Evidence
	ClosedBy        string
	ClosedAt        time.Time
	ClosedEnteredAt time.Time
}

// ULDHandOver is a completed ULD handed to the airline whole (V2.124): the completion it hands over, the airline
// terminal's receipt of it, who recorded it and when. From then on the ULD's packs are tendered: FUL counts them and the
// carrier's evidence follows the ULD.
type ULDHandOver struct {
	CompletionNo int
	Evidence     Evidence
	By           string
	At           time.Time
	EnteredAt    time.Time
}

// ULDTakeBack is a ULD handed over and returned to the forwarder whole (V2.125; 验收标准 八.5 整板取回): the completion
// whose hand-over it ends, why, the terminal's return receipt, who recorded it and when. The build-up is reopened with
// it (a reopening of the same number): the completion and its weighing become history, and the ULD is weighed and
// completed again before it is handed over again (重新交接).
type ULDTakeBack struct {
	CompletionNo int
	Reason       string
	Evidence     Evidence
	By           string
	At           time.Time
	EnteredAt    time.Time
}

// Who re-weighs a ULD the airline holds (V2.125).
const (
	ReweighedByAirline       = "AIRLINE"
	ReweighedByGroundHandler = "GROUND_HANDLER"
)

// ULDReweighing is a re-weighing of a ULD the airline holds (V2.125; 验收标准 八.5 复磅), by the airline or its ground
// handler with their evidence: the completion handed over and the content it weighed (the reversals up to it), the gross
// weighed and the deductions as at the completion (the tare and the nets), the cargo weight, the cargo expected (the last
// weighing's less what came off since, as weighed), PHY's tolerance in force and whether the difference is beyond it (a
// variance, accepted with a reason). It does not change the completion: it becomes the ULD's effective weight
// (EffectiveWeight) while no packs come off after it.
type ULDReweighing struct {
	No              int
	CompletionNo    int
	ReversalsSeen   int
	WeighedBy       string
	Evidence        Evidence
	GrossKg         int64
	TareKg          int64
	NetsKg          int64
	CargoKg         int64
	ExpectedGrams   int64
	ToleranceGrams  int64
	ToleranceBP     int64
	FloorKg         int64
	SettingsVersion int
	Variance        bool
	By              string
	At              time.Time
	EnteredAt       time.Time
	AcceptedBy      string
	AcceptedAt      time.Time
	AcceptEnteredAt time.Time
	AcceptReason    string
}

// Open reports whether the re-weighing is a variance not accepted.
func (w ULDReweighing) Open() bool { return w.Variance && w.AcceptedAt.IsZero() }

// BuildUp is a build-up's own records: its completions in order, each but the current one reopened by the reopening of
// the same number, the hand-overs of its completions, the take-backs that ended some of them and the airline's
// re-weighings.
type BuildUp struct {
	ULDs        []BuildUpULD
	Checks      []ServiceabilityCheck
	Weighings   []BuildUpWeighing
	Completions []BuildUpCompletion
	Reopens     []BuildUpReopen
	HandOvers   []ULDHandOver
	TakeBacks   []ULDTakeBack   // (V2.125)
	Reweighings []ULDReweighing // (V2.125)
}

func (b BuildUp) clone() BuildUp {
	return BuildUp{ULDs: append([]BuildUpULD(nil), b.ULDs...), Checks: append([]ServiceabilityCheck(nil), b.Checks...),
		Weighings: append([]BuildUpWeighing(nil), b.Weighings...), Completions: append([]BuildUpCompletion(nil), b.Completions...),
		Reopens: append([]BuildUpReopen(nil), b.Reopens...), HandOvers: append([]ULDHandOver(nil), b.HandOvers...),
		TakeBacks: append([]ULDTakeBack(nil), b.TakeBacks...), Reweighings: append([]ULDReweighing(nil), b.Reweighings...)}
}

// HandedOver is the hand-over of the completion in force, if it was handed over.
func (b BuildUp) HandedOver() (ULDHandOver, bool) {
	done, ok := b.Completed()
	if n := len(b.HandOvers); ok && n > 0 && b.HandOvers[n-1].CompletionNo == done.No {
		return b.HandOvers[n-1], true
	}
	return ULDHandOver{}, false
}

// Completed is the completion in force: the latest, unless it was reopened.
func (b BuildUp) Completed() (BuildUpCompletion, bool) {
	if n := len(b.Completions); n > len(b.Reopens) {
		return b.Completions[n-1], true
	}
	return BuildUpCompletion{}, false
}

// ULD is the ULD in force; Check and Weighing the latest.
func (b BuildUp) ULD() (BuildUpULD, bool) {
	if n := len(b.ULDs); n > 0 {
		return b.ULDs[n-1], true
	}
	return BuildUpULD{}, false
}

func (b BuildUp) Check() (ServiceabilityCheck, bool) {
	if n := len(b.Checks); n > 0 {
		return b.Checks[n-1], true
	}
	return ServiceabilityCheck{}, false
}

func (b BuildUp) Weighing() (BuildUpWeighing, bool) {
	if n := len(b.Weighings); n > 0 {
		return b.Weighings[n-1], true
	}
	return BuildUpWeighing{}, false
}

// onUnit reports whether the execution fills a planned unit: a stuffing or a build-up.
func (x *LoadExecution) onUnit() bool {
	return x.state.Kind == ExecutionStuffing || x.state.Kind == ExecutionBuildUp
}

// OpenBuildUp opens the build-up of a planned ULD of a CLOSED air consolidation (its houses frozen) at a facility of its
// origin. A unit has at most one build-up that is not cancelled: taken reports whether one was opened on it already; the
// build-up is dated not before the consolidation's latest change nor the latest cancellation of one on the unit.
func OpenBuildUp(tenant TenantID, id LoadExecutionID, c *Consolidation, unitNo int, facility Facility, taken bool, lastCancelled time.Time,
	by string, at time.Time) (*LoadExecution, error) {
	if c == nil || !identifier(string(tenant)) || !identifier(string(id)) || c.Tenant() != tenant || !facility.valid() || blank(by) || at.IsZero() {
		return nil, ErrInvalidExecution
	}
	if c.State().Kind != KindAirConsol {
		return nil, ErrKindNotBuiltUp
	}
	current := c.Current()
	switch current.State {
	case StateClosed:
	case StateOpen:
		return nil, fmt.Errorf("%w: it is OPEN; a ULD is built up on a closed house list", ErrNotFrozen)
	default:
		return nil, ErrInvalidTransition
	}
	if unitNo < 1 || unitNo > len(c.state.LoadUnits) || c.state.LoadUnits[unitNo-1].Status != UnitPlanned || c.state.LoadUnits[unitNo-1].Kind != UnitULD {
		return nil, fmt.Errorf("%w: no planned ULD %d", ErrInvalidLoadUnit, unitNo)
	}
	if taken {
		return nil, fmt.Errorf("%w: ULD %d has its build-up", ErrLoadUnitInUse, unitNo)
	}
	if facility.Location != current.Route.Origin {
		return nil, fmt.Errorf("%w: the facility lies at %s, the consolidation departs %s", ErrInvalidExecution, facility.Location.Code, current.Route.Origin.Code)
	}
	if at.Before(c.lastChange()) || at.Before(lastCancelled) {
		return nil, fmt.Errorf("%w: a build-up is dated not before the consolidation's latest change nor the last one given up on the ULD", ErrInvalidChange)
	}
	x := &LoadExecution{state: LoadExecutionState{TenantID: tenant, ExecutionID: id, ConsolidationID: c.ID(), Kind: ExecutionBuildUp, Mode: c.Mode(),
		Facility: facility, LoadUnitNo: unitNo, State: ExecutionOpen, OpenedBy: by, OpenedAt: at.UTC()}}
	x.record(eventLoadExecutionOpened, at, "", "", unitNo, "")
	return x, nil
}

// UnitULD is the plan of the consolidation's ULD unit no, nil when the unit is no ULD.
func (c *Consolidation) UnitULD(no int) *ULDPlan {
	if no < 1 || no > len(c.state.LoadUnits) || c.state.LoadUnits[no-1].ULD == nil {
		return nil
	}
	p := *c.state.LoadUnits[no-1].ULD
	p.Figures = append([]ULDFigure(nil), p.Figures...)
	return &p
}

// buildingUp checks that the execution is a build-up still being built (OPEN, LOADING or ON_HOLD).
func (x *LoadExecution) buildingUp() error {
	if x.state.Kind != ExecutionBuildUp {
		return fmt.Errorf("%w: only a build-up records its ULD, its check and its weighings", ErrInvalidExecution)
	}
	switch x.state.State {
	case ExecutionOpen, ExecutionLoading, ExecutionOnHold:
		return nil
	}
	return fmt.Errorf("%w: the build-up is %s", ErrInvalidTransition, x.state.State)
}

// unitPlan is the planned ULD the build-up fills.
func (x *LoadExecution) unitPlan(c *Consolidation) (*ULDPlan, error) {
	if c == nil || c.ID() != x.state.ConsolidationID || x.state.LoadUnitNo < 1 || x.state.LoadUnitNo > len(c.state.LoadUnits) ||
		c.state.LoadUnits[x.state.LoadUnitNo-1].ULD == nil {
		return nil, fmt.Errorf("%w: the build-up's ULD is not in its consolidation", ErrInvalidBuildUp)
	}
	return c.state.LoadUnits[x.state.LoadUnitNo-1].ULD, nil
}

// RecordBuildUp records the ULD the build-up fills: its IATA number, of the planned type; whose it is; the tare used
// (1 to 10,000 kg) and whether it includes the nets; the nets, and the straps and dunnage (each 0 to 2,000 kg); the
// maximum gross marked on the ULD (0: none; else above the tare, at most 100,000 kg).
func (x *LoadExecution) RecordBuildUp(c *Consolidation, u BuildUpULD, by string, at time.Time) (int, error) {
	if err := x.buildingUp(); err != nil {
		return 0, err
	}
	plan, err := x.unitPlan(c)
	if err != nil {
		return 0, err
	}
	m := uldNumber.FindStringSubmatch(u.Number)
	switch {
	case m == nil || m[1] != plan.Type:
		return 0, fmt.Errorf("%w: ULD number %q (the type %s, 4 or 5 digits, the owner's code)", ErrInvalidBuildUp, u.Number, plan.Type)
	case u.Owner != ULDOwnerAirline && u.Owner != ULDOwnerForwarder && u.Owner != ULDOwnerOther:
		return 0, fmt.Errorf("%w: whose ULD it is: AIRLINE, FORWARDER or OTHER", ErrInvalidBuildUp)
	case u.Owner == ULDOwnerForwarder && u.TareIncludesNets:
		return 0, fmt.Errorf("%w: a forwarder's ULD records its nets apart from its tare: its tare deducted is capped by the allowance, the nets are not",
			ErrInvalidBuildUp)
	case u.TareKg < 1 || u.TareKg > 10_000 || u.NetsKg < 0 || u.NetsKg > 2_000 || u.StrapsKg < 0 || u.StrapsKg > 2_000 || u.MarkedMaxGrossKg < 0 ||
		u.MarkedMaxGrossKg > 100_000 || u.MarkedMaxGrossKg > 0 && u.MarkedMaxGrossKg <= u.TareKg || u.TareIncludesNets && u.NetsKg > 0:
		return 0, fmt.Errorf("%w: tare %d kg (with the nets: no nets apart), nets %d kg, straps and dunnage %d kg, marked maximum gross %d kg",
			ErrInvalidBuildUp, u.TareKg, u.NetsKg, u.StrapsKg, u.MarkedMaxGrossKg)
	}
	if err := x.changeable(by, at); err != nil {
		return 0, err
	}
	u.No, u.By, u.At, u.EnteredAt = len(x.state.BuildUp.ULDs)+1, by, at.UTC(), time.Time{}
	x.state.BuildUp.ULDs = append(x.state.BuildUp.ULDs, u)
	x.record(eventBuildUpULDRecorded, at, "", "", u.No, "")
	return u.No, nil
}

// RecordServiceabilityCheck records the check of the ULD's damage before use: passed or failed, with its evidence and,
// when it failed, what failed.
func (x *LoadExecution) RecordServiceabilityCheck(passed bool, note string, evidence Evidence, by string, at time.Time) (int, error) {
	if err := x.buildingUp(); err != nil {
		return 0, err
	}
	u, recorded := x.state.BuildUp.ULD()
	if !recorded {
		return 0, fmt.Errorf("%w: record the ULD before its serviceability check: a check is of one ULD", ErrInvalidBuildUp)
	}
	if !evidence.valid(at) || note != "" && !text(note) || !passed && note == "" {
		return 0, fmt.Errorf("%w: a check's evidence, and what failed when it failed (500 characters)", ErrInvalidBuildUp)
	}
	if err := x.changeable(by, at); err != nil {
		return 0, err
	}
	evidence.OccurredAt = evidence.OccurredAt.UTC()
	s := ServiceabilityCheck{No: len(x.state.BuildUp.Checks) + 1, ULDNo: u.No, Passed: passed, Note: note, Evidence: evidence, By: by, At: at.UTC()}
	x.state.BuildUp.Checks = append(x.state.BuildUp.Checks, s)
	reason := ""
	if !passed {
		reason = "FAILED"
	}
	x.record(eventServiceabilityCheckRecorded, at, "", "", s.No, reason)
	return s.No, nil
}

// WeighingTolerance is the build-up's weighing tolerance in force: basis points of the expected gross and a floor in
// kilograms (PHY's settings phy.P3 and phy.P4), and the settings version they come from.
type WeighingTolerance struct {
	BasisPoints int64
	FloorKg     int64
	Version     int
}

// maxGrossKg bounds a weighed gross.
const maxGrossKg = 100_000

// grams is the tolerance on an expected weight in grams: the greater of its basis points of it (rounded down) and its
// floor.
func (tol WeighingTolerance) grams(expected int64) int64 {
	return max(expected/MaxToleranceBP*tol.BasisPoints+expected%MaxToleranceBP*tol.BasisPoints/MaxToleranceBP, scaled(tol.FloorKg, 1000))
}

// BuildUpLot is what a build-up needs of a lot on it: the packs received (to tell a lot split over ULDs) and whether
// its latest screening cleared it (PASSED or NOT_REQUIRED).
type BuildUpLot struct {
	Received       int64
	Cleared        bool
	DangerousGoods []DangerousGoodsItem // in force (V2.175)
}

// BuildUpLotOf is a lot's facts for a build-up.
func BuildUpLotOf(l *CargoLot) BuildUpLot {
	s := l.Screened()
	return BuildUpLot{Received: l.Holds(), Cleared: s == ScreeningPassed || s == ScreeningNotRequired, DangerousGoods: l.DangerousGoods()}
}

// LiveLots are the lots with live packs on the execution.
func (x *LoadExecution) LiveLots() []CargoLotID {
	var out []CargoLotID
	for _, l := range x.state.Lines {
		if packs, _, _ := x.lineLive(l.No); packs > 0 && !slices.Contains(out, l.LotID) {
			out = append(out, l.LotID)
		}
	}
	return out
}

// expected is the expected gross in grams: the live lines' weight, the tare, the nets and the straps and dunnage, each
// once. estimated says that a lot is split: its weight here apportioned by pieces from its measure while fewer than all
// its packs received are live here; a lot absent from lots counts as split.
func (x *LoadExecution) expected(u BuildUpULD, lots map[CargoLotID]BuildUpLot) (grams int64, estimated bool, err error) {
	apportioned := map[CargoLotID]int64{}
	for _, l := range x.state.Lines {
		packs, weight, _ := x.lineLive(l.No)
		if packs == 0 {
			continue
		}
		g, ok := toGrams(kernel.Quantity{Unit: l.GrossWeight.Unit, Amount: weight})
		if !ok {
			return 0, false, fmt.Errorf("%w: line %d is weighed in %s, which PHY does not convert", ErrInvalidBuildUp, l.No, l.GrossWeight.Unit)
		}
		grams = addCapped(grams, g)
		if l.Basis == BasisApportioned {
			apportioned[l.LotID] += packs
		}
	}
	for lot, packs := range apportioned {
		if l, ok := lots[lot]; !ok || packs < l.Received {
			estimated = true
		}
	}
	return addCapped(grams, scaled(u.TareKg+u.NetsKg+u.StrapsKg, 1000)), estimated, nil
}

// WeighBuildUp records a weighing of the built ULD: its gross (1 to 100,000 kg), the scale, the weighbridge ticket. The
// difference from the expected gross beyond the greater of the tolerance's percentage and its floor is a weight
// discrepancy, to be accepted with a reason (AcceptBuildUpWeighing) or the ULD weighed again. lots are the lots on the
// ULD, to tell a split lot (its weight estimated by pieces).
func (x *LoadExecution) WeighBuildUp(grossKg int64, scale string, ticket Evidence, tol WeighingTolerance, lots map[CargoLotID]BuildUpLot, by string,
	at time.Time) (int, error) {
	if err := x.buildingUp(); err != nil {
		return 0, err
	}
	u, ok := x.state.BuildUp.ULD()
	if !ok {
		return 0, fmt.Errorf("%w: record the ULD (its tare) before weighing it", ErrInvalidBuildUp)
	}
	if x.Tendered() == 0 {
		return 0, fmt.Errorf("%w: nothing is built on the ULD", ErrInvalidBuildUp)
	}
	if grossKg < 1 || grossKg > maxGrossKg || !text(scale) || len(scale) > 64 || !ticket.valid(at) || tol.BasisPoints < 0 || tol.BasisPoints > MaxToleranceBP ||
		tol.FloorKg < 0 || tol.Version < 0 {
		return 0, fmt.Errorf("%w: a gross of 1 to 100,000 kg, the scale (64 characters), the ticket", ErrInvalidBuildUp)
	}
	expected, estimated, err := x.expected(u, lots)
	if err != nil {
		return 0, err
	}
	if err = x.changeable(by, at); err != nil {
		return 0, err
	}
	tolerance := tol.grams(expected)
	diff := scaled(grossKg, 1000) - expected
	if diff < 0 {
		diff = -diff
	}
	ticket.OccurredAt = ticket.OccurredAt.UTC()
	w := BuildUpWeighing{No: len(x.state.BuildUp.Weighings) + 1, LinesSeen: len(x.state.Lines), ReversalsSeen: len(x.state.Reversals),
		AllotmentsSeen: x.allotments(), ULDNo: u.No, GrossKg: grossKg, Scale: scale, Ticket: ticket, ExpectedKg: (expected + 999) / 1000,
		ToleranceKg: tolerance / 1000, ExpectedGrams: expected, ToleranceGrams: tolerance, ToleranceBP: tol.BasisPoints, FloorKg: tol.FloorKg, Estimated: estimated, Variance: diff > tolerance, SettingsVersion: tol.Version, By: by, At: at.UTC()}
	x.state.BuildUp.Weighings = append(x.state.BuildUp.Weighings, w)
	reason := ""
	if w.Variance {
		reason = "WEIGHT_DISCREPANCY"
	}
	x.record(eventBuildUpWeighed, at, "", "", w.No, reason)
	return w.No, nil
}

// AcceptBuildUpWeighing accepts the latest weighing's discrepancy with a reason.
func (x *LoadExecution) AcceptBuildUpWeighing(no int, reason, by string, at time.Time) error {
	if err := x.buildingUp(); err != nil {
		return err
	}
	w, ok := x.state.BuildUp.Weighing()
	switch {
	case !ok || w.No != no:
		return fmt.Errorf("%w: weighing %d is not the latest; weigh again or accept the latest", ErrInvalidBuildUp, no)
	case !w.Open():
		return fmt.Errorf("%w: weighing %d is no open discrepancy", ErrInvalidBuildUp, no)
	case !text(reason):
		return fmt.Errorf("%w: an acceptance gives its reason (500 characters)", ErrInvalidBuildUp)
	}
	if err := x.changeable(by, at); err != nil {
		return err
	}
	i := len(x.state.BuildUp.Weighings) - 1
	ww := &x.state.BuildUp.Weighings[i]
	ww.AcceptedBy, ww.AcceptedAt, ww.AcceptReason = by, at.UTC(), reason
	if i < x.bu[2] {
		x.accepted = append(x.accepted, i)
	}
	x.record(eventBuildUpWeighingAccepted, at, "", "", no, "")
	return nil
}

// CompletionInput is what a completion states: the contour check's result and the contour checked, whether the position
// waits for the airline's confirmation, a security seal or tamper label (empty: none), the ULD tag's destination (an
// IATA airport) and the tag's evidence.
type CompletionInput struct {
	// CargoAircraftOnly states the ULD flies on a cargo aircraft, as the airline confirmed: it may then carry dangerous
	// goods for cargo aircraft only (V2.175).
	CargoAircraftOnly bool
	ContourPassed     bool
	Contour           string
	PositionPending   bool
	SecuritySeal      string
	TagDestination    string
	Tag               Evidence
}

// applies says whether a figure of scope applies to a ULD on deck ("": the position waits; every deck applies).
func applies(scope, deck string) bool {
	return scope == "ANY" || scope == deck || deck == "" && (scope == DeckMain || scope == DeckLower)
}

// limits are a planned ULD's limits for a completion on deck ("": the position waits for the airline, every deck's
// figures apply): the lowest total-gross limit that applies and its source, whether a rated maximum gross is known
// (marked on the ULD, or the airline's verified data), the lowest cargo limit (0: none), and the tare allowance the
// reference data gives with a verified source (0: none).
//
// A ULD assigned to a line of its booking's capacity after it was planned (V2.123, 验收标准 八.3c) leaves out the booking's
// figures frozen at its planning: the load plan checks the line's per-ULD limits in force.
func limits(plan *ULDPlan, u BuildUpULD, deck string, assigned bool) (grossKg int64, source string, rated bool, cargoKg, allowanceKg int64) {
	lower := func(v int64, src string) {
		if grossKg == 0 || v < grossKg {
			grossKg, source = v, src
		}
	}
	if u.MarkedMaxGrossKg > 0 {
		lower(u.MarkedMaxGrossKg, LimitMarked)
		rated = true
	}
	for _, f := range plan.Figures {
		if assigned && f.Source == ULDSourceBooking {
			continue
		}
		switch {
		case f.Figure == "MAX_GROSS_KG" && applies(f.Scope, deck) && (f.Source != ULDSourceReference || f.Verified):
			lower(f.Value, f.Source)
			rated = rated || f.Source == ULDSourceAirline
		case f.Figure == FigureMaxCargoKg && f.Source == ULDSourceBooking && applies(f.Scope, deck):
			if cargoKg == 0 || f.Value < cargoKg {
				cargoKg = f.Value
			}
		case f.Figure == "TARE_ALLOWANCE_KG" && f.Source == ULDSourceReference && f.Scope == "ANY" && f.Verified:
			allowanceKg = f.Value
		}
	}
	return grossKg, source, rated, cargoKg, allowanceKg
}

// CompleteBuildUp completes the build-up, closing it, when every check passes; else it is refused with every reason
// (ErrBuildUpIncomplete) and stays a draft. The consolidation c is CLOSED; lots are the lots on the ULD, each cleared by
// screening before the ULD completes. A ULD that is itself within its limits completes even when its booking as a
// whole is over its allowance: that is the booking's load plan's to refuse (验收标准 八.2, 八.3).
func (x *LoadExecution) CompleteBuildUp(c *Consolidation, in CompletionInput, lots map[CargoLotID]BuildUpLot, by string, at time.Time) error {
	if x.state.Kind != ExecutionBuildUp {
		return fmt.Errorf("%w: only a build-up is completed", ErrInvalidExecution)
	}
	if x.state.State != ExecutionLoading && x.state.State != ExecutionOnHold {
		return fmt.Errorf("%w: a build-up is completed while it is being loaded, this one is %s", ErrInvalidTransition, x.state.State)
	}
	plan, err := x.unitPlan(c)
	if err != nil {
		return err
	}
	if s := c.Current().State; s != StateClosed {
		return fmt.Errorf("%w: it is %s", ErrNotFrozen, s)
	}
	if at.Before(c.lastChange()) {
		return fmt.Errorf("%w: a completion is dated not before the consolidation's latest change", ErrInvalidChange)
	}
	if in.Contour != "" && !uldContour.MatchString(in.Contour) || !iataCode.MatchString(in.TagDestination) || len(in.SecuritySeal) > 64 ||
		in.SecuritySeal != strings.TrimSpace(in.SecuritySeal) || !in.Tag.valid(at) {
		return fmt.Errorf("%w: the contour checked (1 to 8 capitals and digits), the tag's destination (an IATA airport), a seal of at most 64 "+
			"characters, the tag's evidence", ErrInvalidBuildUp)
	}
	if err = x.changeable(by, at); err != nil {
		return err
	}
	b := x.state.BuildUp
	var why []string
	u, recorded := b.ULD()
	if !recorded {
		why = append(why, "the ULD is not recorded (its number, whose it is, its tare)")
	}
	if x.Tendered() == 0 {
		why = append(why, "nothing is built on the ULD")
	}
	if x.state.State == ExecutionOnHold {
		why = append(why, "the build-up is on hold")
	}
	for _, lot := range x.LiveLots() {
		if !lots[lot].Cleared {
			why = append(why, fmt.Sprintf("lot %s is not cleared by screening", lot))
		}
	}
	why = append(why, dangerousGoodsOnULD(x.LiveLots(), lots, in.CargoAircraftOnly)...) // V2.175
	switch s, ok := b.Check(); {
	case !ok:
		why = append(why, "the serviceability check is not made")
	case recorded && (s.ULDNo < 1 || s.ULDNo > len(b.ULDs) || b.ULDs[s.ULDNo-1].Number != u.Number):
		why = append(why, fmt.Sprintf("the serviceability check was made on another ULD than %s; check this one", u.Number))
	case !s.Passed:
		why = append(why, "the serviceability check failed: "+s.Note)
	}
	for _, r := range x.state.Reversals {
		if r.Weighing.Open() {
			why = append(why, fmt.Sprintf("the packs unloaded in reversal %d weigh %s against the %s their line carried, beyond the tolerance of %s; "+
				"accept it with a reason", r.No, kgText(r.Weighing.WeighedGrams), kgText(r.Weighing.ExpectedGrams), kgText(r.Weighing.ToleranceGrams)))
		}
	}
	if !in.ContourPassed {
		why = append(why, "the contour check failed")
	}
	w, weighed := b.Weighing()
	switch {
	case !weighed:
		why = append(why, "the ULD is not weighed")
	case w.LinesSeen != len(x.state.Lines) || w.ReversalsSeen != len(x.state.Reversals) || w.ULDNo != u.No:
		why = append(why, fmt.Sprintf("weighing %d was made before the ULD's load or record changed; weigh it again", w.No))
	case w.AllotmentsSeen != x.allotments():
		why = append(why, fmt.Sprintf("weighing %d was made before its lines took their share of their lots' new measure; weigh it again", w.No))
	case w.Open():
		estimate := ""
		if w.Estimated {
			estimate = ", a lot's weight estimated by pieces"
		}
		why = append(why, fmt.Sprintf("weighing %d: %d kg against %d kg expected, beyond the tolerance of %d kg%s; accept it with a reason or weigh again",
			w.No, w.GrossKg, w.ExpectedKg, w.ToleranceKg, estimate))
	}
	var done BuildUpCompletion
	if recorded && weighed {
		deck := plan.Deck
		if in.PositionPending {
			deck = "" // the position waits for the airline: every deck's limits apply
		}
		limitKg, source, rated, cargoLimitKg, allowanceKg := limits(plan, u, deck, len(c.state.LoadUnits[x.state.LoadUnitNo-1].Assignments) > 0)
		nets := u.NetsKg // 0 when the tare includes them
		cargo := w.GrossKg - u.TareKg - nets
		if !rated {
			why = append(why, "no rated maximum gross: neither marked on the ULD nor in the airline's verified data (a preset reference figure plans, "+
				"it does not complete)")
		}
		if limitKg > 0 && w.GrossKg > limitKg {
			why = append(why, fmt.Sprintf("the weighed gross of %d kg is above the %s limit of %d kg", w.GrossKg, source, limitKg))
		}
		if cargo < 1 {
			why = append(why, fmt.Sprintf("the cargo weight is %d kg (the gross less the tare and the nets)", cargo))
		}
		if cargoLimitKg > 0 && cargo > cargoLimitKg {
			why = append(why, fmt.Sprintf("the cargo weight of %d kg is above the booking's limit of %d kg per ULD", cargo, cargoLimitKg))
		}
		deducted, unverified := u.TareKg, false
		if u.Owner == ULDOwnerForwarder {
			if allowanceKg > 0 {
				deducted = min(deducted, allowanceKg)
			} else {
				unverified = true
			}
		}
		s, _ := b.Check()
		done = BuildUpCompletion{No: len(b.Completions) + 1, ULDNo: u.No, CheckNo: s.No, WeighingNo: w.No, ContourPassed: in.ContourPassed, Contour: in.Contour, PositionPending: in.PositionPending, SecuritySeal: in.SecuritySeal,
			TagDestination: in.TagDestination, CargoAircraftOnly: in.CargoAircraftOnly, GrossKg: w.GrossKg, CargoKg: cargo, ChargeableKg: w.GrossKg - deducted - nets, DeductedTareKg: deducted,
			AllowanceUnverified: unverified, LimitKg: limitKg, LimitSource: source, By: by, At: at.UTC()}
	}
	if len(why) > 0 {
		return fmt.Errorf("%w: %s", ErrBuildUpIncomplete, strings.Join(why, "; "))
	}
	x.state.BuildUp.Completions = append(x.state.BuildUp.Completions, done)
	tag := in.Tag
	tag.Source, tag.Reference, tag.OccurredAt = EvidenceULDTag, u.Number, tag.OccurredAt.UTC()
	x.state.State, x.state.ClosedBy, x.state.ClosedAt, x.state.CloseEvidence = ExecutionClosed, by, at.UTC(), tag
	x.record(eventLoadExecutionClosed, at, "", "", 0, "")
	return nil
}

// HandedOver reports whether the execution is a ULD whose completion in force was handed to the airline.
func (x *LoadExecution) HandedOver() bool {
	_, ok := x.state.BuildUp.HandedOver()
	return x.state.Kind == ExecutionBuildUp && ok
}

// HandOverULD records a completed ULD handed to the airline whole (V2.124), with the terminal's receipt as evidence,
// while its consolidation c is CLOSED, dated not before the execution's last change: once per completion. The gate of
// the booking's load plan is the application's (it reads BOOK and FUL first); the database keeps it too.
func (x *LoadExecution) HandOverULD(c *Consolidation, evidence Evidence, by string, at time.Time) error {
	done, completed := x.state.BuildUp.Completed()
	switch {
	case x.state.Kind != ExecutionBuildUp:
		return fmt.Errorf("%w: only a built ULD is handed over whole; a tender closes with its receipt", ErrInvalidExecution)
	case x.state.State != ExecutionClosed || !completed:
		return fmt.Errorf("%w: a ULD is handed over once its build-up is completed; this one is %s", ErrInvalidTransition, x.state.State)
	case x.HandedOver():
		return fmt.Errorf("%w: the ULD was handed over already", ErrInvalidTransition)
	case c == nil || c.ID() != x.state.ConsolidationID:
		return fmt.Errorf("%w: the build-up's consolidation", ErrInvalidBuildUp)
	case c.Current().State != StateClosed:
		return fmt.Errorf("%w: it is %s", ErrNotFrozen, c.Current().State)
	case !evidence.valid(at) || evidence.OccurredAt.Before(done.At):
		return fmt.Errorf("%w: the terminal's receipt, dated not before the completion nor after the hand-over", ErrInvalidEvidence)
	}
	if err := x.changeable(by, at); err != nil {
		return err
	}
	evidence.OccurredAt = evidence.OccurredAt.UTC()
	x.state.BuildUp.HandOvers = append(x.state.BuildUp.HandOvers, ULDHandOver{CompletionNo: done.No, Evidence: evidence, By: by, At: at.UTC()})
	x.record(eventULDHandedOver, at, "", "", x.state.LoadUnitNo, "")
	return nil
}

// ReopenBuildUp reopens a completed ULD that is not handed over, to rework it (改装; 验收标准 八.2, 八.3a 7): the build-up
// is LOADING again, loaded and unloaded (weighed) as before its completion, then weighed and completed again; its
// completion and the weighing it named stay as history, and the ULD tag and who closed the build-up move into the
// reopening's record. The consolidation c is CLOSED; the reason is text of at most 500 characters; nothing of the
// ULD's has gone to the carrier.
func (x *LoadExecution) ReopenBuildUp(c *Consolidation, reason, by string, at time.Time) error {
	if x.state.Kind != ExecutionBuildUp || c == nil || c.ID() != x.state.ConsolidationID {
		return fmt.Errorf("%w: only a build-up is reopened for rework, with its consolidation", ErrInvalidExecution)
	}
	done, completed := x.state.BuildUp.Completed()
	if x.state.State != ExecutionClosed || !completed {
		return fmt.Errorf("%w: only a completed ULD is reopened for rework, this one is %s", ErrInvalidTransition, x.state.State)
	}
	if s := c.Current().State; s != StateClosed {
		return fmt.Errorf("%w: the consolidation is %s; a ULD of a CLOSED one is reworked", ErrInvalidTransition, s)
	}
	if x.HandedOver() {
		return fmt.Errorf("%w: the ULD has gone to the airline; it is taken back (TakeBackULD), not reworked", ErrInvalidTransition)
	}
	if !text(reason) {
		return fmt.Errorf("%w: reopening a ULD for rework needs a reason (500 characters)", ErrInvalidBuildUp)
	}
	if err := x.changeable(by, at); err != nil {
		return err
	}
	x.reopen(done, reason, by, at)
	return nil
}

// reopen reopens the completion in force done, which the caller has checked.
func (x *LoadExecution) reopen(done BuildUpCompletion, reason, by string, at time.Time) {
	st := &x.state
	st.BuildUp.Reopens = append(st.BuildUp.Reopens, BuildUpReopen{No: done.No, Reason: reason, By: by, At: at.UTC(), Tag: st.CloseEvidence,
		ClosedBy: st.ClosedBy, ClosedAt: st.ClosedAt, ClosedEnteredAt: st.ClosedEnteredAt})
	st.State, st.ClosedBy, st.ClosedAt, st.ClosedEnteredAt, st.CloseEvidence = ExecutionLoading, "", time.Time{}, time.Time{}, Evidence{}
	x.record(eventBuildUpReopened, at, "", "", done.No, "")
}

// TakeBackULD records a ULD handed over and returned to the forwarder whole (V2.125; 验收标准 八.5 整板取回), with the
// terminal's return receipt and a reason, while its consolidation c is CLOSED, and reopens it with the same reason: its
// packs are no longer tendered and it takes no carrier's evidence until it is weighed, completed and handed over again;
// its packs are unloaded from it (OFFLOADED_BY_FORWARDER, weighed) or stay on it. An airline that offloads a ULD from a
// flight and keeps it reports it as the carrier's evidence; that is no take-back.
func (x *LoadExecution) TakeBackULD(c *Consolidation, reason string, evidence Evidence, by string, at time.Time) error {
	if x.state.Kind != ExecutionBuildUp || c == nil || c.ID() != x.state.ConsolidationID {
		return fmt.Errorf("%w: only a ULD is taken back whole, with its consolidation", ErrInvalidExecution)
	}
	h, handed := x.state.BuildUp.HandedOver()
	switch {
	case !handed || x.state.State != ExecutionClosed:
		return fmt.Errorf("%w: only a ULD handed over is taken back from the airline", ErrInvalidTransition)
	case c.Current().State != StateClosed:
		return fmt.Errorf("%w: the consolidation is %s; a ULD of a CLOSED one is taken back", ErrInvalidTransition, c.Current().State)
	case !at.After(h.At): // V2.135 (RP-L11): what is loaded at the instant of the hand-over went to the airline with it
		return fmt.Errorf("%w: a take-back is dated after the hand-over it ends, not at its instant", ErrInvalidChange)
	case !text(reason):
		return fmt.Errorf("%w: a take-back gives its reason (500 characters)", ErrInvalidBuildUp)
	case !evidence.valid(at) || evidence.OccurredAt.Before(h.At):
		return fmt.Errorf("%w: the terminal's return receipt, dated not before the hand-over nor after the take-back", ErrInvalidEvidence)
	}
	if err := x.changeable(by, at); err != nil {
		return err
	}
	done, _ := x.state.BuildUp.Completed()
	evidence.OccurredAt = evidence.OccurredAt.UTC()
	x.state.BuildUp.TakeBacks = append(x.state.BuildUp.TakeBacks, ULDTakeBack{CompletionNo: h.CompletionNo, Reason: reason, Evidence: evidence, By: by,
		At: at.UTC()})
	x.record(eventULDTakenBack, at, "", "", h.CompletionNo, "")
	x.reopen(done, reason, by, at)
	return nil
}

// ULDWeight is a completed ULD's effective weight (V2.125; 验收标准 八.3a 1, 八.5): of its completion in force, the latest
// re-weighing (ReweighingNo) else the completion's own weighing (ReweighingNo 0), the gross and the cargo weight.
type ULDWeight struct {
	CompletionNo int
	ReweighingNo int
	GrossKg      int64
	CargoKg      int64
}

// EffectiveWeight is the completed ULD's effective weight, and whether it covers the ULD's content: false once packs
// came off after it (a take-back while the airline holds it), until the airline re-weighs it.
func (x *LoadExecution) EffectiveWeight() (ULDWeight, bool) {
	b := x.state.BuildUp
	done, ok := b.Completed()
	if x.state.Kind != ExecutionBuildUp || !ok || x.state.State != ExecutionClosed || done.WeighingNo < 1 || done.WeighingNo > len(b.Weighings) {
		return ULDWeight{}, false
	}
	w, seen := ULDWeight{CompletionNo: done.No, GrossKg: done.GrossKg, CargoKg: done.CargoKg}, b.Weighings[done.WeighingNo-1].ReversalsSeen
	for _, r := range b.Reweighings {
		if r.CompletionNo == done.No {
			w.ReweighingNo, w.GrossKg, w.CargoKg, seen = r.No, r.GrossKg, r.CargoKg, r.ReversalsSeen
		}
	}
	return w, seen == len(x.state.Reversals)
}

// lastContentChange is the latest of since and the times packs came off the execution.
func (x *LoadExecution) lastContentChange(since time.Time) time.Time {
	for _, r := range x.state.Reversals {
		since = later(since, r.At)
	}
	return since
}

// cameOffSince is the weight in grams of the packs unloaded in the reversals after the first seen, as weighed when they
// came off (a whole line's weighing, else the reversal's weight).
func (x *LoadExecution) cameOffSince(seen int) int64 {
	var grams int64
	for _, r := range x.state.Reversals[min(seen, len(x.state.Reversals)):] {
		w := r.GrossWeight
		if r.Weighed != (kernel.Quantity{}) {
			w = r.Weighed
		}
		g, _ := toGrams(w)
		grams += g
	}
	return grams
}

// EstimatedCargo is a completed ULD's cargo in grams as its effective weight less what came off since: its effective
// cargo when that covers its content.
func (x *LoadExecution) EstimatedCargo() int64 {
	w, _ := x.EffectiveWeight()
	b := x.state.BuildUp
	if w.CompletionNo == 0 {
		return 0
	}
	seen := b.Weighings[b.Completions[w.CompletionNo-1].WeighingNo-1].ReversalsSeen
	if w.ReweighingNo > 0 {
		seen = b.Reweighings[w.ReweighingNo-1].ReversalsSeen
	}
	return max(w.CargoKg*1000-x.cameOffSince(seen), 0)
}

// RecordULDReweighing records the re-weighing of a ULD the airline holds (handed over, not taken back) by the airline
// or its ground handler, with their evidence (V2.125; 验收标准 八.5: 航司仍保管的，凭其新过磅及变更证据更新有效事实), with
// or without packs taken back from it: the cargo weight is the gross less the tare and the nets as at the completion,
// compared with the last effective weighing's cargo less what came off since, within PHY's tolerance tol; beyond it is a
// variance to accept (AcceptULDReweighing). A ULD returned to the forwarder is weighed and completed again instead.
func (x *LoadExecution) RecordULDReweighing(grossKg int64, weighedBy string, evidence Evidence, tol WeighingTolerance, by string, at time.Time) (int, error) {
	if x.state.Kind != ExecutionBuildUp {
		return 0, fmt.Errorf("%w: only a ULD is re-weighed", ErrInvalidExecution)
	}
	h, handed := x.state.BuildUp.HandedOver()
	switch {
	case !handed:
		return 0, fmt.Errorf("%w: only a ULD the airline holds (handed over, not taken back) is re-weighed; one returned is weighed and completed again",
			ErrInvalidTransition)
	case weighedBy != ReweighedByAirline && weighedBy != ReweighedByGroundHandler:
		return 0, fmt.Errorf("%w: who re-weighed it: %s or %s", ErrInvalidBuildUp, ReweighedByAirline, ReweighedByGroundHandler)
	case grossKg < 1 || grossKg > maxGrossKg:
		return 0, fmt.Errorf("%w: the gross weighed in kilograms", ErrInvalidBuildUp)
	case x.Tendered() == 0:
		return 0, fmt.Errorf("%w: nothing is left on the ULD to weigh", ErrInvalidBuildUp)
	case tol.BasisPoints < 0 || tol.BasisPoints > MaxToleranceBP || tol.FloorKg < 0 || tol.Version < 0:
		return 0, fmt.Errorf("%w: PHY's weighing tolerance", ErrInvalidBuildUp)
	case !evidence.valid(at) || evidence.OccurredAt.Before(x.lastContentChange(h.At)):
		// a weighing covers what was on the ULD when it was weighed (V2.125's review, M2)
		return 0, fmt.Errorf("%w: the re-weighing's ticket, dated not before the hand-over nor the packs taken back it covers, nor after it is "+
			"recorded", ErrInvalidEvidence)
	}
	b := x.state.BuildUp
	done := b.Completions[h.CompletionNo-1]
	u := b.ULDs[done.ULDNo-1]
	nets := u.NetsKg // 0 when the tare includes them
	cargo := grossKg - u.TareKg - nets
	if cargo < 1 {
		return 0, fmt.Errorf("%w: %d kg weighed leaves %d kg of cargo after the tare of %d kg and the nets of %d kg", ErrInvalidBuildUp, grossKg, cargo,
			u.TareKg, nets)
	}
	if err := x.changeable(by, at); err != nil {
		return 0, err
	}
	expected := x.EstimatedCargo()
	tolerance := tol.grams(expected)
	diff := cargo*1000 - expected
	evidence.OccurredAt = evidence.OccurredAt.UTC()
	r := ULDReweighing{No: len(b.Reweighings) + 1, CompletionNo: done.No, ReversalsSeen: len(x.state.Reversals), WeighedBy: weighedBy, Evidence: evidence,
		GrossKg: grossKg, TareKg: u.TareKg, NetsKg: nets, CargoKg: cargo, ExpectedGrams: expected, ToleranceGrams: tolerance, ToleranceBP: tol.BasisPoints,
		FloorKg: tol.FloorKg, SettingsVersion: tol.Version, Variance: diff > tolerance || -diff > tolerance, By: by, At: at.UTC()}
	x.state.BuildUp.Reweighings = append(x.state.BuildUp.Reweighings, r)
	x.record(eventULDReweighed, at, "", "", r.No, "")
	return r.No, nil
}

// ReweighingOpen reports whether a re-weighing of the completion in force is a variance not accepted.
func (x *LoadExecution) ReweighingOpen() bool {
	done, ok := x.state.BuildUp.Completed()
	for _, r := range x.state.BuildUp.Reweighings {
		if ok && r.CompletionNo == done.No && r.Open() {
			return true
		}
	}
	return false
}

// AcceptULDReweighing accepts, with a reason, the variance of a re-weighing of the completion in force of a ULD the
// airline holds.
func (x *LoadExecution) AcceptULDReweighing(no int, reason, by string, at time.Time) error {
	h, handed := x.state.BuildUp.HandedOver()
	b := x.state.BuildUp
	switch {
	case x.state.Kind != ExecutionBuildUp || !handed:
		return fmt.Errorf("%w: a re-weighing of a ULD the airline holds", ErrInvalidTransition)
	case no < 1 || no > len(b.Reweighings) || b.Reweighings[no-1].CompletionNo != h.CompletionNo || !b.Reweighings[no-1].Open():
		return fmt.Errorf("%w: re-weighing %d is no variance open", ErrInvalidBuildUp, no)
	case !text(reason):
		return fmt.Errorf("%w: an acceptance gives its reason (500 characters)", ErrInvalidBuildUp)
	}
	if err := x.changeable(by, at); err != nil {
		return err
	}
	w := &x.state.BuildUp.Reweighings[no-1]
	w.AcceptedBy, w.AcceptedAt, w.AcceptReason = by, at.UTC(), reason
	if no <= x.bu[7] {
		x.acceptedReweighings = append(x.acceptedReweighings, no-1)
	}
	x.record(eventULDReweighingAccepted, at, "", "", no, "")
	return nil
}

// kgText writes grams as kilograms with up to three decimals.
func kgText(grams int64) string {
	sign := ""
	if grams < 0 {
		sign, grams = "-", -grams
	}
	s := fmt.Sprintf("%s%d", sign, grams/1000)
	if r := grams % 1000; r != 0 {
		s += strings.TrimRight(fmt.Sprintf(".%03d", r), "0")
	}
	return s + " kg"
}

// UnloadWeighing is the weighing of the whole of a ULD's line unloaded whose weight as weighed is not the line's live
// weight (V2.122; 验收标准 八.4: 不静默改数): the reversal takes the live weight, so the line's ledger closes, and this
// keeps what was weighed against it in grams, with PHY's weighing tolerance in force (phy.P3, phy.P4), estimated when the
// line's weight was apportioned by pieces. Beyond the tolerance it is a weighing discrepancy (Variance), accepted with a
// reason before the ULD completes again.
type UnloadWeighing struct {
	ExpectedGrams   int64
	WeighedGrams    int64
	ToleranceGrams  int64
	ToleranceBP     int64
	FloorKg         int64
	SettingsVersion int
	Estimated       bool
	Variance        bool
	AcceptedBy      string
	AcceptedAt      time.Time
	AcceptEnteredAt time.Time
	AcceptReason    string
}

// Recorded reports whether the unload was weighed against its line's weight.
func (w UnloadWeighing) Recorded() bool { return w.WeighedGrams > 0 }

// Open reports whether it is a discrepancy not accepted.
func (w UnloadWeighing) Open() bool { return w.Variance && w.AcceptedAt.IsZero() }

// UnloadWeighed unloads packs of a ULD's line (V2.122; 验收标准 八.4) with their weight as weighed. The whole of a line
// weighed by itself (MEASURED) with nothing unloaded from it yet reuses its weight, and weighed may be zero; any other
// unloading needs the unloaded packs' weight, in the line's unit: a weight apportioned by pieces is not a weighed one.
// Unloading part of a line, the reversal takes that weight and the line keeps the rest, which stays above zero (else the
// whole line comes off). Unloading the whole line, the reversal takes the line's live weight, so its ledger closes, and
// the weight as weighed is kept against it (Reversal.Weighing): beyond the tolerance tol (the greater of its basis points
// and its floor) a weighing discrepancy, accepted with a reason (AcceptUnloadWeighing) before the ULD completes again. A
// tender's or a stuffing's packs are not weighed when unloaded.
func (x *LoadExecution) UnloadWeighed(lineNo int, packs int64, weighed kernel.Quantity, tol WeighingTolerance, reason ReversalReason, evidence Evidence,
	lot *CargoLot, by string, at time.Time) error {
	if x.state.Kind != ExecutionBuildUp {
		if weighed != (kernel.Quantity{}) {
			return fmt.Errorf("%w: only packs unloaded from a ULD are weighed; a tender's or a stuffing's take their line's share", ErrInvalidLoad)
		}
		return x.unload(lineNo, packs, reason, evidence, lot, by, at)
	}
	if x.state.State == ExecutionClosed && !x.HandedOver() {
		return fmt.Errorf("%w: a completed ULD is reopened (ReopenBuildUp) to be unloaded; once handed over, packs are taken back from it", ErrNotLoading)
	}
	if lineNo < 1 || lineNo > len(x.state.Lines) {
		return fmt.Errorf("%w: line %d", ErrInvalidLoad, lineNo)
	}
	line := x.state.Lines[lineNo-1]
	live, weight, _ := x.lineLive(lineNo)
	whole := packs == live
	unit := line.GrossWeight.Unit
	reversed := false
	for _, r := range x.state.Reversals {
		reversed = reversed || r.LineNo == lineNo
	}
	var w UnloadWeighing
	switch {
	case weighed == (kernel.Quantity{}):
		if !whole || line.Basis != BasisMeasured || reversed {
			return fmt.Errorf("%w: packs unloaded from a ULD are weighed: give their weight in %s (only the whole of a line weighed by itself, "+
				"nothing unloaded from it yet, reuses its own)", ErrInvalidLoad, unit)
		}
	case weighed.Unit != unit || weighed.Amount < 1:
		return fmt.Errorf("%w: the unloaded packs' weight in the line's unit, %s", ErrInvalidLoad, unit)
	case !whole && weighed.Amount >= weight:
		return fmt.Errorf("%w: %d %s weighed of the line's %d %s live leaves nothing for the %d packs that stay: unload the whole line, or weigh again",
			ErrInvalidLoad, weighed.Amount, unit, weight, unit, live-packs)
	case whole && weighed.Amount != weight:
		g, ok1 := toGrams(weighed)
		lg, ok2 := toGrams(kernel.Quantity{Unit: unit, Amount: weight})
		if !ok1 || !ok2 || tol.BasisPoints < 0 || tol.BasisPoints > MaxToleranceBP || tol.FloorKg < 0 || tol.Version < 0 {
			return fmt.Errorf("%w: line %d is weighed in %s, which PHY does not convert", ErrInvalidLoad, lineNo, unit)
		}
		tolerance := tol.grams(lg)
		diff := g - lg
		w = UnloadWeighing{ExpectedGrams: lg, WeighedGrams: g, ToleranceGrams: tolerance, ToleranceBP: tol.BasisPoints, FloorKg: tol.FloorKg,
			SettingsVersion: tol.Version, Estimated: line.Basis == BasisApportioned, Variance: diff > tolerance || -diff > tolerance}
	}
	n := len(x.state.Reversals)
	if err := x.unload(lineNo, packs, reason, evidence, lot, by, at); err != nil {
		return err
	}
	if weighed != (kernel.Quantity{}) && len(x.state.Reversals) == n+1 {
		r := &x.state.Reversals[n]
		r.Weighed, r.Weighing = weighed, w
		if !whole {
			r.GrossWeight.Amount = weighed.Amount
		}
	}
	return nil
}

// AcceptUnloadWeighing accepts, with a reason, the weighing discrepancy of the whole of a line unloaded from the ULD
// (reversal no), while the ULD is being built.
func (x *LoadExecution) AcceptUnloadWeighing(no int, reason, by string, at time.Time) error {
	if err := x.buildingUp(); err != nil && !x.HandedOver() { // packs taken back from a ULD the airline holds (V2.125)
		return err
	}
	switch {
	case no < 1 || no > len(x.state.Reversals) || !x.state.Reversals[no-1].Weighing.Open():
		return fmt.Errorf("%w: reversal %d is no weighing discrepancy open", ErrInvalidBuildUp, no)
	case !text(reason):
		return fmt.Errorf("%w: an acceptance gives its reason (500 characters)", ErrInvalidBuildUp)
	}
	if err := x.changeable(by, at); err != nil {
		return err
	}
	w := &x.state.Reversals[no-1].Weighing
	w.AcceptedBy, w.AcceptedAt, w.AcceptReason = by, at.UTC(), reason
	if no <= x.stored[1] {
		x.acceptedUnloads = append(x.acceptedUnloads, no-1)
	}
	x.record(eventUnloadWeighingAccepted, at, "", "", no, "")
	return nil
}

// CompletedULD is a completed ULD as the master air waybill takes it (V2.130; 验收标准 八.6, 八.6c 1, 八.6e): its number
// and owner, its tare and nets, the gross weighed with them and the cargo weight in force (EffectiveWeight: the
// airline's re-weighing once made), its chargeable weight on that weighing by the completion's formula (the weighed
// gross less the deducted tare and the nets, 八.6e 3), whether that weighing covers its content (no pack came off after
// it, and no re-weighing's variance is open, 八.6e 1), its live pieces of every house, and when it was handed over (zero
// before).
type CompletedULD struct {
	Number       string
	Owner        string
	TareKg       int64
	NetsKg       int64
	GrossKg      int64
	CargoKg      int64
	ChargeableKg int64
	WeightCovers bool
	Pieces       int64
	CompletionNo int
	ReweighingNo int
	HandedOverAt time.Time
}

// CompletedULD is the ULD's facts for the master once its build-up is completed (八.6e 2: not waiting for its hand-over);
// false while it is being built, reopened or reworked.
func (x *LoadExecution) CompletedULD() (CompletedULD, bool) {
	b := x.state.BuildUp
	w, covers := x.EffectiveWeight()
	if x.state.Kind != ExecutionBuildUp || w.CompletionNo < 1 {
		return CompletedULD{}, false
	}
	done, _ := b.Completed()
	var u BuildUpULD
	if done.ULDNo >= 1 && done.ULDNo <= len(b.ULDs) {
		u = b.ULDs[done.ULDNo-1]
	}
	nets := u.NetsKg // as the completion deducts them: 0 when the tare includes them, the straps being the cargo's
	if u.TareIncludesNets {
		nets = 0
	}
	out := CompletedULD{Number: u.Number, Owner: u.Owner, TareKg: u.TareKg, NetsKg: nets, GrossKg: w.GrossKg, CargoKg: w.CargoKg,
		ChargeableKg: max(w.GrossKg-done.DeductedTareKg-nets, 0), WeightCovers: covers && !x.ReweighingOpen(), CompletionNo: done.No,
		ReweighingNo: w.ReweighingNo}
	if h, ok := b.HandedOver(); ok {
		out.HandedOverAt = h.At
	}
	for _, line := range x.state.Lines {
		live, _, _ := x.lineLive(line.No)
		out.Pieces += live
	}
	return out, true
}
