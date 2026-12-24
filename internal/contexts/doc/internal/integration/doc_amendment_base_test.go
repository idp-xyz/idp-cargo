//go:build integration

package integration

import (
	"context"
	"testing"

	"go.idp.xyz/idp-cargo/internal/contexts/doc/api"
)

// V2.186's review, M2: an amendment opened after an abandoned one starts from the valid issued version: the abandoned
// draft's entries (here its handling information) do not come back.
func TestAnAmendmentStartsFromTheIssuedVersion(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.authority(t, "AUTH-H", api.KindHAWB, "", 0)
	f.w.finalize(1, true, 318_000)
	f.w.order("O-A", 1, "DOC-A")
	step := func(name string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	_, err := f.module.DraftTransportDocument(ctx, api.DraftTransportDocument{CommandID: "draft-a", TenantID: f.tenant, ActorID: "doc-1", DocumentID: "DOC-A",
		Kind: api.KindHAWB, MovementID: "AM-1", ShipmentID: "SH-A", PaymentIndicator: api.PaymentPrepaid, HandlingInformation: "KEEP DRY", OccurredAt: f.hours(1)})
	step("draft", err)
	_, err = f.module.ApproveTransportDocument(ctx, api.ApproveTransportDocument{CommandID: "approve-a", TenantID: f.tenant, ActorID: "doc-2", DocumentID: "DOC-A",
		ExpectedRevision: 1, OccurredAt: f.hours(2)})
	step("approve", err)
	_, err = f.module.IssueTransportDocument(ctx, api.IssueTransportDocument{CommandID: "issue-a", TenantID: f.tenant, ActorID: "doc-2", DocumentID: "DOC-A",
		ExpectedRevision: 2, CreditOverrideReason: "FIN not in service", OccurredAt: f.hours(3)})
	step("issue", err)
	_, err = f.module.OpenDocumentAmendment(ctx, api.OpenDocumentAmendment{CommandID: "amend-1", TenantID: f.tenant, ActorID: "doc-1", DocumentID: "DOC-A",
		ExpectedRevision: 3, Reason: "the customer asks for FRAGILE", HandlingInformation: "FRAGILE", PaymentIndicator: api.PaymentCollect, OccurredAt: f.hours(4)})
	step("amendment", err)
	_, err = f.module.AbandonDocumentAmendment(ctx, api.AbandonDocumentAmendment{CommandID: "abandon-1", TenantID: f.tenant, ActorID: "doc-1", DocumentID: "DOC-A",
		ExpectedRevision: 4, Reason: "the customer withdrew it", OccurredAt: f.hours(5)})
	step("abandonment", err)
	_, err = f.module.OpenDocumentAmendment(ctx, api.OpenDocumentAmendment{CommandID: "amend-2", TenantID: f.tenant, ActorID: "doc-1", DocumentID: "DOC-A",
		ExpectedRevision: 5, Reason: "the consignee's door number", OccurredAt: f.hours(6)})
	step("second amendment", err)
	d := f.get(t, "DOC-A")
	v, err := f.module.GetDocumentVersion(ctx, api.GetDocumentVersion{TenantID: f.tenant, DocumentID: "DOC-A", Version: d.LatestVersion})
	step("version", err)
	if d.LatestVersion != 3 || v.Doc.HandlingInformation != "KEEP DRY" || v.Doc.PaymentIndicator != api.PaymentPrepaid {
		t.Fatalf("the second amendment took the abandoned draft's entries: version %d, handling %q, payment %q", d.LatestVersion, v.Doc.HandlingInformation, v.Doc.PaymentIndicator)
	}
}
