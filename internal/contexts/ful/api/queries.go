package api

import (
	"context"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// Shipment statuses.
const (
	StatusDraft     = "DRAFT"
	StatusPlanned   = "PLANNED"
	StatusCancelled = "CANCELLED"
)

// ObligationRef is a COM obligation version a shipment plans, with the order it belongs to.
type ObligationRef struct {
	ObligationID      string
	ObligationVersion int64
	OrderID           string
}

// ShipmentPlanSnapshot is ShipmentPlanSnapshot v1: the current plan of a shipment, for BOOK and later
// steps. The cargo scope is the sum of the planned parts, which a cancelled shipment no longer has.
// It carries no names (MD-05) and never asserts loading or delivery.
type ShipmentPlanSnapshot struct {
	TenantID         string
	ShipmentID       string
	Revision         int64
	Status           string // StatusDraft, StatusPlanned or StatusCancelled
	PlanVersion      int
	ConfirmedVersion int // the latest confirmed plan version, 0 if none
	CustomerPartyID  string
	LegalEntityID    string
	TransportMode    string
	Origin           kernel.LocationCode
	Destination      kernel.LocationCode
	DepartureWindow  kernel.ValidityInterval
	Packs            int64
	GrossWeight      kernel.Quantity
	Volume           kernel.Quantity // zero when the obligations declare none
	Obligations      []ObligationRef
	PlannedAt        time.Time // when the current plan version was written
}

// PlannedPart is the part of a COM obligation version a shipment plans (F1): its packs, gross weight and
// volume, and what COM committed for the whole obligation.
type PlannedPart struct {
	ObligationID      string
	ObligationVersion int64
	OrderID           string
	Packs             int64
	GrossWeight       kernel.Quantity
	Volume            kernel.Quantity // zero when the obligation declares none
	ObligationPacks   int64
	ObligationWeight  kernel.Quantity
	ObligationVolume  kernel.Quantity
}

// ShipmentPlanSnapshotV2 is ShipmentPlanSnapshot v1 with the part of each obligation the shipment plans
// (F1). In v1 the obligations are listed without their parts; the scope is the sum of the parts in both.
type ShipmentPlanSnapshotV2 struct {
	TenantID         string
	ShipmentID       string
	Revision         int64
	Status           string // StatusDraft, StatusPlanned or StatusCancelled
	PlanVersion      int
	ConfirmedVersion int // the latest confirmed plan version, 0 if none
	CustomerPartyID  string
	LegalEntityID    string
	TransportMode    string
	ContainerMode    string // N1-PHY OD-9; empty when not planned
	Origin           kernel.LocationCode
	Destination      kernel.LocationCode
	DepartureWindow  kernel.ValidityInterval
	Packs            int64
	GrossWeight      kernel.Quantity
	Volume           kernel.Quantity // zero when the obligations declare none
	Parts            []PlannedPart   // none once cancelled
	PlannedAt        time.Time       // when the current plan version was written
	// Since FUL V0.3 (F2, option 4): the IATA airport codes of an AIR route, which air waybills and messages
	// use, and the edition of the location reference data the route was resolved with; empty for plan versions
	// written before V0.3. EnteredAt is when FUL recorded the current plan version (T1), zero before V0.3.
	OriginIATA      string
	DestinationIATA string
	LocationEdition string
	EnteredAt       time.Time
	// Confirmations are the plan's confirmations, in order (since V2.143, for the milestones): the plan version each
	// confirmed, when (business time) and when FUL recorded it (T1).
	Confirmations []PlanConfirmation `json:",omitempty"`
}

// PlanConfirmation is one confirmation of a shipment's plan.
type PlanConfirmation struct {
	PlanVersion int
	ConfirmedAt time.Time
	EnteredAt   time.Time
}

// GetShipmentPlanSnapshot asks for a shipment's current plan. TenantID must come from a verified
// principal.
type GetShipmentPlanSnapshot struct {
	TenantID   string
	ShipmentID string
}

// StageMain is the main carriage of a shipment's route, the only stage FUL V0.4 executes in the China export
// slice (N1).
const StageMain = "MAIN"

// LoadIntentPart is the part of a COM obligation version a shipment intends to load, with the package type
// COM recorded for the obligation.
type LoadIntentPart struct {
	ObligationID      string
	ObligationVersion int64
	OrderID           string
	Packs             int64
	PackageType       string // UN/ECE Recommendation 21, such as CT for cartons
	GrossWeight       kernel.Quantity
	Volume            kernel.Quantity // zero when the obligation declares none
	GoodsDescription  string          // the order line's goods description; empty for parts planned before FUL kept it
}

// LoadIntent is LoadIntent v1 (relationship 7, FUL -> PHY): what a shipment intends to load on its main
// carriage, read by PHY before it attaches the shipment to a consolidation and again before it closes one. It
// is an intent, never a loading fact, and carries no names (MD-05). ConsolidationID is the consolidation FUL
// recorded the shipment attached to on the stage, with the PHY membership entry; empty when none. PHY compares
// PlanVersion, not Revision, with what it verified: recording the attachment moves the revision, not the plan.
type LoadIntent struct {
	TenantID         string
	ShipmentID       string
	Revision         int64
	Status           string // StatusDraft, StatusPlanned or StatusCancelled
	PlanVersion      int
	ConfirmedVersion int
	CustomerPartyID  string
	LegalEntityID    string
	TransportMode    string
	ContainerMode    string // N1-PHY OD-9: LCL or FCL on SEA, LOOSE on AIR; empty when not planned
	Origin           kernel.LocationCode
	Destination      kernel.LocationCode
	OriginIATA       string
	DestinationIATA  string
	LocationEdition  string
	DepartureWindow  kernel.ValidityInterval
	// AgreedWindow (V2.114) is the window the customer agreed to (V2.110): DepartureWindow widened to the departures the
	// customer accepted. PHY admits a house to a consolidation by it.
	AgreedWindow      kernel.ValidityInterval
	Packs             int64
	GrossWeight       kernel.Quantity
	Volume            kernel.Quantity
	Parts             []LoadIntentPart // none once cancelled
	Stage             string           // StageMain
	ConsolidationID   string
	MembershipEntryNo int
	// ConfirmedAt is when the plan was last confirmed, and MeasuredAt when FUL last took PHY's load evidence (V2.189):
	// what reads the plan or its measures is not dated before them. Zero when there is none.
	ConfirmedAt time.Time
	MeasuredAt  time.Time
}

// AirOperationPlan is AirOperationPlan v1 (relationship 9, FUL -> AIR): a shipment's plan as AIR needs it to
// associate the house with the master waybill of its consolidation: the plan with its parts and package types,
// and the consolidation FUL recorded the shipment attached to, with the PHY membership entry and revision
// (decision N1-PHY OD-2, option A: membership and measures reach AIR through FUL). Packs, GrossWeight and Volume
// are planned. Once FUL recorded PHY's evidence (EvidenceVersion > 0) it relays the measures: MeasuredBasis
// TENDERED with what was tendered in the attached consolidation at the lots' latest measures, else RECEIVED with
// the lots' latest measures once every lot completed receipt, else empty; with the security state of the cargo
// and the execution status. It carries no names.
type AirOperationPlan struct {
	TenantID        string
	ShipmentID      string
	Revision        int64
	Status          string
	PlanVersion     int
	CustomerPartyID string
	LegalEntityID   string
	TransportMode   string
	Origin          kernel.LocationCode
	Destination     kernel.LocationCode
	OriginIATA      string
	DestinationIATA string
	LocationEdition string
	DepartureWindow kernel.ValidityInterval
	// AgreedWindow (V2.110) is the window the customer agreed to: DepartureWindow widened to the departures the customer
	// accepted (RecordCustomerDateAnswer). AIR and SEA hold the house to it.
	AgreedWindow       kernel.ValidityInterval
	Packs              int64
	GrossWeight        kernel.Quantity
	Volume             kernel.Quantity
	Parts              []LoadIntentPart // none once cancelled
	Stage              string
	ConsolidationID    string // empty when FUL records no attachment on the stage
	MembershipEntryNo  int
	MembershipRevision int64
	// CarrierBookingID, CarrierCapacityVersion and CarrierLine are the booking line FUL links the shipment's main carriage
	// to now (V2.129: AIR flies the house on it); empty when it is linked to none, or to a booking of another consolidation.
	CarrierBookingID       string `json:",omitempty"`
	CarrierCapacityVersion int    `json:",omitempty"`
	CarrierLine            int    `json:",omitempty"`
	// FUL V0.4, from PHY's verified evidence
	EvidenceVersion     int
	ExecutionStatus     string // NOT_STARTED, PARTIALLY_DEPARTED, DEPARTED, PARTIALLY_ARRIVED, ARRIVED
	MeasuredBasis       string // "", MeasuredReceived or MeasuredTendered
	MeasuredPacks       int64
	MeasuredGrossWeight kernel.Quantity
	MeasuredVolume      kernel.Quantity
	SecurityStatus      string // "", SecurityPending, SecurityCleared or SecurityFailed
	Screenings          []SecurityScreening
	// ULDs (V2.130; 验收标准 八.6, 八.6c 1, 八.6e) are the completed ULDs of the attached consolidation with packs of the
	// shipment, from the latest evidence version: AIR's master takes its weights from them. Empty when none.
	ULDs []HouseULD `json:",omitempty"`
	// OpenULDPieces (V2.130; 八.6e 1) are the shipment's pieces on ULDs of that consolidation being built, reopened or
	// reworked: AIR's master is not finalized on them.
	OpenULDPieces int64 `json:",omitempty"`
}

// OceanOperationPlan is OceanOperationPlan v1 (relationship 10, FUL -> SEA): a SEA shipment's plan as SEA needs it to
// associate the house with the bill of its consolidation (decision N1-PHY OD-2, option A: membership, measures and
// stuffing reach SEA through FUL): the plan with its container mode and its parts, their package types and goods
// descriptions, and the consolidation FUL recorded the shipment attached to, with the PHY membership entry and
// revision. Packs, GrossWeight and Volume are planned. Once FUL recorded PHY's evidence (EvidenceVersion > 0) it
// relays the measures (MeasuredBasis as in AirOperationPlan v1), the execution status, and the sealed containers of
// the attached consolidation with the shipment's packs in them (Stuffings, PHY V0.3; evidence versions recorded
// before V2.60 carry none until FUL records the evidence again). It carries no names. Like AirOperationPlan v1 it
// answers any shipment, with its TransportMode, so that SEA can end the association of a house planned elsewhere.
type OceanOperationPlan struct {
	TenantID        string
	ShipmentID      string
	Revision        int64
	Status          string
	PlanVersion     int
	CustomerPartyID string
	LegalEntityID   string
	TransportMode   string // ModeSea
	ContainerMode   string // N1-PHY OD-9: LCL or FCL; empty when not planned
	Origin          kernel.LocationCode
	Destination     kernel.LocationCode
	LocationEdition string
	DepartureWindow kernel.ValidityInterval
	// AgreedWindow (V2.110) is the window the customer agreed to: DepartureWindow widened to the departures the customer
	// accepted (RecordCustomerDateAnswer). AIR and SEA hold the house to it.
	AgreedWindow       kernel.ValidityInterval
	Packs              int64
	GrossWeight        kernel.Quantity
	Volume             kernel.Quantity
	Parts              []LoadIntentPart // none once cancelled
	Stage              string
	ConsolidationID    string // empty when FUL records no attachment on the stage
	MembershipEntryNo  int
	MembershipRevision int64
	// From PHY's verified evidence
	EvidenceVersion     int
	ExecutionStatus     string
	MeasuredBasis       string // "", MeasuredReceived or MeasuredTendered
	MeasuredPacks       int64
	MeasuredGrossWeight kernel.Quantity
	MeasuredVolume      kernel.Quantity
	Stuffings           []ContainerStuffing
}

// ContainerStuffing is a sealed container of the attached consolidation with the shipment's live packs in it, as
// PHY verified them (lines measured for themselves as measured, apportioned lines at their lot's latest
// measurement): PHY's stuffing (load execution) and planned unit with its ISO 6346 size-type, PHY's load lines of
// the shipment with live packs in it (with ExecutionID, the PHY evidence ids), and the seal PHY recorded as the
// stuffing's closing evidence: its number, the SHA-256 of its document when given, and when it was applied. The
// container's number and plate data are SEA's.
type ContainerStuffing struct {
	ExecutionID string
	LoadUnitNo  int
	TypeCode    string
	Packs       int64
	GrossWeight kernel.Quantity
	Volume      kernel.Quantity
	LineNos     []int
	Seal        string
	SealSHA256  string
	SealedAt    time.Time
}

// OceanOperationPlanQueries is FUL's OceanOperationPlan v1 for SEA. An unknown shipment yields ErrNotFound.
type OceanOperationPlanQueries interface {
	GetOceanOperationPlan(ctx context.Context, q GetShipmentPlanSnapshot) (OceanOperationPlan, error)
}

// OceanEvidenceCurrency is OceanEvidenceCurrency v1 (relationship 10, FUL -> SEA): whether the load evidence FUL
// recorded of a shipment is PHY's current one. NewVersionDue is true when RecordVerifiedLoadEvidence would record a
// new evidence version now: PHY's evidence differs from FUL's latest recorded one by the comparison that command
// makes (the digest, the execution status and the packs final for planning), read for the consolidation FUL records
// the shipment attached to. It is false when FUL is current, and for a cancelled shipment, which that command refuses
// and records nothing for (Status says CANCELLED). A shipment with no evidence recorded yet has a version due, even
// where PHY's evidence is empty: the command records an empty first version. Revision and EvidenceVersion are what
// FUL held when it answered. The answer carries no names and is read without a lock.
type OceanEvidenceCurrency struct {
	TenantID        string
	ShipmentID      string
	Revision        int64
	Status          string
	EvidenceVersion int
	NewVersionDue   bool
}

// OceanEvidenceQueries is FUL's OceanEvidenceCurrency v1 for SEA. An unknown shipment yields ErrNotFound.
type OceanEvidenceQueries interface {
	GetOceanEvidenceCurrency(ctx context.Context, q GetShipmentPlanSnapshot) (OceanEvidenceCurrency, error)
}

// OceanOperationQueries is what SEA reads of FUL: the plan of a shipment and whether FUL's evidence of it is current.
type OceanOperationQueries interface {
	OceanOperationPlanQueries
	OceanEvidenceQueries
}

// SecurityScreening is a lot's latest screening result as PHY recorded it: external evidence of the screening
// party (the airport security station), its method code, reference and time.
type SecurityScreening struct {
	LotID      string
	Outcome    string
	Screener   string
	Method     string
	Reference  string
	ScreenedAt time.Time
}

// Measure bases, security states and execution statuses of AirOperationPlan v1.
const (
	MeasuredReceived = "RECEIVED"
	MeasuredTendered = "TENDERED"

	SecurityPending = "PENDING"
	SecurityCleared = "CLEARED"
	SecurityFailed  = "FAILED"

	ExecutionNotStarted        = "NOT_STARTED"
	ExecutionPartiallyDeparted = "PARTIALLY_DEPARTED"
	ExecutionDeparted          = "DEPARTED"
	ExecutionPartiallyArrived  = "PARTIALLY_ARRIVED"
	ExecutionArrived           = "ARRIVED"
)

// AirOperationPlanQueries is FUL's AirOperationPlan v1 for AIR. An unknown shipment yields ErrNotFound.
type AirOperationPlanQueries interface {
	GetAirOperationPlan(ctx context.Context, q GetShipmentPlanSnapshot) (AirOperationPlan, error)
	// GetAirEvidenceCurrency tells whether FUL's latest evidence of the shipment is PHY's current one (V2.130; 八.6e 1),
	// as GetOceanEvidenceCurrency does for SEA.
	GetAirEvidenceCurrency(ctx context.Context, q GetShipmentPlanSnapshot) (OceanEvidenceCurrency, error)
}

// LoadIntentQueries is FUL's LoadIntent v1 for PHY (FUL V0.4). An unknown shipment yields ErrNotFound.
type LoadIntentQueries interface {
	GetLoadIntent(ctx context.Context, q GetShipmentPlanSnapshot) (LoadIntent, error)
}

// Queries is FUL's read side for other contexts. An unknown shipment yields ErrNotFound.
type Queries interface {
	GetShipmentPlanSnapshot(ctx context.Context, q GetShipmentPlanSnapshot) (ShipmentPlanSnapshot, error)
	GetShipmentPlanSnapshotV2(ctx context.Context, q GetShipmentPlanSnapshot) (ShipmentPlanSnapshotV2, error)
}

// GetShipmentExecution asks for a shipment's execution next to its plan (V2.110).
type GetShipmentExecution struct {
	TenantID   string
	ShipmentID string
}

// CapacityLeg is a confirmed leg of a capacity link: the carrier's flight or vessel and voyage, the loading and
// discharge places, and the carrier's estimated departure and arrival (ETA zero when the carrier gave none).
type CapacityLeg struct {
	Loading   kernel.LocationCode
	Discharge kernel.LocationCode
	Flight    string
	Vessel    string
	Voyage    string
	ETD       time.Time
	ETA       time.Time
}

// CapacityLink is one link of the main carriage to a booking's capacity, with the customer's answers to it.
// OutsideWindow says whether its first departure lies outside the plan's departure window as it is now.
type CapacityLink struct {
	LinkNo           int
	PlanVersion      int // the plan version it was made under
	BookingID        string
	BookingRevision  int64
	ConsolidationID  string
	CapacityVersion  int
	Line             int
	CarrierReference string
	Legs             []CapacityLeg
	OutsideWindow    bool
	Answers          []DateAnswer
	LinkedBy         string
	LinkedAt         time.Time
}

// DateAnswer is the customer's answer to a link's departure outside the window, with the window it answered; it
// counts while the plan's window is that one (Counts).
type DateAnswer struct {
	AnswerNo    int
	Answer      string
	EvidenceRef string
	Window      kernel.ValidityInterval
	Counts      bool
	AnsweredBy  string
	AnsweredAt  time.Time
}

// ShipmentExecution is a shipment's execution next to its plan: the plan's departure window and the window the
// customer agreed to, the current consol attachment, the capacity links, whether the current link awaits the
// customer's answer (or was refused), and what PHY's latest verified evidence shows.
type ShipmentExecution struct {
	TenantID         string
	ShipmentID       string
	Revision         int64
	Status           string
	PlanVersion      int
	TransportMode    string
	DepartureWindow  kernel.ValidityInterval
	AgreedWindow     kernel.ValidityInterval
	ConsolidationID  string // empty when FUL records no attachment on the main carriage
	Links            []CapacityLink
	CurrentLink      int  // 0 when the shipment has none
	AwaitingCustomer bool // the current link departs outside the agreed window
	Refused          bool // and the customer's answer that counts refused it
	PlannedPacks     int64
	ExecutionStatus  string
	EvidenceVersion  int
	DepartedPacks    int64
	ArrivedPacks     int64
	OffloadedPacks   int64
	// Flights (V2.111) are the shipment's pieces on each flight or voyage, as PHY attributes the carrier's evidence;
	// AwaitingLaterFlight is the pieces offloaded and not departed since.
	Flights             []FlightPieces
	AwaitingLaterFlight int64
}

// FlightPieces are a shipment's departed, arrived and offloaded pieces on one flight or voyage (an air flight with its
// date, such as MU587/02DEC).
type FlightPieces struct {
	Transport string
	Departed  int64
	Arrived   int64
	Offloaded int64
}

// ListPiecesAwaitingFlight asks for the shipments with pieces offloaded and not departed since, for a work list: of one
// consolidation they are attached to, or of the tenant when ConsolidationID is empty; at most 200, by shipment id.
type ListPiecesAwaitingFlight struct {
	TenantID        string
	ConsolidationID string
}

// PiecesAwaitingFlight is a row of ListPiecesAwaitingFlight.
type PiecesAwaitingFlight struct {
	ShipmentID      string
	Revision        int64
	ConsolidationID string
	Pieces          int64 // offloaded and not departed since
	PlannedPacks    int64
	DepartedPacks   int64
	OffloadedPacks  int64
	Flights         []FlightPieces
}

// ListDateChangesAwaitingCustomer asks for the shipments whose current capacity link departs outside the window the
// customer agreed to, for a work list: of one consolidation they are attached to, or of the tenant when
// ConsolidationID is empty; at most 200, by shipment id.
type ListDateChangesAwaitingCustomer struct {
	TenantID        string
	ConsolidationID string
}

// DateChangeAwaitingCustomer is a row of ListDateChangesAwaitingCustomer.
type DateChangeAwaitingCustomer struct {
	ShipmentID      string
	Revision        int64
	ConsolidationID string
	LinkNo          int
	BookingID       string
	Departure       time.Time
	AgreedWindow    kernel.ValidityInterval
	Refused         bool
}

// ExecutionQueries are FUL's reads of a shipment's execution (V2.110).
type ExecutionQueries interface {
	GetShipmentExecution(ctx context.Context, q GetShipmentExecution) (ShipmentExecution, error)
	ListDateChangesAwaitingCustomer(ctx context.Context, q ListDateChangesAwaitingCustomer) ([]DateChangeAwaitingCustomer, error)
	ListPiecesAwaitingFlight(ctx context.Context, q ListPiecesAwaitingFlight) ([]PiecesAwaitingFlight, error)
}

// GetExecutionOperation asks for a one-step operation's record (V2.114).
type GetExecutionOperation struct {
	TenantID    string
	OperationID string
}

// ListExecutionOperations lists one-step operations by id after After, at most Limit (1 to 100, default 50): of one
// State, one consolidation (either side of a change) or one shipment when given. The to-do list asks for the STOPPED
// and the RUNNING ones.
type ListExecutionOperations struct {
	TenantID        string
	State           string
	ConsolidationID string
	ShipmentID      string
	After           string
	Limit           int
}

// ExecutionOperation is a one-step operation's record: what was asked, by whom, the steps and how far each went, and
// NextStep, the first step not done (0 when every step is), where a STOPPED operation stopped.
type ExecutionOperation struct {
	TenantID          string
	OperationID       string
	Revision          int64
	Kind              string
	State             string
	RequestSHA256     string
	Request           string `json:",omitempty"` // the request as asked, a JSON object (V2.189); none on one recorded before
	RequestedBy       string
	RequestedAt       time.Time
	ConsolidationID   string
	ToConsolidationID string
	BookingID         string
	ToBookingID       string `json:",omitempty"` // a split's target booking (V2.136, SP-L2)
	Shipments         []string
	Steps             []ExecutionOperationStep
	NextStep          int
	AbandonedBy       string
	AbandonedOnBehalf bool // abandoned by someone other than whoever asked for it (since V2.116)
	AbandonReason     string
	AbandonedAt       time.Time
}

// ExecutionOperationStep is a step of a one-step operation: the module, command and subject, its state and attempt,
// the command issued for it (id and payload) and for whom, and the module's refusal of the latest attempt.
type ExecutionOperationStep struct {
	No        int
	Module    string
	Command   string
	Subject   string
	State     string
	Attempt   int
	CommandID string
	Payload   string
	IssuedBy  string
	IssuedAt  time.Time
	Refusal   string
	ChangedAt time.Time
}

type ExecutionOperationQueries interface {
	GetExecutionOperation(context.Context, GetExecutionOperation) (ExecutionOperation, error)
	ListExecutionOperations(context.Context, ListExecutionOperations) ([]ExecutionOperation, error)
}

// HouseULD is a handed-over ULD with packs of the shipment, as PHY reports it (V2.130): its number, type and owner, its
// tare and nets, the gross weighed with them and the cargo weight in force, its completion's chargeable weight, whether
// that weight still covers its content, its live pieces of every house, and the shipment's pieces and allotted weight on
// it.
type HouseULD struct {
	ExecutionID  string
	Number       string
	Type         string
	Owner        string
	TareKg       int64
	NetsKg       int64
	GrossKg      int64
	CargoKg      int64
	ChargeableKg int64
	WeightCovers bool
	Pieces       int64
	HousePieces  int64
	HouseWeight  kernel.Quantity
	HouseVolume  kernel.Quantity // zero when PHY measured none
}

// ListShipmentsToDepart asks for the shipments planned of which nothing has departed yet, by id after After, at most
// Limit (1 to 100; 0 means 100), with the orders they plan; of ShipmentIDs (at most 100) only, when given: for the
// to-do list of the customs cases (V2.148), which looks for those of an order needing an export declaration that has
// no customs case.
type ListShipmentsToDepart struct {
	TenantID    string
	ShipmentIDs []string
	After       string
	Limit       int
}

// ShipmentToDepart is a row of ListShipmentsToDepart: the orders of the obligations the shipment plans now.
type ShipmentToDepart struct {
	ShipmentID    string
	LegalEntityID string
	OrderIDs      []string
}

// DepartureQueries are FUL's reads of the shipments still to depart (V2.148).
type DepartureQueries interface {
	ListShipmentsToDepart(ctx context.Context, q ListShipmentsToDepart) ([]ShipmentToDepart, error)
}
