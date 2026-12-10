package domain

import (
	"errors"
	"fmt"
	"time"
)

// A change of condition of a lot's packs (V2.138; 验收标准_阶段5收尾_状况组合.md 二 3, 4; the owner's seventeenth decision
// D and twentieth decision 1, 2): how many packs, from which combination to which, where they were found so (not where
// it was caused: INV-05, 06), with evidence, by whom and when. A change that only adds anomalies is in effect at once and
// waits for a claim decision (CLAIM with the claim's reference, or NO_CLAIM with the reason), a to-do that does not
// block; a change that takes any anomaly away is in effect once another person reviewed and confirmed it (a rejected
// one never is).

var (
	// ErrConditionReviewer is the person who recorded a change of condition reviewing it.
	ErrConditionReviewer = errors.New("phy: PHY_CONDITION_REVIEWER: the person who recorded a change of condition that takes an anomaly away does not review it; another person does")
	// ErrConditionUnstated is a lot holding packs in two or more combinations with loaded packs whose lines state none
	// (loaded before V2.139): it takes no transfer until they are stated (the owner's twentieth decision, 3).
	ErrConditionUnstated = errors.New("phy: PHY_CONDITION_UNSTATED: loaded packs of a lot holding packs in two or more conditions state none")
	// ErrConditionPacks is a change of more packs than the lot holds in its combination.
	ErrConditionPacks = errors.New("phy: PHY_CONDITION_PACKS: the lot does not hold so many packs in that condition")
)

// Claim decisions on a change of condition that adds an anomaly.
const (
	ClaimDecisionClaim   = "CLAIM"
	ClaimDecisionNoClaim = "NO_CLAIM"
)

// ConditionChange is one change of condition of a lot's packs.
type ConditionChange struct {
	No       int
	Packs    int64
	From, To Condition
	FoundAt  string
	Evidence Evidence
	By       string
	At       time.Time
	// EnteredAt is when PHY entered it.
	EnteredAt time.Time
	// The review of a change that takes an anomaly away: by another person, confirmed or rejected (with a note).
	ReviewedBy      string
	ReviewedAt      time.Time
	ReviewEnteredAt time.Time
	Rejected        bool
	ReviewNote      string
	// The claim decision on a change that adds an anomaly.
	ClaimDecision  string
	ClaimReference string
	ClaimNote      string
	ClaimBy        string
	ClaimAt        time.Time
	ClaimEnteredAt time.Time
}

// NeedsReview reports whether the change takes an anomaly away (it is in effect only once confirmed).
func (c ConditionChange) NeedsReview() bool { return c.To.Removes(c.From) }

// Adds reports whether the change adds an anomaly (it waits for a claim decision once in effect).
func (c ConditionChange) Adds() bool { return c.From.Removes(c.To) }

// InEffect reports whether the change moves the lot's counts: at once, or once confirmed by its review.
func (c ConditionChange) InEffect() bool {
	return !c.NeedsReview() || (!c.ReviewedAt.IsZero() && !c.Rejected)
}

// AwaitingReview reports whether the change waits for its review.
func (c ConditionChange) AwaitingReview() bool { return c.NeedsReview() && c.ReviewedAt.IsZero() }

// AwaitingClaim reports whether the change waits for a claim decision: in effect, adding an anomaly, none decided.
func (c ConditionChange) AwaitingClaim() bool { return c.InEffect() && c.Adds() && c.ClaimAt.IsZero() }

// ConditionChanges returns the lot's changes of condition, in order.
func (l *CargoLot) ConditionChanges() []ConditionChange {
	return append([]ConditionChange(nil), l.state.ConditionChanges...)
}

// RecordConditionChange records a change of condition of packs of an open lot and answers its number: packs of combination
// from that the lot holds now become to, found at foundAt, with evidence. A change that takes an anomaly away waits for
// another person's review; any other is in effect at once (CargoConditionChanged).
//
// Until V2.140 a change takes packs that are not loaded (load is the lot's live load): what is on a ULD keeps the
// combination its line states.
func (l *CargoLot) RecordConditionChange(packs int64, from, to Condition, foundAt string, ev Evidence, load LotLoad, by string, at time.Time) (int, error) {
	if err := l.changeable(by, at); err != nil {
		return 0, err
	}
	switch {
	case l.state.State == LotClosed:
		return 0, fmt.Errorf("%w: lot %s", ErrLotClosed, l.state.LotID)
	case packs < 1 || !from.valid() || !to.valid() || from == to:
		return 0, fmt.Errorf("%w: a change of condition names its packs and two different conditions (GOOD or a combination of DAMAGED, OPENED and WET, as %q)",
			ErrInvalidReceipt, "DAMAGED+WET")
	case !text(foundAt) || len([]rune(foundAt)) > 200:
		return 0, fmt.Errorf("%w: where the packs were found so, in at most 200 characters", ErrInvalidReceipt)
	case !ev.valid(at):
		return 0, ErrInvalidEvidence
	}
	free, err := l.freeOf(from, load)
	if err != nil {
		return 0, err
	}
	if packs > free {
		return 0, fmt.Errorf("%w: %d packs %s; lot %s holds %d so not loaded", ErrConditionPacks, packs, from, l.state.LotID, free)
	}
	c := ConditionChange{No: len(l.state.ConditionChanges) + 1, Packs: packs, From: from, To: to, FoundAt: foundAt, Evidence: ev, By: by, At: at.UTC()}
	l.state.ConditionChanges = append(l.state.ConditionChanges, c)
	if c.InEffect() {
		l.record(eventCargoConditionChanged, at, c.No)
	}
	return c.No, nil
}

