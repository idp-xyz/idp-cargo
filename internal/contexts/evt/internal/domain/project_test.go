package domain

import (
	"fmt"
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)

func hours(n int) time.Time { return t0.Add(time.Duration(n) * time.Hour) }

// fact is a context's fact that happened at hour h, recorded then.
func fact(source, code string, h int) Item {
	return Item{Origin: OriginContext, Source: source, Reference: source + " " + code, Code: code, Classifier: Actual, EventAt: hours(h),
		RecordedAt: hours(h)}
}

func (i Item) of(pieces, total int64) Item { i.Pieces, i.TotalPieces = pieces, total; return i }
func (i Item) on(transport string) Item {
	i.Transport = transport
	i.Reference += " " + transport
	return i
}
func (i Item) as(classifier string) Item { i.Classifier = classifier; return i }
func (i Item) ref(r string) Item         { i.Reference = r; return i }

// entered is evidence an operator recorded of a fact that happened at hour h.
func entered(id, code string, h int) Item {
	return Item{Origin: OriginOperator, Source: "agent e-mail", Reference: "MAIL-" + id, Code: code, Classifier: Actual, EventAt: hours(h),
		RecordedAt: hours(h + 1), EvidenceID: id, By: "ops-1"}
}

func find(t *testing.T, ms []Milestone, code string) Milestone {
	t.Helper()
	for _, m := range ms {
		if m.Code == code {
			return m
		}
	}
	t.Fatalf("no milestone %s in %d entries", code, len(ms))
	return Milestone{}
}

func is(m Milestone, status, derivation string, actual time.Time) bool {
	return m.Status == status && m.Derivation == derivation && (actual.IsZero() && m.Actual == nil || m.Actual != nil && m.Actual.Equal(actual))
}

// The two templates in the order of 验收标准_阶段6_跟踪与里程碑.md 四, and the two ends by the service scope.
func TestTheTemplates(t *testing.T) {
	codes := func(tpl Template) (out []string) {
		for _, e := range tpl.Entries {
			out = append(out, e.Code)
		}
		return out
	}
	if got, want := codes(AirExportConsol), []string{PickedUp, PlanConfirmed, BookingConfirmed, Received, Screened, Attached,
		CustomsAccepted, CustomsReleased, BuiltUp, HandedOver, Accepted, Manifested, Departed, Arrived, ReceivedFromFlight, DestinationReleased,
		ArrivalNotified, Collected, OutForDelivery, Delivered, HouseDocumentIssued, HouseManifestAccepted, MasterNumberAssigned, ChargesSettled}; !slices.Equal(got, want) {
		t.Errorf("air: %v", got)
	}
	if got, want := codes(OceanLCLExport), []string{PickedUp, PlanConfirmed, BookingConfirmed, Received, Attached, CustomsAccepted,
		CustomsReleased, HandedOver, EmptyPickedUp,
		Stuffed, Sealed, VGMSubmitted, GatedIn, LoadedOnBoard, Departed, Arrived, Devanned, DestinationReleased,
		ArrivalNotified, Collected, OutForDelivery, Delivered, HouseDocumentIssued, HouseManifestAccepted, MasterNumberAssigned, ChargesSettled}; !slices.Equal(got, want) {
		t.Errorf("sea: %v", got)
	}
	for scope, want := range map[string][3]string{
		DoorToDoor: {StatusPending, StatusPending, StatusPending},
		DoorToPort: {StatusPending, StatusNotApplicable, StatusNotApplicable},
		PortToDoor: {StatusNotApplicable, StatusPending, StatusPending},
		PortToPort: {StatusNotApplicable, StatusNotApplicable, StatusNotApplicable},
		"":         {StatusNotApplicable, StatusNotApplicable, StatusNotApplicable},
	} {
		for _, tpl := range []Template{AirExportConsol, OceanLCLExport} {
			ms := ProjectShipment(tpl, Of{Scope: scope, Counted: nil}, nil, nil)
			got := [3]string{find(t, ms, PickedUp).Status, find(t, ms, OutForDelivery).Status, find(t, ms, Delivered).Status}
			if got != want || find(t, ms, Collected).Status != StatusPending || len(ms) != len(tpl.Entries) {
				t.Errorf("%s, scope %q: picked up, out for delivery, delivered are %v, want %v", tpl.ID, scope, got, want)
			}
		}
	}
	if m := find(t, ProjectShipment(AirExportConsol, Of{Scope: PortToPort, Counted: nil}, nil, nil), Delivered); m.Enterable || m.Derivation != "" {
		t.Errorf("a milestone that does not apply is not recorded: %+v", m)
	}
}

