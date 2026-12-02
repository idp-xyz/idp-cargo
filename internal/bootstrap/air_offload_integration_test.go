//go:build integration

package bootstrap

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	airmodule "go.idp.xyz/idp-cargo/internal/contexts/air"
	airapi "go.idp.xyz/idp-cargo/internal/contexts/air/api"
	bookmodule "go.idp.xyz/idp-cargo/internal/contexts/book"
	commod "go.idp.xyz/idp-cargo/internal/contexts/com"
	comapi "go.idp.xyz/idp-cargo/internal/contexts/com/api"
	fulmodule "go.idp.xyz/idp-cargo/internal/contexts/ful"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	phymodule "go.idp.xyz/idp-cargo/internal/contexts/phy"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// offloadDay is houses A and B of C-1, 6 cartons each, received, tendered under MAWB 781-12345675 with HAWBs in AM-1,
// and the airline's first day: 10 depart on MU587/01DEC, 2 of A are offloaded.
type offloadDay struct {
	t        *testing.T
	ctx      context.Context
	platform *Platform
	tenant   string
	at       time.Time
	departs  time.Time
	contexts slice
	com      *commod.Module
	ful      *fulmodule.Module
	phy      *phymodule.Module
	book     *bookmodule.Module
	air      *airmodule.Module
	before   airapi.AirMovement
}

func newOffloadDay(t *testing.T, prefix string) *offloadDay {
	t.Helper()
	ctx := context.Background()
	platform := openPlatform(t)
	orgModule, err := platform.ORG(allowAll{})
	if err != nil {
		t.Fatal(err)
	}
	rateModule, err := platform.RATE(orgModule, allowAll{}, marginFloor(2000))
	if err != nil {
		t.Fatal(err)
	}
	comModule, err := platform.COM(orgModule, rateModule, allowAll{})
	if err != nil {
		t.Fatal(err)
	}
	fulModule, phyModule, err := platform.FULAndPHY(comModule, allowAll{}, allowAll{})
	if err != nil {
		t.Fatal(err)
	}
	bookModule, err := platform.BOOK(orgModule, allowAll{})
	if err != nil {
		t.Fatal(err)
	}
	airModule, err := platform.AIR(bookModule, fulModule, allowAll{})
	if err != nil {
		t.Fatal(err)
	}
	tenant := uniqueTenant(prefix)
	seedORG(t, platform, tenant, "party-a", "party-b", "airline-mu")
	at := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Microsecond)
	d := &offloadDay{t: t, ctx: ctx, platform: platform, tenant: tenant, at: at, departs: at.Add(72 * time.Hour), com: comModule, ful: fulModule, phy: phyModule,
		book: bookModule, air: airModule}
	d.contexts = slice{org: orgModule, rate: rateModule, com: comModule, ful: fulModule, tenant: tenant, at: at, departs: d.departs}

	// A and B in C-1, recorded in FUL, with HAWBs under the booking's MAWB; received, weighed, screened
	d.contexts.planAir(t, "party-a", "A")
	d.contexts.planAir(t, "party-b", "B")
	d.consolidation("C-1", d.departs.Add(6*time.Hour), 8)
	for _, s := range []string{"SH-A", "SH-B"} {
		d.must(phyModule.AttachHouse(ctx, phyapi.AttachHouse{CommandID: "attach-" + s, TenantID: tenant, ActorID: "ops-1", ConsolidationID: "C-1",
			ShipmentID: s, OccurredAt: d.hours(9)}))
		record(t, ctx, fulModule, tenant, "ful-attach-"+s, s, "C-1", 3, d.hours(9))
	}
	d.contexts.airline(t)
	d.contexts.bookAir(t, bookModule, "BK-1", "C-1", "781-12345675", d.departs.Add(6*time.Hour))
	if _, err = airModule.OpenAirMovement(ctx, airapi.OpenAirMovement{CommandID: "open", TenantID: tenant, ActorID: "ops-1", MovementID: "AM-1",
		ConsolidationID: "C-1", BookingID: "BK-1", OccurredAt: d.hours(12)}); err != nil {
		t.Fatal(err)
	}
	if _, err = airModule.RegisterHawbSeries(ctx, airapi.RegisterHawbSeries{CommandID: "series", TenantID: tenant, ActorID: "ops-1", LegalEntityID: "LE",
		Template: "SHA{seq:7}", FirstNumber: 1, OccurredAt: d.hours(12)}); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"SH-A", "SH-B"} {
		d.associate("AM-1", s, 13)
	}
	if d.before, err = airModule.GetAirMovement(ctx, airapi.GetAirMovement{TenantID: tenant, MovementID: "AM-1"}); err != nil {
		t.Fatal(err)
	}
	for _, lot := range []struct{ id, shipment string }{{"L-A", "SH-A"}, {"L-B", "SH-B"}} {
		d.receive(lot.id, lot.shipment, 6, 300, "GRN-"+lot.id, 14)
	}

	// cut-off and tender of the twelve cartons; the first day
	d.must(phyModule.CloseConsolidation(ctx, phyapi.CloseConsolidation{CommandID: "close", TenantID: tenant, ActorID: "ops-1", ConsolidationID: "C-1",
		ExpectedRevision: 1, OccurredAt: d.hours(18)}))
	d.tender("X-1", "C-1", []string{"L-A", "L-B"}, 19)
	d.carrier("X-1", "dep-1", phyapi.CarrierDeparted, "", 10, "MU587/01DEC", 20)
	d.carrier("X-1", "ofld-1", phyapi.CarrierOffloaded, "SH-A", 2, "MU587/01DEC", 20)
	return d
}

