package bootstrap

import (
	"context"
	"fmt"
	"testing"
	"time"

	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
)

func minutesSetting(key, value string, minutes int64) evtapi.EvtSetting {
	s := evtapi.EvtSetting{Key: key, Value: value}
	if minutes > 0 {
		s.Param = &minutes
	}
	return s
}

func settingsOf(items ...evtapi.EvtSetting) evtSettings {
	out := evtSettings{}
	for _, it := range items {
		out[it.Key] = it
	}
	return out
}

// 验收标准 V2.145 1 and 十一 1/2: a cut-off is checked only when its lead is set; one case, MEDIUM within the lead and
// HIGH once passed; met by its milestone; a cut-off moved is another key; a kind without a milestone is not checked.
func TestDeadlineTriggers(t *testing.T) {
	cutOff := evtHour(30)
	booking := bookapi.CarrierBooking{BookingID: "BK-1", Capacity: bookapi.CapacityVersion{Version: 2, Lines: []bookapi.CapacityLineView{{Line: 1,
		Legs: []bookapi.CapacityLeg{{Flight: "MU587", CutOffs: []bookapi.CutOff{{Kind: "CARGO_ACCEPTANCE", At: cutOff}, {Kind: "DOCUMENTS", At: cutOff},
			{Kind: "SECURITY_SCREENING", At: cutOff}}}, {Flight: "MU9", CutOffs: []bookapi.CutOff{{Kind: "MANIFEST", At: cutOff}}}}}}}}
	view := func(handedOver string) evtapi.MilestoneView {
		return evtapi.MilestoneView{SubjectKind: evtapi.SubjectConsolidation, SubjectID: "C-1", Mode: evtapi.ModeAir, Milestones: []evtapi.Milestone{
			{Code: evtapi.HandedOver, Level: evtapi.LevelConsolidation, Status: handedOver},
			{Code: evtapi.Screened, Level: evtapi.LevelShipment, Status: evtapi.StatusAchieved},
			{Code: evtapi.Manifested, Level: evtapi.LevelConsolidation, Status: evtapi.StatusPending}}}
	}
	ahead := settingsOf(minutesSetting(evtapi.SettingLeadCargoAcceptance, evtapi.SettingAhead, 240),
		minutesSetting(evtapi.SettingLeadSecurityScreening, evtapi.SettingWhenMissed, 0),
		minutesSetting(evtapi.SettingLeadManifest, evtapi.SettingAhead, 60)) // the second leg's: not checked
	if got := deadlineTriggers("C-1", []bookapi.CarrierBooking{booking}, view(evtapi.StatusPending), settingsOf(), evtHour(29)); len(got) != 0 {
		t.Errorf("nothing set, nothing checked: %+v", got)
	}
	got := deadlineTriggers("C-1", []bookapi.CarrierBooking{booking}, view(evtapi.StatusPending), ahead, evtHour(25))
	if len(got) != 2 || got[0].Active || got[1].Active || got[1].Resolution != "SCREENED is recorded" {
		t.Fatalf("before the lead: %+v", got)
	}
	got = deadlineTriggers("C-1", []bookapi.CarrierBooking{booking}, view(evtapi.StatusPartiallyAchieved), ahead, evtHour(27))
	if !got[0].Active || got[0].Severity != evtapi.SeverityMedium || got[0].Key != fmt.Sprintf("BOOK:BK-1:CUTOFF:CARGO_ACCEPTANCE:1:%d", cutOff.Unix()) ||
		!got[0].Since.Equal(evtHour(26)) || got[0].Kind != evtapi.CaseDeadline || got[0].SubjectID != "C-1" {
		t.Fatalf("within the lead, partly handed over: %+v", got[0])
	}
	got = deadlineTriggers("C-1", []bookapi.CarrierBooking{booking}, view(evtapi.StatusPending), ahead, evtHour(30))
	if !got[0].Active || got[0].Severity != evtapi.SeverityHigh || got[0].Key != fmt.Sprintf("BOOK:BK-1:CUTOFF:CARGO_ACCEPTANCE:1:%d", cutOff.Unix()) {
		t.Fatalf("passed: %+v", got[0])
	}
	got = deadlineTriggers("C-1", []bookapi.CarrierBooking{booking}, view(evtapi.StatusAchieved), ahead, evtHour(31))
	if got[0].Active || got[0].Resolution != "HANDED_OVER is recorded" {
		t.Fatalf("met: %+v", got[0])
	}
	moved := booking
	moved.Capacity.Lines = []bookapi.CapacityLineView{{Line: 1, Legs: []bookapi.CapacityLeg{{CutOffs: []bookapi.CutOff{{Kind: "CARGO_ACCEPTANCE", At: evtHour(50)}}}}}}
	if got := deadlineTriggers("C-1", []bookapi.CarrierBooking{moved}, view(evtapi.StatusPending), ahead, evtHour(30)); got[0].Active ||
		got[0].Key == fmt.Sprintf("BOOK:BK-1:CUTOFF:CARGO_ACCEPTANCE:1:%d", cutOff.Unix()) {
		t.Errorf("moved later: %+v", got[0])
	}
	// a co-load's own containers do not apply: no case
	sea := evtapi.MilestoneView{SubjectKind: evtapi.SubjectConsolidation, SubjectID: "C-2", Mode: evtapi.ModeSea, Milestones: []evtapi.Milestone{
		{Code: evtapi.GatedIn, Level: evtapi.LevelConsolidation, Status: evtapi.StatusNotApplicable}}}
	cy := bookapi.CarrierBooking{BookingID: "BK-2", Capacity: bookapi.CapacityVersion{Lines: []bookapi.CapacityLineView{{Line: 1,
		Legs: []bookapi.CapacityLeg{{CutOffs: []bookapi.CutOff{{Kind: "CY_FULL_CONTAINER", At: cutOff}}}}}}}}
	if got := deadlineTriggers("C-2", []bookapi.CarrierBooking{cy}, sea, settingsOf(minutesSetting(evtapi.SettingLeadCYFullContainer, evtapi.SettingAhead, 60)),
		evtHour(31)); len(got) != 0 {
		t.Errorf("not applicable: %+v", got)
	}
}

