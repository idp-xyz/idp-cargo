package domain

import (
	"errors"
	"testing"
	"time"
)

func offloadOpening() Opening {
	return Opening{Key: "PHY:X-1:1", Kind: CaseOffload, Severity: SeverityHigh, Role: "ops", SubjectKind: SubjectConsolidation, SubjectID: "C-1",
		ConsolidationID: "C-1", Shipments: []string{"SH-B", "SH-A", "SH-A"}, Why: "2 of 10 pieces offloaded", Where: "POST /v1/load-executions/X-1/discrepancies/1/resolve",
		Since: hours(20)}
}

// 验收标准 V2.144, 2: a case's life, by its rules.
func TestACasesLife(t *testing.T) {
	k, err := Open("T", offloadOpening(), "platform", hours(21))
	if err != nil || k.ID != CaseID("T", "PHY:X-1:1") || k.ID == CaseID("U", "PHY:X-1:1") || k.Status() != CasePending || k.Severity() != SeverityHigh ||
		k.Revision() != 1 || len(k.Shipments) != 2 || k.Shipments[0] != "SH-A" {
		t.Fatalf("opened: %+v %v", k, err)
	}
	step := func(e CaseEvent) {
		t.Helper()
		next, err := k.Next(e)
		if err != nil {
			t.Fatalf("%s: %v", e.Kind, err)
		}
		k.Events = append(k.Events, next)
	}
	refused := func(name string, e CaseEvent, want error) {
		t.Helper()
		if _, err := k.Next(e); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", name, err, want)
		}
	}
	refused("taken for another", CaseEvent{Kind: EventTaken, Actor: "otto", Assignee: "lee", At: hours(22)}, ErrCaseChange)
	refused("assigned without a reason", CaseEvent{Kind: EventAssigned, Actor: "otto", Assignee: "lee", At: hours(22)}, ErrCaseChange)
	refused("a note without text", CaseEvent{Kind: EventNoted, Actor: "otto", Reason: " ", At: hours(22)}, ErrCaseChange)
	refused("cancelled without a reason", CaseEvent{Kind: EventCancelled, Actor: "otto", At: hours(22)}, ErrCaseChange)
	refused("opened again", CaseEvent{Kind: EventOpened, Actor: "otto", Severity: SeverityLow, At: hours(22)}, ErrCaseChange)
	refused("dated before the opening", CaseEvent{Kind: EventNoted, Actor: "otto", Reason: "x", At: hours(20)}, ErrCaseChange)
	refused("a raise that lowers", CaseEvent{Kind: EventSeverityRaised, Actor: "platform", Severity: SeverityMedium, At: hours(22)}, ErrCaseChange)
	refused("no actor", CaseEvent{Kind: EventNoted, Reason: "x", At: hours(22)}, ErrCaseChange)
	refused("a note with a severity", CaseEvent{Kind: EventNoted, Actor: "otto", Reason: "x", Severity: SeverityHigh, At: hours(22)}, ErrCaseChange)
	step(CaseEvent{Kind: EventTaken, Actor: "otto", Assignee: "otto", At: hours(22)})
	if k.Status() != CaseInProgress || k.Assignee() != "otto" {
		t.Fatalf("taken: %s %s", k.Status(), k.Assignee())
	}
	refused("taken again by its holder", CaseEvent{Kind: EventTaken, Actor: "otto", Assignee: "otto", Reason: "x", At: hours(22)}, ErrCaseChange)
	refused("taken from otto without a reason", CaseEvent{Kind: EventTaken, Actor: "lee", Assignee: "lee", At: hours(22)}, ErrCaseChange)
	refused("assigned to its holder", CaseEvent{Kind: EventAssigned, Actor: "lee", Assignee: "otto", Reason: "x", At: hours(22)}, ErrCaseChange)
	step(CaseEvent{Kind: EventNoted, Actor: "otto", Reason: "asked the airline for the next flight", At: hours(23)})
	step(CaseEvent{Kind: EventAssigned, Actor: "otto", Assignee: "mia", Reason: "mia books the next flight", At: hours(23)})
	step(CaseEvent{Kind: EventTaken, Actor: "lee", Assignee: "lee", Reason: "mia is away", At: hours(24)})
	if k.Assignee() != "lee" || k.Revision() != 5 {
		t.Fatalf("held by lee: %s, revision %d", k.Assignee(), k.Revision())
	}
	step(CaseEvent{Kind: EventResolved, Actor: "platform", Reason: "the offloaded pieces departed", At: hours(44)})
	if k.Status() != CaseResolved || !k.Closed() {
		t.Fatalf("resolved: %s", k.Status())
	}
	if at, closed := k.ClosedAt(); !closed || !at.Equal(hours(44)) {
		t.Fatalf("closed at %v", at)
	}
	refused("a note after the resolution", CaseEvent{Kind: EventNoted, Actor: "lee", Reason: "x", At: hours(45)}, ErrCaseClosed)
	refused("cancelled after the resolution", CaseEvent{Kind: EventCancelled, Actor: "lee", Reason: "x", At: hours(45)}, ErrCaseClosed)
	if r, err := Restore(k); err != nil || r.Revision() != 6 {
		t.Fatalf("restored: %v", err)
	}
	broken := k
	broken.Events = append([]CaseEvent(nil), k.Events...)
	broken.Events[2].No = 7
	if _, err := Restore(broken); err == nil {
		t.Fatal("a stored case whose events skip a number")
	}
	// a raise, then a cancellation
	k, _ = Open("T", Opening{Key: "BOOK:BK-1:2", Kind: CaseCapacityChange, Severity: SeverityMedium, Role: "ops", SubjectKind: SubjectConsolidation,
		SubjectID: "C-1", Why: "the carrier delayed the flight", Where: "GET /v1/consolidations/C-1/workbench", Since: hours(10)}, "platform", hours(11))
	step(CaseEvent{Kind: EventSeverityRaised, Actor: "platform", Severity: SeverityHigh, Reason: "HA2's window is exceeded", At: hours(12)})
	step(CaseEvent{Kind: EventCancelled, Actor: "otto", Reason: "the carrier withdrew the change", At: hours(13)})
	if k.Status() != CaseCancelled || k.Severity() != SeverityHigh {
		t.Fatalf("raised and cancelled: %s %s", k.Status(), k.Severity())
	}
	for name, o := range map[string]func(*Opening){
		"no kind":     func(o *Opening) { o.Kind = "LATE" },
		"no severity": func(o *Opening) { o.Severity = "" },
		"no key":      func(o *Opening) { o.Key = " " },
		"no why":      func(o *Opening) { o.Why = "" },
		"no subject":  func(o *Opening) { o.SubjectKind = "BOOKING" },
	} {
		op := offloadOpening()
		o(&op)
		if _, err := Open("T", op, "platform", hours(21)); err == nil {
			t.Errorf("%s: opened", name)
		}
	}
}

