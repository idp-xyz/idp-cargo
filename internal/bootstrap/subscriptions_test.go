package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strconv"
	"testing"
	"time"

	eventing "go.idp.xyz/idp-bento-go/eventing"
	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	seaapi "go.idp.xyz/idp-cargo/internal/contexts/sea/api"
)

// subscribed fakes the contexts the subscriptions read and command, and records the commands.
type subscribed struct {
	subscriptionAIR
	intent    fulapi.LoadIntent
	cons      phyapi.Consolidation
	movements []seaapi.OceanMovement
	facts     map[string]seaapi.OceanDocFacts // by movement
	docs      []docapi.DocumentSummary
	version   map[string]docapi.DocumentVersion
	refresh   error       // what SEA's refresh answers
	last      time.Time   // the movements' last change
	at        []time.Time // the times of SEA's refreshes
	behind    string      // the container a new seal of PHY's is behind on, until a refresh not before its last change
	got       []string
}

func (s *subscribed) GetPendingItems(context.Context, seaapi.GetPendingItems) ([]seaapi.PendingItem, error) {
	if s.behind == "" {
		return []seaapi.PendingItem{{Kind: seaapi.PendingNoVGM, SubjectID: "CSQU3054383"}}, nil
	}
	return []seaapi.PendingItem{{Kind: seaapi.PendingSealNotOnContainer, Scope: seaapi.PendingScopeContainer, SubjectID: s.behind}}, nil
}

func (s *subscribed) GetLoadIntent(context.Context, fulapi.GetShipmentPlanSnapshot) (fulapi.LoadIntent, error) {
	return s.intent, nil
}
func (s *subscribed) GetConsolidation(context.Context, phyapi.GetConsolidation) (phyapi.Consolidation, error) {
	return s.cons, nil
}
func (s *subscribed) RefreshHouseIntent(_ context.Context, c phyapi.RefreshHouseIntent) (phyapi.Receipt, error) {
	s.got = append(s.got, "phy "+c.ShipmentID+" "+c.CommandID+" "+strconv.FormatInt(c.ExpectedMembershipRevision, 10))
	return phyapi.Receipt{}, nil
}
func (s *subscribed) ListOceanMovementsByConsolidation(context.Context, seaapi.ListOceanMovementsByConsolidation) ([]seaapi.OceanMovement, error) {
	return s.movements, nil
}
func (s *subscribed) GetOceanDocFacts(_ context.Context, q seaapi.GetOceanDocFacts) (seaapi.OceanDocFacts, error) {
	f, ok := s.facts[q.MovementID]
	if !ok {
		return f, seaapi.ErrNotFound
	}
	return f, nil
}
func (s *subscribed) RefreshHouseBillFacts(_ context.Context, c seaapi.RefreshHouseBillFacts) (seaapi.Receipt, error) {
	s.got = append(s.got, "sea "+c.MovementID+" "+c.ShipmentID+" "+c.CommandID)
	s.at = append(s.at, c.OccurredAt)
	if c.OccurredAt.Before(s.last) {
		return seaapi.Receipt{}, fmt.Errorf("%w: test: before the movement's last change", seaapi.ErrRejected)
	}
	return seaapi.Receipt{}, s.refresh
}
func (s *subscribed) ListDocumentsForShipment(context.Context, docapi.ListDocumentsForShipment) ([]docapi.DocumentSummary, error) {
	return s.docs, nil
}
func (s *subscribed) GetDocumentVersion(_ context.Context, q docapi.GetDocumentVersion) (docapi.DocumentVersion, error) {
	return s.version[q.DocumentID], nil
}
func (s *subscribed) RefreshDocumentDraft(_ context.Context, c docapi.RefreshDocumentDraft) (docapi.Receipt, error) {
	s.got = append(s.got, "doc "+c.DocumentID+" "+strconv.FormatInt(c.ExpectedRevision, 10)+" "+c.MovementID+" "+strconv.FormatBool(c.OnlyIfChanged)+" "+c.Reason)
	return docapi.Receipt{}, nil
}

