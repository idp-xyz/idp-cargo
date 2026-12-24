// Package api is the published language of FUL (Freight Fulfillment): shipment plan commands,
// ShipmentPlanSnapshot v1, events and error kinds. It imports only the standard library and the kernel.
package api

import (
	"context"
	"errors"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// CreateShipmentFromObligation starts a shipment from a part of one COM obligation version. COM must
// report the version ACTIVE, the obligation's latest, and reserved for ShipmentID, which the caller
// reserves through COM's ObligationReservation v1 first. ShipmentID is the shipment's own identity, never
// an order id. TenantID and ActorID must come from a verified principal.
//
// The part (F1) is Packs, GrossWeight and Volume, in the obligation's units, with Volume exactly when the
// obligation declares one. Zero Packs plans all that other shipments leave of the obligation. The live parts
// of an obligation never exceed it; the part with its last packs takes all its weight and volume left.
type CreateShipmentFromObligation struct {
	CommandID         string
	TenantID          string
	ActorID           string
	ShipmentID        string
	ObligationID      string
	ObligationVersion int64
	Packs             int64
	GrossWeight       kernel.Quantity
	Volume            kernel.Quantity
	OccurredAt        time.Time
}

// AddObligationToShipment plans a part of one more obligation version of the shipment's customer and legal
// entity, with the same COM checks and part rules, while the plan is a draft.
type AddObligationToShipment struct {
	CommandID         string
	TenantID          string
	ActorID           string
	ShipmentID        string
	ExpectedRevision  int64
	ObligationID      string
	ObligationVersion int64
	Packs             int64
	GrossWeight       kernel.Quantity
	Volume            kernel.Quantity
	OccurredAt        time.Time
}

// ChangeShipmentPart replans the part of an obligation version a shipment plans, with a reason (F1): a
// carrier's shortload is replanned by reducing the part here and planning the rest in another shipment;
// COM's commitment is unchanged. Packs must be positive; the part rules are those of
// CreateShipmentFromObligation. A confirmed plan that changes must be confirmed again.
type ChangeShipmentPart struct {
	CommandID         string
	TenantID          string
	ActorID           string
	ShipmentID        string
	ExpectedRevision  int64
	ObligationID      string
	ObligationVersion int64
	Packs             int64
	GrossWeight       kernel.Quantity
	Volume            kernel.Quantity
	Reason            string
	OccurredAt        time.Time
}

// AmendShipmentPlan writes a new plan version with a changed route and a reason. Locations are UN/LOCODEs;
// a draft may leave parts of the route empty. A confirmed plan that changes must be confirmed again.
type AmendShipmentPlan struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ShipmentID       string
	ExpectedRevision int64
	TransportMode    string // ModeAir, ModeSea, ModeRoad or ModeRail
	// ContainerMode (decision N1-PHY OD-9) is LCL or FCL on SEA, LOOSE on AIR, empty otherwise or when not yet planned;
	// it must agree with what the shipment's orders request.
	ContainerMode   string `json:",omitzero"`
	Origin          kernel.LocationCode
	Destination     kernel.LocationCode
	DepartureWindow kernel.ValidityInterval
	Reason          string
	OccurredAt      time.Time
}

// Container modes of a plan's route (decision N1-PHY OD-9).
const (
	ContainerLCL   = "LCL"
	ContainerFCL   = "FCL"
	ContainerLoose = "LOOSE"
)

// ConfirmShipmentPlan confirms the latest plan version. The route must be complete, and COM must
// re-confirm every planned obligation ACTIVE, at its planned version and reserved for the shipment.
// Booking may still be pending.
type ConfirmShipmentPlan struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ShipmentID       string
	ExpectedRevision int64
	OccurredAt       time.Time
}

// ReleaseObligationFromShipment stops planning an obligation version; the caller then releases COM's
// reservation. The last obligation leaves only by cancelling the shipment.
type ReleaseObligationFromShipment struct {
	CommandID         string
	TenantID          string
	ActorID           string
	ShipmentID        string
	ExpectedRevision  int64
	ObligationID      string
	ObligationVersion int64
	OccurredAt        time.Time
}

