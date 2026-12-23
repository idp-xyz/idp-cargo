package api

import "time"

// ListOrders asks for a page of the tenant's orders, the newest first (V2.181, 验收标准_阶段11_界面.md 十二 1): narrowed by
// status, customer, legal entity, the start of the order id and when it was recorded (RecordedFrom inclusive,
// RecordedUntil exclusive, each optional); After is the Next of the page before, Limit 1 to 200 (0: 50).
type ListOrders struct {
	TenantID        string
	Status          string
	CustomerPartyID string
	LegalEntityID   string
	IDStartsWith    string
	RecordedFrom    time.Time
	RecordedUntil   time.Time
	After           string
	Limit           int
}

// OrderSummary is what an order's row in a list shows.
type OrderSummary struct {
	OrderID           string
	LegalEntityID     string
	CustomerPartyID   string
	CustomerLegalName string
	QuoteID           string
	Status            string
	RecordedBy        string
	RecordedAt        time.Time
	Revision          int64
}

// OrderList is a page of orders; Next is the After of the next page, empty on the last.
type OrderList struct {
	Items []OrderSummary
	Next  string
}
