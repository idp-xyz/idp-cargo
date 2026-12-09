package phy

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	app "go.idp.xyz/idp-cargo/internal/contexts/ful/internal/application"
	ful "go.idp.xyz/idp-cargo/internal/contexts/ful/internal/domain"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

type evidenceStub struct {
	got phyapi.PhysicalLoadEvidence
	err error
}

func (s evidenceStub) GetPhysicalLoadEvidence(context.Context, phyapi.GetPhysicalLoadEvidence) (phyapi.PhysicalLoadEvidence, error) {
	return s.got, s.err
}

func TestEvidenceIsSummedAsFULKeepsIt(t *testing.T) {
	at := time.Date(2026, 11, 11, 8, 0, 0, 0, time.UTC)
	kg := func(n int64) kernel.Quantity { return kernel.Quantity{Unit: "KGM", Amount: n} }
	m3 := func(n int64) kernel.Quantity { return kernel.Quantity{Unit: "MTQ", Amount: n} }
	got := phyapi.PhysicalLoadEvidence{TenantID: "T", ShipmentID: "SH-1",
		Lots: []phyapi.LotEvidence{
			{LotID: "L-1", Completed: true, ReceivedPacks: 4, Measurement: phyapi.Measurement{Version: 2, GrossWeight: kg(200), Volume: m3(1)},
				Screening: phyapi.Screening{ResultNo: 1, Outcome: phyapi.ScreeningPassed, Screener: "PVG security", Method: "XRAY", Reference: "AQ-1",
					Evidence: phyapi.Evidence{Source: "PVG-SECURITY", Reference: "AQ-1", OccurredAt: at.Add(-time.Hour)}, RecordedAt: at}},
			{LotID: "L-2", Completed: true, ReceivedPacks: 2, Measurement: phyapi.Measurement{Version: 1, GrossWeight: kg(110), Volume: m3(2)},
				Screening: phyapi.Screening{ResultNo: 1, Outcome: phyapi.ScreeningNotRequired, Screener: "PVG security", Method: "EXEMPT", Reference: "AQ-2",
					RecordedAt: at}, OpenDiscrepancies: []phyapi.Discrepancy{{DiscrepancyNo: 1}}},
		},
		Tenders: []phyapi.TenderEvidence{
			{ExecutionID: "X-1", ConsolidationID: "C-1", State: phyapi.ExecutionClosed, LoadedPacks: 6, GrossWeight: kg(312), Volume: m3(3), Departed: 6},
			{ExecutionID: "X-2", ConsolidationID: "C-1", State: phyapi.ExecutionLoading, LoadedPacks: 2, GrossWeight: kg(100)}, // not handed over yet
			{ExecutionID: "X-0", ConsolidationID: "C-0", LoadedPacks: 0, OpenDiscrepancies: []phyapi.LoadingDiscrepancy{{DiscrepancyNo: 1}}},
		}}
	e, err := Evidence{PHY: evidenceStub{got: got}}.Evidence(context.Background(), "T", "SH-1", "C-1", true)
	want := ful.LoadEvidence{Lots: 2, ReceiptComplete: true, Received: ful.CargoScope{Packs: 6, GrossWeight: kg(310), Volume: m3(3)},
		ConsolidationID: "C-1", Tendered: ful.CargoScope{Packs: 6, GrossWeight: kg(312), Volume: m3(3)}, Departed: 6, Security: ful.SecurityCleared,
		OpenDiscrepancies: 2, Screenings: []ful.Screening{{LotID: "L-1", Outcome: "PASSED", Screener: "PVG security", Method: "XRAY", Reference: "AQ-1", ScreenedAt: at.Add(-time.Hour)},
			{LotID: "L-2", Outcome: "NOT_REQUIRED", Screener: "PVG security", Method: "EXEMPT", Reference: "AQ-2", ScreenedAt: at}}}
	if err != nil || !reflect.DeepEqual(e, want) {
		t.Fatalf("summed:\n%+v\nwant\n%+v (%v)", e, want, err)
	}
	got.Lots[1].Measurement = phyapi.Measurement{}
	got.Lots[1].Completed = false
	got.Lots[0].Measurement.Volume = kernel.Quantity{Unit: "DMQ", Amount: 900}
	got.Lots[1].Screening = phyapi.Screening{}
	if e, _ = (Evidence{PHY: evidenceStub{got: got}}).Evidence(context.Background(), "T", "SH-1", "", true); e.Received.GrossWeight != (kernel.Quantity{}) ||
		e.Received.Volume != (kernel.Quantity{}) ||
		e.ReceiptComplete || e.Security != ful.SecurityPending || e.Tendered.Packs != 0 || e.Departed != 0 || e.ConsolidationID != "" {
		t.Fatalf("a lot not measured, receiving and not screened; not attached: %+v", e)
	}
	if e, _ = (Evidence{PHY: evidenceStub{got: got}}).Evidence(context.Background(), "T", "SH-1", "", false); e.Security != "" || e.Screenings != nil {
		t.Fatalf("no security state for SEA cargo: %+v", e)
	}
	if _, err = (Evidence{PHY: evidenceStub{err: phyapi.ErrRejected}}).Evidence(context.Background(), "T", "SH-1", "", true); !errors.Is(err, app.ErrEvidenceUnavailable) {
		t.Fatalf("PHY refuses: %v", err)
	}
	got.Lots[1] = phyapi.LotEvidence{LotID: "L-2", Completed: true, ReceivedPacks: 2, Measurement: phyapi.Measurement{Version: 1, GrossWeight: kg(110)}}
	got.Tenders[0].Volume = kernel.Quantity{}
	if e, _ = (Evidence{PHY: evidenceStub{got: got}}).Evidence(context.Background(), "T", "SH-1", "C-1", true); e.Received.GrossWeight != kg(310) ||
		e.Received.Volume != (kernel.Quantity{}) || e.Tendered.Volume != (kernel.Quantity{}) {
		t.Fatalf("a lot or tender without a volume makes the volume unknown: %+v", e)
	}
}

