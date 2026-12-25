//go:build integration

package bootstrap

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	cusapi "go.idp.xyz/idp-cargo/internal/contexts/cus/api"
)

// The review of V2.192, H2 (验收标准_阶段11_界面.md 二十三之三): a mail has one number and is recorded under it. The same receipt
// again answers the first; one that says something else is refused, not answered as if it were recorded; once the first is
// marked disputed the right one is recorded under the same number, and counts.
func TestAMessageRecordedAgainV2192(t *testing.T) {
	w := handedOverWorld(t)
	ctx, tenant, m := w.ctx, w.tenant, w.cus
	now := func() time.Time { return time.Now().UTC() }
	customs := now()
	record := func(id, kind string, change func(*cusapi.RecordCustomsReceipt)) (cusapi.CustomsReceiptResult, error) {
		r := receipt("rec-"+id, id, kind, customs)
		r.TenantID, r.MessageID = tenant, "MAIL-7"
		if change != nil {
			change(&r)
		}
		return m.RecordCustomsReceipt(ctx, r)
	}
	refused := func(err error) bool {
		return errors.Is(err, cusapi.ErrRejected) && strings.Contains(err.Error(), "CUS_MESSAGE_RECORDED")
	}
	mistyped := func(r *cusapi.RecordCustomsReceipt) { r.BillNo = "781-12345675_SHA0000009" }
	if res, err := record("A-1", cusapi.ReceiptReleased, mistyped); err != nil || res.Status != cusapi.ReceiptStatusNotMatched {
		t.Fatalf("a bill mistyped: %+v %v", res, err)
	}
	if res, err := record("A-1B", cusapi.ReceiptReleased, func(r *cusapi.RecordCustomsReceipt) {
		mistyped(r)
		r.EvidenceRef, r.EvidenceSHA256 = "the mail saved again", strings.Repeat("01", 32)
	}); err != nil || res.ReceiptID != "A-1" {
		t.Fatalf("the same again: %+v %v", res, err)
	}
	if _, err := record("A-2", cusapi.ReceiptReleased, nil); !refused(err) || !strings.Contains(err.Error(), "receipt A-1") {
		t.Fatalf("the right bill under the same number: %v", err)
	}
	if _, err := record("A-3", cusapi.ReceiptAccepted, nil); !refused(err) {
		t.Fatalf("another answer under the same number: %v", err)
	}
	if _, err := m.DisputeCustomsReceipt(ctx, cusapi.DisputeCustomsReceipt{CommandID: "dispute-A-1", TenantID: tenant, ActorID: "docs-1", ReceiptID: "A-1",
		ExpectedRevision: 2, Reason: "the bill is mistyped", OccurredAt: now()}); err != nil {
		t.Fatal(err)
	}
	// recorded by several at once: one receipt, which the others are answered with
	const n = 5
	results, errs := make([]cusapi.CustomsReceiptResult, n), make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], errs[i] = record(fmt.Sprintf("A-4-%d", i), cusapi.ReceiptReleased, nil)
		}()
	}
	wg.Wait()
	right := ""
	for i, res := range results {
		switch {
		case errs[i] != nil && !errors.Is(errs[i], cusapi.ErrConflict):
			t.Fatalf("recording %d: %v", i, errs[i])
		case errs[i] == nil && right == "":
			right = res.ReceiptID
		case errs[i] == nil && res.ReceiptID != right:
			t.Fatalf("recording %d answers %s, another %s", i, res.ReceiptID, right)
		}
	}
	l, err := m.ListCustomsReceipts(ctx, cusapi.ListCustomsReceipts{TenantID: tenant, CaseID: "CC-A"})
	if err != nil || len(l.Receipts) != 2 || right == "" {
		t.Fatalf("%d receipts, the right one %q: %v", len(l.Receipts), right, err)
	}
	if rows := caseListHolds(t, ctx, m, tenant); rows["CC-A"].ReceiptsToCheck != 1 || rows["CC-A"].ReceiptsNotMatched != 0 {
		t.Fatalf("its row: %+v", rows["CC-A"])
	}
	if res, err := m.VerifyCustomsReceipt(ctx, cusapi.VerifyCustomsReceipt{CommandID: "verify-A", TenantID: tenant, ActorID: "docs-2", ReceiptID: right,
		ExpectedRevision: 1, OccurredAt: now()}); err != nil || res.ReleaseStatus != cusapi.ReleaseReleased {
		t.Fatalf("the release verified: %+v %v", res, err)
	}
	if res, err := record("A-5", cusapi.ReceiptReleased, nil); err != nil || res.ReceiptID != right || res.Status != cusapi.ReceiptStatusVerified {
		t.Fatalf("the same again, checked: %+v %v", res, err)
	}
}

