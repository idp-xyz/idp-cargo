package domain

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// mixedLot is SH-1's lot of 16 good cartons, 1 damaged and 1 wet (the V2.138 review's M1 case), at the warehouse.
func mixedLot(t *testing.T, id CargoLotID) (*CargoLot, time.Time) {
	t.Helper()
	at := t0.Add(time.Hour)
	i := intent("SH-1", 1)
	i.Scope.Packs, i.Scope.GrossWeight = 20, kg(1000)
	l, err := ReceiveCargo("T", id, warehouse, i, cartons(16, ConditionGood, at), "ops", at)
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(l.Receive(cartons(1, ConditionDamaged, at), "ops", at), l.Receive(cartons(1, ConditionWet, at), "ops", at)); err != nil {
		t.Fatal(err)
	}
	return l, at
}

// V2.139 (验收标准_阶段5收尾_状况组合.md 三 1; the V2.138 review's M1): a transfer moves its packs by combination, each
// within what the lot holds not loaded in it; the new lot takes a line per combination.
func TestATransferMovesItsPacksByCombination(t *testing.T) {
	src, at := mixedLot(t, "L-1")
	move := at.Add(time.Hour)
	w := scale(150, move)
	r := moving(3, &w, move)
	for name, parts := range map[string][]ConditionCount{
		"not adding up":       {{ConditionGood, 1}, {ConditionDamaged, 1}},
		"a combination twice": {{ConditionGood, 1}, {ConditionDamaged, 1}, {ConditionDamaged, 1}},
		"not held":            {{ConditionGood, 1}, {ConditionDamaged, 1}, {ConditionOpened, 1}},
		"out of order":        {{ConditionGood, 1}, {ConditionDamaged, 1}, {"WET+DAMAGED", 1}},
		"none of them":        {{ConditionGood, 1}, {ConditionDamaged, 0}, {ConditionWet, 2}},
	} {
		r.Conditions = parts
		if _, err := TransferPacks(src, r, LotLoad{}, "ops", move); !errors.Is(err, ErrInvalidTransfer) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// the damaged packs, stated too, are the combinations' (the V2.139 review's L1)
	r.Conditions = []ConditionCount{{ConditionGood, 2}, {ConditionDamaged, 1}}
	for name, d := range map[string]struct {
		packs int64
		as    Condition
	}{"2 damaged of 1": {2, ""}, "the damaged one wet": {1, ConditionWet}} {
		r.Damaged, r.DamagedCondition, r.DamagedStated = d.packs, d.as, true
		if _, err := TransferPacks(src, r, LotLoad{}, "ops", move); !errors.Is(err, ErrInvalidTransfer) {
			t.Errorf("%s: %v", name, err)
		}
	}
	r.Damaged, r.DamagedCondition, r.DamagedStated = 0, "", false
	// the good cartons loaded are not free: 16 good, 16 loaded
	r.Conditions = []ConditionCount{{ConditionGood, 1}, {ConditionDamaged, 1}, {ConditionWet, 1}}
	if _, err := TransferPacks(src, r, LotLoad{Packs: 16, ByCondition: map[Condition]int64{ConditionGood: 16}}, "ops", move); !errors.Is(err, ErrConservation) &&
		!errors.Is(err, ErrInvalidTransfer) {
		t.Fatalf("a good carton loaded moved: %v", err)
	}
	// loaded cartons that state no combination: nobody can tell which, the lot holding three
	if _, err := TransferPacks(src, r, LotLoad{Packs: 2}, "ops", move); !errors.Is(err, ErrConditionUnstated) {
		t.Fatalf("with loaded packs of no combination: %v", err)
	}
	dst, err := TransferPacks(src, r, LotLoad{Packs: 2, ByCondition: map[Condition]int64{ConditionGood: 2}}, "ops", move)
	if err != nil {
		t.Fatal(err)
	}
	if l := dst.State().Lines; len(l) != 3 || l[0].Condition != ConditionGood || l[1].Condition != ConditionDamaged || l[2].Condition != ConditionWet ||
		l[2].No != 3 || l[2].TransferNo != 1 {
		t.Fatalf("the new lot's lines: %+v", l)
	}
	if _, err = RestoreCargoLot(dst.State()); err != nil { // a line per combination, in their order (the review's M4)
		t.Fatalf("the new lot restored: %v", err)
	}
	st := dst.State()
	st.Lines = slices.Clone(st.Lines)
	st.Lines[1], st.Lines[2] = st.Lines[2], st.Lines[1]
	st.Lines[1].No, st.Lines[2].No = 2, 3
	if _, err = RestoreCargoLot(st); err == nil {
		t.Fatal("the new lot restored with its lines out of the combinations' order")
	}
	x := src.Transfers()[0]
	if x.Damaged != 2 || x.DamagedCondition != "" || !slices.Equal(x.Conditions, r.Conditions) {
		t.Fatalf("the transfer recorded: %+v", x)
	}
	if c := counts(src); len(c) != 1 || c[ConditionGood] != 15 {
		t.Fatalf("what stays: %+v", c)
	}
	if _, err = RestoreCargoLot(src.State()); err != nil {
		t.Fatalf("restored: %v", err)
	}
	// restored, a transfer of two combinations not good names neither alone (the V2.139 review's L2)
	st = src.State()
	st.Transfers = slices.Clone(st.Transfers)
	st.Transfers[0].DamagedCondition = ConditionWet
	if _, err = RestoreCargoLot(st); err == nil {
		t.Fatal("restored naming WET alone")
	}
}

// V2.139 (三 6; the owner's twentieth decision 3, twenty-first decision 1; the review's L4): an old line is stated once,
// in one combination, of all its packs on board, not dated before the execution's last change; restored only so.
func TestAnOldLineIsStatedOnceOfAllItsPacks(t *testing.T) {
	lot, _ := conditionLot(t) // 6 good, 2 wet
	x := stuffedWith(t, "X-O", 1, []LoadLine{ownLine(lot.ID(), 3, 150, kernel.Quantity{})})
	load := LotLoad{Packs: 3}
	later := t0.Add(5 * time.Hour)
	for name, c := range map[string]struct {
		condition Condition
		at        time.Time
		err       error
	}{
		"before the execution's last change": {ConditionGood, t0.Add(2 * time.Hour), ErrInvalidChange},
		"3 wet, the lot holding 2":           {ConditionWet, later, ErrConservation},
		"not a combination":                  {"WET+DAMAGED", later, ErrInvalidLoad},
	} {
		if err := x.StateLineCondition(1, []ConditionCount{{c.condition, 3}}, lot, load, "ops-1", c.at); !errors.Is(err, c.err) {
			t.Errorf("%s: %v", name, err)
		}
	}
	last := x.lastChange()
	if err := x.StateLineCondition(1, []ConditionCount{{ConditionGood, 3}}, lot, load, "ops-1", later); err != nil {
		t.Fatal(err)
	}
	if !x.lastChange().Equal(last) { // the re-check's N1: physical facts dated before the statement still enter
		t.Fatalf("the statement moved the execution's last change to %v", x.lastChange())
	}
	if l := x.State().Lines[0]; l.Condition != "" || conditionsText(l.Conditions) != "GOOD 3" || l.ConditionStatedPacks != 3 ||
		!l.ConditionStatedAt.Equal(later) {
		t.Fatalf("stated: %+v", l)
	}
	if err := x.StateLineCondition(1, []ConditionCount{{ConditionGood, 3}}, lot, load, "ops-1", later); !errors.Is(err, ErrInvalidChange) {
		t.Fatalf("stated twice: %v", err)
	}
	if _, err := RestoreLoadExecution(x.State()); err != nil {
		t.Fatalf("restored: %v", err)
	}
	for name, change := range map[string]func(*LoadLine){
		"more packs than the line": func(l *LoadLine) { l.ConditionStatedPacks = 4 },
		"fewer than on board":      func(l *LoadLine) { l.ConditionStatedPacks = 2 },
		"before its line":          func(l *LoadLine) { l.ConditionStatedAt = t0 },
		"by nobody":                func(l *LoadLine) { l.ConditionStatedBy = "" },
		"no combination":           func(l *LoadLine) { l.Conditions = nil },
		"not adding up":            func(l *LoadLine) { l.Conditions = []ConditionCount{{ConditionGood, 2}} },
	} {
		st := x.State()
		st.Lines = slices.Clone(st.Lines)
		change(&st.Lines[0])
		if _, err := RestoreLoadExecution(st); err == nil {
			t.Errorf("restored %s", name)
		}
	}
}

// V2.139 (三 2; the owner's seventeenth decision C): a load names its combination when the lot holds two or more, within
// what is free in it; a lot of one combination needs none named. A change of condition takes packs not loaded (until
// V2.140).
func TestALoadAndAChangeTakeFreePacksOfACombination(t *testing.T) {
	one, at := conditionLot(t) // 6 good, 2 wet
	if c, err := one.loadCondition("", 1, LotLoad{}); err == nil || c != "" || !strings.Contains(err.Error(), "name the combination") {
		t.Fatalf("no combination named of two: %q %v", c, err)
	}
	if c, err := one.loadCondition(ConditionWet, 2, LotLoad{}); err != nil || c != ConditionWet {
		t.Fatalf("2 wet: %q %v", c, err)
	}
	if _, err := one.loadCondition(ConditionWet, 1, LotLoad{Packs: 2, ByCondition: map[Condition]int64{ConditionWet: 2}}); !errors.Is(err, ErrConservation) {
		t.Fatalf("a third wet: %v", err)
	}
	if _, err := one.loadCondition("WET+DAMAGED", 1, LotLoad{}); !errors.Is(err, ErrInvalidLoad) {
		t.Fatalf("a combination out of order: %v", err)
	}
	good, err := ReceiveCargo("T", "L-G", warehouse, intent("SH-2", 1), cartons(4, ConditionGood, at), "wh-1", at)
	if err != nil {
		t.Fatal(err)
	}
	if c, err := good.loadCondition("", 4, LotLoad{}); err != nil || c != ConditionGood {
		t.Fatalf("a lot of good cartons: %q %v", c, err)
	}
	// loaded packs of no combination are the lot's one while it holds one
	if free, err := good.freeOf(ConditionGood, LotLoad{Packs: 3}); err != nil || free != 1 {
		t.Fatalf("free of one combination: %d %v", free, err)
	}
	if _, err := good.loadCondition("", 2, LotLoad{Packs: 3}); !errors.Is(err, ErrConservation) {
		t.Fatalf("2 good of 1 free, 3 loaded stating none: %v", err)
	}
	// with two held, loading goes on as usual (the twentieth decision, 3): a combination bound by its stated loads, the
	// lot's whole count by all
	unstated := LotLoad{Packs: 5, ByCondition: map[Condition]int64{ConditionWet: 1}}
	if c, err := one.loadCondition(ConditionWet, 1, unstated); err != nil || c != ConditionWet {
		t.Fatalf("the second wet while 4 loaded state none: %q %v", c, err)
	}
	if _, err := one.loadCondition(ConditionWet, 2, unstated); !errors.Is(err, ErrConservation) {
		t.Fatalf("3 wet of 2: %v", err)
	}
	// a change of condition is not held back (the twenty-first decision, 3): it takes at most what the lot holds in its
	// combination less the loads stating it and all loaded packs stating none, so never a loaded pack: of 6 good, 4 loaded
	// stating none, 2
	twin, _ := conditionLot(t)
	if _, err = twin.RecordConditionChange(3, ConditionGood, ConditionWet, "WH-1", ev("PHOTO-8", at), unstated, "wh-1", at); !errors.Is(err, ErrConditionPacks) {
		t.Fatalf("3 good of 2 certainly not loaded: %v", err)
	}
	if _, err = twin.RecordConditionChange(2, ConditionGood, ConditionWet, "WH-1", ev("PHOTO-8", at), unstated, "wh-1", at); err != nil {
		t.Fatalf("2 good certainly not loaded: %v", err)
	}
	// a change of condition takes packs not loaded: of 6 good, 6 loaded
	loaded := LotLoad{Packs: 6, ByCondition: map[Condition]int64{ConditionGood: 6}}
	if _, err = one.RecordConditionChange(1, ConditionGood, ConditionWet, "WH-1", ev("PHOTO-9", at), loaded, "wh-1", at); !errors.Is(err, ErrConditionPacks) {
		t.Fatalf("a loaded carton changed: %v", err)
	}
	if _, err = one.RecordConditionChange(1, ConditionWet, "DAMAGED+WET", "WH-1", ev("PHOTO-9", at), loaded, "wh-1", at); err != nil {
		t.Fatalf("a wet carton not loaded changed: %v", err)
	}
}