// An air shipment in consolidation C-1: its own facts, the consolidation's inherited, a plan and an estimate.
func TestAShipmentsMilestones(t *testing.T) {
	own := []Item{fact("FUL", PlanConfirmed, 1), fact("PHY", Received, 3).of(6, 6), fact("PHY", Screened, 4), fact("PHY", Attached, 5)}
	c1 := InConsolidation{ID: "C-1", From: hours(5), Loaded: true, Items: []Item{
		fact("BOOK", BookingConfirmed, 2), fact("PHY", BuiltUp, 10), fact("PHY", HandedOver, 11),
		fact("BOOK", Departed, 2).as(Planned).ref("BK-1 capacity 1 ETD"), {Origin: OriginContext, Source: "BOOK", Reference: "BK-1 capacity 2 ETD",
			Code: Departed, Classifier: Estimated, EventAt: hours(22), RecordedAt: hours(9)},
		{Origin: OriginContext, Source: "BOOK", Reference: "BK-1 capacity 1 ETD estimate", Code: Departed, Classifier: Estimated, EventAt: hours(20),
			RecordedAt: hours(2)},
	}}
	ms := ProjectShipment(AirExportConsol, Of{Scope: PortToDoor, Counted: nil}, own, []InConsolidation{c1})
	for code, want := range map[string]struct {
		status, derivation string
		at                 time.Time
	}{
		PickedUp: {StatusNotApplicable, "", time.Time{}}, PlanConfirmed: {StatusAchieved, Direct, hours(1)},
		Received: {StatusAchieved, Direct, hours(3)}, BuiltUp: {StatusAchieved, Inherited, hours(10)},
		Departed: {StatusEstimated, Inherited, time.Time{}}, Arrived: {StatusPending, Inherited, time.Time{}},
		Delivered: {StatusPending, Direct, time.Time{}},
		// the booking was confirmed before the shipment was attached: it is the booking of the consolidation the
		// shipment is in now
		BookingConfirmed: {StatusAchieved, Inherited, hours(2)},
	} {
		if m := find(t, ms, code); !is(m, want.status, want.derivation, want.at) {
			t.Errorf("%s: %s %s %v, want %s %s %v", code, m.Status, m.Derivation, m.Actual, want.status, want.derivation, want.at)
		}
	}
	dep := find(t, ms, Departed)
	if dep.Planned == nil || !dep.Planned.Equal(hours(2)) || dep.Estimated == nil || !dep.Estimated.Equal(hours(22)) || len(dep.Evidence) != 3 ||
		dep.Evidence[0].ConsolidationID != "C-1" {
		t.Errorf("the departure: planned %v, estimated %v (the estimate recorded last), %d pieces of evidence: %+v", dep.Planned, dep.Estimated,
			len(dep.Evidence), dep.Evidence)
	}
	if m := find(t, ms, Received); m.Pieces != 6 || m.TotalPieces != 6 || len(m.Evidence) != 1 || m.Evidence[0].Source != "PHY" {
		t.Errorf("received: %+v", m)
	}
	for n, m := range ms {
		if m.Sequence != n+1 {
			t.Fatalf("entry %d has sequence %d", n+1, m.Sequence)
		}
	}
	// the consolidation's own view: its level only
	cs := ProjectConsolidation(AirExportConsol, false, c1.Items)
	if len(cs) != 9 || !is(find(t, cs, BookingConfirmed), StatusAchieved, "", hours(2)) || find(t, cs, Departed).Status != StatusEstimated {
		t.Errorf("the consolidation's view: %d entries, %+v", len(cs), cs)
	}
}

