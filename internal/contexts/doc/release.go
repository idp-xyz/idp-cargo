package doc

import (
	"context"
	"time"

	"go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	"go.idp.xyz/idp-cargo/internal/contexts/doc/internal/adapters/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/doc/internal/application"
	"go.idp.xyz/idp-cargo/internal/contexts/doc/internal/domain"
)

// DOC V2.154: the cargo release cases (验收标准_阶段7_报关与舱单.md 二十).

var (
	_ api.ReleaseCommands = (*Module)(nil)
	_ api.ReleaseQueries  = (*Module)(nil)
)

// WithReleaseSources gives DOC the platform's customs answer for release cases (V2.154): set once CUS is built.
func (m *Module) WithReleaseSources(s api.ReleaseSources) *Module {
	m.releases = s
	return m
}

// WithScreeningGate gives DOC CUS's screening gate (V2.156): set once CUS is built.
func (m *Module) WithScreeningGate(s api.ScreeningGateSource) *Module {
	m.screening = s
	return m
}

// screeningGate is the platform's screening gate; none lets everything go.
type screeningGate struct{ s api.ScreeningGateSource }

func (g screeningGate) Clearance(ctx context.Context, tenant domain.TenantID, orders, parties []string, at time.Time) (application.ScreeningClearance, error) {
	if g.s == nil {
		return application.ScreeningClearance{}, nil
	}
	enabled, blocked, err := g.s.ScreeningClearance(ctx, string(tenant), orders, parties, at)
	return application.ScreeningClearance{Enabled: enabled, Blocked: blocked}, err
}

// releaseCustoms is the platform's customs answer; none answers UNKNOWN.
type releaseCustoms struct{ s api.ReleaseSources }

func (c releaseCustoms) CustomsRelease(ctx context.Context, tenant, shipment string, at time.Time) (string, string, error) {
	if c.s == nil {
		return api.ResultUnknown, "no customs source answers DOC", nil
	}
	return c.s.CustomsRelease(ctx, tenant, shipment, at)
}

type releaseRequest struct {
	Command string
	Request any
}

func (m *Module) releaseCommand(id, tenant, actor, action, subject string, expected int64, at time.Time, payload any) application.Command {
	return m.command(id, tenant, actor, action, subject, expected, at, releaseRequest{action, payload})
}

func (m *Module) released(ctx context.Context, tenant string, r application.Receipt, err error) (api.ReleaseResult, error) {
	if err != nil {
		return api.ReleaseResult{}, classify(err)
	}
	out := api.ReleaseResult{CommandID: r.CommandID, CaseID: r.SubjectID, Revision: r.NewRevision}
	if x, _, err := m.reads(tenant).ReleaseCase(ctx, postgres.ReleaseStore{DB: m.db}, domain.TenantID(tenant), r.SubjectID); err == nil {
		out.Phase = x.Phase(m.clock.Now())
	}
	return out, nil
}

func (m *Module) OpenCargoRelease(ctx context.Context, cmd api.OpenCargoRelease) (api.ReleaseResult, error) {
	r, err := m.deps(cmd.TenantID, cmd.CommandID).OpenRelease(ctx, m.releaseCommand(cmd.CommandID, cmd.TenantID, cmd.ActorID, api.ActionOpenCargoRelease,
		cmd.CaseID, 0, cmd.OccurredAt, cmd), domain.DocumentID(cmd.DocumentID))
	return m.released(ctx, cmd.TenantID, r, err)
}

func (m *Module) CheckCargoRelease(ctx context.Context, cmd api.CheckCargoRelease) (api.ReleaseResult, error) {
	r, err := m.deps(cmd.TenantID, cmd.CommandID).CheckRelease(ctx, m.releaseCommand(cmd.CommandID, cmd.TenantID, cmd.ActorID, api.ActionCheckCargoRelease,
		cmd.CaseID, cmd.ExpectedRevision, cmd.OccurredAt, cmd))
	return m.released(ctx, cmd.TenantID, r, err)
}

