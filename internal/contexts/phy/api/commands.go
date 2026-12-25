// Package api is the published language of PHY (Physical Logistics) for consolidations and their houses:
// consolidation and membership commands, ConsolMembership v1, the physical facts of PHY V0.2 (cargo lots and
// tender load executions) with PhysicalLoadEvidence v1, events and error kinds. It imports only the standard
// library and the kernel.
//
// A consolidation (CargoWise: consol) is a transport organisation that several customers' houses share under
// one master: an export air consolidation under one MAWB, or an export ocean LCL consolidation in the
// forwarder's own container or on a co-loader's bill. Its identity is its own, never a MAWB, MBL, booking or
// co-load bill number. A house is a FUL shipment; PHY holds which consolidation it travels in (the
// membership) and commits first, FUL records the attachment after asking PHY (decision N1-PHY, OD-1).
package api

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// Transport modes of a consolidation.
const (
	ModeAir = "AIR"
	ModeSea = "SEA"
)

// Consolidation kinds of the China export slice (decision N1-PHY, OD-6).
const (
	KindAirConsol    = "AIR_CONSOL"     // houses under one MAWB
	KindSeaLCLOwn    = "SEA_LCL_OWN"    // the forwarder stuffs its own container at a CFS
	KindSeaLCLCoload = "SEA_LCL_COLOAD" // houses are tendered to a co-loader's CFS and travel under its bill
)

// CreateConsolidation opens a consolidation. Origin and Destination are UN/LOCODEs, an alias carriers use,
// or for AIR an IATA airport code; PHY resolves them against the location reference data and freezes the
// UN/LOCODEs, for AIR the IATA airport codes, and the edition (F2). PlannedDeparture lies after OccurredAt and
// HouseCutOff not after PlannedDeparture. The operating legal entity is the forwarder entity that runs the
// consolidation and pays the carrier; in N1 every house belongs to it (OD-10). TenantID and ActorID must come
// from a verified principal; OccurredAt lies within the record window before PHY records the command (T1).
type CreateConsolidation struct {
	CommandID              string
	TenantID               string
	ActorID                string
	ConsolidationID        string
	Mode                   string // ModeAir or ModeSea
	Kind                   string // KindAirConsol for AIR; KindSeaLCLOwn or KindSeaLCLCoload for SEA
	OperatingLegalEntityID string
	Origin                 kernel.LocationCode
	Destination            kernel.LocationCode
	PlannedDeparture       time.Time
	HouseCutOff            time.Time
	OccurredAt             time.Time
}

// AmendConsolidation writes a new version of an OPEN or CLOSED consolidation with a reason: a flight or
// vessel change moves the planned departure and house cut-off of the whole consolidation and its houses
// (CargoWise practice). The route changes only while no house is attached; zero locations keep it.
type AmendConsolidation struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ConsolidationID  string
	ExpectedRevision int64
	Origin           kernel.LocationCode
	Destination      kernel.LocationCode
	PlannedDeparture time.Time
	HouseCutOff      time.Time
	Reason           string
	OccurredAt       time.Time
}

// CloseConsolidation is the house cut-off: it freezes the membership. At least one house must be attached,
// and FUL must re-confirm every house PLANNED at the plan version PHY verified and allocated to this
// consolidation (FUL's attachment); otherwise the house must be refreshed or recorded in FUL first.
//
// With load units planned (PHY V0.3), the houses' planned gross weight and volume are checked against the live
// units' envelope: their default maximum gross less tare, and their capacity. A plan over it, or in a unit PHY does
// not convert, closes only with an OverrunReason (PHY_ENVELOPE_EXCEEDED), which the CLOSED version keeps as its
// reason; a plan within it, or a consolidation without units, takes none.
type CloseConsolidation struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ConsolidationID  string
	ExpectedRevision int64
	OverrunReason    string // only when the plan exceeds the load units' envelope (500 characters)
	OccurredAt       time.Time
}

// ReopenReconciliation takes a RECONCILED consolidation back to CLOSED with a reason (V2.133): the reason is required
// (500 characters) and the business time is not before the consolidation's latest change. It may be asked at any time
// and more than once; the consolidation is then reconciled again with the same checks.
type ReopenReconciliation struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ConsolidationID  string
	ExpectedRevision int64
	Reason           string
	OccurredAt       time.Time
}

// ReopenConsolidation reopens a CLOSED consolidation with a reason (OD-5).
type ReopenConsolidation struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ConsolidationID  string
	ExpectedRevision int64
	Reason           string
	OccurredAt       time.Time
}

// CancelConsolidation cancels an OPEN consolidation without houses, with a reason.
type CancelConsolidation struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ConsolidationID  string
	ExpectedRevision int64
	Reason           string
	OccurredAt       time.Time
}

