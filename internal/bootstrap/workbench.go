package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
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

// The consolidation workbench and the cross-module to-do list (stage 4, V2.116; the owner's acceptance criteria in
// 验收标准_阶段4_执行中的异常.md, "集拼工作台和待办清单", and the decision of 2026-12-02 on the roles). Both are read-only and
// composed by the platform from the modules' own queries; a module keeps its own work lists, and the platform only puts
// them side by side. What a person sees is what they may read: the part of a module whose Read permission they lack is
// left out and named as left out.
//
// The workbench of a consolidation shows, at one time: each house's pieces and weight as planned, loaded, departed,
// offloaded and taken back, its house bill and its link to the booking; the bookings and their capacity versions, and the
// capacity booked against the weight planned; the open discrepancies of carrier facts; the movement and its documents;
// the cost pool; and the consolidation's to-dos.
//
// The to-do list gathers what waits on someone, each item with its module, why, where it is handled and the role it falls
// to: PHY's open discrepancies (receiving to the warehouse, loading to the operator), FUL's dates awaiting the customer,
// pieces awaiting a later flight and one-step operations stopped or not finished, BOOK's bookings awaiting the carrier and
// cut-offs due in the next 48 hours (the operator), SEA's pending items (stuffing and seals to the warehouse, the rest to
// the operator), DOC's pending items (documentation), FIN's pool's pending items (finance or the operator, as the item
// says), and the capacity booked short of the weight planned (the operator). The items of one consolidation (SEA, DOC,
// FIN, FUL's lists and the capacity) are listed when the list is asked for a consolidation or a shipment in one.

// Roles the to-dos fall to (the role bundles of roles.go).
const (
	RoleOps       = "ops"
	RoleDocs      = "docs"
	RoleFinance   = "finance"
	RoleWarehouse = "warehouse"
)

// The modules' queries the workbench reads.
type (
	WorkbenchPHY interface {
		GetConsolidation(context.Context, phyapi.GetConsolidation) (phyapi.Consolidation, error)
		GetConsolMembership(context.Context, phyapi.GetConsolMembership) (phyapi.ConsolMembership, error)
		GetPhysicalCostBasis(context.Context, phyapi.GetPhysicalCostBasis) (phyapi.PhysicalCostBasis, error)
		ListOpenDiscrepancies(context.Context, phyapi.ListOpenDiscrepancies) ([]phyapi.OpenDiscrepancy, error)
	}
	WorkbenchFUL interface {
		GetShipmentExecution(context.Context, fulapi.GetShipmentExecution) (fulapi.ShipmentExecution, error)
		ListDateChangesAwaitingCustomer(context.Context, fulapi.ListDateChangesAwaitingCustomer) ([]fulapi.DateChangeAwaitingCustomer, error)
		ListPiecesAwaitingFlight(context.Context, fulapi.ListPiecesAwaitingFlight) ([]fulapi.PiecesAwaitingFlight, error)
		ListExecutionOperations(context.Context, fulapi.ListExecutionOperations) ([]fulapi.ExecutionOperation, error)
	}
	WorkbenchBOOK interface {
		ListCapacityForConsumer(context.Context, bookapi.ListCapacityForConsumer) ([]bookapi.CarrierBooking, error)
		ListBookingsAwaitingCarrier(context.Context, bookapi.ListBookingsAwaitingCarrier) ([]bookapi.BookingSummary, error)
		ListCutOffsDue(context.Context, bookapi.ListCutOffsDue) ([]bookapi.CutOffDue, error)
	}
	WorkbenchAIR interface {
		FindAirMovementByConsolidation(context.Context, airapi.FindAirMovementByConsolidation) (airapi.AirMovement, error)
	}
	WorkbenchSEA interface {
		FindOceanMovementByConsolidation(context.Context, seaapi.FindOceanMovementByConsolidation) (seaapi.OceanMovement, error)
		GetPendingItems(context.Context, seaapi.GetPendingItems) ([]seaapi.PendingItem, error)
	}
	WorkbenchDOC interface {
		ListDocumentsForConsolidation(context.Context, docapi.ListDocumentsForConsolidation) ([]docapi.DocumentSummary, error)
		GetPendingItemsOfMovement(context.Context, docapi.GetPendingItemsOfMovement) ([]docapi.PendingItem, error)
	}
	WorkbenchFIN interface {
		GetConsolProfit(context.Context, finapi.GetConsolProfit) (finapi.ConsolProfit, error)
		GetConsolCostPoolPendingItems(context.Context, finapi.GetConsolCostPoolPendingItems) ([]finapi.PoolPendingItem, error)
	}
)