// OverrideCargoReleaseCredit asks for OverrideCreditCheck alone, granted by name: the finance manager writes it, who does
// not run the case (the owner's thirty-fifth decision 1; until V2.192 it asked for CheckCargoRelease too, which only the
// documents staff have).
func (m *Module) OverrideCargoReleaseCredit(ctx context.Context, cmd api.OverrideCargoReleaseCredit) (api.ReleaseResult, error) {
	r, err := m.deps(cmd.TenantID, cmd.CommandID).OverrideReleaseCredit(ctx, m.releaseCommand(cmd.CommandID, cmd.TenantID, cmd.ActorID,
		api.ActionOverrideCreditCheck, cmd.CaseID, cmd.ExpectedRevision, cmd.OccurredAt, cmd), cmd.Reason)
	return m.released(ctx, cmd.TenantID, r, err)
}

func (m *Module) AuthorizeCargoRelease(ctx context.Context, cmd api.AuthorizeCargoRelease) (api.ReleaseResult, error) {
	var until time.Time
	if cmd.ValidUntil != nil {
		until = stored(*cmd.ValidUntil)
	}
	r, err := m.deps(cmd.TenantID, cmd.CommandID).AuthorizeRelease(ctx, m.releaseCommand(cmd.CommandID, cmd.TenantID, cmd.ActorID,
		api.ActionAuthorizeCargoRelease, cmd.CaseID, cmd.ExpectedRevision, cmd.OccurredAt, cmd), application.ReleaseAuthorizing{AgentPartyID: cmd.AgentPartyID,
		ReleaseTo: cmd.ReleaseTo, ValidUntil: until, Channel: cmd.Channel})
	return m.released(ctx, cmd.TenantID, r, err)
}

func (m *Module) RevokeCargoRelease(ctx context.Context, cmd api.RevokeCargoRelease) (api.ReleaseResult, error) {
	r, err := m.deps(cmd.TenantID, cmd.CommandID).RevokeRelease(ctx, m.releaseCommand(cmd.CommandID, cmd.TenantID, cmd.ActorID, api.ActionRevokeCargoRelease,
		cmd.CaseID, cmd.ExpectedRevision, cmd.OccurredAt, cmd), cmd.Reason, cmd.Channel)
	return m.released(ctx, cmd.TenantID, r, err)
}

func (m *Module) RecordCargoReleaseSending(ctx context.Context, cmd api.RecordCargoReleaseSending) (api.ReleaseResult, error) {
	r, err := m.deps(cmd.TenantID, cmd.CommandID).RecordReleaseSending(ctx, m.releaseCommand(cmd.CommandID, cmd.TenantID, cmd.ActorID,
		api.ActionRecordCargoReleaseSending, cmd.CaseID, cmd.ExpectedRevision, cmd.OccurredAt, cmd), cmd.SendingNo, cmd.Outcome, cmd.Reference)
	return m.released(ctx, cmd.TenantID, r, err)
}

func (m *Module) RecordCargoReleaseReport(ctx context.Context, cmd api.RecordCargoReleaseReport) (api.ReleaseResult, error) {
	r, err := m.deps(cmd.TenantID, cmd.CommandID).RecordReleaseReport(ctx, m.releaseCommand(cmd.CommandID, cmd.TenantID, cmd.ActorID,
		api.ActionRecordCargoReleaseReport, cmd.CaseID, cmd.ExpectedRevision, cmd.OccurredAt, cmd), domain.AgentReport{Kind: cmd.Kind, AuthorizationNo: cmd.AuthorizationNo,
		OriginalSerial: cmd.OriginalSerial, DeliveredTo: cmd.DeliveredTo, ReportedAt: stored(cmd.ReportedAt), EvidenceRef: cmd.EvidenceRef,
		EvidenceSHA256: cmd.EvidenceSHA256}, func(ctx context.Context) error {
		return m.reportEvidenceStored(ctx, cmd.TenantID, cmd.EvidenceRef, cmd.EvidenceSHA256)
	})
	return m.released(ctx, cmd.TenantID, r, err)
}

