package phy

import (
	"context"
	"fmt"

	"go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	"go.idp.xyz/idp-cargo/internal/contexts/phy/internal/adapters/postgres"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

var (
	executionKinds  = map[string]bool{"TENDER": true, "STUFFING": true, "BUILD_UP": true}
	executionStates = map[string]bool{"OPEN": true, "LOADING": true, "ON_HOLD": true, "CLOSED": true, "REWORK": true, "CANCELLED": true}
)

// ListLoadExecutionSummaries answers a page of the tenant's load executions, the newest first (V2.185); the route authorizes
// "phy:Read".
func (m *Module) ListLoadExecutionSummaries(ctx context.Context, q api.ListLoadExecutionSummaries) (api.LoadExecutionList, error) {
	switch {
	case q.TenantID == "":
		return api.LoadExecutionList{}, api.ErrUnauthenticated
	case q.Limit < 0 || q.Limit > 200:
		return api.LoadExecutionList{}, fmt.Errorf("%w: a page is 1 to 200 executions", api.ErrRejected)
	case q.Kind != "" && !executionKinds[q.Kind]:
		return api.LoadExecutionList{}, fmt.Errorf("%w: kind %q is TENDER, STUFFING or BUILD_UP", api.ErrRejected, q.Kind)
	case q.State != "" && !executionStates[q.State]:
		return api.LoadExecutionList{}, fmt.Errorf("%w: state %q is not a load execution's", api.ErrRejected, q.State)
	case len(q.IDStartsWith) > 128 || len(q.After) > 128 || len(q.ConsolidationID) > 128 || len(q.FacilityLocation) > 5:
		return api.LoadExecutionList{}, fmt.Errorf("%w: an id is at most 128 characters, a facility's place 5", api.ErrRejected)
	}
	limit := q.Limit
	if limit == 0 {
		limit = 50
	}
	var rows []postgres.ExecutionSummaryRecord
	err := (bento.TenantTransactor{DB: m.db, Tenant: q.TenantID}).WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		rows, err = postgres.ExecutionListing{DB: m.db}.List(txCtx, q.TenantID, postgres.ExecutionFilter{Kind: q.Kind, State: q.State,
			Consolidation: q.ConsolidationID, Facility: q.FacilityLocation, IDPrefix: q.IDStartsWith}, q.After, limit+1)
		return err
	})
	if err != nil {
		return api.LoadExecutionList{}, classify(err)
	}
	out := api.LoadExecutionList{Items: []api.LoadExecutionSummary{}}
	for i, r := range rows {
		if i == limit {
			out.Next = rows[limit-1].ExecutionID
			break
		}
		out.Items = append(out.Items, api.LoadExecutionSummary{ExecutionID: r.ExecutionID, Kind: r.Kind, State: r.State, ConsolidationID: r.ConsolidationID,
			Mode: r.Mode, Facility: api.Facility{Location: kernel.LocationCode{Scheme: kernel.UNLOCODE, Code: r.FacilityLocation}, Code: r.FacilityCode},
			LoadUnitNo: r.LoadUnitNo, LoadedPacks: r.LoadedPacks, OnHold: r.OnHold, OpenDiscrepancies: r.OpenDiscrepancies, Revision: r.Revision,
			CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC()})
	}
	return out, nil
}