// Workbench composes the workbench and the to-do list.
type Workbench struct {
	phy  WorkbenchPHY
	ful  WorkbenchFUL
	book WorkbenchBOOK
	air  WorkbenchAIR
	sea  WorkbenchSEA
	doc  WorkbenchDOC
	fin  WorkbenchFIN
	now  func() time.Time
}

// NewWorkbench composes the modules the workbench reads.
func NewWorkbench(phy WorkbenchPHY, ful WorkbenchFUL, book WorkbenchBOOK, air WorkbenchAIR, sea WorkbenchSEA, doc WorkbenchDOC, fin WorkbenchFIN) (*Workbench, error) {
	if phy == nil || ful == nil || book == nil || air == nil || sea == nil || doc == nil || fin == nil {
		return nil, errors.New("bootstrap: the workbench needs PHY, FUL, BOOK, AIR, SEA, DOC and FIN")
	}
	return &Workbench{phy: phy, ful: ful, book: book, air: air, sea: sea, doc: doc, fin: fin, now: time.Now}, nil
}

// GetConsolidationWorkbench asks for a consolidation's workbench; it needs PHY's and FUL's Read.
type GetConsolidationWorkbench struct {
	TenantID        string
	ActorID         string
	ConsolidationID string
}

// ConsolidationWorkbench is a consolidation's workbench. Omitted names the modules whose part the person may not read.
type ConsolidationWorkbench struct {
	ConsolidationID  string
	Revision         int64
	Mode             string
	Kind             string
	State            string
	PlannedDeparture time.Time
	Houses           []WorkbenchHouse
	Bookings         []WorkbenchBooking
	Capacity         WorkbenchCapacity
	Movement         *WorkbenchMovement
	Discrepancies    []phyapi.OpenDiscrepancy
	Documents        []docapi.DocumentSummary
	Pool             *WorkbenchPool
	ToDos            []ToDo
	Omitted          []string
}

// WorkbenchHouse is a house of the consolidation: PHY's plan and what is loaded and taken back from the carrier, FUL's
// execution (departed, offloaded, awaiting a later flight, by flight; the booking its main carriage is linked to and
// whether the departure waits for the customer's answer), and its house bill on the movement.
type WorkbenchHouse struct {
	ShipmentID          string
	PlannedPacks        int64
	PlannedGrossWeight  kernel.Quantity
	LoadedPacks         int64
	LoadedGrossWeight   kernel.Quantity
	TakenBackPacks      int64
	DepartedPacks       int64
	OffloadedPacks      int64
	AwaitingLaterFlight int64
	Flights             []fulapi.FlightPieces
	ExecutionStatus     string
	BookingID           string
	CapacityVersion     int
	AwaitingCustomer    bool
	HouseBill           string
}

// WorkbenchBooking is a booking of the consolidation: its state and capacity version, and each line's capacity.
type WorkbenchBooking struct {
	BookingID       string
	Status          string
	Revision        int64
	CapacityVersion int
	Lines           []WorkbenchCapacityLine
	References      []bookapi.CarrierReference
}

type WorkbenchCapacityLine struct {
	Line        int
	Pieces      int64
	GrossWeight kernel.Quantity
}

