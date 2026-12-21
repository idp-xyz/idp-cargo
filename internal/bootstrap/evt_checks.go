package bootstrap

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
)

// The time checks of the exception cases (V2.145; the owner's thirtieth and thirty-first decisions,
// 验收标准_阶段6_跟踪与里程碑.md 十一 and 十二), found at a refresh's time (its OccurredAt: the worker's "now", V2.146) with
// EVT's settings in force then; a refresh dated more than the record window's skew before now (a look back) judges none of
// them and leaves their cases as they are. An item not set triggers nothing (the twenty-sixth decision 2):
//   - DEADLINE: a cut-off of the first leg of a consolidation's booking in force, of the five kinds with a milestone that
//     meets it (evtapi.CutOffMilestones), whose lead is set. It waits while that milestone is not achieved for the houses
//     of the booking (deadlineTriggers; nor not applicable, as a co-load's own containers): from the lead before the
//     cut-off (AHEAD) or from the cut-off (WHEN_MISSED); MEDIUM before the cut-off, HIGH once it has passed, the same case
//     raised (十一 1). A cut-off moved is another key: the case of the old one is resolved, as no longer found.
//   - OVERDUE: an entry of a view with a time, its estimate else its plan, whose tolerance is set, of which nothing is
//     recorded (pending or estimated; partly achieved is not overdue: offloads and capacity changes cover it, 十一 3),
//     after the time and the tolerance; a consolidation's entries in its view, a shipment's own entries in the
//     shipment's (a consolidation's entry shown on a house is the consolidation's case). MEDIUM. A time moved is another
//     key.
//   - BOOKING_UNANSWERED: a consolidation's booking waiting for the carrier's answer longer than the setting
//     (the twenty-eighth decision 2). MEDIUM. A request sent again is another key.

// evtSettings are EVT's settings in force at a refresh's time, by item.
type evtSettings map[string]evtapi.EvtSetting

// settingsAt reads EVT's settings in force at a time.
func (x *ExceptionCases) settingsAt(ctx context.Context, tenant, actor string, at time.Time) (evtSettings, error) {
	s, err := x.evt.GetEvtSettings(ctx, evtapi.GetEvtSettings{TenantID: tenant, ActorID: actor, AsOf: at})
	if err != nil {
		return nil, err
	}
	out := evtSettings{}
	for _, it := range s.Items {
		out[it.Key] = it
	}
	return out, nil
}

// minutes answers an item's value and its figure as a duration (0 when the value takes none).
func (s evtSettings) minutes(key string) (string, time.Duration) {
	it, ok := s[key]
	if !ok {
		return evtapi.SettingNotChecked, 0
	}
	if it.Param == nil {
		return it.Value, 0
	}
	return it.Value, time.Duration(*it.Param) * time.Minute
}

