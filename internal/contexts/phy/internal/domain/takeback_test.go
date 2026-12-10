package domain

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// V2.125, stage 5: packs taken back after the hand-over, and the airline's re-weighing (验收标准 八.5).

var (
	at7 = t0.Add(7 * time.Hour)
	at8 = t0.Add(8 * time.Hour)
)

// handedOverDay is planDay (two PMCs of 2,000 kg each) confirmed on BK-1 and both PMCs handed over at 5h.
func handedOverDay(t *testing.T) (*planDay, *LoadPlanConfirmation) {
	t.Helper()
	d := newPlanDay(t, map[ShipmentID]int64{"SH-1": 2000, "SH-2": 2000})
	p, err := ConfirmLoadPlan("T", d.c, CheckLoadPlan(d.input(bk1, nil)), nil, "ops", at5)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []LoadExecutionID{"X-1", "X-2"} {
		if err = d.xs[id].HandOverULD(d.c, ev("RCPT-"+string(id), at5), "ops", at5); err != nil {
			t.Fatal(err)
		}
	}
	return d, p
}

// Packs taken back from a PMC the airline holds (取回部分货物): taken back only as such, and weighed; the PMC stays
// handed over, but its weighing no longer covers it, so the plan blocks with an estimate (no theoretical deduction is a
// weight). The airline re-weighs it: beyond the tolerance a variance, accepted with a reason; then its re-weighing is
// its weight. The cartons go loose and the plan is confirmed again on the new weights.
func TestPacksAreTakenBackFromAULDTheAirlineHolds(t *testing.T) {
	d, p := handedOverDay(t)
	x1, l1 := d.xs["X-1"], d.lots["L-1"]
	done, _ := x1.State().BuildUp.Completed()
	// V2.130 (八.6e): the ULD as the master takes it, its nets alone, its chargeable weight on its weighing
	if u, ok := x1.CompletedULD(); !ok || !u.WeightCovers || u.CargoKg != 2000 || u.NetsKg != 15 || u.ChargeableKg != done.ChargeableKg ||
		u.HandedOverAt.IsZero() {
		t.Fatalf("the completed ULD: %+v %t", u, ok)
	}
	if err := x1.UnloadWeighed(1, 2, kg(700), p3Floor, ReversalUnstuffed, ev("BACK-0", at6), l1, "ops", at6); !errors.Is(err, ErrNotLoading) {
		t.Fatalf("unstuffed from a ULD the airline holds: %v", err)
	}
	if err := x1.UnloadWeighed(1, 2, kg(700), p3Floor, ReversalOffloadedByForwarder, ev("BACK-1", at6), l1, "ops", at6); err != nil {
		t.Fatal(err)
	}
	if !x1.HandedOver() {
		t.Fatal("a ULD the airline holds stays handed over when packs are taken back from it")
	}
	if w, covers := x1.EffectiveWeight(); covers || w.CargoKg != 2000 || x1.EstimatedCargo() != 1_300_000 {
		t.Fatalf("the weighing after a take-back: %+v %t %d", w, covers, x1.EstimatedCargo())
	}
	if u, _ := x1.CompletedULD(); u.WeightCovers {
		t.Fatal("the master takes a weighing that packs came off after")
	}
	// V2.131 (八.8 2): FIN reads them off the PMC's unit, at their own weight, not at what remains on it
	if got := HouseUnitTakeBacks([]*LoadExecution{d.xs["X-2"], x1}, "SH-1"); len(got) != 1 || got[0].UnitNo != 1 || got[0].Packs != 2 ||
		got[0].Grams != 700_000 || got[0].ExecutionID != "X-1" {
		t.Fatalf("SH-1's take-backs by unit: %+v", got)
	}
	if got := HouseUnitTakeBacks([]*LoadExecution{d.xs["X-2"], x1}, "SH-2"); len(got) != 0 {
		t.Fatalf("SH-2 had nothing taken back: %+v", got)
	}
	check := CheckLoadPlan(d.input(bk1, nil))
	blocked(t, check, "packs were taken back from the ULD of unit 1, which the airline holds: its re-weighing is recorded",
		"house SH-1: 2 of its 6 packs are on no ULD and not loose")
	if p.Holds(check) || !check.Estimated || check.ULDs[0].CargoGrams != 1_300_000 {
		t.Fatalf("the plan after the take-back: %+v", check.ULDs)
	}
	// the airline re-weighs it: 1,525 kg gross is 1,400 kg of cargo against 1,300 expected, beyond 2% (26 kg)
	if _, err := x1.RecordULDReweighing(1525, "SHIPPER", ev("RWG-1", at6), p3Floor, "ops", at6); !errors.Is(err, ErrInvalidBuildUp) {
		t.Fatalf("re-weighed by someone else: %v", err)
	}
	if _, err := x1.RecordULDReweighing(100, ReweighedByAirline, ev("RWG-1", at6), p3Floor, "ops", at6); !errors.Is(err, ErrInvalidBuildUp) {
		t.Fatalf("re-weighed below the tare and nets: %v", err)
	}
	no, err := x1.RecordULDReweighing(1525, ReweighedByAirline, ev("RWG-1", at6), p3Floor, "ops", at6)
	if err != nil {
		t.Fatal(err)
	}
	r := x1.State().BuildUp.Reweighings[no-1]
	if r.CargoKg != 1400 || r.ExpectedGrams != 1_300_000 || r.ToleranceGrams != 26_000 || !r.Variance || r.TareKg != 110 || r.NetsKg != 15 ||
		r.ReversalsSeen != 1 || r.CompletionNo != 1 {
		t.Fatalf("the re-weighing: %+v", r)
	}
	if w, covers := x1.EffectiveWeight(); !covers || w.ReweighingNo != 1 || w.CargoKg != 1400 || w.GrossKg != 1525 {
		t.Fatalf("the re-weighing is the ULD's weight: %+v %t", w, covers)
	}
	// 八.6e: its variance not accepted, the master does not take it; its chargeable weight is on the re-weighing (1,525 kg less
	// the 110 kg tare and the 15 kg nets)
	if u, _ := x1.CompletedULD(); u.WeightCovers || u.ChargeableKg != 1400 || u.ReweighingNo != 1 || u.Pieces != 4 {
		t.Fatalf("a re-weighing with its variance open: %+v", u)
	}
	blocked(t, CheckLoadPlan(d.input(bk1, nil)), "re-weighing 1 of the ULD of unit 1 finds 1400 kg of cargo against 1300 kg expected")
	if err = x1.AcceptULDReweighing(1, "", "sup", at6); !errors.Is(err, ErrInvalidBuildUp) {
		t.Fatalf("accepted without a reason: %v", err)
	}
	if err = x1.AcceptULDReweighing(1, "the airline's certified scale", "sup", at6); err != nil {
		t.Fatal(err)
	}
	if u, _ := x1.CompletedULD(); !u.WeightCovers {
		t.Fatal("the re-weighing's variance accepted, the master takes it")
	}
	// the two cartons tendered loose: the plan is whole again, on the re-weighing
	xt, err := OpenLoadExecution("T", "X-T", d.c, ExecutionTender, warehouse, "ops", at7)
	if err != nil {
		t.Fatal(err)
	}
	// (V2.141) the lot's 4 cartons on the PMC carry 1,300 kg, the 2 taken back having been weighed at 700 kg: loaded loose
	// and completing the lot, the 2 take what is left of its 2,000 kg, the 700 kg they weighed, not a share by pieces
	if err = errors.Join(xt.Start("ops", at7), xt.Load(LoadLine{Packs: 2, Evidence: ev("LOOSE-1", at7)}, d.c, l1, d.houses["SH-1"],
		LotLoad{Packs: 4, GrossWeight: 1300}, 4, "ops", at7)); err != nil {
		t.Fatal(err)
	}
	d.xs["X-T"] = xt
	check = CheckLoadPlan(d.input(bk1, nil))
	if len(check.Blocks) != 0 || check.ULDs[0].ReweighingNo != 1 || check.ULDs[0].CargoGrams != 1_400_000 || check.LooseGrams != 700_000 {
		t.Fatalf("the plan after the re-weighing and the loose tender: %+v %+v %d", check.Blocks, check.ULDs, check.LooseGrams)
	}
	p2, err := ConfirmLoadPlan("T", d.c, check, p, "ops", at7)
	if err != nil || p2.ULDs[0].ReweighingNo != 1 || p2.ULDs[0].CargoKg != 1400 {
		t.Fatalf("confirmed again: %+v %v", p2, err)
	}
	if ch := x1.Added(); len(ch.Reweighings) != 1 || len(ch.Reversals) != 1 {
		t.Fatalf("written: %+v", ch)
	}
	if back, err := RestoreLoadExecution(x1.State()); err != nil || !back.HandedOver() {
		t.Fatalf("restored: %v", err)
	}
}

