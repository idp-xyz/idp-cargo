package air

import (
	"context"
	"fmt"

	"go.idp.xyz/idp-cargo/internal/contexts/air/api"
	"go.idp.xyz/idp-cargo/internal/contexts/air/internal/adapters/postgres"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

var movementStates = map[string]bool{"OPEN": true, "FINAL": true, "CANCELLED": true}

// ListAirMovements answers a page of the tenant's air movements, the newest first (V2.183); the route authorizes
// "air:Read".
func (m *Module) ListAirMovements(ctx context.Context, q api.ListAirMovements) (api.AirMovementList, error) {
	switch {
	case q.TenantID == "":
		return api.AirMovementList{}, api.ErrUnauthenticated
	case q.Limit < 0 || q.Limit > 200:
		return api.AirMovementList{}, fmt.Errorf("%w: a page is 1 to 200 movements", api.ErrRejected)
	case q.State != "" && !movementStates[q.State]:
		return api.AirMovementList{}, fmt.Errorf("%w: state %q is OPEN, FINAL or CANCELLED", api.ErrRejected, q.State)
	case len(q.IDStartsWith) > 128 || len(q.After) > 128 || len(q.ConsolidationID) > 128 || len(q.LegalEntityID) > 128 ||
		len(q.AirlinePartyID) > 128 || len(q.Origin) > 5 || len(q.Destination) > 5 || len(q.MAWBStartsWith) > 12:
		return api.AirMovementList{}, fmt.Errorf("%w: an id is at most 128 characters, a place at most 5, a MAWB number 12", api.ErrRejected)
	}
	limit := q.Limit
	if limit == 0 {
		limit = 50
	}
	var rows []postgres.MovementSummaryRecord
	err := (bento.TenantTransactor{DB: m.db, Tenant: q.TenantID}).WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		rows, err = postgres.MovementListing{DB: m.db}.List(txCtx, q.TenantID, postgres.MovementFilter{State: q.State, Consolidation: q.ConsolidationID,
			Entity: q.LegalEntityID, Airline: q.AirlinePartyID, Origin: q.Origin, Destination: q.Destination, IDPrefix: q.IDStartsWith,
			MAWBPrefix: q.MAWBStartsWith}, q.After, limit+1)
		return err
	})
	if err != nil {
		return api.AirMovementList{}, classify(err)
	}
	out := api.AirMovementList{Items: []api.AirMovementSummary{}}
	for i, r := range rows {
		if i == limit {
			out.Next = rows[limit-1].MovementID
			break
		}
		s := api.AirMovementSummary{MovementID: r.MovementID, State: r.State, ConsolidationID: r.ConsolidationID, LegalEntityID: r.LegalEntityID,
			AirlinePartyID: r.AirlinePartyID, AirlineDesignator: r.AirlineDesignator, MAWB: r.MAWB, MAWBStatus: r.MAWBStatus,
			Origin:      api.Airport{Code: kernel.LocationCode{Scheme: kernel.UNLOCODE, Code: r.OriginCode}, IATA: r.OriginIATA},
			Destination: api.Airport{Code: kernel.LocationCode{Scheme: kernel.UNLOCODE, Code: r.DestinationCode}, IATA: r.DestinationIATA},
			BookingID:   r.BookingID, Flight: r.Flight, LiveHouses: r.LiveHouses, DocFactsVersion: r.DocFactsVersion, Revision: r.Revision,
			CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC()}
		if r.FlightETD != nil {
			t := r.FlightETD.UTC()
			s.FlightETD = &t
		}
		out.Items = append(out.Items, s)
	}
	return out, nil
}
