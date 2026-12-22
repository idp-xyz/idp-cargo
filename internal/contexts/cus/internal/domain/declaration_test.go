package domain

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func facts() Facts {
	return Facts{ExporterCode: "91350100M000100Y43", ExporterName: "上海示例贸易有限公司", DeclaringUnitCode: "3101980001", DeclaringUnitName: "上海报关有限公司",
		Mode: "SEA", Conveyance: "EVER GIVEN", Voyage: "0123E", BillNumber: BillNumber("SEA", "EGLV1234567", "SHAS0000001"), PortOfLoading: "CNSHA",
		PortOfDischarge: "DEHAM", Packs: 6, PackageType: "CT", GrossGrams: 300_000, Consignee: "HAMBURG IMPORTS GMBH", Incoterms: "FOB",
		Document: DocRef{DocumentID: "D-1", Version: 2, SHA256: strings.Repeat("ab", 32)}}
}

func input() Input {
	return Input{CustomsOfExit: "2201", TradeMode: "0110", TradeCountry: "de", DestinationCountry: "DE", NetKg: "270", Currency: "usd", TotalAmount: "12000",
		Lines: []Line{
			{HSCode: "8471300000", Name: "笔记本电脑", Elements: "1|0|便携式|品牌:无", Quantity: "40", Unit: "台", LegalQuantity: "40", LegalUnit: "台", Packs: 4,
				GrossKg: "200", NetKg: "180", UnitPrice: "200", Total: "8000", Currency: "USD", Origin: "CN", Destination: "DE", SourceOfGoods: "31159"},
			{HSCode: "8504401400", Name: "电源适配器", Elements: "1|0|笔记本用", Quantity: "40", Unit: "个", LegalQuantity: "40", LegalUnit: "个", Packs: 2,
				GrossKg: "100", NetKg: "90", UnitPrice: "100", Total: "4000", Currency: "USD", Origin: "CN", Destination: "DE", SourceOfGoods: "31159"},
		}}
}

// V2.149 (验收标准_阶段7 六 V2.149 1-2, 九 2-3): a declaration's content from the facts and the operator, each value with
// its source; the checks before it is prepared; the differences between versions.
func TestDeclarationContent(t *testing.T) {
	c := Compose(facts(), input())
	h := c.Header
	if h.BillNumber.Value != "EGLV1234567*SHAS0000001" || h.BillNumber.Source != SourceDOC || h.TransactionMode != (Field{"FOB", SourceCOM}) ||
		h.ProductionUnitCode != (Field{"91350100M000100Y43", SourceCase}) || h.Marks != (Field{"N/M", SourceDefault}) || h.GrossKg.Value != "300" ||
		h.Currency.Value != "USD" || h.TradeCountry.Value != "DE" || c.Lines[1].LineNo != 2 {
		t.Fatalf("composed: %+v", c)
	}
	if BillNumber("AIR", "781-12345675", "SHA0000001") != "781-12345675_SHA0000001" || BillNumber("SEA", "", "SHAS1") != "SHAS1" {
		t.Fatal("bill numbers")
	}
	if p := Problems(c); len(p) != 0 {
		t.Fatalf("a complete content: %v", p)
	}
	if again := Compose(facts(), InputOf(c)); len(Changes(c, again)) != 0 || again.Digest() != c.Digest() {
		t.Fatalf("composed again from the same facts: %v", Changes(c, again))
	}
	f := facts()
	f.Voyage = "0125E"
	changes := Changes(c, Compose(f, InputOf(c)))
	if len(changes) != 1 || changes[0] != (Change{Field: "header.voyage.value", From: "0123E", To: "0125E"}) {
		t.Fatalf("a changed voyage: %+v", changes)
	}

	bad := input()
	bad.NetKg = "260"
	bad.Lines[0].HSCode = "84713000"
	bad.Lines[1].Packs = 1
	bad.Lines[1].Currency = "EUR"
	bad.Lines[1].NetKg = "120"
	p := strings.Join(Problems(Compose(facts(), bad)), "; ")
	for _, want := range []string{"line 1: the HS code is 10 digits", "the lines' packs (5) are not the header's (6)", "line 2: the currency is the header's",
		"line 2: the net weight is above the gross weight", "the lines' net_kg"} {
		if !strings.Contains(p, want) {
			t.Errorf("missing %q in %s", want, p)
		}
	}
	empty := Compose(Facts{}, Input{})
	if p := strings.Join(Problems(empty), "; "); !strings.Contains(p, "customs_of_exit is missing") || !strings.Contains(p, "a declaration has goods lines") {
		t.Fatalf("an empty content: %s", p)
	}
	other := input()
	other.TransactionMode, other.CustomsOfExit = "CIF", "22010"
	h2 := Compose(facts(), other).Header
	if h2.TransactionMode != (Field{"CIF", SourceOperator}) || !slices.Contains(Problems(Compose(facts(), other)), "customs_of_exit is a customs district's four digits") {
		t.Fatalf("overrides and forms: %+v", h2)
	}
	if TransactionModeOf("DAP") != "CIF" || TransactionModeOf("CPT") != "C&F" || TransactionModeOf("FCA") != "FOB" || TransactionModeOf("") != "" {
		t.Fatal("transaction modes")
	}
}