// 验收标准 V2.143, 4: the shipment leaves C-1 at hour 12 for C-2, where it is loaded. C-1 departs at hour 14, C-2 at
// hour 30: the shipment departed at hour 30. Nothing of C-1 is the shipment's any more: not its booking, and, its
// pieces taken out of C-1's load, not that load's build-up. Had its pieces stayed in C-1's load, what happened to that
// load while the shipment was in C-1 would still be its own, and what happened after it left would not.
func TestAConsolidationsMilestoneCountsWhileTheShipmentWasInIt(t *testing.T) {
	c1 := InConsolidation{ID: "C-1", From: hours(5), Until: hours(12), Items: []Item{fact("PHY", BuiltUp, 10), fact("PHY", Departed, 14).on("MU587"),
		fact("BOOK", Arrived, 9).as(Estimated), fact("BOOK", BookingConfirmed, 2), fact("BOOK", MasterNumberAssigned, 8)}}
	c2 := InConsolidation{ID: "C-2", From: hours(12), Loaded: true, Items: []Item{fact("PHY", Departed, 30).on("MU589"),
		fact("BOOK", Arrived, 13).as(Estimated)}}
	ms := ProjectShipment(AirExportConsol, Of{Scope: "", Counted: nil}, nil, []InConsolidation{c2, c1})
	dep := find(t, ms, Departed)
	if !is(dep, StatusAchieved, Inherited, hours(30)) || len(dep.Evidence) != 1 || dep.Evidence[0].ConsolidationID != "C-2" {
		t.Errorf("departed: %+v", dep)
	}
	if m := find(t, ms, BuiltUp); m.Status != StatusPending || len(m.Evidence) != 0 {
		t.Errorf("the build-up of a load the shipment's pieces were taken out of: %+v", m)
	}
	for _, code := range []string{BookingConfirmed, MasterNumberAssigned} {
		if m := find(t, ms, code); m.Status != StatusPending || len(m.Evidence) != 0 {
			t.Errorf("%s of the consolidation the shipment left is not the shipment's: %+v", code, m)
		}
	}
	// an estimate is taken from the consolidation the shipment is in now only
	if m := find(t, ms, Arrived); m.Status != StatusEstimated || !m.Estimated.Equal(hours(13)) || len(m.Evidence) != 1 {
		t.Errorf("arrival estimated by C-2 alone: %+v", m)
	}
	// its pieces still in C-1's load: built up with C-1 at hour 10, while it was in C-1; C-1's departure, after it left, is not its own
	c1.Loaded = true
	ms = ProjectShipment(AirExportConsol, Of{Scope: "", Counted: nil}, nil, []InConsolidation{c2, c1})
	if m := find(t, ms, BuiltUp); !is(m, StatusAchieved, Inherited, hours(10)) {
		t.Errorf("built up with C-1: %+v", m)
	}
	if dep = find(t, ms, Departed); !is(dep, StatusAchieved, Inherited, hours(30)) || len(dep.Evidence) != 1 {
		t.Errorf("departed with C-2 alone: %+v", dep)
	}
}

// A house left in the warehouse did not depart with the flight: what happens to a consolidation's loads is inherited
// by the shipments with pieces in them. The consolidation's booking is the house's all the same.
func TestWhatHappensToTheLoadsIsInheritedByTheShipmentsInThem(t *testing.T) {
	c := InConsolidation{ID: "C-S", From: hours(5), Items: []Item{fact("BOOK", BookingConfirmed, 2), fact("PHY", Stuffed, 10),
		fact("SEA", Departed, 30).on("EVER GIVEN 012E"), fact("BOOK", Departed, 2).as(Estimated)}}
	ms := ProjectShipment(OceanLCLExport, Of{Scope: "", Counted: nil}, nil, []InConsolidation{c})
	if a, b, d := find(t, ms, BookingConfirmed), find(t, ms, Stuffed), find(t, ms, Departed); a.Status != StatusAchieved ||
		b.Status != StatusPending || d.Status != StatusEstimated || len(d.Evidence) != 1 {
		t.Fatalf("not loaded: booking %+v, stuffed %+v, departed %+v", a, b, d)
	}
	c.Loaded = true
	ms = ProjectShipment(OceanLCLExport, Of{Scope: "", Counted: nil}, nil, []InConsolidation{c})
	if b, d := find(t, ms, Stuffed), find(t, ms, Departed); !is(b, StatusAchieved, Inherited, hours(10)) ||
		!is(d, StatusAchieved, Inherited, hours(30)) {
		t.Fatalf("loaded: stuffed %+v, departed %+v", b, d)
	}
}

