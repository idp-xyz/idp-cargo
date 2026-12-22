// Package domain holds CUS's rules: a legal entity's filing capability and a shipment's customs case (V2.148). It
// knows no other context; what they hold reaches it as plain values.
package domain

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	ErrInvalidCapability = errors.New("cus: invalid filing capability")
	ErrL2NotOffered      = errors.New("cus: CUS_L2_NOT_OFFERED: N1 coordinates at L1 at most; nothing is filed in the tenant's own name (design 25 OD-1)")
	ErrInvalidCase       = errors.New("cus: invalid customs case")
	ErrCaseClosed        = errors.New("cus: CUS_CASE_CANCELLED: the case is cancelled")
	ErrNoEntrustment     = errors.New("cus: CUS_NO_ENTRUSTMENT: the exporter files this case itself; there is no broker to entrust")
)

type (
	Kind             string
	Level            string
	CapabilityStatus string
)

const (
	ExportDeclaration Kind = "EXPORT_DECLARATION"
	HouseManifest     Kind = "HOUSE_MANIFEST"

	L0 Level = "L0"
	L1 Level = "L1"
	L2 Level = "L2"

	Active    CapabilityStatus = "ACTIVE"
	Suspended CapabilityStatus = "SUSPENDED"
)

const maxText = 500

