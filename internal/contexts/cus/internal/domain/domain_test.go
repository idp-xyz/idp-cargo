package domain

import (
	"errors"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC)

func broker(id string, from, until time.Time) Broker {
	return Broker{PartyID: id, CustomsCode: "3101980001", From: from, Until: until, EvidenceRef: "备案回执 " + id}
}

func l1(brokers ...Broker) CapabilityVersion {
	return CapabilityVersion{TenantID: "T", LegalEntityID: "LE", Kind: ExportDeclaration, Level: L1, Brokers: brokers, RecordedBy: "admin-1", RecordedAt: t0}
}

// V2.148 六 3: a capability is L0 or L1 with its brokers, never L2; versions follow one another with a reason and are
// never recorded before the one they follow; the level in force falls to L0 when suspended or when no broker is valid.
func TestFilingCapabilityVersions(t *testing.T) {
	for name, v := range map[string]CapabilityVersion{
		"L1 without brokers":         l1(),
		"L0 with a broker":           {TenantID: "T", LegalEntityID: "LE", Kind: ExportDeclaration, Level: L0, Brokers: []Broker{broker("B", t0, time.Time{})}, RecordedBy: "a", RecordedAt: t0},
		"an unknown level":           {TenantID: "T", LegalEntityID: "LE", Kind: ExportDeclaration, Level: "L3", RecordedBy: "a", RecordedAt: t0},
		"an unknown kind":            {TenantID: "T", LegalEntityID: "LE", Kind: "IMPORT_DECLARATION", Level: L0, RecordedBy: "a", RecordedAt: t0},
		"a broker without a code":    l1(Broker{PartyID: "B", From: t0, EvidenceRef: "x"}),
		"a broker listed twice":      l1(broker("B", t0, time.Time{}), broker("B", t0, time.Time{})),
		"a validity ending first":    l1(broker("B", t0, t0)),
		"a broker without its proof": l1(Broker{PartyID: "B", CustomsCode: "3101980001", From: t0}),
	} {
		if _, err := RecordCapability(nil, v); !errors.Is(err, ErrInvalidCapability) {
			t.Errorf("%s: %v", name, err)
		}
	}
	l2 := l1()
	l2.Level = L2
	if _, err := RecordCapability(nil, l2); !errors.Is(err, ErrL2NotOffered) || !strings.Contains(err.Error(), "CUS_L2_NOT_OFFERED") {
		t.Fatalf("L2: %v", err)
	}

	v1, err := RecordCapability(nil, l1(broker("B2", t0, time.Time{}), broker("B1", t0, t0.Add(48*time.Hour))))
	if err != nil {
		t.Fatal(err)
	}
	if v1.Version != 1 || v1.Status != Active || v1.Brokers[0].PartyID != "B1" {
		t.Fatalf("v1 = %+v", v1)
	}
	if got := v1.LevelAt(t0.Add(time.Hour)); got != L1 {
		t.Fatalf("level in force = %s", got)
	}
	if _, ok := v1.BrokerAt("B1", t0.Add(72*time.Hour)); ok {
		t.Fatal("B1's registration has ended by then")
	}
	if _, ok := v1.BrokerAt("B2", t0.Add(72*time.Hour)); !ok {
		t.Fatal("B2's registration is open-ended")
	}
	if _, ok := v1.BrokerAt("B2", t0.Add(-time.Second)); ok {
		t.Fatal("B2 is not valid before its registration")
	}

	next := l1(broker("B1", t0, time.Time{}))
	next.RecordedAt = t0.Add(time.Hour)
	if _, err := RecordCapability(&v1, next); !errors.Is(err, ErrInvalidCapability) {
		t.Fatalf("a second version without a reason: %v", err)
	}
	next.Reason = "B2 no longer used"
	next.RecordedAt = t0.Add(-time.Hour)
	if _, err := RecordCapability(&v1, next); !errors.Is(err, ErrInvalidCapability) {
		t.Fatalf("a version recorded before the one it follows: %v", err)
	}
	next.RecordedAt = t0.Add(time.Hour)
	v2, err := RecordCapability(&v1, next)
	if err != nil || v2.Version != 2 {
		t.Fatalf("v2 = %+v %v", v2, err)
	}

	s, err := Suspend(&v2, "the broker's credit was downgraded", "admin-1", t0.Add(2*time.Hour))
	if err != nil || s.Version != 3 || s.Status != Suspended || s.Level != L1 || len(s.Brokers) != 1 {
		t.Fatalf("suspended = %+v %v", s, err)
	}
	if s.LevelAt(t0.Add(3*time.Hour)) != L0 {
		t.Fatal("a suspended capability is L0 in force")
	}
	if _, ok := s.BrokerAt("B1", t0.Add(3*time.Hour)); ok {
		t.Fatal("no broker is in force while suspended")
	}
	if _, err := Suspend(&s, "again", "admin-1", t0.Add(3*time.Hour)); !errors.Is(err, ErrInvalidCapability) {
		t.Fatalf("a suspension of a suspended capability: %v", err)
	}
	if _, err := Suspend(nil, "none", "admin-1", t0); !errors.Is(err, ErrInvalidCapability) {
		t.Fatalf("a suspension of no capability: %v", err)
	}
	back := l1(broker("B1", t0, time.Time{}))
	back.Reason, back.RecordedAt = "the downgrade was lifted", t0.Add(4*time.Hour)
	if v4, err := RecordCapability(&s, back); err != nil || v4.Version != 4 || v4.LevelAt(t0.Add(5*time.Hour)) != L1 {
		t.Fatalf("recorded again after the suspension: %+v %v", v4, err)
	}
	none := CapabilityVersion{TenantID: "T", LegalEntityID: "LE", Kind: ExportDeclaration, Level: L1, Brokers: []Broker{broker("B", t0.Add(time.Hour), time.Time{})},
		RecordedBy: "a", RecordedAt: t0}
	if v, err := RecordCapability(nil, none); err != nil || v.LevelAt(t0) != L0 {
		t.Fatalf("an L1 version none of whose brokers is valid yet is L0 in force: %+v %v", v, err)
	}
}