// A milestone counted for the shipment itself (an air shipment's pieces departed, by flight, as the verified load
// evidence attributes them): the shipment's count stands, 4 of 6 on the first flight and the other 2 on the next,
// and the consolidation's own report of the flight is not the shipment's. A shipment none of whose pieces flew has
// not departed, although its consolidation has; the consolidation's plan and estimate are its own all the same.
func TestAMilestoneCountedForTheShipmentItself(t *testing.T) {
	counted := []string{Departed, Arrived}
	c := InConsolidation{ID: "C-1", From: hours(5), Loaded: true, Items: []Item{fact("PHY", Departed, 20).on("MU587").of(12, 12),
		fact("BOOK", Departed, 2).as(Planned), fact("BOOK", Departed, 3).as(Estimated), fact("PHY", Accepted, 18)}}
	own := []Item{fact("PHY", Departed, 20).on("MU587").of(4, 6)}
	ms := ProjectShipment(AirExportConsol, Of{Scope: "", Counted: counted}, own, []InConsolidation{c})
	dep := find(t, ms, Departed)
	if !is(dep, StatusPartiallyAchieved, Direct, hours(20)) || dep.Pieces != 4 || dep.TotalPieces != 6 || dep.Conflict || len(dep.Evidence) != 3 ||
		dep.Planned == nil || !dep.Planned.Equal(hours(2)) || dep.Estimated == nil || !dep.Estimated.Equal(hours(3)) {
		t.Fatalf("4 of 6 departed: %+v", dep)
	}
	if m := find(t, ms, Accepted); !is(m, StatusAchieved, Inherited, hours(18)) {
		t.Fatalf("a milestone not counted is inherited: %+v", m)
	}
	own = append(own, fact("PHY", Departed, 44).on("MU589").of(2, 6))
	if dep = find(t, ProjectShipment(AirExportConsol, Of{Scope: "", Counted: counted}, own, []InConsolidation{c}), Departed); !is(dep, StatusAchieved, Direct,
		hours(20)) || dep.Pieces != 6 || dep.Conflict {
		t.Fatalf("the other 2 on the next flight: %+v", dep)
	}
	dep = find(t, ProjectShipment(AirExportConsol, Of{Scope: "", Counted: counted}, nil, []InConsolidation{c}), Departed)
	if !is(dep, StatusEstimated, Direct, time.Time{}) || len(dep.Evidence) != 2 || dep.Planned == nil {
		t.Fatalf("none of its pieces flew: %+v", dep)
	}
}

