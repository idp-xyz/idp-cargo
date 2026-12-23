package api

import (
	"context"
	"time"
)

// ListShipments asks for a page of the tenant's shipments, the newest first (V2.181, 验收标准_阶段11_界面.md 十二 1):
// narrowed by status, customer, legal entity, the start of the shipment id, an order the shipment plans or planned (a
// part released or cancelled still counts), and by its latest plan: the origin and destination UN/LOCODEs as the plan
// keeps them (an IATA airport PVG is CNPVG), and a departure
// window that meets [DepartsFrom, DepartsUntil) (each optional). After is the Next of the page before, Limit 1 to 200
// (0: 50).
type ListShipments struct {
	TenantID        string
	Status          string
	CustomerPartyID string
	LegalEntityID   string
	IDStartsWith    string
	OrderID         string
	Origin          string
	Destination     string
	DepartsFrom     time.Time
	DepartsUntil    time.Time
	After           string
	Limit           int
}

// ShipmentSummary is what a shipment's row in a list shows: its latest plan's mode, route, window and pieces.
type ShipmentSummary struct {
	ShipmentID      string
	CustomerPartyID string
	LegalEntityID   string
	Status          string
	TransportMode   string
	Origin          string
	Destination     string
	DepartureFrom   time.Time
	DepartureUntil  time.Time
	Packs           int64
	PlanVersion     int64
	Confirmed       bool
	CreatedAt       time.Time
	Revision        int64
}

// ShipmentList is a page of shipments; Next is the After of the next page, empty on the last.
type ShipmentList struct {
	Items []ShipmentSummary
	Next  string
}

// ShipmentListQueries is FUL's list of shipments for people (V2.181), apart from Queries, which other contexts use.
type ShipmentListQueries interface {
	ListShipments(ctx context.Context, q ListShipments) (ShipmentList, error)
}
