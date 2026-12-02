package phy

import (
	"context"
	"fmt"
	"time"

	"go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	"go.idp.xyz/idp-cargo/internal/contexts/phy/internal/application"
	"go.idp.xyz/idp-cargo/internal/contexts/phy/internal/domain"
	"go.idp.xyz/idp-cargo/internal/foundation/settings"
)

// PHY V2.120: PHY's settings, as SEA's (V2.100). The commands carry no business time: PHY records its own clock.

var (
	_ api.SettingsCommands = (*Module)(nil)
	_ api.SettingsQueries  = (*Module)(nil)
)

// settingsCommand names the command's kind in what is hashed: a refusal and a cancellation carry the same fields, and
// one must not answer the other's receipt.
func (m *Module) settingsCommand(tenant, actor, commandID, changeID string, action string, payload any) application.SettingsCommand {
	return application.SettingsCommand{Scope: scope(tenant, actor), CommandID: commandID, ChangeID: changeID, Action: application.Action(action),
		Payload: struct {
			Kind    string
			Command any
		}{fmt.Sprintf("%T", payload), payload}}
}

func settingsReceipt(r application.Receipt, err error) (api.PhySettingsReceipt, error) {
	if err != nil {
		return api.PhySettingsReceipt{}, classify(err)
	}
	return api.PhySettingsReceipt{CommandID: r.CommandID, ChangeID: r.SettingsChangeID, NewRevision: r.NewRevision, SettingsVersion: r.SettingsVersion}, nil
}

// ProposePhySettingsChange proposes a change set of PHY's settings.
func (m *Module) ProposePhySettingsChange(ctx context.Context, cmd api.ProposePhySettingsChange) (api.PhySettingsReceipt, error) {
	if cmd.EffectiveAt.Year() > 9000 { // beyond what a command's payload can be hashed with, and beyond any limit
		return api.PhySettingsReceipt{}, classify(settings.Refuse(settings.ErrEffective, "the effective time is more than a year after now; choose a nearer time"))
	}
	entries := make([]settings.Entry, len(cmd.Entries))
	for i, e := range cmd.Entries {
		entries[i] = settings.Entry{Scope: settings.Scope{Kind: e.ScopeKind, ID: e.ScopeID}, Key: e.Key, Value: e.Value, Param: e.Param}
	}
	r, err := m.deps(cmd.TenantID, cmd.CommandID).ProposeSettings(ctx, m.settingsCommand(cmd.TenantID, cmd.ActorID, cmd.CommandID, cmd.ChangeID,
		api.ActionConfigureSettings, cmd), entries, cmd.Reason, stored(cmd.EffectiveAt))
	return settingsReceipt(r, err)
}

// ApprovePhySettingsChange approves a change set that waits for a second person.
func (m *Module) ApprovePhySettingsChange(ctx context.Context, cmd api.ApprovePhySettingsChange) (api.PhySettingsReceipt, error) {
	r, err := m.deps(cmd.TenantID, cmd.CommandID).ApproveSettings(ctx, m.settingsCommand(cmd.TenantID, cmd.ActorID, cmd.CommandID, cmd.ChangeID,
		api.ActionApproveSettings, cmd))
	return settingsReceipt(r, err)
}

// RefusePhySettingsChange refuses a change set that waits for approval.
func (m *Module) RefusePhySettingsChange(ctx context.Context, cmd api.RefusePhySettingsChange) (api.PhySettingsReceipt, error) {
	r, err := m.deps(cmd.TenantID, cmd.CommandID).RefuseSettings(ctx, m.settingsCommand(cmd.TenantID, cmd.ActorID, cmd.CommandID, cmd.ChangeID,
		api.ActionApproveSettings, cmd), cmd.Reason)
	return settingsReceipt(r, err)
}