// 验收标准 V2.143, 7 (the design's OD-3): two different sources that state different pieces of one total for one
// flight, or different times for one event, disagree; both are listed. One source that reports twice does not
// disagree with itself, and parts of a milestone happen at their own times.
func TestTwoSourcesThatDisagreeAreSaid(t *testing.T) {
	// one flight, the same total, different pieces: the larger count is shown
	cs := find(t, ProjectConsolidation(AirExportConsol, false, []Item{fact("PHY", Departed, 20).on("MU587").of(10, 12),
		fact("SEA", Departed, 21).on("MU587").of(12, 12)}), Departed)
	if !cs.Conflict || cs.Pieces != 12 || cs.Status != StatusAchieved || !cs.Actual.Equal(hours(20)) || len(cs.Evidence) != 2 {
		t.Fatalf("two sources of one flight: %+v", cs)
	}
	// one voyage, two times
	voyage := []Item{fact("SEA", Departed, 30).on("EVER GIVEN 012E"), fact("PHY", Departed, 33).on("EVER GIVEN 012E")}
	if m := find(t, ProjectConsolidation(OceanLCLExport, false, voyage), Departed); !m.Conflict || !m.Actual.Equal(hours(30)) || len(m.Evidence) != 2 {
		t.Fatalf("two sources, two times for one voyage: %+v", m)
	}
	for name, items := range map[string][]Item{
		"one source twice":      {fact("SEA", Departed, 30).on("EVER GIVEN 012E"), fact("SEA", Departed, 33).on("EVER GIVEN 012E").ref("corrected")},
		"two voyages":           {fact("SEA", Departed, 30).on("EVER GIVEN 012E"), fact("PHY", Departed, 33).on("EVER GLORY 044W")},
		"two sources, one time": {fact("SEA", Departed, 30).on("EVER GIVEN 012E"), fact("PHY", Departed, 30).on("EVER GIVEN 012E")},
	} {
		if m := find(t, ProjectConsolidation(OceanLCLExport, false, items), Departed); m.Conflict {
			t.Errorf("%s: %+v", name, m)
		}
	}
	// a release the agent's e-mail dates at hour 60 and the broker's call at hour 66
	mail, call := entered("E-1", DestinationReleased, 60), entered("E-2", DestinationReleased, 66)
	call.Source = "broker's call"
	if m := find(t, ProjectShipment(AirExportConsol, Of{Scope: "", Counted: nil}, []Item{mail, call}, nil), DestinationReleased); !m.Conflict || !m.Actual.Equal(hours(60)) {
		t.Fatalf("two documents of one release: %+v", m)
	}
	// the house's own receipt from the flight and the consolidation's, from two sources at two times
	c := InConsolidation{ID: "C-1", From: hours(5), Loaded: true, Items: []Item{entered("E-C", ReceivedFromFlight, 60)}}
	page := entered("E-H", ReceivedFromFlight, 62)
	page.Source = "airline tracking page"
	if m := find(t, ProjectShipment(AirExportConsol, Of{Scope: "", Counted: nil}, []Item{page}, []InConsolidation{c}), ReceivedFromFlight); !m.Conflict ||
		!is(m, StatusAchieved, Direct, hours(62)) || len(m.Evidence) != 2 {
		t.Fatalf("the house's receipt and the consolidation's: %+v", m)
	}
	// PHY and SEA of one box on one voyage, each with its pieces, at two times: a disagreement; of two boxes: none
	box := func(source, unit string, h int) Item {
		i := fact(source, Departed, h).on("EVER GIVEN 012E").of(18, 30)
		i.Part = unit
		return i
	}
	if m := find(t, ProjectConsolidation(OceanLCLExport, false, []Item{box("PHY", "unit 1", 48), box("SEA", "unit 1", 72)}), Departed); !m.Conflict || m.Pieces != 18 {
		t.Fatalf("one box, two sources, two times: %+v", m)
	}
	if m := find(t, ProjectConsolidation(OceanLCLExport, false, []Item{box("PHY", "unit 1", 48), box("SEA", "unit 2", 72)}), Departed); m.Conflict || m.Pieces != 30 {
		t.Fatalf("two boxes: %+v", m)
	}
	// which report came first does not decide whether two sources disagree on pieces
	three := []Item{fact("PHY", Departed, 20).on("MU587").of(12, 12), fact("PHY", Departed, 21).on("MU587").of(10, 12).ref("an earlier count"),
		fact("SEA", Departed, 20).on("MU587").of(12, 12)}
	if m := find(t, ProjectConsolidation(AirExportConsol, false, three), Departed); m.Conflict {
		t.Fatalf("a source that raised its own count agrees with the other: %+v", m)
	}
	// one box reported by PHY on a feeder and by SEA on the vessel: the box is there once, and each source says so
	feeder := fact("PHY", Departed, 52).on("FEEDER 7").of(18, 30)
	feeder.Part = "unit 1"
	if m := find(t, ProjectConsolidation(OceanLCLExport, false, []Item{feeder, box("SEA", "unit 1", 55)}), Departed); m.Conflict || m.Pieces != 18 ||
		m.Status != StatusPartiallyAchieved {
		t.Fatalf("one box on two transports by two sources: %+v", m)
	}
	// a tender of 10: 8 on one flight and 2 on the next, by one source, add up
	flight := func(transport string, h int, pieces int64) Item {
		i := fact("PHY", Departed, h).on(transport).of(pieces, 10)
		i.Part = "execution X-1"
		return i
	}
	if m := find(t, ProjectConsolidation(AirExportConsol, false, []Item{flight("MU587", 20, 8), flight("MU589", 44, 2)}), Departed); m.Pieces != 10 ||
		m.Status != StatusAchieved || m.Conflict {
		t.Fatalf("one tender on two flights: %+v", m)
	}
	// a delivery in two parts is no disagreement
	if m := find(t, ProjectShipment(AirExportConsol, Of{Scope: PortToDoor, Counted: nil}, []Item{entered("E-1", Delivered, 100).of(3, 6), func() Item {
		i := entered("E-2", Delivered, 124).of(3, 6)
		i.Source = "driver's POD"
		return i
	}()}, nil), Delivered); m.Conflict || m.Status != StatusAchieved {
		t.Fatalf("two parts: %+v", m)
	}
}