// A PMC returned to the forwarder whole (整板取回): its hand-over ends and it is reopened with the take-back, so it takes
// no carrier's evidence; its completion and weighing become history and the plan blocks; packs come off it as taken
// back; weighed and completed again, it is handed over on its new completion. A ULD never handed over is not taken back
// and gives no packs back as taken back.
func TestAULDIsTakenBackWhole(t *testing.T) {
	d, p := handedOverDay(t)
	x1, x2 := d.xs["X-1"], d.xs["X-2"]
	if _, _, err := x1.RecordCarrierEvidence(CarrierEvidence{Fact: CarrierOffloaded, Pieces: 6, Transport: "MU587/10NOV", Evidence: ev("FSU-1", at5)}, "ops",
		at5); err != nil {
		t.Fatal(err)
	}
	if err := x1.TakeBackULD(d.c, "", ev("RET-1", at6), "ops", at6); !errors.Is(err, ErrInvalidBuildUp) {
		t.Fatalf("taken back without a reason: %v", err)
	}
	if err := x1.TakeBackULD(d.c, "the flight is cancelled", ev("RET-1", at6), "ops", at6); err != nil {
		t.Fatal(err)
	}
	st := x1.State()
	if x1.HandedOver() || st.State != ExecutionLoading || len(st.BuildUp.TakeBacks) != 1 || st.BuildUp.TakeBacks[0].CompletionNo != 1 ||
		len(st.BuildUp.Reopens) != 1 {
		t.Fatalf("taken back: %+v", st.BuildUp)
	}
	if _, err := RestoreLoadExecution(x1.State()); err != nil {
		t.Fatalf("restored with the carrier's evidence of its earlier hand-over: %v", err)
	}
	if err := x1.TakeBackULD(d.c, "again", ev("RET-2", at6), "ops", at6); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("taken back twice: %v", err)
	}
	if _, _, err := x1.RecordCarrierEvidence(CarrierEvidence{Fact: CarrierDeparted, Pieces: 6, Transport: "MU589/11NOV", Evidence: ev("FSU-2", at6)}, "ops",
		at6); err == nil {
		t.Fatal("the carrier's evidence on a ULD taken back")
	}
	check := CheckLoadPlan(d.input(bk1, nil))
	blocked(t, check, "the ULD of unit 1 holds cargo and is not completed")
	if p.Holds(check) {
		t.Fatal("the confirmation holds after a take-back")
	}
	if err := x1.UnloadWeighed(1, 1, kg(300), p3Floor, ReversalOffloadedByForwarder, ev("BACK-1", at6), d.lots["L-1"], "ops", at6); err != nil {
		t.Fatalf("a carton taken back off the returned ULD: %v", err)
	}
	d.complete(t, "X-1", 1825, at7)
	if err := x1.HandOverULD(d.c, ev("RCPT-X-1b", at8), "ops", at8); err != nil {
		t.Fatal(err)
	}
	if h, ok := x1.State().BuildUp.HandedOver(); !ok || h.CompletionNo != 2 || len(x1.State().BuildUp.HandOvers) != 2 {
		t.Fatalf("handed over again on its new completion: %+v", x1.State().BuildUp.HandOvers)
	}
	if ch := x1.Added(); len(ch.TakeBacks) != 1 || len(ch.Reopens) != 1 || len(ch.HandOvers) != 2 {
		t.Fatalf("written: %+v", ch)
	}
	if _, err := RestoreLoadExecution(x1.State()); err != nil {
		t.Fatalf("restored: %v", err)
	}
	// X-2's ULD, reopened before it is handed over: nothing comes off it as taken back
	d2 := newPlanDay(t, map[ShipmentID]int64{"SH-1": 2000, "SH-2": 2000})
	x2 = d2.xs["X-2"]
	if err := x2.TakeBackULD(d2.c, "returned", ev("RET-3", at5), "ops", at5); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("a ULD never handed over taken back: %v", err)
	}
	if err := x2.ReopenBuildUp(d2.c, "rework", "sup", at5); err != nil {
		t.Fatal(err)
	}
	if err := x2.UnloadWeighed(1, 1, kg(300), p3Floor, ReversalOffloadedByForwarder, ev("BACK-2", at5), d2.lots["L-2"], "ops", at5); !errors.Is(err,
		ErrInvalidLoad) || !strings.Contains(err.Error(), "never went to the airline") {
		t.Fatalf("taken back off a ULD never handed over: %v", err)
	}
}

