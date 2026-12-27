package domain

import (
	"errors"
	"strings"
	"testing"
	"time"
)

const bill = "EGLV1234567*SHAS0000001"

var evidence = strings.Repeat("ef", 32)

// handedOver is a broker case with a declaration prepared and handed over (S-1, an hour after t0), acknowledged.
func handedOver(t *testing.T) (*Case, *Declaration) {
	t.Helper()
	c := inProgress(t)
	at := t0.Add(time.Hour)
	d, err := DraftDeclaration(c, "D-1", Compose(facts(), input()), "docs-1", at, at)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.Prepare(Compose(facts(), input()), "docs-2", at, at); err != nil {
		t.Fatal(err)
	}
	if err := d.HandOver("S-1", Broker{PartyID: "B1", CustomsCode: "3101980001"}, 1, strings.Repeat("cd", 32), "docs-1", at, at); err != nil {
		t.Fatal(err)
	}
	if err := d.RecordOutcome("S-1", OutcomeAcknowledged, "mail", "", "", "docs-1", at, at); err != nil {
		t.Fatal(err)
	}
	return c, d
}

func forwarded(id string, kind ReceiptKind, customs time.Time) CustomsReceipt {
	r := CustomsReceipt{ReceiptID: id, SubmissionID: "S-1", Kind: kind, Source: SourceBroker, MessageID: "M-" + id, CustomsAt: customs, BillNo: bill,
		EvidenceRef: "broker mail " + id, EvidenceSHA256: evidence, RecordedBy: "docs-1"}
	switch kind {
	case ReceiptAccepted:
		r.DeclarationNo = "220120261000012345"
	case ReceiptRejected:
		r.Reason = "申报要素不全"
	}
	return r
}

func hours(n int) time.Time { return t0.Add(time.Duration(n) * time.Hour) }

