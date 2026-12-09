package domain

import (
	"errors"
	"slices"
	"testing"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// What was taken back from the carrier of a house after the tender, measured as its loaded measure is (V2.113): of 6
// cartons of 300 kg, 2 taken back by ops-5 are 2 packs of 100 kg, and 1 more by ops-6 makes 3 of 150 kg; packs taken
// off before the tender closed are none of it.
func TestHouseTakeBacksMeasuresWhatLeftAfterTheTender(t *testing.T) {
	c, entry, x := tender(t)
	lot := received(t)
	lots := map[CargoLotID]*CargoLot{lot.ID(): lot}
	at := t0.Add(5 * time.Hour)
	if err := errors.Join(x.Load(LoadLine{Packs: 6, Evidence: ev("TD-1", at)}, c, lot, entry, LotLoad{}, 0, "ops", at), x.Close(ev("TR-1", at), "ops", at)); err != nil {
		t.Fatal(err)
	}
	x.Stamp(at)
	if backs, packs, grams, _ := HouseTakeBacks([]*LoadExecution{x}, lots, "SH-1"); len(backs) != 0 || packs != 0 || grams != 0 {
		t.Fatalf("nothing taken back: %v %d %d", backs, packs, grams)
	}
	for i, who := range []string{"ops-5", "ops-6"} {
		when := at.Add(time.Duration(i+1) * time.Hour)
		if err := x.Unload(1, int64(2-i), ReversalOffloadedByForwarder, ev("UN-"+who, when), lot, who, when); err != nil {
			t.Fatal(err)
		}
		x.Stamp(when)
	}
	backs, packs, grams, _ := HouseTakeBacks([]*LoadExecution{x}, lots, "SH-1")
	if len(backs) != 2 || backs[0].Reversal.By != "ops-5" || backs[1].Reversal.By != "ops-6" || backs[0].ExecutionID != "X-1" || packs != 3 || grams != 150_000 {
		t.Fatalf("taken back: %+v, %d packs, %d g", backs, packs, grams)
	}
	if backs, _, _, _ := HouseTakeBacks([]*LoadExecution{x}, lots, "SH-9"); len(backs) != 0 {
		t.Fatalf("another house: %v", backs)
	}

	c2, entry2, before := tender(t)
	lot2 := received(t)
	if err := errors.Join(before.Load(LoadLine{Packs: 6, Evidence: ev("TD-1", at)}, c2, lot2, entry2, LotLoad{}, 0, "ops", at),
		before.Unload(1, 1, ReversalOffloadedByForwarder, ev("UN-1", at), lot2, "ops", at)); err != nil {
		t.Fatal(err)
	}
	before.Stamp(at)
	if err := before.Close(ev("TR-1", at.Add(time.Hour)), "ops", at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	before.Stamp(at.Add(time.Hour))
	if backs, _, _, _ := HouseTakeBacks([]*LoadExecution{before}, map[CargoLotID]*CargoLot{lot2.ID(): lot2}, "SH-1"); len(backs) != 0 || !slices.Equal(backs, nil) {
		t.Fatalf("taken off before the tender closed: %v", backs)
	}
}

// The review of V2.132 (W1, check 19): every carton of a house taken back, nothing of it loaded: what left is measured
// with its volume (1.2 m3 of the lot's), not unknown for want of anything left to measure.
func TestEveryCartonTakenBackKeepsItsVolume(t *testing.T) {
	c, entry, x := tender(t)
	l, err := ReceiveCargo("T", "L-1", warehouse, intent("SH-1", 1), cartons(6, ConditionGood, t0.Add(time.Hour)), "ops", t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	m := scale(300, t0.Add(2*time.Hour))
	m.Volume = kernel.Quantity{Unit: "CMQ", Amount: 1_200_000}
	if err = errors.Join(l.Measure(m, "ops", t0.Add(2*time.Hour)), l.Complete(intent("SH-1", 1), "ops", t0.Add(3*time.Hour))); err != nil {
		t.Fatal(err)
	}
	lots := map[CargoLotID]*CargoLot{l.ID(): l}
	at := t0.Add(5 * time.Hour)
	if err := errors.Join(x.Load(LoadLine{Packs: 6, Evidence: ev("TD-1", at)}, c, l, entry, LotLoad{}, 0, "ops", at), x.Close(ev("TR-1", at), "ops", at)); err != nil {
		t.Fatal(err)
	}
	x.Stamp(at)
	back := at.Add(time.Hour)
	if err := x.Unload(1, 6, ReversalOffloadedByForwarder, ev("UN-ALL", back), l, "ops-5", back); err != nil {
		t.Fatal(err)
	}
	x.Stamp(back)
	if _, packs, grams, cc := HouseTakeBacks([]*LoadExecution{x}, lots, "SH-1"); packs != 6 || grams != 300_000 || cc != 1_200_000 {
		t.Fatalf("every carton taken back: %d packs, %d g, %d cm3", packs, grams, cc)
	}
}
