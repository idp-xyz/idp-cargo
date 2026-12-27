package api

import (
	"context"
	"strings"
	"time"
)

// CUS V2.155, screening (验收标准_阶段7_报关与舱单.md 六 "V2.153：筛查", 三 6, 二十一; the owner's thirty-fifth decision 3
// and 4). A tenant's lists in versions (imported by a compliance person, made active by another); a case per trading
// party and per address an order overrides, screened against the active versions; a hold released by a compliance
// person (not the order's operator; a HIGH match reviewed by another) or the hit confirmed with its report. The
// compliance actions are granted by name only. This version screens and tells; V2.156 blocks.

// List kinds, statuses, levels, outcomes, subjects, decisions and reports.
const (
	ListCNExportControl      = "CN_EXPORT_CONTROL"
	ListCNExportControlWatch = "CN_EXPORT_CONTROL_WATCH"
	ListCNUnreliableEntity   = "CN_UNRELIABLE_ENTITY"
	ListCNCountermeasure     = "CN_COUNTERMEASURE"
	ListUS                   = "US_LIST"
	ListEU                   = "EU_LIST"

	ListImported   = "IMPORTED"
	ListActive     = "ACTIVE"
	ListSuperseded = "SUPERSEDED"

	MatchHigh   = "HIGH"
	MatchMedium = "MEDIUM"
	MatchLow    = "LOW"

	SubjectParty        = "PARTY"
	SubjectOrderAddress = "ORDER_ADDRESS"

	ScreeningClear         = "CLEAR"
	ScreeningHint          = "HINT"
	ScreeningHeld          = "HELD"
	ScreeningPendingReview = "PENDING_REVIEW"
	ScreeningReleased      = "RELEASED"
	ScreeningConfirmed     = "CONFIRMED_HIT"

	DecisionRelease = "RELEASE"
	DecisionReview  = "REVIEW"
	DecisionConfirm = "CONFIRM"

	ReportMade        = "REPORTED"
	ReportNotRequired = "NOT_REQUIRED"
)

// Actions: the compliance actions by name only; screening a subject is the worker's (and the compliance staff's).
const (
	ActionImportScreeningList   = "ImportScreeningList"
	ActionVerifyScreeningList   = "VerifyScreeningList"
	ActionReleaseScreeningHold  = "ReleaseScreeningHold"
	ActionReviewScreeningHold   = "ReviewScreeningRelease"
	ActionConfirmScreeningHit   = "ConfirmScreeningHit"
	ActionScreenSubjects        = "ScreenSubjects"
	ActionReadScreening         = "ReadScreening"
	ScreeningRescreenWindowDays = 120
)

// Events of screening: they name the list or the case only, never a name or an identifier.
const (
	ScreeningListVersionImported = "ScreeningListVersionImported.v1"
	ScreeningListVersionVerified = "ScreeningListVersionVerified.v1"
	PartyScreened                = "PartyScreened.v1"
	ScreeningDecided             = "ScreeningDecided.v1"
)

// ScreeningListEntry is an entry as the list states it.
type ScreeningListEntry struct {
	Name        string
	Aliases     []string `json:",omitzero"`
	Identifiers []string `json:",omitzero"`
	Country     string   `json:",omitzero"`
	Raw         string   `json:",omitzero"`
}

// ImportScreeningList records a version of a list (creating the list with its kind and title the first time): where it
// came from, when it was taken, the file's digest and its entries as the list states them.
type ImportScreeningList struct {
	CommandID   string
	TenantID    string
	ActorID     string
	ListID      string
	Kind        string
	Title       string
	SourceURL   string
	RetrievedAt time.Time
	SHA256      string
	Entries     []ScreeningListEntry
	OccurredAt  time.Time
}

// VerifyScreeningList makes the imported version active, by another compliance person; the active one is superseded.
type VerifyScreeningList struct {
	CommandID  string
	TenantID   string
	ActorID    string
	ListID     string
	Version    int
	OccurredAt time.Time
}