func (m *Module) CloseCargoRelease(ctx context.Context, cmd api.CloseCargoRelease) (api.ReleaseResult, error) {
	r, err := m.deps(cmd.TenantID, cmd.CommandID).CloseRelease(ctx, m.releaseCommand(cmd.CommandID, cmd.TenantID, cmd.ActorID, api.ActionCloseCargoRelease,
		cmd.CaseID, cmd.ExpectedRevision, cmd.OccurredAt, cmd), cmd.Reason)
	return m.released(ctx, cmd.TenantID, r, err)
}

func (m *Module) ReviewCargoReleases(ctx context.Context, cmd api.ReviewCargoReleases) (api.ReleaseResult, error) {
	r, err := m.deps(cmd.TenantID, cmd.CommandID).ReviewReleases(ctx, m.releaseCommand(cmd.CommandID, cmd.TenantID, cmd.ActorID,
		api.ActionReviewCargoReleases, cmd.ShipmentID, 0, cmd.OccurredAt, cmd))
	if err != nil {
		return api.ReleaseResult{}, classify(err)
	}
	out := api.ReleaseResult{CommandID: r.CommandID}
	if r.SubjectID != "" {
		out.Cases = splitIDs(r.SubjectID)
	}
	return out, nil
}

func splitIDs(s string) []string {
	var out []string
	start := 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == ',' {
			if i > start {
				out = append(out, s[start:i])
			}
			start = i + 1
		}
	}
	return out
}

func (m *Module) GetCargoRelease(ctx context.Context, q api.GetCargoRelease) (api.CargoRelease, error) {
	x, revision, err := m.reads(q.TenantID).ReleaseCase(ctx, postgres.ReleaseStore{DB: m.db}, domain.TenantID(q.TenantID), q.CaseID)
	if err != nil {
		return api.CargoRelease{}, classify(err)
	}
	return releaseView(x, revision, m.clock.Now()), nil
}

func (m *Module) releaseList(ctx context.Context, tenant string, list func(context.Context, postgres.ReleaseStore) ([]string, error),
	keep func(*domain.ReleaseCase) bool) ([]api.CargoRelease, error) {
	store := postgres.ReleaseStore{DB: m.db}
	xs, revisions, err := m.reads(tenant).ReleaseCases(ctx, store, domain.TenantID(tenant), func(ctx context.Context) ([]string, error) { return list(ctx, store) })
	if err != nil {
		return nil, classify(err)
	}
	now := m.clock.Now()
	out := []api.CargoRelease{}
	for i, x := range xs {
		if keep == nil || keep(x) {
			out = append(out, releaseView(x, revisions[i], now))
		}
	}
	return out, nil
}

func (m *Module) ListCargoReleasesOfDocument(ctx context.Context, q api.ListCargoReleasesOfDocument) ([]api.CargoRelease, error) {
	return m.releaseList(ctx, q.TenantID, func(ctx context.Context, s postgres.ReleaseStore) ([]string, error) {
		return s.OfDocument(ctx, domain.TenantID(q.TenantID), q.DocumentID)
	}, nil)
}

func (m *Module) ListCargoReleasesOfShipments(ctx context.Context, q api.ListCargoReleasesOfShipments) ([]api.CargoRelease, error) {
	if len(q.ShipmentIDs) == 0 || len(q.ShipmentIDs) > 100 {
		return nil, classify(application.ErrInvalidQuery)
	}
	return m.releaseList(ctx, q.TenantID, func(ctx context.Context, s postgres.ReleaseStore) ([]string, error) {
		return s.OfShipments(ctx, domain.TenantID(q.TenantID), q.ShipmentIDs)
	}, nil)
}

// ListCargoReleasesToRevoke lists the open cases whose conditions changed under an authorization in force (十九 2).
func (m *Module) ListCargoReleasesToRevoke(ctx context.Context, q api.ListCargoReleasesToRevoke) ([]api.CargoRelease, error) {
	limit := q.Limit
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	now := m.clock.Now()
	return m.releaseList(ctx, q.TenantID, func(ctx context.Context, s postgres.ReleaseStore) ([]string, error) {
		return s.Authorized(ctx, domain.TenantID(q.TenantID), limit)
	}, func(x *domain.ReleaseCase) bool { return x.Phase(now) == domain.PhaseConditionsChanged })
}

