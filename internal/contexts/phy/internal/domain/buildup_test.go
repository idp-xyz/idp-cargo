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
	c, x, _ := builtUpLot(t, plan)
	return c, x
}

// builtUpLot is builtUp with the lot.
func builtUpLot(t *testing.T, plan ULDPlan) (*Consolidation, *LoadExecution, *CargoLot) {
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
	return c, x, lot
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
	if len(ch.BuildUpULDs) != 2 || len(ch.Weighings) != 9 || len(ch.Completions) != 0 {
		t.Fatalf("what was added: %d ULDs, %d weighings", len(ch.BuildUpULDs), len(ch.Weighings))
	}
}

// complete records the ULD, a passed check and a weighing of gross, and completes with the booking use given.
func complete(t *testing.T, plan ULDPlan, u BuildUpULD, gross int64, in CompletionInput) (*LoadExecution, error) {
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
	return x, x.CompleteBuildUp(mustConsol(t, x, plan), in, whole, "ops", at4)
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
	x, err := complete(t, pmcRated(), pmcULD, 425, tagIn)
	if err != nil {
		t.Fatalf("a complete PMC: %v", err)
	}
	done := completedOf(x)
	// cargo 425 - 110 - 15 = 300; the airline's ULD deducts its whole tare; the lowest total-gross limit is the booking's 6,800
	if x.Current() != ExecutionClosed || done.CargoKg != 300 || done.ChargeableKg != 300 || done.DeductedTareKg != 110 || done.AllowanceUnverified ||
		done.LimitKg != 6800 || done.LimitSource != ULDSourceBooking || x.State().CloseEvidence.Source != EvidenceULDTag ||
		x.State().CloseEvidence.Reference != "PMC12345MU" {
		t.Fatalf("the completion: %+v %+v", done, x.State().CloseEvidence)
	}
	if err = x.Unload(1, 1, ReversalMisloaded, ev("U", at4), nil, "ops", at4); !errors.Is(err, ErrNotLoading) {
		t.Fatalf("a completed ULD unloaded: %v", err)
	}
	// straps and dunnage count as cargo, the nets do not: 300 + 110 + 10 + 5 = 425 expected, cargo 425 - 110 - 10 = 305
	strapped := pmcULD
	strapped.NetsKg, strapped.StrapsKg = 10, 5
	if x, err = complete(t, pmcRated(), strapped, 425, tagIn); err != nil {
		t.Fatal(err)
	}
	if c := completedOf(x); c.CargoKg != 305 || c.ChargeableKg != 305 {
		t.Fatalf("straps and dunnage: %+v", c)
	}
	// a forwarder's ULD deducts at most the tare allowance: 110 kg of tare, 100 kg deducted
	own := pmcULD
	own.Owner = ULDOwnerForwarder
	if x, err = complete(t, pmcRated(), own, 425, tagIn); err != nil {
		t.Fatal(err)
	}
	if c := completedOf(x); c.DeductedTareKg != 100 || c.ChargeableKg != 310 || c.CargoKg != 300 || c.AllowanceUnverified {
		t.Fatalf("a forwarder's ULD with an allowance: %+v", c)
	}
	// without an allowance in the reference data: the actual tare, marked unverified
	noAllowance := pmcRated()
	noAllowance.Figures = append(noAllowance.Figures[:1], noAllowance.Figures[2:]...)
	if x, err = complete(t, noAllowance, own, 425, tagIn); err != nil {
		t.Fatal(err)
	}
	if c := completedOf(x); c.DeductedTareKg != 110 || !c.AllowanceUnverified {
		t.Fatalf("a forwarder's ULD without an allowance: %+v", c)
	}
}

