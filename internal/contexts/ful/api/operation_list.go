package api

import (
	"context"
	"time"
)

// ListExecutionOperationSummaries asks for a page of the tenant's one-step operations, the latest asked first (V2.189;
// 验收标准_阶段11_界面.md 二十 3): of a Kind, a State or the ones not finished (Open: RUNNING and STOPPED), asked by a person
// (RequestedBy, or Mine for the reader's own, not both), acting on a consolidation (either side of a change), a booking
// (the one acted on or a split's target) or a shipment. After is the Next of the page before, Limit 1 to 200 (0: 50).
type ListExecutionOperationSummaries struct {
	TenantID        string
	ActorID         string
	Kind            string
	State           string
	Open            bool
	Mine            bool
	RequestedBy     string
	ConsolidationID string
	BookingID       string
	ShipmentID      string
	After           string
	Limit           int
}

// ExecutionOperationSummary is an operation's row: what it acts on, how many of its steps are done and, unless it is
// done, the step it waits at with the module's refusal. Resumable: it is not finished and keeps its request, so that
// whoever asked for it may go on with it from any device; one recorded before V2.189 keeps none.
type ExecutionOperationSummary struct {
	OperationID       string
	Kind              string
	State             string
	RequestedBy       string
	RequestedAt       time.Time
	ConsolidationID   string
	ToConsolidationID string
	BookingID         string
	ToBookingID       string
	Shipments         []string
	Steps             int
	StepsDone         int
	StepNo            int
	StepModule        string
	StepCommand       string
	StepSubject       string
	StepState         string
	Refusal           string
	ChangedAt         time.Time
	Resumable         bool
	Revision          int64
}

// ExecutionOperationList is a page of operations; Next is the After of the next page, empty on the last.
type ExecutionOperationList struct {
	Items []ExecutionOperationSummary
	Next  string
}

// ExecutionOperationListQueries is FUL's list of one-step operations for people (V2.189).
type ExecutionOperationListQueries interface {
	ListExecutionOperationSummaries(context.Context, ListExecutionOperationSummaries) (ExecutionOperationList, error)
}
