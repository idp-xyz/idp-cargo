package domain

import (
	"errors"
	"slices"
	"testing"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// oldLine is a stuffing X-O holding one line of 5 packs of the lot of 6 good and 2 wet cartons, loaded before V2.139:
// it states no combination.
func oldLine(t *testing.T) (*LoadExecution, *CargoLot, LotLoad, time.Time) {
	t.Helper()
	lot, _ := conditionLot(t)
	return stuffedWith(t, "X-O", 1, []LoadLine{ownLine(lot.ID(), 5, 250, kernel.Quantity{})}), lot, LotLoad{Packs: 5}, t0.Add(5 * time.Hour)
}

// V2.140 (验收标准_阶段5收尾_状况组合.md 八 2; the owner's twenty-first decision, 1): a line loaded before V2.139 is stated
// by combination: each once, adding up to its packs on board, each within what its lot holds in it.
func TestAnOldLineIsStatedByCombination(t *testing.T) {
	x, lot, load, at := oldLine(t)
	for name, c := range map[string]struct {
		parts []ConditionCount
		err   error
	}{
		"not adding up":        {[]ConditionCount{{ConditionGood, 3}, {ConditionWet, 1}}, ErrInvalidLoad},
		"a combination twice":  {[]ConditionCount{{ConditionGood, 3}, {ConditionGood, 2}}, ErrInvalidLoad},
		"a part of no packs":   {[]ConditionCount{{ConditionGood, 5}, {ConditionWet, 0}}, ErrInvalidLoad},
		"3 wet, the lot has 2": {[]ConditionCount{{ConditionGood, 2}, {ConditionWet, 3}}, ErrConservation},
		"none":                 {nil, ErrInvalidLoad},
	} {
		if err := x.StateLineCondition(1, c.parts, lot, load, "ops-1", at); !errors.Is(err, c.err) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := x.StateLineCondition(1, []ConditionCount{{ConditionWet, 2}, {ConditionGood, 3}}, lot, load, "ops-1", at); err != nil {
		t.Fatal(err)
	}
	if l := x.State().Lines[0]; conditionsText(l.Conditions) != "GOOD 3, WET 2" || l.ConditionStatedPacks != 5 || !l.StatesConditions() {
		t.Fatalf("stated: %+v", l)
	}
	if got := x.Added().Stated; len(got) != 1 || conditionsText(got[0].Conditions) != "GOOD 3, WET 2" {
		t.Fatalf("to write: %+v", got)
	}
	if _, err := RestoreLoadExecution(x.State()); err != nil {
		t.Fatalf("restored: %v", err)
	}
}

// V2.140 (八 5): packs come off a line by combination: all it holds with the whole line, those of its one combination,
// else as named, each within what the line holds in it; a line that states none gives none.
func TestPacksComeOffALineByCombination(t *testing.T) {
	x, lot, load, at := oldLine(t)
	unload := func(packs int64, parts ...ConditionCount) error {
		at = at.Add(time.Minute)
		return x.UnloadNaming(parts, 1, packs, kernel.Quantity{}, WeighingTolerance{}, ReversalUnstuffed, ev("OFF", at), lot, "ops", at)
	}
	// stating none: a part comes off as it is; naming a combination is refused
	if err := unload(1, ConditionCount{ConditionGood, 1}); !errors.Is(err, ErrInvalidLoad) {
		t.Fatalf("a combination named of a line that states none: %v", err)
	}
	if err := x.Unload(1, 1, ReversalUnstuffed, ev("OFF", at), lot, "ops", at); err != nil {
		t.Fatal(err)
	}
	if r := x.State().Reversals[0]; len(r.Conditions) != 0 {
		t.Fatalf("a reversal of a line stating none: %+v", r)
	}
	load.Packs = 4
	if err := x.StateLineCondition(1, []ConditionCount{{ConditionGood, 2}, {ConditionWet, 2}}, lot, load, "ops-1", at); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		packs int64
		parts []ConditionCount
		err   error
	}{
		"a part of two combinations, none named": {2, nil, ErrInvalidLoad},
		"not adding up":                          {2, []ConditionCount{{ConditionGood, 1}}, ErrInvalidLoad},
		"3 wet of 2":                             {3, []ConditionCount{{ConditionWet, 3}}, ErrConservation},
		"a combination the line does not hold":   {1, []ConditionCount{{ConditionDamaged, 1}}, ErrConservation},
	} {
		if err := unload(c.packs, c.parts...); !errors.Is(err, c.err) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := unload(2, ConditionCount{ConditionWet, 1}, ConditionCount{ConditionGood, 1}); err != nil {
		t.Fatal(err)
	}
	if l, r := x.State().Lines[0], x.State().Reversals[1]; conditionsText(l.Conditions) != "GOOD 1, WET 1" || conditionsText(r.Conditions) != "GOOD 1, WET 1" {
		t.Fatalf("after a part named: line %+v, reversal %+v", l.Conditions, r.Conditions)
	}
	// the whole line: all it holds, nothing to name
	if err := unload(2); err != nil {
		t.Fatal(err)
	}
	if l, r := x.State().Lines[0], x.State().Reversals[2]; len(l.Conditions) != 0 || conditionsText(r.Conditions) != "GOOD 1, WET 1" {
		t.Fatalf("after the whole line: line %+v, reversal %+v", l.Conditions, r.Conditions)
	}
	if _, err := RestoreLoadExecution(x.State()); err != nil {
		t.Fatalf("restored: %v", err)
	}
	// a line in one combination: its packs come off it, nothing to name
	y, _, _, _ := oldLine(t)
	if err := y.StateLineCondition(1, []ConditionCount{{ConditionGood, 5}}, lot, LotLoad{Packs: 5}, "ops-1", at); err != nil {
		t.Fatal(err)
	}
	if err := y.Unload(1, 2, ReversalUnstuffed, ev("OFF-Y", at), lot, "ops", at); err != nil {
		t.Fatal(err)
	}
	if l, r := y.State().Lines[0], y.State().Reversals[0]; conditionsText(l.Conditions) != "GOOD 3" || conditionsText(r.Conditions) != "GOOD 2" {
		t.Fatalf("of one combination: line %+v, reversal %+v", l.Conditions, r.Conditions)
	}
}

// V2.140 (八 3; the owner's twenty-first decision, 2): a correction says that packs of a line recorded in one combination
// are in another; another person confirms it, and only then does the line hold them so; the lot's counts never move.
func TestACorrectionOfALineIsConfirmedByAnotherPerson(t *testing.T) {
	x, lot, load, at := oldLine(t)
	if _, err := x.CorrectLineCondition(1, 1, ConditionGood, ConditionWet, "counted again", lot, load, "ops-1", at); !errors.Is(err, ErrInvalidChange) {
		t.Fatalf("a correction of a line that states none: %v", err)
	}
	if err := x.StateLineCondition(1, []ConditionCount{{ConditionGood, 4}, {ConditionWet, 1}}, lot, load, "ops-1", at); err != nil {
		t.Fatal(err)
	}
	load.ByCondition = map[Condition]int64{ConditionGood: 4, ConditionWet: 1}
	for name, c := range map[string]struct {
		packs    int64
		from, to Condition
		reason   string
		err      error
	}{
		"2 wet of the line's 1":              {2, ConditionWet, ConditionGood, "x", ErrConditionPacks},
		"2 more wet, the lot holding 2":      {2, ConditionGood, ConditionWet, "x", ErrConservation},
		"the same combination":               {1, ConditionGood, ConditionGood, "x", ErrInvalidLoad},
		"no reason":                          {1, ConditionGood, ConditionWet, " ", ErrInvalidLoad},
		"a combination written out of order": {1, ConditionGood, "WET+DAMAGED", "x", ErrInvalidLoad},
	} {
		if _, err := x.CorrectLineCondition(1, c.packs, c.from, c.to, c.reason, lot, load, "ops-1", at); !errors.Is(err, c.err) {
			t.Errorf("%s: %v", name, err)
		}
	}
	no, err := x.CorrectLineCondition(1, 1, ConditionGood, ConditionWet, "counted again on the pallet", lot, load, "ops-1", at)
	if err != nil || no != 1 {
		t.Fatalf("recorded: %d %v", no, err)
	}
	if l := x.State().Lines[0]; conditionsText(l.Conditions) != "GOOD 4, WET 1" {
		t.Fatalf("a correction waiting moves nothing: %+v", l.Conditions)
	}
	later := at.Add(time.Hour)
	for name, c := range map[string]struct {
		by      string
		confirm bool
		note    string
		at      time.Time
		err     error
	}{
		"by its recorder":         {"ops-1", true, "", later, ErrConditionReviewer},
		"by its recorder, spaced": {" ops-1 ", true, "", later, ErrConditionReviewer},
		// the database compares the two with spaces aside, and only spaces (the review's L5)
		"a rejection by a name that differs by a tab": {"ops-1\t", false, "", later, ErrInvalidLoad},
		"a rejection with no reason":                  {"ops-2", false, "", later, ErrInvalidLoad},
		"dated before the correction":                 {"ops-2", true, "", at.Add(-time.Minute), ErrInvalidChange},
	} {
		if err := x.ReviewLineCorrection(1, c.confirm, c.note, lot, load, c.by, c.at); !errors.Is(err, c.err) {
			t.Errorf("%s: %v", name, err)
		}
	}
	held := lot.ConditionCounts()
	if err = x.ReviewLineCorrection(1, true, "seen", lot, load, "ops-2", later); err != nil {
		t.Fatal(err)
	}
	if l := x.State().Lines[0]; conditionsText(l.Conditions) != "GOOD 3, WET 2" || !slices.Equal(lot.ConditionCounts(), held) {
		t.Fatalf("confirmed: the line %+v, the lot %+v", l.Conditions, lot.ConditionCounts())
	}
	if err = x.ReviewLineCorrection(1, true, "", lot, load, "ops-3", later); !errors.Is(err, ErrInvalidChange) {
		t.Fatalf("reviewed twice: %v", err)
	}
	// a rejected one moves nothing
	load.ByCondition = map[Condition]int64{ConditionGood: 3, ConditionWet: 2}
	if _, err = x.CorrectLineCondition(1, 1, ConditionWet, ConditionGood, "mistaken", lot, load, "ops-2", later); err != nil {
		t.Fatal(err)
	}
	if err = x.ReviewLineCorrection(2, false, "it is wet", lot, load, "ops-1", later); err != nil {
		t.Fatal(err)
	}
	if l, c := x.State().Lines[0], x.LineCorrections(); conditionsText(l.Conditions) != "GOOD 3, WET 2" || !c[0].InEffect() || c[1].InEffect() ||
		!c[1].Rejected {
		t.Fatalf("rejected: %+v %+v", l.Conditions, c)
	}
	if a := x.Added(); len(a.Corrections) != 2 {
		t.Fatalf("to write: %+v", a.Corrections)
	}
	if _, err = RestoreLoadExecution(x.State()); err != nil {
		t.Fatalf("restored: %v", err)
	}
	for name, change := range map[string]func(*LoadExecutionState){
		"reviewed by its recorder": func(st *LoadExecutionState) { st.Corrections[0].ReviewedBy = "ops-1" },
		"out of order":             func(st *LoadExecutionState) { st.Corrections[1].No = 3 },
		"rejected with no note":    func(st *LoadExecutionState) { st.Corrections[1].ReviewNote = "" },
		"of no line":               func(st *LoadExecutionState) { st.Corrections[0].LineNo = 9 },
	} {
		st := x.State()
		st.Corrections = slices.Clone(st.Corrections)
		change(&st)
		if _, err := RestoreLoadExecution(st); err == nil {
			t.Errorf("restored %s", name)
		}
	}
}

// V2.140 (八 4; the owner's twentieth decision 4, twenty-second decision 1): a change of condition of packs on board
// names their line, takes what the line holds in the combination, and moves the lot's counts with it; one that takes an
// anomaly away is reviewed with the line as it is then.
func TestAChangeOfConditionOnBoardNamesItsLine(t *testing.T) {
	lot, at := conditionLot(t) // 6 good, 2 wet
	board := LineHolds{ExecutionID: "X-1", LineNo: 2, LotID: lot.ID(), Packs: 3, AfterHandOver: true}
	for name, c := range map[string]struct {
		packs int64
		board LineHolds
		err   error
	}{
		"4 good of the line's 3": {4, board, ErrConditionPacks},
		"a line of another lot":  {1, LineHolds{ExecutionID: "X-1", LineNo: 2, LotID: "L-other", Packs: 3}, ErrInvalidReceipt},
		"no line":                {1, LineHolds{LotID: lot.ID(), Packs: 3}, ErrInvalidReceipt},
	} {
		if _, err := lot.RecordConditionChangeOnBoard(c.packs, ConditionGood, ConditionWet, "PVG terminal", ev("IRR-1", at), c.board, "wh-1", at); !errors.Is(err, c.err) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// all 6 good loaded: a change not on board finds none certainly free, the change on board takes the line's
	loaded := LotLoad{Packs: 6, ByCondition: map[Condition]int64{ConditionGood: 6}}
	if _, err := lot.RecordConditionChange(1, ConditionGood, ConditionWet, "PVG terminal", ev("IRR-1", at), loaded, "wh-1", at); !errors.Is(err, ErrConditionPacks) {
		t.Fatalf("a loaded carton changed with no line named: %v", err)
	}
	no, err := lot.RecordConditionChangeOnBoard(2, ConditionGood, ConditionWet, "PVG terminal", ev("IRR-1", at), board, "wh-1", at)
	if err != nil {
		t.Fatal(err)
	}
	c := lot.ConditionChanges()[no-1]
	if !c.OnBoard() || c.ExecutionID != "X-1" || c.LineNo != 2 || !c.AfterHandOver || !c.InEffect() || !c.AwaitingClaim() ||
		counts(lot)[ConditionGood] != 4 || counts(lot)[ConditionWet] != 4 {
		t.Fatalf("on board: %+v, the lot %+v", c, counts(lot))
	}
	// dried on board: reviewed with its line as it holds now
	no, err = lot.RecordConditionChangeOnBoard(2, ConditionWet, ConditionGood, "PVG terminal", ev("IRR-2", at),
		LineHolds{ExecutionID: "X-1", LineNo: 2, LotID: lot.ID(), Packs: 2}, "wh-1", at)
	if err != nil || !lot.ConditionChanges()[no-1].AwaitingReview() {
		t.Fatalf("dried on board: %d %v", no, err)
	}
	if err = lot.ReviewConditionChange(no, true, "", loaded, "ops-2", at); !errors.Is(err, ErrInvalidReceipt) {
		t.Fatalf("reviewed with no line: %v", err)
	}
	if err = lot.ReviewConditionChangeOnBoard(no, true, "", LineHolds{ExecutionID: "X-1", LineNo: 2, LotID: lot.ID(), Packs: 1}, "ops-2", at); !errors.Is(err, ErrConditionPacks) {
		t.Fatalf("confirmed, the line holding 1 wet now: %v", err)
	}
	if err = lot.ReviewConditionChangeOnBoard(no, true, "", LineHolds{ExecutionID: "X-9", LineNo: 2, LotID: lot.ID(), Packs: 2}, "ops-2", at); !errors.Is(err, ErrInvalidReceipt) {
		t.Fatalf("reviewed with another line: %v", err)
	}
	if err = lot.ReviewConditionChangeOnBoard(no, true, "", LineHolds{ExecutionID: "X-1", LineNo: 2, LotID: lot.ID(), Packs: 2}, "ops-2", at); err != nil {
		t.Fatal(err)
	}
	if counts(lot)[ConditionGood] != 6 || counts(lot)[ConditionWet] != 2 {
		t.Fatalf("dried: %+v", counts(lot))
	}
	if _, err = RestoreCargoLot(lot.State()); err != nil {
		t.Fatalf("restored: %v", err)
	}
	st := lot.State()
	st.ConditionChanges = slices.Clone(st.ConditionChanges)
	st.ConditionChanges[0].LineNo = 0
	if _, err = RestoreCargoLot(st); err == nil {
		t.Fatal("restored naming an execution and no line")
	}
}

// V2.140 (the owner's twenty-second decision, 1): a tender has left our hands once it is closed with its receipt, not
// before that time.
func TestAnExecutionLeavesOurHandsWhenItCloses(t *testing.T) {
	c, entry, x := tender(t)
	lot := received(t)
	loadedAt := t0.Add(5 * time.Hour)
	load(t, x, c, lot, entry, 6, LotLoad{}, loadedAt)
	if x.LeftOurHandsBy(loadedAt.Add(time.Hour)) {
		t.Fatal("left while loading")
	}
	closed := loadedAt.Add(2 * time.Hour)
	if err := x.Close(ev("TR-1", closed), "ops", closed); err != nil {
		t.Fatal(err)
	}
	if x.LeftOurHandsBy(closed.Add(-time.Minute)) || !x.LeftOurHandsBy(closed) || !x.LeftOurHandsBy(closed.Add(time.Hour)) {
		t.Fatalf("closed at %v: before %v, at %v, after %v", closed, x.LeftOurHandsBy(closed.Add(-time.Minute)), x.LeftOurHandsBy(closed),
			x.LeftOurHandsBy(closed.Add(time.Hour)))
	}
	if l := x.State().Lines[0]; conditionsText(l.Conditions) != "GOOD 6" || x.LineHolds(1, ConditionGood) != 6 || x.LineHolds(1, ConditionWet) != 0 ||
		x.LineHolds(9, ConditionGood) != 0 {
		t.Fatalf("a line loaded holds its packs in its combination: %+v", l.Conditions)
	}
}

// The V2.140 review's M1: whether an execution was out of our hands at a time is read from its history, not only from
// its state now. A ULD handed over at 5h and taken back at 6h was out of our hands at 5h30, and is not at 6h30; a
// container sealed at 4h, opened for rework at 5h and sealed again at 7h was out of our hands at 4h30 and at 7h30, not
// at 5h30.
func TestWhoseHandsAnExecutionWasInIsReadFromItsHistory(t *testing.T) {
	d, _ := handedOverDay(t)
	x := d.xs["X-1"]
	mid := at5.Add(30 * time.Minute)
	if x.LeftOurHandsBy(at5.Add(-time.Minute)) || !x.LeftOurHandsBy(mid) {
		t.Fatalf("a ULD handed over at 5h: before %v, at 5h30 %v", x.LeftOurHandsBy(at5.Add(-time.Minute)), x.LeftOurHandsBy(mid))
	}
	if err := x.TakeBackULD(d.c, "the flight is cancelled", ev("RET-1", at6), "ops", at6); err != nil {
		t.Fatal(err)
	}
	if !x.LeftOurHandsBy(mid) || x.LeftOurHandsBy(at6.Add(30*time.Minute)) {
		t.Fatalf("taken back at 6h: at 5h30 %v, at 6h30 %v", x.LeftOurHandsBy(mid), x.LeftOurHandsBy(at6.Add(30*time.Minute)))
	}
	y := sealedYard(t)
	sealed := t0.Add(4*time.Hour + 30*time.Minute)
	if !y.x.LeftOurHandsBy(sealed) {
		t.Fatal("a container sealed at 4h, asked for 4h30")
	}
	if err := y.x.OpenForRework(y.c, "drop a house", "ops-asker", reworkAt); err != nil {
		t.Fatal(err)
	}
	if !y.x.LeftOurHandsBy(sealed) || y.x.LeftOurHandsBy(reworkAt.Add(30*time.Minute)) {
		t.Fatalf("in rework since 5h: at 4h30 %v, at 5h30 %v", y.x.LeftOurHandsBy(sealed), y.x.LeftOurHandsBy(reworkAt.Add(30*time.Minute)))
	}
	y.unload(t, "SH-2")
	if err := y.x.Seal(y.c, seal("SEAL-2", resealAt), "ops-reseal", resealAt); err != nil {
		t.Fatal(err)
	}
	if !y.x.LeftOurHandsBy(sealed) || y.x.LeftOurHandsBy(reworkAt.Add(30*time.Minute)) || !y.x.LeftOurHandsBy(resealAt.Add(30*time.Minute)) {
		t.Fatalf("sealed again at 7h: at 4h30 %v, at 5h30 %v, at 7h30 %v", y.x.LeftOurHandsBy(sealed), y.x.LeftOurHandsBy(reworkAt.Add(30*time.Minute)),
			y.x.LeftOurHandsBy(resealAt.Add(30*time.Minute)))
	}
}