func TestABuildUpStaysADraftWithItsReasons(t *testing.T) {
	unrated := pmcRated()
	unrated.Figures = []ULDFigure{unrated.Figures[0]} // the reference's unverified 6,804 kg alone
	marked := pmcULD
	marked.MarkedMaxGrossKg = 420
	for name, tc := range map[string]struct {
		plan  ULDPlan
		u     BuildUpULD
		gross int64
		in    CompletionInput
		says  string
	}{
		"above the lowest gross limit, the marked one": {pmcRated(), marked, 425, tagIn, "MARKED limit of 420 kg"},
		"no rated maximum gross":                       {unrated, pmcULD, 425, tagIn, "no rated maximum gross"},
		"the contour check failed":                     {pmcRated(), pmcULD, 425, CompletionInput{TagDestination: "JFK", Tag: tagIn.Tag}, "contour check failed"},
		"above the booking's cargo limit per ULD": {func() ULDPlan {
			p := pmcRated()
			p.Figures[4].Value = 250
			return p
		}(), pmcULD, 425, tagIn, "booking's limit of 250 kg per ULD"},
	} {
		x, err := complete(t, tc.plan, tc.u, tc.gross, tc.in)
		if !errors.Is(err, ErrBuildUpIncomplete) || !strings.Contains(err.Error(), tc.says) || x.Current() == ExecutionClosed {
			t.Errorf("%s: %v", name, err)
		}
	}
	// a fresh build-up: every missing step named at once
	c, x := builtUp(t, pmcRated())
	err := x.CompleteBuildUp(c, tagIn, whole, "ops", at4)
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
	err = x.CompleteBuildUp(c, tagIn, whole, "ops", at4)
	for _, says := range []string{"500 kg against 425 kg expected", "serviceability check failed: a torn net"} {
		if !errors.Is(err, ErrBuildUpIncomplete) || !strings.Contains(err.Error(), says) {
			t.Errorf("%q in %v", says, err)
		}
	}
	if err = x.CompleteBuildUp(c, tagIn, map[CargoLotID]BuildUpLot{"L-1": {Received: 6}}, "ops", at4); !errors.Is(err, ErrBuildUpIncomplete) ||
		!strings.Contains(err.Error(), "lot L-1 is not cleared by screening") {
		t.Errorf("a lot not cleared: %v", err)
	}
	// a ULD recorded again after the weighing: the weighing is stale
	if _, err = x.RecordBuildUp(c, pmcULD, "ops", at4); err != nil {
		t.Fatal(err)
	}
	if err = x.CompleteBuildUp(c, tagIn, whole, "ops", at4); !errors.Is(err, ErrBuildUpIncomplete) || !strings.Contains(err.Error(), "weigh it again") {
		t.Errorf("a stale weighing: %v", err)
	}
	if err = x.CompleteBuildUp(c, CompletionInput{ContourPassed: true, TagDestination: "jfk", Tag: tagIn.Tag}, whole, "ops", at4); !errors.Is(err, ErrInvalidBuildUp) {
		t.Errorf("a destination out of form: %v", err)
	}
}

// V2.122 (验收标准 八.2): a ULD within its own limits completes whatever its booking as a whole carries; the position
// waiting for the airline brings every deck's limits in; only a verified tare allowance caps a forwarder's tare, whose
// nets are recorded apart; a ULD holding packs is not given up.
func TestTheULDItselfIsChecked(t *testing.T) {
	// planned on the main deck; the booking's lower-deck limit of 400 kg counts once the position waits
	plan := pmcRated()
	plan.Figures = append(plan.Figures, ULDFigure{Source: ULDSourceBooking, Figure: "MAX_GROSS_KG", Scope: "LOWER_DECK", Value: 400, Reference: "v1/line1",
		Verified: true, Basis: "下舱板位"})
	if _, err := complete(t, plan, pmcULD, 425, tagIn); err != nil {
		t.Fatalf("on the main deck: %v", err)
	}
	pending := tagIn
	pending.PositionPending = true
	if _, err := complete(t, plan, pmcULD, 425, pending); !errors.Is(err, ErrBuildUpIncomplete) || !strings.Contains(err.Error(), "BOOKING limit of 400 kg") {
		t.Fatalf("the position waiting: %v", err)
	}
	// an allowance not verified caps nothing: the actual tare, marked unverified
	unverified := pmcRated()
	unverified.Figures[1].Verified = false
	own := pmcULD
	own.Owner = ULDOwnerForwarder
	x, err := complete(t, unverified, own, 425, tagIn)
	if err != nil {
		t.Fatal(err)
	}
	if c := completedOf(x); c.DeductedTareKg != 110 || !c.AllowanceUnverified {
		t.Fatalf("an unverified allowance: %+v", c)
	}
	c, y := builtUp(t, pmcRated())
	withNets := own
	withNets.TareIncludesNets, withNets.NetsKg = true, 0
	if _, err = y.RecordBuildUp(c, withNets, "ops", at4); !errors.Is(err, ErrInvalidBuildUp) {
		t.Fatalf("a forwarder's tare with its nets: %v", err)
	}
	if err = y.Cancel("not that one", "ops", at4); !errors.Is(err, ErrInvalidExecution) {
		t.Fatalf("a build-up with packs given up: %v", err)
	}
}

