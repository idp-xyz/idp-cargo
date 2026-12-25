package domain

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// V2.131 (验收标准 八.8; 三 3; 六 scenario 1): an air consolidation's costs by ULD and by loose cargo.

// scenario1 is C-U1: HU1 8 pieces 400 kg and HU2 6 pieces 300 kg on the PMC (unit 1, completed), HU2 2 more pieces
// 100 kg loose, HU3 3 pieces 150 kg loose. Volumes small enough that the chargeable weights are the gross weights.
func scenario1() CostBasis {
	on := func(packs, kgs, cc int64) []HouseUnitFacts {
		return []HouseUnitFacts{{UnitNo: 1, LoadedPacks: packs, LoadedGrossWeight: kg(kgs), LoadedVolume: cmq(cc)}}
	}
	return CostBasis{ConsolidationID: "C-U1", Revision: 9, Kind: "AIR_CONSOL", OperatingLegalEntityID: "LE", State: "CLOSED",
		ULDUnits: []LoadUnitFacts{{UnitNo: 1, TypeCode: "PMC", Status: LoadUnitClosed, ExecutionID: "X-1", ExecutionState: "CLOSED"}},
		Houses: []HouseFacts{
			{ShipmentID: "HU1", Packs: 8, GrossWeight: kg(400), LoadedPacks: 8, LoadedGrossWeight: kg(400), LoadedVolume: cmq(1_200_000), LastLoadedAt: hour(1),
				ULDs: on(8, 400, 1_200_000)},
			{ShipmentID: "HU2", Packs: 8, GrossWeight: kg(400), LoadedPacks: 8, LoadedGrossWeight: kg(400), LoadedVolume: cmq(1_200_000), LastLoadedAt: hour(1),
				ULDs: on(6, 300, 900_000), LooseLoads: loose(2, 100, 300_000)},
			{ShipmentID: "HU3", Packs: 3, GrossWeight: kg(150), LoadedPacks: 3, LoadedGrossWeight: kg(150), LoadedVolume: cmq(600_000), LastLoadedAt: hour(1),
				LooseLoads: loose(3, 150, 600_000)},
		}}
}

// loose is a house's packs delivered in the loose tender X-T.
func loose(packs, kgs, cc int64) []LooseLoadFacts {
	return []LooseLoadFacts{{ExecutionID: "X-T", State: LoadUnitClosed, LoadedPacks: packs, LoadedGrossWeight: kg(kgs), LoadedVolume: cmq(cc)}}
}

func huJobs() map[string]string {
	return map[string]string{"HU1": "JOB-1", "HU2": "JOB-2", "HU3": "JOB-3"}
}

// recordIn records a line of the scope.
func recordIn(t *testing.T, p *ConsolCostPool, code string, amount kernel.Money, method string, scope LineScope) {
	t.Helper()
	if err := p.RecordCostInScope(code, "", "MAWB 781-12345675", method, scope, SideInput{PartyID: "CARRIER-1", PartyRevision: 3, Amount: amount},
		"carrier's charge", policy(t), "ops-1", hour(3)); err != nil {
		t.Fatal(err)
	}
}