// WorkbenchCapacity is the capacity booked against the weight the houses plan, in grams, and what is short of it.
type WorkbenchCapacity struct {
	BookedPieces       int64
	PlannedPieces      int64
	BookedGrossWeight  kernel.Quantity
	PlannedGrossWeight kernel.Quantity
	ShortGrossWeight   kernel.Quantity // zero when the booking carries the plan
	ShortPieces        int64
}

// WorkbenchMovement is the consolidation's AIR or SEA movement in force.
type WorkbenchMovement struct {
	Mode       string
	MovementID string
	State      string
	BookingID  string
	MasterBill string
}

// WorkbenchPool is the consolidation's cost pool.
type WorkbenchPool struct {
	PoolID       string
	State        string
	PendingItems int
}

// ListToDos asks for the to-dos, of one consolidation, shipment, module (PHY, FUL, BOOK, SEA, DOC, FIN) or role (ops,
// docs, finance, warehouse) when given.
type ListToDos struct {
	TenantID        string
	ActorID         string
	ConsolidationID string
	ShipmentID      string
	Module          string
	Role            string
}

// ToDoList is the to-do list. Omitted names the modules whose items the person may not read; Scope says what was looked
// at: a consolidation's items need the consolidation, or a shipment in it.
type ToDoList struct {
	Items   []ToDo
	Omitted []string
	Scope   string
}

// ToDo is what waits on someone: the module it is in, its kind, the consolidation and shipment, what it is about, why,
// where it is handled (a route of the API), the role it falls to, whether it holds something back and since when.
type ToDo struct {
	Module          string
	Kind            string
	Role            string
	ConsolidationID string
	ShipmentID      string
	Subject         string
	Why             string
	Where           string
	Blocking        bool
	Since           time.Time
}

// readable is whether the person may read a module: its Read, and for FIN its cost views' ReadProfit.
func readable(ctx context.Context, tenant, actor, module string) bool {
	action := identity.ActionRead
	if module == "FIN" {
		action = finapi.ActionReadProfit
	}
	return identity.Authorize(ctx, strings.ToLower(module), tenant, actor, action) == nil
}