// V2.122 (验收标准 八.4): packs unloaded from a ULD are weighed. A part takes its weight and leaves the rest; the whole
// of a line takes the line's live weight, so its ledger closes, and keeps the weighing against it: within the tolerance
// as a record, beyond it a discrepancy the ULD does not complete with until it is accepted with a reason.
func TestPacksUnloadedFromAULDAreWeighed(t *testing.T) {
	c, x, lot := builtUpLot(t, pmcRated()) // one line of 6 cartons apportioned from the lot's 300 kg
	if err := x.Unload(1, 2, ReversalMisloaded, ev("U", at4), lot, "ops", at4); !errors.Is(err, ErrInvalidLoad) {
		t.Fatalf("unloaded by pieces: %v", err)
	}
	if err := x.UnloadWeighed(1, 2, kg(300), p3Floor, ReversalMisloaded, ev("U", at4), lot, "ops", at4); !errors.Is(err, ErrInvalidLoad) {
		t.Fatalf("2 of 6 packs weighing the whole line: %v", err)
	}
	if err := x.UnloadWeighed(1, 2, kg(110), p3Floor, ReversalMisloaded, ev("U", at4), lot, "ops", at4); err != nil {
		t.Fatal(err)
	}
	if r := x.State().Reversals[0]; r.GrossWeight != kg(110) || r.Weighed != kg(110) || r.Weighing.Recorded() {
		t.Fatalf("a part weighed: %+v", r)
	}
	if p, w, _ := x.LineLive(1); p != 4 || w != 190 {
		t.Fatalf("what stays: %d packs, %d kg", p, w)
	}
	// the 4 that stay: 190 kg estimated; weighed at 200 kg, beyond the tolerance (the greater of 2% and 5 kg: 5 kg)
	if err := x.UnloadWeighed(1, 4, kg(200), p3Floor, ReversalMisloaded, ev("U", at4), lot, "ops", at4); err != nil {
		t.Fatal(err)
	}
	r := x.State().Reversals[1]
	if r.GrossWeight != kg(190) || r.Weighed != kg(200) || r.Weighing != (UnloadWeighing{ExpectedGrams: 190_000, WeighedGrams: 200_000,
		ToleranceGrams: 5_000, ToleranceBP: 200, FloorKg: 5, SettingsVersion: 1, Estimated: true, Variance: true}) {
		t.Fatalf("the whole line: the ledger closes on its live weight, the weighing kept: %+v", r)
	}
	if p, w, _ := x.LineLive(1); p != 0 || w != 0 {
		t.Fatalf("nothing stays: %d packs, %d kg", p, w)
	}
	// load 3 cartons again, record, check and weigh the ULD: it does not complete while the discrepancy is open
	live := x.State().Lines[0]
	entry := Entry{No: live.EntryNo, ConsolidationID: c.ID(), Scope: intent("SH-1", 1).Scope}
	if err := x.Load(LoadLine{Packs: 3, GrossWeight: kg(150), Evidence: ev("RELOAD", at4)}, c, lot, entry, LotLoad{}, 0, "ops", at4); err != nil {
		t.Fatal(err)
	}
	if _, err := x.RecordBuildUp(c, pmcULD, "ops", at4); err != nil {
		t.Fatal(err)
	}
	if _, err := x.RecordServiceabilityCheck(true, "", ev("SVC", at4), "ops", at4); err != nil {
		t.Fatal(err)
	}
	if _, err := x.WeighBuildUp(275, "SCALE-1", ev("T", at4), p3Floor, whole, "ops", at4); err != nil {
		t.Fatal(err)
	}
	if err := x.CompleteBuildUp(c, tagIn, whole, "ops", at4); !errors.Is(err, ErrBuildUpIncomplete) ||
		!strings.Contains(err.Error(), "the packs unloaded in reversal 2 weigh 200 kg against the 190 kg their line carried") {
		t.Fatalf("completed with the discrepancy open: %v", err)
	}
	if err := x.AcceptUnloadWeighing(1, "x", "sup", at4); !errors.Is(err, ErrInvalidBuildUp) {
		t.Fatalf("a part accepted: %v", err)
	}
	if err := x.AcceptUnloadWeighing(2, "the cartons took water", "sup", at4); err != nil {
		t.Fatal(err)
	}
	if err := x.CompleteBuildUp(c, tagIn, whole, "ops", at4); err != nil {
		t.Fatalf("completed once accepted: %v", err)
	}
}

