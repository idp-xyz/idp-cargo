// Package api is the public surface of EVT (tracking: evidence and milestones), V0.1 (V2.143). EVT shows how far a
// shipment and a consolidation have come: each milestone of a template with its planned, estimated and actual time,
// and the evidence behind the actual one. It changes no other context's truth.
//
// Evidence has two origins. What the other contexts already hold (a plan confirmed, cargo received, a flight departed
// as the carrier reported it) is read from them at every view, through Sources, which the platform implements: EVT
// imports no other context and keeps no copy. What no context holds (an empty container picked up, a release at the
// destination as the agent reported it, a delivery) an operator records here, with the document that shows it.
//
// A milestone is never marked done by hand: its actual time is always evidence. Evidence is never changed: a
// correction or a retraction is a new record that names the one it supersedes, which stays readable.
package api

import (
	"context"
	"errors"
	"time"
)

// Subject kinds.
const (
	SubjectShipment      = "SHIPMENT"
	SubjectConsolidation = "CONSOLIDATION"
)

// Transport modes a template is of.
const (
	ModeAir = "AIR"
	ModeSea = "SEA"
)

// Templates (验收标准_阶段6_跟踪与里程碑.md 四).
const (
	TemplateAirExportConsol = "AIR_EXPORT_CONSOL"
	TemplateOceanLCLExport  = "OCEAN_LCL_EXPORT"
)

// Service scopes, as the order states them (COM): they decide the two ends of a shipment's milestones. A shipment that
// starts at a door has PICKED_UP; one that ends at a door has OUT_FOR_DELIVERY and DELIVERED; one that ends at a port
// ends with COLLECTED.
const (
	DoorToDoor = "DOOR_TO_DOOR"
	DoorToPort = "DOOR_TO_PORT"
	PortToDoor = "PORT_TO_DOOR"
	PortToPort = "PORT_TO_PORT"
)

// Milestone codes. Those of a consolidation are inherited by the shipments in it.
const (
	PickedUp             = "PICKED_UP"              // collected at the shipper's door (recorded here)
	PlanConfirmed        = "PLAN_CONFIRMED"         // FUL
	BookingConfirmed     = "BOOKING_CONFIRMED"      // consolidation; BOOK
	Received             = "RECEIVED"               // at the origin warehouse or CFS; PHY
	Screened             = "SCREENED"               // air; PHY
	Attached             = "ATTACHED"               // to its consolidation; PHY
	BuiltUp              = "BUILT_UP"               // air, consolidation: its ULDs completed or its loose cargo tendered; PHY
	HandedOver           = "HANDED_OVER"            // consolidation: to the airline (air), to the co-loader's CFS (a sea co-load); PHY
	Accepted             = "ACCEPTED"               // air, consolidation: RCS; PHY carrier evidence
	Manifested           = "MANIFESTED"             // air, consolidation: MAN; PHY carrier evidence
	EmptyPickedUp        = "EMPTY_PICKED_UP"        // sea, consolidation; SEA's container events
	Stuffed              = "STUFFED"                // sea, consolidation; PHY
	Sealed               = "SEALED"                 // sea, consolidation; PHY
	VGMSubmitted         = "VGM_SUBMITTED"          // sea, consolidation; SEA
	GatedIn              = "GATED_IN"               // sea, consolidation; SEA's container events
	LoadedOnBoard        = "LOADED_ON_BOARD"        // sea, consolidation; carrier evidence
	Departed             = "DEPARTED"               // consolidation, by flight or voyage; carrier evidence
	Arrived              = "ARRIVED"                // consolidation, by flight or voyage; carrier evidence
	ReceivedFromFlight   = "RECEIVED_FROM_FLIGHT"   // air: RCF at the destination (recorded here)
	Devanned             = "DEVANNED"               // sea, consolidation: unpacked at the destination CFS (recorded here)
	DestinationReleased  = "DESTINATION_RELEASED"   // as the destination agent reported it, not a customs response (recorded here)
	ArrivalNotified      = "ARRIVAL_NOTIFIED"       // NFD, arrival notice (recorded here)
	Collected            = "COLLECTED"              // picked up at the destination (recorded here)
	OutForDelivery       = "OUT_FOR_DELIVERY"       // door destination (recorded here)
	Delivered            = "DELIVERED"              // door destination, by pieces (recorded here)
	HouseDocumentIssued  = "HOUSE_DOCUMENT_ISSUED"  // documents: HAWB or house bill; DOC
	MasterNumberAssigned = "MASTER_NUMBER_ASSIGNED" // documents, consolidation: MAWB or master bill number; AIR, SEA
	// V2.151: export customs, of a shipment whose orders say who files it; CUS
	CustomsAccepted = "CUSTOMS_ACCEPTED" // customs accepted its declaration: the first acceptance that counts
	CustomsReleased = "CUSTOMS_RELEASED" // its release evidence is in force
	// V2.153: documents, of a shipment: customs accepted its house manifest (the first acceptance that counts); CUS
	HouseManifestAccepted = "HOUSE_MANIFEST_ACCEPTED"
	// V2.164: finance, of a shipment: its freight jobs all closed; FIN
	ChargesSettled = "CHARGES_SETTLED"
)

