package domain

import (
	"errors"
	"slices"
	"testing"
	"time"
)

// The owner's scenario 2 of stage 4 (V2.113): C-A1, an air consolidation of HA1 (6 cartons, 300 kg) and HA2 (4 cartons,
// 200 kg); air freight of CNY 10,000.00 by gross weight, HA1 6,000.00 and HA2 4,000.00. The airline offloads 2 of HA1's
// cartons (100 kg); ops-5 takes them back from the terminal and ops-7 cuts HA1 to the 4 that flew.

func offloadBasis() CostBasis {
	house := func(id string, packs, kilos int64) HouseFacts {
		return HouseFacts{ShipmentID: id, Packs: packs, GrossWeight: kg(kilos), LoadedPacks: packs, LoadedGrossWeight: kg(kilos), LastLoadedAt: hour(1)}
	}
	return CostBasis{ConsolidationID: "C-A1", Revision: 5, Kind: "AIR_CONSOL", OperatingLegalEntityID: "LE", State: "CLOSED",
		Houses: []HouseFacts{house("HA1", 6, 300), house("HA2", 4, 200)}}
}

// takeBack is b once who took packs of HA1 weighing kilos back from the carrier at hour h: its loaded measure less them,
// and what PHY reports taken back in all, with no cut after it.
func takeBack(b CostBasis, packs, kilos int64, who string, h int) CostBasis {
	b.Houses = slices.Clone(b.Houses)
	ha1 := &b.Houses[0]
	t := TakenBackFacts{GrossWeight: kg(0)}
	if ha1.TakenBack != nil {
		t = *ha1.TakenBack
		t.TakenBy = slices.Clone(t.TakenBy)
	}
	t.Packs, t.GrossWeight, t.LastAt, t.CutBy, t.CutAt = t.Packs+packs, kg(t.GrossWeight.Amount+kilos), hour(h), "", time.Time{}
	if !slices.Contains(t.TakenBy, who) {
		t.TakenBy = append(t.TakenBy, who)
	}
	ha1.TakenBack, ha1.LoadedPacks, ha1.LoadedGrossWeight = &t, ha1.LoadedPacks-packs, kg(ha1.LoadedGrossWeight.Amount-kilos)
	b.Revision++
	return b
}

// cutHA1 is b once who cut HA1's plan to the pieces that flew at hour h.
func cutHA1(b CostBasis, who string, h int) CostBasis {
	b.Houses = slices.Clone(b.Houses)
	ha1 := &b.Houses[0]
	t := *ha1.TakenBack
	t.CutBy, t.CutAt = who, hour(h)
	ha1.TakenBack, ha1.Packs, ha1.GrossWeight = &t, ha1.LoadedPacks, ha1.LoadedGrossWeight
	b.Revision++
	return b
}

func offloadJobs() map[string]string { return map[string]string{"HA1": "JOB-HA1", "HA2": "JOB-HA2"} }

// offloadPool is C-A1's pool with its freight apportioned on b by fin-1.
func offloadPool(t *testing.T, b CostBasis) *ConsolCostPool {
	t.Helper()
	p := pool(t, b)
	recordCost(t, p, "AIR_FREIGHT", cny(1_000_000), MethodGrossWeight)
	if err := apportion(p, ApportionInput{Jobs: offloadJobs()}, b, "fin-1", hour(4)); err != nil {
		t.Fatal(err)
	}
	return p
}

// stateOn previews line 1 again on b with the attributions (ops-2) and submits it as by.
func stateOn(p *ConsolCostPool, b CostBasis, rules RuleSettings, by string, h int, attributions ...AttributionInput) error {
	in := ApportionInput{Jobs: offloadJobs(), Attributions: attributions, Settings: rules}
	if err := p.Preview(in, b, "ops-2", hour(h)); err != nil {
		return err
	}
	return p.Submit(lastPreview(p), SubmitInput{Basis: b, Jobs: in.Jobs, Settings: rules}, by, hour(h))
}

// lineNow is line 1's shares under its latest apportionment, its attributions, and whether shares and attributions add
// up to its cost.
func lineNow(t *testing.T, p *ConsolCostPool) ([]int64, []Attribution, bool) {
	t.Helper()
	_, la := latest(t, p, 1)
	cost, _ := p.LineCost(1)
	sum := int64(0)
	for _, s := range la.Shares {
		sum += s.Amount
	}
	for _, a := range la.Attributions {
		sum += a.Loss + a.Exception
	}
	return shareAmounts(la), la.Attributions, sum == cost
}

