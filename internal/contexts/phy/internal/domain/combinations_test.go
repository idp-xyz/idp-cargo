package domain

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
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
	// lot's whole count by all; a change of condition waits for the statement as a transfer does
	unstated := LotLoad{Packs: 5, ByCondition: map[Condition]int64{ConditionWet: 1}}
	if c, err := one.loadCondition(ConditionWet, 1, unstated); err != nil || c != ConditionWet {
		t.Fatalf("the second wet while 4 loaded state none: %q %v", c, err)
	}
	if _, err := one.loadCondition(ConditionWet, 2, unstated); !errors.Is(err, ErrConservation) {
		t.Fatalf("3 wet of 2: %v", err)
	}
	if _, err = one.RecordConditionChange(1, ConditionGood, ConditionWet, "WH-1", ev("PHOTO-8", at), unstated, "wh-1", at); !errors.Is(err, ErrConditionUnstated) {
		t.Fatalf("a change while loaded packs state none: %v", err)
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
