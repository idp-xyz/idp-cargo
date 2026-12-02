package api

import "context"

// ULD categories (the IATA type code's first letter: A, D and R containers; P and F pallets).
const (
	ULDContainer = "CONTAINER"
	ULDPallet    = "PALLET"
)

// The figures of a ULD type, and their scopes (V2.118; the owner's decisions of 2026-12-02 in
// 验收标准_阶段5_打板与ULD.md). Lengths are in millimetres, weights in kilograms, volumes in cubic centimetres.
const (
	FigureBaseLengthMM    = "BASE_LENGTH_MM"
	FigureBaseWidthMM     = "BASE_WIDTH_MM"
	FigureHeightMM        = "HEIGHT_MM"
	FigureTareKg          = "TARE_KG"
	FigureMaxGrossKg      = "MAX_GROSS_KG"
	FigureVolumeCM3       = "VOLUME_CM3"
	FigureTareAllowanceKg = "TARE_ALLOWANCE_KG"

	ScopeAny       = "ANY"
	ScopeMainDeck  = "MAIN_DECK"
	ScopeLowerDeck = "LOWER_DECK"
	ScopeContour   = "CONTOUR_" // followed by the contour's code, such as CONTOUR_Q6

	Unverified = "UNVERIFIED"
	Verified   = "VERIFIED"
)

// ULDType is an IATA ULD type of the current equipment edition with each figure a source gives for it. A figure is
// that source's own value, never an industry-wide one, and a figure no source gives is absent: a ULD is planned on
// these figures, its build-up completed on its own marked maximum gross or the tenant's verified airline data.
type ULDType struct {
	Code        string
	Category    string
	Description string
	Edition     string
	Figures     []ULDFigure
	Sources     []ReferenceSource
}

// ULDFigure is one figure of a type, for a scope, from a source, verified or not.
type ULDFigure struct {
	Figure       string
	Scope        string
	Value        int64
	SourceID     string
	Verification string
	Note         string
}

// ReferenceSource is where figures of an edition are taken from.
type ReferenceSource struct {
	SourceID  string
	Kind      string // AIRLINE_SPECIFICATION, EQUIPMENT_DOCUMENT or IATA_DOCUMENT
	Publisher string
	Title     string
	URL       string
	Accessed  string // a date, YYYY-MM-DD
	Note      string
}

// Figure answers a type's figure for a scope, if a source gives it.
func (t ULDType) Figure(figure, scope string) (ULDFigure, bool) {
	for _, f := range t.Figures {
		if f.Figure == figure && f.Scope == scope {
			return f, true
		}
	}
	return ULDFigure{}, false
}

// ULDTypes resolves IATA ULD type codes against the current equipment edition.
type ULDTypes interface {
	ResolveULDType(ctx context.Context, code string) (ULDType, error)
}
