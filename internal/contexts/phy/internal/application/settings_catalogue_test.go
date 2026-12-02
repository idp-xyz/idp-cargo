package application

import (
	"testing"
	"time"

	"go.idp.xyz/idp-cargo/internal/foundation/settings"
)

// PHY's catalogue is valid, its defaults are the owner's and V0.2's figures, and a raise loosens while a lowering or
// EXACT tightens.
func TestPhySettingsCatalogue(t *testing.T) {
	cat := PhySettingsCatalogue()
	if err := cat.Check(); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	cfg, version, err := settings.NewLedger(nil).ConfigAt(cat, settings.TenantScope, at)
	if err != nil || version != 0 {
		t.Fatal(version, err)
	}
	if got := tolerancesOf(cfg, 0); got != (Tolerances{ReceivingWeight: 500, ReceivingVolume: 1_000, BuildUpPercent: 200, BuildUpFloorKg: 5}) {
		t.Fatalf("the defaults: %+v", got)
	}
	n := func(v int64) *int64 { return &v }
	for name, tc := range map[string]struct {
		entry     settings.Entry
		loosening bool
	}{
		"receiving weight at 3%": {settings.Entry{Scope: settings.TenantScope, Key: SettingP1, Value: ValuePercent, Param: n(300)}, false},
		"receiving weight at 6%": {settings.Entry{Scope: settings.TenantScope, Key: SettingP1, Value: ValuePercent, Param: n(600)}, true},
		"receiving volume exact": {settings.Entry{Scope: settings.TenantScope, Key: SettingP2, Value: ValueExact}, false},
		"build-up at 3%":         {settings.Entry{Scope: settings.TenantScope, Key: SettingP3, Value: ValuePercent, Param: n(300)}, true},
		"no floor":               {settings.Entry{Scope: settings.TenantScope, Key: SettingP4, Value: ValueNoFloor}, false},
		"a floor of 10 kg":       {settings.Entry{Scope: settings.TenantScope, Key: SettingP4, Value: ValueKilograms, Param: n(10)}, true},
	} {
		cs, err := settings.NewLedger(nil).Propose(cat, settings.Proposal{ID: "C-1", Entries: []settings.Entry{tc.entry}, Reason: "why", By: "sup", At: at})
		if err != nil || cs.Loosening != tc.loosening {
			t.Errorf("%s: loosening %v, %v", name, cs.Loosening, err)
		}
	}
	for name, e := range map[string]settings.Entry{
		"a percentage above 100%":  {Scope: settings.TenantScope, Key: SettingP1, Value: ValuePercent, Param: n(10_001)},
		"a floor above 1,000 kg":   {Scope: settings.TenantScope, Key: SettingP4, Value: ValueKilograms, Param: n(1_001)},
		"a legal entity's":         {Scope: settings.Scope{Kind: settings.KindLegalEntity, ID: "LE"}, Key: SettingP1, Value: ValueExact},
		"a percentage without one": {Scope: settings.TenantScope, Key: SettingP3, Value: ValuePercent},
	} {
		if _, err := settings.NewLedger(nil).Propose(cat, settings.Proposal{ID: "C-1", Entries: []settings.Entry{e}, Reason: "why", By: "sup", At: at}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