// 十一 3: overdue against the estimate, else the plan, plus the tolerance; nothing recorded; a consolidation's entries in
// its view, a house's own in the house's; partly achieved is not overdue; a time moved is another key.
func TestOverdueTriggers(t *testing.T) {
	planned, estimated := evtHour(30), evtHour(34)
	consolidation := evtapi.MilestoneView{SubjectKind: evtapi.SubjectConsolidation, SubjectID: "C-1", Mode: evtapi.ModeAir, Milestones: []evtapi.Milestone{
		{Code: evtapi.Departed, Level: evtapi.LevelConsolidation, Status: evtapi.StatusEstimated, Planned: &planned, Estimated: &estimated},
		{Code: evtapi.Arrived, Level: evtapi.LevelConsolidation, Status: evtapi.StatusPending, Planned: &planned},
		{Code: evtapi.Delivered, Level: evtapi.LevelShipment, Status: evtapi.StatusEstimated, Estimated: &planned}}}
	cfg := settingsOf(minutesSetting(evtapi.SettingOverdueAirDeparted, evtapi.SettingAfter, 120), minutesSetting(evtapi.SettingOverdueDelivered, evtapi.SettingAfter, 60))
	got := overdueTriggers(consolidation, "GET /v1/consolidations/C-1/milestones", cfg, evtHour(35))
	if len(got) != 1 || got[0].Active || got[0].Key != fmt.Sprintf("EVT:CONSOLIDATION:C-1:OVERDUE:DEPARTED:%d", estimated.Unix()) {
		t.Fatalf("within the tolerance of the estimate (the arrival's not set, a house's step not the consolidation's): %+v", got)
	}
	got = overdueTriggers(consolidation, "", cfg, evtHour(36).Add(time.Minute))
	if !got[0].Active || got[0].Severity != evtapi.SeverityMedium || got[0].Kind != evtapi.CaseOverdue || got[0].ConsolidationID != "C-1" ||
		!got[0].Since.Equal(evtHour(36)) {
		t.Fatalf("past the estimate and the tolerance: %+v", got[0])
	}
	consolidation.Milestones[0].Status = evtapi.StatusPartiallyAchieved
	if got := overdueTriggers(consolidation, "", cfg, evtHour(40)); got[0].Active || got[0].Resolution != "DEPARTED is recorded" {
		t.Errorf("partly departed is not overdue: %+v", got[0])
	}
	house := evtapi.MilestoneView{SubjectKind: evtapi.SubjectShipment, SubjectID: "SH-1", Mode: evtapi.ModeAir, Milestones: []evtapi.Milestone{
		{Code: evtapi.Departed, Level: evtapi.LevelConsolidation, Status: evtapi.StatusEstimated, Planned: &planned, Estimated: &estimated},
		{Code: evtapi.Delivered, Level: evtapi.LevelShipment, Status: evtapi.StatusEstimated, Estimated: &planned}}}
	got = overdueTriggers(house, "", cfg, evtHour(40))
	if len(got) != 1 || !got[0].Active || got[0].SubjectID != "SH-1" || fmt.Sprint(got[0].Shipments) != "[SH-1]" ||
		got[0].Key != fmt.Sprintf("EVT:SHIPMENT:SH-1:OVERDUE:DELIVERED:%d", planned.Unix()) {
		t.Fatalf("a house's own step, not its consolidation's: %+v", got)
	}
	// the sea departure has its own tolerance
	consolidation.Mode, consolidation.Milestones[0].Status = evtapi.ModeSea, evtapi.StatusEstimated
	if got := overdueTriggers(consolidation, "", cfg, evtHour(80)); len(got) != 0 {
		t.Errorf("the air tolerance on the sea: %+v", got)
	}
}

