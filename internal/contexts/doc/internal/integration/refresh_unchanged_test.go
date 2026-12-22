//go:build integration

package integration

import (
	"context"
	"errors"
	"slices"
	"testing"

	comapi "go.idp.xyz/idp-cargo/internal/contexts/com/api"
	"go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	seaapi "go.idp.xyz/idp-cargo/internal/contexts/sea/api"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// V2.158's review, M2 (验收标准_阶段8 六之二 3): a refresh asked OnlyIfChanged writes no version when SEA's newer facts give
// the house the same bill, and the approved draft stays approved; it is issued on the older facts while the newer give
// the same content, and is stale when they do not.
func TestAnApprovedBillOutlivesFactsThatLeaveItAsItWas(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	house := seaapi.DocHouse{ShipmentID: "SH-U", HBL: "SHAU0000001", Packs: 6, PackageType: "CT", GrossWeightGrams: 312000,
		VolumeCubicCentimetres: 1_000_000, OrderIDs: []string{"O-U"}, GoodsDescription: "Cartons of electronics",
		Containers: []seaapi.DocBreakdown{{VisitID: "CV-1", ContainerNumber: "CSQU3054383", Packs: 6, GrossWeightGrams: 312000, VolumeCubicCentimetres: 1_000_000}}}
	other := seaapi.DocHouse{ShipmentID: "SH-V", HBL: "SHAU0000002", Packs: 2, PackageType: "CT", GrossWeightGrams: 50000,
		VolumeCubicCentimetres: 200_000, OrderIDs: []string{"O-V"}, GoodsDescription: "Cartons of toys",
		Containers: []seaapi.DocBreakdown{{VisitID: "CV-2", ContainerNumber: "CSQU3054390", Packs: 2, GrossWeightGrams: 50000, VolumeCubicCentimetres: 200_000}}}
	facts := seaapi.OceanDocFacts{MovementID: "OM-1", Version: 1, Status: seaapi.DocFactsFinal, SHA256: "a1" + repeat('c', 62),
		ConsolidationID: "C-1", OperatingLegalEntityID: "LE", CarrierPartyID: "line-1", MasterBillNumber: "LINU2611000457", MasterBillKind: "CARRIER_MBL",
		Vessel: "EVER GIVEN", Voyage: "0123W", PlaceOfReceipt: "CNSHA", PortOfLoading: "CNSHG", PortOfDischarge: "DEHAM", LocationEdition: "E1",
		OnBoardAt: f.hours(1), Houses: []seaapi.DocHouse{house},
		Containers: []seaapi.DocContainer{{VisitID: "CV-1", Number: "CSQU3054383", SizeType: "22G1", SealNumber: "CN-SEAL-1"}}}
	publish := func(version int, sha byte, change func(*seaapi.OceanDocFacts)) {
		f.w.mu.Lock()
		defer f.w.mu.Unlock()
		next := facts
		next.Houses, next.Containers = append([]seaapi.DocHouse(nil), facts.Houses...), append([]seaapi.DocContainer(nil), facts.Containers...)
		next.Version, next.SHA256 = version, string([]byte{sha, sha})+repeat('e', 62)
		if change != nil {
			change(&next)
		}
		f.w.ocean["OM-1"] = next
	}
	publish(1, 'a', nil)
	o := comapi.OrderParties{OrderID: "O-U", Revision: 4, CustomerPartyID: "customer-O-U", Transport: comapi.Transport{Mode: comapi.ModeSea},
		Parties: []comapi.OrderPartyView{view(comapi.PartyShipper, "shipper-O-U", "CN", 1), view(comapi.PartyConsignee, "consignee-O-U", "DE", 1)}}
	f.w.mu.Lock()
	f.w.orders["O-U"] = locked(o, "DOC-U")
	f.w.mu.Unlock()
	if _, err := f.module.RecordIssuanceAuthority(ctx, api.RecordIssuanceAuthority{CommandID: "auth-u", TenantID: f.tenant, ActorID: "legal-1",
		AuthorityID: "AUTH-U", LegalEntityID: "LE", Kind: api.KindHBL, IssuePlace: "CNSHG", Qualification: "simulated NVOCC filing",
		Validity: kernel.ValidityInterval{From: f.at}, EvidenceRef: "evidence/AUTH-U", OccurredAt: f.at}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.module.DraftTransportDocument(ctx, api.DraftTransportDocument{CommandID: "draft-u", TenantID: f.tenant, ActorID: "doc-1", DocumentID: "DOC-U",
		Kind: api.KindHBL, MovementID: "OM-1", ShipmentID: "SH-U", PaymentIndicator: api.PaymentPrepaid, OccurredAt: f.hours(2)}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.module.ApproveTransportDocument(ctx, api.ApproveTransportDocument{CommandID: "ap-u", TenantID: f.tenant, ActorID: "doc-2",
		DocumentID: "DOC-U", ExpectedRevision: 1, OccurredAt: f.hours(3)}); err != nil {
		t.Fatal(err)
	}
	refresh := func(id string, revision int64, hour int) error {
		_, err := f.module.RefreshDocumentDraft(ctx, api.RefreshDocumentDraft{CommandID: id, TenantID: f.tenant, ActorID: "worker", DocumentID: "DOC-U",
			ExpectedRevision: revision, Reason: "the facts finalized again", OnlyIfChanged: true, OccurredAt: f.hours(hour)})
		return err
	}
	state := func() (string, int64) {
		d, err := f.module.GetTransportDocument(ctx, api.GetTransportDocument{TenantID: f.tenant, DocumentID: "DOC-U"})
		if err != nil {
			t.Fatal(err)
		}
		return d.State, d.Revision
	}

	// version 2 adds another house: this bill reads the same
	publish(2, 'b', func(x *seaapi.OceanDocFacts) {
		x.Houses = append(x.Houses, other)
		x.Containers = append(x.Containers, seaapi.DocContainer{VisitID: "CV-2", Number: "CSQU3054390", SizeType: "22G1", SealNumber: "CN-SEAL-2"})
	})
	if err := refresh("re-u1", 2, 4); !errors.Is(err, api.ErrNothingToRefresh) || !errors.Is(err, api.ErrRejected) {
		t.Fatalf("the same content: %v", err)
	}
	if s, r := state(); s != api.StateApproved || r != 2 {
		t.Fatalf("the draft after the same content: %s revision %d", s, r)
	}
	superseded := func() bool {
		items, err := f.module.GetPendingItemsOfDocument(ctx, api.GetPendingItemsOfDocument{TenantID: f.tenant, DocumentID: "DOC-U"})
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(items, func(i api.PendingItem) bool { return i.Kind == api.PendingSourceSuperseded })
	}
	if superseded() {
		t.Fatal("the same content is not superseded (N1)")
	}

	// version 3 renames the vessel: the approved version is stale, its issue refused
	publish(3, 'c', func(x *seaapi.OceanDocFacts) { x.Vessel = "EVER GREEN" })
	if !superseded() {
		t.Fatal("another vessel supersedes the bill")
	}
	if _, err := f.module.IssueTransportDocument(ctx, api.IssueTransportDocument{CommandID: "is-u1", TenantID: f.tenant, ActorID: "doc-1",
		DocumentID: "DOC-U", ExpectedRevision: 2, CreditOverrideReason: "the account is opened by hand", OccurredAt: f.hours(5)}); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("issued on facts that changed the bill: %v", err)
	}

	// version 4 puts the vessel back: issued as approved, on version 1
	publish(4, 'd', nil)
	issued, err := f.module.IssueTransportDocument(ctx, api.IssueTransportDocument{CommandID: "is-u2", TenantID: f.tenant, ActorID: "doc-1",
		DocumentID: "DOC-U", ExpectedRevision: 2, CreditOverrideReason: "the account is opened by hand", OccurredAt: f.hours(6)})
	if err != nil || issued.NewRevision != 3 {
		t.Fatalf("issued on the same content: %+v %v", issued, err)
	}
	v, err := f.module.GetDocumentVersion(ctx, api.GetDocumentVersion{TenantID: f.tenant, DocumentID: "DOC-U"})
	if err != nil || v.Version != 1 || v.Doc.Source.Version != 1 || v.Doc.Vessel != "EVER GIVEN" {
		t.Fatalf("the issued version: %d on facts %d (%s) %v", v.Version, v.Doc.Source.Version, v.Doc.Vessel, err)
	}
}