func fulEvent(id, typ, subject string) eventing.Envelope {
	p, _ := json.Marshal(map[string]string{"subject_id": subject})
	return eventing.Envelope{ID: eventing.EventID(id), Source: fulapi.Source, Type: eventing.EventType(typ), Scope: "T", Payload: p}
}

// 验收标准_阶段8 六 3 and 六之二 2 (V2.158): PHY follows a changed plan of a house in an OPEN consolidation, not the same plan
// again, nor a plan not PLANNED; SEA follows a plan or new measures on each OPEN movement of the consolidation holding
// the house, a refresh with nothing new being handled.
func TestTheSubscriptionsFollowTheirEvents(t *testing.T) {
	now := func() time.Time { return time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC) }
	s := &subscribed{intent: fulapi.LoadIntent{ShipmentID: "SH-1", ConsolidationID: "C-1", PlanVersion: 3, TransportMode: "SEA", Status: fulapi.StatusPlanned},
		cons: phyapi.Consolidation{ConsolidationID: "C-1", State: phyapi.StateOpen, Members: []phyapi.Member{{ShipmentID: "SH-1", PlanVersion: 2, MembershipRevision: 7}}},
		movements: []seaapi.OceanMovement{{MovementID: "OM-1", State: seaapi.StateOpen, Revision: 4, Houses: []seaapi.House{{ShipmentID: "SH-1"}}},
			{MovementID: "OM-2", State: seaapi.StateOpen, Revision: 2, Houses: []seaapi.House{{ShipmentID: "SH-9"}}},
			{MovementID: "OM-3", State: seaapi.StateOpen, Revision: 6, Houses: []seaapi.House{{ShipmentID: "SH-1"}}},
			{MovementID: "OM-4", State: seaapi.StateFinal, Revision: 9, Houses: []seaapi.House{{ShipmentID: "SH-1"}}}}}
	intent, facts := subscribeHouseIntent(s, s, now), subscribeHouseFacts(s, s, s, now)
	if intent.wants(fulEvent("E0", fulapi.ShipmentCreated, "SH-1")) || intent.wants(fulEvent("E0", fulapi.ShipmentLoadEvidenceRecorded, "SH-1")) ||
		!facts.wants(fulEvent("E0", fulapi.ShipmentLoadEvidenceRecorded, "SH-1")) || facts.wants(fulEvent("E0", fulapi.ShipmentPlanAmended, "")) {
		t.Fatal("the events each subscriber wants")
	}
	s.intent.Status = fulapi.StatusDraft
	if err := intent.handle(context.Background(), fulEvent("E1", fulapi.ShipmentPlanAmended, "SH-1")); err != nil || len(s.got) > 0 {
		t.Fatalf("a plan amended, DRAFT until confirmed: %v, sent %v", err, s.got)
	}
	if err := facts.handle(context.Background(), fulEvent("E1", fulapi.ShipmentPlanAmended, "SH-1")); err != nil || len(s.got) > 0 {
		t.Fatalf("a plan amended, DRAFT until confirmed: %v, sent %v", err, s.got)
	}
	s.intent.Status = fulapi.StatusPlanned
	if err := intent.handle(context.Background(), fulEvent("E2", fulapi.ShipmentPlanConfirmed, "SH-1")); err != nil {
		t.Fatal(err)
	}
	s.cons.Members[0].PlanVersion = 3
	if err := intent.handle(context.Background(), fulEvent("E3", fulapi.ShipmentPlanConfirmed, "SH-1")); err != nil {
		t.Fatal(err)
	}
	if err := facts.handle(context.Background(), fulEvent("E4", fulapi.ShipmentLoadEvidenceRecorded, "SH-1")); err != nil {
		t.Fatal(err)
	}
	s.refresh = seaapi.ErrNothingToRefresh
	if err := facts.handle(context.Background(), fulEvent("E5", fulapi.ShipmentPartChanged, "SH-1")); err != nil {
		t.Fatalf("nothing to refresh is handled: %v", err)
	}
	s.refresh = seaapi.ErrConflict
	if err := facts.handle(context.Background(), fulEvent("E6", fulapi.ShipmentPartChanged, "SH-1")); !errors.Is(err, seaapi.ErrConflict) {
		t.Fatalf("a conflict fails: %v", err)
	}
	want := []string{"phy SH-1 sub:phy.house-intent:E2 7",
		"sea OM-1 SH-1 sub:transport.house-facts:E4:OM-1", "sea OM-3 SH-1 sub:transport.house-facts:E4:OM-3",
		"sea OM-1 SH-1 sub:transport.house-facts:E5:OM-1", "sea OM-3 SH-1 sub:transport.house-facts:E5:OM-3",
		"sea OM-1 SH-1 sub:transport.house-facts:E6:OM-1", "sea OM-3 SH-1 sub:transport.house-facts:E6:OM-3"}
	if !slices.Equal(s.got, want) {
		t.Fatalf("sent %v, want %v", s.got, want)
	}
}

