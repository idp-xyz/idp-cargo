package domain

import (
	"errors"
	"slices"
	"testing"
)

// housesOfLine is what the pool says of one line's houses.
func housesOfLine(t *testing.T, p *ConsolCostPool, b CostBasis, lineNo int) LineHouses {
	t.Helper()
	for _, l := range p.LineHouses(b) {
		if l.LineNo == lineNo {
			return l
		}
	}
	t.Fatalf("line %d has no houses told", lineNo)
	return LineHouses{}
}

// byHand divides a line by hand over the houses named, all of the amount on the first.
func byHand(p *ConsolCostPool, b CostBasis, lineNo int, houses []string, amount int64, at int) error {
	in := ApportionInput{LineNos: []int{lineNo}, Method: MethodManual, Reason: "as agreed", Jobs: threeJobs()}
	for i, h := range houses {
		if i > 0 {
			amount = 0
		}
		in.Manual = append(in.Manual, ManualShare{ShipmentID: h, Amount: amount})
	}
	return apportion(p, in, b, "ops-1", hour(at))
}

// The houses a line tells are the ones an apportionment by hand has to name: those loaded in its container, less the ones
// its latest apportionment left out; one more is refused (V2.191's review, M3).
func TestAnApportionmentByHandNamesTheHousesTheLineTells(t *testing.T) {
	b := containerBasis()
	p := pool(t, b)
	recordUnitCost(t, p, 1, usd(13_000), MethodPieces) // HS1 and HS3 are in unit 1
	recordCost(t, p, "DOCFEE", usd(300), MethodShipment)
	one, whole := housesOfLine(t, p, b, 1), housesOfLine(t, p, b, 2)
	if !slices.Equal(one.InScope, []string{"HS1", "HS3"}) || len(one.LeftOut)+len(one.TakenBack)+len(one.Moved) != 0 {
		t.Fatalf("unit 1: %+v", one)
	}
	if !slices.Equal(whole.InScope, []string{"HS1", "HS2", "HS3"}) || len(whole.LeftOut) != 0 {
		t.Fatalf("the whole consolidation: %+v", whole)
	}
	if err := byHand(p, b, 1, whole.InScope, 13_000, 4); !errors.Is(err, ErrManualShares) {
		t.Fatalf("a house outside the container: %v", err)
	}
	if err := byHand(p, b, 1, one.InScope, 13_000, 4); err != nil {
		t.Fatalf("the houses told: %v", err)
	}
	// left out once, a house stays out while none is named
	if err := apportion(p, ApportionInput{NotUsed: []string{"HS3"}, Jobs: threeJobs()}, b, "ops-1", hour(5)); err != nil {
		t.Fatal(err)
	}
	for no, want := range map[int][]string{1: {"HS1"}, 2: {"HS1", "HS2"}} {
		l := housesOfLine(t, p, b, no)
		if !slices.Equal(l.LeftOut, []string{"HS3"}) || !slices.Contains(l.InScope, "HS3") {
			t.Fatalf("line %d, HS3 left out: %+v", no, l)
		}
		amount, _ := p.LineCost(no)
		if err := byHand(p, b, no, l.InScope, amount, 6); !errors.Is(err, ErrManualShares) {
			t.Fatalf("line %d, the house left out named: %v", no, err)
		}
		if err := byHand(p, b, no, want, amount, 6); err != nil {
			t.Fatalf("line %d, the houses told: %v", no, err)
		}
	}
	// the only houses of the last apportionment gone, those still there were all left out: a preview naming none is refused
	gone := copyOf(b)
	gone.Revision++
	gone.Houses = []HouseFacts{gone.Houses[2]}
	if l := housesOfLine(t, p, gone, 2); !slices.Equal(l.InScope, []string{"HS3"}) || !slices.Equal(l.LeftOut, l.InScope) {
		t.Fatalf("only HS3 is left: %+v", l)
	}
	p.state.State = PoolClosed
	if l := p.LineHouses(b); l != nil {
		t.Fatalf("a closed pool is not previewed: %+v", l)
	}
}

// A house that changed container is told on the line of the one it left, with the share it held there, until its
// attribution is in force (V2.191's review, L6).
func TestALineTellsTheHousesThatLeftItsContainer(t *testing.T) {
	b := containerBasis()
	p := pool(t, b)
	recordUnitCost(t, p, 1, usd(13_000), MethodPieces)
	recordUnitCost(t, p, 2, usd(10_000), MethodPieces)
	if err := apportion(p, ApportionInput{Jobs: threeJobs()}, b, "ops-1", hour(4)); err != nil {
		t.Fatal(err)
	}
	after := movedBasis()
	one, two := housesOfLine(t, p, after, 1), housesOfLine(t, p, after, 2)
	if !slices.Equal(one.InScope, []string{"HS1"}) || len(one.Moved) != 1 || one.Moved[0].Share.ShipmentID != "HS3" || one.Moved[0].Share.Amount != 3_000 ||
		one.Moved[0].House.End != "" {
		t.Fatalf("unit 1: %+v", one)
	}
	if !slices.Equal(two.InScope, []string{"HS2", "HS3"}) || len(two.Moved) != 0 {
		t.Fatalf("unit 2: %+v", two)
	}
	stated := []AttributionInput{{LineNo: 1, ShipmentID: one.Moved[0].Share.ShipmentID, Loss: one.Moved[0].Share.Amount, Voucher: "V-1"}}
	if err := apportion(p, ApportionInput{LineNos: []int{1}, Jobs: threeJobs(), Attributions: stated}, after, "fin-1", hour(5)); err != nil {
		t.Fatal(err)
	}
	if l := housesOfLine(t, p, after, 1); len(l.Moved) != 0 {
		t.Fatalf("stated, it is told by the attribution in force: %+v", l.Moved)
	}
}
