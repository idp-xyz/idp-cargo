package api

import (
	"context"
	"time"
)

// ListAirMovements asks for a page of the tenant's air movements, the newest first (V2.183, 验收标准_阶段11_界面.md 十四
// 1): narrowed by state, consolidation, legal entity, airline, origin or destination (a UN/LOCODE or an IATA code) and
// the start of the movement id or of the MAWB number; After is the Next of the page before, Limit 1 to 200 (0: 50).
type ListAirMovements struct {
	TenantID        string
	State           string
	ConsolidationID string
	LegalEntityID   string
	AirlinePartyID  string
	Origin          string
	Destination     string
	IDStartsWith    string
	MAWBStartsWith  string
	After           string
	Limit           int
}

// AirMovementSummary is what a movement's row in a list shows: its first flight is the MAWB booking's latest.
type AirMovementSummary struct {
	MovementID        string
	State             string
	ConsolidationID   string
	LegalEntityID     string
	AirlinePartyID    string
	AirlineDesignator string
	MAWB              string
	MAWBStatus        string
	Origin            Airport
	Destination       Airport
	BookingID         string
	Flight            string
	FlightETD         *time.Time
	LiveHouses        int
	DocFactsVersion   int
	Revision          int64
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// AirMovementList is a page of movements; Next is the After of the next page, empty on the last.
type AirMovementList struct {
	Items []AirMovementSummary
	Next  string
}

// MovementListQueries is AIR's list of movements for people (V2.183), apart from Queries, which other contexts use.
type MovementListQueries interface {
	ListAirMovements(ctx context.Context, q ListAirMovements) (AirMovementList, error)
}