// The PMC's BUP freight of 2,400 divides over its cargo by chargeable weight, each house by its part on the PMC (400 :
// 300), never its whole HAWB; the loose freight over the loose cargo alone, HU2 by its 100 kg loose.
func TestAULDsCostIsDividedOverItsCargoAndTheLooseOverTheLoose(t *testing.T) {
	b := scenario1()
	p := pool(t, b)
	recordIn(t, p, "AIRFREIGHT", cny(240_000), MethodChargeable, LineScope{UnitNo: 1})
	recordIn(t, p, "AIRFREIGHT", cny(25_000), MethodGrossWeight, LineScope{Loose: true})
	notDone := b
	notDone.ULDUnits = []LoadUnitFacts{{UnitNo: 1, TypeCode: "PMC", Status: "IN_USE", ExecutionID: "X-1", ExecutionState: "LOADING"}}
	if err := apportion(p, ApportionInput{Jobs: huJobs(), LineNos: []int{1}}, notDone, "ops-1", hour(4)); !errors.Is(err, ErrPoolNoBasis) {
		t.Fatalf("the PMC not completed: %v", err)
	}
	if err := apportion(p, ApportionInput{Jobs: huJobs()}, b, "ops-1", hour(4)); err != nil {
		t.Fatal(err)
	}
	_, bup, _ := p.SharesOfLine(1)
	checkShares(t, "BUP", bup.Shares, 2, []wantShare{{400_000, 137_143, "GRM"}, {300_000, 102_857, "GRM"}, {}}, 240_000)
	_, loose, _ := p.SharesOfLine(2)
	checkShares(t, "loose", loose.Shares, 0, []wantShare{{}, {100_000, 10_000, "GRM"}, {150_000, 15_000, "GRM"}}, 25_000)
	if in := bup.Shares[2].InUnit; in == nil || *in {
		t.Fatalf("HU3 is not on the PMC: %+v", bup.Shares[2])
	}
	if in := loose.Shares[0].InUnit; in == nil || *in {
		t.Fatalf("HU1 has nothing loose: %+v", loose.Shares[0])
	}
	houses, gone := housesInOrder(b)
	for _, l := range p.State().Lines { // each line on its basis (the accruals aside)
		if _, err := p.lineRefusal(l, b, houses, gone); err != nil {
			t.Fatalf("line %d: %v", l.No, err)
		}
	}
	// 八.8 3: the PMC's line, apportioned, keeps its scope
	for _, to := range []LineScope{{}, {Loose: true}, {UnitNo: 2}} {
		if err := p.ReviseCostInScope(1, 1, to, SideInput{Amount: cny(240_000)}, "to close", policy(t), "ops-1", hour(5)); !errors.Is(err, ErrInvalid) {
			t.Fatalf("the PMC's line moved to %s: %v", to, err)
		}
	}
	// V2.137 (the owner's seventeenth decision, replacing 八.10a 3): before the carrier's invoice, lowered with a reason alone,
	// in its scope, as an AMOUNT_DECREASE
	if err := p.ReviseCost(1, 1, SideInput{Amount: cny(200_000)}, "the carrier's part credit", policy(t), "ops-1", hour(5)); err != nil {
		t.Fatalf("lowered before the carrier's invoice: %v", err)
	}
	if v := p.State().Lines[0].Versions[1]; v.ChangeType != ChangeAmountDecrease || v.LoadUnitNo != 1 {
		t.Fatalf("the lowering: %+v", v)
	}
	if err := p.ReviseCost(1, 2, SideInput{Amount: cny(210_000)}, "the airline's surcharge", policy(t), "ops-1", hour(5)); err != nil {
		t.Fatalf("raised, no credit note: %v", err)
	}
}

// 八.8 2, 5: a carton of HU2 taken back from the loose tender holds a part pending only on the loose line, at its own
// measures; the PMC's line holds none for it.
func TestATakeBackIsPendingOnlyWhereTheCargoCameOff(t *testing.T) {
	b := scenario1()
	p := pool(t, b)
	recordIn(t, p, "AIRFREIGHT", cny(240_000), MethodChargeable, LineScope{UnitNo: 1})
	recordIn(t, p, "AIRFREIGHT", cny(25_000), MethodGrossWeight, LineScope{Loose: true})
	if err := apportion(p, ApportionInput{Jobs: huJobs()}, b, "ops-1", hour(4)); err != nil {
		t.Fatal(err)
	}
	after := scenario1()
	hu2 := &after.Houses[1]
	hu2.LoadedPacks, hu2.LoadedGrossWeight, hu2.LoadedVolume, hu2.LooseLoads = 7, kg(350), cmq(1_050_000), loose(1, 50, 150_000)
	hu2.TakenBack = &TakenBackFacts{Packs: 1, GrossWeight: kg(50), Volume: cmq(150_000), TakenBy: []string{"ops-1"}, LastAt: hour(5)}
	hu2.UnitTakeBacks = []UnitTakeBackFacts{{UnitNo: 0, Packs: 1, GrossWeight: kg(50), Volume: cmq(150_000), TakenBy: []string{"ops-1"}, LastAt: hour(5)}}
	former := p.FormerShares(after)
	if len(former) != 1 || former[0].LineNo != 2 || former[0].Share.ShipmentID != "HU2" || former[0].Share.Quantity != 50_000 {
		t.Fatalf("the part pending, on the loose line alone: %+v", former)
	}
	// a carton of HU1 taken back from the PMC: pending on the PMC's line, at its own 50 kg, not at what remains on the PMC
	after = scenario1()
	hu1 := &after.Houses[0]
	hu1.LoadedPacks, hu1.LoadedGrossWeight, hu1.LoadedVolume = 7, kg(350), cmq(1_050_000)
	hu1.ULDs[0].LoadedPacks, hu1.ULDs[0].LoadedGrossWeight, hu1.ULDs[0].LoadedVolume = 7, kg(350), cmq(1_050_000)
	hu1.TakenBack = &TakenBackFacts{Packs: 1, GrossWeight: kg(50), Volume: cmq(150_000), TakenBy: []string{"ops-1"}, LastAt: hour(5)}
	hu1.UnitTakeBacks = []UnitTakeBackFacts{{UnitNo: 1, Packs: 1, GrossWeight: kg(50), Volume: cmq(150_000), TakenBy: []string{"ops-1"}, LastAt: hour(5)}}
	former = p.FormerShares(after)
	if len(former) != 1 || former[0].LineNo != 1 || former[0].Share.ShipmentID != "HU1" || former[0].Share.Quantity != 50_000 {
		t.Fatalf("the part pending, on the PMC's line alone: %+v", former)
	}
}

