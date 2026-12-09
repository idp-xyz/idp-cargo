package phy

import (
	"context"
	"errors"
	"fmt"

	"go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	"go.idp.xyz/idp-cargo/internal/contexts/phy/internal/application"
	"go.idp.xyz/idp-cargo/internal/contexts/phy/internal/domain"
)

// WithLoadPlanSource gives PHY the source of what a booking's load plan reads of BOOK and FUL (V2.123): the
// composition root's. Without it no load plan is confirmed or shown, and a load onto a ULD is not checked against the
// house's booking.
func WithLoadPlanSource(s api.LoadPlanSource) Option {
	return func(m *Module) {
		if s != nil {
			m.plans = loadPlanSource{s}
		}
	}
}

// loadPlanSource puts the composition root's answers into PHY's domain.
type loadPlanSource struct{ api.LoadPlanSource }

func (s loadPlanSource) BookingCapacity(ctx context.Context, tenant domain.TenantID, consolidation domain.ConsolidationID, booking string) (domain.BookingCapacity, error) {
	got, err := s.ResolveBookingCapacity(ctx, api.ResolveBookingCapacity{TenantID: string(tenant), ConsolidationID: string(consolidation), BookingID: booking})
	if err != nil {
		return domain.BookingCapacity{}, err
	}
	out := domain.BookingCapacity{BookingID: booking, InForce: got.InForce, InForceIDs: got.InForceIDs, CapacityVersion: got.CapacityVersion}
	for _, l := range got.Lines {
		line := domain.BookingLine{Line: l.Line, Weight: l.Weight, Pieces: l.Pieces, Volume: l.Volume}
		for _, u := range l.ULDs {
			line.ULDs = append(line.ULDs, domain.BookedULD{Type: u.Type, Count: u.Count, Deck: u.Deck, MaxGrossKg: u.MaxGrossKg, MaxCargoKg: u.MaxCargoKg})
		}
		out.Lines = append(out.Lines, line)
	}
	return out, nil
}

func (s loadPlanSource) HouseLinks(ctx context.Context, tenant domain.TenantID, consolidation domain.ConsolidationID,
	shipments []domain.ShipmentID) (map[domain.ShipmentID]domain.HouseLink, error) {
	ids := make([]string, len(shipments))
	for i, sh := range shipments {
		ids[i] = string(sh)
	}
	got, err := s.ResolveHouseLinks(ctx, api.ResolveHouseLinks{TenantID: string(tenant), ConsolidationID: string(consolidation), ShipmentIDs: ids})
	if err != nil {
		return nil, err
	}
	out := map[domain.ShipmentID]domain.HouseLink{}
	for _, l := range got {
		if l.BookingID == "" || l.LinkNo < 1 {
			return nil, fmt.Errorf("phy: the link of %s names no booking", l.ShipmentID)
		}
		out[domain.ShipmentID(l.ShipmentID)] = domain.HouseLink{BookingID: l.BookingID, CapacityVersion: l.CapacityVersion, Line: l.Line, LinkNo: l.LinkNo}
	}
	return out, nil
}

func (m *Module) ConfirmBookingLoadPlan(ctx context.Context, cmd api.ConfirmBookingLoadPlan) (api.Receipt, error) {
	r, err := application.ConfirmBookingLoadPlan{Deps: m.deps(cmd.TenantID, cmd.CommandID), Sources: m.plans}.Handle(ctx,
		application.ConfirmBookingLoadPlanCommand{CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID),
			ConsolidationID: domain.ConsolidationID(cmd.ConsolidationID), BookingID: cmd.BookingID, OccurredAt: stored(cmd.OccurredAt)})
	return toReceipt(r, err)
}

func (m *Module) GetBookingLoadPlan(ctx context.Context, q api.GetBookingLoadPlan) (api.BookingLoadPlan, error) {
	v, err := application.GetBookingLoadPlan{Deps: m.deps(q.TenantID, ""), Sources: m.plans}.Handle(ctx,
		scope(q.TenantID, ""), domain.ConsolidationID(q.ConsolidationID), q.BookingID)
	if err != nil {
		if errors.Is(err, application.ErrMissingDependency) {
			return api.BookingLoadPlan{}, err
		}
		return api.BookingLoadPlan{}, classify(err)
	}
	return loadPlanView(q.ConsolidationID, v), nil
}