func exporter() Exporter {
	return Exporter{PartyID: "SHIPPER", PartyRevision: 3, IdentifierType: IdentifierUSCC, Identifier: "91310115MA1K4AB12X"}
}

func draft(f Filer) CaseDraft {
	return CaseDraft{TenantID: "T", CaseID: "CC-1", ShipmentID: "SH-1", LegalEntityID: "LE", OrderIDs: []string{"O-2", "O-1", "O-2"}, Exporter: exporter(),
		Filer: f, OpenedBy: "docs-1"}
}

// V2.148 六 4-6: a case opens with its exporter's code, filed by the exporter at L0 or by a broker the capability in
// force lists at L1; a broker's case is entrusted (IN_PROGRESS); documents are versions; a cancelled case takes nothing.
func TestCustomsCase(t *testing.T) {
	if _, _, ok := ExporterIdentifier(map[string]string{IdentifierUSCC: "not a code", IdentifierCustoms: "3101980001"}); !ok {
		t.Fatal("the customs code when the credit code is not valid")
	}
	if k, _, _ := ExporterIdentifier(map[string]string{IdentifierUSCC: "91310115MA1K4AB12X", IdentifierCustoms: "3101980001"}); k != IdentifierUSCC {
		t.Fatal("the credit code first")
	}
	if _, _, ok := ExporterIdentifier(map[string]string{"AEO": "CN1234567890"}); ok {
		t.Fatal("an AEO code is not the exporter's code")
	}

	d := draft(FilerExporter)
	d.Exporter.Identifier = "91310115MA1K4AB12"
	if _, err := OpenCase(d, t0, t0); !errors.Is(err, ErrInvalidCase) || !strings.Contains(err.Error(), "CUS_EXPORTER_NO_CODE") {
		t.Fatalf("an exporter without a valid code: %v", err)
	}
	d = draft(FilerExporter)
	d.BrokerPartyID = "B1"
	if _, err := OpenCase(d, t0, t0); !errors.Is(err, ErrInvalidCase) {
		t.Fatalf("an exporter's case naming a broker: %v", err)
	}
	c, err := OpenCase(draft(FilerExporter), t0, t0)
	if err != nil {
		t.Fatal(err)
	}
	st := c.State()
	if st.Level != L0 || st.Status != CaseOpen || strings.Join(st.OrderIDs, ",") != "O-1,O-2" || len(c.Pending()) != 1 {
		t.Fatalf("exporter's case = %+v", st)
	}
	if err := c.RecordEntrustment(Entrustment{Method: "PAPER", Reference: "W-1", From: t0}, "docs-1", t0, t0); !errors.Is(err, ErrNoEntrustment) {
		t.Fatalf("an entrustment of an exporter's case: %v", err)
	}

	cap1, err := RecordCapability(nil, l1(broker("B1", t0, time.Time{})))
	if err != nil {
		t.Fatal(err)
	}
	d = draft(FilerBroker)
	d.BrokerPartyID = "B9"
	d.Capability, d.Current, d.Checked = &cap1, &cap1, t0.Add(time.Hour)
	if _, err := OpenCase(d, t0.Add(time.Hour), t0.Add(time.Hour)); !errors.Is(err, ErrInvalidCase) || !strings.Contains(err.Error(), "CUS_BROKER_NOT_IN_CAPABILITY") {
		t.Fatalf("a broker the capability does not list: %v", err)
	}
	d.BrokerPartyID, d.Capability, d.Current = "B1", nil, &cap1
	if _, err := OpenCase(d, t0.Add(time.Hour), t0.Add(time.Hour)); !errors.Is(err, ErrInvalidCase) {
		t.Fatalf("a broker without a capability in force: %v", err)
	}
	// review finding 4: a case dated before a suspension, entered after it, is refused
	suspended, err := Suspend(&cap1, "the broker's credit was downgraded", "admin-1", t0.Add(2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	d.Capability, d.Current, d.Checked = &cap1, &suspended, t0.Add(3*time.Hour)
	if _, err := OpenCase(d, t0.Add(time.Hour), t0.Add(3*time.Hour)); !errors.Is(err, ErrInvalidCase) || !strings.Contains(err.Error(), "in force now") {
		t.Fatalf("a case dated before the suspension, entered after it: %v", err)
	}
	d.Checked = time.Time{}
	d.Current = &cap1
	if _, err := OpenCase(d, t0.Add(time.Hour), t0.Add(time.Hour)); !errors.Is(err, ErrInvalidCase) {
		t.Fatalf("no moment the capability was read: %v", err)
	}
	// recheck finding 4(b): a case dated ahead of the moment it is checked is checked at that moment, not at its time;
	// B2's registration ends between the two: the case opens, as it is valid when checked
	short, err := RecordCapability(nil, l1(broker("B2", t0, t0.Add(5*time.Minute))))
	if err != nil {
		t.Fatal(err)
	}
	ahead := draft(FilerBroker)
	ahead.BrokerPartyID, ahead.Capability, ahead.Current, ahead.Checked = "B2", &short, &short, t0.Add(time.Minute)
	if _, err := OpenCase(ahead, t0.Add(6*time.Minute), t0.Add(time.Minute)); err != nil {
		t.Fatalf("a case dated ahead: %v", err)
	}
	if got := Then(t0.Add(6*time.Minute), t0.Add(time.Minute)); !got.Equal(t0.Add(time.Minute)) {
		t.Fatalf("Then of a time ahead = %v", got)
	}
	if got := Then(t0, t0.Add(time.Minute)); !got.Equal(t0) {
		t.Fatalf("Then of a time past = %v", got)
	}
	d.Checked = t0.Add(time.Hour)
	d.Current = nil
	if _, err := OpenCase(d, t0.Add(time.Hour), t0.Add(time.Hour)); !errors.Is(err, ErrInvalidCase) {
		t.Fatalf("no capability known now: %v", err)
	}
	d.Current = &cap1
	b, err := OpenCase(d, t0.Add(time.Hour), t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if st := b.State(); st.Level != L1 || st.CapabilityVersion != 1 || st.BrokerCustomsCode != "3101980001" {
		t.Fatalf("broker's case = %+v", st)
	}
	at := t0.Add(2 * time.Hour)
	for name, e := range map[string]Entrustment{
		"an unknown method":       {Method: "FAX", Reference: "W-1", From: t0},
		"no reference":            {Method: "PAPER", From: t0},
		"no validity":             {Method: "PAPER", Reference: "W-1"},
		"a bad digest":            {Method: "PAPER", Reference: "W-1", From: t0, EvidenceSHA256: "ABC"},
		"a validity ending first": {Method: "ELECTRONIC", Reference: "W-1", From: t0, Until: t0},
	} {
		if err := b.RecordEntrustment(e, "docs-1", at, at); !errors.Is(err, ErrInvalidCase) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := b.RecordEntrustment(Entrustment{Method: "ELECTRONIC", Reference: "单一窗口委托 2026-0001", From: t0}, "docs-1", at, at); err != nil {
		t.Fatal(err)
	}
	if err := b.RecordEntrustment(Entrustment{Method: "PAPER", Reference: "W-2", From: t0}, "docs-1", at, at); !errors.Is(err, ErrInvalidCase) {
		t.Fatalf("a second entrustment without a reason: %v", err)
	}
	if b.State().Status != CaseInProgress {
		t.Fatal("an entrusted case is in progress")
	}
	if err := b.AddDocument(Document{DocumentID: "INV", Type: "COMMERCIAL_INVOICE", Reference: "INV-001", IssuedOn: "2026-12-20", EvidenceRef: "dms://inv-001"},
		"docs-1", at, at); err != nil {
		t.Fatal(err)
	}
	for name, doc := range map[string]Document{
		"a second version without a reason": {DocumentID: "INV", Type: "COMMERCIAL_INVOICE", Reference: "INV-001A", EvidenceRef: "dms://inv-001a"},
		"an unknown type":                   {DocumentID: "X", Type: "BILL_OF_LADING", Reference: "x", EvidenceRef: "x"},
		"a date that is no date":            {DocumentID: "X", Type: "OTHER", Reference: "x", EvidenceRef: "x", IssuedOn: "20/12/2026"},
		"no place it is kept":               {DocumentID: "X", Type: "OTHER", Reference: "x"},
	} {
		if err := b.AddDocument(doc, "docs-1", at, at); !errors.Is(err, ErrInvalidCase) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := b.AddDocument(Document{DocumentID: "INV", Type: "COMMERCIAL_INVOICE", Reference: "INV-001A", EvidenceRef: "dms://inv-001a",
		Reason: "the customer reissued the invoice"}, "docs-1", at, at); err != nil {
		t.Fatal(err)
	}
	if docs := b.AddedDocuments(); len(docs) != 2 || docs[1].Version != 2 {
		t.Fatalf("documents added = %+v", docs)
	}
	restored, err := RestoreCase(b.State())
	if err != nil || len(restored.AddedDocuments()) != 0 || len(restored.AddedEntrustments()) != 0 {
		t.Fatalf("restored: %v", err)
	}
	if err := b.Cancel("", "docs-1", at); !errors.Is(err, ErrInvalidCase) {
		t.Fatalf("a cancellation without a reason: %v", err)
	}
	if err := b.Cancel("the customer files it itself", "docs-1", at); err != nil {
		t.Fatal(err)
	}
	if err := b.AddDocument(Document{DocumentID: "PL", Type: "PACKING_LIST", Reference: "PL-1", EvidenceRef: "x"}, "docs-1", at, at); !errors.Is(err, ErrCaseClosed) {
		t.Fatalf("a document of a cancelled case: %v", err)
	}
	if err := b.Cancel("again", "docs-1", at); !errors.Is(err, ErrCaseClosed) {
		t.Fatalf("a cancelled case cancelled again: %v", err)
	}
	types := []string{}
	for _, e := range b.Pending() {
		types = append(types, e.Type)
	}
	if got := strings.Join(types, " "); got != "CustomsCaseOpened.v1 CustomsEntrustmentRecorded.v1 SupportingDocumentAdded.v1 SupportingDocumentAdded.v1 CustomsCaseCancelled.v1" {
		t.Fatalf("events = %s", got)
	}
}