// A delivery in parts adds up: each record that states pieces is a part of its own, also two dated the same instant
// (a day keyed without the hour) or naming the same truck. A part entered twice from two documents counts twice, until
// one is retracted; the count never passes the total.
func TestADeliveryInPartsAddsUp(t *testing.T) {
	first := FromRecorded(Recorded{ID: "E-1", Code: Delivered, Classifier: Actual, EventAt: hours(100), At: hours(101), Pieces: 4, TotalPieces: 6,
		Document: Document{Source: "POD", Reference: "POD-1"}, Transport: "truck 沪A12345", By: "ops-1"})
	m := find(t, ProjectShipment(OceanLCLExport, Of{Scope: PortToDoor}, []Item{first}, nil), Delivered)
	if !is(m, StatusPartiallyAchieved, Direct, hours(100)) || m.Pieces != 4 || m.TotalPieces != 6 || m.Conflict || m.Evidence[0].Part != "evidence E-1" {
		t.Fatalf("4 of 6 delivered: %+v", m)
	}
	rest := FromRecorded(Recorded{ID: "E-2", Code: Delivered, Classifier: Actual, EventAt: hours(100), At: hours(101), Pieces: 2, TotalPieces: 6,
		Document: Document{Source: "driver's POD", Reference: "POD-2"}, Transport: "truck 沪A12345", By: "ops-1"})
	if m = find(t, ProjectShipment(OceanLCLExport, Of{Scope: PortToDoor}, []Item{first, rest}, nil), Delivered); !is(m, StatusAchieved, Direct, hours(100)) ||
		m.Pieces != 6 || m.Conflict {
		t.Fatalf("the other 2, dated the same instant, on the same truck, from another source: %+v", m)
	}
	again := FromRecorded(Recorded{ID: "E-3", Code: Delivered, Classifier: Actual, EventAt: hours(124), At: hours(125), Pieces: 4, TotalPieces: 6,
		Document: Document{Source: "POD", Reference: "POD-3"}, By: "ops-1"})
	if m = find(t, ProjectShipment(OceanLCLExport, Of{Scope: PortToDoor}, []Item{first, again}, nil), Delivered); m.Pieces != 6 || m.Status != StatusAchieved {
		t.Fatalf("a part entered twice counts twice, to the total at most: %+v", m)
	}
	// evidence that states no pieces says the whole
	if m = find(t, ProjectShipment(OceanLCLExport, Of{Scope: PortToDoor}, []Item{entered("E-4", Delivered, 100)}, nil), Delivered); !is(m,
		StatusAchieved, Direct, hours(100)) || m.TotalPieces != 0 {
		t.Fatalf("delivered, no pieces stated: %+v", m)
	}
	// "delivered", without pieces, and a day later a proof of delivery of 4 of 6: the two contradict each other
	if m = find(t, ProjectShipment(OceanLCLExport, Of{Scope: PortToDoor}, []Item{entered("E-6", Delivered, 90), first}, nil), Delivered); m.Status != StatusPartiallyAchieved ||
		m.Pieces != 4 || !m.Conflict {
		t.Fatalf("said whole before a part of it happened: %+v", m)
	}
	// 4 of 6, then the final proof of delivery, which states no pieces: delivered
	if m = find(t, ProjectShipment(OceanLCLExport, Of{Scope: PortToDoor}, []Item{first, entered("E-5", Delivered, 130)}, nil), Delivered); !is(m,
		StatusAchieved, Direct, hours(100)) || m.Pieces != 6 || m.TotalPieces != 6 {
		t.Fatalf("4 of 6 and then the rest, without pieces: %+v", m)
	}
}

// Evidence recorded for the consolidation with pieces (18 of the master's 30 received from the flight) is of the
// consolidation's pieces: a house of 6 does not show 18/30 as its own. Its entry waits until the consolidation's parts
// add up, and is then achieved without pieces.
func TestTheConsolidationsPiecesAreNotTheHouses(t *testing.T) {
	part := func(id string, h int, pieces int64) Item {
		return FromRecorded(Recorded{ID: id, Code: ReceivedFromFlight, Classifier: Actual, EventAt: hours(h), At: hours(h), Pieces: pieces, TotalPieces: 30,
			Document: Document{Source: "airline tracking page", Reference: "RCF-" + id}, By: "ops-1"})
	}
	c := InConsolidation{ID: "C-1", From: hours(5), Loaded: true, Items: []Item{part("E-1", 60, 18), fact("BOOK", ReceivedFromFlight, 2).as(Estimated)}}
	m := find(t, ProjectShipment(AirExportConsol, Of{}, nil, []InConsolidation{c}), ReceivedFromFlight)
	if !is(m, StatusEstimated, Inherited, time.Time{}) || m.Pieces != 0 || m.TotalPieces != 0 || len(m.Evidence) != 2 {
		t.Fatalf("18 of the consolidation's 30: %+v", m)
	}
	if cm := find(t, ProjectConsolidation(AirExportConsol, false, c.Items), ReceivedFromFlight); cm.Status != StatusPartiallyAchieved || cm.Pieces != 18 {
		t.Fatalf("the consolidation's own view: %+v", cm)
	}
	c.Items = append(c.Items, part("E-2", 66, 12))
	if m = find(t, ProjectShipment(AirExportConsol, Of{}, nil, []InConsolidation{c}), ReceivedFromFlight); !is(m, StatusAchieved, Inherited, hours(60)) ||
		m.TotalPieces != 0 || len(m.Evidence) != 3 {
		t.Fatalf("all 30 received: %+v", m)
	}
}

