package sea

import (
	"context"
	"fmt"
	"time"

	"go.idp.xyz/idp-cargo/internal/contexts/sea/api"
	"go.idp.xyz/idp-cargo/internal/contexts/sea/internal/adapters/postgres"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

var (
	movementStates = map[string]bool{"OPEN": true, "FINAL": true, "CANCELLED": true}
	movementKinds  = map[string]bool{"SEA_LCL_OWN": true, "SEA_LCL_COLOAD": true}
	visitStatuses  = map[string]bool{"ASSIGNED": true, "STUFFED": true, "VGM_SUBMITTED": true, "GATED_IN": true, "LOADED": true, "RELEASED": true}
)

// pageOf is a list's page size: 1 to 200, 0 meaning 50.
func pageOf(limit int) (int, error) {
	switch {
	case limit < 0 || limit > 200:
		return 0, fmt.Errorf("%w: a page is 1 to 200 rows", api.ErrRejected)
	case limit == 0:
		return 50, nil
	}
	return limit, nil
}

// ListOceanMovements answers a page of the tenant's ocean movements, the newest first (V2.183); the route authorizes
// "sea:Read".
func (m *Module) ListOceanMovements(ctx context.Context, q api.ListOceanMovements) (api.OceanMovementList, error) {
	if q.TenantID == "" {
		return api.OceanMovementList{}, api.ErrUnauthenticated
	}
	limit, err := pageOf(q.Limit)
	switch {
	case err != nil:
		return api.OceanMovementList{}, err
	case q.State != "" && !movementStates[q.State]:
		return api.OceanMovementList{}, fmt.Errorf("%w: state %q is OPEN, FINAL or CANCELLED", api.ErrRejected, q.State)
	case q.Kind != "" && !movementKinds[q.Kind]:
		return api.OceanMovementList{}, fmt.Errorf("%w: kind %q is SEA_LCL_OWN or SEA_LCL_COLOAD", api.ErrRejected, q.Kind)
	case len(q.IDStartsWith) > 128 || len(q.After) > 128 || len(q.ConsolidationID) > 128 || len(q.LegalEntityID) > 128 ||
		len(q.CarrierPartyID) > 128 || len(q.Origin) > 5 || len(q.Destination) > 5 || len(q.MasterStartsWith) > 35:
		return api.OceanMovementList{}, fmt.Errorf("%w: an id is at most 128 characters, a place 5, a master bill's number 35", api.ErrRejected)
	}
	var rows []postgres.MovementSummaryRecord
	err = (bento.TenantTransactor{DB: m.db, Tenant: q.TenantID}).WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		rows, err = postgres.Listing{DB: m.db}.Movements(txCtx, q.TenantID, postgres.MovementFilter{State: q.State, Kind: q.Kind,
			Consolidation: q.ConsolidationID, Entity: q.LegalEntityID, Carrier: q.CarrierPartyID, Origin: q.Origin, Destination: q.Destination,
			IDPrefix: q.IDStartsWith, MasterPrefix: q.MasterStartsWith}, q.After, limit+1)
		return err
	})
	if err != nil {
		return api.OceanMovementList{}, classify(err)
	}
	out := api.OceanMovementList{Items: []api.OceanMovementSummary{}}
	for i, r := range rows {
		if i == limit {
			out.Next = rows[limit-1].MovementID
			break
		}
		out.Items = append(out.Items, api.OceanMovementSummary{MovementID: r.MovementID, Kind: r.Kind, State: r.State, ConsolidationID: r.ConsolidationID,
			LegalEntityID: r.LegalEntityID, CarrierPartyID: r.CarrierPartyID, CarrierRole: r.CarrierRole,
			Origin:      kernel.LocationCode{Scheme: kernel.UNLOCODE, Code: r.OriginCode},
			Destination: kernel.LocationCode{Scheme: kernel.UNLOCODE, Code: r.DestinationCode},
			BookingID:   r.BookingID, MasterBillNumber: r.MasterBillNumber, MasterBillKind: r.MasterBillKind, Vessel: r.Vessel, Voyage: r.Voyage,
			ETD: utc(r.ETD), LiveHouses: r.LiveHouses, LiveContainers: r.LiveContainers, DocFactsVersion: r.DocFactsVersion, Revision: r.Revision,
			CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC()})
	}
	return out, nil
}

// ListContainerVisitSummaries answers a page of the tenant's container visits, the newest first (V2.183); the route
// authorizes "sea:Read".
func (m *Module) ListContainerVisitSummaries(ctx context.Context, q api.ListContainerVisitSummaries) (api.ContainerVisitList, error) {
	if q.TenantID == "" {
		return api.ContainerVisitList{}, api.ErrUnauthenticated
	}
	limit, err := pageOf(q.Limit)
	switch {
	case err != nil:
		return api.ContainerVisitList{}, err
	case q.Status != "" && !visitStatuses[q.Status]:
		return api.ContainerVisitList{}, fmt.Errorf("%w: status %q is not a container visit's", api.ErrRejected, q.Status)
	case len(q.MovementID) > 128 || len(q.After) > 128 || len(q.ConsolidationID) > 128 || len(q.LegalEntityID) > 128 || len(q.ContainerStartsWith) > 11:
		return api.ContainerVisitList{}, fmt.Errorf("%w: an id is at most 128 characters, a container number 11", api.ErrRejected)
	}
	var rows []postgres.VisitSummaryRecord
	err = (bento.TenantTransactor{DB: m.db, Tenant: q.TenantID}).WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		rows, err = postgres.Listing{DB: m.db}.Visits(txCtx, q.TenantID, postgres.VisitFilter{Status: q.Status, Movement: q.MovementID,
			Consolidation: q.ConsolidationID, Entity: q.LegalEntityID, ContainerPrefix: q.ContainerStartsWith}, q.After, limit+1)
		return err
	})
	if err != nil {
		return api.ContainerVisitList{}, classify(err)
	}
	out := api.ContainerVisitList{Items: []api.ContainerVisitSummary{}}
	for i, r := range rows {
		if i == limit {
			out.Next = rows[limit-1].VisitID
			break
		}
		out.Items = append(out.Items, api.ContainerVisitSummary{VisitID: r.VisitID, MovementID: r.MovementID, ConsolidationID: r.ConsolidationID,
			LegalEntityID: r.LegalEntityID, LoadUnitNo: r.LoadUnitNo, ContainerNumber: r.ContainerNumber, SizeType: r.SizeType, Status: r.Status,
			StuffedAt: utc(r.StuffedAt), ReleasedAt: utc(r.ReleasedAt), Revision: r.Revision, CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC()})
	}
	return out, nil
}

// utc is t in UTC, nil staying nil.
func utc(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}
