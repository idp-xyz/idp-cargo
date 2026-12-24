package api

import (
	"context"
	"time"
)

// ListCargoLots asks for a page of the tenant's cargo lots, the newest first (V2.184, 验收标准_阶段11_界面.md 十五 1): the
// receiving desk's list, narrowed by state, mode, shipment, the consolidation the shipment is a live member of, the
// facility's location and the start of the lot id; After is the Next of the page before, Limit 1 to 200 (0: 50).
type ListCargoLots struct {
	TenantID         string
	State            string
	Mode             string
	ShipmentID       string
	ConsolidationID  string
	FacilityLocation string // the facility's UN/LOCODE (V2.184's review, L5)
	IDStartsWith     string
	After            string
	Limit            int
}

// CargoLotSummary is what a lot's row on the receiving desk shows.
type CargoLotSummary struct {
	LotID             string
	ShipmentID        string
	ConsolidationID   string // the shipment's live membership, empty when none
	Facility          Facility
	Mode              string
	State             string
	ExpectedPacks     int64
	ReceivedPacks     int64
	Screening         string // the latest outcome; empty when none was recorded
	OpenDiscrepancies int
	Revision          int64
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// CargoLotList is a page of lots; Next is the After of the next page, empty on the last.
type CargoLotList struct {
	Items []CargoLotSummary
	Next  string
}

// LotListQueries is PHY's list of lots for people (V2.184), apart from Queries, which other contexts use.
type LotListQueries interface {
	ListCargoLots(ctx context.Context, q ListCargoLots) (CargoLotList, error)
}