// raw runs statements as the application role in one transaction of the tenant, as a writer outside the commands would.
func (d *offloadDay) raw(sqls ...string) error {
	d.t.Helper()
	db, err := d.platform.newDB()
	if err != nil {
		d.t.Fatal(err)
	}
	return (bento.TenantTransactor{DB: db, Tenant: d.tenant}).WithinTransaction(d.ctx, func(txCtx context.Context) error {
		e, err := db.RequireExecutor(txCtx)
		if err != nil {
			return err
		}
		for _, sql := range sqls {
			if _, err = e.Exec(txCtx, sql, d.tenant); err != nil {
				return err
			}
		}
		return nil
	})
}

func (d *offloadDay) hours(h int) time.Time { return d.at.Add(time.Duration(h) * time.Hour) }

func (d *offloadDay) must(r phyapi.Receipt, err error) phyapi.Receipt {
	d.t.Helper()
	if err != nil {
		d.t.Fatal(err)
	}
	return r
}

func (d *offloadDay) evidence(source, ref string, h int) phyapi.Evidence {
	return phyapi.Evidence{Source: source, Reference: ref, OccurredAt: d.hours(h)}
}

func (d *offloadDay) consolidation(id string, departs time.Time, h int) {
	d.t.Helper()
	d.must(d.phy.CreateConsolidation(d.ctx, phyapi.CreateConsolidation{CommandID: "consol-" + id, TenantID: d.tenant, ActorID: "ops-1", ConsolidationID: id,
		Mode: phyapi.ModeAir, Kind: phyapi.KindAirConsol, OperatingLegalEntityID: "LE", Origin: iataCode("PVG"), Destination: iataCode("JFK"),
		PlannedDeparture: departs, HouseCutOff: departs.Add(-12 * time.Hour), OccurredAt: d.hours(h)}))
}

func (d *offloadDay) associate(movement, shipment string, h int) airapi.Receipt {
	d.t.Helper()
	m, err := d.air.GetAirMovement(d.ctx, airapi.GetAirMovement{TenantID: d.tenant, MovementID: movement})
	if err != nil {
		d.t.Fatal(err)
	}
	r, err := d.air.AssociateHouseWaybill(d.ctx, airapi.AssociateHouseWaybill{CommandID: "hawb-" + shipment, TenantID: d.tenant, ActorID: "ops-1",
		MovementID: movement, ExpectedRevision: m.Revision, ShipmentID: shipment, OccurredAt: d.hours(h)})
	if err != nil {
		d.t.Fatal(err)
	}
	return r
}

func (d *offloadDay) origin() phyapi.Facility {
	c, err := d.phy.GetConsolidation(d.ctx, phyapi.GetConsolidation{TenantID: d.tenant, ConsolidationID: "C-1"})
	if err != nil {
		d.t.Fatal(err)
	}
	return phyapi.Facility{Location: c.Current.Origin, Code: "SHA-WH1"}
}

