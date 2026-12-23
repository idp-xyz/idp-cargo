package api

import (
	"context"
	"time"
)

// ListQuotes asks for a page of the tenant's quotes, the newest first (V2.181, 验收标准_阶段11_界面.md 十二 1): narrowed by
// status, customer, legal entity and the start of the quote id; After is the Next of the page before, Limit 1 to 200
// (0: 50).
type ListQuotes struct {
	TenantID        string
	Status          string
	CustomerPartyID string
	LegalEntityID   string
	IDStartsWith    string
	After           string
	Limit           int
}

// QuoteSummary is what a quote's row in a list shows.
type QuoteSummary struct {
	QuoteID         string
	LegalEntityID   string
	CustomerPartyID string
	Currency        string
	Status          string
	ValidFrom       time.Time
	ValidUntil      time.Time
	Author          string
	CreatedAt       time.Time
	Revision        int64
}

// QuoteList is a page of quotes; Next is the After of the next page, empty on the last.
type QuoteList struct {
	Items []QuoteSummary
	Next  string
}

// QuoteListQueries is RATE's list of quotes for people (V2.181).
type QuoteListQueries interface {
	ListQuotes(ctx context.Context, q ListQuotes) (QuoteList, error)
}