// Membership reasons (MembershipReason) for detaching or transferring a house.
const (
	ReasonRollover             = "ROLLOVER"
	ReasonFlightOrVesselChange = "FLIGHT_OR_VESSEL_CHANGE"
	ReasonCarrierChange        = "CARRIER_CHANGE"
	ReasonShutOut              = "SHUT_OUT"
	ReasonSpaceShortage        = "SPACE_SHORTAGE"
	ReasonCustomerRequest      = "CUSTOMER_REQUEST"
	ReasonWrongConsol          = "WRONG_CONSOL"
	ReasonShipmentCancelled    = "SHIPMENT_CANCELLED" // set by EndMembershipForCancelledShipment only
	ReasonOther                = "OTHER"              // needs ReasonText
)

// AttachHouse attaches a FUL shipment, whole, to an OPEN consolidation. PHY reads FUL's LoadIntent v1 first:
// the shipment must be PLANNED, of the consolidation's mode, origin and destination (OD-8) and legal entity
// (OD-10), and its departure window must contain the planned departure; cargo need not be received yet. A
// shipment travels in at most one consolidation on its main carriage. ExpectedMembershipRevision is 0 for a
// shipment never attached before. Afterwards the caller records the attachment in FUL
// (RecordConsolAttachment), as the S1 API client runs the steps (T6).
type AttachHouse struct {
	CommandID                  string
	TenantID                   string
	ActorID                    string
	ConsolidationID            string
	ShipmentID                 string
	ExpectedMembershipRevision int64
	OccurredAt                 time.Time
}

// AttachSplitHouse attaches a shipment split from a house of a CLOSED air consolidation that plans ULDs (V2.127; 验收标准
// 八.7a): the house was refreshed to what is loaded first, and the shipment plans exactly the packs that refresh gave up,
// staying in the consolidation as a house of its own; FUL then links it to another booking's line. Refused
// (ErrRejected) otherwise; the database admits one split from a refresh.
type AttachSplitHouse struct {
	CommandID                  string
	TenantID                   string
	ActorID                    string
	ConsolidationID            string
	ShipmentID                 string
	FromShipmentID             string
	FromEntryNo                int // the house's entry its refresh ended in the consolidation (八.6b 1)
	ExpectedMembershipRevision int64
	OccurredAt                 time.Time
}

// DetachHouse takes a house out of a consolidation with a reason; the history stays. The consolidation is OPEN, or
// CLOSED of a sea kind and the house has no live packs in it: it was unloaded in a rework (V2.86), or it was never
// loaded or taken out by ordinary reversals (V2.87), and the leaving is not dated before its latest reversal there. A
// house of a CLOSED air consolidation stays frozen. Afterwards the caller records the detachment in FUL
// (RecordConsolDetachment).
type DetachHouse struct {
	CommandID                  string
	TenantID                   string
	ActorID                    string
	ConsolidationID            string
	ShipmentID                 string
	ExpectedMembershipRevision int64
	Reason                     string
	ReasonText                 string
	OccurredAt                 time.Time
}

// TransferHouse moves a house from one consolidation to another of the same mode in one step (a rollover, a flight or
// vessel change), with the attach checks on the target, which is OPEN. The consolidation the house leaves is OPEN, or
// CLOSED on the terms of DetachHouse. COM is not touched and FUL's parts stay as they are (F1); the caller then records
// the new attachment in FUL.
type TransferHouse struct {
	CommandID                  string
	TenantID                   string
	ActorID                    string
	ConsolidationID            string // the consolidation the house leaves
	ToConsolidationID          string
	ShipmentID                 string
	ExpectedMembershipRevision int64
	Reason                     string
	ReasonText                 string
	OccurredAt                 time.Time
}

// RefreshHouseIntent takes a changed FUL plan into the membership (a changed part, an amendment confirmed
// again): PHY reads LoadIntent v1 again, re-checks the attach rules and writes a new entry. The consolidation
// must be OPEN.
type RefreshHouseIntent struct {
	CommandID                  string
	TenantID                   string
	ActorID                    string
	ConsolidationID            string
	ShipmentID                 string
	ExpectedMembershipRevision int64
	OccurredAt                 time.Time
}

// EndMembershipForCancelledShipment ends the membership of a shipment FUL reports CANCELLED, in an OPEN or
// CLOSED consolidation.
type EndMembershipForCancelledShipment struct {
	CommandID                  string
	TenantID                   string
	ActorID                    string
	ConsolidationID            string
	ShipmentID                 string
	ExpectedMembershipRevision int64
	OccurredAt                 time.Time
}