// 九 2: a booking waits longer than the setting; not set, no case.
func TestUnansweredTriggers(t *testing.T) {
	awaiting := []bookapi.BookingSummary{{BookingID: "BK-1", Status: "REQUESTED", ConsumerID: "C-1", PendingSince: evtHour(10)},
		{BookingID: "BK-2", Status: "REQUESTED", ConsumerID: "C-2", PendingSince: evtHour(10)}}
	if got := unansweredTriggers("C-1", awaiting, settingsOf(), evtHour(40)); len(got) != 0 {
		t.Errorf("not set: %+v", got)
	}
	cfg := settingsOf(minutesSetting(evtapi.SettingBookingUnanswered, evtapi.SettingAfter, 24*60))
	got := unansweredTriggers("C-1", awaiting, cfg, evtHour(30))
	if len(got) != 1 || got[0].Active || got[0].Key != fmt.Sprintf("BOOK:BK-1:UNANSWERED:%d", evtHour(10).Unix()) {
		t.Fatalf("within the wait: %+v", got)
	}
	got = unansweredTriggers("C-1", awaiting, cfg, evtHour(35))
	if !got[0].Active || got[0].Severity != evtapi.SeverityMedium || got[0].Kind != evtapi.CaseBookingUnanswered || !got[0].Since.Equal(evtHour(34)) {
		t.Fatalf("past the wait: %+v", got[0])
	}
}

// 九 1 for the time checks: a cut-off case or an unanswered booking's case shown stands in the place of BOOK's to-do of
// the same cut-off or booking; not shown (another module's list), the to-do stays.
func TestTheToDosShowATimeCaseInPlaceOfBOOKs(t *testing.T) {
	cutOff := evtHour(30)
	due := evtHour(40)
	cases := []evtapi.ExceptionCase{
		{CaseID: "EC-1", Key: cutOffKey("BK-1", "CARGO_ACCEPTANCE", 1, cutOff), Kind: evtapi.CaseDeadline, Severity: evtapi.SeverityHigh, Status: evtapi.CasePending,
			Role: RoleOps, SubjectKind: evtapi.SubjectConsolidation, SubjectID: "C-1", ConsolidationID: "C-1", DueAt: &due, DuePassed: true},
		{CaseID: "EC-2", Key: unansweredKey("BK-2", evtHour(5)), Kind: evtapi.CaseBookingUnanswered, Severity: evtapi.SeverityMedium, Status: evtapi.CasePending,
			Role: RoleOps, SubjectKind: evtapi.SubjectConsolidation, SubjectID: "C-1", ConsolidationID: "C-1"}}
	items := []ToDo{
		{Module: "BOOK", Kind: "CUT_OFF_DUE", Subject: "BK-1", key: cutOffKey("BK-1", "CARGO_ACCEPTANCE", 1, cutOff)},
		{Module: "BOOK", Kind: "CUT_OFF_DUE", Subject: "BK-1", key: cutOffKey("BK-1", "DOCUMENTS", 1, cutOff)},
		{Module: "BOOK", Kind: "AWAITING_CARRIER", Subject: "BK-2", key: unansweredKey("BK-2", evtHour(5))},
		{Module: "BOOK", Kind: "AWAITING_CARRIER", Subject: "BK-3", key: unansweredKey("BK-3", evtHour(5))}}
	w := &Workbench{}
	w.WithCases(casesStub{cases: cases})
	ctx := identity.WithPrincipal(context.Background(), identity.Principal{TenantID: "T", ActorID: "otto", Permissions: []string{"evt:Read"}})
	got, err := w.withCases(w.reading(ctx, "T", "otto"), ListToDos{TenantID: "T"}, "C-1", nil, append([]ToDo(nil), items...))
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, i := range got {
		kept = append(kept, i.Module+" "+i.Kind+" "+i.Subject)
		if i.Subject == "EC-1" && (i.DueAt == nil || !i.DuePassed) {
			t.Errorf("the case's limit: %+v", i)
		}
	}
	if fmt.Sprint(kept) != "[BOOK CUT_OFF_DUE BK-1 BOOK AWAITING_CARRIER BK-3 EVT DEADLINE EC-1 EVT BOOKING_UNANSWERED EC-2]" {
		t.Errorf("shown in place: %v", kept)
	}
	got, _ = w.withCases(w.reading(ctx, "T", "otto"), ListToDos{TenantID: "T", Module: "BOOK"}, "C-1", nil, append([]ToDo(nil), items...))
	if len(got) != 6 {
		t.Errorf("BOOK's list keeps its to-dos: %+v", got)
	}
}