// A shipment's own evidence of a consolidation's milestone (a receipt at the destination recorded for the house)
// stands for it; with only an estimate of its own, the consolidation's actual still stands.
func TestAShipmentsOwnEvidenceOfAConsolidationsMilestone(t *testing.T) {
	c := InConsolidation{ID: "C-1", From: hours(5), Loaded: true, Items: []Item{entered("E-C", ReceivedFromFlight, 60)}}
	m := find(t, ProjectShipment(AirExportConsol, Of{Scope: "", Counted: nil}, []Item{entered("E-H", ReceivedFromFlight, 62)}, []InConsolidation{c}), ReceivedFromFlight)
	if !is(m, StatusAchieved, Direct, hours(62)) || len(m.Evidence) != 2 {
		t.Fatalf("the house's own receipt: %+v", m)
	}
	m = find(t, ProjectShipment(AirExportConsol, Of{Scope: "", Counted: nil}, []Item{entered("E-H", ReceivedFromFlight, 70).as(Estimated)}, []InConsolidation{c}),
		ReceivedFromFlight)
	if !is(m, StatusAchieved, Inherited, hours(60)) {
		t.Fatalf("an estimate of the house's and an actual of the consolidation's: %+v", m)
	}
	m = find(t, ProjectShipment(AirExportConsol, Of{Scope: "", Counted: nil}, []Item{entered("E-H", ReceivedFromFlight, 70).as(Estimated)}, nil), ReceivedFromFlight)
	if m.Status != StatusEstimated || !m.Estimated.Equal(hours(70)) || m.Derivation != Direct {
		t.Fatalf("an estimate of the house's alone: %+v", m)
	}
}

// 验收标准 V2.143, 8: the same evidence in any order gives the same view.
func TestTheSameEvidenceInAnyOrderGivesTheSameView(t *testing.T) {
	own := []Item{fact("FUL", PlanConfirmed, 1), fact("PHY", Received, 3).of(6, 6), fact("PHY", Attached, 5),
		fact("FUL", Departed, 20).on("MU587").of(4, 6), fact("FUL", Departed, 44).on("MU589").of(2, 6), entered("E-1", Delivered, 100).of(3, 6),
		entered("E-2", Delivered, 124).of(3, 6), entered("E-3", ArrivalNotified, 70), entered("E-4", ArrivalNotified, 71),
		entered("E-5", Collected, 90).as(Estimated), entered("E-6", Collected, 95).as(Estimated)}
	consols := []InConsolidation{
		{ID: "C-1", From: hours(5), Until: hours(12), Loaded: true, Items: []Item{fact("PHY", BuiltUp, 10), fact("PHY", Departed, 14).on("MU585").of(8, 8)}},
		{ID: "C-2", From: hours(12), Loaded: true, Items: []Item{fact("PHY", Departed, 20).on("MU587").of(12, 12), fact("PHY", Arrived, 40).on("MU587"),
			fact("BOOK", Arrived, 13).as(Estimated), fact("BOOK", Arrived, 12).as(Planned), fact("PHY", Accepted, 18),
			fact("PHY", Accepted, 18).ref("another report")}},
	}
	want := ProjectShipment(AirExportConsol, Of{Scope: DoorToDoor, Counted: nil}, own, consols)
	wantC := ProjectConsolidation(AirExportConsol, false, consols[1].Items)
	r := rand.New(rand.NewSource(20261216))
	for range 500 {
		o, cs := slices.Clone(own), make([]InConsolidation, len(consols))
		r.Shuffle(len(o), func(i, j int) { o[i], o[j] = o[j], o[i] })
		for i, c := range consols {
			c.Items = slices.Clone(c.Items)
			r.Shuffle(len(c.Items), func(a, b int) { c.Items[a], c.Items[b] = c.Items[b], c.Items[a] })
			cs[i] = c
		}
		r.Shuffle(len(cs), func(i, j int) { cs[i], cs[j] = cs[j], cs[i] })
		if got := ProjectShipment(AirExportConsol, Of{Scope: DoorToDoor, Counted: nil}, o, cs); !reflect.DeepEqual(got, want) {
			t.Fatalf("another order of the same evidence gave another view:\n%+v\n%+v", got, want)
		}
		if got := ProjectConsolidation(AirExportConsol, false, cs[slices.IndexFunc(cs, func(c InConsolidation) bool { return c.ID == "C-2" })].Items); !reflect.DeepEqual(got,
			wantC) {
			t.Fatalf("another order gave another view of the consolidation")
		}
	}
	// the same item given twice counts once
	if got := ProjectShipment(AirExportConsol, Of{Scope: DoorToDoor, Counted: nil}, append(slices.Clone(own), own...), consols); !reflect.DeepEqual(got, want) {
		t.Fatal("evidence given twice changed the view")
	}
}

