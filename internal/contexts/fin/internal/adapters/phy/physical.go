// Package phy is FIN's anticorruption layer for PHY's PhysicalCostBasis v1 (PHY -> FIN). PHY's error kinds are kept
// as text only.
package phy

import (
	"context"
	"errors"
	"fmt"

	app "go.idp.xyz/idp-cargo/internal/contexts/fin/internal/application"
	fin "go.idp.xyz/idp-cargo/internal/contexts/fin/internal/domain"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
)

// Physical reads PhysicalCostBasis v1. Call it outside FIN's transactions.
type Physical struct {
	PHY phyapi.PhysicalCostBasisQueries
}

var _ app.Physical = Physical{}

func (p Physical) CostBasis(ctx context.Context, tenant fin.TenantID, consolidation string) (fin.CostBasis, error) {
	b, err := p.PHY.GetPhysicalCostBasis(ctx, phyapi.GetPhysicalCostBasis{TenantID: string(tenant), ConsolidationID: consolidation})
	if errors.Is(err, phyapi.ErrNotFound) {
		return fin.CostBasis{}, fmt.Errorf("%w: consolidation %s: %v", app.ErrUnknownSource, consolidation, err.Error())
	}
	if err != nil {
		return fin.CostBasis{}, err
	}
	if b.ConsolidationID != consolidation {
		return fin.CostBasis{}, fmt.Errorf("%w: PHY answered for another consolidation", app.ErrUnknownSource)
	}
	out := fin.CostBasis{ConsolidationID: b.ConsolidationID, Revision: b.Revision, Kind: b.Kind,
		OperatingLegalEntityID: b.OperatingLegalEntityID, State: b.State}
	uld := map[int]bool{} // an air consolidation's ULDs: their build-ups' cargo is loaded, their units are no containers
	for _, u := range b.LoadUnits {
		uld[u.UnitNo] = u.Kind == phyapi.LoadUnitULD
	}
	for _, h := range b.Houses {
		facts := fin.HouseFacts{ShipmentID: h.ShipmentID, Packs: h.Packs, GrossWeight: h.GrossWeight, Volume: h.Volume,
			LoadedPacks: h.LoadedPacks, LoadedGrossWeight: h.LoadedGrossWeight, LoadedVolume: h.LoadedVolume, LastLoadedAt: h.LastLoadedAt}
		for _, u := range h.Units {
			if uld[u.UnitNo] {
				continue
			}
			facts.Units = append(facts.Units, fin.HouseUnitFacts{UnitNo: u.UnitNo, LoadedPacks: u.LoadedPacks, LoadedGrossWeight: u.LoadedGrossWeight,
				LoadedVolume: u.LoadedVolume})
		}
		if t := h.TakenBack; t != nil { // pieces taken back from the carrier after the tender (PHY V2.113)
			facts.TakenBack = &fin.TakenBackFacts{Packs: t.Packs, GrossWeight: t.GrossWeight, Volume: t.Volume, TakenBy: append([]string(nil), t.TakenBy...),
				LastAt: t.LastAt.UTC(), CutBy: t.CutBy, CutAt: t.CutAt.UTC()}
		}
		out.Houses = append(out.Houses, facts)
	}
	// The load units and the houses' unit loads are what the container methods (CONTAINER_COUNT and TEU) read: the
	// containers only; an air consolidation's planned ULDs (V2.121) take no part in FIN's figures before its costs are
	// apportioned by ULD.
	for _, u := range b.LoadUnits {
		if u.Status == phyapi.UnitStatusRemoved || u.Kind == phyapi.LoadUnitULD {
			continue
		}
		out.LoadUnits = append(out.LoadUnits, fin.LoadUnitFacts{UnitNo: u.UnitNo, TypeCode: u.TypeCode, TEUTenths: u.TEUTenths, Status: u.Status,
			ExecutionID: u.ExecutionID, ExecutionState: u.ExecutionState, ExecutionRevision: u.ExecutionRevision})
	}
	for _, l := range b.PackingLists {
		if uld[l.UnitNo] {
			continue
		}
		facts := fin.UnitPackingListFacts{UnitNo: l.UnitNo, ExecutionID: l.ExecutionID, ExecutionState: l.ExecutionState, Digest: l.Digest}
		for _, r := range l.Reworks {
			facts.Reworks = append(facts.Reworks, fin.ReworkFacts{No: r.ReworkNo, AskedBy: r.AskedBy, End: r.End, EndedAt: r.EndedAt})
		}
		out.PackingLists = append(out.PackingLists, facts)
	}
	for _, g := range b.GivenUpStuffings {
		facts := fin.GivenUpStuffingFacts{UnitNo: g.UnitNo, ExecutionID: g.ExecutionID}
		for _, r := range g.Reworks {
			facts.Reworks = append(facts.Reworks, fin.ReworkFacts{No: r.ReworkNo, AskedBy: r.AskedBy, End: r.End, EndedAt: r.EndedAt})
		}
		out.GivenUpStuffings = append(out.GivenUpStuffings, facts)
	}
	for _, f := range b.FormerHouses {
		out.FormerHouses = append(out.FormerHouses, fin.FormerHouseFacts{ShipmentID: f.ShipmentID, End: f.End, TransferredTo: f.TransferredTo,
			Reason: f.Reason, EndedBy: f.EndedBy, EndedAt: f.EndedAt, EndedEnteredAt: f.EndedEnteredAt, ReworkFrom: f.ReworkFrom, ReworkExecutionID: f.ReworkExecutionID,
			ReworkNo: f.ReworkNo, ReworkUnitNo: f.ReworkUnitNo, ReworkAskedBy: f.ReworkAskedBy})
	}
	return out, nil
}
