package domain

import (
	"errors"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

func screening(o Outcome, at time.Time) Screening {
	return Screening{Outcome: o, Screener: "PVG security", Method: "XRAY", Reference: "SCR-" + string(o), Evidence: ev("SCR", at)}
}

// eighteenOfTwenty is an AIR lot of SH-1, which plans 20 cartons: 18 received, weighed at 900 kg, screened PASSED,
// completed with 2 short.
func eighteenOfTwenty(t *testing.T) *CargoLot {
	t.Helper()
	i := intent("SH-1", 1)
	i.Scope.Packs, i.Scope.GrossWeight = 20, kg(1000)
	at := t0.Add(time.Hour)
	l, err := ReceiveCargo("T", "L-1", warehouse, i, cartons(18, ConditionGood, at), "ops", at)
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(l.Measure(scale(900, at.Add(time.Hour)), "ops", at.Add(time.Hour)), l.Screen(screening(ScreeningPassed, at.Add(time.Hour)), "ops",
		at.Add(time.Hour)), l.Complete(i, "ops", at.Add(2*time.Hour))); err != nil {
		t.Fatal(err)
	}
	return l
}

// moving is a transfer to SH-1B, which plans the 8 that move of SH-1's obligation; SH-1 plans the 12 it keeps.
func moving(packs int64, weighing *Measurement, at time.Time) LotTransferRequest {
	i := intent("SH-1B", 1)
	i.Scope.Packs, i.Scope.GrossWeight = 8, kg(400)
	s := intent("SH-1", 2)
	s.Scope.Packs, s.Scope.GrossWeight = 12, kg(600)
	return LotTransferRequest{ToLotID: "L-2", Intent: i, Packs: packs, Weighing: weighing, LabelReference: "LBL-SH-1B", Evidence: ev("RELABEL", at),
		Operation:    TransferOperation{ID: "OP-1", Shipment: "SH-1", NewShipment: i.ShipmentID, Lot: "L-1"},
		SourceIntent: s, SourceEntryPacks: 20} // PHY's entry of SH-1 still plans 20: the refresh follows the transfer
}

// V2.189's recheck, R1: the packs move only while the operation's cut stands. PHY's entry before it planned 24, more than
// FUL did (the worker was behind), so that alone would let the transfer through after the plan was raised to 20 again.
func TestNothingMovesOnceTheCutWasUndone(t *testing.T) {
	at := t0.Add(5 * time.Hour)
	w := scale(290, at)
	for now, moves := range map[int64]bool{11: true, 12: true, 13: false, 18: false} {
		r := moving(6, &w, at)
		r.SourceEntryPacks = 24
		r.Operation.CutFrom, r.Operation.CutObligation, r.Operation.CutTo = 5, r.SourceIntent.Parts[0].ObligationID, 12
		r.SourceIntent.Scope.Packs, r.SourceIntent.Parts[0].Packs = now, now
		_, err := TransferPacks(eighteenOfTwenty(t), r, LotLoad{Packs: 10}, "ops", at)
		if moves && err != nil || !moves && (!errors.Is(err, ErrInvalidTransfer) || !strings.Contains(err.Error(), "not given up any more")) {
			t.Errorf("cut to 12, FUL plans %d now: %v", now, err)
		}
	}
}

// 八.7c's acceptance example: 20 planned, 18 received, 10 loaded; the house keeps 12 and 8 move, 6 of them received.
func TestReceivedCartonsMoveToTheNewShipmentsLot(t *testing.T) {
	src, at := eighteenOfTwenty(t), t0.Add(5*time.Hour)
	w := scale(290, at)
	if _, err := TransferPacks(src, moving(6, nil, at), LotLoad{Packs: 10}, "ops", at); !errors.Is(err, ErrInvalidTransfer) {
		t.Fatalf("part of the lot moves unweighed: %v", err)
	}
	if _, err := TransferPacks(src, moving(9, &w, at), LotLoad{Packs: 10}, "ops", at); !errors.Is(err, ErrConservation) {
		t.Fatalf("9 packs move, 8 are free: %v", err)
	}
	same := moving(6, &w, at)
	same.Intent.ShipmentID = "SH-1"
	if _, err := TransferPacks(src, same, LotLoad{Packs: 10}, "ops", at); !errors.Is(err, ErrInvalidTransfer) {
		t.Fatalf("to the lot's own shipment: %v", err)
	}
	uncut := moving(6, &w, at) // 八.7d 4: SH-1 still plans 20, nothing was re-planned
	uncut.SourceIntent.Scope.Packs = 20
	if _, err := TransferPacks(src, uncut, LotLoad{Packs: 10}, "ops", at); !errors.Is(err, ErrInvalidTransfer) {
		t.Fatalf("a transfer with no re-plan: %v", err)
	}
	other := moving(6, &w, at)
	other.Intent.Parts[0].ObligationID = "OB-9"
	if _, err := TransferPacks(src, other, LotLoad{Packs: 10}, "ops", at); !errors.Is(err, ErrInvalidTransfer) {
		t.Fatalf("to a shipment of another obligation: %v", err)
	}
	heavy := scale(900, at)
	if _, err := TransferPacks(src, moving(6, &heavy, at), LotLoad{Packs: 10}, "ops", at); !errors.Is(err, ErrInvalidTransfer) {
		t.Fatalf("the moved cartons weigh all the lot's measure: %v", err)
	}
	dst, err := TransferPacks(src, moving(6, &w, at), LotLoad{Packs: 10}, "ops", at)
	if err != nil {
		t.Fatal(err)
	}
	if src.Received() != 18 || src.Holds() != 12 || dst.Received() != 6 || dst.Holds() != 6 || !dst.State().Lines[0].Transferred() {
		t.Fatalf("source received %d holds %d; new lot %d %d %+v", src.Received(), src.Holds(), dst.Received(), dst.Holds(), dst.State().Lines)
	}
	if m, _ := src.Measured(); m.Method != MethodDerived || m.GrossWeight != kg(610) || m.TransferNo != 1 {
		t.Fatalf("what stays is 900 - 290: %+v", m)
	}
	if m, _ := dst.Measured(); m.Method != MethodScale || m.GrossWeight != kg(290) {
		t.Fatalf("the new lot's measure is the weighing: %+v", m)
	}
	if s := dst.State().Screenings; len(s) != 1 || s[0].Outcome != ScreeningPassed || s[0].InheritedFromLot != "L-1" || s[0].InheritedFromNo != 1 {
		t.Fatalf("the screening goes with the cartons: %+v", s)
	}
	if _, err := TransferPacks(src, moving(3, &w, at), LotLoad{Packs: 10}, "ops", at); !errors.Is(err, ErrConservation) {
		t.Fatalf("3 more move, 2 are free: %v", err)
	}
	// the house plans 12 now, which the lot holds: its short receipt is resolved by the re-plan
	twelve := intent("SH-1", 2)
	twelve.Scope.Packs = 12
	if err := src.Resolve(1, ResolvedByReplan, "", "", twelve, "ops", at); err != nil {
		t.Fatalf("the short receipt after the re-plan: %v", err)
	}
	// the 2 short cartons arrive for the new shipment and are received on its lot
	if err := dst.Receive(cartons(2, ConditionGood, at.Add(time.Hour)), "ops", at.Add(time.Hour)); err != nil || dst.Holds() != 8 {
		t.Fatalf("the short cartons arrive: %v, %d", err, dst.Holds())
	}
	for _, l := range []*CargoLot{src, dst} {
		if _, err := RestoreCargoLot(l.State()); err != nil {
			t.Fatalf("restore %s: %v", l.ID(), err)
		}
	}
}

// All the lot holds moves unweighed: its measure goes with it; a failed screening stays failed; the source reports no
// measure of cartons it no longer holds (八.7d 1).
func TestAWholeLotMovesWithItsMeasureAndItsFailedScreening(t *testing.T) {
	at := t0.Add(5 * time.Hour)
	eight := intent("SH-1", 1)
	eight.Scope.Packs, eight.Scope.GrossWeight = 14, kg(700)
	src, err := ReceiveCargo("T", "L-1", warehouse, eight, cartons(6, ConditionGood, t0.Add(time.Hour)), "ops", t0.Add(time.Hour))
	if err != nil || src.Measure(scale(300, t0.Add(2*time.Hour)), "ops", t0.Add(2*time.Hour)) != nil {
		t.Fatal(err)
	}
	if err := src.Screen(screening(ScreeningFailed, t0.Add(4*time.Hour)), "ops", t0.Add(4*time.Hour)); err != nil {
		t.Fatal(err)
	}
	whole := moving(6, nil, at)
	whole.SourceIntent.Scope.Packs, whole.SourceEntryPacks = 8, 14 // SH-1 keeps its 8 short
	if _, err := TransferPacks(src, whole, LotLoad{Packs: 1}, "ops", at); !errors.Is(err, ErrConservation) {
		t.Fatalf("a loaded pack does not move: %v", err)
	}
	dst, err := TransferPacks(src, whole, LotLoad{Packs: 0}, "ops", at)
	if err != nil {
		t.Fatal(err)
	}
	if m, _ := dst.Measured(); m.Method != MethodCarried || m.GrossWeight != kg(300) {
		t.Fatalf("the source's measure is carried: %+v", m)
	}
	if _, ok := src.Measured(); ok || src.Holds() != 0 || len(src.State().Measurements) != 1 {
		t.Fatalf("nothing derived, and no measure of what it no longer holds: %+v, %d", src.State().Measurements, src.Holds())
	}
	if dst.Screened() != ScreeningFailed {
		t.Fatalf("a failed screening stays failed: %s", dst.Screened())
	}
	// the check of the corrections: N3, the emptied lot, still receiving, closes; N4, a DERIVED of a whole transfer added
	// later is not restored
	if err = src.Close(0, 0, whole.SourceIntent, "ops", at.Add(time.Hour)); err != nil || src.Current() != LotClosed {
		t.Fatalf("the emptied lot closes: %v", err)
	}
	st := src.State()
	st.Measurements = append(st.Measurements, Measurement{No: 2, GrossWeight: kg(5), Method: MethodDerived, Evidence: ev("X", at), By: "x", At: at,
		TransferNo: 1})
	if _, err = RestoreCargoLot(st); !errors.Is(err, ErrInvalidLot) {
		t.Fatalf("a measure derived for a lot that kept nothing: %v", err)
	}
}

// A stored lot's transfer facts are checked when it is restored.
func TestATransferredLotIsRestoredOnlyConsistent(t *testing.T) {
	src, at := eighteenOfTwenty(t), t0.Add(5*time.Hour)
	w := scale(290, at)
	dst, err := TransferPacks(src, moving(6, &w, at), LotLoad{Packs: 10}, "ops", at)
	if err != nil {
		t.Fatal(err)
	}
	for name, tamper := range map[string]func(s, d *CargoLotState){
		"a derived measure naming no transfer": func(s, _ *CargoLotState) { s.Measurements[len(s.Measurements)-1].TransferNo = 0 },
		"more moved out than received":         func(s, _ *CargoLotState) { s.Transfers[0].Packs = 19 },
		"an inherited screening on a lot received": func(s, _ *CargoLotState) {
			s.Screenings[0].InheritedFromLot, s.Screenings[0].InheritedFromNo = "L-0", 1
		},
		"a carried measure on a lot received":      func(s, _ *CargoLotState) { s.Measurements[0].Method = MethodCarried },
		"a transfer line after the first":          func(_, d *CargoLotState) { d.Lines = append(d.Lines, d.Lines[0]); d.Lines[1].No = 2 },
		"an inherited screening from another lot":  func(_, d *CargoLotState) { d.Screenings[0].InheritedFromLot = "L-9" },
		"a transfer line naming no transfer":       func(_, d *CargoLotState) { d.Lines[0].TransferNo = 0 },
		"a transfer to the lot's own shipment":     func(s, _ *CargoLotState) { s.Transfers[0].ToShipmentID = "SH-1" },
		"a transfer without the labels' reference": func(s, _ *CargoLotState) { s.Transfers[0].LabelReference = "" },
	} {
		s, d := src.State(), dst.State()
		tamper(&s, &d)
		_, e1 := RestoreCargoLot(s)
		_, e2 := RestoreCargoLot(d)
		if !errors.Is(e1, ErrInvalidLot) && !errors.Is(e2, ErrInvalidLot) {
			t.Fatalf("%s: restored", name)
		}
	}
}

// 八.7d 1, 3 and 5: damaged cartons move as damaged and the source counts damage net of them; a lot measured with a
// volume needs the moved cartons' volume; after a transfer, a load takes its share of the derived measure, never 0.
func TestMovedCartonsKeepTheirConditionVolumeAndWeight(t *testing.T) {
	at := t0.Add(time.Hour)
	i := intent("SH-1", 1)
	i.Scope.Packs, i.Scope.GrossWeight, i.Scope.Volume = 20, kg(1000), kernel.Quantity{Unit: "MTQ", Amount: 10}
	src, err := ReceiveCargo("T", "L-1", warehouse, i, cartons(16, ConditionGood, at), "ops", at)
	if err != nil {
		t.Fatal(err)
	}
	m := scale(900, at.Add(time.Hour))
	m.Volume = kernel.Quantity{Unit: "MTQ", Amount: 9}
	if err = errors.Join(src.Receive(cartons(2, ConditionDamaged, at.Add(time.Minute)), "ops", at.Add(time.Minute)),
		src.Measure(m, "ops", at.Add(time.Hour))); err != nil {
		t.Fatal(err)
	}
	move := at.Add(2 * time.Hour)
	w := scale(100, move)
	r := moving(2, &w, move)
	r.Intent.Scope.Volume, r.SourceIntent.Scope.Volume = kernel.Quantity{Unit: "MTQ", Amount: 1}, kernel.Quantity{Unit: "MTQ", Amount: 9}
	r.Damaged, r.DamagedStated = 2, true
	if _, err = TransferPacks(src, r, LotLoad{Packs: 0}, "ops", move); !errors.Is(err, ErrInvalidTransfer) {
		t.Fatalf("the moved cartons weighed with no volume, the lot measured with one: %v", err)
	}
	r.Weighing.Volume = kernel.Quantity{Unit: "MTQ", Amount: 1}
	r.DamagedStated = false
	if _, err = TransferPacks(src, r, LotLoad{Packs: 0}, "ops", move); !errors.Is(err, ErrInvalidTransfer) {
		t.Fatalf("the lot holds damaged cartons and the request does not say which move: %v", err)
	}
	r.DamagedStated, r.Damaged, r.Packs = true, 3, 3
	if _, err = TransferPacks(src, r, LotLoad{Packs: 0}, "ops", move); !errors.Is(err, ErrInvalidTransfer) {
		t.Fatalf("3 cartons not in good condition, 2 held: %v", err)
	}
	// since V2.138 a transfer does not change a condition: the lot holds its 2 cartons DAMAGED, not WET
	r.Damaged, r.DamagedCondition = 2, ConditionWet
	if _, err = TransferPacks(src, r, LotLoad{Packs: 0}, "ops", move); !errors.Is(err, ErrInvalidTransfer) || !strings.Contains(err.Error(), "2 packs WET") {
		t.Fatalf("damaged cartons moved as wet: %v", err)
	}
	// the check's C6: 3 move, 2 of them damaged: a good line and a damaged line
	r.DamagedCondition = ConditionDamaged
	dst, err := TransferPacks(src, r, LotLoad{Packs: 0}, "ops", move)
	if err != nil {
		t.Fatal(err)
	}
	if l := dst.State().Lines; len(l) != 2 || l[0].Condition != ConditionGood || l[0].Packs != 1 || l[1].Condition != ConditionDamaged || l[1].Packs != 2 ||
		l[1].TransferNo != 1 || src.damagedHeld() != 0 || dst.damagedHeld() != 2 {
		t.Fatalf("1 good and 2 damaged: %+v, the source holds %d not in good condition", l, src.damagedHeld())
	}
	if _, err = RestoreCargoLot(dst.State()); err != nil {
		t.Fatalf("the new lot restored: %v", err)
	}
	if d, _ := src.Measured(); d.Method != MethodDerived || d.GrossWeight != kg(800) || d.Volume != (kernel.Quantity{Unit: "MTQ", Amount: 8}) {
		t.Fatalf("what stays: %+v", d)
	}
	if src.Holds() != 15 {
		t.Fatalf("15 stay: %d", src.Holds())
	}
	// the review's M4, as V2.141 settles it (LT-1): 15 held at 800 kg, 10 loaded before; they took their share of the derived
	// measure when the transfer was made, 800 x 10/15 = 533 kg, so the last 5, completing the lot, take what is left, 267 kg
	c := airConsol(t, "C-1")
	mb, _ := NewMembership("T", "SH-1")
	twelve := intent("SH-1", 2)
	twelve.Scope = CargoScope{Packs: 15, GrossWeight: kg(800)}
	twelve.Parts[0].Packs, twelve.Parts[0].GrossWeight = 15, kg(800)
	if err = mb.Attach(c, twelve, "ops", move); err != nil {
		t.Fatal(err)
	}
	x, err := OpenLoadExecution("T", "X-1", c, ExecutionTender, terminal, "ops", move)
	if err != nil {
		t.Fatal(err)
	}
	if err = x.Start("ops", move); err != nil {
		t.Fatal(err)
	}
	live, _ := mb.Live()
	if err = x.Load(LoadLine{Packs: 5, Evidence: ev("ON", move)}, c, src, live, LotLoad{Packs: 10, GrossWeight: 533}, 10, "ops", move); err != nil {
		t.Fatal(err)
	}
	if got := x.State().Lines[0].GrossWeight; got != kg(267) {
		t.Fatalf("the last 5 after the transfer: %+v", got)
	}
}