// V2.189 (验收标准_阶段11_界面.md 二十之二 10): a follower's refresh is dated as the change it follows, so that a one-step
// operation's next command on the same record is not before it. FUL answers with its latest plan and measures: with a
// backlog the refresh is dated as they are, not as the earlier event (the recheck, N4). A record another house's
// follower changed after the event is refreshed at that change's time (V2.190), and so is a failed event tried again,
// which states no time. The worker's clock is taken when no time is known or the latest is older than the record window
// admits (the recheck, N1), never after a refusal: that is not about the time, and the refresh would be dated after an
// operation still under way (V2.190's walk, 二十一之三).
func TestAFollowersRefreshIsDatedAsTheChangeItFollows(t *testing.T) {
	clock, changed := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC), time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	later := changed.Add(5 * time.Minute)
	for name, c := range map[string]struct {
		occurred, last      time.Time
		stale               bool // the record changed after it was read
		confirmed, measured time.Time
		refresh             error
		want                []time.Time
		fails               bool
	}{
		"a plan confirmed after the event":     {occurred: changed, confirmed: later, want: []time.Time{later}},
		"measures taken after the event":       {occurred: changed, confirmed: changed, measured: later, want: []time.Time{later}},
		"a plan and measures before the event": {occurred: later, confirmed: changed, measured: changed, want: []time.Time{later}},
		"the event's time":                     {occurred: changed, want: []time.Time{changed}},
		"nothing to refresh":                   {occurred: changed, refresh: seaapi.ErrNothingToRefresh, want: []time.Time{changed}},
		"the record changed since":             {occurred: changed, last: later, want: []time.Time{later}},
		"the record changed after it was read": {occurred: changed, last: later, stale: true, want: []time.Time{changed}, fails: true},
		"a failed event tried again":           {confirmed: changed, last: later, want: []time.Time{later}},
		"tried again, the plan the latest":     {confirmed: later, last: changed, want: []time.Time{later}},
		"a conflict is not sent again":         {occurred: changed, refresh: seaapi.ErrConflict, want: []time.Time{changed}, fails: true},
		"an event that states no time":         {want: []time.Time{clock}},
		"older than the record window":         {occurred: clock.Add(-8 * 24 * time.Hour), confirmed: clock.Add(-9 * 24 * time.Hour), want: []time.Time{clock}},
		"at the record window's edge":          {occurred: clock.Add(-7 * 24 * time.Hour), want: []time.Time{clock.Add(-7 * 24 * time.Hour)}},
		"a refusal is not sent again":          {occurred: changed, refresh: seaapi.ErrRejected, want: []time.Time{changed}, fails: true},
	} {
		s := &subscribed{intent: fulapi.LoadIntent{ShipmentID: "SH-1", ConsolidationID: "C-1", PlanVersion: 3, TransportMode: "SEA", Status: fulapi.StatusPlanned,
			ConfirmedAt: c.confirmed, MeasuredAt: c.measured},
			movements: []seaapi.OceanMovement{{MovementID: "OM-1", State: seaapi.StateOpen, Revision: 4, Houses: []seaapi.House{{ShipmentID: "SH-1"}}}},
			refresh:   c.refresh, last: c.last}
		if !c.stale {
			s.movements[0].LastChangeAt = c.last
		}
		e := fulEvent("E1", fulapi.ShipmentPlanConfirmed, "SH-1")
		e.OccurredAt = c.occurred
		err := subscribeHouseFacts(s, s, s, func() time.Time { return clock }).handle(context.Background(), e)
		if (err != nil) != c.fails || !slices.Equal(s.at, c.want) {
			t.Errorf("%s: %v, sent at %v, want %v", name, err, s.at, c.want)
		}
	}
}

