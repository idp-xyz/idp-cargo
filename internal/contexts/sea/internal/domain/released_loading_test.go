package domain

import (
	"errors"
	"strings"
	"testing"
)

// V2.202: a carrier's loading report an operator released, having found the container not loaded, counts as no loading.
// The day is conflictDay's: CV-1 (CSQU3054383), the carrier's report of its loading at 24, PHY's reseal at 25.

// other opens another movement of the consolidation, for a container to roll to.
func other(t *testing.T, id string) *Movement {
	t.Helper()
	m := open(t, booking(1))
	m.state.MovementID = MovementID(id)
	return m
}

// The facts published after the release date neither the container nor the movement on board by it, whether it named the
// container or none; the container's own loading, or another report, dates them, and reopens a FINAL movement.
func TestAReleasedLoadingDatesNothingOnBoard(t *testing.T) {
	for _, container := range []string{box1, ""} {
		d := conflictDay(t, container)
		if err := d.release("still at the CFS", 27); err != nil {
			t.Fatal(err)
		}
		if f := d.m.State().CarrierFacts[0]; !f.Released || !f.OccurredAt.Equal(hr(24)) {
			t.Fatalf("%q: the report is kept, released: %+v", container, f)
		}
		if err := d.finalize(28); err != nil {
			t.Fatal(err)
		}
		c, v := published(t, d.m)
		if !c[box1].OnBoardAt.IsZero() || !v.Facts.OnBoardAt.IsZero() {
			t.Fatalf("%q: on board %s, the movement %s", container, c[box1].OnBoardAt, v.Facts.OnBoardAt)
		}
		if d.m.onBoard(d.v.State(), true) {
			t.Fatalf("%q: the container counts as on board", container)
		}
		// the carrier reports another loading, at 30 (after the reseal: no conflict)
		again, err := RestoreMovement(d.m.State())
		if err != nil {
			t.Fatal(err)
		}
		report(t, again, []string{box1}, container, 30, 32)
		if again.State().State != StateOpen {
			t.Fatalf("%q: a loading reported on facts that state none leaves the movement %s", container, again.State().State)
		}
		if err = again.Finalize([]Plan{d.p1, d.p2}, []VisitState{d.v.State()}, "ops", hr(33)); err != nil {
			t.Fatal(err)
		}
		if c, v = published(t, again); !c[box1].OnBoardAt.Equal(hr(30)) || !v.Facts.OnBoardAt.Equal(hr(30)) {
			t.Fatalf("%q, reported again: on board %s, the movement %s", container, c[box1].OnBoardAt, v.Facts.OnBoardAt)
		}
	}
}

// Facts published while the report counted keep their date; the next version drops it.
func TestFactsPublishedBeforeTheReleaseStayAsTheyAre(t *testing.T) {
	d := newReDay(t)
	nameless(t, d.m, []string{box1}, box1, 24)
	if err := d.finalize(24); err != nil {
		t.Fatal(err)
	}
	d.reseal("S2", 25, true)
	d.vgm(26)
	if err := d.release("still at the CFS", 27); err != nil {
		t.Fatal(err)
	}
	if c, v := published(t, d.m); v.No != 1 || !c[box1].OnBoardAt.Equal(hr(24)) {
		t.Fatalf("version %d: %s", v.No, c[box1].OnBoardAt)
	}
	if err := d.finalize(28); err != nil {
		t.Fatal(err)
	}
	if c, v := published(t, d.m); v.No != 2 || !c[box1].OnBoardAt.IsZero() || !v.Facts.OnBoardAt.IsZero() {
		t.Fatalf("version %d: %s, the movement %s", v.No, c[box1].OnBoardAt, v.Facts.OnBoardAt)
	}
}