// Classifiers of a fact or evidence.
const (
	Planned   = "PLANNED"
	Estimated = "ESTIMATED"
	Actual    = "ACTUAL"
)

// Milestone statuses.
const (
	StatusPending           = "PENDING"
	StatusEstimated         = "ESTIMATED"
	StatusAchieved          = "ACHIEVED"
	StatusPartiallyAchieved = "PARTIALLY_ACHIEVED"
	StatusNotApplicable     = "NOT_APPLICABLE"
)

// Levels and groups of a template's entries; derivations of a shipment's entry.
const (
	LevelShipment      = "SHIPMENT"
	LevelConsolidation = "CONSOLIDATION"
	GroupTimeline      = "TIMELINE"
	GroupDocuments     = "DOCUMENTS"
	GroupFinance       = "FINANCE" // V2.164
	Direct             = "DIRECT"
	Inherited          = "INHERITED_FROM_CONSOLIDATION"
)

// Origins of evidence.
const (
	OriginContext  = "CONTEXT"  // read from another context through Sources
	OriginOperator = "OPERATOR" // recorded here by an operator, with its document
)

// Fact is what another context holds that bears on a milestone: the event time (At), which context says so and under
// which reference of its own, when that context recorded it, and, where it has them, the flight or voyage, the place
// and the pieces of a total.
type Fact struct {
	Code        string
	Classifier  string
	At          time.Time
	Source      string // the context: "PHY", "FUL", "BOOK", "SEA", "AIR", "DOC"
	Reference   string // that context's own name of the fact, such as "X-1 carrier evidence 3"
	RecordedAt  time.Time
	Transport   string `json:",omitempty"`
	Location    string `json:",omitempty"`
	Pieces      int64  `json:",omitempty"`
	TotalPieces int64  `json:",omitempty"`
	// Part names the part of the whole a fact with pieces is of (a load of the consolidation, a receipt line): facts of
	// one part on one flight or voyage, from whatever source, are one event and count once; parts add up.
	Part string `json:",omitempty"`
}

// Attachment is an interval during which a shipment was in a consolidation; Until is zero while it is. Loaded says the
// shipment has pieces in a load of the consolidation now (a tender, a ULD, a container): what happens to the
// consolidation's loads happens to a shipment with pieces in them, and to no other.
type Attachment struct {
	ConsolidationID string
	From            time.Time
	Until           time.Time `json:",omitzero"`
	Loaded          bool
}

// ShipmentFacts is what the other contexts hold of a shipment.
type ShipmentFacts struct {
	ShipmentID   string
	Mode         string // ModeAir or ModeSea
	ServiceScope string // DoorToDoor ... PortToPort; empty when the order states none: both ends as at a port
	Packs        int64
	// CoLoad says the consolidation the shipment is in is a co-loader's (the forwarder has no container of its own):
	// the container milestones do not apply, and the tender to the co-loader's CFS does.
	CoLoad      bool `json:",omitempty"`
	Attachments []Attachment
	Facts       []Fact
	// Counted are the milestones of a consolidation that the contexts count for this shipment itself (an air
	// shipment's pieces departed and arrived, by flight): its own facts say how far it is, also when they say nothing
	// yet, and the consolidation's evidence that it happened is not the shipment's.
	Counted []string `json:",omitempty"`
	// ExportCustoms says its orders say who files its export declaration (V2.151): the customs steps apply.
	ExportCustoms bool `json:",omitempty"`
}

