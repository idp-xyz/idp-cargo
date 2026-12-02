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
	No              int
	LinesSeen       int
	ReversalsSeen   int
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
// with its source. It names what it read: the ULD record, the check and the weighing, the booking with its allowance in
// grams (AllowanceGrams -1: none stated), the cargo of the booking's other completed ULDs and the loose cargo counted.
type BuildUpCompletion struct {
	ULDNo               int
	CheckNo             int
	WeighingNo          int
	BookingID           string
	AllowanceGrams      int64
	OthersCargoKg       int64
	LooseKg             int64
	ContourPassed       bool
	Contour             string
	PositionPending     bool
	SecuritySeal        string
	TagDestination      string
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

// BuildUp is a build-up's own records.
type BuildUp struct {
	ULDs       []BuildUpULD
	Checks     []ServiceabilityCheck
	Weighings  []BuildUpWeighing
	Completion *BuildUpCompletion
}

func (b BuildUp) clone() BuildUp {
	out := BuildUp{ULDs: append([]BuildUpULD(nil), b.ULDs...), Checks: append([]ServiceabilityCheck(nil), b.Checks...),
		Weighings: append([]BuildUpWeighing(nil), b.Weighings...)}
	if b.Completion != nil {
		c := *b.Completion
		out.Completion = &c
	}
	return out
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
	if !evidence.valid(at) || note != "" && !text(note) || !passed && note == "" {
		return 0, fmt.Errorf("%w: a check's evidence, and what failed when it failed (500 characters)", ErrInvalidBuildUp)
	}
	if err := x.changeable(by, at); err != nil {
		return 0, err
	}
	evidence.OccurredAt = evidence.OccurredAt.UTC()
	s := ServiceabilityCheck{No: len(x.state.BuildUp.Checks) + 1, Passed: passed, Note: note, Evidence: evidence, By: by, At: at.UTC()}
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

// BuildUpLot is what a build-up needs of a lot on it: the packs received (to tell a lot split over ULDs) and whether
// its latest screening cleared it (PASSED or NOT_REQUIRED).
type BuildUpLot struct {
	Received int64
	Cleared  bool
}

// BuildUpLotOf is a lot's facts for a build-up.
func BuildUpLotOf(l *CargoLot) BuildUpLot {
	s := l.Screened()
	return BuildUpLot{Received: l.Received(), Cleared: s == ScreeningPassed || s == ScreeningNotRequired}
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
	if grossKg < 1 || grossKg > 100_000 || !text(scale) || len(scale) > 64 || !ticket.valid(at) || tol.BasisPoints < 0 || tol.BasisPoints > MaxToleranceBP ||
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
	tolerance := max(expected/MaxToleranceBP*tol.BasisPoints+expected%MaxToleranceBP*tol.BasisPoints/MaxToleranceBP, scaled(tol.FloorKg, 1000))
	diff := scaled(grossKg, 1000) - expected
	if diff < 0 {
		diff = -diff
	}
	ticket.OccurredAt = ticket.OccurredAt.UTC()
	w := BuildUpWeighing{No: len(x.state.BuildUp.Weighings) + 1, LinesSeen: len(x.state.Lines), ReversalsSeen: len(x.state.Reversals), ULDNo: u.No, GrossKg: grossKg, Scale: scale, Ticket: ticket, ExpectedKg: (expected + 999) / 1000,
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

// BookingUse is what a completion reads of the booking the ULD was planned against (none: not read): whether it is in
// force, its whole cargo allowance (the gross weights of its capacity lines in force; none stated: not checked), and
// what else uses it: the cargo of its ULDs already completed and the loose cargo still planned (the live houses'
// planned weight not built on a ULD), which counts only when the booking is the consolidation's one booking in force
// (with several, which booking loose cargo flies on is known when it is delivered, V2.123).
type BookingUse struct {
	InForce       bool
	Allowance     []kernel.Quantity
	OthersCargoKg int64
	LooseKg       int64
}

// CompletionInput is what a completion states: the contour check's result and the contour checked, whether the position
// waits for the airline's confirmation, a security seal or tamper label (empty: none), the ULD tag's destination (an
// IATA airport) and the tag's evidence.
type CompletionInput struct {
	ContourPassed   bool
	Contour         string
	PositionPending bool
	SecuritySeal    string
	TagDestination  string
	Tag             Evidence
}

// applies says whether a figure of scope applies to a ULD on deck ("": the position waits; every deck applies).
func applies(scope, deck string) bool {
	return scope == "ANY" || scope == deck || deck == "" && (scope == DeckMain || scope == DeckLower)
}

// limits are a planned ULD's limits for a completion: the lowest total-gross limit that applies and its source, whether
// a rated maximum gross is known (marked on the ULD, or the airline's verified data), the lowest cargo limit (0: none),
// and the tare allowance the reference data gives (0: none).
func limits(plan *ULDPlan, u BuildUpULD) (grossKg int64, source string, rated bool, cargoKg, allowanceKg int64) {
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
		switch {
		case f.Figure == "MAX_GROSS_KG" && applies(f.Scope, plan.Deck) && (f.Source != ULDSourceReference || f.Verified):
			lower(f.Value, f.Source)
			rated = rated || f.Source == ULDSourceAirline
		case f.Figure == FigureMaxCargoKg && f.Source == ULDSourceBooking && applies(f.Scope, plan.Deck):
			if cargoKg == 0 || f.Value < cargoKg {
				cargoKg = f.Value
			}
		case f.Figure == "TARE_ALLOWANCE_KG" && f.Source == ULDSourceReference && f.Scope == "ANY":
			allowanceKg = f.Value
		}
	}
	return grossKg, source, rated, cargoKg, allowanceKg
}

// CompleteBuildUp completes the build-up, closing it, when every check passes; else it is refused with every reason
// (ErrBuildUpIncomplete) and stays a draft. The consolidation c is CLOSED; booking is what uses the booking's allowance;
// lots are the lots on the ULD, each cleared by screening before the ULD completes.
func (x *LoadExecution) CompleteBuildUp(c *Consolidation, in CompletionInput, booking BookingUse, lots map[CargoLotID]BuildUpLot, by string,
	at time.Time) error {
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
	if s, ok := b.Check(); !ok {
		why = append(why, "the serviceability check is not made")
	} else if !s.Passed {
		why = append(why, "the serviceability check failed: "+s.Note)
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
		limitKg, source, rated, cargoLimitKg, allowanceKg := limits(plan, u)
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
		if plan.BookingID != "" && !booking.InForce {
			why = append(why, fmt.Sprintf("booking %s, which the ULD was planned against, is not in force", plan.BookingID))
		}
		allowance, stated, ok := grams(booking.Allowance)
		if plan.BookingID != "" && booking.InForce && !ok {
			why = append(why, fmt.Sprintf("booking %s's allowance is in a unit PHY does not convert", plan.BookingID))
		} else if stated && scaled(booking.OthersCargoKg+cargo+booking.LooseKg, 1000) > allowance {
			why = append(why, fmt.Sprintf("booking %s's cargo allowance of %s: %d kg on the ULDs completed, %d kg on this one and %d kg loose",
				plan.BookingID, kgText(allowance), booking.OthersCargoKg, cargo, booking.LooseKg))
		}
		deducted, unverified := u.TareKg, false
		if u.Owner == ULDOwnerForwarder {
			if allowanceKg > 0 {
				deducted = min(deducted, allowanceKg)
			} else {
				unverified = true
			}
		}
		if !stated || plan.BookingID == "" {
			allowance = -1
		}
		s, _ := b.Check()
		done = BuildUpCompletion{ULDNo: u.No, CheckNo: s.No, WeighingNo: w.No, BookingID: plan.BookingID, AllowanceGrams: allowance,
			OthersCargoKg: booking.OthersCargoKg, LooseKg: booking.LooseKg, ContourPassed: in.ContourPassed, Contour: in.Contour, PositionPending: in.PositionPending, SecuritySeal: in.SecuritySeal,
			TagDestination: in.TagDestination, GrossKg: w.GrossKg, CargoKg: cargo, ChargeableKg: w.GrossKg - deducted - nets, DeductedTareKg: deducted,
			AllowanceUnverified: unverified, LimitKg: limitKg, LimitSource: source, By: by, At: at.UTC()}
	}
	if len(why) > 0 {
		return fmt.Errorf("%w: %s", ErrBuildUpIncomplete, strings.Join(why, "; "))
	}
	x.state.BuildUp.Completion = &done
	tag := in.Tag
	tag.Source, tag.Reference, tag.OccurredAt = EvidenceULDTag, u.Number, tag.OccurredAt.UTC()
	x.state.State, x.state.ClosedBy, x.state.ClosedAt, x.state.CloseEvidence = ExecutionClosed, by, at.UTC(), tag
	x.record(eventLoadExecutionClosed, at, "", "", 0, "")
	return nil
}

// grams adds up weights; stated is false when there are none, ok false when one is in a unit PHY does not convert.
func grams(qs []kernel.Quantity) (total int64, stated, ok bool) {
	for _, q := range qs {
		g, ok := toGrams(q)
		if !ok {
			return 0, true, false
		}
		total = addCapped(total, g)
	}
	return total, len(qs) > 0, true
}

// kgText is a weight in grams written in kilograms, with its grams when there are any.
func kgText(g int64) string {
	if g%1000 == 0 {
		return fmt.Sprintf("%d kg", g/1000)
	}
	return fmt.Sprintf("%d.%03d kg", g/1000, g%1000)
}

// BuildUpCargoKg is a completed build-up's cargo weight, 0 for any other execution.
func (x *LoadExecution) BuildUpCargoKg() int64 {
	if c := x.state.BuildUp.Completion; x.state.Kind == ExecutionBuildUp && x.state.State == ExecutionClosed && c != nil {
		return c.CargoKg
	}
	return 0
}

// LiveGrams is the weight of the execution's live packs in grams; ok is false when a line is in a unit PHY does not
// convert.
func (x *LoadExecution) LiveGrams() (int64, bool) {
	var grams int64
	for _, l := range x.state.Lines {
		packs, weight, _ := x.lineLive(l.No)
		if packs == 0 {
			continue
		}
		g, ok := toGrams(kernel.Quantity{Unit: l.GrossWeight.Unit, Amount: weight})
		if !ok {
			return 0, false
		}
		grams = addCapped(grams, g)
	}
	return grams, true
}

// LooseKg is the loose cargo still planned: the live houses' planned gross less what is live on the consolidation's
// build-ups (not cancelled), in kilograms rounded up, never below 0; ok is false when a weight is in a unit PHY does not
// convert.
func LooseKg(houses []CargoScope, buildUps []*LoadExecution) (int64, bool) {
	var planned, built int64
	for _, h := range houses {
		g, ok := toGrams(h.GrossWeight)
		if !ok && h.GrossWeight != (kernel.Quantity{}) {
			return 0, false
		}
		planned = addCapped(planned, g)
	}
	for _, x := range buildUps {
		if x.state.Kind != ExecutionBuildUp || x.state.State == ExecutionCancelled {
			continue
		}
		g, ok := x.LiveGrams()
		if !ok {
			return 0, false
		}
		built = addCapped(built, g)
	}
	return (max(planned-built, 0) + 999) / 1000, true
}