// 八.8 3: the PMC with no cargo left: its cost is to be allocated, the close names the ways out of 八.8 (not moving it to
// the whole consolidation); the carrier's full credit releases the line and the pool closes.
func TestAULDsCostWithNoCargoLeftIsCreditedOrBorne(t *testing.T) {
	b := scenario1()
	for i := range b.Houses[:2] {
		b.Houses[i].ULDs = nil
	}
	b.Houses[0].LoadedPacks, b.Houses[0].LoadedGrossWeight, b.Houses[0].LoadedVolume = 0, kernel.Quantity{}, kernel.Quantity{}
	b.Houses[1].LoadedPacks, b.Houses[1].LoadedGrossWeight, b.Houses[1].LoadedVolume = 2, kg(100), cmq(300_000)
	b.ULDUnits[0].Status, b.ULDUnits[0].ExecutionState = "IN_USE", "LOADING" // 八.8a 2: taken back whole and reopened, it holds nothing
	for i, packs := range []int64{8, 6} {                                    // what was taken back off it, as PHY reports it
		b.Houses[i].UnitTakeBacks = []UnitTakeBackFacts{{UnitNo: 1, Packs: packs, GrossWeight: kg(packs * 50), TakenBy: []string{"ops-1"}, LastAt: hour(3)}}
	}
	p := pool(t, b)
	recordIn(t, p, "AIRFREIGHT", cny(240_000), MethodChargeable, LineScope{UnitNo: 1})
	// under F8 DEFAULT_TO_REMAINING (and no voucher for nothing) the houses that left bear nothing unstated: all is to be allocated
	defaults := RuleSettings{F8: F8DefaultToRemaining, F3: F3OnlyWhenAmountMoves}
	if err := apportion(p, ApportionInput{Jobs: huJobs(), LineNos: []int{1}, Settings: defaults}, b, "acct-1", hour(4)); err != nil {
		t.Fatal(err)
	}
	if _, la, _ := p.SharesOfLine(1); la.ToAllocate != 240_000 {
		t.Fatalf("to be allocated: %+v", la)
	}
	houses, gone := housesInOrder(b)
	if _, err := p.lineRefusal(p.State().Lines[0], b, houses, gone); err == nil || !strings.Contains(err.Error(), "carrier's credit") ||
		strings.Contains(err.Error(), "whole consolidation") {
		t.Fatalf("the close: %v", err)
	}
	// V2.137 (the seventeenth decision, replacing 八.8a 4, and the nineteenth, M2): the PMC's line, apportioned, with no cargo
	// left on the PMC, is released before the carrier's invoice with a reason and no carrier's document, by two finance users
	if err := p.Release(1, 1, "the carrier did not fly the PMC", "", b, "acct-1", hour(5)); !errors.Is(err, ErrReleaseToConfirm) ||
		!strings.Contains(err.Error(), "RequestPoolAccrualRelease") {
		t.Fatalf("released by one person: %v", err)
	}
	no, err := p.RequestRelease(1, 1, "the carrier did not fly the PMC", "", b, "acct-1", hour(5))
	if err != nil || no != 1 {
		t.Fatalf("the request: %d %v", no, err)
	}
	if items := p.PendingItems(b); !slices.ContainsFunc(items, func(i PendingItem) bool {
		return i.Kind == pendingReleaseToConfirm && i.LineNo == 1 && strings.Contains(i.Message, "acct-1")
	}) {
		t.Fatalf("the request is not listed: %+v", items)
	}
	if _, err := p.ConfirmRelease(1, "acct-1", hour(5)); !errors.Is(err, ErrReleaseConfirmer) {
		t.Fatalf("confirmed by the person who asked: %v", err)
	}
	if v, err := p.ConfirmRelease(1, "acct-2", hour(5)); err != nil || v != 2 {
		t.Fatalf("confirmed by another: %d %v", v, err)
	}
	if v := p.State().Lines[0].Versions[1]; v.ChangeType != ChangeCancellation || v.ReleaseRequestNo != 1 || v.By != "acct-2" ||
		v.Reason != "the carrier did not fly the PMC" || v.Status != StatusReleased {
		t.Fatalf("the release: %+v", v)
	}
	if r := p.State().ReleaseRequests[0]; r.Open() || r.ConfirmedBy != "acct-2" {
		t.Fatalf("the request confirmed: %+v", r)
	}
	if err := apportion(p, ApportionInput{Jobs: huJobs(), LineNos: []int{1}, Settings: defaults}, b, "acct-1", hour(6)); err != nil {
		t.Fatalf("apportioned again at nothing: %v", err)
	}
	if refusal := p.CloseRefusal(RuleSettings{}, b); !strings.Contains(refusal, "reworked") {
		t.Fatalf("not while the PMC is reworked (八.10a 4): %s", refusal)
	}
	if items := p.PendingItems(b); len(items) == 0 || items[0].Kind != pendingInWork || items[0].UnitNo != 1 {
		t.Fatalf("the to-do list says so (the review of V2.132, M3): %+v", items)
	}
	b.ULDUnits[0].Status, b.ULDUnits[0].ExecutionState = "PLANNED", "" // the build-up given up
	if refusal := p.CloseRefusal(RuleSettings{}, b); refusal != "" {
		t.Fatalf("released, the PMC's build-up given up, the pool closes: %s", refusal)
	}
}