// A sealed container of the attached consolidation with packs of the shipment is relayed; a stuffing still loading,
// one of another consolidation and a tender are not.
func TestSealedContainersAreRelayed(t *testing.T) {
	at := time.Date(2026, 11, 13, 8, 0, 0, 0, time.UTC)
	kg := func(n int64) kernel.Quantity { return kernel.Quantity{Unit: "KGM", Amount: n} }
	digest := strings.Repeat("0f", 32)
	seal := phyapi.Evidence{Source: phyapi.EvidenceSeal, Reference: "SEAL-1", SHA256: digest, OccurredAt: at.Add(-30*time.Minute + 1)}
	got := phyapi.PhysicalLoadEvidence{TenantID: "T", ShipmentID: "SH-1", Tenders: []phyapi.TenderEvidence{
		{ExecutionID: "X-1", ConsolidationID: "C-1", Kind: phyapi.ExecutionStuffing, State: phyapi.ExecutionClosed, LoadUnitNo: 1, LoadUnitType: "22G1",
			LoadedPacks: 4, GrossWeight: kg(200), ClosedAt: at, CloseEvidence: seal,
			Lines: []phyapi.LoadLine{{LineNo: 1, LivePacks: 3}, {LineNo: 2, LivePacks: 0}, {LineNo: 4, LivePacks: 1}}},
		{ExecutionID: "X-2", ConsolidationID: "C-1", Kind: phyapi.ExecutionStuffing, State: phyapi.ExecutionLoading, LoadUnitNo: 2, LoadUnitType: "22G1",
			LoadedPacks: 1, GrossWeight: kg(50)},
		{ExecutionID: "X-3", ConsolidationID: "C-0", Kind: phyapi.ExecutionStuffing, State: phyapi.ExecutionClosed, LoadUnitNo: 1, LoadUnitType: "42G1",
			LoadedPacks: 2, GrossWeight: kg(100), ClosedAt: at, CloseEvidence: seal},
		{ExecutionID: "X-4", ConsolidationID: "C-1", Kind: phyapi.ExecutionStuffing, State: phyapi.ExecutionClosed, LoadUnitNo: 3, LoadUnitType: "22G1",
			ClosedAt: at, CloseEvidence: seal}, // every pack of the shipment taken out again
	}}
	e, err := Evidence{PHY: evidenceStub{got: got}}.Evidence(context.Background(), "T", "SH-1", "C-1", false)
	// The seal's own time, as stored (to the microsecond), and the lines with live packs.
	want := []ful.Stuffing{{ExecutionID: "X-1", LoadUnitNo: 1, TypeCode: "22G1", Scope: ful.CargoScope{Packs: 4, GrossWeight: kg(200)},
		Lines: []int{1, 4}, Seal: "SEAL-1", SealSHA256: digest, SealedAt: at.Add(-30 * time.Minute)}}
	if err != nil || !reflect.DeepEqual(e.Stuffings, want) || e.Tendered.Packs != 4 {
		t.Fatalf("stuffings %+v, tendered %+v (%v)", e.Stuffings, e.Tendered, err)
	}
}

