//go:build integration

package integration

import (
	"context"
	"strings"
	"testing"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/fin/api"
)

// V2.177 (验收标准_阶段10_收尾余项.md 七): the automatic credit hold's two settings, fin.F10 and fin.F11, go through FIN's
// settings as every item does: a tightening is in force once its proposer proposes it, a loosening (fewer holds, more
// days) waits for another person, a legal entity looser than the company is an exception; and the database refuses a
// value the catalogue does not have and a loosening written as its proposer's own approval.
func TestTheCreditHoldSettingsGoThroughFinsSettings(t *testing.T) {
	s := newSettingsWorld(t)
	ctx := context.Background()
	inForce := func(le string) map[string]api.FinSetting {
		t.Helper()
		got, err := s.module.GetFinSettings(ctx, api.GetFinSettings{TenantID: s.tenant, ScopeKind: "LEGAL_ENTITY", ScopeID: le})
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]api.FinSetting{}
		for _, it := range got.Items {
			out[it.Key] = it
		}
		return out
	}
	if got := inForce("LE"); got[api.SettingAutoHoldOverLimit].Value != api.AutoHold || got[api.SettingAutoHoldOverdue].Value != api.AfterThirty ||
		!got[api.SettingAutoHoldOverdue].Default {
		t.Fatalf("the defaults: %+v", got)
	}
	// the company tightens to 15 days: in force at once, its proposer alone
	s.must(s.propose("CREDIT-15", "ann", time.Time{}, tenantEntry(api.SettingAutoHoldOverdue, api.AfterFifteen)))
	if got := inForce("LE")[api.SettingAutoHoldOverdue]; got.Value != api.AfterFifteen || got.FromScopeKind != "TENANT" {
		t.Fatalf("after the company's 15 days: %+v", got)
	}
	// LE loosens to 60 days and the company stops the over-limit hold: both wait for another person
	s.must(s.propose("CREDIT-LOOSE", "ann", time.Time{}, leEntry("LE", api.SettingAutoHoldOverdue, api.AfterSixty),
		tenantEntry(api.SettingAutoHoldOverLimit, api.AutoDoNotHold)))
	if got := inForce("LE"); got[api.SettingAutoHoldOverdue].Value != api.AfterFifteen || got[api.SettingAutoHoldOverLimit].Value != api.AutoHold {
		t.Fatalf("a loosening in force before its approval: %+v", got)
	}
	if _, err := s.approve("CREDIT-LOOSE", "ann"); err == nil {
		t.Fatal("the proposer approved a loosening")
	}
	s.must(s.approve("CREDIT-LOOSE", "bob"))
	le, le2 := inForce("LE"), inForce("LE2")
	if le[api.SettingAutoHoldOverdue].Value != api.AfterSixty || !le[api.SettingAutoHoldOverdue].Exception ||
		le[api.SettingAutoHoldOverLimit].Value != api.AutoDoNotHold || le2[api.SettingAutoHoldOverdue].Value != api.AfterFifteen {
		t.Fatalf("after the approval: LE %+v, LE2 %+v", le, le2)
	}
	// the database: a value the catalogue does not have; a loosening flagged as a tightening with its proposer's approval
	tx := func(stmts ...string) error {
		return s.within(t, func(ctx context.Context, e bentopg.Executor) error {
			for _, stmt := range stmts {
				var args []any
				if strings.Contains(stmt, "$1") {
					args = append(args, s.tenant)
				}
				if _, err := e.Exec(ctx, stmt, args...); err != nil {
					return err
				}
			}
			return nil
		})
	}
	for name, tc := range map[string]struct {
		stmts      []string
		constraint string
	}{
		"twenty days": {[]string{rawChange("R1", "ann", "now()", false), rawEntry("R1", 1, "TENANT", "", api.SettingAutoHoldOverdue, "AFTER_20_DAYS", "NULL")},
			"settings_entry_value_known"},
		"ninety days written as a tightening": {[]string{rawChange("R2", "eve", "now()", false),
			rawEntry("R2", 1, "LEGAL_ENTITY", "LE2", api.SettingAutoHoldOverdue, api.AfterNinety, "NULL")}, "settings_change_loosening_flag"},
		"a parameter on a credit setting": {[]string{rawChange("R3", "eve", "now()", false),
			rawEntry("R3", 1, "LEGAL_ENTITY", "LE2", api.SettingAutoHoldOverdue, api.AfterSevenDays, "100")}, "settings_entry_param"},
	} {
		if state, constraint := sqlState(tx(tc.stmts...)); state != "23514" || constraint != tc.constraint {
			t.Errorf("%s: %s %s, want %s", name, state, constraint, tc.constraint)
		}
	}
}