func loadPlanView(consolidation string, v application.LoadPlanView) api.BookingLoadPlan {
	c := v.Check
	out := api.BookingLoadPlan{ConsolidationID: consolidation, BookingID: c.BookingID, CapacityVersion: c.CapacityVersion, AllowanceGrams: c.AllowanceGrams,
		ULDGrams: c.ULDGrams, LooseGrams: c.LooseGrams, PendingGrams: c.PendingGrams, OccupancyGrams: c.OccupancyGrams, Estimated: c.Estimated,
		ULDs: []api.LoadPlanULD{}, Houses: []api.LoadPlanHouse{}, Lines: []api.LoadPlanLine{}, ULDTypes: []api.ULDTypeUse{}, Pieces: c.Pieces, BookedPieces: c.BookedPieces,
		VolumeCm3: c.VolumeCm3, BookedVolumeCm3: c.BookedVolumeCm3, Blocks: append([]string{}, c.Blocks...), Hints: append([]string{}, c.Hints...),
		Basis: c.Basis, Confirmable: len(c.Blocks) == 0, Holds: v.Holds}
	for _, u := range c.ULDs {
		out.ULDs = append(out.ULDs, api.LoadPlanULD{ExecutionID: string(u.ExecutionID), UnitNo: u.UnitNo, Type: u.Type, Line: u.Line,
			CompletionNo: u.CompletionNo, ReweighingNo: u.ReweighingNo, GrossKg: u.GrossKg, CargoGrams: u.CargoGrams, LinesGrams: u.LinesGrams, Estimated: u.Estimated, Packs: u.Packs})
	}
	for _, h := range c.Houses {
		out.Houses = append(out.Houses, api.LoadPlanHouse{ShipmentID: string(h.ShipmentID), EntryNo: h.EntryNo, LinkNo: h.LinkNo, Line: h.Line,
			PlannedPacks: h.PlannedPacks, ULDPacks: h.ULDPacks, LoosePacks: h.LoosePacks, ElsewherePacks: h.ElsewherePacks, PendingPacks: h.PendingPacks,
			LooseGrams: h.LooseGrams, PendingGrams: h.PendingGrams})
	}
	for _, l := range c.Lines {
		v := api.LoadPlanLine{Line: l.Line, AllowanceGrams: l.AllowanceGrams, ULDGrams: l.ULDGrams, LooseGrams: l.LooseGrams, PendingGrams: l.PendingGrams,
			ULDTypes: []api.ULDTypeUse{}, Pieces: l.Pieces, BookedPieces: l.BookedPieces, VolumeCm3: l.VolumeCm3, BookedVolumeCm3: l.BookedVolumeCm3}
		for _, t := range l.ULDTypes {
			v.ULDTypes = append(v.ULDTypes, api.ULDTypeUse{Type: t.Type, Booked: t.Booked, Used: t.Used})
		}
		out.Lines = append(out.Lines, v)
	}
	for _, t := range c.ULDTypes {
		out.ULDTypes = append(out.ULDTypes, api.ULDTypeUse{Type: t.Type, Booked: t.Booked, Used: t.Used})
	}
	if p := v.Latest; p != nil {
		l := &api.LoadPlanConfirmation{No: p.No, CapacityVersion: p.CapacityVersion, AllowanceGrams: p.AllowanceGrams, ULDGrams: p.ULDGrams,
			LooseGrams: p.LooseGrams, Pieces: p.Pieces, Basis: p.Basis, Lines: []api.ConfirmedLine{}, ULDs: []api.ConfirmedULD{}, Houses: []api.ConfirmedHouse{},
			By: p.By, At: p.At, EnteredAt: p.EnteredAt}
		for _, ln := range p.Lines {
			l.Lines = append(l.Lines, api.ConfirmedLine{Line: ln.Line, AllowanceGrams: ln.AllowanceGrams, ULDGrams: ln.ULDGrams, LooseGrams: ln.LooseGrams})
		}
		for _, u := range p.ULDs {
			l.ULDs = append(l.ULDs, api.ConfirmedULD{ExecutionID: string(u.ExecutionID), Line: u.Line, CompletionNo: u.CompletionNo, ReweighingNo: u.ReweighingNo,
				CargoKg: u.CargoKg})
		}
		for _, h := range p.Houses {
			l.Houses = append(l.Houses, api.ConfirmedHouse{ShipmentID: string(h.ShipmentID), EntryNo: h.EntryNo, LinkNo: h.LinkNo, Line: h.Line,
				PlannedPacks: h.PlannedPacks, ULDPacks: h.ULDPacks, LoosePacks: h.LoosePacks, LooseGrams: h.LooseGrams})
		}
		out.Latest = l
	}
	return out
}

func (m *Module) AssignULD(ctx context.Context, cmd api.AssignULD) (api.Receipt, error) {
	r, err := application.AssignULD{Deps: m.deps(cmd.TenantID, cmd.CommandID), Sources: m.plans}.Handle(ctx, application.AssignULDCommand{
		CommandID: cmd.CommandID, Scope: scope(cmd.TenantID, cmd.ActorID), ConsolidationID: domain.ConsolidationID(cmd.ConsolidationID),
		ExpectedRevision: cmd.ExpectedRevision, UnitNo: cmd.UnitNo, BookingID: cmd.BookingID, CapacityLine: cmd.CapacityLine,
		OccurredAt: stored(cmd.OccurredAt)})
	return toReceipt(r, err)
}

func (m *Module) HandOverULD(ctx context.Context, cmd api.HandOverULD) (api.Receipt, error) {
	r, err := application.HandOverULD{Deps: m.deps(cmd.TenantID, cmd.CommandID), Sources: m.plans}.Handle(ctx, application.HandOverULDCommand{
		ExecutionCommand: executionCommand(cmd.CommandID, cmd.TenantID, cmd.ActorID, cmd.ExecutionID, cmd.ExpectedRevision, cmd.OccurredAt),
		Evidence:         evidence(cmd.Evidence)})
	return toReceipt(r, err)
}