func (m *Module) RenderCargoReleaseSending(ctx context.Context, q api.RenderCargoReleaseSending) (api.RenderedRelease, error) {
	pdf, template, err := m.deps(q.TenantID, "").RenderReleaseSending(ctx, domain.TenantID(q.TenantID), q.CaseID, q.SendingNo)
	if err != nil {
		return api.RenderedRelease{}, classify(err)
	}
	return api.RenderedRelease{CaseID: q.CaseID, SendingNo: q.SendingNo, Template: template, PDF: pdf, SHA256: domain.Digest(pdf)}, nil
}

func releaseView(x *domain.ReleaseCase, revision int64, now time.Time) api.CargoRelease {
	st := x.State()
	out := api.CargoRelease{CaseID: st.CaseID, Revision: revision, Phase: x.Phase(now), DocumentID: string(st.DocumentID), Kind: string(st.Kind),
		ShipmentID: st.ShipmentID, LegalEntityID: st.LegalEntityID, ReleaseType: st.ReleaseType, OriginalCount: st.OriginalCount, Status: st.Status,
		CloseReason: st.CloseReason, OpenedBy: st.OpenedBy, OpenedAt: st.OpenedAt, Checks: []api.ReleaseCheckView{}, Overrides: []api.ReleaseOverrideView{},
		Authorizations: []api.ReleaseAuthorizationView{}, Sendings: []api.ReleaseSendingView{}, Reports: []api.ReleaseReportView{}}
	for _, c := range st.Checks {
		v := api.ReleaseCheckView{No: c.No, Version: c.Version, By: c.By, At: c.At}
		for _, k := range c.Conditions {
			v.Conditions = append(v.Conditions, api.ReleaseCondition{Condition: k.Condition, Result: k.Result, Basis: k.Basis})
		}
		out.Checks = append(out.Checks, v)
	}
	for _, o := range st.Overrides {
		out.Overrides = append(out.Overrides, api.ReleaseOverrideView{No: o.No, Reason: o.Reason, By: o.By, At: o.At})
	}
	for _, a := range st.Authorizations {
		v := api.ReleaseAuthorizationView{No: a.No, CheckNo: a.CheckNo, AgentPartyID: a.AgentPartyID, ReleaseTo: a.ReleaseTo, ValidUntil: a.ValidUntil,
			By: a.By, At: a.At}
		if r := a.Revocation; r != nil {
			v.RevokedAt, v.RevokedBy, v.RevokeReason, v.Late = r.At, r.By, r.Reason, x.LateRevocation(a)
		}
		out.Authorizations = append(out.Authorizations, v)
	}
	for _, s := range st.Sendings {
		v := api.ReleaseSendingView{No: s.No, Kind: s.Kind, AuthorizationNo: s.AuthorizationNo, RecipientPartyID: s.RecipientPartyID, Channel: s.Channel,
			Template: s.Template, PDFSHA256: s.PDFSHA256, Status: s.Status, By: s.By, At: s.At, Outcomes: []api.DispatchOutcome{}}
		for _, o := range s.Outcomes {
			v.Outcomes = append(v.Outcomes, api.DispatchOutcome{No: o.No, Outcome: o.Outcome, Reference: o.Reference, RecordedBy: o.By, RecordedAt: o.At})
		}
		out.Sendings = append(out.Sendings, v)
	}
	for _, p := range st.Reports {
		out.Reports = append(out.Reports, api.ReleaseReportView{No: p.No, Kind: p.Kind, AuthorizationNo: p.AuthorizationNo, OriginalSerial: p.OriginalSerial,
			DeliveredTo: p.DeliveredTo, ReportedAt: p.ReportedAt, EvidenceRef: p.EvidenceRef, EvidenceSHA256: p.EvidenceSHA256, By: p.By, At: p.At})
	}
	return out
}