// The release of one container's report leaves the other's: the movement's date is the other's.
func TestAReleaseLeavesTheOtherContainersLoading(t *testing.T) {
	d := newTwoDay(t)
	live := []string{box1, box2}
	report(t, d.m, live, box1, 23, 24)
	report(t, d.m, live, box2, 24, 24)
	d.reseal(25, map[string]string{"X-1": "S2"})
	d.vgm(d.v1, 26)
	if err := d.v1.AcceptCarrierLoadingConflict(d.m, 2, "still at the CFS", "ops-7", hr(27)); err != nil {
		t.Fatal(err)
	}
	if err := d.finalize(28); err != nil {
		t.Fatal(err)
	}
	c, v := published(t, d.m)
	if !c[box1].OnBoardAt.IsZero() || !c[box2].OnBoardAt.Equal(hr(24)) || !v.Facts.OnBoardAt.Equal(hr(24)) {
		t.Fatalf("on board: %s, %s, the movement %s", c[box1].OnBoardAt, c[box2].OnBoardAt, v.Facts.OnBoardAt)
	}
}

// A container the carrier reported loaded rolls once the report is released, and not before; sealed again after the
// release, it conflicts anew and is settled first. A container loaded by its own event is refused as before.
func TestAContainerRollsOnceItsLoadingIsReleased(t *testing.T) {
	for _, container := range []string{box1, ""} {
		d := conflictDay(t, container)
		to := other(t, "OM-2")
		err := d.v.RollTo(d.m, to, true, "rolled", "ops", hr(27))
		if !errors.Is(err, ErrInvalidTransition) || !strings.Contains(err.Error(), "AcceptCarrierLoadingConflict") || !strings.Contains(err.Error(), "carrier fact 1 of OM-1") {
			t.Fatalf("%q, not released: %v", container, err)
		}
		if err = d.release("still at the CFS", 27); err != nil {
			t.Fatal(err)
		}
		d.reseal("S3", 28, true)
		d.vgm(29)
		if err = d.v.RollTo(d.m, to, true, "rolled", "ops", hr(29)); !errors.Is(err, ErrInvalidTransition) || !strings.Contains(err.Error(), "AcceptCarrierLoadingConflict") {
			t.Fatalf("%q, sealed again: %v", container, err)
		}
		if err = d.release("still at the CFS", 30); err != nil {
			t.Fatal(err)
		}
		if err = d.v.RollTo(d.m, to, true, "rolled", "ops", hr(31)); err != nil {
			t.Fatalf("%q, released: %v", container, err)
		}
		st := d.v.State()
		if st.MovementID != "OM-2" || len(st.Releases) != 2 || st.Releases[0].MovementID != "OM-1" || st.Releases[1].MovementID != "OM-1" {
			t.Fatalf("%q, rolled: %+v", container, st.Releases)
		}
		if _, err = RestoreVisit(st); err != nil {
			t.Fatal(err)
		}
		if !d.m.State().CarrierFacts[0].Released {
			t.Fatalf("%q: the report stays released on the movement the container left", container)
		}
	}
	// its own loading is not released
	d := newReDay(t)
	d.event(EventGateIn, "GIN-1", 23, 23)
	d.event(EventLoaded, "LD-1", 24, 24)
	if err := d.v.RollTo(d.m, other(t, "OM-2"), true, "rolled", "ops", hr(25)); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("loaded by its own event: %v", err)
	}
}

