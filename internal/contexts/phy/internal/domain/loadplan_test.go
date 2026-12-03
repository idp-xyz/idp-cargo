package domain

import (
	"errors"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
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
	bk1   = BookingCapacity{BookingID: "BK-1", InForce: true, Bookings: 1, CapacityVersion: 1, Weights: []kernel.Quantity{kg(6000)}, ULDs: map[string]int64{"PMC": 2}}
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
	t.Helper()
	d := &planDay{c: airConsol(t, "C-A"), houses: map[ShipmentID]Entry{}, lots: map[CargoLotID]*CargoLot{}, xs: map[LoadExecutionID]*LoadExecution{}}
	for range 2 {
		if _, err := d.c.PlanULD(pmcRated(), "ops", t0.Add(30*time.Minute)); err != nil {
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
		x, err := OpenBuildUp("T", id, d.c, unit, warehouse, false, time.Time{}, "ops", at3)
		if err != nil {
			t.Fatal(err)
		}
		if err = errors.Join(x.Start("ops", at3), x.Load(LoadLine{Packs: 6, Evidence: ev("BUILD-"+string(id), at3)}, d.c, lot, live, LotLoad{}, 0, "ops", at3)); err != nil {
			t.Fatal(err)
		}
		d.xs[id] = x
		d.complete(t, id, weights[s]+125, at4)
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
	in := LoadPlanInput{Consolidation: d.c, Houses: d.houses, Booking: b, Links: links}
	for _, x := range d.xs {
		in.Executions = append(in.Executions, x)
	}
	for _, l := range d.lots {
		m, _ := l.Measured()
		in.Lots = append(in.Lots, LoadPlanLot{ID: l.ID(), ShipmentID: l.Shipment(), Received: l.Received(), Weight: m.GrossWeight, MeasurementNo: m.No})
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
	blocked(t, check, "the booking's cargo takes 6100 kg against the 6000 kg it confirms: 100 kg over")
	if len(check.Blocks) != 1 || check.ULDGrams != 6_100_000 || check.OccupancyGrams != 6_100_000 || check.Estimated || len(check.Houses) != 2 ||
		check.Houses[0].ULDPacks != 6 || check.Houses[1].PendingPacks != 0 || len(check.ULDTypes) != 1 || check.ULDTypes[0] != (ULDTypeUse{"PMC", 2, 2}) {
		t.Fatalf("the check: %+v", check)
	}
	if _, err := ConfirmLoadPlan("T", d.c, check, nil, "ops", at5); !errors.Is(err, ErrLoadPlanBlocked) || !strings.Contains(err.Error(), "100 kg over") {
		t.Fatalf("confirmed over the allowance: %v", err)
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
		"6100 kg against the 6000 kg it confirms: 100 kg over")
	if check.ULDGrams != 6_000_000 || check.PendingGrams != 100_000 || check.OccupancyGrams != 6_100_000 || !check.Estimated || !check.ULDs[1].Estimated {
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
	if p.No != 1 || p.ULDGrams != 6_000_000 || len(p.ULDs) != 2 || p.ULDs[1] != (ConfirmedULD{"X-2", 2, 2800}) || len(p.Houses) != 2 ||
		p.Houses[1] != (ConfirmedHouse{ShipmentID: "SH-2", EntryNo: h.No, PlannedPacks: 4, ULDPacks: 4}) || !p.Holds(check) || len(p.Pending()) != 1 {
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

// 八.3: per house, never summed first. SH-1 is built heavier than planned (its lot weighs 3,300 kg against 3,200
// planned); SH-2 has one carton left off. The weights balance; the pieces do not, and SH-2's carton blocks.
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

// One ULD, one booking (八.3a 4); a house with no link while two bookings are in force; the booking not in force;
// no weight stated; more ULDs of a type than confirmed; a hold.
func TestWhatBlocksALoadPlan(t *testing.T) {
	d := newPlanDay(t, map[ShipmentID]int64{"SH-1": 2000, "SH-2": 2000})
	two := bk1
	two.Bookings = 2
	check := CheckLoadPlan(d.input(two, map[ShipmentID]HouseLink{"SH-1": {BookingID: "BK-1", Line: 1, LinkNo: 1}}))
	blocked(t, check, "house SH-2 is linked to no booking while the consolidation has 2 in force: link it first",
		"the ULD of unit 2 holds house SH-2, which is not booking BK-1's")
	check = CheckLoadPlan(d.input(two, map[ShipmentID]HouseLink{"SH-1": {BookingID: "BK-1", LinkNo: 1}, "SH-2": {BookingID: "BK-2", LinkNo: 1}}))
	blocked(t, check, "the ULD of unit 2 holds house SH-2, which is not booking BK-1's; one ULD, one booking")
	if len(check.Houses) != 1 {
		t.Fatalf("BK-1's houses: %+v", check.Houses)
	}
	none := bk1
	none.InForce, none.Weights, none.ULDs = false, nil, map[string]int64{"PMC": 1}
	blocked(t, CheckLoadPlan(d.input(none, nil)), "booking BK-1 has no capacity in force", "booking BK-1 states no gross weight",
		"2 PMC ULDs hold the booking's cargo; it confirms 1")
	if err := d.xs["X-1"].ReopenBuildUp(d.c, "rework", "sup", at5); err != nil {
		t.Fatal(err)
	}
	if err := d.xs["X-1"].PlaceHold(HoldCustoms, "customs query", ev("H", at5), "ops", at5); err != nil {
		t.Fatal(err)
	}
	blocked(t, CheckLoadPlan(d.input(bk1, nil)), "X-1 is on hold (CUSTOMS_HOLD)")
}

// Pieces and volume are hints, each only when the booking states it (八.3a); the lots' measure against the weighing.
func TestPiecesAndVolumeAreHints(t *testing.T) {
	d := newPlanDay(t, map[ShipmentID]int64{"SH-1": 2000, "SH-2": 2000})
	b := bk1
	b.Pieces = 10
	check := CheckLoadPlan(d.input(b, nil))
	if len(check.Blocks) != 0 || check.Pieces != 12 || !strings.Contains(strings.Join(check.Hints, "; "), "12 pieces against the 10 the booking confirms (+2)") {
		t.Fatalf("pieces over: %+v", check)
	}
	b.Pieces = 0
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
