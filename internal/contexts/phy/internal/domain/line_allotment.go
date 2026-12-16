package domain

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// The weight a load line carries (V2.141; 验收标准_阶段5收尾_状况组合.md 八; LT-1, V2.125 L2; the owner's twenty-second
// decision, 2). A line measured for itself carries what it was loaded at. A line apportioned from its lot's measure
// takes its share once, when it is loaded, and again only when what is known of the lot's weight changes: the lot
// measured again, a transfer out deriving its measure, or packs of the lot loaded weighed for themselves, which says what
// the rest weighs (the owner's twenty-third decision: a container holding the rest may be pushed over its limits, and is
// held). Then every line of the lot on board that is apportioned takes its share (ReapportionLot). An unload, a
// take-back, a load by share and a receipt move nothing of another execution: what a line weighed for itself took stays
// known when it comes off. Every reader (a ULD's expected gross and its weighing, the load plan, the cost basis, the
// load evidence, the container limits) reads that one figure.

// What causes a re-apportionment.
const (
	AllotmentOfMeasurement = "MEASUREMENT"  // the lot measured again, or a transfer deriving its measure
	AllotmentOfWeighedLine = "WEIGHED_LINE" // packs of the lot loaded weighed for themselves
)

// Loaded is what the line was loaded with: its weight, volume and the measurement of its lot they were apportioned from
// (0 for a line measured for itself), whatever it took since.
func (l LoadLine) Loaded() (weight, volume kernel.Quantity, measurementNo int) {
	if len(l.Allotments) == 0 {
		return l.GrossWeight, l.Volume, l.MeasurementNo
	}
	return l.LoadedGrossWeight, l.LoadedVolume, l.LoadedMeasurementNo
}

// LineAllotment is one re-apportionment of a line: the measurement of its lot it took its share of, the weight and
// volume of its packs on board then, and how many reversals the execution held then (those came off before; the ones
// recorded after take theirs off the allotted figure).
type LineAllotment struct {
	MeasurementNo int
	Cause         string
	GrossWeight   kernel.Quantity
	Volume        kernel.Quantity
	ReversalsSeen int
	At            time.Time
	// EnteredAt is when PHY entered it.
	EnteredAt time.Time
}

// allottedAfter is how many of its execution's reversals the line's figure in force already leaves out: those its last
// allotment saw; none for a line never re-apportioned.
func (l LoadLine) allottedAfter() int {
	if n := len(l.Allotments); n > 0 {
		return l.Allotments[n-1].ReversalsSeen
	}
	return 0
}

// allotments counts the re-apportionments of the execution's lines.
func (x *LoadExecution) allotments() int {
	n := 0
	for _, l := range x.state.Lines {
		n += len(l.Allotments)
	}
	return n
}

