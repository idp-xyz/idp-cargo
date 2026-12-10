package domain

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// planDay is scenario 2 of 验收标准 六 as the owner revised it (八.3a): C-A with two PMCs planned against BK-1; SH-1 (6
// cartons, 3,200 kg) built up on the first and SH-2 (6 cartons, 2,900 kg) on the second, each completed at its lots'
// weight with the tare (110 kg) and the nets (15 kg) on top.
type planDay struct {
	c      *Consolidation
	houses map[ShipmentID]Entry
	lots   map[CargoLotID]*CargoLot
	xs     map[LoadExecutionID]*LoadExecution
}

var (
	bk1 = BookingCapacity{BookingID: "BK-1", InForce: true, InForceIDs: []string{"BK-1"}, CapacityVersion: 1, Lines: []BookingLine{{Line: 1,
		Weight: kg(6000), ULDs: []BookedULD{{Type: "PMC", Count: 2, Deck: DeckMain, MaxGrossKg: 6800, MaxCargoKg: 6680}}}}}
	at3   = t0.Add(3 * time.Hour)
	at5   = t0.Add(5 * time.Hour)
	at6   = t0.Add(6 * time.Hour)
	ulds2 = map[string]int{"SH-1": 1, "SH-2": 2}
)

func planIntent(shipment ShipmentID, packs, kgs int64) LoadIntent {
	i := intent(shipment, 1)
	i.Scope = CargoScope{Packs: packs, GrossWeight: kg(kgs)}
	i.Parts = []Part{{ObligationID: "OB-" + string(shipment), ObligationVersion: 1, OrderID: "O-" + string(shipment), Packs: packs, PackageType: "CT",
		GrossWeight: kg(kgs)}}
	return i
}

func newPlanDay(t *testing.T, weights map[ShipmentID]int64) *planDay {
	return newPlanDayOn(t, weights, false, 1)
}

