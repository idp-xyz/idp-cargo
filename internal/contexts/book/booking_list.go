package book

import (
	"context"
	"fmt"

	"go.idp.xyz/idp-cargo/internal/contexts/book/api"
	"go.idp.xyz/idp-cargo/internal/contexts/book/internal/adapters/postgres"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
)

var (
	bookingStatuses = map[string]bool{"DRAFT": true, "REQUESTED": true, "ACKNOWLEDGED": true, "CONFIRMED": true, "CHANGE_REQUESTED": true,
		"CANCELLATION_REQUESTED": true, "REJECTED": true, "DECLINED_BY_CARRIER": true, "CANCELLED": true}
	bookingKinds = map[string]bool{"AIR_CONSOL": true, "SEA_LCL_CONSOL_EQUIPMENT": true, "SEA_LCL_CO_LOAD": true}
)

// ListCarrierBookings answers a page of the tenant's bookings, the newest first (V2.182); the route authorizes "book:Read".
func (m *Module) ListCarrierBookings(ctx context.Context, q api.ListCarrierBookings) (api.CarrierBookingList, error) {
	switch {
	case q.TenantID == "":
		return api.CarrierBookingList{}, api.ErrUnauthenticated
	case q.Limit < 0 || q.Limit > 200:
		return api.CarrierBookingList{}, fmt.Errorf("%w: a page is 1 to 200 bookings", api.ErrRejected)
	case q.Status != "" && !bookingStatuses[q.Status]:
		return api.CarrierBookingList{}, fmt.Errorf("%w: status %q is not a booking's", api.ErrRejected, q.Status)
	case q.Mode != "" && q.Mode != "AIR" && q.Mode != "SEA":
		return api.CarrierBookingList{}, fmt.Errorf("%w: mode %q is AIR or SEA", api.ErrRejected, q.Mode)
	case q.Kind != "" && !bookingKinds[q.Kind]:
		return api.CarrierBookingList{}, fmt.Errorf("%w: kind %q is AIR_CONSOL, SEA_LCL_CONSOL_EQUIPMENT or SEA_LCL_CO_LOAD", api.ErrRejected, q.Kind)
	case len(q.IDStartsWith) > 128 || len(q.After) > 128 || len(q.ConsolidationID) > 128 || len(q.CarrierPartyID) > 128:
		return api.CarrierBookingList{}, fmt.Errorf("%w: an id is at most 128 characters", api.ErrRejected)
	}
	limit := q.Limit
	if limit == 0 {
		limit = 50
	}
	var rows []postgres.BookingSummaryRecord
	err := (bento.TenantTransactor{DB: m.db, Tenant: q.TenantID}).WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		rows, err = postgres.BookingListing{DB: m.db}.List(txCtx, q.TenantID, postgres.BookingFilter{Status: q.Status, Kind: q.Kind, Mode: q.Mode,
			Carrier: q.CarrierPartyID, Entity: q.LegalEntityID, Consolidation: q.ConsolidationID, IDPrefix: q.IDStartsWith}, q.After, limit+1)
		return err
	})
	if err != nil {
		return api.CarrierBookingList{}, classify(err)
	}
	out := api.CarrierBookingList{Items: []api.CarrierBookingSummary{}}
	for i, r := range rows {
		if i == limit {
			out.Next = rows[limit-1].BookingID
			break
		}
		out.Items = append(out.Items, api.CarrierBookingSummary{BookingID: r.BookingID, Kind: r.Kind, Status: r.Status, LegalEntityID: r.LegalEntityID,
			CarrierPartyID: r.CarrierPartyID, ConsolidationID: r.ConsolidationID, MAWBNumber: r.MAWBNumber, Revision: r.Revision,
			CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC()})
	}
	return out, nil
}
