package sea

import (
	"context"
	"fmt"
	"strconv"
	"strings"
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

var carrierFactKinds = map[string]bool{api.CarrierLoaded: true, api.CarrierDeparted: true, api.CarrierRolled: true, api.CarrierDischarged: true}

// chinaDay is the start of a YYYY-MM-DD day in China time; empty is no day.
func chinaDay(day string) (time.Time, error) {
	if day == "" {
		return time.Time{}, nil
	}
	t, err := time.ParseInLocation("2006-01-02", day, time.FixedZone("CST", 8*3600))
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: a day is YYYY-MM-DD", api.ErrRejected)
	}
	return t, nil
}

// ListCarrierFactSummaries answers a page of the tenant's carrier facts, the latest recorded first (V2.187); the route
// authorizes "sea:Read".
func (m *Module) ListCarrierFactSummaries(ctx context.Context, q api.ListCarrierFactSummaries) (api.CarrierFactList, error) {
	if q.TenantID == "" {
		return api.CarrierFactList{}, api.ErrUnauthenticated
	}
	limit, err := pageOf(q.Limit)
	switch {
	case err != nil:
		return api.CarrierFactList{}, err
	case q.Kind != "" && !carrierFactKinds[q.Kind]:
		return api.CarrierFactList{}, fmt.Errorf("%w: kind %q is LOADED_ON_BOARD, DEPARTED, ROLLED or DISCHARGED", api.ErrRejected, q.Kind)
	case len(q.MovementID) > 128 || len(q.ConsolidationID) > 128 || len(q.After) > 140 || len(q.VesselStartsWith) > 100:
		return api.CarrierFactList{}, fmt.Errorf("%w: an id is at most 128 characters, a vessel's name 100", api.ErrRejected)
	}
	since, err := chinaDay(q.RecordedSince)
	if err != nil {
		return api.CarrierFactList{}, err
	}
	afterMovement, afterNo := "", 0
	if q.After != "" {
		i := strings.LastIndex(q.After, "#")
		n, nerr := strconv.Atoi(q.After[i+1:])
		if i <= 0 || nerr != nil || n < 1 {
			return api.CarrierFactList{}, fmt.Errorf("%w: after is a page's next, movement#fact", api.ErrRejected)
		}
		afterMovement, afterNo = q.After[:i], n
	}
	var rows []postgres.CarrierFactRecord
	err = (bento.TenantTransactor{DB: m.db, Tenant: q.TenantID}).WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		rows, err = postgres.Listing{DB: m.db}.CarrierFacts(txCtx, q.TenantID, postgres.CarrierFactFilter{Kind: q.Kind, Movement: q.MovementID,
			Consolidation: q.ConsolidationID, VesselPrefix: q.VesselStartsWith, Since: since}, afterMovement, afterNo, limit+1)
		return err
	})
	if err != nil {
		return api.CarrierFactList{}, classify(err)
	}
	out := api.CarrierFactList{Items: []api.CarrierFactSummary{}}
	for i, r := range rows {
		if i == limit {
			out.Next = fmt.Sprintf("%s#%d", rows[limit-1].MovementID, rows[limit-1].FactNo)
			break
		}
		out.Items = append(out.Items, api.CarrierFactSummary{MovementID: r.MovementID, FactNo: r.FactNo, Kind: r.Kind, ConsolidationID: r.ConsolidationID,
			ContainerNumber: r.ContainerNumber, BillNumber: r.BillNumber, Vessel: r.Vessel, Voyage: r.Voyage, Source: r.Source, Reference: r.Reference,
			OccurredAt: r.OccurredAt.UTC(), RecordedBy: r.By, RecordedAt: r.RecordedAt.UTC(), Released: r.Released})
	}
	return out, nil
}
