//go:build integration

package integration

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	phymodule "go.idp.xyz/idp-cargo/internal/contexts/phy"
	"go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// uldStub answers a ULD's limits as the composition root would, from the reference data's rows of the current edition
// (read by SQL: the test may not use the reference data's implementation) and, when booked, the booking's and the
// airline's figures of the owner's example.
type uldStub struct {
	f      *fixture
	t      *testing.T
	booked bool
	// allowanceKg is the booking's whole cargo allowance when booked (V2.122), 0 for none stated; bookings is how many
	// bookings the consolidation has in force (1 when 0)
	allowanceKg int64
	bookings    int
}

// ResolveBookingAllowance answers the booking BK-1 in force when the ULD was booked, with its allowance.
func (s uldStub) ResolveBookingAllowance(_ context.Context, q api.ResolveBookingAllowance) (api.BookingAllowance, error) {
	if !s.booked || q.BookingID != "BK-1" {
		return api.BookingAllowance{}, nil
	}
	out := api.BookingAllowance{InForce: true, Bookings: max(s.bookings, 1)}
	if s.allowanceKg > 0 {
		out.Allowance = []kernel.Quantity{{Unit: "KGM", Amount: s.allowanceKg}}
	}
	return out, nil
}

func (s uldStub) ResolveULDLimits(ctx context.Context, q api.ResolveULDLimits) (api.PlannedULD, error) {
	out := api.PlannedULD{Deck: q.Deck, Contour: q.Contour, Figures: []api.ULDFigure{}}
	known := false
	err := s.f.within(s.t, func(ctx context.Context, e bentopg.Executor) error {
		if err := e.QueryRow(ctx, `SELECT t.edition, true FROM cargo_ref.uld_type t JOIN cargo_ref.equipment_edition x ON x.edition=t.edition AND x.is_current
            WHERE t.code=$1`, q.ULDType).Scan(&out.Edition, &known); err != nil {
			return nil // unknown
		}
		rows, err := e.Query(ctx, `SELECT figure, scope, value, source_id, verification = 'VERIFIED' FROM cargo_ref.uld_figure WHERE edition=$1 AND code=$2`,
			out.Edition, q.ULDType)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			f := api.ULDFigure{Source: "REFERENCE"}
			if err = rows.Scan(&f.Figure, &f.Scope, &f.Value, &f.Reference, &f.Verified); err != nil {
				return err
			}
			out.Figures = append(out.Figures, f)
		}
		return rows.Err()
	})
	if err != nil {
		return api.PlannedULD{}, err
	}
	if !known {
		return api.PlannedULD{}, errors.Join(api.ErrRejected, errors.New("an unknown ULD type"))
	}
	if s.booked {
		out.BookingID, out.CapacityVersion, out.CapacityLine, out.AirlinePartyID, out.AirlineVersion = "BK-1", 1, 1, "airline-mu", 2
		if out.Deck == "" {
			out.Deck = "MAIN_DECK"
		}
		out.Figures = append(out.Figures,
			api.ULDFigure{Source: "AIRLINE", Figure: "MAX_GROSS_KG", Scope: "MAIN_DECK", Value: 6804, Reference: "v2", Verified: true},
			api.ULDFigure{Source: "BOOKING", Figure: "MAX_GROSS_KG", Scope: "MAIN_DECK", Value: 6800, Reference: "v1/line1", Verified: true, Basis: "主舱板位 B77F"},
			api.ULDFigure{Source: "BOOKING", Figure: "MAX_CARGO_KG", Scope: "MAIN_DECK", Value: 6680, Reference: "v1/line1", Verified: true})
	}
	return out, nil
}