// GetConsolidationWorkbench answers a consolidation's workbench.
func (w *Workbench) GetConsolidationWorkbench(ctx context.Context, q GetConsolidationWorkbench) (ConsolidationWorkbench, error) {
	if !readable(ctx, q.TenantID, q.ActorID, "PHY") || !readable(ctx, q.TenantID, q.ActorID, "FUL") {
		return ConsolidationWorkbench{}, fmt.Errorf("%w: the workbench needs phy:Read and ful:Read", fulapi.ErrUnauthorized)
	}
	c, err := w.phy.GetConsolidation(ctx, phyapi.GetConsolidation{TenantID: q.TenantID, ConsolidationID: q.ConsolidationID})
	if err != nil {
		return ConsolidationWorkbench{}, err
	}
	out := ConsolidationWorkbench{ConsolidationID: c.ConsolidationID, Revision: c.Revision, Mode: c.Mode, Kind: c.Kind, State: c.State,
		PlannedDeparture: c.Current.PlannedDeparture, Houses: []WorkbenchHouse{}, Bookings: []WorkbenchBooking{}, Discrepancies: []phyapi.OpenDiscrepancy{},
		Documents: []docapi.DocumentSummary{}, ToDos: []ToDo{}, Omitted: []string{}}
	basis, err := w.phy.GetPhysicalCostBasis(ctx, phyapi.GetPhysicalCostBasis{TenantID: q.TenantID, ConsolidationID: q.ConsolidationID})
	if err != nil {
		return ConsolidationWorkbench{}, err
	}
	var plannedGrams, plannedPieces int64
	for _, m := range c.Members {
		h := WorkbenchHouse{ShipmentID: m.ShipmentID, PlannedPacks: m.Packs, PlannedGrossWeight: m.GrossWeight}
		plannedGrams, plannedPieces = plannedGrams+grams(m.GrossWeight), plannedPieces+m.Packs
		if i := slices.IndexFunc(basis.Houses, func(b phyapi.HouseCostBasis) bool { return b.ShipmentID == m.ShipmentID }); i >= 0 {
			b := basis.Houses[i]
			h.LoadedPacks, h.LoadedGrossWeight = b.LoadedPacks, b.LoadedGrossWeight
			if b.TakenBack != nil {
				h.TakenBackPacks = b.TakenBack.Packs
			}
		}
		x, err := w.ful.GetShipmentExecution(ctx, fulapi.GetShipmentExecution{TenantID: q.TenantID, ShipmentID: m.ShipmentID})
		if err != nil {
			return ConsolidationWorkbench{}, err
		}
		h.DepartedPacks, h.OffloadedPacks, h.AwaitingLaterFlight, h.Flights, h.ExecutionStatus, h.AwaitingCustomer =
			x.DepartedPacks, x.OffloadedPacks, x.AwaitingLaterFlight, x.Flights, x.ExecutionStatus, x.AwaitingCustomer
		if x.CurrentLink > 0 && x.CurrentLink <= len(x.Links) {
			h.BookingID, h.CapacityVersion = x.Links[x.CurrentLink-1].BookingID, x.Links[x.CurrentLink-1].CapacityVersion
		}
		out.Houses = append(out.Houses, h)
	}
	if out.Discrepancies, err = w.phy.ListOpenDiscrepancies(ctx, phyapi.ListOpenDiscrepancies{TenantID: q.TenantID, ConsolidationID: q.ConsolidationID,
		Limit: 200}); err != nil {
		return ConsolidationWorkbench{}, err
	}
	var bookedGrams, bookedPieces int64
	if readable(ctx, q.TenantID, q.ActorID, "BOOK") {
		bookings, err := w.book.ListCapacityForConsumer(ctx, bookapi.ListCapacityForConsumer{TenantID: q.TenantID, ConsolidationID: q.ConsolidationID})
		if err != nil {
			return ConsolidationWorkbench{}, err
		}
		for _, b := range bookings {
			v := WorkbenchBooking{BookingID: b.BookingID, Status: b.Status, Revision: b.Revision, CapacityVersion: b.Capacity.Version, References: b.References}
			for _, l := range b.Capacity.Lines {
				v.Lines = append(v.Lines, WorkbenchCapacityLine{Line: l.Line, Pieces: l.Capacity.Pieces, GrossWeight: l.Capacity.GrossWeight})
				bookedGrams, bookedPieces = bookedGrams+grams(l.Capacity.GrossWeight), bookedPieces+l.Capacity.Pieces
			}
			out.Bookings = append(out.Bookings, v)
		}
		out.Capacity = WorkbenchCapacity{BookedPieces: bookedPieces, PlannedPieces: plannedPieces, BookedGrossWeight: gramsQ(bookedGrams),
			PlannedGrossWeight: gramsQ(plannedGrams), ShortGrossWeight: gramsQ(max(plannedGrams-bookedGrams, 0)), ShortPieces: max(plannedPieces-bookedPieces, 0)}
	} else {
		out.Omitted = append(out.Omitted, "BOOK")
	}
	movement, bills, movementOmitted := w.movement(ctx, q.TenantID, q.ActorID, c.Mode, q.ConsolidationID)
	out.Movement = movement
	if movementOmitted != "" {
		out.Omitted = append(out.Omitted, movementOmitted)
	}
	for i := range out.Houses {
		out.Houses[i].HouseBill = bills[out.Houses[i].ShipmentID]
	}
	if readable(ctx, q.TenantID, q.ActorID, "DOC") {
		if out.Documents, err = w.doc.ListDocumentsForConsolidation(ctx, docapi.ListDocumentsForConsolidation{TenantID: q.TenantID, ConsolidationID: q.ConsolidationID}); err != nil {
			return ConsolidationWorkbench{}, err
		}
	} else {
		out.Omitted = append(out.Omitted, "DOC")
	}
	if readable(ctx, q.TenantID, q.ActorID, "FIN") {
		p, err := w.fin.GetConsolProfit(ctx, finapi.GetConsolProfit{TenantID: q.TenantID, ConsolidationID: q.ConsolidationID})
		switch {
		case errors.Is(err, finapi.ErrNotFound): // no pool opened yet
		case err != nil:
			return ConsolidationWorkbench{}, err
		default:
			items, err := w.fin.GetConsolCostPoolPendingItems(ctx, finapi.GetConsolCostPoolPendingItems{TenantID: q.TenantID, PoolID: p.PoolID})
			if err != nil {
				return ConsolidationWorkbench{}, err
			}
			out.Pool = &WorkbenchPool{PoolID: p.PoolID, State: p.State, PendingItems: len(items)}
		}
	} else {
		out.Omitted = append(out.Omitted, "FIN")
	}
	list, err := w.ListToDos(ctx, ListToDos{TenantID: q.TenantID, ActorID: q.ActorID, ConsolidationID: q.ConsolidationID})
	if err != nil {
		return ConsolidationWorkbench{}, err
	}
	out.ToDos = list.Items
	return out, nil
}

