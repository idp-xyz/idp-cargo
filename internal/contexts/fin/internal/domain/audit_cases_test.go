package domain

// V2.134 (验收标准_阶段5收尾_低项 一 V2.134 1): the V2.132 audit's probes F1, F2 and F4, made repository tests (checks 22
// and 23, V2.125 L6). F3 is not taken: V2.132's M2 decided that a whole line pends only what was taken back (R1, R2b).
// F1 and F2 lower an apportioned ULD line with the carrier's credit note, as V2.132 required; since V2.137 the note is
// optional (the owner's seventeenth decision).

import "testing"

// twoPMCs: HU1 and HU2 each have 4 cartons (200 kg) on PMC 1 and 4 on PMC 2; a line of 1,000.00 by gross weight on each.
func twoPMCs() CostBasis {
	on := func(u1, u2 int64) []HouseUnitFacts {
		return []HouseUnitFacts{{UnitNo: 1, LoadedPacks: u1, LoadedGrossWeight: kg(u1 * 50), LoadedVolume: cmq(u1 * 150_000)},
			{UnitNo: 2, LoadedPacks: u2, LoadedGrossWeight: kg(u2 * 50), LoadedVolume: cmq(u2 * 150_000)}}
	}
	return CostBasis{ConsolidationID: "C-U2", Revision: 9, Kind: "AIR_CONSOL", OperatingLegalEntityID: "LE", State: "CLOSED",
		ULDUnits: []LoadUnitFacts{{UnitNo: 1, TypeCode: "PMC", Status: LoadUnitClosed, ExecutionID: "X-1", ExecutionState: "CLOSED"},
			{UnitNo: 2, TypeCode: "PMC", Status: LoadUnitClosed, ExecutionID: "X-2", ExecutionState: "CLOSED"}},
		Houses: []HouseFacts{
			{ShipmentID: "HU1", Packs: 8, GrossWeight: kg(400), LoadedPacks: 8, LoadedGrossWeight: kg(400), LoadedVolume: cmq(1_200_000), LastLoadedAt: hour(1), ULDs: on(4, 4)},
			{ShipmentID: "HU2", Packs: 8, GrossWeight: kg(400), LoadedPacks: 8, LoadedGrossWeight: kg(400), LoadedVolume: cmq(1_200_000), LastLoadedAt: hour(1), ULDs: on(4, 4)},
		}}
}

// backOff is b with n of HU1's cartons (50 kg, 0.15 m³ each) taken back off unit at hour h by who.
func backOff(b CostBasis, unit int, n int64, who string, h int) CostBasis {
	b.Houses = append([]HouseFacts(nil), b.Houses...)
	hu1 := &b.Houses[0]
	hu1.ULDs = append([]HouseUnitFacts(nil), hu1.ULDs...)
	u := &hu1.ULDs[unit-1]
	u.LoadedPacks, u.LoadedGrossWeight, u.LoadedVolume = u.LoadedPacks-n, kg(u.LoadedGrossWeight.Amount-n*50), cmq(u.LoadedVolume.Amount-n*150_000)
	hu1.LoadedPacks, hu1.LoadedGrossWeight, hu1.LoadedVolume = hu1.LoadedPacks-n, kg(hu1.LoadedGrossWeight.Amount-n*50), cmq(hu1.LoadedVolume.Amount-n*150_000)
	t := TakenBackFacts{GrossWeight: kg(0), Volume: cmq(0)}
	if hu1.TakenBack != nil {
		t = *hu1.TakenBack
	}
	t.Packs, t.GrossWeight, t.Volume, t.LastAt, t.TakenBy = t.Packs+n, kg(t.GrossWeight.Amount+n*50), cmq(t.Volume.Amount+n*150_000), hour(h), []string{who}
	hu1.TakenBack = &t
	hu1.UnitTakeBacks = append(append([]UnitTakeBackFacts(nil), hu1.UnitTakeBacks...),
		UnitTakeBackFacts{UnitNo: unit, Packs: n, GrossWeight: kg(n * 50), Volume: cmq(n * 150_000), TakenBy: []string{who}, LastAt: hour(h)})
	b.Revision++
	return b
}

