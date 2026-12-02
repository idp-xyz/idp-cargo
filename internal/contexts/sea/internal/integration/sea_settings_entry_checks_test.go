//go:build integration

package integration

import (
	"context"
	"strings"
	"testing"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
)

// sea/000015 (V2.121, the owner's decision of 2026-12-02): a change set's checks run again for every entry, and an
// entry comes before the change set's approval, so that SET CONSTRAINTS ... IMMEDIATE, which runs a deferred check
// before the entries are written, does not let a loosening be stored as a tightening its proposer approved alone.
func TestSeaSettingsEntriesCannotEscapeTheChecks(t *testing.T) {
	s := newSettingsWorld(t)
	s.must(s.propose("STRICT", "ann", time.Time{}, tenantEntry("SUPERVISOR_ONLY"))) // the company's S1 strict: WITH_REASON now loosens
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
	loosen := rawEntry("R1", 1, "TENANT", "", "sea.S1", "WITH_REASON")
	auto := rawApproval("R1", "ann", "proposed_at", nextVersion, "effective_at", true)
	for name, tc := range map[string]struct {
		stmts      []string
		constraint string
	}{
		"the flag checked early, the approval, then the loosening entry": {[]string{"SET CONSTRAINTS cargo_sea.settings_change_loosening_flag IMMEDIATE",
			rawChange("R1", "ann", "now()", false), auto, loosen}, "settings_entry_before_approval"},
		"the flag checked early, then the loosening entry": {[]string{"SET CONSTRAINTS cargo_sea.settings_change_loosening_flag IMMEDIATE",
			rawChange("R1", "ann", "now()", false), loosen}, "settings_change_loosening_flag"},
		"the numbering checked early, then a gap": {[]string{rawChange("R1", "ann", "now()", false), rawEntry("R1", 1, "TENANT", "", "sea.S1", "SUPERVISOR_ONLY"),
			"SET CONSTRAINTS cargo_sea.settings_change_entries IMMEDIATE", rawEntry("R1", 3, "LEGAL_ENTITY", "LE", "sea.S1", "SUPERVISOR_ONLY")}, "settings_change_entries"},
	} {
		if err := tx(tc.stmts...); sqlState(err) != "23514" || constraintOf(err) != tc.constraint {
			t.Errorf("%s: %v, want %s", name, err, tc.constraint)
		}
	}
	// as SEA writes it: a tightening, its entry, then its automatic approval
	if err := tx(rawChange("OK1", "ann", "now()", false), rawEntry("OK1", 1, "LEGAL_ENTITY", "LE", "sea.S1", "SUPERVISOR_ONLY"),
		rawApproval("OK1", "ann", "proposed_at", nextVersion, "effective_at", true)); err != nil {
		t.Fatalf("a tightening written as SEA writes it: %v", err)
	}
}
