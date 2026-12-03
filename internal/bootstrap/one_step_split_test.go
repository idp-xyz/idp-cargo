package bootstrap

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	airapi "go.idp.xyz/idp-cargo/internal/contexts/air/api"
	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
)

// The review of V2.127 (M1, M2, M3, L1; 验收标准 八.6b 2 and 4), from its probes: the plans the one-step makes, with the
// modules faked; StartExecutionOperation captures the plan and stops the run.

var errSplitPlanned = errors.New("test: plan captured")

type splitPHY struct {
	OneStepPHY
	consolidation phyapi.Consolidation
}

func (p *splitPHY) GetConsolMembership(_ context.Context, q phyapi.GetConsolMembership) (phyapi.ConsolMembership, error) {
	m := phyapi.ConsolMembership{ShipmentID: q.ShipmentID, Live: true, Revision: 2}
	m.Consolidation.ConsolidationID = p.consolidation.ConsolidationID
	m.Entry.ConsolidationID, m.Entry.EntryNo = p.consolidation.ConsolidationID, 1
	return m, nil
}
func (p *splitPHY) GetConsolidation(context.Context, phyapi.GetConsolidation) (phyapi.Consolidation, error) {
	return p.consolidation, nil
}
func (p *splitPHY) GetPhysicalCostBasis(context.Context, phyapi.GetPhysicalCostBasis) (phyapi.PhysicalCostBasis, error) {
	return phyapi.PhysicalCostBasis{Houses: []phyapi.HouseCostBasis{{ShipmentID: "HL2", Packs: 4, LoadedPacks: 3}}}, nil
}
func (p *splitPHY) ListOpenDiscrepancies(context.Context, phyapi.ListOpenDiscrepancies) ([]phyapi.OpenDiscrepancy, error) {
	return nil, nil
}

type splitFUL struct {
	OneStepFUL
	execs   map[string]fulapi.ShipmentExecution
	started *fulapi.StartExecutionOperation
}

func (f *splitFUL) GetExecutionOperation(context.Context, fulapi.GetExecutionOperation) (fulapi.ExecutionOperation, error) {
	return fulapi.ExecutionOperation{}, fulapi.ErrNotFound
}
func (f *splitFUL) StartExecutionOperation(_ context.Context, c fulapi.StartExecutionOperation) (fulapi.OperationReceipt, error) {
	f.started = &c
	return fulapi.OperationReceipt{}, errSplitPlanned
}
func (f *splitFUL) GetShipmentExecution(_ context.Context, q fulapi.GetShipmentExecution) (fulapi.ShipmentExecution, error) {
	return f.execs[q.ShipmentID], nil
}
func (f *splitFUL) GetShipmentPlanSnapshotV2(_ context.Context, q fulapi.GetShipmentPlanSnapshot) (fulapi.ShipmentPlanSnapshotV2, error) {
	if q.ShipmentID != "HL2" {
		return fulapi.ShipmentPlanSnapshotV2{}, fulapi.ErrNotFound
	}
	var s fulapi.ShipmentPlanSnapshotV2
	s.Packs = 4
	s.Parts = []fulapi.PlannedPart{{ObligationID: "OB-HL2", ObligationVersion: 1, Packs: 4, ObligationPacks: 4}}
	return s, nil
}

type splitAIR struct{ OneStepAIR }

func (splitAIR) FindAirMovementByConsolidation(context.Context, airapi.FindAirMovementByConsolidation) (airapi.AirMovement, error) {
	// FINAL, as after the tender: AIR opens it again for the new house (the check of the corrections, C2)
	return airapi.AirMovement{MovementID: "AM-L", State: airapi.StateFinal, MAWB: "781-12345675", OperatingLegalEntityID: "LE"}, nil
}
func (splitAIR) GetHawbSeries(context.Context, airapi.GetHawbSeries) (airapi.HawbSeries, error) {
	return airapi.HawbSeries{LegalEntityID: "LE"}, nil
}
func (splitAIR) GetAirMovement(context.Context, airapi.GetAirMovement) (airapi.AirMovement, error) {
	return airapi.AirMovement{MovementID: "AM-L", BookingID: "BK-L1", Houses: []airapi.House{{ShipmentID: "HL2"}, {ShipmentID: "HL2-2"},
		{ShipmentID: "HL3"}}}, nil
}

type splitBOOK struct {
	OneStepBOOK
	reads []string
}

func (b *splitBOOK) GetCarrierBooking(_ context.Context, q bookapi.GetCarrierBooking) (bookapi.CarrierBooking, error) {
	b.reads = append(b.reads, q.BookingID)
	v := bookapi.CarrierBooking{BookingID: q.BookingID, ConsumerKind: bookapi.ConsumerConsolidation, ConsumerID: "C-L1", Status: bookapi.StatusConfirmed,
		MAWBNumber: "781-12345675"}
	v.Capacity.Lines = []bookapi.CapacityLineView{{Line: 1}}
	switch q.BookingID {
	case "BK-OF-C9":
		v.ConsumerID = "C-9"
	case "BK-OWN-MAWB":
		v.MAWBNumber = "781-99999990"
	}
	return v, nil
}

type splitRuns struct{}
type splitHeld struct{}

func (splitRuns) Hold(context.Context, string, string) (RunHeld, error) { return splitHeld{}, nil }
func (splitHeld) Check(context.Context) error                           { return nil }
func (splitHeld) Release()                                              {}

