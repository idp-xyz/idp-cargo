package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"

	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
	"go.idp.xyz/idp-cargo/internal/contexts/org"
	orgapi "go.idp.xyz/idp-cargo/internal/contexts/org/api"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	refapi "go.idp.xyz/idp-cargo/internal/reference/api"
)

// uldLimits answers the limits a ULD load unit of an air consolidation is planned under (V2.121, stage 5; the owner's
// decisions of 2026-12-02 in 验收标准_阶段5_打板与ULD.md), for PHY, which may depend on neither BOOK nor ORG:
//   - the reference data's figures of the type in the current equipment edition, each with its source and whether it
//     is verified (a type the edition does not know is refused);
//   - the booking's per-ULD limits: the consolidation's bookings with capacity in force (BOOK's
//     ListCapacityForConsumer), the entry of the type on their current capacity lines, of the deck and contour asked for
//     when given; several entries that these do not tell apart are refused, and the plan takes the entry's deck and
//     contour when none was asked for;
//   - the tenant's verified data of that booking's airline (ORG's version in force), or of the consolidation's only
//     airline when no entry of the type was booked.
//
// BOOK and ORG are the modules assembled last on the platform; before they are, a ULD is planned on the reference
// figures alone.
type uldLimits struct {
	ulds interface {
		ResolveULDType(context.Context, string) (refapi.ULDType, error)
	}
	bookings *bookQueries
	orgs     *atomic.Pointer[org.Module]
}

var _ phyapi.ULDLimitSource = (*uldLimits)(nil)

func (u *uldLimits) ResolveULDLimits(ctx context.Context, q phyapi.ResolveULDLimits) (phyapi.PlannedULD, error) {
	t, err := u.ulds.ResolveULDType(ctx, q.ULDType)
	if errors.Is(err, refapi.ErrUnknownEquipment) {
		return phyapi.PlannedULD{}, fmt.Errorf("%w: ULD type %s is not in the equipment reference data's current edition; plan a type it knows",
			phyapi.ErrRejected, q.ULDType)
	}
	if err != nil {
		return phyapi.PlannedULD{}, err
	}
	out := phyapi.PlannedULD{Deck: q.Deck, Contour: q.Contour, Edition: t.Edition, Figures: []phyapi.ULDFigure{}}
	for _, f := range t.Figures {
		out.Figures = append(out.Figures, phyapi.ULDFigure{Source: "REFERENCE", Figure: f.Figure, Scope: f.Scope, Value: f.Value, Reference: f.SourceID,
			Verified: f.Verification == refapi.Verified})
	}
	airline, err := u.booked(ctx, q, &out)
	if err != nil {
		return phyapi.PlannedULD{}, err
	}
	if airline != "" {
		if err = u.airline(ctx, q, airline, &out); err != nil {
			return phyapi.PlannedULD{}, err
		}
	}
	return out, nil
}