// Load unit kinds and statuses (PHY V0.3, backlog PB8). V0.3 plans containers on SEA_LCL_OWN consolidations; a
// co-loader's consolidation has none; V2.121 plans ULDs on AIR_CONSOL consolidations; loose units come with the build-up.
const (
	LoadUnitContainer = "CONTAINER"
	LoadUnitULD       = "ULD"

	UnitStatusPlanned = "PLANNED"
	UnitStatusInUse   = "IN_USE" // its stuffing is open
	UnitStatusClosed  = "CLOSED" // its stuffing is closed: the container is sealed
	UnitStatusRemoved = "REMOVED"
)

// PlanLoadUnit plans a load unit for an OPEN or CLOSED consolidation: a CONTAINER of an ISO 6346 size-type
// (TypeCode, such as 22G1, 42G1 or 45G1) on a SEA_LCL_OWN consolidation. PHY resolves the type against the current
// edition of the equipment reference data and freezes its TEU, default maximum gross, tare and capacity with the
// edition; a container's own plate data is SEA's. The receipt's ItemNo is the unit's number, counted from 1 in the
// order units are planned.
//
// A ULD (V2.121) is planned on an AIR_CONSOL consolidation: TypeCode is its IATA type (such as PMC or AKE), which the
// current equipment edition must know; Deck (MAIN_DECK, LOWER_DECK) and Contour, when known, pick the booking's entry
// of the type and the figures that apply ("": the position is to be confirmed by the airline). PHY freezes the
// figures then known, each with its source: the reference data's (verified or not), the tenant's verified data of the
// booking's airline (ORG) and the booking's per-ULD limits (BOOK). A plan may rest on reference figures alone. When the
// consolidation's bookings have several entries of the type that the deck and contour do not tell apart, BookingID and
// CapacityLine name the one the ULD is planned against.
type PlanLoadUnit struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ConsolidationID  string
	ExpectedRevision int64
	Kind             string // LoadUnitContainer, LoadUnitULD
	TypeCode         string
	Deck             string `json:",omitempty"`
	Contour          string `json:",omitempty"`
	BookingID        string `json:",omitempty"`
	CapacityLine     int    `json:",omitempty"`
	OccurredAt       time.Time
}

// RemovePlannedLoadUnit removes a planned load unit of an OPEN or CLOSED consolidation with a reason. The unit keeps
// its number; the receipt's ItemNo is that number.
type RemovePlannedLoadUnit struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ConsolidationID  string
	ExpectedRevision int64
	UnitNo           int
	Reason           string
	OccurredAt       time.Time
}

// Receipt confirms a committed command. Replaying the same command returns the same receipt. Consolidation
// commands return the consolidation's new revision, and load unit commands also the unit as ItemNo; membership commands return the shipment's new membership
// revision, the consolidation the house is in (or left) and the membership entry they wrote or ended; cargo lot
// commands the lot's new revision; load execution commands the execution's new revision and its
// consolidation. ItemNo is the receipt line, measurement version, screening result, discrepancy, load line,
// reversal, hold or carrier evidence the command wrote; for the opening of a stuffing, its load unit.
type Receipt struct {
	CommandID       string
	ConsolidationID string
	ShipmentID      string // membership commands
	LotID           string // cargo lot commands
	ExecutionID     string // load execution commands
	NewRevision     int64
	EntryNo         int // membership commands
	ItemNo          int
}

// Commands is PHY's command entry point for consolidations and their houses.
type Commands interface {
	CreateConsolidation(ctx context.Context, cmd CreateConsolidation) (Receipt, error)
	AmendConsolidation(ctx context.Context, cmd AmendConsolidation) (Receipt, error)
	CloseConsolidation(ctx context.Context, cmd CloseConsolidation) (Receipt, error)
	ReopenConsolidation(ctx context.Context, cmd ReopenConsolidation) (Receipt, error)
	CancelConsolidation(ctx context.Context, cmd CancelConsolidation) (Receipt, error)
	AttachHouse(ctx context.Context, cmd AttachHouse) (Receipt, error)
	AttachSplitHouse(ctx context.Context, cmd AttachSplitHouse) (Receipt, error) // (V2.127)
	DetachHouse(ctx context.Context, cmd DetachHouse) (Receipt, error)
	TransferHouse(ctx context.Context, cmd TransferHouse) (Receipt, error)
	RefreshHouseIntent(ctx context.Context, cmd RefreshHouseIntent) (Receipt, error)
	EndMembershipForCancelledShipment(ctx context.Context, cmd EndMembershipForCancelledShipment) (Receipt, error)
	ReconcileConsolidation(ctx context.Context, cmd ReconcileConsolidation) (Receipt, error)
	ReopenReconciliation(ctx context.Context, cmd ReopenReconciliation) (Receipt, error) // (V2.133)
	PlanLoadUnit(ctx context.Context, cmd PlanLoadUnit) (Receipt, error)
	RemovePlannedLoadUnit(ctx context.Context, cmd RemovePlannedLoadUnit) (Receipt, error)
	PhysicalCommands
}

