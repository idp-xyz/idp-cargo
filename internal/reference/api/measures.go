package api

import (
	"context"
	"errors"
	"math/big"
)

// Measure rules (V2.118, backlog PB8): how a mode measures cargo for its charges and apportionments. A rule's code
// always means the same parameters: the cargo's grams are the greater of its gross weight and the weight its volume
// stands for (VolumeCM3 cubic centimetres for MassG grams, rounded up), rounded up to a step of RoundingG grams. An
// edition says which rule is in force for each mode; whoever measures records the rule it measured by.
const (
	MeasureModeAir    = "AIR"
	MeasureModeSeaLCL = "SEA_LCL"

	MeasureAirChargeable = "AIR_CHARGEABLE" // in grams
	MeasureFreightTonne  = "FREIGHT_TONNE"  // in thousandths of a freight tonne (W/M)
)

// MeasureRule is a rule of the measure reference data, with the edition it was found in force in.
type MeasureRule struct {
	Code      string
	Mode      string
	Kind      string
	VolumeCM3 int64
	MassG     int64
	RoundingG int64
	Edition   string
}

// Grams measures cargo of g grams and cc cubic centimetres: the greater of g and the volume's weight, rounded up to
// the rule's step. ok is false for a negative quantity, an invalid rule or a result past int64.
func (r MeasureRule) Grams(g, cc int64) (int64, bool) {
	if g < 0 || cc < 0 || r.VolumeCM3 < 1 || r.MassG < 1 || r.RoundingG < 1 {
		return 0, false
	}
	volumetric := new(big.Int).Mul(big.NewInt(cc), big.NewInt(r.MassG))
	volumetric = ceilQuo(volumetric, big.NewInt(r.VolumeCM3))
	w := big.NewInt(g)
	if volumetric.Cmp(w) > 0 {
		w = volumetric
	}
	step := big.NewInt(r.RoundingG)
	w = ceilQuo(w, step)
	w.Mul(w, step)
	if !w.IsInt64() {
		return 0, false
	}
	return w.Int64(), true
}

// Quantity is the measure in the rule's unit: grams for AIR_CHARGEABLE, thousandths of a freight tonne for
// FREIGHT_TONNE (the grams over 1,000, the step being a kilogram).
func (r MeasureRule) Quantity(g, cc int64) (int64, bool) {
	grams, ok := r.Grams(g, cc)
	if !ok {
		return 0, false
	}
	switch r.Kind {
	case MeasureAirChargeable:
		return grams, true
	case MeasureFreightTonne:
		return grams / 1000, r.RoundingG%1000 == 0
	}
	return 0, false
}

func ceilQuo(a, b *big.Int) *big.Int {
	q, m := new(big.Int).QuoRem(a, b, new(big.Int))
	if m.Sign() > 0 {
		q.Add(q, big.NewInt(1))
	}
	return q
}

// Measures answers the rule in force for a mode in the current measure edition, and a rule by its code.
type Measures interface {
	RuleInForce(ctx context.Context, mode string) (MeasureRule, error)
	Rule(ctx context.Context, code string) (MeasureRule, error)
}

// ErrUnknownMeasure is a mode with no rule in force, or a code no rule has.
var ErrUnknownMeasure = errors.New("reference: no such measure rule")