// CancelShipment cancels a shipment for good and releases every obligation it plans; the caller then
// releases COM's reservations. The plan history stays.
type CancelShipment struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ShipmentID       string
	ExpectedRevision int64
	Reason           string
	OccurredAt       time.Time
}

// RecordConsolAttachment records, in the shipment, that PHY attached it to a consolidation (FUL V0.4,
// relationship 8). FUL asks PHY's ConsolMembership v1 for the shipment's live membership, which must be in
// ConsolidationID and of the shipment's mode and route; FUL never decides the attachment (decision N1-PHY,
// OD-1). A current attachment to another consolidation, or to an earlier membership entry of the same one,
// ends with it. The shipment must not be cancelled.
type RecordConsolAttachment struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ShipmentID       string
	ExpectedRevision int64
	ConsolidationID  string
	OccurredAt       time.Time
}

// RecordConsolDetachment records that the shipment left a consolidation in PHY: ConsolMembership v1 must
// hold no live entry of the shipment in ConsolidationID. A cancelled shipment's attachment ends with
// CancelShipment instead.
type RecordConsolDetachment struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ShipmentID       string
	ExpectedRevision int64
	ConsolidationID  string
	OccurredAt       time.Time
}

// RecordVerifiedLoadEvidence records what PHY verified of the shipment's cargo (PhysicalLoadEvidence v1,
// relationship 8): FUL reads it for the consolidation it records the shipment attached to and keeps a new
// version when PHY's facts changed; the same facts again change nothing and keep the revision. FUL derives the
// execution status (NOT_STARTED, PARTIALLY_DEPARTED, DEPARTED, PARTIALLY_ARRIVED, ARRIVED) from it alone and
// relays the measures to AIR in AirOperationPlan v1 (decision N1-PHY OD-2, option A). Departed packs are final
// for planning: the shipment is then not cancelled, its route not amended and its plan not cut below them. A
// cancelled shipment records nothing (SHIPMENT_CANCELLED). As the S1 API client runs the steps (T6), it calls
// this after PHY's receipt, measurement, screening, tender and carrier steps.
type RecordVerifiedLoadEvidence struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ShipmentID       string
	ExpectedRevision int64
	OccurredAt       time.Time
}

// LinkCarrierCapacity links the shipment's main carriage to BOOK's confirmed capacity (CarrierBooking v1; stage 4,
// V2.110): a booking CONFIRMED with a current capacity version, allocated to the consolidation FUL records the shipment
// attached to, of the plan's mode. Line names the capacity line, 0 the booking's only one. FUL freezes the booking,
// its revision, capacity version and line, the carrier's reference and the legs with their estimated departures and
// arrivals, and keeps every link: run it again after BOOK records a carrier's change (schedule change, rollover,
// reduction, split) or when the shipment's cargo moves to another booking, such as a container rolled to another
// movement. The same carriage as the current link changes nothing and keeps the revision. A shipment whose packs all
// departed links none. A departure outside the plan's departure window awaits the customer's answer
// (RecordCustomerDateAnswer).
type LinkCarrierCapacity struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ShipmentID       string
	ExpectedRevision int64
	BookingID        string
	Line             int
	OccurredAt       time.Time
}

// RecordCustomerDateAnswer records the customer's answer to the current capacity link, whose first departure lies
// outside the plan's departure window (the owner's decision of 2026-11-26): ACCEPTED or REFUSED, with the evidence of
// it. An accepted departure widens the window the customer agreed to (AgreedWindow in AirOperationPlan v1 and
// OceanOperationPlan v1); AIR and SEA take it when the house is refreshed, and DOC issues the house's bill once it holds
// the departure. A refusal keeps the window: the operator books other capacity, or the customer amends the plan. An
// answer counts while the plan's departure window is the one it answered.
type RecordCustomerDateAnswer struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ShipmentID       string
	ExpectedRevision int64
	LinkNo           int
	Answer           string // AnswerAccepted or AnswerRefused
	EvidenceRef      string
	OccurredAt       time.Time
}

// Customer answers to a departure outside the window.
const (
	AnswerAccepted = "ACCEPTED"
	AnswerRefused  = "REFUSED"
)

