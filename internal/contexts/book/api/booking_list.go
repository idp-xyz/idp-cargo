package api

import (
	"context"
	"time"
)

// ListCarrierBookings asks for a page of the tenant's bookings, the newest first (V2.182, 验收标准_阶段11_界面.md 十三 1):
// narrowed by status, kind, carrier, legal entity, consolidation and the start of the booking id; After is the Next of
// the page before, Limit 1 to 200 (0: 50).
type ListCarrierBookings struct {
	TenantID        string
	Status          string
	Kind            string
	Mode            string // AIR (AIR_CONSOL) or SEA (the two sea kinds): the menu's 空运订舱 and 海运订舱 (V2.182's review, L6)
	CarrierPartyID  string
	LegalEntityID   string
	ConsolidationID string
	IDStartsWith    string
	After           string
	Limit           int
}

// CarrierBookingSummary is what a booking's row in a list shows.
type CarrierBookingSummary struct {
	BookingID       string
	Kind            string
	Status          string
	LegalEntityID   string
	CarrierPartyID  string
	ConsolidationID string
	MAWBNumber      string
	Revision        int64
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// CarrierBookingList is a page of bookings; Next is the After of the next page, empty on the last.
type CarrierBookingList struct {
	Items []CarrierBookingSummary
	Next  string
}

// BookingListQueries is BOOK's list of bookings for people (V2.182), apart from Queries, which other contexts use.
type BookingListQueries interface {
	ListCarrierBookings(ctx context.Context, q ListCarrierBookings) (CarrierBookingList, error)
}