// V2.111: the flights of the consolidation's tenders are summed by flight, in the order first reported; one flight
// with nothing offloaded is not kept, so that the shipment's evidence keeps its digest.
func TestFlightsAreKeptWhenTheCarriageWasSplitOrOffloaded(t *testing.T) {
	ctx := context.Background()
	tender := func(id string, flights ...phyapi.FlightPieces) phyapi.TenderEvidence {
		x := phyapi.TenderEvidence{ExecutionID: id, ConsolidationID: "C-1", State: phyapi.ExecutionClosed, LoadedPacks: 3, Flights: flights}
		for _, f := range flights {
			x.Departed, x.Arrived, x.Offloaded = x.Departed+f.Departed, x.Arrived+f.Arrived, x.Offloaded+f.Offloaded
		}
		return x
	}
	one := Evidence{PHY: evidenceStub{got: phyapi.PhysicalLoadEvidence{TenantID: "T", ShipmentID: "SH-1",
		Tenders: []phyapi.TenderEvidence{tender("X-1", phyapi.FlightPieces{Transport: "MU587/01DEC", Departed: 3})}}}}
	got, err := one.Evidence(ctx, "T", "SH-1", "C-1", true)
	if err != nil || got.Departed != 3 || got.Flights != nil {
		t.Fatalf("one flight, nothing offloaded: %+v %v", got, err)
	}
	split := Evidence{PHY: evidenceStub{got: phyapi.PhysicalLoadEvidence{TenantID: "T", ShipmentID: "SH-1", Tenders: []phyapi.TenderEvidence{
		tender("X-1", phyapi.FlightPieces{Transport: "MU587/01DEC", Departed: 2, Offloaded: 1}, phyapi.FlightPieces{Transport: "MU587/02DEC", Departed: 1}),
		tender("X-2", phyapi.FlightPieces{Transport: "MU587/01DEC", Departed: 3})}}}}
	got, err = split.Evidence(ctx, "T", "SH-1", "C-1", true)
	want := []ful.Flight{{Transport: "MU587/01DEC", Departed: 5, Offloaded: 1}, {Transport: "MU587/02DEC", Departed: 1}}
	if err != nil || got.Departed != 6 || got.Offloaded != 1 || !slices.Equal(got.Flights, want) {
		t.Fatalf("split over two tenders: %+v %v", got.Flights, err)
	}
}