var (
	customsCode = regexp.MustCompile(`^[0-9A-Z]{10}$`)
	digest      = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// ValidKind reports whether k is a filing kind CUS knows.
func ValidKind(k Kind) bool { return k == ExportDeclaration || k == HouseManifest }

// Broker is a customs broker an L1 version lists: the party, its customs code as ORG held it when the version was
// recorded, the evidence of its registration and its validity (Until zero: open-ended).
type Broker struct {
	PartyID        string
	CustomsCode    string
	From, Until    time.Time
	EvidenceRef    string
	EvidenceSHA256 string
}

// Valid reports whether the broker's registration holds at the instant.
func (b Broker) Valid(at time.Time) bool {
	return !at.Before(b.From) && (b.Until.IsZero() || at.Before(b.Until))
}

func (b Broker) check() error {
	switch {
	case blank(b.PartyID) || len(b.PartyID) > 64 || b.PartyID != strings.TrimSpace(b.PartyID):
		return fmt.Errorf("%w: a broker needs its party", ErrInvalidCapability)
	case !customsCode.MatchString(b.CustomsCode):
		return fmt.Errorf("%w: CUS_BROKER_NO_CUSTOMS_CODE: broker %s has no customs code (CN_CUSTOMS, 10 characters) in ORG", ErrInvalidCapability, b.PartyID)
	case b.From.IsZero() || (!b.Until.IsZero() && !b.Until.After(b.From)):
		return fmt.Errorf("%w: broker %s: the validity starts, and ends after it starts", ErrInvalidCapability, b.PartyID)
	case blank(b.EvidenceRef) || utf8.RuneCountInString(b.EvidenceRef) > 200:
		return fmt.Errorf("%w: broker %s: the evidence of its registration is named", ErrInvalidCapability, b.PartyID)
	case b.EvidenceSHA256 != "" && !digest.MatchString(b.EvidenceSHA256):
		return fmt.Errorf("%w: broker %s: the evidence digest is 64 lower-case hex characters", ErrInvalidCapability, b.PartyID)
	}
	return nil
}

// CapabilityVersion is a version of a legal entity's capability for a kind of filing, in force from RecordedAt (the
// time CUS recorded it) until the next version.
type CapabilityVersion struct {
	TenantID      string
	LegalEntityID string
	Kind          Kind
	Version       int
	Status        CapabilityStatus
	Level         Level
	Brokers       []Broker
	Reason        string
	RecordedBy    string
	RecordedAt    time.Time
}

// RecordCapability makes the version that follows last (nil when there is none): L0, or L1 with its brokers.
func RecordCapability(last *CapabilityVersion, v CapabilityVersion) (CapabilityVersion, error) {
	v.Reason = strings.TrimSpace(v.Reason)
	v.Status = Active
	if v.Level == L2 {
		return CapabilityVersion{}, ErrL2NotOffered
	}
	if v.Level != L0 && v.Level != L1 {
		return CapabilityVersion{}, fmt.Errorf("%w: level %q is L0 or L1", ErrInvalidCapability, v.Level)
	}
	if v.Level == L0 && len(v.Brokers) > 0 {
		return CapabilityVersion{}, fmt.Errorf("%w: an L0 capability lists no broker", ErrInvalidCapability)
	}
	if v.Level == L1 && len(v.Brokers) == 0 {
		return CapabilityVersion{}, fmt.Errorf("%w: an L1 capability lists the brokers the data is handed to", ErrInvalidCapability)
	}
	seen := map[string]bool{}
	for _, b := range v.Brokers {
		if err := b.check(); err != nil {
			return CapabilityVersion{}, err
		}
		if seen[b.PartyID] {
			return CapabilityVersion{}, fmt.Errorf("%w: broker %s is listed twice", ErrInvalidCapability, b.PartyID)
		}
		seen[b.PartyID] = true
	}
	v.Brokers = slices.Clone(v.Brokers)
	slices.SortFunc(v.Brokers, func(a, b Broker) int { return strings.Compare(a.PartyID, b.PartyID) })
	return next(last, v)
}

// Suspend makes the version that suspends last: the same level and brokers, in force as L0 until a new version.
func Suspend(last *CapabilityVersion, reason, by string, at time.Time) (CapabilityVersion, error) {
	if last == nil || last.Status != Active {
		return CapabilityVersion{}, fmt.Errorf("%w: CUS_CAPABILITY_NOT_ACTIVE: only a capability in force is suspended", ErrInvalidCapability)
	}
	v := *last
	v.Brokers = slices.Clone(last.Brokers)
	v.Status, v.Reason, v.RecordedBy, v.RecordedAt = Suspended, strings.TrimSpace(reason), by, at
	return next(last, v)
}

func next(last *CapabilityVersion, v CapabilityVersion) (CapabilityVersion, error) {
	if !ValidKind(v.Kind) || blank(v.TenantID) || blank(v.LegalEntityID) || len(v.LegalEntityID) > 128 || blank(v.RecordedBy) || v.RecordedAt.IsZero() {
		return CapabilityVersion{}, fmt.Errorf("%w: a capability names its tenant, legal entity, kind, who recorded it and when", ErrInvalidCapability)
	}
	if utf8.RuneCountInString(v.Reason) > maxText {
		return CapabilityVersion{}, fmt.Errorf("%w: the reason is at most %d characters", ErrInvalidCapability, maxText)
	}
	v.Version = 1
	if last != nil {
		if last.TenantID != v.TenantID || last.LegalEntityID != v.LegalEntityID || last.Kind != v.Kind {
			return CapabilityVersion{}, fmt.Errorf("%w: the last version is of another capability", ErrInvalidCapability)
		}
		if v.Reason == "" {
			return CapabilityVersion{}, fmt.Errorf("%w: a version after the first states its reason", ErrInvalidCapability)
		}
		if v.RecordedAt.Before(last.RecordedAt) {
			return CapabilityVersion{}, fmt.Errorf("%w: a version is never recorded before the one it follows", ErrInvalidCapability)
		}
		v.Version = last.Version + 1
	}
	v.RecordedAt = v.RecordedAt.UTC()
	return v, nil
}

// LevelAt answers the level the version gives at the instant: L0 when it is suspended, or when it is L1 and none of
// its brokers is valid then.
func (v CapabilityVersion) LevelAt(at time.Time) Level {
	if v.Status != Active {
		return L0
	}
	if v.Level == L1 && !slices.ContainsFunc(v.Brokers, func(b Broker) bool { return b.Valid(at) }) {
		return L0
	}
	return v.Level
}

// BrokerAt answers the broker the version lists as valid at the instant, if the version is in force as L1 then.
func (v CapabilityVersion) BrokerAt(party string, at time.Time) (Broker, bool) {
	if v.LevelAt(at) != L1 {
		return Broker{}, false
	}
	for _, b := range v.Brokers {
		if b.PartyID == party && b.Valid(at) {
			return b, true
		}
	}
	return Broker{}, false
}

func blank(s string) bool { return strings.TrimSpace(s) == "" }
