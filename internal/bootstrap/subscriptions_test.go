package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"slices"
	"testing"
	"time"

	eventing "go.idp.xyz/idp-bento-go/eventing"
	airapi "go.idp.xyz/idp-cargo/internal/contexts/air/api"
	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	seaapi "go.idp.xyz/idp-cargo/internal/contexts/sea/api"
)

// subscribed fakes the contexts the subscriptions read and command, and records the commands.
type subscribed struct {
	subscriptionAIR
	intent  fulapi.LoadIntent
	cons    phyapi.Consolidation
	ocean   seaapi.OceanMovement
	facts   seaapi.OceanDocFacts
	docs    []docapi.DocumentSummary
	version map[string]docapi.DocumentVersion
	refresh error // what SEA's refresh answers
	got     []string
}

func (s *subscribed) GetLoadIntent(context.Context, fulapi.GetShipmentPlanSnapshot) (fulapi.LoadIntent, error) {
	return s.intent, nil
}
func (s *subscribed) GetConsolidation(context.Context, phyapi.GetConsolidation) (phyapi.Consolidation, error) {
	return s.cons, nil
}
func (s *subscribed) RefreshHouseIntent(_ context.Context, c phyapi.RefreshHouseIntent) (phyapi.Receipt, error) {
	s.got = append(s.got, "phy "+c.ShipmentID+" "+c.CommandID+" "+itoa64(c.ExpectedMembershipRevision))
	return phyapi.Receipt{}, nil
}
func (s *subscribed) FindOceanMovementByConsolidation(context.Context, seaapi.FindOceanMovementByConsolidation) (seaapi.OceanMovement, error) {
	return s.ocean, nil
}
func (s *subscribed) GetOceanDocFacts(context.Context, seaapi.GetOceanDocFacts) (seaapi.OceanDocFacts, error) {
	return s.facts, nil
}
func (s *subscribed) RefreshHouseBillFacts(_ context.Context, c seaapi.RefreshHouseBillFacts) (seaapi.Receipt, error) {
	s.got = append(s.got, "sea "+c.MovementID+" "+c.ShipmentID+" "+c.CommandID)
	return seaapi.Receipt{}, s.refresh
}
func (s *subscribed) ListDocumentsForShipment(context.Context, docapi.ListDocumentsForShipment) ([]docapi.DocumentSummary, error) {
	return s.docs, nil
}
func (s *subscribed) GetDocumentVersion(_ context.Context, q docapi.GetDocumentVersion) (docapi.DocumentVersion, error) {
	return s.version[q.DocumentID], nil
}
func (s *subscribed) RefreshDocumentDraft(_ context.Context, c docapi.RefreshDocumentDraft) (docapi.Receipt, error) {
	s.got = append(s.got, "doc "+c.DocumentID+" "+itoa64(c.ExpectedRevision)+" "+c.Reason)
	return docapi.Receipt{}, nil
}

func itoa64(n int64) string { b, _ := json.Marshal(n); return string(b) }

func fulEvent(id, typ, subject string) eventing.Envelope {
	p, _ := json.Marshal(map[string]string{"subject_id": subject})
	return eventing.Envelope{ID: eventing.EventID(id), Source: fulapi.Source, Type: eventing.EventType(typ), Scope: "T", Payload: p}
}

