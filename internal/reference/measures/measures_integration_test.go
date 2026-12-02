//go:build integration

package measures

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/reference/api"
)

func open(t *testing.T, env string) *pgxpool.Pool {
	t.Helper()
	dsn := os.Getenv(env)
	if dsn == "" {
		if os.Getenv("CI") != "" {
			t.Fatalf("%s required in CI; skipping forbidden", env)
		}
		t.Skip("set " + env)
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// The rules in force of MEASURE-2026-12-S1 (ref/000006, V2.118): the constants AIR and FIN measured by until then, a
// rule by its code in any edition, and nothing for a mode with no rule.
func TestTheRulesInForceAreTheConstantsOfBefore(t *testing.T) {
	db, err := bentopg.NewDB(open(t, "IDP_CARGO_POSTGRES_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	d, err := New(db)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	air, err := d.RuleInForce(ctx, api.MeasureModeAir)
	if err != nil || air != (api.MeasureRule{Code: "AIR-VOLUMETRIC-6000-HALF-KG-V1", Mode: "AIR", Kind: api.MeasureAirChargeable, VolumeCM3: 6000, MassG: 1000,
		RoundingG: 500, Edition: "MEASURE-2026-12-S1"}) {
		t.Fatalf("AIR: %+v %v", air, err)
	}
	if g, ok := air.Grams(300_000, 2_400_000); !ok || g != 400_000 {
		t.Fatalf("300 kg and 2.4 m3 by air: %d %v", g, ok)
	}
	sea, err := d.RuleInForce(ctx, api.MeasureModeSeaLCL)
	if err != nil || sea.Code != "SEA-LCL-WM-1000-V1" || sea.Kind != api.MeasureFreightTonne {
		t.Fatalf("SEA_LCL: %+v %v", sea, err)
	}
	if q, ok := sea.Quantity(400_000, 2_000_000); !ok || q != 2000 {
		t.Fatalf("400 kg and 2 m3 by sea: %d %v", q, ok)
	}
	if r, err := d.Rule(ctx, "SEA-LCL-WM-1000-V1"); err != nil || r.Mode != "SEA_LCL" || r.Edition != "" {
		t.Fatalf("by code: %+v %v", r, err)
	}
	for _, mode := range []string{"ROAD", "", "air"} {
		if _, err := d.RuleInForce(ctx, mode); !errors.Is(err, api.ErrUnknownMeasure) {
			t.Errorf("mode %q: %v", mode, err)
		}
	}
	if _, err := d.Rule(ctx, "NO-SUCH-RULE"); !errors.Is(err, api.ErrUnknownMeasure) {
		t.Errorf("an unknown code: %v", err)
	}
}

// The rules of the measure reference data, as the migrator writes it (V2.118): a rule's kind is its mode's, a freight
// tonne's step is a kilogram, a rule in force is of its mode, one edition is current, and rules, editions and their
// assignments never change. Each write is rolled back.
func TestTheMeasureReferenceDataRules(t *testing.T) {
	pool := open(t, "IDP_CARGO_MIGRATOR_DSN")
	ctx := context.Background()
	rule := func(code, mode, kind string, rounding int) string {
		return `INSERT INTO cargo_ref.measure_rule VALUES ('` + code + `','` + mode + `','` + kind + `',6000,1000,` + itoa(rounding) + `,'x','x')`
	}
	for _, c := range []struct {
		name, sql, state, constraint string
	}{
		{"an air rule of the freight tonne", rule("X-1", "AIR", "FREIGHT_TONNE", 1000), "23514", "measure_rule_kind_of_mode"},
		{"a sea rule of the chargeable weight", rule("X-2", "SEA_LCL", "AIR_CHARGEABLE", 500), "23514", "measure_rule_kind_of_mode"},
		{"a freight tonne by half kilograms", rule("X-3", "SEA_LCL", "FREIGHT_TONNE", 500), "23514", "measure_rule_freight_tonne_step"},
		{"an air rule by 100 g", rule("X-4", "AIR", "AIR_CHARGEABLE", 100), "23514", "measure_rule_air_step"},
		{"a sea rule in force for air", `INSERT INTO cargo_ref.measure_edition (edition,source,published) VALUES ('X-ED','x',DATE '2026-12-02');
          INSERT INTO cargo_ref.measure_rule_in_force VALUES ('X-ED','AIR','SEA-LCL-WM-1000-V1')`, "23503", "measure_rule_in_force_code_mode_fkey"},
		{"two current editions", `INSERT INTO cargo_ref.measure_edition (edition,source,published,is_current) VALUES ('X-ED','x',DATE '2026-12-02',true)`, "23505",
			"measure_edition_one_current"},
		{"a rule changed", `UPDATE cargo_ref.measure_rule SET rounding_g = 1000 WHERE code = 'AIR-VOLUMETRIC-6000-HALF-KG-V1'`, "23001", ""},
		{"a rule removed", `DELETE FROM cargo_ref.measure_rule WHERE code = 'SEA-LCL-WM-1000-V1'`, "23001", ""},
		{"an assignment changed", `UPDATE cargo_ref.measure_rule_in_force SET code = code`, "23001", ""},
		{"an edition's source changed", `UPDATE cargo_ref.measure_edition SET source = 'x'`, "23001", ""},
	} {
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_, err = tx.Exec(ctx, c.sql)
		_ = tx.Rollback(ctx)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != c.state || (c.constraint != "" && pgErr.ConstraintName != c.constraint) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
	// the control: another edition made current in place of S1, with the same rules (rolled back)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `UPDATE cargo_ref.measure_edition SET is_current = false WHERE edition = 'MEASURE-2026-12-S1';
        INSERT INTO cargo_ref.measure_edition (edition,source,published,is_current) VALUES ('X-ED','x',DATE '2026-12-02',true);
        INSERT INTO cargo_ref.measure_rule_in_force VALUES ('X-ED','AIR','AIR-VOLUMETRIC-6000-HALF-KG-V1')`); err != nil {
		t.Fatalf("the control: %v", err)
	}
}

func itoa(n int) string {
	return string(rune('0'+n/1000%10)) + string(rune('0'+n/100%10)) + string(rune('0'+n/10%10)) + string(rune('0'+n%10))
}
