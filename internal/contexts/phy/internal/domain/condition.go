package domain

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Condition combinations (V2.138; 验收标准_阶段5收尾_状况组合.md 二 1, the owner's seventeenth and twentieth decisions): a
// condition is GOOD or a combination of the three anomalies DAMAGED, OPENED and WET, written in that (alphabetical) order
// joined by '+', as "DAMAGED+WET". The single conditions recorded before V2.138 are the combinations of one anomaly.
var anomalyOrder = []string{"DAMAGED", "OPENED", "WET"}

// Conditions lists the eight combinations in a fixed order: GOOD, then by the number of anomalies and alphabetically.
var Conditions = []Condition{ConditionGood, ConditionDamaged, ConditionOpened, ConditionWet, "DAMAGED+OPENED", "DAMAGED+WET", "OPENED+WET",
	"DAMAGED+OPENED+WET"}

// anomalies are the condition's anomalies in order, and whether it is written as a combination is.
func (c Condition) anomalies() ([]string, bool) {
	if c == ConditionGood {
		return nil, true
	}
	parts := strings.Split(string(c), "+")
	last := -1
	for _, p := range parts {
		i := slices.Index(anomalyOrder, p)
		if i <= last { // unknown, repeated or out of order
			return nil, false
		}
		last = i
	}
	return parts, true
}

func (c Condition) valid() bool {
	_, ok := c.anomalies()
	return ok
}

// Removes reports whether a change from from to c takes away any anomaly from has (a change that does needs a second
// person's review: the owner's twentieth decision, 1).
func (c Condition) Removes(from Condition) bool {
	was, _ := from.anomalies()
	now, _ := c.anomalies()
	for _, a := range was {
		if !slices.Contains(now, a) {
			return true
		}
	}
	return false
}

// ConditionCount is how many packs a lot holds in one condition combination.
type ConditionCount struct {
	Condition Condition
	Packs     int64
}

// ConditionCounts are the packs the lot holds by condition combination (V2.138, INV-01, 02): its receipt lines (a
// transfer in among them), less its transfers out (the good packs from GOOD, the others from their combination), moved
// by the condition changes in effect. Only combinations it holds packs of are listed, in Conditions' order; their sum
// is what it holds.
func (l *CargoLot) ConditionCounts() []ConditionCount {
	n := l.conditionPacks()
	var out []ConditionCount
	for _, c := range Conditions {
		if n[c] != 0 {
			out = append(out, ConditionCount{Condition: c, Packs: n[c]})
		}
	}
	return out
}

func (l *CargoLot) conditionPacks() map[Condition]int64 {
	n := map[Condition]int64{}
	for _, line := range l.state.Lines {
		n[line.Condition] += line.Packs
	}
	for _, x := range l.state.Transfers {
		if len(x.Conditions) > 0 { // since V2.139, by combination
			for _, p := range x.Conditions {
				n[p.Condition] -= p.Packs
			}
			continue
		}
		n[ConditionGood] -= x.Packs - x.Damaged
		if x.Damaged > 0 {
			n[x.DamagedCondition] -= x.Damaged
		}
	}
	for _, c := range l.state.ConditionChanges {
		if c.InEffect() {
			n[c.From] -= c.Packs
			n[c.To] += c.Packs
		}
	}
	return n
}

// heldConditions are the combinations the lot holds packs in, in Conditions' order.
func (l *CargoLot) heldConditions() []Condition {
	var out []Condition
	for _, c := range l.ConditionCounts() {
		out = append(out, c.Condition)
	}
	return out
}

// freeOf is how many packs of combination c the lot holds that are not loaded (V2.139), for a transfer: as loadableOf,
// except that with two or more combinations held and loaded packs stating none (lines loaded before V2.139) nobody can
// tell, and the lot answers ErrConditionUnstated until they are stated (the owner's twentieth decision, 3). The database
// checks the same (lot_condition_unstated_loads).
func (l *CargoLot) freeOf(c Condition, load LotLoad) (int64, error) {
	if held, unstated := l.heldConditions(), load.Unstated(); unstated > 0 && len(held) > 1 {
		return 0, fmt.Errorf("%w: lot %s holds packs in %v and %d of its loaded packs state no combination: state it for their lines",
			ErrConditionUnstated, l.state.LotID, held, unstated)
	}
	return l.loadableOf(c, load), nil
}

// changeFreeOf is how many packs of combination c a change of condition may take (V2.139; the owner's twenty-first
// decision, 3): what the lot holds in c less its loads that state c and less all its loaded packs that state none, so
// that it never takes a loaded pack whatever the old lines hold; not held back until they are stated. The database checks
// the same when a change takes effect (lot_condition_unstated_loads).
func (l *CargoLot) changeFreeOf(c Condition, load LotLoad) int64 {
	return l.conditionPacks()[c] - load.ByCondition[c] - load.Unstated()
}

// loadableOf is how many packs of combination c a load may take: what the lot holds in c less its live load lines that
// state c. Packs loaded by lines that state no combination are the lot's one combination when it holds one; with two or
// more they are bound by the lot's whole count only, as the database counts them (lot_condition_loads): loading goes on
// as usual before they are stated (the owner's twentieth decision, 3).
func (l *CargoLot) loadableOf(c Condition, load LotLoad) int64 {
	free := l.conditionPacks()[c] - load.ByCondition[c]
	if held, unstated := l.heldConditions(), load.Unstated(); unstated > 0 && len(held) == 1 && held[0] == c {
		free -= unstated
	}
	return free
}

// loadCondition is the combination a load of packs is in (V2.139; the owner's seventeenth decision C): the one named,
// or the lot's one when it holds packs in one and none is named; the lot holds that many free in it.
func (l *CargoLot) loadCondition(named Condition, packs int64, load LotLoad) (Condition, error) {
	held := l.heldConditions()
	c := named
	switch {
	case c == "" && len(held) == 1:
		c = held[0]
	case c == "":
		return "", fmt.Errorf("%w: lot %s holds packs in %v: name the combination the %d loaded are in", ErrInvalidLoad, l.state.LotID, held, packs)
	case !c.valid():
		return "", fmt.Errorf("%w: %q is not a condition (GOOD or a combination of DAMAGED, OPENED and WET)", ErrInvalidLoad, c)
	}
	if free := l.loadableOf(c, load); packs > free {
		return "", fmt.Errorf("%w: %d packs %s of lot %s, %d free in it", ErrConservation, packs, c, l.state.LotID, free)
	}
	return c, nil
}

// StateLineCondition gives a line loaded before V2.139 the combination its packs are in, once (the owner's twentieth
// decision, 3: a lot holding packs in two or more takes no transfer while its loaded packs state none). The line's live
// packs stay within what its lot holds in that combination, loaded packs that state it included; nothing else of the
// line changes.
func (x *LoadExecution) StateLineCondition(lineNo int, c Condition, lot *CargoLot, load LotLoad, by string, at time.Time) error {
	if lineNo < 1 || lineNo > len(x.state.Lines) {
		return fmt.Errorf("%w: the execution has no line %d", ErrInvalidLoad, lineNo)
	}
	live, _, _ := x.lineLive(lineNo)
	switch {
	case x.state.Lines[lineNo-1].Condition != "":
		return fmt.Errorf("%w: line %d is in %s", ErrInvalidChange, lineNo, x.state.Lines[lineNo-1].Condition)
	case !c.valid():
		return fmt.Errorf("%w: %q is not a condition (GOOD or a combination of DAMAGED, OPENED and WET)", ErrInvalidLoad, c)
	case lot == nil || lot.ID() != x.state.Lines[lineNo-1].LotID:
		return fmt.Errorf("%w: line %d is of lot %s", ErrInvalidLoad, lineNo, x.state.Lines[lineNo-1].LotID)
	case live < 1:
		return fmt.Errorf("%w: line %d has no packs on board to state", ErrInvalidLoad, lineNo)
	}
	if err := x.changeable(by, at); err != nil { // not dated before the execution's last change, its line's included
		return err
	}
	if held := lot.conditionPacks()[c]; load.ByCondition[c]+live > held {
		return fmt.Errorf("%w: line %d's %d live packs %s with %d loaded so; lot %s holds %d so", ErrConservation, lineNo, live, c,
			load.ByCondition[c], lot.ID(), held)
	}
	l := &x.state.Lines[lineNo-1]
	l.Condition, l.ConditionStatedBy, l.ConditionStatedAt, l.ConditionStatedPacks = c, by, at.UTC(), live
	x.stated = append(x.stated, lineNo-1)
	return nil
}

// transferConditionsWhole reports whether a transfer's packs by combination (since V2.139) are whole: none recorded (a
// transfer before V2.139), or each combination once with its packs, adding up to the transfer's, the packs not good
// adding up to Damaged.
func transferConditionsWhole(x LotTransfer) bool {
	if len(x.Conditions) == 0 {
		return true
	}
	var sum, harmed int64
	seen := map[Condition]bool{}
	for _, p := range x.Conditions {
		if !p.Condition.valid() || p.Packs < 1 || seen[p.Condition] {
			return false
		}
		seen[p.Condition], sum = true, sum+p.Packs
		if p.Condition != ConditionGood {
			harmed += p.Packs
		}
	}
	named := ""
	for _, p := range x.Conditions {
		if p.Condition != ConditionGood && named == "" {
			named = string(p.Condition)
		} else if p.Condition != ConditionGood {
			named = "several"
		}
	}
	if named == "several" { // a transfer of two or more combinations not good names none of them alone
		named = ""
	}
	return sum == x.Packs && harmed == x.Damaged && string(x.DamagedCondition) == named
}

// Valid reports whether c is GOOD or a combination of anomalies written in their order (the comparison tests of V2.139
// hold it against the database's cargo_phy.condition_valid).
func (c Condition) Valid() bool { return c.valid() }