// V2.122: a completed build-up of the consolidation is not handed over yet: FUL does not count its packs as tendered.
func TestABuildUpIsNotTendered(t *testing.T) {
	kg := func(n int64) kernel.Quantity { return kernel.Quantity{Unit: "KGM", Amount: n} }
	got := phyapi.PhysicalLoadEvidence{TenantID: "T", ShipmentID: "SH-1", Tenders: []phyapi.TenderEvidence{
		{ExecutionID: "X-1", ConsolidationID: "C-1", Kind: phyapi.ExecutionTender, State: phyapi.ExecutionClosed, LoadedPacks: 2, GrossWeight: kg(100)},
		{ExecutionID: "X-B", ConsolidationID: "C-1", Kind: phyapi.ExecutionBuildUp, State: phyapi.ExecutionClosed, LoadUnitNo: 1, LoadUnitType: "PMC",
			LoadedPacks: 4, GrossWeight: kg(200)},
	}}
	e, err := Evidence{PHY: evidenceStub{got: got}}.Evidence(context.Background(), "T", "SH-1", "C-1", true)
	if err != nil || e.Tendered.Packs != 2 || e.Tendered.GrossWeight != kg(100) || len(e.Stuffings) != 0 {
		t.Fatalf("tendered %+v, stuffings %+v (%v)", e.Tendered, e.Stuffings, err)
	}
	// V2.123: handed to the airline whole, its packs are tendered, and the carrier's evidence on it counts
	got.Tenders[1].HandedOverAt = time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	got.Tenders[1].Offloaded = 4
	got.Tenders[1].Flights = []phyapi.FlightPieces{{Transport: "MU587/02DEC", Offloaded: 4}}
	e, err = Evidence{PHY: evidenceStub{got: got}}.Evidence(context.Background(), "T", "SH-1", "C-1", true)
	if err != nil || e.Tendered.Packs != 6 || e.Tendered.GrossWeight != kg(300) || e.Offloaded != 4 {
		t.Fatalf("a ULD handed over: tendered %+v, offloaded %d (%v)", e.Tendered, e.Offloaded, err)
	}
}

// V2.130 (八.6e): a completed ULD is relayed for AIR's master before its hand-over, a share that rounds to zero without
// its unit (the review's M1); packs on a ULD being built are counted apart, never loose.
func TestCompletedULDsAndPacksOnOpenOnesAreRelayed(t *testing.T) {
	kg := func(n int64) kernel.Quantity { return kernel.Quantity{Unit: "KGM", Amount: n} }
	got := phyapi.PhysicalLoadEvidence{TenantID: "T", ShipmentID: "SH-1", Tenders: []phyapi.TenderEvidence{
		{ExecutionID: "X-B", ConsolidationID: "C-1", Kind: phyapi.ExecutionBuildUp, State: phyapi.ExecutionClosed, LoadUnitNo: 1, LoadUnitType: "PMC",
			LoadedPacks: 1, GrossWeight: kg(50), Volume: kernel.Quantity{Unit: "MTQ", Amount: 0}, ULD: &phyapi.TenderULD{Number: "PMC12345MU",
				Type: "PMC", Owner: "AIRLINE", TareKg: 110, NetsKg: 15, GrossKg: 425, CargoKg: 300, ChargeableKg: 300, WeightCovers: true, Pieces: 6,
				CompletionNo: 1}},
		{ExecutionID: "X-C", ConsolidationID: "C-1", Kind: phyapi.ExecutionBuildUp, State: phyapi.ExecutionLoading, LoadUnitNo: 2, LoadUnitType: "PMC",
			LoadedPacks: 3, GrossWeight: kg(150)},
	}}
	e, err := Evidence{PHY: evidenceStub{got: got}}.Evidence(context.Background(), "T", "SH-1", "C-1", true)
	if err != nil || len(e.ULDs) != 1 || e.ULDs[0].HousePieces != 1 || e.ULDs[0].HouseVolume != (kernel.Quantity{}) || e.ULDs[0].HouseWeight != kg(50) ||
		e.OpenULDPacks != 3 || e.Tendered.Packs != 0 {
		t.Fatalf("the ULDs %+v, open %d, tendered %+v (%v)", e.ULDs, e.OpenULDPacks, e.Tendered, err)
	}
}