// 八.8 3, 2: the PMC emptied before its line was ever apportioned: HU1's 8 cartons taken back and loaded loose, HU2's 6
// taken back and HU2 gone to another consolidation. They may bear its cost, each on what it had taken back off the PMC:
// unstated, the preview asks who bears it; HU1's loss and HU2's exception cost (the carrier's, with its voucher) take it
// all, and nothing is left to allocate.
func TestAULDEmptiedBeforeItsLineWasApportionedIsBorneByWhoLeftIt(t *testing.T) {
	b := scenario1()
	b.Houses[0].ULDs, b.Houses[0].LooseLoads = nil, loose(8, 400, 1_200_000) // loaded loose again: PHY's net take-back is nothing (八.10)
	b.Houses[0].UnitTakeBacks = []UnitTakeBackFacts{{UnitNo: 1, Packs: 8, GrossWeight: kg(400), Volume: cmq(1_200_000), TakenBy: []string{"ops-1"}, LastAt: hour(3)}}
	b.FormerHouses = []FormerHouseFacts{{ShipmentID: "HU2", End: "TRANSFERRED", TransferredTo: "C-U2", Reason: "SPACE_SHORTAGE", EndedBy: "ops-1",
		EndedAt: hour(3), EndedEnteredAt: hour(3), ReworkFrom: "NONE", UnitTakeBacks: []UnitTakeBackFacts{{UnitNo: 1, Packs: 6, GrossWeight: kg(300),
			TakenBy: []string{"ops-1"}, LastAt: hour(3)}}}}
	b.Houses = []HouseFacts{b.Houses[0], b.Houses[2]}
	p := pool(t, b)
	recordIn(t, p, "AIRFREIGHT", cny(240_000), MethodChargeable, LineScope{UnitNo: 1})
	if got := p.HousesToAttribute(b); len(got) != 2 || got[0] != "HU1" || got[1] != "HU2" {
		t.Fatalf("who may bear it: %v", got)
	}
	// the pool tells them on the line, with a reference of the cost by pieces: a person can state them (V2.191's review, M2)
	if l := housesOfLine(t, p, b, 1); len(l.InScope) != 0 || len(l.TakenBack) != 2 || l.TakenBack[0].Share.ShipmentID != "HU1" ||
		l.TakenBack[0].Share.Amount+l.TakenBack[1].Share.Amount != 240_000 || l.TakenBack[0].House.End != EndTakenBack || l.TakenBack[1].House.End != "TRANSFERRED" {
		t.Fatalf("the houses told on the PMC's line: %+v", l)
	}
	if err := apportion(p, ApportionInput{Jobs: huJobs(), LineNos: []int{1}}, b, "ops-1", hour(4)); !errors.Is(err, ErrAttributionMissing) {
		t.Fatalf("nobody stated who bears it: %v", err)
	}
	in := ApportionInput{Jobs: huJobs(), LineNos: []int{1}, Attributions: []AttributionInput{
		{LineNo: 1, ShipmentID: "HU1", Loss: 100_000, Voucher: "re-routing note RN-1"},
		{LineNo: 1, ShipmentID: "HU2", Exception: 140_000, Party: PartyCarrier, PartyReference: "MU claim 7", Voucher: "MU offload notice"}}}
	if err := apportion(p, in, b, "ops-1", hour(4)); !errors.Is(err, ErrAttributionConfirmer) {
		t.Fatalf("who took them back does not confirm who bears them (stage 4): %v", err)
	}
	if err := apportion(p, in, b, "acct-1", hour(4)); err != nil {
		t.Fatal(err)
	}
	_, la, _ := p.SharesOfLine(1)
	if la.ToAllocate != 0 || len(la.Attributions) != 2 {
		t.Fatalf("borne by who left it: %+v", la)
	}
	houses, gone := housesInOrder(b)
	if _, err := p.lineRefusal(p.State().Lines[0], b, houses, gone); err != nil {
		t.Fatalf("nothing undecided: %v", err)
	}
}

