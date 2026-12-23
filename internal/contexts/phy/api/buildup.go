package api

import (
	"context"
	"time"
)

// The build-up of a ULD (V2.122, stage 5): a load execution of kind BUILD_UP, opened with OpenLoadExecution on a
// planned ULD of a CLOSED air consolidation, started and loaded with lots as a stuffing is, and recorded and completed
// by the commands here. Its completion closes it with the ULD tag as evidence (source ULD_TAG, the ULD's number), or is
// refused (ErrRejected, PHY_BUILD_UP_INCOMPLETE) with every reason the ULD stays a draft. A completed ULD not handed
// over is reopened to be reworked (ReopenBuildUp), then weighed and completed again. A completed ULD is handed to the
// airline whole (HandOverULD, V2.124) once its booking's load plan confirmation holds; until then its lines are
// staging, which FUL does not count as tendered, and from then on its packs are tendered and it takes the carrier's
// evidence. A ULD handed over is not reworked.
const (
	EvidenceULDTag = "ULD_TAG"

	ULDOwnerAirline   = "AIRLINE"
	ULDOwnerForwarder = "FORWARDER"
	ULDOwnerOther     = "OTHER"

	ActionRecordBuildUp         = "RecordBuildUp"         // the ULD, its check, its weighings
	ActionAcceptBuildUpWeighing = "AcceptBuildUpWeighing" // a weight discrepancy accepted with a reason
	ActionCompleteBuildUp       = "CompleteBuildUp"
	ActionReopenBuildUp         = "ReopenBuildUp" // a completed ULD reopened to be reworked
	ActionTakeBackULD           = "TakeBackULD"   // a ULD handed over returned whole (V2.125)

	// who re-weighs a ULD the airline holds (V2.125)
	ReweighedByAirline       = "AIRLINE"
	ReweighedByGroundHandler = "GROUND_HANDLER"
)

// RecordBuildUpULD records the ULD a build-up fills: its IATA number (the planned type, 4 or 5 digits, the owner's
// code: PMC12345MU), whose it is (AIRLINE, FORWARDER, OTHER), the tare used (1 to 10,000 kg) and whether it includes
// the nets (then no nets apart), the nets, and the straps and dunnage (each 0 to 2,000 kg; straps and dunnage count as
// cargo weight), and the maximum gross marked on the ULD (0: none; a rated basis for the completion). It may be
// recorded again until the ULD completes; the latest is in force. The receipt's item is the record's number.
type RecordBuildUpULD struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ExecutionID      string
	ExpectedRevision int64
	ULDNumber        string
	Owner            string
	TareKg           int64
	TareIncludesNets bool
	NetsKg           int64
	StrapsKg         int64
	MarkedMaxGrossKg int64
	OccurredAt       time.Time
}

// RecordServiceabilityCheck records the check of the ULD's damage before use: passed or failed (with what failed), and
// its evidence. The receipt's item is the check's number.
type RecordServiceabilityCheck struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ExecutionID      string
	ExpectedRevision int64
	Passed           bool
	Note             string
	Evidence         Evidence
	OccurredAt       time.Time
}

// WeighBuildUp records a weighing of the built ULD: its gross (1 to 100,000 kg), the scale and the weighbridge ticket.
// The expected gross is the live lots' weight, the tare, the nets and the straps and dunnage; a difference beyond the
// greater of PHY's settings phy.P3 (of the expected gross) and phy.P4 (kilograms) in force is a weight discrepancy. The
// receipt's item is the weighing's number.
type WeighBuildUp struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ExecutionID      string
	ExpectedRevision int64
	GrossKg          int64
	Scale            string
	Ticket           Evidence
	OccurredAt       time.Time
}

// AcceptBuildUpWeighing accepts the latest weighing's weight discrepancy with a reason.
type AcceptBuildUpWeighing struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ExecutionID      string
	ExpectedRevision int64
	WeighingNo       int
	Reason           string
	OccurredAt       time.Time
}