// CapacityCommands link a shipment's main carriage to BOOK's capacity and record the customer's answers (V2.110).
type CapacityCommands interface {
	LinkCarrierCapacity(ctx context.Context, cmd LinkCarrierCapacity) (Receipt, error)
	RecordCustomerDateAnswer(ctx context.Context, cmd RecordCustomerDateAnswer) (Receipt, error)
}

// LoadEvidenceCommands records PHY's verified evidence in a shipment (FUL V0.4).
type LoadEvidenceCommands interface {
	RecordVerifiedLoadEvidence(ctx context.Context, cmd RecordVerifiedLoadEvidence) (Receipt, error)
}

// ConsolAttachmentCommands records PHY's consol membership in a shipment (FUL V0.4).
type ConsolAttachmentCommands interface {
	RecordConsolAttachment(ctx context.Context, cmd RecordConsolAttachment) (Receipt, error)
	RecordConsolDetachment(ctx context.Context, cmd RecordConsolDetachment) (Receipt, error)
}

// Transport modes.
const (
	ModeAir  = "AIR"
	ModeSea  = "SEA"
	ModeRoad = "ROAD"
	ModeRail = "RAIL"
)

// Receipt confirms a committed command. Replaying the same command returns the same receipt.
type Receipt struct {
	CommandID   string
	ShipmentID  string
	NewRevision int64
}

// Commands is FUL's command entry point.
type Commands interface {
	CreateShipmentFromObligation(ctx context.Context, cmd CreateShipmentFromObligation) (Receipt, error)
	AddObligationToShipment(ctx context.Context, cmd AddObligationToShipment) (Receipt, error)
	AmendShipmentPlan(ctx context.Context, cmd AmendShipmentPlan) (Receipt, error)
	ConfirmShipmentPlan(ctx context.Context, cmd ConfirmShipmentPlan) (Receipt, error)
	ReleaseObligationFromShipment(ctx context.Context, cmd ReleaseObligationFromShipment) (Receipt, error)
	ChangeShipmentPart(ctx context.Context, cmd ChangeShipmentPart) (Receipt, error)
	CancelShipment(ctx context.Context, cmd CancelShipment) (Receipt, error)
}

// Actions an Authorizer decides on.
const (
	ActionCreateShipmentFromObligation  = "CreateShipmentFromObligation"
	ActionAddObligationToShipment       = "AddObligationToShipment"
	ActionAmendShipmentPlan             = "AmendShipmentPlan"
	ActionConfirmShipmentPlan           = "ConfirmShipmentPlan"
	ActionReleaseObligationFromShipment = "ReleaseObligationFromShipment"
	ActionChangeShipmentPart            = "ChangeShipmentPart"
	ActionCancelShipment                = "CancelShipment"
	ActionRecordConsolAttachment        = "RecordConsolAttachment"
	ActionRecordConsolDetachment        = "RecordConsolDetachment"
	ActionRecordVerifiedLoadEvidence    = "RecordVerifiedLoadEvidence"
	ActionLinkCarrierCapacity           = "LinkCarrierCapacity"
	ActionRecordCustomerDateAnswer      = "RecordCustomerDateAnswer"
)

// Authorizer decides whether a verified actor may perform a shipment action. The identity and policy
// layer supplies it.
type Authorizer interface {
	AuthorizeShipmentAction(ctx context.Context, tenantID, actorID, action, shipmentID string) error
}

// Error kinds returned by Commands and Queries, wrapped around the original cause. Transports map these,
// not the causes, to their status codes.
var (
	ErrUnauthenticated     = errors.New("ful: unauthenticated")
	ErrUnauthorized        = errors.New("ful: unauthorized")
	ErrNotFound            = errors.New("ful: not found")
	ErrConflict            = errors.New("ful: conflicts with the stored state")
	ErrIdempotencyConflict = errors.New("ful: command id reused with a different payload")
	ErrRejected            = errors.New("ful: rejected by business rules")
)

