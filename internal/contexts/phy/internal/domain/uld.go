package domain

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// ULD load units (V2.121, stage 5; the owner's decisions of 2026-12-02 in 验收标准_阶段5_打板与ULD.md): an air
// consolidation plans the ULDs its cargo is to be built up on. Planning freezes the limits then known, each with its
// source: the reference data's figures of the type (an airline's own published page, UNVERIFIED or VERIFIED), the
// tenant's verified airline data (ORG) and the booking's per-ULD limits (BOOK). A plan may use reference values; the
// build-up's completion (a later version) needs a verified or marked maximum gross. The deck may be left to the airline
// ("板位待航司确认"). Which limit applies is decided at completion: the lowest of the total-gross limits that apply to the
// ULD's deck; the tare takes no part in it.
const UnitULD LoadUnitKind = "ULD"

// The sources of a ULD's figures.
const (
	ULDSourceReference = "REFERENCE"
	ULDSourceAirline   = "AIRLINE"
	ULDSourceBooking   = "BOOKING"

	DeckMain  = "MAIN_DECK"
	DeckLower = "LOWER_DECK"

	// FigureMaxCargoKg is the booking's per-ULD cargo-weight limit; the other figures are the reference data's names.
	FigureMaxCargoKg = "MAX_CARGO_KG"
)

