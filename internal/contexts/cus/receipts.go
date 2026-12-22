package cus

import (
	"context"
	"errors"
	"slices"

	"go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	"go.idp.xyz/idp-cargo/internal/contexts/cus/internal/application"
	"go.idp.xyz/idp-cargo/internal/contexts/cus/internal/domain"
)

var (
	_ api.ReceiptCommands = (*Module)(nil)
	_ api.ReceiptQueries  = (*Module)(nil)
)

// receiptResult answers a receipt command with the receipt's status and the release evidence in force, as read once
// the command committed.
func (m *Module) receiptResult(ctx context.Context, tenant string, r application.Receipt, err error) (api.CustomsReceiptResult, error) {
	if err != nil {
		return api.CustomsReceiptResult{}, wrap(err)
	}
	out := api.CustomsReceiptResult{CommandID: r.CommandID, CaseID: r.CaseID, ReceiptID: r.ReceiptID, NewRevision: r.Revision}
	cl, err := m.queries(tenant).Clearance(ctx, tenant, r.CaseID)
	if err != nil {
		return api.CustomsReceiptResult{}, wrap(err)
	}
	if got, ok := cl.Receipt(r.ReceiptID); ok {
		out.Status = string(got.Status())
	}
	if vs := cl.Releases(); len(vs) > 0 {
		out.ReleaseVersion, out.ReleaseStatus = vs[len(vs)-1].Version, string(vs[len(vs)-1].Status)
	}
	return out, nil
}

func (m *Module) RecordCustomsReceipt(ctx context.Context, cmd api.RecordCustomsReceipt) (api.CustomsReceiptResult, error) {
	r, err := m.deps(cmd.TenantID, cmd.CommandID).RecordCustomsReceipt(ctx, cmd)
	return m.receiptResult(ctx, cmd.TenantID, r, err)
}

func (m *Module) VerifyCustomsReceipt(ctx context.Context, cmd api.VerifyCustomsReceipt) (api.CustomsReceiptResult, error) {
	r, err := m.deps(cmd.TenantID, cmd.CommandID).VerifyCustomsReceipt(ctx, cmd)
	return m.receiptResult(ctx, cmd.TenantID, r, err)
}

func (m *Module) DisputeCustomsReceipt(ctx context.Context, cmd api.DisputeCustomsReceipt) (api.CustomsReceiptResult, error) {
	r, err := m.deps(cmd.TenantID, cmd.CommandID).DisputeCustomsReceipt(ctx, cmd)
	return m.receiptResult(ctx, cmd.TenantID, r, err)
}

func (m *Module) ListCustomsReceipts(ctx context.Context, q api.ListCustomsReceipts) (api.CaseReceipts, error) {
	cl, err := m.queries(q.TenantID).Clearance(ctx, q.TenantID, q.CaseID)
	if err != nil {
		return api.CaseReceipts{}, wrap(err)
	}
	status, held := cl.CaseStatus()
	out := api.CaseReceipts{CaseID: q.CaseID, Status: string(status), Held: held, Receipts: []api.CustomsReceipt{},
		ReleaseNow: releaseView(cl.Case().ShipmentID, cl.Releases(), cl.Receipts())}
	if cl.Case().Filer == domain.FilerExporter {
		for _, f := range cl.CaseFilings() {
			out.Filings = append(out.Filings, filingView(f))
		}
	}
	for _, r := range cl.Receipts() {
		out.Receipts = append(out.Receipts, receiptView(r))
	}
	return out, nil
}

func (m *Module) GetCustomsReceipt(ctx context.Context, q api.GetCustomsReceipt) (api.CustomsReceipt, error) {
	caseID, err := m.queries(q.TenantID).ReceiptCase(ctx, q.TenantID, q.ReceiptID)
	if err != nil {
		return api.CustomsReceipt{}, wrap(err)
	}
	cl, err := m.queries(q.TenantID).Clearance(ctx, q.TenantID, caseID)
	if err != nil {
		return api.CustomsReceipt{}, wrap(err)
	}
	r, ok := cl.Receipt(q.ReceiptID)
	if !ok {
		return api.CustomsReceipt{}, wrap(application.ErrUnknownReceipt)
	}
	return receiptView(r), nil
}

