package phy

import (
	"context"
	"fmt"

	"go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	"go.idp.xyz/idp-cargo/internal/contexts/phy/internal/adapters/postgres"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

var lotStates = map[string]bool{"RECEIVING": true, "RECEIVED": true, "CLOSED": true}

// ListCargoLots answers a page of the tenant's cargo lots, the newest first (V2.184); the route authorizes "phy:Read".
func (m *Module) ListCargoLots(ctx context.Context, q api.ListCargoLots) (api.CargoLotList, error) {
	switch {
	case q.TenantID == "":
		return api.CargoLotList{}, api.ErrUnauthenticated
	case q.Limit < 0 || q.Limit > 200:
		return api.CargoLotList{}, fmt.Errorf("%w: a page is 1 to 200 lots", api.ErrRejected)
	case q.State != "" && !lotStates[q.State]:
		return api.CargoLotList{}, fmt.Errorf("%w: state %q is RECEIVING, RECEIVED or CLOSED", api.ErrRejected, q.State)
	case q.Mode != "" && q.Mode != "AIR" && q.Mode != "SEA":
		return api.CargoLotList{}, fmt.Errorf("%w: mode %q is AIR or SEA", api.ErrRejected, q.Mode)
	case len(q.IDStartsWith) > 128 || len(q.After) > 128 || len(q.ShipmentID) > 128 || len(q.ConsolidationID) > 128 || len(q.FacilityLocation) > 5:
		return api.CargoLotList{}, fmt.Errorf("%w: an id is at most 128 characters, a facility's place 5", api.ErrRejected)
	}
	limit := q.Limit
	if limit == 0 {
		limit = 50
	}
	var rows []postgres.LotSummaryRecord
	err := (bento.TenantTransactor{DB: m.db, Tenant: q.TenantID}).WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		rows, err = postgres.LotListing{DB: m.db}.List(txCtx, q.TenantID, postgres.LotFilter{State: q.State, Mode: q.Mode, Shipment: q.ShipmentID,
			Consolidation: q.ConsolidationID, Facility: q.FacilityLocation, IDPrefix: q.IDStartsWith}, q.After, limit+1)
		return err
	})
	if err != nil {
		return api.CargoLotList{}, classify(err)
	}
	out := api.CargoLotList{Items: []api.CargoLotSummary{}}
	for i, r := range rows {
		if i == limit {
			out.Next = rows[limit-1].LotID
			break
		}
		out.Items = append(out.Items, api.CargoLotSummary{LotID: r.LotID, ShipmentID: r.ShipmentID, ConsolidationID: r.ConsolidationID,
			Facility: api.Facility{Location: kernel.LocationCode{Scheme: kernel.UNLOCODE, Code: r.FacilityLocation}, Code: r.FacilityCode},
			Mode:     r.Mode, State: r.State, ExpectedPacks: r.ExpectedPacks, ReceivedPacks: r.ReceivedPacks, Screening: r.Screening,
			OpenDiscrepancies: r.OpenDiscrepancies, Revision: r.Revision, CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC()})
	}
	return out, nil
}