// statusOf answers a view's entry of a milestone.
func statusOf(view evtapi.MilestoneView, code string) (evtapi.Milestone, bool) {
	for _, m := range view.Milestones {
		if m.Code == code {
			return m, true
		}
	}
	return evtapi.Milestone{}, false
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// cutOffKey and unansweredKey are the trigger keys of a cut-off of a booking's first leg and of a booking's request
// waiting for the carrier; the workbench names BOOK's to-dos by them, so that a case shown stands in their place.
func cutOffKey(booking, kind string, line int, at time.Time) string {
	return fmt.Sprintf("BOOK:%s:CUTOFF:%s:%d:%d", booking, kind, line, at.UTC().Unix())
}

func unansweredKey(booking string, since time.Time) string {
	return fmt.Sprintf("BOOK:%s:UNANSWERED:%d", booking, since.UTC().Unix())
}

// deadlineTriggers are the cut-offs of a consolidation's bookings checked at a time. A booking line's cut-off is met when
// its milestone is achieved, or does not apply, in the view of every house of that line (十二 2: by booking, and by its
// line; security screening is a house's step): the houses whose current link is to the booking and the line (a line the
// booking's capacity no longer has: any of its lines), and the members linked to no booking, which go with any of the
// consolidation's bookings (a link to a booking that is no longer one of them, as one replaced, counts as none). A line
// with none of them has no cargo to meet it: not checked; a consolidation with no houses at all is judged by its own
// view. Partly achieved is not met: a house short of its planned pieces keeps the case until its plan or its pieces are
// made good (the twenty-seventh decision 3).
func deadlineTriggers(consolidation string, bookings []bookapi.CarrierBooking, view evtapi.MilestoneView, houses map[string]evtapi.MilestoneView,
	links map[string]link, members []string, cfg evtSettings, at time.Time) []evtapi.Trigger {
	var out []evtapi.Trigger
	lines := map[string]map[int]bool{} // the lines of each booking's capacity in force
	for _, b := range bookings {
		lines[b.BookingID] = map[int]bool{}
		for _, l := range b.Capacity.Lines {
			lines[b.BookingID][l.Line] = true
		}
	}
	for _, b := range bookings {
		for _, line := range b.Capacity.Lines {
			if len(line.Legs) == 0 {
				continue
			}
			var of []string // the houses of the line
			for _, h := range members {
				l, ok := links[h]
				switch {
				case !ok || lines[l.booking] == nil: // linked to no booking of the consolidation's
					of = append(of, h)
				case l.booking == b.BookingID && (l.line == line.Line || !lines[b.BookingID][l.line]):
					of = append(of, h)
				}
			}
			slices.Sort(of)
			if len(of) == 0 && len(members) > 0 {
				continue
			}
			for _, co := range line.Legs[0].CutOffs { // the origin's cut-offs: the milestones that meet them are the origin's
				check, ok := evtapi.CutOffMilestones[co.Kind]
				if !ok || co.At.IsZero() {
					continue
				}
				value, lead := cfg.minutes(check.Setting)
				var from time.Time
				switch value {
				case evtapi.SettingAhead:
					from = co.At.Add(-lead)
				case evtapi.SettingWhenMissed:
					from = co.At
				default:
					continue
				}
				met, pending, applies := cutOffMet(check.Milestone, view, houses, of)
				if !applies {
					continue
				}
				t := evtapi.Trigger{Key: cutOffKey(b.BookingID, co.Kind, line.Line, co.At), Kind: evtapi.CaseDeadline,
					Severity: evtapi.SeverityMedium, Role: caseRole, SubjectKind: evtapi.SubjectConsolidation, SubjectID: consolidation,
					ConsolidationID: consolidation, Shipments: pending, Since: from, Where: "GET /v1/consolidations/" + consolidation + "/milestones",
					Why: fmt.Sprintf("the %s cut-off of booking %s line %d is at %s and %s is not recorded%s", co.Kind, b.BookingID, line.Line, stamp(co.At),
						check.Milestone, ofHouses(pending))}
				switch {
				case met:
					t.Resolution = check.Milestone + " is recorded"
				case at.Before(from):
					t.Resolution = "the cut-off is no longer near: it is at " + stamp(co.At)
				default:
					t.Active = true
					if !at.Before(co.At) {
						t.Severity = evtapi.SeverityHigh
						t.Why = fmt.Sprintf("the %s cut-off of booking %s line %d passed at %s and %s is not recorded%s", co.Kind, b.BookingID, line.Line,
							stamp(co.At), check.Milestone, ofHouses(pending))
					}
				}
				out = append(out, t)
			}
		}
	}
	return out
}

func ofHouses(houses []string) string {
	if len(houses) == 0 {
		return ""
	}
	return " for " + strings.Join(houses, ", ")
}

// link is a house's current link: its booking and the booking's line.
type link struct {
	booking string
	line    int
}

// cutOffMet judges a cut-off's milestone: for the houses given, each house's own view; with none (a consolidation with
// no houses), the consolidation's view. It answers whether it is met, the houses it is not met for, and whether it
// applies at all.
func cutOffMet(code string, consolidation evtapi.MilestoneView, houses map[string]evtapi.MilestoneView, of []string) (met bool, pending []string, applies bool) {
	if len(of) == 0 {
		if m, found := statusOf(consolidation, code); found && m.Level == evtapi.LevelConsolidation {
			return m.Status == evtapi.StatusAchieved, nil, m.Status != evtapi.StatusNotApplicable
		}
		return false, nil, false
	}
	for _, h := range of {
		v, ok := houses[h]
		if !ok {
			continue // a house whose view cannot be made (no template): nothing known of it
		}
		m, found := statusOf(v, code)
		if !found || m.Status == evtapi.StatusNotApplicable {
			continue
		}
		applies = true
		if m.Status != evtapi.StatusAchieved {
			pending = append(pending, h)
		}
	}
	return applies && len(pending) == 0, pending, applies
}

// overdueTriggers are a view's entries past their time and tolerance at a time, of the view's own subject.
func overdueTriggers(view evtapi.MilestoneView, where string, members []string, cfg evtSettings, at time.Time) []evtapi.Trigger {
	level := evtapi.LevelShipment
	if view.SubjectKind == evtapi.SubjectConsolidation {
		level = evtapi.LevelConsolidation
	}
	var out []evtapi.Trigger
	for _, m := range view.Milestones {
		key, ok := evtapi.OverdueSetting(view.Mode, m.Code)
		if !ok || m.Level != level {
			continue
		}
		value, tolerance := cfg.minutes(key)
		due := m.Estimated
		if due == nil {
			due = m.Planned
		}
		if value != evtapi.SettingAfter || due == nil {
			continue
		}
		late := due.Add(tolerance)
		t := evtapi.Trigger{Key: fmt.Sprintf("EVT:%s:%s:OVERDUE:%s:%d", view.SubjectKind, view.SubjectID, m.Code, due.UTC().Unix()), Kind: evtapi.CaseOverdue,
			Severity: evtapi.SeverityMedium, Role: caseRole, SubjectKind: view.SubjectKind, SubjectID: view.SubjectID, Since: late, Where: where,
			Why: fmt.Sprintf("%s of %s %s was due at %s and nothing of it is recorded %s after", m.Code, strings.ToLower(view.SubjectKind), view.SubjectID,
				stamp(*due), tolerance)}
		if view.SubjectKind == evtapi.SubjectConsolidation {
			t.ConsolidationID, t.Shipments = view.SubjectID, members
		} else {
			t.Shipments = []string{view.SubjectID}
		}
		switch {
		case m.Status == evtapi.StatusAchieved || m.Status == evtapi.StatusPartiallyAchieved:
			t.Resolution = m.Code + " is recorded"
		case m.Status == evtapi.StatusNotApplicable:
			t.Resolution = m.Code + " does not apply"
		case !at.After(late):
			t.Resolution = "its time is " + stamp(*due) + ", not past its tolerance"
		default:
			t.Active = true
		}
		out = append(out, t)
	}
	return out
}

// unansweredTriggers are a consolidation's bookings waiting for the carrier's answer, checked at a time.
func unansweredTriggers(consolidation string, awaiting []bookapi.BookingSummary, members []string, cfg evtSettings, at time.Time) []evtapi.Trigger {
	value, wait := cfg.minutes(evtapi.SettingBookingUnanswered)
	if value != evtapi.SettingAfter {
		return nil
	}
	var out []evtapi.Trigger
	for _, b := range awaiting {
		if b.ConsumerID != consolidation || b.PendingSince.IsZero() {
			continue
		}
		late := b.PendingSince.Add(wait)
		t := evtapi.Trigger{Key: unansweredKey(b.BookingID, b.PendingSince), Kind: evtapi.CaseBookingUnanswered,
			Severity: evtapi.SeverityMedium, Role: caseRole, SubjectKind: evtapi.SubjectConsolidation, SubjectID: consolidation, ConsolidationID: consolidation,
			Shipments: members, Since: late, Where: "GET /v1/bookings/" + b.BookingID,
			Why: fmt.Sprintf("booking %s (%s) has waited for the carrier's answer since %s, longer than %s", b.BookingID, b.Status, stamp(b.PendingSince), wait)}
		if at.After(late) {
			t.Active = true
		} else {
			t.Resolution = "it has waited less than " + wait.String()
		}
		out = append(out, t)
	}
	return out
}
