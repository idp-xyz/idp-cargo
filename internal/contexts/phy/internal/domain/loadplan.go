package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// The booking's load plan (V2.123, stage 5; the owner's decisions of 2026-12-03, 验收标准 八.3 and 八.3a): a control
// point of its own between the ULDs' completion and the delivery. Per booking of an air consolidation, the forwarder
// confirms that every piece of the booking's houses is placed (on a ULD of the booking, or loose) and that the
// booking's cargo is within what the airline confirmed. What it reads of BOOK (the booking's capacity) and of FUL (each
// house's booking) is read before PHY's transaction; nothing outside PHY inside it.

var (
	ErrLoadPlanBlocked = errors.New("phy: PHY_LOAD_PLAN_BLOCKED: the booking's load plan is not confirmed")
	ErrULDBooking      = errors.New("phy: PHY_ULD_BOOKING: a house of another booking is not loaded onto the ULD")
)

const eventLoadPlanConfirmed = "LoadPlanConfirmed.v1"

// BookingCapacity is what BOOK confirmed of a booking for the consolidation, as the composition root answers it:
// whether it is among the consolidation's bookings with capacity in force and how many those are; its capacity version;
// the gross weights of its capacity lines (the cargo-weight allowance; none stated: empty), the pieces (0: not stated)
// and volumes (none: empty) they confirm; and the ULDs it confirms by IATA type.
type BookingCapacity struct {
	BookingID       string
	InForce         bool
	Bookings        int
	CapacityVersion int
	Weights         []kernel.Quantity
	Pieces          int64
	Volumes         []kernel.Quantity
	ULDs            map[string]int64
}

// HouseLink is a house's current link to a booking's capacity line in FUL; LinkNo 0 when the house has none.
type HouseLink struct {
	BookingID string
	Line      int
	LinkNo    int
}

// LoadPlanLot is what the load plan reads of a house's lot: its packs received and its latest measure, to estimate
// the weight of packs not placed.
type LoadPlanLot struct {
	ID            CargoLotID
	ShipmentID    ShipmentID
	Received      int64
	Weight        kernel.Quantity // zero when not measured
	MeasurementNo int
}

// LoadPlanInput is what CheckLoadPlan reads: the consolidation, its live houses' entries, its executions, the houses'
// lots, the booking's capacity and the houses' links (a house absent has none).
type LoadPlanInput struct {
	Consolidation *Consolidation
	Houses        map[ShipmentID]Entry
	Executions    []*LoadExecution
	Lots          []LoadPlanLot
	Booking       BookingCapacity
	Links         map[ShipmentID]HouseLink
}

// LoadPlanULD is one of the booking's ULDs with cargo: its build-up and unit, its type, its completion in force (0:
// none) and cargo weight, the weighed cargo weight of the completion or, without one, its lines' weight (Estimated);
// LinesGrams is its live lines' weight, the lots' measure, to set against the weighing.
type LoadPlanULD struct {
	ExecutionID  LoadExecutionID
	UnitNo       int
	Type         string
	CompletionNo int
	CargoGrams   int64
	LinesGrams   int64
	Estimated    bool
	Packs        int64
}

// LoadPlanHouse is one of the booking's houses: its live entry, its link (0: none, the booking being the only one in
// force), its planned packs and where they are: on the booking's ULDs, loose (on a tender), pending (neither); the loose
// packs' weight, and the pending packs' estimated weight.
type LoadPlanHouse struct {
	ShipmentID   ShipmentID
	EntryNo      int
	LinkNo       int
	PlannedPacks int64
	ULDPacks     int64
	LoosePacks   int64
	PendingPacks int64
	LooseGrams   int64
	PendingGrams int64
}

// ULDTypeUse is how many ULDs of a type the booking confirmed and how many of its ULDs of that type hold cargo.
type ULDTypeUse struct {
	Type   string
	Booked int64
	Used   int64
}

// LoadPlanCheck is the booking's load plan as it stands: its ULDs and houses, the occupancy (ULDs + loose + pending, in
// grams) against the allowance, the ULD types, the pieces and volume against what the booking states (0: not stated),
// what blocks a confirmation and what only deserves attention, and the basis: the SHA-256 of the facts it read.
type LoadPlanCheck struct {
	BookingID       string
	CapacityVersion int
	AllowanceGrams  int64
	ULDs            []LoadPlanULD
	Houses          []LoadPlanHouse
	ULDGrams        int64
	LooseGrams      int64
	PendingGrams    int64
	OccupancyGrams  int64
	Estimated       bool
	ULDTypes        []ULDTypeUse
	Pieces          int64
	BookedPieces    int64
	VolumeCm3       int64
	BookedVolumeCm3 int64
	Blocks          []string
	Hints           []string
	Basis           string
}

