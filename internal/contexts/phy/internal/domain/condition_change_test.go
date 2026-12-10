package domain

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// V2.138 (验收标准_阶段5收尾_状况组合.md 二 1): eight combinations, written in one order; the single conditions recorded
// before are combinations of one anomaly.
func TestAConditionIsGoodOrACombinationOfAnomaliesWrittenInOneOrder(t *testing.T) {
	for _, c := range Conditions {
		if !c.valid() {
			t.Errorf("%s refused", c)
		}
	}
	for _, c := range []Condition{"", "good", "WET+DAMAGED", "DAMAGED+DAMAGED", "DAMAGED+", "+WET", "GOOD+WET", "BROKEN", "DAMAGED WET"} {
		if c.valid() {
			t.Errorf("%q taken", c)
		}
	}
	for _, x := range []struct {
		from, to      Condition
		removes, adds bool
	}{
		{ConditionGood, ConditionWet, false, true},
		{ConditionWet, "DAMAGED+WET", false, true},
		{"DAMAGED+WET", ConditionDamaged, true, false}, // dried: one anomaly away (the twentieth decision, 1)
		{ConditionWet, ConditionGood, true, false},
		{ConditionWet, ConditionDamaged, true, true}, // away and added: reviewed
	} {
		c := ConditionChange{From: x.from, To: x.to}
		if c.NeedsReview() != x.removes || c.Adds() != x.adds {
			t.Errorf("%s to %s: review %v, adds %v", x.from, x.to, c.NeedsReview(), c.Adds())
		}
	}
}

// conditionLot is an AIR lot of SH-1 at the warehouse with 6 good cartons and 2 wet ones, received.
func conditionLot(t *testing.T) (*CargoLot, time.Time) {
	t.Helper()
	at := t0.Add(time.Hour)
	l, err := ReceiveCargo("T", "L-C", warehouse, intent("SH-1", 1), cartons(6, ConditionGood, at), "wh-1", at)
	if err != nil {
		t.Fatal(err)
	}
	if err = l.Receive(cartons(2, ConditionWet, at), "wh-1", at); err != nil {
		t.Fatal(err)
	}
	return l, at
}

func counts(l *CargoLot) map[Condition]int64 {
	out := map[Condition]int64{}
	for _, c := range l.ConditionCounts() {
		out[c.Condition] = c.Packs
	}
	return out
}

