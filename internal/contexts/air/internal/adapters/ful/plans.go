// Package ful is AIR's anticorruption layer for FUL's AirOperationPlan v1 (relationship 9). FUL's error kinds are
// kept as text only.
package ful

import (
	"context"
	"errors"
	"fmt"

	app "go.idp.xyz/idp-cargo/internal/contexts/air/internal/application"
	air "go.idp.xyz/idp-cargo/internal/contexts/air/internal/domain"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
)

// Plans reads AirOperationPlan v1. Call it outside AIR's transactions.
type Plans struct {
	FUL fulapi.AirOperationPlanQueries
}

var _ app.Plans = Plans{}

func (p Plans) Plan(ctx context.Context, tenant air.TenantID, shipment string) (air.Plan, error) {
	got, err := p.FUL.GetAirOperationPlan(ctx, fulapi.GetShipmentPlanSnapshot{TenantID: string(tenant), ShipmentID: shipment})
	if err != nil {
		return air.Plan{}, foreign(err, shipment)
	}
	if got.TenantID != string(tenant) || got.ShipmentID != shipment || got.Stage != fulapi.StageMain {
		return air.Plan{}, fmt.Errorf("%w: FUL answered for another shipment or stage", app.ErrUnknownShipment)
	}
	out := air.Plan{ShipmentID: shipment, Revision: got.Revision, Status: got.Status, PlanVersion: got.PlanVersion, LegalEntityID: got.LegalEntityID,
		Mode: got.TransportMode, Origin: got.Origin, Destination: got.Destination, Window: got.AgreedWindow, Pieces: got.Packs,
		GrossWeight: got.GrossWeight, Volume: got.Volume, ConsolidationID: got.ConsolidationID, EvidenceVersion: got.EvidenceVersion,
		MeasuredBasis: got.MeasuredBasis, MeasuredPieces: got.MeasuredPacks, MeasuredWeight: got.MeasuredGrossWeight, MeasuredVolume: got.MeasuredVolume,
		Security: got.SecurityStatus, BookingID: got.CarrierBookingID, CapacityVersion: got.CarrierCapacityVersion, Line: got.CarrierLine}
	for _, part := range got.Parts {
		out.Parts = append(out.Parts, air.Part{ObligationID: part.ObligationID, ObligationVersion: part.ObligationVersion, OrderID: part.OrderID,
			Packs: part.Packs, PackageType: part.PackageType, GrossWeight: part.GrossWeight, Volume: part.Volume, GoodsDescription: part.GoodsDescription})
	}
	for _, s := range got.Screenings {
		out.Screenings = append(out.Screenings, air.Screening{LotID: s.LotID, Outcome: s.Outcome, Screener: s.Screener, Method: s.Method,
			Reference: s.Reference, ScreenedAt: s.ScreenedAt.UTC()})
	}
	for _, u := range got.ULDs { // V2.130: the completed ULDs with packs of the house
		out.ULDs = append(out.ULDs, air.HouseULD(u))
	}
	out.OpenULDPieces = got.OpenULDPieces
	return out, nil
}

// EvidenceDue answers whether FUL would record a new evidence version of the shipment now: its latest is not PHY's
// current one (V2.130; 八.6e 1).
func (p Plans) EvidenceDue(ctx context.Context, tenant air.TenantID, shipment string) (bool, error) {
	got, err := p.FUL.GetAirEvidenceCurrency(ctx, fulapi.GetShipmentPlanSnapshot{TenantID: string(tenant), ShipmentID: shipment})
	if err != nil {
		return false, foreign(err, shipment)
	}
	if got.TenantID != string(tenant) || got.ShipmentID != shipment {
		return false, fmt.Errorf("%w: FUL answered for another shipment", app.ErrUnknownShipment)
	}
	return got.NewVersionDue, nil
}

// foreign turns an error of FUL into AIR's: a shipment FUL does not know, or a question FUL rejects, is an unknown
// shipment; any other of FUL's kinds is kept as text, so that no caller of AIR matches FUL's kinds; anything else (a
// cancelled context, a failing database) passes unchanged.
func foreign(err error, shipment string) error {
	switch {
	case errors.Is(err, fulapi.ErrNotFound), errors.Is(err, fulapi.ErrRejected):
		return fmt.Errorf("%w: %s: %v", app.ErrUnknownShipment, shipment, err.Error())
	case errors.Is(err, fulapi.ErrUnauthenticated), errors.Is(err, fulapi.ErrUnauthorized), errors.Is(err, fulapi.ErrConflict),
		errors.Is(err, fulapi.ErrIdempotencyConflict):
		return fmt.Errorf("air: FUL did not answer for shipment %s: %v", shipment, err.Error())
	}
	return err
}