// The review of V2.202 (M3): sealed again since the release, the container does not roll either while its houses do not
// agree on the seal yet, nor when it was at the terminal at the reseal, where the conflict is not the carrier's alone.
func TestAContainerSealedAgainSinceTheReleaseDoesNotRollHalfRead(t *testing.T) {
	d := conflictDay(t, box1)
	if err := d.release("still at the CFS", 27); err != nil {
		t.Fatal(err)
	}
	refusedRoll := func(what string, hour int) {
		t.Helper()
		if err := d.v.RollTo(d.m, other(t, "OM-2"), true, "rolled", "ops", hr(hour)); !errors.Is(err, ErrInvalidTransition) || !strings.Contains(err.Error(), "sealed container CSQU3054383 again since") {
			t.Fatalf("%s: %v", what, err)
		}
	}
	// SEA has read the first house of the reseal, not the second
	d.p1.Revision++
	d.p1.Stuffings = []Stuffing{d.p1.Stuffings[0]}
	d.p1.Stuffings[0].Seal, d.p1.Stuffings[0].SealedAt = "S3", hr(28)
	if err := d.m.Refresh(d.p1, "ops", hr(28)); err != nil {
		t.Fatal(err)
	}
	wantItem(t, "half read", d.items(), PendHousesDisagree, true)
	refusedRoll("the houses disagree", 29)
	// at the terminal when PHY sealed it again
	d.event(EventGateIn, "GIN-1", 28, 29)
	d.reseal("S3", 30, true)
	refusedRoll("at the terminal at the reseal", 31)
	// its return recorded, and the report released against the new seal: it rolls
	if err := d.out("GOUT-1", 29, 31); err != nil {
		t.Fatal(err)
	}
	if err := d.release("still at the CFS", 32); err != nil {
		t.Fatal(err)
	}
	if err := d.v.RollTo(d.m, other(t, "OM-2"), true, "rolled", "ops", hr(33)); err != nil {
		t.Fatal(err)
	}
}

// The recheck of V2.202 (R2): a released report that names no container only warns once another container has come. Sealed
// again since, the first one has nothing to release then, and rolls; a report that names it keeps it, and is released.
func TestAContainerWithCompanySealedAgainSinceTheReleaseIsNoDeadEnd(t *testing.T) {
	for _, container := range []string{box1, ""} {
		d := conflictDay(t, container)
		if err := d.release("still at the CFS", 27); err != nil {
			t.Fatal(err)
		}
		if _, err := AssignContainer("CV-2", d.m, 2, box2, "22G1", plate, "ops", hr(28)); err != nil {
			t.Fatal(err)
		}
		d.reseal("S3", 29, true)
		d.vgm(30)
		roll := func() error { return d.v.RollTo(d.m, other(t, "OM-2"), false, "rolled", "ops", hr(32)) }
		again := func() error { return d.v.AcceptCarrierLoadingConflict(d.m, 2, "still at the CFS", "ops-7", hr(31)) }
		if container == "" {
			if err := again(); !errors.Is(err, ErrInvalidChange) {
				t.Fatalf("a nameless report with two containers is released: %v", err)
			}
		} else if err := roll(); !errors.Is(err, ErrInvalidTransition) || !strings.Contains(err.Error(), "AcceptCarrierLoadingConflict") {
			t.Fatalf("%q, sealed again: %v", container, err)
		} else if err = again(); err != nil {
			t.Fatal(err)
		}
		if err := roll(); err != nil {
			t.Fatalf("%q: %v", container, err)
		}
	}
}

// The review of V2.202 (M2): facts finalized before V2.202 were dated by the report though it was released. The true
// loading, later than that date, reopens them, by the container's own event or by another report; a date that also is
// another report's, not released, stands.
func TestATrueLoadingReopensFactsStillDatedByAReleasedReport(t *testing.T) {
	old := func(t *testing.T, container string) *reDay {
		d := conflictDay(t, container)
		if err := d.release("still at the CFS", 27); err != nil {
			t.Fatal(err)
		}
		d.m.state.CarrierFacts[0].Released = false // as V2.201 finalized
		if err := d.finalize(28); err != nil {
			t.Fatal(err)
		}
		d.m.state.CarrierFacts[0].Released = true // as V2.202 reads it
		if c, v := published(t, d.m); !c[box1].OnBoardAt.Equal(hr(24)) || !v.Facts.OnBoardAt.Equal(hr(24)) || d.m.State().State != StateFinal {
			t.Fatalf("the facts of before: %+v", v.Facts)
		}
		return d
	}
	for _, container := range []string{box1, ""} {
		d := old(t, container)
		report(t, d.m, []string{box1}, box1, 30, 31)
		if d.m.State().State != StateOpen {
			t.Errorf("%q: a later report leaves the facts dated by the released one", container)
		}
		e := old(t, container)
		if !e.m.changesOnBoard(hr(30)) || !e.m.changesContainerOnBoard(box1, hr(30)) {
			t.Errorf("%q: the container's own loading changes nothing", container)
		}
		// another report of the same time, not released, states the date as well
		e.m.state.CarrierFacts = append(e.m.state.CarrierFacts, CarrierFact{No: 2, Kind: CarrierLoaded, ContainerNumber: box1, OccurredAt: hr(24)})
		if e.m.changesOnBoard(hr(30)) || e.m.changesContainerOnBoard(box1, hr(30)) {
			t.Errorf("%q: a date another report states does not stand", container)
		}
	}
}

