package bootstrap

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	eventing "go.idp.xyz/idp-bento-go/eventing"
	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	finapi "go.idp.xyz/idp-cargo/internal/contexts/fin/api"
)

// trackingFIN is FIN as tracking reads it, stood in: the jobs of SH-1, the invoices in dispute, the invoice CI-1.
type trackingFIN struct {
	jobs     []finapi.FreightJob
	disputed map[string][]finapi.CreditorInvoice // by shipment or consolidation
	asked    []finapi.ListDisputedCreditorInvoices
}

func (f *trackingFIN) ListJobsForShipment(_ context.Context, _ finapi.ListJobsForShipment) ([]finapi.FreightJob, error) {
	return f.jobs, nil
}

func (f *trackingFIN) ListDisputedCreditorInvoices(_ context.Context, q finapi.ListDisputedCreditorInvoices) ([]finapi.CreditorInvoice, error) {
	f.asked = append(f.asked, q)
	return f.disputed[q.ShipmentID+q.ConsolidationID], nil
}

func (f *trackingFIN) GetCreditorInvoice(_ context.Context, _ finapi.GetCreditorInvoice) (finapi.CreditorInvoice, error) {
	return finapi.CreditorInvoice{InvoiceID: "CI-1", Matches: []finapi.CreditorInvoiceMatch{
		{Target: finapi.AccrualRef{Kind: finapi.TargetJobCost, ID: "JOB-1", LineNo: 1}},
		{Target: finapi.AccrualRef{Kind: finapi.TargetJobCost, ID: "JOB-1", LineNo: 2}},
		{Target: finapi.AccrualRef{Kind: finapi.TargetPoolCost, ID: "P-1", LineNo: 1}}}}, nil
}

func (f *trackingFIN) GetFreightJob(_ context.Context, q finapi.GetFreightJob) (finapi.FreightJob, error) {
	return finapi.FreightJob{JobID: q.JobID, ShipmentID: "SH-1"}, nil
}

func (f *trackingFIN) GetConsolCostPool(_ context.Context, q finapi.GetConsolCostPool) (finapi.ConsolCostPool, error) {
	return finapi.ConsolCostPool{PoolID: q.PoolID, ConsolidationID: "C-1"}, nil
}

// 验收标准_阶段8 十二 (V2.164): CHARGES_SETTLED once the shipment's jobs not cancelled are all closed, at the latest close,
// pending again when one is reopened; a cost dispute case per invoice and open dispute, the finance team's, in the scope
// of the shipment or the consolidation; a creditor invoice's events refresh its jobs' shipments and its pools'
// consolidations, a job's close or reopening its shipment.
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

	fin.disputed = map[string][]finapi.CreditorInvoice{"C-1": {{InvoiceID: "CI-1", CreditorPartyID: "trucker", SupplierInvoiceNo: "TR-1",
		Disputes: []finapi.CreditorInvoiceDispute{{DisputeNo: 1, Reason: "old", At: at, ResolvedAt: at.Add(time.Hour)}, {DisputeNo: 2, Reason: "wrong rate", At: at.Add(2 * time.Hour)}}}}}
	triggers, err := s.disputeTriggers(context.Background(), "T", evtapi.SubjectConsolidation, "C-1", []string{"SH-1"})
	if err != nil || len(triggers) != 1 || triggers[0].Key != "FIN:CI-1:DISPUTE:2" || triggers[0].Kind != evtapi.CaseCostDispute ||
		triggers[0].Role != RoleFinance || triggers[0].ConsolidationID != "C-1" || !triggers[0].Active || !strings.Contains(triggers[0].Why, "wrong rate") ||
		fin.asked[0].ConsolidationID != "C-1" {
		t.Fatalf("the consolidation's dispute: %+v %v", triggers, err)
	}
	if triggers, _ = s.disputeTriggers(context.Background(), "T", evtapi.SubjectShipment, "SH-1", nil); len(triggers) != 0 || fin.asked[1].ShipmentID != "SH-1" {
		t.Fatalf("the shipment's: %+v", triggers)
	}

	subjects, err := creditorSubjects(context.Background(), fin, "T", "CI-1")
	if err != nil || len(subjects) != 2 || subjects[0] != (evtapi.WatchedSubject{Kind: evtapi.SubjectShipment, ID: "SH-1"}) ||
		subjects[1] != (evtapi.WatchedSubject{Kind: evtapi.SubjectConsolidation, ID: "C-1"}) {
		t.Fatalf("the invoice's subjects: %+v %v", subjects, err)
	}
	w := &CaseWorker{fin: fin}
	payload, _ := json.Marshal(finapi.EventPayload{SubjectID: "CI-1"})
	got, err := w.subjectsOf(context.Background(), eventing.Envelope{Source: finapi.Source, Type: finapi.CreditorInvoiceDisputed, Scope: "T", Payload: payload})
	if err != nil || len(got) != 2 {
		t.Fatalf("a dispute's subjects: %+v %v", got, err)
	}
	payload, _ = json.Marshal(finapi.EventPayload{SubjectID: "JOB-1", ShipmentID: "SH-1"})
	if got, _ := casesOf(eventing.Envelope{Source: finapi.Source, Type: finapi.FreightJobReopened, Scope: "T", Payload: payload}); len(got) != 1 || got[0].ID != "SH-1" {
		t.Fatalf("a job reopened: %+v", got)
	}
	if got, _ := casesOf(eventing.Envelope{Source: finapi.Source, Type: finapi.ChargeLineRecorded, Scope: "T", Payload: payload}); len(got) != 0 {
		t.Fatalf("a charge line: %+v", got)
	}
}
