package bootstrap

import (
	"context"
	"fmt"
	"slices"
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
//   - COST_DISPUTE (MEDIUM, the finance team's): a creditor invoice DISPUTED, one case per invoice and dispute, on the
//     first consolidation of its pools, else the first shipment of its jobs, naming all its shipments (十二之二 1); it
//     ends when FIN records the dispute resolved or the invoice cancelled, never by hand nor by its subject cancelled
//     (十二之二 2), a shipment without a timeline template included (十二之二 3).

// EVTSourcesFIN is FIN as EVT's sources read it.
type EVTSourcesFIN interface {
	ListJobsForShipment(ctx context.Context, q finapi.ListJobsForShipment) ([]finapi.FreightJob, error)
	ListDisputedCreditorInvoices(ctx context.Context, q finapi.ListDisputedCreditorInvoices) ([]finapi.DisputedInvoice, error)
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

// disputeScope is where an invoice's dispute case is (十二之二 1): the first of the consolidations of its pools, else the
// first of the shipments of its jobs.
func disputeScope(inv finapi.DisputedInvoice) evtapi.WatchedSubject {
	if len(inv.Consolidations) > 0 {
		return evtapi.WatchedSubject{Kind: evtapi.SubjectConsolidation, ID: slices.Min(inv.Consolidations)}
	}
	if len(inv.Shipments) > 0 {
		return evtapi.WatchedSubject{Kind: evtapi.SubjectShipment, ID: slices.Min(inv.Shipments)}
	}
	return evtapi.WatchedSubject{}
}

// disputeTriggers are the cost dispute cases whose scope is the subject (a shipment or a consolidation): one per invoice
// in dispute with a match to it and per open dispute, the finance team's, naming every shipment of the invoice; its
// text points to FIN, which alone tells the supplier and the reason (十二之二 4).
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
		if disputeScope(inv) != (evtapi.WatchedSubject{Kind: kind, ID: id}) {
			continue // the case is the other subject's
		}
		shipments := slices.Clone(inv.Shipments)
		for _, h := range houses {
			if !slices.Contains(shipments, h) {
				shipments = append(shipments, h)
			}
		}
		for _, d := range inv.OpenDisputes {
			t := evtapi.Trigger{Key: fmt.Sprintf("FIN:%s:DISPUTE:%d", inv.InvoiceID, d.DisputeNo), Kind: evtapi.CaseCostDispute,
				Severity: evtapi.SeverityMedium, Role: RoleFinance, SubjectKind: kind, SubjectID: id, Since: d.At.UTC(), Shipments: shipments,
				Where: "GET /v1/fin/creditor-invoices/" + inv.InvoiceID, Active: true,
				Why: fmt.Sprintf("creditor invoice %s is in dispute (dispute %d): see FIN for the supplier and the reason", inv.InvoiceID, d.DisputeNo)}
			if kind == evtapi.SubjectConsolidation {
				t.ConsolidationID = id
			}
			out = append(out, t)
		}
	}
	return out, nil
}

// disputesOnly reconciles a subject's cost dispute cases alone (十二之二 2, 3): a cancelled subject's, and a shipment's
// without a timeline template; its other cases are left as they are.
func (x *ExceptionCases) disputesOnly(ctx context.Context, tenant, actor string, s evtapi.WatchedSubject, houses []string, at time.Time) (evtapi.Reconciled, error) {
	triggers, err := x.sources.disputeTriggers(ctx, tenant, s.Kind, s.ID, houses)
	if err != nil {
		return evtapi.Reconciled{}, err
	}
	return x.evt.ReconcileCases(ctx, evtapi.ReconcileCases{TenantID: tenant, ActorID: actor, ScopeKind: s.Kind, ScopeID: s.ID, Triggers: triggers,
		OccurredAt: at, Kinds: []string{evtapi.CaseCostDispute}})
}

// creditorEvents are FIN's events of a creditor invoice that open or end a cost dispute case.
var creditorEvents = []string{finapi.CreditorInvoiceDisputed, finapi.CreditorInvoiceDisputeResolved, finapi.CreditorInvoiceCancelled}

// creditorSubjects is where a creditor invoice's dispute case is, the scope its matches bear on (十二之二 1).
func creditorSubjects(ctx context.Context, fin caseWorkerFIN, tenant, invoice string) ([]evtapi.WatchedSubject, error) {
	inv, err := fin.GetCreditorInvoiceScopes(ctx, finapi.GetCreditorInvoiceScopes{TenantID: tenant, InvoiceID: invoice})
	if err != nil {
		return nil, err
	}
	if s := disputeScope(inv); s.ID != "" && len(s.ID) <= maxSubjectID {
		return []evtapi.WatchedSubject{s}, nil
	}
	return nil, nil
}

// caseWorkerFIN is FIN as the worker reads a creditor invoice's scope.
type caseWorkerFIN interface {
	GetCreditorInvoiceScopes(ctx context.Context, q finapi.GetCreditorInvoiceScopes) (finapi.DisputedInvoice, error)
}
