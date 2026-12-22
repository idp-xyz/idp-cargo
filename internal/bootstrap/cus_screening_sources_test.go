package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"testing"
	"time"

	eventing "go.idp.xyz/idp-bento-go/eventing"
	comapi "go.idp.xyz/idp-cargo/internal/contexts/com/api"
	cusapi "go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	orgapi "go.idp.xyz/idp-cargo/internal/contexts/org/api"
)

// screeningReads is ORG and COM as the screening sources read them.
type screeningReads struct {
	CUSSourcesORG
	CUSSourcesCOM
	party   orgapi.PartyIdentity
	order   comapi.OrderParties
	parties []orgapi.PartySummary
}

func (r screeningReads) GetPartyIdentity(_ context.Context, q orgapi.GetPartyIdentity) (orgapi.PartyIdentity, error) {
	if q.PartyID != r.party.PartyID {
		return orgapi.PartyIdentity{}, orgapi.ErrNotFound
	}
	return r.party, nil
}

func (r screeningReads) GetOrderParties(_ context.Context, q comapi.GetOrderParties) (comapi.OrderParties, error) {
	if q.OrderID != r.order.OrderID {
		return comapi.OrderParties{}, comapi.ErrNotFound
	}
	return r.order, nil
}

func (r screeningReads) ListParties(_ context.Context, q orgapi.ListParties) (orgapi.PartyList, error) {
	return orgapi.PartyList{Parties: r.parties, Next: "next"}, nil
}

// 二十一 2 (V2.155): a party as ORG has it (its English name an alias, its identifiers); each address an order overrides,
// one subject per slot, with who entered it; the trading parties of a page.
func TestWhatCUSScreens(t *testing.T) {
	r := screeningReads{
		party: orgapi.PartyIdentity{PartyID: "P-1", LegalName: "深圳示例科技有限公司", EnglishName: "Shenzhen Example Technology Co., Ltd.", CountryCode: "CN",
			Identifiers: []orgapi.PartyIdentifier{{Type: "USCC", Value: "91440300MA5XXXXX0X", RecordedBy: "ada", RecordedAt: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)},
				{Type: "EORI", None: true, RecordedBy: "otto", RecordedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}}},
		order: comapi.OrderParties{OrderID: "O-1", CustomerPartyID: "P-0", Parties: []comapi.OrderPartyView{
			{Role: "SHIPPER", PartyID: "P-1", LegalName: "Shenzhen Example", Address: &comapi.FrozenAddress{Source: comapi.FromORG, Address: comapi.Address{Name: "x"}}},
			{Role: "CONSIGNEE", PartyID: "P-2", LegalName: "Hamburg Import GmbH", Identifiers: []comapi.PartyIdentifier{{Value: "DE-1"}},
				Address:  &comapi.FrozenAddress{Source: comapi.FromOrder, OverriddenBy: "otto", Address: comapi.Address{Name: "Hamburg Import c/o Lager 7", CountryCode: "DE"}},
				Delivery: &comapi.FrozenAddress{Source: comapi.FromOrder, OverriddenBy: "otto", Address: comapi.Address{CountryCode: "DE"}}},
		}},
		parties: []orgapi.PartySummary{{PartyID: "P-1", Roles: []orgapi.ApprovedRole{{RoleCode: "SHIPPER"}}}, {PartyID: "P-3", Roles: []orgapi.ApprovedRole{{RoleCode: "CARRIER"}}},
			{PartyID: "P-4", Roles: []orgapi.ApprovedRole{{RoleCode: orgapi.RoleOverseasAgent}}}},
	}
	s := &CUSSources{org: r, com: r}
	ctx := context.Background()
	p, err := s.PartyForScreening(ctx, "T", "P-1")
	if err != nil || p.Kind != cusapi.SubjectParty || p.Name != r.party.LegalName || !slices.Equal(p.Aliases, []string{r.party.EnglishName}) ||
		!slices.Equal(p.Identifiers, []string{"91440300MA5XXXXX0X"}) || p.Country != "CN" || p.Operator != "ada" {
		t.Fatalf("the party: %+v %v", p, err)
	}
	if _, err = s.PartyForScreening(ctx, "T", "P-9"); !errors.Is(err, cusapi.ErrNotFound) {
		t.Fatalf("an unknown party: %v", err)
	}
	a, err := s.OrderAddressesForScreening(ctx, "T", "O-1")
	if err != nil || len(a) != 2 {
		t.Fatalf("the order's overridden addresses: %+v %v", a, err)
	}
	if a[0].ID != "O-1:CONSIGNEE:ADDRESS" || a[0].Kind != cusapi.SubjectOrderAddress || a[0].Operator != "otto" || a[0].Name != "Hamburg Import c/o Lager 7" ||
		!slices.Equal(a[0].Aliases, []string{"Hamburg Import GmbH"}) || !slices.Equal(a[0].Identifiers, []string{"DE-1"}) || a[0].OrderID != "O-1" {
		t.Fatalf("the consignee's address: %+v", a[0])
	}
	if a[1].ID != "O-1:CONSIGNEE:DELIVERY" || a[1].Name != "Hamburg Import GmbH" || len(a[1].Aliases) != 0 {
		t.Fatalf("the delivery address without a name: the party's: %+v", a[1])
	}
	if op, err := s.OrderPartiesForScreening(ctx, "T", "O-1"); err != nil || !slices.Equal(op, []string{"P-0", "P-1", "P-2"}) {
		t.Fatalf("the order's parties: %v %v", op, err)
	}
	ids, next, err := s.TradingParties(ctx, "T", "", 10)
	if err != nil || !slices.Equal(ids, []string{"P-1", "P-4"}) || next != "next" {
		t.Fatalf("the trading parties: %v %q %v", ids, next, err)
	}
}

