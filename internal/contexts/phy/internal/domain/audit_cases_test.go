package domain

// V2.134 (验收标准_阶段5收尾_低项 一 V2.134 1): the V2.132 audit's probes P1 to P6 and the fork's TB-M3 probe, made
// repository tests; each was shown before by a probe only (acceptance-matrix.md, "closed, but shown only by probes").

import (
	"errors"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// The audit\'s P1 (八.10 check 5; V2.122 H2a): SH-1 is planned at 3,200 kg and built at 3,300 kg (its lot weighs 3,300); SH-2 (2,900
// kg, 6 cartons) has one carton taken off its PMC weighed at 483 kg. Per house: SH-1 pending 0 (never negative), SH-2
// pending 1 carton of 483 kg; the occupancy is 3,300 + 2,417 + 483 = 6,200 kg (200 over). Summing first would give
// 6,100 kg (SH-1's 100 kg over its plan hiding 100 kg of SH-2's).
func TestAHouseOverItsPlanDoesNotHideAnotherShort(t *testing.T) {
	d := newPlanDay(t, map[ShipmentID]int64{"SH-1": 3300, "SH-2": 2900})
	h1 := d.houses["SH-1"]
	h1.Scope.GrossWeight = kg(3200)
	d.houses["SH-1"] = h1
	x2 := d.xs["X-2"]
	if err := x2.ReopenBuildUp(d.c, "one carton is wet", "sup", at5); err != nil {
		t.Fatal(err)
	}
	if err := x2.UnloadWeighed(1, 1, kg(483), p3Floor, ReversalMisloaded, ev("U", at5), d.lots["L-2"], "ops", at5); err != nil {
		t.Fatal(err)
	}
	d.complete(t, "X-2", 2417+125, at6)
	check := CheckLoadPlan(d.input(bk1, nil))
	t.Logf("blocks: %v", check.Blocks)
	t.Logf("ULD %d pending %d occupancy %d; SH-1 pending %d, SH-2 pending %d (%d g)", check.ULDGrams, check.PendingGrams, check.OccupancyGrams,
		check.Houses[0].PendingPacks, check.Houses[1].PendingPacks, check.Houses[1].PendingGrams)
	blocked(t, check, "house SH-2: 1 of its 6 packs are on no ULD and not loose", "6200 kg against the 6000 kg it confirms: 200 kg over")
	if check.Houses[0].PendingPacks != 0 || check.Houses[1].PendingPacks != 1 || check.PendingGrams != 483_000 || check.OccupancyGrams != 6_200_000 {
		t.Fatalf("per house: %+v", check)
	}
}

// The audit\'s P2 (check 6): a completed ULD takes no more cargo in the domain.
func TestACompletedULDTakesNoCargoInTheDomain(t *testing.T) {
	d := newPlanDay(t, map[ShipmentID]int64{"SH-1": 2000, "SH-2": 2000})
	x1 := d.xs["X-1"]
	before := len(x1.State().Lines)
	err := x1.Load(LoadLine{Packs: 1, Evidence: ev("LATE", at5)}, d.c, d.lots["L-2"], d.houses["SH-2"], LotLoad{}, 0, "ops", at5)
	t.Logf("load onto a completed ULD: %v", err)
	if err == nil || len(x1.State().Lines) != before {
		t.Fatalf("a completed ULD took cargo: %v", err)
	}
}

// The audit\'s P3 (check 24): an empty ULD and a held ULD do not complete in the domain, each with its reason.
func TestAnEmptyOrHeldULDDoesNotComplete(t *testing.T) {
	c, x, lot := builtUpLot(t, pmcRated())
	if _, err := x.RecordBuildUp(c, pmcULD, "ops", at4); err != nil {
		t.Fatal(err)
	}
	if _, err := x.RecordServiceabilityCheck(true, "", ev("SVC", at4), "ops", at4); err != nil {
		t.Fatal(err)
	}
	if err := x.UnloadWeighed(1, 6, kg(300), p3Floor, ReversalMisloaded, ev("OFF", at4), lot, "ops", at4); err != nil {
		t.Fatal(err)
	}
	if _, err := x.WeighBuildUp(125, "SCALE-1", ev("T", at4), p3Floor, whole, "ops", at4); err == nil {
		t.Fatal("an empty ULD weighed")
	} else {
		t.Logf("weighing an empty ULD: %v", err)
	}
	err := x.CompleteBuildUp(c, tagIn, whole, "ops", at4)
	t.Logf("empty: %v", err)
	if !errors.Is(err, ErrBuildUpIncomplete) || !strings.Contains(err.Error(), "nothing is built on the ULD") {
		t.Fatalf("an empty ULD: %v", err)
	}
	c, y := builtUp(t, pmcRated())
	if _, err := y.RecordBuildUp(c, pmcULD, "ops", at4); err != nil {
		t.Fatal(err)
	}
	if _, err := y.RecordServiceabilityCheck(true, "", ev("SVC", at4), "ops", at4); err != nil {
		t.Fatal(err)
	}
	if _, err := y.WeighBuildUp(425, "SCALE-1", ev("T", at4), p3Floor, whole, "ops", at4); err != nil {
		t.Fatal(err)
	}
	if err := y.PlaceHold(HoldCustoms, "customs query", ev("H", at4), "ops", at4); err != nil {
		t.Fatal(err)
	}
	err = y.CompleteBuildUp(c, tagIn, whole, "ops", at4)
	t.Logf("held: %v", err)
	if !errors.Is(err, ErrBuildUpIncomplete) || !strings.Contains(err.Error(), "on hold") {
		t.Fatalf("a held ULD: %v", err)
	}
}

// volumeDay is builtUpLot with the lot measured at 300 kg and 1.2 m³, the PMC completed and handed over.
func volumeDay(t *testing.T) (*Consolidation, *LoadExecution, *CargoLot) {
	t.Helper()
	c := airConsol(t, "C-A")
	m, _ := NewMembership("T", "SH-1")
	if _, err := c.PlanULD(pmcRated(), "ops", t0.Add(30*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(m.Attach(c, intent("SH-1", 1), "ops", t0.Add(time.Hour)),
		c.Close([]CargoScope{intent("SH-1", 1).Scope}, t0.Add(time.Hour), "", "ops", t0.Add(2*time.Hour))); err != nil {
		t.Fatal(err)
	}
	lot, err := ReceiveCargo("T", "L-1", warehouse, intent("SH-1", 1), cartons(6, ConditionGood, t0.Add(time.Hour)), "ops", t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	at := t0.Add(2 * time.Hour)
	measure := Measurement{GrossWeight: kg(300), Volume: kernel.Quantity{Unit: "DMQ", Amount: 1200}, Method: MethodScale, Evidence: ev("SCALE-V", at)}
	if err = errors.Join(lot.Measure(measure, "ops", at), lot.Complete(intent("SH-1", 1), "ops", at),
		lot.Screen(Screening{Outcome: ScreeningPassed, Screener: "PVG security", Method: "XRAY", Reference: "SC-1", Evidence: ev("SC-1", at)}, "ops", at)); err != nil {
		t.Fatal(err)
	}
	x, err := OpenBuildUp("T", "X-B", c, 1, warehouse, false, time.Time{}, "ops", t0.Add(3*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	live, _ := m.Live()
	if err = errors.Join(x.Start("ops", t0.Add(3*time.Hour)),
		x.Load(LoadLine{Packs: 6, Evidence: ev("BUILD-1", t0.Add(3*time.Hour))}, c, lot, live, LotLoad{}, 0, "ops", t0.Add(3*time.Hour))); err != nil {
		t.Fatal(err)
	}
	if _, err = x.RecordBuildUp(c, pmcULD, "ops", at4); err != nil {
		t.Fatal(err)
	}
	if _, err = x.RecordServiceabilityCheck(true, "", ev("SVC", at4), "ops", at4); err != nil {
		t.Fatal(err)
	}
	if _, err = x.WeighBuildUp(425, "SCALE-1", ev("T", at4), p3Floor, whole, "ops", at4); err != nil {
		t.Fatal(err)
	}
	if err = x.CompleteBuildUp(c, tagIn, whole, "ops", at4); err != nil {
		t.Fatal(err)
	}
	if err = x.HandOverULD(c, ev("RCPT", at5), "ops", at5); err != nil {
		t.Fatal(err)
	}
	x.Stamp(at5) // entered as it happened, before the take-back
	x.Acknowledge()
	return c, x, lot
}

// The audit\'s P4 (check 19; V2.125 H2): every carton of SH-1 taken back off the PMC: its take-back off the unit keeps its weight
// and volume (300 kg, 1.2 m³), and so does the house's take-back (the whole-consolidation line's).
func TestEveryCartonTakenBackOffTheULDKeepsItsMeasures(t *testing.T) {
	_, x, lot := volumeDay(t)
	t.Logf("the line: %+v", x.State().Lines[0])
	if err := x.UnloadWeighed(1, 6, kg(300), p3Floor, ReversalOffloadedByForwarder, ev("BACK", at6), lot, "ops", at6); err != nil {
		t.Fatal(err)
	}
	x.Stamp(at6)
	x.Acknowledge()
	units := HouseUnitTakeBacks([]*LoadExecution{x}, "SH-1")
	t.Logf("by unit: %+v", units)
	_, packs, grams, cc := HouseTakeBacks([]*LoadExecution{x}, map[CargoLotID]*CargoLot{"L-1": lot}, "SH-1")
	t.Logf("the house: %d packs %d g %d cm3", packs, grams, cc)
	if len(units) != 1 || units[0].Packs != 6 || units[0].Grams != 300_000 || units[0].CubicCm != 1_200_000 || !units[0].VolumeKnown {
		t.Errorf("off the unit: %+v", units)
	}
	if packs != 6 || grams != 300_000 || cc != 1_200_000 {
		t.Errorf("the house's take-back: %d packs %d g %d cm3", packs, grams, cc)
	}
}

// The audit\'s P5 (check 21; V2.125 H2b): every carton taken back off the PMC and tendered loose again in the consolidation: off the
// unit it is still its own 300 kg (the ULD's line), the house's net take-back nothing (the whole line).
func TestCartonsTakenBackAndSentLooseCountOnce(t *testing.T) {
	c, x, lot := volumeDay(t)
	if err := x.UnloadWeighed(1, 6, kg(300), p3Floor, ReversalOffloadedByForwarder, ev("BACK", at6), lot, "ops", at6); err != nil {
		t.Fatal(err)
	}
	x.Stamp(at6)
	x.Acknowledge()
	xt, err := OpenLoadExecution("T", "X-T", c, ExecutionTender, warehouse, "ops", at7)
	if err != nil {
		t.Fatal(err)
	}
	m := Entry{No: x.State().Lines[0].EntryNo, ConsolidationID: c.ID(), Scope: intent("SH-1", 1).Scope}
	if err = errors.Join(xt.Start("ops", at7), xt.Load(LoadLine{Packs: 6, Evidence: ev("LOOSE", at7)}, c, lot, m, LotLoad{}, 0, "ops", at7)); err != nil {
		t.Fatal(err)
	}
	xt.Stamp(at7)
	xt.Acknowledge()
	all := []*LoadExecution{x, xt}
	units := HouseUnitTakeBacks(all, "SH-1")
	_, packs, grams, _ := HouseTakeBacks(all, map[CargoLotID]*CargoLot{"L-1": lot}, "SH-1")
	t.Logf("by unit: %+v; the house: %d packs %d g", units, packs, grams)
	if len(units) != 1 || units[0].Grams != 300_000 || units[0].Packs != 6 || packs != 0 || grams != 0 {
		t.Errorf("sent loose again: %+v; %d %d", units, packs, grams)
	}
}

// The audit\'s P6 (V2.122 H2b): the second PMC is planned against no booking (its type not on it, say). With BK-1 the consolidation's
// only booking in force, its cargo counts on BK-1's line (2,000 + 2,000 kg against 3,500: over); with two bookings in
// force it blocks instead of being left out.
func TestAULDOfNoBookingCountsOnTheOnlyBooking(t *testing.T) {
	d := &planDay{c: airConsol(t, "C-A"), houses: map[ShipmentID]Entry{}, lots: map[CargoLotID]*CargoLot{}, xs: map[LoadExecutionID]*LoadExecution{}}
	for i := range 2 {
		plan := pmcRated()
		if i == 1 {
			plan.BookingID, plan.CapacityVersion, plan.CapacityLine = "", 0, 0
			var figures []ULDFigure
			for _, f := range plan.Figures {
				if f.Source != ULDSourceBooking {
					figures = append(figures, f)
				}
			}
			plan.Figures = figures
		}
		if _, err := d.c.PlanULD(plan, "ops", t0.Add(30*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	var scopes []CargoScope
	members := map[ShipmentID]*Membership{}
	for _, s := range []ShipmentID{"SH-1", "SH-2"} {
		m, _ := NewMembership("T", s)
		in := planIntent(s, 6, 2000)
		if err := m.Attach(d.c, in, "ops", t0.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		members[s], scopes = m, append(scopes, in.Scope)
	}
	if err := d.c.Close(scopes, t0.Add(time.Hour), "", "ops", t0.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	for i, s := range []ShipmentID{"SH-1", "SH-2"} {
		in := planIntent(s, 6, 2000)
		lotID := CargoLotID("L-" + strings.TrimPrefix(string(s), "SH-"))
		lot, err := ReceiveCargo("T", lotID, warehouse, in, cartons(6, ConditionGood, t0.Add(time.Hour)), "ops", t0.Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		at := t0.Add(2 * time.Hour)
		if err = errors.Join(lot.Measure(scale(2000, at), "ops", at), lot.Complete(in, "ops", at), lot.Screen(Screening{Outcome: ScreeningPassed,
			Screener: "PVG security", Method: "XRAY", Reference: "SC-" + string(lotID), Evidence: ev("SC-"+string(lotID), at)}, "ops", at)); err != nil {
			t.Fatal(err)
		}
		live, _ := members[s].Live()
		d.houses[s], d.lots[lotID] = live, lot
		id := LoadExecutionID("X-" + strings.TrimPrefix(string(s), "SH-"))
		x, err := OpenBuildUp("T", id, d.c, i+1, warehouse, false, time.Time{}, "ops", at3)
		if err != nil {
			t.Fatal(err)
		}
		if err = errors.Join(x.Start("ops", at3), x.Load(LoadLine{Packs: 6, Evidence: ev("BUILD-"+string(id), at3)}, d.c, lot, live, LotLoad{}, 0, "ops", at3)); err != nil {
			t.Fatal(err)
		}
		d.xs[id] = x
		d.complete(t, id, 2000+125, at4)
	}
	small := bk1
	small.Lines = []BookingLine{{Line: 1, Weight: kg(3500), ULDs: bk1.Lines[0].ULDs}}
	check := CheckLoadPlan(d.input(small, nil))
	t.Logf("only booking: ULD %d, blocks %v", check.ULDGrams, check.Blocks)
	blocked(t, check, "4000 kg against the 3500 kg it confirms")
	two := small
	two.InForceIDs = []string{"BK-1", "BK-2"}
	links := map[ShipmentID]HouseLink{"SH-1": {BookingID: "BK-1", CapacityVersion: 1, Line: 1, LinkNo: 1}, "SH-2": {BookingID: "BK-1", CapacityVersion: 1, Line: 1, LinkNo: 1}}
	check = CheckLoadPlan(d.input(two, links))
	t.Logf("two bookings: ULD %d, blocks %v", check.ULDGrams, check.Blocks)
	if len(check.Blocks) == 0 {
		t.Fatal("a ULD of no booking left out with two bookings in force")
	}
}

// TB-M3 note: cartons that went to the airline come off a returned ULD only as taken back, UNSTUFFED included.
func TestCartonsOffAReturnedULDComeOffOnlyAsTakenBack(t *testing.T) {
	d, _ := handedOverDay(t)
	x1 := d.xs["X-1"]
	if err := x1.TakeBackULD(d.c, "returned", ev("RET-1", at6), "ops", at6); err != nil {
		t.Fatal(err)
	}
	err := x1.UnloadWeighed(1, 2, kg(700), p3Floor, ReversalUnstuffed, ev("OFF-1", at6), d.lots["L-1"], "ops", at6)
	t.Logf("UNSTUFFED off a returned ULD: %v", err)
	if !errors.Is(err, ErrInvalidLoad) {
		t.Errorf("cartons that went to the airline off as UNSTUFFED: %v", err)
	}
}