// 八.8a 1 (the review's H1, H3): after the PMC's line is apportioned, 2 of HU1's cartons are taken back and loaded loose
// (PHY's net take-back is then nothing): the PMC's line holds a part of HU1 pending, at their own 100 kg; then the whole
// PMC is taken back: one candidate a house, all of each share pending; stated in full, one row a house; unstated, refused.
func TestCartonsTakenBackOffTheULDArePendingOnItsLineOnce(t *testing.T) {
	b := scenario1()
	p := pool(t, b)
	recordIn(t, p, "AIRFREIGHT", cny(240_000), MethodChargeable, LineScope{UnitNo: 1})
	if err := apportion(p, ApportionInput{Jobs: huJobs(), LineNos: []int{1}}, b, "ops-1", hour(4)); err != nil {
		t.Fatal(err)
	}
	reloaded := scenario1()
	hu1 := &reloaded.Houses[0]
	hu1.ULDs[0].LoadedPacks, hu1.ULDs[0].LoadedGrossWeight, hu1.ULDs[0].LoadedVolume = 6, kg(300), cmq(900_000)
	hu1.LooseLoads = loose(2, 100, 300_000)
	hu1.UnitTakeBacks = []UnitTakeBackFacts{{UnitNo: 1, Packs: 2, GrossWeight: kg(100), Volume: cmq(300_000), TakenBy: []string{"ops-1"}, LastAt: hour(5)}}
	former := p.FormerShares(reloaded)
	if len(former) != 1 || former[0].LineNo != 1 || former[0].Share.ShipmentID != "HU1" || former[0].Share.Quantity != 100_000 ||
		former[0].House.End != EndTakenBack || !former[0].House.EndedAt.Equal(hour(5)) {
		t.Fatalf("HU1's 2 cartons pending on the PMC's line: %+v", former)
	}
	// the whole PMC taken back and reopened: HU1 and HU2 stay, loose
	whole := scenario1()
	whole.ULDUnits[0].Status, whole.ULDUnits[0].ExecutionState = "IN_USE", "LOADING"
	for i, packs := range []int64{8, 6} {
		h := &whole.Houses[i]
		h.ULDs = nil
		h.UnitTakeBacks = []UnitTakeBackFacts{{UnitNo: 1, Packs: packs, GrossWeight: kg(packs * 50), Volume: cmq(packs * 150_000), TakenBy: []string{"ops-1"},
			LastAt: hour(5)}}
	}
	whole.Houses[0].LooseLoads = loose(8, 400, 1_200_000)
	if err := apportion(p, ApportionInput{Jobs: huJobs(), LineNos: []int{1}}, whole, "acct-1", hour(6)); !errors.Is(err, ErrAttributionMissing) {
		t.Fatalf("nobody stated who bears the PMC: %v", err)
	}
	in := ApportionInput{Jobs: huJobs(), LineNos: []int{1}, Attributions: []AttributionInput{
		{LineNo: 1, ShipmentID: "HU1", Loss: 137_143, Voucher: "RN-1"}, {LineNo: 1, ShipmentID: "HU2", Exception: 102_857, Party: PartyCarrier, Voucher: "MU-1"}}}
	if err := apportion(p, in, whole, "acct-1", hour(6)); err != nil {
		t.Fatalf("each share stated in full: %v", err)
	}
	_, la, _ := p.SharesOfLine(1)
	if len(la.Attributions) != 2 || la.Attributions[0].ShipmentID == la.Attributions[1].ShipmentID || la.ToAllocate != 0 {
		t.Fatalf("one row a house, nothing left: %+v", la)
	}
}

// 八.8a 3 (the review's M2): a loose tender on hold (a failed screening) is not delivered: the loose line waits.
func TestTheLooseCargosCostWaitsForItsDelivery(t *testing.T) {
	b := scenario1()
	b.Houses[2].LooseLoads[0].State = "ON_HOLD"
	p := pool(t, b)
	recordIn(t, p, "AIRFREIGHT", cny(25_000), MethodGrossWeight, LineScope{Loose: true})
	if err := apportion(p, ApportionInput{Jobs: huJobs()}, b, "ops-1", hour(4)); !errors.Is(err, ErrPoolNoBasis) {
		t.Fatalf("a loose tender on hold: %v", err)
	}
	if _, in := looseFacts(b.Houses[2]); in {
		t.Fatal("HU3's cartons on hold are loose")
	}
}

// The check of V2.131's corrections: a line of a ULD never built, or of a unit the consolidation never had, is not
// apportioned (and locked) with the other lines: no cargo left it.
func TestALineOfAULDNoCargoLeftIsNotApportioned(t *testing.T) {
	b := scenario1()
	b.ULDUnits = append(b.ULDUnits, LoadUnitFacts{UnitNo: 2, TypeCode: "PMC", Status: "PLANNED"})
	p := pool(t, b)
	recordIn(t, p, "AIRFREIGHT", cny(240_000), MethodChargeable, LineScope{UnitNo: 2})
	recordIn(t, p, "AIRFREIGHT", cny(100_000), MethodChargeable, LineScope{UnitNo: 3})
	for _, no := range []int{1, 2} {
		if err := apportion(p, ApportionInput{Jobs: huJobs(), LineNos: []int{no}}, b, "ops-1", hour(4)); err == nil {
			t.Fatalf("line %d apportioned with no cargo ever on its ULD", no)
		}
	}
	if err := p.ReviseCostInScope(2, 1, LineScope{UnitNo: 1}, SideInput{Amount: cny(100_000)}, "the PMC is unit 1", policy(t), "ops-1", hour(5)); err != nil {
		t.Fatalf("a wrong unit corrected before its first apportionment: %v", err)
	}
}

