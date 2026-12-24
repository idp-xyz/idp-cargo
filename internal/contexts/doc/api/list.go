package api

import (
	"context"
	"time"
)

// ListDocumentSummaries asks for a page of the tenant's transport documents, the newest first (V2.186,
// 验收标准_阶段11_界面.md 十七 1): the documents desk's list, narrowed by kind, state, consolidation, shipment, the issuing
// legal entity and the start of the number; After is the Next of the page before, Limit 1 to 200 (0: 50).
type ListDocumentSummaries struct {
	TenantID         string
	Kind             string
	State            string
	ConsolidationID  string
	ShipmentID       string
	LegalEntityID    string
	NumberStartsWith string
	After            string
	Limit            int
}

// DocumentRow is a document's row on the desk: its latest version's status, as DOC's Document.Status gives it (DRAFT,
// APPROVED, ISSUED, SUPERSEDED never, CANCELLED for an issued version of a cancelled document, DISCARDED), tells an
// amendment awaiting its approval from one approved.
type DocumentRow struct {
	DocumentID      string
	Kind            string
	State           string
	Number          string
	MovementID      string
	ConsolidationID string
	ShipmentID      string // empty for a MAWB
	LegalEntityID   string
	CurrentVersion  int // the valid issued version; 0 before the first issue and once cancelled
	LatestVersion   int
	LatestStatus    string
	Revision        int64
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// DocumentList is a page of documents; Next is the After of the next page, empty on the last.
type DocumentList struct {
	Items []DocumentRow
	Next  string
}

// ListIssuanceAuthorities asks for a page of the tenant's issuance authorities, the latest recorded first (V2.186, 十七
// 2), narrowed by legal entity, kind and issue place; InForce keeps those valid now and not withdrawn.
type ListIssuanceAuthorities struct {
	TenantID      string
	LegalEntityID string
	Kind          string
	IssuePlace    string
	InForce       bool
	After         string
	Limit         int
}

// IssuanceAuthorityList is a page of authorities; Next is the After of the next page, empty on the last.
type IssuanceAuthorityList struct {
	Items []IssuanceAuthority
	Next  string
}

// ListQueries are DOC's lists for people (V2.186), apart from Queries; the routes authorize "doc:Read".
type ListQueries interface {
	ListDocumentSummaries(ctx context.Context, q ListDocumentSummaries) (DocumentList, error)
	ListIssuanceAuthorities(ctx context.Context, q ListIssuanceAuthorities) (IssuanceAuthorityList, error)
}
