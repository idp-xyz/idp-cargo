// Package book is AIR's anticorruption layer for BOOK's CarrierBooking v1 (relationship 5): the booking's MAWB
// number, airline and flights as AIR links them. BOOK's error kinds are kept as text only.
package book

import (
	"context"
	"errors"
	"fmt"

	app "go.idp.xyz/idp-cargo/internal/contexts/air/internal/application"
	air "go.idp.xyz/idp-cargo/internal/contexts/air/internal/domain"
	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
)

// Bookings reads CarrierBooking v1. Call it outside AIR's transactions.
type Bookings struct{ BOOK bookapi.Queries }

var _ app.Bookings = Bookings{}

func (b Bookings) Booking(ctx context.Context, tenant air.TenantID, id string) (air.Booking, error) {
	got, err := b.BOOK.GetCarrierBooking(ctx, bookapi.GetCarrierBooking{TenantID: string(tenant), BookingID: id})
	if err != nil {
		return air.Booking{}, foreign(err, id)
	}
	if got.TenantID != string(tenant) || got.BookingID != id {
		return air.Booking{}, fmt.Errorf("%w: BOOK answered for another booking", app.ErrUnknownBooking)
	}
	inForce := got.Capacity.Version > 0 && (got.Status == bookapi.StatusConfirmed || got.Status == bookapi.StatusChangeRequested ||
		got.Status == bookapi.StatusCancellationRequested)
	out := air.Booking{BookingID: got.BookingID, Revision: got.Revision, AirConsol: got.Kind == bookapi.KindAirConsol, InForce: inForce,
		ConsumerID: got.ConsumerID, LegalEntityID: got.LegalEntityID, Edition: got.RequestInForce.LocationEdition, MAWB: got.MAWBNumber,
		CapacityVersion: got.Capacity.Version,
		Airline:         air.Airline{PartyID: got.CarrierPartyID, PartyRevision: got.CarrierPartyRevision, Designator: got.CarrierIATADesignator, AWBPrefix: got.CarrierAWBPrefix}}
	if legs := got.RequestInForce.Legs; len(legs) > 0 { // the route in force, not a request pending or refused (V2.136)
		out.Origin = air.Airport{Code: legs[0].Loading.Code, IATA: legs[0].Loading.IATA}
		out.Destination = air.Airport{Code: legs[len(legs)-1].Discharge.Code, IATA: legs[len(legs)-1].Discharge.IATA}
	}
	for _, line := range got.Capacity.Lines { // every confirmed line with its flights (V2.129)
		bl := air.BookingLine{No: line.Line}
		for _, l := range line.Legs {
			bl.Segments = append(bl.Segments, air.Segment{Flight: l.Flight, From: air.Airport{Code: l.Loading.Code, IATA: l.Loading.IATA},
				To: air.Airport{Code: l.Discharge.Code, IATA: l.Discharge.IATA}, ETD: l.ETD, ETA: l.ETA})
		}
		out.Lines = append(out.Lines, bl)
	}
	return out, nil
}

// foreign turns an error of BOOK into AIR's: a booking BOOK does not know, or a question BOOK rejects, is an unknown
// booking; any other of BOOK's kinds is kept as text, so that no caller of AIR matches BOOK's kinds; anything else
// (a cancelled context, a failing database) passes unchanged.
func foreign(err error, id string) error {
	switch {
	case errors.Is(err, bookapi.ErrNotFound), errors.Is(err, bookapi.ErrRejected):
		return fmt.Errorf("%w: %s: %v", app.ErrUnknownBooking, id, err.Error())
	case errors.Is(err, bookapi.ErrUnauthenticated), errors.Is(err, bookapi.ErrUnauthorized), errors.Is(err, bookapi.ErrConflict),
		errors.Is(err, bookapi.ErrIdempotencyConflict):
		return fmt.Errorf("air: BOOK did not answer for booking %s: %v", id, err.Error())
	}
	return err
}
