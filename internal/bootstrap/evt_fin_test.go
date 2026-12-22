package bootstrap

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	eventing "go.idp.xyz/idp-bento-go/eventing"
	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	finapi "go.idp.xyz/idp-cargo/internal/contexts/fin/api"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
)

// trackingFIN is FIN as tracking reads it, stood in: the jobs of SH-1, the invoices in dispute by subject.
type trackingFIN struct {
	jobs     []finapi.FreightJob
	disputed []finapi.DisputedInvoice
	asked    []finapi.ListDisputedCreditorInvoices
}

func (f *trackingFIN) ListJobsForShipment(_ context.Context, _ finapi.ListJobsForShipment) ([]finapi.FreightJob, error) {
	return f.jobs, nil
}

func (f *trackingFIN) ListDisputedCreditorInvoices(_ context.Context, q finapi.ListDisputedCreditorInvoices) ([]finapi.DisputedInvoice, error) {
	f.asked = append(f.asked, q)
	var out []finapi.DisputedInvoice
	for _, d := range f.disputed {
		if slices.Contains(d.Shipments, q.ShipmentID) || slices.Contains(d.Consolidations, q.ConsolidationID) {
			out = append(out, d)
		}
	}
	return out, nil
}

func (f *trackingFIN) GetCreditorInvoiceScopes(_ context.Context, q finapi.GetCreditorInvoiceScopes) (finapi.DisputedInvoice, error) {
	for _, d := range f.disputed {
		if d.InvoiceID == q.InvoiceID {
			return d, nil
		}
	}
	return finapi.DisputedInvoice{}, finapi.ErrNotFound
}

// casesEVT is EVT as the refresh uses it, stood in: a shipment without a template, the reconciles asked for.
type casesEVT struct {
	reconciled []evtapi.ReconcileCases
}

func (e *casesEVT) GetShipmentMilestones(context.Context, evtapi.GetShipmentMilestones) (evtapi.MilestoneView, error) {
	return evtapi.MilestoneView{}, evtapi.ErrRejected // no template for its mode (ROAD)
}
func (e *casesEVT) GetConsolidationMilestones(context.Context, evtapi.GetConsolidationMilestones) (evtapi.MilestoneView, error) {
	return evtapi.MilestoneView{}, evtapi.ErrRejected
}
func (e *casesEVT) ReconcileCases(_ context.Context, q evtapi.ReconcileCases) (evtapi.Reconciled, error) {
	e.reconciled = append(e.reconciled, q)
	return evtapi.Reconciled{}, nil
}
func (e *casesEVT) GetEvtSettings(context.Context, evtapi.GetEvtSettings) (evtapi.EvtSettings, error) {
	return evtapi.EvtSettings{}, nil
}

