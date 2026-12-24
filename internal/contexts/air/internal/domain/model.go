// Package domain is the model of AIR (Air Freight) V0.1 to V0.3: the air movement of an air consolidation, which holds
// the MAWB number and flights the airline confirmed in the consolidation's booking (decision N1-PHY OD-7), and
// the house air waybill entries of its houses, each with the HAWB number the operating legal entity's series
// gave it (decision N1-HAWB). Houses are FUL shipments that FUL reports attached to the consolidation (OD-2).
// Quantities are FUL's planned ones until FUL relays PHY's measures (V0.2: received, then tendered). V0.3
// finalizes the movement's facts for DOC as numbered versions (AirDocFacts v1); documents are DOC's. It depends
// on the standard library and the kernel only.
package domain

import (
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

type TenantID string
type MovementID string

var (
	ErrInvalidMovement   = errors.New("air: AIR_INVALID_MOVEMENT: invalid air movement")
	ErrInvalidBooking    = errors.New("air: AIR_BOOKING_UNFIT: the booking cannot carry the movement")
	ErrInvalidTransition = errors.New("air: AIR_INVALID_TRANSITION: invalid state transition")
	ErrInvalidChange     = errors.New("air: AIR_INVALID_CHANGE: invalid change")
	ErrConflict          = errors.New("air: concurrent revision conflict")
	ErrNotAttached       = errors.New("air: AIR_NOT_ATTACHED: FUL does not report the shipment PLANNED by AIR in the movement's consolidation, route and legal entity")
	ErrAlreadyAssociated = errors.New("air: AIR_HOUSE_ASSOCIATED: the house is associated already")
	ErrNotAssociated     = errors.New("air: AIR_HOUSE_NOT_ASSOCIATED: the house is not associated with the movement")
	ErrStillAttached     = errors.New("air: AIR_STILL_ATTACHED: FUL still reports the shipment attached to the consolidation")
	ErrNothingToRefresh  = errors.New("air: AIR_NOTHING_TO_REFRESH: FUL reports the plan version and the measures AIR froze")
	ErrHousesLive        = errors.New("air: AIR_HOUSES_LIVE: houses are associated with the movement")
	ErrInvalidHAWB       = errors.New("air: AIR_INVALID_HAWB: a HAWB number has one to twelve capital letters and digits")
	ErrUnits             = errors.New("air: AIR_UNITS: weight in KGM, GRM or TNE and volume in MTQ, DMQ, CMQ or LTR")
	ErrInvalidSeries     = errors.New("air: AIR_INVALID_SERIES: invalid HAWB series")
	ErrSeriesExhausted   = errors.New("air: AIR_SERIES_EXHAUSTED: the HAWB series has no number left")
)

// Airport is an airport as AIR freezes it: its UN/LOCODE and IATA code.
type Airport struct {
	Code kernel.LocationCode
	IATA string
}

func (a Airport) valid() bool {
	return a.Code.Scheme == kernel.UNLOCODE && a.Code.Valid() && (kernel.LocationCode{Scheme: kernel.IATAAirport, Code: a.IATA}).Valid()
}

// Airline is the airline as BOOK froze it from ORG: the party, its revision, IATA designator and AWB prefix.
type Airline struct {
	PartyID       string
	PartyRevision int64
	Designator    string
	AWBPrefix     string
}

func (a Airline) valid() bool {
	return identifier(a.PartyID) && a.PartyRevision > 0 && designatorForm.MatchString(a.Designator) && prefixForm.MatchString(a.AWBPrefix)
}

var (
	designatorForm = regexp.MustCompile(`^([A-Z][0-9A-Z]|[0-9][A-Z])$`)
	prefixForm     = regexp.MustCompile(`^[0-9]{3}$`)
	flightForm     = regexp.MustCompile(`^([A-Z][0-9A-Z]|[0-9][A-Z])[0-9]{1,4}[A-Z]?$`)
	hawbForm       = regexp.MustCompile(`^[0-9A-Z]{1,12}$`)
	editionForm    = regexp.MustCompile(`^[A-Z0-9][A-Z0-9._-]{0,63}$`)
)

// ValidMAWB reports whether a MAWB number has the form PPP-SSSSSSSS with the modulus 7 check digit
// (kernel.ValidMAWB, V2.169).
func ValidMAWB(s string) bool { return kernel.ValidMAWB(s) }

// ValidHAWB reports whether a HAWB number has one to twelve capital letters and digits.
func ValidHAWB(s string) bool { return hawbForm.MatchString(s) }

// Segment is a flight the airline confirmed; ETD and ETA are its estimates.
type Segment struct {
	Flight string
	From   Airport
	To     Airport
	ETD    time.Time
	ETA    time.Time
}

// Part is a part of a COM obligation version a house carries, as FUL plans it, with the goods description of the
// order line (empty for parts FUL planned before it kept one).
type Part struct {
	ObligationID      string
	ObligationVersion int64
	OrderID           string
	Packs             int64
	PackageType       string
	GrossWeight       kernel.Quantity
	Volume            kernel.Quantity
	GoodsDescription  string
}

// Screening is a lot's latest screening result as PHY recorded it and FUL relays it: the screening party's
// evidence with its method code, reference and time.
type Screening struct {
	LotID      string    `json:"lot_id"`
	Outcome    string    `json:"outcome"` // PASSED, FAILED, PENDING or NOT_REQUIRED
	Screener   string    `json:"screener"`
	Method     string    `json:"method"`
	Reference  string    `json:"reference"`
	ScreenedAt time.Time `json:"screened_at"`
}

func (s Screening) valid() bool {
	switch s.Outcome {
	case "PASSED", "FAILED", "PENDING", "NOT_REQUIRED":
	default:
		return false
	}
	return identifier(s.LotID) && text(s.Screener) && identifier(s.Method) && text(s.Reference) && !s.ScreenedAt.IsZero()
}

// ChargeableRule names the rule AIR computed documented chargeable weights by until V2.118: the greater of gross weight
// and volumetric weight at 6,000 cm3 per kg, rounded up to the next half kilogram (IATA practice). Since V2.118 the rule
// is the reference data's rule in force for AIR (MEASURE-2026-12-S1 holds this one), which each house's facts and
// each version of the facts record.
const ChargeableRule = "AIR-VOLUMETRIC-6000-HALF-KG-V1"

// Measure is a rule chargeable weights are computed by (V2.118, the reference data's measure rules): the greater of
// the gross weight and the weight the volume stands for (VolumeCM3 cubic centimetres for MassG grams, rounded up),
// rounded up to a step of RoundingG grams. Its code always means the same parameters.
type Measure struct {
	Code      string
	VolumeCM3 int64
	MassG     int64
	RoundingG int64
}

// RuleS1 is ChargeableRule's parameters, for tests and for the facts recorded before V2.118.
var RuleS1 = Measure{Code: ChargeableRule, VolumeCM3: 6000, MassG: 1000, RoundingG: 500}

func (m Measure) valid() bool {
	return identifier(m.Code) && m.VolumeCM3 > 0 && m.MassG > 0 && m.RoundingG > 0
}

// Basis of a house's quantities: FUL's plan, or PHY's measures as FUL relays them (decision N1-PHY OD-2, option
// A): the lots' latest measures once received, what was tendered in the consolidation once tendered.
const (
	BasisPlanned  = "PLANNED"
	BasisReceived = "RECEIVED"
	BasisTendered = "TENDERED"
)

func basisValid(b string) bool { return b == BasisPlanned || b == BasisReceived || b == BasisTendered }

// Security states FUL relays from PHY's screening results of AIR cargo; empty before any cargo is received.
const (
	SecurityPending = "PENDING"
	SecurityCleared = "CLEARED"
	SecurityFailed  = "FAILED"
)

func securityValid(s string) bool {
	return s == "" || s == SecurityPending || s == SecurityCleared || s == SecurityFailed
}

// Grams converts a weight to grams.
func Grams(q kernel.Quantity) (int64, error) {
	factor := map[kernel.UnitCode]int64{"KGM": 1000, "GRM": 1, "TNE": 1_000_000}[q.Unit]
	if factor == 0 || q.Amount < 0 {
		return 0, fmt.Errorf("%w: weight %s", ErrUnits, q.Unit)
	}
	return q.Amount * factor, nil
}

// CubicCentimetres converts a volume to cubic centimetres; zero is no volume.
func CubicCentimetres(q kernel.Quantity) (int64, error) {
	if q == (kernel.Quantity{}) {
		return 0, nil
	}
	factor := map[kernel.UnitCode]int64{"MTQ": 1_000_000, "DMQ": 1000, "LTR": 1000, "CMQ": 1}[q.Unit]
	if factor == 0 || q.Amount < 0 {
		return 0, fmt.Errorf("%w: volume %s", ErrUnits, q.Unit)
	}
	return q.Amount * factor, nil
}

// Chargeable computes the documented chargeable weight in grams under the rule; ok is false for a weight past the
// largest figure, which is refused.
func (m Measure) Chargeable(grossGrams, cubicCentimetres int64) (int64, bool) {
	if !m.valid() || grossGrams < 0 || cubicCentimetres < 0 {
		return 0, false
	}
	volumetric := new(big.Int).Mul(big.NewInt(cubicCentimetres), big.NewInt(m.MassG))
	volumetric = ceilQuo(volumetric, big.NewInt(m.VolumeCM3))
	w := big.NewInt(grossGrams)
	if volumetric.Cmp(w) > 0 {
		w = volumetric
	}
	step := big.NewInt(m.RoundingG)
	w = ceilQuo(w, step)
	w.Mul(w, step)
	if !w.IsInt64() {
		return 0, false
	}
	return w.Int64(), true
}

func ceilQuo(a, b *big.Int) *big.Int {
	q, r := new(big.Int).QuoRem(a, b, new(big.Int))
	if r.Sign() > 0 {
		q.Add(q, big.NewInt(1))
	}
	return q
}

const maxText = 500

func blank(s string) bool { return strings.TrimSpace(s) == "" }

func text(s string) bool { return !blank(s) && utf8.RuneCountInString(s) <= maxText }

func identifier(s string) bool { return !blank(s) && utf8.RuneCountInString(s) <= 128 }

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}
