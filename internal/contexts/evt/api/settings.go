package api

import (
	"context"
	"time"
)

// EVT V2.145: EVT's rule settings (stage 6; the owner's twenty-sixth decision 2 and thirtieth decision in
// 验收标准_阶段6_跟踪与里程碑.md): the numbers of the time checks and of the handling limits, set for the company, none
// preset: every item's default is "not set", and an item not set triggers nothing. Items: a lead before each of five
// cut-off kinds (evt.Lead*: AHEAD with minutes, WHEN_MISSED, NOT_CHECKED); a tolerance after the time of twelve milestones
// (evt.Overdue*: AFTER with minutes, NOT_CHECKED); how long a booking may wait for the carrier's answer
// (evt.BookingUnanswered); a handling limit for each kind of case (evt.Limit*: WITHIN with minutes, NONE). A change set
// that loosens (a check stopped, a later warning, a longer tolerance, wait or limit) waits for another person's
// approval; one that tightens or keeps is approved on the spot. The commands carry no business time: EVT records its
// own clock, and a change set takes effect at an effective time not before the proposal and not more than 366 days after.

// The items of EVT's settings (V2.145) and their values; every figure is minutes, 1 to SettingMaxMinutes (thirty days: a
// bound of the input, not a preset).
const (
	// a lead before a cut-off: AHEAD warns that many minutes before it (a shorter lead loosens), WHEN_MISSED only once it
	// has passed
	SettingLeadCargoAcceptance   = "evt.LeadCargoAcceptance"
	SettingLeadSecurityScreening = "evt.LeadSecurityScreening"
	SettingLeadManifest          = "evt.LeadManifest"
	SettingLeadCYFullContainer   = "evt.LeadCYFullContainer"
	SettingLeadVGM               = "evt.LeadVGM"
	SettingLeadCustomsRelease    = "evt.LeadCustomsRelease" // V2.151: the customs release cut-off (截关)
	SettingLeadHouseManifest     = "evt.LeadHouseManifest"  // V2.153: a house manifest's time limit
	// V2.153: an air house manifest's time limit, AHEAD that many minutes before its first flight's departure (a shorter
	// one loosens), NOT_CHECKED none: not verified (Order 172 article 21's air part), not preset (the thirty-third decision 6)
	SettingHouseManifestAirLimit = "evt.HouseManifestAirLimit"
	// a tolerance after a milestone's time (its estimate, else its plan) before it is overdue
	SettingOverdueAirDeparted         = "evt.OverdueAirDeparted"
	SettingOverdueAirArrived          = "evt.OverdueAirArrived"
	SettingOverdueSeaDeparted         = "evt.OverdueSeaDeparted"
	SettingOverdueSeaArrived          = "evt.OverdueSeaArrived"
	SettingOverduePickedUp            = "evt.OverduePickedUp"
	SettingOverdueReceivedFromFlight  = "evt.OverdueReceivedFromFlight"
	SettingOverdueDevanned            = "evt.OverdueDevanned"
	SettingOverdueDestinationReleased = "evt.OverdueDestinationReleased"
	SettingOverdueArrivalNotified     = "evt.OverdueArrivalNotified"
	SettingOverdueCollected           = "evt.OverdueCollected"
	SettingOverdueOutForDelivery      = "evt.OverdueOutForDelivery"
	SettingOverdueDelivered           = "evt.OverdueDelivered"
	// how long a booking may wait for the carrier's answer
	SettingBookingUnanswered = "evt.BookingUnanswered"
	// a handling limit of each kind of case
	SettingLimitOffload             = "evt.LimitOffload"
	SettingLimitCapacityChange      = "evt.LimitCapacityChange"
	SettingLimitEvidenceConflict    = "evt.LimitEvidenceConflict"
	SettingLimitDeadline            = "evt.LimitDeadline"
	SettingLimitOverdue             = "evt.LimitOverdue"
	SettingLimitBookingUnanswered   = "evt.LimitBookingUnanswered"
	SettingLimitCustomsHold         = "evt.LimitCustomsHold"         // V2.151
	SettingLimitDeclarationRejected = "evt.LimitDeclarationRejected" // V2.151
	SettingLimitManifestReturned    = "evt.LimitManifestReturned"    // V2.153
	SettingLimitManifestDeadline    = "evt.LimitManifestDeadline"    // V2.153

	SettingAhead, SettingWhenMissed, SettingNotChecked       = "AHEAD", "WHEN_MISSED", "NOT_CHECKED"
	SettingAfter, SettingWithin, SettingNone                 = "AFTER", "WITHIN", "NONE"
	SettingMaxMinutes                                  int64 = 43_200
)

