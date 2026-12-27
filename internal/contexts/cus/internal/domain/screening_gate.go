package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// The screening gate (V2.156; 验收标准_阶段7_报关与舱单.md 六 "V2.154：筛查门", 二十三; the owner's thirty-sixth decision):
// a tenant's gate, by versions, enabled or disabled in turn by a compliance person (a disabling with its reason). While
// it is enabled, a subject never screened is held, and one screened is judged on its facts and the active lists as they
// stand, with the decisions its case holds (the decision's 3): what is not clear blocks the house documents' issue and
// sending, the declaration's and the house manifest's hand-overs and the release.

var (
	// ErrScreeningHeld refuses what the gate blocks, naming the subject and its case.
	ErrScreeningHeld = errors.New("cus: CUS_SCREENING_HELD: a party or an address of the shipment is held by screening")
	// ErrInvalidGate refuses a gate's version that does not turn it the other way, or a disabling without its reason.
	ErrInvalidGate = errors.New("cus: CUS_INVALID_GATE: invalid screening gate")
)

// EventGateSet is the gate's version recorded.
const EventGateSet = "ScreeningGateSet.v1"

// GateVersion is a version of a tenant's gate.
type GateVersion struct {
	TenantID  string
	Version   int
	Enabled   bool
	Reason    string
	By        string
	At        time.Time
	EnteredAt time.Time
}

// NextGate is the gate's next version after last (nil: none yet): it turns the gate the other way (the first enables
// it), a disabling with its reason, not dated before the last.
func NextGate(tenant string, last *GateVersion, enabled bool, reason, by string, at, entered time.Time) (GateVersion, []Event, error) {
	reason = strings.TrimSpace(reason)
	switch {
	case strings.TrimSpace(by) == "":
		return GateVersion{}, nil, fmt.Errorf("%w: who sets it", ErrInvalidGate)
	case last == nil && !enabled, last != nil && last.Enabled == enabled:
		return GateVersion{}, nil, fmt.Errorf("%w: the gate is already %s", ErrInvalidGate, map[bool]string{true: "enabled", false: "disabled"}[enabled])
	case !enabled && reason == "":
		return GateVersion{}, nil, fmt.Errorf("%w: a disabling states its reason", ErrInvalidGate)
	case utf8.RuneCountInString(reason) > maxScreeningText:
		return GateVersion{}, nil, fmt.Errorf("%w: the reason is at most %d characters", ErrInvalidGate, maxScreeningText)
	case last != nil && at.Before(last.At):
		return GateVersion{}, nil, fmt.Errorf("%w: a version is not dated before the last", ErrInvalidGate)
	}
	v := GateVersion{TenantID: tenant, Version: 1, Enabled: enabled, Reason: reason, By: by, At: at.UTC(), EnteredAt: entered.UTC()}
	if last != nil {
		v.Version = last.Version + 1
	}
	return v, []Event{{Type: EventGateSet, At: v.At, TenantID: tenant, Version: v.Version, ScreeningGate: true}}, nil
}

// GateClearance is what the gate answers of a subject: blocked or not, and why.
type GateClearance struct {
	Kind    string
	ID      string
	OrderID string // an order's address: its order
	CaseID  string // "" when never screened
	Status  string // the case's status as screened now; NOT_SCREENED when never screened
	Blocked bool
}

// NotScreened is the status of a subject never screened: held while the gate is enabled.
const NotScreened = "NOT_SCREENED"

// Clear judges a subject while the gate is enabled: never screened (c nil), held; else screened again on its facts and
// the active lists without recording (the case is the caller's copy), clear when it is CLEAR, HINT or RELEASED.
func Clear(c *ScreeningCase, s ScreeningSubject, lists []ActiveList, at time.Time) (GateClearance, error) {
	out := GateClearance{Kind: s.Kind, ID: s.ID, OrderID: s.OrderID, Status: NotScreened, Blocked: true}
	if c == nil {
		return out, nil
	}
	out.CaseID = c.state.CaseID
	if last, ok := c.Latest(); ok && at.Before(last.At) {
		at = last.At
	}
	if _, err := c.Screen(s, lists, "the screening gate", "gate", at, at); err != nil {
		return GateClearance{}, err
	}
	out.Status = c.Status()
	out.Blocked = out.Status != ScreeningClear && out.Status != ScreeningHint && out.Status != ScreeningReleased
	return out, nil
}

// Why describes a blocked subject for the refusal: which party or address, which case, its status.
func (c GateClearance) Why() string {
	what := "party " + c.ID
	if c.Kind == SubjectOrderAddress {
		what = "the order's address " + c.ID
	}
	if c.CaseID == "" { // how to screen it (the review of V2.156, M5)
		route := "POST /v1/parties/" + c.ID + "/screening"
		if c.Kind == SubjectOrderAddress {
			route = "POST /v1/orders/" + c.OrderID + "/screening"
		}
		return what + " was never screened (" + route + ")"
	}
	return fmt.Sprintf("%s: screening case %s is %s", what, c.CaseID, c.Status)
}
