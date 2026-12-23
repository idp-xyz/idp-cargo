package api

import (
	"context"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// Consolidation states.
const (
	StateOpen       = "OPEN"
	StateClosed     = "CLOSED"
	StateReconciled = "RECONCILED" // its physical facts are complete (ReconcileConsolidation)
	StateCancelled  = "CANCELLED"
)

// StageMain is the main carriage, the only stage a membership has in N1.
const StageMain = "MAIN"

// How a membership entry started and ended.
const (
	EntryAttached          = "ATTACHED"
	EntryTransferred       = "TRANSFERRED"
	EntryRefreshed         = "REFRESHED"
	EntryDetached          = "DETACHED"
	EntryShipmentCancelled = "SHIPMENT_CANCELLED"
)

// ConsolidationVersion is one immutable version of a consolidation: its route, schedule and state after a
// change, and why. The original plan stays visible after a rollover.
type ConsolidationVersion struct {
	Version          int
	Change           string // CREATED, AMENDED, CLOSED, REOPENED, CANCELLED, RECONCILED, RECONCILIATION_REOPENED (V2.133)
	State            string
	Origin           kernel.LocationCode
	Destination      kernel.LocationCode
	OriginIATA       string
	DestinationIATA  string
	LocationEdition  string
	PlannedDeparture time.Time
	HouseCutOff      time.Time
	Reason           string
	WrittenAt        time.Time // business time
	EnteredAt        time.Time // when PHY recorded it (T1)
}

// Member is a live house of a consolidation with the plan PHY verified and the scope it froze.
type Member struct {
	ShipmentID         string
	EntryNo            int
	MembershipRevision int64
	FULRevision        int64
	PlanVersion        int
	Packs              int64
	GrossWeight        kernel.Quantity
	Volume             kernel.Quantity // zero when the shipment declares none
	AttachedAt         time.Time
}

// PlannedULD is what a ULD unit was planned with: its deck and contour (empty: to be confirmed), the reference edition,
// the booking's capacity line and the airline's data version it was planned against (empty and 0 when none), and each
// figure with its source (REFERENCE, AIRLINE, BOOKING), the source's reference, whether it is verified, and a booking's
// basis of its total-gross limit.
type PlannedULD struct {
	Deck            string
	Contour         string
	Edition         string
	BookingID       string
	CapacityVersion int
	CapacityLine    int
	AirlinePartyID  string
	AirlineVersion  int
	Figures         []ULDFigure
	// Assignments are the ULD's assignments to a line of its booking since it was planned (V2.123), the latest in force.
	Assignments []ULDAssignment
}

// ULDAssignment is a ULD assigned to a line of a booking's capacity version.
type ULDAssignment struct {
	No              int
	BookingID       string
	CapacityVersion int
	CapacityLine    int
	By              string
	At              time.Time
	EnteredAt       time.Time
}

// ULDFigure is one figure of a ULD from a source (the reference data's names: MAX_GROSS_KG, TARE_KG, VOLUME_CM3,
// HEIGHT_MM, BASE_LENGTH_MM, BASE_WIDTH_MM, TARE_ALLOWANCE_KG; a booking's MAX_CARGO_KG), for a scope (ANY, MAIN_DECK,
// LOWER_DECK, CONTOUR_<code>).
type ULDFigure struct {
	Source    string
	Figure    string
	Scope     string
	Value     int64
	Reference string
	Verified  bool
	Basis     string `json:",omitempty"`
}

// PlannedLoadUnit is a load unit planned for a consolidation, with the limits of its type frozen from the equipment
// reference data (TEU in tenths; kilograms; cubic centimetres) and the edition. A unit is IN_USE while its stuffing is
// open, or opened again for rework (REWORK: its seal is broken and it is not sealed), and CLOSED once it is closed
// (sealed); a stuffing given up (CANCELLED) leaves the unit PLANNED again; removed units keep their number and say why.
type PlannedLoadUnit struct {
	UnitNo   int
	Kind     string // LoadUnitContainer, LoadUnitULD
	TypeCode string
	// ULD is a ULD's plan (V2.121), nil for a container (whose limits are the fields below).
	ULD              *PlannedULD `json:",omitempty"`
	TEUTenths        int
	MaxGrossKg       int64
	TareKg           int64
	CapacityCM3      int64
	EquipmentEdition string
	Status           string // UnitStatusPlanned, UnitStatusInUse (also while its stuffing is in REWORK), UnitStatusClosed or UnitStatusRemoved
	ExecutionID      string // the stuffing opened on the unit that is not cancelled; empty while none
	// ExecutionState is the state of that stuffing (the load execution states, such as OPEN, LOADING, ON_HOLD or CLOSED
	// or REWORK), empty while none is opened (or the stuffing was cancelled). ExecutionRevision is the revision of the
	// stuffing's own record, 0 while none is opened: it moves when the stuffing itself is written (opened, loading
	// started, a load, an unload, a hold, its release, the seal). It does not see what changes the unit's figures from
	// outside the stuffing: a lot measured again, more packs received of a lot, the consolidation reopened. For a
	// version of what the unit holds, use the digest of its UnitPackingList in the cost basis. A unit has at most one
	// stuffing that is not cancelled, and an execution id is never reused, so the pair of execution id and revision
	// never repeats: a unit stuffed again after the first stuffing was cancelled answers another execution id. After a
	// cancellation the unit answers no execution and revision 0 again, the pair it had before its first stuffing was
	// opened, until a new stuffing is opened: a reader keys on the execution id, not on the unit. Status and
	// ExecutionState are different things.
	ExecutionState    string
	ExecutionRevision int64
	PlannedAt         time.Time
	RemoveReason      string
	RemovedAt         time.Time
}

// Consolidation is a consolidation with its current version, its version history, its live houses and its
// planned load units. It carries no names and no carrier references.
type Consolidation struct {
	TenantID               string
	ConsolidationID        string
	Revision               int64
	Mode                   string
	Kind                   string
	OperatingLegalEntityID string
	State                  string
	Current                ConsolidationVersion
	Versions               []ConsolidationVersion
	Members                []Member
	LoadUnits              []PlannedLoadUnit // every unit planned, removed ones included (PHY V0.3)
}

// ConsolidationSnapshot is what ConsolMembership v1 tells of the consolidation a house is in.
type ConsolidationSnapshot struct {
	ConsolidationID        string
	Revision               int64
	Mode                   string
	Kind                   string
	OperatingLegalEntityID string
	State                  string
	Origin                 kernel.LocationCode
	Destination            kernel.LocationCode
	OriginIATA             string
	DestinationIATA        string
	LocationEdition        string
	PlannedDeparture       time.Time
	HouseCutOff            time.Time
}

// EntryPart is a part of a COM obligation version the house planned when PHY verified it.
type EntryPart struct {
	ObligationID      string
	ObligationVersion int64
	OrderID           string
	Packs             int64
	PackageType       string
	GrossWeight       kernel.Quantity
	Volume            kernel.Quantity
}

// MembershipEntry is one immutable entry of a house's membership ledger: the consolidation, the FUL revision
// and plan version PHY verified and the scope it froze, and, once ended, how and why.
type MembershipEntry struct {
	EntryNo         int
	ConsolidationID string
	Start           string // EntryAttached, EntryTransferred or EntryRefreshed
	PredecessorNo   int
	FULRevision     int64
	PlanVersion     int
	Packs           int64
	GrossWeight     kernel.Quantity
	Volume          kernel.Quantity
	Parts           []EntryPart
	AttachedAt      time.Time // business time
	EnteredAt       time.Time // when PHY recorded it (T1)
	End             string    // empty while live; EntryDetached, EntryTransferred, EntryRefreshed or EntryShipmentCancelled
	Reason          string
	EndedAt         time.Time
	SuccessorNo     int
	// ReworkExecutionID and ReworkNo name the rework of a sealed container in which the house was unloaded, when it
	// left a CLOSED consolidation by a detach or a transfer (V2.86); empty and 0 otherwise.
	ReworkExecutionID string
	ReworkNo          int
	// SplitFromShipmentID and SplitFromEntryNo (V2.127) name the house and entry a split shipment came from.
	SplitFromShipmentID string `json:",omitempty"`
	SplitFromEntryNo    int    `json:",omitempty"`
}

// ConsolMembership is ConsolMembership v1 (relationship 8, PHY -> FUL): a shipment's membership on its main
// carriage. When Live, Entry is the live entry and Consolidation the consolidation it is in; History holds
// every entry in order, the live one included. FUL records its attachment from it and never decides it.
type ConsolMembership struct {
	TenantID      string
	ShipmentID    string
	Stage         string
	Revision      int64
	Live          bool
	Entry         MembershipEntry
	Consolidation ConsolidationSnapshot
	History       []MembershipEntry
}

// GetConsolidation asks for a consolidation. TenantID must come from a verified principal.
type GetConsolidation struct {
	TenantID        string
	ConsolidationID string
}

// GetConsolMembership asks for a shipment's membership. A shipment never attached yields ErrNotFound.
type GetConsolMembership struct {
	TenantID   string
	ShipmentID string
}

// ListOpenConsolidations asks for OPEN consolidations for the attach screen, by planned departure. Empty
// filters match everything; DepartureFrom and DepartureUntil bound the planned departure as [from, until).
// Limit is 1 to 200; zero means 50. AndClosed lists the CLOSED ones too: every consolidation neither reconciled nor
// cancelled (V2.176: the worker enrolls them in its scheduled checks).
type ListOpenConsolidations struct {
	TenantID               string
	Mode                   string
	Origin                 kernel.LocationCode // UN/LOCODE as frozen on the consolidation
	Destination            kernel.LocationCode
	OperatingLegalEntityID string
	DepartureFrom          time.Time
	DepartureUntil         time.Time
	Limit                  int
	AndClosed              bool
	// After pages on (planned departure, id): with DepartureFrom, the consolidations departing then whose id is after it,
	// and those departing later (V2.176)
	After string
}

// ConsolidationSummary is a row of ListOpenConsolidations.
type ConsolidationSummary struct {
	ConsolidationID        string
	Revision               int64
	Mode                   string
	Kind                   string
	OperatingLegalEntityID string
	Origin                 kernel.LocationCode
	Destination            kernel.LocationCode
	OriginIATA             string
	DestinationIATA        string
	PlannedDeparture       time.Time
	HouseCutOff            time.Time
	LiveHouses             int
}

// ListReopenedReconciliations asks for the consolidations whose reconciliation was reopened and that are not reconciled
// again (V2.133, 验收标准_阶段5之后_重开对账 R5), as a work list: of one consolidation, else of those a shipment is a live
// house of, else of the tenant. Limit is 1 to 200; zero means 50.
type ListReopenedReconciliations struct {
	TenantID        string
	ConsolidationID string
	ShipmentID      string
	Limit           int
}

// ReopenedReconciliation is a row of ListReopenedReconciliations: the consolidation, its state (CLOSED, or OPEN when it
// was reopened since) and its latest reopen of the reconciliation.
type ReopenedReconciliation struct {
	ConsolidationID string
	State           string
	Version         int
	Reason          string
	ReopenedBy      string
	ReopenedAt      time.Time
}

// ListConditionChangesToSettle asks for the changes of condition waiting for another person's review or for a claim
// decision (V2.138), as a work list: of the lots of one consolidation's live houses, else of one shipment, else of the
// tenant, the earliest first. Limit is 1 to 200; zero means 50.
type ListConditionChangesToSettle struct {
	TenantID        string
	ConsolidationID string
	ShipmentID      string
	Limit           int
}

// ConditionToSettle is a row of ListConditionChangesToSettle: the lot and its shipment, the change, and what it waits for
// (REVIEW or CLAIM).
type ConditionToSettle struct {
	LotID      string
	ShipmentID string
	ChangeNo   int
	Packs      int64
	From       string
	To         string
	FoundAt    string
	RecordedBy string
	RecordedAt time.Time
	Awaiting   string
}

// What a change of condition waits for (V2.138).
const (
	AwaitingConditionReview = "REVIEW"
	AwaitingConditionClaim  = "CLAIM"
)

// ListUnstatedLoadLines asks for the live load lines loaded before V2.139 that state no combination, on lots holding
// packs in two or more (V2.139; the owner's twentieth decision, 3): their lots take no transfer until they are stated
// (StateLoadLineCondition). Of one consolidation, else of one shipment, else of the tenant. Limit is 1 to 200; zero
// means 50.
type ListUnstatedLoadLines struct {
	TenantID        string
	ConsolidationID string
	ShipmentID      string
	Limit           int
}

// UnstatedLoadLine is a row of ListUnstatedLoadLines: the line, its lot and shipment, its live packs, and the
// combinations its lot holds packs in.
type UnstatedLoadLine struct {
	ExecutionID     string
	LineNo          int
	ConsolidationID string
	LotID           string
	ShipmentID      string
	LivePacks       int64
	Conditions      []string
}

// ListLineCorrectionsToReview asks for the corrections of what load lines hold that wait for another person's review
// (V2.140): the workbench's to-dos, which do not block. Of one consolidation, else of one shipment, else of the tenant,
// the oldest first. Limit is 1 to 200; zero means 50.
type ListLineCorrectionsToReview struct {
	TenantID        string
	ConsolidationID string
	ShipmentID      string
	Limit           int
}

// LineCorrectionToReview is a row of ListLineCorrectionsToReview.
type LineCorrectionToReview struct {
	ExecutionID     string
	CorrectionNo    int
	LineNo          int
	ConsolidationID string
	LotID           string
	ShipmentID      string
	Packs           int64
	From            string
	To              string
	Reason          string
	RecordedBy      string
	RecordedAt      time.Time
}

// ConsolMembershipQueries is ConsolMembership v1, which FUL reads (relationship 8).
type ConsolMembershipQueries interface {
	GetConsolMembership(ctx context.Context, q GetConsolMembership) (ConsolMembership, error)
}

// Queries is PHY's read side for consolidations and their physical facts. An unknown consolidation yields
// ErrNotFound.
type Queries interface {
	ConsolMembershipQueries
	PhysicalCostBasisQueries
	GetConsolidation(ctx context.Context, q GetConsolidation) (Consolidation, error)
	ListOpenConsolidations(ctx context.Context, q ListOpenConsolidations) ([]ConsolidationSummary, error)
	ListReopenedReconciliations(ctx context.Context, q ListReopenedReconciliations) ([]ReopenedReconciliation, error) // (V2.133)
	ListConditionChangesToSettle(ctx context.Context, q ListConditionChangesToSettle) ([]ConditionToSettle, error)    // (V2.138)
	ListUnstatedLoadLines(ctx context.Context, q ListUnstatedLoadLines) ([]UnstatedLoadLine, error)                   // (V2.139)
	ListLineCorrectionsToReview(ctx context.Context, q ListLineCorrectionsToReview) ([]LineCorrectionToReview, error) // (V2.140)
	PhysicalQueries
}
