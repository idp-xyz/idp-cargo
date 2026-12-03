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

// ResolveBookingCapacity sums the booking's current capacity lines: their gross weights (the cargo-weight allowance),
// pieces, volumes and ULDs by type. A booking not among the consolidation's in force answers InForce false.
func (s *loadPlanSource) ResolveBookingCapacity(ctx context.Context, q phyapi.ResolveBookingCapacity) (phyapi.BookingCapacity, error) {
	m, err := s.bookings.get()
	if err != nil {
		return phyapi.BookingCapacity{}, err
	}
	bookings, err := m.ListCapacityForConsumer(ctx, bookapi.ListCapacityForConsumer{TenantID: q.TenantID, ConsolidationID: q.ConsolidationID})
	if err != nil {
		return phyapi.BookingCapacity{}, err
	}
	out := phyapi.BookingCapacity{BookingID: q.BookingID, Bookings: len(bookings), ULDs: map[string]int64{}}
	for _, b := range bookings {
		if b.BookingID != q.BookingID {
			continue
		}
		out.InForce, out.CapacityVersion = true, b.Capacity.Version
		for _, l := range b.Capacity.Lines {
			c := l.Capacity
			if c.GrossWeight.Amount > 0 {
				out.Weights = append(out.Weights, c.GrossWeight)
			}
			if c.Volume.Amount > 0 {
				out.Volumes = append(out.Volumes, c.Volume)
			}
			out.Pieces += c.Pieces
			for _, u := range c.ULDs {
				out.ULDs[u.Type] += u.Count
			}
		}
	}
	return out, nil
}

// ResolveHouseLinks answers each shipment's current capacity link, leaving out a shipment with none.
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
			if x.CurrentLink > 0 && l.LinkNo == x.CurrentLink {
				out = append(out, phyapi.HouseLink{ShipmentID: id, BookingID: l.BookingID, Line: l.Line, LinkNo: l.LinkNo})
			}
		}
	}
	return out, nil
}
