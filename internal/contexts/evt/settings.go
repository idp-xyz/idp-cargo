package evt

import (
	"context"
	"fmt"
	"time"

	"go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	"go.idp.xyz/idp-cargo/internal/contexts/evt/internal/application"
	"go.idp.xyz/idp-cargo/internal/foundation/settings"
)

// EVT V2.145: EVT's settings, as PHY's (V2.120). The commands carry no business time: EVT records its own clock.

var (
	_ api.SettingsCommands = (*Module)(nil)
	_ api.SettingsQueries  = (*Module)(nil)
)

// settingsCommand names the command's kind in what is hashed: a refusal and a cancellation carry the same fields, and
// one must not answer the other's receipt.
func (m *Module) settingsCommand(tenant, actor, commandID, changeID string, action string, payload any) application.SettingsCommand {
	return application.SettingsCommand{Scope: application.Scope{TenantID: tenant, ActorID: actor}, CommandID: commandID, ChangeID: changeID, Action: action,
		Payload: struct {
			Kind    string
			Command any
		}{fmt.Sprintf("%T", payload), payload}}
}

func settingsReceipt(r application.Receipt, err error) (api.EvtSettingsReceipt, error) {
	if err != nil {
		return api.EvtSettingsReceipt{}, wrap(err)
	}
	return api.EvtSettingsReceipt{CommandID: r.CommandID, ChangeID: r.SettingsChangeID, NewRevision: int64(r.Revision), SettingsVersion: r.SettingsVersion}, nil
}

// ProposeEvtSettingsChange proposes a change set of EVT's settings.
func (m *Module) ProposeEvtSettingsChange(ctx context.Context, cmd api.ProposeEvtSettingsChange) (api.EvtSettingsReceipt, error) {
	if cmd.EffectiveAt.Year() > 9000 { // beyond what a command's payload can be hashed with, and beyond any limit
		return api.EvtSettingsReceipt{}, wrap(settings.Refuse(settings.ErrEffective, "the effective time is more than a year after now; choose a nearer time"))
	}
	entries := make([]settings.Entry, len(cmd.Entries))
	for i, e := range cmd.Entries {
		entries[i] = settings.Entry{Scope: settings.Scope{Kind: e.ScopeKind, ID: e.ScopeID}, Key: e.Key, Value: e.Value, Param: e.Param}
	}
	r, err := m.deps(cmd.TenantID, cmd.CommandID).ProposeSettings(ctx, m.settingsCommand(cmd.TenantID, cmd.ActorID, cmd.CommandID, cmd.ChangeID,
		api.ActionConfigureSettings, cmd), entries, cmd.Reason, stored(cmd.EffectiveAt))
	return settingsReceipt(r, err)
}

// ApproveEvtSettingsChange approves a change set that waits for a second person.
func (m *Module) ApproveEvtSettingsChange(ctx context.Context, cmd api.ApproveEvtSettingsChange) (api.EvtSettingsReceipt, error) {
	r, err := m.deps(cmd.TenantID, cmd.CommandID).ApproveSettings(ctx, m.settingsCommand(cmd.TenantID, cmd.ActorID, cmd.CommandID, cmd.ChangeID,
		api.ActionApproveSettings, cmd))
	return settingsReceipt(r, err)
}

// RefuseEvtSettingsChange refuses a change set that waits for approval.
func (m *Module) RefuseEvtSettingsChange(ctx context.Context, cmd api.RefuseEvtSettingsChange) (api.EvtSettingsReceipt, error) {
	r, err := m.deps(cmd.TenantID, cmd.CommandID).RefuseSettings(ctx, m.settingsCommand(cmd.TenantID, cmd.ActorID, cmd.CommandID, cmd.ChangeID,
		api.ActionApproveSettings, cmd), cmd.Reason)
	return settingsReceipt(r, err)
}

