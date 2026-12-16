package domain

import (
	"errors"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// shareLine is a line apportioned from the lot's first measurement that took weight kg and volume cm3 when loaded.
func shareLine(lot CargoLotID, packs, weight, volume int64) LoadLine {
	return LoadLine{ShipmentID: "SH-1", LotID: lot, EntryNo: 1, Packs: packs, GrossWeight: kg(weight), Volume: cm3(volume), Basis: BasisApportioned,
		MeasurementNo: 1}
}

func lineOf(x *LoadExecution, no int) (LoadLine, int64, int64) {
	_, w, v := x.LineLive(no)
	return x.Lines()[no-1], w, v
}

// V2.125 L2 and the owner's twenty-third decision. A lot of 6 packs and 45,000 kg, 600 cm3: 2 packs weighed for
// themselves at 20,000 kg in container 1, the other 4 apportioned in container 2 with what is left, 25,000 kg.
//   - The 2 weighed packs are unloaded: container 2 is not touched, its line carries 25,000 kg still (until V2.141 the
//     division made at every reading gave it 45,000 x 4/6 = 30,000 kg: what the weighed packs said was forgotten).
//   - A re-apportionment with nothing new known changes nothing and writes nothing... except that the share, worked out
//     again without the weighed packs, is 30,000 kg: so no re-apportionment is made on an unload, and none here.
//   - The 2 packs are loaded again weighed at 10,000 kg: that says what the rest weighs, and the 4 packs take 45,000 -
//     10,000 = 35,000 kg, by an allotment of the cause WEIGHED_LINE that keeps what the line was loaded with.
func TestALineKeepsItsShareWhenWeighedPacksComeOffAndTakesItAgainWhenTheyAreWeighedBack(t *testing.T) {
	lot := measuredLot(t, "L-M", 6, 45000, 600, "CMQ")
	x1 := stuffedWith(t, "X-1", 1, []LoadLine{ownLine("L-M", 2, 20000, cm3(100))},
		Reversal{LineNo: 1, Packs: 2, GrossWeight: kg(20000), Volume: cm3(100), Reason: ReversalMisloaded})
	x2 := stuffedWith(t, "X-2", 2, []LoadLine{shareLine("L-M", 4, 25000, 500)})
	all, l := []*LoadExecution{x1, x2}, lots(lot)
	if w, v, ok := AllotLots(all, l).part("X-2", "L-M"); !ok || w != kg(25000) || v != cm3(500) {
		t.Fatalf("container 2 after the weighed packs came off: %v %v %v, want its 25,000 kg and 500 cm3", w, v, ok)
	}
	if _, _, ok := AllotLots(all, l).part("X-1", "L-M"); ok {
		t.Fatal("container 1 holds nothing of the lot")
	}
	// loaded again, weighed at 10,000 kg and 100 cm3
	again := t0.Add(5 * time.Hour)
	x1 = stuffedWith(t, "X-1", 1, []LoadLine{ownLine("L-M", 2, 20000, cm3(100)), ownLine("L-M", 2, 10000, cm3(100))},
		Reversal{LineNo: 1, Packs: 2, GrossWeight: kg(20000), Volume: cm3(100), Reason: ReversalMisloaded})
	changed := ReapportionLot(lot, []*LoadExecution{x1, x2}, AllotmentOfWeighedLine, again)
	if len(changed) != 1 || changed[0] != x2 {
		t.Fatalf("re-apportioned %d executions, want container 2 alone", len(changed))
	}
	line, w, v := lineOf(x2, 1)
	if w != 35000 || v != 500 || line.GrossWeight != kg(35000) || line.MeasurementNo != 1 {
		t.Fatalf("container 2's line after the weighed load: %d kg %d cm3, %+v", w, v, line)
	}
	if a := line.Allotments; len(a) != 1 || a[0].Cause != AllotmentOfWeighedLine || a[0].MeasurementNo != 1 || a[0].GrossWeight != kg(35000) ||
		a[0].Volume != cm3(500) || !a[0].At.Equal(again) || a[0].ReversalsSeen != 0 {
		t.Fatalf("the allotment: %+v", a)
	}
	if lw, lv, no := line.Loaded(); lw != kg(25000) || lv != cm3(500) || no != 1 {
		t.Fatalf("what the line was loaded with: %v %v at measurement %d", lw, lv, no)
	}
	if got := x2.Added().Allotted; len(got) != 1 {
		t.Fatalf("container 2 has %d lines to write an allotment for, want 1", len(got))
	}
	// asked again, nothing has changed: no second allotment
	if changed = ReapportionLot(lot, []*LoadExecution{x1, x2}, AllotmentOfWeighedLine, again); len(changed) != 0 || len(x2.Lines()[0].Allotments) != 1 {
		t.Fatalf("a second re-apportionment with nothing new wrote: %d executions, %d allotments", len(changed), len(x2.Lines()[0].Allotments))
	}
}

// LT-1. A lot of 10 packs and 1,000 kg, 4 of them apportioned on board at 400 kg. 3 of the others move to another
// shipment's lot weighed at 330 kg: the lot's measure of what stays is derived, 670 kg for 7 packs, and the 4 packs on
// board take 670 x 4/7 = 382.86, 382 kg of it (until V2.141 they kept the 400 kg of the older measure, and a ULD's
// expected gross read above what the lot weighs). A unload after it takes off the line's figure in force.
func TestLinesOnBoardTakeTheirShareOfTheMeasureATransferDerives(t *testing.T) {
	i := intent("SH-1", 1)
	i.Scope.Packs, i.Scope.GrossWeight = 10, kg(1000)
	at := t0.Add(time.Hour)
	lot, err := ReceiveCargo("T", "L-1", warehouse, i, cartons(10, ConditionGood, at), "ops", at)
	if err != nil {
		t.Fatal(err)
	}
	if err = lot.Measure(scale(1000, at.Add(time.Hour)), "ops", at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	x, err := RestoreLoadExecution(LoadExecutionState{TenantID: "T", ExecutionID: "X-T", ConsolidationID: "C-A", Kind: ExecutionTender, Mode: ModeAir,
		Facility: warehouse, State: ExecutionLoading, OpenedBy: "ops", OpenedAt: t0.Add(3 * time.Hour), StartedBy: "ops", StartedAt: t0.Add(3 * time.Hour),
		Lines: []LoadLine{{No: 1, ShipmentID: "SH-1", LotID: "L-1", EntryNo: 1, Packs: 4, GrossWeight: kg(400), Basis: BasisApportioned, MeasurementNo: 1,
			By: "ops", At: t0.Add(3 * time.Hour)}}})
	if err != nil {
		t.Fatal(err)
	}
	move := t0.Add(5 * time.Hour)
	to := intent("SH-1B", 1)
	to.Scope.Packs, to.Scope.GrossWeight = 3, kg(330)
	src := intent("SH-1", 2)
	src.Scope.Packs, src.Scope.GrossWeight = 7, kg(670)
	weighed := scale(330, move)
	dst, err := TransferPacks(lot, LotTransferRequest{ToLotID: "L-2", Intent: to, Packs: 3, Weighing: &weighed, LabelReference: "LBL", Evidence: ev("RELABEL", move),
		Operation: TransferOperation{ID: "OP-1", Shipment: "SH-1", NewShipment: "SH-1B", Lot: "L-1"}, SourceIntent: src, SourceEntryPacks: 10},
		LotLoad{Packs: 4, GrossWeight: 400}, "ops", move)
	if err != nil {
		t.Fatal(err)
	}
	if m, ok := lot.Measured(); !ok || m.Method != MethodDerived || m.GrossWeight != kg(670) || m.No != 2 || m.ReceiptLines != 1 {
		t.Fatalf("the measure of what stays: %+v", m)
	}
	if ms := dst.State().Measurements; len(ms) != 1 || ms[0].ReceiptLines != 1 || dst.ReceivedSinceMeasured() {
		t.Fatalf("the new lot's measure is of its transfer's line (V2.142): %+v", ms)
	}
	// LT-3: the new lot's line says the transfer took part of what the source held
	if l := dst.State().Lines; len(l) != 1 || l[0].TransferWhole || l[0].TransferFrom != "L-1" {
		t.Fatalf("the new lot's line: %+v", l)
	}
	if tr := lot.State().Transfers; len(tr) != 1 || tr[0].OperationID != "OP-1" {
		t.Fatalf("the transfer names its operation: %+v", tr)
	}
	if changed := ReapportionLot(lot, []*LoadExecution{x}, AllotmentOfMeasurement, move); len(changed) != 1 {
		t.Fatalf("re-apportioned %d executions", len(changed))
	}
	line, w, _ := lineOf(x, 1)
	if w != 382 || line.MeasurementNo != 2 || len(line.Allotments) != 1 || line.Allotments[0].Cause != AllotmentOfMeasurement {
		t.Fatalf("the line on board after the transfer: %d kg, %+v", w, line)
	}
	if lw, _, no := line.Loaded(); lw != kg(400) || no != 1 {
		t.Fatalf("what the line was loaded with: %v at measurement %d", lw, no)
	}
	if err = x.Unload(1, 1, ReversalMisloaded, ev("TALLY", move.Add(time.Hour)), lot, "ops", move.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if r := x.State().Reversals; len(r) != 1 || r[0].GrossWeight != kg(95) { // 382 x 1/4 = 95.5, rounded down
		t.Fatalf("the reversal takes off the figure in force: %+v", r)
	}
	if packs, w, _ := x.LineLive(1); packs != 3 || w != 287 {
		t.Fatalf("the line after the unload: %d packs, %d kg", packs, w)
	}
	// a second measure: the allotment counts the reversal made before it, and the line's 3 packs take 3/7 of 700 kg
	later := move.Add(2 * time.Hour)
	if err = lot.Measure(scale(700, later), "ops", later); err != nil {
		t.Fatal(err)
	}
	ReapportionLot(lot, []*LoadExecution{x}, AllotmentOfMeasurement, later)
	line, w, _ = lineOf(x, 1)
	if w != 300 || len(line.Allotments) != 2 || line.Allotments[1].ReversalsSeen != 1 || line.MeasurementNo != 3 {
		t.Fatalf("the line after the lot is measured again: %d kg, %+v", w, line)
	}
	// restored, the line is what it was
	st := x.State()
	st.Lines = x.Lines()
	back, err := RestoreLoadExecution(st)
	if err != nil {
		t.Fatalf("restored: %v", err)
	}
	if packs, w, _ := back.LineLive(1); packs != 3 || w != 300 {
		t.Fatalf("restored: %d packs, %d kg", packs, w)
	}
}

// The owner's twenty-second decision, 2: a ULD weighed before its lines took their share of a new measure of their lot
// is weighed again before it is completed. 6 cartons of 300 kg on a PMC of 110 kg with 15 kg of nets, weighed at 425
// kg; the lot is then weighed at 320 kg and the line carries 320 kg: the completion is refused until the ULD is weighed
// again, against 445 kg.
func TestAULDWeighedBeforeItsLinesTookTheirShareIsWeighedAgain(t *testing.T) {
	c, x, lot := builtUpLot(t, pmcRated())
	if _, err := x.RecordBuildUp(c, pmcULD, "ops", at4); err != nil {
		t.Fatal(err)
	}
	if _, err := x.RecordServiceabilityCheck(true, "", ev("SVC", at4), "ops", at4); err != nil {
		t.Fatal(err)
	}
	if _, err := x.WeighBuildUp(425, "SCALE-1", ev("T-1", at4), p3Floor, whole, "ops", at4); err != nil {
		t.Fatal(err)
	}
	at5 := at4.Add(time.Hour)
	if err := lot.Measure(scale(320, at5), "ops", at5); err != nil {
		t.Fatal(err)
	}
	if changed := ReapportionLot(lot, []*LoadExecution{x}, AllotmentOfMeasurement, at5); len(changed) != 1 {
		t.Fatalf("re-apportioned %d executions", len(changed))
	}
	if _, w, _ := x.LineLive(1); w != 320 {
		t.Fatalf("the line carries %d kg, want 320", w)
	}
	in := tagIn
	in.Tag = ev("TAG-1", at5)
	err := x.CompleteBuildUp(c, in, whole, "ops", at5)
	if err == nil || !strings.Contains(err.Error(), "took their share of their lots' new measure; weigh it again") {
		t.Fatalf("completed on a weighing made before the re-apportionment: %v", err)
	}
	no, err := x.WeighBuildUp(445, "SCALE-1", ev("T-2", at5), p3Floor, whole, "ops", at5)
	if err != nil {
		t.Fatal(err)
	}
	if w := x.State().BuildUp.Weighings[no-1]; w.ExpectedKg != 445 || w.AllotmentsSeen != 1 || w.Variance {
		t.Fatalf("the second weighing: %+v", w)
	}
	if err = x.CompleteBuildUp(c, in, whole, "ops", at5); err != nil {
		t.Fatalf("completed once weighed again: %v", err)
	}
}

// LT-5: a transfer names the re-plan operation it is a step of, which cut this lot's house for the shipment that takes
// the packs and moves packs of this lot.
func TestATransferNamesItsOperation(t *testing.T) {
	at := t0.Add(5 * time.Hour)
	weighed := scale(300, at)
	for name, change := range map[string]func(*LotTransferRequest){
		"no operation":                      func(r *LotTransferRequest) { r.Operation = TransferOperation{} },
		"an operation that cut another":     func(r *LotTransferRequest) { r.Operation.Shipment = "SH-9" },
		"an operation for another shipment": func(r *LotTransferRequest) { r.Operation.NewShipment = "SH-9B" },
		"an operation moving another lot":   func(r *LotTransferRequest) { r.Operation.Lot = "L-9" },
	} {
		src := eighteenOfTwenty(t)
		r := moving(6, &weighed, at)
		change(&r)
		if _, err := TransferPacks(src, r, LotLoad{Packs: 10}, "ops", at); !errors.Is(err, ErrInvalidTransfer) || !strings.Contains(err.Error(), "operation") {
			t.Errorf("%s: %v", name, err)
		}
		if len(src.State().Transfers) != 0 {
			t.Errorf("%s: the refused transfer was recorded", name)
		}
	}
}

// LT-3: restored, a lot carries its source's measure (CARRIED) only when its transfer lines say the transfer took all
// the source held, and every line of the transfer says the same.
func TestOnlyAWholeTransferCarriesTheSourcesMeasure(t *testing.T) {
	at := t0.Add(5 * time.Hour)
	i := intent("SH-1", 1)
	i.Scope.Packs, i.Scope.GrossWeight = 4, kg(200)
	src, err := ReceiveCargo("T", "L-1", warehouse, i, cartons(4, ConditionGood, t0.Add(time.Hour)), "ops", t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err = src.Measure(scale(200, t0.Add(2*time.Hour)), "ops", t0.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	to := intent("SH-1B", 1)
	to.Scope.Packs, to.Scope.GrossWeight = 4, kg(200)
	left := intent("SH-1", 2)
	left.Scope.Packs, left.Scope.GrossWeight = 1, kg(50) // FUL plans the carton it expects still; the source's entry planned 5
	dst, err := TransferPacks(src, LotTransferRequest{ToLotID: "L-2", Intent: to, Packs: 4, LabelReference: "LBL", Evidence: ev("RELABEL", at),
		Operation: TransferOperation{ID: "OP-1", Shipment: "SH-1", NewShipment: "SH-1B", Lot: "L-1"}, SourceIntent: left, SourceEntryPacks: 5},
		LotLoad{}, "ops", at)
	if err != nil {
		t.Fatal(err)
	}
	st := dst.State()
	if len(st.Lines) != 1 || !st.Lines[0].TransferWhole || len(st.Measurements) != 1 || st.Measurements[0].Method != MethodCarried {
		t.Fatalf("all the source held moved unweighed: %+v %+v", st.Lines, st.Measurements)
	}
	if _, err = RestoreCargoLot(st); err != nil {
		t.Fatalf("restored: %v", err)
	}
	part := st
	part.Lines = append([]ReceiptLine(nil), st.Lines...)
	part.Lines[0].TransferWhole = false
	if _, err = RestoreCargoLot(part); err == nil {
		t.Fatal("a lot whose transfer took part of its source carries the source's measure, restored")
	}
	received := st
	received.Lines = append([]ReceiptLine(nil), st.Lines...)
	received.Lines = append(received.Lines, ReceiptLine{No: 2, Packs: 1, PackageType: "CT", Condition: ConditionGood, By: "ops", At: at.Add(time.Hour),
		Evidence: ev("RCV", at.Add(time.Hour)), TransferWhole: true})
	if _, err = RestoreCargoLot(received); err == nil {
		t.Fatal("a physical receipt line that says it is a whole transfer, restored")
	}
}

// Restored allotments: on a line apportioned from its lot's measure only, in the measurements' order, the line's figure
// the last one's.
func TestRestoredAllotmentsAreWhole(t *testing.T) {
	at := t0.Add(5 * time.Hour)
	base := func() LoadExecutionState {
		l := shareLine("L-M", 4, 382, 0)
		l.Volume = kernel.Quantity{}
		l.No, l.By, l.At = 1, "ops", t0.Add(3*time.Hour)
		l.MeasurementNo, l.LoadedGrossWeight, l.LoadedMeasurementNo = 2, kg(400), 1
		l.Allotments = []LineAllotment{{MeasurementNo: 2, Cause: AllotmentOfMeasurement, GrossWeight: kg(382), At: at}}
		return LoadExecutionState{TenantID: "T", ExecutionID: "X-1", ConsolidationID: "C-S", Kind: ExecutionStuffing, Mode: ModeSea, Facility: cfs,
			LoadUnitNo: 1, State: ExecutionLoading, OpenedBy: "ops", OpenedAt: t0.Add(3 * time.Hour), StartedBy: "ops", StartedAt: t0.Add(3 * time.Hour),
			Lines: []LoadLine{l}}
	}
	if _, err := RestoreLoadExecution(base()); err != nil {
		t.Fatalf("a line with its allotment: %v", err)
	}
	// the review's M3: no allotment of a line with no pack on board then
	empty := base()
	empty.Reversals = []Reversal{{No: 1, LineNo: 1, Packs: 4, GrossWeight: kg(400), Reason: ReversalMisloaded, By: "ops", At: t0.Add(4 * time.Hour)}}
	empty.Lines[0].Allotments[0].ReversalsSeen = 1
	if _, err := RestoreLoadExecution(empty); err == nil || !strings.Contains(err.Error(), "no pack on board") {
		t.Errorf("an allotment of a line whose packs were all unloaded before it: %v", err)
	}
	for name, change := range map[string]func(l *LoadLine){
		"a figure that is not the last allotment's": func(l *LoadLine) { l.GrossWeight = kg(400) },
		"a measurement that is not the last one's":  func(l *LoadLine) { l.MeasurementNo = 1 },
		"an allotment of an older measurement":      func(l *LoadLine) { l.LoadedMeasurementNo = 3 },
		"an allotment on a line measured for itself": func(l *LoadLine) {
			l.Basis = BasisMeasured
		},
		"an unknown cause":                     func(l *LoadLine) { l.Allotments[0].Cause = "RECEIPT" },
		"more reversals seen than there are":   func(l *LoadLine) { l.Allotments[0].ReversalsSeen = 1 },
		"no time":                              func(l *LoadLine) { l.Allotments[0].At = time.Time{} },
		"a loaded figure without an allotment": func(l *LoadLine) { l.Allotments, l.MeasurementNo, l.GrossWeight = nil, 1, kg(400) },
	} {
		st := base()
		change(&st.Lines[0])
		if _, err := RestoreLoadExecution(st); err == nil {
			t.Errorf("%s: restored", name)
		}
	}
}
