package domain

import (
	"errors"
	"testing"
	"time"
)

// V2.142 (the owner's twenty-fourth decision; the review of V2.141, L2): a measurement is of the packs the lot had
// received when it was made. A lot of 6 cartons weighed at 600 kg: 2 go into a container by share, 200 kg. 2 more
// cartons are received. Until the lot is measured again no carton is loaded by share (the 600 kg are not of 8 cartons);
// cartons weighed for themselves are. Measured at 800 kg for its 8 cartons, the lot is loaded by share again: with 2
// cartons of 150 kg weighed for themselves and 2 by share on board at 200 kg, 1 more takes (800 - 150) x 3/6 = 325 less
// 200 = 125 kg.
func TestPacksReceivedAfterTheMeasurementAreNotLoadedByShare(t *testing.T) {
	c := seaConsol(t, "C-S", KindSeaLCLOwn)
	m, _ := NewMembership("T", "SH-1")
	if _, err := c.PlanLoadUnit(UnitContainer, unit22G1, "ops", t0.Add(30*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(m.Attach(c, seaIntent(1000), "ops", t0.Add(time.Hour)),
		c.Close([]CargoScope{seaIntent(1000).Scope}, t0.Add(time.Hour), "", "ops", t0.Add(2*time.Hour))); err != nil {
		t.Fatal(err)
	}
	lot, err := ReceiveCargo("T", "L-1", cfs, seaIntent(1000), cartons(6, ConditionGood, t0.Add(time.Hour)), "ops", t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err = lot.Measure(scale(600, t0.Add(2*time.Hour)), "ops", t0.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := lot.State().Measurements[0].ReceiptLines; got != 1 || lot.ReceivedSinceMeasured() {
		t.Fatalf("the first measurement is of %d receipt lines (want 1); received since: %v", got, lot.ReceivedSinceMeasured())
	}
	x, err := OpenStuffing("T", "X-1", c, 1, cfs, false, "ops", t0.Add(3*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	entry, _ := m.Live()
	at := t0.Add(4 * time.Hour)
	load := func(packs, weight int64, loaded LotLoad, at time.Time) error {
		line := LoadLine{Packs: packs, Evidence: ev("TALLY", at)}
		if weight > 0 {
			line.GrossWeight = kg(weight)
		}
		return x.Load(line, c, lot, entry, loaded, loaded.Packs, "ops", at)
	}
	if err = errors.Join(x.Start("ops", t0.Add(3*time.Hour)), load(2, 0, LotLoad{}, at)); err != nil {
		t.Fatal(err)
	}
	if err = lot.Receive(cartons(2, ConditionGood, at), "ops", at); err != nil {
		t.Fatal(err)
	}
	if !lot.ReceivedSinceMeasured() {
		t.Fatal("2 cartons received after the measurement: the lot does not say so")
	}
	if err = load(2, 0, LotLoad{Packs: 2, GrossWeight: 200}, at); !errors.Is(err, ErrMeasuredBeforeReceipt) || len(x.Lines()) != 1 {
		t.Fatalf("loaded by share of a measurement older than the lot's latest receipt: %v, %d lines", err, len(x.Lines()))
	}
	if err = load(2, 150, LotLoad{Packs: 2, GrossWeight: 200}, at); err != nil {
		t.Fatalf("cartons weighed for themselves: %v", err)
	}
	again := at.Add(time.Hour)
	if err = lot.Measure(scale(800, again), "ops", again); err != nil {
		t.Fatal(err)
	}
	if got := lot.State().Measurements[1].ReceiptLines; got != 2 || lot.ReceivedSinceMeasured() {
		t.Fatalf("the second measurement is of %d receipt lines (want 2); received since: %v", got, lot.ReceivedSinceMeasured())
	}
	if err = load(1, 0, LotLoad{Packs: 4, GrossWeight: 350, MeasuredPacks: 2, MeasuredGrossWeight: 150}, again); err != nil {
		t.Fatalf("loaded by share once the lot is measured again: %v", err)
	}
	if got := x.Lines()[2].GrossWeight; got != kg(125) {
		t.Fatalf("the carton takes %v, want 125 kg", got)
	}
	// restored: a measurement is of at least one receipt line, no fewer than the one before, no more than the lot has
	st := lot.State()
	if _, err = RestoreCargoLot(st); err != nil {
		t.Fatalf("restored: %v", err)
	}
	for name, change := range map[string]func(ms []Measurement){
		"of no receipt line":             func(ms []Measurement) { ms[0].ReceiptLines = 0 },
		"of fewer than the one before":   func(ms []Measurement) { ms[0].ReceiptLines = 2; ms[1].ReceiptLines = 1 },
		"of more lines than the lot has": func(ms []Measurement) { ms[1].ReceiptLines = 3 },
	} {
		bad := st
		bad.Measurements = append([]Measurement(nil), st.Measurements...)
		change(bad.Measurements)
		if _, err = RestoreCargoLot(bad); err == nil {
			t.Errorf("a measurement %s, restored", name)
		}
	}
}

// The owner's twenty-fifth decision (the review of V2.142: H1, M1, M2): while a lot has received packs after its
// measurement, nothing is divided by that measure. A lot of 10 cartons weighed at 1,000 kg, 2 more received.
//   - Part of it does not move: no measure can be derived for what stays.
//   - All of it does not move unweighed: the 1,000 kg are not of 12 cartons, and are not carried.
//   - All of it moves weighed: the new lot's measure is the weighing, of its transfer's line.
//   - A re-apportionment writes nothing: a line on board keeps what it carries.
func TestWhileALotHasReceivedSinceItsMeasurementNothingIsDividedByIt(t *testing.T) {
	at := t0.Add(5 * time.Hour)
	received := func() *CargoLot {
		t.Helper()
		i := intent("SH-1", 1)
		i.Scope.Packs, i.Scope.GrossWeight = 20, kg(1000)
		lot, err := ReceiveCargo("T", "L-1", warehouse, i, cartons(10, ConditionGood, t0.Add(time.Hour)), "ops", t0.Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		if err = errors.Join(lot.Measure(scale(1000, t0.Add(2*time.Hour)), "ops", t0.Add(2*time.Hour)),
			lot.Receive(cartons(2, ConditionGood, t0.Add(3*time.Hour)), "ops", t0.Add(3*time.Hour))); err != nil {
			t.Fatal(err)
		}
		return lot
	}
	weighed := scale(330, at)
	lot := received()
	if _, err := TransferPacks(lot, moving(3, &weighed, at), LotLoad{}, "ops", at); !errors.Is(err, ErrMeasuredBeforeReceipt) ||
		len(lot.State().Transfers) != 0 || len(lot.State().Measurements) != 1 {
		t.Fatalf("part of a lot measured before its latest receipt moved: %v, %+v", err, lot.State().Transfers)
	}
	all := func(weighing *Measurement) LotTransferRequest {
		r := moving(12, weighing, at)
		r.Intent.Scope.Packs, r.Intent.Scope.GrossWeight = 12, kg(1200)
		r.SourceIntent.Scope.Packs = 8 // the house plans the 8 it expects still; its entry planned 20
		return r
	}
	if _, err := TransferPacks(lot, all(nil), LotLoad{}, "ops", at); !errors.Is(err, ErrMeasuredBeforeReceipt) || len(lot.State().Transfers) != 0 {
		t.Fatalf("all of the lot moved unweighed, carrying a measure that was of 10 of its 12 cartons: %v", err)
	}
	whole := scale(1210, at)
	dst, err := TransferPacks(lot, all(&whole), LotLoad{}, "ops", at)
	if err != nil {
		t.Fatalf("all of the lot moved, weighed: %v", err)
	}
	if ms := dst.State().Measurements; len(ms) != 1 || ms[0].Method != MethodScale || ms[0].GrossWeight != kg(1210) || ms[0].ReceiptLines != 1 ||
		dst.ReceivedSinceMeasured() || len(lot.State().Measurements) != 1 {
		t.Fatalf("the new lot's measure is the weighing: %+v; the source's measurements %+v", ms, lot.State().Measurements)
	}
	// the re-check's N2: the source, emptied, has no measure in force; cartons received after are of a lot not measured,
	// and part of them moves weighed as from any lot never measured
	if err = lot.Receive(cartons(4, ConditionGood, at.Add(time.Hour)), "ops", at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, measured := lot.Measured(); measured || lot.ReceivedSinceMeasured() {
		t.Fatalf("a lot emptied by a transfer and received again: measured %v, received since its measurement %v; want neither", measured,
			lot.ReceivedSinceMeasured())
	}
	later := at.Add(2 * time.Hour)
	two := scale(100, later)
	r := moving(2, &two, later)
	r.ToLotID, r.Intent.ShipmentID, r.Operation = "L-3", "SH-1C", TransferOperation{ID: "OP-2", Shipment: "SH-1", NewShipment: "SH-1C", Lot: "L-1"}
	r.SourceIntent.Scope.Packs = 6
	if _, err = TransferPacks(lot, r, LotLoad{}, "ops", later); err != nil {
		t.Fatalf("2 of the 4 cartons received by the emptied lot moved, weighed: %v", err)
	}
	// a line on board keeps what it carries
	lot = received()
	x := stuffedWith(t, "X-1", 1, []LoadLine{shareLine("L-1", 2, 200, 0), ownLine("L-1", 2, 150, cm3(0))})
	if changed := ReapportionLot(lot, []*LoadExecution{x}, AllotmentOfWeighedLine, at); len(changed) != 0 || x.Lines()[0].GrossWeight != kg(200) ||
		len(x.Lines()[0].Allotments) != 0 {
		t.Fatalf("re-apportioned by a measure older than the lot's latest receipt: %d executions, %+v", len(changed), x.Lines()[0])
	}
	// measured again, the lines take their share: (1,300 - 150) x 2/10
	again := at.Add(time.Hour)
	if err = lot.Measure(scale(1300, again), "ops", again); err != nil {
		t.Fatal(err)
	}
	if changed := ReapportionLot(lot, []*LoadExecution{x}, AllotmentOfMeasurement, again); len(changed) != 1 || x.Lines()[0].GrossWeight != kg(230) {
		t.Fatalf("measured again: %d executions re-apportioned, the line carries %v (want 230 kg)", len(changed), x.Lines()[0].GrossWeight)
	}
}
