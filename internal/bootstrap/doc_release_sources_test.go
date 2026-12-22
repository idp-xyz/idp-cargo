package bootstrap

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	eventing "go.idp.xyz/idp-bento-go/eventing"
	comapiorders "go.idp.xyz/idp-cargo/internal/contexts/com/api"
	cusapi "go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	finapi "go.idp.xyz/idp-cargo/internal/contexts/fin/api"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
)

// releaseReads stands in for CUS, FUL and COM.
type releaseReads struct {
	cases    []cusapi.CaseOfShipment
	receipts cusapi.CaseReceipts
	orders   map[string]string // order: its export customs arrangement ("" none recorded)
}

func (r releaseReads) ListCustomsCasesOfShipments(context.Context, cusapi.ListCustomsCasesOfShipments) ([]cusapi.CaseOfShipment, error) {
	return r.cases, nil
}

func (r releaseReads) ListCustomsReceipts(context.Context, cusapi.ListCustomsReceipts) (cusapi.CaseReceipts, error) {
	return r.receipts, nil
}

func (r releaseReads) GetShipmentPlanSnapshotV2(_ context.Context, q fulapi.GetShipmentPlanSnapshot) (fulapi.ShipmentPlanSnapshotV2, error) {
	var parts []fulapi.PlannedPart
	for _, o := range slices.Sorted(func(yield func(string) bool) {
		for k := range r.orders {
			if !yield(k) {
				return
			}
		}
	}) {
		parts = append(parts, fulapi.PlannedPart{OrderID: o})
	}
	return fulapi.ShipmentPlanSnapshotV2{ShipmentID: q.ShipmentID, Parts: parts}, nil
}

func (r releaseReads) GetCustomerOrder(_ context.Context, q comapiorders.GetCustomerOrder) (comapiorders.CustomerOrder, error) {
	o := comapiorders.CustomerOrder{OrderID: q.OrderID}
	if a := r.orders[q.OrderID]; a != "" {
		o.ExportCustoms = &comapiorders.ExportCustoms{Arrangement: a}
	}
	return o, nil
}

// 验收标准_阶段7 二十 2: the customs condition: CUS's release evidence in force passes; a held filing fails; a case not
// released, or no case while an order needs a declaration or none says, is not known (DDD-030); every order saying
// none is needed passes.
func TestTheCustomsConditionOfARelease(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		name  string
		reads releaseReads
		want  string
		basis string
	}{
		{"released", releaseReads{cases: []cusapi.CaseOfShipment{{CaseID: "CC-1"}}, receipts: cusapi.CaseReceipts{ReleaseNow: cusapi.CustomsRelease{Status: cusapi.ReleaseReleased, Version: 2}}},
			docapi.ResultPassed, "release evidence version 2 of case CC-1"},
		{"held", releaseReads{cases: []cusapi.CaseOfShipment{{CaseID: "CC-1"}}, receipts: cusapi.CaseReceipts{Held: true, ReleaseNow: cusapi.CustomsRelease{Status: cusapi.ReleaseRevoked}}},
			docapi.ResultFailed, "holds a filing"},
		{"filed, not released", releaseReads{cases: []cusapi.CaseOfShipment{{CaseID: "CC-1"}}, receipts: cusapi.CaseReceipts{Status: "SUBMITTED"}},
			docapi.ResultUnknown, "has not released it"},
		{"no declaration needed", releaseReads{orders: map[string]string{"O-1": comapiorders.CustomsNone, "O-2": comapiorders.CustomsNone}}, docapi.ResultPassed,
			"need no export declaration"},
		{"one order needs one", releaseReads{orders: map[string]string{"O-1": comapiorders.CustomsNone, "O-2": comapiorders.CustomsByBroker}}, docapi.ResultUnknown,
			"needs an export declaration"},
		{"the orders do not say", releaseReads{orders: map[string]string{"O-1": ""}}, docapi.ResultUnknown, "do not say"},
	} {
		s := DOCReleaseSources{CUS: c.reads, FUL: c.reads, COM: c.reads}
		got, basis, err := s.CustomsRelease(ctx, "T", "SH-1", time.Now())
		if err != nil || got != c.want || !strings.Contains(basis, c.basis) {
			t.Errorf("%s: %s %q %v", c.name, got, basis, err)
		}
	}
}

type reviewed struct{ got []docapi.ReviewCargoReleases }

func (r *reviewed) ReviewCargoReleases(_ context.Context, c docapi.ReviewCargoReleases) (docapi.ReleaseResult, error) {
	r.got = append(r.got, c)
	return docapi.ReleaseResult{}, nil
}

// 二十 7: the worker has DOC review the release cases of a shipment on CUS's events and on DOC's events of its
// documents, and the tenant's on FIN's credit events; nothing else.
func TestTheWorkerReviewsReleases(t *testing.T) {
	r := &reviewed{}
	w := &CaseWorker{releases: r, now: time.Now, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	event := func(id, source, typ string, payload any) eventing.Envelope {
		p, _ := json.Marshal(payload)
		return eventing.Envelope{ID: eventing.EventID(id), Source: source, Type: eventing.EventType(typ), Scope: "T", Payload: p}
	}
	for _, e := range []eventing.Envelope{
		event("E1", cusapi.Source, "CustomsReceiptRecorded.v1", map[string]string{"shipment_id": "SH-1"}),
		event("E2", docapi.Source, docapi.TransportDocumentCancelled, map[string]string{"subject_id": "D-1", "shipment_id": "SH-2"}),
		event("E3", finapi.Source, finapi.CreditHoldPlaced, map[string]string{"debtor_party_id": "C-1"}),
		event("E4", docapi.Source, docapi.CargoReleaseAuthorized, map[string]string{"shipment_id": "SH-3"}), // its own events: no loop
		event("E5", finapi.Source, "DebitNoteIssued.v1", map[string]string{}),
		event("E6", cusapi.Source, "FilingCapabilityRecorded.v1", map[string]string{}),                         // no shipment
		event("E7", cusapi.Source, cusapi.ScreeningDecided, map[string]string{"subject_id": "screening:SC-1"}), // V2.156: the tenant's
	} {
		w.reviewReleases(context.Background(), e)
	}
	w.reviewAfterScreening(context.Background(), "T") // E7 (screening changed): reviewed once at the sweep
	w.reviewAfterScreening(context.Background(), "T")
	var got []string
	for _, c := range r.got {
		got = append(got, c.CommandID+" "+c.ShipmentID+" "+c.ActorID)
	}
	want := []string{"releases:E1 SH-1 " + WorkerActor, "releases:E2 SH-2 " + WorkerActor, "releases:E3  " + WorkerActor,
		"releases-screening:E7  " + WorkerActor}
	if !slices.Equal(got, want) {
		t.Fatalf("reviewed %v, want %v", got, want)
	}
}
