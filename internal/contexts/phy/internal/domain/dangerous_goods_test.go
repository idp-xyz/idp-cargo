package domain

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// 验收标准_阶段10 四之二 (V2.175): a lot's dangerous goods are well formed; a ULD does not complete with a class the
// forwarder does not build up, an article for cargo aircraft only on a ULD not stated so, or two hazards that may not share
// a ULD (IATA DGR Table 9.3.A as Cargo reads it); a later record without items clears the lot.
func TestDangerousGoodsOnAULD(t *testing.T) {
	_, _, l := builtUpLot(t, pmcRated())
	for _, bad := range [][]DangerousGoodsItem{
		{{UNNumber: "1203", Class: "3"}},
		{{UNNumber: "UN1203", Class: "10"}},
		{{UNNumber: "UN1203", Class: "3", PackingGroup: "IV"}},
		{{UNNumber: "UN1203", Class: "3", Subsidiary: []string{"3"}}},
		{{UNNumber: "UN1203", Class: "3", Subsidiary: []string{"8", "8"}}},
		{{UNNumber: "UN1203", Class: "3", Subsidiary: []string{"8", "6.1", "5.1", "9"}}},
		{{UNNumber: "UN3480", Class: "3"}}, // batteries shipped alone are class 9 without a subsidiary hazard (V2.197)
		{{UNNumber: "UN3090", Class: "9", Subsidiary: []string{"3"}}},
	} {
		if err := l.RecordDangerousGoods(bad, ev("DGD-1", at4), "wh", at4); !errors.Is(err, ErrInvalidDangerousGoods) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	if err := l.RecordDangerousGoods([]DangerousGoodsItem{{UNNumber: "UN1203", Class: "3", PackingGroup: "II"}}, Evidence{}, "wh", at4); !errors.Is(err, ErrInvalidEvidence) {
		t.Fatalf("without the declaration: %v", err)
	}
	petrol := DangerousGoodsItem{UNNumber: "UN1203", Class: "3", PackingGroup: "II"}
	if err := l.RecordDangerousGoods([]DangerousGoodsItem{petrol}, ev("DGD-1", at4), "wh", at4); err != nil || len(l.DangerousGoods()) != 1 ||
		len(l.AddedDangerousGoods()) != 1 || l.State().DangerousGoods[0].No != 1 {
		t.Fatalf("a record: %v %+v", err, l.DangerousGoods())
	}

	oxidizer := DangerousGoodsItem{UNNumber: "UN1479", Class: "5.1", PackingGroup: "II"}
	corrosive := DangerousGoodsItem{UNNumber: "UN1830", Class: "8", PackingGroup: "II"}
	waterReactive := DangerousGoodsItem{UNNumber: "UN1428", Class: "4.3", PackingGroup: "I"}
	lithium := DangerousGoodsItem{UNNumber: "UN3480", Class: "9", PackingGroup: "II", CargoAircraftOnly: true}
	cases := []struct {
		lots map[CargoLotID]BuildUpLot
		cao  bool
		want []string
	}{
		{map[CargoLotID]BuildUpLot{"L-1": {DangerousGoods: []DangerousGoodsItem{petrol}}, "L-2": {DangerousGoods: []DangerousGoodsItem{corrosive}}}, false, nil},
		{map[CargoLotID]BuildUpLot{"L-1": {DangerousGoods: []DangerousGoodsItem{petrol}}, "L-2": {DangerousGoods: []DangerousGoodsItem{oxidizer}}}, false,
			[]string{"UN1203 (class 3, lot L-1) and UN1479 (class 5.1, lot L-2) may not share a ULD"}},
		{map[CargoLotID]BuildUpLot{"L-1": {DangerousGoods: []DangerousGoodsItem{corrosive}}, "L-2": {DangerousGoods: []DangerousGoodsItem{waterReactive}}}, false,
			[]string{"UN1428 (class 4.3, lot L-2) and UN1830 (class 8, lot L-1) may not share a ULD"}},
		// a subsidiary hazard counts as its class does
		{map[CargoLotID]BuildUpLot{"L-1": {DangerousGoods: []DangerousGoodsItem{{UNNumber: "UN2924", Class: "3", Subsidiary: []string{"8"}}}},
			"L-2": {DangerousGoods: []DangerousGoodsItem{waterReactive}}}, false, []string{"(class 8, lot L-1) may not share a ULD"}},
		{map[CargoLotID]BuildUpLot{"L-1": {DangerousGoods: []DangerousGoodsItem{{UNNumber: "UN0012", Class: "1.4S"}}},
			"L-2": {DangerousGoods: []DangerousGoodsItem{corrosive}}}, false, nil}, // 1.4S is built up, beside anything
		{map[CargoLotID]BuildUpLot{"L-1": {DangerousGoods: []DangerousGoodsItem{{UNNumber: "UN0336", Class: "1.4"}}}}, false,
			[]string{"lot L-1 holds UN0336 (class 1.4), which the forwarder does not build up"}},
		{map[CargoLotID]BuildUpLot{"L-1": {DangerousGoods: []DangerousGoodsItem{{UNNumber: "UN2814", Class: "6.2"}}}}, false, []string{"does not build up"}},
		{map[CargoLotID]BuildUpLot{"L-1": {DangerousGoods: []DangerousGoodsItem{{UNNumber: "UN2915", Class: "7"}}}}, false, []string{"does not build up"}},
		{map[CargoLotID]BuildUpLot{"L-1": {DangerousGoods: []DangerousGoodsItem{lithium}}}, false, []string{"for cargo aircraft only"}},
		{map[CargoLotID]BuildUpLot{"L-1": {DangerousGoods: []DangerousGoodsItem{lithium}}}, true, nil},
		// V2.197 (ICAO TI 7;2.2.1.2, Table 7-1): batteries shipped alone keep away from 2.1, 3, 4.1 and 5.1, whichever lot
		// comes first, on one lot too, by a subsidiary hazard too; batteries in equipment, and the other classes, do not
		{map[CargoLotID]BuildUpLot{"L-1": {DangerousGoods: []DangerousGoodsItem{petrol}}, "L-2": {DangerousGoods: []DangerousGoodsItem{lithium}}}, true,
			[]string{"UN3480 (batteries shipped alone, lot L-2) and UN1203 (class 3, lot L-1) may not share a ULD"}},
		{map[CargoLotID]BuildUpLot{"L-1": {DangerousGoods: []DangerousGoodsItem{{UNNumber: "UN3090", Class: "9"}, oxidizer}}}, true,
			[]string{"UN3090 (batteries shipped alone, lot L-1) and UN1479 (class 5.1, lot L-1) may not share a ULD"}},
		{map[CargoLotID]BuildUpLot{"L-1": {DangerousGoods: []DangerousGoodsItem{{UNNumber: "UN3551", Class: "9"}}},
			"L-2": {DangerousGoods: []DangerousGoodsItem{{UNNumber: "UN1950", Class: "2.1"}}}}, true, []string{"UN3551 (batteries shipped alone, lot L-1) and UN1950 (class 2.1"}},
		{map[CargoLotID]BuildUpLot{"L-1": {DangerousGoods: []DangerousGoodsItem{{UNNumber: "UN2734", Class: "8", Subsidiary: []string{"3"}}}},
			"L-2": {DangerousGoods: []DangerousGoodsItem{lithium}}}, true, []string{"UN2734 (class 3, lot L-1) may not share a ULD"}},
		{map[CargoLotID]BuildUpLot{"L-1": {DangerousGoods: []DangerousGoodsItem{{UNNumber: "UN3221", Class: "4.1"}}},
			"L-2": {DangerousGoods: []DangerousGoodsItem{lithium}}}, true, []string{"UN3221 (class 4.1, lot L-1)"}},
		{map[CargoLotID]BuildUpLot{"L-1": {DangerousGoods: []DangerousGoodsItem{petrol}}, "L-2": {DangerousGoods: []DangerousGoodsItem{{UNNumber: "UN3481", Class: "9"}}}}, false, nil},
		{map[CargoLotID]BuildUpLot{"L-1": {DangerousGoods: []DangerousGoodsItem{corrosive, lithium}}, "L-2": {DangerousGoods: []DangerousGoodsItem{lithium}}}, true, nil},
		// two batteries, the second written down with a hazard it does not have (a record from before V2.197): said in either order
		{map[CargoLotID]BuildUpLot{"L-1": {DangerousGoods: []DangerousGoodsItem{lithium}},
			"L-2": {DangerousGoods: []DangerousGoodsItem{{UNNumber: "UN3090", Class: "9", Subsidiary: []string{"3"}}}}}, true, []string{"UN3090 (class 3, lot L-2) may not share a ULD"}},
		{map[CargoLotID]BuildUpLot{"L-1": {DangerousGoods: []DangerousGoodsItem{{UNNumber: "UN3090", Class: "9", Subsidiary: []string{"3"}}}},
			"L-2": {DangerousGoods: []DangerousGoodsItem{lithium}}}, true, []string{"UN3090 (class 3, lot L-1) may not share a ULD"}},
		// batteries shipped alone fly on cargo aircraft only, though the record does not say so
		{map[CargoLotID]BuildUpLot{"L-1": {DangerousGoods: []DangerousGoodsItem{{UNNumber: "UN3480", Class: "9"}}}}, false, []string{"holds UN3480 for cargo aircraft only"}},
	}
	for n, c := range cases {
		lots := []CargoLotID{"L-1", "L-2"}
		why := dangerousGoodsOnULD(lots, c.lots, c.cao)
		got := strings.Join(why, " | ")
		if len(c.want) == 0 && len(why) != 0 || len(c.want) > 0 && len(why) != len(c.want) {
			t.Errorf("case %d: %q", n, got)
		}
		for _, w := range c.want {
			if !strings.Contains(got, w) {
				t.Errorf("case %d: %q, want %q", n, got, w)
			}
		}
	}

	// through the completion: the ULD's one lot holds lithium batteries for cargo aircraft only
	c, x := builtUp(t, pmcRated())
	if _, err := x.RecordBuildUp(c, pmcULD, "ops", at4); err != nil {
		t.Fatal(err)
	}
	if _, err := x.RecordServiceabilityCheck(true, "", ev("SVC", at4), "ops", at4); err != nil {
		t.Fatal(err)
	}
	if _, err := x.WeighBuildUp(425, "SCALE-1", ev("T", at4), WeighingTolerance{BasisPoints: 10_000}, whole, "ops", at4); err != nil {
		t.Fatal(err)
	}
	dg := map[CargoLotID]BuildUpLot{"L-1": {Received: 6, Cleared: true, DangerousGoods: []DangerousGoodsItem{lithium}}}
	if err := x.CompleteBuildUp(mustConsol(t, x, pmcRated()), tagIn, dg, "ops", at4); !errors.Is(err, ErrBuildUpIncomplete) || !strings.Contains(err.Error(), "cargo aircraft only") {
		t.Fatalf("lithium on a ULD not stated for a cargo aircraft: %v", err)
	}
	cao := tagIn
	cao.CargoAircraftOnly = true
	if err := x.CompleteBuildUp(mustConsol(t, x, pmcRated()), cao, dg, "ops", at4); err != nil || !completedOf(x).CargoAircraftOnly {
		t.Fatalf("stated for a cargo aircraft: %v %+v", err, completedOf(x))
	}
	// batteries shipped alone are recorded for cargo aircraft only, whatever the caller says (V2.197)
	if err := l.RecordDangerousGoods([]DangerousGoodsItem{{UNNumber: "UN3551", Class: "9"}, {UNNumber: "UN3481", Class: "9"}}, ev("DGD-3", at4), "wh", at4); err != nil ||
		!l.DangerousGoods()[0].CargoAircraftOnly || l.DangerousGoods()[1].CargoAircraftOnly {
		t.Fatalf("sodium ion batteries: %v %+v", err, l.DangerousGoods())
	}
	// a record without items clears the lot
	if err := l.RecordDangerousGoods(nil, ev("DGD-2", at4), "wh", at4); err != nil || len(l.DangerousGoods()) != 0 || len(l.State().DangerousGoods) != 3 {
		t.Fatalf("cleared: %v %+v", err, l.State().DangerousGoods)
	}
}

// The review of V2.175, M1 and L5: cartons moved to another shipment's lot keep their dangerous goods, as the new lot's
// first record naming the source's; the record's vocabulary takes ID8000 and the explosive subsidiary hazard 1, and
// refuses UN0000; an explosive subsidiary hazard keeps the ULD from completing.
func TestDangerousGoodsGoWithTheirCartons(t *testing.T) {
	src, at := eighteenOfTwenty(t), t0.Add(5*time.Hour)
	lithium := DangerousGoodsItem{UNNumber: "UN3480", Class: "9", PackingGroup: "II", CargoAircraftOnly: true}
	if err := src.RecordDangerousGoods([]DangerousGoodsItem{lithium}, ev("DGD-L1", at), "wh", at); err != nil {
		t.Fatal(err)
	}
	w := scale(290, at)
	dst, err := TransferPacks(src, moving(6, &w, at), LotLoad{Packs: 10}, "ops", at)
	if err != nil {
		t.Fatal(err)
	}
	r := dst.State().DangerousGoods
	if len(r) != 1 || r[0].No != 1 || r[0].InheritedFromLot != "L-1" || r[0].InheritedFromNo != 1 || len(dst.DangerousGoods()) != 1 ||
		!dst.DangerousGoods()[0].CargoAircraftOnly || len(dst.AddedDangerousGoods()) != 1 {
		t.Fatalf("the new lot's dangerous goods: %+v", r)
	}
	why := dangerousGoodsOnULD([]CargoLotID{"L-2"}, map[CargoLotID]BuildUpLot{"L-2": BuildUpLotOf(dst)}, false)
	if len(why) != 1 || !strings.Contains(why[0], "cargo aircraft only") {
		t.Fatalf("the new lot on a ULD not stated for a cargo aircraft: %v", why)
	}

	_, _, l := builtUpLot(t, pmcRated())
	for items, ok := range map[string]bool{"ID8000": true, "UN0000": false, "UN0001": true} {
		err := l.RecordDangerousGoods([]DangerousGoodsItem{{UNNumber: items, Class: "9"}}, ev("DGD", at4), "wh", at4)
		if (err == nil) != ok {
			t.Errorf("%s: %v", items, err)
		}
	}
	selfReactive := DangerousGoodsItem{UNNumber: "UN3221", Class: "4.1", Subsidiary: []string{"1"}}
	if err := l.RecordDangerousGoods([]DangerousGoodsItem{selfReactive}, ev("DGD", at4), "wh", at4); err != nil {
		t.Fatalf("an explosive subsidiary hazard: %v", err)
	}
	if why := dangerousGoodsOnULD([]CargoLotID{"L-1"}, map[CargoLotID]BuildUpLot{"L-1": {DangerousGoods: []DangerousGoodsItem{selfReactive}}}, false); len(why) != 1 ||
		!strings.Contains(why[0], "does not build up") {
		t.Fatalf("an explosive subsidiary hazard on a ULD: %v", why)
	}
}