func pendingAmounts(p *ConsolCostPool, b CostBasis) (out []int64) {
	for _, f := range p.FormerShares(b) {
		out = append(out, f.Share.Amount)
	}
	return out
}

// HA1's part for what was taken back (100 of 300 kg: 2,000.00) is pending from the moment it is taken back, before
// anyone cuts the house: a preview without its attribution is refused and whoever took it back may not confirm it. Once
// attributed nothing is pending, the cut after it included. A house whose weight fell without a take-back (a remeasure)
// holds none (the review's H1).
func TestThePartForPiecesTakenBackIsPendingFromTheTakeBack(t *testing.T) {
	p := offloadPool(t, offloadBasis())
	back := takeBack(offloadBasis(), 2, 100, "ops-5", 22)
	shares := p.FormerShares(back)
	if len(shares) != 1 || shares[0].Share.ShipmentID != "HA1" || shares[0].Share.Amount != 200_000 || shares[0].Share.Quantity != 100_000 ||
		shares[0].House.End != EndTakenBack || shares[0].House.EndedBy != "" || !shares[0].House.EndedAt.Equal(hour(22)) {
		t.Fatalf("the part after the take-back: %+v", shares)
	}
	if got := p.HousesToAttribute(back); !slices.Equal(got, []string{"HA1"}) {
		t.Fatalf("houses to attribute: %v", got)
	}
	if err := stateOn(p, back, RuleSettings{}, "fin-2", 23); !errors.Is(err, ErrAttributionMissing) {
		t.Fatalf("a preview without the part's attribution: %v", err)
	}
	refused(t, "who took the pieces back", stateOn(p, back, RuleSettings{}, "ops-5", 23, attribution(1, "HA1", 0, 0, "")), ErrAttributionConfirmer,
		"ops-5 took pieces of house HA1 back from the carrier")
	if err := stateOn(p, back, RuleSettings{}, "fin-2", 23, attribution(1, "HA1", 0, 0, "")); err != nil {
		t.Fatal(err)
	}
	if got, _, conserved := lineNow(t, p); !slices.Equal(got, []int64{500_000, 500_000}) || !conserved {
		t.Fatalf("divided over the cargo that remains: %v", got)
	}
	cut := cutHA1(back, "ops-7", 24)
	if got := pendingAmounts(p, cut); len(got) != 0 {
		t.Fatalf("pending after the cut: %v", got)
	}
	if err := stateOn(p, cut, RuleSettings{}, "fin-1", 25); err != nil {
		t.Fatalf("the attribution in force is carried after the cut: %v", err)
	}
	remeasured := offloadBasis()
	remeasured.Houses[0].LoadedGrossWeight = kg(250)
	if got := pendingAmounts(offloadPool(t, offloadBasis()), remeasured); len(got) != 0 {
		t.Fatalf("a remeasured house: %v", got)
	}
}

// The owner's three ways, each on its own pool: neither who took the pieces back nor who cut the house confirms, the
// line's cost is conserved, and HA2 bears the same 4,000.00 except where the part goes to the cargo that remains.
func TestTheOwnersThreeWaysForThePartTakenBack(t *testing.T) {
	cut := cutHA1(takeBack(offloadBasis(), 2, 100, "ops-5", 22), "ops-7", 24)
	for _, c := range []struct {
		name            string
		attribution     AttributionInput
		shares          []int64
		loss, exception int64
	}{
		{"HA1's own re-routing loss", attribution(1, "HA1", 200_000, 0, ""), []int64{400_000, 400_000}, 200_000, 0},
		{"the consolidation's exception cost, our operations responsible", attribution(1, "HA1", 0, 200_000, PartyOwnOperations), []int64{400_000, 400_000}, 0, 200_000},
		{"the cargo that remains", attribution(1, "HA1", 0, 0, ""), []int64{500_000, 500_000}, 0, 0},
	} {
		p := offloadPool(t, offloadBasis())
		for _, who := range []string{"ops-5", "ops-7"} {
			if err := stateOn(p, cut, RuleSettings{}, who, 25, c.attribution); !errors.Is(err, ErrAttributionConfirmer) {
				t.Errorf("%s: confirmed by %s: %v", c.name, who, err)
			}
		}
		if err := stateOn(p, cut, RuleSettings{}, "fin-2", 25, c.attribution); err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		got, attributions, conserved := lineNow(t, p)
		if !slices.Equal(got, c.shares) || len(attributions) != 1 || attributions[0].Loss != c.loss || attributions[0].Exception != c.exception || !conserved {
			t.Errorf("%s: shares %v, attributions %+v", c.name, got, attributions)
		}
		if pending := pendingAmounts(p, cut); len(pending) != 0 {
			t.Errorf("%s: still pending: %v", c.name, pending)
		}
	}
}

