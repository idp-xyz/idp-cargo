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

// ListCarrierFactSummaries asks for a page of the tenant's carrier facts, the latest recorded first (V2.187,
// 验收标准_阶段11_界面.md 十八 1): the carrier reports desk's sea list, narrowed by kind (LOADED_ON_BOARD, DEPARTED, ROLLED,
// DISCHARGED), movement, consolidation, the start of the vessel's name and voyage ("EVER GIVEN 0123W", any case) and
// the China day they were recorded since
// (YYYY-MM-DD); After is the Next of the page before ("movement#fact"), Limit 1 to 200 (0: 50).
type ListCarrierFactSummaries struct {
	TenantID         string
	Kind             string
	MovementID       string
	ConsolidationID  string
	VesselStartsWith string
	RecordedSince    string
	After            string
	Limit            int
}

// CarrierFactSummary is a carrier fact's row: what the carrier reported of the movement, and who recorded it.
type CarrierFactSummary struct {
	MovementID      string
	FactNo          int
	Kind            string
	ConsolidationID string
	ContainerNumber string
	BillNumber      string
	Vessel          string
	Voyage          string
	Source          string
	Reference       string
	OccurredAt      time.Time
	RecordedBy      string
	RecordedAt      time.Time
	Released        bool // an operator released it, having found the container not loaded: it counts as no loading (V2.202)
}

// CarrierFactList is a page of carrier facts; Next is the After of the next page, empty on the last.
type CarrierFactList struct {
	Items []CarrierFactSummary
	Next  string
}

// ListQueries is SEA's lists for people (V2.183), apart from Queries, which other contexts use.
type ListQueries interface {
	ListOceanMovements(ctx context.Context, q ListOceanMovements) (OceanMovementList, error)
	ListContainerVisitSummaries(ctx context.Context, q ListContainerVisitSummaries) (ContainerVisitList, error)
	ListCarrierFactSummaries(ctx context.Context, q ListCarrierFactSummaries) (CarrierFactList, error) // V2.187
}
