package domain

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// A load line's packs on board by combination (V2.140; 验收标准_阶段5收尾_状况组合.md 八): what the line was loaded in
// (since V2.139) or stated in (a line loaded before), less what was unloaded by combination, moved by changes of
// condition on board (the lot's, naming the line) and by corrections confirmed by another person. They add up to the
// line's packs on board; a line loaded before V2.139 that none was stated for has none.

// countIn is the packs of combination c in cs.
func countIn(cs []ConditionCount, c Condition) int64 {
	for _, x := range cs {
		if x.Condition == c {
			return x.Packs
		}
	}
	return 0
}

// withCount is cs with delta more packs of combination c, in the combinations' order, without those of no packs.
func withCount(cs []ConditionCount, c Condition, delta int64) []ConditionCount {
	out := make([]ConditionCount, 0, len(cs)+1)
	seen := false
	for _, x := range cs {
		if x.Condition == c {
			x.Packs, seen = x.Packs+delta, true
		}
		if x.Packs != 0 {
			out = append(out, x)
		}
	}
	if !seen && delta != 0 {
		out = append(out, ConditionCount{c, delta})
	}
	slices.SortFunc(out, func(a, b ConditionCount) int {
		return slices.Index(Conditions, a.Condition) - slices.Index(Conditions, b.Condition)
	})
	return out
}

// countsWhole reports whether parts name each combination once, with packs, adding up to total, and returns them in the
// combinations' order.
func countsWhole(parts []ConditionCount, total int64) ([]ConditionCount, bool) {
	var sum int64
	seen := map[Condition]bool{}
	for _, p := range parts {
		if !p.Condition.valid() || p.Packs < 1 || seen[p.Condition] {
			return nil, false
		}
		seen[p.Condition], sum = true, sum+p.Packs
	}
	return withCount(slices.Clone(parts), ConditionGood, 0), sum == total && len(parts) > 0
}

// StatesConditions reports whether the line states the combinations its packs are in: loaded so (since V2.139), or
// stated after.
func (l LoadLine) StatesConditions() bool { return l.Condition != "" || l.ConditionStatedBy != "" }

// LineHolds is how many packs of combination c the line holds on board now.
func (x *LoadExecution) LineHolds(lineNo int, c Condition) int64 {
	if lineNo < 1 || lineNo > len(x.state.Lines) {
		return 0
	}
	return countIn(x.state.Lines[lineNo-1].Conditions, c)
}

// StateLineCondition gives a line loaded before V2.139 the combinations its packs on board are in, once (the owner's
// twentieth decision, 3; by combination since V2.140: the twenty-first decision, 1): parts add up to the line's packs on
// board, each within what its lot holds in that combination with the loaded packs that state it; nothing else of the line
// changes. A lot holding packs in two or more combinations takes no transfer while its loaded packs state none.
func (x *LoadExecution) StateLineCondition(lineNo int, parts []ConditionCount, lot *CargoLot, load LotLoad, by string, at time.Time) error {
	if lineNo < 1 || lineNo > len(x.state.Lines) {
		return fmt.Errorf("%w: the execution has no line %d", ErrInvalidLoad, lineNo)
	}
	live, _, _ := x.lineLive(lineNo)
	l := &x.state.Lines[lineNo-1]
	switch {
	case l.StatesConditions():
		return fmt.Errorf("%w: line %d states its combinations already (a wrong one is corrected, with another person's review)", ErrInvalidChange, lineNo)
	case lot == nil || lot.ID() != l.LotID:
		return fmt.Errorf("%w: line %d is of lot %s", ErrInvalidLoad, lineNo, l.LotID)
	case live < 1:
		return fmt.Errorf("%w: line %d has no packs on board to state", ErrInvalidLoad, lineNo)
	}
	stated, whole := countsWhole(parts, live)
	if !whole {
		return fmt.Errorf("%w: the combinations of line %d's %d packs on board, each once (GOOD or a combination of DAMAGED, OPENED and WET), adding up to them",
			ErrInvalidLoad, lineNo, live)
	}
	if err := x.changeable(by, at); err != nil { // not dated before the execution's last change, its line's included
		return err
	}
	held := lot.conditionPacks()
	for _, p := range stated {
		if load.ByCondition[p.Condition]+p.Packs > held[p.Condition] {
			return fmt.Errorf("%w: %d packs %s of line %d with %d loaded so; lot %s holds %d so", ErrConservation, p.Packs, p.Condition, lineNo,
				load.ByCondition[p.Condition], lot.ID(), held[p.Condition])
		}
	}
	l.Conditions, l.ConditionStatedBy, l.ConditionStatedAt, l.ConditionStatedPacks = stated, by, at.UTC(), live
	x.stated = append(x.stated, lineNo-1)
	return nil
}

