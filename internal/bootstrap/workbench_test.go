package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	airapi "go.idp.xyz/idp-cargo/internal/contexts/air/api"
	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	finapi "go.idp.xyz/idp-cargo/internal/contexts/fin/api"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	seaapi "go.idp.xyz/idp-cargo/internal/contexts/sea/api"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// The modules as the workbench reads them, with what each answers.
type benchWorld struct {
	consolidation phyapi.Consolidation
	membership    map[string]string // shipment: its live consolidation
	discrepancies []phyapi.OpenDiscrepancy
	reopened      []phyapi.ReopenedReconciliation
	unstated      []phyapi.UnstatedLoadLine
	corrections   []phyapi.LineCorrectionToReview
	operations    []fulapi.ExecutionOperation
	dates         []fulapi.DateChangeAwaitingCustomer
	bookings      []bookapi.CarrierBooking
	oceans        []seaapi.OceanMovement
	oceanErr      error
	seaPending    map[string][]seaapi.PendingItem
	pool          string
	poolItems     []finapi.PoolPendingItem
	docErr        error
}

func (b *benchWorld) GetConsolidation(_ context.Context, q phyapi.GetConsolidation) (phyapi.Consolidation, error) {
	if q.ConsolidationID != b.consolidation.ConsolidationID {
		return phyapi.Consolidation{}, phyapi.ErrNotFound
	}
	return b.consolidation, nil
}
func (b *benchWorld) GetConsolMembership(_ context.Context, q phyapi.GetConsolMembership) (phyapi.ConsolMembership, error) {
	c, ok := b.membership[q.ShipmentID]
	if !ok {
		return phyapi.ConsolMembership{}, phyapi.ErrNotFound
	}
	return phyapi.ConsolMembership{Live: true, Consolidation: phyapi.ConsolidationSnapshot{ConsolidationID: c}}, nil
}
func (b *benchWorld) GetPhysicalCostBasis(context.Context, phyapi.GetPhysicalCostBasis) (phyapi.PhysicalCostBasis, error) {
	return phyapi.PhysicalCostBasis{}, nil
}
func (b *benchWorld) ListOpenDiscrepancies(_ context.Context, q phyapi.ListOpenDiscrepancies) ([]phyapi.OpenDiscrepancy, error) {
	return slices.DeleteFunc(slices.Clone(b.discrepancies), func(d phyapi.OpenDiscrepancy) bool {
		return (q.ConsolidationID != "" && d.ConsolidationID != q.ConsolidationID) || (q.ShipmentID != "" && d.ShipmentID != q.ShipmentID)
	}), nil
}
func (b *benchWorld) ListReopenedReconciliations(_ context.Context, q phyapi.ListReopenedReconciliations) ([]phyapi.ReopenedReconciliation, error) {
	return slices.DeleteFunc(slices.Clone(b.reopened), func(r phyapi.ReopenedReconciliation) bool {
		return (q.ConsolidationID != "" && r.ConsolidationID != q.ConsolidationID) || (q.ShipmentID != "" && b.membership[q.ShipmentID] != r.ConsolidationID)
	}), nil
}
func (b *benchWorld) ListUnstatedLoadLines(_ context.Context, q phyapi.ListUnstatedLoadLines) ([]phyapi.UnstatedLoadLine, error) {
	return slices.DeleteFunc(slices.Clone(b.unstated), func(l phyapi.UnstatedLoadLine) bool {
		return (q.ConsolidationID != "" && l.ConsolidationID != q.ConsolidationID) || (q.ShipmentID != "" && l.ShipmentID != q.ShipmentID)
	}), nil
}
func (b *benchWorld) ListLineCorrectionsToReview(_ context.Context, q phyapi.ListLineCorrectionsToReview) ([]phyapi.LineCorrectionToReview, error) {
	return slices.DeleteFunc(slices.Clone(b.corrections), func(k phyapi.LineCorrectionToReview) bool {
		return (q.ConsolidationID != "" && k.ConsolidationID != q.ConsolidationID) || (q.ShipmentID != "" && k.ShipmentID != q.ShipmentID)
	}), nil
}
func (b *benchWorld) ListConditionChangesToSettle(_ context.Context, q phyapi.ListConditionChangesToSettle) ([]phyapi.ConditionToSettle, error) {
	return nil, nil
}
func (b *benchWorld) GetShipmentExecution(_ context.Context, q fulapi.GetShipmentExecution) (fulapi.ShipmentExecution, error) {
	return fulapi.ShipmentExecution{ShipmentID: q.ShipmentID}, nil
}
func (b *benchWorld) ListDateChangesAwaitingCustomer(_ context.Context, q fulapi.ListDateChangesAwaitingCustomer) ([]fulapi.DateChangeAwaitingCustomer, error) {
	return slices.DeleteFunc(slices.Clone(b.dates), func(d fulapi.DateChangeAwaitingCustomer) bool {
		return q.ConsolidationID != "" && d.ConsolidationID != q.ConsolidationID
	}), nil
}
func (b *benchWorld) ListPiecesAwaitingFlight(context.Context, fulapi.ListPiecesAwaitingFlight) ([]fulapi.PiecesAwaitingFlight, error) {
	return nil, nil
}
func (b *benchWorld) ListExecutionOperations(_ context.Context, q fulapi.ListExecutionOperations) ([]fulapi.ExecutionOperation, error) {
	return slices.DeleteFunc(slices.Clone(b.operations), func(o fulapi.ExecutionOperation) bool {
		return o.State != q.State || (q.ConsolidationID != "" && o.ConsolidationID != q.ConsolidationID) ||
			(q.ShipmentID != "" && !slices.Contains(o.Shipments, q.ShipmentID))
	}), nil
}
func (b *benchWorld) ListCapacityForConsumer(context.Context, bookapi.ListCapacityForConsumer) ([]bookapi.CarrierBooking, error) {
	return b.bookings, nil
}
func (b *benchWorld) ListBookingsAwaitingCarrier(context.Context, bookapi.ListBookingsAwaitingCarrier) ([]bookapi.BookingSummary, error) {
	return []bookapi.BookingSummary{{BookingID: "BK-9", ConsumerID: "C-9", Status: "SENT"}}, nil
}
func (b *benchWorld) ListCutOffsDue(context.Context, bookapi.ListCutOffsDue) ([]bookapi.CutOffDue, error) {
	return nil, nil
}
func (b *benchWorld) FindAirMovementByConsolidation(context.Context, airapi.FindAirMovementByConsolidation) (airapi.AirMovement, error) {
	return airapi.AirMovement{}, airapi.ErrNotFound
}
func (b *benchWorld) ListOceanMovementsByConsolidation(context.Context, seaapi.ListOceanMovementsByConsolidation) ([]seaapi.OceanMovement, error) {
	return b.oceans, b.oceanErr
}
func (b *benchWorld) GetPendingItems(_ context.Context, q seaapi.GetPendingItems) ([]seaapi.PendingItem, error) {
	return b.seaPending[q.MovementID], nil
}
func (b *benchWorld) ListDocumentsForConsolidation(context.Context, docapi.ListDocumentsForConsolidation) ([]docapi.DocumentSummary, error) {
	return nil, b.docErr
}
func (b *benchWorld) GetPendingItemsOfMovement(context.Context, docapi.GetPendingItemsOfMovement) ([]docapi.PendingItem, error) {
	return nil, b.docErr
}
func (b *benchWorld) GetConsolProfit(context.Context, finapi.GetConsolProfit) (finapi.ConsolProfit, error) {
	if b.pool == "" {
		return finapi.ConsolProfit{}, finapi.ErrNotFound
	}
	return finapi.ConsolProfit{PoolID: b.pool, State: "OPEN"}, nil
}
func (b *benchWorld) GetConsolCostPoolPendingItems(context.Context, finapi.GetConsolCostPoolPendingItems) ([]finapi.PoolPendingItem, error) {
	return slices.Clone(b.poolItems), nil
}

