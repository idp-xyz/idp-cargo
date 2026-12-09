package domain

import (
	"errors"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// FUL V0.4, plan versus actual: PHY's verified evidence is recorded beside the plan when it changes, the
// execution status is derived from it alone, the measures go to AIR, and departed packs are final for planning.
func TestLoadEvidenceBesideThePlan(t *testing.T) {
	s, route := planned(t)
	at := s.Latest().At.Add(time.Hour)
	kg := func(n int64) kernel.Quantity { return kernel.Quantity{Unit: "KGM", Amount: n} }
	if _, err := s.RecordEvidence(LoadEvidence{ConsolidationID: "C-1", Tendered: CargoScope{Packs: 1}}, "ops", at); !errors.Is(err, ErrNotAttached) {
		t.Fatalf("tendered in a consolidation FUL does not record: %v", err)
	}
	if err := s.RecordConsolAttachment(Membership{ConsolidationID: "C-1", EntryNo: 1, Revision: 1, AttachedAt: at, Mode: ModeSea,
		Origin: route.Origin, Destination: route.Destination}, "ops", at); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := s.Measured(); ok {
		t.Fatal("no measures before evidence")
	}
	received := LoadEvidence{Lots: 1, ReceiptComplete: true, Received: CargoScope{Packs: 4, GrossWeight: kg(410)}, ConsolidationID: "C-1"}
	if added, err := s.RecordEvidence(received, "ops", at); err != nil || !added {
		t.Fatalf("received: %v %v", added, err)
	}
	if added, err := s.RecordEvidence(received, "ops", at); err != nil || added {
		t.Fatalf("the same facts again change nothing: %v %v", added, err)
	}
	if basis, m, ok := s.Measured(); !ok || basis != BasisReceived || m.GrossWeight != kg(410) || s.Execution() != ExecutionNotStarted {
		t.Fatalf("received measures: %s %+v %s", basis, m, s.Execution())
	}
	tendered := received
	tendered.Tendered = CargoScope{Packs: 4, GrossWeight: kg(412)}
	tendered.Departed = 3
	if _, err := s.RecordEvidence(tendered, "ops", at); err != nil {
		t.Fatal(err)
	}
	if basis, m, _ := s.Measured(); basis != BasisTendered || m.GrossWeight != kg(412) || s.Execution() != ExecutionPartiallyDeparted {
		t.Fatalf("tendered and partly departed: %s %+v %s", basis, m, s.Execution())
	}
	types := map[string]int{}
	for _, e := range s.Pending() {
		types[e.Type]++
	}
	if types[eventLoadEvidenceRecorded] != 2 || types[eventExecutionStatusChanged] != 1 {
		t.Fatalf("events: %v", types)
	}

	// Departed packs are final for planning.
	if err := s.Cancel("customer withdrew", "ops", at); !errors.Is(err, ErrDeparted) {
		t.Fatalf("cancel after departure: %v", err)
	}
	moved := route
	moved.Departure.Until = moved.Departure.Until.Add(time.Hour)
	if err := s.AmendPlan(moved, "later window", "ops", at); !errors.Is(err, ErrDeparted) {
		t.Fatalf("amend after departure: %v", err)
	}
	if err := s.ChangePart("OB-1", 1, CargoScope{Packs: 2, GrossWeight: kg(200)}, CargoScope{}, "short", "ops", at); !errors.Is(err, ErrDeparted) {
		t.Fatalf("plan below the 3 departed: %v", err)
	}
	if err := s.ChangePart("OB-1", 2, CargoScope{Packs: 3, GrossWeight: kg(300)}, CargoScope{}, "wrong version", "ops", at); !errors.Is(err, ErrNotPlanned) {
		t.Fatalf("a wrong version before the departure guard: %v", err)
	}
	if err := s.ChangePart("OB-1", 1, CargoScope{Packs: 3, GrossWeight: kg(300)}, CargoScope{}, "one carton offloaded, rebooked", "ops", at); err != nil {
		t.Fatalf("plan the 3 departed: %v", err)
	}
	if added, err := s.RecordEvidence(tendered, "ops", at); err != nil || !added || s.Execution() != ExecutionDeparted {
		t.Fatalf("the same facts against the new plan of 3: %v %v %s", added, err, s.Execution())
	}
	all := tendered
	all.Departed, all.Arrived = 3, 3
	if _, err := s.RecordEvidence(all, "ops", at); err != nil || s.Execution() != ExecutionArrived {
		t.Fatalf("all 3 planned packs arrived: %v %s", err, s.Execution())
	}
	restored, err := RestoreShipment(s.State())
	if err != nil || restored.Execution() != ExecutionArrived || restored.Departed() != 3 {
		t.Fatalf("restore: %v", err)
	}
	tampered := s.State()
	tampered.Evidence[0].Evidence.Received.Packs = 5
	if _, err = RestoreShipment(tampered); !errors.Is(err, ErrInvalidShipment) {
		t.Fatalf("evidence that does not match its digest: %v", err)
	}

	// After a transfer FUL relays the received measures until it records evidence in the new consolidation.
	s2, route2 := planned(t)
	at2 := s2.Latest().At.Add(time.Hour)
	m := Membership{ConsolidationID: "C-1", EntryNo: 1, Revision: 1, AttachedAt: at2, Mode: ModeSea, Origin: route2.Origin, Destination: route2.Destination}
	_ = s2.RecordConsolAttachment(m, "ops", at2)
	_, _ = s2.RecordEvidence(LoadEvidence{Lots: 1, ReceiptComplete: true, Received: CargoScope{Packs: 4, GrossWeight: kg(400)}, ConsolidationID: "C-1",
		Tendered: CargoScope{Packs: 4, GrossWeight: kg(400)}}, "ops", at2)
	m.ConsolidationID, m.EntryNo, m.Revision = "C-2", 2, 2
	_ = s2.RecordConsolAttachment(m, "ops", at2)
	if basis, _, _ := s2.Measured(); basis != BasisReceived {
		t.Fatalf("tendered in C-1, now attached to C-2: %s", basis)
	}
	cancelled, _ := planned(t)
	_ = cancelled.Cancel("withdrawn", "ops", cancelled.Latest().At.Add(time.Hour))
	if _, err = cancelled.RecordEvidence(received, "ops", at); !errors.Is(err, ErrShipmentCancelled) {
		t.Fatalf("a cancelled shipment records nothing: %v", err)
	}
}

func TestExecutionStatusIsDerived(t *testing.T) {
	for _, tc := range []struct {
		departed, arrived int64
		want              ExecutionStatus
	}{
		{0, 0, ExecutionNotStarted}, {2, 0, ExecutionPartiallyDeparted}, {4, 0, ExecutionDeparted}, {9, 0, ExecutionDeparted},
		{4, 1, ExecutionPartiallyArrived}, {4, 4, ExecutionArrived},
	} {
		if got := derive(4, LoadEvidence{Departed: tc.departed, Arrived: tc.arrived}); got != tc.want {
			t.Errorf("4 planned, %d departed, %d arrived: %s, want %s", tc.departed, tc.arrived, got, tc.want)
		}
	}
}

// Evidence without screenings keeps the digest FUL V0.4 (V2.35) gave it, so versions recorded before FUL kept
// screenings, and SEA shipments, are not recorded again; screenings, when present, are part of it.
func TestEvidenceDigestKeepsItsV235Form(t *testing.T) {
	kg := func(n int64) kernel.Quantity { return kernel.Quantity{Unit: "KGM", Amount: n} }
	e := LoadEvidence{Lots: 1, ReceiptComplete: true, Received: CargoScope{Packs: 6, GrossWeight: kg(303), Volume: kernel.Quantity{Unit: "MTQ", Amount: 2}},
		ConsolidationID: "C-1", Tendered: CargoScope{Packs: 6, GrossWeight: kg(318), Volume: kernel.Quantity{Unit: "MTQ", Amount: 1}}, Departed: 6,
		Security: SecurityCleared}
	const v235 = "6bbcd9d5d2d7d67ee35c736129783a72d9b16c4439716c3b4962c8aedcb14605" // computed by e610b4f's code
	if got := e.Digest(); got != v235 {
		t.Fatalf("digest %s, V2.35 gave %s", got, v235)
	}
	e.Screenings = []Screening{{LotID: "L-1", Outcome: "PASSED", Screener: "PVG security", Method: "XRY", Reference: "AQ-1",
		ScreenedAt: time.Date(2026, 11, 10, 8, 0, 0, 0, time.UTC)}}
	if e.Digest() == v235 {
		t.Fatal("screenings are part of the digest")
	}
	withScreenings := e.Digest()
	e.Stuffings = []Stuffing{{ExecutionID: "X-1", LoadUnitNo: 1, TypeCode: "22G1", Scope: CargoScope{Packs: 6, GrossWeight: kg(318)}, Lines: []int{1}, Seal: "SEAL-1",
		SealedAt: time.Date(2026, 11, 13, 8, 0, 0, 0, time.UTC)}}
	if e.Digest() == withScreenings {
		t.Fatal("stuffings are part of the digest")
	}
}

func TestStuffingEvidenceRules(t *testing.T) {
	kg := func(n int64) kernel.Quantity { return kernel.Quantity{Unit: "KGM", Amount: n} }
	at := time.Date(2026, 11, 13, 8, 0, 0, 0, time.UTC)
	good := Stuffing{ExecutionID: "X-1", LoadUnitNo: 1, TypeCode: "22G1", Scope: CargoScope{Packs: 6, GrossWeight: kg(318)}, Lines: []int{1, 3},
		Seal: "SEAL-1", SealSHA256: strings.Repeat("ab", 32), SealedAt: at}
	base := LoadEvidence{Lots: 1, ReceiptComplete: true, Received: CargoScope{Packs: 6, GrossWeight: kg(318)}, ConsolidationID: "C-1",
		Tendered: CargoScope{Packs: 6, GrossWeight: kg(318)}}
	for name, tc := range map[string]struct {
		mutate func(*LoadEvidence)
		valid  bool
	}{
		"a sealed container": {func(e *LoadEvidence) {}, true},
		"no consolidation":   {func(e *LoadEvidence) { e.ConsolidationID, e.Tendered = "", CargoScope{} }, false},
		"no packs":           {func(e *LoadEvidence) { e.Stuffings[0].Scope.Packs = 0 }, false},
		"no unit":            {func(e *LoadEvidence) { e.Stuffings[0].LoadUnitNo = 0 }, false},
		"no seal":            {func(e *LoadEvidence) { e.Stuffings[0].Seal = " " }, false},
		"no time":            {func(e *LoadEvidence) { e.Stuffings[0].SealedAt = time.Time{} }, false},
		"no execution":       {func(e *LoadEvidence) { e.Stuffings[0].ExecutionID = "" }, false},
		"a negative weight":  {func(e *LoadEvidence) { e.Stuffings[0].Scope.GrossWeight = kg(-1) }, false},
		"no size-type":       {func(e *LoadEvidence) { e.Stuffings[0].TypeCode = "" }, false},
		"no lines":           {func(e *LoadEvidence) { e.Stuffings[0].Lines = nil }, false},
		"a line zero":        {func(e *LoadEvidence) { e.Stuffings[0].Lines = []int{0} }, false},
		"a bad seal digest":  {func(e *LoadEvidence) { e.Stuffings[0].SealSHA256 = "AB" }, false},
		"no seal digest":     {func(e *LoadEvidence) { e.Stuffings[0].SealSHA256 = "" }, true},
	} {
		e := base
		e.Stuffings = []Stuffing{good}
		tc.mutate(&e)
		if got := e.valid(); got != tc.valid {
			t.Errorf("%s: valid %v", name, got)
		}
	}
}

// V2.130 (八.6e 2; the check of the corrections, H2): AIR's master takes a house's tendered cargo and its shares on
// completed ULDs not handed over yet, which Tendered leaves out; once handed over, they are tendered and counted once.
func TestTheMasterMeasuresTakeCompletedULDsBeforeTheirHandOver(t *testing.T) {
	s, route := planned(t) // MasterMeasured reads the evidence alone, whatever the mode
	at := s.Latest().At.Add(time.Hour)
	kg := func(n int64) kernel.Quantity { return kernel.Quantity{Unit: "KGM", Amount: n} }
	m3 := func(n int64) kernel.Quantity { return kernel.Quantity{Unit: "DMQ", Amount: n} }
	if err := s.RecordConsolAttachment(Membership{ConsolidationID: "C-1", EntryNo: 1, Revision: 1, AttachedAt: at, Mode: route.Mode,
		Origin: route.Origin, Destination: route.Destination}, "ops", at); err != nil {
		t.Fatal(err)
	}
	pmc := ULDLoad{ExecutionID: "X-B", Number: "PMC12345MU", Type: "PMC", Owner: "AIRLINE", TareKg: 110, NetsKg: 15, GrossKg: 225, CargoKg: 100,
		ChargeableKg: 100, WeightCovers: true, Pieces: 2, HousePieces: 2, HouseWeight: kg(100), HouseVolume: m3(400)}
	e := LoadEvidence{Lots: 1, ReceiptComplete: true, Received: CargoScope{Packs: 6, GrossWeight: kg(300), Volume: m3(1200)}, ConsolidationID: "C-1",
		Tendered: CargoScope{Packs: 4, GrossWeight: kg(200), Volume: m3(800)}, ULDs: []ULDLoad{pmc}}
	if _, err := s.RecordEvidence(e, "ops", at); err != nil {
		t.Fatal(err)
	}
	if basis, m, ok := s.MasterMeasured(); !ok || basis != BasisTendered || m.Packs != 6 || m.GrossWeight != kg(300) || m.Volume != m3(1200) {
		t.Fatalf("4 loose and 2 on a PMC not handed over: %s %+v", basis, m)
	}
	if _, m, _ := s.Measured(); m.Packs != 4 {
		t.Fatalf("what is tendered stays the tender's: %+v", m)
	}
	// V2.136 (UW-1; 八.8 2): a share on the PMC stated without volume makes the volume unknown, not 800 as if it had none
	e.ULDs[0].HouseVolume = kernel.Quantity{}
	if _, err := s.RecordEvidence(e, "ops", at); err != nil {
		t.Fatal(err)
	}
	if _, m, _ := s.MasterMeasured(); m.Packs != 6 || m.GrossWeight != kg(300) || m.Volume != (kernel.Quantity{}) {
		t.Fatalf("a share without volume: %+v", m)
	}
	e.ULDs[0].HouseVolume = m3(400)
	e.Tendered, e.ULDs[0].HandedOver = CargoScope{Packs: 6, GrossWeight: kg(300), Volume: m3(1200)}, true
	if _, err := s.RecordEvidence(e, "ops", at); err != nil {
		t.Fatal(err)
	}
	if _, m, _ := s.MasterMeasured(); m.Packs != 6 || m.GrossWeight != kg(300) {
		t.Fatalf("handed over, counted once: %+v", m)
	}
}

// V2.130 (the check of the corrections, M5): a ULD completed before the house is measured does not reach AIR's master,
// which takes ULDs on measures only; once the receipt is complete it does.
func TestTheMastersULDsComeWithTheHousesMeasures(t *testing.T) {
	s, route := planned(t)
	at := s.Latest().At.Add(time.Hour)
	kg := func(n int64) kernel.Quantity { return kernel.Quantity{Unit: "KGM", Amount: n} }
	if err := s.RecordConsolAttachment(Membership{ConsolidationID: "C-1", EntryNo: 1, Revision: 1, AttachedAt: at, Mode: route.Mode,
		Origin: route.Origin, Destination: route.Destination}, "ops", at); err != nil {
		t.Fatal(err)
	}
	pmc := ULDLoad{ExecutionID: "X-B", Number: "PMC12345MU", Type: "PMC", Owner: "AIRLINE", TareKg: 110, NetsKg: 15, GrossKg: 225, CargoKg: 100,
		ChargeableKg: 100, WeightCovers: true, Pieces: 2, HousePieces: 2, HouseWeight: kg(100)}
	e := LoadEvidence{Lots: 2, Received: CargoScope{Packs: 2, GrossWeight: kg(100)}, ConsolidationID: "C-1", ULDs: []ULDLoad{pmc}, OpenULDPacks: 1}
	if _, err := s.RecordEvidence(e, "ops", at); err != nil {
		t.Fatal(err)
	}
	if ulds, open := s.MasterULDs("C-1"); len(ulds) != 0 || open != 0 {
		t.Fatalf("the second lot still arriving: %+v %d", ulds, open)
	}
	e.ReceiptComplete, e.Received = true, CargoScope{Packs: 4, GrossWeight: kg(200)}
	if _, err := s.RecordEvidence(e, "ops", at); err != nil {
		t.Fatal(err)
	}
	if ulds, open := s.MasterULDs("C-1"); len(ulds) != 1 || open != 1 {
		t.Fatalf("the receipt complete: %+v %d", ulds, open)
	}
	if ulds, _ := s.MasterULDs("C-2"); len(ulds) != 0 {
		t.Fatal("another consolidation's ULDs")
	}
}
