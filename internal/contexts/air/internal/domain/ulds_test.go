package domain

import (
	"errors"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// measured returns a plan on PHY's measures, cleared by screening, with the goods described.
func measured(shipment string, pieces, kg, dmq int64) Plan {
	p := plan(shipment, 1)
	p.Pieces, p.GrossWeight, p.Volume = pieces, kernel.Quantity{Unit: "KGM", Amount: kg}, kernel.Quantity{Unit: "DMQ", Amount: dmq}
	p.Parts[0].Packs, p.Parts[0].GrossWeight, p.Parts[0].GoodsDescription = pieces, p.GrossWeight, "PARTS"
	p.MeasuredBasis, p.EvidenceVersion, p.MeasuredPieces, p.MeasuredWeight, p.MeasuredVolume = BasisTendered, 1, pieces, p.GrossWeight, p.Volume
	p.Security, p.Screenings = SecurityCleared, []Screening{{LotID: "L-" + shipment, Outcome: "PASSED", Screener: "PVG X-ray", Method: "XRY",
		Reference: "R-" + shipment, ScreenedAt: t0}}
	return p
}

// pmc is PMC 12345 MU: tare 110 kg, nets 10 kg, weighed 1120 kg, so 1000 kg of cargo; 14 pieces of two houses.
func pmc(pieces, kg, dmq int64) HouseULD {
	return HouseULD{ExecutionID: "X-1", Number: "PMC12345MU", Type: "PMC", Owner: "MU", TareKg: 110, NetsKg: 10, GrossKg: 1120, CargoKg: 1000,
		ChargeableKg: 1200, WeightCovers: true, Pieces: 14, HousePieces: pieces, HouseWeight: kernel.Quantity{Unit: "KGM", Amount: kg},
		HouseVolume: kernel.Quantity{Unit: "DMQ", Amount: dmq}}
}

// V2.130 (验收标准 八.6, 八.6c 1): SH-1 (10 pieces) and SH-2 (4 of its 6) are on PMC12345MU; SH-2's other 2 and SH-3 are
// loose. The master's gross is the ULD's cargo plus the loose gross, the ULD listed apart with its tare and gross; its
// chargeable weight is the ULD's plus the loose cargo's under the rule. Pieces not in step, a weighing no longer covering
// the content, or houses telling the ULD apart, refuse Finalize.
func TestTheMasterWeighsItsULDsCargoOnly(t *testing.T) {
	m := opened(t)
	at := t0.Add(2 * time.Hour)
	h1, h2, h3 := measured("SH-1", 10, 700, 3000), measured("SH-2", 6, 450, 1800), measured("SH-3", 2, 50, 600)
	h1.ULDs, h2.ULDs = []HouseULD{pmc(10, 700, 3000)}, []HouseULD{pmc(4, 300, 1200)}
	over := measured("SH-9", 6, 450, 1800)
	over.ULDs = []HouseULD{pmc(4, 500, 1200)}
	if err := m.Associate(over, "SHA0000009", "ops-1", at); !errors.Is(err, ErrInvalidChange) {
		t.Fatalf("more weight on the ULD than the house's: %v", err)
	}
	planned := plan("SH-8", 1)
	planned.ULDs = []HouseULD{pmc(4, 200, 0)}
	if err := m.Associate(planned, "SHA0000008", "ops-1", at); !errors.Is(err, ErrInvalidChange) {
		t.Fatalf("ULDs on planned quantities: %v", err)
	}
	for i, p := range []Plan{h1, h2, h3} {
		if err := m.Associate(p, []string{"SHA0000001", "SHA0000002", "SHA0000003"}[i], "ops-1", at); err != nil {
			t.Fatal(err)
		}
	}
	w, err := m.Weights(RuleS1)
	// loose: SH-2's 150 kg and 0.6 m3, SH-3's 50 kg and 0.6 m3: 200 kg, 1.2 m3, chargeable 200 kg volumetric
	if err != nil || w.Pieces != 18 || w.Grams != 1_200_000 || w.Chargeable != 1_400_000 || len(w.ULDs) != 1 || w.ULDs[0].HousePieces != 14 ||
		strings.Join(w.ULDs[0].Houses, ",") != "SHA0000001,SHA0000002" {
		t.Fatalf("the master's weights: %v %+v", err, w)
	}
	plans := []Plan{h1, h2, h3}
	if err := m.Finalize(plans, "ops-1", at); err != nil {
		t.Fatal(err)
	}
	f := m.state.DocFacts[0].Facts
	if f.GrossWeightGrams != 1_200_000 || len(f.ULDs) != 1 || f.ULDs[0].TareGrams != 110_000 || f.ULDs[0].GrossGrams != 1_120_000 ||
		f.ULDs[0].Pieces != 14 {
		t.Fatalf("the master lists the ULD apart: %+v", f)
	}
	if _, err := RestoreMovement(m.State()); err != nil {
		t.Fatalf("restored: %v", err)
	}

	for name, c := range map[string]func(u *HouseULD){ // each refused for its own reason
		"the ULD's pieces not the houses'": func(u *HouseULD) { u.Pieces = 15 },
		"the weighing no longer covering":  func(u *HouseULD) { u.WeightCovers = false },
		"the houses telling the ULD apart": func(u *HouseULD) { u.GrossKg = 1130 },
	} {
		m := opened(t)
		u := pmc(4, 300, 1200)
		c(&u)
		if name != "the houses telling the ULD apart" {
			v := pmc(10, 700, 3000)
			c(&v)
			h1.ULDs = []HouseULD{v}
		} else {
			h1.ULDs = []HouseULD{pmc(10, 700, 3000)}
		}
		h2.ULDs = []HouseULD{u}
		for i, p := range []Plan{h1, h2} {
			if err := m.Associate(p, []string{"SHA0000001", "SHA0000002"}[i], "ops-1", at); err != nil {
				t.Fatal(err)
			}
		}
		want := map[string]string{"the ULD's pieces not the houses'": "holds 15 pieces", "the weighing no longer covering": "re-weighs",
			"the houses telling the ULD apart": "reported apart"}[name]
		if err := m.Finalize([]Plan{h1, h2}, "ops-1", at); !errors.Is(err, ErrNotFinalizable) || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: %v", name, err)
		}
	}

	// no ULD: the bytes of a master as before V2.130
	m = opened(t)
	if err := m.Associate(h3, "SHA0000003", "ops-1", at); err != nil {
		t.Fatal(err)
	}
	if err := m.Finalize([]Plan{h3}, "ops-1", at); err != nil || strings.Contains(string(m.state.DocFacts[0].Content), "ulds") {
		t.Fatalf("a master with no ULD: %v %s", err, m.state.DocFacts[0].Content)
	}
}