// CheckLoadPlan checks a booking's load plan (验收标准 八.3, 八.3a): it never fails; what keeps the plan from being
// confirmed is in Blocks, what deserves attention in Hints.
//
//  1. The booking's houses: those linked to it; with no link, those of a consolidation with this booking its only one in
//     force. A house with no link while several are in force blocks.
//  2. The booking's ULDs: the build-ups with cargo of units planned against it, or against none when it is the only
//     one in force. One ULD, one booking: a ULD of the booking holding another booking's house, or a house of the
//     booking on another booking's ULD, blocks.
//  3. Per house, never summed first: planned = on the booking's ULDs + loose + pending; any pending pack blocks.
//  4. One weight basis, the cargo weight: a ULD counts its completion in force's weighed cargo weight, and one with
//     cargo and no completion in force blocks (its lines' weight shown as an estimate); loose cargo its live lines'
//     weight; pending packs an estimate. Above the booking's confirmed gross weight blocks, with the excess; a booking
//     that states no weight blocks.
//  5. ULDs of a type above what the booking confirmed of it block.
//  6. Pieces and volume are hints, each only when the booking states it; so is a ULD whose lots' measure and weighing
//     differ.
//  7. The booking not in force, the consolidation not CLOSED, a hold placed on an execution with the booking's cargo
//     block.
func CheckLoadPlan(in LoadPlanInput) LoadPlanCheck {
	b, c := in.Booking, in.Consolidation
	out := LoadPlanCheck{BookingID: b.BookingID, CapacityVersion: b.CapacityVersion, BookedPieces: b.Pieces}
	block := func(format string, a ...any) { out.Blocks = append(out.Blocks, fmt.Sprintf(format, a...)) }
	hint := func(format string, a ...any) { out.Hints = append(out.Hints, fmt.Sprintf(format, a...)) }
	if c == nil || c.state.Kind != KindAirConsol {
		block("only an air consolidation's bookings have a load plan")
		return out
	}
	if s := c.Current().State; s != StateClosed {
		block("the consolidation is %s; its load plan is confirmed once it is CLOSED", s)
	}
	if !b.InForce {
		block("booking %s has no capacity in force for the consolidation", b.BookingID)
	}
	only := b.InForce && b.Bookings == 1

	// 1. the booking's houses
	shipments := make([]ShipmentID, 0, len(in.Houses))
	for s := range in.Houses {
		shipments = append(shipments, s)
	}
	slices.Sort(shipments)
	mine := map[ShipmentID]*LoadPlanHouse{}
	for _, s := range shipments {
		l, linked := in.Links[s]
		switch {
		case linked && l.BookingID == b.BookingID:
		case linked:
			continue
		case only:
			l = HouseLink{}
		default:
			block("house %s is linked to no booking while the consolidation has %d in force: link it first", s, b.Bookings)
			continue
		}
		e := in.Houses[s]
		out.Houses = append(out.Houses, LoadPlanHouse{ShipmentID: s, EntryNo: e.No, LinkNo: l.LinkNo, PlannedPacks: e.Scope.Packs})
	}
	for i := range out.Houses {
		mine[out.Houses[i].ShipmentID] = &out.Houses[i]
	}

	// 2. the executions: the booking's ULDs, loose cargo, holds
	xs := slices.Clone(in.Executions)
	slices.SortFunc(xs, func(a, b *LoadExecution) int {
		return strings.Compare(string(a.state.ExecutionID), string(b.state.ExecutionID))
	})
	var facts []string
	placedPacks, placedGrams := map[CargoLotID]int64{}, map[CargoLotID]int64{}
	var volume int64
	volumeKnown := true
	holds := 0
	for _, x := range xs {
		st := x.state
		if st.State == ExecutionCancelled {
			continue
		}
		live := map[ShipmentID]int64{}
		var linesGrams int64
		for _, l := range st.Lines {
			packs, weight, vol := x.lineLive(l.No)
			if packs == 0 {
				continue
			}
			live[l.ShipmentID] += packs
			g, ok := toGrams(kernel.Quantity{Unit: l.GrossWeight.Unit, Amount: weight})
			if !ok {
				block("line %d of %s is weighed in %s, which PHY does not convert", l.No, st.ExecutionID, l.GrossWeight.Unit)
			}
			placedPacks[l.LotID] += packs
			placedGrams[l.LotID] += g
			linesGrams += g
			h := mine[l.ShipmentID]
			if h == nil {
				continue
			}
			if cm3, ok := toCubicCm(kernel.Quantity{Unit: l.Volume.Unit, Amount: vol}); ok && vol > 0 {
				volume += cm3
			} else {
				volumeKnown = false
			}
			if st.Kind == ExecutionTender {
				h.LoosePacks += packs
				h.LooseGrams += g
			}
		}
		ours := false
		for s := range live {
			ours = ours || mine[s] != nil
		}
		switch st.Kind {
		case ExecutionBuildUp:
			if len(live) == 0 {
				continue
			}
			plan := c.UnitULD(st.LoadUnitNo)
			of := ""
			if plan != nil {
				of = plan.BookingID
			}
			if of != b.BookingID && (of != "" || !only) {
				for s := range live {
					if mine[s] != nil {
						block("house %s of booking %s is on the ULD of unit %d, planned against %s; one ULD, one booking", s, b.BookingID, st.LoadUnitNo,
							orNone(of))
					}
				}
				continue
			}
			u := LoadPlanULD{ExecutionID: st.ExecutionID, UnitNo: st.LoadUnitNo, LinesGrams: linesGrams}
			if plan != nil {
				u.Type = plan.Type
			}
			for _, s := range sortedKeys(live) {
				u.Packs += live[s]
				if h := mine[s]; h != nil {
					h.ULDPacks += live[s]
				} else {
					block("the ULD of unit %d holds house %s, which is not booking %s's; one ULD, one booking", st.LoadUnitNo, s, b.BookingID)
				}
			}
			if done, ok := st.BuildUp.Completed(); ok && st.State == ExecutionClosed {
				u.CompletionNo, u.CargoGrams = done.No, done.CargoKg*1000
				if u.CargoGrams != linesGrams {
					hint("the ULD of unit %d weighs %s of cargo on the scale and %s by its lots' measure", st.LoadUnitNo, kgText(u.CargoGrams), kgText(linesGrams))
				}
			} else {
				u.CargoGrams, u.Estimated = linesGrams, true
				out.Estimated = true
				block("the ULD of unit %d holds cargo and is not completed: it is weighed and completed before the plan is confirmed", st.LoadUnitNo)
			}
			out.ULDs = append(out.ULDs, u)
			out.ULDGrams += u.CargoGrams
			facts = append(facts, fmt.Sprintf("uld|%s|%d|%d|%d|%d", st.ExecutionID, st.LoadUnitNo, u.CompletionNo, u.CargoGrams, u.Packs))
		case ExecutionTender:
			if ours {
				facts = append(facts, fmt.Sprintf("tender|%s|%d|%d", st.ExecutionID, len(st.Lines), len(st.Reversals)))
			}
		}
		if ours {
			for _, h := range st.Holds {
				if h.Placed() {
					holds++
					block("%s is on hold (%s); its cargo is not delivered while held", st.ExecutionID, h.Reason)
				}
			}
		}
	}

	// 3. per house; the pending packs' weight estimated from the lots, else from the plan
	lots := map[ShipmentID][]LoadPlanLot{}
	for _, l := range in.Lots {
		lots[l.ShipmentID] = append(lots[l.ShipmentID], l)
	}
	for i := range out.Houses {
		h := &out.Houses[i]
		out.Pieces += h.PlannedPacks
		out.LooseGrams += h.LooseGrams
		h.PendingPacks = h.PlannedPacks - h.ULDPacks - h.LoosePacks
		switch {
		case h.PendingPacks < 0:
			block("house %s has %d packs placed and plans %d", h.ShipmentID, h.ULDPacks+h.LoosePacks, h.PlannedPacks)
		case h.PendingPacks > 0:
			block("house %s: %d of its %d packs are on no ULD and not loose; every pack is placed, or leaves the booking, first", h.ShipmentID,
				h.PendingPacks, h.PlannedPacks)
			h.PendingGrams = pendingGrams(*h, in.Houses[h.ShipmentID], lots[h.ShipmentID], placedPacks, placedGrams)
			out.PendingGrams += h.PendingGrams
			out.Estimated = true
		}
		facts = append(facts, fmt.Sprintf("house|%s|%d|%d|%d|%d|%d|%d", h.ShipmentID, h.EntryNo, h.LinkNo, h.PlannedPacks, h.ULDPacks, h.LoosePacks,
			h.LooseGrams))
	}
	for _, l := range in.Lots {
		if h := mine[l.ShipmentID]; h != nil && h.LoosePacks > 0 {
			facts = append(facts, fmt.Sprintf("lot|%s|%d", l.ID, l.MeasurementNo))
		}
	}

	// 4. the weight, on the cargo-weight basis
	out.OccupancyGrams = out.ULDGrams + out.LooseGrams + out.PendingGrams
	for _, w := range b.Weights {
		g, ok := toGrams(w)
		if !ok {
			block("the booking states a weight in %s, which PHY does not convert", w.Unit)
		}
		out.AllowanceGrams += g
	}
	switch {
	case out.AllowanceGrams == 0:
		block("booking %s states no gross weight: there is nothing to confirm its load against", b.BookingID)
	case out.OccupancyGrams > out.AllowanceGrams:
		block("the booking's cargo takes %s against the %s it confirms: %s over", kgText(out.OccupancyGrams), kgText(out.AllowanceGrams),
			kgText(out.OccupancyGrams-out.AllowanceGrams))
	}

	// 5. the ULDs by type
	used := map[string]int64{}
	for _, u := range out.ULDs {
		used[u.Type]++
	}
	for _, t := range sortedKeys(used) {
		booked := b.ULDs[t]
		out.ULDTypes = append(out.ULDTypes, ULDTypeUse{Type: t, Booked: booked, Used: used[t]})
		if used[t] > booked {
			block("%d %s ULDs hold the booking's cargo; it confirms %d", used[t], t, booked)
		}
	}

	// 6. hints: pieces and volume, only when stated
	if b.Pieces > 0 && out.Pieces != b.Pieces {
		hint("%d pieces against the %d the booking confirms (%+d)", out.Pieces, b.Pieces, out.Pieces-b.Pieces)
	}
	for _, v := range b.Volumes {
		if cm3, ok := toCubicCm(v); ok {
			out.BookedVolumeCm3 += cm3
		}
	}
	if volumeKnown {
		out.VolumeCm3 = volume
		if out.BookedVolumeCm3 > 0 && volume > out.BookedVolumeCm3 {
			hint("%.3f m³ against the %.3f m³ the booking confirms", float64(volume)/1e6, float64(out.BookedVolumeCm3)/1e6)
		}
	}

	facts = append(facts, fmt.Sprintf("booking|%s|%d|%t|%d", b.BookingID, b.CapacityVersion, b.InForce, b.Bookings), fmt.Sprintf("holds|%d", holds),
		fmt.Sprintf("consolidation|%s|%s", c.ID(), c.Current().State))
	slices.Sort(facts)
	sum := sha256.Sum256([]byte(strings.Join(facts, "\n")))
	out.Basis = hex.EncodeToString(sum[:])
	return out
}