var (
	uldTypeCode   = regexp.MustCompile(`^[ADRPF][A-Z]{2}$`)
	uldContour    = regexp.MustCompile(`^[A-Z0-9]{1,8}$`)
	uldScope      = regexp.MustCompile(`^(ANY|MAIN_DECK|LOWER_DECK|CONTOUR_[A-Z0-9]{1,8})$`)
	uldReference  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,199}$`)
	uldFigureName = map[string]map[string]bool{
		ULDSourceReference: {"BASE_LENGTH_MM": true, "BASE_WIDTH_MM": true, "HEIGHT_MM": true, "TARE_KG": true, "MAX_GROSS_KG": true, "VOLUME_CM3": true,
			"TARE_ALLOWANCE_KG": true},
		ULDSourceAirline: {"MAX_GROSS_KG": true, "TARE_KG": true, "VOLUME_CM3": true, "HEIGHT_MM": true},
		ULDSourceBooking: {"MAX_GROSS_KG": true, FigureMaxCargoKg: true},
	}
)

// ULDFigure is one figure of a ULD, for a scope, from a source: Reference names it (the reference source's id, the
// airline's data and version, the booking's capacity line), Verified says whether the source is verified (a reference
// figure may not be; the tenant's airline data and a booking's limits are), and Basis is what a booking's total-gross
// limit is (a position, an aircraft).
type ULDFigure struct {
	Source    string
	Figure    string
	Scope     string
	Value     int64
	Reference string
	Verified  bool
	Basis     string
}

// ULDPlan is what a ULD unit is planned with: its IATA type, the deck and contour asked for ("": to be confirmed), the
// equipment edition of the reference figures, the booking's capacity line and the airline's data version it was planned
// against (empty and 0 when none), and the figures frozen.
type ULDPlan struct {
	Type            string
	Deck            string
	Contour         string
	Edition         string
	BookingID       string
	CapacityVersion int
	CapacityLine    int
	AirlinePartyID  string
	AirlineVersion  int
	Figures         []ULDFigure
}

func (p ULDPlan) valid() error {
	switch {
	case !uldTypeCode.MatchString(p.Type):
		return fmt.Errorf("%w: ULD type %q (an IATA code: A, D, R containers; P, F pallets)", ErrInvalidLoadUnit, p.Type)
	case p.Deck != "" && p.Deck != DeckMain && p.Deck != DeckLower:
		return fmt.Errorf("%w: deck %q (MAIN_DECK, LOWER_DECK, or none: to be confirmed by the airline)", ErrInvalidLoadUnit, p.Deck)
	case p.Contour != "" && !uldContour.MatchString(p.Contour):
		return fmt.Errorf("%w: contour %q (1 to 8 capitals and digits)", ErrInvalidLoadUnit, p.Contour)
	case !identifier(p.Edition):
		return fmt.Errorf("%w: the reference edition", ErrInvalidLoadUnit)
	case (p.BookingID == "") != (p.CapacityVersion == 0) || (p.BookingID == "") != (p.CapacityLine == 0) || p.CapacityVersion < 0 || p.CapacityLine < 0:
		return fmt.Errorf("%w: a booking's capacity line is named whole or not at all", ErrInvalidLoadUnit)
	case (p.AirlinePartyID == "") != (p.AirlineVersion == 0) || p.AirlineVersion < 0:
		return fmt.Errorf("%w: an airline's data is named with its version or not at all", ErrInvalidLoadUnit)
	case len(p.Figures) > 64:
		return fmt.Errorf("%w: at most 64 figures", ErrInvalidLoadUnit)
	}
	seen := map[[3]string]bool{}
	for _, f := range p.Figures {
		key := [3]string{f.Source, f.Figure, f.Scope}
		switch {
		case !uldFigureName[f.Source][f.Figure] || !uldScope.MatchString(f.Scope) || f.Value <= 0 || seen[key] || !uldReference.MatchString(f.Reference):
			return fmt.Errorf("%w: figure %s %s %s of %d", ErrInvalidLoadUnit, f.Source, f.Figure, f.Scope, f.Value)
		case f.Source == ULDSourceAirline && (p.AirlinePartyID == "" || !f.Verified),
			f.Source == ULDSourceBooking && (p.BookingID == "" || !f.Verified),
			!scopeFits(f.Figure, f.Scope),
			(f.Basis != "") != (f.Source == ULDSourceBooking && f.Figure == "MAX_GROSS_KG") || utf8.RuneCountInString(f.Basis) > 200 ||
				f.Basis != strings.TrimSpace(f.Basis):
			return fmt.Errorf("%w: figure %s %s %s and its source", ErrInvalidLoadUnit, f.Source, f.Figure, f.Scope)
		}
		seen[key] = true
	}
	return nil
}

// scopeFits says whether a figure is given for a scope it can have: a base or a tare for the type, a total-gross or
// cargo limit for the type or a deck, a height or volume for the type or a contour (the reference data's rule, and ORG's).
func scopeFits(figure, scope string) bool {
	switch figure {
	case "BASE_LENGTH_MM", "BASE_WIDTH_MM", "TARE_KG", "TARE_ALLOWANCE_KG":
		return scope == "ANY"
	case "MAX_GROSS_KG", FigureMaxCargoKg:
		return scope == "ANY" || scope == DeckMain || scope == DeckLower
	}
	return scope == "ANY" || strings.HasPrefix(scope, "CONTOUR_")
}

// PlanULD plans a ULD load unit of an air consolidation that is OPEN or CLOSED, with the limits frozen from its sources.
// It answers the unit's number.
func (c *Consolidation) PlanULD(plan ULDPlan, by string, at time.Time) (int, error) {
	if s := c.Current().State; s != StateOpen && s != StateClosed {
		return 0, ErrInvalidTransition
	}
	if c.state.Kind != KindAirConsol {
		return 0, fmt.Errorf("%w: a %s consolidation plans no ULD; ULDs are planned on AIR_CONSOL", ErrLoadUnitKind, c.state.Kind)
	}
	if err := plan.valid(); err != nil {
		return 0, err
	}
	if err := c.changeable(by, at); err != nil {
		return 0, err
	}
	plan.Figures = append([]ULDFigure(nil), plan.Figures...)
	u := PlannedLoadUnit{No: len(c.state.LoadUnits) + 1, Kind: UnitULD, ULD: &plan, Status: UnitPlanned, PlannedBy: by, PlannedAt: at.UTC()}
	c.state.LoadUnits = append(c.state.LoadUnits, u)
	c.unitEvent(eventLoadUnitPlanned, u.No, at)
	return u.No, nil
}