// The audit of V2.132 (checks 17, 19): a house with nothing left in a line's scope, its pieces taken back off it, has all
// its share pending, whatever the method (a ULD line by SHIPMENT) and whatever measure PHY gives (a whole-consolidation
// line by CHARGEABLE whose house's taken-back volume PHY reads as nothing). 八.10a 2: a ULD line by CHARGEABLE refuses a
// part without volume.
func TestAHouseWithNothingLeftHasAllItsSharePending(t *testing.T) {
	b := scenario1()
	p := pool(t, b)
	recordIn(t, p, "BUP", cny(240_000), MethodShipment, LineScope{UnitNo: 1})
	recordIn(t, p, "AIRFREIGHT", cny(300_000), MethodChargeable, LineScope{})
	if err := apportion(p, ApportionInput{Jobs: huJobs()}, b, "ops-1", hour(4)); err != nil {
		t.Fatal(err)
	}
	gone := scenario1()
	hu1 := &gone.Houses[0] // every carton of HU1 taken back, loaded nowhere; PHY measures what left with its volume (W1)
	hu1.ULDs, hu1.LoadedPacks, hu1.LoadedGrossWeight, hu1.LoadedVolume = nil, 0, kernel.Quantity{}, kernel.Quantity{}
	hu1.TakenBack = &TakenBackFacts{Packs: 8, GrossWeight: kg(400), Volume: cmq(1_200_000), TakenBy: []string{"ops-1"}, LastAt: hour(5)}
	hu1.UnitTakeBacks = []UnitTakeBackFacts{{UnitNo: 1, Packs: 8, GrossWeight: kg(400), Volume: cmq(1_200_000), TakenBy: []string{"ops-1"}, LastAt: hour(5)}}
	_, uldLine, _ := p.SharesOfLine(1)
	_, wholeLine, _ := p.SharesOfLine(2)
	pending := map[int]int64{}
	for _, f := range p.FormerShares(gone) {
		if f.Share.ShipmentID == "HU1" {
			pending[f.LineNo] = f.Share.Amount
		}
	}
	if pending[1] != uldLine.Shares[0].Amount || pending[2] != wholeLine.Shares[0].Amount || pending[1] == 0 || pending[2] == 0 {
		t.Fatalf("HU1's whole shares pending: %v; shares %d and %d", pending, uldLine.Shares[0].Amount, wholeLine.Shares[0].Amount)
	}
	// 八.10a 2
	noVolume := scenario1()
	noVolume.Houses[0].ULDs[0].LoadedVolume = kernel.Quantity{}
	q := pool(t, noVolume)
	recordIn(t, q, "BUP", cny(240_000), MethodChargeable, LineScope{UnitNo: 1})
	if err := apportion(q, ApportionInput{Jobs: huJobs()}, noVolume, "ops-1", hour(4)); !errors.Is(err, ErrPoolNoBasis) || !strings.Contains(err.Error(), "no volume") {
		t.Fatalf("a part without volume by CHARGEABLE: %v", err)
	}
}

