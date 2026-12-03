package domain

import (
	"errors"
	"testing"
	"time"
)

// V2.112, the owner's scenario 2: the airline offloads 2 of SH-1's 6 cartons after the tender, the forwarder takes them
// back from the terminal and re-plans them on another master as a shipment of their own. SH-1's membership of the CLOSED
// consolidation is refreshed to the 4 still loaded; a refresh that plans another number, or one with nothing taken back,
// is refused, and the consolidation must be CLOSED.
func TestAHouseIsRefreshedToWhatFlewAfterPiecesAreTakenBack(t *testing.T) {
	c := airConsol(t, "C-1")
	m, _ := NewMembership("T", "SH-1")
	if err := errors.Join(m.Attach(c, intent("SH-1", 1), "ops", t0.Add(time.Hour)), c.Close(scopes(1), t0.Add(time.Hour), "", "ops", t0.Add(2*time.Hour))); err != nil {
		t.Fatal(err)
	}
	at := t0.Add(48 * time.Hour)
	cut := intent("SH-1", 2)
	cut.Revision = 7
	cut.Scope = CargoScope{Packs: 4, GrossWeight: kg(200)}
	cut.Parts[0].Packs, cut.Parts[0].GrossWeight = 4, kg(200)
	for name, c2 := range map[string]struct {
		intent            LoadIntent
		loaded, takenBack int64
		want              error
	}{
		"nothing taken back":          {cut, 4, 0, ErrNotTakenBack},
		"a plan above what is loaded": {cut, 3, 2, ErrConservation},
		"a plan of all six":           {intent("SH-1", 2), 6, 0, ErrNotTakenBack},
		"the plan version it froze":   {func() LoadIntent { i := cut; i.PlanVersion = 1; return i }(), 4, 2, ErrNothingToRefresh},
		"another legal entity":        {func() LoadIntent { i := cut; i.LegalEntityID = "LE-2"; return i }(), 4, 2, ErrOtherLegalEntity},
		"by sea":                      {func() LoadIntent { i := cut; i.Mode = ModeSea; return i }(), 4, 2, ErrModeMismatch},
	} {
		if err := m.RefreshAfterOffload(c, c2.intent, c2.loaded, c2.takenBack, "ops", at); !errors.Is(err, c2.want) {
			t.Errorf("%s: %v, want %v", name, err, c2.want)
		}
	}
	if err := m.RefreshAfterOffload(c, cut, 4, 2, "ops", at); err != nil {
		t.Fatal(err)
	}
	live, ok := m.Live()
	if !ok || live.Scope.Packs != 4 || live.PlanVersion != 2 || live.Start != StartRefreshed || live.Predecessor != 1 || live.ConsolidationID != "C-1" {
		t.Fatalf("the refreshed entry: %+v", live)
	}
	if st := m.State(); st.Entries[0].End != EndRefreshed || st.Entries[0].Successor != 2 {
		t.Fatalf("the entry it ends: %+v", st.Entries[0])
	}
	if _, err := RestoreMembership(m.State()); err != nil {
		t.Fatal(err)
	}

	// an OPEN consolidation's house is refreshed as FUL plans it, not so
	open := airConsol(t, "C-2")
	o, _ := NewMembership("T", "SH-2")
	if err := o.Attach(open, intent("SH-2", 1), "ops", t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	other := intent("SH-2", 2)
	other.Scope.Packs, other.Parts[0].Packs = 4, 4
	if err := o.RefreshAfterOffload(open, other, 4, 2, "ops", at); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("an open consolidation: %v", err)
	}
}

// V2.112, after the review: a lot whose packs are tendered in an air consolidation that is closed and not yet reconciled
// does not close (the airline may still offload some, and they are taken back into it); an open or reconciled one, or a
// lot with nothing loaded there, does.
func TestALotStaysOpenWhileItsTenderIsPending(t *testing.T) {
	c := airConsol(t, "C-1")
	if err := TenderPending(c, 6); err != nil {
		t.Fatalf("an open consolidation: %v", err)
	}
	m, _ := NewMembership("T", "SH-1")
	if err := errors.Join(m.Attach(c, intent("SH-1", 1), "ops", t0.Add(time.Hour)), c.Close(scopes(1), t0.Add(time.Hour), "", "ops", t0.Add(2*time.Hour))); err != nil {
		t.Fatal(err)
	}
	if err := TenderPending(c, 6); !errors.Is(err, ErrLotTenderPending) {
		t.Fatalf("a closed air consolidation: %v", err)
	}
	if err := TenderPending(c, 0); err != nil {
		t.Fatalf("nothing of the lot loaded there: %v", err)
	}
	if err := TenderPending(nil, 6); err != nil {
		t.Fatalf("no consolidation: %v", err)
	}
}

// V2.126 (验收标准 八.7b): a house of a CLOSED consolidation that plans ULDs is refreshed to what is loaded, whatever
// left it (never built, unloaded, not received): no take-back is needed; a consolidation of loose cargo only still
// needs one (stage 4).
func TestAHouseOfAULDConsolidationIsRefreshedToWhatIsLoaded(t *testing.T) {
	plan := func(version int, packs int64) LoadIntent {
		i := intent("SH-1", version)
		i.Revision = int64(5 + version)
		i.Scope = CargoScope{Packs: packs, GrossWeight: kg(50 * packs)}
		i.Parts[0].Packs, i.Parts[0].GrossWeight = packs, kg(50*packs)
		return i
	}
	at := t0.Add(48 * time.Hour)
	for _, withULD := range []bool{false, true} {
		c := airConsol(t, "C-1")
		if withULD {
			if _, err := c.PlanULD(pmcRated(), "ops", t0.Add(30*time.Minute)); err != nil {
				t.Fatal(err)
			}
		}
		m, _ := NewMembership("T", "SH-1")
		if err := errors.Join(m.Attach(c, intent("SH-1", 1), "ops", t0.Add(time.Hour)), c.Close(scopes(1), t0.Add(time.Hour), "", "ops",
			t0.Add(2*time.Hour))); err != nil {
			t.Fatal(err)
		}
		err := m.RefreshAfterOffload(c, plan(2, 4), 4, 0, "ops", at)
		if withULD && err != nil || !withULD && !errors.Is(err, ErrNotTakenBack) {
			t.Fatalf("plans a ULD %t: %v", withULD, err)
		}
		if withULD {
			if err = m.RefreshAfterOffload(c, plan(3, 3), 4, 0, "ops", at); !errors.Is(err, ErrConservation) {
				t.Fatalf("a plan below what is loaded: %v", err)
			}
		}
	}
}