// ScreenParty screens an ORG party as it stands; ScreenOrder each address the order overrides; RescreenAll every
// trading party in force and the order addresses screened in the last 120 days (a list's new version).
type (
	ScreenParty struct {
		CommandID  string
		TenantID   string
		ActorID    string
		PartyID    string
		Reason     string
		OccurredAt time.Time
	}
	ScreenOrder struct {
		CommandID  string
		TenantID   string
		ActorID    string
		OrderID    string
		Reason     string
		OccurredAt time.Time
	}
	// RescreenAll screens a batch of what is not screened against the lists' active versions (二十四 1): the cases whose
	// latest run read other versions, then a page of ORG's trading parties never screened, from After; each subject in
	// a transaction of its own; at most Limit (default and at most 100) subjects. Called again with the answer's Next
	// while it answers More.
	RescreenAll struct {
		CommandID  string
		TenantID   string
		ActorID    string
		Reason     string
		After      string `json:",omitzero"`
		Limit      int    `json:",omitzero"`
		OccurredAt time.Time
	}
)

// ReleaseScreeningHold, ReviewScreeningRelease and ConfirmScreeningHit decide on a case's latest run.
type (
	ReleaseScreeningHold struct {
		CommandID        string
		TenantID         string
		ActorID          string
		CaseID           string
		ExpectedRevision int64
		Reason           string
		Basis            string
		OccurredAt       time.Time
	}
	ReviewScreeningRelease struct {
		CommandID        string
		TenantID         string
		ActorID          string
		CaseID           string
		ExpectedRevision int64
		Reason           string
		OccurredAt       time.Time
	}
	ConfirmScreeningHit struct {
		CommandID        string
		TenantID         string
		ActorID          string
		CaseID           string
		ExpectedRevision int64
		Reason           string
		Report           string
		ReportDetail     string
		OccurredAt       time.Time
	}
)

// ScreeningResult answers a screening command.
type ScreeningResult struct {
	CommandID string
	ListID    string   `json:",omitzero"`
	Version   int      `json:",omitzero"`
	CaseID    string   `json:",omitzero"`
	Revision  int64    `json:",omitzero"`
	Status    string   `json:",omitzero"`
	Cases     []string `json:",omitzero"`
	// RescreenAll's: ORG's next page of trading parties, and whether more is to screen
	Next string `json:",omitzero"`
	More bool   `json:",omitzero"`
}

// ScreeningListVersionView is a list version, with its entries when asked.
type ScreeningListVersionView struct {
	Version     int
	SourceURL   string
	RetrievedAt time.Time
	SHA256      string
	Status      string
	Entries     int
	ImportedBy  string
	ImportedAt  time.Time
	VerifiedBy  string    `json:",omitzero"`
	VerifiedAt  time.Time `json:",omitzero"`
}

// ScreeningList is a list with its versions.
type ScreeningList struct {
	ListID   string
	Kind     string
	Title    string
	Holds    bool
	Revision int64
	Versions []ScreeningListVersionView
}

// ScreeningListEntries is a page of a version's entries; Next is the After of the next page, empty on the last (V2.196).
type ScreeningListEntries struct {
	Items []ScreeningListEntryView
	Next  string
}

// ScreeningListEntryView is an entry of a version, by its number.
type ScreeningListEntryView struct {
	EntryNo     int
	Name        string
	Aliases     []string `json:",omitzero"`
	Identifiers []string `json:",omitzero"`
	Country     string   `json:",omitzero"`
	Raw         string   `json:",omitzero"`
}

// ScreeningMatch is a match of a run.
type ScreeningMatch struct {
	ListID    string
	Kind      string
	Version   int
	EntryNo   int
	EntryName string `json:",omitzero"` // in the compliance staff's reads of cases
	Level     string
	Holds     bool
	On        string
}

// ScreeningRunView is a run.
type ScreeningRunView struct {
	No          int
	Reason      string
	Name        string
	Identifiers []string `json:",omitzero"`
	Country     string   `json:",omitzero"`
	Operator    string   `json:",omitzero"` // an order's address: who entered it, who may not release it
	Outcome     string
	Matches     []ScreeningMatch
	By          string
	At          time.Time
}

// ScreeningDecisionView is a decision.
type ScreeningDecisionView struct {
	No           int
	RunNo        int
	Kind         string
	Reason       string
	Basis        string `json:",omitzero"`
	Report       string `json:",omitzero"`
	ReportDetail string `json:",omitzero"`
	By           string
	At           time.Time
}

