package api

import (
	"context"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// The build-up of a ULD (V2.122, stage 5): a load execution of kind BUILD_UP, opened with OpenLoadExecution on a
// planned ULD of a CLOSED air consolidation, started and loaded with lots as a stuffing is, and recorded and completed
// by the commands here. Its completion closes it with the ULD tag as evidence (source ULD_TAG, the ULD's number), or is
// refused (ErrRejected, PHY_BUILD_UP_INCOMPLETE) with every reason the ULD stays a draft. Until whole ULDs are handed
// to the airline (V2.123) a build-up's lines are staging: the physical load evidence shows it as BUILD_UP, which FUL
// does not count as tendered.
const (
	EvidenceULDTag = "ULD_TAG"

	ULDOwnerAirline   = "AIRLINE"
	ULDOwnerForwarder = "FORWARDER"
	ULDOwnerOther     = "OTHER"

	ActionRecordBuildUp         = "RecordBuildUp"         // the ULD, its check, its weighings
	ActionAcceptBuildUpWeighing = "AcceptBuildUpWeighing" // a weight discrepancy accepted with a reason
	ActionCompleteBuildUp       = "CompleteBuildUp"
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
// airport) and the tag's evidence. Refused, with every reason, when the weighed gross is above the lowest total-gross
// limit that applies, the cargo above the booking's per-ULD cargo limit, the booking's whole allowance exceeded, the
// contour check failed, no rated maximum gross is known, the serviceability check is not made or failed, the latest
// weighing is stale or an unaccepted discrepancy, a lot on it is not cleared by screening, or it is on hold.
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
	OccurredAt       time.Time
}

// BuildUpCommands is PHY's command entry point for build-ups (V2.122).
type BuildUpCommands interface {
	RecordBuildUpULD(ctx context.Context, cmd RecordBuildUpULD) (Receipt, error)
	RecordServiceabilityCheck(ctx context.Context, cmd RecordServiceabilityCheck) (Receipt, error)
	WeighBuildUp(ctx context.Context, cmd WeighBuildUp) (Receipt, error)
	AcceptBuildUpWeighing(ctx context.Context, cmd AcceptBuildUpWeighing) (Receipt, error)
	CompleteBuildUp(ctx context.Context, cmd CompleteBuildUp) (Receipt, error)
}

// BuildUp is a build-up's own records on its load execution.
type BuildUp struct {
	ULDs       []BuildUpULD
	Checks     []ServiceabilityCheck
	Weighings  []BuildUpWeighing
	Completion *BuildUpCompletion `json:",omitempty"`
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

// ResolveBookingAllowance asks for the allowance of a booking a ULD of the consolidation was planned against.
type ResolveBookingAllowance struct {
	TenantID        string
	ConsolidationID string
	BookingID       string
}

// BookingAllowance answers it: whether the booking is in force for the consolidation, the gross weights of its
// capacity lines in force (its whole cargo allowance; none stated: none), and how many bookings the consolidation has
// in force (the loose cargo still planned counts against the booking when it is the only one).
type BookingAllowance struct {
	InForce   bool
	Allowance []kernel.Quantity
	Bookings  int
}