func (d *offloadDay) receive(lot, shipment string, packs, kg int64, grn string, h int) {
	d.t.Helper()
	ctx, tenant := d.ctx, d.tenant
	d.must(d.phy.ReceiveCargo(ctx, phyapi.ReceiveCargo{CommandID: "rcv-" + lot, TenantID: tenant, ActorID: "wh-1", LotID: lot,
		ShipmentID: shipment, Facility: d.origin(), Packs: packs, PackageType: "CT", Condition: phyapi.ConditionGood,
		Evidence: d.evidence("WMS", grn, h), OccurredAt: d.hours(h)}))
	d.must(d.phy.RecordCargoMeasurement(ctx, phyapi.RecordCargoMeasurement{CommandID: "weigh-" + lot, TenantID: tenant, ActorID: "wh-1",
		LotID: lot, ExpectedRevision: 1, GrossWeight: kernel.Quantity{Unit: "KGM", Amount: kg}, Method: phyapi.MethodScale,
		Evidence: d.evidence("SCALE-3", "W-"+lot, h), OccurredAt: d.hours(h)}))
	d.must(d.phy.RecordScreeningResult(ctx, phyapi.RecordScreeningResult{CommandID: "screen-" + lot, TenantID: tenant, ActorID: "wh-1",
		LotID: lot, ExpectedRevision: 2, Outcome: phyapi.ScreeningPassed, Screener: "PVG cargo security station", Method: "XRAY",
		Reference: "AQ-" + lot, Evidence: d.evidence("PVG-SECURITY", "AQ-"+lot, h), OccurredAt: d.hours(h)}))
	d.must(d.phy.CompleteReceipt(ctx, phyapi.CompleteReceipt{CommandID: "complete-" + lot, TenantID: tenant, ActorID: "wh-1", LotID: lot,
		ExpectedRevision: 3, OccurredAt: d.hours(h + 1)}))
}

func (d *offloadDay) execution(id string) phyapi.LoadExecution {
	d.t.Helper()
	x, err := d.phy.GetLoadExecution(d.ctx, phyapi.GetLoadExecution{TenantID: d.tenant, ExecutionID: id})
	if err != nil {
		d.t.Fatal(err)
	}
	return x
}

func (d *offloadDay) tender(id, consolidation string, lots []string, h int) {
	d.t.Helper()
	terminal := phyapi.Facility{Location: d.origin().Location, Code: "PVG-EASTERN"}
	d.must(d.phy.OpenLoadExecution(d.ctx, phyapi.OpenLoadExecution{CommandID: "tender-" + id, TenantID: d.tenant, ActorID: "ops-1", ExecutionID: id,
		ConsolidationID: consolidation, Kind: phyapi.ExecutionTender, Facility: terminal, OccurredAt: d.hours(h)}))
	d.must(d.phy.StartLoading(d.ctx, phyapi.StartLoading{CommandID: "start-" + id, TenantID: d.tenant, ActorID: "ops-1", ExecutionID: id, ExpectedRevision: 1,
		OccurredAt: d.hours(h)}))
	for _, lot := range lots {
		var packs int64
		lots, err := d.phy.GetCargoLot(d.ctx, phyapi.GetCargoLot{TenantID: d.tenant, LotID: lot})
		if err != nil {
			d.t.Fatal(err)
		}
		packs = lots.ReceivedPacks
		d.must(d.phy.RecordCargoLoaded(d.ctx, phyapi.RecordCargoLoaded{CommandID: "load-" + lot, TenantID: d.tenant, ActorID: "ops-1", ExecutionID: id,
			ExpectedRevision: d.execution(id).Revision, LotID: lot, Packs: packs, Evidence: d.evidence("TRUCK-APP", "DLV-"+lot, h), OccurredAt: d.hours(h)}))
	}
	d.must(d.phy.CloseLoadExecution(d.ctx, phyapi.CloseLoadExecution{CommandID: "tender-receipt-" + id, TenantID: d.tenant, ActorID: "ops-1", ExecutionID: id,
		ExpectedRevision: d.execution(id).Revision, Evidence: d.evidence("PVG-EASTERN", "JJD-"+id, h), OccurredAt: d.hours(h)}))
}

func (d *offloadDay) carrier(execution, command, fact, shipment string, pieces int64, flight string, h int) {
	d.t.Helper()
	d.must(d.phy.RecordCarrierLoadEvidence(d.ctx, phyapi.RecordCarrierLoadEvidence{CommandID: command, TenantID: d.tenant, ActorID: "ops-1",
		ExecutionID: execution, ExpectedRevision: d.execution(execution).Revision, Fact: fact, ShipmentID: shipment, Pieces: pieces, Transport: flight,
		Evidence: d.evidence("MU-CARGO", "FSU-"+command, h), OccurredAt: d.hours(h)}))
}