// ScreeningCase is a subject's case.
type ScreeningCase struct {
	CaseID      string
	Revision    int64
	SubjectKind string
	SubjectID   string
	OrderID     string `json:",omitzero"`
	Status      string
	Holds       bool
	HeldSince   time.Time `json:",omitzero"` // the first run of the present hold: held ever since (V2.196)
	Runs        []ScreeningRunView
	Decisions   []ScreeningDecisionView
}

// Queries of screening.
type (
	GetScreeningList   struct{ TenantID, ListID string }
	ListScreeningLists struct{ TenantID string }
	GetScreeningCase   struct{ TenantID, CaseID string }
	// ListScreeningEntries reads the entries of a version, by their number, from After: what another compliance person
	// checks against the source before making it active (V2.196). Text narrows them to those whose name, an alias or an
	// identifier holds it.
	ListScreeningEntries struct {
		TenantID string
		ListID   string
		Version  int
		Text     string
		After    string
		Limit    int
	}
	// ListScreeningHolds lists the cases held, pending review or confirmed, the longest held first and the confirmed
	// after those to decide: the compliance staff's list.
	ListScreeningHolds struct {
		TenantID string
		Limit    int
	}
	// ListScreeningOfSubjects answers the cases of parties and of orders' addresses (the gate's read, V2.156).
	ListScreeningOfSubjects struct {
		TenantID string
		PartyIDs []string
		OrderIDs []string
	}
)

// ScreeningCommands and ScreeningQueries are CUS's screening.
type ScreeningCommands interface {
	ImportScreeningList(ctx context.Context, cmd ImportScreeningList) (ScreeningResult, error)
	VerifyScreeningList(ctx context.Context, cmd VerifyScreeningList) (ScreeningResult, error)
	ScreenParty(ctx context.Context, cmd ScreenParty) (ScreeningResult, error)
	ScreenOrder(ctx context.Context, cmd ScreenOrder) (ScreeningResult, error)
	RescreenAll(ctx context.Context, cmd RescreenAll) (ScreeningResult, error)
	ReleaseScreeningHold(ctx context.Context, cmd ReleaseScreeningHold) (ScreeningResult, error)
	ReviewScreeningRelease(ctx context.Context, cmd ReviewScreeningRelease) (ScreeningResult, error)
	ConfirmScreeningHit(ctx context.Context, cmd ConfirmScreeningHit) (ScreeningResult, error)
}

type ScreeningQueries interface {
	GetScreeningList(ctx context.Context, q GetScreeningList) (ScreeningList, error)
	ListScreeningLists(ctx context.Context, q ListScreeningLists) ([]ScreeningList, error)
	ListScreeningEntries(ctx context.Context, q ListScreeningEntries) (ScreeningListEntries, error)
	GetScreeningCase(ctx context.Context, q GetScreeningCase) (ScreeningCase, error)
	ListScreeningHolds(ctx context.Context, q ListScreeningHolds) ([]ScreeningCase, error)
	ListScreeningOfSubjects(ctx context.Context, q ListScreeningOfSubjects) ([]ScreeningCase, error)
}

// ScreeningSubjectFacts is what the platform answers of a subject: its names, identifiers and country; for an order's
// address, its order, the role it overrides and the order's operator.
type ScreeningSubjectFacts struct {
	Kind        string
	ID          string
	OrderID     string
	Operator    string
	Name        string
	Aliases     []string
	Identifiers []string
	Country     string
}

// ScreeningSources answers CUS what it screens; the platform implements it (CUS imports no other context).
type ScreeningSources interface {
	// PartyForScreening answers an ORG party; ErrNotFound when ORG does not know it.
	PartyForScreening(ctx context.Context, tenantID, partyID string) (ScreeningSubjectFacts, error)
	// OrderAddressesForScreening answers the addresses an order overrides, one subject each.
	OrderAddressesForScreening(ctx context.Context, tenantID, orderID string) ([]ScreeningSubjectFacts, error)
	// OrderPartiesForScreening answers the ORG parties an order names: its customer, shipper, consignee and notify party
	// (二十四 1: a notify party is screened though ORG gives it no role).
	OrderPartiesForScreening(ctx context.Context, tenantID, orderID string) ([]string, error)
	// TradingParties answers the ids of the parties in force with a trading role (shipper, consignee, customer, notify,
	// overseas agent), a page at a time from after.
	TradingParties(ctx context.Context, tenantID, after string, limit int) (ids []string, next string, err error)
}

