package domain

import (
	"math/big"
	"slices"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// A lot whose packs are loaded in more than one load execution (a house split over two containers) has one measure
// to give: the executions' parts of it must add up to it, not be worked out each for itself (found by the
// review of V2.79). AllotLots does it over the executions that hold live packs of the lots, and HouseMeasureAllotted
// reads the result; the figures are computed on every read and nothing is stored.

type allotKey struct {
	execution LoadExecutionID
	lot       CargoLotID
}

type allotPart struct{ weight, volume kernel.Quantity }

// Allotment is the part of each lot's measure that the apportioned live packs of each execution take.
type Allotment struct{ parts map[allotKey]allotPart }

func (a Allotment) part(execution LoadExecutionID, lot CargoLotID) (weight, volume kernel.Quantity, ok bool) {
	p, ok := a.parts[allotKey{execution, lot}]
	return p.weight, p.volume, ok
}

// apportioned is what the apportioned live packs of a lot take of its latest measure m: the measure less what the
// live lines measured for themselves took (never below zero), as the share of the lot's packs received and not
// measured for themselves that the apportioned packs are, rounded down, or all of it when they complete the lot.
// Lines measured for themselves are believed: when they exceed the measure the rest is zero and the lot's total
// exceeds its measure.
func apportioned(m Measurement, received, measuredPacks, measuredWeight, measuredVolume, packs int64) (weight, volume int64) {
	rest := received - measuredPacks
	weight, volume = max(m.GrossWeight.Amount-measuredWeight, 0), max(m.Volume.Amount-measuredVolume, 0)
	if packs < rest {
		weight, volume = share(weight, packs, rest), share(volume, packs, rest)
	}
	return weight, volume
}

// taken is what lines measured for themselves took of a lot's measure m, in a unit the two can be compared in. When
// every line that took anything is in the unit of m (or m is empty) it is the lot's measure as it is and the amounts
// added as they are, exactly as before V2.84, so with one unit throughout no figure moves. When a line is in another
// unit, everything is converted first, to grams or cubic centimetres (convert, rounding up, as the limits check does)
// and the subtraction is made there, and the measure comes back in that base unit: converting back to the unit of m
// would have to round a figure that the base unit holds exactly. When m or a line is in a unit that cannot be
// converted, the two cannot be compared and the amounts are taken off as they are, as before V2.84: the figure that
// comes of it is not taken for a good one, because the quantity in the unit that cannot be converted (the lot's
// measure, or the line, which the sums add in its own unit) makes the house's sum, and the container's check, say so
// (WeightSum, VolumeSum, unitCargo). A line that took nothing counts for nothing.
func taken(m kernel.Quantity, lines []kernel.Quantity, convert func(kernel.Quantity) (int64, bool), base kernel.UnitCode) (kernel.Quantity, int64) {
	var sum int64
	same := true
	for _, q := range lines {
		sum += q.Amount
		if q.Amount != 0 && q.Unit != m.Unit {
			same = false
		}
	}
	if same || m == (kernel.Quantity{}) {
		return m, sum
	}
	measure, ok := convert(m)
	var total int64
	for _, q := range lines {
		if q.Amount == 0 {
			continue
		}
		v, convertible := convert(q)
		ok = ok && convertible
		total = addCapped(total, v)
	}
	if !ok {
		return m, sum
	}
	return kernel.Quantity{Unit: base, Amount: measure}, total
}

// lotPart is what the apportioned live packs of a lot take of its latest measure m: apportioned, with what the lines
// measured for themselves took of the weight and of the volume (lines) taken off in a unit they can be compared in.
// Each figure is in the unit of the lot's measure, or in grams or cubic centimetres where a line was in another unit.
func lotPart(m Measurement, received, measuredPacks int64, weights, volumes []kernel.Quantity, packs int64) (weight, volume kernel.Quantity) {
	mw, tw := taken(m.GrossWeight, weights, toGrams, "GRM")
	mv, tv := taken(m.Volume, volumes, toCubicCm, "CMQ")
	w, v := apportioned(Measurement{GrossWeight: mw, Volume: mv}, received, measuredPacks, tw, tv, packs)
	return kernel.Quantity{Unit: mw.Unit, Amount: w}, kernel.Quantity{Unit: mv.Unit, Amount: v}
}

// AllotLots is what the apportioned live packs of each execution of xs take of each measured lot's measure: since V2.141
// the sum of the figures their lines carry (LT-1, V2.125 L2), not a division made on every read. A line took its share
// when it was loaded, and takes it again only when its lot is measured again or a transfer derives its measure
// (ReapportionLot); so a container's or a ULD's part of a lot does not move when another loads, unloads or takes back
// packs of it. Lines in different units are added in grams or cubic centimetres. A lot with no measurement or holding
// nothing has nothing allotted. An execution passed twice counts once (by execution id) and a nil element is skipped;
// no caller does either.
func AllotLots(xs []*LoadExecution, lots map[CargoLotID]*CargoLot) Allotment {
	out := Allotment{parts: map[allotKey]allotPart{}}
	counted := map[LoadExecutionID]bool{}
	for _, x := range xs {
		if x == nil || counted[x.state.ExecutionID] {
			continue // no caller passes an execution twice or a nil one; if one did, it counts once, or not at all
		}
		counted[x.state.ExecutionID] = true
		for _, line := range x.state.Lines {
			live, w, v := x.lineLive(line.No)
			lot, known := lots[line.LotID]
			if live == 0 || !known || line.Basis != BasisApportioned {
				continue
			}
			if _, measured := lot.Measured(); !measured || lot.Holds() <= 0 {
				continue
			}
			key := allotKey{x.state.ExecutionID, line.LotID}
			p := out.parts[key]
			p.weight = added(p.weight, kernel.Quantity{Unit: line.GrossWeight.Unit, Amount: w}, toGrams, "GRM")
			if line.Volume.Unit != "" {
				p.volume = added(p.volume, kernel.Quantity{Unit: line.Volume.Unit, Amount: v}, toCubicCm, "CMQ")
			}
			out.parts[key] = p
		}
	}
	return out
}

// added is a plus b: in their unit when they share it (or one is empty), else in the base unit, each converted first
// (rounding up, as the limits check does); when one cannot be converted the amounts are added as they are, in a's unit.
func added(a, b kernel.Quantity, convert func(kernel.Quantity) (int64, bool), base kernel.UnitCode) kernel.Quantity {
	switch {
	case a == (kernel.Quantity{}):
		return b
	case a.Unit == b.Unit:
		return kernel.Quantity{Unit: a.Unit, Amount: addCapped(a.Amount, b.Amount)}
	}
	x, ok1 := convert(a)
	y, ok2 := convert(b)
	if !ok1 || !ok2 {
		return kernel.Quantity{Unit: a.Unit, Amount: addCapped(a.Amount, b.Amount)}
	}
	return kernel.Quantity{Unit: base, Amount: addCapped(x, y)}
}

// divide splits total over parts in proportion to their sizes by the largest remainder: each takes its share rounded
// down, and the units that are left go one each to the parts with the largest remainders, equal remainders to the
// part that comes first (the parts are in tie order). The result adds up to total exactly.
func divide(total int64, sizes []int64) []int64 {
	var all int64
	for _, n := range sizes {
		all += n
	}
	out := make([]int64, len(sizes))
	remainders := make([]*big.Int, len(sizes))
	left := total
	for i, n := range sizes {
		product := new(big.Int).Mul(big.NewInt(total), big.NewInt(n))
		quotient, remainder := new(big.Int).QuoRem(product, big.NewInt(all), new(big.Int))
		out[i], remainders[i] = quotient.Int64(), remainder
		left -= out[i]
	}
	index := make([]int, len(sizes))
	for i := range index {
		index[i] = i
	}
	slices.SortStableFunc(index, func(a, b int) int { return remainders[b].Cmp(remainders[a]) })
	for _, i := range index[:left] {
		out[i]++
	}
	return out
}
