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
	// ErrLoadPlanNotConfirmed refuses a delivery whose booking's load plan is not confirmed, or whose latest
	// confirmation no longer holds (V2.124; 验收标准 八.3).
	ErrLoadPlanNotConfirmed = errors.New("phy: PHY_LOAD_PLAN_NOT_CONFIRMED: the booking's load plan is not confirmed as it stands")
)

const (
	eventLoadPlanConfirmed = "LoadPlanConfirmed.v1"
	eventLoadUnitAssigned  = "LoadUnitAssigned.v1" // a ULD assigned to a line of its booking (V2.123)
)

// BookingLine is one line of a booking's capacity in force (a part of the airline's space, on its flights): its number,
// its gross weight (the line's cargo-weight allowance; zero: not stated), pieces (0: not stated) and volume (zero: not
// stated), and the ULDs it confirms.
type BookingLine struct {
	Line   int
	Weight kernel.Quantity
	Pieces int64
	Volume kernel.Quantity
	ULDs   []BookedULD
}

// BookedULD is a number of ULDs of one IATA type a line confirms, with the airline's deck and per-ULD limits (0: none).
type BookedULD struct {
	Type       string
	Count      int64
	Deck       string
	MaxGrossKg int64
	MaxCargoKg int64
}

// BookingCapacity is what BOOK confirmed of a booking for the consolidation, as the composition root answers it:
// whether it is among the consolidation's bookings with capacity in force, and which those are (InForceIDs); its
// capacity version and its lines.
type BookingCapacity struct {
	BookingID       string
	InForce         bool
	InForceIDs      []string
	CapacityVersion int
	Lines           []BookingLine
}

func (b BookingCapacity) line(no int) *BookingLine {
	for i := range b.Lines {
		if b.Lines[i].Line == no {
			return &b.Lines[i]
		}
	}
	return nil
}

// HouseLink is a house's current link to a booking's capacity line in FUL, for this consolidation; LinkNo 0 when the
// house has none.
type HouseLink struct {
	BookingID       string
	CapacityVersion int // the booking's capacity version the link was made under
	Line            int
	LinkNo          int
}

// LoadPlanLot is what the load plan reads of a house's lot: its packs received and its latest measure, to estimate
// the weight of packs not placed and to tell a loose line apportioned from an earlier measure.
type LoadPlanLot struct {
	ID            CargoLotID
	ShipmentID    ShipmentID
	Received      int64
	Weight        kernel.Quantity // zero when not measured
	MeasurementNo int
	// StoredNo is the lot's latest measurement version as stored (0: none), which a confirmation records for the
	// database's gates (V2.135, HO-N1): MeasurementNo, the measure in force, is 0 once a transfer took all the lot held.
	StoredNo int
}

// LoadPlanInput is what CheckLoadPlan reads: the consolidation, its live houses' entries, its executions, the houses'
// lots (CargoLots: the lots themselves, whose latest measure loose cargo takes, 八.3c), the booking's capacity and the
// houses' links for this consolidation (a house absent has none).
type LoadPlanInput struct {
	Consolidation *Consolidation
	Houses        map[ShipmentID]Entry
	Executions    []*LoadExecution
	Lots          []LoadPlanLot
	CargoLots     map[CargoLotID]*CargoLot
	Booking       BookingCapacity
	Links         map[ShipmentID]HouseLink
}

// LoadPlanULD is one of the booking's ULDs with cargo: its build-up and unit, its type, its capacity line, its
// completion in force (0: none) with its effective weighing (the airline's re-weighing ReweighingNo, else the
// completion's: V2.125), the weighed gross and cargo weight, or, without one that covers its content, an estimate of its
// cargo (Estimated); LinesGrams is its live lines' weight, the lots' measure, to set against the weighing.
type LoadPlanULD struct {
	ExecutionID  LoadExecutionID
	UnitNo       int
	Type         string
	Line         int
	CompletionNo int
	ReweighingNo int
	GrossKg      int64
	CargoGrams   int64
	LinesGrams   int64
	Estimated    bool
	Packs        int64
}

// LoadPlanHouse is one of the booking's houses: its live entry, its link (0: none, the booking being the only one in
// force) and capacity line, its planned packs and where they are: on the booking's ULDs, loose (on a tender), on another
// booking's ULD (Elsewhere), pending (none of these); the loose packs' weight, and the pending packs' estimated weight.
type LoadPlanHouse struct {
	ShipmentID     ShipmentID
	EntryNo        int
	LinkNo         int
	Line           int
	PlannedPacks   int64
	ULDPacks       int64
	LoosePacks     int64
	ElsewherePacks int64
	PendingPacks   int64
	LooseGrams     int64
	PendingGrams   int64
}

