package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Exception cases (V2.144): the rules of a case's events. The database holds the same rules (evt/000002); a test feeds
// both the same sequences.

// The terms of cases, as the api publishes them (terms_test holds them equal).
const (
	CaseOffload             = "OFFLOAD"
	CaseCapacityChange      = "CAPACITY_CHANGE"
	CaseEvidenceConflict    = "EVIDENCE_CONFLICT"
	CaseDeadline            = "DEADLINE"
	CaseOverdue             = "OVERDUE"
	CaseBookingUnanswered   = "BOOKING_UNANSWERED"
	CaseCustomsHold         = "CUSTOMS_HOLD"
	CaseDeclarationRejected = "DECLARATION_REJECTED"
	CaseManifestReturned    = "MANIFEST_RETURNED"
	CaseManifestDeadline    = "MANIFEST_DEADLINE"
	CaseCostDispute         = "COST_DISPUTE" // V2.164

	SeverityLow    = "LOW"
	SeverityMedium = "MEDIUM"
	SeverityHigh   = "HIGH"

	CasePending    = "PENDING"
	CaseInProgress = "IN_PROGRESS"
	CaseResolved   = "RESOLVED"
	CaseCancelled  = "CANCELLED"

	EventOpened         = "OPENED"
	EventTaken          = "TAKEN"
	EventAssigned       = "ASSIGNED"
	EventNoted          = "NOTED"
	EventSeverityRaised = "SEVERITY_RAISED"
	EventResolved       = "RESOLVED"
	EventCancelled      = "CANCELLED"
	EventDuePassed      = "DUE_PASSED"
)

var (
	ErrInvalidCase = errors.New("evt: EVT_CASE_INVALID: invalid exception case")
	ErrCaseClosed  = errors.New("evt: EVT_CASE_CLOSED: the case is resolved or cancelled")
	ErrCaseChange  = errors.New("evt: EVT_CASE_CHANGE_REFUSED: the change does not follow the case's rules")
	// ErrCasePlatformOnly refuses cancelling by hand a case only its source ends (V2.164: a cost dispute, which ends when
	// FIN records the dispute resolved or the invoice cancelled).
	ErrCasePlatformOnly = errors.New("evt: EVT_CASE_PLATFORM_ONLY: the case ends when its source says so and is not cancelled by hand")
)

// severityRank orders severities; an unknown one is 0.
func severityRank(s string) int {
	return map[string]int{SeverityLow: 1, SeverityMedium: 2, SeverityHigh: 3}[s]
}

// CaseEvent is one event of a case.
type CaseEvent struct {
	No        int
	Kind      string
	Actor     string
	Assignee  string
	Severity  string
	Reason    string
	At        time.Time
	EnteredAt time.Time
}

// Case is an exception case: what it is of, as it was opened, and its events.
type Case struct {
	TenantID string
	ID       string
	Key      string
	// Occurrence is which time the same thing happened (V2.145; the owner's thirty-first decision 1): a case the
	// platform resolved is followed by the next occurrence when the same thing happens again; one cancelled is not.
	Occurrence      int
	Kind            string
	Role            string
	SubjectKind     string
	SubjectID       string
	ConsolidationID string
	Shipments       []string
	Why             string
	Where           string
	Since           time.Time
	// DueAt is when the case is to be handled by (V2.145): its opening plus the kind's handling limit in force then;
	// zero when no limit was set.
	DueAt  time.Time
	Events []CaseEvent
}

// CaseID is the id of the first case of a trigger key: the same key, the same id.
func CaseID(tenant, key string) string {
	sum := sha256.Sum256([]byte(tenant + "\x1f" + key))
	return "EC-" + strings.ToUpper(hex.EncodeToString(sum[:8]))
}

