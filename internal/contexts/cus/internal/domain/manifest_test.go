package domain

import (
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func manifestData() ManifestContent {
	return ManifestContent{DocumentKind: "HBL", Mode: "SEA", HouseNumber: "SHAS0000001", MasterNumber: "EGLV1234567",
		Shipper:   ManifestParty{Name: "上海示例贸易有限公司", Country: "CN", Code: "91350100M000100Y43", Phone: "+86 21 5555 0000", Address: "上海"},
		Consignee: ManifestParty{Name: "HAMBURG IMPORTS GMBH", Country: "DE", Code: "9999HRB12345", Address: "Hamburg"},
		Packs:     6, PackageType: "CT", GrossGrams: 300_000, Description: "LAPTOPS", PortOfLoading: "CNSHA", PortOfDischarge: "DEHAM",
		Conveyance: "EVER GIVEN", Voyage: "0123E", Document: DocRef{DocumentID: "DOC-1", Version: 2, SHA256: strings.Repeat("ab", 32)}}
}

var transmitter = Broker{PartyID: "T1", CustomsCode: "3101980002"}

func handReceipt(id, sub string, kind ReceiptKind, customs time.Time) CustomsReceipt {
	r := CustomsReceipt{ReceiptID: id, SubmissionID: sub, Kind: kind, Source: SourceTransmitter, MessageID: "M-" + id, CustomsAt: customs,
		BillNo: "SHAS0000001", EvidenceRef: "transmitter mail " + id, EvidenceSHA256: evidence, RecordedBy: "docs-1"}
	if kind == ManifestReturned || kind == ManifestChangeRefused {
		r.Reason = "收货人代码有误"
	}
	return r
}

// V2.152 (六 V2.151 1-4, 十五, 十六): a house manifest from DOC's data, its problems, prepared and handed over to the
// transmitter; filed; changed after the time limit with a change application; returned; deleted; ended.
func TestHouseManifestLifecycle(t *testing.T) {
	data := manifestData()
	if p := ManifestProblems(data); len(p) != 0 {
		t.Fatalf("complete: %v", p)
	}
	toOrder := data
	toOrder.Consignee = ManifestParty{ToOrder: "TO ORDER OF SHIPPER"}
	toOrder.Shipper.Phone = ""
	if p := strings.Join(ManifestProblems(toOrder), "; "); !strings.Contains(p, "notify") || !strings.Contains(p, "shipper.phone") {
		t.Fatalf("a consignee to order without a notify party, no phone: %s", p)
	}
	if code := PartyCode("DE", map[string]string{"REGISTRATION": "HRB12345"}); code != "9999HRB12345" {
		t.Fatalf("a foreign party's code: %s", code)
	}
	m, err := NewManifest("T", "HM-1", "DOC-1", "SH-1", "LE", L1, data, "platform", hours(1), hours(1))
	if err != nil {
		t.Fatal(err)
	}
	changed := data
	changed.Packs = 7
	if changes, _, err := m.Prepare(changed, "docs-1", hours(2), hours(2)); !errors.Is(err, ErrSourcesChanged) || len(changes) != 1 {
		t.Fatalf("DOC changed since the draft: %v %v", changes, err)
	}
	limit := Deadline{At: hours(10), Source: "BOOK BK-1 leg 1 CY_FULL_CONTAINER - 24h"}
	if _, _, err = m.Prepare(data, "docs-1", hours(2), hours(2)); err != nil {
		t.Fatal(err)
	}
	if m.NeedsUpdate() || !m.ToHandOver() {
		t.Fatal("prepared, and not with the transmitter")
	}
	if err = m.HandOver("HM-S1", transmitter, 1, strings.Repeat("cd", 32), limit, false, nil, "docs-1", hours(3), hours(3)); err != nil {
		t.Fatal(err)
	}
	if err = m.HandOver("HM-S2", transmitter, 1, strings.Repeat("cd", 32), limit, false, nil, "docs-1", hours(3), hours(3)); !errors.Is(err, ErrManifestPending) {
		t.Fatalf("a second hand-over while one waits: %v", err)
	}
	if m.FilingStatus() != ManifestSubmitted || m.ToHandOver() {
		t.Fatalf("submitted: %s", m.FilingStatus())
	}
	// customs accepts: filed; the hand-over customs answered is not failed
	if err = m.RecordReceipt(handReceipt("R-1", "HM-S1", ManifestAccepted, hours(4)), hours(4), hours(4)); err != nil {
		t.Fatal(err)
	}
	if r, _ := m.Receipt("R-1"); r.Status() != ReceiptVerified || m.FilingStatus() != ManifestFiled {
		t.Fatalf("filed: %s %s", r.Status(), m.FilingStatus())
	}
	if err = m.RecordOutcome("HM-S1", OutcomeFailed, "x", "", "x", "docs-1", hours(5), hours(5)); !errors.Is(err, ErrAnswered) {
		t.Fatalf("an answered hand-over failed: %v", err)
	}
	// DOC changes the house: the next version, prepared before the time limit and handed over after it, states the change
	// application at the hand-over (the owner's decision, 十八 1); entered after the limit counts as after it
	if _, err = m.Draft(changed, PurposeFile, "", "platform", hours(8), hours(8)); !errors.Is(err, ErrInvalidManifest) {
		t.Fatalf("the next version without a reason: %v", err)
	}
	if ok, err := m.Draft(changed, PurposeFile, "DOC's house bill version 3: 7 packs", "platform", hours(8), hours(8)); err != nil || !ok || !m.NeedsUpdate() {
		t.Fatalf("the next version drafted: %v %v", ok, err)
	}
	if ok, _ := m.Draft(changed, PurposeFile, "again", "platform", hours(8), hours(8)); ok {
		t.Fatal("the same draft drafted again")
	}
	if _, _, err = m.Prepare(changed, "docs-1", hours(9), hours(9)); err != nil || m.State().Versions[0].Status != VersionSuperseded {
		t.Fatalf("v2 prepared before the limit: %v", err)
	}
	later := Deadline{At: hours(40), Source: "the house under another master now"}
	if err = m.HandOver("HM-S2", transmitter, 1, strings.Repeat("cd", 32), later, false, nil, "docs-1", hours(13), hours(13)); !errors.Is(err, ErrChangeApplication) {
		t.Fatalf("a change handed over after the filing's limit (the house's limit later now) without its application: %v", err)
	}
	if err = m.HandOver("HM-S2", transmitter, 1, strings.Repeat("cd", 32), later, false, nil, "docs-1", hours(9), hours(13)); !errors.Is(err, ErrChangeApplication) {
		t.Fatalf("dated before the limit, entered after it: %v", err)
	}
	app := &ChangeApplication{Situation: "第 31 条：货物件数更正", EvidenceRef: "变更申请表.pdf", EvidenceSHA256: evidence}
	if err = m.HandOver("HM-S2", transmitter, 1, strings.Repeat("cd", 32), later, false, &ChangeApplication{Situation: "x"}, "docs-1", hours(13), hours(13)); !errors.Is(err, ErrChangeApplication) {
		t.Fatalf("an application without its evidence: %v", err)
	}
	if err = m.HandOver("HM-S2", transmitter, 1, strings.Repeat("cd", 32), later, false, app, "docs-1", hours(13), hours(13)); err != nil {
		t.Fatal(err)
	}
	if s := m.State().Submissions[1]; s.Change == nil || s.Change.Situation != app.Situation || !s.Deadline.At.Equal(hours(40)) ||
		!m.FilingLimit(later).At.Equal(hours(10)) {
		t.Fatalf("v2's hand-over with its application: %+v", s)
	}
	// customs returns it: the hand-over returned, the version not handed over again; the return not disputed
	returned := handReceipt("R-2", "HM-S2", ManifestReturned, hours(14))
	returned.BillNo = "SHAS0000001"
	if err = m.RecordReceipt(returned, hours(14), hours(14)); err != nil {
		t.Fatal(err)
	}
	if s := m.State().Submissions[1]; s.Status != SubmissionReturned || m.FilingStatus() != ManifestRejected || !m.ToHandOver() {
		t.Fatalf("returned: %s %s", s.Status, m.FilingStatus())
	}
	if err = m.HandOver("HM-S3", transmitter, 1, strings.Repeat("cd", 32), limit, false, app, "docs-1", hours(15), hours(15)); !errors.Is(err, ErrVersionReturned) {
		t.Fatalf("the returned version again: %v", err)
	}
	if err = m.DisputeReceipt("R-2", "not ours", "docs-2", hours(15), hours(15)); !errors.Is(err, ErrReceiptActedOn) {
		t.Fatalf("the return disputed: %v", err)
	}
	// the house cancelled: the deletion, with its application (after the limit), handed over and deleted: ended
	if _, err = m.Draft(changed, PurposeDelete, "DOC cancelled the house bill", "platform", hours(16), hours(16)); err != nil {
		t.Fatal(err)
	}
	if err = m.End("the house bill cancelled", "platform", hours(16)); !errors.Is(err, ErrInvalidManifest) {
		t.Fatalf("a manifest handed over ended, not deleted: %v", err)
	}
	if _, _, err = m.Prepare(changed, "docs-1", hours(17), hours(17)); err != nil {
		t.Fatal(err)
	}
	if err = m.HandOver("HM-S3", transmitter, 1, strings.Repeat("cd", 32), Deadline{}, false, nil, "docs-1", hours(18), hours(18)); !errors.Is(err, ErrChangeApplication) {
		t.Fatalf("a deletion after the filing's limit, the house's limit gone now: %v", err)
	}
	if err = m.HandOver("HM-S3", transmitter, 1, strings.Repeat("cd", 32), Deadline{}, false, app, "docs-1", hours(18), hours(18)); err != nil {
		t.Fatal(err)
	}
	upload := handReceipt("R-4", "HM-S3", ManifestDeleted, hours(19))
	upload.Source, upload.MessageID = SourceOfficialUpload, "M-R-4"
	if err = m.RecordReceipt(upload, hours(19), hours(19)); err != nil { // waits for a second person
		t.Fatal(err)
	}
	if err = m.RecordReceipt(handReceipt("R-3", "HM-S3", ManifestDeleted, hours(19)), hours(19), hours(19)); err != nil {
		t.Fatal(err)
	}
	reason := m.State().EndReason
	if err = m.VerifyReceipt("R-4", "docs-2", hours(20), hours(20)); err != nil || m.State().EndReason != reason {
		t.Fatalf("a second deletion verified after the manifest ended ends it again: %v %q", err, m.State().EndReason)
	}
	if m.State().Status != ManifestEnded || m.FilingStatus() != ManifestRemoved {
		t.Fatalf("deleted: %s %s", m.State().Status, m.FilingStatus())
	}
	if _, err = m.Draft(data, PurposeFile, "again", "platform", hours(21), hours(21)); !errors.Is(err, ErrManifestEnded) {
		t.Fatalf("a deleted manifest drafted: %v", err)
	}
	if ch := m.Changed(); len(ch.Versions) != 3 || len(ch.Subs) != 3 || len(ch.Receipts) != 4 || !ch.Ended {
		t.Fatalf("changed: %d versions, %d hand-overs, %d receipts, ended %v", len(ch.Versions), len(ch.Subs), len(ch.Receipts), ch.Ended)
	}
}

// V2.201 (验收标准_阶段12_试点准备.md 九 1): the shipper's and the consignee's codes are reminders, not problems; a party to order
// has none to give.
func TestPartyCodesAreReminders(t *testing.T) {
	data := manifestData()
	if r := ManifestReminders(data); len(r) != 0 {
		t.Fatalf("both codes given: %v", r)
	}
	data.Shipper.Code, data.Consignee.Code = "", " "
	if p := ManifestProblems(data); len(p) != 0 {
		t.Fatalf("no code keeps it from being prepared: %v", p)
	}
	if r := strings.Join(ManifestReminders(data), "; "); r != "shipper.code is not given; consignee.code is not given" {
		t.Fatalf("reminders: %s", r)
	}
	m, err := NewManifest("T", "HM-7", "DOC-7", "SH-7", "LE", L1, data, "platform", hours(1), hours(1))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = m.Prepare(data, "docs-1", hours(2), hours(2)); err != nil {
		t.Fatalf("prepared without the codes: %v", err)
	}
	data.Consignee = ManifestParty{ToOrder: "TO ORDER OF SHIPPER"}
	if r := ManifestReminders(data); len(r) != 1 || r[0] != "shipper.code is not given" {
		t.Fatalf("a consignee to order: %v", r)
	}
}

// V2.201 (九 2, 3): a change or a deletion of a filing handed over states its change application once the goods are
// declared, before the limit too, and, while the limit is not known, once it passed whatever it is; a first filing never
// does; of a limit not known the hand-over records the latest it can be.
func TestChangeOfDeclaredGoods(t *testing.T) {
	filed := func(limit Deadline) *Manifest {
		t.Helper()
		m, err := NewManifest("T", "HM-8", "DOC-8", "SH-8", "LE", L1, manifestData(), "platform", hours(1), hours(1))
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err = m.Prepare(manifestData(), "docs-1", hours(2), hours(2)); err != nil {
			t.Fatal(err)
		}
		if m.FilingHandedOver() {
			t.Fatal("handed over before it was")
		}
		if err = m.HandOver("HM-S1", transmitter, 1, strings.Repeat("cd", 32), limit, true, nil, "docs-1", hours(3), hours(3)); err != nil {
			t.Fatalf("a first filing of declared goods: %v", err)
		}
		if err = m.RecordReceipt(handReceipt("R-1", "HM-S1", ManifestAccepted, hours(4)), hours(4), hours(4)); err != nil {
			t.Fatal(err)
		}
		changed := manifestData()
		changed.Packs = 7
		if _, err = m.Draft(changed, PurposeFile, "7 packs", "platform", hours(5), hours(5)); err != nil {
			t.Fatal(err)
		}
		if _, _, err = m.Prepare(changed, "docs-1", hours(5), hours(5)); err != nil {
			t.Fatal(err)
		}
		return m
	}
	app := &ChangeApplication{Situation: "第 30 条：已经申报", EvidenceRef: "变更申请表.pdf", EvidenceSHA256: evidence}
	known, unknown := Deadline{At: hours(20), Source: "the test's"}, Deadline{NoLaterThan: hours(10)}
	for _, c := range []struct {
		name     string
		limit    Deadline
		declared bool
		change   *ChangeApplication
		at       int
		want     string // of the error; "": handed over
	}{
		{"before the limit, not declared", known, false, nil, 6, ""},
		{"before the limit, declared", known, true, nil, 6, "customs has the shipment's export declaration"},
		{"before the limit, declared, with its application", known, true, app, 6, ""},
		{"the limit not known, before it can have passed", unknown, false, nil, 10, ""},
		{"the limit not known, passed whatever it is", unknown, false, nil, 11, "not known"},
		{"the limit not known, passed, with its application", unknown, false, app, 11, ""},
		{"nothing known of the limit", Deadline{}, false, nil, 90, ""},
	} {
		m := filed(c.limit)
		if s := m.State().Submissions[0]; !s.Deadline.NoLaterThan.Equal(c.limit.NoLaterThan) || !s.Deadline.At.Equal(c.limit.At) {
			t.Fatalf("%s: recorded %+v", c.name, s.Deadline)
		}
		err := m.HandOver("HM-S2", transmitter, 1, strings.Repeat("cd", 32), c.limit, c.declared, c.change, "docs-1", hours(c.at), hours(c.at))
		if c.want == "" && err != nil || c.want != "" && (!errors.Is(err, ErrChangeApplication) || !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

// The review of V2.201, M1 (十八 1): what a hand-over recorded as the latest the limit could be holds afterwards, whatever
// becomes of the house or its booking; the limit, once known, counts when it is not later than that.
func TestFilingLimitNotKnownAtTheHandOver(t *testing.T) {
	sent := func(status SubmissionStatus, d Deadline) ManifestSubmission {
		return ManifestSubmission{Submission: Submission{Status: status}, Deadline: d}
	}
	at := func(h int) Deadline { return Deadline{At: hours(h), Source: "the test's"} }
	latest := func(h int) Deadline { return Deadline{NoLaterThan: hours(h)} }
	for _, c := range []struct {
		name string
		subs []ManifestSubmission
		now  Deadline
		want Deadline
	}{
		{"moved to another master, its limit later", []ManifestSubmission{sent(SubmissionAcknowledged, latest(10))}, at(40), latest(10)},
		{"moved, the other booking without its cut-off either", []ManifestSubmission{sent(SubmissionAcknowledged, latest(10))}, latest(40), latest(10)},
		{"in no consolidation any more", []ManifestSubmission{sent(SubmissionAcknowledged, latest(10))}, Deadline{}, latest(10)},
		{"the cut-off entered", []ManifestSubmission{sent(SubmissionAcknowledged, latest(10))}, at(8), at(8)},
		{"sails earlier, still without it", []ManifestSubmission{sent(SubmissionAcknowledged, latest(10))}, latest(7), latest(7)},
		{"the cut-off's limit recorded by the next hand-over", []ManifestSubmission{sent(SubmissionReturned, latest(10)), sent(SubmissionSent, at(8))}, at(40), at(8)},
		{"another master's limit recorded by the next hand-over", []ManifestSubmission{sent(SubmissionAcknowledged, latest(10)), sent(SubmissionSent, at(40))}, at(40), latest(10)},
		{"the first hand-over's limit known, a later one's not", []ManifestSubmission{sent(SubmissionAcknowledged, at(20)), sent(SubmissionSent, latest(10))}, latest(10), at(20)},
		{"blocked and failed ones do not count", []ManifestSubmission{sent(SubmissionBlocked, latest(5)), sent(SubmissionFailed, latest(6))}, at(40), at(40)},
	} {
		m := &Manifest{state: ManifestState{Submissions: c.subs}}
		if got := m.FilingLimit(c.now); !got.At.Equal(c.want.At) || !got.NoLaterThan.Equal(c.want.NoLaterThan) {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
}

// V2.152: a house manifest never handed over ends when its house is gone; an L0 one records receipts only, an
// official document verified by a second person; a house number not the manifest's does not count.
func TestHouseManifestL0AndEnd(t *testing.T) {
	m, err := NewManifest("T", "HM-2", "DOC-2", "SH-2", "LE", L1, manifestData(), "platform", hours(1), hours(1))
	if err != nil {
		t.Fatal(err)
	}
	if err = m.End("the house bill cancelled before it was filed", "platform", hours(2)); err != nil || m.State().Status != ManifestEnded {
		t.Fatalf("ended: %v", err)
	}
	l0, _ := NewManifest("T", "HM-3", "DOC-3", "SH-3", "LE", L0, manifestData(), "platform", hours(1), hours(1))
	if _, _, err = l0.Prepare(manifestData(), "docs-1", hours(2), hours(2)); err != nil {
		t.Fatal(err)
	}
	if err = l0.HandOver("HM-S1", transmitter, 1, strings.Repeat("cd", 32), Deadline{}, false, nil, "docs-1", hours(3), hours(3)); !errors.Is(err, ErrManifestL0) {
		t.Fatalf("an L0 manifest handed over: %v", err)
	}
	slip := handReceipt("R-1", "", ManifestAccepted, hours(3))
	slip.Source = SourceOfficialUpload
	if err = l0.RecordReceipt(slip, hours(3), hours(3)); err != nil {
		t.Fatal(err)
	}
	if l0.ToCheck() != 1 || l0.ToHandOver() {
		t.Fatalf("%d receipts to check, to hand over %v", l0.ToCheck(), l0.ToHandOver())
	}
	if err = l0.VerifyReceipt("R-1", "docs-1", hours(4), hours(4)); !errors.Is(err, ErrSecondPerson) {
		t.Fatalf("an official document verified by who uploaded it: %v", err)
	}
	if err = l0.VerifyReceipt("R-1", "docs-2", hours(4), hours(4)); err != nil || l0.FilingStatus() != ManifestFiled {
		t.Fatalf("filed by someone else: %v %s", err, l0.FilingStatus())
	}
	other := handReceipt("R-2", "", ManifestAccepted, hours(5))
	other.BillNo = "SHAS0000009"
	if err = l0.RecordReceipt(other, hours(5), hours(5)); err != nil {
		t.Fatal(err)
	}
	if r, _ := l0.Receipt("R-2"); r.Status() != ReceiptNotMatched || l0.ToCheck() != 0 {
		t.Fatalf("another house number: %s, %d to check", r.Status(), l0.ToCheck())
	}
	// written right, the same message is refused while the wrong one stands, and recorded once that is disputed (V2.192)
	right := handReceipt("R-2B", "", ManifestAccepted, hours(5))
	right.MessageID = other.MessageID
	if _, ok, err := l0.Recorded(right); ok || !errors.Is(err, ErrMessageRecorded) {
		t.Fatalf("another content under the message's number: %v %v", ok, err)
	}
	if err = l0.DisputeReceipt("R-2", "the house number is mistyped", "docs-1", hours(6), hours(6)); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := l0.Recorded(right); ok || err != nil {
		t.Fatalf("the message of a disputed receipt: %v %v", ok, err)
	}
}

// The review of V2.152, H2: an acceptance that counts keeps an older return from returning its hand-over; disputed, the
// return returns it, and the version is not handed over again.
func TestADisputedAcceptanceLetsTheReturnAct(t *testing.T) {
	m, _ := NewManifest("T", "HM-4", "DOC-4", "SH-4", "LE", L1, manifestData(), "platform", hours(1), hours(1))
	if _, _, err := m.Prepare(manifestData(), "docs-1", hours(2), hours(2)); err != nil {
		t.Fatal(err)
	}
	if err := m.HandOver("HM-S1", transmitter, 1, strings.Repeat("cd", 32), Deadline{}, false, nil, "docs-1", hours(3), hours(3)); err != nil {
		t.Fatal(err)
	}
	if err := m.RecordReceipt(handReceipt("R-ACC", "HM-S1", ManifestAccepted, hours(5)), hours(6), hours(6)); err != nil {
		t.Fatal(err)
	}
	if err := m.RecordReceipt(handReceipt("R-RET", "HM-S1", ManifestReturned, hours(4)), hours(6), hours(6)); err != nil {
		t.Fatal(err)
	}
	if s := m.State().Submissions[0]; s.Status != SubmissionSent || m.FilingStatus() != ManifestFiled {
		t.Fatalf("the older return does not act: %s %s", s.Status, m.FilingStatus())
	}
	if err := m.DisputeReceipt("R-ACC", "another house's", "docs-2", hours(7), hours(7)); err != nil {
		t.Fatal(err)
	}
	if s := m.State().Submissions[0]; s.Status != SubmissionReturned || m.FilingStatus() != ManifestRejected {
		t.Fatalf("the return acts once the acceptance is disputed: %s %s", s.Status, m.FilingStatus())
	}
	if err := m.HandOver("HM-S2", transmitter, 1, strings.Repeat("cd", 32), Deadline{}, false, nil, "docs-1", hours(8), hours(8)); !errors.Is(err, ErrVersionReturned) {
		t.Fatalf("the returned version again: %v", err)
	}
}

// The owner's decision (十八 2): an L0 house manifest becomes ours (L1) while it was never handed over and has no receipt.
func TestAnL0ManifestTakenOver(t *testing.T) {
	m, _ := NewManifest("T", "HM-5", "DOC-5", "SH-5", "LE", L0, manifestData(), "platform", hours(1), hours(1))
	if !m.TakeOver(hours(2)) || m.State().Level != L1 || !m.NeedsUpdate() || m.TakeOver(hours(2)) {
		t.Fatalf("taken over: %s", m.State().Level)
	}
	answered, _ := NewManifest("T", "HM-6", "DOC-6", "SH-6", "LE", L0, manifestData(), "platform", hours(1), hours(1))
	if err := answered.RecordReceipt(handReceipt("R-1", "", ManifestAccepted, hours(2)), hours(2), hours(2)); err != nil {
		t.Fatal(err)
	}
	if answered.TakeOver(hours(3)) || answered.State().Level != L0 {
		t.Fatal("one with a receipt taken over: another files it")
	}
}

// The recheck of V2.153, N1: a time limit's source is clipped to what the database holds, so that long booking and
// settings change ids never refuse a hand-over.
func TestALongLimitSourceIsClipped(t *testing.T) {
	m, _ := NewManifest("T", "HM-7", "DOC-7", "SH-7", "LE", L1, manifestData(), "platform", hours(1), hours(1))
	if _, _, err := m.Prepare(manifestData(), "docs-1", hours(2), hours(2)); err != nil {
		t.Fatal(err)
	}
	long := Deadline{At: hours(30), Source: "booking " + strings.Repeat("B", 128) + " line 1 leg 1 ETD, less 240 min (evt.HouseManifestAirLimit, change " +
		strings.Repeat("C", 128) + ", settings version 12, not verified)"}
	if err := m.HandOver("HM-S1", transmitter, 1, strings.Repeat("cd", 32), long, false, nil, "docs-1", hours(3), hours(3)); err != nil {
		t.Fatal(err)
	}
	if s := m.State().Submissions[0].Deadline.Source; utf8.RuneCountInString(s) != maxDeadlineSource || !strings.HasPrefix(s, "booking BBB") {
		t.Fatalf("%d runes: %q", utf8.RuneCountInString(s), s)
	}
}
