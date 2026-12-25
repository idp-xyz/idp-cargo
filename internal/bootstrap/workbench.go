package bootstrap

import (
	"context"
	"errors"
	"fmt"
	orgapi "go.idp.xyz/idp-cargo/internal/contexts/org/api"
	"log/slog"
	"math"
	"slices"
	"strings"
	"time"

	airapi "go.idp.xyz/idp-cargo/internal/contexts/air/api"
	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	finapi "go.idp.xyz/idp-cargo/internal/contexts/fin/api"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	seaapi "go.idp.xyz/idp-cargo/internal/contexts/sea/api"
	"go.idp.xyz/idp-cargo/internal/foundation/httpapi"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// The consolidation workbench and the cross-module to-do list (stage 4, V2.116; the owner's acceptance criteria in
// 验收标准_阶段4_执行中的异常.md, "集拼工作台和待办清单", and the decision of 2026-12-02 on the roles). Both are read-only and
// composed by the platform from the modules' own queries; a module keeps its own work lists, and the platform only puts
// them side by side.
//
// What a person sees is what they may read. The workbench needs PHY's and FUL's Read. Another module's part, and the
// to-dos drawn from it, need that module's Read (FIN's cost pool its ReadProfit); a part left out is named in Omitted.
// FIN's pool items that fall to the operator carry no amount, and are listed to whoever may read FIN at all ("FIN:ReadProfit"
// in Omitted then says finance's own items were left out); so is the pool's state (V2.117). A module that fails to answer is named in Unavailable (only
// named: its cause is logged with the request's correlation id, never told to the caller) and its part is empty; PHY and
// FUL, which the workbench is built on, fail it. A list that reached its limit is named in Truncated.
//
// The workbench of a consolidation shows, at one time: each house's pieces and weight as planned, loaded, taken back,
// departed, offloaded and awaiting a later flight, its house bill and its link to the booking; the bookings and their
// capacity versions, and the capacity booked against the houses' plan, compared in what the booking's kind carries (an
// air booking pieces and weight, a co-load weight; a container booking holds containers, whose fill is PHY's); the open
// discrepancies; every movement in force (a sea consolidation sails on one per booking line once a container rolled)
// and the documents; the cost pool; and the consolidation's to-dos.
//
// The to-do list gathers what waits on someone, each item with its module, why, where it is handled and the role it falls
// to by the owner's default: PHY's discrepancies (receiving to the warehouse, loading to the operator); FUL's dates
// awaiting the customer, pieces awaiting a later flight and one-step operations stopped or not finished (the operator);
// BOOK's bookings awaiting the carrier, cut-offs due in the next 48 hours and the capacity short of the plan (the
// operator); SEA's pending items (stuffing and seals to the warehouse, the rest to the operator); DOC's (documentation);
// FIN's pool's (finance or the operator, as the item says). Without a consolidation the list is the tenant's, apart from
// the items of a consolidation's movements, pool and capacity, which need the consolidation or a shipment in it.

// Roles the to-dos fall to (the role bundles of roles.go).
const (
	RoleOps        = "ops"
	RoleDocs       = "docs"
	RoleCompliance = "compliance" // V2.155
	RoleFinance    = "finance"
	RoleWarehouse  = "warehouse"
)

// The modules the to-dos come from, and the roles, that the list may be filtered by.
var (
	toDoModules = []string{"PHY", "FUL", "BOOK", "SEA", "DOC", "FIN", "EVT", "CUS", "PLATFORM", "ORG"}
	toDoRoles   = []string{RoleOps, RoleDocs, RoleFinance, RoleWarehouse, RolePrivacy}
)

// How the capacity is compared with the houses' plan.
const (
	ComparedPiecesAndWeight = "PIECES_AND_WEIGHT" // an air consolidation's booking
	ComparedWeight          = "WEIGHT"            // a co-load: space bought by weight; an air booking on ULDs (V2.119), whose pieces are counted at build-up
)

// The limits of the lists the workbench reads; a list that reaches its limit is named in Truncated.
const (
	listLimit       = 200
	operationsLimit = 100
)

// The modules' queries the workbench reads.
type (
	WorkbenchPHY interface {
		GetConsolidation(context.Context, phyapi.GetConsolidation) (phyapi.Consolidation, error)
		GetConsolMembership(context.Context, phyapi.GetConsolMembership) (phyapi.ConsolMembership, error)
		GetPhysicalCostBasis(context.Context, phyapi.GetPhysicalCostBasis) (phyapi.PhysicalCostBasis, error)
		ListOpenDiscrepancies(context.Context, phyapi.ListOpenDiscrepancies) ([]phyapi.OpenDiscrepancy, error)
		ListReopenedReconciliations(context.Context, phyapi.ListReopenedReconciliations) ([]phyapi.ReopenedReconciliation, error) // (V2.133)
		ListConditionChangesToSettle(context.Context, phyapi.ListConditionChangesToSettle) ([]phyapi.ConditionToSettle, error)    // (V2.138)
		ListUnstatedLoadLines(context.Context, phyapi.ListUnstatedLoadLines) ([]phyapi.UnstatedLoadLine, error)                   // (V2.139)
		ListLineCorrectionsToReview(context.Context, phyapi.ListLineCorrectionsToReview) ([]phyapi.LineCorrectionToReview, error) // (V2.140)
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
		ListOceanMovementsByConsolidation(context.Context, seaapi.ListOceanMovementsByConsolidation) ([]seaapi.OceanMovement, error)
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
	// WorkbenchEVT is EVT's open exception cases (V2.144).
	WorkbenchEVT interface {
		ListExceptionCases(context.Context, evtapi.ListExceptionCases) ([]evtapi.ExceptionCase, error)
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
	evt  WorkbenchEVT // nil: no exception cases
	now  func() time.Time
	// the customs to-dos (V2.148); nil: none
	cus        WorkbenchCUS
	comOrders  WorkbenchCOMOrders
	departures WorkbenchFULDepartures
	inbox      WorkbenchInbox      // V2.158; nil: none
	dispatches WorkbenchDispatches // V2.159; nil: none
	postings   WorkbenchPostings   // V2.163; nil: none
	fapiao     WorkbenchFapiao     // V2.165; nil: none
	inbound    WorkbenchInbound    // V2.170; nil: none
	privacy    *PersonalData       // V2.172; nil: none
	archived   interface {
		ListLongArchivedContacts(ctx context.Context, q orgapi.ListLongArchivedContacts) ([]orgapi.ArchivedPartyContacts, error)
	}
}

// WithCases has the to-do lists show EVT's open exception cases, each in place of the to-dos it stands for (V2.144;
// the owner's twenty-eighth decision, 1).
func (w *Workbench) WithCases(evt WorkbenchEVT) *Workbench {
	w.evt = evt
	return w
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

// ConsolidationWorkbench is a consolidation's workbench.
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
	Movements        []WorkbenchMovement
	Discrepancies    []phyapi.OpenDiscrepancy
	Documents        []docapi.DocumentSummary
	Pool             *WorkbenchPool
	ToDos            []ToDo
	Omitted          []string // modules the person may not read
	Unavailable      []string // modules that failed to answer (the cause is logged)
	Truncated        []string // lists that reached their limit
}

// WorkbenchHouse is a house of the consolidation: PHY's plan and what is loaded and taken back from the carrier, FUL's
// execution (departed, offloaded, awaiting a later flight, by flight; the booking its main carriage is linked to and
// whether the departure waits for the customer's answer), and its house bill on the movement that carries it.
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
	HouseBills          []WorkbenchHouseBill
}

// WorkbenchHouseBill is a house's bill on a movement carrying it; a sea house split over containers that sailed apart is
// on more than one.
type WorkbenchHouseBill struct {
	MovementID string
	Number     string
}

// WorkbenchBooking is a booking of the consolidation: its kind, state and capacity version, and each line's capacity.
type WorkbenchBooking struct {
	BookingID       string
	Kind            string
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
	Volume      kernel.Quantity
	Equipment   []bookapi.Equipment
}

// WorkbenchCapacity is the capacity booked against the houses' plan, weights in grams. Compared says how they are
// compared (ComparedPiecesAndWeight or ComparedWeight); when they are not, NotCompared says why and nothing is short.
type WorkbenchCapacity struct {
	Compared           string
	NotCompared        string
	BookedPieces       int64
	PlannedPieces      int64
	BookedGrossWeight  kernel.Quantity
	PlannedGrossWeight kernel.Quantity
	ShortGrossWeight   kernel.Quantity
	ShortPieces        int64
	// ULDs (V2.124) are the ULDs of an air consolidation by type: booked on its bookings, planned (not removed) and built
	// (their build-up completed); Short is what is planned beyond the booking. Left out when there are none.
	ULDs []WorkbenchULDCount `json:",omitempty"`
}

// WorkbenchULDCount is one ULD type's count: booked, planned and built, and planned beyond the booking.
type WorkbenchULDCount struct {
	Type    string
	Booked  int64
	Planned int64
	Built   int64
	Short   int64
}

// WorkbenchMovement is a movement in force of the consolidation, AIR or SEA.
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

// ToDoList is the to-do list, with what was left out, failed or cut (as in the workbench), and its Scope: the
// consolidation looked at, or the tenant.
type ToDoList struct {
	Items       []ToDo
	Omitted     []string
	Unavailable []string
	Truncated   []string
	Scope       string
}

// ToDo is what waits on someone: the module it is in, its kind, the consolidation and shipment (Shipments, when it
// concerns several), what it is about, why, where it is handled, the role it falls to, whether it holds something back
// and since when.
type ToDo struct {
	Module          string
	Kind            string
	Severity        string `json:",omitempty"` // an exception case's (V2.144)
	Status          string `json:",omitempty"` // an exception case's: PENDING or IN_PROGRESS
	Assignee        string `json:",omitempty"` // who holds an exception case
	Role            string
	ConsolidationID string
	ShipmentID      string
	Shipments       []string
	Subject         string
	Why             string
	Where           string
	Blocking        bool
	Since           time.Time
	// an exception case's handling limit (V2.145): when it is due, and whether it was marked past it
	DueAt     *time.Time `json:",omitempty"`
	DuePassed bool       `json:",omitempty"`
	// key is the trigger key of the case that stands in this to-do's place, when it has one (BOOK's cut-off of a first
	// leg and booking awaiting the carrier, V2.145)
	key string
}

// reading is one request's reading: who reads, and what was left out, failed or cut.
type reading struct {
	ctx                           context.Context
	tenant, actor                 string
	omitted, unavailable, cut     []string
	finAll, finOperations, finSet bool
}

func (w *Workbench) reading(ctx context.Context, tenant, actor string) *reading {
	return &reading{ctx: ctx, tenant: tenant, actor: actor, omitted: []string{}, unavailable: []string{}, cut: []string{}}
}

func (r *reading) allowed(module, action string) bool {
	return identity.Authorize(r.ctx, strings.ToLower(module), r.tenant, r.actor, action) == nil
}

// can is whether the person may read a module; one they may not is named in Omitted.
func (r *reading) can(module string) bool {
	if r.allowed(module, identity.ActionRead) {
		return true
	}
	note(&r.omitted, module)
	return false
}

// fin is what of FIN the person may read: the pool and every item with ReadProfit, the operator's items (which carry no
// amount) with Read.
func (r *reading) fin() (all, operations bool) {
	if !r.finSet {
		r.finSet = true
		r.finAll = r.allowed("FIN", finapi.ActionReadProfit)
		r.finOperations = r.finAll || r.allowed("FIN", identity.ActionRead)
	}
	switch {
	case r.finAll:
	case r.finOperations:
		note(&r.omitted, "FIN:ReadProfit")
	default:
		note(&r.omitted, "FIN")
	}
	return r.finAll, r.finOperations
}

// failed names a module that failed to answer; its cause is logged, never told to the caller.
func (r *reading) failed(module string, err error) {
	slog.ErrorContext(r.ctx, "workbench: a module failed to answer", "correlation_id", httpapi.CorrelationID(r.ctx), "module", module, "error", err)
	note(&r.unavailable, module)
}

func (r *reading) limit(list string, n, limit int) {
	if n >= limit {
		note(&r.cut, list)
	}
}

func note(list *[]string, s string) {
	if !slices.Contains(*list, s) {
		*list = append(*list, s)
	}
}

// consolRead is what is read once of a consolidation for its workbench and its to-dos.
type consolRead struct {
	c            phyapi.Consolidation
	movements    []WorkbenchMovement
	bills        map[string][]WorkbenchHouseBill // by shipment
	bookings     []bookapi.CarrierBooking
	bookingsRead bool
	pool         *WorkbenchPool
	poolItems    []finapi.PoolPendingItem
}

func (w *Workbench) readConsolidation(r *reading, id string) (*consolRead, error) {
	c, err := w.phy.GetConsolidation(r.ctx, phyapi.GetConsolidation{TenantID: r.tenant, ConsolidationID: id})
	if err != nil {
		return nil, err
	}
	out := &consolRead{c: c, bills: map[string][]WorkbenchHouseBill{}, movements: []WorkbenchMovement{}}
	if c.Mode == phyapi.ModeSea {
		if r.can("SEA") {
			ms, err := w.sea.ListOceanMovementsByConsolidation(r.ctx, seaapi.ListOceanMovementsByConsolidation{TenantID: r.tenant, ConsolidationID: id})
			if err != nil {
				r.failed("SEA", err)
				ms = nil
			}
			r.limit("SEA movements", len(ms), 50)
			for _, m := range ms {
				out.movements = append(out.movements, WorkbenchMovement{Mode: "SEA", MovementID: m.MovementID, State: m.State, BookingID: m.BookingID, MasterBill: m.MasterBillNumber})
				for _, h := range m.Houses {
					out.bills[h.ShipmentID] = append(out.bills[h.ShipmentID], WorkbenchHouseBill{MovementID: m.MovementID, Number: h.HBL})
				}
			}
		}
	} else if r.can("AIR") {
		m, err := w.air.FindAirMovementByConsolidation(r.ctx, airapi.FindAirMovementByConsolidation{TenantID: r.tenant, ConsolidationID: id})
		switch {
		case errors.Is(err, airapi.ErrNotFound): // no movement opened yet
		case err != nil:
			r.failed("AIR", err)
		default:
			out.movements = append(out.movements, WorkbenchMovement{Mode: "AIR", MovementID: m.MovementID, State: m.State, BookingID: m.BookingID, MasterBill: m.MAWB})
			for _, h := range m.Houses {
				out.bills[h.ShipmentID] = append(out.bills[h.ShipmentID], WorkbenchHouseBill{MovementID: m.MovementID, Number: h.HAWB})
			}
		}
	}
	if r.can("BOOK") {
		if out.bookings, err = w.book.ListCapacityForConsumer(r.ctx, bookapi.ListCapacityForConsumer{TenantID: r.tenant, ConsolidationID: id}); err != nil {
			r.failed("BOOK", err)
		} else {
			out.bookingsRead = true
		}
	}
	if all, operations := r.fin(); operations {
		p, err := w.fin.GetConsolProfit(r.ctx, finapi.GetConsolProfit{TenantID: r.tenant, ConsolidationID: id})
		switch {
		case errors.Is(err, finapi.ErrNotFound): // no pool opened yet
		case err != nil:
			r.failed("FIN", err)
		default:
			items, err := w.fin.GetConsolCostPoolPendingItems(r.ctx, finapi.GetConsolCostPoolPendingItems{TenantID: r.tenant, PoolID: p.PoolID})
			if err != nil {
				r.failed("FIN", err)
				break
			}
			if !all {
				items = slices.DeleteFunc(items, func(i finapi.PoolPendingItem) bool { return i.Actor != "OPERATIONS" })
			}
			// the pool's state carries no amount: whoever may read FIN sees it, with the items they may see (V2.117)
			out.pool, out.poolItems = &WorkbenchPool{PoolID: p.PoolID, State: p.State, PendingItems: len(items)}, items
		}
	}
	return out, nil
}

// GetConsolidationWorkbench answers a consolidation's workbench.
func (w *Workbench) GetConsolidationWorkbench(ctx context.Context, q GetConsolidationWorkbench) (ConsolidationWorkbench, error) {
	r := w.reading(ctx, q.TenantID, q.ActorID)
	if !r.allowed("PHY", identity.ActionRead) || !r.allowed("FUL", identity.ActionRead) {
		return ConsolidationWorkbench{}, fmt.Errorf("%w: the workbench needs phy:Read and ful:Read", fulapi.ErrUnauthorized)
	}
	cr, err := w.readConsolidation(r, q.ConsolidationID)
	if err != nil {
		return ConsolidationWorkbench{}, err
	}
	c := cr.c
	out := ConsolidationWorkbench{ConsolidationID: c.ConsolidationID, Revision: c.Revision, Mode: c.Mode, Kind: c.Kind, State: c.State,
		PlannedDeparture: c.Current.PlannedDeparture, Houses: []WorkbenchHouse{}, Bookings: []WorkbenchBooking{}, Movements: cr.movements,
		Discrepancies: []phyapi.OpenDiscrepancy{}, Documents: []docapi.DocumentSummary{}, Pool: cr.pool}
	basis, err := w.phy.GetPhysicalCostBasis(ctx, phyapi.GetPhysicalCostBasis{TenantID: q.TenantID, ConsolidationID: q.ConsolidationID})
	if err != nil {
		return ConsolidationWorkbench{}, err
	}
	for _, m := range c.Members {
		h := WorkbenchHouse{ShipmentID: m.ShipmentID, PlannedPacks: m.Packs, PlannedGrossWeight: m.GrossWeight}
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
		h.HouseBills = cr.bills[m.ShipmentID]
		if h.HouseBills == nil {
			h.HouseBills = []WorkbenchHouseBill{}
		}
		out.Houses = append(out.Houses, h)
	}
	if out.Discrepancies, err = w.phy.ListOpenDiscrepancies(ctx, phyapi.ListOpenDiscrepancies{TenantID: q.TenantID, ConsolidationID: q.ConsolidationID,
		Limit: listLimit}); err != nil {
		return ConsolidationWorkbench{}, err
	}
	r.limit("PHY discrepancies", len(out.Discrepancies), listLimit)
	for _, b := range cr.bookings {
		v := WorkbenchBooking{BookingID: b.BookingID, Kind: b.Kind, Status: b.Status, Revision: b.Revision, CapacityVersion: b.Capacity.Version}
		for _, ref := range b.References {
			v.References = append(v.References, bookapi.CarrierReference{Type: ref.Type, Value: ref.Value})
		}
		for _, l := range b.Capacity.Lines {
			v.Lines = append(v.Lines, WorkbenchCapacityLine{Line: l.Line, Pieces: l.Capacity.Pieces, GrossWeight: l.Capacity.GrossWeight, Volume: l.Capacity.Volume,
				Equipment: l.Capacity.Equipment})
		}
		out.Bookings = append(out.Bookings, v)
	}
	out.Capacity = capacityOf(cr)
	if r.can("DOC") {
		if docs, err := w.doc.ListDocumentsForConsolidation(ctx, docapi.ListDocumentsForConsolidation{TenantID: q.TenantID, ConsolidationID: q.ConsolidationID}); err != nil {
			r.failed("DOC", err)
		} else {
			out.Documents = docs
		}
	}
	if out.ToDos, err = w.toDos(r, ListToDos{TenantID: q.TenantID, ActorID: q.ActorID, ConsolidationID: q.ConsolidationID}, q.ConsolidationID, cr); err != nil {
		return ConsolidationWorkbench{}, err
	}
	out.Omitted, out.Unavailable, out.Truncated = r.omitted, r.unavailable, r.cut
	return out, nil
}

// capacityOf is the capacity booked against the houses' plan, compared in what the bookings' kind carries.
func capacityOf(cr *consolRead) WorkbenchCapacity {
	var out WorkbenchCapacity
	var planned, booked int64
	known := true
	for _, m := range cr.c.Members {
		g, ok := grams(m.GrossWeight)
		planned, out.PlannedPieces, known = planned+g, out.PlannedPieces+m.Packs, known && ok
	}
	kinds := map[string]bool{}
	onULDs := false
	for _, b := range cr.bookings {
		kinds[b.Kind] = true
		for _, l := range b.Capacity.Lines {
			g, ok := grams(l.Capacity.GrossWeight)
			booked, out.BookedPieces, known = booked+g, out.BookedPieces+l.Capacity.Pieces, known && ok
			onULDs = onULDs || len(l.Capacity.ULDs) > 0
		}
	}
	out.PlannedGrossWeight, out.BookedGrossWeight = gramsQ(planned), gramsQ(booked)
	switch {
	case !cr.bookingsRead:
		out.NotCompared = "BOOK was not read"
	case len(cr.bookings) == 0:
		out.NotCompared = "no booking holds capacity for the consolidation"
	case kinds[bookapi.KindSeaLCLConsolEquipment]:
		out.NotCompared = "the booking holds containers, not weight: what the containers take is PHY's"
	case !known:
		out.NotCompared = "a weight is in a unit the workbench does not convert"
	case kinds[bookapi.KindSeaLCLCoLoad], onULDs:
		// a booking on ULDs states no pieces, or only its loose cargo's: the ULDs are counted by type (uldsOf)
		out.Compared, out.ShortGrossWeight = ComparedWeight, gramsQ(max(planned-booked, 0))
	default:
		out.Compared, out.ShortGrossWeight, out.ShortPieces = ComparedPiecesAndWeight, gramsQ(max(planned-booked, 0)), max(out.PlannedPieces-out.BookedPieces, 0)
	}
	out.ULDs = uldsOf(cr)
	return out
}

// uldsOf counts an air consolidation's ULDs by type (V2.124; 验收标准_阶段5 五 "工作台按块数比订的和打的"): booked on the
// capacity lines of its bookings in force, planned (its ULD load units not removed) and built (those whose build-up is
// completed). A built ULD is always a planned one (a unit in use is not removed), so planned beyond the booking is the
// shortfall, seen before the ULDs are built, line by line: a ULD counts on its booking's line in force (its latest
// assignment's, else its plan's), and a line's spare ULDs do not cover another's (八.3b). Bookings not read count none
// booked, and then nothing is short.
func uldsOf(cr *consolRead) []WorkbenchULDCount {
	by := map[string]*WorkbenchULDCount{}
	var types []string
	count := func(t string) *WorkbenchULDCount {
		if by[t] == nil {
			by[t] = &WorkbenchULDCount{Type: t}
			types = append(types, t)
		}
		return by[t]
	}
	// per booking, line and type (八.3b; the review of V2.124, L5): a line's spare ULDs do not cover another's
	type slot struct {
		booking string
		line    int
		typ     string
	}
	booked, planned := map[slot]int64{}, map[slot]int64{}
	lines := map[string][]int{}
	for _, b := range cr.bookings {
		for _, l := range b.Capacity.Lines {
			lines[b.BookingID] = append(lines[b.BookingID], l.Line)
			for _, u := range l.Capacity.ULDs {
				count(u.Type).Booked += u.Count
				booked[slot{b.BookingID, l.Line, u.Type}] += u.Count
			}
		}
	}
	for _, u := range cr.c.LoadUnits {
		if u.Kind != phyapi.LoadUnitULD || u.Status == phyapi.UnitStatusRemoved {
			continue
		}
		c := count(u.TypeCode)
		c.Planned++
		if u.ExecutionState == phyapi.ExecutionClosed {
			c.Built++
		}
		if u.ULD == nil {
			continue
		}
		// its line in force: its latest assignment's, else its plan's; the only booking's only line when it names none
		booking, line := u.ULD.BookingID, u.ULD.CapacityLine
		if n := len(u.ULD.Assignments); n > 0 {
			booking, line = u.ULD.Assignments[n-1].BookingID, u.ULD.Assignments[n-1].CapacityLine
		}
		if booking == "" && len(cr.bookings) == 1 {
			booking = cr.bookings[0].BookingID
		}
		if line == 0 && len(lines[booking]) == 1 {
			line = lines[booking][0]
		}
		if _, read := lines[booking]; read && line > 0 { // a booking not read (not in force) says nothing of a line's room
			planned[slot{booking, line, u.TypeCode}]++
		}
	}
	perLine := map[string]int64{}
	for s, n := range planned {
		perLine[s.typ] += max(n-booked[s], 0)
	}
	slices.Sort(types)
	out := make([]WorkbenchULDCount, 0, len(types))
	for _, t := range types {
		c := *by[t]
		if cr.bookingsRead {
			c.Short = max(c.Planned-c.Booked, perLine[t])
		}
		out = append(out, c)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// ListToDos answers the to-do list.
func (w *Workbench) ListToDos(ctx context.Context, q ListToDos) (ToDoList, error) {
	q.Module, q.Role = strings.ToUpper(strings.TrimSpace(q.Module)), strings.ToLower(strings.TrimSpace(q.Role))
	if q.Module != "" && !slices.Contains(toDoModules, q.Module) {
		return ToDoList{}, fmt.Errorf("%w: module is one of %v", fulapi.ErrRejected, toDoModules)
	}
	if q.Role != "" && !slices.Contains(toDoRoles, q.Role) {
		return ToDoList{}, fmt.Errorf("%w: role is one of %v", fulapi.ErrRejected, toDoRoles)
	}
	r := w.reading(ctx, q.TenantID, q.ActorID)
	consolidation := q.ConsolidationID
	if consolidation == "" && q.ShipmentID != "" && r.can("PHY") {
		m, err := w.phy.GetConsolMembership(ctx, phyapi.GetConsolMembership{TenantID: q.TenantID, ShipmentID: q.ShipmentID})
		switch {
		case errors.Is(err, phyapi.ErrNotFound): // in no consolidation
		case err != nil:
			return ToDoList{}, err
		case m.Live:
			consolidation = m.Consolidation.ConsolidationID
		}
	}
	var cr *consolRead
	if consolidation != "" && r.can("PHY") {
		var err error
		if cr, err = w.readConsolidation(r, consolidation); err != nil {
			return ToDoList{}, err
		}
	}
	items, err := w.toDos(r, q, consolidation, cr)
	if err != nil {
		return ToDoList{}, err
	}
	out := ToDoList{Items: items, Omitted: r.omitted, Unavailable: r.unavailable, Truncated: r.cut, Scope: "the tenant"}
	if consolidation != "" {
		out.Scope = "consolidation " + consolidation
	}
	return out, nil
}

// toDos gathers the to-dos; cr is the consolidation read, nil when there is none or PHY may not be read.
func (w *Workbench) toDos(r *reading, q ListToDos, consolidation string, cr *consolRead) ([]ToDo, error) {
	ctx := r.ctx
	items := []ToDo{}
	add := func(t ToDo) { items = append(items, t) }
	if r.can("PHY") {
		// a consolidation's discrepancies, its master's among them; else the shipment's; else the tenant's
		filter := phyapi.ListOpenDiscrepancies{TenantID: q.TenantID, ConsolidationID: consolidation, Limit: listLimit}
		if consolidation == "" {
			filter.ShipmentID = q.ShipmentID
		}
		open, err := w.phy.ListOpenDiscrepancies(ctx, filter)
		if err != nil {
			return nil, err
		}
		r.limit("PHY discrepancies", len(open), listLimit)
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
		// a consolidation whose reconciliation was reopened waits for the next one (V2.133, 验收标准_阶段5之后_重开对账 R5)
		reopened, err := w.phy.ListReopenedReconciliations(ctx, phyapi.ListReopenedReconciliations{TenantID: q.TenantID,
			ConsolidationID: consolidation, ShipmentID: filter.ShipmentID, Limit: listLimit})
		if err != nil {
			return nil, err
		}
		r.limit("PHY reopened reconciliations", len(reopened), listLimit)
		// a change of condition waits for another person's review, or for a claim decision; neither blocks (V2.138; the
		// owner's seventeenth decision D, twentieth decision 1, 2)
		settle := phyapi.ListConditionChangesToSettle{TenantID: q.TenantID, ConsolidationID: consolidation, Limit: listLimit}
		if consolidation == "" {
			settle.ShipmentID = q.ShipmentID
		}
		changes, err := w.phy.ListConditionChangesToSettle(ctx, settle)
		if err != nil {
			return nil, err
		}
		r.limit("PHY changes of condition", len(changes), listLimit)
		// a line loaded before V2.139 on a lot holding packs in two or more combinations states none: the lot takes no
		// transfer until it is stated, by combination when it holds packs of two or more (V2.139, V2.140; the owner's
		// twentieth decision 3, twenty-first decision 1); not blocking
		unstated, err := w.phy.ListUnstatedLoadLines(ctx, phyapi.ListUnstatedLoadLines{TenantID: q.TenantID, ConsolidationID: consolidation,
			ShipmentID: settle.ShipmentID, Limit: listLimit})
		if err != nil {
			return nil, err
		}
		r.limit("PHY lines with no combination", len(unstated), listLimit)
		for _, l := range unstated {
			add(ToDo{Module: "PHY", Kind: "LOAD_CONDITION_MISSING", Role: RoleOps, ConsolidationID: l.ConsolidationID, ShipmentID: l.ShipmentID,
				Subject: fmt.Sprintf("%s/%d", l.ExecutionID, l.LineNo), Why: fmt.Sprintf("%d live packs of lot %s loaded before V2.139 state no combination; "+
					"the lot holds packs in %v and takes no transfer until the line states how many of its packs are in each", l.LivePacks, l.LotID,
					l.Conditions),
				Where: fmt.Sprintf("POST /v1/load-executions/%s/lines/%d/condition", l.ExecutionID, l.LineNo)})
		}
		// a correction of what a load line holds waits for another person's review (V2.140; the owner's twenty-first
		// decision, 2); not blocking
		corrections, err := w.phy.ListLineCorrectionsToReview(ctx, phyapi.ListLineCorrectionsToReview{TenantID: q.TenantID, ConsolidationID: consolidation,
			ShipmentID: settle.ShipmentID, Limit: listLimit})
		if err != nil {
			return nil, err
		}
		r.limit("PHY corrections of load lines", len(corrections), listLimit)
		for _, k := range corrections {
			add(ToDo{Module: "PHY", Kind: "LOAD_CONDITION_CORRECTION", Role: RoleOps, ConsolidationID: k.ConsolidationID, ShipmentID: k.ShipmentID,
				Subject: fmt.Sprintf("%s/%d", k.ExecutionID, k.CorrectionNo), Since: k.RecordedAt,
				Why: fmt.Sprintf("%s corrects line %d of lot %s: %d packs recorded %s are %s (%s); another person confirms or rejects it", k.RecordedBy,
					k.LineNo, k.LotID, k.Packs, k.From, k.To, k.Reason),
				Where: fmt.Sprintf("POST /v1/load-executions/%s/corrections/%d/review", k.ExecutionID, k.CorrectionNo)})
		}
		for _, c := range changes {
			t := ToDo{Module: "PHY", ConsolidationID: consolidation, ShipmentID: c.ShipmentID, Subject: fmt.Sprintf("%s/%d", c.LotID, c.ChangeNo),
				Since: c.RecordedAt, Role: RoleOps}
			if c.Awaiting == phyapi.AwaitingConditionReview {
				t.Kind = "CONDITION_REVIEW" // the operators' list: another person than the warehouse that usually records it
				t.Why = fmt.Sprintf("%d packs %s recorded as %s by %s, found at %s: another person confirms or rejects it", c.Packs, c.From, c.To,
					c.RecordedBy, c.FoundAt)
				t.Where = fmt.Sprintf("POST /v1/cargo-lots/%s/condition-changes/%d/review", c.LotID, c.ChangeNo)
			} else {
				t.Kind = "CONDITION_CLAIM"
				t.Why = fmt.Sprintf("%d packs %s found %s at %s (%s): decide whether to claim", c.Packs, c.From, c.To, c.FoundAt, c.RecordedBy)
				t.Where = fmt.Sprintf("POST /v1/cargo-lots/%s/condition-changes/%d/claim", c.LotID, c.ChangeNo)
			}
			add(t)
		}
		for _, c := range reopened {
			add(ToDo{Module: "PHY", Kind: "RECONCILIATION_REOPENED", Role: RoleOps, ConsolidationID: c.ConsolidationID, Subject: c.ConsolidationID,
				Since: c.ReopenedAt, Blocking: true, Why: "its reconciliation was reopened (" + c.ReopenedBy + "): " + c.Reason,
				Where: fmt.Sprintf("POST /v1/consolidations/%s/reconcile", c.ConsolidationID)})
		}
	}
	if r.can("FUL") {
		for _, state := range []string{fulapi.OperationStopped, fulapi.OperationRunning} {
			// a shipment's operations are found by the shipment: one that moved it names another consolidation
			filter := fulapi.ListExecutionOperations{TenantID: q.TenantID, State: state, ShipmentID: q.ShipmentID, Limit: operationsLimit}
			if q.ShipmentID == "" {
				filter.ConsolidationID = consolidation
			}
			ops, err := w.ful.ListExecutionOperations(ctx, filter)
			if err != nil {
				return nil, err
			}
			r.limit("FUL operations "+state, len(ops), operationsLimit)
			for _, o := range ops {
				if q.ConsolidationID != "" && q.ShipmentID != "" && o.ConsolidationID != q.ConsolidationID && o.ToConsolidationID != q.ConsolidationID {
					continue // the shipment's operation on another consolidation, when both are asked
				}
				t := ToDo{Module: "FUL", Kind: "ONE_STEP_" + o.State, Role: RoleOps, ConsolidationID: o.ConsolidationID, Subject: o.OperationID, Since: o.RequestedAt,
					Blocking: true, Shipments: o.Shipments, Where: "POST /v1/operations/" + o.OperationID + "/resume by " + o.RequestedBy + ", or /abandon"}
				if o.Request == "" { // recorded before V2.189: it keeps no request to go on from
					t.Where = "POST /v1/operations/" + o.OperationID + "/abandon, or the same request sent again by " + o.RequestedBy
				}
				if slices.Contains(o.Shipments, q.ShipmentID) {
					t.ShipmentID = q.ShipmentID
				} else if len(o.Shipments) > 0 {
					t.ShipmentID = o.Shipments[0]
				}
				t.Why = fmt.Sprintf("%s asked by %s is not finished", o.Kind, o.RequestedBy)
				if o.NextStep > 0 && o.NextStep <= len(o.Steps) {
					s := o.Steps[o.NextStep-1]
					t.Why = fmt.Sprintf("%s asked by %s stopped at step %d (%s %s)", o.Kind, o.RequestedBy, s.No, s.Module, s.Command)
					if s.Refusal != "" {
						t.Why += ": " + s.Refusal
					} else if s.State == fulapi.StepIssued {
						t.Why += ": its outcome is not recorded"
					}
				}
				if o.State == fulapi.OperationRunning {
					t.Why += "; unless it is being sent now, send it again or abandon it"
				}
				add(t)
			}
		}
		dates, err := w.ful.ListDateChangesAwaitingCustomer(ctx, fulapi.ListDateChangesAwaitingCustomer{TenantID: q.TenantID, ConsolidationID: consolidation})
		if err != nil {
			return nil, err
		}
		r.limit("FUL dates awaiting the customer", len(dates), listLimit)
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
			return nil, err
		}
		r.limit("FUL pieces awaiting a flight", len(pieces), listLimit)
		for _, p := range pieces {
			add(ToDo{Module: "FUL", Kind: "PIECES_AWAITING_FLIGHT", Role: RoleOps, ConsolidationID: p.ConsolidationID, ShipmentID: p.ShipmentID, Subject: p.ShipmentID,
				Why: fmt.Sprintf("%d of %d pieces offloaded and not departed since", p.Pieces, p.PlannedPacks), Where: "GET /v1/shipments/" + p.ShipmentID + "/execution"})
		}
	}
	// a shipment in no consolidation has no booking
	if (q.ShipmentID == "" || consolidation != "") && r.can("BOOK") {
		mine := func(consumer string) bool { return consolidation == "" || consumer == consolidation }
		now := w.now().UTC()
		awaiting, err := w.book.ListBookingsAwaitingCarrier(ctx, bookapi.ListBookingsAwaitingCarrier{TenantID: q.TenantID, SentBefore: now, Limit: listLimit})
		if err != nil {
			r.failed("BOOK", err)
		}
		r.limit("BOOK bookings awaiting the carrier", len(awaiting), listLimit)
		for _, b := range awaiting {
			if mine(b.ConsumerID) {
				add(ToDo{Module: "BOOK", Kind: "AWAITING_CARRIER", Role: RoleOps, ConsolidationID: b.ConsumerID, Subject: b.BookingID, Since: b.PendingSince,
					Why: "the booking (" + b.Status + ") waits for the carrier's answer", Where: "GET /v1/bookings/" + b.BookingID,
					key: unansweredKey(b.BookingID, b.PendingSince)})
			}
		}
		due, err := w.book.ListCutOffsDue(ctx, bookapi.ListCutOffsDue{TenantID: q.TenantID, From: now, Until: now.Add(48 * time.Hour), Limit: listLimit})
		if err != nil {
			r.failed("BOOK", err)
		}
		r.limit("BOOK cut-offs due", len(due), listLimit)
		for _, d := range due {
			if mine(d.ConsumerID) {
				t := ToDo{Module: "BOOK", Kind: "CUT_OFF_DUE", Role: RoleOps, ConsolidationID: d.ConsumerID, Subject: d.BookingID,
					Why: fmt.Sprintf("the %s cut-off of line %d is due at %s", d.CutOff.Kind, d.Line, d.CutOff.At.UTC().Format(time.RFC3339)), Where: "GET /v1/bookings/" + d.BookingID}
				if d.Leg == 1 {
					t.key = cutOffKey(d.BookingID, d.CutOff.Kind, d.Line, d.CutOff.At)
				}
				add(t)
			}
		}
	}
	if cr != nil {
		if err := w.consolidationToDos(r, q, cr, add); err != nil {
			return nil, err
		}
	}
	if w.cus != nil && r.can("CUS") {
		// the shipments waiting for a customs case (V2.148): the consolidation's houses, the shipment, or the tenant's
		var scope []string
		switch {
		case cr != nil:
			scope = []string{}
			for _, m := range cr.c.Members {
				scope = append(scope, m.ShipmentID)
			}
		case q.ShipmentID != "":
			scope = []string{q.ShipmentID}
		}
		if cr != nil || consolidation == "" {
			w.customsToDos(r, q, scope, add)
			w.receiptToDos(r, q, scope, add)
			w.manifestToDos(r, q, scope, add)
			w.releaseToDos(r, q, scope, add)
			w.screeningToDos(r, q, scope, add)
		}
	}
	if cr == nil && consolidation == "" && q.ShipmentID == "" {
		w.subscriptionToDos(r, q, add)      // V2.158; 六之二 5: tenant-wide, to the roles that can act
		w.dispatchToDos(r, q, w.now(), add) // V2.159; 七 3
		w.postingToDos(r, q, add)           // V2.163; 十一 3
		w.fapiaoToDos(r, q, add)            // V2.165; 十三之二 2
		w.inboundToDos(r, q, add)           // V2.170; 五之二 5
		w.privacyToDos(r, q, add)           // V2.172; 阶段10 二 1, 2
	}
	if w.evt != nil && r.can("EVT") {
		var houses []string
		if cr != nil {
			for _, m := range cr.c.Members {
				houses = append(houses, m.ShipmentID)
			}
		}
		var err error
		if items, err = w.withCases(r, q, consolidation, houses, items); err != nil {
			return nil, err
		}
	}
	items = slices.DeleteFunc(items, func(t ToDo) bool {
		return (q.Module != "" && t.Module != q.Module) || (q.Role != "" && t.Role != q.Role) ||
			(q.ShipmentID != "" && (t.ShipmentID != "" || len(t.Shipments) > 0) && t.ShipmentID != q.ShipmentID && !slices.Contains(t.Shipments, q.ShipmentID))
	})
	slices.SortStableFunc(items, func(a, b ToDo) int {
		if a.Blocking != b.Blocking {
			if a.Blocking {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Module+"\x00"+a.ShipmentID+"\x00"+a.Subject, b.Module+"\x00"+b.ShipmentID+"\x00"+b.Subject)
	})
	return items, nil
}

// withCases adds EVT's open exception cases of the consolidation, else of the shipment, else of the tenant, and leaves
// out the to-dos an open case stands for: PHY's OFFLOADED discrepancy of an offload case, FUL's pieces awaiting a
// flight of its houses, and FUL's dates awaiting a customer of the houses of a capacity change.
func (w *Workbench) withCases(r *reading, q ListToDos, consolidation string, houses []string, items []ToDo) ([]ToDo, error) {
	filter := evtapi.ListExceptionCases{TenantID: q.TenantID, ConsolidationID: consolidation, Houses: houses, Limit: listLimit}
	if consolidation == "" {
		filter.ShipmentID = q.ShipmentID
	}
	cases, err := w.evt.ListExceptionCases(r.ctx, filter)
	if err != nil {
		r.failed("EVT", err)
		return items, nil
	}
	r.limit("EVT exception cases", len(cases), listLimit)
	discrepancies, standsFor := map[string]bool{}, map[string]bool{}
	offloaded, changed := map[string]bool{}, map[string]bool{}
	for _, c := range cases {
		// a case leaves out what it stands for only where it is listed itself: not in a list of another module or role
		shown := (q.Module == "" || q.Module == "EVT") && (q.Role == "" || q.Role == c.Role)
		t := ToDo{Module: "EVT", Kind: c.Kind, Severity: c.Severity, Status: c.Status, Assignee: c.Assignee, Role: c.Role, ConsolidationID: c.ConsolidationID,
			Shipments: c.Shipments, Subject: c.CaseID, Why: c.Why, Where: c.Where, Since: c.Since, Blocking: c.Severity == evtapi.SeverityHigh,
			DueAt: c.DueAt, DuePassed: c.DuePassed || c.DueAt != nil && !w.now().Before(*c.DueAt)} // due now, or marked so by a refresh
		if c.SubjectKind == evtapi.SubjectShipment {
			t.ShipmentID, t.Shipments = c.SubjectID, nil
		}
		items = append(items, t)
		if !shown {
			continue
		}
		for _, h := range c.Shipments {
			switch c.Kind {
			case evtapi.CaseOffload:
				offloaded[h] = true
			case evtapi.CaseCapacityChange:
				changed[h] = true
			}
		}
		if c.Kind == evtapi.CaseDeadline || c.Kind == evtapi.CaseBookingUnanswered {
			standsFor[c.Key] = true // BOOK's cut-off due, BOOK's booking awaiting the carrier
		}
		if rest, ok := strings.CutPrefix(c.Key, "PHY:"); ok && c.Kind == evtapi.CaseOffload {
			if i := strings.LastIndex(rest, ":"); i > 0 {
				discrepancies[rest[:i]+"/"+rest[i+1:]] = true
			}
		}
	}
	return slices.DeleteFunc(items, func(t ToDo) bool {
		switch {
		case t.key != "" && standsFor[t.key]:
			return true
		case t.Module == "PHY" && t.Kind == phyapi.LoadOffloaded:
			return discrepancies[t.Subject]
		case t.Module == "FUL" && t.Kind == "PIECES_AWAITING_FLIGHT":
			return offloaded[t.ShipmentID]
		case t.Module == "FUL" && t.Kind == "DATE_CHANGE_AWAITING_CUSTOMER":
			return changed[t.ShipmentID]
		}
		return false
	}), nil
}

// consolidationToDos are the items of one consolidation: SEA's and DOC's of each movement, FIN's of its pool, and the
// capacity short of the houses' plan.
func (w *Workbench) consolidationToDos(r *reading, q ListToDos, cr *consolRead, add func(ToDo)) error {
	consolidation := cr.c.ConsolidationID
	for _, m := range cr.movements {
		if m.Mode == "SEA" {
			items, err := w.sea.GetPendingItems(r.ctx, seaapi.GetPendingItems{TenantID: q.TenantID, MovementID: m.MovementID})
			if err != nil {
				r.failed("SEA", err)
			}
			for _, i := range items {
				role := RoleOps
				if slices.Contains([]string{seaapi.PendingContainerNoSeal, seaapi.PendingHouseNotStuffed, seaapi.PendingHousePacks, seaapi.PendingSealNotOnContainer}, i.Kind) {
					role = RoleWarehouse
				}
				t := ToDo{Module: "SEA", Kind: i.Kind, Role: role, ConsolidationID: consolidation, Subject: m.MovementID + "/" + i.SubjectID, Why: i.Message,
					Blocking: i.Blocking, Where: "GET /v1/ocean-movements/" + m.MovementID + "/pending"}
				if i.Scope == seaapi.PendingScopeHouse {
					t.ShipmentID = i.SubjectID
				}
				add(t)
			}
		}
		if r.can("DOC") {
			items, err := w.doc.GetPendingItemsOfMovement(r.ctx, docapi.GetPendingItemsOfMovement{TenantID: q.TenantID, MovementID: m.MovementID})
			if err != nil {
				r.failed("DOC", err)
			}
			for _, i := range items {
				t := ToDo{Module: "DOC", Kind: i.Kind, Role: RoleDocs, ConsolidationID: consolidation, ShipmentID: i.ShipmentID, Subject: i.DocumentID, Why: i.Message,
					Blocking: i.Blocking, Where: "GET /v1/documents/" + i.DocumentID + "/pending"}
				if i.DocumentID == "" {
					t.Subject, t.Where = m.MovementID, "GET /v1/movements/"+m.MovementID+"/pending-documents"
				}
				add(t)
			}
		}
	}
	for _, i := range cr.poolItems {
		t := ToDo{Module: "FIN", Kind: i.Kind, Role: RoleFinance, ConsolidationID: consolidation, ShipmentID: i.ShipmentID, Why: i.Message, Blocking: true,
			Subject: fmt.Sprintf("%s/%d", consolidation, i.LineNo)}
		if cr.pool != nil {
			t.Subject, t.Where = fmt.Sprintf("%s/%d", cr.pool.PoolID, i.LineNo), "GET /v1/fin/pools/"+cr.pool.PoolID+"/pending"
		}
		if i.Actor == "OPERATIONS" { // a container in rework: sealed again, or its stuffing given up, in PHY
			t.Role, t.Subject, t.Where = RoleOps, fmt.Sprintf("%s/unit %d", consolidation, i.UnitNo), "PHY: the container's load execution in rework (/v1/load-executions/{execution_id}/rework)"
		}
		add(t)
	}
	if c := capacityOf(cr); c.ShortGrossWeight.Amount > 0 || c.ShortPieces > 0 {
		why := fmt.Sprintf("booked %s, the houses plan %s", kgText(c.BookedGrossWeight), kgText(c.PlannedGrossWeight))
		if c.Compared == ComparedPiecesAndWeight {
			why = fmt.Sprintf("booked %s and %d pieces, the houses plan %s and %d pieces", kgText(c.BookedGrossWeight), c.BookedPieces, kgText(c.PlannedGrossWeight), c.PlannedPieces)
		}
		var houses []string
		for _, m := range cr.c.Members {
			houses = append(houses, m.ShipmentID)
		}
		add(ToDo{Module: "BOOK", Kind: "CAPACITY_SHORT", Role: RoleOps, ConsolidationID: consolidation, Subject: consolidation, Shipments: houses, Blocking: true,
			Why: why + ": book more, or move a house to another consolidation", Where: "POST /v1/operations/change-consolidation"})
	}
	for _, u := range uldsOf(cr) {
		if u.Short > 0 {
			add(ToDo{Module: "BOOK", Kind: "ULDS_SHORT", Role: RoleOps, ConsolidationID: consolidation, Subject: consolidation + "/" + u.Type, Blocking: true,
				Why: fmt.Sprintf("booked %d %s, planned %d (%d built), %d beyond what their lines confirm: assign them to a line with room, book more "+
					"ULDs of the type, or build fewer", u.Booked, u.Type, u.Planned, u.Built, u.Short),
				Where: "BOOK: the booking's capacity (its ULDs); PHY: the consolidation's load units (/load-units/{unit_no}/assign)"})
		}
	}
	return nil
}

// grams is a weight in grams (rounded up), and whether its unit is one the workbench converts; no weight is zero.
func grams(q kernel.Quantity) (int64, bool) {
	if q.Amount == 0 {
		return 0, true
	}
	factor, ok := map[kernel.UnitCode]float64{"GRM": 1, "KGM": 1000, "TNE": 1_000_000, "LBR": 453.59237}[q.Unit]
	return int64(math.Ceil(float64(q.Amount) * factor)), ok
}

func gramsQ(n int64) kernel.Quantity { return kernel.Quantity{Unit: "GRM", Amount: n} }

func kgText(q kernel.Quantity) string { return fmt.Sprintf("%.3f kg", float64(q.Amount)/1000) }