// ReapportionLot gives the lines of lot on board that are apportioned from its measure their share of its latest
// measure, at the time given (the measurement's, the transfer's, or the weighed line's) and for the cause given: over
// the executions xs, which are all that hold live packs of the lot. The lot's measure less what its live lines measured for themselves took, as the share of its
// packs held and not measured for themselves that the apportioned packs on board are, or all of it when they complete
// the lot (apportioned, lotPart), is divided over the lines by their packs on board by the largest remainder, ties to
// the lower load unit number, then the lower execution id, then the lower line. It answers the executions it changed,
// which the caller saves. A lot with no measure, holding nothing, or with no apportioned line on board changes nothing;
// a line already at the lot's latest measure that carries its share is left.
//
// While the lot has received packs after its latest measurement, its measure is not of what it holds and nothing is
// divided by it (V2.142; the owner's twenty-fifth decision): the lines keep what they carry, and take their share when
// the lot is measured again.
func ReapportionLot(lot *CargoLot, xs []*LoadExecution, cause string, at time.Time) []*LoadExecution {
	if lot.ReceivedSinceMeasured() {
		return nil
	}
	m, measured := lot.Measured()
	if !measured || lot.Holds() <= 0 {
		return nil
	}
	type take struct {
		x     *LoadExecution
		line  int
		packs int64
	}
	var takes []take
	var measuredPacks int64
	var weights, volumes []kernel.Quantity
	counted := map[LoadExecutionID]bool{}
	for _, x := range xs {
		if x == nil || counted[x.state.ExecutionID] {
			continue
		}
		counted[x.state.ExecutionID] = true
		for _, line := range x.state.Lines {
			live, w, v := x.lineLive(line.No)
			if line.LotID != lot.ID() || live == 0 {
				continue
			}
			if line.Basis != BasisApportioned {
				measuredPacks += live
				weights = append(weights, kernel.Quantity{Unit: line.GrossWeight.Unit, Amount: w})
				volumes = append(volumes, kernel.Quantity{Unit: line.Volume.Unit, Amount: v})
				continue
			}
			takes = append(takes, take{x, line.No, live})
		}
	}
	if len(takes) == 0 {
		return nil
	}
	slices.SortFunc(takes, func(a, b take) int {
		if a.x.state.LoadUnitNo != b.x.state.LoadUnitNo {
			return a.x.state.LoadUnitNo - b.x.state.LoadUnitNo
		}
		if c := strings.Compare(string(a.x.state.ExecutionID), string(b.x.state.ExecutionID)); c != 0 {
			return c
		}
		return a.line - b.line
	})
	sizes := make([]int64, len(takes))
	var packs int64
	for i, k := range takes {
		sizes[i], packs = k.packs, packs+k.packs
	}
	weight, volume := lotPart(m, lot.Holds(), measuredPacks, weights, volumes, packs)
	ws, vs := divide(weight.Amount, sizes), divide(volume.Amount, sizes)
	var changed []*LoadExecution
	for i, k := range takes {
		l := &k.x.state.Lines[k.line-1]
		a := LineAllotment{MeasurementNo: m.No, Cause: cause, GrossWeight: kernel.Quantity{Unit: weight.Unit, Amount: ws[i]},
			ReversalsSeen: len(k.x.state.Reversals), At: at.UTC()}
		if volume.Unit != "" {
			a.Volume = kernel.Quantity{Unit: volume.Unit, Amount: vs[i]}
		}
		// a line at the lot's latest measure that carries its share already is left
		_, w, v := k.x.lineLive(k.line)
		if l.MeasurementNo == m.No && (kernel.Quantity{Unit: l.GrossWeight.Unit, Amount: w}) == a.GrossWeight &&
			(a.Volume == (kernel.Quantity{}) && l.Volume == (kernel.Quantity{}) || (kernel.Quantity{Unit: l.Volume.Unit, Amount: v}) == a.Volume) {
			continue
		}
		if len(l.Allotments) == 0 {
			l.LoadedGrossWeight, l.LoadedVolume, l.LoadedMeasurementNo = l.GrossWeight, l.Volume, l.MeasurementNo
		}
		l.Allotments = append(slices.Clone(l.Allotments), a)
		l.GrossWeight, l.Volume, l.MeasurementNo = a.GrossWeight, a.Volume, a.MeasurementNo
		if !slices.Contains(k.x.allotted, k.line-1) {
			k.x.allotted = append(k.x.allotted, k.line-1)
		}
		if !slices.Contains(changed, k.x) {
			changed = append(changed, k.x)
		}
	}
	return changed
}

// allotmentsWhole checks restored lines' allotments: only on a line apportioned from its lot's measure, in order of the
// measurement, each after what the line was loaded at, seeing no fewer reversals than the one before and no more than
// the execution holds, and the line's figure in force the last one's.
func (x *LoadExecution) allotmentsWhole() error {
	for _, l := range x.state.Lines {
		if len(l.Allotments) == 0 {
			if l.LoadedGrossWeight != (kernel.Quantity{}) || l.LoadedVolume != (kernel.Quantity{}) || l.LoadedMeasurementNo != 0 {
				return fmt.Errorf("line %d's loaded figure with no allotment", l.No)
			}
			continue
		}
		no, seen := l.LoadedMeasurementNo, 0
		for _, a := range l.Allotments {
			// an allotment is of a line with packs on board then (the review's M3)
			on := l.Packs
			for _, r := range x.state.Reversals {
				if r.LineNo == l.No && r.No <= a.ReversalsSeen {
					on -= r.Packs
				}
			}
			if on < 1 {
				return fmt.Errorf("line %d's allotment when it had no pack on board", l.No)
			}
			if l.Basis != BasisApportioned || a.MeasurementNo < no || a.ReversalsSeen < seen || a.ReversalsSeen > len(x.state.Reversals) ||
				a.GrossWeight.Amount < 0 || a.Volume.Amount < 0 || a.At.IsZero() || (a.Cause != AllotmentOfMeasurement && a.Cause != AllotmentOfWeighedLine) {
				return fmt.Errorf("line %d's allotments", l.No)
			}
			no, seen = a.MeasurementNo, a.ReversalsSeen
		}
		last := l.Allotments[len(l.Allotments)-1]
		if l.GrossWeight != last.GrossWeight || l.Volume != last.Volume || l.MeasurementNo != last.MeasurementNo || l.LoadedMeasurementNo < 1 {
			return fmt.Errorf("line %d's figure is not its last allotment's", l.No)
		}
	}
	return nil
}