// CutOffMilestones are the cut-off kinds checked (the thirtieth decision 2), each with the milestone that meets it and
// the setting of its lead.
var CutOffMilestones = map[string]struct{ Milestone, Setting string }{
	"CARGO_ACCEPTANCE":   {HandedOver, SettingLeadCargoAcceptance},
	"SECURITY_SCREENING": {Screened, SettingLeadSecurityScreening},
	"MANIFEST":           {Manifested, SettingLeadManifest},
	"CY_FULL_CONTAINER":  {GatedIn, SettingLeadCYFullContainer},
	"VGM":                {VGMSubmitted, SettingLeadVGM},
	"CUSTOMS_RELEASE":    {CustomsReleased, SettingLeadCustomsRelease}, // V2.151: met when the release evidence is in force
}

// OverdueSetting answers the tolerance item of a milestone in a mode, if it has one: the departure and the arrival have
// one by mode, the steps an operator records one each.
func OverdueSetting(mode, code string) (string, bool) {
	if code == Departed || code == Arrived {
		key, ok := map[string]string{ModeAir + Departed: SettingOverdueAirDeparted, ModeAir + Arrived: SettingOverdueAirArrived,
			ModeSea + Departed: SettingOverdueSeaDeparted, ModeSea + Arrived: SettingOverdueSeaArrived}[mode+code]
		return key, ok
	}
	key, ok := map[string]string{PickedUp: SettingOverduePickedUp, ReceivedFromFlight: SettingOverdueReceivedFromFlight, Devanned: SettingOverdueDevanned,
		DestinationReleased: SettingOverdueDestinationReleased, ArrivalNotified: SettingOverdueArrivalNotified, Collected: SettingOverdueCollected,
		OutForDelivery: SettingOverdueOutForDelivery, Delivered: SettingOverdueDelivered}[code]
	return key, ok
}

// LimitSettings is the handling limit of each kind of case.
var LimitSettings = map[string]string{
	CaseOffload:             SettingLimitOffload,
	CaseCapacityChange:      SettingLimitCapacityChange,
	CaseEvidenceConflict:    SettingLimitEvidenceConflict,
	CaseDeadline:            SettingLimitDeadline,
	CaseOverdue:             SettingLimitOverdue,
	CaseBookingUnanswered:   SettingLimitBookingUnanswered,
	CaseCustomsHold:         SettingLimitCustomsHold,
	CaseDeclarationRejected: SettingLimitDeclarationRejected,
	CaseManifestReturned:    SettingLimitManifestReturned,
	CaseManifestDeadline:    SettingLimitManifestDeadline,
}

// The actions of EVT's settings, granted by name only: proposing and cancelling a change, approving or refusing one.
const (
	ActionConfigureSettings = "ConfigureSettings"
	ActionApproveSettings   = "ApproveSettings"
)

// EvtSettingEntry is one value proposed for one item, for the company (ScopeKind TENANT, no ScopeID); Param is the
// value's figure (minutes) when the value takes one.
type EvtSettingEntry struct {
	ScopeKind string
	ScopeID   string `json:",omitempty"`
	Key       string
	Value     string
	Param     *int64 `json:",omitempty"`
}

// ProposeEvtSettingsChange proposes the entries together, with a reason, as the change set ChangeID; EffectiveAt is
// when it is to take effect (zero: at once). The actor needs ConfigureSettings, granted by name only.
type ProposeEvtSettingsChange struct {
	CommandID   string
	TenantID    string
	ActorID     string
	ChangeID    string
	Entries     []EvtSettingEntry
	Reason      string
	EffectiveAt time.Time
}

// ApproveEvtSettingsChange approves a change set that waits for a second person: the approver is not the proposer and
// needs ApproveSettings, granted by name only.
type ApproveEvtSettingsChange struct {
	CommandID string
	TenantID  string
	ActorID   string
	ChangeID  string
}