func pendingByLine(p *ConsolCostPool, b CostBasis) map[int]int64 {
	out := map[int]int64{}
	for _, f := range p.FormerShares(b) {
		out[f.LineNo] += f.Share.Amount
	}
	return out
}

// F1 (八.10 check 22; V2.125 M1): HU1's part on PMC 1's line (2 cartons back at h22, 250.00) is resolved, once by the
// airline's correction of the line to 750.00 at h30, once by HU1's loss; a carton of HU1 taken back off PMC 2 at h40
// makes only PMC 2's line pending (125.00), never PMC 1's again.
func TestAHouseOnTwoULDsTakenBackOffOneRevivesNothingOnTheOther(t *testing.T) {
	for _, resolve := range []string{"correction", "loss"} {
		b := twoPMCs()
		p := pool(t, b)
		recordIn(t, p, "AIRFREIGHT", cny(100_000), MethodGrossWeight, LineScope{UnitNo: 1})
		recordIn(t, p, "AIRFREIGHT", cny(100_000), MethodGrossWeight, LineScope{UnitNo: 2})
		jobs := map[string]string{"HU1": "JOB-1", "HU2": "JOB-2"}
		if err := apportion(p, ApportionInput{Jobs: jobs}, b, "ops-1", hour(4)); err != nil {
			t.Fatal(err)
		}
		first := backOff(b, 1, 2, "ops-5", 22)
		if got := pendingByLine(p, first); len(got) != 1 || got[1] != 25_000 {
			t.Fatalf("%s: after PMC 1's take-back: %v", resolve, got)
		}
		switch resolve {
		case "correction":
			if err := p.ReviseCostCredited(1, 1, LineScope{UnitNo: 1}, SideInput{PartyID: "CARRIER-1", PartyRevision: 3, Amount: cny(75_000)},
				"the airline's correction to what flew", "CN-1", policy(t), "fin-1", hour(30)); err != nil {
				t.Fatal(err)
			}
		case "loss":
			in := ApportionInput{Jobs: jobs, LineNos: []int{1}, Attributions: []AttributionInput{{LineNo: 1, ShipmentID: "HU1", Loss: 25_000, Voucher: "RN-1"}}}
			if err := apportion(p, in, first, "fin-2", hour(30)); err != nil {
				t.Fatal(err)
			}
		}
		if got := pendingByLine(p, first); len(got) != 0 {
			t.Fatalf("%s: resolved, still pending: %v", resolve, got)
		}
		second := backOff(first, 2, 1, "ops-8", 40)
		got := pendingByLine(p, second)
		t.Logf("%s: after PMC 2's take-back: %v", resolve, got)
		if len(got) != 1 || got[2] != 12_500 {
			t.Errorf("%s: pending after a take-back off PMC 2: %v", resolve, got)
		}
	}
}

