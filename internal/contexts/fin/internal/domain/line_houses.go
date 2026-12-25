package domain

import (
	"maps"
	"slices"
)

// LineHouses are the houses a preview of a cost line made now takes up (since V2.191; its review, M2, M3 and L6), by the
// rules the apportionment itself applies, so that who reads them can fill a preview FIN accepts.
type LineHouses struct {
	LineNo int
	// InScope are the live houses with cargo in the line's scope (every live house, for the whole consolidation), in
	// shipment order: those that take part when every house does. LeftOut are the ones among them that a preview naming
	// none keeps out, because the line's latest apportionment left them out.
	InScope, LeftOut []string
	// TakenBack are the houses taken back off the scope of a line never apportioned, with nobody left in it: finance
	// states who bears its cost (each share a reference). Moved are the houses that left the line's load unit and are
	// still in the consolidation, with the share each held: finance may state who bears it, and it follows the cargo that
	// remains in the unit otherwise.
	TakenBack, Moved []FormerShare
}

// LineHouses are the houses of each cost line of an open pool; none for a closed one, which is not previewed.
func (p *ConsolCostPool) LineHouses(basis CostBasis) []LineHouses {
	if p.state.State != PoolOpen {
		return nil
	}
	houses := slices.Clone(basis.Houses)
	slices.SortFunc(houses, func(a, b HouseFacts) int { return cmpString(a.ShipmentID, b.ShipmentID) })
	out := make([]LineHouses, 0, len(p.state.Lines))
	for _, l := range p.state.Lines {
		v, scope, in := LineHouses{LineNo: l.No}, l.Scope(), map[string]HouseFacts{}
		for _, h := range houses {
			if f, ok := scopeFacts(h, scope); ok || !scope.part() {
				in[h.ShipmentID], v.InScope = f, append(v.InScope, h.ShipmentID)
			}
		}
		var left map[string]bool
		var err error
		if scope.part() {
			left, err = p.carriedLeftOutOfUnit(l.No, in)
		} else {
			left, err = p.carriedLeftOut(l.No, houses)
		}
		if err != nil { // every house still live was left out: a preview naming none is refused
			v.LeftOut = slices.Clone(v.InScope)
		} else if len(left) > 0 {
			v.LeftOut = slices.Sorted(maps.Keys(left))
		}
		back := p.emptiedScopeShares(l.No, basis)
		for _, ship := range slices.Sorted(maps.Keys(back)) {
			f, _ := p.leftOn(l.No, basis, ship)
			v.TakenBack = append(v.TakenBack, FormerShare{LineNo: l.No, Share: back[ship], House: f})
		}
		moved := p.movedOutOfUnit(l.No, basis)
		for _, ship := range slices.Sorted(maps.Keys(moved)) {
			if m := moved[ship]; m.share.Used { // the others bear an attribution in force, which the line's apportionment tells
				v.Moved = append(v.Moved, FormerShare{LineNo: l.No, Share: m.share, House: FormerHouseFacts{ShipmentID: ship, EndedAt: m.departedAt}})
			}
		}
		out = append(out, v)
	}
	return out
}
