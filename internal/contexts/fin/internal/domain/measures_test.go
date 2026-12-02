package domain

import (
	"errors"
	"testing"
)

// The S1 rules (MEASURE-2026-12-S1, V2.118): FIN's constants until then.
var (
	airS1      = MeasureRule{Code: "AIR-VOLUMETRIC-6000-HALF-KG-V1", Kind: MeasureAirChargeable, VolumeCM3: 6000, MassG: 1000, RoundingG: 500}
	seaS1      = MeasureRule{Code: "SEA-LCL-WM-1000-V1", Kind: MeasureFreightTonne, VolumeCM3: 1_000_000, MassG: 1_000_000, RoundingG: 1000}
	s1Measures = Measures{InForce: map[string]MeasureRule{PoolModeAir: airS1, PoolModeSeaLCL: seaS1},
		Known: map[string]MeasureRule{airS1.Code: airS1, seaS1.Code: seaS1}}
)

// The S1 rules measure as FIN's constants did before V2.118, on a grid of weights and volumes and at the edges of
// their steps: air the greater of gross and volume over 6, up to the half kilogram; sea the greater of the kilograms
// and the litres, each rounded up.
func TestTheS1RulesMeasureAsTheConstantsDid(t *testing.T) {
	ceil := func(a, b int64) int64 { return (a + b - 1) / b }
	before := map[string]func(g, cc int64) int64{
		PoolModeAir:    func(g, cc int64) int64 { return ceil(max(g, ceil(cc, 6)), 500) * 500 },
		PoolModeSeaLCL: func(g, cc int64) int64 { return max(ceil(g, 1000), ceil(cc, 1000)) },
	}
	values := []int64{0, 1, 5, 6, 7, 499, 500, 501, 999, 1000, 1001, 2999, 3000, 3001, 5999, 6000, 6001, 300_000, 312_200, 1_000_000, 1_800_001, 33_200_000,
		4_000_000_000_000}
	for mode, rule := range map[string]MeasureRule{PoolModeAir: airS1, PoolModeSeaLCL: seaS1} {
		for _, g := range values {
			for _, cc := range values {
				got, unit, err := rule.quantity(g, cc)
				if err != nil || got != before[mode](g, cc) || unit != map[string]string{PoolModeAir: UnitChargeableGrams, PoolModeSeaLCL: UnitMilliFreightTon}[mode] {
					t.Fatalf("%s %d g %d cm3: %d %s %v, before %d", mode, g, cc, got, unit, err, before[mode](g, cc))
				}
			}
		}
	}
	if _, _, err := airS1.quantity(-1, 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a negative weight: %v", err)
	}
}

// A CHARGEABLE line records the rule in force; a pool without one refuses to measure; a recorded line is measured by
// its own rule, or before V2.118 by its pool mode's then.
func TestAChargeableLineRecordsItsRule(t *testing.T) {
	p := pool(t, airBasis())
	if r, err := p.ruleInForce(); err != nil || r != airS1 {
		t.Fatalf("in force: %+v %v", r, err)
	}
	if r, err := p.ruleOf(""); err != nil || r != airS1 {
		t.Fatalf("a line from before V2.118: %+v %v", r, err)
	}
	if _, err := p.ruleOf("NO-SUCH-RULE"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("an unknown rule: %v", err)
	}
	if _, err := p.ruleOf(seaS1.Code); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a sea rule on an air pool: %v", err)
	}
	p.state.Measures = Measures{}
	if _, err := p.ruleInForce(); !errors.Is(err, ErrInvalid) {
		t.Fatalf("no rule in force: %v", err)
	}
}