// The review of V2.122 (R2-H1): 3 of a lot's 6 cartons (300 kg) are on the ULD, their line apportioned at 150 kg; they
// really weigh 180 kg. The whole line comes off: the ledger at 150 kg, the weighing at 180 kg an estimated discrepancy.
// A check is of the ULD it was made on (R2-M1): another ULD recorded in its place is checked again.
func TestASplitLotsLineComesOffWhole(t *testing.T) {
	c, x, lot := builtUpLot(t, pmcRated())
	if err := x.UnloadWeighed(1, 3, kg(150), p3Floor, ReversalMisloaded, ev("U", at4), lot, "ops", at4); err != nil {
		t.Fatal(err)
	}
	if err := x.UnloadWeighed(1, 3, kg(180), p3Floor, ReversalMisloaded, ev("U2", at4), lot, "ops", at4); err != nil {
		t.Fatalf("the rest of a split lot's line, truly weighed: %v", err)
	}
	if r := x.State().Reversals[1]; r.GrossWeight != kg(150) || !r.Weighing.Variance || !r.Weighing.Estimated {
		t.Fatalf("the whole line: %+v", r)
	}
	if err := x.Cancel("nothing left on it", "ops", at4); !errors.Is(err, ErrInvalidExecution) || !strings.Contains(err.Error(), "reversal 2") {
		t.Fatalf("given up with its unload discrepancy open (the review's N1): %v", err)
	}
	if _, err := x.RecordServiceabilityCheck(true, "", ev("SVC", at4), "ops", at4); !errors.Is(err, ErrInvalidBuildUp) {
		t.Fatalf("a check before the ULD is recorded: %v", err)
	}
	if _, err := x.RecordBuildUp(c, pmcULD, "ops", at4); err != nil {
		t.Fatal(err)
	}
	if _, err := x.RecordServiceabilityCheck(true, "", ev("SVC", at4), "ops", at4); err != nil {
		t.Fatal(err)
	}
	other := pmcULD
	other.Number = "PMC54321MU"
	if _, err := x.RecordBuildUp(c, other, "ops", at4); err != nil {
		t.Fatal(err)
	}
	if s, _ := x.State().BuildUp.Check(); s.ULDNo != 1 {
		t.Fatalf("the check's ULD: %+v", s)
	}
	err := x.CompleteBuildUp(c, tagIn, whole, "ops", at4)
	if !errors.Is(err, ErrBuildUpIncomplete) || !strings.Contains(err.Error(), "the serviceability check was made on another ULD than PMC54321MU") {
		t.Fatalf("completed on another ULD's check: %v", err)
	}
}