func inProgress(t *testing.T) *Case {
	t.Helper()
	cap1, err := RecordCapability(nil, l1(broker("B1", t0, time.Time{})))
	if err != nil {
		t.Fatal(err)
	}
	d := draft(FilerBroker)
	d.BrokerPartyID, d.Capability, d.Current, d.Checked = "B1", &cap1, &cap1, t0
	c, err := OpenCase(d, t0, t0)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.RecordEntrustment(Entrustment{Method: "ELECTRONIC", Reference: "E-1", From: t0}, "docs-1", t0, t0); err != nil {
		t.Fatal(err)
	}
	return c
}

// V2.149 (六 V2.149 2-5): drafts, preparing against the facts, new versions with a reason, hand-overs one at a time,
// their outcomes, and a hand-over blocked.
func TestDeclarationLifecycle(t *testing.T) {
	open := draft(FilerExporter)
	exporterCase, _ := OpenCase(open, t0, t0)
	if _, err := DraftDeclaration(exporterCase, "D-1", Compose(facts(), input()), "docs-1", t0, t0); !errors.Is(err, ErrCaseNotInProgress) {
		t.Fatalf("a declaration of a case not in progress: %v", err)
	}
	c := inProgress(t)
	at := t0.Add(time.Hour)
	d, err := DraftDeclaration(c, "D-1", Compose(facts(), Input{CustomsOfExit: "2201"}), "docs-1", at, at)
	if err != nil {
		t.Fatal(err)
	}
	if d.Status() != DeclarationDraft {
		t.Fatalf("status %s", d.Status())
	}
	if _, _, err := d.Prepare(Compose(facts(), Input{CustomsOfExit: "2201"}), "docs-1", at, at); !errors.Is(err, ErrIncomplete) {
		t.Fatalf("an incomplete draft: %v", err)
	}
	if err := d.SaveDraft(Compose(facts(), input()), "", "docs-1", at, at); err != nil {
		t.Fatal(err)
	}
	f := facts()
	f.Conveyance = "EVER GLORY"
	if changes, _, err := d.Prepare(Compose(f, input()), "docs-2", at, at); !errors.Is(err, ErrSourcesChanged) || len(changes) != 1 {
		t.Fatalf("a vessel changed since the draft: %v %v", changes, err)
	}
	if _, _, err := d.Prepare(Compose(facts(), input()), "docs-2", at, at); err != nil {
		t.Fatal(err)
	}
	v1 := d.Latest()
	if v1.Status != VersionPrepared || v1.SHA256 != v1.Content.Digest() || d.Status() != DeclarationPrepared {
		t.Fatalf("v1 = %+v", v1)
	}
	if err := d.SaveDraft(Compose(facts(), input()), "", "docs-1", at, at); !errors.Is(err, ErrInvalidDeclaration) {
		t.Fatalf("a second version without a reason: %v", err)
	}
	b := Broker{PartyID: "B1", CustomsCode: "3101980001"}
	pdf := strings.Repeat("cd", 32)
	if err := d.HandOver("S-1", b, 1, pdf, "docs-1", at, at); err != nil {
		t.Fatal(err)
	}
	if d.Status() != DeclarationSubmitted {
		t.Fatalf("status %s", d.Status())
	}
	if err := d.HandOver("S-2", b, 1, pdf, "docs-1", at, at); !errors.Is(err, ErrHandedOver) {
		t.Fatalf("a second hand-over while the first holds the version: %v", err)
	}
	if err := d.SaveDraft(Compose(facts(), input()), "a correction", "docs-1", at, at); !errors.Is(err, ErrHandedOver) {
		t.Fatalf("a new version while handed over: %v", err)
	}
	for name, o := range map[string]struct {
		outcome       Outcome
		evidence, why string
	}{
		"not received of a sent hand-over": {OutcomeNotReceived, "mail", "no answer"},
		"a receipt without its evidence":   {OutcomeAcknowledged, "", ""},
		"a failure without its reason":     {OutcomeFailed, "mail", ""},
	} {
		if err := d.RecordOutcome("S-1", o.outcome, o.evidence, "", o.why, "docs-1", at, at); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if err := d.RecordOutcome("S-1", OutcomeUnknown, "", "", "", "docs-1", at, at); err != nil {
		t.Fatal(err)
	}
	if err := d.HandOver("S-2", b, 1, pdf, "docs-1", at, at); !errors.Is(err, ErrHandedOver) {
		t.Fatalf("a hand-over while the first is UNKNOWN: %v", err)
	}
	if err := d.RecordOutcome("S-1", OutcomeNotReceived, "the broker's mail of 10:20", "", "the broker has no such mail", "docs-1", at, at); err != nil {
		t.Fatal(err)
	}
	if err := d.RecordOutcome("S-1", OutcomeAcknowledged, "mail", "", "", "docs-1", at, at); !errors.Is(err, ErrOutcome) {
		t.Fatalf("an outcome of a failed hand-over: %v", err)
	}
	if d.Status() != DeclarationPrepared {
		t.Fatalf("status after not received: %s", d.Status())
	}
	if err := d.SaveDraft(Compose(facts(), input()), "the invoice was corrected", "docs-1", at, at); err != nil {
		t.Fatal(err)
	}
	if d.Status() != DeclarationDraft || d.Latest().No != 2 {
		t.Fatalf("v2: %s %d", d.Status(), d.Latest().No)
	}
	if err := d.HandOver("S-2", b, 1, pdf, "docs-1", at, at); !errors.Is(err, ErrNotPrepared) {
		t.Fatalf("a hand-over of a draft: %v", err)
	}
	if _, _, err := d.Prepare(Compose(facts(), input()), "docs-2", at, at); err != nil {
		t.Fatal(err)
	}
	st := d.State()
	if st.Versions[0].Status != VersionSuperseded || st.Versions[1].Status != VersionPrepared {
		t.Fatalf("versions %s %s", st.Versions[0].Status, st.Versions[1].Status)
	}
	if err := d.Block("S-2", "B1", "the capability is suspended", "docs-1", at, at); err != nil {
		t.Fatal(err)
	}
	if err := d.HandOver("S-3", b, 1, pdf, "docs-1", at, at); err != nil {
		t.Fatalf("a hand-over after a blocked one: %v", err)
	}
	if err := d.RecordOutcome("S-3", OutcomeAcknowledged, "the broker's receipt", "", "", "docs-1", at.Add(time.Minute), at); err != nil {
		t.Fatal(err)
	}
	types := []string{}
	for _, e := range d.Pending() {
		types = append(types, strings.TrimSuffix(e.Type, ".v1"))
	}
	if got := strings.Join(types, " "); got != "DeclarationDrafted DeclarationRevised DeclarationPrepared FilingSubmitted FilingSubmissionOutcomeRecorded "+
		"FilingSubmissionOutcomeRecorded DeclarationRevised DeclarationPrepared FilingBlocked FilingSubmitted FilingSubmissionOutcomeRecorded" {
		t.Fatalf("events = %s", got)
	}
	restored, err := RestoreDeclaration(d.State())
	if err != nil || restored.Status() != DeclarationSubmitted {
		t.Fatalf("restored: %v", err)
	}
}

// Review of V2.149 (M3, L1): what follows is not dated before what it follows — a version prepared before its draft
// was saved, the next version before the last was prepared, a hand-over before its version was prepared or before what
// became of an earlier one; a line's packs are bounded.
func TestDeclarationTimesAndBounds(t *testing.T) {
	c := inProgress(t)
	at := t0.Add(time.Hour)
	d, err := DraftDeclaration(c, "D-1", Compose(facts(), input()), "docs-1", at, at)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.Prepare(Compose(facts(), input()), "docs-2", at.Add(-time.Minute), at); !errors.Is(err, ErrOutOfOrder) {
		t.Fatalf("prepared before the draft was saved: %v", err)
	}
	if _, _, err := d.Prepare(Compose(facts(), input()), "docs-2", at.Add(time.Minute), at); err != nil {
		t.Fatal(err)
	}
	b, pdf := Broker{PartyID: "B1", CustomsCode: "3101980001"}, strings.Repeat("cd", 32)
	if err := d.HandOver("S-1", b, 1, pdf, "docs-1", at, at); !errors.Is(err, ErrOutOfOrder) {
		t.Fatalf("handed over before the version was prepared: %v", err)
	}
	if err := d.HandOver("S-1", b, 1, pdf, "docs-1", at.Add(2*time.Minute), at); err != nil {
		t.Fatal(err)
	}
	if err := d.RecordOutcome("S-1", OutcomeFailed, "mail", "", "the broker refused the file", "docs-1", at.Add(10*time.Minute), at); err != nil {
		t.Fatal(err)
	}
	if err := d.HandOver("S-2", b, 1, pdf, "docs-1", at.Add(5*time.Minute), at); !errors.Is(err, ErrOutOfOrder) {
		t.Fatalf("handed over before the earlier hand-over failed: %v", err)
	}
	if err := d.SaveDraft(Compose(facts(), input()), "a correction", "docs-1", at, at); !errors.Is(err, ErrOutOfOrder) {
		t.Fatalf("the next version before the last was prepared: %v", err)
	}
	many := input()
	many.Lines[0].Packs = 1 << 62
	if _, err := DraftDeclaration(c, "D-2", Compose(facts(), many), "docs-1", at, at); !errors.Is(err, ErrInvalidDeclaration) {
		t.Fatalf("a line of 2^62 packs: %v", err)
	}
	other := inProgress(t)
	if err := d.InCase(other); err != nil {
		t.Fatalf("its own case in progress: %v", err)
	}
	if err := other.Cancel("wrong shipment", "docs-1", at); err != nil {
		t.Fatal(err)
	}
	if err := d.InCase(other); !errors.Is(err, ErrCaseNotInProgress) {
		t.Fatalf("a cancelled case: %v", err)
	}
}