// The recheck of V2.202 (R5): with two containers in the facts, a date of one that another one's released report shares
// stands, the movement's with it, and a nameless report of the same time dates neither.
func TestTheDateOfOneContainerIsNotTakenByTheReleaseOfAnothers(t *testing.T) {
	d := newTwoDay(t)
	live := []string{box1, box2}
	loadedAt(t, d, d.v2, 24)
	report(t, d.m, live, box1, 24, 25)
	d.reseal(25, map[string]string{"X-1": "S2"})
	d.vgm(d.v1, 26)
	if err := d.v1.AcceptCarrierLoadingConflict(d.m, 2, "still at the CFS", "ops-7", hr(27)); err != nil {
		t.Fatal(err)
	}
	if err := d.finalize(28); err != nil {
		t.Fatal(err)
	}
	if c, v := published(t, d.m); !c[box1].OnBoardAt.IsZero() || !c[box2].OnBoardAt.Equal(hr(24)) || !v.Facts.OnBoardAt.Equal(hr(24)) {
		t.Fatalf("published: %+v", v.Facts)
	}
	if d.m.changesOnBoard(hr(30)) || d.m.changesContainerOnBoard(box2, hr(30)) || !d.m.changesContainerOnBoard(box1, hr(30)) {
		t.Fatal("the second container's own loading stands, and the first has none")
	}
	// as V2.201 dated the first: a nameless report of the same time, not released, is no date of a container's
	facts := &d.m.state.DocFacts[len(d.m.state.DocFacts)-1].Facts
	for i := range facts.Containers {
		facts.Containers[i].OnBoardAt = hr(24)
	}
	d.m.state.CarrierFacts = append(d.m.state.CarrierFacts, CarrierFact{No: 2, Kind: CarrierLoaded, BillNumber: "MAEU123456789", OccurredAt: hr(24)})
	if !d.m.changesContainerOnBoard(box1, hr(30)) || d.m.changesContainerOnBoard(box2, hr(30)) {
		t.Fatal("the first container's date is only the released report's")
	}
}

// The numbers start anew on the movement the container rolled to: its report 1 there is another report, which counts,
// conflicts, and is released on its own.
func TestAReleaseCoversTheReportOfItsOwnMovementOnly(t *testing.T) {
	d := conflictDay(t, box1)
	if err := d.release("still at the CFS", 27); err != nil {
		t.Fatal(err)
	}
	to := other(t, "OM-2")
	if err := d.v.RollTo(d.m, to, true, "rolled", "ops", hr(28)); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(to.Associate(d.p1, "H1", "ops", hr(28)), to.Associate(d.p2, "H2", "ops", hr(28)), to.RecordMasterBill("MAEU999999999", BillCarrierMBL, sha, "ops", hr(28))); err != nil {
		t.Fatal(err)
	}
	report(t, to, []string{box1}, box1, 24, 29)
	if f := to.State().CarrierFacts[0]; f.No != 1 || f.Released {
		t.Fatalf("the report: %+v", f)
	}
	items := to.PendingItems([]Plan{d.p1, d.p2}, []VisitState{d.v.State()})
	wantItem(t, "the new movement's report", items, PendGatedBeforeReseal, true, "AcceptCarrierLoadingConflict")
	if _, released := kinds(items)[WarnCarrierConflictReleased]; released {
		t.Fatalf("the release on OM-1 reads as one of OM-2's report: %+v", items)
	}
	if err := d.v.AcceptCarrierLoadingConflict(to, 1, "not loaded there either", "ops-7", hr(30)); err != nil {
		t.Fatal(err)
	}
	st := d.v.State()
	if len(st.Releases) != 2 || st.Releases[1].MovementID != "OM-2" || st.Releases[1].FactNo != 1 || st.Releases[1].PHYSeal != st.Releases[0].PHYSeal || !to.State().CarrierFacts[0].Released {
		t.Fatalf("releases: %+v", st.Releases)
	}
}

