package api

import (
	"context"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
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

// ListCarrierEvidenceSummaries asks for a page of the carrier's evidence recorded on the tenant's load executions, the
// latest recorded first (V2.187, 验收标准_阶段11_界面.md 十八 1): the carrier reports desk's air list, narrowed by fact,
// consolidation, shipment, the start of the flight or voyage and the China day it was recorded since (YYYY-MM-DD);
// After is the Next of the page before ("execution#evidence"), Limit 1 to 200 (0: 50).
type ListCarrierEvidenceSummaries struct {
	TenantID            string
	Fact                string
	ConsolidationID     string
	ShipmentID          string
	TransportStartsWith string
	RecordedSince       string
	After               string
	Limit               int
}

// CarrierEvidenceSummary is one carrier evidence's row: the execution it is on, what the carrier said and who recorded it.
type CarrierEvidenceSummary struct {
	ExecutionID     string
	EvidenceNo      int
	Kind            string // the execution's: TENDER, STUFFING or BUILD_UP
	ConsolidationID string
	Fact            string
	ShipmentID      string // empty for the whole master
	Pieces          int64
	GrossWeight     kernel.Quantity // zero when the carrier gave none
	Transport       string
	Evidence        Evidence
	RecordedBy      string
	RecordedAt      time.Time
}

// CarrierEvidenceList is a page of carrier evidence; Next is the After of the next page, empty on the last.
type CarrierEvidenceList struct {
	Items []CarrierEvidenceSummary
	Next  string
}

// ExecutionListQueries is PHY's list of load executions for people (V2.185), apart from Queries; and the carrier's
// evidence on them (V2.187).
type ExecutionListQueries interface {
	ListLoadExecutionSummaries(ctx context.Context, q ListLoadExecutionSummaries) (LoadExecutionList, error)
	ListCarrierEvidenceSummaries(ctx context.Context, q ListCarrierEvidenceSummaries) (CarrierEvidenceList, error)
}
