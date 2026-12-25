package doc

import (
	"context"
	"fmt"
	"strings"

	"go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	"go.idp.xyz/idp-cargo/internal/contexts/doc/internal/adapters/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/doc/internal/application"
	"go.idp.xyz/idp-cargo/internal/contexts/doc/internal/domain"
	"go.idp.xyz/idp-cargo/internal/foundation/evidence"
)

var (
	_ api.CarrierCommands = (*Module)(nil)
	_ api.CarrierQueries  = (*Module)(nil)
)

// carrierRequest is what a carrier command's hash covers: its name too, as the commands that change a document at its
// revision have the same fields.
type carrierRequest struct {
	Command string
	Request any
}

func (m *Module) RecordCarrierDocument(ctx context.Context, cmd api.RecordCarrierDocument) (api.Receipt, error) {
	r, err := m.deps(cmd.TenantID, cmd.CommandID).RecordCarrier(ctx, m.command(cmd.CommandID, cmd.TenantID, cmd.ActorID, api.ActionRecordCarrierDocument,
		cmd.DocumentID, 0, cmd.OccurredAt, carrierRequest{api.ActionRecordCarrierDocument, cmd}), application.CarrierInput{MovementID: cmd.MovementID,
		Entered: domain.CarrierEntered{Release: cmd.Release, Originals: cmd.Originals, IssuePlace: cmd.IssuePlace, IssuedOn: cmd.IssuedOn,
			Evidence: domain.CarrierEvidence{SHA256: cmd.Evidence.SHA256, StorageID: cmd.Evidence.StorageID, MediaType: cmd.Evidence.MediaType,
				CapturedAt: stored(cmd.Evidence.CapturedAt)}},
		Check: func(ctx context.Context) error { return m.evidenceStored(ctx, cmd.TenantID, cmd.Evidence) }})
	return receipt(r, err)
}

// evidenceStored refuses a carrier document's evidence the store does not hold for DOC with that SHA-256 and media type,
// when DOC has a store (V2.186, 十七 3; as V2.183's review, M3, had SEA do).
func (m *Module) evidenceStored(ctx context.Context, tenant string, e api.CarrierEvidence) error {
	if m.evidence == nil {
		return nil
	}
	sha, media, module, found, err := m.evidence.EvidenceFile(ctx, tenant, e.StorageID)
	switch {
	case err != nil:
		return err
	case !found, module != "DOC", sha != e.SHA256, media != e.MediaType:
		return fmt.Errorf("%w: %w: evidence %s", api.ErrRejected, api.ErrEvidenceUnknown, e.StorageID)
	}
	return nil
}

// reportEvidenceStored refuses an agent's report whose evidence names a file of the platform's evidence store (EV-…) the
// store does not hold for DOC with that SHA-256 (V2.192, 二十三 5). Another reference is recorded as given.
func (m *Module) reportEvidenceStored(ctx context.Context, tenant, ref, digest string) error {
	if m.evidence == nil || !evidence.IsStorageID(strings.TrimSpace(ref)) {
		return nil
	}
	sha, _, module, found, err := m.evidence.EvidenceFile(ctx, tenant, strings.TrimSpace(ref))
	if err == nil && (!found || module != "DOC" || sha != digest) {
		err = fmt.Errorf("%w: %w: evidence %s", api.ErrRejected, api.ErrEvidenceUnknown, ref)
	}
	return err
}

func (m *Module) VerifyCarrierDocument(ctx context.Context, cmd api.VerifyCarrierDocument) (api.Receipt, error) {
	r, err := m.deps(cmd.TenantID, cmd.CommandID).VerifyCarrier(ctx, m.command(cmd.CommandID, cmd.TenantID, cmd.ActorID, api.ActionVerifyCarrierDocument,
		cmd.DocumentID, cmd.ExpectedRevision, cmd.OccurredAt, carrierRequest{api.ActionVerifyCarrierDocument, cmd}))
	return receipt(r, err)
}

func (m *Module) CancelCarrierDocument(ctx context.Context, cmd api.CancelCarrierDocument) (api.Receipt, error) {
	r, err := m.deps(cmd.TenantID, cmd.CommandID).CancelCarrier(ctx, m.command(cmd.CommandID, cmd.TenantID, cmd.ActorID, api.ActionCancelCarrierDocument,
		cmd.DocumentID, cmd.ExpectedRevision, cmd.OccurredAt, carrierRequest{api.ActionCancelCarrierDocument, cmd}), cmd.Reason)
	return receipt(r, err)
}

func (m *Module) GetCarrierDocument(ctx context.Context, q api.GetCarrierDocument) (api.CarrierDocument, error) {
	x, revision, err := m.reads(q.TenantID).CarrierDocument(ctx, postgres.CarrierStore{DB: m.db}, domain.TenantID(q.TenantID), q.DocumentID)
	if err != nil {
		return api.CarrierDocument{}, classify(err)
	}
	return carrierView(x, revision), nil
}

func (m *Module) FindCarrierDocumentByMovement(ctx context.Context, q api.FindCarrierDocumentByMovement) (api.CarrierDocument, error) {
	x, revision, err := m.reads(q.TenantID).CarrierDocumentOf(ctx, postgres.CarrierStore{DB: m.db}, domain.TenantID(q.TenantID), q.MovementID)
	if err != nil {
		return api.CarrierDocument{}, classify(err)
	}
	return carrierView(x, revision), nil
}

func carrierView(x *domain.CarrierDocument, revision int64) api.CarrierDocument {
	st := x.State()
	c := st.Doc
	return api.CarrierDocument{DocumentID: string(st.DocumentID), Kind: string(st.Kind), Number: st.Number, MovementID: st.MovementID,
		ConsolidationID: st.ConsolidationID, LegalEntityID: st.LegalEntityID, CarrierPartyID: st.CarrierPartyID, CarrierPartyRevision: c.Carrier.PartyRevision,
		CarrierRole: st.CarrierRole, IssuerCapacity: c.IssuerCapacity, Release: c.ReleaseType, Originals: c.Originals, IssuePlace: c.IssuePlace, IssuedOn: c.IssuedOn,
		Evidence:      api.CarrierEvidence{SHA256: c.Evidence.SHA256, StorageID: c.Evidence.StorageID, MediaType: c.Evidence.MediaType, CapturedAt: c.Evidence.CapturedAt},
		SourceVersion: st.SourceVersion, SourceSHA256: c.Source.SHA256, Content: st.Content, ContentSHA256: st.ContentSHA256, State: string(st.State),
		RecordedBy: st.RecordedBy, RecordedAt: st.RecordedAt, Verified: x.Verified(), VerifiedBy: st.VerifiedBy, VerifiedAt: st.VerifiedAt,
		CancelReason: st.CancelReason, CancelledBy: st.CancelledBy, CancelledAt: st.CancelledAt, Revision: revision}
}