// ConsolidationFacts is what the other contexts hold of a consolidation.
type ConsolidationFacts struct {
	ConsolidationID string
	Mode            string
	CoLoad          bool     `json:",omitempty"` // a co-loader's consolidation: see ShipmentFacts.CoLoad
	Shipments       []string // the houses in it now
	Facts           []Fact
}

// Profile is what decides a subject's template and which of its entries apply.
type Profile struct {
	Mode         string
	ServiceScope string // of a shipment
	CoLoad       bool
	// ExportCustoms says a shipment's orders say who files its export declaration (V2.151): the customs steps apply.
	ExportCustoms bool
}

// Sources gives EVT what the other contexts hold of a subject; the platform implements it. An unknown subject is
// ErrNotFound.
type Sources interface {
	ShipmentFacts(ctx context.Context, tenantID, shipmentID string) (ShipmentFacts, error)
	ConsolidationFacts(ctx context.Context, tenantID, consolidationID string) (ConsolidationFacts, error)
	// SubjectProfile answers a subject's profile alone, for a command: the facts are not read.
	SubjectProfile(ctx context.Context, tenantID, subjectKind, subjectID string) (Profile, error)
}

// Document is the document that shows a recorded fact: where it came from, its reference and, where there is a file,
// its SHA-256. The file itself is not kept (the owner's twenty-sixth decision, 6).
type Document struct {
	Source    string // such as "destination agent e-mail"
	Reference string
	SHA256    string `json:",omitempty"`
}

// RecordEvidence records a fact no context holds, of a shipment or a consolidation, with the document that shows it.
// The subject must exist; the code must be one its template lets an operator record; EventAt is when the fact
// happened, within the record window before the time it is recorded (T1) and not after OccurredAt. The same fact
// recorded again (subject, code, classifier, document, event time) is answered with the evidence recorded first when
// it states the same (pieces, transport, location, the document's digest), and refused when it states otherwise:
// that evidence is to be corrected. A fact whose evidence was corrected is not recorded again as it was: the
// correction stands. A fact whose evidence was retracted may be recorded again (the owner's twenty-seventh decision).
type RecordEvidence struct {
	CommandID   string
	TenantID    string
	ActorID     string
	EvidenceID  string
	SubjectKind string
	SubjectID   string
	Code        string
	Classifier  string // Actual, or Estimated for a time someone gave in advance; empty: Actual
	EventAt     time.Time
	Document    Document
	Transport   string
	Location    string
	Pieces      int64 // with TotalPieces, for a fact that is of some of the pieces (a delivery in two parts)
	TotalPieces int64
	Note        string
	OccurredAt  time.Time
}

// SupersedeEvidence corrects recorded evidence (Correction states the fact as it should read: its event time, pieces,
// transport, location and document) or, with Correction nil, retracts it. Reason is required. The superseded evidence
// stays readable and leaves every view; evidence is superseded once. A correction's event time is not held to the
// record window: evidence recorded in time may be corrected whenever the mistake is found (the owner's twenty-seventh
// decision).
type SupersedeEvidence struct {
	CommandID  string
	TenantID   string
	ActorID    string
	EvidenceID string // the evidence superseded
	NewID      string // the id of the correction; empty for a retraction
	Correction *Correction
	Reason     string
	OccurredAt time.Time
}

// Correction is how superseded evidence should read.
type Correction struct {
	EventAt     time.Time
	Document    Document
	Transport   string
	Location    string
	Pieces      int64
	TotalPieces int64
	Note        string
}

// Receipt answers a command.
type Receipt struct {
	CommandID  string
	EvidenceID string
}

// Commands are EVT's commands.
type Commands interface {
	RecordEvidence(ctx context.Context, cmd RecordEvidence) (Receipt, error)
	SupersedeEvidence(ctx context.Context, cmd SupersedeEvidence) (Receipt, error)
}