// The review of the earlier hand-over, L3: an offload reported for the master that covers less than the ULD held then
// names no house, and packs taken back later do not make it cover the ULD.
func TestAPartOffloadStaysUnattributedAfterATakeBack(t *testing.T) {
	d, _ := handedOverDay(t)
	x1 := d.xs["X-1"]
	if _, _, err := x1.RecordCarrierEvidence(CarrierEvidence{Fact: CarrierOffloaded, Pieces: 2, Transport: "MU587/10NOV", Evidence: ev("FSU-1", at5)}, "ops",
		at5); err != nil {
		t.Fatal(err)
	}
	if off := x1.HousePieces("SH-1").Offloaded; off != 0 {
		t.Fatalf("2 of 6 offloaded for the master: %d attributed", off)
	}
	if err := x1.UnloadWeighed(1, 4, kg(1300), p3Floor, ReversalOffloadedByForwarder, ev("BACK-1", at6), d.lots["L-1"], "ops", at6); err != nil {
		t.Fatal(err)
	}
	if off := x1.HousePieces("SH-1").Offloaded; off != 0 {
		t.Fatalf("after 4 taken back, the earlier 2 of 6 offloaded: %d attributed", off)
	}
}

// V2.125's review (H1): a flight with no offload reported for the master offloads nothing of a ULD, whatever else is
// reported on it.
func TestAFlightWithNoMasterOffloadOffloadsNothing(t *testing.T) {
	for name, facts := range map[string][]CarrierEvidence{
		"accepted alone":         {{Fact: CarrierAccepted, Pieces: 6}},
		"departed 4 of 6":        {{Fact: CarrierDeparted, Pieces: 4}},
		"arrived alone":          {{Fact: CarrierArrived, Pieces: 6}},
		"accepted, then arrived": {{Fact: CarrierAccepted, Pieces: 6}, {Fact: CarrierArrived, Pieces: 6}},
	} {
		d, _ := handedOverDay(t)
		x1 := d.xs["X-1"]
		for i, f := range facts {
			f.Transport, f.Evidence = "MU587/10NOV", ev("FSU-"+name+string(rune('a'+i)), at5)
			if _, _, err := x1.RecordCarrierEvidence(f, "ops", at5); err != nil {
				t.Fatalf("%s: %v", name, err)
			}
		}
		if off := x1.HousePieces("SH-1").Offloaded; off != 0 {
			t.Errorf("%s: %d offloaded", name, off)
		}
	}
}

