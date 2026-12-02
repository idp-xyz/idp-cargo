package domain

import (
	"errors"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// pmcPlan is two sources' figures for a PMC on the main deck: the reference data's (unverified), the airline's
// verified data and the booking's limit (the owner's example of 2026-12-02: 2 PMC, 6,000 kg of cargo).
func pmcPlan() ULDPlan {
	return ULDPlan{Type: "PMC", Deck: DeckMain, Contour: "Q7", Edition: "EQUIPMENT-2026-12-S2", BookingID: "BK-1", CapacityVersion: 1, CapacityLine: 1,
		AirlinePartyID: "airline-mu", AirlineVersion: 2, Figures: []ULDFigure{
			{Source: ULDSourceReference, Figure: "MAX_GROSS_KG", Scope: "MAIN_DECK", Value: 6804, Reference: "CV", Verified: false},
			{Source: ULDSourceReference, Figure: "TARE_KG", Scope: "ANY", Value: 120, Reference: "CV"},
			{Source: ULDSourceAirline, Figure: "MAX_GROSS_KG", Scope: "MAIN_DECK", Value: 6804, Reference: "v2", Verified: true},
			{Source: ULDSourceBooking, Figure: "MAX_GROSS_KG", Scope: "MAIN_DECK", Value: 6800, Reference: "v1/line1", Verified: true, Basis: "主舱板位 B77F"},
			{Source: ULDSourceBooking, Figure: FigureMaxCargoKg, Scope: "MAIN_DECK", Value: 6680, Reference: "v1/line1", Verified: true}}}
}

func TestPlanULD(t *testing.T) {
	at := t0.Add(time.Hour)
	c := airConsol(t, "C-1")
	no, err := c.PlanULD(pmcPlan(), "ops-1", at)
	if err != nil || no != 1 {
		t.Fatalf("a PMC on an air consolidation: %d %v", no, err)
	}
	reference := ULDPlan{Type: "AKH", Edition: "EQUIPMENT-2026-12-S2"} // no figure the reference gives, no booking, deck to be confirmed
	if no, err = c.PlanULD(reference, "ops-1", at); err != nil || no != 2 {
		t.Fatalf("a ULD on no figure, its deck to be confirmed: %d %v", no, err)
	}
	u := c.State().LoadUnits[0]
	if u.Kind != UnitULD || u.ULD == nil || len(u.ULD.Figures) != 5 || u.Limits != (UnitLimits{}) {
		t.Fatalf("the unit: %+v", u)
	}
	if r, err := RestoreConsolidation(c.State()); err != nil || len(r.State().LoadUnits) != 2 {
		t.Fatalf("restore: %v", err)
	}
	chinese := pmcPlan()
	chinese.Figures[3].Basis = strings.Repeat("板", 200) // 600 bytes: the basis is counted in characters, as BOOK and the database count it
	if _, err = airConsol(t, "C-B").PlanULD(chinese, "ops-1", at); err != nil {
		t.Fatalf("a basis of 200 Chinese characters: %v", err)
	}
	if _, err = seaConsol(t, "C-S", KindSeaLCLOwn).PlanULD(pmcPlan(), "ops-1", at); !errors.Is(err, ErrLoadUnitKind) {
		t.Fatalf("a ULD on a sea consolidation: %v", err)
	}
	if _, err = airConsol(t, "C-2").PlanLoadUnit(UnitULD, unit22G1, "ops-1", at); !errors.Is(err, ErrLoadUnitKind) {
		t.Fatalf("a ULD planned as a container: %v", err)
	}
	change := func(f func(*ULDPlan)) ULDPlan { p := pmcPlan(); f(&p); return p }
	figure := func(i int, f func(*ULDFigure)) ULDPlan {
		return change(func(p *ULDPlan) { p.Figures = append([]ULDFigure(nil), p.Figures...); f(&p.Figures[i]) })
	}
	for name, p := range map[string]ULDPlan{
		"not a ULD type":                     change(func(p *ULDPlan) { p.Type = "22G1" }),
		"a type in lower case":               change(func(p *ULDPlan) { p.Type = "pmc" }),
		"another deck":                       change(func(p *ULDPlan) { p.Deck = "UPPER_DECK" }),
		"a contour in lower case":            change(func(p *ULDPlan) { p.Contour = "q7" }),
		"no edition":                         change(func(p *ULDPlan) { p.Edition = "" }),
		"a booking without its line":         change(func(p *ULDPlan) { p.CapacityLine = 0 }),
		"an airline without its version":     change(func(p *ULDPlan) { p.AirlineVersion = 0 }),
		"a figure its source does not give":  figure(2, func(f *ULDFigure) { f.Figure = "BASE_LENGTH_MM" }),
		"a booking's tare":                   figure(3, func(f *ULDFigure) { f.Figure = "TARE_KG"; f.Basis = "" }),
		"a figure of 0":                      figure(1, func(f *ULDFigure) { f.Value = 0 }),
		"a scope out of form":                figure(1, func(f *ULDFigure) { f.Scope = "DECK" }),
		"no reference":                       figure(0, func(f *ULDFigure) { f.Reference = "" }),
		"an airline figure not verified":     figure(2, func(f *ULDFigure) { f.Verified = false }),
		"a booking's gross limit, no basis":  figure(3, func(f *ULDFigure) { f.Basis = "" }),
		"a basis on a reference figure":      figure(0, func(f *ULDFigure) { f.Basis = "x" }),
		"the same figure twice":              change(func(p *ULDPlan) { p.Figures = append(p.Figures, p.Figures[0]) }),
		"an airline figure, no airline data": change(func(p *ULDPlan) { p.AirlinePartyID, p.AirlineVersion = "", 0 }),
		"a booking figure, no booking":       change(func(p *ULDPlan) { p.BookingID, p.CapacityVersion, p.CapacityLine = "", 0, 0 }),
		"a basis of 201 characters":          figure(3, func(f *ULDFigure) { f.Basis = strings.Repeat("板", 201) }),
		"a basis padded":                     figure(3, func(f *ULDFigure) { f.Basis = " B77F" }),
		"an airline's tare for a deck":       figure(2, func(f *ULDFigure) { f.Figure = "TARE_KG" }),
		"a booking's limit for a contour":    figure(4, func(f *ULDFigure) { f.Scope = "CONTOUR_Q7" }),
	} {
		if _, err := airConsol(t, "C-3").PlanULD(p, "ops-1", at); !errors.Is(err, ErrInvalidLoadUnit) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// A ULD has no envelope before its build-up: an air consolidation with ULDs planned closes without an overrun reason.
func TestAULDIsNoEnvelope(t *testing.T) {
	c := airConsol(t, "C-1")
	if _, err := c.PlanULD(pmcPlan(), "ops-1", t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	houses := []CargoScope{{Packs: 600, GrossWeight: kernel.Quantity{Unit: "KGM", Amount: 9000}}}
	if err := c.Close(houses, t0.Add(time.Hour), "", "ops", t0.Add(2*time.Hour)); err != nil {
		t.Fatalf("an air consolidation with a planned ULD closes: %v", err)
	}
}
