package api

import (
	"context"
	"time"
)

// ListExceptionCaseSummaries asks for a page of the tenant's exception cases, the latest opened first (V2.188,
// 验收标准_阶段11_界面.md 十九 1): the exceptions desk's list, narrowed by kind, status (PENDING, IN_PROGRESS, RESOLVED,
// CANCELLED; Open keeps PENDING and IN_PROGRESS), severity, role, holder (Assignee: a person's id; Mine: the asking
// person; not both), overdue (an open case past its handling limit), consolidation and shipment; After is the Next of the
// page before, Limit 1 to 200 (0: 50).
type ListExceptionCaseSummaries struct {
	TenantID        string
	ActorID         string
	Kind            string
	Status          string
	Open            bool
	Severity        string
	Role            string
	Assignee        string
	Mine            bool
	Overdue         bool
	ConsolidationID string
	ShipmentID      string
	After           string
	Limit           int
}

// ExceptionCaseSummary is a case's row on the desk: its status, holder and severity as its events give them (as
// ExceptionCase does), its handling limit and whether an open case is past it.
type ExceptionCaseSummary struct {
	CaseID          string
	Kind            string
	Severity        string
	Status          string
	SubjectKind     string
	SubjectID       string
	ConsolidationID string
	Role            string
	Assignee        string
	OpenedAt        time.Time
	DueAt           *time.Time
	Overdue         bool
	Why             string
	Where           string
	Occurrence      int
	Revision        int64
}

// ExceptionCaseList is a page of cases; Next is the After of the next page, empty on the last.
type ExceptionCaseList struct {
	Items []ExceptionCaseSummary
	Next  string
}

// CaseListQueries is EVT's list of exception cases for people (V2.188), apart from CaseQueries; the route authorizes
// "evt:Read".
type CaseListQueries interface {
	ListExceptionCaseSummaries(ctx context.Context, q ListExceptionCaseSummaries) (ExceptionCaseList, error)
}