// V2.125's review (M1): an offload of the whole ULD covers the houses on it then. The PMC is offloaded whole and
// returned; 2 of SH-2's cartons are moved onto it from the tender: they were not on the flight.
func TestAWholeOffloadCoversTheHousesOnTheULDThen(t *testing.T) {
	d := newPlanDayOn(t, map[ShipmentID]int64{"SH-1": 2000, "SH-2": 2000}, true, 1)
	x1, xt := d.xs["X-1"], d.xs["X-T"]
	if err := x1.HandOverULD(d.c, ev("RCPT-1", at5), "ops", at5); err != nil {
		t.Fatal(err)
	}
	if _, _, err := x1.RecordCarrierEvidence(CarrierEvidence{Fact: CarrierOffloaded, Pieces: 6, Transport: "MU587/10NOV", Evidence: ev("FSU-1", at5)}, "ops",
		at5); err != nil {
		t.Fatal(err)
	}
	if err := x1.TakeBackULD(d.c, "returned", ev("RET-1", at6), "ops", at6); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(xt.Unload(1, 2, ReversalMisloaded, ev("OFF-T", at6), d.lots["L-2"], "ops", at6),
		x1.Load(LoadLine{Packs: 2, Evidence: ev("ON-1", at6)}, d.c, d.lots["L-2"], d.houses["SH-2"], LotLoad{}, 0, "ops", at6)); err != nil {
		t.Fatal(err)
	}
	if got := x1.HousePieces("SH-1").Offloaded; got != 6 {
		t.Fatalf("SH-1, on the PMC when it was offloaded: %d", got)
	}
	if got := x1.HousePieces("SH-2").Offloaded; got != 0 {
		t.Fatalf("SH-2, loaded onto the PMC after: %d", got)
	}
}

