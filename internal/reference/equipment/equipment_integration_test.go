//go:build integration

package equipment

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

func directory(t *testing.T) (Directory, *pgxpool.Pool) {
	t.Helper()
	dsn := os.Getenv("IDP_CARGO_POSTGRES_DSN")
	if dsn == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("IDP_CARGO_POSTGRES_DSN required in CI; skipping forbidden")
		}
		t.Skip("set IDP_CARGO_POSTGRES_DSN to a PostgreSQL 16 application role")
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	db, err := bentopg.NewDB(pool)
	if err != nil {
		t.Fatal(err)
	}
	d, err := New(db)
	if err != nil {
		t.Fatal(err)
	}
	return d, pool
}

// Backlog PB8: S1's container size-types (migration ref/000004), carried unchanged into EQUIPMENT-2026-12-S2
// (ref/000005, V2.118) and the current edition EQUIPMENT-2026-12-S3 (ref/000007, V2.169), which adds reefers and open
// tops (验收标准_阶段9 四 2).
func TestResolveContainerTypesOfTheCurrentEdition(t *testing.T) {
	d, pool := directory(t)
	ctx := context.Background()
	for code, want := range map[string]api.ContainerType{
		"22G1": {Code: "22G1", TEUTenths: 10, MaxGrossKg: 30480, TareKg: 2250, CapacityCM3: 33200000, Edition: "EQUIPMENT-2026-12-S3"},
		"42G1": {Code: "42G1", TEUTenths: 20, MaxGrossKg: 30480, TareKg: 3750, CapacityCM3: 67700000, Edition: "EQUIPMENT-2026-12-S3"},
		"45G1": {Code: "45G1", TEUTenths: 20, MaxGrossKg: 30480, TareKg: 3900, CapacityCM3: 76300000, Edition: "EQUIPMENT-2026-12-S3"},
		"22R1": {Code: "22R1", TEUTenths: 10, MaxGrossKg: 30480, TareKg: 3010, CapacityCM3: 28600000, Edition: "EQUIPMENT-2026-12-S3"},
		"45R1": {Code: "45R1", TEUTenths: 20, MaxGrossKg: 34000, TareKg: 4740, CapacityCM3: 68000000, Edition: "EQUIPMENT-2026-12-S3"},
		"22U1": {Code: "22U1", TEUTenths: 10, MaxGrossKg: 30480, TareKg: 2350, CapacityCM3: 32500000, Edition: "EQUIPMENT-2026-12-S3"},
		"42U1": {Code: "42U1", TEUTenths: 20, MaxGrossKg: 30480, TareKg: 3850, CapacityCM3: 66400000, Edition: "EQUIPMENT-2026-12-S3"},
	} {
		got, err := d.ResolveContainerType(ctx, code)
		if err != nil || got.Description == "" {
			t.Fatalf("%s: %+v, %v", code, got, err)
		}
		got.Description = ""
		if got != want {
			t.Errorf("%s = %+v, want %+v", code, got, want)
		}
	}
	for _, code := range []string{"22P1", "L5G1", "40HC", "22g1", "", "22G1 "} {
		if got, err := d.ResolveContainerType(ctx, code); !errors.Is(err, api.ErrUnknownEquipment) {
			t.Errorf("%q = %+v, %v; want ErrUnknownEquipment", code, got, err)
		}
	}
	// The application reads the reference data and never writes it.
	_, err := pool.Exec(ctx, `UPDATE cargo_ref.container_size_type SET tare_kg = 1 WHERE code = '22G1'`)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || (pgErr.Code != "42501" && pgErr.Code != "23001") {
		t.Fatalf("rewriting an edition: %v", err)
	}
}

