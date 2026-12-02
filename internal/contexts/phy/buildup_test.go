package phy

import (
	"errors"
	"testing"
	"time"

	"go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	"go.idp.xyz/idp-cargo/internal/contexts/phy/internal/application"
	"go.idp.xyz/idp-cargo/internal/contexts/phy/internal/domain"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// TestABuildUpEmitsThePublishedEventTypes runs a build-up from its opening to its completion: every event is a type
// package api publishes, the completion is the execution's close, and the view carries the build-up's records.
func TestABuildUpEmitsThePublishedEventTypes(t *testing.T) {
	loc := func(code string) kernel.LocationCode { return kernel.LocationCode{Scheme: kernel.UNLOCODE, Code: code} }
	kg := kernel.Quantity{Unit: "KGM", Amount: 300}
	route := domain.Route{Origin: loc("CNPVG"), Destination: loc("USJFK"), OriginIATA: "PVG", DestinationIATA: "JFK", LocationEdition: "E1"}
	intent := domain.LoadIntent{ShipmentID: "SH-1", Revision: 2, Status: domain.IntentPlanned, PlanVersion: 1, LegalEntityID: "LE", Mode: domain.ModeAir,
		Route: route, DepartureWindow: kernel.ValidityInterval{From: at, Until: at.Add(96 * time.Hour)}, Scope: domain.CargoScope{Packs: 6, GrossWeight: kg},
		Parts: []domain.Part{{ObligationID: "OB-1", ObligationVersion: 1, OrderID: "O-1", Packs: 6, PackageType: "CT", GrossWeight: kg}}, ConsolidationID: "C-1"}
	ev := func(ref string) domain.Evidence {
		return domain.Evidence{Source: "WMS", Reference: ref, OccurredAt: at}
	}
	warehouse := domain.Facility{Location: loc("CNPVG"), Code: "WH-1"}
	c, err := domain.CreateConsolidation("T", "C-1", domain.ModeAir, domain.KindAirConsol, "LE", route, at.Add(72*time.Hour), at.Add(48*time.Hour), "ops", at)
	if err != nil {
		t.Fatal(err)
	}
	plan := domain.ULDPlan{Type: "PMC", Deck: domain.DeckMain, Edition: "EQUIPMENT-2026-12-S2", AirlinePartyID: "airline-mu", AirlineVersion: 1,
		Figures: []domain.ULDFigure{{Source: domain.ULDSourceAirline, Figure: "MAX_GROSS_KG", Scope: "MAIN_DECK", Value: 6804, Reference: "v1", Verified: true}}}
	if _, err = c.PlanULD(plan, "ops", at); err != nil {
		t.Fatal(err)
	}
	m, _ := domain.NewMembership("T", "SH-1")
	lot, err := domain.ReceiveCargo("T", "L-1", warehouse, intent, domain.ReceiptLine{Packs: 6, PackageType: "CT", Condition: domain.ConditionGood,
		Evidence: ev("R-1")}, "ops", at)
	if err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(m.Attach(c, intent, "ops", at), c.Close(make([]domain.CargoScope, 1), at, "", "ops", at),
		lot.Measure(domain.Measurement{GrossWeight: kg, Method: domain.MethodScale, Evidence: ev("M-1")}, "ops", at), lot.Complete(intent, "ops", at),
		lot.Screen(domain.Screening{Outcome: domain.ScreeningPassed, Screener: "PVG", Method: "XRAY", Reference: "SC-1", Evidence: ev("SC-1")}, "ops", at)); err != nil {
		t.Fatal(err)
	}
	x, err := domain.OpenBuildUp("T", "X-B", c, 1, warehouse, false, time.Time{}, "ops", at)
	if err != nil {
		t.Fatal(err)
	}
	entry, _ := m.Live()
	if err = errors.Join(x.Start("ops", at), x.Load(domain.LoadLine{Packs: 6, Evidence: ev("B-1")}, c, lot, entry, domain.LotLoad{}, 0, "ops", at)); err != nil {
		t.Fatal(err)
	}
	lots := map[domain.CargoLotID]domain.BuildUpLot{"L-1": domain.BuildUpLotOf(lot)}
	if _, err = x.RecordBuildUp(c, domain.BuildUpULD{Number: "PMC12345MU", Owner: domain.ULDOwnerAirline, TareKg: 110, NetsKg: 15}, "ops", at); err != nil {
		t.Fatal(err)
	}
	if _, err = x.RecordServiceabilityCheck(true, "", ev("SVC-1"), "ops", at); err != nil {
		t.Fatal(err)
	}
	no, err := x.WeighBuildUp(460, "SCALE-1", ev("T-1"), domain.WeighingTolerance{BasisPoints: 200, FloorKg: 5, Version: 1}, lots, "ops", at)
	if err != nil {
		t.Fatal(err)
	}
	tag := ev("TAG-1")
	tag.Source = "PHOTO"
	if err = errors.Join(x.AcceptBuildUpWeighing(no, "the shipper's pallets", "sup", at),
		x.CompleteBuildUp(c, domain.CompletionInput{ContourPassed: true, Contour: "Q7", PositionPending: true, TagDestination: "JFK", Tag: tag},
			domain.BookingUse{}, lots, "ops", at)); err != nil {
		t.Fatal(err)
	}
	published := map[string]bool{api.LoadExecutionOpened: true, api.LoadingStarted: true, api.CargoLoaded: true, api.BuildUpULDRecorded: true,
		api.ServiceabilityCheckRecorded: true, api.BuildUpWeighed: true, api.BuildUpWeighingAccepted: true, api.LoadExecutionClosed: true}
	emitted := map[string]bool{}
	for _, e := range x.Pending() {
		if !published[e.Type] {
			t.Errorf("event type %s is not published by package api", e.Type)
		}
		emitted[e.Type] = true
		if e.Type == api.BuildUpWeighed && (e.ItemNo != 1 || e.Reason != "WEIGHT_DISCREPANCY") {
			t.Errorf("the weighing's event: %+v", e)
		}
	}
	if len(emitted) != len(published) {
		t.Fatalf("emitted %v, published %v", emitted, published)
	}
	v := executionView(application.ExecutionRead{Execution: x, Revision: 9})
	b := v.BuildUp
	if v.Kind != api.ExecutionBuildUp || v.CloseEvidence.Source != api.EvidenceULDTag || v.CloseEvidence.Reference != "PMC12345MU" || b == nil ||
		len(b.ULDs) != 1 || len(b.Checks) != 1 || len(b.Weighings) != 1 || !b.Weighings[0].Variance || b.Weighings[0].AcceptedBy != "sup" ||
		b.Completion == nil || b.Completion.CargoKg != 335 || b.Completion.LimitKg != 6804 || b.Completion.LimitSource != "AIRLINE" ||
		!b.Completion.PositionPending {
		t.Fatalf("the view: %+v %+v", v, b)
	}
	if tender := executionView(application.ExecutionRead{Execution: mustTender(t, c), Revision: 1}); tender.BuildUp != nil {
		t.Fatal("a tender has no build-up records")
	}
}

func mustTender(t *testing.T, c *domain.Consolidation) *domain.LoadExecution {
	t.Helper()
	x, err := domain.OpenLoadExecution("T", "X-T", c, domain.ExecutionTender, domain.Facility{Location: kernel.LocationCode{Scheme: kernel.UNLOCODE,
		Code: "CNPVG"}, Code: "T1"}, "ops", at)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

func TestBuildUpRefusalsAreRejections(t *testing.T) {
	for _, cause := range []error{domain.ErrInvalidBuildUp, domain.ErrBuildUpIncomplete, domain.ErrKindNotBuiltUp} {
		if got := classify(cause); !errors.Is(got, api.ErrRejected) {
			t.Errorf("%v: %v", cause, got)
		}
	}
}
