package cus

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"

	"go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	"go.idp.xyz/idp-cargo/internal/contexts/cus/internal/application"
	"go.idp.xyz/idp-cargo/internal/contexts/cus/internal/domain"
)

var (
	_ api.DeclarationCommands = (*Module)(nil)
	_ api.DeclarationQueries  = (*Module)(nil)
)

func declReceipt(r application.Receipt, err error) (api.DeclarationReceipt, error) {
	if err != nil {
		return api.DeclarationReceipt{}, wrap(err)
	}
	return api.DeclarationReceipt{CommandID: r.CommandID, DeclarationID: r.DeclarationID, Version: r.Version, SubmissionID: r.SubmissionID,
		NewRevision: r.Revision}, nil
}

func (m *Module) DraftExportDeclaration(ctx context.Context, cmd api.DraftExportDeclaration) (api.DeclarationReceipt, error) {
	return declReceipt(m.deps(cmd.TenantID, cmd.CommandID).DraftExportDeclaration(ctx, cmd))
}

func (m *Module) SaveDeclarationDraft(ctx context.Context, cmd api.SaveDeclarationDraft) (api.DeclarationReceipt, error) {
	return declReceipt(m.deps(cmd.TenantID, cmd.CommandID).SaveDeclarationDraft(ctx, cmd))
}

func (m *Module) PrepareDeclarationVersion(ctx context.Context, cmd api.PrepareDeclarationVersion) (api.DeclarationReceipt, error) {
	return declReceipt(m.deps(cmd.TenantID, cmd.CommandID).PrepareDeclarationVersion(ctx, cmd))
}

func (m *Module) HandOverDeclaration(ctx context.Context, cmd api.HandOverDeclaration) (api.DeclarationReceipt, error) {
	return declReceipt(m.deps(cmd.TenantID, cmd.CommandID).HandOverDeclaration(ctx, cmd))
}

func (m *Module) RecordHandOverOutcome(ctx context.Context, cmd api.RecordHandOverOutcome) (api.DeclarationReceipt, error) {
	return declReceipt(m.deps(cmd.TenantID, cmd.CommandID).RecordHandOverOutcome(ctx, cmd))
}

func (m *Module) GetExportDeclaration(ctx context.Context, q api.GetExportDeclaration) (api.ExportDeclaration, error) {
	qs := m.queries(q.TenantID)
	d, revision, err := qs.Declaration(ctx, q.TenantID, q.DeclarationID)
	if err != nil {
		return api.ExportDeclaration{}, wrap(err)
	}
	cl, err := qs.Clearance(ctx, q.TenantID, d.State().CaseID)
	if err != nil {
		return api.ExportDeclaration{}, wrap(err)
	}
	return withFiling(declarationView(d, revision), d, cl.DeclarationFiling(q.DeclarationID)), nil
}

func (m *Module) ListDeclarationsOfCase(ctx context.Context, q api.ListDeclarationsOfCase) ([]api.ExportDeclaration, error) {
	qs := m.queries(q.TenantID)
	ds, revisions, err := qs.DeclarationsOfCase(ctx, q.TenantID, q.CaseID)
	if err != nil {
		return nil, wrap(err)
	}
	cl, err := qs.Clearance(ctx, q.TenantID, q.CaseID)
	if err != nil {
		return nil, wrap(err)
	}
	out := make([]api.ExportDeclaration, 0, len(ds))
	for i, d := range ds {
		out = append(out, withFiling(declarationView(d, revisions[i]), d, cl.DeclarationFiling(d.State().DeclarationID)))
	}
	return out, nil
}

// version answers version no (0: the latest) of a declaration.
func (m *Module) version(ctx context.Context, tenant, id string, no int) (domain.DeclarationState, domain.Version, error) {
	d, _, err := m.queries(tenant).Declaration(ctx, tenant, id)
	if err != nil {
		return domain.DeclarationState{}, domain.Version{}, wrap(err)
	}
	st := d.State()
	if no == 0 {
		no = len(st.Versions)
	}
	if no < 1 || no > len(st.Versions) {
		return domain.DeclarationState{}, domain.Version{}, fmt.Errorf("%w: declaration %s has no version %d", api.ErrNotFound, id, no)
	}
	return st, st.Versions[no-1], nil
}

func (m *Module) GetDeclarationVersion(ctx context.Context, q api.GetDeclarationVersion) (api.DeclarationVersion, error) {
	st, v, err := m.version(ctx, q.TenantID, q.DeclarationID, q.Version)
	if err != nil {
		return api.DeclarationVersion{}, err
	}
	out := api.DeclarationVersion{DeclarationID: st.DeclarationID, Version: v.No, Status: string(v.Status), SHA256: v.SHA256, Reason: v.Reason,
		Header: headerView(v.Content.Header), Lines: linesView(v.Content.Lines), Changes: []api.Change{}, Problems: []string{},
		Document:  api.SourceDocument{DocumentID: v.Content.Document.DocumentID, Version: v.Content.Document.Version, SHA256: v.Content.Document.SHA256},
		DraftedBy: v.DraftedBy, DraftedAt: v.DraftedAt, PreparedBy: v.PreparedBy, PreparedAt: v.PreparedAt}
	if v.No > 1 {
		for _, c := range domain.Changes(st.Versions[v.No-2].Content, v.Content) {
			out.Changes = append(out.Changes, api.Change{Field: c.Field, From: c.From, To: c.To})
		}
	}
	if v.Status == domain.VersionDraft {
		out.Problems = append(out.Problems, domain.Problems(v.Content)...)
	}
	return out, nil
}