// ULDTypeUse is how many ULDs of a type a line (or the booking) confirmed and how many of its ULDs of that type hold
// cargo.
type ULDTypeUse struct {
	Type   string
	Booked int64
	Used   int64
}

// LoadPlanLine is a capacity line's load: its allowance (0: not stated), its ULDs' cargo, its houses' loose and pending
// weight, its ULDs by type, its pieces and volume against what it states (0: not stated).
type LoadPlanLine struct {
	Line            int
	AllowanceGrams  int64
	ULDGrams        int64
	LooseGrams      int64
	PendingGrams    int64
	ULDTypes        []ULDTypeUse
	Pieces          int64
	BookedPieces    int64
	VolumeCm3       int64
	BookedVolumeCm3 int64
}

// LoadPlanCheck is the booking's load plan as it stands: its ULDs, houses and lines, the occupancy (ULDs + loose +
// pending, in grams) against the allowance, the ULD types, the pieces and volume against what the booking states (0:
// not stated), what blocks a confirmation and what only deserves attention, the latest business time of the facts it
// read (a confirmation is not dated before it) and the basis: the SHA-256 of those facts.
type LoadPlanCheck struct {
	BookingID       string
	CapacityVersion int
	AllowanceGrams  int64
	ULDs            []LoadPlanULD
	Houses          []LoadPlanHouse
	Lines           []LoadPlanLine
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
	Latest          time.Time
	Basis           string
	// Lots are the lots the booking's houses have loose, with their latest measurement (V2.135, HO-N1), by lot id.
	Lots []ConfirmedLot
}

// ConfirmedLot is a lot a confirmation's houses have loose, at its latest stored measurement number (0: none), which
// the database's gates compare with the lot's measurement then (V2.135, HO-N1).
type ConfirmedLot struct {
	LotID         CargoLotID
	MeasurementNo int
}