// One-step operations (V2.114). The platform runs an operation that spans modules (attach a house, move it to another
// consolidation, follow a booking change) step by step, each committed in its own module under the person's identity,
// and FUL keeps its record: what was asked, the steps planned, the command issued for each (resent unchanged to finish
// it) and the module's refusal. Only the platform writes the record (ActionRecordExecutionOperation, granted by name
// with the platform's mark); whoever asked for an operation may abandon it with a reason (ActionAbandonExecutionOperation).
const (
	ActionRecordExecutionOperation  = "RecordExecutionOperation"
	ActionAbandonExecutionOperation = "AbandonExecutionOperation"
	// ActionAbandonOthersExecutionOperation (since V2.116, the owner's decision of 2026-12-02): a supervisor abandoning a
	// stopped operation someone else asked for, when that person is away. Granted by name only: "ful:*" and "*" grant none.
	ActionAbandonOthersExecutionOperation = "AbandonOthersExecutionOperation"
)

// Kinds, states and step states of one-step operations.
const (
	OperationAttach              = "ATTACH"
	OperationChangeConsolidation = "CHANGE_CONSOLIDATION"
	OperationBookingChange       = "BOOKING_CHANGE"
	OperationShortShip           = "SHORT_SHIP"       // since V2.115
	OperationReleaseBooking      = "RELEASE_BOOKING"  // since V2.129 (八.6d 1)
	OperationReplanOffloaded     = "REPLAN_OFFLOADED" // since V2.115

	OperationRunning   = "RUNNING"
	OperationStopped   = "STOPPED"
	OperationDone      = "DONE"
	OperationAbandoned = "ABANDONED"

	StepPlanned = "PLANNED"
	StepIssued  = "ISSUED"
	StepDone    = "DONE"
	StepRefused = "REFUSED"
)

// OperationStepPlan is a step as the platform plans it: the module (PHY, FUL, AIR, SEA or BOOK), its command and what
// it acts on.
type OperationStepPlan struct {
	Module  string
	Command string
	Subject string
}

// StartExecutionOperation records a new one-step operation with its steps planned; for an operation already recorded
// under the id, the request must be the same (Kind and RequestSHA256), and the record is answered as it is.
type StartExecutionOperation struct {
	CommandID         string
	TenantID          string
	ActorID           string
	OperationID       string
	Kind              string
	RequestSHA256     string
	Request           string // the request as asked, a JSON object, from which it is gone on with (V2.189)
	ConsolidationID   string
	ToConsolidationID string
	BookingID         string
	ToBookingID       string // a split's: the booking the rest is linked to, in the same consolidation or another (V2.136)
	Shipments         []string
	Steps             []OperationStepPlan
	OccurredAt        time.Time
}

// IssueOperationStep records the command the platform sends for the operation's next step (a planned step, or a
// refused one's next attempt with another command id), as sent, for the actor.
type IssueOperationStep struct {
	CommandID        string
	TenantID         string
	ActorID          string
	OperationID      string
	ExpectedRevision int64
	StepNo           int
	StepCommandID    string
	Payload          string // the command as sent, a JSON object
	OccurredAt       time.Time
}

// RecordOperationStepOutcome records what the module did with an issued step: done, or refused with its reason (the
// operation stops there). Again says that the runner issues the refused step's next attempt at once (V2.189): the
// operation is then not reported as stopped.
type RecordOperationStepOutcome struct {
	CommandID        string
	TenantID         string
	ActorID          string
	OperationID      string
	ExpectedRevision int64
	StepNo           int
	Refusal          string // empty: done
	Again            bool   `json:",omitempty"`
	OccurredAt       time.Time
}

// AbandonExecutionOperation gives an operation that is not done up, with a reason, by whoever asked for it or, on behalf,
// by someone also granted ActionAbandonOthersExecutionOperation by name (since V2.116): what the modules did stays as it
// is.
type AbandonExecutionOperation struct {
	CommandID        string
	TenantID         string
	ActorID          string
	OperationID      string
	ExpectedRevision int64
	Reason           string
	OccurredAt       time.Time
}

// OperationReceipt is the result of a command on an operation's record.
type OperationReceipt struct {
	CommandID   string
	OperationID string
	NewRevision int64
}

type ExecutionOperationCommands interface {
	StartExecutionOperation(context.Context, StartExecutionOperation) (OperationReceipt, error)
	IssueOperationStep(context.Context, IssueOperationStep) (OperationReceipt, error)
	RecordOperationStepOutcome(context.Context, RecordOperationStepOutcome) (OperationReceipt, error)
	AbandonExecutionOperation(context.Context, AbandonExecutionOperation) (OperationReceipt, error)
}