func (f *fixture) uldModule(t *testing.T, booked bool) *phymodule.Module {
	t.Helper()
	m, err := phymodule.New(f.db, f.ful, policy{}, phymodule.WithLocations(locationStub{}), phymodule.WithEquipment(equipmentStub{}),
		phymodule.WithULDLimits(uldStub{f: f, t: t, booked: booked}))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// TestULDsOnPostgres plans a booked PMC and an unbooked AKE on an air consolidation, reads them back with each figure's
// source, closes the consolidation with no envelope to exceed, and refuses an unknown type and a ULD on a sea
// consolidation.
func TestULDsOnPostgres(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.create(t, "C-1")
	booked, unbooked := f.uldModule(t, true), f.uldModule(t, false)
	plan := func(m *phymodule.Module, command, uld, deck string, expected int64) (api.Receipt, error) {
		return m.PlanLoadUnit(ctx, api.PlanLoadUnit{CommandID: command, TenantID: f.tenant, ActorID: "ops-1", ConsolidationID: "C-1", ExpectedRevision: expected,
			Kind: api.LoadUnitULD, TypeCode: uld, Deck: deck, OccurredAt: f.at.Add(time.Hour)})
	}
	if r, err := plan(booked, "plan-pmc", "PMC", "", 1); err != nil || r.ItemNo != 1 {
		t.Fatalf("a booked PMC: %+v %v", r, err)
	}
	if r, err := plan(unbooked, "plan-ake", "AKE", "LOWER_DECK", 2); err != nil || r.ItemNo != 2 {
		t.Fatalf("an AKE on the reference data alone: %+v %v", r, err)
	}
	if _, err := plan(unbooked, "plan-xyz", "XYZ", "", 3); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("an unknown type: %v", err)
	}
	c := f.consolidation(t, "C-1")
	if len(c.LoadUnits) != 2 {
		t.Fatalf("units: %+v", c.LoadUnits)
	}
	pmc, ake := c.LoadUnits[0], c.LoadUnits[1]
	sources := map[string]int{}
	for _, x := range pmc.ULD.Figures {
		sources[x.Source]++
	}
	if pmc.Kind != "ULD" || pmc.TypeCode != "PMC" || pmc.ULD.Deck != "MAIN_DECK" || pmc.ULD.BookingID != "BK-1" || pmc.ULD.AirlineVersion != 2 ||
		sources["REFERENCE"] == 0 || sources["AIRLINE"] != 1 || sources["BOOKING"] != 2 || pmc.MaxGrossKg != 0 || pmc.EquipmentEdition != "" {
		t.Fatalf("the PMC: %+v %+v", pmc, pmc.ULD)
	}
	if ake.ULD.Deck != "LOWER_DECK" || ake.ULD.BookingID != "" || ake.ULD.AirlinePartyID != "" {
		t.Fatalf("the AKE: %+v", ake.ULD)
	}
	for _, x := range pmc.ULD.Figures {
		if x.Source == "BOOKING" && x.Figure == "MAX_GROSS_KG" && x.Basis != "主舱板位 B77F" {
			t.Fatalf("the booking's basis: %+v", x)
		}
	}
	// the air consolidation closes without an overrun reason: its ULDs are no envelope before their build-up
	if _, err := f.module.AttachHouse(ctx, f.attach("attach-1", "C-1", "SH-1", 0)); err != nil {
		t.Fatal(err)
	}
	f.ful.allocate("SH-1", "C-1")
	if _, err := f.module.CloseConsolidation(ctx, f.closeCmd("close", "C-1", 3)); err != nil {
		t.Fatalf("close: %v", err)
	}
	if _, err := booked.CreateConsolidation(ctx, api.CreateConsolidation{CommandID: "create-S", TenantID: f.tenant, ActorID: "ops-1", ConsolidationID: "C-S",
		Mode: api.ModeSea, Kind: api.KindSeaLCLOwn, OperatingLegalEntityID: "LE", Origin: unlocode("CNSHG"), Destination: unlocode("DEHAM"),
		PlannedDeparture: f.at.Add(72 * time.Hour), HouseCutOff: f.at.Add(48 * time.Hour), OccurredAt: f.at}); err != nil {
		t.Fatal(err)
	}
	if _, err := booked.PlanLoadUnit(ctx, api.PlanLoadUnit{CommandID: "plan-sea", TenantID: f.tenant, ActorID: "ops-1", ConsolidationID: "C-S",
		ExpectedRevision: 1, Kind: api.LoadUnitULD, TypeCode: "PMC", OccurredAt: f.at.Add(time.Hour)}); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("a ULD on a sea consolidation: %v", err)
	}
}