// CheckLoadPlan checks a booking's load plan (验收标准 八.3, 八.3a, 八.3b): it never fails; what keeps the plan from
// being confirmed is in Blocks, what deserves attention in Hints.
//
//  1. The booking's houses: those linked to it for this consolidation; with no link, those of a consolidation with
//     this booking its only one in force. A house with no link while several are in force, or linked to a booking not
//     in force for the consolidation, blocks.
//  2. The booking's ULDs: the build-ups with cargo of units planned against it, or against none when it is the only
//     one in force. One ULD, one booking: a ULD of the booking holding another booking's house, or a house of the
//     booking on another booking's ULD, blocks.
//  3. Per capacity line (八.3b): a ULD is on the line it was planned on, a house on the line it is linked to (the
//     booking's one line when it has one and the house is not linked); a ULD or house on no line of the booking, or a
//     house on a ULD of another line, blocks.
//  4. Per house, never summed first: planned = on the booking's ULDs + loose + pending; any pending pack blocks.
//  5. One weight basis, the cargo weight: a ULD counts its completion in force's weighed cargo weight, and one with
//     cargo and no completion in force blocks (shown estimated); loose cargo its live lines' weight (since V2.141 a line
//     carries its share of its lot's latest measure, taken again whenever the lot is measured: no line is at an older
//     one); pending packs an estimate. Each line's load above its weight blocks with the excess; a line carrying cargo
//     that states no weight blocks.
//  6. Per line, ULDs of a type above what it confirms block; each ULD's weighed cargo and gross within the line's
//     per-ULD limits for its type and deck in force (every deck while its position waits).
//  7. Pieces and volume are hints, per line, over and under, each only when the line states it; so is a ULD whose lots'
//     measure and weighing differ.
//  8. The booking not in force or carrying none of the consolidation's cargo, the consolidation not CLOSED, a hold
//     placed on an execution with the booking's cargo block.
func CheckLoadPlan(in LoadPlanInput) LoadPlanCheck {
	b, c := in.Booking, in.Consolidation
	out := LoadPlanCheck{BookingID: b.BookingID, CapacityVersion: b.CapacityVersion}
	block := func(format string, a ...any) { out.Blocks = append(out.Blocks, fmt.Sprintf(format, a...)) }
	hint := func(format string, a ...any) { out.Hints = append(out.Hints, fmt.Sprintf(format, a...)) }
	if c == nil || c.state.Kind != KindAirConsol {
		block("only an air consolidation's bookings have a load plan")
		return out
	}
	out.Latest = c.lastChange()
	if s := c.Current().State; s != StateClosed {
		block("the consolidation is %s; its load plan is confirmed once it is CLOSED", s)
	}
	if !b.InForce {
		block("booking %s has no capacity in force for the consolidation", b.BookingID)
	}
	only := b.InForce && len(b.InForceIDs) == 1
	oneLine := 0
	if len(b.Lines) == 1 {
		oneLine = b.Lines[0].Line
	}
	fallback := false // a house or ULD is the booking's only because it is the only one in force

	// 1. the booking's houses and their lines
	shipments := sortedKeys(in.Houses)
	mine := map[ShipmentID]*LoadPlanHouse{}
	for _, s := range shipments {
		l, linked := in.Links[s]
		line := l.Line
		switch {
		case linked && l.BookingID == b.BookingID:
		case linked && !slices.Contains(b.InForceIDs, l.BookingID):
			block("house %s is linked to booking %s, which has no capacity in force for the consolidation: link it to one that has", s, l.BookingID)
			continue
		case linked:
			continue
		case only:
			l, line, fallback = HouseLink{}, oneLine, true
		default:
			block("house %s is linked to no booking while the consolidation has %d in force: link it first", s, len(b.InForceIDs))
			continue
		}
		switch {
		case l.LinkNo > 0 && l.CapacityVersion != b.CapacityVersion:
			block("house %s was linked under version %d of booking %s's capacity, which is now version %d: link it again to a line of it (八.3c)", s,
				l.CapacityVersion, b.BookingID, b.CapacityVersion)
		case line == 0:
			block("house %s is linked to no capacity line of booking %s, which has %d: link it to one first", s, b.BookingID, len(b.Lines))
		case b.line(line) == nil:
			block("house %s is linked to line %d of booking %s, which its capacity in force does not have: link it again", s, line, b.BookingID)
		}
		e := in.Houses[s]
		out.Houses = append(out.Houses, LoadPlanHouse{ShipmentID: s, EntryNo: e.No, LinkNo: l.LinkNo, Line: line, PlannedPacks: e.Scope.Packs})
	}
	for i := range out.Houses {
		mine[out.Houses[i].ShipmentID] = &out.Houses[i]
	}
	lots := map[CargoLotID]LoadPlanLot{}
	for _, l := range in.Lots {
		lots[l.ID] = l
	}

	// 2. the executions: the booking's ULDs, loose cargo, holds
	xs := slices.Clone(in.Executions)
	slices.SortFunc(xs, func(a, b *LoadExecution) int {
		return strings.Compare(string(a.state.ExecutionID), string(b.state.ExecutionID))
	})
	var facts []string
	placedPacks, placedGrams := map[CargoLotID]int64{}, map[CargoLotID]int64{}
	volumes, volumeKnown := map[int]int64{}, map[int]bool{}
	looseLots := map[CargoLotID]bool{}
	allotment := AllotLots(in.Executions, in.CargoLots)
	holds := 0
	for _, x := range xs {
		st := x.state
		if st.State == ExecutionCancelled {
			continue
		}
		live := map[ShipmentID]int64{}
		var linesGrams int64
		myLines, myReversals := 0, 0
		for _, l := range st.Lines {
			packs, weight, vol := x.lineLive(l.No)
			h := mine[l.ShipmentID]
			if h != nil {
				myLines++
				for _, r := range st.Reversals {
					if r.LineNo == l.No {
						myReversals++
					}
				}
			}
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
			if h == nil {
				continue
			}
			if _, seen := volumeKnown[h.Line]; !seen {
				volumeKnown[h.Line] = true
			}
			if cm3, ok := toCubicCm(kernel.Quantity{Unit: l.Volume.Unit, Amount: vol}); ok && vol > 0 {
				volumes[h.Line] += cm3
			} else {
				volumeKnown[h.Line] = false
			}
			if st.Kind == ExecutionTender {
				h.LoosePacks += packs
				looseLots[l.LotID] = true
			}
		}
		if st.Kind == ExecutionTender {
			// loose cargo at its lots' latest measure, allotted by pieces as PHY's evidence gives it (八.3c)
			for _, s := range sortedKeys(live) {
				if h := mine[s]; h != nil {
					_, w, _ := x.HouseMeasureAllotted(s, in.CargoLots, allotment)
					g, ok := toGrams(w)
					if !ok && w != (kernel.Quantity{}) {
						block("house %s's loose cargo is weighed in %s, which PHY does not convert", s, w.Unit)
					}
					h.LooseGrams += g
				}
			}
		}
		ours, livesHere := myLines > 0, false
		for s := range live {
			livesHere = livesHere || mine[s] != nil
		}
		switch st.Kind {
		case ExecutionBuildUp:
			if len(live) == 0 {
				continue
			}
			plan := c.UnitULD(st.LoadUnitNo)
			of, version, planLine := c.ULDBooking(st.LoadUnitNo)
			if of != b.BookingID && (of != "" || !only) {
				for _, s := range sortedKeys(live) {
					if h := mine[s]; h != nil {
						h.ElsewherePacks += live[s]
						block("house %s of booking %s is on the ULD of unit %d, planned against %s; one ULD, one booking", s, b.BookingID, st.LoadUnitNo,
							orNone(of))
					}
				}
				continue
			}
			ours = true
			u := LoadPlanULD{ExecutionID: st.ExecutionID, UnitNo: st.LoadUnitNo, LinesGrams: linesGrams}
			if plan != nil {
				u.Type, u.Line = plan.Type, planLine
			}
			if of == "" {
				u.Line, fallback = oneLine, true
			}
			switch {
			case of != "" && version != b.CapacityVersion:
				block("the ULD of unit %d is on version %d of booking %s's capacity, which is now version %d: assign it to a line of it (八.3c)",
					st.LoadUnitNo, version, b.BookingID, b.CapacityVersion)
			case u.Line == 0:
				block("the ULD of unit %d is planned against no capacity line of booking %s, which has %d: plan it against one", st.LoadUnitNo,
					b.BookingID, len(b.Lines))
			case b.line(u.Line) == nil:
				block("the ULD of unit %d is planned on line %d of booking %s, which its capacity in force does not have", st.LoadUnitNo, u.Line, b.BookingID)
			}
			for _, s := range sortedKeys(live) {
				u.Packs += live[s]
				h := mine[s]
				if h == nil {
					block("the ULD of unit %d holds house %s, which is not booking %s's; one ULD, one booking", st.LoadUnitNo, s, b.BookingID)
					continue
				}
				h.ULDPacks += live[s]
				if h.Line != 0 && u.Line != 0 && h.Line != u.Line {
					block("house %s is linked to line %d, and is on the ULD of unit %d, planned on line %d", s, h.Line, st.LoadUnitNo, u.Line)
				}
			}
			if w, covers := x.EffectiveWeight(); w.CompletionNo > 0 {
				u.CompletionNo, u.ReweighingNo, u.GrossKg = w.CompletionNo, w.ReweighingNo, w.GrossKg
				done := st.BuildUp.Completions[w.CompletionNo-1]
				if w.ReweighingNo > 0 && done.LimitKg > 0 && w.GrossKg > done.LimitKg {
					// V2.125's review, L5: the airline's gross above the limit the ULD was completed under
					block("the ULD of unit %d weighs %d kg gross on the airline's re-weighing %d, above its %s limit of %d kg", st.LoadUnitNo, w.GrossKg,
						w.ReweighingNo, done.LimitSource, done.LimitKg)
				}
				if covers {
					u.CargoGrams = w.CargoKg * 1000
					if u.CargoGrams != linesGrams {
						hint("the ULD of unit %d weighs %s of cargo on the scale and %s by its lots' measure", st.LoadUnitNo, kgText(u.CargoGrams), kgText(linesGrams))
					}
					u.limits(b.line(u.Line), plan, st.BuildUp.Completions[w.CompletionNo-1].PositionPending, block)
				} else {
					// packs taken back while the airline holds it (V2.125; 验收标准 八.5: 不能用理论减重代替)
					u.CargoGrams, u.Estimated = x.EstimatedCargo(), true
					out.Estimated = true
					block("packs were taken back from the ULD of unit %d, which the airline holds: its re-weighing is recorded before the plan is confirmed",
						st.LoadUnitNo)
				}
				for _, r := range st.BuildUp.Reweighings {
					if r.CompletionNo == w.CompletionNo && r.Open() {
						block("re-weighing %d of the ULD of unit %d finds %d kg of cargo against %s expected, beyond the tolerance of %s: accept it with a reason",
							r.No, st.LoadUnitNo, r.CargoKg, kgText(r.ExpectedGrams), kgText(r.ToleranceGrams))
					}
				}
				for _, r := range st.Reversals {
					if r.Weighing.Open() {
						block("the packs taken back in reversal %d of the ULD of unit %d weigh %s against the %s their line carried, beyond the tolerance of %s: "+
							"accept it with a reason", r.No, st.LoadUnitNo, kgText(r.Weighing.WeighedGrams), kgText(r.Weighing.ExpectedGrams),
							kgText(r.Weighing.ToleranceGrams))
					}
				}
			} else {
				u.CargoGrams, u.Estimated = reworkedCargo(x, linesGrams), true
				out.Estimated = true
				block("the ULD of unit %d holds cargo and is not completed: it is weighed and completed before the plan is confirmed", st.LoadUnitNo)
			}
			out.ULDs = append(out.ULDs, u)
			out.ULDGrams += u.CargoGrams
			facts = append(facts, fmt.Sprintf("uld|%s|%d|%d|%d|%d|%d|%d", st.ExecutionID, st.LoadUnitNo, u.Line, u.CompletionNo, u.ReweighingNo, u.CargoGrams,
				u.Packs))
		case ExecutionTender:
			if ours {
				facts = append(facts, fmt.Sprintf("tender|%s|%d|%d", st.ExecutionID, myLines, myReversals))
			}
		}
		if ours {
			out.Latest = later(out.Latest, x.lastChange())
		}
		if livesHere {
			for _, h := range st.Holds {
				if h.Placed() {
					holds++
					block("%s is on hold (%s); its cargo is not delivered while held", st.ExecutionID, h.Reason)
				}
			}
		}
	}

	// 3. per house; the pending packs' weight estimated from the lots, else from the plan
	byShipment := map[ShipmentID][]LoadPlanLot{}
	for _, l := range in.Lots {
		byShipment[l.ShipmentID] = append(byShipment[l.ShipmentID], l)
	}
	for i := range out.Houses {
		h := &out.Houses[i]
		out.Pieces += h.PlannedPacks
		out.LooseGrams += h.LooseGrams
		h.PendingPacks = h.PlannedPacks - h.ULDPacks - h.LoosePacks - h.ElsewherePacks
		switch {
		case h.PendingPacks < 0:
			block("house %s has %d packs placed and plans %d", h.ShipmentID, h.PlannedPacks-h.PendingPacks, h.PlannedPacks)
		case h.PendingPacks > 0:
			block("house %s: %d of its %d packs are on no ULD and not loose; every pack is placed, or leaves the booking, first", h.ShipmentID,
				h.PendingPacks, h.PlannedPacks)
			h.PendingGrams = pendingGrams(*h, in.Houses[h.ShipmentID], byShipment[h.ShipmentID], placedPacks, placedGrams)
			out.PendingGrams += h.PendingGrams
			out.Estimated = true
		}
		facts = append(facts, fmt.Sprintf("house|%s|%d|%d|%d|%d|%d|%d|%d", h.ShipmentID, h.EntryNo, h.LinkNo, h.Line, h.PlannedPacks, h.ULDPacks,
			h.LoosePacks, h.LooseGrams))
	}
	for _, l := range in.Lots {
		if looseLots[l.ID] {
			facts = append(facts, fmt.Sprintf("lot|%s|%d", l.ID, l.MeasurementNo))
			out.Lots = append(out.Lots, ConfirmedLot{LotID: l.ID, MeasurementNo: l.StoredNo})
		}
	}
	if len(out.Houses) == 0 && len(out.ULDs) == 0 && b.InForce {
		block("booking %s carries none of the consolidation's cargo", b.BookingID)
	}

	// 4. per capacity line: the weight on the cargo-weight basis, the ULDs by type, the hints
	totalTypes := map[string]*ULDTypeUse{}
	for _, bl := range b.Lines {
		l := LoadPlanLine{Line: bl.Line, BookedPieces: bl.Pieces}
		g, ok := toGrams(bl.Weight)
		if !ok && bl.Weight != (kernel.Quantity{}) {
			block("line %d states a weight in %s, which PHY does not convert", bl.Line, bl.Weight.Unit)
		}
		l.AllowanceGrams = g
		used := map[string]int64{}
		for _, u := range out.ULDs {
			if u.Line == bl.Line {
				l.ULDGrams += u.CargoGrams
				used[u.Type]++
			}
		}
		for _, h := range out.Houses {
			if h.Line == bl.Line {
				l.LooseGrams += h.LooseGrams
				l.PendingGrams += h.PendingGrams
				l.Pieces += h.PlannedPacks
			}
		}
		load := l.ULDGrams + l.LooseGrams + l.PendingGrams
		switch {
		case load > 0 && l.AllowanceGrams == 0:
			block("line %d of booking %s states no gross weight: there is nothing to confirm its load against", bl.Line, b.BookingID)
		case load > l.AllowanceGrams:
			block("line %d of the booking carries %s against the %s it confirms: %s over", bl.Line, kgText(load), kgText(l.AllowanceGrams),
				kgText(load-l.AllowanceGrams))
		}
		booked := map[string]int64{}
		for _, e := range bl.ULDs {
			booked[e.Type] += e.Count
		}
		for _, t := range sortedKeys(used) {
			l.ULDTypes = append(l.ULDTypes, ULDTypeUse{Type: t, Booked: booked[t], Used: used[t]})
			if used[t] > booked[t] {
				block("%d %s ULDs are on line %d; it confirms %d", used[t], t, bl.Line, booked[t])
			}
			if totalTypes[t] == nil {
				totalTypes[t] = &ULDTypeUse{Type: t}
			}
			totalTypes[t].Booked += booked[t]
			totalTypes[t].Used += used[t]
		}
		if bl.Pieces > 0 && l.Pieces != bl.Pieces {
			hint("line %d: %d pieces against the %d it confirms (%+d)", bl.Line, l.Pieces, bl.Pieces, l.Pieces-bl.Pieces)
		}
		if cm3, ok := toCubicCm(bl.Volume); ok && cm3 > 0 {
			l.BookedVolumeCm3 = cm3
			if known, seen := volumeKnown[bl.Line]; known || !seen {
				l.VolumeCm3 = volumes[bl.Line]
				if l.VolumeCm3 != cm3 {
					hint("line %d: %.3f m³ against the %.3f m³ it confirms", bl.Line, float64(l.VolumeCm3)/1e6, float64(cm3)/1e6)
				}
			}
		}
		out.AllowanceGrams += l.AllowanceGrams
		out.BookedPieces += bl.Pieces
		out.BookedVolumeCm3 += l.BookedVolumeCm3
		out.VolumeCm3 += l.VolumeCm3
		out.Lines = append(out.Lines, l)
	}
	for _, t := range sortedKeys(totalTypes) {
		out.ULDTypes = append(out.ULDTypes, *totalTypes[t])
	}
	if b.InForce && out.AllowanceGrams == 0 {
		block("booking %s states no gross weight: there is nothing to confirm its load against", b.BookingID)
	}
	out.OccupancyGrams = out.ULDGrams + out.LooseGrams + out.PendingGrams

	facts = append(facts, fmt.Sprintf("booking|%s|%d|%t", b.BookingID, b.CapacityVersion, b.InForce), fmt.Sprintf("holds|%d", holds),
		fmt.Sprintf("consolidation|%s|%s", c.ID(), c.Current().State))
	if fallback {
		facts = append(facts, fmt.Sprintf("bookings|%d", len(b.InForceIDs)))
	}
	slices.Sort(facts)
	sum := sha256.Sum256([]byte(strings.Join(facts, "\n")))
	out.Basis = hex.EncodeToString(sum[:])
	return out
}

