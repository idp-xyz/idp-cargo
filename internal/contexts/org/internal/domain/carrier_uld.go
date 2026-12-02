package domain

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// The tenant's verified airline ULD data (V2.119, stage 5; the owner's decisions of 2026-12-02 in
// 验收标准_阶段5_打板与ULD.md): for an airline and an IATA ULD type, the figures the airline's own document gives
// (its maximum gross for any deck or a deck, the tare, the volume and height for any contour or one), proposed by one
// person with the document, and verified by another; a version a second person rejected, with a reason, is kept and not
// in force. The figures in force are the latest verified version's, which a ULD's build-up is completed on when its own
// marked maximum gross is not taken. At most one version waits for its decision at a time.

// The figures a version gives and their scopes (the reference data's names, internal/reference/api).
const (
	ULDFigureMaxGrossKg = "MAX_GROSS_KG"
	ULDFigureTareKg     = "TARE_KG"
	ULDFigureVolumeCM3  = "VOLUME_CM3"
	ULDFigureHeightMM   = "HEIGHT_MM"

	ULDScopeAny       = "ANY"
	ULDScopeMainDeck  = "MAIN_DECK"
	ULDScopeLowerDeck = "LOWER_DECK"

	ULDVerified = "VERIFIED"
	ULDRejected = "REJECTED"
)

var (
	ErrULDSpec        = errors.New("org: ORG_ULD_SPEC: invalid airline ULD data")
	ErrULDSpecPending = errors.New("org: ORG_ULD_SPEC_PENDING: a version of the airline's ULD data waits for its decision")
	ErrULDSpecDecider = errors.New("org: ORG_ULD_SPEC_DECIDER: whoever proposed a version does not decide it")
	ErrNotAnAirline   = errors.New("org: ORG_NOT_AN_AIRLINE: the party is not an active airline with its IATA designator")

	uldTypeForm  = regexp.MustCompile(`^[ADRPF][A-Z]{2}$`)
	uldScopeForm = regexp.MustCompile(`^(ANY|MAIN_DECK|LOWER_DECK|CONTOUR_[A-Z0-9]{1,8})$`)
)

// ULDFigure is one figure of a version, for a scope.
type ULDFigure struct {
	Figure string
	Scope  string
	Value  int64
}

// ULDSpecVersion is a version of an airline's figures for a ULD type, with its decision once made.
type ULDSpecVersion struct {
	No          int
	Figures     []ULDFigure
	EvidenceRef string // the airline's document the figures are read on
	Note        string
	ProposedBy  string
	ProposedAt  time.Time
	EnteredAt   time.Time
	Decision    string // "" while it waits, VERIFIED or REJECTED
	DecidedBy   string
	DecidedAt   time.Time
	Reason      string // a rejection's
	DecidedIn   time.Time
}

// CarrierULDSpec is an airline's ULD data for one type, version after version.
type CarrierULDSpec struct {
	tenant   TenantID
	party    PartyID
	uldType  string
	versions []ULDSpecVersion
	stored   int // the versions read from the store
	decided  int // the decisions read from the store
}

// NewCarrierULDSpec starts an airline's data for a ULD type.
func NewCarrierULDSpec(tenant TenantID, party PartyID, uldType string) (*CarrierULDSpec, error) {
	if tenant == "" || strings.TrimSpace(string(party)) == "" || !uldTypeForm.MatchString(uldType) {
		return nil, fmt.Errorf("%w: airline %q, ULD type %q (an IATA code of a container A, D, R or a pallet P, F)", ErrULDSpec, party, uldType)
	}
	return &CarrierULDSpec{tenant: tenant, party: party, uldType: uldType}, nil
}

// RestoreCarrierULDSpec rebuilds the data as stored.
func RestoreCarrierULDSpec(tenant TenantID, party PartyID, uldType string, versions []ULDSpecVersion) (*CarrierULDSpec, error) {
	s, err := NewCarrierULDSpec(tenant, party, uldType)
	if err != nil {
		return nil, err
	}
	s.versions = versions
	s.stored = len(versions)
	for _, v := range versions {
		if v.Decision != "" {
			s.decided++
		}
	}
	return s, nil
}

func (s *CarrierULDSpec) Tenant() TenantID           { return s.tenant }
func (s *CarrierULDSpec) Party() PartyID             { return s.party }
func (s *CarrierULDSpec) ULDType() string            { return s.uldType }
func (s *CarrierULDSpec) Versions() []ULDSpecVersion { return s.versions }

// New answers the versions and the decisions recorded since the data was read.
func (s *CarrierULDSpec) New() (versions []ULDSpecVersion, decisions []ULDSpecVersion) {
	versions = s.versions[s.stored:]
	for _, v := range s.versions {
		if v.Decision != "" {
			decisions = append(decisions, v)
		}
	}
	return versions, decisions[min(s.decided, len(decisions)):]
}

