package domain

import (
	"errors"
	"testing"
)

// The owner's scenario 2 of stage 4 (V2.113): C-A1, an air consolidation, HA1 of 6 cartons at 300 kg and HA2 of 4 at
// 200 kg; air freight of CNY 10,000.00 by gross weight, HA1 6,000.00 and HA2 4,000.00. The airline offloads 2 of HA1's
// cartons (100 kg), the forwarder re-plans them on another master and PHY cuts HA1 to the 4 that flew (ops-7).

func offloadBasis(reduced bool) CostBasis {
	house := func(id string, packs, kilos int64) HouseFacts {
		return HouseFacts{ShipmentID: id, Packs: packs, GrossWeight: kg(kilos), LoadedPacks: packs, LoadedGrossWeight: kg(kilos), LastLoadedAt: hour(1)}
	}
	b := CostBasis{ConsolidationID: "C-A1", Revision: 5, Kind: "AIR_CONSOL", OperatingLegalEntityID: "LE", State: "CLOSED",
		Houses: []HouseFacts{house("HA1", 6, 300), house("HA2", 4, 200)}}
	if reduced {
		b.Revision, b.Houses[0] = 6, house("HA1", 4, 200)
		b.Houses[0].Reduced = &ReducedFacts{TakenBackPacks: 2, ReducedBy: "ops-7", ReducedAt: hour(30)}
	}
	return b
}

func offloadJobs() map[string]string { return map[string]string{"HA1": "JOB-HA1", "HA2": "JOB-HA2"} }

// offloadPool is C-A1's pool with its freight apportioned before the offload.
func offloadPool(t *testing.T) *ConsolCostPool {
	t.Helper()
	p := pool(t, offloadBasis(false))
	recordCost(t, p, "AIR_FREIGHT", cny(1_000_000), MethodGrossWeight)
	if err := apportion(p, ApportionInput{Jobs: offloadJobs()}, offloadBasis(false), "fin-1", hour(4)); err != nil {
		t.Fatal(err)
	}
	if _, la := latest(t, p, 1); !sameAmounts(shareAmounts(la), 600_000, 400_000) {
		t.Fatalf("before the offload: %v", shareAmounts(la))
	}
	return p
}

// After the cut, the part of HA1's share that left (100 of 300 kg: 2,000.00) is pending finance's attribution, as a former
// share is; the line is not closed or apportioned again without it.
func TestThePartOfACutHouseThatLeftHoldsAFormerShare(t *testing.T) {
	p := offloadPool(t)
	after := offloadBasis(true)
	shares := p.FormerShares(after)
	if len(shares) != 1 || shares[0].Share.ShipmentID != "HA1" || shares[0].Share.Amount != 200_000 || shares[0].Share.Quantity != 100_000 ||
		shares[0].House.End != EndReduced || shares[0].House.EndedBy != "ops-7" {
		t.Fatalf("the former part: %+v", shares)
	}
	if got := p.HousesToAttribute(after); len(got) != 1 || got[0] != "HA1" {
		t.Fatalf("houses to attribute: %v", got)
	}
	if err := p.Preview(ApportionInput{Jobs: offloadJobs()}, after, "ops-2", hour(31)); !errors.Is(err, ErrAttributionMissing) {
		t.Fatalf("a preview without the attribution: %v", err)
	}
	// a house whose quantity fell without a cut (a remeasure) holds none
	remeasured := offloadBasis(false)
	remeasured.Houses[0].LoadedGrossWeight = kg(290)
	if shares := p.FormerShares(remeasured); len(shares) != 0 {
		t.Fatalf("a remeasured house: %+v", shares)
	}
}

// The owner's three ways, each on its own pool, and the airline's correction of the charge: the line's cost is conserved
// in each, and HA2 bears the same 4,000.00 but where the part is divided over the cargo that remains.
func TestTheOwnersThreeWaysForThePartThatLeft(t *testing.T) {
	after := offloadBasis(true)
	submitBy := func(p *ConsolCostPool, by string, attributions ...AttributionInput) error {
		in := ApportionInput{Jobs: offloadJobs(), Attributions: attributions}
		if err := p.Preview(in, after, "ops-2", hour(31)); err != nil {
			return err
		}
		return p.Submit(lastPreview(p), SubmitInput{Basis: after, Jobs: in.Jobs}, by, hour(31))
	}
	for _, c := range []struct {
		name            string
		attribution     AttributionInput
		shares          []int64
		loss, exception int64
	}{
		{"the house's own re-routing loss", attribution(1, "HA1", 200_000, 0, ""), []int64{400_000, 400_000}, 200_000, 0},
		{"the consolidation's exception cost, our operations responsible", attribution(1, "HA1", 0, 200_000, PartyOwnOperations), []int64{400_000, 400_000}, 0, 200_000},
		{"divided over the cargo that remains", attribution(1, "HA1", 0, 0, ""), []int64{500_000, 500_000}, 0, 0},
	} {
		p := offloadPool(t)
		if err := submitBy(p, "ops-7", c.attribution); !errors.Is(err, ErrAttributionConfirmer) {
			t.Errorf("%s: confirmed by who cut the house: %v", c.name, err)
			continue
		}
		if err := submitBy(p, "fin-2", c.attribution); err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		_, la := latest(t, p, 1)
		var sum int64
		for _, s := range la.Shares {
			sum += s.Amount
		}
		if !sameAmounts(shareAmounts(la), c.shares...) || len(la.Attributions) != 1 || la.Attributions[0].Loss != c.loss || la.Attributions[0].Exception != c.exception ||
			sum+c.loss+c.exception != 1_000_000 {
			t.Errorf("%s: shares %v, attributions %+v", c.name, shareAmounts(la), la.Attributions)
		}
		if shares := p.FormerShares(after); len(shares) != 0 {
			t.Errorf("%s: still pending after the attribution: %+v", c.name, shares)
		}
	}

	// the airline corrects its charge to what flew (8,000.00): nothing moves to HA1 or the consolidation, the rest is
	// divided over what remains
	p := offloadPool(t)
	if err := p.ReviseCost(1, 1, SideInput{PartyID: "CARRIER-1", PartyRevision: 3, Amount: cny(800_000)}, "the airline's charges correction to the weight flown",
		policy(t), "fin-1", hour(31)); err != nil {
		t.Fatal(err)
	}
	if err := submitBy(p, "fin-2", attribution(1, "HA1", 0, 0, "")); err != nil {
		t.Fatal(err)
	}
	if _, la := latest(t, p, 1); !sameAmounts(shareAmounts(la), 400_000, 400_000) {
		t.Fatalf("after the airline's correction: %v", shareAmounts(la))
	}
}