// A report that names no container, released while the movement had one container, was about that one: it neither blocks
// nor warns of a container that comes later, nor keeps it from rolling, and it dates none.
func TestAReportReleasedForOneContainerIsNotAnothers(t *testing.T) {
	d := newTwoDay(t)
	report(t, d.m, []string{box1}, "", 24, 24)
	d.reseal(25, map[string]string{"X-1": "S2", "X-2": "T2"})
	d.vgm(d.v1, 26)
	d.vgm(d.v2, 26)
	both, second := []VisitState{d.v1.State(), d.v2.State()}, []VisitState{d.v2.State()}
	if got := kinds(d.m.PendingItems([]Plan{d.p}, both)); got[WarnCarrierLoadingBeforeReseal].Kind == "" {
		t.Fatalf("two containers, not released: %+v", got)
	}
	if got := kinds(d.m.PendingItems([]Plan{d.p}, second)); got[PendGatedBeforeReseal].Kind == "" {
		t.Fatalf("the second alone, not released: %+v", got)
	}
	if err := d.v1.AcceptCarrierLoadingConflict(d.m, 1, "still at the CFS", "ops-7", hr(27)); err != nil {
		t.Fatal(err)
	}
	both[0] = d.v1.State()
	for name, visits := range map[string][]VisitState{"both": both, "the second alone": second} {
		got := kinds(d.m.PendingItems([]Plan{d.p}, visits))
		if got[WarnCarrierLoadingBeforeReseal].Kind != "" || got[PendGatedBeforeReseal].Kind != "" {
			t.Errorf("%s, released: %+v", name, got)
		}
	}
	if err := d.v2.RollTo(d.m, other(t, "OM-2"), true, "rolled", "ops", hr(28)); err != nil {
		t.Errorf("the second rolls: %v", err)
	}
	// sealed once more, the first is told again of the report it was released from
	d.reseal(29, map[string]string{"X-1": "S3"})
	if got := kinds(d.m.PendingItems([]Plan{d.p}, []VisitState{d.v1.State()})); got[PendGatedBeforeReseal].Kind == "" {
		t.Errorf("the first, sealed again: %+v", got)
	}
}

// Only a report of a loading is released, and every release names its movement.
func TestRestoreRefusesAReleaseThatSaysNothing(t *testing.T) {
	d := conflictDay(t, box1)
	if err := d.release("still at the CFS", 27); err != nil {
		t.Fatal(err)
	}
	v := d.v.State()
	v.Releases = append([]ConflictRelease(nil), v.Releases...)
	v.Releases[0].MovementID = " "
	if _, err := RestoreVisit(v); err == nil {
		t.Error("a release that names no movement is restored")
	}
	m := d.m.State()
	m.CarrierFacts = append([]CarrierFact(nil), m.CarrierFacts...)
	m.CarrierFacts[0].Kind = CarrierDeparted
	if _, err := RestoreMovement(m); err == nil {
		t.Error("a released report of a departure is restored")
	}
}
