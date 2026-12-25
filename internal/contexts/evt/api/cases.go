package api

import (
	"context"
	"strings"
	"time"
)

// Exception cases (V2.144; 验收标准_阶段6_跟踪与里程碑.md 五 1, 六 V2.144 and 九, the owner's twenty-sixth and
// twenty-eighth decisions). A case is opened when the platform finds a fact that something went wrong (an offload, a
// carrier's change of a booking, two sources that disagree), one case per occurrence (its trigger key); someone takes
// it, it may be assigned to another, its handling is noted, and it is resolved when the fact that was waited for
// arrives, or cancelled by hand, with the reason, when it was raised in error. EVT changes no other context: what is
// to be done is done in the context the case names.

// Kinds of exception case.
const (
	CaseOffload          = "OFFLOAD"           // 甩货或短装: the carrier carried fewer pieces than tendered
	CaseCapacityChange   = "CAPACITY_CHANGE"   // 改期或改配: the carrier changed a booking's schedule or capacity, or rolled a container
	CaseEvidenceConflict = "EVIDENCE_CONFLICT" // two sources disagree on a milestone
	// V2.145, the time checks (the thirtieth decision): a cut-off near (MEDIUM) or passed (HIGH) without its evidence; a
	// milestone past its time and tolerance with nothing of it recorded (MEDIUM); a booking waiting for the carrier's
	// answer longer than the setting (MEDIUM)
	CaseDeadline          = "DEADLINE"
	CaseOverdue           = "OVERDUE"
	CaseBookingUnanswered = "BOOKING_UNANSWERED"
	// V2.151, export customs: a filing under inspection or held (HIGH), a declaration customs rejected (MEDIUM)
	CaseCustomsHold         = "CUSTOMS_HOLD"
	CaseDeclarationRejected = "DECLARATION_REJECTED"
	// V2.153, house manifests: a hand-over customs returned (MEDIUM); the time limit near (MEDIUM) or passed (HIGH)
	CaseManifestReturned = "MANIFEST_RETURNED"
	CaseManifestDeadline = "MANIFEST_DEADLINE"
	// V2.164 (验收标准_阶段8 十二 1): a supplier's invoice matched to a shipment's or a consolidation's costs in dispute
	// (MEDIUM), the finance team's; it ends only when FIN records the dispute resolved or the invoice cancelled
	CaseCostDispute = "COST_DISPUTE"
)

// Severities, fixed by kind (the twenty-eighth decision, 4): an offload is HIGH; a capacity change MEDIUM, HIGH when a
// house's departure falls outside the window its customer agreed; a conflict LOW. A case's severity is only raised.
const (
	SeverityLow    = "LOW"
	SeverityMedium = "MEDIUM"
	SeverityHigh   = "HIGH"
)

// Statuses of a case: PENDING until someone takes it, IN_PROGRESS while someone holds it, RESOLVED when the fact
// waited for arrived, CANCELLED when it was raised in error.
const (
	CasePending    = "PENDING"
	CaseInProgress = "IN_PROGRESS"
	CaseResolved   = "RESOLVED"
	CaseCancelled  = "CANCELLED"
)

// Events of a case, in order: the first is OPENED.
const (
	EventOpened         = "OPENED"
	EventTaken          = "TAKEN"           // the actor holds it; from another holder with the reason
	EventAssigned       = "ASSIGNED"        // to another person, with the reason
	EventNoted          = "NOTED"           // a note of its handling
	EventSeverityRaised = "SEVERITY_RAISED" // the platform found it worse
	EventResolved       = "RESOLVED"        // the fact waited for, in its words
	EventCancelled      = "CANCELLED"       // raised in error, with the reason
	EventDuePassed      = "DUE_PASSED"      // past its handling limit (V2.145), once
)

// Trigger is an occurrence the platform found of a kind of case, in one scope: its key names the occurrence (an
// offload of one execution, a capacity version of one booking, one disagreement of a milestone). Active says it still
// waits for something; when it does not, Resolution says what arrived.
type Trigger struct {
	Key             string
	Kind            string
	Code            string `json:",omitempty"` // a conflict's milestone
	Event           string `json:",omitempty"` // a conflict's event, as the view names it
	Severity        string
	Role            string
	SubjectKind     string
	SubjectID       string
	ConsolidationID string   `json:",omitempty"`
	Shipments       []string `json:",omitempty"`
	Why             string
	Where           string
	Since           time.Time
	Active          bool
	Resolution      string `json:",omitempty"`
}

// ReconcileCases brings the cases of a scope (a consolidation, or a shipment in none) to the triggers the platform
// found there now: an active trigger with no case is opened; a case whose trigger is no longer active is resolved with
// the trigger's resolution, and one whose trigger was not found is resolved as no longer found; a case whose trigger
// is now worse is raised. It is answered with what it did; sent again, it does again what is left to do.
type ReconcileCases struct {
	TenantID   string
	ActorID    string
	ScopeKind  string // SubjectConsolidation or SubjectShipment
	ScopeID    string
	Triggers   []Trigger
	OccurredAt time.Time
	// Kinds are the kinds of case the triggers are of (V2.145): the scope's open cases of another kind are left as they
	// are, not resolved as no longer found. Empty: every kind.
	Kinds []string
	// CloseReason, given with no triggers (V2.146), resolves every open case of the scope with it: the scope was
	// cancelled, nothing of it is waited for.
	CloseReason string `json:",omitempty"`
}