// 八.10 checks 22 and 23 (the audit of V2.132): HU1 on two PMCs. A take-back off PMC 1 is pending on its line alone, and
// settled there with HU1's loss and the carrier's exception after the carrier's part credit (the line conserves); a later
// take-back off PMC 2 makes PMC 2's line pending and leaves PMC 1's settled attribution as it was.
func TestATakeBackOffAnotherULDDoesNotReviveASettledAmount(t *testing.T) {
	two := func(onFirst, onSecond int64, backs ...UnitTakeBackFacts) CostBasis {
		b := scenario1()
		b.ULDUnits = append(b.ULDUnits, LoadUnitFacts{UnitNo: 2, TypeCode: "PMC", Status: LoadUnitClosed, ExecutionID: "X-2", ExecutionState: "CLOSED"})
		hu1 := &b.Houses[0]
		hu1.ULDs = []HouseUnitFacts{{UnitNo: 1, LoadedPacks: onFirst, LoadedGrossWeight: kg(onFirst * 50), LoadedVolume: cmq(onFirst * 150_000)},
			{UnitNo: 2, LoadedPacks: onSecond, LoadedGrossWeight: kg(onSecond * 50), LoadedVolume: cmq(onSecond * 150_000)}}
		hu1.LoadedPacks = onFirst + onSecond
		hu1.LoadedGrossWeight, hu1.LoadedVolume = kg(hu1.LoadedPacks*50), cmq(hu1.LoadedPacks*150_000)
		hu1.UnitTakeBacks = backs
		b.Houses[1].ULDs = nil // PMC 1 is HU1's alone here; PMC 2 too
		return b
	}
	b := two(4, 4)
	p := pool(t, b)
	recordIn(t, p, "BUP", cny(100_000), MethodGrossWeight, LineScope{UnitNo: 1})
	recordIn(t, p, "BUP", cny(80_000), MethodGrossWeight, LineScope{UnitNo: 2})
	if err := apportion(p, ApportionInput{Jobs: huJobs(), LineNos: []int{1, 2}}, b, "ops-1", hour(4)); err != nil {
		t.Fatal(err)
	}
	back1 := UnitTakeBackFacts{UnitNo: 1, Packs: 2, GrossWeight: kg(100), Volume: cmq(300_000), TakenBy: []string{"ops-1"}, LastAt: hour(5)}
	after1 := two(2, 4, back1)
	former := p.FormerShares(after1)
	if len(former) != 1 || former[0].LineNo != 1 || former[0].Share.Amount != 50_000 {
		t.Fatalf("pending on PMC 1's line alone, half of it: %+v", former)
	}
	// the carrier credits 20,000 of PMC 1's freight; the part left is borne by HU1's loss and the carrier's exception
	if err := p.ReviseCostCredited(1, 1, LineScope{UnitNo: 1}, SideInput{Amount: cny(80_000)}, "the carrier's part credit", "MU CN-3", policy(t),
		"acct-1", hour(6)); err != nil {
		t.Fatal(err)
	}
	pend := p.FormerShares(after1)
	if len(pend) != 1 {
		t.Fatalf("still pending after the credit: %+v", pend)
	}
	part := pend[0].Share.Amount
	in := ApportionInput{Jobs: huJobs(), LineNos: []int{1}, Attributions: []AttributionInput{{LineNo: 1, ShipmentID: "HU1", Loss: part / 2,
		Exception: part - part/2, Party: PartyCarrier, PartyReference: "MU claim 9", Voucher: "MU offload notice"}}}
	if err := apportion(p, in, after1, "acct-1", hour(7)); err != nil {
		t.Fatal(err)
	}
	_, la, _ := p.SharesOfLine(1)
	var sum int64
	for _, s := range la.Shares {
		sum += s.Amount
	}
	for _, a := range la.Attributions {
		sum += a.Loss + a.Exception
	}
	if sum+la.ToAllocate != 80_000 || len(la.Attributions) != 1 {
		t.Fatalf("PMC 1's line conserves its 800.00: %d (%+v)", sum+la.ToAllocate, la)
	}
	settled := la.Attributions[0]
	// a carton of HU1 off PMC 2 later: only PMC 2's line is pending; PMC 1's attribution stays as it was
	back2 := UnitTakeBackFacts{UnitNo: 2, Packs: 1, GrossWeight: kg(50), Volume: cmq(150_000), TakenBy: []string{"ops-1"}, LastAt: hour(8)}
	after2 := two(2, 3, back1, back2)
	former = p.FormerShares(after2)
	if len(former) != 1 || former[0].LineNo != 2 {
		t.Fatalf("pending on PMC 2's line alone: %+v", former)
	}
	if _, la, _ = p.SharesOfLine(1); la.Attributions[0] != settled {
		t.Fatalf("PMC 1's settled attribution changed: %+v", la.Attributions)
	}
}