// The airline corrects its charge to the weight flown: a fall that covers the part leaves nothing to attribute, and the
// line is divided over the cargo as it is (8,000.00: 4,000.00 and 4,000.00, the owner's figures); a smaller fall leaves
// the rest of the part pending (9,000.00: 1,000.00; as HA1's loss, HA2 still bears 4,000.00) (the review's M1).
func TestTheAirlinesCorrectionComesOffThePart(t *testing.T) {
	cut := cutHA1(takeBack(offloadBasis(), 2, 100, "ops-5", 22), "ops-7", 24)
	corrected := func(minor int64) *ConsolCostPool {
		p := offloadPool(t, offloadBasis())
		if err := p.ReviseCost(1, 1, SideInput{PartyID: "CARRIER-1", PartyRevision: 3, Amount: cny(minor)}, "the airline's charges correction to the weight flown",
			policy(t), "fin-1", hour(23)); err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := corrected(800_000)
	if got := pendingAmounts(p, cut); len(got) != 0 {
		t.Fatalf("pending after the airline's correction to 8,000.00: %v", got)
	}
	if err := stateOn(p, cut, RuleSettings{}, "fin-1", 25); err != nil {
		t.Fatal(err)
	}
	if got, attributions, conserved := lineNow(t, p); !slices.Equal(got, []int64{400_000, 400_000}) || len(attributions) != 0 || !conserved {
		t.Fatalf("after the correction to 8,000.00: %v %+v", got, attributions)
	}
	q := corrected(900_000)
	if got := pendingAmounts(q, cut); !slices.Equal(got, []int64{100_000}) {
		t.Fatalf("pending after a correction to 9,000.00: %v", got)
	}
	if err := stateOn(q, cut, RuleSettings{}, "fin-1", 25); !errors.Is(err, ErrAttributionMissing) {
		t.Fatalf("the rest of the part needs its attribution: %v", err)
	}
	if err := stateOn(q, cut, RuleSettings{}, "fin-2", 25, attribution(1, "HA1", 100_000, 0, "")); err != nil {
		t.Fatal(err)
	}
	if got, _, conserved := lineNow(t, q); !slices.Equal(got, []int64{400_000, 400_000}) || !conserved {
		t.Fatalf("after a correction to 9,000.00 and HA1's loss of 1,000.00: %v", got)
	}
}

// Another carton of HA1 (50 kg) is taken back after the part was attributed as HA1's loss (HA1 4,000.00 and 2,000.00,
// HA2 4,000.00): its part, 4,000.00 × 50 / 200 = 1,000.00, is pending; the attribution in force is not carried over it,
// everyone who took pieces back or cut the house is barred, and a statement answers all that was taken back: the same
// loss again sends the new part to the cargo that remains, a loss of 3,000.00 keeps HA2 at 4,000.00 (the review's H2).
func TestASecondTakeBackIsAttributedAgain(t *testing.T) {
	first := cutHA1(takeBack(offloadBasis(), 2, 100, "ops-5", 22), "ops-7", 24)
	second := cutHA1(takeBack(first, 1, 50, "ops-8", 40), "ops-9", 41)
	attributed := func() *ConsolCostPool {
		p := offloadPool(t, offloadBasis())
		if err := stateOn(p, first, RuleSettings{}, "fin-2", 25, attribution(1, "HA1", 200_000, 0, "")); err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := attributed()
	if got := pendingAmounts(p, second); !slices.Equal(got, []int64{100_000}) {
		t.Fatalf("the second part: %v", got)
	}
	refused(t, "the attribution in force carried", stateOn(p, second, RuleSettings{}, "fin-1", 42), ErrAttributionMissing, "a further part of house HA1")
	for _, who := range []string{"ops-5", "ops-8", "ops-9"} {
		if err := stateOn(p, second, RuleSettings{}, who, 42, attribution(1, "HA1", 300_000, 0, "")); !errors.Is(err, ErrAttributionConfirmer) {
			t.Errorf("confirmed by %s: %v", who, err)
		}
	}
	if err := stateOn(p, second, RuleSettings{}, "fin-2", 42, attribution(1, "HA1", 200_000, 0, "")); err != nil {
		t.Fatal(err)
	}
	if got, attributions, conserved := lineNow(t, p); !slices.Equal(got, []int64{342_857, 457_143}) || len(attributions) != 1 || attributions[0].Carried || !conserved {
		t.Fatalf("the same loss stated again: %v %+v", got, attributions)
	}
	q := attributed()
	if err := stateOn(q, second, RuleSettings{}, "fin-2", 42, attribution(1, "HA1", 300_000, 0, "")); err != nil {
		t.Fatal(err)
	}
	if got, _, conserved := lineNow(t, q); !slices.Equal(got, []int64{300_000, 400_000}) || !conserved {
		t.Fatalf("a loss of 3,000.00: %v", got)
	}
	if got := pendingAmounts(q, second); len(got) != 0 {
		t.Fatalf("pending after the statement: %v", got)
	}
}

// A line apportioned on the planned figures (HA1 300 kg declared) holds the part for what was taken back, measured, to
// what the share was divided on: 2,000.00 whatever HA1 weighs when loaded (the review's H3).
func TestAPlannedShareIsPartedOnWhatWasTakenBack(t *testing.T) {
	planned := offloadBasis()
	planned.State = "OPEN"
	for i := range planned.Houses {
		planned.Houses[i].LoadedPacks, planned.Houses[i].LoadedGrossWeight, planned.Houses[i].LastLoadedAt = 0, kg(0), time.Time{}
	}
	for _, loaded := range []int64{310, 280, 410} {
		p := offloadPool(t, planned)
		if a, _ := latest(t, p, 1); a.Stage != BasisPlanned {
			t.Fatalf("stage %s", a.Stage)
		}
		b := offloadBasis()
		b.Houses[0].LoadedGrossWeight = kg(loaded)
		if got := pendingAmounts(p, takeBack(b, 2, 100, "ops-5", 22)); !slices.Equal(got, []int64{200_000}) {
			t.Errorf("HA1 loaded at %d kg: %v", loaded, got)
		}
	}
}

// F1's threshold reads the part, not the share: a part of 2,000.00 under a threshold of 3,000.00 is confirmed by whoever
// cut the house (the review's H4, too strict); HA1 cut from 300 kg to 30 kg holds a part of 5,400.00, attributed as its
// loss (its share 600.00), and its correction by whoever cut it is refused under a threshold of 1,000.00 (too lenient).
func TestTheThresholdReadsThePartTakenBack(t *testing.T) {
	cut := cutHA1(takeBack(offloadBasis(), 2, 100, "ops-5", 22), "ops-7", 24)
	if err := stateOn(offloadPool(t, offloadBasis()), cut, threshold(300_000), "ops-7", 25, attribution(1, "HA1", 200_000, 0, "")); err != nil {
		t.Fatalf("a part of 2,000.00 under a threshold of 3,000.00: %v", err)
	}
	deep := cutHA1(takeBack(offloadBasis(), 5, 270, "ops-5", 22), "ops-7", 24)
	p := offloadPool(t, offloadBasis())
	if err := stateOn(p, deep, threshold(100_000), "fin-2", 25, attribution(1, "HA1", 540_000, 0, "")); err != nil {
		t.Fatal(err)
	}
	if got, _, conserved := lineNow(t, p); !slices.Equal(got, []int64{60_000, 400_000}) || !conserved {
		t.Fatalf("HA1's loss of 5,400.00: %v", got)
	}
	correction := attribution(1, "HA1", 0, 540_000, PartyOwnOperations)
	correction.Reason = "our handling missed the cut-off"
	refused(t, "a correction by who cut it", stateOn(p, deep, threshold(100_000), "ops-7", 26, correction), ErrAttributionConfirmer,
		"ops-7 cut house HA1 to the pieces that flew", "CNY 5,400.00 is above the threshold")
	if err := stateOn(p, deep, threshold(100_000), "fin-2", 26, correction); err != nil {
		t.Fatal(err)
	}
}

// A preview made before pieces were taken back is not submitted after: what PHY reports taken back is in its
// fingerprint, though the take-back changes neither PHY's revision nor, here, a loaded measure (the review's L3).
func TestATakeBackMakesAPreviewStale(t *testing.T) {
	p := offloadPool(t, offloadBasis())
	in := ApportionInput{Jobs: offloadJobs()}
	if err := p.Preview(in, offloadBasis(), "ops-2", hour(20)); err != nil {
		t.Fatal(err)
	}
	back := offloadBasis()
	back.Houses[0].TakenBack = &TakenBackFacts{Packs: 2, GrossWeight: kg(100), TakenBy: []string{"ops-5"}, LastAt: hour(22)}
	if err := p.Submit(lastPreview(p), SubmitInput{Basis: back, Jobs: in.Jobs}, "fin-2", hour(23)); !errors.Is(err, ErrPreviewStale) {
		t.Fatalf("a preview before the take-back: %v", err)
	}
}

// stateWith previews line 1 again on b as asked (ops-2) and submits it as by.
func stateWith(p *ConsolCostPool, b CostBasis, in ApportionInput, by string, h int) error {
	in.Jobs = offloadJobs()
	if err := p.Preview(in, b, "ops-2", hour(h)); err != nil {
		return err
	}
	return p.Submit(lastPreview(p), SubmitInput{Basis: b, Jobs: in.Jobs, Settings: in.Settings}, by, hour(h))
}

// Under CHARGEABLE the part is what the house's chargeable weight fell by, not the pieces' own (the re-check's N1): HA1
// 300 kg in 1.2 m³ (chargeable 300 kg), HA2 200 kg in 0.6 m³ (200 kg), CNY 10,000.00: 6,000.00 / 4,000.00. Two bulky
// cartons of HA1, 50 kg in 1.0 m³ (their own chargeable weight 167 kg), are taken back: HA1 is 250 kg in 0.2 m³ (250
// kg), its part 6,000.00 × 50 / 300 = 1,000.00; as the consolidation's exception cost HA2 still bears 4,000.00.
func TestAChargeablePartIsWhatTheHousesChargeableWeightFellBy(t *testing.T) {
	b := offloadBasis()
	b.Houses[0].Volume, b.Houses[0].LoadedVolume = cmq(1_200_000), cmq(1_200_000)
	b.Houses[1].Volume, b.Houses[1].LoadedVolume = cmq(600_000), cmq(600_000)
	p := pool(t, b)
	recordCost(t, p, "AIR_FREIGHT", cny(1_000_000), MethodChargeable)
	if err := apportion(p, ApportionInput{Jobs: offloadJobs()}, b, "fin-1", hour(4)); err != nil {
		t.Fatal(err)
	}
	back := takeBack(b, 2, 50, "ops-5", 22)
	back.Houses[0].LoadedVolume, back.Houses[0].TakenBack.Volume = cmq(200_000), cmq(1_000_000)
	if got := pendingAmounts(p, back); !slices.Equal(got, []int64{100_000}) {
		t.Fatalf("the part: %v", got)
	}
	if err := stateOn(p, back, RuleSettings{}, "fin-2", 25, attribution(1, "HA1", 0, 100_000, PartyOwnOperations)); err != nil {
		t.Fatal(err)
	}
	if got, _, conserved := lineNow(t, p); !slices.Equal(got, []int64{500_000, 400_000}) || !conserved {
		t.Fatalf("as the consolidation's exception cost: %v", got)
	}
}

// F1 reads the part under the method of the share in force when the preview changes the method; a method changed at an
// apportionment that saw a take-back leaves the amount at risk unknown, which bars (the re-check's N2).
func TestTheThresholdReadsThePartUnderTheMethodInForce(t *testing.T) {
	back := takeBack(offloadBasis(), 2, 100, "ops-5", 22)
	p := offloadPool(t, offloadBasis())
	byPieces := func(rules RuleSettings, by string, h int, a AttributionInput) error {
		return stateWith(p, back, ApportionInput{Method: MethodPieces, Settings: rules, Attributions: []AttributionInput{a}}, by, h)
	}
	refused(t, "by pieces, its taker", byPieces(threshold(100_000), "ops-5", 23, attribution(1, "HA1", 200_000, 0, "")), ErrAttributionConfirmer,
		"CNY 2,000.00 is above the threshold")
	if err := byPieces(threshold(100_000), "fin-2", 23, attribution(1, "HA1", 200_000, 0, "")); err != nil {
		t.Fatal(err)
	}
	correction := attribution(1, "HA1", 0, 200_000, PartyOwnOperations)
	correction.Reason = "our handling missed the cut-off"
	if err := byPieces(threshold(1_000_000_000), "ops-5", 24, correction); !errors.Is(err, ErrAttributionConfirmer) {
		t.Fatalf("a correction after the method changed, by the taker: %v", err)
	}
}

// Under F3 ONLY_WHEN_AMOUNT_MOVES a statement over a further part that changes what was stated for the part before is a
// correction, with its reason; one that only adds to it is not (the re-check's N3).
func TestAStatementOverAFurtherPartThatChangesTheFirstIsACorrection(t *testing.T) {
	rules := RuleSettings{F3: F3OnlyWhenAmountMoves}
	first := cutHA1(takeBack(offloadBasis(), 2, 100, "ops-5", 22), "ops-7", 24)
	second := takeBack(first, 1, 50, "ops-8", 40)
	p := offloadPool(t, offloadBasis())
	if err := stateOn(p, first, rules, "fin-2", 25, attribution(1, "HA1", 200_000, 0, "")); err != nil {
		t.Fatal(err)
	}
	refused(t, "nothing, with no reason", stateOn(p, second, rules, "fin-2", 42, AttributionInput{LineNo: 1, ShipmentID: "HA1"}), ErrInvalid,
		"a correction states its reason")
	if err := stateOn(p, second, rules, "fin-2", 42, attribution(1, "HA1", 300_000, 0, "")); err != nil {
		t.Fatalf("a loss that only adds: %v", err)
	}
}

// Under F8 DEFAULT_TO_REMAINING a further part nobody states goes to the cargo that remains as a new default, which the
// bars apply to: whoever took its pieces back does not submit it (the re-check's N4).
func TestAFurtherPartByDefaultIsBarredToWhoTookItBack(t *testing.T) {
	rules := RuleSettings{F3: F3OnlyWhenAmountMoves, F8: F8DefaultToRemaining}
	first := takeBack(offloadBasis(), 2, 100, "ops-5", 22)
	second := takeBack(first, 1, 50, "ops-8", 40)
	p := offloadPool(t, offloadBasis())
	if err := stateOn(p, first, rules, "ops-5", 23); !errors.Is(err, ErrAttributionConfirmer) {
		t.Fatalf("the first part by default, by its taker: %v", err)
	}
	if err := stateOn(p, first, rules, "fin-2", 23); err != nil {
		t.Fatal(err)
	}
	if err := stateOn(p, second, rules, "ops-8", 41); !errors.Is(err, ErrAttributionConfirmer) {
		t.Fatalf("the further part by default, by its taker: %v", err)
	}
	if err := stateOn(p, second, rules, "fin-1", 41); err != nil {
		t.Fatal(err)
	}
	if _, attributions, conserved := lineNow(t, p); len(attributions) != 1 || !attributions[0].ByDefault || attributions[0].Carried || !conserved {
		t.Fatalf("the further part by default: %+v", attributions)
	}
}

// Only a fall of the line's cost after the take-back comes off the part: a revision for another reason before it does
// not (the re-check's N5).
func TestAFallBeforeTheTakeBackDoesNotComeOffThePart(t *testing.T) {
	p := offloadPool(t, offloadBasis())
	if err := p.ReviseCost(1, 1, SideInput{PartyID: "CARRIER-1", PartyRevision: 3, Amount: cny(750_000)}, "the agreed rate", policy(t), "fin-1", hour(10)); err != nil {
		t.Fatal(err)
	}
	if got := pendingAmounts(p, takeBack(offloadBasis(), 2, 100, "ops-5", 22)); !slices.Equal(got, []int64{200_000}) {
		t.Fatalf("after a revision before the take-back: %v", got)
	}
}

// The part is air's, as the owner decided: a sea pool's house reported with pieces taken back holds none, and its shares
// see nothing (the re-check's N6).
func TestASeaHouseHoldsNoPartForPiecesTakenBack(t *testing.T) {
	sea := offloadBasis()
	sea.Kind = "SEA_LCL_OWN"
	p := pool(t, sea)
	recordCost(t, p, "OCEAN_FREIGHT", cny(1_000_000), MethodChargeable)
	if err := apportion(p, ApportionInput{Jobs: offloadJobs()}, sea, "fin-1", hour(4)); err != nil {
		t.Fatal(err)
	}
	back := takeBack(sea, 2, 100, "ops-5", 22)
	if got := pendingAmounts(p, back); len(got) != 0 {
		t.Fatalf("a sea house: %v", got)
	}
	if err := stateOn(p, back, RuleSettings{}, "fin-1", 23); err != nil {
		t.Fatal(err)
	}
	if _, la := latest(t, p, 1); la.Shares[0].TakenBack != 0 || la.Shares[0].Unit != UnitMilliFreightTon {
		t.Fatalf("a sea share: %+v", la.Shares[0])
	}
}