// V2.191 (验收标准_阶段11_界面.md 二十二 5; V2.190's recheck, N3): PHY sealed a container again after its VGM's date, or
// the VGM came after the reseal: SEA takes the seal only at a time not before the container's last change, so the house
// is refreshed once more at that time. No other refresh is dated so.
func TestAFollowerTakesASealBehindTheContainersLastChange(t *testing.T) {
	clock, changed := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC), time.Date(2026, 12, 24, 7, 0, 0, 0, time.UTC)
	vgm := changed.Add(time.Hour)
	const box, other = "CSQU3054383", "MSCU6639870"
	unit := map[string]int{box: 1, other: 2} // SH-1 is in unit 1 alone
	stuffed := func(number string, last time.Time) seaapi.ContainerVisit {
		return seaapi.ContainerVisit{ContainerNumber: number, LoadUnitNo: unit[number], ExecutionID: "X-" + number, LastChangeAt: last}
	}
	for name, c := range map[string]struct {
		behind     string
		containers []seaapi.ContainerVisit
		refresh    error
		want       []time.Time
		fails      bool
	}{
		"a seal behind the VGM":                    {behind: box, containers: []seaapi.ContainerVisit{stuffed(box, vgm)}, want: []time.Time{changed, vgm}},
		"left behind before, nothing else changed": {behind: box, containers: []seaapi.ContainerVisit{stuffed(box, vgm)}, refresh: seaapi.ErrNothingToRefresh, want: []time.Time{changed, vgm}},
		"no seal behind":                           {containers: []seaapi.ContainerVisit{stuffed(box, vgm)}, want: []time.Time{changed}},
		"behind for its form, not the time":        {behind: box, containers: []seaapi.ContainerVisit{stuffed(box, changed.Add(-time.Hour))}, want: []time.Time{changed}},
		"another container changed later":          {behind: box, containers: []seaapi.ContainerVisit{stuffed(box, changed), stuffed(other, vgm)}, want: []time.Time{changed}},
		"another house's container is behind":      {behind: other, containers: []seaapi.ContainerVisit{stuffed(box, changed), stuffed(other, vgm)}, want: []time.Time{changed}},
		"no container stuffed":                     {behind: box, containers: []seaapi.ContainerVisit{{ContainerNumber: box, LastChangeAt: vgm}}, want: []time.Time{changed}},
		"the refresh refused":                      {behind: box, containers: []seaapi.ContainerVisit{stuffed(box, vgm)}, refresh: seaapi.ErrRejected, want: []time.Time{changed}, fails: true},
	} {
		s := &subscribed{intent: fulapi.LoadIntent{ShipmentID: "SH-1", ConsolidationID: "C-1", PlanVersion: 3, TransportMode: "SEA", Status: fulapi.StatusPlanned},
			movements: []seaapi.OceanMovement{{MovementID: "OM-1", ConsolidationID: "C-1", State: seaapi.StateOpen, Revision: 4, LastChangeAt: changed,
				Houses:     []seaapi.House{{ShipmentID: "SH-1", Containers: []seaapi.HouseContainer{{LoadUnitNo: 1}}}},
				Containers: c.containers}}, refresh: c.refresh, behind: c.behind}
		e := fulEvent("E1", fulapi.ShipmentLoadEvidenceRecorded, "SH-1")
		e.OccurredAt = changed.Add(-time.Hour)
		err := subscribeHouseFacts(s, s, s, func() time.Time { return clock }).handle(context.Background(), e)
		if (err != nil) != c.fails || !slices.Equal(s.at, c.want) {
			t.Errorf("%s: %v, sent at %v, want %v", name, err, s.at, c.want)
		}
		if len(s.got) == 2 && s.got[1] != "sea OM-1 SH-1 sub:transport.house-facts:E1:OM-1:seal" {
			t.Errorf("%s: the second refresh is a command of its own: %v", name, s.got)
		}
	}
}

