package evt

import (
	"context"
	"fmt"

	"go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	"go.idp.xyz/idp-cargo/internal/contexts/evt/internal/adapters/postgres"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
)

var (
	caseKinds = map[string]bool{api.CaseOffload: true, api.CaseCapacityChange: true, api.CaseEvidenceConflict: true, api.CaseDeadline: true, api.CaseOverdue: true,
		api.CaseBookingUnanswered: true, api.CaseCustomsHold: true, api.CaseDeclarationRejected: true, api.CaseManifestReturned: true, api.CaseManifestDeadline: true,
		api.CaseCostDispute: true}
	caseStatuses   = map[string]bool{api.CasePending: true, api.CaseInProgress: true, api.CaseResolved: true, api.CaseCancelled: true}
	caseSeverities = map[string]bool{api.SeverityLow: true, api.SeverityMedium: true, api.SeverityHigh: true}
)

// ListExceptionCaseSummaries answers a page of the tenant's exception cases, the latest opened first (V2.188); the route
// authorizes "evt:Read". Overdue is read at EVT's clock.
func (m *Module) ListExceptionCaseSummaries(ctx context.Context, q api.ListExceptionCaseSummaries) (api.ExceptionCaseList, error) {
	switch {
	case q.TenantID == "":
		return api.ExceptionCaseList{}, api.ErrUnauthenticated
	case q.Limit < 0 || q.Limit > 200:
		return api.ExceptionCaseList{}, fmt.Errorf("%w: a page is 1 to 200 cases", api.ErrRejected)
	case q.Kind != "" && !caseKinds[q.Kind]:
		return api.ExceptionCaseList{}, fmt.Errorf("%w: kind %q is not a case's", api.ErrRejected, q.Kind)
	case q.Status != "" && !caseStatuses[q.Status]:
		return api.ExceptionCaseList{}, fmt.Errorf("%w: status %q is not a case's", api.ErrRejected, q.Status)
	case q.Severity != "" && !caseSeverities[q.Severity]:
		return api.ExceptionCaseList{}, fmt.Errorf("%w: severity %q is LOW, MEDIUM or HIGH", api.ErrRejected, q.Severity)
	case q.Mine && q.ActorID == "":
		return api.ExceptionCaseList{}, api.ErrUnauthenticated
	case q.Mine && q.Assignee != "":
		return api.ExceptionCaseList{}, fmt.Errorf("%w: ask for your own cases or another person's, not both", api.ErrRejected)
	case len(q.Role) > 64 || len(q.Assignee) > 128 || len(q.ConsolidationID) > 128 || len(q.ShipmentID) > 128 || len(q.After) > 128:
		return api.ExceptionCaseList{}, fmt.Errorf("%w: a role is at most 64 characters, an id 128", api.ErrRejected)
	}
	limit := q.Limit
	if limit == 0 {
		limit = 50
	}
	f := postgres.CaseFilter{Kind: q.Kind, Status: q.Status, Severity: q.Severity, Role: q.Role, Assignee: q.Assignee, Consolidation: q.ConsolidationID, Shipment: q.ShipmentID,
		Open: q.Open, Overdue: q.Overdue}
	if q.Mine {
		f.Assignee = q.ActorID
	}
	var rows []postgres.CaseRowRecord
	err := (bento.TenantTransactor{DB: m.db, Tenant: q.TenantID, Snapshot: true}).WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		rows, err = postgres.CaseStore{DB: m.db}.CaseSummaries(txCtx, q.TenantID, f, m.clock.Now(), q.After, limit+1)
		return err
	})
	if err != nil {
		return api.ExceptionCaseList{}, wrap(err)
	}
	out := api.ExceptionCaseList{Items: []api.ExceptionCaseSummary{}}
	for i, r := range rows {
		if i == limit {
			out.Next = rows[limit-1].CaseID
			break
		}
		row := api.ExceptionCaseSummary{CaseID: r.CaseID, Kind: r.Kind, Severity: r.Severity, Status: r.Status, SubjectKind: r.SubjectKind, SubjectID: r.SubjectID,
			ConsolidationID: r.ConsolidationID, Role: r.Role, Assignee: r.Assignee, OpenedAt: r.OpenedAt.UTC(), Overdue: r.Overdue, Why: r.Why, Where: r.Where,
			Occurrence: r.Occurrence, Revision: r.Revision}
		if r.DueAt != nil {
			due := r.DueAt.UTC()
			row.DueAt = &due
		}
		out.Items = append(out.Items, row)
	}
	return out, nil
}
