package domain

import (
	"errors"
	"testing"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// A rule changed (the review of V2.118, H2): two houses measured under S1 are stale under a 2,000 cm3 per kg rule in
// force, so the master is not finalized under one rule with its houses under another; each is refreshed onto the rule
// in force, and the master is finalized under it with its houses. A plan read with no rule in force measures nothing.
func TestAChangeOfRuleRefreshesTheHousesBeforeTheMaster(t *testing.T) {
	m := opened(t)
	at := t0.Add(time.Hour)
	r2 := Measure{Code: "AIR-VOLUMETRIC-2000-HALF-KG-V1", VolumeCM3: 2000, MassG: 1000, RoundingG: 500}
	ready := func(shipment string, rule Measure) Plan {
		p := plan(shipment, 2)
		p.EvidenceVersion, p.MeasuredBasis, p.MeasuredPieces, p.Security = 3, BasisTendered, 6, SecurityCleared
		p.MeasuredWeight, p.MeasuredVolume = kernel.Quantity{Unit: "GRM", Amount: 318_000}, kernel.Quantity{Unit: "MTQ", Amount: 1}
		p.Parts[0].GoodsDescription = "Auto parts, cartons"
		p.Screenings = []Screening{{LotID: "L-" + shipment, Outcome: "PASSED", Screener: "PVG cargo security", Method: "XRY", Reference: "X-" + shipment,
			ScreenedAt: t0.Add(30 * time.Minute)}}
		p.Measure = rule
		return p
	}
	for _, s := range []string{"SH-1", "SH-2"} {
		if err := m.Associate(ready(s, RuleS1), "SHA"+s[3:], "ops-1", at); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Finalize([]Plan{ready("SH-1", r2), ready("SH-2", r2)}, "ops-1", at.Add(time.Minute)); !errors.Is(err, ErrNotFinalizable) {
		t.Fatalf("the houses under S1, the rule in force R2: %v", err)
	}
	if err := m.Finalize([]Plan{ready("SH-1", RuleS1), ready("SH-2", r2)}, "ops-1", at.Add(time.Minute)); !errors.Is(err, ErrNotFinalizable) {
		t.Fatalf("plans read under two rules: %v", err)
	}
	for _, s := range []string{"SH-1", "SH-2"} {
		if err := m.Refresh(ready(s, r2), "ops-1", at.Add(2*time.Minute)); err != nil {
			t.Fatalf("%s onto R2: %v", s, err)
		}
	}
	for _, h := range m.Houses() {
		if h.Facts.Rule != r2.Code || h.Facts.ChargeableGrams != 500_000 {
			t.Fatalf("%s: %+v", h.ShipmentID, h.Facts)
		}
	}
	if err := m.Finalize([]Plan{ready("SH-1", r2), ready("SH-2", r2)}, "ops-1", at.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	v, _, _ := m.LatestDocFacts()
	if v.Facts.ChargeableRule != r2.Code || v.Facts.ChargeableGrams != 1_000_000 {
		t.Fatalf("the master: %s %d", v.Facts.ChargeableRule, v.Facts.ChargeableGrams)
	}
	none := ready("SH-3", Measure{})
	if err := opened(t).Associate(none, "SHA3", "ops-1", at); !errors.Is(err, ErrInvalidChange) {
		t.Fatalf("a house measured with no rule in force: %v", err)
	}
	if _, ok := (Measure{}).Chargeable(1, 1); ok {
		t.Fatal("an empty rule computed")
	}
}