// The ULD types of EQUIPMENT-2026-12-S2 (V2.118), carried whole into S3 (V2.169): each figure with its scope, its source and whether it is verified,
// one source's own value; a type no source gives figures for (AKH) has none.
func TestResolveULDTypesOfTheCurrentEdition(t *testing.T) {
	d, _ := directory(t)
	ctx := context.Background()
	pmc, err := d.ResolveULDType(ctx, "PMC")
	if err != nil || pmc.Category != api.ULDPallet || pmc.Edition != "EQUIPMENT-2026-12-S3" || len(pmc.Sources) != 2 {
		t.Fatalf("PMC: %+v %v", pmc, err)
	}
	for _, c := range []struct {
		figure, scope, source string
		value                 int64
	}{{api.FigureTareKg, api.ScopeAny, "ABC", 120}, {api.FigureMaxGrossKg, api.ScopeMainDeck, "CV", 6804}, {api.FigureMaxGrossKg, api.ScopeLowerDeck, "CV", 5034},
		{api.FigureHeightMM, api.ScopeContour + "Q7", "ABC", 2997}, {api.FigureVolumeCM3, api.ScopeContour + "LD", "ABC", 11_500_000}} {
		f, ok := pmc.Figure(c.figure, c.scope)
		if !ok || f.Value != c.value || f.SourceID != c.source || f.Verification != api.Unverified {
			t.Errorf("PMC %s %s: %+v %v", c.figure, c.scope, f, ok)
		}
	}
	if _, ok := pmc.Figure(api.FigureTareAllowanceKg, api.ScopeAny); ok {
		t.Error("PMC has an IATA tare allowance no source gives")
	}
	akh, err := d.ResolveULDType(ctx, "AKH")
	if err != nil || akh.Category != api.ULDContainer || len(akh.Figures) != 0 || len(akh.Sources) != 0 {
		t.Fatalf("AKH: %+v %v", akh, err)
	}
	for _, code := range []string{"PMX", "pmc", "", "PM", "22G1"} {
		if got, err := d.ResolveULDType(ctx, code); !errors.Is(err, api.ErrUnknownEquipment) {
			t.Errorf("%q = %+v, %v; want ErrUnknownEquipment", code, got, err)
		}
	}
}

// The rules of the ULD reference data, as the migrator writes it (V2.118): a type's category is its code's first
// letter; a figure's scope fits the figure; a figure names a source of its edition; rows are never changed. Each write
// is rolled back.
func TestTheULDReferenceDataRules(t *testing.T) {
	dsn := os.Getenv("IDP_CARGO_MIGRATOR_DSN")
	if dsn == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("IDP_CARGO_MIGRATOR_DSN required in CI")
		}
		t.Skip("set IDP_CARGO_MIGRATOR_DSN")
	}
	ctx := context.Background()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	const e = "'EQUIPMENT-2026-12-S2'"
	for _, c := range []struct {
		name, sql, state, constraint string
	}{
		{"a pallet code as a container", `INSERT INTO cargo_ref.uld_type VALUES (` + e + `,'PZZ','CONTAINER','x')`, "23514", "uld_type_category_letter"},
		{"a container code as a pallet", `INSERT INTO cargo_ref.uld_type VALUES (` + e + `,'AZZ','PALLET','x')`, "23514", "uld_type_category_letter"},
		{"a tare per deck", `INSERT INTO cargo_ref.uld_figure VALUES (` + e + `,'PLA','TARE_KG','MAIN_DECK',1,'CV','UNVERIFIED',NULL)`, "23514", "uld_figure_scope"},
		{"a maximum gross per contour", `INSERT INTO cargo_ref.uld_figure VALUES (` + e + `,'PLA','MAX_GROSS_KG','CONTOUR_Q6',1,'CV','UNVERIFIED',NULL)`, "23514",
			"uld_figure_scope"},
		{"a figure with no source of its edition", `INSERT INTO cargo_ref.uld_figure VALUES (` + e + `,'PLA','HEIGHT_MM','ANY',1,'NOPE','UNVERIFIED',NULL)`, "23503",
			"uld_figure_edition_source_id_fkey"},
		{"a figure verified by no word", `INSERT INTO cargo_ref.uld_figure VALUES (` + e + `,'PLA','HEIGHT_MM','ANY',1,'CV','CHECKED',NULL)`, "23514",
			"uld_figure_verification_check"},
		{"a figure changed", `UPDATE cargo_ref.uld_figure SET value = 1 WHERE edition = ` + e + ` AND code = 'PMC' AND figure = 'TARE_KG'`, "23001", ""},
		{"a figure removed", `DELETE FROM cargo_ref.uld_figure WHERE edition = ` + e + ` AND code = 'PMC'`, "23001", ""},
		{"a source changed", `UPDATE cargo_ref.reference_source SET title = 'x' WHERE edition = ` + e, "23001", ""},
		{"a type removed", `DELETE FROM cargo_ref.uld_type WHERE edition = ` + e + ` AND code = 'AKH'`, "23001", ""},
		{"a container size-type changed (refused as 42703 before V2.118)", `UPDATE cargo_ref.container_size_type SET tare_kg = 1 WHERE code = '22G1'`, "23001", ""},
		{"an edition's source changed", `UPDATE cargo_ref.equipment_edition SET source = 'x' WHERE edition = ` + e, "23001", ""},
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
	// the control: a figure of a source of its edition, fitting its scope, is taken (and rolled back)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `INSERT INTO cargo_ref.uld_figure VALUES (`+e+`,'PLA','HEIGHT_MM','CONTOUR_Q6',2438,'CV','UNVERIFIED',NULL)`); err != nil {
		t.Fatalf("the control: %v", err)
	}
}
