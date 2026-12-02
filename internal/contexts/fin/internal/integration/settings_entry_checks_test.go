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

// fin/000027 (V2.121, the owner's decision of 2026-12-02): a change set's checks run again for every entry, and an
// entry comes before the change set's approval, so that SET CONSTRAINTS ... IMMEDIATE, which runs a deferred check
// before the entries are written, does not let a loosening be stored as a tightening its proposer approved alone.
func TestFinSettingsEntriesCannotEscapeTheChecks(t *testing.T) {
	s := newSettingsWorld(t)
	// the company's F2 strict: SUBMITTER_ONLY now loosens
	s.must(s.propose("STRICT", "ann", time.Time{}, api.FinSettingEntry{ScopeKind: "TENANT", Key: "fin.F2", Value: "SUBMITTER_AND_PREVIEWER"}))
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
	loosen := rawEntry("R1", 1, "TENANT", "", "fin.F2", "SUBMITTER_ONLY", "NULL")
	auto := rawApproval("R1", "ann", "proposed_at", nextVersion, "effective_at", true)
	for name, tc := range map[string]struct {
		stmts      []string
		constraint string
	}{
		"the flag checked early, the approval, then the loosening entry": {[]string{"SET CONSTRAINTS cargo_fin.settings_change_loosening_flag IMMEDIATE",
			rawChange("R1", "ann", "now()", false), auto, loosen}, "settings_entry_before_approval"},
		"the flag checked early, then the loosening entry": {[]string{"SET CONSTRAINTS cargo_fin.settings_change_loosening_flag IMMEDIATE",
			rawChange("R1", "ann", "now()", false), loosen}, "settings_change_loosening_flag"},
		"the numbering checked early, then a gap": {[]string{rawChange("R1", "ann", "now()", false),
			rawEntry("R1", 1, "TENANT", "", "fin.F2", "SUBMITTER_AND_PREVIEWER", "NULL"), "SET CONSTRAINTS cargo_fin.settings_change_entries IMMEDIATE",
			rawEntry("R1", 3, "LEGAL_ENTITY", "LE", "fin.F2", "SUBMITTER_AND_PREVIEWER", "NULL")}, "settings_change_entries"},
	} {
		if state, constraint := sqlState(tx(tc.stmts...)); state != "23514" || constraint != tc.constraint {
			t.Errorf("%s: %s %s, want %s", name, state, constraint, tc.constraint)
		}
	}
	// as FIN writes it: a tightening, its entry, then its automatic approval
	if err := tx(rawChange("OK1", "ann", "now()", false), rawEntry("OK1", 1, "LEGAL_ENTITY", "LE", "fin.F2", "SUBMITTER_AND_PREVIEWER", "NULL"),
		rawApproval("OK1", "ann", "proposed_at", nextVersion, "effective_at", true)); err != nil {
		t.Fatalf("a tightening written as FIN writes it: %v", err)
	}
}
