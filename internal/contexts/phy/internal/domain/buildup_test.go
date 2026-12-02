package domain

import (
	"errors"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// builtUp returns a CLOSED air consolidation with SH-1 attached (6 cartons, 300 kg) and the plan's PMC (unit 1), the
// house's live entry, its lot received at the warehouse, weighed at 300 kg and screened, and a loading build-up of the
// PMC with the 6 cartons on it.
func builtUp(t *testing.T, plan ULDPlan) (*Consolidation, *LoadExecution) {
	t.Helper()
	c := airConsol(t, "C-A")
	m, _ := NewMembership("T", "SH-1")
	if _, err := c.PlanULD(plan, "ops", t0.Add(30*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(m.Attach(c, intent("SH-1", 1), "ops", t0.Add(time.Hour)),
		c.Close([]CargoScope{intent("SH-1", 1).Scope}, t0.Add(time.Hour), "", "ops", t0.Add(2*time.Hour))); err != nil {
		t.Fatal(err)
	}
	lot, err := ReceiveCargo("T", "L-1", warehouse, intent("SH-1", 1), cartons(6, ConditionGood, t0.Add(time.Hour)), "ops", t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	at := t0.Add(2 * time.Hour)
	if err = errors.Join(lot.Measure(scale(300, at), "ops", at), lot.Complete(intent("SH-1", 1), "ops", at),
		lot.Screen(Screening{Outcome: ScreeningPassed, Screener: "PVG security", Method: "XRAY", Reference: "SC-1", Evidence: ev("SC-1", at)}, "ops", at)); err != nil {
		t.Fatal(err)
	}
	x, err := OpenBuildUp("T", "X-B", c, 1, warehouse, false, time.Time{}, "ops", t0.Add(3*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	live, _ := m.Live()
	if err = errors.Join(x.Start("ops", t0.Add(3*time.Hour)),
		x.Load(LoadLine{Packs: 6, Evidence: ev("BUILD-1", t0.Add(3*time.Hour))}, c, lot, live, LotLoad{}, 0, "ops", t0.Add(3*time.Hour))); err != nil {
		t.Fatal(err)
	}
	return c, x
}

// pmcRated is a PMC planned on the main deck with the airline's verified maximum gross of 6,804 kg, the booking's per-ULD
// limits of 6,800 kg gross and 6,680 kg cargo, and the reference data's tare allowance of 100 kg (verified).
func pmcRated() ULDPlan {
	return ULDPlan{Type: "PMC", Deck: DeckMain, Edition: "EQUIPMENT-2026-12-S2", BookingID: "BK-1", CapacityVersion: 1, CapacityLine: 1,
		AirlinePartyID: "airline-mu", AirlineVersion: 1, Figures: []ULDFigure{
			{Source: ULDSourceReference, Figure: "MAX_GROSS_KG", Scope: "MAIN_DECK", Value: 6804, Reference: "CV"},
			{Source: ULDSourceReference, Figure: "TARE_ALLOWANCE_KG", Scope: "ANY", Value: 100, Reference: "IATA", Verified: true},
			{Source: ULDSourceAirline, Figure: "MAX_GROSS_KG", Scope: "MAIN_DECK", Value: 6804, Reference: "v1", Verified: true},
			{Source: ULDSourceBooking, Figure: "MAX_GROSS_KG", Scope: "MAIN_DECK", Value: 6800, Reference: "v1/line1", Verified: true, Basis: "主舱板位"},
			{Source: ULDSourceBooking, Figure: FigureMaxCargoKg, Scope: "MAIN_DECK", Value: 6680, Reference: "v1/line1", Verified: true}}}
}

var (
	at4     = t0.Add(4 * time.Hour)
	pmcULD  = BuildUpULD{Number: "PMC12345MU", Owner: ULDOwnerAirline, TareKg: 110, NetsKg: 15}
	p3Floor = WeighingTolerance{BasisPoints: 200, FloorKg: 5, Version: 1}
	whole   = map[CargoLotID]BuildUpLot{"L-1": {Received: 6, Cleared: true}} // L-1's 6 cartons, all on the ULD, screened
	tagIn   = CompletionInput{ContourPassed: true, Contour: "Q7", TagDestination: "JFK", Tag: ev("TAG-1", t0.Add(4*time.Hour))}
)

func TestOpenBuildUpRules(t *testing.T) {
	c, x := builtUp(t, pmcRated())
	if x.State().Kind != ExecutionBuildUp || x.State().LoadUnitNo != 1 || x.Tendered() != 6 {
		t.Fatalf("the build-up: %+v", x.State())
	}
	if _, err := OpenBuildUp("T", "X-2", c, 1, warehouse, true, time.Time{}, "ops", at4); !errors.Is(err, ErrLoadUnitInUse) {
		t.Errorf("a second build-up of the ULD: %v", err)
	}
	if _, err := OpenBuildUp("T", "X-2", c, 2, warehouse, false, time.Time{}, "ops", at4); !errors.Is(err, ErrInvalidLoadUnit) {
		t.Errorf("no such ULD: %v", err)
	}
	sea := seaConsol(t, "C-S", KindSeaLCLOwn)
	if _, err := OpenBuildUp("T", "X-2", sea, 1, cfs, false, time.Time{}, "ops", at4); !errors.Is(err, ErrKindNotBuiltUp) {
		t.Errorf("a sea consolidation: %v", err)
	}
	open := airConsol(t, "C-O")
	if _, err := open.PlanULD(pmcRated(), "ops", t0.Add(30*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenBuildUp("T", "X-2", open, 1, warehouse, false, time.Time{}, "ops", at4); !errors.Is(err, ErrNotFrozen) {
		t.Errorf("an open consolidation: %v", err)
	}
	if err := x.Close(ev("R", at4), "ops", at4); !errors.Is(err, ErrInvalidExecution) {
		t.Errorf("a build-up closed as a tender: %v", err)
	}
	if r, err := RestoreLoadExecution(x.State()); err != nil || r.State().Kind != ExecutionBuildUp {
		t.Fatalf("restore: %v", err)
	}
}

func TestBuildUpRecordsAndWeighing(t *testing.T) {
	c, x := builtUp(t, pmcRated())
	if _, err := x.WeighBuildUp(425, "SCALE-1", ev("T-1", at4), p3Floor, whole, "ops", at4); !errors.Is(err, ErrInvalidBuildUp) {
		t.Fatalf("weighed before the ULD is recorded: %v", err)
	}
	for name, u := range map[string]BuildUpULD{
		"another type's number":      {Number: "AKE12345MU", Owner: ULDOwnerAirline, TareKg: 110},
		"a number without its owner": {Number: "PMC12345", Owner: ULDOwnerAirline, TareKg: 110},
		"no owner":                   {Number: "PMC12345MU", TareKg: 110},
		"no tare":                    {Number: "PMC12345MU", Owner: ULDOwnerAirline},
		"a marked gross below tare":  {Number: "PMC12345MU", Owner: ULDOwnerAirline, TareKg: 110, MarkedMaxGrossKg: 100},
		"nets above 2,000 kg":        {Number: "PMC12345MU", Owner: ULDOwnerAirline, TareKg: 110, NetsKg: 2001},
	} {
		if _, err := x.RecordBuildUp(c, u, "ops", at4); !errors.Is(err, ErrInvalidBuildUp) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := x.RecordBuildUp(c, pmcULD, "ops", at4); err != nil {
		t.Fatal(err)
	}
	// expected: 300 kg of cargo + 110 kg tare + 15 kg nets = 425 kg; tolerance max(2% = 8.5 kg, 5 kg) = 8.5 kg
	for _, tc := range []struct {
		gross    int64
		variance bool
	}{{425, false}, {433, false}, {434, true}, {416, true}, {417, false}} {
		no, err := x.WeighBuildUp(tc.gross, "SCALE-1", ev("T", at4), p3Floor, whole, "ops", at4)
		if err != nil {
			t.Fatal(err)
		}
		w := x.State().BuildUp.Weighings[no-1]
		if w.ExpectedKg != 425 || w.ToleranceKg != 8 || w.Variance != tc.variance || w.Estimated {
			t.Errorf("%d kg: %+v", tc.gross, w)
		}
	}
	// a lot split over ULDs: its weight here is estimated
	if no, _ := x.WeighBuildUp(425, "SCALE-1", ev("T", at4), p3Floor, map[CargoLotID]BuildUpLot{"L-1": {Received: 10, Cleared: true}}, "ops", at4); !x.State().BuildUp.Weighings[no-1].Estimated {
		t.Fatalf("a split lot's weight is estimated: %+v", x.State().BuildUp.Weighings[no-1])
	}
	// the floor when 2% is less
	if _, err := x.WeighBuildUp(434, "SCALE-1", ev("T", at4), WeighingTolerance{BasisPoints: 0, FloorKg: 10}, whole, "ops", at4); err != nil {
		t.Fatal(err)
	}
	if w, _ := x.State().BuildUp.Weighing(); w.Variance {
		t.Fatalf("9 kg within a floor of 10 kg: %+v", w)
	}
	// tare including the nets: no nets apart (refused), expected 410 kg; straps and dunnage of 5 kg: 415 kg
	u := pmcULD
	u.TareIncludesNets = true
	if _, err := x.RecordBuildUp(c, u, "ops", at4); !errors.Is(err, ErrInvalidBuildUp) {
		t.Fatalf("nets apart from a tare that includes them: %v", err)
	}
	u.NetsKg = 0
	if _, err := x.RecordBuildUp(c, u, "ops", at4); err != nil {
		t.Fatal(err)
	}
	if no, _ := x.WeighBuildUp(410, "SCALE-1", ev("T", at4), p3Floor, whole, "ops", at4); x.State().BuildUp.Weighings[no-1].ExpectedKg != 410 {
		t.Fatalf("the nets in the tare are counted once: %+v", x.State().BuildUp.Weighings[no-1])
	}
	// accepting: only the latest, only a discrepancy, with a reason
	no, _ := x.WeighBuildUp(500, "SCALE-1", ev("T", at4), p3Floor, whole, "ops", at4)
	if err := x.AcceptBuildUpWeighing(no-1, "fine", "sup", at4); !errors.Is(err, ErrInvalidBuildUp) {
		t.Errorf("an earlier weighing accepted: %v", err)
	}
	if err := x.AcceptBuildUpWeighing(no, "", "sup", at4); !errors.Is(err, ErrInvalidBuildUp) {
		t.Errorf("an acceptance without a reason: %v", err)
	}
	if err := x.AcceptBuildUpWeighing(no, "the shipper's pallets are heavier than declared", "sup", at4); err != nil {
		t.Fatal(err)
	}
	if w, _ := x.State().BuildUp.Weighing(); w.Open() || w.AcceptedBy != "sup" {
		t.Fatalf("accepted: %+v", w)
	}
	if _, err := x.RecordServiceabilityCheck(false, "", ev("SVC", at4), "ops", at4); !errors.Is(err, ErrInvalidBuildUp) {
		t.Errorf("a failed check that says nothing: %v", err)
	}
	if r, err := RestoreLoadExecution(x.State()); err != nil || len(r.State().BuildUp.Weighings) != len(x.State().BuildUp.Weighings) {
		t.Fatalf("restore: %v", err)
	}
	ch := x.Added()
	if len(ch.BuildUpULDs) != 2 || len(ch.Weighings) != 9 || ch.Completion != nil {
		t.Fatalf("what was added: %d ULDs, %d weighings", len(ch.BuildUpULDs), len(ch.Weighings))
	}
}

// complete records the ULD, a passed check and a weighing of gross, and completes with the booking use given.
func complete(t *testing.T, plan ULDPlan, u BuildUpULD, gross int64, booking BookingUse, in CompletionInput) (*LoadExecution, error) {
	t.Helper()
	c, x := builtUp(t, plan)
	if _, err := x.RecordBuildUp(c, u, "ops", at4); err != nil {
		t.Fatal(err)
	}
	if _, err := x.RecordServiceabilityCheck(true, "", ev("SVC", at4), "ops", at4); err != nil {
		t.Fatal(err)
	}
	if _, err := x.WeighBuildUp(gross, "SCALE-1", ev("T", at4), WeighingTolerance{BasisPoints: 10_000}, whole, "ops", at4); err != nil {
		t.Fatal(err)
	}
	return x, x.CompleteBuildUp(mustConsol(t, x, plan), in, booking, whole, "ops", at4)
}

// mustConsol is the build-up's consolidation as builtUp made it (the plan's ULD is all it needs).
func mustConsol(t *testing.T, x *LoadExecution, plan ULDPlan) *Consolidation {
	t.Helper()
	c := airConsol(t, "C-A")
	m, _ := NewMembership("T", "SH-1")
	if _, err := c.PlanULD(plan, "ops", t0.Add(30*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(m.Attach(c, intent("SH-1", 1), "ops", t0.Add(time.Hour)),
		c.Close([]CargoScope{intent("SH-1", 1).Scope}, t0.Add(time.Hour), "", "ops", t0.Add(2*time.Hour))); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCompleteBuildUp(t *testing.T) {
	booked := BookingUse{InForce: true, Allowance: []kernel.Quantity{kg(6000)}, OthersCargoKg: 5000}
	x, err := complete(t, pmcRated(), pmcULD, 425, booked, tagIn)
	if err != nil {
		t.Fatalf("a complete PMC: %v", err)
	}
	done := x.State().BuildUp.Completion
	// cargo 425 - 110 - 15 = 300; the airline's ULD deducts its whole tare; the lowest total-gross limit is the booking's 6,800
	if x.Current() != ExecutionClosed || done.CargoKg != 300 || done.ChargeableKg != 300 || done.DeductedTareKg != 110 || done.AllowanceUnverified ||
		done.LimitKg != 6800 || done.LimitSource != ULDSourceBooking || x.State().CloseEvidence.Source != EvidenceULDTag ||
		x.State().CloseEvidence.Reference != "PMC12345MU" || x.BuildUpCargoKg() != 300 {
		t.Fatalf("the completion: %+v %+v", done, x.State().CloseEvidence)
	}
	if err = x.Unload(1, 1, ReversalMisloaded, ev("U", at4), nil, "ops", at4); !errors.Is(err, ErrNotLoading) {
		t.Fatalf("a completed ULD unloaded: %v", err)
	}
	// straps and dunnage count as cargo, the nets do not: 300 + 110 + 10 + 5 = 425 expected, cargo 425 - 110 - 10 = 305
	strapped := pmcULD
	strapped.NetsKg, strapped.StrapsKg = 10, 5
	if x, err = complete(t, pmcRated(), strapped, 425, booked, tagIn); err != nil {
		t.Fatal(err)
	}
	if c := x.State().BuildUp.Completion; c.CargoKg != 305 || c.ChargeableKg != 305 {
		t.Fatalf("straps and dunnage: %+v", c)
	}
	// a forwarder's ULD deducts at most the tare allowance: 110 kg of tare, 100 kg deducted
	own := pmcULD
	own.Owner = ULDOwnerForwarder
	if x, err = complete(t, pmcRated(), own, 425, booked, tagIn); err != nil {
		t.Fatal(err)
	}
	if c := x.State().BuildUp.Completion; c.DeductedTareKg != 100 || c.ChargeableKg != 310 || c.CargoKg != 300 || c.AllowanceUnverified {
		t.Fatalf("a forwarder's ULD with an allowance: %+v", c)
	}
	// without an allowance in the reference data: the actual tare, marked unverified
	noAllowance := pmcRated()
	noAllowance.Figures = append(noAllowance.Figures[:1], noAllowance.Figures[2:]...)
	if x, err = complete(t, noAllowance, own, 425, booked, tagIn); err != nil {
		t.Fatal(err)
	}
	if c := x.State().BuildUp.Completion; c.DeductedTareKg != 110 || !c.AllowanceUnverified {
		t.Fatalf("a forwarder's ULD without an allowance: %+v", c)
	}
}

func TestABuildUpStaysADraftWithItsReasons(t *testing.T) {
	booked := BookingUse{InForce: true, Allowance: []kernel.Quantity{kg(6000)}}
	unrated := pmcRated()
	unrated.Figures = []ULDFigure{unrated.Figures[0]} // the reference's unverified 6,804 kg alone
	marked := pmcULD
	marked.MarkedMaxGrossKg = 420
	for name, tc := range map[string]struct {
		plan    ULDPlan
		u       BuildUpULD
		gross   int64
		booking BookingUse
		in      CompletionInput
		says    string
	}{
		"above the lowest gross limit, the marked one": {pmcRated(), marked, 425, booked, tagIn, "MARKED limit of 420 kg"},
		"no rated maximum gross":                       {unrated, pmcULD, 425, booked, tagIn, "no rated maximum gross"},
		"the booking not in force":                     {pmcRated(), pmcULD, 425, BookingUse{}, tagIn, "booking BK-1, which the ULD was planned against, is not in force"},
		"the contour check failed":                     {pmcRated(), pmcULD, 425, booked, CompletionInput{TagDestination: "JFK", Tag: tagIn.Tag}, "contour check failed"},
		"the booking's allowance exceeded":             {pmcRated(), pmcULD, 425, BookingUse{InForce: true, Allowance: []kernel.Quantity{kg(4000), kg(2000)}, OthersCargoKg: 5600, LooseKg: 200}, tagIn, "cargo allowance of 6000 kg"},
		"above the booking's cargo limit per ULD": {func() ULDPlan {
			p := pmcRated()
			p.Figures[4].Value = 250
			return p
		}(), pmcULD, 425, booked, tagIn, "booking's limit of 250 kg per ULD"},
	} {
		x, err := complete(t, tc.plan, tc.u, tc.gross, tc.booking, tc.in)
		if !errors.Is(err, ErrBuildUpIncomplete) || !strings.Contains(err.Error(), tc.says) || x.Current() == ExecutionClosed {
			t.Errorf("%s: %v", name, err)
		}
	}
	// a fresh build-up: every missing step named at once
	c, x := builtUp(t, pmcRated())
	err := x.CompleteBuildUp(c, tagIn, booked, whole, "ops", at4)
	for _, says := range []string{"ULD is not recorded", "serviceability check is not made", "not weighed"} {
		if !errors.Is(err, ErrBuildUpIncomplete) || !strings.Contains(err.Error(), says) {
			t.Errorf("%q in %v", says, err)
		}
	}
	// a weighing beyond the tolerance, not accepted; then a failed check
	if _, err = x.RecordBuildUp(c, pmcULD, "ops", at4); err != nil {
		t.Fatal(err)
	}
	if _, err = x.WeighBuildUp(500, "SCALE-1", ev("T", at4), p3Floor, whole, "ops", at4); err != nil {
		t.Fatal(err)
	}
	if _, err = x.RecordServiceabilityCheck(false, "a torn net", ev("SVC", at4), "ops", at4); err != nil {
		t.Fatal(err)
	}
	err = x.CompleteBuildUp(c, tagIn, booked, whole, "ops", at4)
	for _, says := range []string{"500 kg against 425 kg expected", "serviceability check failed: a torn net"} {
		if !errors.Is(err, ErrBuildUpIncomplete) || !strings.Contains(err.Error(), says) {
			t.Errorf("%q in %v", says, err)
		}
	}
	if err = x.CompleteBuildUp(c, tagIn, booked, map[CargoLotID]BuildUpLot{"L-1": {Received: 6}}, "ops", at4); !errors.Is(err, ErrBuildUpIncomplete) ||
		!strings.Contains(err.Error(), "lot L-1 is not cleared by screening") {
		t.Errorf("a lot not cleared: %v", err)
	}
	// a ULD recorded again after the weighing: the weighing is stale
	if _, err = x.RecordBuildUp(c, pmcULD, "ops", at4); err != nil {
		t.Fatal(err)
	}
	if err = x.CompleteBuildUp(c, tagIn, booked, whole, "ops", at4); !errors.Is(err, ErrBuildUpIncomplete) || !strings.Contains(err.Error(), "weigh it again") {
		t.Errorf("a stale weighing: %v", err)
	}
	if err = x.CompleteBuildUp(c, CompletionInput{ContourPassed: true, TagDestination: "jfk", Tag: tagIn.Tag}, booked, whole, "ops", at4); !errors.Is(err, ErrInvalidBuildUp) {
		t.Errorf("a destination out of form: %v", err)
	}
}

func TestLooseCargoIsWhatNoULDHolds(t *testing.T) {
	_, x := builtUp(t, pmcRated())
	houses := []CargoScope{{Packs: 6, GrossWeight: kg(300)}, {Packs: 4, GrossWeight: kg(200)}}
	if loose, ok := LooseKg(houses, []*LoadExecution{x}); !ok || loose != 200 {
		t.Fatalf("loose: %d %v", loose, ok)
	}
	if err := x.Cancel("not that one", "ops", at4); !errors.Is(err, ErrInvalidExecution) {
		t.Fatalf("a build-up with packs given up: %v", err)
	}
}
