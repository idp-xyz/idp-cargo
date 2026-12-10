package domain

import (
	"errors"
	"fmt"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// V2.128 (验收标准 八.7c, the owner's eighth decision): received cartons a re-plan moves to a new shipment are not
// received again. They move from the house's lot to a lot of the new shipment at the same facility, weighed unless
// all the lot holds moves; the source's measure of what stays is derived; the screening goes with the cartons.

var ErrInvalidTransfer = errors.New("phy: invalid transfer of packs between cargo lots")

// LotTransfer is a transfer of packs out of a lot to the lot of another shipment, with the evidence of the
// relabelling (LabelReference: the new labels' reference).
type LotTransfer struct {
	No           int
	ToLotID      CargoLotID
	ToShipmentID ShipmentID
	Packs        int64
	// Damaged is how many of the cartons that move are not in good condition, as DamagedCondition (八.7d 1; the check
	// of the corrections, N5): the new lot takes them on a line of their own.
	Damaged          int64
	DamagedCondition Condition
	PackageType      string
	LabelReference   string
	Evidence         Evidence
	By               string
	At               time.Time
	EnteredAt        time.Time
	// ReceiptLines, MeasurementNo and ScreeningNo are the source's state just before (八.7d 2): its receipt lines, its
	// latest measurement version and its latest screening (0 for none). The database checks them against the facts.
	ReceiptLines  int
	MeasurementNo int
	ScreeningNo   int
}

// LotTransferRequest is what moves: Packs of the source lot to a new lot ToLotID of the shipment FUL plans in
// Intent, with the moved cartons' Weighing (required unless all the source holds moves).
type LotTransferRequest struct {
	ToLotID CargoLotID
	Intent  LoadIntent
	Packs   int64
	// Damaged of the cartons that move are not in good condition, as DamagedCondition, a combination the lot holds them in
	// (since V2.138; empty: the lot's only combination not good, which it must name when it holds two); DamagedStated
	// says the request states it, which it must when the source holds cartons not in good condition (N5).
	Damaged          int64
	DamagedCondition Condition
	DamagedStated    bool
	PackageType      string // empty: the type of the source's first line
	Weighing         *Measurement
	LabelReference   string
	Evidence         Evidence
	// SourceIntent is FUL's plan of the source lot's shipment now, and SourceEntryPacks the packs PHY's live entry of it
	// plans, which the re-plan refreshes only after the transfer: a transfer belongs to a re-plan, which cut the source's
	// plan by at least the packs that move first (八.7d 4; against the entry, the check of the corrections, N1).
	SourceIntent     LoadIntent
	SourceEntryPacks int64
}

// TransferPacks moves packs of src that are not loaded (liveLoaded counts the lot's live load lines) to a new lot of
// another shipment at src's facility, and returns it. src records the transfer out and, when it was measured and
// keeps packs, a DERIVED measurement of what stays: its latest less the weighing. The new lot opens RECEIVING with
// the transfer as its first line, the weighing as its measurement (or src's latest, CARRIED, when all src held
// moves unweighed) and, for AIR cargo, src's latest screening inherited.
func TransferPacks(src *CargoLot, r LotTransferRequest, liveLoaded int64, by string, at time.Time) (*CargoLot, error) {
	st, i, s := &src.state, r.Intent, r.SourceIntent
	held := src.Holds()
	if r.DamagedCondition == "" && r.Damaged > 0 { // since V2.138: the lot's only combination not good, else it is named
		var harmed []Condition
		for _, c := range src.ConditionCounts() {
			if c.Condition != ConditionGood {
				harmed = append(harmed, c.Condition)
			}
		}
		switch len(harmed) {
		case 1:
			r.DamagedCondition = harmed[0]
		case 0:
		default:
			return nil, fmt.Errorf("%w: lot %s holds packs not in good condition as %v: name the one the %d that move are in", ErrInvalidTransfer,
				src.state.LotID, harmed, r.Damaged)
		}
	}
	if r.PackageType == "" {
		r.PackageType = st.Lines[0].PackageType
	}
	switch {
	case st.State == LotClosed:
		return nil, fmt.Errorf("%w: lot %s is closed", ErrInvalidTransfer, st.LotID)
	case !identifier(string(r.ToLotID)) || r.ToLotID == st.LotID:
		return nil, fmt.Errorf("%w: the new lot's id", ErrInvalidTransfer)
	case i.ShipmentID == st.ShipmentID || !identifier(string(i.ShipmentID)) || i.Status != IntentPlanned || !i.Scope.valid() || i.Mode != st.Mode:
		return nil, fmt.Errorf("%w: FUL plans another shipment %s of the lot's mode", ErrInvalidTransfer, i.ShipmentID)
	case r.Packs < 1 || liveLoaded < 0 || r.Packs > held-liveLoaded:
		return nil, fmt.Errorf("%w: %d packs; lot %s holds %d, %d of them loaded", ErrConservation, r.Packs, st.LotID, held, liveLoaded)
	case !text(r.LabelReference):
		return nil, fmt.Errorf("%w: the new labels' reference", ErrInvalidTransfer)
	case !r.Evidence.valid(at):
		return nil, ErrInvalidEvidence
	}
	damaged := src.damagedHeld()
	switch {
	case !packageType(r.PackageType) || r.Damaged < 0 || r.Damaged > r.Packs || (r.Damaged > 0) != (r.DamagedCondition != "") ||
		r.DamagedCondition == ConditionGood || (r.DamagedCondition != "" && !r.DamagedCondition.valid()):
		return nil, fmt.Errorf("%w: the moved cartons' package type, and how many are not in good condition and how", ErrInvalidTransfer)
	case damaged > 0 && !r.DamagedStated:
		return nil, fmt.Errorf("%w: lot %s holds %d cartons not in good condition: state how many of those that move are", ErrInvalidTransfer, st.LotID,
			damaged)
	case r.Damaged > damaged, r.Packs-r.Damaged > held-damaged:
		return nil, fmt.Errorf("%w: %d of %d packs not in good condition; lot %s holds %d so of %d", ErrInvalidTransfer, r.Damaged, r.Packs, st.LotID,
			damaged, held)
	case r.Damaged > src.conditionPacks()[r.DamagedCondition]: // since V2.138: in the combination named
		return nil, fmt.Errorf("%w: %d packs %s move; lot %s holds %d so", ErrInvalidTransfer, r.Damaged, r.DamagedCondition, st.LotID,
			src.conditionPacks()[r.DamagedCondition])
	case s.ShipmentID != st.ShipmentID || s.Status != IntentPlanned || !s.Scope.valid() || s.Scope.Packs > r.SourceEntryPacks-r.Packs:
		return nil, fmt.Errorf("%w: FUL plans %d packs of %s, its entry in PHY %d: a transfer follows a re-plan that cut at least the %d that move",
			ErrInvalidTransfer, s.Scope.Packs, st.ShipmentID, r.SourceEntryPacks, r.Packs)
	case r.Packs > i.Scope.Packs:
		return nil, fmt.Errorf("%w: %d packs move, FUL plans %d of %s", ErrInvalidTransfer, r.Packs, i.Scope.Packs, i.ShipmentID)
	case !obligationsOf(s, i):
		return nil, fmt.Errorf("%w: %s plans no obligation %s plans", ErrInvalidTransfer, i.ShipmentID, st.ShipmentID)
	}
	if err := src.changeable(by, at); err != nil {
		return nil, err
	}
	whole := r.Packs == held
	latest, measured := src.Measured()
	var weighed Measurement
	if r.Weighing != nil {
		weighed = *r.Weighing
		w := weighed
		switch {
		case !w.Method.measured() || w.GrossWeight.Amount < 1 || w.GrossWeight.Unit != i.Scope.GrossWeight.Unit:
			return nil, fmt.Errorf("%w: the moved cartons are weighed in %s", ErrInvalidTransfer, i.Scope.GrossWeight.Unit)
		case w.Volume != (kernel.Quantity{}) && (!w.Volume.Unit.Valid() || w.Volume.Amount < 1 || (i.Scope.Volume.Unit != "" && w.Volume.Unit != i.Scope.Volume.Unit)):
			return nil, fmt.Errorf("%w: the moved cartons' volume in the plan's unit", ErrInvalidTransfer)
		case !w.Evidence.valid(at):
			return nil, ErrInvalidEvidence
		}
		if latest, ok := src.Measured(); ok && latest.Volume != (kernel.Quantity{}) && w.Volume.Unit != latest.Volume.Unit {
			return nil, fmt.Errorf("%w: the lot's measure has a volume in %s: measure the moved cartons' too (八.7c 3)", ErrInvalidTransfer, latest.Volume.Unit)
		}
		for _, g := range w.Groups {
			if g.Count < 1 || !packageType(g.PackageType) || g.LengthMM < 1 || g.WidthMM < 1 || g.HeightMM < 1 {
				return nil, fmt.Errorf("%w: package group", ErrInvalidTransfer)
			}
		}
	} else if !whole {
		return nil, fmt.Errorf("%w: %d of the %d packs lot %s holds move: weigh them (八.7c 3)", ErrInvalidTransfer, r.Packs, held, st.LotID)
	} else if measured && latest.GrossWeight.Unit != i.Scope.GrossWeight.Unit {
		return nil, fmt.Errorf("%w: the lot's measure is in %s, FUL plans %s: weigh the cartons", ErrInvalidTransfer, latest.GrossWeight.Unit,
			i.Scope.GrossWeight.Unit)
	}
	var derived Measurement
	if !whole && measured {
		if latest.GrossWeight.Unit != weighed.GrossWeight.Unit {
			return nil, fmt.Errorf("%w: the weighing is in %s, the lot's measure in %s", ErrInvalidTransfer, weighed.GrossWeight.Unit, latest.GrossWeight.Unit)
		}
		derived = Measurement{GrossWeight: kernel.Quantity{Unit: latest.GrossWeight.Unit, Amount: latest.GrossWeight.Amount - weighed.GrossWeight.Amount},
			Method: MethodDerived, Evidence: r.Evidence}
		if derived.GrossWeight.Amount < 1 {
			return nil, fmt.Errorf("%w: the moved cartons weigh %d of the lot's %d %s: weigh the lot again", ErrInvalidTransfer,
				weighed.GrossWeight.Amount, latest.GrossWeight.Amount, latest.GrossWeight.Unit)
		}
		if latest.Volume != (kernel.Quantity{}) && weighed.Volume != (kernel.Quantity{}) {
			if latest.Volume.Unit != weighed.Volume.Unit || latest.Volume.Amount-weighed.Volume.Amount < 1 {
				return nil, fmt.Errorf("%w: the moved cartons' volume against the lot's %d %s: measure the lot again", ErrInvalidTransfer,
					latest.Volume.Amount, latest.Volume.Unit)
			}
			derived.Volume = kernel.Quantity{Unit: latest.Volume.Unit, Amount: latest.Volume.Amount - weighed.Volume.Amount}
		}
	}
	dst := &CargoLot{state: CargoLotState{TenantID: st.TenantID, LotID: r.ToLotID, ShipmentID: i.ShipmentID, Facility: st.Facility, Mode: st.Mode,
		State: LotReceiving, Expected: Expected{Revision: i.Revision, PlanVersion: i.PlanVersion, Scope: i.Scope}}}
	ev := r.Evidence
	ev.OccurredAt = ev.OccurredAt.UTC()
	no := len(st.Transfers) + 1
	// the good cartons on the first line, those not in good condition on a line of their own (N5)
	for _, part := range []struct {
		packs     int64
		condition Condition
	}{{r.Packs - r.Damaged, ConditionGood}, {r.Damaged, r.DamagedCondition}} {
		if part.packs > 0 {
			n := len(dst.state.Lines) + 1
			dst.state.Lines = append(dst.state.Lines, ReceiptLine{No: n, Packs: part.packs, PackageType: r.PackageType, Condition: part.condition,
				Evidence: ev, By: by, At: at.UTC(), TransferFrom: st.LotID, TransferNo: no})
			dst.record(eventCargoReceived, at, n)
		}
	}
	switch {
	case r.Weighing != nil:
		weighed.No, weighed.By, weighed.At, weighed.EnteredAt, weighed.TransferNo = 1, by, at.UTC(), time.Time{}, 0
		weighed.Groups = append([]PackageGroup(nil), weighed.Groups...)
		weighed.Evidence.OccurredAt = weighed.Evidence.OccurredAt.UTC()
		dst.state.Measurements = []Measurement{weighed}
		dst.record(eventCargoMeasured, at, 1)
	case measured: // all src held moves, unweighed: its measure goes with it
		carried := latest
		carried.No, carried.Method, carried.By, carried.At, carried.EnteredAt, carried.TransferNo = 1, MethodCarried, by, at.UTC(), time.Time{}, 0
		carried.Groups = append([]PackageGroup(nil), latest.Groups...)
		dst.state.Measurements = []Measurement{carried}
		dst.record(eventCargoMeasured, at, 1)
	}
	if n := len(st.Screenings); n > 0 {
		s := st.Screenings[n-1]
		s.No, s.By, s.At, s.EnteredAt, s.InheritedFromLot, s.InheritedFromNo = 1, by, at.UTC(), time.Time{}, st.LotID, s.No
		dst.state.Screenings = []Screening{s}
		dst.record(eventScreeningResultRecorded, at, 1)
	}
	before := LotTransfer{ReceiptLines: len(st.Lines), ScreeningNo: len(st.Screenings)}
	if measured {
		before.MeasurementNo = latest.No
	}
	st.Transfers = append(st.Transfers, LotTransfer{No: no, ToLotID: r.ToLotID, ToShipmentID: i.ShipmentID, Packs: r.Packs, Damaged: r.Damaged,
		DamagedCondition: r.DamagedCondition, PackageType: r.PackageType, LabelReference: r.LabelReference, Evidence: ev, By: by, At: at.UTC(), ReceiptLines: before.ReceiptLines,
		MeasurementNo: before.MeasurementNo, ScreeningNo: before.ScreeningNo})
	// a shortfall the transfer leaves on a completed lot is recorded (八.7d 4): FUL plans more than it holds
	if st.State == LotReceived && s.Scope.Packs > src.Holds() && !src.openPacksDiscrepancy() {
		st.Discrepancies = append(st.Discrepancies, Discrepancy{No: len(st.Discrepancies) + 1, Kind: DiscrepancyShort, Expected: s.Scope.Packs,
			Observed: src.Holds(), Unit: "PCS", RaisedAt: at.UTC()})
		src.record(eventCargoDiscrepancyRecorded, at, len(st.Discrepancies))
	}
	st.Expected = Expected{Revision: s.Revision, PlanVersion: s.PlanVersion, Scope: s.Scope}
	src.record(eventCargoLotPacksTransferred, at, no)
	if derived.Method == MethodDerived {
		derived.No, derived.By, derived.At, derived.TransferNo = len(st.Measurements)+1, by, at.UTC(), no
		derived.Evidence = weighed.Evidence // derived from the weighing of the cartons that moved
		st.Measurements = append(st.Measurements, derived)
		src.record(eventCargoMeasured, at, derived.No)
	}
	return dst, nil
}

// obligationsOf reports whether every obligation the target plans is one the source plans: the new shipment is a split of
// the source (八.7d 4).
func obligationsOf(source, target LoadIntent) bool {
	have := map[string]bool{}
	for _, p := range source.Parts {
		have[p.ObligationID] = true
	}
	for _, p := range target.Parts {
		if !have[p.ObligationID] {
			return false
		}
	}
	return len(target.Parts) > 0
}

// damagedHeld is the packs of the lot's lines not in good condition, less those transferred out so.
func (l *CargoLot) damagedHeld() int64 {
	var n int64
	for c, packs := range l.conditionPacks() { // since V2.138 the condition changes in effect count
		if c != ConditionGood {
			n += packs
		}
	}
	return n
}

// openPacksDiscrepancy reports whether a SHORT or OVER discrepancy of the lot is open.
func (l *CargoLot) openPacksDiscrepancy() bool {
	for _, d := range l.state.Discrepancies {
		if d.Open() && (d.Kind == DiscrepancyShort || d.Kind == DiscrepancyOver) {
			return true
		}
	}
	return false
}
