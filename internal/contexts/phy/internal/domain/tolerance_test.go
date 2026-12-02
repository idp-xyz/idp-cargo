package domain

import (
	"errors"
	"math"
	"testing"
	"time"
)

// The receiving tolerances in basis points answer what V0.2's percentages answered: at 500 and 1,000 basis points,
// beyond says what diff×100 > expected×5 and ×10 said, over a grid of amounts and their edges.
func TestBasisPointsAnswerWhatThePercentagesDid(t *testing.T) {
	old := func(observed, expected, percent int64) bool {
		diff := observed - expected
		if diff < 0 {
			diff = -diff
		}
		return diff*100 > expected*percent
	}
	for _, expected := range []int64{1, 7, 19, 20, 99, 100, 300, 1_000, 12_345, 1_000_000} {
		for _, percent := range []int64{5, 10} {
			edge := expected * percent / 100
			for _, observed := range []int64{0, 1, expected - edge - 1, expected - edge, expected - edge + 1, expected, expected + edge - 1, expected + edge,
				expected + edge + 1, 2 * expected} {
				if observed < 0 {
					continue
				}
				if got, want := beyond(observed, expected, percent*100), old(observed, expected, percent); got != want {
					t.Errorf("observed %d, expected %d at %d%%: %v, V0.2 said %v", observed, expected, percent, got, want)
				}
			}
		}
	}
	if beyond(math.MaxInt64, 1, MaxToleranceBP) != true || beyond(math.MaxInt64, math.MaxInt64, 0) {
		t.Fatal("the products overflow")
	}
}

// A lot completed under other tolerances: 3% records a 4% weight difference that 5% did not; EXACT records any;
// tolerances out of range are refused.
func TestReceivingUnderTheTolerancesGiven(t *testing.T) {
	complete := func(tol ReceivingTolerances, weight int64) (*CargoLot, error) {
		l, err := ReceiveCargo("T", "L-1", warehouse, intent("SH-1", 1), cartons(6, ConditionGood, t0.Add(time.Hour)), "ops", t0.Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		if err = l.Measure(scale(weight, t0.Add(2*time.Hour)), "ops", t0.Add(2*time.Hour)); err != nil {
			t.Fatal(err)
		}
		return l, l.CompleteUnder(intent("SH-1", 1), tol, "ops", t0.Add(3*time.Hour))
	}
	variance := func(l *CargoLot) bool {
		for _, d := range l.State().Discrepancies {
			if d.Kind == DiscrepancyWeightVariance {
				return true
			}
		}
		return false
	}
	for name, tc := range map[string]struct {
		tol    ReceivingTolerances
		weight int64
		want   bool
	}{
		"4% under the default 5%":  {DefaultReceivingTolerances, 312, false},
		"4% under 3%":              {ReceivingTolerances{WeightBP: 300, VolumeBP: 1_000}, 312, true},
		"3% exactly under 3%":      {ReceivingTolerances{WeightBP: 300, VolumeBP: 1_000}, 309, false},
		"1 kg under EXACT":         {ReceivingTolerances{WeightBP: 0, VolumeBP: 0}, 301, true},
		"the plan's weight, EXACT": {ReceivingTolerances{}, 300, false},
	} {
		l, err := complete(tc.tol, tc.weight)
		if err != nil || variance(l) != tc.want {
			t.Errorf("%s: variance %v, want %v (%v)", name, variance(l), tc.want, err)
		}
	}
	for _, bad := range []ReceivingTolerances{{WeightBP: -1}, {WeightBP: MaxToleranceBP + 1}, {VolumeBP: -1}, {VolumeBP: MaxToleranceBP + 1}} {
		if _, err := complete(bad, 300); !errors.Is(err, ErrInvalidChange) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}