// The review of V2.132 (M2): on a whole-consolidation line, a house with 2 of its 8 cartons taken back and the other 6
// only unloaded pends the 2 cartons' part, not its whole share (R1); a house taken back in full, attributed once, pends
// nothing again at the next division (R2b).
func TestAWholeLinePendsWhatWasTakenBackOnly(t *testing.T) {
	b := scenario1()
	p := pool(t, b)
	recordIn(t, p, "DOCS", cny(300_000), MethodGrossWeight, LineScope{})
	if err := apportion(p, ApportionInput{Jobs: huJobs()}, b, "ops-1", hour(4)); err != nil {
		t.Fatal(err)
	}
	_, la, _ := p.SharesOfLine(1)
	share := la.Shares[0].Amount
	r1 := scenario1()
	hu1 := &r1.Houses[0]
	hu1.ULDs, hu1.LoadedPacks, hu1.LoadedGrossWeight, hu1.LoadedVolume = nil, 0, kernel.Quantity{}, kernel.Quantity{}
	hu1.TakenBack = &TakenBackFacts{Packs: 2, GrossWeight: kg(100), TakenBy: []string{"ops-1"}, LastAt: hour(5)}
	hu1.UnitTakeBacks = []UnitTakeBackFacts{{UnitNo: 1, Packs: 2, GrossWeight: kg(100), Volume: cmq(300_000), TakenBy: []string{"ops-1"}, LastAt: hour(5)}}
	if f := p.FormerShares(r1); len(f) != 1 || f[0].Share.Amount != share/4 {
		t.Fatalf("R1: a quarter of %d pending: %+v", share, f)
	}
	// R2b: all 8 taken back; HU1's whole part attributed as its loss, then the line divided again: nothing pends
	r2 := scenario1()
	hu1 = &r2.Houses[0]
	hu1.ULDs, hu1.LoadedPacks, hu1.LoadedGrossWeight, hu1.LoadedVolume = nil, 0, kernel.Quantity{}, kernel.Quantity{}
	hu1.TakenBack = &TakenBackFacts{Packs: 8, GrossWeight: kg(400), TakenBy: []string{"ops-1"}, LastAt: hour(5)}
	hu1.UnitTakeBacks = []UnitTakeBackFacts{{UnitNo: 1, Packs: 8, GrossWeight: kg(400), Volume: cmq(1_200_000), TakenBy: []string{"ops-1"}, LastAt: hour(5)}}
	f := p.FormerShares(r2)
	if len(f) != 1 || f[0].Share.Amount != share {
		t.Fatalf("R2b: the whole share pending first: %+v", f)
	}
	in := ApportionInput{Jobs: huJobs(), Attributions: []AttributionInput{{LineNo: 1, ShipmentID: "HU1", Loss: share, Voucher: "RN-8"}}}
	if err := apportion(p, in, r2, "acct-1", hour(6)); err != nil {
		t.Fatal(err)
	}
	if f = p.FormerShares(r2); len(f) != 0 {
		t.Fatalf("R2b: pending again after its attribution: %+v", f)
	}
}

// The review of V2.132 (M3): the pool does not close while any of its ULDs is reworked, also with no line of that ULD.
func TestAPoolWaitsForAULDReworkedWithNoLineOfItsOwn(t *testing.T) {
	b := scenario1()
	p := pool(t, b)
	recordIn(t, p, "AIRFREIGHT", cny(25_000), MethodGrossWeight, LineScope{Loose: true})
	if err := apportion(p, ApportionInput{Jobs: huJobs()}, b, "ops-1", hour(4)); err != nil {
		t.Fatal(err)
	}
	b.ULDUnits[0].Status, b.ULDUnits[0].ExecutionState = "IN_USE", "LOADING"
	if refusal := p.CloseRefusal(RuleSettings{}, b); !strings.Contains(refusal, "ULD 1") {
		t.Fatalf("the PMC reworked, the pool waits: %q", refusal)
	}
}

// V2.134 (CS-6; the review of V2.125, L5): the PMC's line apportioned with nothing on the PMC, all of it to be allocated;
// HU1's cartons are built on the PMC again: the close says to apportion the line again (not to record a credit), and
// names the PMC as a ULD.
func TestAULDLineToBeAllocatedAsksToApportionAgainOnceCargoIsBack(t *testing.T) {
	b := scenario1()
	for i := range b.Houses[:2] {
		b.Houses[i].ULDs = nil
	}
	b.Houses[0].LoadedPacks, b.Houses[0].LoadedGrossWeight, b.Houses[0].LoadedVolume = 0, kernel.Quantity{}, kernel.Quantity{}
	b.Houses[1].LoadedPacks, b.Houses[1].LoadedGrossWeight, b.Houses[1].LoadedVolume = 2, kg(100), cmq(300_000)
	p := pool(t, b)
	recordIn(t, p, "AIRFREIGHT", cny(240_000), MethodChargeable, LineScope{UnitNo: 1})
	defaults := RuleSettings{F8: F8DefaultToRemaining, F3: F3OnlyWhenAmountMoves}
	if err := apportion(p, ApportionInput{Jobs: huJobs(), LineNos: []int{1}, Settings: defaults}, b, "acct-1", hour(4)); err != nil {
		t.Fatal(err)
	}
	if _, la, _ := p.SharesOfLine(1); la.ToAllocate != 240_000 {
		t.Fatalf("to be allocated: %+v", la)
	}
	back := copyOf(b)
	back.Revision++
	back.Houses[0].ULDs = []HouseUnitFacts{{UnitNo: 1, LoadedPacks: 8, LoadedGrossWeight: kg(400), LoadedVolume: cmq(1_200_000)}}
	back.Houses[0].LoadedPacks, back.Houses[0].LoadedGrossWeight, back.Houses[0].LoadedVolume = 8, kg(400), cmq(1_200_000)
	houses, gone := housesInOrder(back)
	_, err := p.lineRefusal(p.State().Lines[0], back, houses, gone)
	if err == nil || !strings.Contains(err.Error(), "loaded there again: apportion it again") || !strings.Contains(err.Error(), "ULD 1") ||
		strings.Contains(err.Error(), "carrier's credit") {
		t.Fatalf("the close with cargo back on the PMC: %v", err)
	}
}
