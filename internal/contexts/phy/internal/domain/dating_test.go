package domain

import (
	"errors"
	"testing"
	"time"
)

// V2.135 (RP-L11): a ULD is not taken back at the instant of its hand-over, since what is loaded at that instant went to
// the airline with it; taken back after it, a carton loaded on it again comes off as unloaded, never as taken back.
func TestATakeBackIsDatedAfterTheHandOver(t *testing.T) {
	d := newPlanDayOn(t, map[ShipmentID]int64{"SH-1": 2000, "SH-2": 2000}, true, 1)
	x1, xt := d.xs["X-1"], d.xs["X-T"]
	if err := x1.HandOverULD(d.c, ev("RCPT-1", at5), "ops", at5); err != nil {
		t.Fatal(err)
	}
	if err := x1.TakeBackULD(d.c, "returned at once", ev("RET-1", at5), "ops", at5); !errors.Is(err, ErrInvalidChange) {
		t.Fatalf("taken back at the hand-over's instant: %v", err)
	}
	back := at5.Add(time.Minute)
	if err := x1.TakeBackULD(d.c, "returned", ev("RET-1", back), "ops", back); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(xt.Unload(1, 1, ReversalMisloaded, ev("OFF-T", back), d.lots["L-2"], "ops", back),
		x1.Load(LoadLine{Packs: 1, Evidence: ev("ON-1", back)}, d.c, d.lots["L-2"], d.houses["SH-2"], LotLoad{}, 0, "ops", back)); err != nil {
		t.Fatal(err)
	}
	line := len(x1.State().Lines)
	if err := x1.UnloadWeighed(line, 1, kg(333), p3Floor, ReversalOffloadedByForwarder, ev("BACK", at6), d.lots["L-2"], "ops", at6); !errors.Is(err,
		ErrInvalidLoad) {
		t.Fatalf("a carton loaded after the return taken back: %v", err)
	}
}

// V2.135 (the review's H1): a lot a whole transfer emptied, receiving cartons again, has no measure in force but keeps its
// stored measurement version, which a confirmation records for the database's gates.
func TestALotEmptiedByATransferKeepsItsStoredMeasurementNumber(t *testing.T) {
	at := t0.Add(5 * time.Hour)
	eight := intent("SH-1", 1)
	eight.Scope.Packs, eight.Scope.GrossWeight = 14, kg(700)
	src, err := ReceiveCargo("T", "L-1", warehouse, eight, cartons(6, ConditionGood, t0.Add(time.Hour)), "ops", t0.Add(time.Hour))
	if err != nil || src.Measure(scale(300, t0.Add(2*time.Hour)), "ops", t0.Add(2*time.Hour)) != nil {
		t.Fatal(err)
	}
	whole := moving(6, nil, at)
	whole.SourceIntent.Scope.Packs, whole.SourceEntryPacks = 8, 14
	if _, err := TransferPacks(src, whole, LotLoad{Packs: 0}, "ops", at); err != nil {
		t.Fatal(err)
	}
	later := at.Add(time.Hour)
	if err := src.Receive(cartons(2, ConditionGood, later), "ops", later); err != nil {
		t.Fatalf("more cartons received after the whole transfer: %v", err)
	}
	if m, ok := src.Measured(); ok || m.No != 0 || src.LatestMeasurementNo() != 1 {
		t.Fatalf("the measure in force %+v %v, the stored version %d", m, ok, src.LatestMeasurementNo())
	}
}