// booked freezes the booking's entry of the type and answers the airline whose data applies ("" when none).
func (u *uldLimits) booked(ctx context.Context, q phyapi.ResolveULDLimits, out *phyapi.PlannedULD) (string, error) {
	m := u.bookings.module.Load()
	if m == nil {
		return "", nil
	}
	bookings, err := m.ListCapacityForConsumer(ctx, bookapi.ListCapacityForConsumer{TenantID: q.TenantID, ConsolidationID: q.ConsolidationID})
	if err != nil {
		return "", err
	}
	type entry struct {
		booking bookapi.CarrierBooking
		line    int
		uld     bookapi.CapacityULD
	}
	// an entry matches when it states the deck and contour asked for, or states none (the airline left it open); of
	// the booking and capacity line named, when named
	open := func(stated, asked string) bool { return asked == "" || stated == "" || stated == asked }
	exact := func(stated, asked string) bool { return asked == "" || stated == asked }
	var found []entry
	carriers := map[string]bool{}
	for _, b := range bookings {
		carriers[b.CarrierPartyID] = true
		if q.BookingID != "" && b.BookingID != q.BookingID {
			continue
		}
		for _, l := range b.Capacity.Lines {
			if q.CapacityLine != 0 && l.Line != q.CapacityLine {
				continue
			}
			for _, x := range l.Capacity.ULDs {
				if x.Type == q.ULDType && open(x.Deck, q.Deck) && open(x.Contour, q.Contour) {
					found = append(found, entry{booking: b, line: l.Line, uld: x})
				}
			}
		}
	}
	if len(found) > 1 { // the entries that state what was asked come before the ones that leave it open
		var stated []entry
		for _, e := range found {
			if exact(e.uld.Deck, q.Deck) && exact(e.uld.Contour, q.Contour) {
				stated = append(stated, e)
			}
		}
		if len(stated) > 0 {
			found = stated
		}
	}
	switch {
	case len(found) > 1:
		var where []string
		for _, e := range found {
			where = append(where, fmt.Sprintf("%s line %d deck %q contour %q", e.booking.BookingID, e.line, e.uld.Deck, e.uld.Contour))
		}
		return "", fmt.Errorf("%w: the consolidation's bookings have %d entries of %s that what was asked does not tell apart (%s); name the deck "+
			"or contour that tells them apart, or the booking and capacity line (booking_id, capacity_line)", phyapi.ErrRejected, len(found), q.ULDType,
			strings.Join(where, "; "))
	case len(found) == 0 && q.BookingID != "":
		return "", fmt.Errorf("%w: booking %s has no entry of %s on its capacity in force (line %d, deck %q, contour %q); name another, or none",
			phyapi.ErrRejected, q.BookingID, q.ULDType, q.CapacityLine, q.Deck, q.Contour)
	case len(found) == 0:
		if len(carriers) == 1 { // the consolidation's only airline, whose data applies though no entry of the type was booked
			for c := range carriers {
				return c, nil
			}
		}
		return "", nil
	}
	e := found[0]
	out.BookingID, out.CapacityVersion, out.CapacityLine = e.booking.BookingID, e.booking.Capacity.Version, e.line
	if out.Deck == "" {
		out.Deck = e.uld.Deck
	}
	if out.Contour == "" {
		out.Contour = e.uld.Contour
	}
	scope, ref := "ANY", fmt.Sprintf("v%d/line%d", e.booking.Capacity.Version, e.line)
	if e.uld.Deck != "" {
		scope = e.uld.Deck
	}
	if e.uld.MaxGrossKg > 0 {
		out.Figures = append(out.Figures, phyapi.ULDFigure{Source: "BOOKING", Figure: "MAX_GROSS_KG", Scope: scope, Value: e.uld.MaxGrossKg, Reference: ref,
			Verified: true, Basis: e.uld.Basis})
	}
	if e.uld.MaxCargoKg > 0 {
		out.Figures = append(out.Figures, phyapi.ULDFigure{Source: "BOOKING", Figure: "MAX_CARGO_KG", Scope: scope, Value: e.uld.MaxCargoKg, Reference: ref,
			Verified: true})
	}
	return e.booking.CarrierPartyID, nil
}

// airline freezes the airline's verified data in force for the type, if it has some.
func (u *uldLimits) airline(ctx context.Context, q phyapi.ResolveULDLimits, party string, out *phyapi.PlannedULD) error {
	m := u.orgs.Load()
	if m == nil {
		return nil
	}
	spec, err := m.GetCarrierULDSpec(ctx, orgapi.GetCarrierULDSpec{TenantID: q.TenantID, PartyID: party, ULDType: q.ULDType})
	if errors.Is(err, orgapi.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if spec.InForce == 0 {
		return nil
	}
	out.AirlinePartyID, out.AirlineVersion = party, spec.InForce
	for _, f := range spec.Effective {
		out.Figures = append(out.Figures, phyapi.ULDFigure{Source: "AIRLINE", Figure: f.Figure, Scope: f.Scope, Value: f.Value,
			Reference: fmt.Sprintf("v%d", spec.InForce), Verified: true})
	}
	return nil
}

// ResolveBookingAllowance answers the allowance of a booking a ULD of the consolidation was planned against (V2.122):
// the booking among the consolidation's bookings with capacity in force (BOOK's ListCapacityForConsumer), the gross
// weights of its current capacity lines (the whole booking's cargo allowance), and how many bookings the consolidation
// has in force. A booking not among them is not in force (released, cancelled, or another consolidation's).
func (u *uldLimits) ResolveBookingAllowance(ctx context.Context, q phyapi.ResolveBookingAllowance) (phyapi.BookingAllowance, error) {
	m := u.bookings.module.Load()
	if m == nil {
		return phyapi.BookingAllowance{}, errors.New("bootstrap: BOOK is not assembled")
	}
	bookings, err := m.ListCapacityForConsumer(ctx, bookapi.ListCapacityForConsumer{TenantID: q.TenantID, ConsolidationID: q.ConsolidationID})
	if err != nil {
		return phyapi.BookingAllowance{}, err
	}
	out := phyapi.BookingAllowance{Bookings: len(bookings)}
	for _, b := range bookings {
		if b.BookingID != q.BookingID {
			continue
		}
		out.InForce = true
		for _, l := range b.Capacity.Lines {
			if w := l.Capacity.GrossWeight; w.Amount > 0 {
				out.Allowance = append(out.Allowance, w)
			}
		}
	}
	return out, nil
}
