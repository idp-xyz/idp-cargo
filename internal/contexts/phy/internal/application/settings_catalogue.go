package application

import (
	"fmt"

	"go.idp.xyz/idp-cargo/internal/foundation/settings"
)

// PHY's settings (V2.120, stage 5; the owner's decisions of 2026-12-02 in 验收标准_阶段5_打板与ULD.md): the tolerances
// PHY's weighing checks use, set for the tenant. Each item is a strict value without a parameter and a looser one with a
// parameter, the standard profile's figure as its default; a higher parameter lets more through, so raising it loosens.
// The figures and ranges are migrations/phy/000011's too.
const (
	SettingP1 = "phy.P1" // receiving: weight against the plan
	SettingP2 = "phy.P2" // receiving: volume against the plan
	SettingP3 = "phy.P3" // build-up: weighed gross against the expected gross
	SettingP4 = "phy.P4" // build-up: the tolerance's floor in kilograms

	ValueExact     = "EXACT"
	ValuePercent   = "PERCENT"
	ValueNoFloor   = "NO_FLOOR"
	ValueKilograms = "KILOGRAMS"
)

// PhyHierarchy: PHY's settings are the tenant's only.
func PhyHierarchy(s settings.Scope) (settings.Chain, error) {
	if s == settings.TenantScope {
		return settings.Chain{settings.TenantScope}, nil
	}
	return nil, fmt.Errorf("PHY's settings are set for the company only, not for %s %s", s.Kind, s.ID)
}

func ptr(n int64) *int64 { return &n }

// PhySettingsCatalogue is the catalogue of PHY's settings.
func PhySettingsCatalogue() *settings.Catalogue {
	basisPoints := func(of string) *settings.Param {
		return &settings.Param{Name: "tolerance", TitleZH: "容差（基点，1% = 100）", TitleEN: "tolerance (basis points, 1% = 100)",
			Kinds: []string{settings.KindTenant}, LooserWhenHigher: true, Unit: "basis points of the " + of, Max: 10_000}
	}
	tolerance := func(key, zh, en, explanation, of string, standard int64) settings.Item {
		return settings.Item{Key: key, TitleZH: zh, TitleEN: en, Kinds: []string{settings.KindTenant}, Control: true, Explanation: explanation,
			Default: ValuePercent, DefaultParam: ptr(standard), Values: []settings.Value{
				{ID: ValueExact, TitleZH: "不容差，有差就记", TitleEN: "exact: any difference is recorded"},
				{ID: ValuePercent, TitleZH: "按百分比容差", TitleEN: "within a percentage", Param: basisPoints(of)}}}
	}
	return &settings.Catalogue{Context: "phy", Hierarchy: PhyHierarchy, Items: []settings.Item{
		tolerance(SettingP1, "收货重量容差", "Receiving weight tolerance",
			"How far the weight measured at receiving may differ from the plan's before a weight discrepancy is recorded (PHY V0.2's 5%).",
			"planned weight", 500),
		tolerance(SettingP2, "收货体积容差", "Receiving volume tolerance",
			"How far the volume measured at receiving may differ from the plan's before a volume discrepancy is recorded (PHY V0.2's 10%).",
			"planned volume", 1_000),
		tolerance(SettingP3, "打板过磅容差", "Build-up weighing tolerance",
			"How far a built ULD's weighed gross may differ from the expected gross (its lots, its tare, its nets, straps and dunnage) before "+
				"a weight discrepancy is recorded; the greater of this and the floor (phy.P4) applies (the owner's 2%).",
			"expected gross", 200),
		{Key: SettingP4, TitleZH: "打板过磅容差下限", TitleEN: "Build-up weighing tolerance floor", Kinds: []string{settings.KindTenant}, Control: true,
			Explanation: "The least difference a build-up's weighing tolerance allows, whatever the percentage gives (the owner's 5 kg).",
			Default:     ValueKilograms, DefaultParam: ptr(5), Values: []settings.Value{
				{ID: ValueNoFloor, TitleZH: "不设下限", TitleEN: "no floor"},
				{ID: ValueKilograms, TitleZH: "按千克设下限", TitleEN: "a floor in kilograms", Param: &settings.Param{Name: "floor",
					TitleZH: "下限（千克）", TitleEN: "floor (kilograms)", Kinds: []string{settings.KindTenant}, LooserWhenHigher: true, Unit: "kilograms",
					// a bound of the input, not a preset figure: no ULD's weighing tolerance comes near a tonne
					Max: 1_000}}}},
	}}
}

// Tolerances are the tolerances in force for a check, with the settings version they come from (0: the defaults).
type Tolerances struct {
	Version         int
	ReceivingWeight int64 // basis points; 0 for EXACT
	ReceivingVolume int64
	BuildUpPercent  int64
	BuildUpFloorKg  int64
}

// tolerancesOf reads the tolerances of a configuration.
func tolerancesOf(cfg settings.Config, version int) Tolerances {
	param := func(key string) int64 {
		if s := cfg[key]; s.Param != nil {
			return *s.Param
		}
		return 0 // EXACT, NO_FLOOR
	}
	return Tolerances{Version: version, ReceivingWeight: param(SettingP1), ReceivingVolume: param(SettingP2), BuildUpPercent: param(SettingP3),
		BuildUpFloorKg: param(SettingP4)}
}
