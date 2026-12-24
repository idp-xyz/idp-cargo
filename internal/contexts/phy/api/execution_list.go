package api

import (
	"context"
	"time"
)

// ListLoadExecutionSummaries asks for a page of the tenant's load executions, the newest first (V2.185, 验收标准_阶段11_界面.md 十六
// 1): the loading desk's list, narrowed by kind (TENDER, STUFFING, BUILD_UP), state, consolidation, the facility's
// location and the start of the execution id; After is the Next of the page before, Limit 1 to 200 (0: 50).
type ListLoadExecutionSummaries struct {
	TenantID         string
	Kind             string
	State            string
	ConsolidationID  string
	FacilityLocation string
	IDStartsWith     string
	After            string
	Limit            int
}

// LoadExecutionSummary is what an execution's row on the loading desk shows.
type LoadExecutionSummary struct {
	ExecutionID       string
	Kind              string
	State             string
	ConsolidationID   string
	Mode              string
	Facility          Facility
	LoadUnitNo        int   // a stuffing's or build-up's unit; 0 for a tender
	LoadedPacks       int64 // loaded less unloaded
	OnHold            bool  // a hold not released
	OpenDiscrepancies int
	Revision          int64
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// LoadExecutionList is a page of executions; Next is the After of the next page, empty on the last.
type LoadExecutionList struct {
	Items []LoadExecutionSummary
	Next  string
}

// ExecutionListQueries is PHY's list of load executions for people (V2.185), apart from Queries.
type ExecutionListQueries interface {
	ListLoadExecutionSummaries(ctx context.Context, q ListLoadExecutionSummaries) (LoadExecutionList, error)
}
