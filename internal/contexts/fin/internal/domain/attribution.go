package domain

import (
	"errors"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strings"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// FIN V2.93: finance attributes a departed house's former share of the original consolidation's costs (step 6b of "a
// house leaves a sealed container"). A house PHY lists among the former houses of a consolidation that holds a used
// share on a line's apportionment in force has a former share on that line: it is pending finance's confirmation,
// outside the house's profit, until an apportionment of the line attributes it. An attribution is stated inside the
// preview of the line, for each former house: the house's re-routing loss (a cost its own job bears), the
// consolidation's exception cost (with who is responsible, or PENDING while that is not established) and a voucher.
// What remains of the line's cost is divided over the live houses by the line's method; with no live house it is to be
// allocated on the line.

// Who is responsible for a consolidation's exception cost. PENDING is a cost whose cause is not established yet: it is
// settled on the consolidation and does not stop the close.
const (
	PartyCarrier       = "CARRIER"
	PartyWarehouse     = "WAREHOUSE"
	PartyOwnOperations = "OWN_OPERATIONS"
	PartyPending       = "PENDING"
)

func validParty(party string) bool {
	switch party {
	case PartyCarrier, PartyWarehouse, PartyOwnOperations, PartyPending:
		return true
	}
	return false
}

var (
	ErrJobBearsPoolCost     = fmt.Errorf("fin: FIN_JOB_BEARS_POOL_COST: a freight job that bears a share or a re-routing loss of a consol cost pool is not cancelled")
	ErrAttributionMissing   = fmt.Errorf("fin: FIN_ATTRIBUTION_MISSING: a line holds a former share of a house that left and nobody has stated who bears it")
	ErrAttributionConfirmer = fmt.Errorf("fin: FIN_ATTRIBUTION_CONFIRMER: the person who asked for the rework that unloaded a house, or who ended its place in the consolidation, does not confirm who bears its former share; another finance user submits")
	ErrHouseNotLeft         = fmt.Errorf("fin: FIN_HOUSE_NOT_LEFT: an attribution says who bears the part of a house that left the consolidation or the line's container, and this one is there")
	// ErrAttributionReconfirm is a carried attribution that cannot be carried as it is (since V2.98): F9 RECONFIRM asks for
	// it to be stated again because its line's cost changed, or F9 KEEP_RATIO cannot scale it because the line's cost
	// then or now is not above 0, or the amounts carried no longer fit the cost.
	ErrAttributionReconfirm = fmt.Errorf("fin: FIN_ATTRIBUTION_RECONFIRM: an attribution carried from an earlier apportionment of the line cannot be carried as it is, because the line's cost has changed; state it again in the preview of the line")
)

// voucherNeeded tells whether an attribution needs a voucher: every one does, except under F3 ONLY_WHEN_AMOUNT_MOVES
// one that puts no amount on the house's job or on the consolidation (loss 0 and exception cost 0), which gives the
// whole former share to the cargo that remains. A voucher given is always checked. A correction, one that replaces a
// different attribution in force, always needs its voucher, whatever F3 says; attribute checks that where it knows the
// attribution in force.
func voucherNeeded(rules RuleSettings, a AttributionInput) bool {
	return rules.F3 != F3OnlyWhenAmountMoves || a.Loss > 0 || a.Exception > 0
}

// voucherStated tells whether the voucher of an attribution is as the rules ask: a text, or empty when none is needed.
func voucherStated(rules RuleSettings, a AttributionInput) bool {
	return text(a.Voucher) || (a.Voucher == "" && !voucherNeeded(rules, a))
}

// voucherWayOut is the way out of a refused voucher: state one; and what F3 would not ask for.
func voucherWayOut(rules RuleSettings, a AttributionInput) string {
	if voucherNeeded(rules, a) {
		return "; state a voucher of at most 500 characters"
	}
	return "; a voucher given is at most 500 characters (an attribution that moves no amount needs none under F3 ONLY_WHEN_AMOUNT_MOVES)"
}

// AttributionInput is what finance states for one house that left a consolidation on one cost line, in the line's
// currency: the house's re-routing loss, the consolidation's exception cost with the party responsible for it (empty
// when the exception cost is zero) and a free reference, the voucher (required) and a reason (required when it replaces
// a different attribution in force: a correction).
type AttributionInput struct {
	LineNo         int
	ShipmentID     string
	Loss           int64
	Exception      int64
	Party          string
	PartyReference string
	Voucher        string
	Reason         string
}

// Attribution is the attribution of one house on one line under an apportionment: the loss and the exception cost in
// the line's currency and in the functional currency (the line's local cost divided by the same largest remainder as
// the shares, in proportion to the amounts in the line's currency), the voucher and the reason, the job that bears the
// loss and the house's departure as its business date. Carried is true for one an earlier apportionment of the line
// stated that this one carries forward. ByDefault is true for one nobody stated, which F8 DEFAULT_TO_REMAINING made for
// a house that held a former share (loss 0, exception cost 0, no party, no voucher; since V2.98). ByRatio is true for a
// carried one whose loss and exception cost F9 KEEP_RATIO scaled to the line's cost (since V2.98), never for one stated.
type Attribution struct {
	ShipmentID     string
	JobID          string
	Loss           int64
	LossLocal      int64
	Exception      int64
	ExceptionLocal int64
	Party          string
	PartyReference string
	Voucher        string
	Reason         string
	DepartedAt     time.Time
	Carried        bool
	ByDefault      bool
	ByRatio        bool
}

// FormerShare is a former house's used share on a line's apportionment in force: pending finance's confirmation.
type FormerShare struct {
	LineNo int
	Share  Share
	House  FormerHouseFacts
}

// EndTakenBack is the end of a house that left the consolidation in part (since V2.113): pieces of it were taken back
// from the carrier after the tender of its air consolidation (the airline offloaded them and the forwarder re-plans them
// on another master as a shipment of their own). The house stays live; the part of its share for what was taken back
// is a former share.
const EndTakenBack = "TAKEN_BACK"

// Left is the house that left the consolidation, wholly (Former) or in part (a live house PHY reports pieces of as
// taken back from the carrier: End EndTakenBack, EndedBy who cut it to the pieces that flew, empty until someone has,
// and EndedAt when the latest pieces were taken back): those finance attributes a former share of.
func (b CostBasis) Left(shipment string) (FormerHouseFacts, bool) {
	if f, ok := b.Former(shipment); ok {
		return f, true
	}
	if t := b.takenBack(shipment); t != nil {
		return FormerHouseFacts{ShipmentID: shipment, End: EndTakenBack, EndedBy: t.CutBy, EndedAt: t.LastAt}, true
	}
	return FormerHouseFacts{}, false
}

// takenBack is what PHY reports taken back from the carrier of a live house; nil when nothing.
func (b CostBasis) takenBack(shipment string) *TakenBackFacts {
	for _, h := range b.Houses {
		if h.ShipmentID == shipment {
			return h.TakenBack
		}
	}
	return nil
}

// Former is the house PHY lists as having left the consolidation, if it does.
func (b CostBasis) Former(shipment string) (FormerHouseFacts, bool) {
	for _, f := range b.FormerHouses {
		if f.ShipmentID == shipment {
			return f, true
		}
	}
	return FormerHouseFacts{}, false
}

// formerSharesOf are the used shares of an apportioned line that belong to houses the basis lists as former houses and
// bear something, and (since V2.113) the parts of used shares for pieces taken back from the carrier since the share
// was divided (takenBackPart), less what the line's cost fell since it was apportioned (the airline corrected its charge
// to what flew: in the owner's scenario 2 there is then no share to attribute): those pending finance's confirmation, in
// share order. The fall is divided over the parts in proportion, rounded down, the minor units left one by one in share
// order; a part it covers is not pending.
func (p *ConsolCostPool) formerSharesOf(la LineApportionment, basis CostBasis) []Share {
	var out []Share
	var parts []int
	for _, s := range la.Shares {
		if !s.Used || s.Amount <= 0 {
			continue
		}
		if _, former := basis.Former(s.ShipmentID); former {
			out = append(out, s)
		} else if part, ok := p.takenBackPart(la, s, basis); ok {
			parts = append(parts, len(out))
			out = append(out, part)
		}
	}
	if len(parts) == 0 {
		return out
	}
	// the fall since the earliest of the parts' houses' latest take-back: a revision made before it is no correction for it
	at := func(ship string) time.Time { // what was taken back off the line's scope (since V2.131)
		if t := p.takenBackOn(la.LineNo, basis, ship); t != nil {
			return t.LastAt
		}
		return time.Time{}
	}
	since := at(out[parts[0]].ShipmentID)
	for _, i := range parts[1:] {
		if when := at(out[i].ShipmentID); when.Before(since) {
			since = when
		}
	}
	cost, _ := p.LineCost(la.LineNo)
	fell := p.lineCostAt(la.LineNo, since) - cost
	if fell <= 0 {
		return out
	}
	var sum int64
	for _, i := range parts {
		sum += out[i].Amount
	}
	cuts := make([]int64, len(parts))
	given := int64(0)
	for k, i := range parts {
		cuts[k] = min(partOf(min(fell, sum), out[i].Amount, sum), out[i].Amount)
		given += cuts[k]
	}
	for k := 0; given < min(fell, sum); k = (k + 1) % len(parts) {
		if out[parts[k]].Amount > cuts[k] {
			cuts[k]++
			given++
		}
	}
	gone := map[int]bool{}
	for k, i := range parts {
		left := out[i].Amount - cuts[k]
		out[i].Local = partOf(out[i].Local, left, out[i].Amount)
		out[i].Amount = left
		gone[i] = left == 0
	}
	kept := out[:0]
	for i, s := range out {
		if !gone[i] {
			kept = append(kept, s)
		}
	}
	return kept
}

// lineCostAt is the cost of a line, in its currency, under its latest version made at or before at (the first version
// when none was).
func (p *ConsolCostPool) lineCostAt(lineNo int, at time.Time) int64 {
	versions := p.state.Lines[lineNo-1].Versions
	cost := versions[0].Amount.Minor
	for _, v := range versions {
		if !v.At.After(at) {
			cost = v.Amount.Minor
		}
	}
	return cost
}

// takenBackPart is the part of a used share for pieces of the house taken back from the carrier since the share was
// divided (since V2.113): the share in the proportion, under the line's method, of what was taken back since (what PHY
// reports taken back now, less what the share had seen, Share.TakenBack) to the quantity the share was divided on, at
// most all of it, rounded down; its quantity is what was taken back since. A house with nothing taken back since, or a
// line divided by a method a take-back does not change, has none.
func (p *ConsolCostPool) takenBackPart(la LineApportionment, s Share, basis CostBasis) (Share, bool) {
	i := slices.IndexFunc(basis.Houses, func(h HouseFacts) bool { return h.ShipmentID == s.ShipmentID })
	if i < 0 || s.Quantity <= 0 {
		return Share{}, false
	}
	var scope LineScope
	if line := p.state.Lines[la.LineNo-1]; la.LineVersion >= 1 && la.LineVersion <= len(line.Versions) {
		scope = line.Versions[la.LineVersion-1].Scope()
	}
	if t := p.takenBackOn(la.LineNo, basis, s.ShipmentID); scope.part() && t != nil && !cargoIn(basis.Houses[i], scope) {
		// nothing of the house is left in the ULD's or the loose cargo's scope and pieces of it were taken back off it: all
		// its share was for them, whatever the line's method (the audit of V2.132, check 17); there a house with nothing in
		// the scope is never used again, so its share cannot pend twice (the review of V2.132, M2)
		return s, s.Amount > 0
	}
	var rule MeasureRule
	if la.Method == MethodChargeable {
		var err error
		if rule, err = p.ruleOf(la.MeasureRule); err != nil {
			return Share{}, false // the store reads every rule with the pool: a rule unknown is a record no FIN wrote
		}
	}
	// what was taken back off the line's scope (since V2.131; the whole house for the whole consolidation)
	since := takenBackQuantity(la.Method, p.state.Mode, rule, scopeView(basis.Houses[i], scope)) - s.TakenBack
	if since <= 0 {
		return Share{}, false
	}
	part := s
	part.Quantity = min(since, s.Quantity)
	part.Amount, part.Local = partOf(s.Amount, part.Quantity, s.Quantity), partOf(s.Local, part.Quantity, s.Quantity)
	return part, part.Amount > 0
}

// cargoIn says whether the house has cargo in the scope: loaded in its unit or loose, or loaded at all for the whole
// consolidation (since V2.132).
func cargoIn(h HouseFacts, s LineScope) bool {
	if s.part() {
		_, in := scopeFacts(h, s)
		return in
	}
	return h.LoadedPacks > 0
}

// takenBackQuantity is what the pieces PHY reports taken back from the carrier of a house took off its quantity under
// a line's method (since V2.113): the quantity of the house loaded with them less its quantity loaded now, so that under
// CHARGEABLE it is what the house's chargeable weight fell by (the pieces' own chargeable weight can be more), and
// successive take-backs add up. Zero when nothing was taken back, outside an air pool (the owner's decision covers air),
// and for a method a take-back does not change: per shipment (the house is still one shipment), by revenue, by hand,
// retained, and the container methods.
func takenBackQuantity(method, mode string, rule MeasureRule, h HouseFacts) int64 {
	t := h.TakenBack
	if t == nil || mode != PoolModeAir || !slices.Contains([]string{MethodPieces, MethodGrossWeight, MethodVolume, MethodChargeable}, method) {
		return 0
	}
	g, errG := grams(h.LoadedGrossWeight)
	gb, errGB := grams(t.GrossWeight)
	cc, errC := cubicCm(h.LoadedVolume)
	cb, errCB := cubicCm(t.Volume)
	if errors.Join(errG, errGB, errC, errCB) != nil {
		return 0
	}
	loaded := func(packs, g, cc int64) HouseFacts {
		return HouseFacts{ShipmentID: h.ShipmentID, LoadedPacks: packs, LoadedGrossWeight: kernel.Quantity{Unit: "GRM", Amount: g},
			LoadedVolume: kernel.Quantity{Unit: "CMQ", Amount: cc}}
	}
	q, _, err := methodQuantities(method, rule, BasisActual, []HouseFacts{loaded(h.LoadedPacks+t.Packs, g+gb, cc+cb), loaded(h.LoadedPacks, g, cc)}, nil)
	if err != nil {
		return 0 // nothing measured under the method: methodQuantities refuses a basis of nothing
	}
	return max(q[0]-q[1], 0)
}

// takenBackAtRisk is the amount an attribution of a house with pieces taken back answers, in the functional currency,
// which F1's threshold reads (since V2.113): the parts of the house's shares on the line for what was taken back, each
// counted where an apportionment's share saw more of it than the share before it under the same method, and last the
// part pending now on the share in force, which the preview answers; before any fall of the line's cost, so the amount
// at risk is never understated. found is false when no part was answered, or when the line's method changed at an
// apportionment that saw a take-back (what it answered is not known in one unit).
func (p *ConsolCostPool) takenBackAtRisk(preview LineApportionment, shipment string, basis CostBasis) (total int64, found bool) {
	var prev *Share
	var prevLA LineApportionment
	unknown := false
	for _, a := range p.state.Apportionments {
		for _, la := range a.Lines {
			i := slices.IndexFunc(la.Shares, func(s Share) bool { return s.ShipmentID == shipment })
			if la.LineNo != preview.LineNo || i < 0 {
				continue
			}
			s := la.Shares[i]
			switch {
			case prev != nil && la.Method == prevLA.Method && s.TakenBack > prev.TakenBack:
				total += partOf(prev.Local, min(s.TakenBack-prev.TakenBack, prev.Quantity), prev.Quantity)
				found = true
			case prev != nil && la.Method != prevLA.Method && s.TakenBack > 0:
				unknown = true
			}
			prev, prevLA = nil, la
			if s.Used && s.Amount > 0 && s.Quantity > 0 {
				prev = &s
			}
		}
	}
	if prev != nil {
		if part, ok := p.takenBackPart(prevLA, *prev, basis); ok {
			total += part.Local
			found = true
		}
	}
	return total, found && !unknown
}

// atRisk is the amount an attribution answers in the functional currency, which F1's threshold reads: the former share
// (formerShareLocal), or for a house with pieces taken back the parts for them (takenBackAtRisk).
func (p *ConsolCostPool) atRisk(la LineApportionment, a Attribution, f FormerHouseFacts, basis CostBasis) (int64, bool) {
	if f.End == EndTakenBack {
		return p.takenBackAtRisk(la, a.ShipmentID, basis)
	}
	return p.formerShareLocal(la.LineNo, a)
}

// partOf is amount × of / whole, rounded down.
func partOf(amount, of, whole int64) int64 {
	v := new(big.Int).Mul(big.NewInt(amount), big.NewInt(of))
	return v.Quo(v, big.NewInt(whole)).Int64()
}

// FormerShares are the former shares pending on the pool's lines: those of the latest apportionment of each line.
func (p *ConsolCostPool) FormerShares(basis CostBasis) []FormerShare {
	var out []FormerShare
	for _, l := range p.state.Lines {
		if _, la, ok := p.SharesOfLine(l.No); ok {
			for _, s := range p.formerSharesOf(la, basis) {
				f, _ := p.leftOn(l.No, basis, s.ShipmentID)
				out = append(out, FormerShare{LineNo: l.No, Share: s, House: f})
			}
		}
	}
	return out
}

// HousesToAttribute are the houses PHY lists as former houses that hold a former share, or an attribution in force, on
// one of the pool's lines: those whose job may have to bear a loss, in shipment order.
func (p *ConsolCostPool) HousesToAttribute(basis CostBasis) []string {
	held := map[string]bool{}
	for _, l := range p.state.Lines {
		for ship := range p.emptiedScopeShares(l.No, basis) { // since V2.131
			held[ship] = true
		}
		if _, la, ok := p.SharesOfLine(l.No); ok {
			for _, s := range p.formerSharesOf(la, basis) {
				held[s.ShipmentID] = true
			}
			for _, a := range la.Attributions {
				if _, former := p.leftOn(l.No, basis, a.ShipmentID); former {
					held[a.ShipmentID] = true
				}
			}
		}
	}
	return slices.Sorted(maps.Keys(held))
}

// emptiedScopeShares are, for an air consolidation's line of a ULD or of the loose cargo that was never apportioned and
// has no house left in its scope, the houses PHY reports taken back off that scope (live, or that left since): who may
// bear its cost (since V2.131; 验收标准 八.8 3: the houses' loss or the consolidation's exception cost, with a voucher;
// else it stays to be allocated and the close waits). Each share is the line's cost in the proportion of the pieces
// taken back (a reference: finance states the amounts), on their own measures, never what remains (八.8 2).
func (p *ConsolCostPool) emptiedScopeShares(lineNo int, basis CostBasis) map[string]Share {
	if lineNo < 1 || lineNo > len(p.state.Lines) || p.state.Mode != PoolModeAir {
		return nil
	}
	scope := p.state.Lines[lineNo-1].Scope()
	if _, _, apportioned := p.SharesOfLine(lineNo); !scope.part() || apportioned {
		return nil
	}
	var ships []string
	var packs []int64
	for _, h := range basis.Houses {
		if _, in := scopeFacts(h, scope); in {
			return nil // the cargo there bears it
		}
		if t := scopeTakenBack(h, scope); t != nil {
			ships, packs = append(ships, h.ShipmentID), append(packs, t.Packs)
		}
	}
	for _, f := range basis.FormerHouses {
		if t := scopeTakenBack(HouseFacts{ShipmentID: f.ShipmentID, UnitTakeBacks: f.UnitTakeBacks}, scope); t != nil {
			ships, packs = append(ships, f.ShipmentID), append(packs, t.Packs)
		}
	}
	if len(ships) == 0 {
		return nil
	}
	cost, local := p.LineCost(lineNo)
	amounts, errA := split(cost, packs)
	locals, errL := split(local, packs)
	out := map[string]Share{}
	for i, ship := range ships {
		s := Share{No: i + 1, ShipmentID: ship, Used: true, Quantity: packs[i], Unit: UnitPieces}
		if errA == nil && errL == nil {
			s.Amount, s.Local = amounts[i], locals[i]
		}
		out[ship] = s
	}
	return out
}

// alsoReconfirm is an error that is an ErrAttributionReconfirm too and keeps its own text: carried amounts that no
// longer fit the cost of their line are an invalid attribution, and one that has to be stated again.
type alsoReconfirm struct{ error }

func (e alsoReconfirm) Unwrap() error { return e.error }

func (alsoReconfirm) Is(target error) bool { return target == ErrAttributionReconfirm }

// stating is where an attribution in force was stated: the line's cost then, in its currency and in the functional
// currency, and the attribution as it was stated.
type stating struct {
	amount, local int64
	row           Attribution
	version       int // the line's version the stating apportionment divided (since V2.137)
}

// statingOf finds where the attribution in force of a house on a line was stated: the latest apportionment of the line
// that holds the house's attribution not carried, reached through the apportionments that carried it. If a link of that
// chain is missing (no command writes one; a raw write could), the attribution in force is read as stated by the
// apportionment in force.
func (p *ConsolCostPool) statingOf(lineNo int, shipment string, inForce LineApportionment, held Attribution) stating {
	for i := len(p.state.Apportionments) - 1; i >= 0; i-- {
		for _, la := range p.state.Apportionments[i].Lines {
			if la.LineNo != lineNo {
				continue
			}
			k := slices.IndexFunc(la.Attributions, func(x Attribution) bool { return x.ShipmentID == shipment })
			switch {
			case k < 0:
				return stating{inForce.Amount, inForce.Local, held, inForce.LineVersion}
			case !la.Attributions[k].Carried:
				return stating{la.Amount, la.Local, la.Attributions[k], la.LineVersion}
			}
		}
	}
	return stating{inForce.Amount, inForce.Local, held, inForce.LineVersion}
}

// finalPart is what a final match changed of a line's cost (since V2.137; the owner's nineteenth decision, M1): the
// carrier's final invoice turned the line's accrual into its actual cost, and a carried attribution follows that change by
// its ratio whatever F9 says; F9 governs only what a person changed of the cost by hand.
type finalPart struct {
	closed                bool  // a live final match closes the line now
	accrued, accruedLocal int64 // the accrual it closed: the line's latest version
	thenFinal             bool  // the attribution was stated at a final cost already: all its change since is the carrier's
	handChanged           bool  // a person changed the accrual since the attribution was stated
}

// finalPartOf reads what a final match changed of line no since an attribution was stated at then.
func (p *ConsolCostPool) finalPartOf(no int, then stating) finalPart {
	versions := p.state.Lines[no-1].Versions
	v := versions[len(versions)-1]
	if !p.consumed[no].Final || v.Status == StatusReleased {
		return finalPart{}
	}
	f := finalPart{closed: true, accrued: v.Amount.Minor, accruedLocal: v.Local}
	if then.version < 1 || then.version > len(versions) { // no version to read (no command writes one): the cost stated stands for it
		f.handChanged = f.accrued != then.amount || f.accruedLocal != then.local
		return f
	}
	// a cost above or below the accrual the stating apportionment divided was a final cost already; by its amount alone, as
	// a partial match at an accounting rate other than the accrual's moves the local cost and never the amount
	at := versions[then.version-1]
	f.thenFinal = at.Status != StatusReleased && then.amount != at.Amount.Minor
	// a person changed the accrual since: the version the final match closed is not, in its amounts, the one stated against
	f.handChanged = !f.thenFinal && (v.Amount.Minor != at.Amount.Minor || v.Local != at.Local)
	return f
}

// byHand reports whether a person changed the line's cost since the attribution was stated at then, its cost now being
// cost: the change F9 governs. Without a final match since, every change is; with one, the change of the accrual it
// closed from the one the attribution was stated against.
func (f finalPart) byHand(then stating, cost, local int64) bool {
	if !f.closed {
		return cost != then.amount || local != then.local
	}
	return f.handChanged
}

// carry is what an apportionment of a line takes of an attribution in force that nobody states again (F9, since
// V2.98). Whatever the setting, an attribution is carried while the line's cost, in its currency and in the functional
// currency, is what it was when the attribution was stated. When a person changed the cost, KEEP_AMOUNT carries its
// amounts as they are; KEEP_RATIO takes the loss and the exception cost each as the amount stated times the line's cost
// now over its cost then, to the nearest minor unit (a half away from zero), always from the apportionment that stated it
// and never from an earlier rescale, so that a line back at its cost then gives the amounts stated; RECONFIRM refuses.
// When the carrier's final invoice changed it (since V2.137; the owner's nineteenth decision, M1), the change from the
// accrual it closed to the actual cost is carried by its ratio whatever F9 says: the amounts F9 gives at the accrual
// (as stated, under KEEP_AMOUNT, or scaled to it, under KEEP_RATIO), times the cost now over the accrual, again from the
// apportionment that stated them. The local amounts are divided by the caller as for any attribution.
func (p *ConsolCostPool) carry(rules RuleSettings, lineNo int, currency kernel.CurrencyCode, held Attribution, then stating, changed bool, cost, local int64,
	final finalPart) (Attribution, error) {
	// the mark of a rescale belongs to the apportionment that rescales: a row carried by amount is not marked, whatever it was
	held.Carried, held.ByRatio = true, false
	functional := p.state.FunctionalCurrency
	byHand := final.byHand(then, cost, local)
	handCost, handLocal := cost, local // what the change by hand ends at: the accrual a final match closed since, or the cost now
	if final.closed && !final.thenFinal {
		handCost, handLocal = final.accrued, final.accruedLocal
	}
	switch {
	case rules.F9 == F9Reconfirm && byHand:
		return Attribution{}, fmt.Errorf("%w: the cost of line %d was %s (%s local) when the attribution of house %s was stated and is %s (%s local) now, and F9 RECONFIRM asks for "+
			"it to be confirmed again: state the attribution of house %s on line %d again in the preview of the line (a restatement equal to the one in force needs no reason, "+
			"and is a confirmation like any other)", ErrAttributionReconfirm, lineNo, money(currency, then.amount), money(functional, then.local), held.ShipmentID,
			money(currency, handCost), money(functional, handLocal), held.ShipmentID, lineNo)
	case rules.F9 == F9KeepRatio && byHand && (then.amount <= 0 || handCost <= 0):
		return Attribution{}, fmt.Errorf("%w: the cost of line %d was %s when the attribution of house %s was stated and is %s now, and F9 KEEP_RATIO needs a cost above 0 on both: "+
			"state the attribution of house %s on line %d again in the preview of the line", ErrAttributionReconfirm, lineNo, money(currency, then.amount), held.ShipmentID,
			money(currency, handCost), held.ShipmentID, lineNo)
	case final.closed && changed:
		// the carrier's final invoice: by its ratio, from the cost the amounts F9 gives stand at
		from := final.accrued // KEEP_AMOUNT over a change by hand: the amounts stated stand at the accrual
		if rules.F9 == F9KeepRatio || final.thenFinal || !byHand {
			from = then.amount // scaled from the cost stated straight to the cost now (no rounding twice)
		}
		if from <= 0 || cost <= 0 {
			return Attribution{}, fmt.Errorf("%w: the carrier's final invoice made the cost of line %d %s, from %s when the attribution of house %s was stated; its ratio needs a "+
				"cost above 0 on both: state the attribution of house %s on line %d again in the preview of the line", ErrAttributionReconfirm, lineNo, money(currency, cost),
				money(currency, from), held.ShipmentID, held.ShipmentID, lineNo)
		}
		held.Loss, held.Exception, held.ByRatio = scaled(then.row.Loss, from, cost), scaled(then.row.Exception, from, cost), from != cost
	case rules.F9 == F9KeepRatio:
		held.Loss, held.Exception, held.ByRatio = then.row.Loss, then.row.Exception, changed
		if changed {
			held.Loss, held.Exception = scaled(then.row.Loss, then.amount, cost), scaled(then.row.Exception, then.amount, cost)
		}
	}
	return held, nil
}

// scaled is amount times now over then, to the nearest whole unit, a half away from zero (amount is not below 0, then
// and now are above it).
func scaled(amount, then, now int64) int64 {
	q, r := new(big.Int).QuoRem(new(big.Int).Mul(big.NewInt(amount), big.NewInt(now)), big.NewInt(then), new(big.Int))
	if r.Lsh(r, 1).Cmp(big.NewInt(then)) >= 0 {
		q.Add(q, big.NewInt(1))
	}
	return q.Int64()
}

// movedHouse is a house still in the consolidation that left the container of a line of one container (since V2.104):
// the share it held on the line's apportionment in force (used, in the container then), and when it left.
type movedHouse struct {
	share      Share
	departedAt time.Time
}

// movedOutOfUnit is, for a line of one container, the live houses that are not loaded in the container now and either
// took part in the line's apportionment in force while they were in it, or bear an attribution in force on it: those
// finance may attribute (a loss of the house's own job, or an exception cost of the consolidation, with a voucher),
// and whose share otherwise follows the cargo that remains in the container. A line whose apportionment in force
// divided it for another container (it was moved) has none: it is apportioned anew. Their departure is the end of
// the latest rework of the line's container, or, without one, when the house was last loaded.
func (p *ConsolCostPool) movedOutOfUnit(lineNo int, basis CostBasis) map[string]movedHouse {
	out := map[string]movedHouse{}
	if lineNo < 1 || lineNo > len(p.state.Lines) {
		return out
	}
	line := p.state.Lines[lineNo-1]
	scope, unitNo := line.Scope(), line.LoadUnitNo() // a ULD, or the loose cargo, too (since V2.131)
	_, la, ok := p.SharesOfLine(lineNo)
	if !scope.part() || !ok || la.LineVersion < 1 || la.LineVersion > len(line.Versions) || line.Versions[la.LineVersion-1].Scope() != scope {
		return out
	}
	var ended time.Time
	for _, l := range basis.PackingLists {
		if l.UnitNo == unitNo {
			for _, r := range l.Reworks {
				if r.EndedAt.After(ended) {
					ended = r.EndedAt
				}
			}
		}
	}
	live := map[string]HouseFacts{}
	for _, h := range basis.Houses {
		live[h.ShipmentID] = h
	}
	gone := func(ship string) (HouseFacts, bool) {
		h, isLive := live[ship]
		if !isLive {
			return HouseFacts{}, false
		}
		_, in := scopeFacts(h, scope)
		// pieces taken back off the scope make it a house that left by a take-back (its part is finance's, under F8), not one
		// whose share follows the cargo that remains (since V2.131; the review of V2.131, H3)
		return h, !in && scopeTakenBack(h, scope) == nil
	}
	departure := func(h HouseFacts) time.Time {
		if !ended.IsZero() {
			return ended.UTC()
		}
		return h.LastLoadedAt.UTC()
	}
	for _, s := range la.Shares {
		if h, left := gone(s.ShipmentID); left && s.Used && s.InUnit != nil && *s.InUnit {
			out[s.ShipmentID] = movedHouse{share: s, departedAt: departure(h)}
		}
	}
	for _, a := range la.Attributions {
		if _, former := basis.Former(a.ShipmentID); former {
			continue
		}
		if _, left := gone(a.ShipmentID); left {
			if _, seen := out[a.ShipmentID]; !seen {
				out[a.ShipmentID] = movedHouse{share: Share{ShipmentID: a.ShipmentID, JobID: a.JobID}, departedAt: a.DepartedAt.UTC()}
			}
		}
	}
	return out
}

// lineAttributions is what a preview gives a line: the attributions it carries and the cost left after them, in the
// line's currency and in the functional currency.
type lineAttributions struct {
	rows           []Attribution
	remainder      int64
	remainderLocal int64
}

// attribute reads the attributions of the lines of a preview. For each house that left the consolidation and holds a
// former share on the line, or an attribution in force on it, the attribution stated for it is taken; with none stated
// the one in force is carried forward (since V2.98 as F9 says when the line's cost changed since it was stated), and
// with none in force either the preview is refused, or under F8 DEFAULT_TO_REMAINING the house is attributed nothing by
// default. A stated attribution equal to the one in force is the one in force (carried), except under F9 RECONFIRM on a
// line whose cost changed, where it is recorded as stated. An attribution in force of a house PHY does not list as a
// former house any more (it is attached again) is not carried: the house takes its share of the line as the others do.
// What remains of the line's cost after the losses and the exception costs is the remainder; the local amounts divide
// the line's local cost over the remainder and each loss and exception cost by largest remainder.
func (p *ConsolCostPool) attribute(in ApportionInput, basis CostBasis, lineNos []int) (map[int]lineAttributions, error) {
	stated := map[int]map[string]AttributionInput{}
	for _, a := range in.Attributions {
		switch {
		case !slices.Contains(lineNos, a.LineNo):
			return nil, fmt.Errorf("%w: an attribution names line %d, which the preview does not divide", ErrInvalid, a.LineNo)
		case stated[a.LineNo][a.ShipmentID].ShipmentID != "":
			return nil, fmt.Errorf("%w: house %s is attributed twice on line %d", ErrInvalid, a.ShipmentID, a.LineNo)
		case a.Loss < 0 || a.Exception < 0 || a.Loss > MaxAmount || a.Exception > MaxAmount:
			return nil, fmt.Errorf("%w: the loss and the exception cost of house %s on line %d are not below 0 and at most %d minor units", ErrInvalid,
				a.ShipmentID, a.LineNo, MaxAmount)
		case (a.Exception == 0) != (a.Party == "") || (a.Party != "" && !validParty(a.Party)):
			return nil, fmt.Errorf("%w: the exception cost of house %s on line %d names who is responsible (CARRIER, WAREHOUSE, OWN_OPERATIONS or PENDING), and only when it is not zero",
				ErrInvalid, a.ShipmentID, a.LineNo)
		case !voucherStated(in.Settings, a) || (a.PartyReference != "" && !text(a.PartyReference)) || (a.Reason != "" && !text(a.Reason)):
			return nil, fmt.Errorf("%w: the attribution of house %s on line %d names its voucher%s", ErrInvalid, a.ShipmentID, a.LineNo, voucherWayOut(in.Settings, a))
		}
		if _, former := p.leftOn(a.LineNo, basis, a.ShipmentID); !former {
			if _, moved := p.movedOutOfUnit(a.LineNo, basis)[a.ShipmentID]; !moved {
				return nil, fmt.Errorf("%w: house %s is not a house PHY reports as having left the consolidation (wholly, or in part when cut to what flew), nor one that left the container of line %d", ErrHouseNotLeft,
					a.ShipmentID, a.LineNo)
			}
		}
		if stated[a.LineNo] == nil {
			stated[a.LineNo] = map[string]AttributionInput{}
		}
		stated[a.LineNo][a.ShipmentID] = a
	}
	out := map[int]lineAttributions{}
	for _, no := range lineNos {
		cost, local := p.LineCost(no)
		versions := p.state.Lines[no-1].Versions
		currency := versions[len(versions)-1].Amount.Currency
		_, la, apportioned := p.SharesOfLine(no)
		pending := map[string]Share{}
		if apportioned {
			for _, s := range p.formerSharesOf(la, basis) {
				pending[s.ShipmentID] = s
			}
		}
		inForce := map[string]Attribution{}
		for _, a := range la.Attributions {
			inForce[a.ShipmentID] = a
		}
		moved := p.movedOutOfUnit(no, basis)
		for ship, m := range moved {
			if m.share.Used {
				pending[ship] = m.share
			}
		}
		if !apportioned { // a ULD, or the loose cargo, emptied before its line was ever apportioned (since V2.131; 八.8 3)
			for ship, s := range p.emptiedScopeShares(no, basis) {
				pending[ship] = s
			}
		}
		for _, ship := range slices.Sorted(maps.Keys(stated[no])) {
			if _, hold := pending[ship]; !hold {
				if _, hold = inForce[ship]; !hold {
					return nil, fmt.Errorf("%w: house %s holds no former share on line %d and no attribution in force on it", ErrInvalid, ship, no)
				}
			}
		}
		var rows []Attribution
		var carried bool
		// the houses that left the consolidation, then (since V2.104) those still in it that left the line's container: for
		// these an attribution is finance's choice, and with none stated or in force their share goes to the cargo that
		// remains in the container
		candidates := slices.Clone(basis.FormerHouses)
		for _, h := range basis.Houses { // the houses with pieces taken back (since V2.113): the part for them is finance's to attribute
			if f, back := p.leftOn(no, basis, h.ShipmentID); back && f.End == EndTakenBack { // off this line's scope (since V2.131)
				candidates = append(candidates, f)
			}
		}
		for _, ship := range slices.Sorted(maps.Keys(moved)) {
			candidates = append(candidates, FormerHouseFacts{ShipmentID: ship, EndedAt: moved[ship].departedAt})
		}
		for _, f := range candidates {
			share, owes := pending[f.ShipmentID]
			held, has := inForce[f.ShipmentID]
			a, isStated := stated[no][f.ShipmentID]
			if !owes && !has {
				continue
			}
			_, left := moved[f.ShipmentID]
			if left && !has && !isStated {
				continue // the share follows the cargo that remains in the container: no attribution
			}
			var then stating
			var changed, byHand bool
			var final finalPart
			if has {
				then = p.statingOf(no, f.ShipmentID, la, held)
				changed = cost != then.amount || local != then.local
				final = p.finalPartOf(no, then)
				byHand = final.byHand(then, cost, local)
			}
			equal := isStated && has && a.Loss == held.Loss && a.Exception == held.Exception && a.Party == held.Party &&
				a.PartyReference == held.PartyReference && a.Voucher == held.Voucher
			// pieces taken back from the carrier since the attribution in force (since V2.113): it answers what was taken back
			// before, so it is not carried over the part for them; a statement answers all that was taken back, and one equal to
			// the attribution in force is recorded as stated (the part goes to the cargo that remains)
			further := owes && has && f.End == EndTakenBack
			// a statement equal to the attribution in force is the one in force, carried; only under F9 RECONFIRM, once a
			// person has changed the line's cost, it is recorded as stated, a confirmation that is not a correction
			restated := equal && ((byHand && in.Settings.F9 == F9Reconfirm) || further)
			if equal && !restated {
				isStated = false
			}
			// under F8 DEFAULT_TO_REMAINING an attribution in force of nothing carried is what the default would give the part
			defaulted := held.Loss == 0 && held.Exception == 0 && in.Settings.F8 == F8DefaultToRemaining && !voucherNeeded(in.Settings, AttributionInput{})
			// a statement over a further part that only adds to the amounts in force answers the new part; one that changes what
			// was stated for the part before is a correction, with its reason and voucher
			adds := further && a.Loss >= held.Loss && a.Exception >= held.Exception && (held.Exception == 0 || a.Party == held.Party)
			switch {
			case further && !isStated && defaulted:
				// nobody stated it: the further part goes to the cargo that remains by default, a new row the bars apply to (not
				// the attribution in force carried)
				rows = append(rows, Attribution{ShipmentID: f.ShipmentID, JobID: held.JobID, DepartedAt: f.EndedAt.UTC(), ByDefault: true})
			case further && !isStated:
				return nil, fmt.Errorf("%w: line %d holds a further part of house %s of %d %s for pieces taken back from the carrier since its attribution in force; "+
					"state again who bears all that was taken back: the house's loss and the consolidation's exception cost, with a voucher, in the preview of the line",
					ErrAttributionMissing, no, f.ShipmentID, share.Amount, currency)
			case !isStated && has:
				row, err := p.carry(in.Settings, no, currency, held, then, changed, cost, local, final)
				if err != nil {
					return nil, err
				}
				carried = true
				rows = append(rows, row)
			case !isStated && in.Settings.F8 == F8DefaultToRemaining && !voucherNeeded(in.Settings, AttributionInput{}):
				// nobody stated it and none is in force: the house bears nothing and its whole former share goes to the cargo
				// that remains (or is to be allocated when no house is live)
				row := Attribution{ShipmentID: f.ShipmentID, JobID: share.JobID, DepartedAt: f.EndedAt.UTC(), ByDefault: true}
				if job := in.Jobs[f.ShipmentID]; job != "" {
					row.JobID = job
				}
				rows = append(rows, row)
			case !isStated:
				return nil, fmt.Errorf("%w: line %d holds a former share of house %s of %d %s (the loss it would bear by default, for reference); state who bears it: the house's loss and the consolidation's exception cost, with a voucher, in the preview of the line",
					ErrAttributionMissing, no, f.ShipmentID, share.Amount, currency)
			default:
				row := Attribution{ShipmentID: f.ShipmentID, JobID: share.JobID, Loss: a.Loss, Exception: a.Exception, Party: a.Party,
					PartyReference: a.PartyReference, Voucher: a.Voucher, Reason: a.Reason, DepartedAt: f.EndedAt.UTC()}
				if has {
					row.JobID = held.JobID
					if !restated && !adds { // a statement over a further part that only adds to the attribution in force is not a correction
						if !text(a.Reason) {
							return nil, fmt.Errorf("%w: the attribution of house %s on line %d replaces a different one in force; a correction states its reason", ErrInvalid,
								f.ShipmentID, no)
						}
						if !text(a.Voucher) { // a correction changes who bears an amount that was recorded with a voucher
							return nil, fmt.Errorf("%w: the attribution of house %s on line %d replaces a different one in force; a correction states its reason and its voucher "+
								"(F3 does not excuse it)", ErrInvalid, f.ShipmentID, no)
						}
					}
				}
				if job := in.Jobs[f.ShipmentID]; job != "" {
					row.JobID = job
				} else if a.Loss > 0 {
					return nil, fmt.Errorf("%w: house %s bears a loss on line %d and has no open job of the pool's legal entity", ErrPoolJobMissing, f.ShipmentID, no)
				}
				rows = append(rows, row)
			}
		}
		var taken int64
		for _, r := range rows {
			taken += r.Loss + r.Exception
		}
		if taken > cost {
			if carried {
				return nil, alsoReconfirm{fmt.Errorf("%w: the attributions of line %d (losses and exception costs of %d) exceed its cost of %d %s now; state them again", ErrInvalid, no,
					taken, cost, currency)}
			}
			return nil, fmt.Errorf("%w: the losses and exception costs of line %d (%d) exceed its cost of %d %s", ErrInvalid, no, taken, cost, currency)
		}
		parts := []int64{cost - taken}
		for _, r := range rows {
			parts = append(parts, r.Loss, r.Exception)
		}
		locals := make([]int64, len(parts))
		if cost > 0 && len(rows) > 0 {
			var err error
			if locals, err = split(local, parts); err != nil {
				return nil, err
			}
		}
		if len(rows) == 0 {
			locals[0] = local
		}
		for i := range rows {
			rows[i].LossLocal, rows[i].ExceptionLocal = locals[1+2*i], locals[2+2*i]
		}
		out[no] = lineAttributions{rows: rows, remainder: cost - taken, remainderLocal: locals[0]}
	}
	return out, nil
}

// attributionsConfirmedBy names the houses whose new or changed attribution in the lines the person may not confirm:
// the person who asked for the rework that unloaded the house (whatever the rework's end and where PHY found it), or
// who ended the house's place in the consolidation. An attribution carried unchanged needs no check. Since V2.97 F1
// decides: under UNRESTRICTED nobody is barred, and under NOT_ABOVE_THRESHOLD the person is barred only on an
// attribution whose former share, in the functional currency, is above the threshold, each attribution on its own.
func (p *ConsolCostPool) attributionsConfirmedBy(rules RuleSettings, basis CostBasis, who confirmer, lines []LineApportionment) []string {
	var out []string
	seen := map[string]bool{}
	for _, la := range lines {
		for _, a := range la.Attributions {
			f, former := p.leftOn(la.LineNo, basis, a.ShipmentID)
			key := a.ShipmentID // under a threshold each attribution is read on its own, so a house may be named on more than one line
			if rules.F1 == F1AboveThreshold {
				key = fmt.Sprintf("%s/%d", a.ShipmentID, la.LineNo)
			}
			// a carried attribution needs no confirmer, a rescale by F9 KEEP_RATIO included: it is the configured arithmetic applied to
			// a confirmed attribution, nobody chooses its amount (as with an amount carried under KEEP_AMOUNT), and the lever on it is
			// the revision of the line's cost, a command of its own
			if a.Carried || !former || seen[key] {
				continue
			}
			share, found := p.atRisk(la, a, f, basis)
			if rules.F1 == F1Unrestricted || (found && !rules.bars(share)) { // a share not found bars the person: the amount at risk is not known
				continue
			}
			var why []string
			if f.ReworkAskedBy != "" && f.ReworkAskedBy == who.name {
				why = append(why, fmt.Sprintf("asked for rework %d of load unit %d (stuffing %s), which unloaded house %s", f.ReworkNo, f.ReworkUnitNo,
					f.ReworkExecutionID, a.ShipmentID))
			}
			if t := p.takenBackOn(la.LineNo, basis, a.ShipmentID); f.End == EndTakenBack && t != nil && slices.Contains(t.TakenBy, who.name) {
				why = append(why, fmt.Sprintf("took pieces of house %s back from the carrier", a.ShipmentID))
			}
			if f.EndedBy != "" && f.EndedBy == who.name && f.End == EndTakenBack {
				why = append(why, fmt.Sprintf("cut house %s to the pieces that flew", a.ShipmentID))
			} else if f.EndedBy != "" && f.EndedBy == who.name {
				why = append(why, fmt.Sprintf("ended the place of house %s in the consolidation (%s)", a.ShipmentID, f.End))
			}
			if len(why) > 0 {
				seen[key] = true
				out = append(out, fmt.Sprintf("%s %s; the attribution of house %s on line %d is new or changed%s", who.label, strings.Join(why, " and "),
					a.ShipmentID, la.LineNo, noteOf(rules, p.state.FunctionalCurrency, share, found)))
			}
		}
	}
	return out
}

// formerShareLocal is the former share of a house on a line that an attribution answers, in the functional currency:
// the share the line's latest apportionment holds for the house, and for an attribution that corrects one in force the
// share the house held when it left, which is the one the latest apportionment that gave the house a used share
// recorded. found is false when no apportionment of the line gave the house a used share; then the rules bar the person
// whatever the threshold, because the amount at risk is not known and a person who may be barred must not pass on a
// guess. No command reaches that (reasoned, not run: an attribution answers a former share or one in force, and either
// comes from a used share of an apportionment), so it is the safe answer for a state that should not be.
func (p *ConsolCostPool) formerShareLocal(lineNo int, a Attribution) (share int64, found bool) {
	for i := len(p.state.Apportionments) - 1; i >= 0; i-- {
		for _, la := range p.state.Apportionments[i].Lines {
			if la.LineNo != lineNo {
				continue
			}
			for _, s := range la.Shares {
				if s.ShipmentID == a.ShipmentID && s.Used && s.Amount > 0 {
					return s.Local, true
				}
			}
		}
	}
	return 0, false
}

// noteOf is the note of a refusal that says why a bar applies, when the amount at risk is known.
func noteOf(rules RuleSettings, currency kernel.CurrencyCode, share int64, found bool) string {
	if !found {
		return ""
	}
	return rules.aboveNote(currency, share)
}

func cloneApportionedLine(la LineApportionment) LineApportionment {
	la.Shares = slices.Clone(la.Shares)
	la.Attributions = slices.Clone(la.Attributions)
	return la
}