// V2.150 (六 V2.150 1-5, 十一 1-6): receipts of a hand-over, their checks, the filing's status from those that count,
// holds, the release evidence, a rejection returning the hand-over, disputes.
func TestCustomsReceipts(t *testing.T) {
	c, d := handedOver(t)
	cl := RestoreClearance(c.State(), []*Declaration{d}, nil, nil)
	if !cl.Filed() {
		t.Fatal("a case handed over is filed")
	}
	// times: not received before customs' time, nor before the hand-over
	if err := cl.Record(forwarded("R-0", ReceiptAccepted, hours(3)), hours(2), hours(2)); !errors.Is(err, ErrOutOfOrder) {
		t.Fatalf("received before customs' time: %v", err)
	}
	if err := cl.Record(forwarded("R-0", ReceiptAccepted, t0), t0.Add(30*time.Minute), hours(2)); !errors.Is(err, ErrOutOfOrder) {
		t.Fatalf("received before the hand-over was sent: %v", err)
	}
	bad := forwarded("R-0", ReceiptAccepted, hours(2))
	bad.DeclarationNo = ""
	if err := cl.Record(bad, hours(2), hours(2)); !errors.Is(err, ErrInvalidReceipt) {
		t.Fatalf("an acceptance without its number: %v", err)
	}
	bad = forwarded("R-0", ReceiptAccepted, hours(2))
	bad.SubmissionID = ""
	if err := cl.Record(bad, hours(2), hours(2)); !errors.Is(err, ErrReceiptSource) {
		t.Fatalf("a broker case's receipt of no hand-over: %v", err)
	}

	// a forwarded acceptance whose bill matches counts at once; the filing is accepted
	if err := cl.Record(forwarded("R-1", ReceiptAccepted, hours(2)), hours(2), hours(2)); err != nil {
		t.Fatal(err)
	}
	if r, _ := cl.Receipt("R-1"); r.Status() != ReceiptVerified || r.DeclarationID != "D-1" {
		t.Fatalf("R-1 %s", r.Status())
	}
	if f := cl.DeclarationFiling("D-1"); f.Status != FilingAccepted || f.DeclarationNo != "220120261000012345" {
		t.Fatalf("filing %+v", f)
	}
	// the same message again is the first receipt, its file and its spaces aside; one that says something else is refused
	same := forwarded("R-1", ReceiptAccepted, hours(2))
	same.ReceiptID, same.MessageID, same.EvidenceSHA256 = "R-1B", " M-R-1 ", strings.Repeat("0", 64)
	same.CustomsAt = same.CustomsAt.Add(999) // kept to the microsecond
	if r, ok, err := cl.Recorded(same); !ok || err != nil || r.ReceiptID != "R-1" {
		t.Fatalf("the message recorded: %v %v %v", r.ReceiptID, ok, err)
	}
	for name, change := range map[string]func(*CustomsReceipt){
		"another kind": func(r *CustomsReceipt) { r.Kind = ReceiptReleased }, "another time": func(r *CustomsReceipt) { r.CustomsAt = hours(3) },
		"another number": func(r *CustomsReceipt) { r.DeclarationNo = "220120261000012346" }, "another bill": func(r *CustomsReceipt) { r.BillNo = "X" },
		"another hand-over": func(r *CustomsReceipt) { r.SubmissionID = "S-2" }, "a unified number": func(r *CustomsReceipt) { r.UnifiedNo = "I2026" },
		"a reason": func(r *CustomsReceipt) { r.Reason = "x" }} {
		o := same
		change(&o)
		if _, ok, err := cl.Recorded(o); ok || !errors.Is(err, ErrMessageRecorded) || !strings.Contains(err.Error(), "R-1") {
			t.Errorf("%s under the message's number: %v %v", name, ok, err)
		}
	}
	elsewhere := same
	elsewhere.Source, elsewhere.Kind = SourceCarrier, ReceiptReleased
	if _, ok, err := cl.Recorded(elsewhere); ok || err != nil {
		t.Fatalf("the number of another source: %v %v", ok, err)
	}
	// a bill that is not the version's, and a number that is not the acceptance's: not matched, moving nothing
	other := forwarded("R-2", ReceiptCleared, hours(3))
	other.BillNo, other.DeclarationNo = "EGLV1234567*SHAS0000009", "220120261000099999"
	if err := cl.Record(other, hours(3), hours(3)); err != nil {
		t.Fatal(err)
	}
	if r, _ := cl.Receipt("R-2"); r.Status() != ReceiptNotMatched || !strings.Contains(r.Checks[0].Reason, "SHAS0000009") ||
		!strings.Contains(r.Checks[0].Reason, "220120261000099999") {
		t.Fatalf("R-2 %+v", r.Checks)
	}
	if err := cl.Verify("R-2", "docs-2", hours(3), hours(3)); !errors.Is(err, ErrNumbersDoNotMatch) {
		t.Fatalf("verifying numbers that do not match: %v", err)
	}
	// the customer's word is recorded, never verified
	said := CustomsReceipt{ReceiptID: "R-3", SubmissionID: "S-1", Kind: ReceiptReleased, Source: SourceCustomer, MessageID: "call", CustomsAt: hours(3),
		RecordedBy: "docs-1"}
	if err := cl.Record(said, hours(3), hours(3)); err != nil {
		t.Fatal(err)
	}
	if err := cl.Verify("R-3", "docs-2", hours(3), hours(3)); !errors.Is(err, ErrReceiptChecked) {
		t.Fatalf("verifying the customer's word: %v", err)
	}

	// a release waits for a second person; verified, the case is released and its evidence issued
	if err := cl.Record(forwarded("R-4", ReceiptReleased, hours(4)), hours(4), hours(4)); err != nil {
		t.Fatal(err)
	}
	if r, _ := cl.Receipt("R-4"); r.Status() != ReceiptPending {
		t.Fatalf("R-4 %s", r.Status())
	}
	if s, _ := cl.CaseStatus(); s != CaseInProgress {
		t.Fatalf("a release not verified moves nothing: %s", s)
	}
	if err := cl.Verify("R-4", "docs-1", hours(4), hours(4)); !errors.Is(err, ErrSecondPerson) {
		t.Fatalf("a release verified by who recorded it: %v", err)
	}
	if err := cl.Verify("R-4", "docs-2", hours(4), hours(4)); err != nil {
		t.Fatal(err)
	}
	if s, held := cl.CaseStatus(); s != CaseReleased || held {
		t.Fatalf("case %s %v", s, held)
	}
	if ev, ok := cl.Release(); !ok || ev.Version != 1 || ev.ReceiptIDs[0] != "R-4" || ev.Level != L1 || ev.DeclarationNumbers[0] != "220120261000012345" {
		t.Fatalf("release %+v", ev)
	}
	// an older acceptance moves nothing back; a hold older than the release does not hold
	older := forwarded("R-5", ReceiptHeld, hours(3))
	if err := cl.Record(older, hours(5), hours(5)); err != nil {
		t.Fatal(err)
	}
	if err := cl.Verify("R-5", "docs-2", hours(5), hours(5)); err != nil {
		t.Fatal(err)
	}
	if _, ok := cl.Release(); !ok {
		t.Fatal("a hold older than the release took it back")
	}
	// a later hold takes the release back; a later release gives it again
	if err := cl.Record(forwarded("R-6", ReceiptInspection, hours(6)), hours(6), hours(6)); err != nil {
		t.Fatal(err)
	}
	if err := cl.Verify("R-6", "docs-2", hours(6), hours(6)); err != nil {
		t.Fatal(err)
	}
	if s, held := cl.CaseStatus(); s != CaseInProgress || !held {
		t.Fatalf("held: %s %v", s, held)
	}
	vs := cl.Releases()
	if len(vs) != 2 || vs[1].Status != ReleaseRevoked || vs[1].ReceiptIDs[0] != "R-6" || !strings.HasPrefix(vs[1].Reason, "held") {
		t.Fatalf("revoked: %+v", vs)
	}
	if err := cl.Record(forwarded("R-7", ReceiptReleased, hours(7)), hours(7), hours(7)); err != nil {
		t.Fatal(err)
	}
	if err := cl.Verify("R-7", "docs-2", hours(7), hours(7)); err != nil {
		t.Fatal(err)
	}
	if ev, ok := cl.Release(); !ok || ev.Version != 3 || ev.ReceiptIDs[0] != "R-7" {
		t.Fatalf("released again: %+v", ev)
	}
	// the release disputed: it no longer counts; the evidence is revoked
	if err := cl.Dispute("R-7", "", "docs-3", hours(8), hours(8)); !errors.Is(err, ErrInvalidReceipt) {
		t.Fatalf("a dispute without its reason: %v", err)
	}
	if err := cl.Dispute("R-7", "the release slip is of another declaration", "docs-3", hours(8), hours(8)); err != nil {
		t.Fatal(err)
	}
	if vs := cl.Releases(); len(vs) != 4 || vs[3].Status != ReleaseRevoked || !strings.Contains(vs[3].Reason, "disputed") {
		t.Fatalf("after the dispute: %+v", vs[len(vs)-1])
	}
	if err := cl.Dispute("R-7", "again", "docs-3", hours(8), hours(8)); !errors.Is(err, ErrReceiptChecked) {
		t.Fatalf("a dispute disputed again: %v", err)
	}
	// an older rejection does not return the hand-over; a later one does, and is then not disputed
	if err := cl.Record(forwarded("R-8", ReceiptRejected, hours(1)), hours(9), hours(9)); err != nil {
		t.Fatal(err)
	}
	if s := d.State().Submissions[0].Status; s != SubmissionAcknowledged {
		t.Fatalf("an older rejection returned the hand-over: %s", s)
	}
	if err := cl.Record(forwarded("R-9", ReceiptRejected, hours(9)), hours(9), hours(9)); err != nil {
		t.Fatal(err)
	}
	if s := d.State().Submissions[0].Status; s != SubmissionReturned {
		t.Fatalf("the hand-over after a rejection: %s", s)
	}
	if f := cl.DeclarationFiling("D-1"); f.Status != FilingRejected || f.Held {
		t.Fatalf("filing after the rejection %+v", f)
	}
	if err := cl.Dispute("R-9", "not ours", "docs-3", hours(10), hours(10)); !errors.Is(err, ErrReceiptActedOn) {
		t.Fatalf("disputing the rejection that returned the hand-over: %v", err)
	}
	_, _, releases, decls := cl.Changed()
	if len(releases) != 4 || len(decls) != 1 {
		t.Fatalf("changed: %d releases, %d declarations", len(releases), len(decls))
	}
	// the declaration takes its next version once returned
	if err := d.SaveDraft(Compose(facts(), input()), "customs rejected it: 申报要素不全", "docs-1", hours(10), hours(10)); err != nil {
		t.Fatalf("a next version after the rejection: %v", err)
	}
}

