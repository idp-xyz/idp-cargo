package api

import (
	"context"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// The booking's load plan (V2.123, stage 5; the owner's decisions of 2026-12-03, 验收标准 八.3 and 八.3a): per booking of
// a CLOSED air consolidation, the forwarder confirms that every piece of the booking's houses is placed, on a completed
// ULD of the booking or loose, and that the booking's cargo, on the cargo-weight basis (a ULD's weighed cargo weight,
// the loose lines' weight), is within the weight it confirms and its ULDs within the types and numbers it confirms.
// Pieces and volume are hints only. A confirmation records what it confirmed on; it holds while that is unchanged, and
// the deliveries of V2.124 require one that holds.
const (
	ActionConfirmLoadPlan = "ConfirmLoadPlan"
	ActionHandOverULD     = "HandOverULD" // a completed ULD handed to the airline (V2.124)
)

// HandOverULD hands a completed ULD to the airline whole (V2.124), with the airline terminal's receipt as evidence:
// once per completion, while the consolidation is CLOSED, and only while its booking's load plan is confirmed as it
// stands (refused: ErrRejected, PHY_LOAD_PLAN_NOT_CONFIRMED). From then on its packs are tendered. The receipt's item is
// the load unit.
type HandOverULD struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ExecutionID      string
	ExpectedRevision int64
	Evidence         Evidence
	OccurredAt       time.Time
}

// LoadPlanSource answers what PHY reads of BOOK and FUL for a booking's load plan; PHY may depend on neither, and the
// composition root answers it. PHY asks it before its own transaction.
type LoadPlanSource interface {
	// ResolveBookingCapacity answers the booking among the consolidation's bookings with capacity in force (not in
	// force: InForce false), with which those are, and its capacity version's lines.
	ResolveBookingCapacity(ctx context.Context, q ResolveBookingCapacity) (BookingCapacity, error)
	// ResolveHouseLinks answers the shipments' current links to a booking's capacity for the consolidation; a shipment
	// with none, or whose current link is for another consolidation, is left out.
	ResolveHouseLinks(ctx context.Context, q ResolveHouseLinks) ([]HouseLink, error)
}

type ResolveBookingCapacity struct {
	TenantID        string
	ConsolidationID string
	BookingID       string
}

// BookingCapacity is a booking's capacity in force for a consolidation: whether it is in force, which of the
// consolidation's bookings are, its version and lines.
type BookingCapacity struct {
	BookingID       string
	InForce         bool
	InForceIDs      []string
	CapacityVersion int
	Lines           []BookingCapacityLine
}

// BookingCapacityLine is a line of the capacity: its gross weight (the line's cargo-weight allowance; zero: not
// stated), pieces (0: not stated), volume (zero: not stated) and ULDs.
type BookingCapacityLine struct {
	Line   int
	Weight kernel.Quantity
	Pieces int64
	Volume kernel.Quantity
	ULDs   []BookingULD
}

// BookingULD is a number of ULDs of a type a line confirms, with the deck and the per-ULD limits in kilograms (0: none).
type BookingULD struct {
	Type       string
	Count      int64
	Deck       string
	MaxGrossKg int64
	MaxCargoKg int64
}

type ResolveHouseLinks struct {
	TenantID        string
	ConsolidationID string
	ShipmentIDs     []string
}

// HouseLink is a shipment's current link to a booking's capacity line in FUL.
type HouseLink struct {
	ShipmentID      string
	BookingID       string
	CapacityVersion int // the booking's capacity version the link was made under
	Line            int
	LinkNo          int
}

// AssignULD assigns a planned ULD, built or not, to a line of its booking's capacity version in force (V2.123; the owner's
// 八.3c: after the airline changes the booking, a ULD planned under the earlier version is assigned explicitly). The line
// must confirm the ULD's type. The receipt's item is the assignment's number.
type AssignULD struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ConsolidationID  string
	ExpectedRevision int64
	UnitNo           int
	BookingID        string
	CapacityLine     int
	OccurredAt       time.Time
}

// ConfirmBookingLoadPlan confirms a booking's load plan; refused (ErrRejected, PHY_LOAD_PLAN_BLOCKED) with every reason
// that blocks it. The receipt's item is the confirmation's number.
type ConfirmBookingLoadPlan struct {
	CommandID       string
	TenantID        string
	ActorID         string
	ConsolidationID string
	BookingID       string
	OccurredAt      time.Time
}