// movement is the consolidation's movement in force and its live houses' bill numbers by shipment; the module is named
// when the person may not read it.
func (w *Workbench) movement(ctx context.Context, tenant, actor, mode, consolidation string) (*WorkbenchMovement, map[string]string, string) {
	bills := map[string]string{}
	if mode == "SEA" {
		if !readable(ctx, tenant, actor, "SEA") {
			return nil, bills, "SEA"
		}
		m, err := w.sea.FindOceanMovementByConsolidation(ctx, seaapi.FindOceanMovementByConsolidation{TenantID: tenant, ConsolidationID: consolidation})
		if err != nil { // none in force, or more than one (a container rolled): the workbench shows none
			return nil, bills, ""
		}
		for _, h := range m.Houses {
			bills[h.ShipmentID] = h.HBL
		}
		return &WorkbenchMovement{Mode: "SEA", MovementID: m.MovementID, State: m.State, BookingID: m.BookingID, MasterBill: m.MasterBillNumber}, bills, ""
	}
	if !readable(ctx, tenant, actor, "AIR") {
		return nil, bills, "AIR"
	}
	m, err := w.air.FindAirMovementByConsolidation(ctx, airapi.FindAirMovementByConsolidation{TenantID: tenant, ConsolidationID: consolidation})
	if err != nil {
		return nil, bills, ""
	}
	for _, h := range m.Houses {
		bills[h.ShipmentID] = h.HAWB
	}
	return &WorkbenchMovement{Mode: "AIR", MovementID: m.MovementID, State: m.State, BookingID: m.BookingID, MasterBill: m.MAWB}, bills, ""
}