// 验收标准_阶段8 六 3 (V2.158): PHY follows a changed plan of a house in an OPEN consolidation, not the same plan again;
// SEA follows a plan or new measures, a refresh with nothing new being handled; DOC refreshes the drafts not issued that
// read an older version of the movement's facts.
func TestTheSubscriptionsFollowTheirEvents(t *testing.T) {
	now := func() time.Time { return time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC) }
	s := &subscribed{intent: fulapi.LoadIntent{ShipmentID: "SH-1", ConsolidationID: "C-1", PlanVersion: 3, TransportMode: "SEA"},
		cons:  phyapi.Consolidation{ConsolidationID: "C-1", State: phyapi.StateOpen, Members: []phyapi.Member{{ShipmentID: "SH-1", PlanVersion: 2, MembershipRevision: 7}}},
		ocean: seaapi.OceanMovement{MovementID: "OM-1", State: seaapi.StateOpen, Revision: 4, Houses: []seaapi.House{{ShipmentID: "SH-1"}}}}
	intent, facts := subscribeHouseIntent(s, s, now), subscribeHouseFacts(s, s, s, now)
	if handled, err := intent.handle(context.Background(), fulEvent("E1", fulapi.ShipmentPlanAmended, "SH-1")); !handled || err != nil {
		t.Fatalf("the plan amended: %v %v", handled, err)
	}
	s.cons.Members[0].PlanVersion = 3
	if handled, _ := intent.handle(context.Background(), fulEvent("E2", fulapi.ShipmentPlanConfirmed, "SH-1")); !handled {
		t.Fatal("the same plan: handled, nothing sent")
	}
	if handled, _ := intent.handle(context.Background(), fulEvent("E3", fulapi.ShipmentCreated, "SH-1")); handled {
		t.Fatal("another event is not its own")
	}
	if _, err := facts.handle(context.Background(), fulEvent("E4", fulapi.ShipmentLoadEvidenceRecorded, "SH-1")); err != nil {
		t.Fatal(err)
	}
	s.refresh = seaapi.ErrNothingToRefresh
	if handled, err := facts.handle(context.Background(), fulEvent("E5", fulapi.ShipmentPartChanged, "SH-1")); !handled || err != nil {
		t.Fatalf("nothing to refresh is handled: %v %v", handled, err)
	}
	s.refresh = seaapi.ErrConflict
	if _, err := facts.handle(context.Background(), fulEvent("E6", fulapi.ShipmentPartChanged, "SH-1")); !errors.Is(err, seaapi.ErrConflict) {
		t.Fatalf("a conflict fails: %v", err)
	}
	want := []string{"phy SH-1 sub:phy.house-intent:E1 7", "sea OM-1 SH-1 sub:transport.house-facts:E4", "sea OM-1 SH-1 sub:transport.house-facts:E5",
		"sea OM-1 SH-1 sub:transport.house-facts:E6"}
	if !slices.Equal(s.got, want) {
		t.Fatalf("sent %v, want %v", s.got, want)
	}

	s.got = nil
	s.facts = seaapi.OceanDocFacts{Version: 2, Houses: []seaapi.DocHouse{{ShipmentID: "SH-1"}}}
	s.docs = []docapi.DocumentSummary{{DocumentID: "DOC-1", Kind: docapi.KindHBL, State: docapi.StateApproved, Revision: 3, LatestVersion: 1},
		{DocumentID: "DOC-2", Kind: docapi.KindHBL, State: docapi.StateIssued, Revision: 5, LatestVersion: 1},
		{DocumentID: "DOC-3", Kind: docapi.KindHBL, State: docapi.StateDraft, Revision: 1, LatestVersion: 1}}
	s.version = map[string]docapi.DocumentVersion{}
	for id, v := range map[string]int{"DOC-1": 1, "DOC-2": 1, "DOC-3": 2} {
		var dv docapi.DocumentVersion
		dv.Doc.Source = docapi.SourceRef{MovementID: "OM-1", Version: v}
		s.version[id] = dv
	}
	p, _ := json.Marshal(map[string]string{"subject_id": "OM-1"})
	draft := subscribeDraftRefresh(s, s, s, now)
	if handled, err := draft.handle(context.Background(), eventing.Envelope{ID: "E7", Source: seaapi.Source, Type: seaapi.OceanDocFactsFinalized, Scope: "T",
		Payload: p}); !handled || err != nil {
		t.Fatalf("the facts finalized again: %v %v", handled, err)
	}
	if want := []string{"doc DOC-1 3 movement OM-1's facts finalized again (version 2)"}; !slices.Equal(s.got, want) {
		t.Fatalf("refreshed %v, want %v (not the issued one, not the one on version 2)", s.got, want)
	}
}

// inboxed fakes the platform's inbox.
type inboxed struct{ rows map[string]string }

func (i *inboxed) Done(_ context.Context, tenant, subscriber, event string) (bool, error) {
	return i.rows[tenant+"/"+subscriber+"/"+event] == "DONE", nil
}
func (i *inboxed) Record(_ context.Context, tenant, subscriber, event, _, _ string, failure error, _ time.Time) error {
	i.rows[tenant+"/"+subscriber+"/"+event] = map[bool]string{true: "FAILED", false: "DONE"}[failure != nil]
	return nil
}

// 六 2: a subscriber handles an event once; a failure is recorded and answered (the relay delivers it again); handled
// then, it is not handled again.
func TestASubscriberHandlesAnEventOnce(t *testing.T) {
	calls, fail := 0, errors.New("PHY is down")
	in := &inboxed{rows: map[string]string{}}
	w := &CaseWorker{inbox: in, now: time.Now, logger: slog.New(slog.NewTextHandler(io.Discard, nil)), subscriptions: []subscription{{name: "test.sub",
		handle: func(context.Context, eventing.Envelope) (bool, error) {
			calls++
			if calls == 1 {
				return true, fail
			}
			return true, nil
		}}}}
	e := fulEvent("E1", fulapi.ShipmentPlanAmended, "SH-1")
	if err := w.subscribe(context.Background(), e); !errors.Is(err, fail) || in.rows["T/test.sub/E1"] != "FAILED" {
		t.Fatalf("a failure: %v %v", err, in.rows)
	}
	if err := w.subscribe(context.Background(), e); err != nil || in.rows["T/test.sub/E1"] != "DONE" {
		t.Fatalf("delivered again: %v %v", err, in.rows)
	}
	if err := w.subscribe(context.Background(), e); err != nil || calls != 2 {
		t.Fatalf("handled once: %d calls", calls)
	}
}

var _ = airapi.Source