// The screening gate (V2.156; 验收标准_阶段7_报关与舱单.md 二十三; the owner's thirty-sixth decision).
const (
	// ActionManageScreeningGate enables or disables a tenant's gate: by name only (the compliance staff).
	ActionManageScreeningGate = "ManageScreeningGate"
	ScreeningGateSet          = "ScreeningGateSet.v1"
	// NotScreened is a subject's status when it was never screened: held while the gate is enabled.
	NotScreened = "NOT_SCREENED"
)

// SetScreeningGate enables the tenant's gate, or disables it with its reason, by a compliance person.
type SetScreeningGate struct {
	CommandID  string
	TenantID   string
	ActorID    string
	Enabled    bool
	Reason     string `json:",omitzero"`
	OccurredAt time.Time
}

// GetScreeningGate reads the tenant's gate: enabled or not, its versions.
type GetScreeningGate struct {
	TenantID string
}

// ScreeningGateVersion is a version of the gate.
type ScreeningGateVersion struct {
	Version int
	Enabled bool
	Reason  string `json:",omitzero"`
	By      string
	At      time.Time
}

// ScreeningGate is the tenant's gate; no version: not enabled.
type ScreeningGate struct {
	Enabled  bool
	Versions []ScreeningGateVersion
}

// GetScreeningClearance answers whether the gate lets a shipment's work go on (the platform's, for DOC and for CUS's
// own hand-overs): the trading parties and the addresses entered on the orders given, and the parties given (a release's
// agent), each judged as it stands.
type GetScreeningClearance struct {
	TenantID string
	OrderIDs []string
	PartyIDs []string
	At       time.Time
}

// ScreeningBlock is a subject the gate blocks: which party or order address, its case ("" never screened), its status.
type ScreeningBlock struct {
	SubjectKind string
	SubjectID   string
	CaseID      string `json:",omitzero"`
	Status      string
	Why         string
}

// ScreeningClearance answers a clearance: the gate not enabled lets everything go; enabled, Blocked names what blocks.
type ScreeningClearance struct {
	Enabled bool
	Blocked []ScreeningBlock
}

// Clear reports whether nothing is blocked.
func (c ScreeningClearance) Clear() bool { return !c.Enabled || len(c.Blocked) == 0 }

// Why describes what blocks, for a refusal.
func (c ScreeningClearance) Why() string {
	var out []string
	for _, b := range c.Blocked {
		out = append(out, b.Why)
	}
	return strings.Join(out, "; ")
}

type ScreeningGateCommands interface {
	SetScreeningGate(ctx context.Context, cmd SetScreeningGate) (ScreeningResult, error)
}

// ScreenShipment screens the parties and the addresses of a shipment's orders (the platform's, not a route: the worker
// screens the shipments in flight once the gate is set, the review of V2.156 M5).
type ScreenShipment struct {
	CommandID  string
	TenantID   string
	ActorID    string
	ShipmentID string
	Reason     string
	OccurredAt time.Time
}

type ScreeningShipmentCommands interface {
	ScreenShipment(ctx context.Context, cmd ScreenShipment) (ScreeningResult, error)
}

// ScreeningDocumentParties answers the ORG parties a shipment's house documents print (shipper, consignee, notify
// party): the platform's, for the gate at the hand-overs (the review of V2.156, M4).
type ScreeningDocumentParties interface {
	DocumentPartiesForScreening(ctx context.Context, tenantID, shipmentID string) ([]string, error)
}

type ScreeningGateQueries interface {
	GetScreeningGate(ctx context.Context, q GetScreeningGate) (ScreeningGate, error)
	GetScreeningClearance(ctx context.Context, q GetScreeningClearance) (ScreeningClearance, error)
}