func (b *benchWorld) bench(t *testing.T) *Workbench {
	t.Helper()
	w, err := NewWorkbench(b, b, b, b, b, b, b)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func benchAs(actor string, perms ...string) context.Context {
	return identity.WithPrincipal(context.Background(), identity.Principal{TenantID: "T", ActorID: actor, Permissions: perms, ExpiresAt: time.Now().Add(time.Hour)})
}

func kilos(n int64) kernel.Quantity { return kernel.Quantity{Unit: "KGM", Amount: n} }

// onULDs is an air booking of two PMC and its cargo weight, with loose pieces as given (V2.119).
func onULDs(pieces int64, weight kernel.Quantity) bookapi.CarrierBooking {
	b := booking(bookapi.KindAirConsol, pieces, weight)
	b.Capacity.Lines[0].Capacity.ULDs = []bookapi.CapacityULD{{Type: "PMC", Count: 2}}
	return b
}

func booking(kind string, pieces int64, weight kernel.Quantity) bookapi.CarrierBooking {
	return bookapi.CarrierBooking{BookingID: "BK-1", Kind: kind, Capacity: bookapi.CapacityVersion{Version: 1, Lines: []bookapi.CapacityLineView{{Line: 1,
		Capacity: bookapi.Capacity{Pieces: pieces, GrossWeight: weight}}}}}
}

// The capacity is compared with the houses' plan in what the booking's kind carries: an air booking pieces and weight,
// a co-load weight, an air booking on ULDs weight (its pieces are counted at build-up); a container booking, and a weight in a unit the workbench does not convert, are not compared and
// raise no to-do.
func TestTheCapacityIsComparedInWhatTheBookingCarries(t *testing.T) {
	members := []phyapi.Member{{ShipmentID: "SH-A", Packs: 6, GrossWeight: kilos(300)}, {ShipmentID: "SH-B", Packs: 4, GrossWeight: kilos(200)}}
	all := benchAs("ops-1", "phy:Read", "ful:Read", "book:Read")
	for name, c := range map[string]struct {
		booking  bookapi.CarrierBooking
		compared string
		short    int64 // grams
		pieces   int64
	}{
		"air, short of both":             {booking(bookapi.KindAirConsol, 6, kilos(300)), ComparedPiecesAndWeight, 200_000, 4},
		"air, enough":                    {booking(bookapi.KindAirConsol, 20, kilos(1000)), ComparedPiecesAndWeight, 0, 0},
		"co-load, by weight":             {booking(bookapi.KindSeaLCLCoLoad, 0, kilos(450)), ComparedWeight, 50_000, 0},
		"air on ULDs, no pieces, enough": {onULDs(0, kilos(6000)), ComparedWeight, 0, 0},
		"air on ULDs and loose pieces":   {onULDs(3, kilos(6000)), ComparedWeight, 0, 0},
		"air on ULDs, short of weight":   {onULDs(0, kilos(400)), ComparedWeight, 100_000, 0},
		"containers":                     {booking(bookapi.KindSeaLCLConsolEquipment, 0, kernel.Quantity{}), "", 0, 0},
		"a unit the bench does not know": {booking(bookapi.KindAirConsol, 20, kernel.Quantity{Unit: "XYZ", Amount: 1}), "", 0, 0},
	} {
		t.Run(name, func(t *testing.T) {
			b := &benchWorld{consolidation: phyapi.Consolidation{ConsolidationID: "C-1", Mode: phyapi.ModeAir, Members: members},
				bookings: []bookapi.CarrierBooking{c.booking}}
			got, err := b.bench(t).GetConsolidationWorkbench(all, GetConsolidationWorkbench{TenantID: "T", ActorID: "ops-1", ConsolidationID: "C-1"})
			if err != nil {
				t.Fatal(err)
			}
			if got.Capacity.Compared != c.compared || got.Capacity.ShortGrossWeight.Amount != c.short || got.Capacity.ShortPieces != c.pieces ||
				(c.compared == "") != (got.Capacity.NotCompared != "") {
				t.Fatalf("%+v", got.Capacity)
			}
			short := slices.ContainsFunc(got.ToDos, func(t ToDo) bool { return t.Kind == "CAPACITY_SHORT" })
			if short != (c.short > 0 || c.pieces > 0) {
				t.Fatalf("the capacity to-do: %v, %+v", short, got.ToDos)
			}
		})
	}
}

// A sea consolidation on two movements once a container rolled: both are shown, each house with its HBL and movement,
// and the pending items of both are to-dos. SEA failing to answer is named, not hidden; so is DOC.
func TestASeaConsolidationOnTwoMovements(t *testing.T) {
	b := &benchWorld{consolidation: phyapi.Consolidation{ConsolidationID: "C-1", Mode: phyapi.ModeSea,
		Members: []phyapi.Member{{ShipmentID: "H01", Packs: 1, GrossWeight: kilos(100)}, {ShipmentID: "H05", Packs: 1, GrossWeight: kilos(100)}}},
		bookings: []bookapi.CarrierBooking{booking(bookapi.KindSeaLCLConsolEquipment, 0, kernel.Quantity{})},
		oceans: []seaapi.OceanMovement{{MovementID: "OM-1", Houses: []seaapi.House{{ShipmentID: "H01", HBL: "HBL-1"}}},
			{MovementID: "OM-2", Houses: []seaapi.House{{ShipmentID: "H05", HBL: "HBL-5"}}}},
		seaPending: map[string][]seaapi.PendingItem{"OM-2": {{Kind: seaapi.PendingHouseNotStuffed, Scope: seaapi.PendingScopeHouse, SubjectID: "H05", Blocking: true}}}}
	ops := benchAs("ops-1", "phy:Read", "ful:Read", "book:Read", "sea:Read", "doc:Read")
	got, err := b.bench(t).GetConsolidationWorkbench(ops, GetConsolidationWorkbench{TenantID: "T", ActorID: "ops-1", ConsolidationID: "C-1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Movements) != 2 || fmt.Sprint(got.Houses[0].HouseBills) != "[{OM-1 HBL-1}]" || fmt.Sprint(got.Houses[1].HouseBills) != "[{OM-2 HBL-5}]" ||
		got.Capacity.NotCompared == "" || len(got.Unavailable) != 0 {
		t.Fatalf("%+v", got)
	}
	if i := slices.IndexFunc(got.ToDos, func(t ToDo) bool { return t.Module == "SEA" }); i < 0 || got.ToDos[i].ShipmentID != "H05" || got.ToDos[i].Role != RoleWarehouse {
		t.Fatalf("SEA's to-dos: %+v", got.ToDos)
	}
	b.oceanErr, b.docErr = errors.New("sea is down"), errors.New("doc is down")
	got, err = b.bench(t).GetConsolidationWorkbench(ops, GetConsolidationWorkbench{TenantID: "T", ActorID: "ops-1", ConsolidationID: "C-1"})
	if err != nil || len(got.Movements) != 0 || fmt.Sprint(got.Unavailable) != "[SEA DOC]" {
		t.Fatalf("SEA and DOC down: %v %+v", err, got)
	}
}

// The list by shipment finds an operation that includes the shipment wherever it stands among the operation's; the
// tenant's list carries FUL's dates awaiting the customer; a shipment in no consolidation lists neither the tenant's
// bookings nor other consolidations' discrepancies; the module and role filters refuse values they do not know.
func TestTheToDosByShipmentAndOfTheTenant(t *testing.T) {
	b := &benchWorld{consolidation: phyapi.Consolidation{ConsolidationID: "C-1", Mode: phyapi.ModeAir},
		membership: map[string]string{"SH-A": "C-1", "SH-B": "C-1"},
		operations: []fulapi.ExecutionOperation{{OperationID: "OP-1", Kind: "BOOKING_CHANGE", State: fulapi.OperationStopped, ConsolidationID: "C-1",
			Shipments: []string{"SH-A", "SH-B"}}, {OperationID: "OP-2", Kind: "CHANGE_CONSOLIDATION", State: fulapi.OperationStopped, ConsolidationID: "C-2",
			ToConsolidationID: "C-9", Shipments: []string{"SH-B"}}},
		dates:         []fulapi.DateChangeAwaitingCustomer{{ShipmentID: "SH-A", ConsolidationID: "C-1"}, {ShipmentID: "SH-Z", ConsolidationID: "C-7"}},
		discrepancies: []phyapi.OpenDiscrepancy{{ConsolidationID: "C-7", ExecutionID: "X-7", DiscrepancyNo: 1, Kind: "SHORT"}}}
	w := b.bench(t)
	ops := benchAs("ops-1", Roles["ops"]...)
	list := func(q ListToDos) []string {
		t.Helper()
		q.TenantID, q.ActorID = "T", "ops-1"
		l, err := w.ListToDos(ops, q)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, i := range l.Items {
			out = append(out, i.Module+":"+i.Kind+":"+i.ShipmentID)
		}
		slices.Sort(out)
		return out
	}
	for name, c := range map[string]struct {
		q    ListToDos
		want string
	}{
		"SH-B, the operation's second": {ListToDos{ShipmentID: "SH-B"}, "[FUL:ONE_STEP_STOPPED:SH-B FUL:ONE_STEP_STOPPED:SH-B]"},
		"SH-B in C-1":                  {ListToDos{ConsolidationID: "C-1", ShipmentID: "SH-B"}, "[FUL:ONE_STEP_STOPPED:SH-B]"},
		"SH-A":                         {ListToDos{ShipmentID: "SH-A"}, "[FUL:DATE_CHANGE_AWAITING_CUSTOMER:SH-A FUL:ONE_STEP_STOPPED:SH-A]"},
		"the tenant, the operator's": {ListToDos{Role: "OPS"}, "[BOOK:AWAITING_CARRIER: FUL:DATE_CHANGE_AWAITING_CUSTOMER:SH-A FUL:DATE_CHANGE_AWAITING_CUSTOMER:SH-Z " +
			"FUL:ONE_STEP_STOPPED:SH-A FUL:ONE_STEP_STOPPED:SH-B PHY:SHORT:]"},
		"SH-Q, in no consolidation": {ListToDos{ShipmentID: "SH-Q"}, "[]"},
	} {
		if got := list(c.q); fmt.Sprint(got) != c.want {
			t.Errorf("%s: %v, want %s", name, got, c.want)
		}
	}
	for _, q := range []ListToDos{{Module: "AIR"}, {Role: "manager"}} {
		q.TenantID, q.ActorID = "T", "ops-1"
		if _, err := w.ListToDos(ops, q); !errors.Is(err, fulapi.ErrRejected) {
			t.Errorf("%+v: %v", q, err)
		}
	}
}

// A consolidation whose reconciliation was reopened is the operator's blocking to-do until it is reconciled again, with
// who reopened it and why, and where to reconcile it: of the tenant, of the consolidation and of a house of it, and not
// of a shipment in no consolidation (V2.133, 验收标准_阶段5之后_重开对账 R5).
func TestAReopenedReconciliationWaitsForTheNextOne(t *testing.T) {
	reopened := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	b := &benchWorld{consolidation: phyapi.Consolidation{ConsolidationID: "C-1", Mode: phyapi.ModeAir},
		membership: map[string]string{"SH-A": "C-1"},
		reopened: []phyapi.ReopenedReconciliation{{ConsolidationID: "C-1", State: phyapi.StateClosed, Version: 7, Reason: "the PMC comes back",
			ReopenedBy: "ops-2", ReopenedAt: reopened}}}
	w := b.bench(t)
	ops := benchAs("ops-1", Roles["ops"]...)
	for name, q := range map[string]ListToDos{"the tenant": {}, "C-1": {ConsolidationID: "C-1"}, "SH-A in C-1": {ShipmentID: "SH-A"},
		"SH-Q in no consolidation": {ShipmentID: "SH-Q"}} {
		q.TenantID, q.ActorID = "T", "ops-1"
		l, err := w.ListToDos(ops, q)
		if err != nil {
			t.Fatal(err)
		}
		var found []ToDo
		for _, i := range l.Items {
			if i.Kind == "RECONCILIATION_REOPENED" {
				found = append(found, i)
			}
		}
		if name == "SH-Q in no consolidation" {
			if len(found) != 0 {
				t.Errorf("%s: %+v", name, found)
			}
			continue
		}
		if len(found) != 1 {
			t.Fatalf("%s: %+v", name, l.Items)
		}
		if i := found[0]; i.Module != "PHY" || i.Role != RoleOps || !i.Blocking || i.ConsolidationID != "C-1" || !i.Since.Equal(reopened) ||
			i.Why != "its reconciliation was reopened (ops-2): the PMC comes back" || i.Where != "POST /v1/consolidations/C-1/reconcile" {
			t.Errorf("%s: %+v", name, i)
		}
	}
}

// A line loaded before V2.139 that states no combination, its lot holding packs in two or more, is the operator's to-do
// until stated, not blocking (loading goes on): of the tenant (naming its consolidation), of the consolidation and of the
// house it is loaded for, and not of another house (V2.139; the owner's twentieth decision, 3).
func TestALineThatStatesNoCombinationIsListedToBeStated(t *testing.T) {
	b := &benchWorld{consolidation: phyapi.Consolidation{ConsolidationID: "C-1", Mode: phyapi.ModeAir},
		membership: map[string]string{"SH-A": "C-1", "SH-B": "C-1"},
		unstated: []phyapi.UnstatedLoadLine{{ExecutionID: "X-1", LineNo: 2, ConsolidationID: "C-1", LotID: "L-A", ShipmentID: "SH-A", LivePacks: 3,
			Conditions: []string{"GOOD", "WET"}}}}
	w := b.bench(t)
	ops := benchAs("ops-1", Roles["ops"]...)
	for name, q := range map[string]ListToDos{"the tenant": {}, "C-1": {ConsolidationID: "C-1"}, "SH-A": {ShipmentID: "SH-A"}, "SH-B": {ShipmentID: "SH-B"}} {
		q.TenantID, q.ActorID = "T", "ops-1"
		l, err := w.ListToDos(ops, q)
		if err != nil {
			t.Fatal(err)
		}
		var found []ToDo
		for _, i := range l.Items {
			if i.Kind == "LOAD_CONDITION_MISSING" {
				found = append(found, i)
			}
		}
		if name == "SH-B" {
			if len(found) != 0 {
				t.Errorf("%s: %+v", name, found)
			}
			continue
		}
		if len(found) != 1 {
			t.Fatalf("%s: %+v", name, l.Items)
		}
		if i := found[0]; i.Module != "PHY" || i.Role != RoleOps || i.Blocking || i.ConsolidationID != "C-1" || i.ShipmentID != "SH-A" ||
			i.Subject != "X-1/2" || i.Why != "3 live packs of lot L-A loaded before V2.139 state no combination; the lot holds packs in [GOOD WET] and "+
			"takes no transfer until the line states how many of its packs are in each" || i.Where != "POST /v1/load-executions/X-1/lines/2/condition" {
			t.Errorf("%s: %+v", name, i)
		}
	}
}

// A correction of what a load line holds waits for another person's review: the operator's to-do, not blocking, of the
// tenant, of the consolidation and of the line's house (V2.140; the owner's twenty-first decision, 2).
func TestACorrectionOfALoadLineWaitsForItsReview(t *testing.T) {
	recorded := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	b := &benchWorld{consolidation: phyapi.Consolidation{ConsolidationID: "C-1", Mode: phyapi.ModeAir},
		membership: map[string]string{"SH-A": "C-1", "SH-B": "C-1"},
		corrections: []phyapi.LineCorrectionToReview{{ExecutionID: "X-1", CorrectionNo: 2, LineNo: 1, ConsolidationID: "C-1", LotID: "L-A", ShipmentID: "SH-A",
			Packs: 1, From: "GOOD", To: "WET", Reason: "counted again on the pallet", RecordedBy: "ops-2", RecordedAt: recorded}}}
	w := b.bench(t)
	ops := benchAs("ops-1", Roles["ops"]...)
	for name, q := range map[string]ListToDos{"the tenant": {}, "C-1": {ConsolidationID: "C-1"}, "SH-A": {ShipmentID: "SH-A"}, "SH-B": {ShipmentID: "SH-B"}} {
		q.TenantID, q.ActorID = "T", "ops-1"
		l, err := w.ListToDos(ops, q)
		if err != nil {
			t.Fatal(err)
		}
		var found []ToDo
		for _, i := range l.Items {
			if i.Kind == "LOAD_CONDITION_CORRECTION" {
				found = append(found, i)
			}
		}
		if name == "SH-B" {
			if len(found) != 0 {
				t.Errorf("%s: %+v", name, found)
			}
			continue
		}
		if len(found) != 1 {
			t.Fatalf("%s: %+v", name, l.Items)
		}
		if i := found[0]; i.Module != "PHY" || i.Role != RoleOps || i.Blocking || i.ConsolidationID != "C-1" || i.ShipmentID != "SH-A" ||
			i.Subject != "X-1/2" || !i.Since.Equal(recorded) || i.Where != "POST /v1/load-executions/X-1/corrections/2/review" ||
			i.Why != "ops-2 corrects line 1 of lot L-A: 1 packs recorded GOOD are WET (counted again on the pallet); another person confirms or rejects it" {
			t.Errorf("%s: %+v", name, i)
		}
	}
}

// FIN's pool items that fall to the operator carry no amount and are listed to the operator, who holds fin:Read, and so is
// the pool's state; finance's own items need fin:ReadProfit, and are named as left out.
func TestTheOperatorSeesFINsItemsForTheOperator(t *testing.T) {
	b := &benchWorld{consolidation: phyapi.Consolidation{ConsolidationID: "C-1", Mode: phyapi.ModeAir}, pool: "POOL-1",
		poolItems: []finapi.PoolPendingItem{{Kind: "CONTAINER_IN_REWORK", UnitNo: 2, Actor: "OPERATIONS", Message: "container 2 is in rework"},
			{Kind: "LINE_NOT_APPORTIONED", LineNo: 3, Actor: "FINANCE", Message: "line 3", Amount: kernel.Money{Currency: "CNY", Minor: 30_000}}}}
	w := b.bench(t)
	for _, c := range []struct {
		who, want, omitted string
		pool               bool
		perms              []string
	}{
		{"ops-1", "[FIN:CONTAINER_IN_REWORK:ops]", "FIN:ReadProfit", true, Roles["ops"]},
		{"fin-1", "[FIN:CONTAINER_IN_REWORK:ops FIN:LINE_NOT_APPORTIONED:finance]", "", true, []string{"phy:Read", "ful:Read", "fin:ReadProfit"}},
		{"wh-1", "[]", "FIN", false, []string{"phy:Read", "ful:Read"}},
	} {
		got, err := w.GetConsolidationWorkbench(benchAs(c.who, c.perms...), GetConsolidationWorkbench{TenantID: "T", ActorID: c.who, ConsolidationID: "C-1"})
		if err != nil {
			t.Fatal(err)
		}
		var items []string
		for _, i := range got.ToDos {
			if i.Module == "FIN" {
				items = append(items, i.Module+":"+i.Kind+":"+i.Role)
			}
		}
		slices.Sort(items)
		if fmt.Sprint(items) != c.want || (got.Pool != nil) != c.pool || (c.omitted != "") != slices.Contains(got.Omitted, c.omitted) {
			t.Errorf("%s: %v, pool %v, omitted %v", c.who, items, got.Pool, got.Omitted)
		}
	}
}

// V2.123: an air consolidation's ULDs are counted by type, booked, planned and built; planned beyond the booking is a
// to-do. A removed unit and a container are not counted.
func TestTheULDsAreCountedByType(t *testing.T) {
	members := []phyapi.Member{{ShipmentID: "SH-A", Packs: 6, GrossWeight: kilos(300)}}
	all := benchAs("ops-1", "phy:Read", "ful:Read", "book:Read")
	units := []phyapi.PlannedLoadUnit{
		{UnitNo: 1, Kind: phyapi.LoadUnitULD, TypeCode: "PMC", Status: phyapi.UnitStatusClosed, ExecutionState: phyapi.ExecutionClosed},
		{UnitNo: 2, Kind: phyapi.LoadUnitULD, TypeCode: "PMC", Status: phyapi.UnitStatusInUse, ExecutionState: phyapi.ExecutionLoading},
		{UnitNo: 3, Kind: phyapi.LoadUnitULD, TypeCode: "AKE", Status: phyapi.UnitStatusPlanned},
		{UnitNo: 4, Kind: phyapi.LoadUnitULD, TypeCode: "AKE", Status: phyapi.UnitStatusRemoved},
	}
	b := &benchWorld{consolidation: phyapi.Consolidation{ConsolidationID: "C-1", Mode: phyapi.ModeAir, Members: members, LoadUnits: units},
		bookings: []bookapi.CarrierBooking{onULDs(0, kilos(6000))}}
	got, err := b.bench(t).GetConsolidationWorkbench(all, GetConsolidationWorkbench{TenantID: "T", ActorID: "ops-1", ConsolidationID: "C-1"})
	if err != nil {
		t.Fatal(err)
	}
	booked := map[string]int64{}
	for _, l := range b.bookings[0].Capacity.Lines {
		for _, u := range l.Capacity.ULDs {
			booked[u.Type] += u.Count
		}
	}
	want := []WorkbenchULDCount{{Type: "AKE", Booked: booked["AKE"], Planned: 1, Short: max(1-booked["AKE"], 0)},
		{Type: "PMC", Booked: booked["PMC"], Planned: 2, Built: 1, Short: max(2-booked["PMC"], 0)}}
	if fmt.Sprint(got.Capacity.ULDs) != fmt.Sprint(want) {
		t.Fatalf("ULDs %+v, want %+v", got.Capacity.ULDs, want)
	}
	for _, w := range want {
		short := slices.ContainsFunc(got.ToDos, func(t ToDo) bool { return t.Kind == "ULDS_SHORT" && t.Subject == "C-1/"+w.Type })
		if short != (w.Short > 0) {
			t.Fatalf("the %s to-do: %v, %+v", w.Type, short, got.ToDos)
		}
	}
	if want[1].Short == 0 && want[0].Short == 0 {
		t.Fatal("the fixture books enough of both types; the test needs one short")
	}
}

// The review of V2.124 (L5; 八.3b): ULDs are short line by line. BK-1 books 1 PMC on each of its two lines; both PMCs are
// planned on line 1 (one of them assigned there after the airline's change): 2 booked, 2 planned, yet line 1 is a PMC
// short.
func TestTheULDsAreShortLineByLine(t *testing.T) {
	members := []phyapi.Member{{ShipmentID: "SH-A", Packs: 6, GrossWeight: kilos(300)}}
	all := benchAs("ops-1", "phy:Read", "ful:Read", "book:Read")
	bk := booking(bookapi.KindAirConsol, 0, kilos(6000))
	bk.Capacity.Lines[0].Capacity.ULDs = []bookapi.CapacityULD{{Type: "PMC", Count: 1}}
	bk.Capacity.Lines = append(bk.Capacity.Lines, bookapi.CapacityLineView{Line: 2, Capacity: bookapi.Capacity{GrossWeight: kilos(3000),
		ULDs: []bookapi.CapacityULD{{Type: "PMC", Count: 1}}}})
	units := []phyapi.PlannedLoadUnit{
		{UnitNo: 1, Kind: phyapi.LoadUnitULD, TypeCode: "PMC", Status: phyapi.UnitStatusPlanned,
			ULD: &phyapi.PlannedULD{BookingID: "BK-1", CapacityVersion: 1, CapacityLine: 1}},
		{UnitNo: 2, Kind: phyapi.LoadUnitULD, TypeCode: "PMC", Status: phyapi.UnitStatusPlanned,
			ULD: &phyapi.PlannedULD{BookingID: "BK-1", CapacityVersion: 1, CapacityLine: 2,
				Assignments: []phyapi.ULDAssignment{{No: 1, BookingID: "BK-1", CapacityVersion: 1, CapacityLine: 1}}}},
	}
	b := &benchWorld{consolidation: phyapi.Consolidation{ConsolidationID: "C-1", Mode: phyapi.ModeAir, Members: members, LoadUnits: units},
		bookings: []bookapi.CarrierBooking{bk}}
	got, err := b.bench(t).GetConsolidationWorkbench(all, GetConsolidationWorkbench{TenantID: "T", ActorID: "ops-1", ConsolidationID: "C-1"})
	if err != nil {
		t.Fatal(err)
	}
	want := []WorkbenchULDCount{{Type: "PMC", Booked: 2, Planned: 2, Short: 1}}
	if fmt.Sprint(got.Capacity.ULDs) != fmt.Sprint(want) {
		t.Fatalf("ULDs %+v, want %+v", got.Capacity.ULDs, want)
	}
	if !slices.ContainsFunc(got.ToDos, func(t ToDo) bool { return t.Kind == "ULDS_SHORT" && t.Subject == "C-1/PMC" }) {
		t.Fatalf("no ULDS_SHORT: %+v", got.ToDos)
	}
}