// CancelPhySettingsChange cancels a change set that is not in force yet: a holder of ConfigureSettings cancels as the
// configurer, else a holder of ApproveSettings as the approver.
func (m *Module) CancelPhySettingsChange(ctx context.Context, cmd api.CancelPhySettingsChange) (api.PhySettingsReceipt, error) {
	action, role := api.ActionConfigureSettings, "CONFIGURER"
	if m.auth != nil && m.auth.AuthorizeConsolidationAction(ctx, cmd.TenantID, cmd.ActorID, api.ActionConfigureSettings, cmd.ChangeID) != nil {
		action, role = api.ActionApproveSettings, "APPROVER"
	}
	r, err := m.deps(cmd.TenantID, cmd.CommandID).CancelSettings(ctx, m.settingsCommand(cmd.TenantID, cmd.ActorID, cmd.CommandID, cmd.ChangeID,
		action, cmd), cmd.Reason, role)
	return settingsReceipt(r, err)
}

// GetPhySettings answers the settings in force at a time.
func (m *Module) GetPhySettings(ctx context.Context, q api.GetPhySettings) (api.PhySettings, error) {
	in, err := m.reads(q.TenantID).SettingsAt(ctx, domain.TenantID(q.TenantID), stored(q.AsOf))
	if err != nil {
		return api.PhySettings{}, classify(err)
	}
	out := api.PhySettings{TenantID: q.TenantID, AsOf: in.At, Version: in.Version}
	for _, it := range application.PhySettingsCatalogue().Items {
		s := in.Config[it.Key]
		out.Items = append(out.Items, api.PhySetting{Key: it.Key, Value: s.Value, Param: s.Param, Default: !s.Set, ChangeID: s.ChangeID})
	}
	return out, nil
}

// ListPhySettingsChanges answers the tenant's change sets with their history.
func (m *Module) ListPhySettingsChanges(ctx context.Context, q api.ListPhySettingsChanges) ([]api.PhySettingsChange, error) {
	sets, now, err := m.reads(q.TenantID).SettingsChanges(ctx, domain.TenantID(q.TenantID))
	if err != nil {
		return nil, classify(err)
	}
	at := func(t time.Time) *time.Time { return &t }
	out := []api.PhySettingsChange{}
	for _, c := range sets {
		v := api.PhySettingsChange{ChangeID: c.ID, Status: string(c.Status(now)), Reason: c.Reason, Loosening: c.Loosening, ProposedBy: c.By,
			ProposedAt: c.At, EffectiveAt: c.Effective}
		for _, e := range c.Entries {
			v.Entries = append(v.Entries, api.PhySettingEntry{ScopeKind: e.Scope.Kind, ScopeID: e.Scope.ID, Key: e.Key, Value: e.Value, Param: e.Param})
		}
		if a := c.Approval; a != nil {
			v.ApprovedBy, v.ApprovedAt, v.Version, v.InForceAt, v.AutoApproved = a.By, at(a.At), a.Version, at(a.InForce), a.Auto
		}
		if x := c.Cancellation; x != nil {
			v.CancelledBy, v.CancelledAt, v.CancelReason, v.CancelledRole = x.By, at(x.At), x.Reason, x.Role
		}
		out = append(out, v)
	}
	return out, nil
}

// GetPhySettingsCatalogue answers the catalogue of PHY's settings.
func (m *Module) GetPhySettingsCatalogue(_ context.Context, _ api.GetPhySettingsCatalogue) (api.PhySettingsCatalogue, error) {
	cat := application.PhySettingsCatalogue()
	out := api.PhySettingsCatalogue{Version: cat.Version(), Table: cat.Table()}
	for _, it := range cat.Items {
		item := api.PhySettingItem{Key: it.Key, TitleZH: it.TitleZH, TitleEN: it.TitleEN, Default: it.Default, DefaultParam: it.DefaultParam,
			InternalControl: it.Control, Explanation: it.Explanation}
		for _, v := range it.Values {
			value := api.PhySettingValue{ID: v.ID, TitleZH: v.TitleZH, TitleEN: v.TitleEN}
			if v.Param != nil {
				value.ParamUnit, value.ParamMax = v.Param.Unit, v.Param.Max
			}
			item.Values = append(item.Values, value)
		}
		out.Items = append(out.Items, item)
	}
	return out, nil
}