// completedOf is the build-up's completion in force (zero when there is none).
func completedOf(x *LoadExecution) BuildUpCompletion {
	c, _ := x.State().BuildUp.Completed()
	return c
}

// V2.122 (改装, 验收标准 八.3a 7): a completed ULD not handed over is reopened to be reworked; its completion and the
// tag stay as history; 2 cartons come off weighed at 100 kg; the old weighing no longer holds; weighed again (the
// expected gross is the 200 kg left with the tare and the nets) it completes again as completion 2.
func TestACompletedULDIsReworked(t *testing.T) {
	c, x, lot := builtUpLot(t, pmcRated())
	at5, at6 := t0.Add(5*time.Hour), t0.Add(6*time.Hour)
	if err := x.ReopenBuildUp(c, "", "ops", at5); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("a ULD not completed reopened: %v", err)
	}
	if _, err := x.RecordBuildUp(c, pmcULD, "ops", at4); err != nil {
		t.Fatal(err)
	}
	if _, err := x.RecordServiceabilityCheck(true, "", ev("SVC", at4), "ops", at4); err != nil {
		t.Fatal(err)
	}
	if _, err := x.WeighBuildUp(425, "SCALE-1", ev("T1", at4), p3Floor, whole, "ops", at4); err != nil {
		t.Fatal(err)
	}
	if err := x.CompleteBuildUp(c, tagIn, whole, "ops", at4); err != nil {
		t.Fatal(err)
	}
	x.Acknowledge()
	if err := x.ReopenBuildUp(c, "", "ops", at5); !errors.Is(err, ErrInvalidBuildUp) {
		t.Fatalf("reopened without a reason: %v", err)
	}
	if err := x.ReopenBuildUp(c, "the booking is 100 kg over", "ops", at4.Add(-time.Minute)); !errors.Is(err, ErrInvalidChange) {
		t.Fatalf("reopened before the completion: %v", err)
	}
	if err := x.ReopenBuildUp(c, "the booking is 100 kg over", "sup", at5); err != nil {
		t.Fatal(err)
	}
	st := x.State()
	if _, completed := st.BuildUp.Completed(); completed || st.State != ExecutionLoading || !st.ClosedAt.IsZero() || st.CloseEvidence != (Evidence{}) ||
		len(st.BuildUp.Reopens) != 1 || st.BuildUp.Reopens[0].No != 1 || st.BuildUp.Reopens[0].Tag.Reference != "PMC12345MU" ||
		st.BuildUp.Reopens[0].ClosedBy != "ops" || len(st.BuildUp.Completions) != 1 {
		t.Fatalf("reopened: %+v", st)
	}
	if err := x.UnloadWeighed(1, 2, kg(100), p3Floor, ReversalMisloaded, ev("U", at5), lot, "ops", at5); err != nil {
		t.Fatal(err)
	}
	if err := x.CompleteBuildUp(c, tagIn, whole, "ops", at5); !errors.Is(err, ErrBuildUpIncomplete) || !strings.Contains(err.Error(), "weighing") {
		t.Fatalf("completed again on the old weighing: %v", err)
	}
	// 200 kg left + 110 + 15 = 325 expected
	if _, err := x.WeighBuildUp(326, "SCALE-1", ev("T2", at6), p3Floor, map[CargoLotID]BuildUpLot{"L-1": {Received: 6, Cleared: true}}, "ops", at6); err != nil {
		t.Fatal(err)
	}
	tag := tagIn
	tag.Tag = ev("TAG-2", at6)
	if err := x.CompleteBuildUp(c, tag, whole, "ops", at6); err != nil {
		t.Fatal(err)
	}
	done, completed := x.State().BuildUp.Completed()
	if !completed || done.No != 2 || done.WeighingNo != 2 || done.CargoKg != 201 || x.Current() != ExecutionClosed || x.State().ClosedAt != at6 {
		t.Fatalf("completed again: %+v", done)
	}
	ch := x.Added()
	if len(ch.Reopens) != 1 || len(ch.Completions) != 1 || ch.Completions[0].No != 2 || len(ch.Weighings) != 1 {
		t.Fatalf("what is written: %+v", ch)
	}
	back, err := RestoreLoadExecution(x.State())
	if err != nil {
		t.Fatalf("restored: %v", err)
	}
	if b := back.State().BuildUp; len(b.Completions) != 2 || len(b.Reopens) != 1 {
		t.Fatalf("restored: %+v", b)
	}
	bad := x.State()
	bad.BuildUp.Reopens = append(bad.BuildUp.Reopens, BuildUpReopen{No: 2})
	if _, err = RestoreLoadExecution(bad); err == nil {
		t.Fatal("a CLOSED build-up with its completion reopened restored")
	}
}