// limits checks a completed ULD's weighed cargo and gross against its capacity line's per-ULD limits in force for its
// type, on its planned deck (every deck while its position waits).
func (u LoadPlanULD) limits(bl *BookingLine, plan *ULDPlan, pending bool, block func(string, ...any)) {
	if bl == nil {
		return
	}
	deck := ""
	if plan != nil && !pending {
		deck = plan.Deck
	}
	var gross, cargo int64
	matched := false
	for _, e := range bl.ULDs {
		if e.Type != u.Type || deck != "" && e.Deck != "" && e.Deck != deck {
			continue
		}
		matched = true
		if e.MaxGrossKg > 0 && (gross == 0 || e.MaxGrossKg < gross) {
			gross = e.MaxGrossKg
		}
		if e.MaxCargoKg > 0 && (cargo == 0 || e.MaxCargoKg < cargo) {
			cargo = e.MaxCargoKg
		}
	}
	if !matched {
		block("line %d confirms no %s on the %s deck the ULD of unit %d is planned on", bl.Line, u.Type, deck, u.UnitNo)
		return
	}
	if cargo > 0 && u.CargoGrams > cargo*1000 {
		block("the ULD of unit %d carries %s of cargo against line %d's limit of %d kg per %s now in force", u.UnitNo, kgText(u.CargoGrams), bl.Line, cargo,
			u.Type)
	}
	if gross > 0 && u.GrossKg > gross {
		block("the ULD of unit %d weighs %d kg gross against line %d's limit of %d kg per %s now in force", u.UnitNo, u.GrossKg, bl.Line, gross, u.Type)
	}
}