// Evidence is a fact behind a milestone as the view lists it: read from a context (Origin CONTEXT: Source is the
// context) or recorded here (Origin OPERATOR: EvidenceID, By, Document).
type Evidence struct {
	Code        string
	Origin      string
	Source      string
	Reference   string
	Classifier  string
	EventAt     time.Time
	RecordedAt  time.Time
	Transport   string `json:",omitempty"`
	Location    string `json:",omitempty"`
	Pieces      int64  `json:",omitempty"`
	TotalPieces int64  `json:",omitempty"`
	Part        string `json:",omitempty"` // the part of the whole the pieces are of: a load, a receipt line, a recorded delivery
	EvidenceID  string `json:",omitempty"`
	By          string `json:",omitempty"`
	DocumentSHA string `json:",omitempty"`
	Note        string `json:",omitempty"`
	// ConsolidationID is set on evidence a shipment inherits from a consolidation it was in.
	ConsolidationID string `json:",omitempty"`
	// SupersededBy and SupersedeReason are set on recorded evidence that was corrected or retracted (ListEvidence only:
	// such evidence is in no view).
	SupersededBy    string `json:",omitempty"`
	SupersedeReason string `json:",omitempty"`
	Retracted       bool   `json:",omitempty"`
}

// Milestone is one entry of a view.
type Milestone struct {
	Code       string
	Sequence   int
	Group      string // GroupTimeline, GroupDocuments or (V2.164) GroupFinance
	Level      string // LevelShipment or LevelConsolidation
	Status     string
	Derivation string `json:",omitempty"` // of a shipment's entry: Direct or Inherited
	// Enterable says an operator may record evidence of it here.
	Enterable bool
	Planned   *time.Time `json:",omitempty"`
	Estimated *time.Time `json:",omitempty"`
	Actual    *time.Time `json:",omitempty"` // the event time of the evidence in force
	// Pieces and TotalPieces are given when the evidence is of pieces: fewer than the total is PARTIALLY_ACHIEVED.
	Pieces      int64 `json:",omitempty"`
	TotalPieces int64 `json:",omitempty"`
	// Conflict says two different sources disagree on one event: on the pieces of one part, or on when it happened.
	// Every piece of evidence is listed, none is hidden.
	Conflict bool `json:",omitempty"`
	// Disagreements name the events the subject's own evidence is part of a disagreement on (V2.144): "the milestone",
	// "on <flight or voyage>", "part <load or record>", "part <load> on <flight>", "at <time>", or "whole before parts".
	// A house's entry that disagrees only through its consolidation's evidence names none: the consolidation's own does.
	Disagreements []string   `json:",omitempty"`
	Evidence      []Evidence `json:",omitempty"`
}

// MilestoneView is the milestones of a shipment or a consolidation, in the template's order.
type MilestoneView struct {
	TenantID     string
	SubjectKind  string
	SubjectID    string
	Template     string
	Mode         string
	ServiceScope string `json:",omitempty"`
	CoLoad       bool   `json:",omitempty"` // a co-loader's consolidation: the container milestones do not apply
	Milestones   []Milestone
}

// GetShipmentMilestones and GetConsolidationMilestones ask for a view; ListEvidence for everything recorded here of a
// subject, superseded evidence included.
type GetShipmentMilestones struct {
	TenantID   string
	ShipmentID string
}

type GetConsolidationMilestones struct {
	TenantID        string
	ConsolidationID string
}

type ListEvidence struct {
	TenantID    string
	SubjectKind string
	SubjectID   string
}

// Queries are EVT's queries.
type Queries interface {
	GetShipmentMilestones(ctx context.Context, q GetShipmentMilestones) (MilestoneView, error)
	GetConsolidationMilestones(ctx context.Context, q GetConsolidationMilestones) (MilestoneView, error)
	ListEvidence(ctx context.Context, q ListEvidence) ([]Evidence, error)
}

// Actions an Authorizer decides on; the reads are "evt:Read".
const (
	ActionRecordEvidence    = "RecordEvidence"
	ActionSupersedeEvidence = "SupersedeEvidence"
)

// Authorizer decides whether a verified actor may perform an action on a subject.
type Authorizer interface {
	AuthorizeEvidenceAction(ctx context.Context, tenantID, actorID, action, subjectKind, subjectID string) error
}

// Error kinds returned by Commands and Queries, wrapped around the original cause.
var (
	ErrUnauthenticated     = errors.New("evt: unauthenticated")
	ErrUnauthorized        = errors.New("evt: unauthorized")
	ErrNotFound            = errors.New("evt: not found")
	ErrConflict            = errors.New("evt: conflicts with the stored state")
	ErrIdempotencyConflict = errors.New("evt: command id reused with a different payload")
	ErrRejected            = errors.New("evt: rejected by business rules")
)