// The same of a house manifest's receipts; and an L0 manifest that customs only answered a change of is not filed, in the
// list as on its own page (L1); another tenant's manifests stay out.
func TestAManifestMessageRecordedAgainV2192(t *testing.T) {
	w := newManifestWorld(t)
	ctx, tenant, m := w.ctx, w.tenant, w.cus
	now := func() time.Time { return time.Now().UTC() }
	must := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	open := func(w manifestWorld, document string) string {
		t.Helper()
		w.docs.set(document, houseFacts(document, 1, "MB-1", 6))
		r, err := w.cus.ReconcileHouseManifests(ctx, cusapi.ReconcileHouseManifests{CommandID: "rec-" + document, TenantID: w.tenant, ActorID: "worker", DocumentID: document,
			OccurredAt: now()})
		must("open "+document, err)
		return r.Manifests[0]
	}
	id := open(w, "HBL-1")
	_, err := m.PrepareHouseManifest(ctx, cusapi.PrepareHouseManifest{CommandID: "prepare", TenantID: tenant, ActorID: "docs-2", ManifestID: id, ExpectedRevision: 1, OccurredAt: now()})
	must("prepare", err)
	_, err = m.HandOverHouseManifest(ctx, cusapi.HandOverHouseManifest{CommandID: "hand", TenantID: tenant, ActorID: "docs-1", ManifestID: id, ExpectedRevision: 2,
		SubmissionID: "HMS-1", TransmitterPartyID: "trans-1", OccurredAt: now()})
	must("hand over", err)
	customs := now()
	record := func(receipt, house string) (cusapi.ManifestResult, error) {
		return m.RecordManifestReceipt(ctx, cusapi.RecordManifestReceipt{CommandID: "rec-" + receipt, TenantID: tenant, ActorID: "docs-1", ManifestID: id, ReceiptID: receipt,
			SubmissionID: "HMS-1", Kind: cusapi.ManifestReceiptAccepted, Source: cusapi.ReceiptSourceTransmitter, MessageID: "MAIL-7", CustomsAt: customs, HouseNumber: house,
			EvidenceRef: "transmitter mail", EvidenceSHA256: strings.Repeat("ef", 32), OccurredAt: now()})
	}
	_, err = record("R-1", "HB-MISTYPED")
	must("a house number mistyped", err)
	if _, err = record("R-2", "HB-HBL-1"); !errors.Is(err, cusapi.ErrRejected) || !strings.Contains(err.Error(), "CUS_MESSAGE_RECORDED") {
		t.Fatalf("the right number under the same message: %v", err)
	}
	x, err := m.GetHouseManifest(ctx, cusapi.GetHouseManifest{TenantID: tenant, ManifestID: id})
	must("read", err)
	_, err = m.DisputeManifestReceipt(ctx, cusapi.DisputeManifestReceipt{CommandID: "dispute", TenantID: tenant, ActorID: "docs-1", ManifestID: id, ReceiptID: "R-1",
		ExpectedRevision: x.Revision, Reason: "the house number is mistyped", OccurredAt: now()})
	must("dispute", err)
	if res, err := record("R-3", "HB-HBL-1"); err != nil || res.ReceiptID != "R-3" {
		t.Fatalf("recorded again: %+v %v", res, err)
	}
	if res, err := record("R-4", "HB-HBL-1"); err != nil || res.ReceiptID != "R-3" {
		t.Fatalf("the same again: %+v %v", res, err)
	}
	if row := manifestListHolds(t, ctx, m, tenant)[id]; row.FilingStatus != cusapi.ManifestFiled {
		t.Fatalf("its row: %+v", row)
	}

	// filed by somebody else (L0): a change customs approved waits for the second person, and is no filing
	_, err = m.RecordFilingCapability(ctx, cusapi.RecordFilingCapability{CommandID: "cap-l0", TenantID: tenant, ActorID: "admin-1", LegalEntityID: "LE",
		FilingKind: cusapi.KindHouseManifest, Level: cusapi.LevelL0, Reason: "the agreement lapsed"})
	must("L0", err)
	l0 := open(w, "HBL-2")
	_, err = m.RecordManifestReceipt(ctx, cusapi.RecordManifestReceipt{CommandID: "rec-L0", TenantID: tenant, ActorID: "docs-1", ManifestID: l0, ReceiptID: "R-L0",
		Kind: cusapi.ManifestReceiptChangeApproved, Source: cusapi.ReceiptSourceOfficialUpload, MessageID: "SLIP-1", CustomsAt: now(), HouseNumber: "HB-HBL-2",
		EvidenceRef: "customs' slip", EvidenceSHA256: strings.Repeat("ef", 32), OccurredAt: now()})
	must("the change's slip", err)
	if row := manifestListHolds(t, ctx, m, tenant)[l0]; row.Level != cusapi.LevelL0 || row.ReceiptsToCheck != 1 {
		t.Fatalf("the L0 row: %+v", row)
	}
	x, err = m.GetHouseManifest(ctx, cusapi.GetHouseManifest{TenantID: tenant, ManifestID: l0})
	must("read the L0", err)
	_, err = m.VerifyManifestReceipt(ctx, cusapi.VerifyManifestReceipt{CommandID: "verify-L0", TenantID: tenant, ActorID: "docs-2", ManifestID: l0, ReceiptID: "R-L0",
		ExpectedRevision: x.Revision, OccurredAt: now()})
	must("verify", err)
	if row := manifestListHolds(t, ctx, m, tenant)[l0]; row.FilingStatus != cusapi.ManifestNotFiled || row.ReceiptsToCheck != 0 {
		t.Fatalf("the L0 row, checked: %+v", row)
	}

	other := newManifestWorld(t)
	of := open(other, "HBL-1")
	if rows := manifestListHolds(t, ctx, other.cus, other.tenant); len(rows) != 1 || rows[of].FilingStatus != cusapi.ManifestNotFiled {
		t.Fatalf("another tenant's: %+v", rows)
	}
	if rows := manifestListHolds(t, ctx, m, tenant); len(rows) != 2 {
		t.Fatalf("%d rows", len(rows))
	}
}
