package bootstrap

import (
	"fmt"
	"strings"
	"testing"
	"time"

	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
	cusapi "go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
)

// V2.151 (验收标准_阶段7 十三 1, 3): the customs steps from CUS's receipts and release evidence; a hold's case while
// its filing is held; a rejection's case until customs answers the declaration filed again.
func TestCustomsFactsAndTriggers(t *testing.T) {
	at := func(h int) time.Time { return evtHour(h) }
	rec := func(id, sub, kind, status string, h int) cusapi.CustomsReceipt {
		return cusapi.CustomsReceipt{ReceiptID: id, SubmissionID: sub, Kind: kind, Status: status, CustomsAt: at(h), ReceivedAt: at(h + 1),
			DeclarationNo: "220120261000012345", Reason: "申报要素不全"}
	}
	c := customsRead{shipment: "SH-1", caseID: "CC-1", receipts: []cusapi.CustomsReceipt{
		rec("R-0", "HO-1", cusapi.ReceiptAccepted, cusapi.ReceiptStatusDisputed, 1), // disputed: not the first acceptance
		rec("R-1", "HO-1", cusapi.ReceiptAccepted, cusapi.ReceiptStatusVerified, 2),
		rec("R-2", "HO-1", cusapi.ReceiptRejected, cusapi.ReceiptStatusVerified, 3),
		rec("R-3", "HO-2", cusapi.ReceiptHeld, cusapi.ReceiptStatusVerified, 5),
		rec("R-4", "HO-2", cusapi.ReceiptInspection, cusapi.ReceiptStatusPending, 6), // waiting: no case of its own
	}}
	c.decls = []cusapi.ExportDeclaration{{DeclarationID: "D-1", HandOvers: []cusapi.HandOver{
		{SubmissionID: "HO-1", Status: cusapi.SubmissionReturned, Outcomes: []cusapi.HandOverOutcome{{Outcome: cusapi.OutcomeReturned, EvidenceRef: "R-2"}}},
		{SubmissionID: "HO-2", Status: cusapi.SubmissionAcknowledged}},
		Filing: &cusapi.Filing{SubmissionID: "HO-2", Status: cusapi.FilingStatusSubmitted, Held: true, HeldBy: "R-3"}}}
	facts := c.facts()
	if len(facts) != 1 || facts[0].Code != evtapi.CustomsAccepted || !facts[0].At.Equal(at(2)) || facts[0].Source != "CUS" {
		t.Fatalf("accepted, not released: %+v", facts)
	}
	by := func() map[string]evtapi.Trigger {
		out := map[string]evtapi.Trigger{}
		for _, g := range c.triggers() {
			out[g.Key] = g
		}
		return out
	}
	got := by()
	hold, rejected := got["CUS:CC-1:HOLD:HO-2"], got["CUS:D-1:REJECTED:HO-1"]
	if len(got) != 2 || !hold.Active || hold.Kind != evtapi.CaseCustomsHold || hold.Severity != evtapi.SeverityHigh || hold.Role != RoleDocs ||
		!hold.Since.Equal(at(6)) || hold.SubjectID != "SH-1" || !rejected.Active || rejected.Kind != evtapi.CaseDeclarationRejected ||
		rejected.Severity != evtapi.SeverityMedium || !strings.Contains(rejected.Why, "申报要素不全") {
		t.Fatalf("held and rejected: %+v", got)
	}
	// released after the hold, the release evidence in force: the hold is lifted; customs answered the declaration
	// filed again: the rejection's case waits no more; released
	c.receipts = append(c.receipts, rec("R-5", "HO-2", cusapi.ReceiptReleased, cusapi.ReceiptStatusVerified, 7))
	c.decls[0].Filing = &cusapi.Filing{SubmissionID: "HO-2", Status: cusapi.FilingStatusReleased, ReleasedBy: "R-5"}
	c.release = cusapi.CustomsRelease{Status: cusapi.ReleaseReleased, Versions: []cusapi.ReleaseVersion{{Version: 1, ReceiptIDs: []string{"R-5"}, IssuedAt: at(9)}}}
	got = by()
	if hold, rejected = got["CUS:CC-1:HOLD:HO-2"], got["CUS:D-1:REJECTED:HO-1"]; hold.Active || hold.Resolution == "" || rejected.Active ||
		!strings.Contains(rejected.Resolution, "HO-2: RELEASED") {
		t.Fatalf("lifted and answered: %+v", got)
	}
	facts = c.facts()
	if len(facts) != 2 || facts[1].Code != evtapi.CustomsReleased || !facts[1].At.Equal(at(7)) || !facts[1].RecordedAt.Equal(at(9)) {
		t.Fatalf("released: %+v", facts)
	}
	// an exporter's case: its filings by number; no case: nothing
	l0 := customsRead{shipment: "SH-2", caseID: "CC-2", receipts: []cusapi.CustomsReceipt{rec("R-9", "", cusapi.ReceiptHeld, cusapi.ReceiptStatusVerified, 1)},
		filings: []cusapi.Filing{{DeclarationNo: "220120261000012345", Status: cusapi.FilingStatusAccepted, Held: true, HeldBy: "R-9"}}}
	if got := l0.triggers(); len(got) != 1 || got[0].Key != "CUS:CC-2:HOLD:220120261000012345" || !got[0].Active {
		t.Fatalf("an exporter's case held: %+v", got)
	}
	if got := (customsRead{shipment: "SH-3"}).triggers(); len(got) != 0 {
		t.Fatalf("no case: %+v", got)
	}
}