// OccurrenceID is the id of a key's case of an occurrence: the first's is CaseID's.
func OccurrenceID(tenant, key string, occurrence int) string {
	if occurrence <= 1 {
		return CaseID(tenant, key)
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x1f%s\x1f%d", tenant, key, occurrence)))
	return "EC-" + strings.ToUpper(hex.EncodeToString(sum[:8]))
}

// Follows reports whether a key's next occurrence may be opened after this case: it was resolved by the platform (the
// thing waited for happened), not cancelled by a person (raised in error) and not open.
func (c Case) Follows() bool { return c.Status() == CaseResolved }

// Revision is the number of the case's events.
func (c Case) Revision() int { return len(c.Events) }

// Status is PENDING, IN_PROGRESS, RESOLVED or CANCELLED.
func (c Case) Status() string {
	if n := len(c.Events); n > 0 {
		switch c.Events[n-1].Kind {
		case EventResolved:
			return CaseResolved
		case EventCancelled:
			return CaseCancelled
		}
	}
	if c.Assignee() != "" {
		return CaseInProgress
	}
	return CasePending
}

// DuePassed reports whether the case was marked past its handling limit.
func (c Case) DuePassed() bool {
	return slices.ContainsFunc(c.Events, func(e CaseEvent) bool { return e.Kind == EventDuePassed })
}

// Closed reports whether the case was resolved or cancelled.
func (c Case) Closed() bool { s := c.Status(); return s == CaseResolved || s == CaseCancelled }

// Assignee is who holds the case: the last taken or assigned, or no one.
func (c Case) Assignee() string {
	out := ""
	for _, e := range c.Events {
		if e.Kind == EventTaken || e.Kind == EventAssigned {
			out = e.Assignee
		}
	}
	return out
}

// Severity is the case's severity as it stands: at opening, as raised since.
func (c Case) Severity() string {
	out := ""
	for _, e := range c.Events {
		if e.Kind == EventOpened || e.Kind == EventSeverityRaised {
			out = e.Severity
		}
	}
	return out
}

// OpenedAt and ClosedAt are the business times of its first event and of its closing.
func (c Case) OpenedAt() time.Time {
	if len(c.Events) == 0 {
		return time.Time{}
	}
	return c.Events[0].At
}

func (c Case) ClosedAt() (time.Time, bool) {
	if !c.Closed() {
		return time.Time{}, false
	}
	return c.Events[len(c.Events)-1].At, true
}

// Next checks that an event may follow the case's events, and answers it numbered. The rules: the first event is
// OPENED, with a severity and no assignee, and only the first; nothing follows RESOLVED or CANCELLED; TAKEN is by the
// actor for the actor, who does not hold it already, with a reason when another holds it; ASSIGNED is to another than
// who holds it, with a reason; NOTED, RESOLVED and CANCELLED state their text; SEVERITY_RAISED raises; DUE_PASSED marks,
// once, a case with a handling limit, not before its due time, and assigns no one; an event is not dated before the event
// before it; every event names its actor. An opening is dated before the case's due time.
func (c Case) Next(e CaseEvent) (CaseEvent, error) {
	e.No = len(c.Events) + 1
	refuse := func(why string) (CaseEvent, error) {
		return CaseEvent{}, fmt.Errorf("%w: %s, event %d of case %s: %s", ErrCaseChange, e.Kind, e.No, c.ID, why)
	}
	blank := func(s string) bool { return strings.TrimSpace(s) == "" }
	if blank(e.Actor) || e.At.IsZero() {
		return refuse("an event names its actor and time")
	}
	if e.Reason != "" && blank(e.Reason) || e.Assignee != "" && blank(e.Assignee) {
		return refuse("a reason or an assignee is text, or nothing")
	}
	if e.No == 1 {
		if e.Kind != EventOpened || severityRank(e.Severity) == 0 || e.Assignee != "" {
			return refuse("a case is opened first, with its severity")
		}
		if !c.DueAt.IsZero() && !c.DueAt.After(e.At) {
			return refuse("a case is due after its opening")
		}
		return e, nil
	}
	if c.Closed() {
		return CaseEvent{}, fmt.Errorf("%w: case %s", ErrCaseClosed, c.ID)
	}
	if prev := c.Events[len(c.Events)-1]; e.At.Before(prev.At) {
		return refuse("not dated before the case's last event")
	}
	holder := c.Assignee()
	switch e.Kind {
	case EventTaken:
		switch {
		case e.Assignee != e.Actor:
			return refuse("a person takes a case for themselves")
		case holder == e.Actor:
			return refuse("it is held by them already")
		case holder != "" && blank(e.Reason):
			return refuse("taking it from " + holder + " states why")
		}
	case EventAssigned:
		switch {
		case blank(e.Assignee) || e.Assignee == holder:
			return refuse("it is assigned to another than who holds it")
		case blank(e.Reason):
			return refuse("an assignment states why")
		}
	case EventNoted, EventResolved, EventCancelled:
		if blank(e.Reason) {
			return refuse("it states its text")
		}
		if e.Assignee != "" {
			return refuse("it assigns no one")
		}
	case EventSeverityRaised:
		if severityRank(e.Severity) <= severityRank(c.Severity()) || e.Assignee != "" {
			return refuse("a severity is only raised")
		}
	case EventDuePassed:
		if c.DueAt.IsZero() || e.At.Before(c.DueAt) || c.DuePassed() || e.Assignee != "" {
			return refuse("a case with a handling limit is marked once, not before it is due")
		}
	default:
		return refuse("not an event of a case")
	}
	if e.Kind != EventSeverityRaised && e.Severity != "" {
		return refuse("only the opening and a raise state a severity")
	}
	return e, nil
}

// Opening is a trigger as the domain takes it: what a case is opened with.
type Opening struct {
	Key, Kind, Severity, Role string
	SubjectKind, SubjectID    string
	ConsolidationID           string
	Shipments                 []string
	Why, Where                string
	Since                     time.Time
	Limit                     time.Duration // the kind's handling limit in force at the opening; 0: none
	Occurrence                int           // which time the same thing happened; 0 is the first
}

// Open opens the case of a trigger at the business time at, by the actor.
func Open(tenant string, o Opening, by string, at time.Time) (Case, error) {
	switch {
	case !identifier(tenant) || strings.TrimSpace(o.Key) == "" || utf8.RuneCountInString(o.Key) > 400:
		return Case{}, fmt.Errorf("%w: tenant and trigger key", ErrInvalidCase)
	case !slices.Contains([]string{CaseOffload, CaseCapacityChange, CaseEvidenceConflict, CaseDeadline, CaseOverdue, CaseBookingUnanswered,
		CaseCustomsHold, CaseDeclarationRejected, CaseManifestReturned, CaseManifestDeadline, CaseCostDispute}, o.Kind):
		return Case{}, fmt.Errorf("%w: kind %q", ErrInvalidCase, o.Kind)
	case o.SubjectKind != SubjectShipment && o.SubjectKind != SubjectConsolidation || !identifier(o.SubjectID):
		return Case{}, fmt.Errorf("%w: subject", ErrInvalidCase)
	case strings.TrimSpace(o.Role) == "" || !text(o.Why, maxNote) || !text(o.Where, maxText) || o.Since.IsZero():
		return Case{}, fmt.Errorf("%w: role, why, where and since", ErrInvalidCase)
	case o.Limit < 0 || o.Occurrence < 0:
		return Case{}, fmt.Errorf("%w: a handling limit, an occurrence", ErrInvalidCase)
	}
	c := Case{TenantID: tenant, ID: OccurrenceID(tenant, o.Key, o.Occurrence), Key: o.Key, Occurrence: max(o.Occurrence, 1), Kind: o.Kind, Role: o.Role, SubjectKind: o.SubjectKind, SubjectID: o.SubjectID,
		ConsolidationID: o.ConsolidationID, Shipments: slices.Clone(o.Shipments), Why: o.Why, Where: o.Where, Since: o.Since.UTC()}
	slices.Sort(c.Shipments)
	c.Shipments = slices.Compact(c.Shipments)
	if o.Limit > 0 {
		c.DueAt = at.UTC().Add(o.Limit)
	}
	first, err := c.Next(CaseEvent{Kind: EventOpened, Actor: by, Severity: o.Severity, At: at.UTC()})
	if err != nil {
		return Case{}, err
	}
	c.Events = []CaseEvent{first}
	return c, nil
}

// Restore checks a stored case's events from the first.
func Restore(c Case) (Case, error) {
	events := c.Events
	c.Events = nil
	for _, e := range events {
		no := e.No
		next, err := c.Next(e)
		if err != nil || next.No != no {
			return Case{}, fmt.Errorf("evt: stored case %s does not follow its rules at event %d: %v", c.ID, no, err)
		}
		c.Events = append(c.Events, next)
	}
	return c, nil
}