// offLine is the packs a reversal of packs takes off line lineNo, by combination (V2.140): all the line holds when it
// takes every pack on board, those of its one combination when it holds one, else as named, each within what the line
// holds in it. A line that states no combination gives none.
func (x *LoadExecution) offLine(lineNo int, packs int64, named []ConditionCount) ([]ConditionCount, error) {
	line := x.state.Lines[lineNo-1]
	live, _, _ := x.lineLive(lineNo)
	if len(line.Conditions) == 0 {
		if len(named) > 0 {
			return nil, fmt.Errorf("%w: line %d states no combination: its packs come off as they are, or it is stated first", ErrInvalidLoad, lineNo)
		}
		return nil, nil
	}
	switch {
	case len(named) == 0 && packs == live:
		return slices.Clone(line.Conditions), nil
	case len(named) == 0 && len(line.Conditions) == 1:
		return []ConditionCount{{line.Conditions[0].Condition, packs}}, nil
	case len(named) == 0:
		return nil, fmt.Errorf("%w: line %d holds packs in %s: name how many of the %d unloaded are in each", ErrInvalidLoad, lineNo,
			conditionsText(line.Conditions), packs)
	}
	off, whole := countsWhole(named, packs)
	if !whole {
		return nil, fmt.Errorf("%w: the combinations of the %d packs unloaded from line %d, each once, adding up to them", ErrInvalidLoad, packs, lineNo)
	}
	for _, p := range off {
		if has := countIn(line.Conditions, p.Condition); p.Packs > has {
			return nil, fmt.Errorf("%w: %d packs %s unloaded from line %d, which holds %d so", ErrConservation, p.Packs, p.Condition, lineNo, has)
		}
	}
	return off, nil
}

func conditionsText(cs []ConditionCount) string {
	var parts []string
	for _, c := range cs {
		parts = append(parts, fmt.Sprintf("%s %d", c.Condition, c.Packs))
	}
	return strings.Join(parts, ", ")
}

// UnloadNaming is UnloadWeighed of packs of a line that holds two or more combinations, naming how many of them are in
// each (V2.140): a part of such a line comes off only so.
func (x *LoadExecution) UnloadNaming(parts []ConditionCount, lineNo int, packs int64, weighed kernel.Quantity, tol WeighingTolerance,
	reason ReversalReason, evidence Evidence, lot *CargoLot, by string, at time.Time) error {
	x.naming = parts
	defer func() { x.naming = nil }()
	return x.UnloadWeighed(lineNo, packs, weighed, tol, reason, evidence, lot, by, at)
}

// LineCorrection is a correction of what a load line holds (V2.140; the owner's twenty-first decision, 2): packs of the
// line recorded in one combination are in another. The lot's counts do not move, only which of its packs the line holds.
// It takes effect once another person confirmed it; a rejected one never does.
type LineCorrection struct {
	No       int
	LineNo   int
	Packs    int64
	From, To Condition
	Reason   string
	By       string
	At       time.Time
	// EnteredAt is when PHY entered it.
	EnteredAt       time.Time
	ReviewedBy      string
	ReviewedAt      time.Time
	ReviewEnteredAt time.Time
	Rejected        bool
	ReviewNote      string
}

// AwaitingReview reports whether the correction waits for its review.
func (c LineCorrection) AwaitingReview() bool { return c.ReviewedAt.IsZero() }

// InEffect reports whether the correction was confirmed.
func (c LineCorrection) InEffect() bool { return !c.ReviewedAt.IsZero() && !c.Rejected }