// V2.125's review (M2): the return receipt is dated not before the hand-over, and the airline's ticket not before the
// packs taken back it covers.
func TestTheReceiptsAreDatedAfterWhatTheyCover(t *testing.T) {
	d, _ := handedOverDay(t)
	x1 := d.xs["X-1"]
	if err := x1.TakeBackULD(d.c, "returned", ev("RET-0", at4), "ops", at6); !errors.Is(err, ErrInvalidEvidence) {
		t.Fatalf("a return receipt before the hand-over: %v", err)
	}
	if err := x1.UnloadWeighed(1, 2, kg(700), p3Floor, ReversalOffloadedByForwarder, ev("BACK-1", at6), d.lots["L-1"], "ops", at6); err != nil {
		t.Fatal(err)
	}
	if _, err := x1.RecordULDReweighing(1425, ReweighedByAirline, ev("RWG-0", at5), p3Floor, "ops", at7); !errors.Is(err, ErrInvalidEvidence) {
		t.Fatalf("a ticket from before the take-back: %v", err)
	}
	if _, err := x1.RecordULDReweighing(1425, ReweighedByAirline, ev("RWG-1", at6), p3Floor, "ops", at7); err != nil {
		t.Fatalf("a ticket after the take-back: %v", err)
	}
}

// V2.125's review (M3; 八.10 取回的货在原集拼改走散货，不重复计重): packs taken back and loaded again in the consolidation
// are not taken back from it; those taken back and not loaded again are, with their share of the lot's measure.
func TestPacksTakenBackAndLoadedAgainDidNotLeave(t *testing.T) {
	d, _ := handedOverDay(t)
	x1 := d.xs["X-1"]
	stamp := func(x *LoadExecution, at time.Time) { x.Stamp(at); x.Acknowledge() }
	for _, x := range d.xs {
		stamp(x, at5)
	}
	if err := x1.UnloadWeighed(1, 2, kg(700), p3Floor, ReversalOffloadedByForwarder, ev("BACK-1", at6), d.lots["L-1"], "ops", at6); err != nil {
		t.Fatal(err)
	}
	stamp(x1, at6)
	all := func() []*LoadExecution {
		var xs []*LoadExecution
		for _, x := range d.xs {
			xs = append(xs, x)
		}
		return xs
	}
	// (V2.141) the 2 cartons were weighed at 700 kg as they came off: that is what was taken back, not a share by pieces
	if backs, packs, grams, _ := HouseTakeBacks(all(), d.lots, "SH-1"); len(backs) != 1 || packs != 2 || grams != 700_000 {
		t.Fatalf("2 cartons taken back: %d %d %d", len(backs), packs, grams)
	}
	xt, err := OpenLoadExecution("T", "X-T", d.c, ExecutionTender, warehouse, "ops", at7)
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(xt.Start("ops", at7), xt.Load(LoadLine{Packs: 1, Evidence: ev("LOOSE-1", at7)}, d.c, d.lots["L-1"], d.houses["SH-1"], LotLoad{},
		0, "ops", at7)); err != nil {
		t.Fatal(err)
	}
	d.xs["X-T"] = xt
	stamp(xt, at7)
	if backs, packs, grams, _ := HouseTakeBacks(all(), d.lots, "SH-1"); len(backs) != 1 || packs != 1 || grams <= 0 || grams >= 667_000 {
		t.Fatalf("1 of the 2 loaded again: %d %d %d", len(backs), packs, grams)
	}
	if err = xt.Load(LoadLine{Packs: 1, Evidence: ev("LOOSE-2", at8)}, d.c, d.lots["L-1"], d.houses["SH-1"], LotLoad{}, 0, "ops", at8); err != nil {
		t.Fatal(err)
	}
	stamp(xt, at8)
	if backs, packs, _, _ := HouseTakeBacks(all(), d.lots, "SH-1"); backs != nil || packs != 0 {
		t.Fatalf("both loaded again: %d %d", len(backs), packs)
	}
}