// reworkedCargo estimates the cargo of a ULD reworked since its last completion: that completion's weighed cargo, less
// the weight of what came off since (as weighed when it was), plus what was loaded since; a ULD never completed, its
// lines' weight.
//
// Since V2.125 (its review, L2) it starts from the last completion's last effective weighing (the airline's re-weighing,
// else the completion's own) and counts what came off and was loaded after that weighing, so that packs taken back
// before a ULD was returned are not counted on it again.
func reworkedCargo(x *LoadExecution, linesGrams int64) int64 {
	b := x.state.BuildUp
	if len(b.Completions) == 0 || len(b.Reopens) == 0 {
		return linesGrams
	}
	done := b.Completions[len(b.Completions)-1]
	if done.WeighingNo < 1 || done.WeighingNo > len(b.Weighings) {
		return linesGrams
	}
	weighing := b.Weighings[done.WeighingNo-1]
	grams, seen, lines := done.CargoKg*1000, weighing.ReversalsSeen, weighing.LinesSeen
	for _, r := range b.Reweighings {
		if r.CompletionNo == done.No {
			grams, seen = r.CargoKg*1000, r.ReversalsSeen
		}
	}
	// what came off the lines the weighing saw, as weighed; the lines loaded since by what they carry now, their own
	// reversals in it already (the V2.141 review's L1: a line's figure in force is after its allotment's reversals)
	for _, r := range x.state.Reversals[min(seen, len(x.state.Reversals)):] {
		if r.LineNo > lines {
			continue
		}
		w := r.GrossWeight
		if r.Weighed != (kernel.Quantity{}) {
			w = r.Weighed
		}
		g, _ := toGrams(w)
		grams -= g
	}
	for _, l := range x.state.Lines[min(lines, len(x.state.Lines)):] {
		_, w, _ := x.lineLive(l.No)
		g, _ := toGrams(kernel.Quantity{Unit: l.GrossWeight.Unit, Amount: w})
		grams += g
	}
	return max(grams, 0)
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

// ConfirmedULD is a ULD a confirmation counted: its build-up, its capacity line, the completion in force and its cargo
// weight.
type ConfirmedULD struct {
	ExecutionID  LoadExecutionID
	Line         int
	CompletionNo int
	ReweighingNo int // the airline's re-weighing it counted (0: the completion's weighing; V2.125)
	CargoKg      int64
}

// ConfirmedLine is a capacity line a confirmation counted: its allowance and the cargo on it, on ULDs and loose.
type ConfirmedLine struct {
	Line           int
	AllowanceGrams int64
	ULDGrams       int64
	LooseGrams     int64
}

// ConfirmedHouse is a house a confirmation counted: its entry, its link (0: none), its planned packs, those on the
// booking's ULDs and those loose, with the loose packs' weight.
type ConfirmedHouse struct {
	ShipmentID   ShipmentID
	EntryNo      int
	LinkNo       int
	Line         int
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
	Lines           []ConfirmedLine
	ULDs            []ConfirmedULD
	Houses          []ConfirmedHouse
	Lots            []ConfirmedLot // V2.135 (HO-N1)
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
	if at.Before(c.lastChange()) || at.Before(check.Latest) {
		return nil, fmt.Errorf("%w: a confirmation is dated not before the consolidation's latest change nor the facts it counts", ErrInvalidChange)
	}
	p := &LoadPlanConfirmation{TenantID: tenant, ConsolidationID: c.ID(), BookingID: check.BookingID, No: no, CapacityVersion: check.CapacityVersion,
		AllowanceGrams: check.AllowanceGrams, ULDGrams: check.ULDGrams, LooseGrams: check.LooseGrams, Pieces: check.Pieces, Basis: check.Basis, By: by,
		At: at.UTC(), Lots: append([]ConfirmedLot(nil), check.Lots...)}
	used := map[int]bool{}
	for _, u := range check.ULDs {
		used[u.Line] = true
	}
	for _, h := range check.Houses {
		used[h.Line] = true
	}
	for _, l := range check.Lines {
		if used[l.Line] {
			p.Lines = append(p.Lines, ConfirmedLine{Line: l.Line, AllowanceGrams: l.AllowanceGrams, ULDGrams: l.ULDGrams, LooseGrams: l.LooseGrams})
		}
	}
	for _, u := range check.ULDs {
		p.ULDs = append(p.ULDs, ConfirmedULD{ExecutionID: u.ExecutionID, Line: u.Line, CompletionNo: u.CompletionNo, ReweighingNo: u.ReweighingNo,
			CargoKg: u.CargoGrams / 1000})
	}
	for _, h := range check.Houses {
		p.Houses = append(p.Houses, ConfirmedHouse{ShipmentID: h.ShipmentID, EntryNo: h.EntryNo, LinkNo: h.LinkNo, Line: h.Line, PlannedPacks: h.PlannedPacks,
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
	of, _, _ := c.ULDBooking(x.state.LoadUnitNo)
	if of == "" || link.BookingID == "" || link.BookingID == of {
		return nil
	}
	return fmt.Errorf("%w: house %s is planned on booking %s, the ULD of unit %d on %s", ErrULDBooking, shipment, link.BookingID, x.state.LoadUnitNo,
		of)
}

// ULDAssignment is a planned ULD assigned to a line of its booking's capacity in force (V2.123; 验收标准 八.3c): when the
// airline changes the booking, a ULD planned under the earlier capacity version is assigned explicitly, never moved by
// its line's number. It names the booking, the capacity version and the line.
type ULDAssignment struct {
	No              int
	BookingID       string
	CapacityVersion int
	CapacityLine    int
	By              string
	At              time.Time
	EnteredAt       time.Time
}

// UnitAssignment is an assignment written since the consolidation was loaded, with its unit.
type UnitAssignment struct {
	UnitNo int
	ULDAssignment
}

// ULDBooking is the booking, capacity version and line a planned ULD is on: its latest assignment's, else its plan's
// (none: an empty booking).
func (c *Consolidation) ULDBooking(no int) (booking string, version, line int) {
	if no < 1 || no > len(c.state.LoadUnits) || c.state.LoadUnits[no-1].ULD == nil {
		return "", 0, 0
	}
	u := c.state.LoadUnits[no-1]
	if n := len(u.Assignments); n > 0 {
		a := u.Assignments[n-1]
		return a.BookingID, a.CapacityVersion, a.CapacityLine
	}
	return u.ULD.BookingID, u.ULD.CapacityVersion, u.ULD.CapacityLine
}

// AssignULD assigns a planned ULD, built or not, to a line of a booking's capacity version (the version in force, as
// the application reads it from BOOK first), while the consolidation is OPEN or CLOSED, dated not before its latest
// change. It answers the assignment's number.
func (c *Consolidation) AssignULD(no int, booking string, version, line int, by string, at time.Time) (int, error) {
	if s := c.Current().State; s != StateOpen && s != StateClosed {
		return 0, fmt.Errorf("%w: a ULD of a consolidation that is %s is not assigned", ErrInvalidTransition, s)
	}
	if no < 1 || no > len(c.state.LoadUnits) || c.state.LoadUnits[no-1].ULD == nil || c.state.LoadUnits[no-1].Status == UnitRemoved {
		return 0, fmt.Errorf("%w: unit %d is no ULD planned", ErrInvalidLoadUnit, no)
	}
	if !identifier(booking) || version < 1 || line < 1 {
		return 0, fmt.Errorf("%w: a booking, its capacity version and a line", ErrInvalidLoadUnit)
	}
	if blank(by) || at.IsZero() || at.Before(c.lastChange()) {
		return 0, fmt.Errorf("%w: author and business time not before the consolidation's last change", ErrInvalidChange)
	}
	u := &c.state.LoadUnits[no-1]
	a := ULDAssignment{No: len(u.Assignments) + 1, BookingID: booking, CapacityVersion: version, CapacityLine: line, By: by, At: at.UTC()}
	u.Assignments = append(u.Assignments, a)
	c.assigned = append(c.assigned, no)
	c.pending = append(c.pending, Event{Type: eventLoadUnitAssigned, At: at.UTC(), TenantID: c.state.TenantID, SubjectID: string(c.ID()),
		ConsolidationID: c.ID(), ItemNo: no, Reason: booking})
	return a.No, nil
}

// AddedAssignments are the assignments made since the consolidation was loaded.
func (c *Consolidation) AddedAssignments() []UnitAssignment {
	var out []UnitAssignment
	for _, no := range c.assigned {
		as := c.state.LoadUnits[no-1].Assignments
		out = append(out, UnitAssignment{UnitNo: no, ULDAssignment: as[len(as)-1]})
	}
	return out
}

// StampAssignments records when the assignments made since were entered.
func (c *Consolidation) StampAssignments(entered time.Time) {
	for _, no := range c.assigned {
		as := c.state.LoadUnits[no-1].Assignments
		if a := &as[len(as)-1]; a.EnteredAt.IsZero() {
			a.EnteredAt = entered.UTC()
		}
	}
}

// PlansULDs reports whether the consolidation has planned a ULD, removed since or not: its deliveries then pass the
// booking's load plan (验收标准 八.3b; 八.7b 11: a consolidation that took up ULD load plans keeps the gate though all its
// cargo ends up loose), and what of its houses is not loaded may be re-planned (八.7b); a consolidation of loose cargo
// only delivers and re-plans as in stages 3 and 4.
func (c *Consolidation) PlansULDs() bool {
	for _, u := range c.state.LoadUnits {
		if u.ULD != nil {
			return true
		}
	}
	return false
}

// DeliveryHolds is the gate of a delivery at time at (验收标准 八.3): the booking's latest confirmation holds against its
// load plan checked now (the same basis, nothing blocking) and is dated not after the delivery (the review of V2.124,
// M1); else ErrLoadPlanNotConfirmed, saying why.
func DeliveryHolds(check LoadPlanCheck, latest *LoadPlanConfirmation, at time.Time) error {
	switch {
	case latest.Holds(check) && at.Before(latest.At):
		return fmt.Errorf("%w: the delivery is dated %s, before booking %s's confirmation %d of %s", ErrLoadPlanNotConfirmed, at.UTC().Format(time.RFC3339),
			check.BookingID, latest.No, latest.At.UTC().Format(time.RFC3339))
	case latest.Holds(check):
		return nil
	case latest == nil:
		return fmt.Errorf("%w: booking %s's load plan is not confirmed; confirm it before the delivery", ErrLoadPlanNotConfirmed, check.BookingID)
	case len(check.Blocks) > 0:
		return fmt.Errorf("%w: booking %s's load plan no longer holds: %s", ErrLoadPlanNotConfirmed, check.BookingID, strings.Join(check.Blocks, "; "))
	}
	return fmt.Errorf("%w: booking %s's load plan changed since its confirmation %d; confirm it again before the delivery", ErrLoadPlanNotConfirmed,
		check.BookingID, latest.No)
}