func splitOneStep() (*OneStep, *splitFUL, *splitBOOK) {
	phy := &splitPHY{consolidation: phyapi.Consolidation{ConsolidationID: "C-L1", Mode: "AIR", Kind: phyapi.KindAirConsol, State: phyapi.StateClosed,
		LoadUnits: []phyapi.PlannedLoadUnit{{UnitNo: 1, Kind: phyapi.LoadUnitULD}}, Members: []phyapi.Member{{ShipmentID: "HL2"}, {ShipmentID: "HL2-2"}}}}
	ful := &splitFUL{execs: map[string]fulapi.ShipmentExecution{
		"HL2":   {ShipmentID: "HL2", Links: []fulapi.CapacityLink{{BookingID: "BK-L1", Line: 1, ConsolidationID: "C-L1"}}},
		"HL2-2": {ShipmentID: "HL2-2", Links: []fulapi.CapacityLink{{BookingID: "BK-L2", Line: 1, ConsolidationID: "C-L1"}}},
		// moved in from C-L0, still linked to its booking there (the check of the corrections, C3)
		"HL3": {ShipmentID: "HL3", Links: []fulapi.CapacityLink{{BookingID: "BK-L0", Line: 1, ConsolidationID: "C-L0"}}}}}
	book := &splitBOOK{}
	return &OneStep{phy: phy, ful: ful, air: splitAIR{}, book: book, runs: splitRuns{}}, ful, book
}

func splitCtx() context.Context {
	return identity.WithPrincipal(context.Background(), identity.Principal{TenantID: "T", ActorID: "ops", Permissions: []string{"*"},
		ExpiresAt: time.Now().Add(time.Hour)})
}

func plannedSteps(f *splitFUL) []string {
	var out []string
	if f.started != nil {
		for _, s := range f.started.Steps {
			out = append(out, s.Module+":"+s.Command+"("+s.Subject+")")
		}
	}
	return out
}

func splitRequest(id, to, booking string, line int) SplitHouseInOneStep {
	return SplitHouseInOneStep{CommandID: id, TenantID: "T", ActorID: "ops", ShipmentID: "HL2", ObligationID: "OB-HL2", ObligationVersion: 1, Packs: 3,
		NewShipmentID: "HL2-2", ToConsolidationID: to, ToBookingID: booking, ToCapacityLine: line, Reason: "test", OccurredAt: time.Now()}
}

// What BOOK or AIR would refuse half-way is refused before anything is recorded: a booking of another consolidation, a
// line it does not have, the house's own booking, a booking under another MAWB, a booking named with no consolidation.
// A booking ready for the rest gets the split planned, naming the entry the refresh ends.
func TestTheSplitsTargetIsCheckedBeforeAnythingIsRecorded(t *testing.T) {
	for name, r := range map[string]SplitHouseInOneStep{
		"another consolidation's booking": splitRequest("OP-1", "C-L1", "BK-OF-C9", 1),
		"a line the booking has not":      splitRequest("OP-2", "C-L1", "BK-L2", 7),
		"the house's own booking":         splitRequest("OP-3", "C-L1", "BK-L1", 1),
		"a booking under another MAWB":    splitRequest("OP-4", "C-L1", "BK-OWN-MAWB", 1),
		"a booking with no consolidation": splitRequest("OP-5", "", "BK-L2", 1),
	} {
		o, ful, _ := splitOneStep()
		if _, err := o.ReplanOffloaded(splitCtx(), r); !errors.Is(err, ErrOneStepRequest) || ful.started != nil {
			t.Fatalf("%s: %v, started %v", name, err, plannedSteps(ful))
		}
	}
	o, ful, book := splitOneStep()
	if _, err := o.ReplanOffloaded(splitCtx(), splitRequest("OP-6", "C-L1", "BK-L2", 1)); !errors.Is(err, errSplitPlanned) {
		t.Fatalf("a ready booking: %v", err)
	}
	if !slices.Contains(plannedSteps(ful), "PHY:AttachSplitHouse(HL2-2/1)") || !slices.Contains(book.reads, "BK-L2") {
		t.Fatalf("the split planned from entry 1 after reading BK-L2: %v, %v", plannedSteps(ful), book.reads)
	}
}

// A carrier change of the movement's booking takes the houses linked to it and one moved in from another consolidation,
// not one split off to another booking of this one.
func TestABookingChangeLeavesTheSplitHouseOnItsBooking(t *testing.T) {
	o, ful, _ := splitOneStep()
	if _, err := o.FollowBookingChange(splitCtx(), FollowBookingChangeInOneStep{CommandID: "OP-7", TenantID: "T", ActorID: "ops", BookingID: "BK-L1",
		Reason: "SCHEDULE_CHANGE", Lines: []bookapi.CapacityLine{{}}, OccurredAt: time.Now()}); !errors.Is(err, errSplitPlanned) {
		t.Fatal(err)
	}
	got := plannedSteps(ful)
	if !slices.Contains(got, "FUL:LinkCarrierCapacity(HL2)") || slices.Contains(got, "FUL:LinkCarrierCapacity(HL2-2)") ||
		!slices.Contains(got, "FUL:LinkCarrierCapacity(HL3)") {
		t.Fatalf("HL2 and HL3 follow BK-L1, HL2-2 stays on BK-L2: %v", got)
	}
}
