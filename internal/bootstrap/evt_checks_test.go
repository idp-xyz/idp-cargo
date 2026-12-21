package bootstrap

import (
	"context"
	"fmt"
	"slices"
	"strings"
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

// 验收标准 V2.145 1, 十一 1/2 and 十二 2: a cut-off is checked only when its lead is set; one case, MEDIUM within the
// lead and HIGH once passed; met by its milestone for the houses of its booking (each booking alone; screening is a
// house's step); partly achieved is not met; a cut-off moved is another key; a kind without a milestone is not checked.
func TestDeadlineTriggers(t *testing.T) {
	cutOff := evtHour(30)
	booking := func(id, flight string, at time.Time, kinds ...string) bookapi.CarrierBooking {
		var cutOffs []bookapi.CutOff
		for _, k := range kinds {
			cutOffs = append(cutOffs, bookapi.CutOff{Kind: k, At: at})
		}
		return bookapi.CarrierBooking{BookingID: id, Capacity: bookapi.CapacityVersion{Version: 1, Lines: []bookapi.CapacityLineView{{Line: 1,
			Legs: []bookapi.CapacityLeg{{Flight: flight, CutOffs: cutOffs}, {Flight: flight + "-2", CutOffs: []bookapi.CutOff{{Kind: "MANIFEST", At: at}}}}}}}}
	}
	house := func(id, handedOver, screened string) evtapi.MilestoneView {
		return evtapi.MilestoneView{SubjectKind: evtapi.SubjectShipment, SubjectID: id, Mode: evtapi.ModeAir, Milestones: []evtapi.Milestone{
			{Code: evtapi.Screened, Level: evtapi.LevelShipment, Status: screened},
			{Code: evtapi.HandedOver, Level: evtapi.LevelConsolidation, Status: handedOver, Derivation: "INHERITED"},
			{Code: evtapi.Manifested, Level: evtapi.LevelConsolidation, Status: evtapi.StatusPending}}}
	}
	consolidation := evtapi.MilestoneView{SubjectKind: evtapi.SubjectConsolidation, SubjectID: "C-1", Mode: evtapi.ModeAir, Milestones: []evtapi.Milestone{
		{Code: evtapi.HandedOver, Level: evtapi.LevelConsolidation, Status: evtapi.StatusPartiallyAchieved},
		{Code: evtapi.Manifested, Level: evtapi.LevelConsolidation, Status: evtapi.StatusPending}}} // no SCREENED: a house's step
	bk1 := booking("BK-1", "MU587", cutOff, "CARGO_ACCEPTANCE", "DOCUMENTS", "SECURITY_SCREENING")
	bk2 := booking("BK-2", "MU589", evtHour(54), "CARGO_ACCEPTANCE")
	houses := map[string]evtapi.MilestoneView{"SH-A": house("SH-A", evtapi.StatusAchieved, evtapi.StatusAchieved),
		"SH-B": house("SH-B", evtapi.StatusPending, evtapi.StatusPending)}
	linked := map[string]link{"SH-A": {"BK-1", 1}, "SH-B": {"BK-2", 0}} // line 0: a booking of one line
	members := []string{"SH-A", "SH-B"}
	cfg := settingsOf(minutesSetting(evtapi.SettingLeadCargoAcceptance, evtapi.SettingAhead, 240),
		minutesSetting(evtapi.SettingLeadSecurityScreening, evtapi.SettingWhenMissed, 0),
		minutesSetting(evtapi.SettingLeadManifest, evtapi.SettingAhead, 60)) // the second leg's: not checked
	both := []bookapi.CarrierBooking{bk1, bk2}
	if got := deadlineTriggers("C-1", both, consolidation, houses, linked, members, settingsOf(), evtHour(29)); len(got) != 0 {
		t.Errorf("nothing set, nothing checked: %+v", got)
	}
	by := func(got []evtapi.Trigger) map[string]evtapi.Trigger {
		out := map[string]evtapi.Trigger{}
		for _, g := range got {
			out[g.Key] = g
		}
		return out
	}
	accept1, screen1 := cutOffKey("BK-1", "CARGO_ACCEPTANCE", 1, cutOff), cutOffKey("BK-1", "SECURITY_SCREENING", 1, cutOff)
	accept2 := cutOffKey("BK-2", "CARGO_ACCEPTANCE", 1, evtHour(54))
	// BK-1's one house handed over and screened: met, though the consolidation's hand-over is partial (the reviewer's M1)
	got := by(deadlineTriggers("C-1", both, consolidation, houses, linked, members, cfg, evtHour(31)))
	if len(got) != 3 || got[accept1].Active || got[accept1].Resolution != "HANDED_OVER is recorded" || got[screen1].Active || got[accept2].Active {
		t.Fatalf("BK-1 met by its house: %+v", got)
	}
	// BK-2's house not handed over: within BK-2's lead, MEDIUM, for SH-B; once passed, HIGH
	got = by(deadlineTriggers("C-1", both, consolidation, houses, linked, members, cfg, evtHour(51)))
	if g := got[accept2]; !g.Active || g.Severity != evtapi.SeverityMedium || fmt.Sprint(g.Shipments) != "[SH-B]" || !g.Since.Equal(evtHour(50)) ||
		g.Kind != evtapi.CaseDeadline || g.SubjectID != "C-1" {
		t.Fatalf("BK-2 within its lead: %+v", g)
	}
	if g := by(deadlineTriggers("C-1", both, consolidation, houses, linked, members, cfg, evtHour(54)))[accept2]; !g.Active || g.Severity != evtapi.SeverityHigh {
		t.Fatalf("BK-2 passed: %+v", g)
	}
	// the screening of BK-1's house not done, an hour past the cut-off: HIGH (the reviewer's H1)
	houses["SH-A"] = house("SH-A", evtapi.StatusAchieved, evtapi.StatusPending)
	if g := by(deadlineTriggers("C-1", both, consolidation, houses, linked, members, cfg, evtHour(31)))[screen1]; !g.Active || g.Severity != evtapi.SeverityHigh ||
		fmt.Sprint(g.Shipments) != "[SH-A]" {
		t.Fatalf("screening missed: %+v", g)
	}
	// a short receipt: partly handed over is not met (十二 2)
	houses["SH-A"] = house("SH-A", evtapi.StatusPartiallyAchieved, evtapi.StatusAchieved)
	if g := by(deadlineTriggers("C-1", both, consolidation, houses, linked, members, cfg, evtHour(31)))[accept1]; !g.Active {
		t.Fatalf("partly handed over: %+v", g)
	}
	// members linked to no booking go with every booking (the review's N2): here both, for BK-1
	got = by(deadlineTriggers("C-1", []bookapi.CarrierBooking{bk1}, consolidation, houses, map[string]link{}, members, cfg, evtHour(31)))
	if len(got) != 2 || !got[accept1].Active || fmt.Sprint(got[accept1].Shipments) != "[SH-A SH-B]" || !got[screen1].Active ||
		fmt.Sprint(got[screen1].Shipments) != "[SH-B]" {
		t.Fatalf("no house linked: %+v", got)
	}
	// one house linked and handed over, another not linked and not: not met, for the one not linked
	houses["SH-A"] = house("SH-A", evtapi.StatusAchieved, evtapi.StatusAchieved)
	got = by(deadlineTriggers("C-1", []bookapi.CarrierBooking{bk1}, consolidation, houses, map[string]link{"SH-A": {"BK-1", 1}}, members, cfg, evtHour(31)))
	if g := got[accept1]; !g.Active || fmt.Sprint(g.Shipments) != "[SH-B]" {
		t.Fatalf("a member not linked: %+v", g)
	}
	// a house linked to another booking of the consolidation is not this one's; a consolidation with no houses is judged
	// by its own view
	if got := deadlineTriggers("C-1", []bookapi.CarrierBooking{bk1, bk2}, consolidation, houses, map[string]link{"SH-A": {"BK-2", 1}, "SH-B": {"BK-2", 1}},
		members, cfg, evtHour(31)); slices.ContainsFunc(got, func(g evtapi.Trigger) bool { return strings.HasPrefix(g.Key, "BOOK:BK-1:") }) {
		t.Errorf("a line with no cargo of its own: %+v", got)
	}
	if got := by(deadlineTriggers("C-1", []bookapi.CarrierBooking{bk1}, consolidation, nil, nil, nil, cfg, evtHour(31))); !got[accept1].Active ||
		got[accept1].Shipments != nil || len(got) != 1 {
		t.Errorf("no houses: %+v", got)
	}
	// a house still linked to a booking released (the review's N5): it goes with the consolidation's bookings; a house
	// linked to a line the booking no longer has: with each of its lines
	houses["SH-A"] = house("SH-A", evtapi.StatusPending, evtapi.StatusAchieved)
	if g := by(deadlineTriggers("C-1", []bookapi.CarrierBooking{bk1}, consolidation, houses, map[string]link{"SH-A": {"BK-OLD", 1}, "SH-B": {"BK-9", 1}}, members,
		cfg, evtHour(31)))[accept1]; !g.Active || fmt.Sprint(g.Shipments) != "[SH-A SH-B]" {
		t.Fatalf("a booking replaced: %+v", g)
	}
	if g := by(deadlineTriggers("C-1", []bookapi.CarrierBooking{bk1}, consolidation, houses, map[string]link{"SH-A": {"BK-1", 7}, "SH-B": {"BK-2", 1}},
		[]string{"SH-A"}, cfg, evtHour(31)))[accept1]; !g.Active || fmt.Sprint(g.Shipments) != "[SH-A]" {
		t.Fatalf("a line no longer in the booking: %+v", g)
	}
	houses["SH-A"] = house("SH-A", evtapi.StatusAchieved, evtapi.StatusAchieved)
	// a booking of two lines (the review's N1): each line by its own houses
	split := bookapi.CarrierBooking{BookingID: "BK-S", Capacity: bookapi.CapacityVersion{Version: 1, Lines: []bookapi.CapacityLineView{
		{Line: 1, Legs: []bookapi.CapacityLeg{{Flight: "MU587", CutOffs: []bookapi.CutOff{{Kind: "CARGO_ACCEPTANCE", At: cutOff}}}}},
		{Line: 2, Legs: []bookapi.CapacityLeg{{Flight: "MU589", CutOffs: []bookapi.CutOff{{Kind: "CARGO_ACCEPTANCE", At: evtHour(54)}}}}}}}}
	got = by(deadlineTriggers("C-1", []bookapi.CarrierBooking{split}, consolidation, houses, map[string]link{"SH-A": {"BK-S", 1}, "SH-B": {"BK-S", 2}}, members,
		cfg, evtHour(31)))
	if g := got[cutOffKey("BK-S", "CARGO_ACCEPTANCE", 1, cutOff)]; g.Active || len(got) != 2 {
		t.Fatalf("line 1 by its house: %+v", got)
	}
	// a cut-off moved is another key
	moved := booking("BK-1", "MU587", evtHour(50), "CARGO_ACCEPTANCE")
	if got := deadlineTriggers("C-1", []bookapi.CarrierBooking{moved}, consolidation, houses, linked, members, cfg, evtHour(31)); got[0].Active ||
		got[0].Key == accept1 {
		t.Errorf("moved later: %+v", got[0])
	}
	// a co-load's own containers do not apply: no case
	sea := evtapi.MilestoneView{SubjectKind: evtapi.SubjectConsolidation, SubjectID: "C-2", Mode: evtapi.ModeSea, Milestones: []evtapi.Milestone{
		{Code: evtapi.GatedIn, Level: evtapi.LevelConsolidation, Status: evtapi.StatusNotApplicable}}}
	coLoad := evtapi.MilestoneView{SubjectKind: evtapi.SubjectShipment, SubjectID: "SH-S", Mode: evtapi.ModeSea, Milestones: []evtapi.Milestone{
		{Code: evtapi.GatedIn, Level: evtapi.LevelConsolidation, Status: evtapi.StatusNotApplicable}}}
	cy := booking("BK-3", "", cutOff, "CY_FULL_CONTAINER")
	cyCfg := settingsOf(minutesSetting(evtapi.SettingLeadCYFullContainer, evtapi.SettingAhead, 60))
	for name, linked := range map[string]map[string]link{"linked": {"SH-S": {"BK-3", 1}}, "not linked": {}} {
		if got := deadlineTriggers("C-2", []bookapi.CarrierBooking{cy}, sea, map[string]evtapi.MilestoneView{"SH-S": coLoad}, linked, []string{"SH-S"}, cyCfg,
			evtHour(31)); len(got) != 0 {
			t.Errorf("not applicable, %s: %+v", name, got)
		}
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
	got := overdueTriggers(consolidation, "GET /v1/consolidations/C-1/milestones", []string{"SH-1"}, cfg, evtHour(35))
	if len(got) != 1 || got[0].Active || got[0].Key != fmt.Sprintf("EVT:CONSOLIDATION:C-1:OVERDUE:DEPARTED:%d", estimated.Unix()) {
		t.Fatalf("within the tolerance of the estimate (the arrival's not set, a house's step not the consolidation's): %+v", got)
	}
	got = overdueTriggers(consolidation, "", []string{"SH-1"}, cfg, evtHour(36).Add(time.Minute))
	if !got[0].Active || got[0].Severity != evtapi.SeverityMedium || got[0].Kind != evtapi.CaseOverdue || got[0].ConsolidationID != "C-1" ||
		fmt.Sprint(got[0].Shipments) != "[SH-1]" ||
		!got[0].Since.Equal(evtHour(36)) {
		t.Fatalf("past the estimate and the tolerance: %+v", got[0])
	}
	consolidation.Milestones[0].Status = evtapi.StatusPartiallyAchieved
	if got := overdueTriggers(consolidation, "", nil, cfg, evtHour(40)); got[0].Active || got[0].Resolution != "DEPARTED is recorded" {
		t.Errorf("partly departed is not overdue: %+v", got[0])
	}
	house := evtapi.MilestoneView{SubjectKind: evtapi.SubjectShipment, SubjectID: "SH-1", Mode: evtapi.ModeAir, Milestones: []evtapi.Milestone{
		{Code: evtapi.Departed, Level: evtapi.LevelConsolidation, Status: evtapi.StatusEstimated, Planned: &planned, Estimated: &estimated},
		{Code: evtapi.Delivered, Level: evtapi.LevelShipment, Status: evtapi.StatusEstimated, Estimated: &planned}}}
	got = overdueTriggers(house, "", nil, cfg, evtHour(40))
	if len(got) != 1 || !got[0].Active || got[0].SubjectID != "SH-1" || fmt.Sprint(got[0].Shipments) != "[SH-1]" ||
		got[0].Key != fmt.Sprintf("EVT:SHIPMENT:SH-1:OVERDUE:DELIVERED:%d", planned.Unix()) {
		t.Fatalf("a house's own step, not its consolidation's: %+v", got)
	}
	// the sea departure has its own tolerance
	consolidation.Mode, consolidation.Milestones[0].Status = evtapi.ModeSea, evtapi.StatusEstimated
	if got := overdueTriggers(consolidation, "", nil, cfg, evtHour(80)); len(got) != 0 {
		t.Errorf("the air tolerance on the sea: %+v", got)
	}
}

// 九 2: a booking waits longer than the setting; not set, no case.
func TestUnansweredTriggers(t *testing.T) {
	awaiting := []bookapi.BookingSummary{{BookingID: "BK-1", Status: "REQUESTED", ConsumerID: "C-1", PendingSince: evtHour(10)},
		{BookingID: "BK-2", Status: "REQUESTED", ConsumerID: "C-2", PendingSince: evtHour(10)}}
	if got := unansweredTriggers("C-1", awaiting, nil, settingsOf(), evtHour(40)); len(got) != 0 {
		t.Errorf("not set: %+v", got)
	}
	cfg := settingsOf(minutesSetting(evtapi.SettingBookingUnanswered, evtapi.SettingAfter, 24*60))
	got := unansweredTriggers("C-1", awaiting, []string{"SH-1"}, cfg, evtHour(30))
	if len(got) != 1 || got[0].Active || got[0].Key != fmt.Sprintf("BOOK:BK-1:UNANSWERED:%d", evtHour(10).Unix()) {
		t.Fatalf("within the wait: %+v", got)
	}
	got = unansweredTriggers("C-1", awaiting, []string{"SH-1"}, cfg, evtHour(35))
	if fmt.Sprint(got[0].Shipments) != "[SH-1]" || !got[0].Active || got[0].Severity != evtapi.SeverityMedium || got[0].Kind != evtapi.CaseBookingUnanswered || !got[0].Since.Equal(evtHour(34)) {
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