// 验收标准_阶段8 十二 and 十二之二 (V2.164): CHARGES_SETTLED once the shipment's jobs not cancelled are all closed, at the
// latest close, pending again when one is reopened; a cost dispute case per invoice and open dispute, the finance
// team's, on the first consolidation of the invoice's pools (else the first shipment of its jobs) alone, naming all its
// shipments, its text pointing to FIN; a cancelled subject's other cases closed, its disputes left to FIN; a shipment
// without a timeline template still has its disputes; a creditor invoice's events refresh the dispute's scope, a job's
// close or reopening its shipment.
func TestFINJoinsTracking(t *testing.T) {
	at := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	fin := &trackingFIN{jobs: []finapi.FreightJob{
		{JobID: "JOB-1", State: finapi.JobClosed, Closures: []finapi.JobClosure{{No: 1, Kind: "CLOSE", RecordedAt: at}}},
		{JobID: "JOB-2", State: finapi.JobCancelled},
		{JobID: "JOB-3", State: finapi.JobClosed, Closures: []finapi.JobClosure{{No: 1, Kind: "CLOSE", RecordedAt: at.Add(time.Hour)}}},
	}}
	s := (&EVTSources{}).WithFIN(fin)
	facts, err := s.settledFacts(context.Background(), "T", "SH-1")
	if err != nil || len(facts) != 1 || facts[0].Code != evtapi.ChargesSettled || !facts[0].At.Equal(at.Add(time.Hour)) || facts[0].Source != "FIN" ||
		!strings.Contains(facts[0].Reference, "JOB-1, JOB-3") {
		t.Fatalf("settled: %+v %v", facts, err)
	}
	fin.jobs[2].State = finapi.JobOpen
	if facts, err = s.settledFacts(context.Background(), "T", "SH-1"); err != nil || len(facts) != 0 {
		t.Fatalf("a job reopened: %+v %v", facts, err)
	}
	fin.jobs = nil
	if facts, _ = s.settledFacts(context.Background(), "T", "SH-1"); len(facts) != 0 {
		t.Fatalf("no job: %+v", facts)
	}

	// CI-1 is matched to C-2's and C-1's pools and to SH-2's job: its case is C-1's, naming SH-2 and C-1's houses
	fin.disputed = []finapi.DisputedInvoice{{InvoiceID: "CI-1", OpenDisputes: []finapi.OpenDispute{{DisputeNo: 2, At: at.Add(2 * time.Hour)}},
		Shipments: []string{"SH-2"}, Consolidations: []string{"C-1", "C-2"}}}
	triggers, err := s.disputeTriggers(context.Background(), "T", evtapi.SubjectConsolidation, "C-1", []string{"SH-1"})
	if err != nil || len(triggers) != 1 || triggers[0].Key != "FIN:CI-1:DISPUTE:2" || triggers[0].Kind != evtapi.CaseCostDispute ||
		triggers[0].Role != RoleFinance || triggers[0].ConsolidationID != "C-1" || !slices.Equal(triggers[0].Shipments, []string{"SH-2", "SH-1"}) ||
		strings.Contains(triggers[0].Why, "trucker") || !strings.Contains(triggers[0].Why, "see FIN") {
		t.Fatalf("the consolidation's dispute: %+v %v", triggers, err)
	}
	for _, other := range []evtapi.WatchedSubject{{Kind: evtapi.SubjectConsolidation, ID: "C-2"}, {Kind: evtapi.SubjectShipment, ID: "SH-2"}} {
		if got, _ := s.disputeTriggers(context.Background(), "T", other.Kind, other.ID, nil); len(got) != 0 {
			t.Fatalf("%v holds the case too: %+v", other, got)
		}
	}
	subjects, err := creditorSubjects(context.Background(), fin, "T", "CI-1")
	if err != nil || len(subjects) != 1 || subjects[0] != (evtapi.WatchedSubject{Kind: evtapi.SubjectConsolidation, ID: "C-1"}) {
		t.Fatalf("the invoice's scope: %+v %v", subjects, err)
	}
	w := &CaseWorker{fin: fin}
	payload, _ := json.Marshal(finapi.EventPayload{SubjectID: "CI-1"})
	if got, err := w.subjectsOf(context.Background(), eventing.Envelope{Source: finapi.Source, Type: finapi.CreditorInvoiceDisputed, Scope: "T",
		Payload: payload}); err != nil || len(got) != 1 || got[0].ID != "C-1" {
		t.Fatalf("a dispute's subjects: %+v %v", got, err)
	}
	payload, _ = json.Marshal(finapi.EventPayload{SubjectID: "JOB-1", ShipmentID: "SH-1"})
	if got, _ := casesOf(eventing.Envelope{Source: finapi.Source, Type: finapi.FreightJobReopened, Scope: "T", Payload: payload}); len(got) != 1 || got[0].ID != "SH-1" {
		t.Fatalf("a job reopened: %+v", got)
	}

	// SH-2 alone (its pools' consolidations gone): a ROAD shipment without a template; then cancelled
	fin.disputed[0].Consolidations = nil
	evt := &casesEVT{}
	x := &ExceptionCases{sources: s, evt: evt, now: time.Now}
	ctx := identity.WithPrincipal(context.Background(), identity.Principal{TenantID: "T", ActorID: "worker", Permissions: []string{"evt:" + evtapi.ActionRefreshCases}})
	if _, err = x.refreshHouse(ctx, "T", "worker", "SH-2", at, nil, evtSettings{}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if len(evt.reconciled) != 1 || !slices.Equal(evt.reconciled[0].Kinds, []string{evtapi.CaseCostDispute}) || len(evt.reconciled[0].Triggers) != 1 {
		t.Fatalf("a shipment without a template, its disputes: %+v", evt.reconciled)
	}
	evt.reconciled = nil
	if err = x.CloseCancelled(ctx, "T", "worker", evtapi.WatchedSubject{Kind: evtapi.SubjectShipment, ID: "SH-2"}, at); err != nil {
		t.Fatal(err)
	}
	if len(evt.reconciled) != 2 || evt.reconciled[0].CloseReason == "" || slices.Contains(evt.reconciled[0].Kinds, evtapi.CaseCostDispute) ||
		len(evt.reconciled[0].Kinds) == 0 || !slices.Equal(evt.reconciled[1].Kinds, []string{evtapi.CaseCostDispute}) || len(evt.reconciled[1].Triggers) != 1 {
		t.Fatalf("a cancelled shipment: the others closed, the dispute left to FIN: %+v", evt.reconciled)
	}
}
