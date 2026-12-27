package domain

import (
	"errors"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// The pending items of a movement (V2.88): each kind, blocking or warning, what Finalize does with them.

func (d *reDay) items() []PendingItem {
	return d.m.PendingItems([]Plan{d.p1, d.p2}, []VisitState{d.v.State()})
}

func kinds(items []PendingItem) map[string]PendingItem {
	out := map[string]PendingItem{}
	for _, it := range items {
		if _, dup := out[it.Kind]; !dup {
			out[it.Kind] = it
		}
	}
	return out
}

func wantItem(t *testing.T, label string, items []PendingItem, kind string, blocking bool, parts ...string) PendingItem {
	t.Helper()
	it, ok := kinds(items)[kind]
	if !ok || it.Blocking != blocking {
		t.Fatalf("%s: no %s (blocking %v) in %+v", label, kind, blocking, items)
	}
	for _, p := range parts {
		if !strings.Contains(it.Message, p) {
			t.Fatalf("%s: %q does not say %q", label, it.Message, p)
		}
	}
	return it
}

func TestAMovementReadyToFinalizeHasNoPendingItems(t *testing.T) {
	d := newReDay(t)
	if items := d.items(); len(items) != 0 {
		t.Fatalf("pending: %+v", items)
	}
}

// Every blocking kind: listed with who does what, and Finalize refuses with the first and the count of the others.
func TestEveryBlockingPendingItemIsListedAndRefusesFinalize(t *testing.T) {
	type tc struct {
		name, kind string
		scope      string
		subject    string
		parts      []string
		build      func(*reDay)
	}
	for _, c := range []tc{
		{"plan not read", PendHousePlanNotRead, ScopeHouse, "SH-2", []string{"FUL's plan of SH-2 was not read"}, func(d *reDay) { d.p2.ShipmentID = "SH-9" }},
		{"house no longer reported", PendHouseNotReported, ScopeHouse, "SH-2", []string{"STALE_HOUSE: FUL no longer reports", "refresh the house, or end its association"}, func(d *reDay) { d.p2.ConsolidationID = "" }},
		{"FUL behind PHY", PendFULBehind, ScopeHouse, "SH-1", []string{"FUL has not recorded PHY's latest facts", "refresh the house if SEA then reports it STALE_HOUSE"}, func(d *reDay) { d.p1.EvidenceBehind = true }},
		{"house stale", PendHouseStale, ScopeHouse, "SH-1", []string{"STALE_HOUSE: FUL reports newer facts", "refresh it first"}, func(d *reDay) { d.p1.PlanVersion = 2 }},
		{"house window changed", PendHouseWindow, ScopeHouse, "SH-1", []string{"another window the customer agreed to", "before the movement is finalized"}, func(d *reDay) {
			d.p1.Window.Until = d.p1.Window.Until.Add(48 * time.Hour)
		}},
		{"no seal", PendContainerNoSeal, ScopeContainer, "CSQU3054383", []string{"has no seal", "RecordContainerSeal"}, func(d *reDay) { d.v.state.Seals = nil }},
		{"houses disagree", PendHousesDisagree, ScopeContainer, "CSQU3054383", []string{"carry different seals", "refresh the houses"}, func(d *reDay) {
			d.p1.Stuffings = []Stuffing{d.p1.Stuffings[0]}
			d.p1.Stuffings[0].Seal, d.p1.Stuffings[0].SealedAt = "S3", hr(25)
			d.p1.Revision++
			if err := d.m.Refresh(d.p1, "ops", hr(26)); err != nil {
				t.Fatal(err)
			}
		}},
		{"PHY's seal not on the container", PendSealNotOnContainer, ScopeContainer, "CSQU3054383", []string{"none of the seals PHY sealed", "refresh a house that carries it"}, func(d *reDay) {
			d.resealRecorded("S2", 25, 26)
			d.v.state.Seals = d.v.state.Seals[:1]
		}},
		{"a later shipper seal", PendLaterShipperSeal, ScopeContainer, "CSQU3054383", []string{"SHIPPER seal SHP-9", "only a customs or carrier seal may follow it"}, func(d *reDay) {
			if err := d.v.RecordSeal("SHP-9", SealShipper, hr(23), "tally", "ops", hr(23)); err != nil {
				t.Fatal(err)
			}
		}},
		{"gated in before the reseal", PendGatedBeforeReseal, ScopeContainer, "CSQU3054383", []string{"was at the terminal when PHY sealed it again", "GATE_OUT_TERMINAL", "assert a new VGM"}, func(d *reDay) {
			d.event(EventGateIn, "GIN-1", 22, 22)
			d.reseal("S2", 25, true)
		}},
		{"no VGM", PendNoVGM, ScopeContainer, "CSQU3054383", []string{"has no VGM submitted by the cut-off", "AssertVgm"}, func(d *reDay) { d.v.state.Assertions = nil }},
		{"VGM submitted before the reseal", PendVGMBeforeReseal, ScopeContainer, "CSQU3054383", []string{"no VGM submitted after PHY sealed it", "assert a new one"}, func(d *reDay) { d.reseal("S2", 25, true) }},
		{"VGM determined before the reseal", PendVGMBeforeReseal, ScopeContainer, "CSQU3054383", []string{"mass determined", "assert one determined after it"}, func(d *reDay) {
			d.reseal("S2", 25, true)
			if err := d.v.AssertVGM(d.m, kg(3700), VgmMethod2, "LE", 1, hr(10), "", "Ada", "ops", hr(26)); err != nil {
				t.Fatal(err)
			}
		}},
		{"the VGM below the corrected tare", PendVGMOutsidePlate, ScopeContainer, "CSQU3054383", []string{"does not fit its plate: 3700 kg is below the tare of 3750 kg", "CorrectContainerPlate", "assert another (AssertVgm)"}, func(d *reDay) {
			d.plate(Plate{TareKg: 3750, MaxGrossKg: 32500, Source: PlateCSC}, 23)
		}},
		{"the VGM over the corrected maximum gross, at the terminal", PendVGMOutsidePlate, ScopeContainer, "CSQU3054383", []string{"3700 kg is over the maximum gross of 3600 kg", "taken back out of the terminal"}, func(d *reDay) {
			d.event(EventGateIn, "GIN-1", 22, 22)
			d.plate(Plate{TareKg: 2200, MaxGrossKg: 3600, Source: PlateCarrier}, 23)
		}},
		{"house not stuffed", PendHouseNotStuffed, ScopeHouse, "SH-2", []string{"is not stuffed in a container"}, func(d *reDay) {
			d.p2 = plan("SH-2", "C-1", 1)
			d.p2.Revision++
			if err := d.m.Refresh(d.p2, "ops", hr(26)); err != nil {
				t.Fatal(err)
			}
		}},
		{"house names an unknown container", PendHouseUnknownContainer, ScopeHouse, "SH-1", []string{"names a stuffing of unit 1 that is not one of the movement's containers"}, func(d *reDay) { d.v.state.ExecutionID = "X-9" }},
		{"packs not stuffed", PendHousePacks, ScopeHouse, "SH-1", []string{"has 6 packs and 3 stuffed"}, func(d *reDay) {
			d.p1.Stuffings = []Stuffing{d.p1.Stuffings[0]}
			d.p1.Stuffings[0].Packs = 3
			d.p1.Revision++
			if err := d.m.Refresh(d.p1, "ops", hr(26)); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		d := newReDay(t)
		c.build(d)
		items := d.items()
		it := wantItem(t, c.name, items, c.kind, true, c.parts...)
		if it.Scope != c.scope || it.SubjectID != c.subject {
			t.Fatalf("%s: %+v", c.name, it)
		}
		err := d.finalize(40)
		if !errors.Is(err, ErrNotFinalizable) {
			t.Fatalf("%s: finalize %v", c.name, err)
		}
		blocking := 0
		var first PendingItem
		for _, x := range items {
			if x.Blocking {
				if blocking == 0 {
					first = x
				}
				blocking++
			}
		}
		if !strings.Contains(err.Error(), first.Message) || (blocking > 1) != strings.Contains(err.Error(), "more pending items") {
			t.Fatalf("%s: finalize %q does not name its first item %q (%d blocking)", c.name, err, first.Message, blocking)
		}
	}
}

// V2.110: a house whose agreed window alone changed in FUL blocks the finalization, not the stuffing (packing carries
// on); a house departing outside its agreed window is a warning, and the published facts say it drifts.
func TestAnAgreedWindowBlocksTheFinalizationNotTheStuffing(t *testing.T) {
	d := newReDay(t)
	d.p1.Window.Until = d.p1.Window.Until.Add(48 * time.Hour)
	if err := d.m.CheckHouses([]Plan{d.p1, d.p2}, ErrNotStuffed); err != nil {
		t.Fatalf("the stuffing with a new agreed window: %v", err)
	}
	if err := d.m.CheckHouses([]Plan{d.p1, d.p2}, ErrNotFinalizable); !errors.Is(err, ErrNotFinalizable) {
		t.Fatalf("the finalization's check with a new agreed window: %v", err)
	}
	stale := newReDay(t)
	stale.p1.PlanVersion = 2
	if err := stale.m.CheckHouses([]Plan{stale.p1, stale.p2}, ErrNotStuffed); !errors.Is(err, ErrNotStuffed) {
		t.Fatalf("the stuffing with a stale house: %v", err)
	}

	// the agreed window narrowed so that it ends before the first leg's ETD: SH-1 drifts, a warning, and is published so
	e := newReDay(t)
	etd := e.m.Current().Legs[0].ETD
	e.p1.Window = kernel.ValidityInterval{From: etd.Add(-96 * time.Hour), Until: etd.Add(-time.Hour)}
	e.p1.Revision++
	if err := e.m.Refresh(e.p1, "ops", hr(26)); err != nil {
		t.Fatal(err)
	}
	it := wantItem(t, "a drifting house", e.items(), WarnDateChangeUnanswered, false, "departs outside the window the customer agreed to", "DOC issues no bill")
	if it.SubjectID != "SH-1" {
		t.Fatalf("%+v", it)
	}
	if err := e.finalize(40); err != nil {
		t.Fatalf("a drifting house blocked the finalization: %v", err)
	}
	v, _, _ := e.m.DocFactsVersion(0)
	if !strings.Contains(string(v.Content), `"window_drift":true`) || strings.Count(string(v.Content), "window_drift") != 1 {
		t.Fatalf("the published drift: %s", v.Content)
	}
}

// Warnings do not block: a finalize that passes today passes with them.
func TestWarningsDoNotBlockFinalize(t *testing.T) {
	// the reseal is dated before StuffedAt (the times are out of order) and the VGM was entered before SEA entered the
	// seal
	d := newReDay(t)
	d.resealRecorded("S2", 20, 30)
	d.vgm(31)
	st := d.v.State()
	st.Seals[len(st.Seals)-1].EnteredAt = hr(40)
	st.Assertions[len(st.Assertions)-1].EnteredAt = hr(30)
	items := d.m.PendingItems([]Plan{d.p1, d.p2}, []VisitState{st})
	it := wantItem(t, "VGM entered before the seal was known", items, WarnVGMEnteredBeforeSealKnown, false, "before SEA learned of PHY's new seal", "check that its mass was determined after the reseal")
	if it.Scope != ScopeContainer || it.SubjectID != "CSQU3054383" || len(items) != 2 {
		t.Fatalf("%+v", items)
	}
	if err := d.m.Finalize([]Plan{d.p1, d.p2}, []VisitState{st}, "ops", hr(50)); err != nil {
		t.Fatalf("a warning blocked finalize: %v", err)
	}
	// in the ordinary order (the reseal after StuffedAt) the same entry times warn of nothing: the determination time
	// blocks an old weighing already
	e := newReDay(t)
	e.reseal("S2", 25, true)
	e.vgm(26)
	st = e.v.State()
	st.Seals[len(st.Seals)-1].EnteredAt = hr(40)
	st.Assertions[len(st.Assertions)-1].EnteredAt = hr(30)
	if items = e.m.PendingItems([]Plan{e.p1, e.p2}, []VisitState{st}); len(items) != 0 {
		t.Fatalf("pending: %+v", items)
	}
	// a reseal dated before StuffedAt, told only by the seal the container did not hold
	f := newReDay(t)
	f.resealRecorded("S2", 20, 30)
	f.vgm(31)
	items = f.items()
	wantItem(t, "times out of order", items, WarnResealDatedBeforeStuffing, false, "the times are out of order")
	if err := f.finalize(40); err != nil {
		t.Fatalf("a warning blocked finalize: %v", err)
	}
	// a plate corrected once the container is on board (V2.198): its VGM is stated no more, so it is told and blocks nothing
	g := newReDay(t)
	g.event(EventGateIn, "GIN-1", 22, 22)
	g.event(EventLoaded, "LOD-1", 24, 24)
	g.plate(Plate{TareKg: 2200, MaxGrossKg: 3600, Source: PlateCSC}, 25)
	wantItem(t, "on board, its VGM outside the plate", g.items(), WarnLoadedOutsidePlate, false, "3700 kg is over the maximum gross of 3600 kg", "is loaded on board", "tell the carrier")
	if err := g.finalize(40); err != nil {
		t.Fatalf("a warning blocked finalize: %v", err)
	}
	// at the terminal by its own events, on board by the carrier's report, all a carrier's connection writes: the same
	h := newReDay(t)
	h.event(EventGateIn, "GIN-1", 22, 22)
	if _, _, err := h.m.RecordCarrierFact(CarrierFact{Kind: CarrierLoaded, ContainerNumber: "CSQU3054383", Vessel: "EVER GIVEN", Voyage: "0123W",
		Source: "line", Reference: "LD-9", SHA256: strings.Repeat("ab", 32), OccurredAt: hr(24)}, []string{"CSQU3054383"}, "ops", hr(24)); err != nil {
		t.Fatal(err)
	}
	h.plate(Plate{TareKg: 2200, MaxGrossKg: 3600, Source: PlateCSC}, 25)
	wantItem(t, "reported on board, its VGM outside the plate", h.items(), WarnLoadedOutsidePlate, false, "3700 kg is over the maximum gross of 3600 kg", "is loaded on board", "tell the carrier")
	if err := h.finalize(40); err != nil {
		t.Fatalf("a warning blocked finalize: %v", err)
	}
	// a report found wrong counts for nothing: released by the operator, or the container taken back out since. The plate
	// blocks as of any container ashore, and the visit says that the movement reopens
	released := conflictDay(t, "CSQU3054383")
	if err := released.release("the line confirmed the box was not loaded", 27); err != nil {
		t.Fatal(err)
	}
	returned := newReDay(t)
	returned.event(EventGateIn, "GIN-1", 23, 23)
	nameless(t, returned.m, []string{"CSQU3054383"}, "CSQU3054383", 24)
	if err := returned.out("GOUT-1", 25, 25); err != nil {
		t.Fatal(err)
	}
	for name, d := range map[string]*reDay{"released": released, "taken back out": returned} {
		d.plate(Plate{TareKg: 2200, MaxGrossKg: 3600, Source: PlateCSC}, 28)
		wantItem(t, "a report "+name, d.items(), PendVGMOutsidePlate, true, "3700 kg is over the maximum gross of 3600 kg", "assert another (AssertVgm)")
		if !d.v.PlateRefusesVGM(d.m, true) {
			t.Errorf("a report %s: the movement stays final", name)
		}
	}
	// rolled to another movement, whose first report has the number of the one released
	released.m.state.CarrierFacts = []CarrierFact{{No: 1, Kind: CarrierLoaded, ContainerNumber: "CSQU3054383", OccurredAt: hr(30)}}
	wantItem(t, "another movement's report", released.items(), WarnLoadedOutsidePlate, false, "is loaded on board")
	// loaded after all, by the carrier's next report
	if _, _, err := returned.m.RecordCarrierFact(CarrierFact{Kind: CarrierLoaded, ContainerNumber: "CSQU3054383", Vessel: "EVER GIVEN", Voyage: "0123W",
		Source: "line", Reference: "LD-10", SHA256: strings.Repeat("ab", 32), OccurredAt: hr(30)}, []string{"CSQU3054383"}, "ops", hr(30)); err != nil {
		t.Fatal(err)
	}
	wantItem(t, "reported again", returned.items(), WarnLoadedOutsidePlate, false, "is loaded on board")
	// without a reseal there is nothing to warn about
	if items = newReDay(t).items(); len(items) != 0 {
		t.Fatalf("pending: %+v", items)
	}
}

// A co-load movement has only the houses' items (no containers, no FUL evidence asked).
func TestACoLoadHasOnlyHouseItems(t *testing.T) {
	c := open(t, coload())
	p := plan("SH-1", "C-1", 1)
	if err := c.Associate(p, "H1", "ops", at); err != nil {
		t.Fatal(err)
	}
	p.EvidenceBehind = true
	if items := c.PendingItems([]Plan{p}, nil); len(items) != 0 {
		t.Fatalf("pending: %+v", items)
	}
	p.PlanVersion = 2
	items := c.PendingItems([]Plan{p}, nil)
	if len(items) != 1 || items[0].Kind != PendHouseStale {
		t.Fatalf("pending: %+v", items)
	}
}

// Finalize names the houses' items before the bill's, and the bill's before the containers'.
func TestFinalizeNamesTheHouseItemsBeforeTheBillAndTheBillBeforeTheContainers(t *testing.T) {
	d := newReDay(t)
	d.m.state.Bills[0].Kind = BillCoLoad // not the carrier's bill for an own container
	d.p1.PlanVersion = 2
	refused(t, "a stale house first", d.finalize(40), "STALE_HOUSE: FUL reports newer facts")
	d.p1.PlanVersion = 1
	d.v.state.Assertions = nil
	refused(t, "the bill before a container's VGM", d.finalize(40), "the carrier's master bill reference")
}

// Without a reseal F3 and the determination time are not asked: a gate-in dated before PHY's sealed-at, and a mass
// determined before it, are those of a container PHY did not seal again.
func TestF3AndTheDeterminationTimeAreAskedOfAResealedContainerOnly(t *testing.T) {
	d := newReDay(t)
	d.event(EventGateIn, "GIN-0", 10, 22)
	if err := d.finalize(40); err != nil {
		t.Fatalf("a gate-in dated before PHY's sealed-at, no reseal: %v", err)
	}
	e := newReDay(t)
	e.v.state.Assertions[0].DeterminedAt = hr(10)
	if err := e.finalize(40); err != nil {
		t.Fatalf("a mass determined before PHY's sealed-at, no reseal: %v", err)
	}
}

// A container taken as stuffed with a difference reason, whose PHY seal is later changed and recorded with a business
// time before StuffedAt (review G1): the movement's history of entries, the ended ones included, shows PHY sealed it
// again.
func TestAResealTheBusinessTimesCannotShowIsTakenFromTheEntryHistory(t *testing.T) {
	build := func() *reDay {
		d := &reDay{t: t, m: open(t, booking(1))}
		d.p1, d.p2 = stuffed(plan("SH-1", "C-1", 1), 1, "PHY-1"), stuffed(plan("SH-2", "C-1", 1), 1, "PHY-1")
		if err := errors.Join(d.m.Associate(d.p1, "H1", "ops", at), d.m.Associate(d.p2, "H2", "ops", at), d.m.RecordMasterBill("MAEU123456789", BillCarrierMBL, sha, "ops", hr(1))); err != nil {
			t.Fatal(err)
		}
		d.v = assigned(t, d.m)
		sealed(t, d.v, "OURS-1", 2)
		if err := d.v.StuffingDone(d.m, "PHY keyed the seal wrongly", "cfs", hr(30)); err != nil {
			t.Fatal(err)
		}
		d.vgm(31)
		return d
	}
	// PHY's seal never changed: today's behaviour, no reseal, nothing pending
	d := build()
	if d.v.State().resealed(d.p1.Stuffings[0], d.m.sealHistory("X-1")) || len(d.items()) != 0 {
		t.Fatalf("a difference reason, a seal that never changed: %+v", d.items())
	}
	if err := d.finalize(40); err != nil {
		t.Fatal(err)
	}
	// PHY reseals, dated 25 (before StuffedAt 30), and the houses are refreshed through the movement: the history shows
	// it
	e := build()
	for _, p := range []*Plan{&e.p1, &e.p2} {
		p.Revision++
		p.Stuffings = []Stuffing{p.Stuffings[0]}
		p.Stuffings[0].Seal, p.Stuffings[0].SealedAt = "PHY-2", hr(25)
		if err := e.m.Refresh(*p, "ops", hr(34)); err != nil {
			t.Fatal(err)
		}
		if err := e.m.FollowSeals(e.m.State().Entries[len(e.m.State().Entries)-1], []*Visit{e.v}, "ops", hr(34)); err != nil {
			t.Fatal(err)
		}
	}
	if !e.v.State().resealed(e.p1.Stuffings[0], e.m.sealHistory("X-1")) || e.v.Seal().Number != "PHY-2" {
		t.Fatalf("followed through the history: %+v", e.v.State().Seals)
	}
	items := e.items()
	wantItem(t, "times out of order", items, WarnResealDatedBeforeStuffing, false)
	// F2 is no longer exempted by the reason; the VGM v1 was determined after PHY's seal (31 after 25), so it stands,
	// with the warning
	if err := e.finalize(40); err != nil {
		t.Fatalf("finalize: %v", err)
	}
	// without the history (the seal not followed) the old behaviour would publish OURS-1: F2 asks for PHY's seal
	// instead
	f := build()
	for _, p := range []*Plan{&f.p1, &f.p2} {
		p.Revision++
		p.Stuffings = []Stuffing{p.Stuffings[0]}
		p.Stuffings[0].Seal, p.Stuffings[0].SealedAt = "PHY-2", hr(25)
		if err := f.m.Refresh(*p, "ops", hr(34)); err != nil {
			t.Fatal(err)
		}
	}
	wantItem(t, "the seal is not on the container", f.items(), PendSealNotOnContainer, true, "none of the seals PHY sealed")
	refused(t, "finalize", f.finalize(40), "none of the seals PHY sealed")
	// the VGM determined before the reseal is blocked when the history shows it (determined 10, PHY sealed at 25)
	g := build()
	for _, p := range []*Plan{&g.p1, &g.p2} {
		p.Revision++
		p.Stuffings = []Stuffing{p.Stuffings[0]}
		p.Stuffings[0].Seal, p.Stuffings[0].SealedAt = "PHY-2", hr(25)
		if err := g.m.Refresh(*p, "ops", hr(34)); err != nil {
			t.Fatal(err)
		}
		if err := g.m.FollowSeals(g.m.State().Entries[len(g.m.State().Entries)-1], []*Visit{g.v}, "ops", hr(34)); err != nil {
			t.Fatal(err)
		}
	}
	if err := g.v.AssertVGM(g.m, kg(3700), VgmMethod2, "LE", 1, hr(10), "", "Ada", "ops", hr(35)); err != nil {
		t.Fatal(err)
	}
	wantItem(t, "the weighing is older than the reseal", g.items(), PendVGMBeforeReseal, true, "mass determined")
}

// A reseal dated to the very instant of the first seal, with another seal: the history shows it by the seal's key
// alone, the sealed-at being the same (PHY refuses a broken seal put back, so a reseal always changes the key).
func TestAResealWithTheSameSealedAtAndAnotherKeyIsTakenFromTheEntryHistory(t *testing.T) {
	d := &reDay{t: t, m: open(t, booking(1))}
	d.p1, d.p2 = stuffed(plan("SH-1", "C-1", 1), 1, "PHY-1"), stuffed(plan("SH-2", "C-1", 1), 1, "PHY-1")
	if err := errors.Join(d.m.Associate(d.p1, "H1", "ops", at), d.m.Associate(d.p2, "H2", "ops", at), d.m.RecordMasterBill("MAEU123456789", BillCarrierMBL, sha, "ops", hr(1))); err != nil {
		t.Fatal(err)
	}
	d.v = assigned(t, d.m)
	sealed(t, d.v, "OURS-1", 2)
	if err := d.v.StuffingDone(d.m, "PHY keyed the seal wrongly", "cfs", hr(30)); err != nil {
		t.Fatal(err)
	}
	d.vgm(31)
	sealedAt := d.p1.Stuffings[0].SealedAt
	for _, p := range []*Plan{&d.p1, &d.p2} {
		p.Revision++
		p.Stuffings = []Stuffing{p.Stuffings[0]}
		p.Stuffings[0].Seal = "PHY-2" // the same sealed-at as the seal before
		if err := d.m.Refresh(*p, "ops", hr(34)); err != nil {
			t.Fatal(err)
		}
		if err := d.m.FollowSeals(d.m.State().Entries[len(d.m.State().Entries)-1], []*Visit{d.v}, "ops", hr(34)); err != nil {
			t.Fatal(err)
		}
	}
	if !d.p1.Stuffings[0].SealedAt.Equal(sealedAt) || d.v.Seal().Number != "PHY-2" || !d.v.State().resealed(d.p1.Stuffings[0], d.m.sealHistory("X-1")) {
		t.Fatalf("resealed and followed by the key alone: %+v", d.v.State().Seals)
	}
}
