package domain

import (
	"slices"
	"strings"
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