// newPlanDayOn is planDay with, when loose, SH-2's cartons tendered loose (X-T) instead of built up on the second PMC,
// and the second PMC planned on the booking's capacity line line2.
func newPlanDayOn(t *testing.T, weights map[ShipmentID]int64, loose bool, line2 int) *planDay {
	t.Helper()
	d := &planDay{c: airConsol(t, "C-A"), houses: map[ShipmentID]Entry{}, lots: map[CargoLotID]*CargoLot{}, xs: map[LoadExecutionID]*LoadExecution{}}
	for i := range 2 {
		plan := pmcRated()
		if i == 1 {
			plan.CapacityLine = line2
		}
		if _, err := d.c.PlanULD(plan, "ops", t0.Add(30*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	var scopes []CargoScope
	members := map[ShipmentID]*Membership{}
	for _, s := range []ShipmentID{"SH-1", "SH-2"} {
		m, _ := NewMembership("T", s)
		in := planIntent(s, 6, weights[s])
		if err := m.Attach(d.c, in, "ops", t0.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		members[s], scopes = m, append(scopes, in.Scope)
	}
	if err := d.c.Close(scopes, t0.Add(time.Hour), "", "ops", t0.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	for _, s := range []ShipmentID{"SH-1", "SH-2"} {
		in := planIntent(s, 6, weights[s])
		lotID := CargoLotID("L-" + strings.TrimPrefix(string(s), "SH-"))
		lot, err := ReceiveCargo("T", lotID, warehouse, in, cartons(6, ConditionGood, t0.Add(time.Hour)), "ops", t0.Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		at := t0.Add(2 * time.Hour)
		if err = errors.Join(lot.Measure(scale(weights[s], at), "ops", at), lot.Complete(in, "ops", at),
			lot.Screen(Screening{Outcome: ScreeningPassed, Screener: "PVG security", Method: "XRAY", Reference: "SC-" + string(lotID),
				Evidence: ev("SC-"+string(lotID), at)}, "ops", at)); err != nil {
			t.Fatal(err)
		}
		live, _ := members[s].Live()
		d.houses[s], d.lots[lotID] = live, lot
		unit := ulds2[string(s)]
		id := LoadExecutionID("X-" + strings.TrimPrefix(string(s), "SH-"))
		var x *LoadExecution
		if loose && s == "SH-2" {
			id = "X-T"
			x, err = OpenLoadExecution("T", id, d.c, ExecutionTender, warehouse, "ops", at3)
		} else {
			x, err = OpenBuildUp("T", id, d.c, unit, warehouse, false, time.Time{}, "ops", at3)
		}
		if err != nil {
			t.Fatal(err)
		}
		if err = errors.Join(x.Start("ops", at3), x.Load(LoadLine{Packs: 6, Evidence: ev("BUILD-"+string(id), at3)}, d.c, lot, live, LotLoad{}, 0, "ops", at3)); err != nil {
			t.Fatal(err)
		}
		d.xs[id] = x
		if id != "X-T" {
			d.complete(t, id, weights[s]+125, at4)
		}
	}
	return d
}

// complete records X's PMC, a passed check and a weighing of gross, and completes it at the time given.
func (d *planDay) complete(t *testing.T, id LoadExecutionID, gross int64, at time.Time) {
	t.Helper()
	x := d.xs[id]
	if _, ok := x.State().BuildUp.ULD(); !ok {
		if _, err := x.RecordBuildUp(d.c, BuildUpULD{Number: "PMC1234" + strings.TrimPrefix(string(id), "X-") + "MU", Owner: ULDOwnerAirline, TareKg: 110,
			NetsKg: 15}, "ops", at); err != nil {
			t.Fatal(err)
		}
		if _, err := x.RecordServiceabilityCheck(true, "", ev("SVC", at), "ops", at); err != nil {
			t.Fatal(err)
		}
	}
	lots := map[CargoLotID]BuildUpLot{}
	for _, l := range x.State().Lines {
		lots[l.LotID] = BuildUpLot{Received: 6, Cleared: true}
	}
	if _, err := x.WeighBuildUp(gross, "SCALE-1", ev("T-"+string(id), at), p3Floor, lots, "ops", at); err != nil {
		t.Fatal(err)
	}
	in := tagIn
	in.Tag = ev("TAG-"+string(id), at)
	if err := x.CompleteBuildUp(d.c, in, lots, "ops", at); err != nil {
		t.Fatal(err)
	}
}

func (d *planDay) input(b BookingCapacity, links map[ShipmentID]HouseLink) LoadPlanInput {
	in := LoadPlanInput{Consolidation: d.c, Houses: d.houses, Booking: b, Links: links, CargoLots: d.lots}
	for _, x := range d.xs {
		in.Executions = append(in.Executions, x)
	}
	for _, l := range d.lots {
		m, _ := l.Measured()
		in.Lots = append(in.Lots, LoadPlanLot{ID: l.ID(), ShipmentID: l.Shipment(), Received: l.Received(), Weight: m.GrossWeight, MeasurementNo: m.No,
			StoredNo: l.LatestMeasurementNo()})
	}
	return in
}

func blocked(t *testing.T, check LoadPlanCheck, says ...string) {
	t.Helper()
	all := strings.Join(check.Blocks, "; ")
	for _, s := range says {
		if !strings.Contains(all, s) {
			t.Errorf("%q not among the blocks: %s", s, all)
		}
	}
}

// Scenario 2 (八.3a): both PMCs complete on their own; together 6,100 kg against the booking's 6,000: no
// confirmation, 100 kg over. 100 kg come off the second PMC weighed (its rework): still 6,100 (2,800 estimated on the
// PMC, 100 pending). The 2 cartons leave the booking (its formal re-plan): 6,000, still estimated. Weighed and
// completed again at 2,800 kg: confirmed. Reworked again: the confirmation no longer holds.
func TestScenario2TheBookingsLoadPlan(t *testing.T) {
	d := newPlanDay(t, map[ShipmentID]int64{"SH-1": 3200, "SH-2": 2900})
	check := CheckLoadPlan(d.input(bk1, nil))
	blocked(t, check, "line 1 of the booking carries 6100 kg against the 6000 kg it confirms: 100 kg over")
	if len(check.Blocks) != 1 || check.ULDGrams != 6_100_000 || check.OccupancyGrams != 6_100_000 || check.Estimated || len(check.Houses) != 2 ||
		len(check.Lines) != 1 || check.Lines[0].ULDGrams != 6_100_000 ||
		check.Houses[0].ULDPacks != 6 || check.Houses[1].PendingPacks != 0 || len(check.ULDTypes) != 1 || check.ULDTypes[0] != (ULDTypeUse{"PMC", 2, 2}) {
		t.Fatalf("the check: %+v", check)
	}
	if _, err := ConfirmLoadPlan("T", d.c, check, nil, "ops", at5); !errors.Is(err, ErrLoadPlanBlocked) || !strings.Contains(err.Error(), "100 kg over") {
		t.Fatalf("confirmed over the allowance: %v", err)
	}
	early := check
	early.Blocks = nil
	if _, err := ConfirmLoadPlan("T", d.c, early, nil, "ops", at4.Add(-time.Minute)); !errors.Is(err, ErrInvalidChange) {
		t.Fatalf("confirmed before the ULDs it counts were completed: %v", err)
	}

	x2 := d.xs["X-2"]
	if err := x2.ReopenBuildUp(d.c, "the booking is 100 kg over", "sup", at5); err != nil {
		t.Fatal(err)
	}
	if err := x2.UnloadWeighed(1, 2, kg(100), p3Floor, ReversalMisloaded, ev("U", at5), d.lots["L-2"], "ops", at5); err != nil {
		t.Fatal(err)
	}
	check = CheckLoadPlan(d.input(bk1, nil))
	blocked(t, check, "the ULD of unit 2 holds cargo and is not completed", "house SH-2: 2 of its 6 packs are on no ULD and not loose",
		"line 1 of the booking carries 6100 kg against the 6000 kg it confirms: 100 kg over")
	if check.ULDGrams != 6_000_000 || check.ULDs[1].CargoGrams != 2_800_000 || check.PendingGrams != 100_000 || check.OccupancyGrams != 6_100_000 ||
		!check.Estimated || !check.ULDs[1].Estimated {
		t.Fatalf("unloaded, not re-planned: %+v", check)
	}

	// the 2 cartons leave the booking: the house plans 4 (stage 4's re-plan, 八.7)
	h := d.houses["SH-2"]
	h.Scope.Packs, h.No = 4, h.No+1
	d.houses["SH-2"] = h
	check = CheckLoadPlan(d.input(bk1, nil))
	blocked(t, check, "the ULD of unit 2 holds cargo and is not completed")
	if len(check.Blocks) != 1 || check.OccupancyGrams != 6_000_000 || check.PendingGrams != 0 {
		t.Fatalf("re-planned, not weighed again: %+v", check)
	}

	d.complete(t, "X-2", 2800+125, at6)
	check = CheckLoadPlan(d.input(bk1, nil))
	if len(check.Blocks) != 0 || check.OccupancyGrams != 6_000_000 || check.Estimated || check.ULDs[1].CompletionNo != 2 {
		t.Fatalf("weighed and completed again: %+v", check)
	}
	p, err := ConfirmLoadPlan("T", d.c, check, nil, "ops", at6)
	if err != nil {
		t.Fatal(err)
	}
	if p.No != 1 || p.ULDGrams != 6_000_000 || len(p.ULDs) != 2 || p.ULDs[1] != (ConfirmedULD{"X-2", 1, 2, 0, 2800}) || len(p.Houses) != 2 ||
		p.Houses[1] != (ConfirmedHouse{ShipmentID: "SH-2", EntryNo: h.No, Line: 1, PlannedPacks: 4, ULDPacks: 4}) || !p.Holds(check) ||
		len(p.Pending()) != 1 || len(p.Lines) != 1 || p.Lines[0] != (ConfirmedLine{1, 6_000_000, 6_000_000, 0}) {
		t.Fatalf("the confirmation: %+v", p)
	}
	if again, err := ConfirmLoadPlan("T", d.c, check, p, "ops", at6.Add(time.Minute)); err != nil || again.No != 2 {
		t.Fatalf("confirmed again: %+v %v", again, err)
	}

	if err := x2.ReopenBuildUp(d.c, "a carton is damaged", "sup", at6.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if now := CheckLoadPlan(d.input(bk1, nil)); p.Holds(now) || now.Basis == check.Basis {
		t.Fatalf("the confirmation holds after a rework: %+v", now)
	}
}

// 八.3: per house, never summed first. SH-2 has one carton left off; its pieces block. (SH-1 is planned at the weight it
// is built; a house built heavier than planned is TestAHouseOverItsPlanDoesNotHideAnotherShort, the audit's check 5.)
func TestPendingPacksAreCountedPerHouse(t *testing.T) {
	d := newPlanDay(t, map[ShipmentID]int64{"SH-1": 3300, "SH-2": 2400})
	x2 := d.xs["X-2"]
	if err := x2.ReopenBuildUp(d.c, "one carton is wet", "sup", at5); err != nil {
		t.Fatal(err)
	}
	if err := x2.UnloadWeighed(1, 1, kg(400), p3Floor, ReversalMisloaded, ev("U", at5), d.lots["L-2"], "ops", at5); err != nil {
		t.Fatal(err)
	}
	d.complete(t, "X-2", 2000+125, at6)
	check := CheckLoadPlan(d.input(bk1, nil))
	blocked(t, check, "house SH-2: 1 of its 6 packs are on no ULD and not loose")
	if len(check.Blocks) != 1 || check.Houses[0].PendingPacks != 0 || check.Houses[1].PendingPacks != 1 || check.PendingGrams != 400_000 {
		t.Fatalf("per house: %+v", check)
	}
}

// One ULD, one booking (八.3a 4); a house with no link while two bookings are in force; a house linked to a booking
// not in force for the consolidation (the review of V2.123, H2); a booking carrying none of the cargo; the booking not
// in force; no weight stated; more ULDs of a type than confirmed; a hold.
func TestWhatBlocksALoadPlan(t *testing.T) {
	d := newPlanDay(t, map[ShipmentID]int64{"SH-1": 2000, "SH-2": 2000})
	two := bk1
	two.InForceIDs = []string{"BK-1", "BK-2"}
	check := CheckLoadPlan(d.input(two, map[ShipmentID]HouseLink{"SH-1": {BookingID: "BK-1", Line: 1, LinkNo: 1}}))
	blocked(t, check, "house SH-2 is linked to no booking while the consolidation has 2 in force: link it first",
		"the ULD of unit 2 holds house SH-2, which is not booking BK-1's")
	check = CheckLoadPlan(d.input(two, map[ShipmentID]HouseLink{"SH-1": {BookingID: "BK-1", Line: 1, LinkNo: 1}, "SH-2": {BookingID: "BK-2", Line: 1, LinkNo: 1}}))
	blocked(t, check, "the ULD of unit 2 holds house SH-2, which is not booking BK-1's; one ULD, one booking")
	if len(check.Houses) != 1 {
		t.Fatalf("BK-1's houses: %+v", check.Houses)
	}
	stale := CheckLoadPlan(d.input(bk1, map[ShipmentID]HouseLink{"SH-2": {BookingID: "BK-0", Line: 1, LinkNo: 3}}))
	blocked(t, stale, "house SH-2 is linked to booking BK-0, which has no capacity in force for the consolidation: link it to one that has")
	bk2 := two
	bk2.BookingID = "BK-2"
	links := map[ShipmentID]HouseLink{"SH-1": {BookingID: "BK-1", Line: 1, LinkNo: 1}, "SH-2": {BookingID: "BK-1", Line: 1, LinkNo: 1}}
	blocked(t, CheckLoadPlan(d.input(bk2, links)), "booking BK-2 carries none of the consolidation's cargo")
	none := bk1
	none.InForce, none.Lines = false, []BookingLine{{Line: 1, ULDs: []BookedULD{{Type: "PMC", Count: 1}}}}
	blocked(t, CheckLoadPlan(d.input(none, nil)), "booking BK-1 has no capacity in force", "line 1 of booking BK-1 states no gross weight",
		"2 PMC ULDs are on line 1; it confirms 1")
	if err := d.xs["X-1"].ReopenBuildUp(d.c, "rework", "sup", at5); err != nil {
		t.Fatal(err)
	}
	if err := d.xs["X-1"].PlaceHold(HoldCustoms, "customs query", ev("H", at5), "ops", at5); err != nil {
		t.Fatal(err)
	}
	blocked(t, CheckLoadPlan(d.input(bk1, nil)), "X-1 is on hold (CUSTOMS_HOLD)")
}

// Per capacity line (八.3b): the booking's two lines, one PMC each. With the houses not linked to a line, nothing tells
// them apart. Linked, line 2 (2,800 kg) is 100 kg over with SH-2's 2,900 kg though line 1 has room: lines do not offset.
// The airline's per-PMC cargo limit now in force (3,000 kg on line 1) is above SH-1's 3,200 kg.
func TestEachCapacityLineIsCheckedApart(t *testing.T) {
	d := newPlanDayOn(t, map[ShipmentID]int64{"SH-1": 3200, "SH-2": 2900}, false, 2)
	lines := BookingCapacity{BookingID: "BK-1", InForce: true, InForceIDs: []string{"BK-1"}, CapacityVersion: 1, Lines: []BookingLine{
		{Line: 1, Weight: kg(3500), ULDs: []BookedULD{{Type: "PMC", Count: 1, Deck: DeckMain, MaxCargoKg: 6680}}},
		{Line: 2, Weight: kg(2800), ULDs: []BookedULD{{Type: "PMC", Count: 1, Deck: DeckMain, MaxCargoKg: 6680}}}}}
	blocked(t, CheckLoadPlan(d.input(lines, nil)), "house SH-1 is linked to no capacity line of booking BK-1, which has 2: link it to one first")
	links := map[ShipmentID]HouseLink{"SH-1": {BookingID: "BK-1", CapacityVersion: 1, Line: 1, LinkNo: 1},
		"SH-2": {BookingID: "BK-1", CapacityVersion: 1, Line: 2, LinkNo: 1}}
	check := CheckLoadPlan(d.input(lines, links))
	blocked(t, check, "line 2 of the booking carries 2900 kg against the 2800 kg it confirms: 100 kg over")
	if len(check.Blocks) != 1 || check.Lines[0].ULDGrams != 3_200_000 || check.Lines[1].ULDGrams != 2_900_000 || check.AllowanceGrams != 6_300_000 {
		t.Fatalf("per line: %+v", check)
	}
	links["SH-2"] = HouseLink{BookingID: "BK-1", CapacityVersion: 1, Line: 1, LinkNo: 2}
	blocked(t, CheckLoadPlan(d.input(lines, links)), "house SH-2 is linked to line 1, and is on the ULD of unit 2, planned on line 2")
	links["SH-2"] = HouseLink{BookingID: "BK-1", CapacityVersion: 1, Line: 2, LinkNo: 1}
	lines.Lines[1].Weight = kg(3000)
	lines.Lines[0].ULDs[0].MaxCargoKg = 3000
	blocked(t, CheckLoadPlan(d.input(lines, links)), "the ULD of unit 1 carries 3200 kg of cargo against line 1's limit of 3000 kg per PMC now in force")
}

// Loose cargo counts its lots' latest measure (八.3c): SH-2's lot measured again at 3,100 kg after its cartons were
// tendered takes the line over the booking, and the earlier confirmation no longer holds.
func TestALooseLotMeasuredAgain(t *testing.T) {
	d := newPlanDayOn(t, map[ShipmentID]int64{"SH-1": 3100, "SH-2": 2900}, true, 1)
	check := CheckLoadPlan(d.input(bk1, nil))
	if len(check.Blocks) != 0 || check.LooseGrams != 2_900_000 || check.Houses[1].LoosePacks != 6 || check.OccupancyGrams != 6_000_000 {
		t.Fatalf("SH-2 loose: %+v", check)
	}
	p, err := ConfirmLoadPlan("T", d.c, check, nil, "ops", at5)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.lots["L-2"].Measure(scale(3100, at5), "ops", at5); err != nil {
		t.Fatal(err)
	}
	// its tendered cartons take their share of the new measure (V2.141), as the command does
	var all []*LoadExecution
	for _, x := range d.xs {
		all = append(all, x)
	}
	if changed := ReapportionLot(d.lots["L-2"], all, AllotmentOfMeasurement, at5); len(changed) != 1 {
		t.Fatalf("re-apportioned: %d executions", len(changed))
	}
	now := CheckLoadPlan(d.input(bk1, nil))
	blocked(t, now, "line 1 of the booking carries 6200 kg against the 6000 kg it confirms: 200 kg over")
	if now.LooseGrams != 3_100_000 || p.Holds(now) {
		t.Fatalf("the lot measured again: %+v", now)
	}
}

// The airline changes the booking (八.3c): a ULD planned and a house linked under the earlier capacity version block
// until they are assigned to a line of the version in force; the ULD's assignment is explicit. A line confirming the
// type only on another deck blocks.
func TestACapacityChangeIsAssignedExplicitly(t *testing.T) {
	d := newPlanDay(t, map[ShipmentID]int64{"SH-1": 2000, "SH-2": 2000})
	v2 := bk1
	v2.CapacityVersion = 2
	links := map[ShipmentID]HouseLink{"SH-1": {BookingID: "BK-1", CapacityVersion: 1, Line: 1, LinkNo: 1}}
	check := CheckLoadPlan(d.input(v2, links))
	blocked(t, check, "the ULD of unit 1 is on version 1 of booking BK-1's capacity, which is now version 2: assign it to a line of it",
		"the ULD of unit 2 is on version 1", "house SH-1 was linked under version 1 of booking BK-1's capacity, which is now version 2")
	for _, unit := range []int{1, 2} {
		if _, err := d.c.AssignULD(unit, "BK-1", 2, 1, "ops", at5); err != nil {
			t.Fatal(err)
		}
	}
	if booking, version, line := d.c.ULDBooking(1); booking != "BK-1" || version != 2 || line != 1 || len(d.c.AddedAssignments()) != 2 {
		t.Fatalf("assigned: %s %d %d", booking, version, line)
	}
	links["SH-1"] = HouseLink{BookingID: "BK-1", CapacityVersion: 2, Line: 1, LinkNo: 2}
	if check = CheckLoadPlan(d.input(v2, links)); len(check.Blocks) != 0 {
		t.Fatalf("assigned and linked again: %+v", check.Blocks)
	}
	lower := v2
	lower.Lines = []BookingLine{{Line: 1, Weight: kg(6000), ULDs: []BookedULD{{Type: "PMC", Count: 2, Deck: DeckLower, MaxCargoKg: 2000}}}}
	blocked(t, CheckLoadPlan(d.input(lower, links)), "line 1 confirms no PMC on the MAIN_DECK deck the ULD of unit 1 is planned on")
	if _, err := d.c.AssignULD(3, "BK-1", 2, 1, "ops", at5); !errors.Is(err, ErrInvalidLoadUnit) {
		t.Fatalf("a unit not planned assigned: %v", err)
	}
	if _, err := d.c.AssignULD(1, "BK-1", 2, 1, "ops", at4); !errors.Is(err, ErrInvalidChange) {
		t.Fatalf("assigned before the consolidation's latest change: %v", err)
	}
}

// The review of V2.123 (N4): a hold on a tender where the booking's houses have nothing live does not block it.
func TestAHoldWhereTheBookingHasNothingLive(t *testing.T) {
	d := newPlanDayOn(t, map[ShipmentID]int64{"SH-1": 3100, "SH-2": 2900}, true, 1)
	xt := d.xs["X-T"]
	if err := xt.Unload(1, 6, ReversalMisloaded, ev("U", at5), d.lots["L-2"], "ops", at5); err != nil {
		t.Fatal(err)
	}
	if err := xt.PlaceHold(HoldCustoms, "customs query", ev("H", at5), "ops", at5); err != nil {
		t.Fatal(err)
	}
	check := CheckLoadPlan(d.input(bk1, nil))
	if strings.Contains(strings.Join(check.Blocks, "; "), "on hold") {
		t.Fatalf("held by a tender with nothing of the booking live: %+v", check.Blocks)
	}
}

// Pieces and volume are hints, each only when the booking states it (八.3a); the lots' measure against the weighing.
func TestPiecesAndVolumeAreHints(t *testing.T) {
	d := newPlanDay(t, map[ShipmentID]int64{"SH-1": 2000, "SH-2": 2000})
	b := bk1
	b.Lines = []BookingLine{bk1.Lines[0]}
	b.Lines[0].Pieces = 10
	check := CheckLoadPlan(d.input(b, nil))
	if len(check.Blocks) != 0 || check.Pieces != 12 || !strings.Contains(strings.Join(check.Hints, "; "), "line 1: 12 pieces against the 10 it confirms (+2)") {
		t.Fatalf("pieces over: %+v", check)
	}
	b.Lines[0].Pieces = 0
	if check = CheckLoadPlan(d.input(b, nil)); len(check.Hints) != 0 {
		t.Fatalf("pieces not stated: %+v", check.Hints)
	}
	// reworked with nothing changed and weighed 20 kg heavier (within the tolerance): the scale against the lots' measure
	if err := d.xs["X-1"].ReopenBuildUp(d.c, "weigh again", "sup", at5); err != nil {
		t.Fatal(err)
	}
	d.complete(t, "X-1", 2000+125+20, at5)
	check = CheckLoadPlan(d.input(b, nil))
	if len(check.Blocks) != 0 || check.ULDGrams != 4_020_000 ||
		!strings.Contains(strings.Join(check.Hints, "; "), "the ULD of unit 1 weighs 2020 kg of cargo on the scale and 2000 kg by its lots' measure") {
		t.Fatalf("the scale against the lots: %+v", check)
	}
}

// Loading a house of another booking onto a ULD planned against a booking is refused (八.3a 4).
func TestALoadOntoAULDOfAnotherBooking(t *testing.T) {
	c, x, _ := builtUpLot(t, pmcRated())
	if err := CheckULDBooking(c, x, "SH-1", HouseLink{BookingID: "BK-2", LinkNo: 1}); !errors.Is(err, ErrULDBooking) {
		t.Fatalf("another booking's house: %v", err)
	}
	for _, l := range []HouseLink{{}, {BookingID: "BK-1", LinkNo: 1}} {
		if err := CheckULDBooking(c, x, "SH-1", l); err != nil {
			t.Fatalf("%+v: %v", l, err)
		}
	}
}

// The second verification of V2.123 (S2; 八.3c): a PMC planned under a booking's per-ULD cargo limit of 250 kg holds
// 300 kg; once assigned to a line of the capacity in force, its completion leaves the frozen booking figures out (the
// load plan checks the line's limits in force).
func TestAnAssignedULDLeavesItsFrozenBookingLimitsOut(t *testing.T) {
	plan := pmcRated()
	for i, f := range plan.Figures {
		if f.Figure == FigureMaxCargoKg {
			plan.Figures[i].Value = 250
		}
	}
	c, x, _ := builtUpLot(t, plan)
	if _, err := x.RecordBuildUp(c, pmcULD, "ops", at4); err != nil {
		t.Fatal(err)
	}
	if _, err := x.RecordServiceabilityCheck(true, "", ev("SVC", at4), "ops", at4); err != nil {
		t.Fatal(err)
	}
	if _, err := x.WeighBuildUp(425, "SCALE-1", ev("T", at4), p3Floor, whole, "ops", at4); err != nil {
		t.Fatal(err)
	}
	if err := x.CompleteBuildUp(c, tagIn, whole, "ops", at4); !errors.Is(err, ErrBuildUpIncomplete) || !strings.Contains(err.Error(), "limit of 250 kg") {
		t.Fatalf("above the frozen booking limit: %v", err)
	}
	if _, err := c.AssignULD(1, "BK-1", 2, 1, "ops", at4); err != nil {
		t.Fatal(err)
	}
	if err := x.CompleteBuildUp(c, tagIn, whole, "ops", at4); err != nil {
		t.Fatalf("assigned, completed on its own limits: %v", err)
	}
}

// V2.124: a completed ULD is handed to the airline once per completion, while its consolidation is CLOSED; from then on
// it takes the carrier's evidence and is no longer reworked. Handing it over changes none of the load plan's facts: a
// confirmation holds after it (分批交货).
func TestAULDIsHandedOver(t *testing.T) {
	d := newPlanDay(t, map[ShipmentID]int64{"SH-1": 2000, "SH-2": 2000})
	x1 := d.xs["X-1"]
	check := CheckLoadPlan(d.input(bk1, nil))
	p, err := ConfirmLoadPlan("T", d.c, check, nil, "ops", at5)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = x1.RecordCarrierEvidence(CarrierEvidence{Fact: CarrierDeparted, Pieces: 6, Transport: "MU587/10NOV", Evidence: ev("FSU-0", at5)}, "ops",
		at5); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("the carrier's evidence before the hand-over: %v", err)
	}
	if err = x1.HandOverULD(d.c, Evidence{}, "ops", at5); !errors.Is(err, ErrInvalidEvidence) {
		t.Fatalf("handed over without the terminal's receipt: %v", err)
	}
	if err = x1.HandOverULD(d.c, ev("RCPT-1", at5), "ops", at5); err != nil {
		t.Fatal(err)
	}
	if h, ok := x1.State().BuildUp.HandedOver(); !ok || h.CompletionNo != 1 || !x1.HandedOver() {
		t.Fatalf("handed over: %+v", h)
	}
	if err = x1.HandOverULD(d.c, ev("RCPT-2", at5), "ops", at5); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("handed over twice: %v", err)
	}
	if err = x1.ReopenBuildUp(d.c, "rework", "sup", at6); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("a ULD handed over reworked: %v", err)
	}
	if now := CheckLoadPlan(d.input(bk1, nil)); !p.Holds(now) {
		t.Fatalf("the confirmation after the first ULD's hand-over: %+v", now)
	}
	if err = d.xs["X-2"].HandOverULD(d.c, ev("RCPT-3", at5), "ops", at5); err != nil {
		t.Fatal(err)
	}
	if _, _, err = x1.RecordCarrierEvidence(CarrierEvidence{Fact: CarrierDeparted, Pieces: 6, Transport: "MU587/10NOV", Evidence: ev("FSU-1", at6)}, "ops",
		at6); err != nil {
		t.Fatalf("the carrier's evidence after the hand-over: %v", err)
	}
	back, err := RestoreLoadExecution(x1.State())
	if err != nil || !back.HandedOver() {
		t.Fatalf("restored: %v", err)
	}
	if ch := x1.Added(); len(ch.HandOvers) != 1 {
		t.Fatalf("written: %+v", ch.HandOvers)
	}
}

// V2.124 (the review of the earlier hand-over, L2): the airline offloads a ULD whole; a report for the master covering
// the ULD offloads every house on it, a report naming one house counting no less.
func TestAMasterOffloadCoversAWholeULD(t *testing.T) {
	d := newPlanDayOn(t, map[ShipmentID]int64{"SH-1": 2000, "SH-2": 2000}, true, 1)
	x1, xt := d.xs["X-1"], d.xs["X-T"]
	// SH-2's cartons come off the tender and onto the reworked PMC, weighed and completed again with both houses
	if err := x1.ReopenBuildUp(d.c, "SH-2 goes on the PMC", "sup", at5); err != nil {
		t.Fatal(err)
	}
	if err := xt.Unload(1, 6, ReversalMisloaded, ev("U", at5), d.lots["L-2"], "ops", at5); err != nil {
		t.Fatal(err)
	}
	live := d.houses["SH-2"]
	if err := x1.Load(LoadLine{Packs: 6, Evidence: ev("BUILD-2", at5)}, d.c, d.lots["L-2"], live, LotLoad{}, 0, "ops", at5); err != nil {
		t.Fatal(err)
	}
	d.complete(t, "X-1", 4000+125, at6)
	if err := x1.HandOverULD(d.c, ev("RCPT", at6), "ops", at6); err != nil {
		t.Fatal(err)
	}
	at7 := at6.Add(time.Hour)
	for _, e := range []CarrierEvidence{{Fact: CarrierOffloaded, ShipmentID: "SH-1", Pieces: 2, Transport: "MU587/10NOV", Evidence: ev("FSU-H", at7)},
		{Fact: CarrierOffloaded, Pieces: 12, Transport: "MU587/10NOV", Evidence: ev("FSU-M", at7)}} {
		if _, _, err := x1.RecordCarrierEvidence(e, "ops", at7); err != nil {
			t.Fatal(err)
		}
	}
	for _, s := range []ShipmentID{"SH-1", "SH-2"} {
		if p := x1.HousePieces(s); p.Offloaded != 6 || p.Departed != 0 {
			t.Fatalf("%s: %+v", s, p)
		}
	}
}
