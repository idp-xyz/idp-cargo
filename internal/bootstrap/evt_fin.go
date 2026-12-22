package bootstrap

import (
	"context"
	"fmt"
	"strings"
	"time"

	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	finapi "go.idp.xyz/idp-cargo/internal/contexts/fin/api"
)

// FIN joined to tracking (V2.164; 验收标准_阶段8_费用余下与后台作业.md 十二; the owner's thirty-ninth decision 5), read from
// FIN's queries at every view and refresh, as the other contexts' facts are:
//
//   - CHARGES_SETTLED (the finance group, a shipment's): every freight job of the shipment not cancelled is CLOSED, at
//     the latest close; reopened, the step is pending again; a shipment without a job has it pending;
//   - COST_DISPUTE (MEDIUM, the finance team's): a creditor invoice DISPUTED with a match to the cost sides of the
//     shipment's jobs (the house's case) or to the cost lines of the consolidation's pools (the consolidation's), one per
//     invoice and dispute; it ends when FIN records the dispute resolved or the invoice cancelled, never by hand.

// EVTSourcesFIN is FIN as EVT's sources read it.
type EVTSourcesFIN interface {
	ListJobsForShipment(ctx context.Context, q finapi.ListJobsForShipment) ([]finapi.FreightJob, error)
	ListDisputedCreditorInvoices(ctx context.Context, q finapi.ListDisputedCreditorInvoices) ([]finapi.CreditorInvoice, error)
}

// WithFIN has EVT's sources read FIN (V2.164).
func (s *EVTSources) WithFIN(fin EVTSourcesFIN) *EVTSources {
	s.fin = fin
	return s
}

const sourceFIN = "FIN"

// settledFacts is a shipment's CHARGES_SETTLED: its jobs not cancelled all closed, at the latest close.
func (s *EVTSources) settledFacts(ctx context.Context, tenant, shipment string) ([]evtapi.Fact, error) {
	if s.fin == nil {
		return nil, nil
	}
	jobs, err := s.fin.ListJobsForShipment(ctx, finapi.ListJobsForShipment{TenantID: tenant, ShipmentID: shipment})
	if err != nil {
		return nil, err
	}
	var at time.Time
	var closed []string
	for _, j := range jobs {
		switch {
		case j.State == finapi.JobCancelled:
			continue
		case j.State != finapi.JobClosed || len(j.Closures) == 0:
			return nil, nil
		}
		if last := j.Closures[len(j.Closures)-1]; last.RecordedAt.After(at) {
			at = last.RecordedAt // the close's business time
		}
		closed = append(closed, j.JobID)
	}
	if len(closed) == 0 {
		return nil, nil
	}
	return []evtapi.Fact{{Code: evtapi.ChargesSettled, Classifier: evtapi.Actual, At: at.UTC(), Source: sourceFIN,
		Reference: "freight jobs " + strings.Join(closed, ", ") + " closed", RecordedAt: at.UTC()}}, nil
}

// disputeTriggers are the cost dispute cases of a shipment's jobs (scope the shipment) or of a consolidation's pools
// (scope the consolidation): one per invoice in dispute and its open dispute.
func (s *EVTSources) disputeTriggers(ctx context.Context, tenant, kind, id string, houses []string) ([]evtapi.Trigger, error) {
	if s.fin == nil {
		return nil, nil
	}
	q := finapi.ListDisputedCreditorInvoices{TenantID: tenant, ShipmentID: id}
	if kind == evtapi.SubjectConsolidation {
		q = finapi.ListDisputedCreditorInvoices{TenantID: tenant, ConsolidationID: id}
	}
	invoices, err := s.fin.ListDisputedCreditorInvoices(ctx, q)
	if err != nil {
		return nil, err
	}
	var out []evtapi.Trigger
	for _, inv := range invoices {
		for _, d := range inv.Disputes {
			if !d.ResolvedAt.IsZero() {
				continue
			}
			t := evtapi.Trigger{Key: fmt.Sprintf("FIN:%s:DISPUTE:%d", inv.InvoiceID, d.DisputeNo), Kind: evtapi.CaseCostDispute,
				Severity: evtapi.SeverityMedium, Role: RoleFinance, SubjectKind: kind, SubjectID: id, Since: d.At.UTC(),
				Where: "GET /v1/fin/creditor-invoices/" + inv.InvoiceID, Active: true,
				Why: fmt.Sprintf("supplier %s's invoice %s (%s) is disputed: %s", inv.CreditorPartyID, inv.SupplierInvoiceNo, inv.InvoiceID, d.Reason)}
			if kind == evtapi.SubjectConsolidation {
				t.ConsolidationID, t.Shipments = id, houses
			}
			out = append(out, t)
		}
	}
	return out, nil
}

// creditorEvents are FIN's events of a creditor invoice that open or end a cost dispute case.
var creditorEvents = []string{finapi.CreditorInvoiceDisputed, finapi.CreditorInvoiceDisputeResolved, finapi.CreditorInvoiceCancelled}

// creditorSubjects are the shipments and consolidations a creditor invoice's matches bear on: its jobs' shipments, its
// pools' consolidations.
func creditorSubjects(ctx context.Context, fin caseWorkerFIN, tenant, invoice string) ([]evtapi.WatchedSubject, error) {
	inv, err := fin.GetCreditorInvoice(ctx, finapi.GetCreditorInvoice{TenantID: tenant, InvoiceID: invoice})
	if err != nil {
		return nil, err
	}
	var out []evtapi.WatchedSubject
	add := func(kind, id string) {
		s := evtapi.WatchedSubject{Kind: kind, ID: id}
		if id != "" && len(id) <= maxSubjectID && !containsSubject(out, s) {
			out = append(out, s)
		}
	}
	seen := map[string]bool{}
	for _, m := range inv.Matches {
		key := m.Target.Kind + "/" + m.Target.ID
		if seen[key] {
			continue
		}
		seen[key] = true
		switch m.Target.Kind {
		case finapi.TargetJobCost:
			j, err := fin.GetFreightJob(ctx, finapi.GetFreightJob{TenantID: tenant, JobID: m.Target.ID})
			if err != nil {
				return nil, err
			}
			add(evtapi.SubjectShipment, j.ShipmentID)
		case finapi.TargetPoolCost:
			p, err := fin.GetConsolCostPool(ctx, finapi.GetConsolCostPool{TenantID: tenant, PoolID: m.Target.ID})
			if err != nil {
				return nil, err
			}
			add(evtapi.SubjectConsolidation, p.ConsolidationID)
		}
	}
	return out, nil
}

func containsSubject(subjects []evtapi.WatchedSubject, s evtapi.WatchedSubject) bool {
	for _, x := range subjects {
		if x == s {
			return true
		}
	}
	return false
}

// caseWorkerFIN is FIN as the worker reads a creditor invoice's subjects.
type caseWorkerFIN interface {
	GetCreditorInvoice(ctx context.Context, q finapi.GetCreditorInvoice) (finapi.CreditorInvoice, error)
	GetFreightJob(ctx context.Context, q finapi.GetFreightJob) (finapi.FreightJob, error)
	GetConsolCostPool(ctx context.Context, q finapi.GetConsolCostPool) (finapi.ConsolCostPool, error)
}