// V2.130 with V2.129: the cargo of each routing is on the master's basis (ULD cargo and loose gross), so the routings
// add up to the master's gross; a ULD carrying houses on two routings is refused (a ULD flies on one flight).
func TestTheRoutingsAddUpToTheMastersCargo(t *testing.T) {
	m := opened(t)
	etd := t0.Add(72 * time.Hour)
	bk2 := booking(1, etd)
	bk2.BookingID = "BK-2"
	bk2.Lines = append(bk2.Lines, BookingLine{No: 2, Segments: []Segment{{Flight: "MU5041", From: pvg, To: jfk, ETD: etd.Add(24 * time.Hour)}}})
	if err := m.LinkBooking(bk2, "ops-1", t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	at := t0.Add(2 * time.Hour)
	// SH-1 on the PMC (1000 kg of cargo weighed, its measured gross 700 kg) on MU587; SH-3 loose on MU5041
	h1, h3 := measured("SH-1", 14, 700, 3000), measured("SH-3", 2, 50, 600)
	h1.ULDs = []HouseULD{pmc(14, 700, 3000)}
	h3.BookingID, h3.CapacityVersion, h3.Line = "BK-2", 1, 2
	for i, p := range []Plan{h1, h3} {
		if err := m.Associate(p, []string{"SHA0000001", "SHA0000003"}[i], "ops-1", at); err != nil {
			t.Fatal(err)
		}
	}
	f := m.docFacts(1, RuleS1)
	var sum int64
	for _, p := range f.FlightParts {
		sum += p.GrossWeightGrams
	}
	if len(f.FlightParts) != 2 || f.GrossWeightGrams != 1_050_000 || sum != f.GrossWeightGrams || f.FlightParts[0].GrossWeightGrams != 1_000_000 {
		t.Fatalf("the routings on the master's basis: %d %+v", f.GrossWeightGrams, f.FlightParts)
	}

	// a second house on the same PMC but on MU5041
	m = opened(t)
	if err := m.LinkBooking(bk2, "ops-1", t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	a, b := measured("SH-1", 10, 700, 3000), measured("SH-2", 4, 300, 1200)
	a.ULDs, b.ULDs = []HouseULD{pmc(10, 700, 3000)}, []HouseULD{pmc(4, 300, 1200)}
	b.BookingID, b.CapacityVersion, b.Line = "BK-2", 1, 2
	for i, p := range []Plan{a, b} {
		if err := m.Associate(p, []string{"SHA0000001", "SHA0000002"}[i], "ops-1", at); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Finalize([]Plan{a, b}, "ops-1", at); !errors.Is(err, ErrNotFinalizable) || !strings.Contains(err.Error(), "other flights") {
		t.Fatalf("one ULD on two routings: %v", err)
	}
}

// V2.130 (八.6e 1): the master is finalized on PHY's current, settled ULD facts only: FUL's evidence behind PHY's, or a
// house's pieces on a ULD being built or reopened, refuse it (never loose); a house wholly on a ULD needs no volume of
// its own (the review's L3).
func TestTheMasterWaitsForPHYsCurrentULDs(t *testing.T) {
	at := t0.Add(2 * time.Hour)
	h1 := measured("SH-1", 14, 700, 3000)
	h1.ULDs = []HouseULD{pmc(14, 700, 3000)}
	for name, c := range map[string]struct {
		change func(p *Plan)
		want   string
	}{
		"FUL's evidence behind PHY's": {func(p *Plan) { p.EvidenceDue = true }, "EVIDENCE_NOT_IN_STEP"},
		"pieces on a ULD being built": {func(p *Plan) { p.ULDs[0].HousePieces, p.ULDs[0].Pieces, p.OpenULDPieces = 10, 10, 4 }, "being built"},
	} {
		m := opened(t)
		p := h1
		p.ULDs = []HouseULD{pmc(14, 700, 3000)}
		c.change(&p)
		if err := m.Associate(p, "SHA0000001", "ops-1", at); err != nil {
			t.Fatal(err)
		}
		if err := m.Finalize([]Plan{p}, "ops-1", at); !errors.Is(err, ErrNotFinalizable) || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	m := opened(t)
	whole := measured("SH-1", 14, 700, 0)
	whole.Volume, whole.MeasuredVolume = kernel.Quantity{}, kernel.Quantity{}
	whole.ULDs = []HouseULD{pmc(14, 700, 0)}
	if err := m.Associate(whole, "SHA0000001", "ops-1", at); err != nil {
		t.Fatal(err)
	}
	if err := m.Finalize([]Plan{whole}, "ops-1", at); err != nil {
		t.Fatalf("a house wholly on a ULD with no volume of its own: %v", err)
	}
	if f := m.state.DocFacts[0].Facts; f.GrossWeightGrams != 1_000_000 || f.ChargeableGrams != 1_200_000 {
		t.Fatalf("its master: %+v", f)
	}
}