// V2.125's review (L2, L5): a ULD returned after a partial take-back is estimated from its last weighing less what came
// off after it, once; a re-weighing above the limit the ULD was completed under blocks the plan.
func TestAReturnedULDIsEstimatedOnceAndARatedGrossHolds(t *testing.T) {
	d, _ := handedOverDay(t)
	x1 := d.xs["X-1"]
	if err := x1.UnloadWeighed(1, 2, kg(700), p3Floor, ReversalOffloadedByForwarder, ev("BACK-1", at6), d.lots["L-1"], "ops", at6); err != nil {
		t.Fatal(err)
	}
	limit := x1.State().BuildUp.Completions[0].LimitKg
	if limit == 0 {
		t.Fatal("the fixture's PMC has no limit")
	}
	if _, err := x1.RecordULDReweighing(limit+1, ReweighedByAirline, ev("RWG-1", at6), p3Floor, "ops", at6); err != nil {
		t.Fatal(err)
	}
	blocked(t, CheckLoadPlan(d.input(bk1, nil)), "on the airline's re-weighing 1, above its")
	d2, _ := handedOverDay(t)
	y := d2.xs["X-1"]
	if err := y.UnloadWeighed(1, 2, kg(700), p3Floor, ReversalOffloadedByForwarder, ev("BACK-1", at6), d2.lots["L-1"], "ops", at6); err != nil {
		t.Fatal(err)
	}
	if err := y.TakeBackULD(d2.c, "returned", ev("RET-1", at7), "ops", at7); err != nil {
		t.Fatal(err)
	}
	for _, u := range CheckLoadPlan(d2.input(bk1, nil)).ULDs {
		if u.ExecutionID == "X-1" && (u.CargoGrams != 1_300_000 || !u.Estimated) {
			t.Fatalf("the returned PMC's estimate: %+v", u)
		}
	}
}

