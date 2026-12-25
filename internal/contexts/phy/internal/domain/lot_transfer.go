package domain

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// V2.128 (验收标准 八.7c, the owner's eighth decision): received cartons a re-plan moves to a new shipment are not
// received again. They move from the house's lot to a lot of the new shipment at the same facility, weighed unless
// all the lot holds moves; the source's measure of what stays is derived; the screening goes with the cartons.

var ErrInvalidTransfer = errors.New("phy: PHY_INVALID_TRANSFER: invalid transfer of packs between cargo lots")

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
	// Conditions (since V2.139) are the packs that moved by combination, GOOD included; empty for a transfer recorded
	// before V2.139, whose packs not good moved in DamagedCondition.
	Conditions     []ConditionCount
	PackageType    string
	LabelReference string
	Evidence       Evidence
	By             string
	At             time.Time
	EnteredAt      time.Time
	// ReceiptLines, MeasurementNo and ScreeningNo are the source's state just before (八.7d 2): its receipt lines, its
	// latest measurement version and its latest screening (0 for none). The database checks them against the facts.
	ReceiptLines  int
	MeasurementNo int
	ScreeningNo   int
	// OperationID (since V2.141; LT-5) is the re-plan operation the transfer is a step of; empty for a transfer recorded
	// before. An operation has one transfer.
	OperationID string
}

// TransferOperation is what FUL records of the re-plan operation a transfer names (V2.141; LT-5): the operation, the
// house it cut (its step that changed the house's part is done), the shipment it created for what it cut (that step
// done too), and the lot its own transfer step, issued for this command, moves packs out of. CutFrom is FUL's revision
// of the house that its cut changed (V2.189); 0 while the cut is still to be made. The cut left CutTo packs of the
// obligation CutObligation in the house (V2.190; V2.189's recheck, R1).
type TransferOperation struct {
	ID          string
	Shipment    ShipmentID
	NewShipment ShipmentID
	Lot         CargoLotID
	CutFrom     int64

	CutObligation string
	CutTo         int64
}

// undone is what the house plans now of the obligation the operation cut, when that is more than the cut left: someone
// raised the plan again since, and the packs are not given up any more. False while the cut stands or is to be made.
func (o TransferOperation) undone(now LoadIntent) (int64, bool) {
	if o.CutObligation == "" {
		return 0, false
	}
	var packs int64
	for _, p := range now.Parts {
		if p.ObligationID == o.CutObligation {
			packs += p.Packs
		}
	}
	return packs, packs > o.CutTo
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
	// Conditions (since V2.139; the V2.138 review, M1) are how many of the packs that move are in each combination, GOOD
	// included, adding up to Packs, each within what the lot holds free in it; given, they replace Damaged and
	// DamagedCondition. The new lot takes a receipt line per combination.
	Conditions     []ConditionCount
	PackageType    string // empty: the type of the source's first line
	Weighing       *Measurement
	LabelReference string
	Evidence       Evidence
	// Operation (since V2.141; LT-5) is the re-plan operation the transfer is a step of, as FUL records it: the cut of
	// the source's plan that the transfer follows is that operation's, not one made for another reason. It cut this
	// lot's house and created the shipment that takes the packs, which plans what the operation cut: no more move.
	Operation TransferOperation
	// SourceIntent is FUL's plan of the source lot's shipment now, and SourceEntryPacks the packs PHY's entry of it planned
	// before the re-plan's cut (Membership.BeforeCut), whether or not the entry was refreshed to the cut since: a transfer
	// belongs to a re-plan, which cut the source's plan by at least the packs that move first (八.7d 4; against the entry,
	// the check of the corrections, N1).
	SourceIntent     LoadIntent
	SourceEntryPacks int64
}

