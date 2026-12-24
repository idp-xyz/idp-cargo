package phy

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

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

var carrierFacts = map[string]bool{api.CarrierAccepted: true, api.CarrierManifested: true, api.CarrierDeparted: true, api.CarrierOffloaded: true,
	api.CarrierArrived: true, api.CarrierLoadedOnBoard: true}

// chinaDay is the start of a YYYY-MM-DD day in China time; empty is no day.
func chinaDay(day string) (time.Time, error) {
	if day == "" {
		return time.Time{}, nil
	}
	t, err := time.ParseInLocation("2006-01-02", day, time.FixedZone("CST", 8*3600))
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: a day is YYYY-MM-DD", api.ErrRejected)
	}
	return t, nil
}

// ListCarrierEvidenceSummaries answers a page of the carrier's evidence on the tenant's load executions, the latest
// recorded first (V2.187); the route authorizes "phy:Read".
func (m *Module) ListCarrierEvidenceSummaries(ctx context.Context, q api.ListCarrierEvidenceSummaries) (api.CarrierEvidenceList, error) {
	switch {
	case q.TenantID == "":
		return api.CarrierEvidenceList{}, api.ErrUnauthenticated
	case q.Limit < 0 || q.Limit > 200:
		return api.CarrierEvidenceList{}, fmt.Errorf("%w: a page is 1 to 200 rows", api.ErrRejected)
	case q.Fact != "" && !carrierFacts[q.Fact]:
		return api.CarrierEvidenceList{}, fmt.Errorf("%w: fact %q is not a carrier's", api.ErrRejected, q.Fact)
	case len(q.ConsolidationID) > 128 || len(q.ShipmentID) > 128 || len(q.After) > 140 || len(q.TransportStartsWith) > 32:
		return api.CarrierEvidenceList{}, fmt.Errorf("%w: an id is at most 128 characters, a flight or voyage 32", api.ErrRejected)
	}
	since, err := chinaDay(q.RecordedSince)
	if err != nil {
		return api.CarrierEvidenceList{}, err
	}
	afterExecution, afterNo := "", 0
	if q.After != "" {
		i := strings.LastIndex(q.After, "#")
		n, nerr := strconv.Atoi(q.After[i+1:])
		if i <= 0 || nerr != nil || n < 1 {
			return api.CarrierEvidenceList{}, fmt.Errorf("%w: after is a page's next, execution#evidence", api.ErrRejected)
		}
		afterExecution, afterNo = q.After[:i], n
	}
	limit := q.Limit
	if limit == 0 {
		limit = 50
	}
	var rows []postgres.CarrierEvidenceRecord
	err = (bento.TenantTransactor{DB: m.db, Tenant: q.TenantID}).WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		rows, err = postgres.ExecutionListing{DB: m.db}.CarrierEvidence(txCtx, q.TenantID, postgres.CarrierEvidenceFilter{Fact: q.Fact, Consolidation: q.ConsolidationID,
			Shipment: q.ShipmentID, TransportPrefix: q.TransportStartsWith, Since: since}, afterExecution, afterNo, limit+1)
		return err
	})
	if err != nil {
		return api.CarrierEvidenceList{}, classify(err)
	}
	out := api.CarrierEvidenceList{Items: []api.CarrierEvidenceSummary{}}
	for i, r := range rows {
		if i == limit {
			out.Next = fmt.Sprintf("%s#%d", rows[limit-1].ExecutionID, rows[limit-1].EvidenceNo)
			break
		}
		row := api.CarrierEvidenceSummary{ExecutionID: r.ExecutionID, EvidenceNo: r.EvidenceNo, Kind: r.Kind, ConsolidationID: r.ConsolidationID, Fact: r.Fact,
			ShipmentID: r.ShipmentID, Pieces: r.Pieces, Transport: r.Transport,
			Evidence: api.Evidence{Source: r.Source, Reference: r.Reference, OccurredAt: r.EvidenceAt.UTC()}, RecordedBy: r.By, RecordedAt: r.RecordedAt.UTC()}
		if r.WeightUnit != "" {
			row.GrossWeight = kernel.Quantity{Unit: kernel.UnitCode(r.WeightUnit), Amount: r.Weight}
		}
		out.Items = append(out.Items, row)
	}
	return out, nil
}