func (m *Module) RenderDeclarationVersion(ctx context.Context, q api.RenderDeclarationVersion) (api.RenderedDeclaration, error) {
	st, v, err := m.version(ctx, q.TenantID, q.DeclarationID, q.Version)
	if err != nil {
		return api.RenderedDeclaration{}, err
	}
	pdf, template, err := m.renderer.Render(st, v.No)
	if err != nil {
		return api.RenderedDeclaration{}, wrap(err)
	}
	sum := sha256.Sum256(pdf)
	return api.RenderedDeclaration{DeclarationID: st.DeclarationID, Version: v.No, Status: string(v.Status), Template: template, PDF: pdf,
		SHA256: hex.EncodeToString(sum[:])}, nil
}

func declarationView(d *domain.Declaration, revision int64) api.ExportDeclaration {
	st := d.State()
	out := api.ExportDeclaration{DeclarationID: st.DeclarationID, Revision: revision, Status: d.Status(), CaseID: st.CaseID, ShipmentID: st.ShipmentID,
		Versions: []api.VersionRow{}, HandOvers: []api.HandOver{}, CreatedBy: st.CreatedBy, CreatedAt: st.CreatedAt}
	for _, v := range st.Versions {
		out.Versions = append(out.Versions, api.VersionRow{Version: v.No, Status: string(v.Status), SHA256: v.SHA256, Reason: v.Reason, DraftedBy: v.DraftedBy,
			DraftedAt: v.DraftedAt, PreparedBy: v.PreparedBy, PreparedAt: v.PreparedAt})
	}
	for _, s := range st.Submissions {
		h := api.HandOver{SubmissionID: s.SubmissionID, Version: s.Version, Channel: "BROKER", BrokerPartyID: s.BrokerPartyID, BrokerCustomsCode: s.BrokerCustomsCode,
			CapabilityVersion: s.CapabilityVersion, Status: string(s.Status), PDFSHA256: s.PDFSHA256, BlockReason: s.BlockReason, SentBy: s.SentBy,
			SentAt: s.SentAt, Outcomes: []api.HandOverOutcome{}}
		for _, o := range s.Outcomes {
			h.Outcomes = append(h.Outcomes, api.HandOverOutcome{No: o.No, Outcome: string(o.Outcome), EvidenceRef: o.EvidenceRef, EvidenceSHA256: o.EvidenceSHA256,
				Reason: o.Reason, RecordedBy: o.RecordedBy, RecordedAt: o.RecordedAt})
		}
		out.HandOvers = append(out.HandOvers, h)
	}
	return out
}

func field(f domain.Field) api.Field { return api.Field{Value: f.Value, Source: f.Source} }

func headerView(h domain.Header) api.DeclarationHeader {
	return api.DeclarationHeader{ExporterCode: field(h.ExporterCode), ExporterName: field(h.ExporterName), ProductionUnitCode: field(h.ProductionUnitCode),
		ProductionUnitName: field(h.ProductionUnitName), DeclaringUnitCode: field(h.DeclaringUnitCode), DeclaringUnitName: field(h.DeclaringUnitName),
		OverseasConsignee: field(h.OverseasConsignee), OverseasConsigneeAEO: field(h.OverseasConsigneeAEO), CustomsOfExit: field(h.CustomsOfExit),
		TransportMode: field(h.TransportMode), Conveyance: field(h.Conveyance), Voyage: field(h.Voyage), BillNumber: field(h.BillNumber),
		TradeMode: field(h.TradeMode), TradeCountry: field(h.TradeCountry), DestinationCountry: field(h.DestinationCountry),
		PortOfLoading: field(h.PortOfLoading), PortOfDischarge: field(h.PortOfDischarge), Packs: field(h.Packs), PackageType: field(h.PackageType),
		GrossKg: field(h.GrossKg), NetKg: field(h.NetKg), TransactionMode: field(h.TransactionMode), Incoterms: field(h.Incoterms),
		Currency: field(h.Currency), TotalAmount: field(h.TotalAmount), Freight: field(h.Freight), Insurance: field(h.Insurance), Marks: field(h.Marks)}
}

func linesView(ls []domain.Line) []api.GoodsLine {
	out := make([]api.GoodsLine, 0, len(ls))
	for _, l := range ls {
		out = append(out, api.GoodsLine{LineNo: l.LineNo, HSCode: l.HSCode, Name: l.Name, Elements: l.Elements, Quantity: l.Quantity, Unit: l.Unit,
			LegalQuantity: l.LegalQuantity, LegalUnit: l.LegalUnit, Packs: l.Packs, GrossKg: l.GrossKg, NetKg: l.NetKg, UnitPrice: l.UnitPrice,
			Total: l.Total, Currency: l.Currency, Origin: l.Origin, Destination: l.Destination, SourceOfGoods: l.SourceOfGoods})
	}
	return out
}
