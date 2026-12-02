//go:build integration

package integration

import (
	"context"
	"testing"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
)

// V2.118 on PostgreSQL: an apportionment line records the measure rule its CHARGEABLE quantities were measured by. FIN
// names the rule in force for the pool's mode (AIR-VOLUMETRIC-6000-HALF-KG-V1 in MEASURE-2026-12-S1); a line written
// past FIN naming none records that rule, and one naming a sea rule on an air pool, or a rule on a line of another
// method, is refused.
func TestAChargeableLineRecordsItsMeasureRuleOnPostgres(t *testing.T) {
	u := formerWorld(t)
	var named string
	if err := u.fixture.within(t, func(ctx context.Context, e bentopg.Executor) error {
		return e.QueryRow(ctx, `SELECT coalesce(measure_rule,'') FROM cargo_fin.pool_apportionment_line WHERE tenant_id=$1 AND pool_id='P-U' AND method='CHARGEABLE'
            ORDER BY apportionment_no DESC LIMIT 1`, u.tenant).Scan(&named)
	}); err != nil || named != "AIR-VOLUMETRIC-6000-HALF-KG-V1" {
		t.Fatalf("the rule FIN named: %q %v", named, err)
	}
	line := func(method, rule string) string {
		return `INSERT INTO cargo_fin.pool_apportionment_line (tenant_id,pool_id,apportionment_no,line_no,line_version,method,reason,amount_minor,local_minor,
            measure_rule) VALUES ($1,'P-U',3,1,1,'` + method + `',` + map[bool]string{true: "'by hand'", false: "NULL"}[method == "MANUAL"] + `,100000,100000,` + rule + `)`
	}
	for name, c := range map[string]struct{ sql, constraint string }{
		"a sea rule on an air pool": {rawJoin(rawBump, rawApportionment(3), line("CHARGEABLE", "'SEA-LCL-WM-1000-V1'")), "pool_apportionment_line_measure"},
		"a rule on a manual line":   {rawJoin(rawBump, rawApportionment(3), line("MANUAL", "'AIR-VOLUMETRIC-6000-HALF-KG-V1'")), "pool_apportionment_line_measure_method"},
	} {
		if state, constraint := sqlState(u.rawRun(c.sql)); state != "23514" || constraint != c.constraint {
			t.Errorf("%s: state %s, constraint %s", name, state, constraint)
		}
	}
	// past FIN, a CHARGEABLE line naming none records the rule in force (the statement fails later at commit for its
	// missing shares, so the rule is read inside the transaction)
	var recorded string
	if err := u.fixture.within(t, func(ctx context.Context, e bentopg.Executor) error {
		for _, sql := range []string{rawBump, rawApportionment(3), line("CHARGEABLE", "NULL")} {
			if _, err := e.Exec(ctx, sql, u.tenant); err != nil {
				return err
			}
		}
		return e.QueryRow(ctx, `SELECT measure_rule FROM cargo_fin.pool_apportionment_line WHERE tenant_id=$1 AND pool_id='P-U' AND apportionment_no=3`,
			u.tenant).Scan(&recorded)
	}); recorded != "AIR-VOLUMETRIC-6000-HALF-KG-V1" {
		t.Fatalf("a line naming none: %q %v", recorded, err)
	}
}