// V2.151 (十三 2): the customs release cut-off (截关) of a booking's first leg is met by CUSTOMS_RELEASED; a house the
// customs steps do not apply to is not judged.
func TestCustomsReleaseCutOff(t *testing.T) {
	cutOff := evtHour(30)
	bk := bookapi.CarrierBooking{BookingID: "BK-1", Capacity: bookapi.CapacityVersion{Version: 1, Lines: []bookapi.CapacityLineView{{Line: 1,
		Legs: []bookapi.CapacityLeg{{Flight: "MU587", CutOffs: []bookapi.CutOff{{Kind: "CUSTOMS_RELEASE", At: cutOff}}}}}}}}
	house := func(id, released string) evtapi.MilestoneView {
		return evtapi.MilestoneView{SubjectKind: evtapi.SubjectShipment, SubjectID: id, Mode: evtapi.ModeAir, Milestones: []evtapi.Milestone{
			{Code: evtapi.CustomsReleased, Level: evtapi.LevelShipment, Status: released}}}
	}
	consolidation := evtapi.MilestoneView{SubjectKind: evtapi.SubjectConsolidation, SubjectID: "C-1", Mode: evtapi.ModeAir}
	houses := map[string]evtapi.MilestoneView{"SH-A": house("SH-A", evtapi.StatusPending), "SH-B": house("SH-B", evtapi.StatusNotApplicable)}
	members := []string{"SH-A", "SH-B"}
	cfg := settingsOf(minutesSetting(evtapi.SettingLeadCustomsRelease, evtapi.SettingAhead, 120))
	key := cutOffKey("BK-1", "CUSTOMS_RELEASE", 1, cutOff)
	got := deadlineTriggers("C-1", []bookapi.CarrierBooking{bk}, consolidation, houses, map[string]link{}, members, cfg, evtHour(29))
	if len(got) != 1 || got[0].Key != key || !got[0].Active || got[0].Severity != evtapi.SeverityMedium || fmt.Sprint(got[0].Shipments) != "[SH-A]" {
		t.Fatalf("near, SH-A not released (SH-B files no declaration): %+v", got)
	}
	if got = deadlineTriggers("C-1", []bookapi.CarrierBooking{bk}, consolidation, houses, map[string]link{}, members, cfg, evtHour(31)); len(got) != 1 ||
		got[0].Severity != evtapi.SeverityHigh {
		t.Fatalf("passed: %+v", got)
	}
	houses["SH-A"] = house("SH-A", evtapi.StatusAchieved)
	if got = deadlineTriggers("C-1", []bookapi.CarrierBooking{bk}, consolidation, houses, map[string]link{}, members, cfg, evtHour(31)); len(got) != 1 ||
		got[0].Active || got[0].Resolution != "CUSTOMS_RELEASED is recorded" {
		t.Fatalf("released: %+v", got)
	}
	houses = map[string]evtapi.MilestoneView{"SH-B": house("SH-B", evtapi.StatusNotApplicable)}
	if got = deadlineTriggers("C-1", []bookapi.CarrierBooking{bk}, consolidation, houses, map[string]link{}, []string{"SH-B"}, cfg, evtHour(31)); len(got) != 0 {
		t.Fatalf("no house files a declaration: %+v", got)
	}
}

// The review of V2.151, M3 and N1: an exporter's case released on customs' document alone, with no acceptance recorded,
// has customs' acceptance from the release; an acceptance of another number later does not move it.
func TestCustomsAcceptedFromTheRelease(t *testing.T) {
	c := customsRead{shipment: "SH-2", caseID: "CC-2", receipts: []cusapi.CustomsReceipt{
		{ReceiptID: "R-1", Kind: cusapi.ReceiptReleased, Status: cusapi.ReceiptStatusVerified, CustomsAt: evtHour(3), ReceivedAt: evtHour(4)},
		{ReceiptID: "R-2", Kind: cusapi.ReceiptCleared, Status: cusapi.ReceiptStatusVerified, CustomsAt: evtHour(2), ReceivedAt: evtHour(4)}},
		release: cusapi.CustomsRelease{Status: cusapi.ReleaseReleased, Versions: []cusapi.ReleaseVersion{{Version: 1, ReceiptIDs: []string{"R-1"}, IssuedAt: evtHour(4)}}}}
	facts := c.facts()
	if len(facts) != 2 || facts[0].Code != evtapi.CustomsAccepted || !facts[0].At.Equal(evtHour(2)) || !strings.Contains(facts[0].Reference, "CLEARED") ||
		facts[1].Code != evtapi.CustomsReleased {
		t.Fatalf("accepted from the first release or clearance: %+v", facts)
	}
	c.receipts = append(c.receipts, cusapi.CustomsReceipt{ReceiptID: "R-3", Kind: cusapi.ReceiptAccepted, Status: cusapi.ReceiptStatusVerified,
		CustomsAt: evtHour(5), ReceivedAt: evtHour(6)})
	if facts = c.facts(); !facts[0].At.Equal(evtHour(2)) {
		t.Fatalf("a later acceptance moved it: %+v", facts[0])
	}
}
