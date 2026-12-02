package api

import (
	"context"
	"time"
)

// PHY V2.120: PHY's settings, the tolerances of its weighing checks (stage 5; the owner's decisions of 2026-12-02 in
// 验收标准_阶段5_打板与ULD.md), set for the company. Items: phy.P1 receiving weight tolerance and phy.P2 receiving volume
// tolerance (EXACT, or PERCENT with basis points, default 500 and 1,000: PHY V0.2's 5% and 10%); phy.P3 build-up
// weighing tolerance (EXACT, or PERCENT, default 200: 2%) and phy.P4 its floor (NO_FLOOR, or KILOGRAMS, default 5). A
// higher figure lets more through, so raising one loosens: a change set that loosens waits for another person's
// approval, one that tightens or keeps is approved on the spot. The commands carry no business time: PHY records its own
// clock, and a change set takes effect at an effective time not before the proposal and not more than 366 days after.

// The actions of PHY's settings, granted by name only: proposing and cancelling a change, approving or refusing one.
const (
	ActionConfigureSettings = "ConfigureSettings"
	ActionApproveSettings   = "ApproveSettings"
)

// PhySettingEntry is one value proposed for one item, for the company (ScopeKind TENANT, no ScopeID); Param is the
// value's figure (basis points, kilograms) when the value takes one.
type PhySettingEntry struct {
	ScopeKind string
	ScopeID   string `json:",omitempty"`
	Key       string
	Value     string
	Param     *int64 `json:",omitempty"`
}

// ProposePhySettingsChange proposes the entries together, with a reason, as the change set ChangeID; EffectiveAt is
// when it is to take effect (zero: at once). The actor needs ConfigureSettings, granted by name only.
type ProposePhySettingsChange struct {
	CommandID   string
	TenantID    string
	ActorID     string
	ChangeID    string
	Entries     []PhySettingEntry
	Reason      string
	EffectiveAt time.Time
}

// ApprovePhySettingsChange approves a change set that waits for a second person: the approver is not the proposer and
// needs ApproveSettings, granted by name only.
type ApprovePhySettingsChange struct {
	CommandID string
	TenantID  string
	ActorID   string
	ChangeID  string
}

// RefusePhySettingsChange is an approver's refusal of a change set that waits for approval, with a reason.
type RefusePhySettingsChange struct {
	CommandID string
	TenantID  string
	ActorID   string
	ChangeID  string
	Reason    string
}

// CancelPhySettingsChange cancels a change set that is not in force yet, with a reason, by a holder of
// ConfigureSettings or of ApproveSettings.
type CancelPhySettingsChange struct {
	CommandID string
	TenantID  string
	ActorID   string
	ChangeID  string
	Reason    string
}

// PhySettingsReceipt is what a settings command did: the change set's records (1 proposed, 2 approved or cancelled or
// refused, 3 approved and cancelled) and the settings version an approval made (0: none).
type PhySettingsReceipt struct {
	CommandID       string
	ChangeID        string
	NewRevision     int64
	SettingsVersion int
}

// GetPhySettings answers PHY's settings in force at AsOf (zero: now), with the version in force (0 before any change
// set: the defaults).
type GetPhySettings struct {
	TenantID string
	ActorID  string
	AsOf     time.Time
}

// PhySetting is the value in force for one item, with its figure, whether it is the default and the change set that set it.
type PhySetting struct {
	Key      string
	Value    string
	Param    *int64
	Default  bool
	ChangeID string
}

// PhySettings is the settings in force at a time, with the version in force.
type PhySettings struct {
	TenantID string
	AsOf     time.Time
	Version  int
	Items    []PhySetting
}

// ListPhySettingsChanges lists the tenant's change sets in the order proposed.
type ListPhySettingsChanges struct {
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

// PhySettingsChange is a change set with its history.
type PhySettingsChange struct {
	ChangeID      string
	Status        string
	Reason        string
	Loosening     bool
	ProposedBy    string
	ProposedAt    time.Time
	EffectiveAt   time.Time
	Entries       []PhySettingEntry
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

// GetPhySettingsCatalogue answers the catalogue of PHY's settings.
type GetPhySettingsCatalogue struct {
	TenantID string
	ActorID  string
}

// PhySettingValue is a value of an item, with the figure it takes (its unit and largest), if any.
type PhySettingValue struct {
	ID        string
	TitleZH   string
	TitleEN   string
	ParamUnit string `json:",omitempty"`
	ParamMax  int64  `json:",omitempty"`
}

// PhySettingItem is an item of the catalogue, its values from strict to loose, and its default with its figure.
type PhySettingItem struct {
	Key             string
	TitleZH         string
	TitleEN         string
	Values          []PhySettingValue
	Default         string
	DefaultParam    *int64
	InternalControl bool
	Explanation     string
}

// PhySettingsCatalogue is the catalogue, and the same as a Markdown table.
type PhySettingsCatalogue struct {
	Version string
	Items   []PhySettingItem
	Table   string
}

type SettingsCommands interface {
	ProposePhySettingsChange(ctx context.Context, cmd ProposePhySettingsChange) (PhySettingsReceipt, error)
	ApprovePhySettingsChange(ctx context.Context, cmd ApprovePhySettingsChange) (PhySettingsReceipt, error)
	RefusePhySettingsChange(ctx context.Context, cmd RefusePhySettingsChange) (PhySettingsReceipt, error)
	CancelPhySettingsChange(ctx context.Context, cmd CancelPhySettingsChange) (PhySettingsReceipt, error)
}

type SettingsQueries interface {
	GetPhySettings(ctx context.Context, q GetPhySettings) (PhySettings, error)
	ListPhySettingsChanges(ctx context.Context, q ListPhySettingsChanges) ([]PhySettingsChange, error)
	GetPhySettingsCatalogue(ctx context.Context, q GetPhySettingsCatalogue) (PhySettingsCatalogue, error)
}