// InForce is the latest verified version.
func (s *CarrierULDSpec) InForce() (ULDSpecVersion, bool) {
	for i := len(s.versions) - 1; i >= 0; i-- {
		if s.versions[i].Decision == ULDVerified {
			return s.versions[i], true
		}
	}
	return ULDSpecVersion{}, false
}

// Pending is the version that waits for its decision, if any.
func (s *CarrierULDSpec) Pending() (ULDSpecVersion, bool) {
	if n := len(s.versions); n > 0 && s.versions[n-1].Decision == "" {
		return s.versions[n-1], true
	}
	return ULDSpecVersion{}, false
}

func uldText(s string, max int) bool {
	return strings.TrimSpace(s) == s && s != "" && utf8.RuneCountInString(s) <= max
}

func validFigures(figures []ULDFigure) error {
	if len(figures) == 0 || len(figures) > 32 {
		return fmt.Errorf("%w: 1 to 32 figures", ErrULDSpec)
	}
	seen := map[[2]string]bool{}
	for _, f := range figures {
		key := [2]string{f.Figure, f.Scope}
		ok := f.Value > 0 && uldScopeForm.MatchString(f.Scope) && !seen[key]
		switch f.Figure {
		case ULDFigureMaxGrossKg:
			ok = ok && (f.Scope == ULDScopeAny || f.Scope == ULDScopeMainDeck || f.Scope == ULDScopeLowerDeck)
		case ULDFigureTareKg:
			ok = ok && f.Scope == ULDScopeAny
		case ULDFigureVolumeCM3, ULDFigureHeightMM:
			ok = ok && (f.Scope == ULDScopeAny || strings.HasPrefix(f.Scope, "CONTOUR_"))
		default:
			ok = false
		}
		if !ok {
			return fmt.Errorf("%w: figure %s for %s of %d (a maximum gross for any deck or a deck, a tare, a volume or height for any contour or one; "+
				"once each, above 0)", ErrULDSpec, f.Figure, f.Scope, f.Value)
		}
		seen[key] = true
	}
	return nil
}

// Propose records a version of the airline's figures, read on its document, while none waits for a decision.
func (s *CarrierULDSpec) Propose(figures []ULDFigure, evidenceRef, note, by string, at time.Time) (int, error) {
	if _, pending := s.Pending(); pending {
		return 0, fmt.Errorf("%w: version %d of %s for %s; verify or reject it first", ErrULDSpecPending, len(s.versions), s.uldType, s.party)
	}
	if err := validFigures(figures); err != nil {
		return 0, err
	}
	if !uldText(evidenceRef, 500) || (note != "" && !uldText(note, 1000)) || !uldText(by, 128) || at.IsZero() {
		return 0, fmt.Errorf("%w: the airline's document (1 to 500 characters), a note of at most 1000, who and when", ErrULDSpec)
	}
	v := ULDSpecVersion{No: len(s.versions) + 1, Figures: append([]ULDFigure(nil), figures...), EvidenceRef: evidenceRef, Note: note, ProposedBy: by,
		ProposedAt: at.UTC()}
	s.versions = append(s.versions, v)
	return v.No, nil
}

// Verify puts the version waiting into force, by another person than whoever proposed it.
func (s *CarrierULDSpec) Verify(no int, by string, at time.Time) error {
	return s.decide(no, ULDVerified, "", by, at)
}

// Reject keeps the version waiting out of force, with a reason, by another person than whoever proposed it.
func (s *CarrierULDSpec) Reject(no int, reason, by string, at time.Time) error {
	if !uldText(reason, 1000) {
		return fmt.Errorf("%w: a rejection's reason of 1 to 1000 characters", ErrULDSpec)
	}
	return s.decide(no, ULDRejected, reason, by, at)
}

func (s *CarrierULDSpec) decide(no int, decision, reason, by string, at time.Time) error {
	v, pending := s.Pending()
	switch {
	case !pending || v.No != no:
		return fmt.Errorf("%w: version %d of %s for %s does not wait for a decision", ErrConflict, no, s.uldType, s.party)
	case !uldText(by, 128) || at.IsZero():
		return fmt.Errorf("%w: who decides and when", ErrULDSpec)
	case by == v.ProposedBy:
		return fmt.Errorf("%w: %s proposed version %d", ErrULDSpecDecider, by, no)
	case at.Before(v.ProposedAt):
		return fmt.Errorf("%w: a decision before its proposal", ErrULDSpec)
	}
	i := len(s.versions) - 1
	s.versions[i].Decision, s.versions[i].DecidedBy, s.versions[i].DecidedAt, s.versions[i].Reason = decision, by, at.UTC(), reason
	return nil
}