// F2 (check 23): the PMC's line (2,400.00 by chargeable weight) apportioned; 4 of HU1's 8 cartons taken back off the
// PMC (its part 685.71); the airline credits 200.00 (the line 2,200.00): 485.71 pending, stated half HU1's loss and half
// the carrier's exception: the line adds up to 2,200.00 and nothing is left undecided.
func TestAPartCreditAndAMixedAttributionOnOneULDLineConserve(t *testing.T) {
	b := scenario1()
	p := pool(t, b)
	recordIn(t, p, "AIRFREIGHT", cny(240_000), MethodChargeable, LineScope{UnitNo: 1})
	if err := apportion(p, ApportionInput{Jobs: huJobs(), LineNos: []int{1}}, b, "ops-1", hour(4)); err != nil {
		t.Fatal(err)
	}
	after := scenario1()
	hu1 := &after.Houses[0]
	hu1.LoadedPacks, hu1.LoadedGrossWeight, hu1.LoadedVolume = 4, kg(200), cmq(600_000)
	hu1.ULDs = []HouseUnitFacts{{UnitNo: 1, LoadedPacks: 4, LoadedGrossWeight: kg(200), LoadedVolume: cmq(600_000)}}
	hu1.TakenBack = &TakenBackFacts{Packs: 4, GrossWeight: kg(200), Volume: cmq(600_000), TakenBy: []string{"ops-5"}, LastAt: hour(5)}
	hu1.UnitTakeBacks = []UnitTakeBackFacts{{UnitNo: 1, Packs: 4, GrossWeight: kg(200), Volume: cmq(600_000), TakenBy: []string{"ops-5"}, LastAt: hour(5)}}
	after.Revision++
	if got := pendingByLine(p, after); got[1] != 68_571 {
		t.Fatalf("HU1's part: %v", got)
	}
	if err := p.ReviseCostCredited(1, 1, LineScope{UnitNo: 1}, SideInput{PartyID: "CARRIER-1", PartyRevision: 3, Amount: cny(220_000)},
		"the airline's credit note CN-3", "CN-3", policy(t), "fin-1", hour(6)); err != nil {
		t.Fatal(err)
	}
	pending := pendingByLine(p, after)[1]
	t.Logf("pending after the part credit: %d", pending)
	loss := pending / 2
	in := ApportionInput{Jobs: huJobs(), LineNos: []int{1}, Attributions: []AttributionInput{{LineNo: 1, ShipmentID: "HU1", Loss: loss,
		Exception: pending - loss, Party: PartyCarrier, PartyReference: "MU claim 7", Voucher: "MU offload notice"}}}
	if err := apportion(p, in, after, "fin-2", hour(7)); err != nil {
		t.Fatal(err)
	}
	_, la, _ := p.SharesOfLine(1)
	sum := la.ToAllocate
	for _, s := range la.Shares {
		sum += s.Amount
	}
	for _, a := range la.Attributions {
		sum += a.Loss + a.Exception
	}
	t.Logf("shares %+v attributions %+v to allocate %d: %d", la.Shares, la.Attributions, la.ToAllocate, sum)
	if cost, _ := p.LineCost(1); sum != cost || cost != 220_000 || la.ToAllocate != 0 {
		t.Fatalf("the line does not add up: %d of %d", sum, cost)
	}
	houses, gone := housesInOrder(after)
	if _, err := p.lineRefusal(p.State().Lines[0], after, houses, gone); err != nil {
		t.Fatalf("undecided: %v", err)
	}
}

// F4 (V2.125 L6): the PMC's line by SHIPMENT apportioned (HU1, HU2: 1,200.00 each); then every carton of the PMC taken
// back (the PMC returned whole and reopened), HU1 loaded loose again: what is pending, who may bear it, and the preview.
func TestAShipmentLineOfAnEmptiedULD(t *testing.T) {
	for _, method := range []string{MethodShipment, MethodGrossWeight} {
		b := scenario1()
		p := pool(t, b)
		recordIn(t, p, "AIRFREIGHT", cny(240_000), method, LineScope{UnitNo: 1})
		if err := apportion(p, ApportionInput{Jobs: huJobs(), LineNos: []int{1}}, b, "ops-1", hour(4)); err != nil {
			t.Fatal(err)
		}
		_, la, _ := p.SharesOfLine(1)
		whole := scenario1()
		whole.ULDUnits[0].Status, whole.ULDUnits[0].ExecutionState = "IN_USE", "LOADING"
		for i, packs := range []int64{8, 6} {
			h := &whole.Houses[i]
			h.ULDs = nil
			h.UnitTakeBacks = []UnitTakeBackFacts{{UnitNo: 1, Packs: packs, GrossWeight: kg(packs * 50), Volume: cmq(packs * 150_000), TakenBy: []string{"ops-1"},
				LastAt: hour(5)}}
		}
		whole.Houses[0].LooseLoads = loose(8, 400, 1_200_000)
		whole.Revision++
		err := apportion(p, ApportionInput{Jobs: huJobs(), LineNos: []int{1}}, whole, "acct-1", hour(6))
		_, after, _ := p.SharesOfLine(1)
		t.Logf("%s: shares before %v; pending %v; to attribute %v; preview: %v; to allocate after: %d", method, shareAmounts(la), pendingByLine(p, whole),
			p.HousesToAttribute(whole), err, after.ToAllocate)
	}
}
