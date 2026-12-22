package domain

import (
	"errors"
	"testing"
)

// 二十三 1 (V2.156, the owner's thirty-sixth decision 1): the gate turns on and off in turn; the first enables it; a
// disabling states its reason; not dated before the last.
func TestTheScreeningGateTurns(t *testing.T) {
	if _, _, err := NextGate("T", nil, false, "x", "carla", hours(1), hours(1)); !errors.Is(err, ErrInvalidGate) {
		t.Fatalf("disabled first: %v", err)
	}
	v1, events, err := NextGate("T", nil, true, "", "carla", hours(1), hours(1))
	if err != nil || v1.Version != 1 || !v1.Enabled || len(events) != 1 || events[0].Type != EventGateSet || !events[0].ScreeningGate {
		t.Fatalf("enabled: %+v %v %v", v1, events, err)
	}
	if _, _, err = NextGate("T", &v1, true, "", "chen", hours(2), hours(2)); !errors.Is(err, ErrInvalidGate) {
		t.Fatalf("enabled twice: %v", err)
	}
	if _, _, err = NextGate("T", &v1, false, " ", "chen", hours(2), hours(2)); !errors.Is(err, ErrInvalidGate) {
		t.Fatalf("disabled without a reason: %v", err)
	}
	if _, _, err = NextGate("T", &v1, false, "the pilot ends", "chen", hours(0), hours(2)); !errors.Is(err, ErrInvalidGate) {
		t.Fatalf("dated before the last: %v", err)
	}
	if v2, _, err := NextGate("T", &v1, false, "the pilot ends", "chen", hours(2), hours(2)); err != nil || v2.Version != 2 || v2.Enabled {
		t.Fatalf("disabled: %+v %v", v2, err)
	}
}

// 二十三 2 (the thirty-sixth decision 3): a subject never screened blocks; one screened is judged as it stands now, with
// its case's decisions: a party renamed to a listed name blocks though its last run was clear; a release recorded
// lets the same match through; the copy judged is not changed in what it records.
func TestTheGateJudgesAsItStands(t *testing.T) {
	cn := list(t, ListCNUnreliableEntity, ListEntry{Name: "Example Defense Ltd"})
	if got, err := Clear(nil, ScreeningSubject{Kind: SubjectParty, ID: "P-1"}, []ActiveList{active(cn)}, hours(1)); err != nil || !got.Blocked ||
		got.Status != NotScreened || got.Why() != "party P-1 was never screened (POST /v1/parties/P-1/screening)" {
		t.Fatalf("never screened: %+v %v", got, err)
	}
	s := ScreeningSubject{Kind: SubjectParty, ID: "P-1", Name: "Ordinary Trading Ltd"}
	c, _ := NewScreeningCase("T", "SC-1", s, hours(1))
	c.Screen(s, []ActiveList{active(cn)}, "x", "w", hours(1), hours(1))
	if got, _ := Clear(c, s, []ActiveList{active(cn)}, hours(2)); got.Blocked || got.Status != ScreeningClear {
		t.Fatalf("clear: %+v", got)
	}
	renamed := s
	renamed.Name = "EXAMPLE DEFENSE LTD"
	loaded := RestoreScreeningCase(c.State())
	got, err := Clear(loaded, renamed, []ActiveList{active(cn)}, hours(2))
	if err != nil || !got.Blocked || got.Status != ScreeningHeld || got.CaseID != "SC-1" || got.Why() != "party P-1: screening case SC-1 is HELD" {
		t.Fatalf("renamed to a listed name, not yet screened again: %+v %v", got, err)
	}
	c.Screen(renamed, []ActiveList{active(cn)}, "ORG: renamed", "w", hours(3), hours(3))
	if err = c.Release("a namesake", "registry extract", "comp-1", hours(4), hours(4)); err != nil {
		t.Fatal(err)
	}
	c.Review("agreed", "comp-2", hours(5), hours(5))
	if got, _ = Clear(RestoreScreeningCase(c.State()), renamed, []ActiveList{active(cn)}, hours(6)); got.Blocked || got.Status != ScreeningReleased {
		t.Fatalf("released and reviewed: %+v", got)
	}
}