// CancelEvtSettingsChange cancels a change set that is not in force yet: a holder of ConfigureSettings cancels as the
// configurer, else a holder of ApproveSettings as the approver.
func (m *Module) CancelEvtSettingsChange(ctx context.Context, cmd api.CancelEvtSettingsChange) (api.EvtSettingsReceipt, error) {
	action, role := api.ActionConfigureSettings, "CONFIGURER"
	if m.auth != nil && m.auth.AuthorizeEvidenceAction(ctx, cmd.TenantID, cmd.ActorID, api.ActionConfigureSettings, application.SubjectSettings, cmd.ChangeID) != nil {
		action, role = api.ActionApproveSettings, "APPROVER"
	}
	r, err := m.deps(cmd.TenantID, cmd.CommandID).CancelSettings(ctx, m.settingsCommand(cmd.TenantID, cmd.ActorID, cmd.CommandID, cmd.ChangeID,
		action, cmd), cmd.Reason, role)
	return settingsReceipt(r, err)
}

// GetEvtSettings answers the settings in force at a time.
func (m *Module) GetEvtSettings(ctx context.Context, q api.GetEvtSettings) (api.EvtSettings, error) {
	in, err := m.queries(q.TenantID).SettingsAt(ctx, q.TenantID, stored(q.AsOf))
	if err != nil {
		return api.EvtSettings{}, wrap(err)
	}
	out := api.EvtSettings{TenantID: q.TenantID, AsOf: in.At, Version: in.Version}
	for _, it := range application.EvtSettingsCatalogue().Items {
		s := in.Config[it.Key]
		out.Items = append(out.Items, api.EvtSetting{Key: it.Key, Value: s.Value, Param: s.Param, Default: !s.Set, ChangeID: s.ChangeID})
	}
	return out, nil
}

// ListEvtSettingsChanges answers the tenant's change sets with their history.
func (m *Module) ListEvtSettingsChanges(ctx context.Context, q api.ListEvtSettingsChanges) ([]api.EvtSettingsChange, error) {
	sets, now, err := m.queries(q.TenantID).SettingsChanges(ctx, q.TenantID)
	if err != nil {
		return nil, wrap(err)
	}
	at := func(t time.Time) *time.Time { return &t }
	out := []api.EvtSettingsChange{}
	for _, c := range sets {
		v := api.EvtSettingsChange{ChangeID: c.ID, Status: string(c.Status(now)), Reason: c.Reason, Loosening: c.Loosening, ProposedBy: c.By,
			ProposedAt: c.At, EffectiveAt: c.Effective}
		for _, e := range c.Entries {
			v.Entries = append(v.Entries, api.EvtSettingEntry{ScopeKind: e.Scope.Kind, ScopeID: e.Scope.ID, Key: e.Key, Value: e.Value, Param: e.Param})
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

// GetEvtSettingsCatalogue answers the catalogue of EVT's settings.
func (m *Module) GetEvtSettingsCatalogue(_ context.Context, _ api.GetEvtSettingsCatalogue) (api.EvtSettingsCatalogue, error) {
	cat := application.EvtSettingsCatalogue()
	out := api.EvtSettingsCatalogue{Version: cat.Version(), Table: cat.Table()}
	for _, it := range cat.Items {
		item := api.EvtSettingItem{Key: it.Key, TitleZH: it.TitleZH, TitleEN: it.TitleEN, Default: it.Default, DefaultParam: it.DefaultParam,
			InternalControl: it.Control, Explanation: it.Explanation}
		for _, v := range it.Values {
			value := api.EvtSettingValue{ID: v.ID, TitleZH: v.TitleZH, TitleEN: v.TitleEN}
			if v.Param != nil {
				value.ParamUnit, value.ParamMax = v.Param.Unit, v.Param.Max
			}
			item.Values = append(item.Values, value)
		}
		out.Items = append(out.Items, item)
	}
	return out, nil
}

// stored truncates to the microsecond precision of timestamptz.
func stored(t time.Time) time.Time {
	if t.IsZero() {
		return t
	}
	return t.UTC().Truncate(time.Microsecond)
}