// 六 3, 六之二 3 and 4: on a movement's facts finalized again, DOC refreshes the drafts not issued that read an older
// version, only if their content changes; a draft of a house that moved here follows it when its former movement no
// longer holds it.
func TestTheDraftsFollowTheFacts(t *testing.T) {
	now := func() time.Time { return time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC) }
	s := &subscribed{facts: map[string]seaapi.OceanDocFacts{"OM-1": {Version: 2, Houses: []seaapi.DocHouse{{ShipmentID: "SH-1"}}},
		"OM-0": {Version: 3, Houses: []seaapi.DocHouse{{ShipmentID: "SH-7"}}}, "OM-9": {Version: 1, Houses: []seaapi.DocHouse{{ShipmentID: "SH-1"}}}}}
	s.docs = []docapi.DocumentSummary{{DocumentID: "DOC-1", Kind: docapi.KindHBL, State: docapi.StateApproved, Revision: 3, LatestVersion: 1},
		{DocumentID: "DOC-2", Kind: docapi.KindHBL, State: docapi.StateIssued, Revision: 5, LatestVersion: 1},
		{DocumentID: "DOC-3", Kind: docapi.KindHBL, State: docapi.StateDraft, Revision: 1, LatestVersion: 1},
		{DocumentID: "DOC-4", Kind: docapi.KindHouseSeaWaybill, State: docapi.StateDraft, Revision: 2, LatestVersion: 1},
		{DocumentID: "DOC-5", Kind: docapi.KindHBL, State: docapi.StateDraft, Revision: 4, LatestVersion: 1},
		{DocumentID: "DOC-6", Kind: docapi.KindHAWB, State: docapi.StateDraft, Revision: 1, LatestVersion: 1}}
	s.version = map[string]docapi.DocumentVersion{}
	for id, src := range map[string]docapi.SourceRef{"DOC-1": {MovementID: "OM-1", Version: 1}, "DOC-2": {MovementID: "OM-1", Version: 1},
		"DOC-3": {MovementID: "OM-1", Version: 2}, "DOC-4": {MovementID: "OM-0", Version: 2}, "DOC-5": {MovementID: "OM-9", Version: 1},
		"DOC-6": {MovementID: "OM-1", Version: 1}} {
		var dv docapi.DocumentVersion
		dv.Doc.Source = src
		s.version[id] = dv
	}
	p, _ := json.Marshal(map[string]string{"subject_id": "OM-1"})
	e := eventing.Envelope{ID: "E7", Source: seaapi.Source, Type: seaapi.OceanDocFactsFinalized, Scope: "T", Payload: p}
	draft := subscribeDraftRefresh(s, s, s, now)
	if !draft.wants(e) || draft.wants(fulEvent("E8", fulapi.ShipmentPlanAmended, "SH-1")) {
		t.Fatal("the events the subscriber wants")
	}
	if err := draft.handle(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	want := []string{"doc DOC-1 3  true movement OM-1's facts finalized again (version 2)",
		"doc DOC-4 2 OM-1 false the house moved from movement OM-0 to OM-1 (facts version 2)"}
	if !slices.Equal(s.got, want) {
		t.Fatalf("refreshed %v, want %v (not the issued one, not the one on version 2, not the one whose movement still holds the house, not a HAWB)", s.got, want)
	}
}

// inboxed fakes the platform's inbox.
type inboxed struct {
	rows map[string]InboxRow
	fail error // what Record answers
}