// TransferPacks moves packs of src that are not loaded (load is the lot's live load, by combination since V2.139) to a new lot of
// another shipment at src's facility, and returns it. src records the transfer out and, when it was measured and
// keeps packs, a DERIVED measurement of what stays: its latest less the weighing. The new lot opens RECEIVING with
// the transfer as its first line, the weighing as its measurement (or src's latest, CARRIED, when all src held
// moves unweighed) and, for AIR cargo, src's latest screening inherited.
func TransferPacks(src *CargoLot, r LotTransferRequest, load LotLoad, by string, at time.Time) (*CargoLot, error) {
	liveLoaded := load.Packs
	st, i, s := &src.state, r.Intent, r.SourceIntent
	held := src.Holds()
	if len(r.Conditions) == 0 && r.DamagedCondition == "" && r.Damaged > 0 { // since V2.138: the lot's only combination not good, else it is named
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
	// what moves, by combination (V2.139): the Conditions given, or Damaged in DamagedCondition and the rest GOOD
	parts := r.Conditions
	if len(parts) == 0 {
		damaged := src.damagedHeld()
		switch {
		case !packageType(r.PackageType) || r.Damaged < 0 || r.Damaged > r.Packs || (r.Damaged > 0) != (r.DamagedCondition != "") ||
			r.DamagedCondition == ConditionGood || (r.DamagedCondition != "" && !r.DamagedCondition.valid()):
			return nil, fmt.Errorf("%w: the moved cartons' package type, and how many are not in good condition and how", ErrInvalidTransfer)
		case damaged > 0 && !r.DamagedStated:
			return nil, fmt.Errorf("%w: lot %s holds %d cartons not in good condition: state how many of those that move are", ErrInvalidTransfer, st.LotID,
				damaged)
		}
		for _, p := range []ConditionCount{{ConditionGood, r.Packs - r.Damaged}, {r.DamagedCondition, r.Damaged}} {
			if p.Packs > 0 {
				parts = append(parts, p)
			}
		}
	} else {
		var sum, harmed int64
		var named []Condition
		seen := map[Condition]bool{}
		for _, p := range parts {
			if !p.Condition.valid() || p.Packs < 1 || seen[p.Condition] {
				return nil, fmt.Errorf("%w: each combination that moves once, with its packs", ErrInvalidTransfer)
			}
			seen[p.Condition], sum = true, sum+p.Packs
			if p.Condition != ConditionGood {
				harmed, named = harmed+p.Packs, append(named, p.Condition)
			}
		}
		if sum != r.Packs || !packageType(r.PackageType) {
			return nil, fmt.Errorf("%w: the combinations that move add up to %d of %d packs, of a package type", ErrInvalidTransfer, sum, r.Packs)
		}
		single := Condition("")
		if len(named) == 1 {
			single = named[0]
		}
		// the damaged packs, stated too, are the combinations' (the V2.139 review's L1)
		if (r.DamagedStated && r.Damaged != harmed) || (r.DamagedCondition != "" && r.DamagedCondition != single) {
			return nil, fmt.Errorf("%w: %d packs not in good condition stated as %q; the combinations move %d, %v", ErrInvalidTransfer, r.Damaged,
				r.DamagedCondition, harmed, named)
		}
		r.Damaged, r.DamagedCondition, r.DamagedStated = harmed, single, true
	}
	parts = slices.Clone(parts)
	slices.SortFunc(parts, func(a, b ConditionCount) int {
		return slices.Index(Conditions, a.Condition) - slices.Index(Conditions, b.Condition)
	})
	for _, p := range parts { // each within what the lot holds free in it (INV-03; a transfer changes no condition)
		free, err := src.freeOf(p.Condition, load)
		if err != nil {
			return nil, err
		}
		if p.Packs > free {
			return nil, fmt.Errorf("%w: %d packs %s move; lot %s holds %d so not loaded", ErrInvalidTransfer, p.Packs, p.Condition, st.LotID, free)
		}
	}
	again, undone := r.Operation.undone(s)
	switch op := r.Operation; {
	case !identifier(op.ID):
		return nil, fmt.Errorf("%w: a transfer names the re-plan operation it is a step of", ErrInvalidTransfer)
	case op.Shipment != st.ShipmentID || op.NewShipment != i.ShipmentID || op.Lot != st.LotID:
		return nil, fmt.Errorf("%w: operation %s cut %s for %s and moves packs of lot %s, not %s for %s of lot %s", ErrInvalidTransfer, op.ID, op.Shipment,
			op.NewShipment, op.Lot, st.ShipmentID, i.ShipmentID, st.LotID)
	case s.ShipmentID != st.ShipmentID || s.Status != IntentPlanned || !s.Scope.valid() || s.Scope.Packs > r.SourceEntryPacks-r.Packs:
		return nil, fmt.Errorf("%w: FUL plans %d packs of %s, its entry in PHY before the re-plan %d: a transfer follows a re-plan that cut at least the %d that move",
			ErrInvalidTransfer, s.Scope.Packs, st.ShipmentID, r.SourceEntryPacks, r.Packs)
	case undone:
		return nil, fmt.Errorf("%w: FUL plans %d packs of obligation %s in %s again, operation %s cut them to %d: what moves is not given up any more",
			ErrInvalidTransfer, again, op.CutObligation, st.ShipmentID, op.ID, op.CutTo)
	case r.Packs > i.Scope.Packs:
		return nil, fmt.Errorf("%w: %d packs move, FUL plans %d of %s, all that operation %s cut", ErrInvalidTransfer, r.Packs, i.Scope.Packs, i.ShipmentID,
			r.Operation.ID)
	case !obligationsOf(s, i):
		return nil, fmt.Errorf("%w: %s plans no obligation %s plans", ErrInvalidTransfer, i.ShipmentID, st.ShipmentID)
	}
	if err := src.changeable(by, at); err != nil {
		return nil, err
	}
	whole := r.Packs == held
	latest, measured := src.Measured()
	// while the source has received packs after its measurement, the measure is not of what it holds (V2.142; the
	// owner's twenty-fifth decision): nothing is derived from it and it is not carried. All the lot holds may move when
	// the cartons are weighed; anything else waits for the lot to be measured again.
	if src.ReceivedSinceMeasured() && !(whole && r.Weighing != nil) {
		return nil, fmt.Errorf("%w: lot %s received packs after its measurement %d: measure it again before moving packs of it (or move all it "+
			"holds, weighed)", ErrMeasuredBeforeReceipt, st.LotID, latest.No)
	}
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
	// a line per combination that moves, GOOD first (N5; since V2.139 any number of combinations)
	for _, part := range parts {
		n := len(dst.state.Lines) + 1
		dst.state.Lines = append(dst.state.Lines, ReceiptLine{No: n, Packs: part.Packs, PackageType: r.PackageType, Condition: part.Condition,
			Evidence: ev, By: by, At: at.UTC(), TransferFrom: st.LotID, TransferNo: no, TransferWhole: whole})
		dst.record(eventCargoReceived, at, n)
	}
	switch {
	case r.Weighing != nil:
		weighed.No, weighed.By, weighed.At, weighed.EnteredAt, weighed.TransferNo = 1, by, at.UTC(), time.Time{}, 0
		weighed.ReceiptLines = len(dst.state.Lines) // the cartons that moved are what it weighed (V2.142)
		weighed.Groups = append([]PackageGroup(nil), weighed.Groups...)
		weighed.Evidence.OccurredAt = weighed.Evidence.OccurredAt.UTC()
		dst.state.Measurements = []Measurement{weighed}
		dst.record(eventCargoMeasured, at, 1)
	case measured: // all src held moves, unweighed: its measure goes with it
		carried := latest
		carried.No, carried.Method, carried.By, carried.At, carried.EnteredAt, carried.TransferNo = 1, MethodCarried, by, at.UTC(), time.Time{}, 0
		carried.ReceiptLines = len(dst.state.Lines)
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
	// the cartons keep their dangerous goods as they keep their screening (V2.175's review, M1): the record in force goes
	// with them as the new lot's first, naming the source's record
	if n := len(st.DangerousGoods); n > 0 && len(st.DangerousGoods[n-1].Items) > 0 {
		r := st.DangerousGoods[n-1]
		items := make([]DangerousGoodsItem, len(r.Items))
		for i, x := range r.Items {
			x.Subsidiary = slices.Clone(x.Subsidiary)
			items[i] = x
		}
		dst.state.DangerousGoods = []DangerousGoodsRecord{{No: 1, Items: items, Evidence: r.Evidence, By: by, At: at.UTC(), InheritedFromLot: st.LotID,
			InheritedFromNo: r.No}}
		dst.record(eventDangerousGoodsRecorded, at, 1)
	}
	before := LotTransfer{ReceiptLines: len(st.Lines), ScreeningNo: len(st.Screenings)}
	if measured {
		before.MeasurementNo = latest.No
	}
	st.Transfers = append(st.Transfers, LotTransfer{No: no, ToLotID: r.ToLotID, ToShipmentID: i.ShipmentID, Packs: r.Packs, Damaged: r.Damaged,
		DamagedCondition: r.DamagedCondition, Conditions: parts, PackageType: r.PackageType, LabelReference: r.LabelReference, Evidence: ev, By: by, At: at.UTC(), ReceiptLines: before.ReceiptLines,
		MeasurementNo: before.MeasurementNo, ScreeningNo: before.ScreeningNo, OperationID: r.Operation.ID})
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
		derived.ReceiptLines = latest.ReceiptLines // of what stays of the packs the source's measure was of (V2.142)
		derived.Evidence = weighed.Evidence        // derived from the weighing of the cartons that moved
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
