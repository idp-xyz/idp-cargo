package domain

import (
	"errors"
	"testing"
)

// A preview made under one rule in force is stale under another, both ways (the review of V2.118, H1); a preview made
// under the S1 rule is submitted under it as before, and its CHARGEABLE line records the rule; a preview from before
// V2.118 (its line names no rule) records its mode's rule then.
func TestAPreviewUnderOneRuleIsStaleUnderAnother(t *testing.T) {
	r2 := MeasureRule{Code: "SEA-LCL-WM-500-V1", Kind: MeasureFreightTonne, VolumeCM3: 1_000_000, MassG: 500_000, RoundingG: 1000}
	withR2 := Measures{InForce: map[string]MeasureRule{PoolModeSeaLCL: r2}, Known: map[string]MeasureRule{seaS1.Code: seaS1, r2.Code: r2}}
	for name, c := range map[string]struct{ made, submitted Measures }{
		"made under S1, submitted under R2": {s1Measures, withR2},
		"made under R2, submitted under S1": {withR2, s1Measures},
	} {
		p := previewed(t, sealedBasis(), MethodChargeable)
		p.state.Measures = c.made
		no := preview(t, p, sealedBasis(), "ops-1", 4)
		if got := p.state.Previews[no-1].Lines[0].MeasureRule; got != c.made.InForce[PoolModeSeaLCL].Code {
			t.Fatalf("%s: the preview's line records %q", name, got)
		}
		p.state.Measures = c.submitted
		if err := submit(p, no, sealedBasis(), "fin-2", 5); !errors.Is(err, ErrPreviewStale) {
			t.Errorf("%s: %v", name, err)
		}
	}
	p := previewed(t, sealedBasis(), MethodChargeable)
	no := preview(t, p, sealedBasis(), "ops-1", 4)
	p.state.Previews[no-1].Lines[0].MeasureRule = "" // as a preview made before V2.118 reads
	if err := submit(p, no, sealedBasis(), "fin-2", 5); err != nil {
		t.Fatal(err)
	}
	if a := p.state.Apportionments[len(p.state.Apportionments)-1]; a.Lines[0].MeasureRule != seaS1.Code {
		t.Fatalf("the line from before V2.118 records %q", a.Lines[0].MeasureRule)
	}
}