// LineCorrections returns the execution's corrections, in order.
func (x *LoadExecution) LineCorrections() []LineCorrection {
	return append([]LineCorrection(nil), x.state.Corrections...)
}

// correctable checks that the line holds packs of combination from and that its lot (load is its live load) can hold
// packs more of to loaded.
func (x *LoadExecution) correctable(lineNo int, packs int64, from, to Condition, lot *CargoLot, load LotLoad) error {
	line := x.state.Lines[lineNo-1]
	if has := countIn(line.Conditions, from); packs > has {
		return fmt.Errorf("%w: %d packs %s of line %d, which holds %d so", ErrConditionPacks, packs, from, lineNo, has)
	}
	if held := lot.conditionPacks()[to]; load.ByCondition[to]+packs > held {
		return fmt.Errorf("%w: %d more packs %s loaded with %d loaded so; lot %s holds %d so", ErrConservation, packs, to, load.ByCondition[to], lot.ID(),
			held)
	}
	return nil
}

// CorrectLineCondition records a correction of a line that states its combinations and answers its number: packs of the
// line recorded as from are to, for the reason given. It waits for another person's review.
func (x *LoadExecution) CorrectLineCondition(lineNo int, packs int64, from, to Condition, reason string, lot *CargoLot, load LotLoad, by string,
	at time.Time) (int, error) {
	if lineNo < 1 || lineNo > len(x.state.Lines) {
		return 0, fmt.Errorf("%w: the execution has no line %d", ErrInvalidLoad, lineNo)
	}
	line := x.state.Lines[lineNo-1]
	switch {
	case !line.StatesConditions():
		return 0, fmt.Errorf("%w: line %d states no combination to correct: it is stated first", ErrInvalidChange, lineNo)
	case lot == nil || lot.ID() != line.LotID:
		return 0, fmt.Errorf("%w: line %d is of lot %s", ErrInvalidLoad, lineNo, line.LotID)
	case packs < 1 || !from.valid() || !to.valid() || from == to:
		return 0, fmt.Errorf("%w: a correction names its packs and two different conditions (GOOD or a combination of DAMAGED, OPENED and WET)",
			ErrInvalidLoad)
	case !text(reason):
		return 0, fmt.Errorf("%w: a correction gives its reason (at most 500 characters)", ErrInvalidLoad)
	}
	if err := x.changeable(by, at); err != nil {
		return 0, err
	}
	if err := x.correctable(lineNo, packs, from, to, lot, load); err != nil {
		return 0, err
	}
	c := LineCorrection{No: len(x.state.Corrections) + 1, LineNo: lineNo, Packs: packs, From: from, To: to, Reason: reason, By: by, At: at.UTC()}
	x.state.Corrections = append(x.state.Corrections, c)
	return c.No, nil
}

// ReviewLineCorrection confirms or rejects (with a note) a correction, by another person than the one who recorded it. A
// confirmed one takes effect if the line still holds its packs in the combination it takes them from.
func (x *LoadExecution) ReviewLineCorrection(no int, confirm bool, note string, lot *CargoLot, load LotLoad, by string, at time.Time) error {
	if no < 1 || no > len(x.state.Corrections) {
		return fmt.Errorf("%w: the execution has no correction %d", ErrInvalidLoad, no)
	}
	c := &x.state.Corrections[no-1]
	switch {
	case !c.AwaitingReview():
		return fmt.Errorf("%w: correction %d waits for no review", ErrInvalidChange, no)
	case samePerson(by, c.By):
		return fmt.Errorf("%w: %s recorded correction %d", ErrConditionReviewer, by, no)
	case !confirm && !text(note), note != "" && !text(note):
		return fmt.Errorf("%w: a rejection gives its reason (at most 500 characters)", ErrInvalidLoad)
	case lot == nil || lot.ID() != x.state.Lines[c.LineNo-1].LotID:
		return fmt.Errorf("%w: line %d is of lot %s", ErrInvalidLoad, c.LineNo, x.state.Lines[c.LineNo-1].LotID)
	case at.Before(c.At):
		return fmt.Errorf("%w: a review is not dated before what it reviews", ErrInvalidChange)
	}
	if err := x.changeable(by, at); err != nil {
		return err
	}
	if confirm {
		if err := x.correctable(c.LineNo, c.Packs, c.From, c.To, lot, load); err != nil {
			return err
		}
		l := &x.state.Lines[c.LineNo-1]
		l.Conditions = withCount(withCount(l.Conditions, c.From, -c.Packs), c.To, c.Packs)
	}
	c.ReviewedBy, c.ReviewedAt, c.Rejected, c.ReviewNote = by, at.UTC(), !confirm, note
	if no-1 < x.corrections {
		x.reviewed = append(x.reviewed, no-1)
	}
	return nil
}