// ListToDos answers the to-do list.
func (w *Workbench) ListToDos(ctx context.Context, q ListToDos) (ToDoList, error) {
	out := ToDoList{Items: []ToDo{}, Omitted: []string{}}
	can := func(module string) bool {
		if readable(ctx, q.TenantID, q.ActorID, module) {
			return true
		}
		if !slices.Contains(out.Omitted, module) {
			out.Omitted = append(out.Omitted, module)
		}
		return false
	}
	consolidation := q.ConsolidationID
	if consolidation == "" && q.ShipmentID != "" && can("PHY") {
		if m, err := w.phy.GetConsolMembership(ctx, phyapi.GetConsolMembership{TenantID: q.TenantID, ShipmentID: q.ShipmentID}); err == nil && m.Live {
			consolidation = m.Consolidation.ConsolidationID
		}
	}
	out.Scope = "the tenant's discrepancies, one-step operations, bookings awaiting the carrier and cut-offs due; a consolidation's other items need the consolidation or a shipment in it"
	if consolidation != "" {
		out.Scope = "consolidation " + consolidation
	}
	add := func(t ToDo) { out.Items = append(out.Items, t) }
	if can("PHY") {
		open, err := w.phy.ListOpenDiscrepancies(ctx, phyapi.ListOpenDiscrepancies{TenantID: q.TenantID, ConsolidationID: consolidation, Limit: 200})
		if err != nil {
			return ToDoList{}, err
		}
		for _, d := range open {
			t := ToDo{Module: "PHY", Kind: d.Kind, ConsolidationID: d.ConsolidationID, ShipmentID: d.ShipmentID, Since: d.RaisedAt, Blocking: true,
				Why: fmt.Sprintf("%s: %d expected, %d observed", d.Kind, d.Expected, d.Observed)}
			if d.ExecutionID != "" { // loading
				t.Role, t.Subject, t.Where = RoleOps, fmt.Sprintf("%s/%d", d.ExecutionID, d.DiscrepancyNo),
					fmt.Sprintf("POST /v1/load-executions/%s/discrepancies/%d/resolve", d.ExecutionID, d.DiscrepancyNo)
			} else { // receiving
				t.Role, t.Subject, t.Where = RoleWarehouse, fmt.Sprintf("%s/%d", d.LotID, d.DiscrepancyNo),
					fmt.Sprintf("POST /v1/cargo-lots/%s/discrepancies/%d/resolve", d.LotID, d.DiscrepancyNo)
			}
			add(t)
		}
	}
	if can("FUL") {
		for _, state := range []string{fulapi.OperationStopped, fulapi.OperationRunning} {
			ops, err := w.ful.ListExecutionOperations(ctx, fulapi.ListExecutionOperations{TenantID: q.TenantID, State: state, ConsolidationID: consolidation,
				ShipmentID: q.ShipmentID, Limit: 100})
			if err != nil {
				return ToDoList{}, err
			}
			for _, o := range ops {
				t := ToDo{Module: "FUL", Kind: "ONE_STEP_" + o.State, Role: RoleOps, ConsolidationID: o.ConsolidationID, Subject: o.OperationID, Since: o.RequestedAt,
					Blocking: true, Where: "POST /v1/operations/" + o.OperationID + "/abandon, or the same request sent again"}
				if len(o.Shipments) > 0 {
					t.ShipmentID = o.Shipments[0]
				}
				if o.NextStep > 0 {
					s := o.Steps[o.NextStep-1]
					t.Why = fmt.Sprintf("%s asked by %s stopped at step %d (%s %s)", o.Kind, o.RequestedBy, s.No, s.Module, s.Command)
					if s.Refusal != "" {
						t.Why += ": " + s.Refusal
					} else if s.State == fulapi.StepIssued {
						t.Why += ": its outcome is not recorded; send the same request again"
					}
				}
				add(t)
			}
		}
		if consolidation != "" {
			dates, err := w.ful.ListDateChangesAwaitingCustomer(ctx, fulapi.ListDateChangesAwaitingCustomer{TenantID: q.TenantID, ConsolidationID: consolidation})
			if err != nil {
				return ToDoList{}, err
			}
			for _, d := range dates {
				why := fmt.Sprintf("the departure of %s on booking %s lies outside the window the customer agreed to", d.Departure.UTC().Format(time.RFC3339), d.BookingID)
				if d.Refused {
					why += "; the customer refused it"
				}
				add(ToDo{Module: "FUL", Kind: "DATE_CHANGE_AWAITING_CUSTOMER", Role: RoleOps, ConsolidationID: d.ConsolidationID, ShipmentID: d.ShipmentID,
					Subject: d.ShipmentID, Why: why, Blocking: true, Where: "POST /v1/shipments/" + d.ShipmentID + "/date-answers"})
			}
			pieces, err := w.ful.ListPiecesAwaitingFlight(ctx, fulapi.ListPiecesAwaitingFlight{TenantID: q.TenantID, ConsolidationID: consolidation})
			if err != nil {
				return ToDoList{}, err
			}
			for _, p := range pieces {
				add(ToDo{Module: "FUL", Kind: "PIECES_AWAITING_FLIGHT", Role: RoleOps, ConsolidationID: p.ConsolidationID, ShipmentID: p.ShipmentID, Subject: p.ShipmentID,
					Why: fmt.Sprintf("%d of %d pieces offloaded and not departed since", p.Pieces, p.PlannedPacks), Where: "GET /v1/shipments/" + p.ShipmentID + "/execution"})
			}
		}
	}
	if can("BOOK") {
		mine := func(consumer string) bool { return consolidation == "" || consumer == consolidation }
		awaiting, err := w.book.ListBookingsAwaitingCarrier(ctx, bookapi.ListBookingsAwaitingCarrier{TenantID: q.TenantID, SentBefore: w.now().UTC(), Limit: 200})
		if err != nil {
			return ToDoList{}, err
		}
		for _, b := range awaiting {
			if mine(b.ConsumerID) {
				add(ToDo{Module: "BOOK", Kind: "AWAITING_CARRIER", Role: RoleOps, ConsolidationID: b.ConsumerID, Subject: b.BookingID, Since: b.PendingSince,
					Why: "the booking (" + b.Status + ") waits for the carrier's answer", Where: "GET /v1/bookings/" + b.BookingID})
			}
		}
		now := w.now().UTC()
		due, err := w.book.ListCutOffsDue(ctx, bookapi.ListCutOffsDue{TenantID: q.TenantID, From: now, Until: now.Add(48 * time.Hour), Limit: 200})
		if err != nil {
			return ToDoList{}, err
		}
		for _, d := range due {
			if mine(d.ConsumerID) {
				add(ToDo{Module: "BOOK", Kind: "CUT_OFF_DUE", Role: RoleOps, ConsolidationID: d.ConsumerID, Subject: d.BookingID,
					Why: fmt.Sprintf("a cut-off of line %d is due within 48 hours", d.Line), Where: "GET /v1/bookings/" + d.BookingID})
			}
		}
	}
	if consolidation != "" {
		if err := w.consolidationToDos(ctx, q, consolidation, can, add); err != nil {
			return ToDoList{}, err
		}
	}
	out.Items = slices.DeleteFunc(out.Items, func(t ToDo) bool {
		return (q.Module != "" && t.Module != q.Module) || (q.Role != "" && t.Role != q.Role) || (q.ShipmentID != "" && t.ShipmentID != "" && t.ShipmentID != q.ShipmentID)
	})
	slices.SortStableFunc(out.Items, func(a, b ToDo) int {
		if a.Blocking != b.Blocking {
			if a.Blocking {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Module+a.ShipmentID+a.Subject, b.Module+b.ShipmentID+b.Subject)
	})
	return out, nil
}

// consolidationToDos are the items of one consolidation: SEA's or DOC's of its movement, FIN's of its pool, and the
// capacity booked short of the weight planned.
func (w *Workbench) consolidationToDos(ctx context.Context, q ListToDos, consolidation string, can func(string) bool, add func(ToDo)) error {
	if !can("PHY") {
		return nil
	}
	c, err := w.phy.GetConsolidation(ctx, phyapi.GetConsolidation{TenantID: q.TenantID, ConsolidationID: consolidation})
	if err != nil {
		return err
	}
	movement, _, _ := w.movement(ctx, q.TenantID, q.ActorID, c.Mode, consolidation)
	if movement != nil && movement.Mode == "SEA" && can("SEA") {
		items, err := w.sea.GetPendingItems(ctx, seaapi.GetPendingItems{TenantID: q.TenantID, MovementID: movement.MovementID})
		if err != nil {
			return err
		}
		for _, i := range items {
			role := RoleOps
			if slices.Contains([]string{seaapi.PendingContainerNoSeal, seaapi.PendingHouseNotStuffed, seaapi.PendingHousePacks, seaapi.PendingSealNotOnContainer}, i.Kind) {
				role = RoleWarehouse
			}
			t := ToDo{Module: "SEA", Kind: i.Kind, Role: role, ConsolidationID: consolidation, Subject: i.SubjectID, Why: i.Message, Blocking: i.Blocking,
				Where: "GET /v1/ocean-movements/" + movement.MovementID + "/pending"}
			if i.Scope == seaapi.PendingScopeHouse {
				t.ShipmentID = i.SubjectID
			}
			add(t)
		}
	}
	if movement != nil && can("DOC") {
		items, err := w.doc.GetPendingItemsOfMovement(ctx, docapi.GetPendingItemsOfMovement{TenantID: q.TenantID, MovementID: movement.MovementID})
		if err != nil {
			return err
		}
		for _, i := range items {
			add(ToDo{Module: "DOC", Kind: i.Kind, Role: RoleDocs, ConsolidationID: consolidation, ShipmentID: i.ShipmentID, Subject: i.DocumentID, Why: i.Message,
				Blocking: i.Blocking, Where: "GET /v1/documents/" + i.DocumentID})
		}
	}
	if can("FIN") {
		p, err := w.fin.GetConsolProfit(ctx, finapi.GetConsolProfit{TenantID: q.TenantID, ConsolidationID: consolidation})
		if err != nil && !errors.Is(err, finapi.ErrNotFound) {
			return err
		}
		if err == nil {
			items, err := w.fin.GetConsolCostPoolPendingItems(ctx, finapi.GetConsolCostPoolPendingItems{TenantID: q.TenantID, PoolID: p.PoolID})
			if err != nil {
				return err
			}
			for _, i := range items {
				role := RoleFinance
				if strings.EqualFold(i.Actor, "OPS") || strings.EqualFold(i.Actor, "OPERATIONS") {
					role = RoleOps
				}
				add(ToDo{Module: "FIN", Kind: i.Kind, Role: role, ConsolidationID: consolidation, ShipmentID: i.ShipmentID, Subject: fmt.Sprintf("%s/%d", p.PoolID, i.LineNo),
					Why: i.Message, Blocking: true, Where: "GET /v1/fin/pools/" + p.PoolID + "/pending"})
			}
		}
	}
	if can("BOOK") {
		bookings, err := w.book.ListCapacityForConsumer(ctx, bookapi.ListCapacityForConsumer{TenantID: q.TenantID, ConsolidationID: consolidation})
		if err != nil {
			return err
		}
		var booked, planned, bookedPieces, plannedPieces int64
		for _, b := range bookings {
			for _, l := range b.Capacity.Lines {
				booked, bookedPieces = booked+grams(l.Capacity.GrossWeight), bookedPieces+l.Capacity.Pieces
			}
		}
		for _, m := range c.Members {
			planned, plannedPieces = planned+grams(m.GrossWeight), plannedPieces+m.Packs
		}
		if len(bookings) > 0 && (planned > booked || plannedPieces > bookedPieces) {
			add(ToDo{Module: "BOOK", Kind: "CAPACITY_SHORT", Role: RoleOps, ConsolidationID: consolidation, Subject: consolidation, Blocking: true,
				Why: fmt.Sprintf("booked %d kg and %d pieces, the houses plan %d kg and %d pieces: move a house to another consolidation", booked/1000, bookedPieces,
					planned/1000, plannedPieces), Where: "POST /v1/operations/change-consolidation"})
		}
	}
	return nil
}

// grams is a weight in grams (rounded up), zero for a unit the workbench does not know.
func grams(q kernel.Quantity) int64 {
	factor := map[kernel.UnitCode]float64{"GRM": 1, "KGM": 1000, "TNE": 1_000_000, "LBR": 453.59237}[q.Unit]
	return int64(math.Ceil(float64(q.Amount) * factor))
}

func gramsQ(n int64) kernel.Quantity { return kernel.Quantity{Unit: "GRM", Amount: n} }