// CompleteBuildUp completes a build-up: the contour check's result and the contour checked, whether the position
// waits for the airline's confirmation, a security seal or tamper label (optional), the ULD tag's destination (an IATA
// airport) and the tag's evidence. It checks the ULD itself (the booking's whole allowance is the booking's load plan's).
// Refused, with every reason, when the weighed gross is above the lowest total-gross limit that applies (every deck's
// while the position waits), the cargo above the booking's per-ULD cargo limit, the contour check failed, no rated
// maximum gross is known, the serviceability check is not made or failed, the latest weighing is stale or an unaccepted
// discrepancy, nothing is on the ULD, a lot on it is not cleared by screening, or it is on hold.
type CompleteBuildUp struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ExecutionID      string
	ExpectedRevision int64
	ContourPassed    bool
	Contour          string
	PositionPending  bool
	SecuritySeal     string
	TagDestination   string
	Tag              Evidence
	// CargoAircraftOnly states the ULD flies on a cargo aircraft, as the airline confirmed: it may then carry dangerous
	// goods for cargo aircraft only (V2.175).
	CargoAircraftOnly bool
	OccurredAt        time.Time
}

// AcceptUnloadWeighing accepts, with a reason, the weighing discrepancy of the whole of a line unloaded from a ULD
// (its reversal's number): the packs weighed beyond PHY's tolerance from the weight their line carried. The ULD does not
// complete while one is open. The receipt's item is the reversal.
type AcceptUnloadWeighing struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ExecutionID      string
	ExpectedRevision int64
	ReversalNo       int
	Reason           string
	OccurredAt       time.Time
}

// ReopenBuildUp reopens a completed ULD that is not handed over, to rework it (改装): it is LOADING again, loaded and
// unloaded (weighed) as before, then weighed and completed again; its completion and the ULD tag stay as history. The
// consolidation is CLOSED; the reason is required (500 characters). The receipt's item is the completion reopened.
type ReopenBuildUp struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ExecutionID      string
	ExpectedRevision int64
	Reason           string
	OccurredAt       time.Time
}

// TakeBackULD records a ULD handed over and returned to the forwarder whole (V2.125; 验收标准 八.5 整板取回), with the
// terminal's return receipt and a reason, while its consolidation is CLOSED: the ULD is reopened, no longer tendered
// and takes no carrier's evidence; it is weighed and completed again before it is handed over again. Packs come off it
// as taken back (RecordCargoUnloaded, OFFLOADED_BY_FORWARDER, weighed). The receipt's item is the completion whose
// hand-over it ends.
type TakeBackULD struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ExecutionID      string
	ExpectedRevision int64
	Reason           string
	Evidence         Evidence
	OccurredAt       time.Time
}

// RecordULDReweighing records the re-weighing of a ULD the airline holds (handed over, not taken back) by the airline
// or its ground handler (WeighedBy), with their evidence (V2.125; 验收标准 八.5 复磅), with or without packs taken back
// from it: its cargo weight (the gross less the tare and nets as at the completion) becomes the ULD's effective weight,
// compared with the cargo expected within PHY's tolerance; beyond it a variance to accept. The receipt's item is the
// re-weighing's number.
type RecordULDReweighing struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ExecutionID      string
	ExpectedRevision int64
	GrossKg          int64
	WeighedBy        string
	Evidence         Evidence
	OccurredAt       time.Time
}

// AcceptULDReweighing accepts a re-weighing's variance with a reason (phy:AcceptBuildUpWeighing).
type AcceptULDReweighing struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ExecutionID      string
	ExpectedRevision int64
	ReweighingNo     int
	Reason           string
	OccurredAt       time.Time
}

// BuildUpCommands is PHY's command entry point for build-ups (V2.122).
type BuildUpCommands interface {
	RecordBuildUpULD(ctx context.Context, cmd RecordBuildUpULD) (Receipt, error)
	RecordServiceabilityCheck(ctx context.Context, cmd RecordServiceabilityCheck) (Receipt, error)
	WeighBuildUp(ctx context.Context, cmd WeighBuildUp) (Receipt, error)
	AcceptBuildUpWeighing(ctx context.Context, cmd AcceptBuildUpWeighing) (Receipt, error)
	CompleteBuildUp(ctx context.Context, cmd CompleteBuildUp) (Receipt, error)
	ReopenBuildUp(ctx context.Context, cmd ReopenBuildUp) (Receipt, error)
	AcceptUnloadWeighing(ctx context.Context, cmd AcceptUnloadWeighing) (Receipt, error)
	TakeBackULD(ctx context.Context, cmd TakeBackULD) (Receipt, error)                 // (V2.125)
	RecordULDReweighing(ctx context.Context, cmd RecordULDReweighing) (Receipt, error) // (V2.125)
	AcceptULDReweighing(ctx context.Context, cmd AcceptULDReweighing) (Receipt, error) // (V2.125)
}