// ReviewConditionChange confirms or rejects (with a note) a change of condition that takes an anomaly away, by another
// person than the one who recorded it; a confirmed change takes effect if the lot still holds its packs in its
// combination.
func (l *CargoLot) ReviewConditionChange(no int, confirm bool, note string, load LotLoad, by string, at time.Time) error {
	if err := l.changeable(by, at); err != nil {
		return err
	}
	if no < 1 || no > len(l.state.ConditionChanges) {
		return fmt.Errorf("%w: lot %s has no change of condition %d", ErrInvalidReceipt, l.state.LotID, no)
	}
	c := &l.state.ConditionChanges[no-1]
	switch {
	case !c.AwaitingReview():
		return fmt.Errorf("%w: change of condition %d of lot %s waits for no review", ErrInvalidChange, no, l.state.LotID)
	case by == c.By:
		return fmt.Errorf("%w: %s recorded change of condition %d", ErrConditionReviewer, by, no)
	case !confirm && !text(note), note != "" && !text(note):
		return fmt.Errorf("%w: a rejection gives its reason (at most 500 characters)", ErrInvalidReceipt)
	case l.state.State == LotClosed && confirm:
		return fmt.Errorf("%w: lot %s", ErrLotClosed, l.state.LotID)
	}
	if confirm {
		free, err := l.freeOf(c.From, load)
		if err != nil {
			return err
		}
		if c.Packs > free {
			return fmt.Errorf("%w: %d packs %s; lot %s holds %d so not loaded now", ErrConditionPacks, c.Packs, c.From, l.state.LotID, free)
		}
	}
	c.ReviewedBy, c.ReviewedAt, c.Rejected, c.ReviewNote = by, at.UTC(), !confirm, note
	l.settled = append(l.settled, no)
	if confirm {
		l.record(eventCargoConditionChanged, at, no)
	}
	return nil
}

// RecordConditionClaim records the claim decision on a change of condition in effect that adds an anomaly: CLAIM with
// the claim's reference, or NO_CLAIM with the reason. The to-do it answers is gone; the decision stays in the lot's
// history.
func (l *CargoLot) RecordConditionClaim(no int, decision, reference, note, by string, at time.Time) error {
	if err := l.changeable(by, at); err != nil {
		return err
	}
	if no < 1 || no > len(l.state.ConditionChanges) {
		return fmt.Errorf("%w: lot %s has no change of condition %d", ErrInvalidReceipt, l.state.LotID, no)
	}
	c := &l.state.ConditionChanges[no-1]
	switch {
	case !c.AwaitingClaim():
		return fmt.Errorf("%w: change of condition %d of lot %s waits for no claim decision", ErrInvalidChange, no, l.state.LotID)
	case decision == ClaimDecisionClaim && text(reference) && len([]rune(reference)) <= 128 && (note == "" || text(note)):
	case decision == ClaimDecisionNoClaim && reference == "" && text(note):
	default:
		return fmt.Errorf("%w: a claim decision is CLAIM with the claim's reference, or NO_CLAIM with the reason", ErrInvalidReceipt)
	}
	c.ClaimDecision, c.ClaimReference, c.ClaimNote, c.ClaimBy, c.ClaimAt = decision, reference, note, by, at.UTC()
	l.settled = append(l.settled, no)
	return nil
}

// AddedConditionChanges returns the changes of condition written since the lot was loaded and the stored ones reviewed
// or given a claim decision since.
func (l *CargoLot) AddedConditionChanges() (added, settled []ConditionChange) {
	for _, no := range l.settled {
		if no <= l.changes {
			settled = append(settled, l.state.ConditionChanges[no-1])
		}
	}
	return append([]ConditionChange(nil), l.state.ConditionChanges[l.changes:]...), settled
}

// conditionChangesWhole checks restored changes: numbered from 1, each naming its conditions, a review only on one that
// needs it, a claim decision only on one in effect that adds an anomaly, and no combination below zero.
func (l *CargoLot) conditionChangesWhole() error {
	for i, c := range l.state.ConditionChanges {
		if c.No != i+1 || c.Packs < 1 || !c.From.valid() || !c.To.valid() || c.From == c.To || (!c.ReviewedAt.IsZero() && !c.NeedsReview()) ||
			(c.ClaimAt.IsZero() != (c.ClaimDecision == "")) || (c.ClaimDecision != "" && (!c.InEffect() || !c.Adds())) {
			return fmt.Errorf("%w: change of condition %d", ErrInvalidLot, i+1)
		}
	}
	for c, n := range l.conditionPacks() {
		if n < 0 {
			return fmt.Errorf("%w: %d packs %s", ErrInvalidLot, n, c)
		}
	}
	return nil
}