// fulTakes records PHY's latest evidence of a shipment in FUL and returns FUL's execution of it.
func (d *offloadDay) fulTakes(s string, h int) fulapi.ShipmentExecution {
	d.t.Helper()
	e := d.fulExecution(s)
	if _, err := d.ful.RecordVerifiedLoadEvidence(d.ctx, fulapi.RecordVerifiedLoadEvidence{CommandID: "ful-evidence-" + s + "-" + string(rune('a'+h)),
		TenantID: d.tenant, ActorID: "ops-1", ShipmentID: s, ExpectedRevision: e.Revision, OccurredAt: d.hours(h)}); err != nil {
		d.t.Fatal(err)
	}
	return d.fulExecution(s)
}

func (d *offloadDay) fulExecution(s string) fulapi.ShipmentExecution {
	d.t.Helper()
	e, err := d.ful.GetShipmentExecution(d.ctx, fulapi.GetShipmentExecution{TenantID: d.tenant, ShipmentID: s})
	if err != nil {
		d.t.Fatal(err)
	}
	return e
}

func (d *offloadDay) awaiting() []fulapi.PiecesAwaitingFlight {
	d.t.Helper()
	got, err := d.ful.ListPiecesAwaitingFlight(d.ctx, fulapi.ListPiecesAwaitingFlight{TenantID: d.tenant, ConsolidationID: "C-1"})
	if err != nil {
		d.t.Fatal(err)
	}
	return got
}

func (d *offloadDay) offload(execution string) int {
	d.t.Helper()
	for _, x := range d.execution(execution).Discrepancies {
		if x.Kind == "OFFLOADED" && x.Resolution == "" {
			return x.DiscrepancyNo
		}
	}
	d.t.Fatalf("no open offload in %s", execution)
	return 0
}

// The owner's scenario 1 of stage 4 (验收标准_阶段4_执行中的异常.md; V2.111), with every context on PostgreSQL: the
// airline flies the 2 offloaded cartons of A on MU587 of the next day under the same master. FUL shows A partly
// departed with 2 awaiting a later flight, on its work list, then departed on two flights; PHY reconciles C-1 once the
// offload is accepted; the master and both HAWBs stay as they were.
func TestTheAirlineFliesTheOffloadedPiecesOnTheNextFlightWithEveryContext(t *testing.T) {
	d := newOffloadDay(t, "cargo-offload-")
	a := d.fulTakes("SH-A", 21)
	if a.ExecutionStatus != fulapi.ExecutionPartiallyDeparted || a.DepartedPacks != 4 || a.AwaitingLaterFlight != 2 || len(a.Flights) != 1 ||
		a.Flights[0] != (fulapi.FlightPieces{Transport: "MU587/01DEC", Departed: 4, Offloaded: 2}) {
		t.Fatalf("A after the first day: %+v", a)
	}
	if b := d.fulTakes("SH-B", 21); b.ExecutionStatus != fulapi.ExecutionDeparted || b.DepartedPacks != 6 || b.AwaitingLaterFlight != 0 {
		t.Fatalf("B after the first day: %+v", b)
	}
	if got := d.awaiting(); len(got) != 1 || got[0].ShipmentID != "SH-A" || got[0].Pieces != 2 || got[0].ConsolidationID != "C-1" {
		t.Fatalf("the work list after the first day: %+v", got)
	}
	if _, err := d.phy.ReconcileConsolidation(d.ctx, phyapi.ReconcileConsolidation{CommandID: "reconcile-early", TenantID: d.tenant, ActorID: "ops-1",
		ConsolidationID: "C-1", ExpectedRevision: 2, OccurredAt: d.hours(21)}); err == nil {
		t.Fatal("C-1 reconciled with the offload open")
	}

	// the next day: the 2 of A depart on MU587/02DEC, reported for the master
	d.carrier("X-1", "dep-2", phyapi.CarrierDeparted, "", 2, "MU587/02DEC", 44)
	a = d.fulTakes("SH-A", 45)
	want := []fulapi.FlightPieces{{Transport: "MU587/01DEC", Departed: 4, Offloaded: 2}, {Transport: "MU587/02DEC", Departed: 2}}
	if a.ExecutionStatus != fulapi.ExecutionDeparted || a.DepartedPacks != 6 || a.AwaitingLaterFlight != 0 || len(a.Flights) != 2 || a.Flights[0] != want[0] ||
		a.Flights[1] != want[1] {
		t.Fatalf("A after the next day: %+v", a)
	}
	if got := d.awaiting(); len(got) != 0 {
		t.Fatalf("the work list after the next day: %+v", got)
	}

	// PHY: the offload accepted, C-1 reconciles; the master and both HAWBs are as they were
	d.must(d.phy.ResolveLoadingDiscrepancy(d.ctx, phyapi.ResolveLoadingDiscrepancy{CommandID: "accept-offload", TenantID: d.tenant, ActorID: "ops-1",
		ExecutionID: "X-1", ExpectedRevision: d.execution("X-1").Revision, DiscrepancyNo: d.offload("X-1"), Resolution: phyapi.ResolvedByAccepted,
		Reason: "the airline flew the 2 cartons on MU587/02DEC under the same master", OccurredAt: d.hours(45)}))
	d.must(d.phy.ReconcileConsolidation(d.ctx, phyapi.ReconcileConsolidation{CommandID: "reconcile", TenantID: d.tenant, ActorID: "ops-1",
		ConsolidationID: "C-1", ExpectedRevision: 2, OccurredAt: d.hours(46)}))
	if c, err := d.phy.GetConsolidation(d.ctx, phyapi.GetConsolidation{TenantID: d.tenant, ConsolidationID: "C-1"}); err != nil || c.State != phyapi.StateReconciled {
		t.Fatalf("C-1: %+v %v", c, err)
	}
	after, err := d.air.GetAirMovement(d.ctx, airapi.GetAirMovement{TenantID: d.tenant, MovementID: "AM-1"})
	if err != nil || after.MAWB != d.before.MAWB || len(after.Houses) != 2 || after.Houses[0].HAWB != d.before.Houses[0].HAWB ||
		after.Houses[1].HAWB != d.before.Houses[1].HAWB || after.CapacityVersion != d.before.CapacityVersion {
		t.Fatalf("the master and its houses: %+v %v", after, err)
	}
}