// TestULDDatabaseRules writes ULD rows past PHY on the application role, each refused by its constraint.
func TestULDDatabaseRules(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.create(t, "C-1")
	if _, err := f.uldModule(t, true).PlanLoadUnit(ctx, api.PlanLoadUnit{CommandID: "plan-pmc", TenantID: f.tenant, ActorID: "ops-1", ConsolidationID: "C-1",
		ExpectedRevision: 1, Kind: api.LoadUnitULD, TypeCode: "PMC", OccurredAt: f.at.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.module.CreateConsolidation(ctx, api.CreateConsolidation{CommandID: "create-S", TenantID: f.tenant, ActorID: "ops-1", ConsolidationID: "C-S",
		Mode: api.ModeSea, Kind: api.KindSeaLCLOwn, OperatingLegalEntityID: "LE", Origin: unlocode("CNSHG"), Destination: unlocode("DEHAM"),
		PlannedDeparture: f.at.Add(72 * time.Hour), HouseCutOff: f.at.Add(48 * time.Hour), OccurredAt: f.at}); err != nil {
		t.Fatal(err)
	}
	run := func(stmts ...string) error {
		return f.within(t, func(ctx context.Context, e bentopg.Executor) error {
			for _, s := range stmts {
				var args []any
				if strings.Contains(s, "$1") {
					args = append(args, f.tenant)
				}
				if _, err := e.Exec(ctx, s, args...); err != nil {
					return err
				}
			}
			return nil
		})
	}
	refused := func(err error) string {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			return strings.TrimSpace(pgErr.Code + " " + pgErr.ConstraintName)
		}
		return ""
	}
	uld := func(consolidation string, no int, typ, extra string) string {
		return `INSERT INTO cargo_phy.planned_load_unit (tenant_id,consolidation_id,unit_no,kind,type_code,uld_edition,status,planned_by,planned_at,planned_entered_at` +
			strings.Split(extra, "|")[0] + `) VALUES ($1,'` + consolidation + `',` + string(rune('0'+no)) + `,'ULD','` + typ + `','` + equipmentCurrent +
			`','PLANNED','ops-1',now(),now()` + strings.Split(extra+"|", "|")[1] + `)`
	}
	figure := func(unit int, source, name, scope, value, reference string, verified bool, basis string) string {
		v := "false"
		if verified {
			v = "true"
		}
		return `INSERT INTO cargo_phy.planned_load_unit_figure (tenant_id,consolidation_id,unit_no,source,figure,scope,value,reference,verified,basis)
          VALUES ($1,'C-1',` + string(rune('0'+unit)) + `,'` + source + `','` + name + `','` + scope + `',` + value + `,'` + reference + `',` + v + `,` + basis + `)`
	}
	for name, tc := range map[string]struct {
		stmts []string
		want  string
	}{
		"a ULD on a sea consolidation":     {[]string{uld("C-S", 1, "AKH", "")}, "23514 planned_load_unit_follows"},
		"a type the edition does not have": {[]string{uld("C-1", 2, "PZZ", "")}, "23503 planned_load_unit_uld_type"},
		"a ULD with a container's tare":    {[]string{uld("C-1", 2, "AKH", ",tare_kg|,100")}, "23514 planned_load_unit_shape"},
		"another deck":                     {[]string{uld("C-1", 2, "AKH", ",deck|,'UPPER'")}, "23514 planned_load_unit_shape"},
		"a booking without its line":       {[]string{uld("C-1", 2, "AKH", ",booking_id,capacity_version|,'BK-1',1")}, "23514 planned_load_unit_shape"},
		"an airline without its version":   {[]string{uld("C-1", 2, "AKH", ",airline_party_id|,'airline-mu'")}, "23514 planned_load_unit_shape"},
		"a container with a deck": {[]string{`INSERT INTO cargo_phy.planned_load_unit (tenant_id,consolidation_id,unit_no,kind,type_code,equipment_edition,teu_tenths,
            max_gross_kg,tare_kg,capacity_cm3,deck,status,planned_by,planned_at,planned_entered_at) SELECT $1,'C-S',1,'CONTAINER',code,edition,(teu*10)::int,
            max_gross_kg,tare_kg,capacity_cm3,'MAIN_DECK','PLANNED','ops-1',now(),now() FROM cargo_ref.container_size_type WHERE edition='` + equipmentCurrent + `' AND code='22G1'`},
			"23514 planned_load_unit_shape"},
		"a reference figure not the reference's": {[]string{uld("C-1", 2, "PMC", ""), `INSERT INTO cargo_phy.planned_load_unit_figure
            (tenant_id,consolidation_id,unit_no,source,figure,scope,value,reference,verified)
            SELECT $1,'C-1',2,'REFERENCE',figure,scope,value+1,source_id,verification='VERIFIED' FROM cargo_ref.uld_figure WHERE edition='` + equipmentCurrent + `' AND code='PMC'`},
			"23514 planned_load_unit_figure_source"},
		"a ULD without its reference figures": {[]string{uld("C-1", 2, "PMC", "")}, "23514 planned_uld_reference_figures"},
		"an airline figure, no airline data": {[]string{uld("C-1", 2, "AKH", ""), figure(2, "AIRLINE", "MAX_GROSS_KG", "ANY", "6000", "v1", true, "NULL")},
			"23514 planned_load_unit_figure_source"},
		"a figure added to a unit later": {[]string{figure(1, "AIRLINE", "TARE_KG", "ANY", "120", "v2", true, "NULL")}, "23514 planned_load_unit_figure_source"},
		// a figure follows its unit's planning, never its removal (the review of V2.121), in either order
		"a figure after the unit's removal": {[]string{`UPDATE cargo_phy.planned_load_unit SET status='REMOVED',remove_reason='r',removed_by='ops-1',removed_at=now(),
            remove_entered_at=now() WHERE tenant_id=$1 AND consolidation_id='C-1' AND unit_no=1`, figure(1, "AIRLINE", "TARE_KG", "ANY", "120", "v2", true, "NULL")},
			"23514 planned_load_unit_figure_source"},
		"a figure before the unit's removal": {[]string{figure(1, "AIRLINE", "TARE_KG", "ANY", "120", "v2", true, "NULL"), `UPDATE cargo_phy.planned_load_unit
            SET status='REMOVED',remove_reason='r',removed_by='ops-1',removed_at=now(),remove_entered_at=now() WHERE tenant_id=$1 AND consolidation_id='C-1' AND unit_no=1`},
			"23514 planned_load_unit_figure_source"},
		"an airline's tare for a deck": {[]string{uld("C-1", 2, "AKH", ",airline_party_id,airline_version|,'airline-mu',1"),
			figure(2, "AIRLINE", "TARE_KG", "MAIN_DECK", "120", "v1", true, "NULL")}, "23514 planned_load_unit_figure_scope"},
		"a booking's limit for a contour": {[]string{uld("C-1", 2, "AKH", ",booking_id,capacity_version,capacity_line|,'BK-1',1,1"),
			figure(2, "BOOKING", "MAX_CARGO_KG", "CONTOUR_Q7", "100", "v1/line1", true, "NULL")}, "23514 planned_load_unit_figure_scope"},
		"65 figures, the count at commit run early": {[]string{uld("C-1", 2, "AKH", ",airline_party_id,airline_version|,'airline-mu',1"),
			"SET CONSTRAINTS cargo_phy.planned_uld_reference_figures IMMEDIATE", `INSERT INTO cargo_phy.planned_load_unit_figure
            (tenant_id,consolidation_id,unit_no,source,figure,scope,value,reference,verified) SELECT $1,'C-1',2,'AIRLINE','HEIGHT_MM','CONTOUR_C'||n,100,'v1',true
            FROM generate_series(1,65) n`}, "23514 planned_uld_figures_count"},
		"65 figures": {[]string{uld("C-1", 2, "AKH", ",airline_party_id,airline_version|,'airline-mu',1"), `INSERT INTO cargo_phy.planned_load_unit_figure
            (tenant_id,consolidation_id,unit_no,source,figure,scope,value,reference,verified) SELECT $1,'C-1',2,'AIRLINE','HEIGHT_MM','CONTOUR_C'||n,100,'v1',true
            FROM generate_series(1,65) n`}, "23514 planned_uld_figures_count"},
		"a booking's tare":                      {[]string{uld("C-1", 2, "AKH", ",airline_party_id,airline_version,booking_id,capacity_version,capacity_line|,'airline-mu',1,'BK-1',1,1"), figure(2, "BOOKING", "TARE_KG", "ANY", "120", "v1", true, "NULL")}, "23514 planned_load_unit_figure_name"},
		"an airline figure not verified":        {[]string{uld("C-1", 2, "AKH", ",airline_party_id,airline_version,booking_id,capacity_version,capacity_line|,'airline-mu',1,'BK-1',1,1"), figure(2, "AIRLINE", "TARE_KG", "ANY", "120", "v1", false, "NULL")}, "23514 planned_load_unit_figure_name"},
		"a booking's gross limit without basis": {[]string{uld("C-1", 2, "AKH", ",airline_party_id,airline_version,booking_id,capacity_version,capacity_line|,'airline-mu',1,'BK-1',1,1"), figure(2, "BOOKING", "MAX_GROSS_KG", "ANY", "6000", "v1", true, "NULL")}, "23514 planned_load_unit_figure_basis"},
		"a figure of 0":                         {[]string{uld("C-1", 2, "AKH", ",airline_party_id,airline_version,booking_id,capacity_version,capacity_line|,'airline-mu',1,'BK-1',1,1"), figure(2, "AIRLINE", "TARE_KG", "ANY", "0", "v1", true, "NULL")}, "23514 planned_load_unit_figure_value_check"},
		"a figure changed":                      {[]string{`UPDATE cargo_phy.planned_load_unit_figure SET value=value+1 WHERE tenant_id=$1`}, "42501|23001"},
		"a figure deleted":                      {[]string{`DELETE FROM cargo_phy.planned_load_unit_figure WHERE tenant_id=$1`}, "42501|23001"},
		"another tenant's figure": {[]string{`INSERT INTO cargo_phy.planned_load_unit_figure (tenant_id,consolidation_id,unit_no,source,figure,scope,value,reference,verified)
          VALUES ($1 || '-x','C-1',1,'AIRLINE','TARE_KG','ANY',1,'v2',true)`}, "42501|23503|23514"},
	} {
		got := refused(run(tc.stmts...))
		ok := false
		for _, w := range strings.Split(tc.want, "|") {
			ok = ok || got == w || !strings.Contains(w, " ") && strings.HasPrefix(got, w)
		}
		if !ok {
			t.Errorf("%s: refused as %q, want %q", name, got, tc.want)
		}
	}
	// written as PHY writes it: an AKH (no reference figure) with an airline's figure and a booking's limit whose basis is
	// 70 Chinese characters (210 bytes)
	if err := run(uld("C-1", 2, "AKH", ",airline_party_id,airline_version,booking_id,capacity_version,capacity_line|,'airline-mu',1,'BK-1',1,1"),
		figure(2, "AIRLINE", "MAX_GROSS_KG", "LOWER_DECK", "1588", "v1", true, "NULL"),
		figure(2, "BOOKING", "MAX_GROSS_KG", "ANY", "1500", "v1/line1", true, "'"+strings.Repeat("板", 70)+"'")); err != nil {
		t.Fatalf("a ULD written as PHY writes it: %v", err)
	}
}