func (i *inboxed) Done(_ context.Context, tenant, subscriber, event string) (bool, error) {
	return i.rows[tenant+"/"+subscriber+"/"+event].Status == "DONE", nil
}
func (i *inboxed) Record(_ context.Context, tenant, subscriber, event, source, typ, subject string, failure error, at time.Time) error {
	if i.fail != nil {
		return i.fail
	}
	r := i.rows[tenant+"/"+subscriber+"/"+event]
	r.TenantID, r.Subscriber, r.EventID, r.Source, r.EventType, r.SubjectID, r.Status, r.LastAt = tenant, subscriber, event, source, typ, subject, "DONE", at
	r.Attempts++
	if failure != nil {
		r.Status, r.LastError = "FAILED", failure.Error()
	}
	i.rows[tenant+"/"+subscriber+"/"+event] = r
	return nil
}
func (i *inboxed) Due(_ context.Context, tenant string, _ time.Time, _ int) ([]InboxRow, error) {
	var out []InboxRow
	for _, r := range i.rows {
		if r.TenantID == tenant && r.Status == "FAILED" {
			out = append(out, r)
		}
	}
	return out, nil
}

// 六 2 and 六之二 1: a subscriber's failure is recorded and does not fail the delivery; the schedule tries it again
// from the inbox's subject; handled, it is not handled again. Only the inbox's failure fails the delivery. An event no
// subscriber wants reads no inbox.
func TestASubscriberHandlesAnEventOnce(t *testing.T) {
	calls, fail := 0, errors.New("PHY is down")
	var subjects []string
	in := &inboxed{rows: map[string]InboxRow{}}
	w := &CaseWorker{inbox: in, now: time.Now, logger: slog.New(slog.NewTextHandler(io.Discard, nil)), subscriptions: []subscription{{name: "test.sub",
		wants: fulEventOf([]string{fulapi.ShipmentPlanAmended}),
		handle: func(_ context.Context, e eventing.Envelope) error {
			calls++
			subjects = append(subjects, subjectOf(e))
			if calls == 1 {
				return fail
			}
			return nil
		}}}}
	e := fulEvent("E1", fulapi.ShipmentPlanAmended, "SH-1")
	if err := w.subscribe(context.Background(), e); err != nil || in.rows["T/test.sub/E1"].Status != "FAILED" || in.rows["T/test.sub/E1"].SubjectID != "SH-1" {
		t.Fatalf("a failure is recorded, the delivery succeeds: %v %v", err, in.rows)
	}
	w.retrySubscriptions(context.Background(), "T")
	if r := in.rows["T/test.sub/E1"]; r.Status != "DONE" || r.Attempts != 2 || !slices.Equal(subjects, []string{"SH-1", "SH-1"}) {
		t.Fatalf("tried again on the schedule: %+v %v", r, subjects)
	}
	if err := w.subscribe(context.Background(), e); err != nil || calls != 2 {
		t.Fatalf("handled once: %d calls", calls)
	}
	if err := w.subscribe(context.Background(), fulEvent("E2", fulapi.ShipmentPlanConfirmed, "SH-1")); err != nil || calls != 2 || len(in.rows) != 1 {
		t.Fatalf("an event not its own: %d calls, %v", calls, in.rows)
	}
	in.fail = errors.New("the inbox is down")
	if err := w.subscribe(context.Background(), fulEvent("E3", fulapi.ShipmentPlanAmended, "SH-1")); !errors.Is(err, in.fail) {
		t.Fatalf("an inbox not written fails the delivery: %v", err)
	}
}

// 六之二 1: the subscriptions take at most half the time left to the delivery; one that runs out is recorded failed
// after the delivery's time, and the delivery goes on.
func TestASlowSubscriberKeepsToItsTime(t *testing.T) {
	in := &inboxed{rows: map[string]InboxRow{}}
	w := &CaseWorker{inbox: in, now: time.Now, logger: slog.New(slog.NewTextHandler(io.Discard, nil)), subscriptions: []subscription{{name: "test.slow",
		wants: func(eventing.Envelope) bool { return true },
		handle: func(ctx context.Context, _ eventing.Envelope) error {
			<-ctx.Done()
			return ctx.Err()
		}}}}
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := w.subscribe(ctx, fulEvent("E1", fulapi.ShipmentPlanAmended, "SH-1"))
	if took := time.Since(start); err != nil || took > 300*time.Millisecond || in.rows["T/test.slow/E1"].Status != "FAILED" {
		t.Fatalf("took %v: %v %v", took, err, in.rows)
	}
}