// LeftOurHandsBy reports whether the execution was out of our hands at the time given (the owner's twenty-second
// decision, 1: a change found then shows in whose hands the cargo was), by its history and not only its state now (the
// V2.140 review's M1): a ULD from a hand-over to the airline until that completion is taken back; a container from its
// seal until it is opened for rework, and from its seal in force; a tender from its receipt.
func (x *LoadExecution) LeftOurHandsBy(at time.Time) bool {
	st := x.state
	if st.Kind == ExecutionBuildUp {
		for _, h := range st.BuildUp.HandOvers {
			if at.Before(h.At) {
				continue
			}
			back := false
			for _, tb := range st.BuildUp.TakeBacks {
				back = back || (tb.CompletionNo == h.CompletionNo && !at.Before(tb.At))
			}
			if !back {
				return true
			}
		}
		return false
	}
	for _, r := range st.Reworks { // sealed until it was opened for this rework
		if !r.BrokenSealedAt.IsZero() && !at.Before(r.BrokenSealedAt) && at.Before(r.AskedAt) {
			return true
		}
	}
	return st.State == ExecutionClosed && !st.ClosedAt.IsZero() && !at.Before(st.ClosedAt)
}

// samePerson reports whether two actors are one, as the database compares them: surrounding spaces aside (the V2.140
// review's L5).
func samePerson(a, b string) bool { return strings.Trim(a, " ") == strings.Trim(b, " ") }

// linesWhole checks restored lines' combinations and corrections: a line that states its combinations holds each once,
// with packs, adding up to its packs on board; one that states none holds none; corrections numbered from 1, of lines
// that state theirs, reviewed by another person. Their free text is only required to be there: the database's CHECKs
// judge its length and blanks, and a row they took is read back (the re-check's N2).
func (x *LoadExecution) linesWhole() error {
	for _, line := range x.state.Lines {
		live, _, _ := x.lineLive(line.No)
		stated := line.ConditionStatedBy != ""
		_, whole := countsWhole(line.Conditions, live)
		if (line.Condition != "" && !line.Condition.valid()) || stated != !line.ConditionStatedAt.IsZero() || stated != (line.ConditionStatedPacks != 0) ||
			(stated && (line.Condition != "" || line.ConditionStatedAt.Before(line.At) || line.ConditionStatedPacks < live ||
				line.ConditionStatedPacks > line.Packs)) || (!line.StatesConditions() && len(line.Conditions) > 0) ||
			(line.StatesConditions() && !whole && (live > 0 || len(line.Conditions) > 0)) {
			return fmt.Errorf("line %d's combinations", line.No)
		}
	}
	for i, c := range x.state.Corrections {
		reviewed := !c.ReviewedAt.IsZero()
		if c.No != i+1 || c.LineNo < 1 || c.LineNo > len(x.state.Lines) || !x.state.Lines[c.LineNo-1].StatesConditions() || c.Packs < 1 || !c.From.valid() ||
			!c.To.valid() || c.From == c.To || c.Reason == "" || c.By == "" || c.At.IsZero() || reviewed != (c.ReviewedBy != "") ||
			(reviewed && (samePerson(c.ReviewedBy, c.By) || c.ReviewedAt.Before(c.At))) || (c.Rejected && (!reviewed || c.ReviewNote == "")) ||
			(c.ReviewNote != "" && !reviewed) {
			return fmt.Errorf("correction %d", i+1)
		}
	}
	return nil
}