// GetCustomsRelease answers a shipment's release evidence: NONE when it has none.
func (m *Module) GetCustomsRelease(ctx context.Context, q api.GetCustomsRelease) (api.CustomsRelease, error) {
	qs := m.queries(q.TenantID)
	versions, err := qs.Releases(ctx, q.TenantID, q.ShipmentID)
	if err != nil {
		return api.CustomsRelease{}, wrap(err)
	}
	var receipts []domain.CustomsReceipt
	if n := len(versions); n > 0 {
		cl, err := qs.Clearance(ctx, q.TenantID, versions[n-1].CaseID)
		if err != nil {
			return api.CustomsRelease{}, wrap(err)
		}
		receipts = cl.Receipts()
	}
	return releaseView(q.ShipmentID, versions, receipts), nil
}

func receiptView(r domain.CustomsReceipt) api.CustomsReceipt {
	out := api.CustomsReceipt{ReceiptID: r.ReceiptID, Revision: r.Revision(), Status: string(r.Status()), CaseID: r.CaseID, DeclarationID: r.DeclarationID,
		SubmissionID: r.SubmissionID, Kind: string(r.Kind), Source: string(r.Source), MessageID: r.MessageID, CustomsAt: r.CustomsAt, UnifiedNo: r.UnifiedNo,
		DeclarationNo: r.DeclarationNo, BillNo: r.BillNo, EvidenceRef: r.EvidenceRef, EvidenceSHA256: r.EvidenceSHA256, Reason: r.Reason,
		RecordedBy: r.RecordedBy, ReceivedAt: r.ReceivedAt, Checks: []api.ReceiptCheck{}}
	for _, c := range r.Checks {
		out.Checks = append(out.Checks, api.ReceiptCheck{No: c.No, Outcome: string(c.Outcome), Reason: c.Reason, By: c.By, At: c.At})
	}
	return out
}

func filingView(f domain.FilingState) api.Filing {
	return api.Filing{SubmissionID: f.SubmissionID, Status: f.Status, Held: f.Held, HeldBy: f.HeldBy, DeclarationNo: f.DeclarationNo,
		UnifiedNo: f.UnifiedNo, ReleasedBy: f.ReleasedBy, Amendment: f.Amendment}
}

// releaseView makes a shipment's release evidence view; each version names the sources of the receipts it rests on.
func releaseView(shipment string, versions []domain.ReleaseEvidence, receipts []domain.CustomsReceipt) api.CustomsRelease {
	out := api.CustomsRelease{ShipmentID: shipment, Status: api.ReleaseNone, Versions: []api.ReleaseVersion{}}
	source := map[string]string{}
	for _, r := range receipts {
		source[r.ReceiptID] = string(r.Source)
	}
	for _, v := range versions {
		rv := api.ReleaseVersion{Version: v.Version, Status: string(v.Status), CaseID: v.CaseID, Level: string(v.Level), ReceiptIDs: append([]string{}, v.ReceiptIDs...),
			SubmissionID: v.SubmissionID, Sources: []string{}, DeclarationNumbers: append([]string{}, v.DeclarationNumbers...), Reason: v.Reason, IssuedBy: v.IssuedBy, IssuedAt: v.IssuedAt}
		for _, id := range v.ReceiptIDs {
			if s := source[id]; s != "" && !slices.Contains(rv.Sources, s) {
				rv.Sources = append(rv.Sources, s)
			}
		}
		out.Versions = append(out.Versions, rv)
		out.CaseID, out.Status, out.Version, out.Level = v.CaseID, string(v.Status), v.Version, string(v.Level)
	}
	return out
}

// withClearance gives a case's view the status its receipts make (V2.150).
func (m *Module) withClearance(ctx context.Context, tenant string, v api.CustomsCase) (api.CustomsCase, error) {
	cl, err := m.queries(tenant).Clearance(ctx, tenant, v.CaseID)
	if errors.Is(err, application.ErrMissingDependency) {
		return v, nil
	}
	if err != nil {
		return api.CustomsCase{}, wrap(err)
	}
	status, held := cl.CaseStatus()
	v.Status, v.Held = string(status), held
	return v, nil
}

// withFiling gives a declaration's view its last filing (V2.150); its status is the filing's while the filing is of its
// latest version and past the hand-over (accepted, released, cleared; rejected or withdrawn until a next version).
func withFiling(v api.ExportDeclaration, d *domain.Declaration, f domain.FilingState) api.ExportDeclaration {
	if f.Status == "" {
		return v
	}
	fv := filingView(f)
	v.Filing = &fv
	latest := d.Latest()
	for _, s := range d.State().Submissions {
		if s.SubmissionID == f.SubmissionID && s.Version == latest.No && latest.Status != domain.VersionDraft && f.Status != domain.FilingSubmitted {
			v.Status = f.Status
		}
	}
	return v
}