// The verification of V2.125's review (N1): moving packs within the consolidation after a take-back does not hide it.
// SH-2's 6 cartons: 4 on tender X-T, 2 on tender X-U. X-T closes and 2 are taken back from it, and leave; X-U's 2 are
// unloaded and loaded again (a correction): 2 are taken back still.
func TestATakeBackStaysWhenOtherPacksMove(t *testing.T) {
	d := newPlanDayOn(t, map[ShipmentID]int64{"SH-1": 2000, "SH-2": 2000}, true, 1)
	xt, l2 := d.xs["X-T"], d.lots["L-2"]
	tick := at3
	stamp := func(x *LoadExecution) { tick = tick.Add(time.Minute); x.Stamp(tick); x.Acknowledge() }
	for _, x := range d.xs {
		stamp(x)
	}
	xu, err := OpenLoadExecution("T", "X-U", d.c, ExecutionTender, warehouse, "ops", at3)
	if err != nil {
		t.Fatal(err)
	}
	d.xs["X-U"] = xu
	if err = errors.Join(xt.Unload(1, 2, ReversalMisloaded, ev("MOVE-1", at3), l2, "ops", at3), xu.Start("ops", at3),
		xu.Load(LoadLine{Packs: 2, Evidence: ev("MOVE-2", at3)}, d.c, l2, d.houses["SH-2"], LotLoad{}, 0, "ops", at3)); err != nil {
		t.Fatal(err)
	}
	stamp(xt)
	stamp(xu)
	if err = xt.Close(ev("JJD-1", at4), "ops", at4); err != nil {
		t.Fatal(err)
	}
	stamp(xt)
	if err = xt.Unload(1, 2, ReversalOffloadedByForwarder, ev("BACK-1", at5), l2, "ops", at5); err != nil {
		t.Fatal(err)
	}
	stamp(xt)
	if err = errors.Join(xu.Unload(1, 2, ReversalMisloaded, ev("FIX-1", at5), l2, "ops", at5),
		xu.Load(LoadLine{Packs: 2, Evidence: ev("FIX-2", at5)}, d.c, l2, d.houses["SH-2"], LotLoad{}, 0, "ops", at5)); err != nil {
		t.Fatal(err)
	}
	stamp(xu)
	var all []*LoadExecution
	for _, x := range d.xs {
		all = append(all, x)
	}
	if backs, packs, grams, _ := HouseTakeBacks(all, d.lots, "SH-2"); len(backs) != 1 || packs != 2 || grams <= 0 {
		t.Fatalf("2 cartons taken back, the others moved: %d %d %d", len(backs), packs, grams)
	}
}

// The verification of V2.125's review (N3): an offload of the whole ULD reported as happening before the hand-over
// counts from the hand-over.
func TestAnOffloadDatedBeforeTheHandOverCoversTheULD(t *testing.T) {
	d, _ := handedOverDay(t)
	x1 := d.xs["X-1"]
	if _, _, err := x1.RecordCarrierEvidence(CarrierEvidence{Fact: CarrierOffloaded, Pieces: 6, Transport: "MU587/10NOV", Evidence: ev("FSU-1", t0)}, "ops",
		at5); err != nil {
		t.Fatal(err)
	}
	if off := x1.HousePieces("SH-1").Offloaded; off != 6 {
		t.Fatalf("the PMC offloaded whole, the report dated before its hand-over: %d", off)
	}
}

// V2.126 (八.7b): a house of a CLOSED air consolidation leaves it only when the consolidation plans ULDs (the caller
// has checked nothing of the house is loaded), not dated before its latest reversal there.
func TestAHouseOfAClosedAirConsolidationLeavesWhenItPlansULDs(t *testing.T) {
	for _, withULD := range []bool{false, true} {
		c := airConsol(t, "C-A")
		if withULD {
			if _, err := c.PlanULD(pmcRated(), "ops", t0.Add(30*time.Minute)); err != nil {
				t.Fatal(err)
			}
		}
		m, _ := NewMembership("T", "SH-1")
		if err := errors.Join(m.Attach(c, intent("SH-1", 1), "ops", t0.Add(time.Hour)),
			c.Close([]CargoScope{intent("SH-1", 1).Scope}, t0.Add(time.Hour), "", "ops", t0.Add(2*time.Hour))); err != nil {
			t.Fatal(err)
		}
		if !withULD {
			if err := m.DetachAfterReversals(c, at3, ReasonShutOut, "", "ops", at4); !errors.Is(err, ErrNotOpen) {
				t.Fatalf("a house of a closed air consolidation with no ULD: %v", err)
			}
			continue
		}
		if err := m.DetachAfterReversals(c, at4, ReasonShutOut, "", "ops", at3); !errors.Is(err, ErrInvalidChange) {
			t.Fatalf("dated before its latest reversal: %v", err)
		}
		if err := m.DetachAfterReversals(c, at3, ReasonShutOut, "", "ops", at4); err != nil {
			t.Fatalf("a consolidation that plans a ULD: %v", err)
		}
	}
}

