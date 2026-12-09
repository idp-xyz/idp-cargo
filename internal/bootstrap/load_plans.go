package bootstrap

import (
	"context"
	"errors"

	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
)

// shipmentExecutions is FUL's read of a shipment's execution, with its capacity links.
type shipmentExecutions interface {
	GetShipmentExecution(ctx context.Context, q fulapi.GetShipmentExecution) (fulapi.ShipmentExecution, error)
}

// loadPlanSource answers what PHY's load plan reads of BOOK and FUL (V2.123), which PHY may not read itself: the
// booking among the consolidation's bookings with capacity in force (BOOK's ListCapacityForConsumer) with its current
// capacity version's lines, and each house's current capacity link (FUL's GetShipmentExecution). PHY asks before its
// own transaction; each module answers in its own.
type loadPlanSource struct {
	bookings *bookQueries
	ful      shipmentExecutions
}

var _ phyapi.LoadPlanSource = (*loadPlanSource)(nil)

// ResolveBookingCapacity answers the booking's current capacity version line by line (each line's gross weight, the
// line's cargo-weight allowance, its pieces, volume and ULDs with their deck and per-ULD limits), and the IDs of the
// consolidation's bookings with capacity in force. A booking not among them answers InForce false.
func (s *loadPlanSource) ResolveBookingCapacity(ctx context.Context, q phyapi.ResolveBookingCapacity) (phyapi.BookingCapacity, error) {
	m, err := s.bookings.get()
	if err != nil {
		return phyapi.BookingCapacity{}, err
	}
	bookings, err := m.ListCapacityForConsumer(ctx, bookapi.ListCapacityForConsumer{TenantID: q.TenantID, ConsolidationID: q.ConsolidationID})
	if err != nil {
		return phyapi.BookingCapacity{}, err
	}
	out := phyapi.BookingCapacity{BookingID: q.BookingID}
	for _, b := range bookings {
		out.InForceIDs = append(out.InForceIDs, b.BookingID)
		if b.BookingID != q.BookingID {
			continue
		}
		out.InForce, out.CapacityVersion = true, b.Capacity.Version
		for _, l := range b.Capacity.Lines {
			c := l.Capacity
			line := phyapi.BookingCapacityLine{Line: l.Line, Weight: c.GrossWeight, Pieces: c.Pieces, Volume: c.Volume}
			for _, u := range c.ULDs {
				line.ULDs = append(line.ULDs, phyapi.BookingULD{Type: u.Type, Count: u.Count, Deck: u.Deck, MaxGrossKg: u.MaxGrossKg, MaxCargoKg: u.MaxCargoKg})
			}
			out.Lines = append(out.Lines, line)
		}
	}
	return out, nil
}

// ResolveHouseLinks answers each shipment's current capacity link when it is for the consolidation asked about; a
// shipment with none, or still linked to another consolidation's booking, is left out (the review of V2.123, H2).
func (s *loadPlanSource) ResolveHouseLinks(ctx context.Context, q phyapi.ResolveHouseLinks) ([]phyapi.HouseLink, error) {
	if s.ful == nil {
		return nil, errors.New("bootstrap: FUL's shipment executions are not wired to PHY")
	}
	var out []phyapi.HouseLink
	for _, id := range q.ShipmentIDs {
		x, err := s.ful.GetShipmentExecution(ctx, fulapi.GetShipmentExecution{TenantID: q.TenantID, ShipmentID: id})
		if err != nil {
			return nil, err
		}
		for _, l := range x.Links {
			if x.CurrentLink > 0 && l.LinkNo == x.CurrentLink && l.ConsolidationID == q.ConsolidationID {
				out = append(out, phyapi.HouseLink{ShipmentID: id, BookingID: l.BookingID, CapacityVersion: l.CapacityVersion, Line: l.Line,
					LinkNo: l.LinkNo})
			}
		}
	}
	return out, nil
}
