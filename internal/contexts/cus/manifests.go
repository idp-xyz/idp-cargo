package cus

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	"go.idp.xyz/idp-cargo/internal/contexts/cus/internal/application"
	"go.idp.xyz/idp-cargo/internal/contexts/cus/internal/domain"
)

var (
	_ api.ManifestCommands = (*Module)(nil)
	_ api.ManifestQueries  = (*Module)(nil)
)

func manifestResult(r application.Receipt, err error) (api.ManifestResult, error) {
	if err != nil && !(r.Blocked && r.ManifestID != "") {
		return api.ManifestResult{}, wrap(err)
	}
	out := api.ManifestResult{CommandID: r.CommandID, ManifestID: r.ManifestID, Version: r.Version, SubmissionID: r.SubmissionID, ReceiptID: r.ReceiptID,
		NewRevision: r.Revision}
	if strings.Contains(r.ManifestID, ",") || r.Revision == 0 && r.ManifestID != "" {
		out.Manifests, out.ManifestID = strings.Split(r.ManifestID, ","), ""
	}
	return out, wrap(err)
}

func (m *Module) ReconcileHouseManifests(ctx context.Context, cmd api.ReconcileHouseManifests) (api.ManifestResult, error) {
	return manifestResult(m.deps(cmd.TenantID, cmd.CommandID).ReconcileHouseManifests(ctx, cmd))
}

func (m *Module) PrepareHouseManifest(ctx context.Context, cmd api.PrepareHouseManifest) (api.ManifestResult, error) {
	return manifestResult(m.deps(cmd.TenantID, cmd.CommandID).PrepareHouseManifest(ctx, cmd))
}

func (m *Module) HandOverHouseManifest(ctx context.Context, cmd api.HandOverHouseManifest) (api.ManifestResult, error) {
	return manifestResult(m.deps(cmd.TenantID, cmd.CommandID).HandOverHouseManifest(ctx, cmd))
}

func (m *Module) RecordManifestOutcome(ctx context.Context, cmd api.RecordManifestOutcome) (api.ManifestResult, error) {
	return manifestResult(m.deps(cmd.TenantID, cmd.CommandID).RecordManifestOutcome(ctx, cmd))
}

func (m *Module) RecordManifestReceipt(ctx context.Context, cmd api.RecordManifestReceipt) (api.ManifestResult, error) {
	return manifestResult(m.deps(cmd.TenantID, cmd.CommandID).RecordManifestReceipt(ctx, cmd))
}

func (m *Module) VerifyManifestReceipt(ctx context.Context, cmd api.VerifyManifestReceipt) (api.ManifestResult, error) {
	return manifestResult(m.deps(cmd.TenantID, cmd.CommandID).VerifyManifestReceipt(ctx, cmd))
}

func (m *Module) DisputeManifestReceipt(ctx context.Context, cmd api.DisputeManifestReceipt) (api.ManifestResult, error) {
	return manifestResult(m.deps(cmd.TenantID, cmd.CommandID).DisputeManifestReceipt(ctx, cmd))
}

func (m *Module) GetHouseManifest(ctx context.Context, q api.GetHouseManifest) (api.HouseManifest, error) {
	x, revision, err := m.queries(q.TenantID).Manifest(ctx, q.TenantID, q.ManifestID)
	if err != nil {
		return api.HouseManifest{}, wrap(err)
	}
	due, err := application.ManifestLimit(ctx, m.manifest, x)
	if err != nil {
		return api.HouseManifest{}, wrap(err)
	}
	out := manifestView(x, revision)
	out.DeadlineAt, out.DeadlineSource = due.At, due.Source
	out.NoDeadline, out.NoDeadlineBookings, out.DeadlineNoLaterThan = due.Unknown, due.Bookings, due.NoLaterThan
	if out.Status == api.ManifestOpen && out.Level == api.LevelL1 {
		if out.ExportDeclaration, err = m.queries(q.TenantID).ExportDeclaration(ctx, q.TenantID, out.ShipmentID); err != nil {
			return api.HouseManifest{}, wrap(err)
		}
	}
	return out, nil
}

func (m *Module) manifests(ctx context.Context, tenant, document string, limit int, shipments []string) ([]api.HouseManifest, error) {
	xs, revisions, err := m.queries(tenant).ManifestsOf(ctx, tenant, document, limit, shipments)
	if err != nil {
		return nil, wrap(err)
	}
	out := make([]api.HouseManifest, 0, len(xs))
	for i, x := range xs {
		out = append(out, manifestView(x, revisions[i]))
	}
	return out, nil
}

func (m *Module) ListHouseManifestsOfDocument(ctx context.Context, q api.ListHouseManifestsOfDocument) ([]api.HouseManifest, error) {
	return m.manifests(ctx, q.TenantID, q.DocumentID, 0, nil)
}

// ListHouseManifestsOfShipments lists the shipments' house manifests, open or ended (V2.153).
func (m *Module) ListHouseManifestsOfShipments(ctx context.Context, q api.ListHouseManifestsOfShipments) ([]api.HouseManifest, error) {
	if q.ShipmentIDs == nil {
		q.ShipmentIDs = []string{}
	}
	return m.manifests(ctx, q.TenantID, "", 0, q.ShipmentIDs)
}