// Reconciled is what a reconciliation did, by case.
type Reconciled struct {
	Opened   []string
	Raised   []string
	Resolved []string
	Due      []string `json:",omitempty"` // marked past their handling limit (V2.145)
	// NoTimeChecks says the platform's refresh checked no time (V2.145, 十二): it is dated more than the record window's
	// skew before now (a look back, or a client's clock behind), so the cut-offs, overdue milestones and unanswered
	// bookings were not judged and their cases are as they were
	NoTimeChecks bool `json:",omitempty"`
	// NoCutOffs says the refresh of a consolidation left the cut-offs' cases as they were: a house could not be read when
	// its triggers were found, though its own cases were refreshed after (V2.190). The next refresh judges them.
	NoCutOffs bool `json:",omitempty"`
}

// TakeCase, AssignCase, NoteCase and CancelCase change a case at the revision the caller read (its number of events).
type (
	TakeCase struct {
		CommandID        string
		TenantID         string
		ActorID          string
		CaseID           string
		ExpectedRevision int64
		Reason           string // required to take it from another holder
		OccurredAt       time.Time
	}
	AssignCase struct {
		CommandID        string
		TenantID         string
		ActorID          string
		CaseID           string
		ExpectedRevision int64
		Assignee         string
		Reason           string
		OccurredAt       time.Time
	}
	NoteCase struct {
		CommandID        string
		TenantID         string
		ActorID          string
		CaseID           string
		ExpectedRevision int64
		Note             string
		OccurredAt       time.Time
	}
	CancelCase struct {
		CommandID        string
		TenantID         string
		ActorID          string
		CaseID           string
		ExpectedRevision int64
		Reason           string
		OccurredAt       time.Time
	}
)

// CaseReceipt is a committed change of a case: its revision after it.
type CaseReceipt struct {
	CommandID   string
	CaseID      string
	NewRevision int64
}

// CaseCommands are EVT's commands of exception cases.
type CaseCommands interface {
	TakeCase(ctx context.Context, cmd TakeCase) (CaseReceipt, error)
	AssignCase(ctx context.Context, cmd AssignCase) (CaseReceipt, error)
	NoteCase(ctx context.Context, cmd NoteCase) (CaseReceipt, error)
	CancelCase(ctx context.Context, cmd CancelCase) (CaseReceipt, error)
}

// CaseEvent is one event of a case.
type CaseEvent struct {
	No        int
	Kind      string
	Actor     string
	Assignee  string `json:",omitempty"`
	Severity  string `json:",omitempty"`
	Reason    string `json:",omitempty"`
	At        time.Time
	EnteredAt time.Time
}

// ExceptionCase is a case as it stands, with its events.
type ExceptionCase struct {
	TenantID string
	CaseID   string
	Revision int64
	Key      string
	// Occurrence is which time the same thing happened (V2.145, 十二 1): after a case the platform resolved, the same
	// thing happening again is the next occurrence's case; after one a person cancelled, nothing
	Occurrence      int
	Kind            string
	Severity        string // as it stands: raised, never lowered
	Status          string
	Assignee        string `json:",omitempty"`
	Role            string
	SubjectKind     string
	SubjectID       string
	ConsolidationID string   `json:",omitempty"`
	Shipments       []string `json:",omitempty"`
	Why             string
	Where           string
	Since           time.Time
	OpenedAt        time.Time
	ClosedAt        *time.Time `json:",omitempty"`
	// DueAt is when it is to be handled by (V2.145): the opening plus the kind's handling limit in force then; DuePassed
	// says it was marked past it (its DUE_PASSED event).
	DueAt     *time.Time `json:",omitempty"`
	DuePassed bool       `json:",omitempty"`
	Events    []CaseEvent
}

// GetExceptionCase asks for a case; ListExceptionCases for the cases of a consolidation (those of its houses
// included) or of a shipment, open ones only unless All, of a role when given, the latest opened first.
type (
	GetExceptionCase struct {
		TenantID string
		CaseID   string
	}
	ListExceptionCases struct {
		TenantID        string
		ConsolidationID string
		ShipmentID      string
		Role            string
		All             bool
		Limit           int
		// Houses, the platform's alone (not a parameter of the route): with ConsolidationID, also the cases of these
		// shipments as their subject (their conflicts, which follow them, V2.144).
		Houses []string `json:"-"`
	}
)

// CaseQueries are EVT's reads of exception cases.
type CaseQueries interface {
	GetExceptionCase(ctx context.Context, q GetExceptionCase) (ExceptionCase, error)
	ListExceptionCases(ctx context.Context, q ListExceptionCases) ([]ExceptionCase, error)
}

// Actions on cases an Authorizer decides on (subject kind SubjectCase, or the scope's for RefreshCases).
const (
	ActionTakeCase     = "TakeCase"
	ActionAssignCase   = "AssignCase"
	ActionNoteCase     = "NoteCase"
	ActionCancelCase   = "CancelCase"
	ActionRefreshCases = "RefreshCases"
	SubjectCase        = "CASE"
)

// Events of cases in the Outbox: identifiers only.
const (
	ExceptionCaseOpened  = "ExceptionCaseOpened.v1"
	ExceptionCaseChanged = "ExceptionCaseChanged.v1" // taken, assigned, noted, raised
	ExceptionCaseClosed  = "ExceptionCaseClosed.v1"  // resolved or cancelled
)

// ActionOfRole names an action on the cases of a role (the owner's decision of 2026-12-22): "TakeCase" of "docs" is
// "TakeCaseOfDocs", granted as "evt:TakeCaseOfDocs" to a role that handles its own cases alone.
func ActionOfRole(action, role string) string {
	if role == "" {
		return action
	}
	return action + "Of" + strings.ToUpper(role[:1]) + role[1:]
}