// The owner's scenario 2 of stage 4, its physical side and the documents (V2.112), with every context on PostgreSQL: the
// airline's next flight is full, so the forwarder takes the 2 offloaded cartons of A back from the terminal and sends
// them on another master. FUL cuts A to the 4 that flew and plans the 2 as shipment A-2 of the same order; PHY refreshes
// A in the closed C-1 to its 4 loaded cartons, so that C-1 reconciles; A-2 is received again, attached to C-2, tendered
// and flown under MAWB 781-23456786 with a HAWB of its own; AIR keeps A's HAWB under the first master, at 4 pieces.
func TestTheOffloadedPiecesAreReplannedOnAnotherMasterWithEveryContext(t *testing.T) {
	d := newOffloadDay(t, "cargo-replan-")
	ctx, tenant := d.ctx, d.tenant
	kg := func(n int64) kernel.Quantity { return kernel.Quantity{Unit: "KGM", Amount: n} }

	// the forwarder takes the 2 cartons back from the terminal
	var lineA int
	for _, l := range d.execution("X-1").Lines {
		if l.ShipmentID == "SH-A" {
			lineA = l.LineNo
		}
	}
	d.must(d.phy.RecordCargoUnloaded(ctx, phyapi.RecordCargoUnloaded{CommandID: "take-back", TenantID: tenant, ActorID: "ops-1", ExecutionID: "X-1",
		ExpectedRevision: d.execution("X-1").Revision, LineNo: lineA, Packs: 2, Reason: phyapi.ReversalOffloadedByForwarder,
		Evidence: d.evidence("PVG-EASTERN", "RELEASE-2CT", 22), OccurredAt: d.hours(22)}))

	// PHY's cost basis tells FIN what of A was taken back from the moment it is (V2.113), with nobody's cut yet, and
	// nothing of B
	houseA := func() phyapi.HouseCostBasis {
		basis, err := d.phy.GetPhysicalCostBasis(ctx, phyapi.GetPhysicalCostBasis{TenantID: tenant, ConsolidationID: "C-1"})
		if err != nil {
			t.Fatal(err)
		}
		var a phyapi.HouseCostBasis
		for _, h := range basis.Houses {
			if h.ShipmentID == "SH-A" {
				a = h
			} else if h.TakenBack != nil {
				t.Fatalf("%s in the cost basis: %+v", h.ShipmentID, h.TakenBack)
			}
		}
		return a
	}
	if a := houseA(); a.TakenBack == nil || a.TakenBack.Packs != 2 || a.TakenBack.GrossWeight.Unit != "GRM" || a.TakenBack.GrossWeight.Amount <= 0 ||
		len(a.TakenBack.TakenBy) != 1 || a.TakenBack.TakenBy[0] != "ops-1" || !a.TakenBack.LastAt.Equal(d.hours(22)) || a.TakenBack.CutBy != "" || a.Packs != 6 || a.LoadedPacks != 4 {
		t.Fatalf("A after the take-back: %+v %+v", a, a.TakenBack)
	}

	// PHY's closed C-1 does not take A's plan before FUL cuts it, nor a plan other than what is loaded
	refresh := func(command string, h int) error {
		m, err := d.phy.GetConsolMembership(ctx, phyapi.GetConsolMembership{TenantID: tenant, ShipmentID: "SH-A"})
		if err != nil {
			t.Fatal(err)
		}
		_, err = d.phy.RefreshHouseIntent(ctx, phyapi.RefreshHouseIntent{CommandID: command, TenantID: tenant, ActorID: "ops-1", ConsolidationID: "C-1",
			ShipmentID: "SH-A", ExpectedMembershipRevision: m.Revision, OccurredAt: d.hours(h)})
		return err
	}
	if err := refresh("refresh-early", 22); err == nil {
		t.Fatal("A refreshed before FUL cut its plan")
	}

	// FUL: A cut to the 4 that flew; A-2 of the same order, its 2 cartons, on a flight of the next day
	a := d.fulExecution("SH-A")
	if _, err := d.ful.ChangeShipmentPart(ctx, fulapi.ChangeShipmentPart{CommandID: "cut-A", TenantID: tenant, ActorID: "planner-1", ShipmentID: "SH-A",
		ExpectedRevision: a.Revision, ObligationID: "OB-A", ObligationVersion: 1, Packs: 4, GrossWeight: kg(200),
		Reason: "2 cartons offloaded by the airline; re-planned on another master", OccurredAt: d.hours(23)}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ful.ConfirmShipmentPlan(ctx, fulapi.ConfirmShipmentPlan{CommandID: "reconfirm-A", TenantID: tenant, ActorID: "planner-2", ShipmentID: "SH-A",
		ExpectedRevision: d.fulExecution("SH-A").Revision, OccurredAt: d.hours(23)}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.com.ReserveObligationForFulfillment(ctx, comapi.ReserveObligationForFulfillment{CommandID: "reserve-A2", TenantID: tenant,
		ActorID: "fulfilment", ObligationID: "OB-A", ObligationVersion: 1, ShipmentID: "SH-A2", OccurredAt: d.hours(23)}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ful.CreateShipmentFromObligation(ctx, fulapi.CreateShipmentFromObligation{CommandID: "create-A2", TenantID: tenant, ActorID: "planner-1",
		ShipmentID: "SH-A2", ObligationID: "OB-A", ObligationVersion: 1, OccurredAt: d.hours(23)}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ful.AmendShipmentPlan(ctx, fulapi.AmendShipmentPlan{CommandID: "plan-A2", TenantID: tenant, ActorID: "planner-1", ShipmentID: "SH-A2",
		ExpectedRevision: 1, TransportMode: fulapi.ModeAir, Origin: iataCode("PVG"), Destination: iataCode("JFK"),
		DepartureWindow: kernel.ValidityInterval{From: d.departs, Until: d.departs.Add(48 * time.Hour)}, Reason: "the rest of A on another master",
		OccurredAt: d.hours(23)}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ful.ConfirmShipmentPlan(ctx, fulapi.ConfirmShipmentPlan{CommandID: "confirm-A2", TenantID: tenant, ActorID: "planner-2", ShipmentID: "SH-A2",
		ExpectedRevision: 2, OccurredAt: d.hours(23)}); err != nil {
		t.Fatal(err)
	}
	if p, err := d.ful.GetShipmentPlanSnapshotV2(ctx, fulapi.GetShipmentPlanSnapshot{TenantID: tenant, ShipmentID: "SH-A2"}); err != nil || p.Packs != 2 ||
		p.GrossWeight != kg(100) {
		t.Fatalf("A-2 plans the 2 cartons left of the order: %+v %v", p, err)
	}

	// PHY: A refreshed in the closed C-1 to its 4 cartons still loaded; FUL records the new entry; the offload accepted,
	// C-1 reconciles and A's lot closes with the 2 cartons accounted for by FUL
	if err := refresh("refresh-A", 24); err != nil {
		t.Fatalf("A refreshed to what flew: %v", err)
	}
	record(t, ctx, d.ful, tenant, "ful-refresh-A", "SH-A", "C-1", d.fulExecution("SH-A").Revision, d.hours(24))
	m, err := d.phy.GetConsolMembership(ctx, phyapi.GetConsolMembership{TenantID: tenant, ShipmentID: "SH-A"})
	if err != nil || !m.Live || m.Entry.Packs != 4 || m.Entry.Start != "REFRESHED" || m.Entry.ConsolidationID != "C-1" {
		t.Fatalf("A's membership: %+v %v", m, err)
	}
	// the database keeps the closed C-1's houses frozen but for this refresh (phy/000010)
	end := func(shipment string) string {
		return `UPDATE cargo_phy.membership_entry SET end_kind='REFRESHED', ended_by='rogue', ended_at=now(), end_entered_at=now(), successor_no=entry_no+1
          WHERE tenant_id=$1 AND shipment_id='` + shipment + `' AND ended_at IS NULL`
	}
	successor := func(consolidation, packs, predecessor string) string {
		return `INSERT INTO cargo_phy.membership_entry (tenant_id,shipment_id,stage,entry_no,consolidation_id,start_kind,predecessor_no,ful_revision,
              plan_version,packs,gross_weight_unit,gross_weight,attached_by,attached_at,entered_at)
              SELECT tenant_id,shipment_id,stage,entry_no+1,` + consolidation + `,'REFRESHED',` + predecessor + `,ful_revision+1,plan_version+1,` + packs + `,
                gross_weight_unit,gross_weight,'rogue',now(),now()
              FROM cargo_phy.membership_entry WHERE tenant_id=$1 AND shipment_id='SH-A' AND end_kind='REFRESHED' AND ended_by='rogue'`
	}
	d.consolidation("C-9", d.departs.Add(30*time.Hour), 24)
	for _, tc := range []struct {
		why         string
		constraints []string
		sqls        []string
	}{
		{"a house with nothing taken back stays frozen", []string{"membership_entry_frozen"}, []string{end("SH-B")}},
		{"a refresh plans fewer packs than the entry it continues", []string{"membership_entry_closed_refresh"},
			[]string{end("SH-A"), successor("consolidation_id", "packs", "entry_no")}},
		{"a refresh plans exactly the packs still loaded", []string{"membership_entry_closed_refresh"},
			[]string{end("SH-A"), successor("consolidation_id", "packs+1", "entry_no")}},
		{"an entry ended as REFRESHED has its successor", []string{"membership_entry_successor_present"}, []string{end("SH-A")}},
		{"a refresh is continued in the same consolidation", []string{"membership_entry_successor_present"},
			[]string{end("SH-A"), successor("'C-9'", "packs-1", "entry_no")}},
		{"a refresh continues the entry that names it", []string{"membership_entry_closed_refresh", "membership_entry_successor_present"},
			[]string{end("SH-A"), successor("consolidation_id", "packs", "1")}},
	} {
		var pgErr *pgconn.PgError
		if err := d.raw(tc.sqls...); !errors.As(err, &pgErr) || pgErr.Code != "23514" || !slices.Contains(tc.constraints, pgErr.ConstraintName) {
			t.Errorf("%s: %v, want one of %v", tc.why, err, tc.constraints)
		}
	}
	// and who cut A to what flew, once it is (V2.113)
	if a := houseA(); a.TakenBack == nil || a.TakenBack.Packs != 2 || a.TakenBack.CutBy != "ops-1" || !a.TakenBack.CutAt.Equal(d.hours(24)) || a.Packs != 4 {
		t.Fatalf("A after the cut: %+v %+v", a, a.TakenBack)
	}
	d.must(d.phy.ResolveLoadingDiscrepancy(ctx, phyapi.ResolveLoadingDiscrepancy{CommandID: "accept-offload", TenantID: tenant, ActorID: "ops-1",
		ExecutionID: "X-1", ExpectedRevision: d.execution("X-1").Revision, DiscrepancyNo: d.offload("X-1"), Resolution: phyapi.ResolvedByAccepted,
		Reason: "the 2 cartons re-planned on MAWB 781-23456786", OccurredAt: d.hours(24)}))
	d.must(d.phy.ReconcileConsolidation(ctx, phyapi.ReconcileConsolidation{CommandID: "reconcile", TenantID: tenant, ActorID: "ops-1",
		ConsolidationID: "C-1", ExpectedRevision: 2, OccurredAt: d.hours(25)}))
	if c, err := d.phy.GetConsolidation(ctx, phyapi.GetConsolidation{TenantID: tenant, ConsolidationID: "C-1"}); err != nil || c.State != phyapi.StateReconciled {
		t.Fatalf("C-1: %+v %v", c, err)
	}
	lotA, err := d.phy.GetCargoLot(ctx, phyapi.GetCargoLot{TenantID: tenant, LotID: "L-A"})
	if err != nil {
		t.Fatal(err)
	}
	d.must(d.phy.CloseCargoLot(ctx, phyapi.CloseCargoLot{CommandID: "close-L-A", TenantID: tenant, ActorID: "wh-1", LotID: "L-A",
		ExpectedRevision: lotA.Revision, OccurredAt: d.hours(25)}))
	if a = d.fulTakes("SH-A", 26); a.DepartedPacks != 4 || a.ExecutionStatus != fulapi.ExecutionDeparted || a.AwaitingLaterFlight != 0 || a.PlannedPacks != 4 {
		t.Fatalf("A in FUL after the re-plan: %+v", a)
	}

	// A-2: received again from the terminal, attached to C-2, tendered and flown on CA981 of the next day
	d.consolidation("C-2", d.departs.Add(30*time.Hour), 26)
	d.must(d.phy.AttachHouse(ctx, phyapi.AttachHouse{CommandID: "attach-SH-A2", TenantID: tenant, ActorID: "ops-1", ConsolidationID: "C-2",
		ShipmentID: "SH-A2", OccurredAt: d.hours(26)}))
	record(t, ctx, d.ful, tenant, "ful-attach-SH-A2", "SH-A2", "C-2", d.fulExecution("SH-A2").Revision, d.hours(26))
	d.receive("L-A2", "SH-A2", 2, 100, "GRN-L-A2-FROM-PVG-EASTERN", 27)
	d.must(d.phy.CloseConsolidation(ctx, phyapi.CloseConsolidation{CommandID: "close-C-2", TenantID: tenant, ActorID: "ops-1", ConsolidationID: "C-2",
		ExpectedRevision: 1, OccurredAt: d.hours(29)}))
	d.tender("X-2", "C-2", []string{"L-A2"}, 30)
	d.carrier("X-2", "dep-a2", phyapi.CarrierDeparted, "", 2, "MU589/02DEC", 44)
	if a2 := d.fulTakes("SH-A2", 45); a2.DepartedPacks != 2 || a2.ExecutionStatus != fulapi.ExecutionDeparted {
		t.Fatalf("A-2 in FUL: %+v", a2)
	}

	// AIR: A stays under the first master at 4 pieces, its HAWB kept; A-2 under the second master with a HAWB of its own
	am1, err := d.air.GetAirMovement(ctx, airapi.GetAirMovement{TenantID: tenant, MovementID: "AM-1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = d.air.RefreshHouseWaybillFacts(ctx, airapi.RefreshHouseWaybillFacts{CommandID: "air-refresh-A", TenantID: tenant, ActorID: "ops-1",
		MovementID: "AM-1", ExpectedRevision: am1.Revision, ShipmentID: "SH-A", OccurredAt: d.hours(46)}); err != nil {
		t.Fatal(err)
	}
	if am1, err = d.air.GetAirMovement(ctx, airapi.GetAirMovement{TenantID: tenant, MovementID: "AM-1"}); err != nil || len(am1.Houses) != 2 || am1.Pieces != 10 {
		t.Fatalf("AM-1 after A's re-plan: %+v %v", am1, err)
	}
	for _, h := range am1.Houses { // the refresh is a new entry of A, after B's
		if h.ShipmentID == "SH-A" && (h.Pieces != 4 || h.HAWB != d.before.Houses[0].HAWB || h.Basis != "TENDERED") {
			t.Fatalf("A under AM-1: %+v", h)
		}
	}
	d.contexts.bookAir(t, d.book, "BK-2", "C-2", "781-23456786", d.departs.Add(30*time.Hour))
	if _, err = d.air.OpenAirMovement(ctx, airapi.OpenAirMovement{CommandID: "open-2", TenantID: tenant, ActorID: "ops-1", MovementID: "AM-2",
		ConsolidationID: "C-2", BookingID: "BK-2", OccurredAt: d.hours(46)}); err != nil {
		t.Fatal(err)
	}
	r := d.associate("AM-2", "SH-A2", 46)
	am2, err := d.air.GetAirMovement(ctx, airapi.GetAirMovement{TenantID: tenant, MovementID: "AM-2"})
	if err != nil || am2.MAWB != "781-23456786" || len(am2.Houses) != 1 || am2.Houses[0].Pieces != 2 || r.HAWB == d.before.Houses[0].HAWB ||
		!strings.HasPrefix(r.HAWB, "SHA") {
		t.Fatalf("AM-2 with A-2: %+v %+v %v", am2, r, err)
	}
}