// GetBookingLoadPlan asks for a booking's load plan as it stands, with its latest confirmation.
type GetBookingLoadPlan struct {
	TenantID        string
	ConsolidationID string
	BookingID       string
}

// BookingLoadPlan is a booking's load plan as it stands: its ULDs and houses, the occupancy in grams (ULDs + loose +
// pending; Estimated when a part of it is not a weighing) against the allowance, the ULDs by type, the pieces and volume
// against what the booking states (0: not stated); Blocks keep it from being confirmed (red), Hints deserve attention
// (amber). Latest is its latest confirmation (none: nil) and Holds whether that still holds.
type BookingLoadPlan struct {
	ConsolidationID string
	BookingID       string
	CapacityVersion int
	AllowanceGrams  int64
	ULDGrams        int64
	LooseGrams      int64
	PendingGrams    int64
	OccupancyGrams  int64
	Estimated       bool
	ULDs            []LoadPlanULD
	Houses          []LoadPlanHouse
	Lines           []LoadPlanLine
	ULDTypes        []ULDTypeUse
	Pieces          int64
	BookedPieces    int64
	VolumeCm3       int64
	BookedVolumeCm3 int64
	Blocks          []string
	Hints           []string
	Basis           string
	Confirmable     bool
	Latest          *LoadPlanConfirmation `json:",omitempty"`
	Holds           bool
}

type LoadPlanULD struct {
	ExecutionID  string
	UnitNo       int
	Type         string
	Line         int
	CompletionNo int
	ReweighingNo int // the airline's re-weighing counted (0: the completion's weighing; V2.125)
	GrossKg      int64
	CargoGrams   int64
	LinesGrams   int64
	Estimated    bool
	Packs        int64
}

type LoadPlanHouse struct {
	ShipmentID     string
	EntryNo        int
	LinkNo         int
	Line           int
	PlannedPacks   int64
	ULDPacks       int64
	LoosePacks     int64
	ElsewherePacks int64 // on another booking's ULD
	PendingPacks   int64
	LooseGrams     int64
	PendingGrams   int64
}

// LoadPlanLine is a capacity line's load: its allowance, its ULDs' cargo, its houses' loose and pending weight, its
// ULDs by type, its pieces and volume against what it states (0: not stated).
type LoadPlanLine struct {
	Line            int
	AllowanceGrams  int64
	ULDGrams        int64
	LooseGrams      int64
	PendingGrams    int64
	ULDTypes        []ULDTypeUse
	Pieces          int64
	BookedPieces    int64
	VolumeCm3       int64
	BookedVolumeCm3 int64
}

type ULDTypeUse struct {
	Type   string
	Booked int64
	Used   int64
}

// LoadPlanConfirmation is a confirmed load plan and what it confirmed on.
type LoadPlanConfirmation struct {
	No              int
	CapacityVersion int
	AllowanceGrams  int64
	ULDGrams        int64
	LooseGrams      int64
	Pieces          int64
	Basis           string
	Lines           []ConfirmedLine
	ULDs            []ConfirmedULD
	Houses          []ConfirmedHouse
	By              string
	At              time.Time
	EnteredAt       time.Time
}

type ConfirmedLine struct {
	Line           int
	AllowanceGrams int64
	ULDGrams       int64
	LooseGrams     int64
}

type ConfirmedULD struct {
	ExecutionID  string
	Line         int
	CompletionNo int
	ReweighingNo int `json:",omitempty"` // (V2.125)
	CargoKg      int64
}

type ConfirmedHouse struct {
	ShipmentID   string
	EntryNo      int
	LinkNo       int
	Line         int
	PlannedPacks int64
	ULDPacks     int64
	LoosePacks   int64
	LooseGrams   int64
}

// LoadPlans is PHY's entry point for the bookings' load plans (V2.123).
type LoadPlans interface {
	ConfirmBookingLoadPlan(ctx context.Context, cmd ConfirmBookingLoadPlan) (Receipt, error)
	GetBookingLoadPlan(ctx context.Context, q GetBookingLoadPlan) (BookingLoadPlan, error)
	AssignULD(ctx context.Context, cmd AssignULD) (Receipt, error)
	HandOverULD(ctx context.Context, cmd HandOverULD) (Receipt, error)
}
