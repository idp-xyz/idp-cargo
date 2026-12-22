package domain

import "time"

// EVT's terms, as its api package publishes them (a test of the module holds the two to each other): the domain
// depends on the standard library and the kernel only.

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
	// V2.164: finance, of a shipment: its freight jobs all closed (FIN)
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
