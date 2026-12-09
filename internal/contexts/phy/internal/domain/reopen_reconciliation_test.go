package domain

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// A RECONCILED consolidation has its reconciliation reopened with a reason, back to CLOSED; it is then changed as a
// CLOSED one is (amended here), reconciled again with the same checks, and reopened again (V2.133, 验收标准_阶段5之后_
// 重开对账 R1). Only a RECONCILED one is reopened so, with a reason of at most 500 characters, by someone, not before its
// latest change. The event carries no reason, and the history restores.
func TestAReconciliationIsReopenedAndReconciledAgain(t *testing.T) {
	c, _, m := closedWith(t)
	entry, _ := m.Live()
	allocated := intent("SH-1", 1)
	allocated.ConsolidationID = "C-1"
	members := []MemberCheck{{Entry: entry, Intent: allocated, Loaded: 6}}
	reconciled := t0.Add(4 * time.Hour)
	if err := c.ReopenReconciliation("the PMC comes back", "ops-1", reconciled); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("a CLOSED consolidation's reconciliation reopened: %v", err)
	}
	if err := c.Reconcile(members, 0, 0, "ops-1", reconciled); err != nil {
		t.Fatal(err)
	}
	route, departure, cutOff := c.Current().Route, c.Current().PlannedDeparture, c.Current().HouseCutOff
	if err := c.Amend(route, departure.Add(time.Hour), cutOff, "the flight moves", "ops-1", reconciled.Add(time.Minute), 1); err == nil {
		t.Fatal("a RECONCILED consolidation amended")
	}
	reopened := reconciled.Add(time.Hour)
	for name, try := range map[string]func() error{
		"no reason":             func() error { return c.ReopenReconciliation(" ", "ops-2", reopened) },
		"a reason too long":     func() error { return c.ReopenReconciliation(strings.Repeat("x", 501), "ops-2", reopened) },
		"nobody":                func() error { return c.ReopenReconciliation("the PMC comes back", " ", reopened) },
		"before reconciliation": func() error { return c.ReopenReconciliation("the PMC comes back", "ops-2", reconciled.Add(-time.Minute)) },
	} {
		if err := try(); !errors.Is(err, ErrInvalidChange) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if c.Current().State != StateReconciled {
		t.Fatalf("a refused reopen changed it: %+v", c.Current())
	}
	if err := c.ReopenReconciliation("the PMC comes back", "ops-2", reopened); err != nil {
		t.Fatal(err)
	}
	v := c.Current()
	if v.Change != ChangeReconciliationReopened || v.State != StateClosed || v.Reason != "the PMC comes back" || v.By != "ops-2" ||
		!v.At.Equal(reopened) || v.Route != route || !v.PlannedDeparture.Equal(departure) {
		t.Fatalf("the reopen: %+v", v)
	}
	events := c.Pending()
	if e := events[len(events)-1]; e.Type != "ConsolidationReconciliationReopened.v1" || e.Version != v.No || e.Reason != "" || e.ConsolidationID != "C-1" {
		t.Fatalf("the event: %+v", e)
	}
	if err := c.ReopenReconciliation("again", "ops-2", reopened); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("reopened twice in a row: %v", err)
	}
	// CLOSED again: amended as a CLOSED one is, reconciled again, and reopened a second time
	if err := c.Amend(route, departure.Add(time.Hour), cutOff, "the flight moves", "ops-1", reopened.Add(time.Minute), 1); err != nil {
		t.Fatalf("a reopened consolidation amended: %v", err)
	}
	if err := c.Reconcile(members, 1, 0, "ops-1", reopened.Add(2*time.Minute)); !errors.Is(err, ErrNotReconciled) {
		t.Fatalf("reconciled again with an execution open: %v", err)
	}
	if err := c.Reconcile(members, 0, 0, "ops-1", reopened.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := c.ReopenReconciliation("the airline re-weighs it", "ops-1", reopened.Add(3*time.Minute)); err != nil {
		t.Fatalf("reopened a second time: %v", err)
	}
	var changes []Change
	for _, v := range c.State().Versions {
		changes = append(changes, v.Change)
	}
	want := []Change{ChangeCreated, ChangeClosed, ChangeReconciled, ChangeReconciliationReopened, ChangeAmended, ChangeReconciled, ChangeReconciliationReopened}
	if len(changes) != len(want) {
		t.Fatalf("the history: %v", changes)
	}
	for i := range want {
		if changes[i] != want[i] {
			t.Fatalf("the history: %v", changes)
		}
	}
	// the history restores; a reopen without its reason, or one that follows no reconciliation, does not
	if _, err := RestoreConsolidation(c.State()); err != nil {
		t.Fatalf("restored: %v", err)
	}
	st := c.State()
	st.Versions[3].Reason = ""
	if _, err := RestoreConsolidation(st); !errors.Is(err, ErrInvalidConsolidation) {
		t.Fatalf("a reopen without a reason restored: %v", err)
	}
	st = c.State()
	st.Versions = st.Versions[:3]
	st.Versions[2].Change, st.Versions[2].Reason = ChangeReconciliationReopened, "no reconciliation before"
	st.State = StateClosed
	if _, err := RestoreConsolidation(st); !errors.Is(err, ErrInvalidConsolidation) {
		t.Fatalf("a reopen after a close restored: %v", err)
	}
}