// pendingGrams estimates the weight of a house's packs on no ULD and not loose: of each lot, its measure less what its
// live lines carry (the weight unloaded as weighed), or its share by pieces when that does not close; of packs not
// received, the plan's share by pieces.
func pendingGrams(h LoadPlanHouse, e Entry, lots []LoadPlanLot, placedPacks, placedGrams map[CargoLotID]int64) int64 {
	var grams, fromLots int64
	for _, l := range lots {
		pending := l.Received - placedPacks[l.ID]
		take := min(pending, h.PendingPacks-fromLots)
		if take <= 0 {
			continue
		}
		fromLots += take
		w, ok := toGrams(l.Weight)
		if !ok || w == 0 {
			continue
		}
		left := w - placedGrams[l.ID] // the lot's measure less its live lines': what came off as weighed
		if left <= 0 || take < pending {
			left = w * take / l.Received
		}
		grams += left
	}
	if rest := h.PendingPacks - fromLots; rest > 0 && h.PlannedPacks > 0 {
		if w, ok := toGrams(e.Scope.GrossWeight); ok {
			grams += w * rest / h.PlannedPacks
		}
	}
	return grams
}

func orNone(s string) string {
	if s == "" {
		return "no booking"
	}
	return s
}

func sortedKeys[K ~string, V any](m map[K]V) []K {
	out := make([]K, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// ConfirmedULD is a ULD a confirmation counted: its build-up, the completion in force and its cargo weight.
type ConfirmedULD struct {
	ExecutionID  LoadExecutionID
	CompletionNo int
	CargoKg      int64
}

// ConfirmedHouse is a house a confirmation counted: its entry, its link (0: none), its planned packs, those on the
// booking's ULDs and those loose, with the loose packs' weight.
type ConfirmedHouse struct {
	ShipmentID   ShipmentID
	EntryNo      int
	LinkNo       int
	PlannedPacks int64
	ULDPacks     int64
	LoosePacks   int64
	LooseGrams   int64
}

// LoadPlanConfirmation is a booking's load plan confirmed (V2.123): numbered per consolidation and booking, with what
// it confirmed on (the booking's capacity version, the allowance, the occupancy of the ULDs and the loose cargo, the
// pieces, the basis) and its ULDs and houses.
type LoadPlanConfirmation struct {
	TenantID        TenantID
	ConsolidationID ConsolidationID
	BookingID       string
	No              int
	CapacityVersion int
	AllowanceGrams  int64
	ULDGrams        int64
	LooseGrams      int64
	Pieces          int64
	Basis           string
	ULDs            []ConfirmedULD
	Houses          []ConfirmedHouse
	By              string
	At              time.Time
	EnteredAt       time.Time
	pending         []Event
}

// ConfirmLoadPlan confirms a booking's load plan as checked now, numbered next after the latest confirmation of the
// booking on the consolidation (0: none), or refuses with every reason that blocks it (ErrLoadPlanBlocked). The
// business time is not before the consolidation's latest change nor the previous confirmation.
func ConfirmLoadPlan(tenant TenantID, c *Consolidation, check LoadPlanCheck, previous *LoadPlanConfirmation, by string, at time.Time) (*LoadPlanConfirmation, error) {
	if c == nil || !identifier(check.BookingID) || blank(by) || at.IsZero() {
		return nil, fmt.Errorf("%w: a consolidation, a booking, an author and a time", ErrInvalidChange)
	}
	if len(check.Blocks) > 0 {
		return nil, fmt.Errorf("%w: %s", ErrLoadPlanBlocked, strings.Join(check.Blocks, "; "))
	}
	no := 1
	if previous != nil {
		no = previous.No + 1
		if at.Before(previous.At) {
			return nil, fmt.Errorf("%w: a confirmation is dated not before the previous one", ErrInvalidChange)
		}
	}
	if at.Before(c.lastChange()) {
		return nil, fmt.Errorf("%w: a confirmation is dated not before the consolidation's latest change", ErrInvalidChange)
	}
	p := &LoadPlanConfirmation{TenantID: tenant, ConsolidationID: c.ID(), BookingID: check.BookingID, No: no, CapacityVersion: check.CapacityVersion,
		AllowanceGrams: check.AllowanceGrams, ULDGrams: check.ULDGrams, LooseGrams: check.LooseGrams, Pieces: check.Pieces, Basis: check.Basis, By: by,
		At: at.UTC()}
	for _, u := range check.ULDs {
		p.ULDs = append(p.ULDs, ConfirmedULD{ExecutionID: u.ExecutionID, CompletionNo: u.CompletionNo, CargoKg: u.CargoGrams / 1000})
	}
	for _, h := range check.Houses {
		p.Houses = append(p.Houses, ConfirmedHouse{ShipmentID: h.ShipmentID, EntryNo: h.EntryNo, LinkNo: h.LinkNo, PlannedPacks: h.PlannedPacks,
			ULDPacks: h.ULDPacks, LoosePacks: h.LoosePacks, LooseGrams: h.LooseGrams})
	}
	p.pending = append(p.pending, Event{Type: eventLoadPlanConfirmed, At: at.UTC(), TenantID: tenant, SubjectID: string(c.ID()), ConsolidationID: c.ID(),
		ItemNo: no, Reason: check.BookingID})
	return p, nil
}

// Holds reports whether the confirmation still holds against a check made now: the same basis, nothing blocking.
func (p *LoadPlanConfirmation) Holds(now LoadPlanCheck) bool {
	return p != nil && p.Basis == now.Basis && len(now.Blocks) == 0
}

// Stamp records when the confirmation was entered.
func (p *LoadPlanConfirmation) Stamp(entered time.Time) {
	if p.EnteredAt.IsZero() {
		p.EnteredAt = entered.UTC()
	}
}

func (p *LoadPlanConfirmation) Pending() []Event { return append([]Event(nil), p.pending...) }
func (p *LoadPlanConfirmation) Acknowledge()     { p.pending = nil }

// CheckULDBooking refuses loading a house onto a build-up whose unit is planned against a booking when FUL links the
// house to another booking (验收标准 八.3a 4: one ULD, one booking, checked as early as the load). A house with no link
// is not known to be another booking's: the load plan's confirmation decides it.
func CheckULDBooking(c *Consolidation, x *LoadExecution, shipment ShipmentID, link HouseLink) error {
	if x == nil || x.state.Kind != ExecutionBuildUp || c == nil {
		return nil
	}
	plan := c.UnitULD(x.state.LoadUnitNo)
	if plan == nil || plan.BookingID == "" || link.BookingID == "" || link.BookingID == plan.BookingID {
		return nil
	}
	return fmt.Errorf("%w: house %s is planned on booking %s, the ULD of unit %d on %s", ErrULDBooking, shipment, link.BookingID, x.state.LoadUnitNo,
		plan.BookingID)
}