// RefuseEvtSettingsChange is an approver's refusal of a change set that waits for approval, with a reason.
type RefuseEvtSettingsChange struct {
	CommandID string
	TenantID  string
	ActorID   string
	ChangeID  string
	Reason    string
}

// CancelEvtSettingsChange cancels a change set that is not in force yet, with a reason, by a holder of
// ConfigureSettings or of ApproveSettings.
type CancelEvtSettingsChange struct {
	CommandID string
	TenantID  string
	ActorID   string
	ChangeID  string
	Reason    string
}

// EvtSettingsReceipt is what a settings command did: the change set's records (1 proposed, 2 approved or cancelled or
// refused, 3 approved and cancelled) and the settings version an approval made (0: none).
type EvtSettingsReceipt struct {
	CommandID       string
	ChangeID        string
	NewRevision     int64
	SettingsVersion int
}

// GetEvtSettings answers EVT's settings in force at AsOf (zero: now), with the version in force (0 before any change
// set: the defaults).
type GetEvtSettings struct {
	TenantID string
	ActorID  string
	AsOf     time.Time
}

// EvtSetting is the value in force for one item, with its figure, whether it is the default and the change set that set it.
type EvtSetting struct {
	Key      string
	Value    string
	Param    *int64
	Default  bool
	ChangeID string
}

// EvtSettings is the settings in force at a time, with the version in force.
type EvtSettings struct {
	TenantID string
	AsOf     time.Time
	Version  int
	Items    []EvtSetting
}

// ListEvtSettingsChanges lists the tenant's change sets in the order proposed.
type ListEvtSettingsChanges struct {
	TenantID string
	ActorID  string
}

// Statuses of a change set.
const (
	SettingsProposed  = "PROPOSED"
	SettingsApproved  = "APPROVED"
	SettingsInForce   = "IN_FORCE"
	SettingsCancelled = "CANCELLED"
	SettingsRefused   = "REFUSED"
)

// EvtSettingsChange is a change set with its history.
type EvtSettingsChange struct {
	ChangeID      string
	Status        string
	Reason        string
	Loosening     bool
	ProposedBy    string
	ProposedAt    time.Time
	EffectiveAt   time.Time
	Entries       []EvtSettingEntry
	ApprovedBy    string
	ApprovedAt    *time.Time
	Version       int
	InForceAt     *time.Time
	AutoApproved  bool
	CancelledBy   string
	CancelledAt   *time.Time
	CancelReason  string
	CancelledRole string
}

// GetEvtSettingsCatalogue answers the catalogue of EVT's settings.
type GetEvtSettingsCatalogue struct {
	TenantID string
	ActorID  string
}

// EvtSettingValue is a value of an item, with the figure it takes (its unit and largest), if any.
type EvtSettingValue struct {
	ID        string
	TitleZH   string
	TitleEN   string
	ParamUnit string `json:",omitempty"`
	ParamMax  int64  `json:",omitempty"`
}

// EvtSettingItem is an item of the catalogue, its values from strict to loose, and its default with its figure.
type EvtSettingItem struct {
	Key             string
	TitleZH         string
	TitleEN         string
	Values          []EvtSettingValue
	Default         string
	DefaultParam    *int64
	InternalControl bool
	Explanation     string
}

// EvtSettingsCatalogue is the catalogue, and the same as a Markdown table.
type EvtSettingsCatalogue struct {
	Version string
	Items   []EvtSettingItem
	Table   string
}

type SettingsCommands interface {
	ProposeEvtSettingsChange(ctx context.Context, cmd ProposeEvtSettingsChange) (EvtSettingsReceipt, error)
	ApproveEvtSettingsChange(ctx context.Context, cmd ApproveEvtSettingsChange) (EvtSettingsReceipt, error)
	RefuseEvtSettingsChange(ctx context.Context, cmd RefuseEvtSettingsChange) (EvtSettingsReceipt, error)
	CancelEvtSettingsChange(ctx context.Context, cmd CancelEvtSettingsChange) (EvtSettingsReceipt, error)
}

type SettingsQueries interface {
	GetEvtSettings(ctx context.Context, q GetEvtSettings) (EvtSettings, error)
	ListEvtSettingsChanges(ctx context.Context, q ListEvtSettingsChanges) ([]EvtSettingsChange, error)
	GetEvtSettingsCatalogue(ctx context.Context, q GetEvtSettingsCatalogue) (EvtSettingsCatalogue, error)
}