// BuildUp is a build-up's own records on its load execution: Completion is the completion in force (none while the
// ULD is being built or reworked); Completions are all of them in order, and Reopens the completions reopened.
type BuildUp struct {
	ULDs        []BuildUpULD
	Checks      []ServiceabilityCheck
	Weighings   []BuildUpWeighing
	Completion  *BuildUpCompletion `json:",omitempty"`
	Completions []BuildUpCompletion
	Reopens     []BuildUpReopen
	HandOvers   []ULDHandOver
	TakeBacks   []ULDTakeBack   // (V2.125)
	Reweighings []ULDReweighing // (V2.125)
	// Effective is the ULD's effective weighing while it is completed (V2.125): its latest re-weighing, else its
	// completion's, and whether it covers the ULD's content (packs taken back after it: no, until it is re-weighed);
	// EstimatedCargoGrams is that weighing's cargo less what came off since.
	Effective *ULDEffectiveWeight `json:",omitempty"`
}

// ULDTakeBack is a ULD returned to the forwarder whole (V2.125): the completion whose hand-over it ended, why, the
// terminal's receipt, who and when.
type ULDTakeBack struct {
	CompletionNo int
	Reason       string
	Evidence     Evidence
	By           string
	At           time.Time
	EnteredAt    time.Time
}

// ULDReweighing is the airline's re-weighing of a ULD it holds (V2.125).
type ULDReweighing struct {
	No              int
	CompletionNo    int
	WeighedBy       string
	Evidence        Evidence
	GrossKg         int64
	TareKg          int64
	NetsKg          int64
	CargoKg         int64
	ExpectedGrams   int64
	ToleranceGrams  int64
	Variance        bool
	SettingsVersion int
	By              string
	At              time.Time
	EnteredAt       time.Time
	AcceptedBy      string
	AcceptedAt      time.Time `json:",omitzero"`
	AcceptReason    string
}

// ULDEffectiveWeight is a completed ULD's effective weighing (V2.125).
type ULDEffectiveWeight struct {
	CompletionNo        int
	ReweighingNo        int // 0: the completion's own weighing
	GrossKg             int64
	CargoKg             int64
	Covers              bool
	EstimatedCargoGrams int64
}

// ULDHandOver is a completion handed to the airline (V2.124): the completion, the terminal's receipt, who and when.
type ULDHandOver struct {
	CompletionNo int
	Evidence     Evidence
	By           string
	At           time.Time
	EnteredAt    time.Time
}

// BuildUpReopen is a completion reopened to rework the ULD: the completion's number, why, who and when, and the ULD tag
// that had closed the build-up and who closed it.
type BuildUpReopen struct {
	No        int
	Reason    string
	By        string
	At        time.Time
	EnteredAt time.Time
	Tag       Evidence
	ClosedBy  string
	ClosedAt  time.Time
}

type BuildUpULD struct {
	No               int
	ULDNumber        string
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

type ServiceabilityCheck struct {
	No        int
	ULDNo     int // the ULD record it was made on
	Passed    bool
	Note      string
	Evidence  Evidence
	By        string
	At        time.Time
	EnteredAt time.Time
}

// BuildUpWeighing is a weighing; Variance is a weight discrepancy, Estimated that a lot split over ULDs had its weight
// here apportioned by pieces; the tolerance comes from PHY's settings version given.
type BuildUpWeighing struct {
	No              int
	GrossKg         int64
	Scale           string
	Ticket          Evidence
	ExpectedKg      int64
	ToleranceKg     int64
	Estimated       bool
	Variance        bool
	SettingsVersion int
	By              string
	At              time.Time
	EnteredAt       time.Time
	AcceptedBy      string
	AcceptedAt      time.Time
	AcceptReason    string
}

// BuildUpCompletion is a completed ULD: the weighed gross, the cargo weight (gross less tare and nets), the chargeable
// weight (gross less the tare deducted and the nets; a forwarder's ULD deducts at most the reference data's tare
// allowance, or its actual tare marked AllowanceUnverified), the lowest total-gross limit and its source (MARKED,
// AIRLINE, BOOKING, REFERENCE), the contour check, the position, the seal and the tag's destination.
type BuildUpCompletion struct {
	No                  int
	CargoAircraftOnly   bool // the completion states the ULD flies on a cargo aircraft (V2.175)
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
