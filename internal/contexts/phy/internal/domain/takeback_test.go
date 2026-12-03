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
	blocked(t, CheckLoadPlan(d.input(bk1, nil)), "re-weighing 1 of the ULD of unit 1 finds 1400 kg of cargo against 1300 kg expected")
	if err = x1.AcceptULDReweighing(1, "", "sup", at6); !errors.Is(err, ErrInvalidBuildUp) {
		t.Fatalf("accepted without a reason: %v", err)
	}
	if err = x1.AcceptULDReweighing(1, "the airline's certified scale", "sup", at6); err != nil {
		t.Fatal(err)
	}
	// the two cartons tendered loose: the plan is whole again, on the re-weighing
	xt, err := OpenLoadExecution("T", "X-T", d.c, ExecutionTender, warehouse, "ops", at7)
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(xt.Start("ops", at7), xt.Load(LoadLine{Packs: 2, Evidence: ev("LOOSE-1", at7)}, d.c, l1, d.houses["SH-1"], LotLoad{}, 0, "ops",
		at7)); err != nil {
		t.Fatal(err)
	}
	d.xs["X-T"] = xt
	check = CheckLoadPlan(d.input(bk1, nil))
	if len(check.Blocks) != 0 || check.ULDs[0].ReweighingNo != 1 || check.ULDs[0].CargoGrams != 1_400_000 || check.LooseGrams != 667_000 {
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
		ErrInvalidLoad) || !strings.Contains(err.Error(), "only from a ULD handed over") {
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