// V2.150 (六 V2.150 6): an exporter's case is released by customs' release document, uploaded and verified by a second
// person; the customer's word never releases it; a broker's receipt is not of it.
func TestExporterCaseRelease(t *testing.T) {
	c, err := OpenCase(draft(FilerExporter), t0, t0)
	if err != nil {
		t.Fatal(err)
	}
	cl := RestoreClearance(c.State(), nil, nil, nil)
	if cl.Filed() {
		t.Fatal("a case with nothing is not filed")
	}
	broker := CustomsReceipt{ReceiptID: "R-1", Kind: ReceiptReleased, Source: SourceBroker, MessageID: "m", CustomsAt: hours(1), BillNo: bill,
		EvidenceRef: "x", EvidenceSHA256: evidence, RecordedBy: "docs-1"}
	if err := cl.Record(broker, hours(1), hours(1)); !errors.Is(err, ErrReceiptSource) {
		t.Fatalf("a broker's receipt of an exporter's case: %v", err)
	}
	said := CustomsReceipt{ReceiptID: "R-2", Kind: ReceiptReleased, Source: SourceCustomer, MessageID: "call", CustomsAt: hours(1), RecordedBy: "docs-1"}
	if err := cl.Record(said, hours(1), hours(1)); err != nil {
		t.Fatal(err)
	}
	if _, ok := cl.Release(); ok {
		t.Fatal("the customer's word released the shipment")
	}
	slip := CustomsReceipt{ReceiptID: "R-3", Kind: ReceiptReleased, Source: SourceOfficialUpload, MessageID: "slip-1", CustomsAt: hours(1),
		DeclarationNo: "220120261000054321", EvidenceRef: "放行通知书.pdf", EvidenceSHA256: evidence, RecordedBy: "docs-1"}
	if err := cl.Record(slip, hours(2), hours(2)); err != nil {
		t.Fatal(err)
	}
	if err := cl.Verify("R-3", "docs-1", hours(2), hours(2)); !errors.Is(err, ErrSecondPerson) {
		t.Fatalf("an official document verified by who uploaded it: %v", err)
	}
	if err := cl.Verify("R-3", "docs-2", hours(2), hours(2)); err != nil {
		t.Fatal(err)
	}
	if s, _ := cl.CaseStatus(); s != CaseReleased {
		t.Fatalf("case %s", s)
	}
	if ev, ok := cl.Release(); !ok || ev.Level != L0 || ev.ReceiptIDs[0] != "R-3" || ev.DeclarationNumbers[0] != "220120261000054321" {
		t.Fatalf("release %+v", ev)
	}
	if !cl.Filed() {
		t.Fatal("a case with receipts is filed")
	}
	// a clearance verified: cleared
	clear := slip
	clear.ReceiptID, clear.Kind, clear.MessageID, clear.CustomsAt = "R-4", ReceiptCleared, "slip-2", hours(3)
	if err := cl.Record(clear, hours(3), hours(3)); err != nil {
		t.Fatal(err)
	}
	if err := cl.Verify("R-4", "docs-2", hours(3), hours(3)); err != nil {
		t.Fatal(err)
	}
	if s, _ := cl.CaseStatus(); s != CaseCleared || len(cl.Releases()) != 1 {
		t.Fatalf("cleared: %s, %d versions", s, len(cl.Releases()))
	}
}

