package ful

import (
	"context"
	"fmt"

	"go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	"go.idp.xyz/idp-cargo/internal/contexts/ful/internal/adapters/postgres"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
)

var (
	_ api.ExecutionOperationListQueries = (*Module)(nil)

	operationKinds = map[string]bool{api.OperationAttach: true, api.OperationChangeConsolidation: true, api.OperationBookingChange: true,
		api.OperationShortShip: true, api.OperationReplanOffloaded: true, api.OperationReleaseBooking: true}
	operationStates = map[string]bool{api.OperationRunning: true, api.OperationStopped: true, api.OperationDone: true, api.OperationAbandoned: true}
)

// ListExecutionOperationSummaries answers a page of the tenant's one-step operations, the latest asked first (V2.189);
// the route authorizes "ful:Read".
func (m *Module) ListExecutionOperationSummaries(ctx context.Context, q api.ListExecutionOperationSummaries) (api.ExecutionOperationList, error) {
	switch {
	case q.TenantID == "" || q.Mine && q.ActorID == "":
		return api.ExecutionOperationList{}, api.ErrUnauthenticated
	case q.Limit < 0 || q.Limit > 200:
		return api.ExecutionOperationList{}, fmt.Errorf("%w: a page is 1 to 200 operations", api.ErrRejected)
	case q.Kind != "" && !operationKinds[q.Kind]:
		return api.ExecutionOperationList{}, fmt.Errorf("%w: kind %q is not a one-step operation's", api.ErrRejected, q.Kind)
	case q.State != "" && !operationStates[q.State]:
		return api.ExecutionOperationList{}, fmt.Errorf("%w: state %q is RUNNING, STOPPED, DONE or ABANDONED", api.ErrRejected, q.State)
	case q.Mine && q.RequestedBy != "":
		return api.ExecutionOperationList{}, fmt.Errorf("%w: ask for your own operations or another person's, not both", api.ErrRejected)
	case len(q.RequestedBy) > 128 || len(q.ConsolidationID) > 128 || len(q.BookingID) > 128 || len(q.ShipmentID) > 128 || len(q.After) > 128:
		return api.ExecutionOperationList{}, fmt.Errorf("%w: an id is at most 128 characters", api.ErrRejected)
	}
	limit := q.Limit
	if limit == 0 {
		limit = 50
	}
	f := postgres.OperationFilter{Kind: q.Kind, State: q.State, Open: q.Open, RequestedBy: q.RequestedBy, Consolidation: q.ConsolidationID,
		Booking: q.BookingID, Shipment: q.ShipmentID}
	if q.Mine {
		f.RequestedBy = q.ActorID
	}
	var rows []postgres.OperationSummaryRecord
	err := (bento.TenantTransactor{DB: m.db, Tenant: q.TenantID, Snapshot: true}).WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		rows, err = postgres.OperationStore{DB: m.db}.Summaries(txCtx, q.TenantID, f, q.After, limit+1)
		return err
	})
	if err != nil {
		return api.ExecutionOperationList{}, classify(err)
	}
	out := api.ExecutionOperationList{Items: []api.ExecutionOperationSummary{}}
	for i, r := range rows {
		if i == limit {
			out.Next = rows[limit-1].OperationID
			break
		}
		open := r.State == api.OperationRunning || r.State == api.OperationStopped
		out.Items = append(out.Items, api.ExecutionOperationSummary{OperationID: r.OperationID, Kind: r.Kind, State: r.State, RequestedBy: r.RequestedBy,
			RequestedAt: r.RequestedAt.UTC(), ConsolidationID: r.ConsolidationID, ToConsolidationID: r.ToConsolidationID, BookingID: r.BookingID,
			ToBookingID: r.ToBookingID, Shipments: r.Shipments, Steps: r.Steps, StepsDone: r.StepsDone, StepNo: r.StepNo, StepModule: r.StepModule,
			StepCommand: r.StepCommand, StepSubject: r.StepSubject, StepState: r.StepState, Refusal: r.Refusal, ChangedAt: r.ChangedAt.UTC(),
			Resumable: open && r.HasRequest, Revision: r.Revision})
	}
	return out, nil
}