// The review of V2.126 (M1): cartons that went to the airline come off a returned ULD only as taken back.
func TestCartonsThatWentToTheAirlineComeOffAsTakenBack(t *testing.T) {
	d, _ := handedOverDay(t)
	x1 := d.xs["X-1"]
	if err := x1.TakeBackULD(d.c, "returned", ev("RET-1", at6), "ops", at6); err != nil {
		t.Fatal(err)
	}
	if err := x1.UnloadWeighed(1, 2, kg(700), p3Floor, ReversalMisloaded, ev("OFF-1", at6), d.lots["L-1"], "ops", at6); !errors.Is(err, ErrInvalidLoad) {
		t.Fatalf("cartons that went to the airline off as misloaded: %v", err)
	}
	if err := x1.UnloadWeighed(1, 2, kg(700), p3Floor, ReversalOffloadedByForwarder, ev("OFF-2", at6), d.lots["L-1"], "ops", at6); err != nil {
		t.Fatalf("taken back: %v", err)
	}
}

// The review of V2.126's rework (M5): cartons loaded on a returned ULD that never went to the airline come off as
// MISLOADED or UNSTUFFED, not as taken back.
func TestCartonsNeverHandedOverAreNotTakenBack(t *testing.T) {
	d, _ := handedOverDay(t)
	x1, l1 := d.xs["X-1"], d.lots["L-1"]
	if err := x1.TakeBackULD(d.c, "returned", ev("RET-1", at6), "ops", at6); err != nil {
		t.Fatal(err)
	}
	if err := x1.UnloadWeighed(1, 2, kg(700), p3Floor, ReversalOffloadedByForwarder, ev("OFF-1", at6), l1, "ops", at6); err != nil {
		t.Fatal(err)
	}
	if err := x1.Load(LoadLine{Packs: 2, Evidence: ev("ON-2", at7)}, d.c, l1, d.houses["SH-1"], LotLoad{}, 0, "ops", at7); err != nil {
		t.Fatal(err)
	}
	if err := x1.UnloadWeighed(2, 2, kg(700), p3Floor, ReversalOffloadedByForwarder, ev("OFF-2", at8), l1, "ops", at8); !errors.Is(err, ErrInvalidLoad) {
		t.Fatalf("cartons never handed over taken back: %v", err)
	}
	if err := x1.UnloadWeighed(2, 2, kg(700), p3Floor, ReversalMisloaded, ev("OFF-3", at8), l1, "ops", at8); err != nil {
		t.Fatalf("misloaded: %v", err)
	}
}

// V2.130 (八.6e 2): a completed ULD reaches the master before it is handed over; a ULD reopened reaches it no more.
func TestACompletedULDReachesTheMasterBeforeItsHandOver(t *testing.T) {
	d := newPlanDay(t, map[ShipmentID]int64{"SH-1": 2000, "SH-2": 2000})
	x1 := d.xs["X-1"]
	if u, ok := x1.CompletedULD(); !ok || !u.WeightCovers || !u.HandedOverAt.IsZero() {
		t.Fatalf("completed, not handed over: %+v %t", u, ok)
	}
	if err := x1.HandOverULD(d.c, ev("RCPT-1", at5), "ops", at5); err != nil {
		t.Fatal(err)
	}
	if err := x1.TakeBackULD(d.c, "the flight is cancelled", ev("RET-1", at6), "ops", at6); err != nil {
		t.Fatal(err)
	}
	if u, ok := x1.CompletedULD(); ok {
		t.Fatalf("a ULD returned and reopened: %+v", u)
	}
}