type screened struct{ got []string }

func (s *screened) ScreenParty(_ context.Context, c cusapi.ScreenParty) (cusapi.ScreeningResult, error) {
	s.got = append(s.got, "party "+c.PartyID+" "+c.CommandID+" "+c.ActorID)
	return cusapi.ScreeningResult{}, nil
}

func (s *screened) ScreenOrder(_ context.Context, c cusapi.ScreenOrder) (cusapi.ScreeningResult, error) {
	s.got = append(s.got, "order "+c.OrderID+" "+c.CommandID)
	return cusapi.ScreeningResult{}, nil
}

func (s *screened) ScreenShipment(_ context.Context, c cusapi.ScreenShipment) (cusapi.ScreeningResult, error) {
	s.got = append(s.got, "shipment "+c.ShipmentID+" "+c.CommandID)
	return cusapi.ScreeningResult{}, nil
}

func (s *screened) RescreenAll(_ context.Context, c cusapi.RescreenAll) (cusapi.ScreeningResult, error) {
	s.got = append(s.got, "all "+c.CommandID)
	return cusapi.ScreeningResult{}, nil
}

// 二十一 3 (V2.155): the worker screens a party on ORG's events of it, an order on COM's party set, all again on a
// list's version made active; nothing on other events.
func TestTheWorkerScreens(t *testing.T) {
	s := &screened{}
	w := &CaseWorker{screens: s, now: time.Now, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	event := func(id, source, typ string, payload any) eventing.Envelope {
		p, _ := json.Marshal(payload)
		return eventing.Envelope{ID: eventing.EventID(id), Source: source, Type: eventing.EventType(typ), Scope: "T", Payload: p}
	}
	for _, e := range []eventing.Envelope{
		event("E1", orgapi.Source, "BusinessPartyActivated.v1", map[string]string{"subject_id": "P-1"}),
		event("E2", orgapi.Source, orgapi.PartyIdentifierRecorded, map[string]string{"subject_id": "P-1"}),
		event("E2b", orgapi.Source, "PartyLegalNameCorrected.v1", map[string]string{"subject_id": "P-2"}),
		event("E2c", orgapi.Source, "PartnerAliasApplied.v1", map[string]string{"subject_id": "MERGE-1"}), // names the merge
		event("E3", orgapi.Source, orgapi.PartyAddressChanged, map[string]string{"subject_id": "P-1"}),    // an address of ORG: not screened
		event("E4", comapi.Source, comapi.OrderPartySet, map[string]string{"subject_id": "O-1"}),
		event("E5", cusapi.Source, cusapi.ScreeningListVersionVerified, map[string]string{"subject_id": "screening-list:CN-UEL"}),
		event("E5b", cusapi.Source, cusapi.ScreeningGateSet, map[string]string{"subject_id": "screening-gate"}), // V2.156
		event("E6", comapi.Source, comapi.OrderPartiesLocked, map[string]string{"subject_id": "O-1"}),
		event("E7", orgapi.Source, "BusinessPartyRegistered.v1", map[string]string{}), // no subject
	} {
		w.screen(context.Background(), e)
	}
	want := []string{"party P-1 screen:E1 " + WorkerActor, "party P-1 screen:E2 " + WorkerActor, "party P-2 screen:E2b " + WorkerActor, "order O-1 screen:E4",
		"all screen:E5", "all screen:E5b"}
	if !slices.Equal(s.got, want) {
		t.Fatalf("screened %v, want %v", s.got, want)
	}
	// V2.156 (the review's M5): after the gate set, the sweeps screen the shipments in flight in their ids' order
	s.got = nil
	var watched []evtapi.WatchedSubject
	for i := range gateSweepBatch + 2 {
		watched = append(watched, evtapi.WatchedSubject{Kind: evtapi.SubjectShipment, ID: fmt.Sprintf("SH-%03d", i)})
	}
	watched = append(watched, evtapi.WatchedSubject{Kind: evtapi.SubjectConsolidation, ID: "C-1"})
	w.sweepGate(context.Background(), "T", watched)
	w.sweepGate(context.Background(), "T", watched)
	w.sweepGate(context.Background(), "T", watched)
	if len(s.got) != gateSweepBatch+2 || s.got[0] != "shipment SH-000 gate-sweep:E5b:SH-000" || s.got[gateSweepBatch+1] != "shipment SH-051 gate-sweep:E5b:SH-051" {
		t.Fatalf("the sweeps after the gate set: %d %v", len(s.got), s.got[:2])
	}
	if _, pending := w.gateSweeps["T"]; pending {
		t.Fatal("the sweep done stays pending")
	}
}
