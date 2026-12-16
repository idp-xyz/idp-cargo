package domain

import (
	"math/rand"
	"reflect"
	"slices"
	"testing"
	"time"

	"go.idp.xyz/idp-cargo/internal/contexts/evt/api"
)

var t0 = time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)

func hours(n int) time.Time { return t0.Add(time.Duration(n) * time.Hour) }

// fact is a context's fact that happened at hour h, recorded then.
func fact(source, code string, h int) Item {
	return Item{Origin: api.OriginContext, Source: source, Reference: source + " " + code, Code: code, Classifier: api.Actual, EventAt: hours(h),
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
	return Item{Origin: api.OriginOperator, Source: "agent e-mail", Reference: "MAIL-" + id, Code: code, Classifier: api.Actual, EventAt: hours(h),
		RecordedAt: hours(h + 1), EvidenceID: id, By: "ops-1"}
}

func find(t *testing.T, ms []api.Milestone, code string) api.Milestone {
	t.Helper()
	for _, m := range ms {
		if m.Code == code {
			return m
		}
	}
	t.Fatalf("no milestone %s in %d entries", code, len(ms))
	return api.Milestone{}
}

func is(m api.Milestone, status, derivation string, actual time.Time) bool {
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
	if got, want := codes(AirExportConsol), []string{api.PickedUp, api.PlanConfirmed, api.BookingConfirmed, api.Received, api.Screened, api.Attached,
		api.BuiltUp, api.HandedOver, api.Accepted, api.Manifested, api.Departed, api.Arrived, api.ReceivedFromFlight, api.DestinationReleased,
		api.ArrivalNotified, api.Collected, api.OutForDelivery, api.Delivered, api.HouseDocumentIssued, api.MasterNumberAssigned}; !slices.Equal(got, want) {
		t.Errorf("air: %v", got)
	}
	if got, want := codes(OceanLCLExport), []string{api.PickedUp, api.PlanConfirmed, api.BookingConfirmed, api.Received, api.Attached, api.EmptyPickedUp,
		api.Stuffed, api.Sealed, api.VGMSubmitted, api.GatedIn, api.LoadedOnBoard, api.Departed, api.Arrived, api.Devanned, api.DestinationReleased,
		api.ArrivalNotified, api.Collected, api.OutForDelivery, api.Delivered, api.HouseDocumentIssued, api.MasterNumberAssigned}; !slices.Equal(got, want) {
		t.Errorf("sea: %v", got)
	}
	for scope, want := range map[string][3]string{
		api.DoorToDoor: {api.StatusPending, api.StatusPending, api.StatusPending},
		api.DoorToPort: {api.StatusPending, api.StatusNotApplicable, api.StatusNotApplicable},
		api.PortToDoor: {api.StatusNotApplicable, api.StatusPending, api.StatusPending},
		api.PortToPort: {api.StatusNotApplicable, api.StatusNotApplicable, api.StatusNotApplicable},
		"":             {api.StatusNotApplicable, api.StatusNotApplicable, api.StatusNotApplicable},
	} {
		for _, tpl := range []Template{AirExportConsol, OceanLCLExport} {
			ms := ProjectShipment(tpl, scope, nil, nil, nil)
			got := [3]string{find(t, ms, api.PickedUp).Status, find(t, ms, api.OutForDelivery).Status, find(t, ms, api.Delivered).Status}
			if got != want || find(t, ms, api.Collected).Status != api.StatusPending || len(ms) != len(tpl.Entries) {
				t.Errorf("%s, scope %q: picked up, out for delivery, delivered are %v, want %v", tpl.ID, scope, got, want)
			}
		}
	}
	if m := find(t, ProjectShipment(AirExportConsol, api.PortToPort, nil, nil, nil), api.Delivered); m.Enterable || m.Derivation != "" {
		t.Errorf("a milestone that does not apply is not recorded: %+v", m)
	}
}

// An air shipment in consolidation C-1: its own facts, the consolidation's inherited, a plan and an estimate.
func TestAShipmentsMilestones(t *testing.T) {
	own := []Item{fact("FUL", api.PlanConfirmed, 1), fact("PHY", api.Received, 3).of(6, 6), fact("PHY", api.Screened, 4), fact("PHY", api.Attached, 5)}
	c1 := InConsolidation{ID: "C-1", From: hours(5), Loaded: true, Items: []Item{
		fact("BOOK", api.BookingConfirmed, 2), fact("PHY", api.BuiltUp, 10), fact("PHY", api.HandedOver, 11),
		fact("BOOK", api.Departed, 2).as(api.Planned).ref("BK-1 capacity 1 ETD"), {Origin: api.OriginContext, Source: "BOOK", Reference: "BK-1 capacity 2 ETD",
			Code: api.Departed, Classifier: api.Estimated, EventAt: hours(22), RecordedAt: hours(9)},
		{Origin: api.OriginContext, Source: "BOOK", Reference: "BK-1 capacity 1 ETD estimate", Code: api.Departed, Classifier: api.Estimated, EventAt: hours(20),
			RecordedAt: hours(2)},
	}}
	ms := ProjectShipment(AirExportConsol, api.PortToDoor, nil, own, []InConsolidation{c1})
	for code, want := range map[string]struct {
		status, derivation string
		at                 time.Time
	}{
		api.PickedUp: {api.StatusNotApplicable, "", time.Time{}}, api.PlanConfirmed: {api.StatusAchieved, api.Direct, hours(1)},
		api.Received: {api.StatusAchieved, api.Direct, hours(3)}, api.BuiltUp: {api.StatusAchieved, api.Inherited, hours(10)},
		api.Departed: {api.StatusEstimated, api.Inherited, time.Time{}}, api.Arrived: {api.StatusPending, api.Inherited, time.Time{}},
		api.Delivered: {api.StatusPending, api.Direct, time.Time{}},
		// the booking was confirmed before the shipment was attached: it is the booking of the consolidation the
		// shipment is in now
		api.BookingConfirmed: {api.StatusAchieved, api.Inherited, hours(2)},
	} {
		if m := find(t, ms, code); !is(m, want.status, want.derivation, want.at) {
			t.Errorf("%s: %s %s %v, want %s %s %v", code, m.Status, m.Derivation, m.Actual, want.status, want.derivation, want.at)
		}
	}
	dep := find(t, ms, api.Departed)
	if dep.Planned == nil || !dep.Planned.Equal(hours(2)) || dep.Estimated == nil || !dep.Estimated.Equal(hours(22)) || len(dep.Evidence) != 3 ||
		dep.Evidence[0].ConsolidationID != "C-1" {
		t.Errorf("the departure: planned %v, estimated %v (the estimate recorded last), %d pieces of evidence: %+v", dep.Planned, dep.Estimated,
			len(dep.Evidence), dep.Evidence)
	}
	if m := find(t, ms, api.Received); m.Pieces != 6 || m.TotalPieces != 6 || len(m.Evidence) != 1 || m.Evidence[0].Source != "PHY" {
		t.Errorf("received: %+v", m)
	}
	for n, m := range ms {
		if m.Sequence != n+1 {
			t.Fatalf("entry %d has sequence %d", n+1, m.Sequence)
		}
	}
	// the consolidation's own view: its level only
	cs := ProjectConsolidation(AirExportConsol, c1.Items)
	if len(cs) != 9 || !is(find(t, cs, api.BookingConfirmed), api.StatusAchieved, "", hours(2)) || find(t, cs, api.Departed).Status != api.StatusEstimated {
		t.Errorf("the consolidation's view: %d entries, %+v", len(cs), cs)
	}
}

// 验收标准 V2.143, 4: the shipment leaves C-1 at hour 12 for C-2, where it is loaded. C-1 departs at hour 14, C-2 at
// hour 30: the shipment departed at hour 30. Nothing of C-1 is the shipment's any more: not its booking, and, its
// pieces taken out of C-1's load, not that load's build-up. Had its pieces stayed in C-1's load, what happened to that
// load while the shipment was in C-1 would still be its own, and what happened after it left would not.
func TestAConsolidationsMilestoneCountsWhileTheShipmentWasInIt(t *testing.T) {
	c1 := InConsolidation{ID: "C-1", From: hours(5), Until: hours(12), Items: []Item{fact("PHY", api.BuiltUp, 10), fact("PHY", api.Departed, 14).on("MU587"),
		fact("BOOK", api.Arrived, 9).as(api.Estimated), fact("BOOK", api.BookingConfirmed, 2), fact("BOOK", api.MasterNumberAssigned, 8)}}
	c2 := InConsolidation{ID: "C-2", From: hours(12), Loaded: true, Items: []Item{fact("PHY", api.Departed, 30).on("MU589"),
		fact("BOOK", api.Arrived, 13).as(api.Estimated)}}
	ms := ProjectShipment(AirExportConsol, "", nil, nil, []InConsolidation{c2, c1})
	dep := find(t, ms, api.Departed)
	if !is(dep, api.StatusAchieved, api.Inherited, hours(30)) || len(dep.Evidence) != 1 || dep.Evidence[0].ConsolidationID != "C-2" {
		t.Errorf("departed: %+v", dep)
	}
	if m := find(t, ms, api.BuiltUp); m.Status != api.StatusPending || len(m.Evidence) != 0 {
		t.Errorf("the build-up of a load the shipment's pieces were taken out of: %+v", m)
	}
	for _, code := range []string{api.BookingConfirmed, api.MasterNumberAssigned} {
		if m := find(t, ms, code); m.Status != api.StatusPending || len(m.Evidence) != 0 {
			t.Errorf("%s of the consolidation the shipment left is not the shipment's: %+v", code, m)
		}
	}
	// an estimate is taken from the consolidation the shipment is in now only
	if m := find(t, ms, api.Arrived); m.Status != api.StatusEstimated || !m.Estimated.Equal(hours(13)) || len(m.Evidence) != 1 {
		t.Errorf("arrival estimated by C-2 alone: %+v", m)
	}
	// its pieces still in C-1's load: built up with C-1 at hour 10, while it was in C-1; C-1's departure, after it left, is not its own
	c1.Loaded = true
	ms = ProjectShipment(AirExportConsol, "", nil, nil, []InConsolidation{c2, c1})
	if m := find(t, ms, api.BuiltUp); !is(m, api.StatusAchieved, api.Inherited, hours(10)) {
		t.Errorf("built up with C-1: %+v", m)
	}
	if dep = find(t, ms, api.Departed); !is(dep, api.StatusAchieved, api.Inherited, hours(30)) || len(dep.Evidence) != 1 {
		t.Errorf("departed with C-2 alone: %+v", dep)
	}
}

// A house left in the warehouse did not depart with the flight: what happens to a consolidation's loads is inherited
// by the shipments with pieces in them. The consolidation's booking is the house's all the same.
func TestWhatHappensToTheLoadsIsInheritedByTheShipmentsInThem(t *testing.T) {
	c := InConsolidation{ID: "C-S", From: hours(5), Items: []Item{fact("BOOK", api.BookingConfirmed, 2), fact("PHY", api.Stuffed, 10),
		fact("SEA", api.Departed, 30).on("EVER GIVEN 012E"), fact("BOOK", api.Departed, 2).as(api.Estimated)}}
	ms := ProjectShipment(OceanLCLExport, "", nil, nil, []InConsolidation{c})
	if a, b, d := find(t, ms, api.BookingConfirmed), find(t, ms, api.Stuffed), find(t, ms, api.Departed); a.Status != api.StatusAchieved ||
		b.Status != api.StatusPending || d.Status != api.StatusEstimated || len(d.Evidence) != 1 {
		t.Fatalf("not loaded: booking %+v, stuffed %+v, departed %+v", a, b, d)
	}
	c.Loaded = true
	ms = ProjectShipment(OceanLCLExport, "", nil, nil, []InConsolidation{c})
	if b, d := find(t, ms, api.Stuffed), find(t, ms, api.Departed); !is(b, api.StatusAchieved, api.Inherited, hours(10)) ||
		!is(d, api.StatusAchieved, api.Inherited, hours(30)) {
		t.Fatalf("loaded: stuffed %+v, departed %+v", b, d)
	}
}

// A milestone counted for the shipment itself (an air shipment's pieces departed, by flight, as the verified load
// evidence attributes them): the shipment's count stands, 4 of 6 on the first flight and the other 2 on the next,
// and the consolidation's own report of the flight is not the shipment's. A shipment none of whose pieces flew has
// not departed, although its consolidation has; the consolidation's plan and estimate are its own all the same.
func TestAMilestoneCountedForTheShipmentItself(t *testing.T) {
	counted := []string{api.Departed, api.Arrived}
	c := InConsolidation{ID: "C-1", From: hours(5), Loaded: true, Items: []Item{fact("PHY", api.Departed, 20).on("MU587").of(12, 12),
		fact("BOOK", api.Departed, 2).as(api.Planned), fact("BOOK", api.Departed, 3).as(api.Estimated), fact("PHY", api.Accepted, 18)}}
	own := []Item{fact("PHY", api.Departed, 20).on("MU587").of(4, 6)}
	ms := ProjectShipment(AirExportConsol, "", counted, own, []InConsolidation{c})
	dep := find(t, ms, api.Departed)
	if !is(dep, api.StatusPartiallyAchieved, api.Direct, hours(20)) || dep.Pieces != 4 || dep.TotalPieces != 6 || dep.Conflict || len(dep.Evidence) != 3 ||
		dep.Planned == nil || !dep.Planned.Equal(hours(2)) || dep.Estimated == nil || !dep.Estimated.Equal(hours(3)) {
		t.Fatalf("4 of 6 departed: %+v", dep)
	}
	if m := find(t, ms, api.Accepted); !is(m, api.StatusAchieved, api.Inherited, hours(18)) {
		t.Fatalf("a milestone not counted is inherited: %+v", m)
	}
	own = append(own, fact("PHY", api.Departed, 44).on("MU589").of(2, 6))
	if dep = find(t, ProjectShipment(AirExportConsol, "", counted, own, []InConsolidation{c}), api.Departed); !is(dep, api.StatusAchieved, api.Direct,
		hours(20)) || dep.Pieces != 6 || dep.Conflict {
		t.Fatalf("the other 2 on the next flight: %+v", dep)
	}
	dep = find(t, ProjectShipment(AirExportConsol, "", counted, nil, []InConsolidation{c}), api.Departed)
	if !is(dep, api.StatusEstimated, api.Direct, time.Time{}) || len(dep.Evidence) != 2 || dep.Planned == nil {
		t.Fatalf("none of its pieces flew: %+v", dep)
	}
}

// 验收标准 V2.143, 7 (the design's OD-3): two different sources that state different pieces of one total for one
// flight, or different times for one event, disagree; both are listed. One source that reports twice does not
// disagree with itself, and parts of a milestone happen at their own times.
func TestTwoSourcesThatDisagreeAreSaid(t *testing.T) {
	// one flight, the same total, different pieces: the larger count is shown
	cs := find(t, ProjectConsolidation(AirExportConsol, []Item{fact("PHY", api.Departed, 20).on("MU587").of(10, 12),
		fact("SEA", api.Departed, 21).on("MU587").of(12, 12)}), api.Departed)
	if !cs.Conflict || cs.Pieces != 12 || cs.Status != api.StatusAchieved || !cs.Actual.Equal(hours(20)) || len(cs.Evidence) != 2 {
		t.Fatalf("two sources of one flight: %+v", cs)
	}
	// one voyage, two times
	voyage := []Item{fact("SEA", api.Departed, 30).on("EVER GIVEN 012E"), fact("PHY", api.Departed, 33).on("EVER GIVEN 012E")}
	if m := find(t, ProjectConsolidation(OceanLCLExport, voyage), api.Departed); !m.Conflict || !m.Actual.Equal(hours(30)) || len(m.Evidence) != 2 {
		t.Fatalf("two sources, two times for one voyage: %+v", m)
	}
	for name, items := range map[string][]Item{
		"one source twice":      {fact("SEA", api.Departed, 30).on("EVER GIVEN 012E"), fact("SEA", api.Departed, 33).on("EVER GIVEN 012E").ref("corrected")},
		"two voyages":           {fact("SEA", api.Departed, 30).on("EVER GIVEN 012E"), fact("PHY", api.Departed, 33).on("EVER GLORY 044W")},
		"two sources, one time": {fact("SEA", api.Departed, 30).on("EVER GIVEN 012E"), fact("PHY", api.Departed, 30).on("EVER GIVEN 012E")},
	} {
		if m := find(t, ProjectConsolidation(OceanLCLExport, items), api.Departed); m.Conflict {
			t.Errorf("%s: %+v", name, m)
		}
	}
	// a release the agent's e-mail dates at hour 60 and the broker's call at hour 66
	mail, call := entered("E-1", api.DestinationReleased, 60), entered("E-2", api.DestinationReleased, 66)
	call.Source = "broker's call"
	if m := find(t, ProjectShipment(AirExportConsol, "", nil, []Item{mail, call}, nil), api.DestinationReleased); !m.Conflict || !m.Actual.Equal(hours(60)) {
		t.Fatalf("two documents of one release: %+v", m)
	}
	// the house's own receipt from the flight and the consolidation's, from two sources at two times
	c := InConsolidation{ID: "C-1", From: hours(5), Loaded: true, Items: []Item{entered("E-C", api.ReceivedFromFlight, 60)}}
	page := entered("E-H", api.ReceivedFromFlight, 62)
	page.Source = "airline tracking page"
	if m := find(t, ProjectShipment(AirExportConsol, "", nil, []Item{page}, []InConsolidation{c}), api.ReceivedFromFlight); !m.Conflict ||
		!is(m, api.StatusAchieved, api.Direct, hours(62)) || len(m.Evidence) != 2 {
		t.Fatalf("the house's receipt and the consolidation's: %+v", m)
	}
	// a delivery in two parts is no disagreement
	if m := find(t, ProjectShipment(AirExportConsol, api.PortToDoor, nil, []Item{entered("E-1", api.Delivered, 100).of(3, 6), func() Item {
		i := entered("E-2", api.Delivered, 124).of(3, 6)
		i.Source = "driver's POD"
		return i
	}()}, nil), api.Delivered); m.Conflict || m.Status != api.StatusAchieved {
		t.Fatalf("two parts: %+v", m)
	}
}

// A delivery in two parts adds up; the same part reported twice (the same time) counts once.
func TestADeliveryInPartsAddsUp(t *testing.T) {
	first := entered("E-1", api.Delivered, 100).of(3, 6)
	m := find(t, ProjectShipment(OceanLCLExport, api.PortToDoor, nil, []Item{first}, nil), api.Delivered)
	if !is(m, api.StatusPartiallyAchieved, api.Direct, hours(100)) || m.Pieces != 3 || m.TotalPieces != 6 || m.Conflict {
		t.Fatalf("3 of 6 delivered: %+v", m)
	}
	again := entered("E-2", api.Delivered, 100).of(3, 6) // the same delivery, from another document
	if m = find(t, ProjectShipment(OceanLCLExport, api.PortToDoor, nil, []Item{first, again}, nil), api.Delivered); m.Pieces != 3 {
		t.Fatalf("the same part reported twice: %+v", m)
	}
	rest := entered("E-3", api.Delivered, 124).of(3, 6)
	if m = find(t, ProjectShipment(OceanLCLExport, api.PortToDoor, nil, []Item{first, again, rest}, nil), api.Delivered); !is(m, api.StatusAchieved, api.Direct,
		hours(100)) || m.Pieces != 6 {
		t.Fatalf("the rest delivered a day later: %+v", m)
	}
	// evidence that states no pieces says the whole
	if m = find(t, ProjectShipment(OceanLCLExport, api.PortToDoor, nil, []Item{entered("E-4", api.Delivered, 100)}, nil), api.Delivered); !is(m,
		api.StatusAchieved, api.Direct, hours(100)) || m.TotalPieces != 0 {
		t.Fatalf("delivered, no pieces stated: %+v", m)
	}
}

// A shipment's own evidence of a consolidation's milestone (a receipt at the destination recorded for the house)
// stands for it; with only an estimate of its own, the consolidation's actual still stands.
func TestAShipmentsOwnEvidenceOfAConsolidationsMilestone(t *testing.T) {
	c := InConsolidation{ID: "C-1", From: hours(5), Loaded: true, Items: []Item{entered("E-C", api.ReceivedFromFlight, 60)}}
	m := find(t, ProjectShipment(AirExportConsol, "", nil, []Item{entered("E-H", api.ReceivedFromFlight, 62)}, []InConsolidation{c}), api.ReceivedFromFlight)
	if !is(m, api.StatusAchieved, api.Direct, hours(62)) || len(m.Evidence) != 2 {
		t.Fatalf("the house's own receipt: %+v", m)
	}
	m = find(t, ProjectShipment(AirExportConsol, "", nil, []Item{entered("E-H", api.ReceivedFromFlight, 70).as(api.Estimated)}, []InConsolidation{c}),
		api.ReceivedFromFlight)
	if !is(m, api.StatusAchieved, api.Inherited, hours(60)) {
		t.Fatalf("an estimate of the house's and an actual of the consolidation's: %+v", m)
	}
	m = find(t, ProjectShipment(AirExportConsol, "", nil, []Item{entered("E-H", api.ReceivedFromFlight, 70).as(api.Estimated)}, nil), api.ReceivedFromFlight)
	if m.Status != api.StatusEstimated || !m.Estimated.Equal(hours(70)) || m.Derivation != api.Direct {
		t.Fatalf("an estimate of the house's alone: %+v", m)
	}
}

// 验收标准 V2.143, 8: the same evidence in any order gives the same view.
func TestTheSameEvidenceInAnyOrderGivesTheSameView(t *testing.T) {
	own := []Item{fact("FUL", api.PlanConfirmed, 1), fact("PHY", api.Received, 3).of(6, 6), fact("PHY", api.Attached, 5),
		fact("FUL", api.Departed, 20).on("MU587").of(4, 6), fact("FUL", api.Departed, 44).on("MU589").of(2, 6), entered("E-1", api.Delivered, 100).of(3, 6),
		entered("E-2", api.Delivered, 124).of(3, 6), entered("E-3", api.ArrivalNotified, 70), entered("E-4", api.ArrivalNotified, 71),
		entered("E-5", api.Collected, 90).as(api.Estimated), entered("E-6", api.Collected, 95).as(api.Estimated)}
	consols := []InConsolidation{
		{ID: "C-1", From: hours(5), Until: hours(12), Loaded: true, Items: []Item{fact("PHY", api.BuiltUp, 10), fact("PHY", api.Departed, 14).on("MU585").of(8, 8)}},
		{ID: "C-2", From: hours(12), Loaded: true, Items: []Item{fact("PHY", api.Departed, 20).on("MU587").of(12, 12), fact("PHY", api.Arrived, 40).on("MU587"),
			fact("BOOK", api.Arrived, 13).as(api.Estimated), fact("BOOK", api.Arrived, 12).as(api.Planned), fact("PHY", api.Accepted, 18),
			fact("PHY", api.Accepted, 18).ref("another report")}},
	}
	want := ProjectShipment(AirExportConsol, api.DoorToDoor, nil, own, consols)
	wantC := ProjectConsolidation(AirExportConsol, consols[1].Items)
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
		if got := ProjectShipment(AirExportConsol, api.DoorToDoor, nil, o, cs); !reflect.DeepEqual(got, want) {
			t.Fatalf("another order of the same evidence gave another view:\n%+v\n%+v", got, want)
		}
		if got := ProjectConsolidation(AirExportConsol, cs[slices.IndexFunc(cs, func(c InConsolidation) bool { return c.ID == "C-2" })].Items); !reflect.DeepEqual(got,
			wantC) {
			t.Fatalf("another order gave another view of the consolidation")
		}
	}
	// the same item given twice counts once
	if got := ProjectShipment(AirExportConsol, api.DoorToDoor, nil, append(slices.Clone(own), own...), consols); !reflect.DeepEqual(got, want) {
		t.Fatal("evidence given twice changed the view")
	}
}