// The owner's twenty-ninth decision, 1: a view names the events its own evidence disagrees on. A consolidation's
// disagreement is the consolidation's: a house that inherits it shows the conflict and names nothing; a house whose
// own evidence disagrees names the event.
func TestTheDisagreementsAViewNames(t *testing.T) {
	c := InConsolidation{ID: "C-1", From: hours(5), Loaded: true, Items: []Item{fact("PHY", Departed, 20).on("MU587"), fact("SEA", Departed, 21).on("MU587"),
		fact("PHY", Departed, 44).on("MU589")}}
	cs := find(t, ProjectConsolidation(AirExportConsol, false, c.Items), Departed)
	if !cs.Conflict || len(cs.Disagreements) != 1 || !strings.HasPrefix(cs.Disagreements[0], "on ") || !strings.HasSuffix(cs.Disagreements[0], "MU587") {
		t.Fatalf("the consolidation's: %+v", cs)
	}
	house := find(t, ProjectShipment(AirExportConsol, Of{}, nil, []InConsolidation{c}), Departed)
	if !house.Conflict || len(house.Disagreements) != 0 {
		t.Fatalf("a house that inherits it: %+v", house)
	}
	// the house's own receipt from the flight against the consolidation's, two sources, two times
	rc := InConsolidation{ID: "C-1", From: hours(5), Loaded: true, Items: []Item{entered("E-C", ReceivedFromFlight, 60)}}
	page := entered("E-H", ReceivedFromFlight, 62)
	page.Source = "airline tracking page"
	m := find(t, ProjectShipment(AirExportConsol, Of{}, []Item{page}, []InConsolidation{rc}), ReceivedFromFlight)
	if !m.Conflict || fmt.Sprint(m.Disagreements) != "[the milestone]" {
		t.Fatalf("the house's own against the consolidation's: %+v", m)
	}
	// a new flight that agrees changes nothing of what disagrees
	more := append(slices.Clone(c.Items), fact("PHY", Departed, 68).on("MU591"))
	if again := find(t, ProjectConsolidation(AirExportConsol, false, more), Departed); !slices.Equal(again.Disagreements, cs.Disagreements) {
		t.Fatalf("another flight: %v, was %v", again.Disagreements, cs.Disagreements)
	}
}

// V2.151 (验收标准_阶段7 十三 1): the customs steps apply only to a shipment whose orders say who files its export
// declaration; they come from CUS's facts alone, and are not recorded by hand.
func TestTheCustomsSteps(t *testing.T) {
	at := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	for _, tpl := range []Template{AirExportConsol, OceanLCLExport} {
		for _, code := range []string{CustomsAccepted, CustomsReleased} {
			e, ok := tpl.Entry(code)
			if !ok || e.Level != LevelShipment || e.Group != GroupTimeline || e.Enterable || !e.Customs {
				t.Fatalf("%s %s: %+v", tpl.ID, code, e)
			}
		}
		without := ProjectShipment(tpl, Of{}, nil, nil)
		if m := find(t, without, CustomsReleased); m.Status != StatusNotApplicable {
			t.Errorf("%s without customs: %s", tpl.ID, m.Status)
		}
		released := Item{Code: CustomsReleased, Classifier: Actual, EventAt: at, Source: "CUS", Reference: "release evidence v1", RecordedAt: at}
		with := ProjectShipment(tpl, Of{Customs: true}, []Item{released}, nil)
		if m := find(t, with, CustomsReleased); m.Status != StatusAchieved {
			t.Errorf("%s released: %s", tpl.ID, m.Status)
		}
		if m := find(t, with, CustomsAccepted); m.Status != StatusPending {
			t.Errorf("%s accepted: %s", tpl.ID, m.Status)
		}
	}
}
