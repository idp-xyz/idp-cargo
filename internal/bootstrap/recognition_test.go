package bootstrap

import (
	"testing"
	"time"

	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
)

// 验收标准_阶段8 十 1 (V2.162): an air house departs with its first flight (DEPARTED), a sea house when loaded on board,
// partly achieved counting; the day is China time's.
func TestTheDepartureDay(t *testing.T) {
	late := time.Date(2026, 12, 20, 17, 30, 0, 0, time.UTC) // 01:30 on the 21st in China
	view := evtapi.MilestoneView{Milestones: []evtapi.Milestone{
		{Code: evtapi.LoadedOnBoard, Status: evtapi.StatusPartiallyAchieved, Actual: &late},
		{Code: evtapi.Departed, Status: "PENDING"},
	}}
	if on, ok := departedOn(view, departureStep("SEA_EXPORT_LCL_HOUSE")); !ok || on != "2026-12-21" {
		t.Fatalf("a sea house partly on board: %s %v", on, ok)
	}
	if _, ok := departedOn(view, departureStep("AIR_EXPORT_HOUSE")); ok {
		t.Fatal("an air house whose flight has not departed")
	}
	view.Milestones[1].Status, view.Milestones[1].Actual = evtapi.StatusAchieved, &late
	if on, ok := departedOn(view, departureStep("AIR_EXPORT_HOUSE")); !ok || on != "2026-12-21" {
		t.Fatalf("an air house departed: %s %v", on, ok)
	}
}