// The owner's seventeenth decision D and twentieth decision: a change that adds an anomaly is in effect at once and waits
// for a claim decision; one that takes an anomaly away waits for another person's review; the counts move only with a
// change in effect, never below zero.
func TestAChangeOfConditionAddsAtOnceAndTakesAwayOnceReviewed(t *testing.T) {
	l, at := conditionLot(t)
	if c := counts(l); len(c) != 2 || c[ConditionGood] != 6 || c[ConditionWet] != 2 {
		t.Fatalf("received: %+v", c)
	}
	found := "WH-1 aisle 3, at the weekly count"
	for name, err := range map[string]error{
		"no packs": func() error {
			_, err := l.RecordConditionChange(0, ConditionGood, ConditionWet, found, ev("PHOTO-1", at), LotLoad{}, "wh-1", at)
			return err
		}(),
		"the same": func() error {
			_, err := l.RecordConditionChange(1, ConditionWet, ConditionWet, found, ev("PHOTO-1", at), LotLoad{}, "wh-1", at)
			return err
		}(),
		"out of order": func() error {
			_, err := l.RecordConditionChange(1, ConditionWet, "WET+DAMAGED", found, ev("PHOTO-1", at), LotLoad{}, "wh-1", at)
			return err
		}(),
		"found nowhere": func() error {
			_, err := l.RecordConditionChange(1, ConditionWet, ConditionDamaged, "", ev("PHOTO-1", at), LotLoad{}, "wh-1", at)
			return err
		}(),
		"with no evidence": func() error {
			_, err := l.RecordConditionChange(1, ConditionWet, ConditionDamaged, found, Evidence{}, LotLoad{}, "wh-1", at)
			return err
		}(),
		"before the lot": func() error {
			_, err := l.RecordConditionChange(1, ConditionWet, ConditionDamaged, found, ev("PHOTO-1", t0), LotLoad{}, "wh-1", t0)
			return err
		}(),
		"more than it held": func() error {
			_, err := l.RecordConditionChange(3, ConditionWet, "DAMAGED+WET", found, ev("PHOTO-1", at), LotLoad{}, "wh-1", at)
			return err
		}(),
	} {
		if err == nil {
			t.Errorf("%s: taken", name)
		}
	}
	if _, err := l.RecordConditionChange(3, ConditionWet, "DAMAGED+WET", found, ev("PHOTO-1", at), LotLoad{}, "wh-1", at); !errors.Is(err, ErrConditionPacks) {
		t.Fatalf("3 wet of 2: %v", err)
	}
	// 2 good cartons found wet: in effect at once, waiting for a claim decision
	no, err := l.RecordConditionChange(2, ConditionGood, ConditionWet, found, ev("PHOTO-1", at), LotLoad{}, "wh-1", at)
	if err != nil || no != 1 {
		t.Fatalf("the first change: %d %v", no, err)
	}
	if c := counts(l); c[ConditionGood] != 4 || c[ConditionWet] != 4 || !l.ConditionChanges()[0].AwaitingClaim() {
		t.Fatalf("after it: %+v", c)
	}
	if p := l.Pending(); p[len(p)-1].Type != "CargoConditionChanged.v1" || p[len(p)-1].ItemNo != 1 {
		t.Fatalf("the event: %+v", p)
	}
	// 3 wet cartons dried to good: waiting for another person's review, the counts unchanged
	if no, err = l.RecordConditionChange(3, ConditionWet, ConditionGood, found, ev("PHOTO-2", at), LotLoad{}, "wh-1", at); err != nil || no != 2 {
		t.Fatalf("the second change: %d %v", no, err)
	}
	if c := counts(l); c[ConditionGood] != 4 || c[ConditionWet] != 4 || !l.ConditionChanges()[1].AwaitingReview() {
		t.Fatalf("while it waits: %+v", c)
	}
	if err = l.ReviewConditionChange(2, true, "", LotLoad{}, "wh-1", at); !errors.Is(err, ErrConditionReviewer) {
		t.Fatalf("reviewed by the person who recorded it: %v", err)
	}
	if err = l.ReviewConditionChange(1, true, "", LotLoad{}, "ops-2", at); err == nil {
		t.Fatal("a change that adds an anomaly reviewed")
	}
	if err = l.ReviewConditionChange(2, false, "", LotLoad{}, "ops-2", at); err == nil {
		t.Fatal("rejected with no reason")
	}
	if err = l.ReviewConditionChange(2, true, "seen dry", LotLoad{}, "ops-2", at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if c := counts(l); c[ConditionGood] != 7 || c[ConditionWet] != 1 {
		t.Fatalf("once confirmed: %+v", c)
	}
	if err = l.ReviewConditionChange(2, true, "", LotLoad{}, "ops-3", at.Add(time.Minute)); err == nil {
		t.Fatal("reviewed twice")
	}
	// a rejected change never takes effect
	if no, err = l.RecordConditionChange(1, ConditionWet, ConditionGood, found, ev("PHOTO-3", at), LotLoad{}, "wh-1", at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err = l.ReviewConditionChange(no, false, "still damp", LotLoad{}, "ops-2", at.Add(time.Minute)); err != nil || counts(l)[ConditionWet] != 1 ||
		l.ConditionChanges()[no-1].InEffect() || l.ConditionChanges()[no-1].AwaitingReview() {
		t.Fatalf("rejected: %v %+v", err, l.ConditionChanges()[no-1])
	}
	// the claim decision
	for name, err := range map[string]error{
		"a claim with no reference":  l.RecordConditionClaim(1, ClaimDecisionClaim, "", "", "ops-1", at.Add(time.Minute)),
		"no claim with no reason":    l.RecordConditionClaim(1, ClaimDecisionNoClaim, "", "", "ops-1", at.Add(time.Minute)),
		"no claim with a reference":  l.RecordConditionClaim(1, ClaimDecisionNoClaim, "CLM-1", "x", "ops-1", at.Add(time.Minute)),
		"another decision":           l.RecordConditionClaim(1, "LATER", "", "x", "ops-1", at.Add(time.Minute)),
		"on a change that adds none": l.RecordConditionClaim(2, ClaimDecisionNoClaim, "", "dried", "ops-1", at.Add(time.Minute)),
	} {
		if err == nil {
			t.Errorf("%s: taken", name)
		}
	}
	if err = l.RecordConditionClaim(1, ClaimDecisionClaim, "CLM-2026-7", "", "ops-1", at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if c := l.ConditionChanges()[0]; c.AwaitingClaim() || c.ClaimReference != "CLM-2026-7" {
		t.Fatalf("decided: %+v", c)
	}
	if err = l.RecordConditionClaim(1, ClaimDecisionNoClaim, "", "x", "ops-1", at.Add(time.Minute)); err == nil {
		t.Fatal("decided twice")
	}
	// restored as stored: what was added and what was settled since load
	// what the store writes: the changes added since load, with their review and claim; once stored, what is settled since
	if added, settled := l.AddedConditionChanges(); len(added) != 3 || len(settled) != 0 {
		t.Fatalf("written: %d added, %d settled", len(added), len(settled))
	}
	if _, err = l.RecordConditionChange(1, ConditionGood, ConditionOpened, found, ev("PHOTO-4", at), LotLoad{}, "wh-1", at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	l.Acknowledge()
	if err = l.RecordConditionClaim(4, ClaimDecisionNoClaim, "", "opened by customs", "ops-1", at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if added, settled := l.AddedConditionChanges(); len(added) != 0 || len(settled) != 1 || settled[0].No != 4 {
		t.Fatalf("written once stored: %+v %+v", added, settled)
	}
	r, err := RestoreCargoLot(l.State())
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(r.ConditionCounts(), l.ConditionCounts()) {
		t.Fatalf("restored counts: %+v", r.ConditionCounts())
	}
	st := l.State()
	st.ConditionChanges[0].Packs = 9 // more wet cartons than the lot ever held good
	if _, err = RestoreCargoLot(st); err == nil {
		t.Fatal("a combination below zero restored")
	}
}

// The V2.138 review, L3: a transfer that names no condition for its cartons not good takes the lot's only combination not
// good (WET here, where DAMAGED was taken before V2.138); a lot holding two must name one (until V2.139 a transfer moves
// those of one combination: M1).
func TestATransferTakesTheLotsOnlyCombinationNotGood(t *testing.T) {
	at := t0.Add(time.Hour)
	i := intent("SH-1", 1)
	i.Scope.Packs, i.Scope.GrossWeight = 20, kg(1000)
	src, err := ReceiveCargo("T", "L-1", warehouse, i, cartons(16, ConditionGood, at), "ops", at)
	if err != nil {
		t.Fatal(err)
	}
	if err = src.Receive(cartons(2, ConditionWet, at), "ops", at); err != nil {
		t.Fatal(err)
	}
	move := at.Add(time.Hour)
	w := scale(100, move)
	r := moving(2, &w, move)
	r.Damaged, r.DamagedStated = 1, true
	dst, err := TransferPacks(src, r, LotLoad{Packs: 0}, "ops", move)
	if err != nil {
		t.Fatal(err)
	}
	if l := dst.State().Lines; len(l) != 2 || l[1].Condition != ConditionWet || l[1].Packs != 1 {
		t.Fatalf("the moved wet carton: %+v", l)
	}
	// another lot holding WET and DAMAGED: the transfer names one
	two, err := ReceiveCargo("T", "L-3", warehouse, i, cartons(16, ConditionGood, at), "ops", at)
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(two.Receive(cartons(1, ConditionWet, at), "ops", at), two.Receive(cartons(1, ConditionDamaged, at), "ops", at)); err != nil {
		t.Fatal(err)
	}
	r.ToLotID, r.Operation.Lot = "L-4", "L-3"
	if _, err = TransferPacks(two, r, LotLoad{Packs: 0}, "ops", move); !errors.Is(err, ErrInvalidTransfer) || !strings.Contains(err.Error(), "[DAMAGED WET]") {
		t.Fatalf("no combination named of two: %v", err)
	}
	r.DamagedCondition = ConditionDamaged
	if _, err = TransferPacks(two, r, LotLoad{Packs: 0}, "ops", move); err != nil {
		t.Fatalf("named: %v", err)
	}
}