// The review of V2.122 (R2-H1, L-d): the whole of a line measured by itself comes off unweighed only while nothing has
// come off it; once a part has, the rest is weighed.
func TestAMeasuredLineReusesItsWeightOnlyWhole(t *testing.T) {
	c, x, lot := builtUpLot(t, pmcRated())
	if err := x.UnloadWeighed(1, 6, kg(300), p3Floor, ReversalMisloaded, ev("U", at4), lot, "ops", at4); err != nil {
		t.Fatal(err)
	}
	line := x.State().Lines[0]
	entry := Entry{No: line.EntryNo, ConsolidationID: c.ID(), Scope: intent("SH-1", 1).Scope}
	if err := x.Load(LoadLine{Packs: 6, GrossWeight: kg(300), Evidence: ev("RELOAD", at4)}, c, lot, entry, LotLoad{}, 0, "ops", at4); err != nil {
		t.Fatal(err)
	}
	if x.State().Lines[1].Basis != BasisMeasured {
		t.Fatalf("the line: %+v", x.State().Lines[1])
	}
	if err := x.UnloadWeighed(2, 2, kg(100), p3Floor, ReversalMisloaded, ev("U2", at4), lot, "ops", at4); err != nil {
		t.Fatal(err)
	}
	if err := x.UnloadWeighed(2, 4, kernel.Quantity{}, p3Floor, ReversalMisloaded, ev("U3", at4), lot, "ops", at4); !errors.Is(err, ErrInvalidLoad) {
		t.Fatalf("the rest of a measured line unweighed: %v", err)
	}
	if err := x.UnloadWeighed(2, 4, kg(200), p3Floor, ReversalMisloaded, ev("U4", at4), lot, "ops", at4); err != nil {
		t.Fatal(err)
	}
	if r := x.State().Reversals[2]; r.GrossWeight != kg(200) || r.Weighing.Recorded() {
		t.Fatalf("weighed at what it carried: %+v", r)
	}
}

// A build-up given up while held, its cartons weighed off, is restored as it was stored (a given-up build-up was refused
// on restore from V2.122 until V2.124's review tests found it).
func TestABuildUpGivenUpWhileHeldIsRestored(t *testing.T) {
	c, x, lot := builtUpLot(t, pmcRated())
	if err := x.PlaceHold(HoldDamage, "the base is bent", ev("H-1", at4), "ops", at4); err != nil {
		t.Fatal(err)
	}
	if err := x.UnloadWeighed(1, 6, kg(300), p3Floor, ReversalMisloaded, ev("OFF", at4), lot, "ops", at4); err != nil {
		t.Fatal(err)
	}
	if err := x.Cancel("another PMC is built", "ops", at4); err != nil {
		t.Fatal(err)
	}
	back, err := RestoreLoadExecution(x.State())
	if err != nil || back.State().State != ExecutionCancelled || back.Placed() != 1 {
		t.Fatalf("restored: %v", err)
	}
	_ = c
}