// verified records a receipt and, when it waits for a second person, verifies it.
func verified(t *testing.T, cl *Clearance, r CustomsReceipt, at time.Time) {
	t.Helper()
	if err := cl.Record(r, at, at); err != nil {
		t.Fatal(err)
	}
	if got, _ := cl.Receipt(r.ReceiptID); got.Status() == ReceiptPending {
		if err := cl.Verify(r.ReceiptID, "docs-2", at, at); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := cl.Receipt(r.ReceiptID); !got.Counts() {
		t.Fatalf("%s does not count: %s", r.ReceiptID, got.Status())
	}
}

// The review of V2.150 and the owner's decisions of 2026-12-22 (十二): the release evidence follows every change of the
// filings it rests on; a hand-over customs answered is not failed; a returned version is not handed over again; a
// disputed acceptance lets an older rejection count; a hold is lifted by a release after it only.
func TestReleaseFollowsFilings(t *testing.T) {
	c, d1 := handedOver(t)
	at := t0.Add(time.Hour)
	d2, err := DraftDeclaration(c, "D-2", Compose(facts(), input()), "docs-1", at, at)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = d2.Prepare(Compose(facts(), input()), "docs-2", at, at); err != nil {
		t.Fatal(err)
	}
	if err = d2.HandOver("S-2", Broker{PartyID: "B1", CustomsCode: "3101980001"}, 1, strings.Repeat("cd", 32), "docs-1", at, at); err != nil {
		t.Fatal(err)
	}
	cl := RestoreClearance(c.State(), []*Declaration{d1, d2}, nil, nil)
	of := func(id, sub string, kind ReceiptKind, customs time.Time) CustomsReceipt {
		r := forwarded(id, kind, customs)
		r.SubmissionID = sub
		if sub == "S-2" && kind == ReceiptAccepted {
			r.DeclarationNo = "220120261000022222"
		}
		if kind == ReceiptWithdrawalApproved {
			r.Reason = "撤单"
		}
		return r
	}
	// a customs' time before the hand-over was sent
	if err = cl.Record(of("R-0", "S-1", ReceiptAccepted, t0.Add(30*time.Minute)), hours(2), hours(2)); !errors.Is(err, ErrOutOfOrder) {
		t.Fatalf("customs' time before the hand-over: %v", err)
	}
	verified(t, cl, of("R-1", "S-1", ReceiptAccepted, hours(2)), hours(2))
	verified(t, cl, of("R-2", "S-1", ReceiptReleased, hours(3)), hours(3))
	if _, ok := cl.Release(); ok {
		t.Fatal("released while D-2 is handed over and not released")
	}
	if !cl.Answered("S-1") || cl.Answered("S-2") {
		t.Fatal("answered")
	}
	// D-2 withdrawn: the case is released on D-1
	verified(t, cl, of("R-3", "S-2", ReceiptAccepted, hours(2)), hours(3))
	verified(t, cl, of("R-4", "S-2", ReceiptWithdrawalApproved, hours(3)), hours(3))
	if f := cl.DeclarationFiling("D-2"); f.Status != FilingWithdrawn || d2.State().Submissions[0].Status != SubmissionReturned {
		t.Fatalf("D-2 %+v", f)
	}
	if ev, ok := cl.Release(); !ok || ev.Version != 1 || strings.Join(ev.ReceiptIDs, ",") != "R-2" {
		t.Fatalf("released on D-1: %+v", ev)
	}
	// the version customs returned is not handed over again; the next one is, and that revokes the release (十二 1)
	if err = d2.HandOver("S-3", Broker{PartyID: "B1", CustomsCode: "3101980001"}, 1, strings.Repeat("cd", 32), "docs-1", hours(4), hours(4)); !errors.Is(err, ErrVersionReturned) {
		t.Fatalf("a returned version handed over again: %v", err)
	}
	if err = d2.SaveDraft(Compose(facts(), input()), "filed again after the withdrawal", "docs-1", hours(4), hours(4)); err != nil {
		t.Fatal(err)
	}
	if _, _, err = d2.Prepare(Compose(facts(), input()), "docs-2", hours(4), hours(4)); err != nil {
		t.Fatal(err)
	}
	if err = d2.HandOver("S-3", Broker{PartyID: "B1", CustomsCode: "3101980001"}, 1, strings.Repeat("cd", 32), "docs-1", hours(4), hours(4)); err != nil {
		t.Fatal(err)
	}
	if err = cl.AfterHandOver("S-3", "D-2 handed over again", "docs-1", hours(4), hours(4)); err != nil {
		t.Fatal(err)
	}
	vs := cl.Releases()
	if len(vs) != 2 || vs[1].Status != ReleaseRevoked || vs[1].SubmissionID != "S-3" || len(vs[1].ReceiptIDs) != 0 {
		t.Fatalf("revoked by the hand-over: %+v", vs)
	}
	// that hand-over failed: the case is released on D-1 again
	if err = d2.RecordOutcome("S-3", OutcomeFailed, "mail", "", "the broker's system refused it", "docs-1", hours(5), hours(5)); err != nil {
		t.Fatal(err)
	}
	if err = cl.AfterHandOver("S-3", "S-3 failed", "docs-1", hours(5), hours(5)); err != nil {
		t.Fatal(err)
	}
	if ev, ok := cl.Release(); !ok || ev.Version != 3 {
		t.Fatalf("released again: %+v %v", ev, ok)
	}
	// a second release of D-1 counts too; the release the evidence rests on disputed: revoked, issued again on the other
	verified(t, cl, of("R-5", "S-1", ReceiptReleased, hours(2)), hours(5))
	if err = cl.Dispute("R-2", "the slip is of another declaration", "docs-3", hours(6), hours(6)); err != nil {
		t.Fatal(err)
	}
	vs = cl.Releases()
	if len(vs) != 5 || vs[3].Status != ReleaseRevoked || vs[3].ReceiptIDs[0] != "R-2" || vs[4].Status != ReleaseReleased || vs[4].ReceiptIDs[0] != "R-5" {
		t.Fatalf("re-issued on the release that counts: %+v", vs[3:])
	}
	// dated not before the last version: a receipt received earlier than it still moves it
	verified(t, cl, of("R-6", "S-1", ReceiptHeld, hours(4)), hours(5))
	if vs = cl.Releases(); vs[5].Status != ReleaseRevoked || vs[5].IssuedAt.Before(vs[4].IssuedAt) {
		t.Fatalf("dated: %+v", vs[5])
	}
	// a release at the hold's customs' time does not lift it; one after it does
	verified(t, cl, of("R-7", "S-1", ReceiptReleased, hours(4)), hours(7))
	if f := cl.DeclarationFiling("D-1"); !f.Held {
		t.Fatal("a release at the hold's time lifted it")
	}
	verified(t, cl, of("R-8", "S-1", ReceiptReleased, hours(8)), hours(8))
	if f := cl.DeclarationFiling("D-1"); f.Held {
		t.Fatal("a release after the hold did not lift it")
	}
}

// The review of V2.150, 8: a disputed acceptance lets an older rejection that counts return the hand-over.
func TestDisputedAcceptanceLetsRejectionCount(t *testing.T) {
	c, d := handedOver(t)
	cl := RestoreClearance(c.State(), []*Declaration{d}, nil, nil)
	verified(t, cl, forwarded("R-1", ReceiptAccepted, hours(3)), hours(3))
	verified(t, cl, forwarded("R-2", ReceiptRejected, hours(2)), hours(4))
	if d.State().Submissions[0].Status != SubmissionAcknowledged {
		t.Fatal("an older rejection returned the hand-over")
	}
	if err := cl.Dispute("R-1", "the acceptance is of another declaration", "docs-3", hours(5), hours(5)); err != nil {
		t.Fatal(err)
	}
	if s := d.State().Submissions[0]; s.Status != SubmissionReturned || s.Outcomes[len(s.Outcomes)-1].EvidenceRef != "R-2" {
		t.Fatalf("the rejection once the acceptance is disputed: %+v", s)
	}
}

// The owner's decision of 2026-12-22 (十二 2): an exporter's case counts one filing per declaration number.
func TestExporterCaseFilingsByNumber(t *testing.T) {
	c, err := OpenCase(draft(FilerExporter), t0, t0)
	if err != nil {
		t.Fatal(err)
	}
	cl := RestoreClearance(c.State(), nil, nil, nil)
	slip := func(id string, kind ReceiptKind, number string, customs time.Time) CustomsReceipt {
		return CustomsReceipt{ReceiptID: id, Kind: kind, Source: SourceOfficialUpload, MessageID: "slip " + id, CustomsAt: customs, DeclarationNo: number,
			EvidenceRef: id + ".pdf", EvidenceSHA256: evidence, RecordedBy: "docs-1"}
	}
	if err = cl.Record(slip("R-0", ReceiptReleased, "", hours(1)), hours(1), hours(1)); !errors.Is(err, ErrInvalidReceipt) {
		t.Fatalf("customs' document without its number: %v", err)
	}
	verified(t, cl, slip("R-1", ReceiptReleased, "220120261000000001", hours(1)), hours(1))
	if err = cl.Record(slip("R-2", ReceiptAccepted, "220120261000000002", hours(1)), hours(2), hours(2)); err != nil {
		t.Fatal(err)
	}
	if ev, ok := cl.Release(); !ok || ev.Version != 1 {
		t.Fatalf("a document waiting for its second person moved the release: %+v", ev)
	}
	if err = cl.Verify("R-2", "docs-2", hours(2), hours(2)); err != nil {
		t.Fatalf("the second number's acceptance: %v", err)
	}
	if _, ok := cl.Release(); ok {
		t.Fatal("released while the second declaration is accepted only")
	}
	verified(t, cl, slip("R-3", ReceiptReleased, "220120261000000002", hours(2)), hours(3))
	ev, ok := cl.Release()
	if fs := cl.CaseFilings(); !ok || len(fs) != 2 || strings.Join(ev.DeclarationNumbers, ",") != "220120261000000001,220120261000000002" {
		t.Fatalf("released on both: %+v %+v", ev, fs)
	}
	// the first withdrawn, then filed again under a new number: the new filing is not released by the old slip
	verified(t, cl, slip("R-4", ReceiptWithdrawalApproved, "220120261000000001", hours(4)), hours(4))
	if _, ok = cl.Release(); !ok {
		t.Fatal("a withdrawn filing took the release back")
	}
	verified(t, cl, slip("R-5", ReceiptAccepted, "220120261000000003", hours(5)), hours(5))
	if s, _ := cl.CaseStatus(); s == CaseReleased {
		t.Fatal("a new filing released by the old slip")
	}
}

// The recheck of V2.150: N1, an exporter's case counts only the numbers its receipts that count state; N2, a withdrawn
// declaration the release rested on makes it be issued again without it.
func TestReleaseRestsOnCountedFilings(t *testing.T) {
	c, err := OpenCase(draft(FilerExporter), t0, t0)
	if err != nil {
		t.Fatal(err)
	}
	cl := RestoreClearance(c.State(), nil, nil, nil)
	slip := func(id string, kind ReceiptKind, number string, customs time.Time) CustomsReceipt {
		return CustomsReceipt{ReceiptID: id, Kind: kind, Source: SourceOfficialUpload, MessageID: "slip " + id, CustomsAt: customs, DeclarationNo: number,
			EvidenceRef: id + ".pdf", EvidenceSHA256: evidence, RecordedBy: "docs-1"}
	}
	verified(t, cl, slip("R-1", ReceiptReleased, "220120261000000001", hours(1)), hours(1))
	verified(t, cl, slip("R-2", ReceiptReleased, "220120261000000002", hours(1)), hours(1))
	// N1: a document waiting for its second person, of a number not seen before, moves nothing
	if err = cl.Record(slip("R-3", ReceiptAccepted, "220120261000000009", hours(2)), hours(2), hours(2)); err != nil {
		t.Fatal(err)
	}
	// the second number released after the first: the release is issued again covering both
	if ev, ok := cl.Release(); !ok || ev.Version != 3 || len(ev.DeclarationNumbers) != 2 || cl.Releases()[1].Status != ReleaseRevoked {
		t.Fatalf("a document not verified took the release back, or the second release is not covered: %+v %v", ev, ok)
	}
	// N2: the second withdrawn: the release is issued again on the first alone
	verified(t, cl, slip("R-4", ReceiptWithdrawalApproved, "220120261000000002", hours(3)), hours(3))
	vs := cl.Releases()
	if len(vs) != 5 || vs[3].Status != ReleaseRevoked || vs[3].ReceiptIDs[0] != "R-4" || vs[4].Status != ReleaseReleased ||
		strings.Join(vs[4].ReceiptIDs, ",") != "R-1" || strings.Join(vs[4].DeclarationNumbers, ",") != "220120261000000001" {
		t.Fatalf("after the withdrawal: %+v", vs)
	}
	// a clearance of the first moves the release onto nothing new: no version
	verified(t, cl, slip("R-5", ReceiptCleared, "220120261000000001", hours(4)), hours(4))
	if len(cl.Releases()) != 5 {
		t.Fatalf("a clearance re-issued the release: %+v", cl.Releases()[5:])
	}
}

// V2.201 (验收标准_阶段12_试点准备.md 九 3): customs has a broker's declaration once a receipt says so, not disputed, checked or not, while
// its hand-over stands; with the broker only, nothing is known; a declaration customs returned is not declared.
func TestDeclaredByTheBroker(t *testing.T) {
	c, d := handedOver(t)
	cl := RestoreClearance(c.State(), []*Declaration{d}, nil, nil)
	if cl.Declared() || !cl.WithBroker() {
		t.Fatal("handed over, no receipt")
	}
	wrong := forwarded("R-1", ReceiptAccepted, hours(2))
	wrong.BillNo = "ANOTHER"
	if err := cl.Record(wrong, hours(2), hours(2)); err != nil {
		t.Fatal(err)
	}
	if !cl.Declared() {
		t.Fatal("an acceptance that does not match yet, not disputed")
	}
	if err := cl.Dispute("R-1", "another shipment's", "docs-2", hours(3), hours(3)); err != nil {
		t.Fatal(err)
	}
	if cl.Declared() {
		t.Fatal("a disputed acceptance")
	}
	verified(t, cl, forwarded("R-2", ReceiptAccepted, hours(4)), hours(4))
	if !cl.Declared() {
		t.Fatal("accepted")
	}
	back := forwarded("R-3", ReceiptWithdrawalApproved, hours(5))
	back.Reason = "撤单"
	verified(t, cl, back, hours(5))
	if cl.Declared() || cl.WithBroker() {
		t.Fatal("withdrawn")
	}
}

// V2.201 (九 3): of an exporter's case the customer's word is enough, until customs' own return of the number, or of any when
// the word states none, is verified; a cancelled case is not declared.
func TestDeclaredByTheExporter(t *testing.T) {
	c, err := OpenCase(draft(FilerExporter), t0, t0)
	if err != nil {
		t.Fatal(err)
	}
	slip := func(id string, kind ReceiptKind, number string, customs time.Time) CustomsReceipt {
		r := CustomsReceipt{ReceiptID: id, Kind: kind, Source: SourceOfficialUpload, MessageID: "slip " + id, CustomsAt: customs, DeclarationNo: number,
			EvidenceRef: id + ".pdf", EvidenceSHA256: evidence, RecordedBy: "docs-1"}
		if kind == ReceiptRejected || kind == ReceiptWithdrawalApproved {
			r.Reason = "退单"
		}
		return r
	}
	cl := RestoreClearance(c.State(), nil, nil, nil)
	if cl.Declared() || cl.WithBroker() {
		t.Fatal("nothing recorded")
	}
	refused := CustomsReceipt{ReceiptID: "R-0", Kind: ReceiptRejected, Source: SourceCustomer, MessageID: "call 0", CustomsAt: hours(1), Reason: "退单", RecordedBy: "docs-1"}
	if err = cl.Record(refused, hours(1), hours(1)); err != nil {
		t.Fatal(err)
	}
	if cl.Declared() {
		t.Fatal("the customer says it was rejected")
	}
	said := CustomsReceipt{ReceiptID: "R-1", Kind: ReceiptReleased, Source: SourceCustomer, MessageID: "call 1", CustomsAt: hours(2), RecordedBy: "docs-1"}
	if err = cl.Record(said, hours(2), hours(2)); err != nil {
		t.Fatal(err)
	}
	if !cl.Declared() {
		t.Fatal("the customer's word")
	}
	if err = cl.Record(slip("R-2", ReceiptRejected, "220120261000000001", hours(3)), hours(3), hours(3)); err != nil {
		t.Fatal(err)
	}
	if !cl.Declared() {
		t.Fatal("a rejection waiting for its second person")
	}
	if err = cl.Verify("R-2", "docs-2", hours(3), hours(3)); err != nil {
		t.Fatal(err)
	}
	if cl.Declared() {
		t.Fatal("rejected since")
	}
	if err = cl.Record(slip("R-3", ReceiptAccepted, "220120261000000002", hours(4)), hours(4), hours(4)); err != nil {
		t.Fatal(err)
	}
	verified(t, cl, slip("R-4", ReceiptWithdrawalApproved, "220120261000000001", hours(5)), hours(5))
	if !cl.Declared() {
		t.Fatal("another number returned")
	}
	st := c.State()
	st.Status = CaseCancelled
	if RestoreClearance(st, nil, cl.Receipts(), nil).Declared() {
		t.Fatal("a cancelled case")
	}
}
