package api

import (
	"context"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// ListOceanMovements asks for a page of the tenant's ocean movements, the newest first (V2.183, 验收标准_阶段11_界面.md
// 十四 1): narrowed by state, kind, consolidation, legal entity, carrier, origin, destination and the start of the
// movement id or of the current master bill's number; After is the Next of the page before, Limit 1 to 200 (0: 50).
type ListOceanMovements struct {
	TenantID         string
	State            string
	Kind             string
	ConsolidationID  string
	LegalEntityID    string
	CarrierPartyID   string
	Origin           string
	Destination      string
	IDStartsWith     string
	MasterStartsWith string
	After            string
	Limit            int
}

// OceanMovementSummary is what a movement's row in a list shows: its first leg is the booking's latest.
type OceanMovementSummary struct {
	MovementID       string
	Kind             string
	State            string
	ConsolidationID  string
	LegalEntityID    string
	CarrierPartyID   string
	CarrierRole      string
	Origin           kernel.LocationCode
	Destination      kernel.LocationCode
	BookingID        string
	MasterBillNumber string
	MasterBillKind   string
	Vessel           string
	Voyage           string
	ETD              *time.Time
	LiveHouses       int
	LiveContainers   int
	DocFactsVersion  int
	Revision         int64
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// OceanMovementList is a page of movements; Next is the After of the next page, empty on the last.
type OceanMovementList struct {
	Items []OceanMovementSummary
	Next  string
}

// ListContainerVisitSummaries asks for a page of the tenant's container visits, the newest first (V2.183): narrowed by
// status, movement, consolidation, the movement's legal entity and the start of the container number.
type ListContainerVisitSummaries struct {
	TenantID            string
	Status              string
	MovementID          string
	ConsolidationID     string
	LegalEntityID       string
	ContainerStartsWith string
	After               string
	Limit               int
}

// ContainerVisitSummary is what a visit's row in a list shows.
type ContainerVisitSummary struct {
	VisitID         string
	MovementID      string
	ConsolidationID string
	LegalEntityID   string
	LoadUnitNo      int
	ContainerNumber string
	SizeType        string
	Status          string
	StuffedAt       *time.Time
	ReleasedAt      *time.Time
	Revision        int64
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// ContainerVisitList is a page of visits; Next is the After of the next page, empty on the last.
type ContainerVisitList struct {
	Items []ContainerVisitSummary
	Next  string
}

// ListQueries is SEA's lists for people (V2.183), apart from Queries, which other contexts use.
type ListQueries interface {
	ListOceanMovements(ctx context.Context, q ListOceanMovements) (OceanMovementList, error)
	ListContainerVisitSummaries(ctx context.Context, q ListContainerVisitSummaries) (ContainerVisitList, error)
}