// ListHouseManifestsToUpdate lists the house manifests with a draft for the documents staff (the to-do).
func (m *Module) ListHouseManifestsToUpdate(ctx context.Context, q api.ListHouseManifestsToUpdate) ([]api.HouseManifest, error) {
	limit := q.Limit
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	return m.manifests(ctx, q.TenantID, "", limit, nil)
}

func (m *Module) RenderHouseManifestVersion(ctx context.Context, q api.RenderHouseManifestVersion) (api.RenderedManifest, error) {
	x, _, err := m.queries(q.TenantID).Manifest(ctx, q.TenantID, q.ManifestID)
	if err != nil {
		return api.RenderedManifest{}, wrap(err)
	}
	no := q.Version
	if no == 0 {
		no = x.Latest().No
	}
	pdf, template, err := m.renderer.RenderManifest(x.State(), no)
	if err != nil {
		return api.RenderedManifest{}, wrap(application.ErrUnknownManifest)
	}
	sum := sha256.Sum256(pdf)
	return api.RenderedManifest{ManifestID: q.ManifestID, Version: no, Template: template, PDF: pdf, SHA256: hex.EncodeToString(sum[:])}, nil
}

func manifestParty(p domain.ManifestParty) api.ManifestParty {
	return api.ManifestParty{Name: p.Name, Address: p.Address, Country: p.Country, Code: p.Code, Phone: p.Phone, ToOrder: p.ToOrder}
}

func manifestView(x *domain.Manifest, revision int64) api.HouseManifest {
	st := x.State()
	out := api.HouseManifest{ManifestID: st.ManifestID, Revision: revision, Status: string(st.Status), FilingStatus: x.FilingStatus(), NeedsUpdate: x.NeedsUpdate(), ToHandOver: x.ToHandOver(),
		DocumentID: st.DocumentID, MasterNumber: st.Versions[0].Content.MasterNumber, ShipmentID: st.ShipmentID, LegalEntityID: st.LegalEntityID,
		Level: string(st.Level), EndReason: st.EndReason, Versions: []api.ManifestVersion{}, HandOvers: []api.ManifestHandOver{}, Receipts: []api.CustomsReceipt{},
		CreatedAt: st.CreatedAt}
	for _, v := range st.Versions {
		c := v.Content
		mv := api.ManifestVersion{Version: v.No, Purpose: string(v.Purpose), Status: string(v.Status), SHA256: v.SHA256, Reason: v.Reason,
			DraftedBy: v.DraftedBy, DraftedAt: v.DraftedAt, PreparedBy: v.PreparedBy,
			PreparedAt: v.PreparedAt, Content: api.ManifestContent{DocumentKind: c.DocumentKind, Mode: c.Mode, HouseNumber: c.HouseNumber,
				MasterNumber: c.MasterNumber, Shipper: manifestParty(c.Shipper), Consignee: manifestParty(c.Consignee), Packs: c.Packs, PackageType: c.PackageType,
				GrossKg: domain.Kg(c.GrossGrams), Description: c.Description, PortOfLoading: c.PortOfLoading, PortOfDischarge: c.PortOfDischarge,
				Conveyance: c.Conveyance, Voyage: c.Voyage, DocumentID: c.Document.DocumentID, DocumentVersion: c.Document.Version}}
		if c.Notify != nil {
			n := manifestParty(*c.Notify)
			mv.Content.Notify = &n
		}
		if v.Purpose == domain.PurposeFile && v.Status == domain.VersionDraft {
			mv.Problems, mv.Reminders = domain.ManifestProblems(c), domain.ManifestReminders(c)
		}
		out.Versions = append(out.Versions, mv)
	}
	for _, s := range st.Submissions {
		h := api.ManifestHandOver{SubmissionID: s.SubmissionID, Version: s.Version, TransmitterPartyID: s.BrokerPartyID, TransmitterCode: s.BrokerCustomsCode,
			CapabilityVersion: s.CapabilityVersion, Status: string(s.Status), PDFSHA256: s.PDFSHA256, BlockReason: s.BlockReason, DeadlineAt: s.Deadline.At,
			DeadlineSource: s.Deadline.Source, DeadlineNoLaterThan: s.Deadline.NoLaterThan, SentBy: s.SentBy, SentAt: s.SentAt, Outcomes: []api.HandOverOutcome{}}
		if s.Change != nil {
			h.Change = &api.ChangeApplication{Situation: s.Change.Situation, EvidenceRef: s.Change.EvidenceRef, EvidenceSHA256: s.Change.EvidenceSHA256}
		}
		for _, o := range s.Outcomes {
			h.Outcomes = append(h.Outcomes, api.HandOverOutcome{No: o.No, Outcome: string(o.Outcome), EvidenceRef: o.EvidenceRef, EvidenceSHA256: o.EvidenceSHA256,
				Reason: o.Reason, RecordedBy: o.RecordedBy, RecordedAt: o.RecordedAt})
		}
		out.HandOvers = append(out.HandOvers, h)
	}
	for _, r := range st.Receipts {
		out.Receipts = append(out.Receipts, receiptView(r))
	}
	return out
}