// Actions an Authorizer decides on.
const (
	ActionCreateConsolidation               = "CreateConsolidation"
	ActionAmendConsolidation                = "AmendConsolidation"
	ActionCloseConsolidation                = "CloseConsolidation"
	ActionReopenConsolidation               = "ReopenConsolidation"
	ActionReopenReconciliation              = "ReopenReconciliation" // (V2.133)
	ActionCancelConsolidation               = "CancelConsolidation"
	ActionAttachHouse                       = "AttachHouse"
	ActionDetachHouse                       = "DetachHouse"
	ActionTransferHouse                     = "TransferHouse" // asked for both consolidations
	ActionRefreshHouseIntent                = "RefreshHouseIntent"
	ActionEndMembershipForCancelledShipment = "EndMembershipForCancelledShipment"
	ActionReconcileConsolidation            = "ReconcileConsolidation"
	ActionPlanLoadUnit                      = "PlanLoadUnit"
	ActionRemovePlannedLoadUnit             = "RemovePlannedLoadUnit"
	ActionReceiveCargo                      = "ReceiveCargo" // subject: the cargo lot
	ActionRecordCargoMeasurement            = "RecordCargoMeasurement"
	ActionRecordScreeningResult             = "RecordScreeningResult"
	ActionRecordDangerousGoods              = "RecordDangerousGoods" // V2.175: the warehouse's dangerous goods acceptance, by name
	ActionCompleteReceipt                   = "CompleteReceipt"
	ActionResolveCargoDiscrepancy           = "ResolveCargoDiscrepancy"
	ActionRecordConditionChange             = "RecordConditionChange" // since V2.138
	ActionReviewConditionChange             = "ReviewConditionChange" // since V2.138
	ActionRecordConditionClaim              = "RecordConditionClaim"  // since V2.138
	ActionCloseCargoLot                     = "CloseCargoLot"
	ActionTransferLotPacks                  = "TransferLotPacks"  // V2.128; subject: the source lot
	ActionOpenLoadExecution                 = "OpenLoadExecution" // subject: the execution's consolidation
	ActionStartLoading                      = "StartLoading"
	ActionRecordCargoLoaded                 = "RecordCargoLoaded"
	ActionRecordCargoUnloaded               = "RecordCargoUnloaded"
	ActionStateLoadLineCondition            = "StateLoadLineCondition"   // since V2.139
	ActionCorrectLoadLineCondition          = "CorrectLoadLineCondition" // since V2.140
	ActionReviewLoadLineCorrection          = "ReviewLoadLineCorrection" // since V2.140
	ActionPlaceLoadExecutionOnHold          = "PlaceLoadExecutionOnHold"
	ActionReleaseLoadExecutionHold          = "ReleaseLoadExecutionHold"
	ActionCloseLoadExecution                = "CloseLoadExecution"
	ActionCancelLoadExecution               = "CancelLoadExecution"
	ActionOpenStuffingForRework             = "OpenStuffingForRework"
	ActionUnloadHouseForRework              = "UnloadHouseForRework"
	ActionRecordCarrierLoadEvidence         = "RecordCarrierLoadEvidence"
	ActionResolveLoadingDiscrepancy         = "ResolveLoadingDiscrepancy"
)

// Authorizer decides whether a verified actor may perform an action on a consolidation; for cargo lot
// commands the subject is the lot, for load execution commands the execution's consolidation. The identity
// and policy layer supplies it.
type Authorizer interface {
	AuthorizeConsolidationAction(ctx context.Context, tenantID, actorID, action, consolidationID string) error
}

// Error kinds returned by Commands and Queries, wrapped around the original cause. Transports map these,
// not the causes, to their status codes.
var (
	ErrUnauthenticated     = errors.New("phy: unauthenticated")
	ErrUnauthorized        = errors.New("phy: unauthorized")
	ErrNotFound            = errors.New("phy: not found")
	ErrConflict            = errors.New("phy: conflicts with the stored state")
	ErrIdempotencyConflict = errors.New("phy: command id reused with a different payload")
	ErrRejected            = errors.New("phy: rejected by business rules")
	// ErrNothingToRefresh is the refusal of a refresh with nothing new (a rejection): whoever follows the same change
	// did it already (V2.189).
	ErrNothingToRefresh = fmt.Errorf("%w: PHY_NOTHING_TO_REFRESH", ErrRejected)
)
