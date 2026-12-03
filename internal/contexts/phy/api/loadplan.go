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
const ActionConfirmLoadPlan = "ConfirmLoadPlan"

// LoadPlanSource answers what PHY reads of BOOK and FUL for a booking's load plan; PHY may depend on neither, and the
// composition root answers it. PHY asks it before its own transaction.
type LoadPlanSource interface {
	// ResolveBookingCapacity answers the booking among the consolidation's bookings with capacity in force (not in
	// force: InForce false), with how many those are.
	ResolveBookingCapacity(ctx context.Context, q ResolveBookingCapacity) (BookingCapacity, error)
	// ResolveHouseLinks answers the shipments' current links to a booking's capacity; a shipment with none is left out.
	ResolveHouseLinks(ctx context.Context, q ResolveHouseLinks) ([]HouseLink, error)
}

type ResolveBookingCapacity struct {
	TenantID        string
	ConsolidationID string
	BookingID       string
}

// BookingCapacity is a booking's capacity in force: its version, its capacity lines' gross weights (the cargo-weight
// allowance), pieces (0: not stated) and volumes, and its ULDs by IATA type.
type BookingCapacity struct {
	BookingID       string
	InForce         bool
	Bookings        int
	CapacityVersion int
	Weights         []kernel.Quantity
	Pieces          int64
	Volumes         []kernel.Quantity
	ULDs            map[string]int64
}

type ResolveHouseLinks struct {
	TenantID    string
	ShipmentIDs []string
}

// HouseLink is a shipment's current link to a booking's capacity line in FUL.
type HouseLink struct {
	ShipmentID string
	BookingID  string
	Line       int
	LinkNo     int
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
	CompletionNo int
	CargoGrams   int64
	LinesGrams   int64
	Estimated    bool
	Packs        int64
}

type LoadPlanHouse struct {
	ShipmentID   string
	EntryNo      int
	LinkNo       int
	PlannedPacks int64
	ULDPacks     int64
	LoosePacks   int64
	PendingPacks int64
	LooseGrams   int64
	PendingGrams int64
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
	ULDs            []ConfirmedULD
	Houses          []ConfirmedHouse
	By              string
	At              time.Time
	EnteredAt       time.Time
}

type ConfirmedULD struct {
	ExecutionID  string
	CompletionNo int
	CargoKg      int64
}

type ConfirmedHouse struct {
	ShipmentID   string
	EntryNo      int
	LinkNo       int
	PlannedPacks int64
	ULDPacks     int64
	LoosePacks   int64
	LooseGrams   int64
}

// LoadPlans is PHY's entry point for the bookings' load plans (V2.123).
type LoadPlans interface {
	ConfirmBookingLoadPlan(ctx context.Context, cmd ConfirmBookingLoadPlan) (Receipt, error)
	GetBookingLoadPlan(ctx context.Context, q GetBookingLoadPlan) (BookingLoadPlan, error)
}