// A handling limit (V2.145): the due time is the opening plus the limit in force then; DUE_PASSED marks the case once,
// not before it is due, and only a case with a limit; the time checks' kinds open as the others.
func TestACaseDueAndTheTimeChecksKinds(t *testing.T) {
	o := offloadOpening()
	o.Limit = 4 * time.Hour
	k, err := Open("T", o, "platform", hours(21))
	if err != nil || !k.DueAt.Equal(hours(25)) || k.DuePassed() {
		t.Fatalf("opened with a limit: %+v %v", k, err)
	}
	due := CaseEvent{Kind: EventDuePassed, Actor: "platform", At: hours(25)}
	if _, err := k.Next(CaseEvent{Kind: EventDuePassed, Actor: "platform", At: hours(24)}); !errors.Is(err, ErrCaseChange) {
		t.Errorf("marked before it is due: %v", err)
	}
	if _, err := k.Next(CaseEvent{Kind: EventDuePassed, Actor: "platform", Assignee: "otto", At: hours(25)}); !errors.Is(err, ErrCaseChange) {
		t.Errorf("a mark that assigns: %v", err)
	}
	e, err := k.Next(due)
	if err != nil {
		t.Fatalf("marked when due: %v", err)
	}
	k.Events = append(k.Events, e)
	if !k.DuePassed() || k.Status() != CasePending || k.Severity() != SeverityHigh {
		t.Fatalf("marked: %+v", k)
	}
	if _, err := k.Next(CaseEvent{Kind: EventDuePassed, Actor: "platform", At: hours(26)}); !errors.Is(err, ErrCaseChange) {
		t.Errorf("marked twice: %v", err)
	}
	e, err = k.Next(CaseEvent{Kind: EventResolved, Actor: "platform", Reason: "the pieces departed", At: hours(27)})
	if err != nil {
		t.Fatalf("resolved after its mark: %v", err)
	}
	k.Events = append(k.Events, e)
	if _, err := Restore(k); err != nil {
		t.Errorf("restored: %v", err)
	}
	// no limit: no mark
	plain, _ := Open("T", offloadOpening(), "platform", hours(21))
	if _, err := plain.Next(CaseEvent{Kind: EventDuePassed, Actor: "platform", At: hours(40)}); !errors.Is(err, ErrCaseChange) || !plain.DueAt.IsZero() {
		t.Errorf("a case without a limit marked: %v", err)
	}
	// a stored case due before its opening does not restore
	bad := k
	bad.DueAt = hours(20)
	if _, err := Restore(bad); err == nil {
		t.Error("a case due before its opening restored")
	}
	o.Limit = -time.Minute
	if _, err := Open("T", o, "platform", hours(21)); !errors.Is(err, ErrInvalidCase) {
		t.Errorf("a negative limit: %v", err)
	}
	for _, kind := range []string{CaseDeadline, CaseOverdue, CaseBookingUnanswered} {
		o := offloadOpening()
		o.Kind, o.Severity = kind, SeverityMedium
		if _, err := Open("T", o, "platform", hours(21)); err != nil {
			t.Errorf("%s: %v", kind, err)
		}
	}
	o = offloadOpening()
	o.Kind = "LATE"
	if _, err := Open("T", o, "platform", hours(21)); !errors.Is(err, ErrInvalidCase) {
		t.Errorf("an unknown kind: %v", err)
	}
}
