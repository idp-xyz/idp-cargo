package bootstrap

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	seaapi "go.idp.xyz/idp-cargo/internal/contexts/sea/api"
	"go.idp.xyz/idp-cargo/internal/foundation/httpapi"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
)

// The exception cases' triggers (stage 6, V2.144; 验收标准_阶段6_跟踪与里程碑.md 六 V2.144, 九 and 十, the owner's
// twenty-eighth and twenty-ninth decisions): what the platform finds in the contexts' facts that something went wrong,
// put into EVT's words, one trigger per occurrence, with whether it still waits for something; EVT opens, raises and
// resolves the cases (ReconcileCases). Nothing is written in another context. The refresh is run for a consolidation
// (its houses included) or a shipment in none, by a person now, by the worker on events and on schedule from V2.145.
//
//   - OFFLOAD (甩货或短装, HIGH): PHY's loading discrepancy OFFLOADED of an execution: of the house it names, else of
//     every house that was on the execution when it was raised. It waits until PHY's discrepancy has its resolution,
//     or each of those houses has departed, on the execution, all the pieces it had on it when the discrepancy was
//     raised, whichever comes first (九 3). Pieces taken back to be re-planned have not departed: the case waits for
//     PHY's conclusion (the re-plan accepts the offload).
//   - CAPACITY_CHANGE (改期或改配, MEDIUM; HIGH when a house's link departs outside the window its customer agreed and
//     the customer has not accepted it):
//       - a capacity version of a booking allocated to the consolidation that the carrier changed (schedule change,
//         rollover, reduction, split; not a change the forwarder asked for): of the consolidation's houses FUL links to
//         the booking. It waits until each of them follows it (its current link is to the booking at that version or a
//         later one, or to another booking) and none awaits its customer's answer on its link to this booking;
//       - SEA's carrier report ROLLED (甩柜, 十 2): of the houses in the container, of the house whose bill it names, or,
//         by the master bill, of every house of the movement. It waits until the container (or a bill of those houses,
//         or the master bill) is reported on board or departed after, or the container was moved to another movement
//         and none of those houses awaits its customer's answer.
//   - EVIDENCE_CONFLICT (LOW, 十 1): an event a view's milestone names as disagreeing with the subject's own evidence
//     part of it (the milestone, a flight or voyage, a load, a time): of that subject only (a house whose entry
//     disagrees only through its consolidation's evidence has none), wherever the house goes. It waits until the view
//     no longer names it: the sources agree.
//
// A load's discrepancy of LOAD_CONFLICT (more pieces reported than tendered) is no case: it stays PHY's to-do. An
// offload reported by two parties is two discrepancies in PHY, and two cases; a roll recorded both as SEA's report and
// as BOOK's rollover is two cases (十 2).

// The modules' queries the triggers read besides EVT's sources.
type (
	ExceptionCasesFUL interface {
		GetShipmentExecution(context.Context, fulapi.GetShipmentExecution) (fulapi.ShipmentExecution, error)
	}
	ExceptionCasesEVT interface {
		GetShipmentMilestones(context.Context, evtapi.GetShipmentMilestones) (evtapi.MilestoneView, error)
		GetConsolidationMilestones(context.Context, evtapi.GetConsolidationMilestones) (evtapi.MilestoneView, error)
		ReconcileCases(context.Context, evtapi.ReconcileCases) (evtapi.Reconciled, error)
	}
)

// ExceptionCases finds the triggers of a scope and has EVT reconcile its cases.
type ExceptionCases struct {
	sources *EVTSources
	ful     ExceptionCasesFUL
	evt     ExceptionCasesEVT
}

// NewExceptionCases assembles the exception cases' refresh.
func NewExceptionCases(sources *EVTSources, ful ExceptionCasesFUL, evt ExceptionCasesEVT) (*ExceptionCases, error) {
	if sources == nil || ful == nil || evt == nil {
		return nil, errors.New("bootstrap: the exception cases need EVT's sources, FUL and EVT")
	}
	return &ExceptionCases{sources: sources, ful: ful, evt: evt}, nil
}

// RefreshConsolidationCases and RefreshShipmentCases ask for a refresh of a scope's cases.
type (
	RefreshConsolidationCases struct {
		CommandID       string
		TenantID        string
		ActorID         string
		ConsolidationID string
		OccurredAt      time.Time
	}
	RefreshShipmentCases struct {
		CommandID  string
		TenantID   string
		ActorID    string
		ShipmentID string
		OccurredAt time.Time
	}
)

// authorize checks "evt:RefreshCases" before anything is read.
func authorizeRefresh(ctx context.Context, tenant, actor string) error {
	if err := identity.Authorize(ctx, "evt", tenant, actor, evtapi.ActionRefreshCases); err != nil {
		return fmt.Errorf("%w: %w", evtapi.ErrUnauthorized, err)
	}
	return nil
}

// RefreshConsolidation finds a consolidation's triggers and has EVT reconcile its cases: the consolidation's own, and
// each house's conflicts in the house's scope.
func (x *ExceptionCases) RefreshConsolidation(ctx context.Context, q RefreshConsolidationCases) (evtapi.Reconciled, error) {
	if err := authorizeRefresh(ctx, q.TenantID, q.ActorID); err != nil {
		return evtapi.Reconciled{}, err
	}
	return x.refreshConsolidation(ctx, q)
}

func (x *ExceptionCases) refreshConsolidation(ctx context.Context, q RefreshConsolidationCases) (evtapi.Reconciled, error) {
	triggers, houses, err := x.consolidationTriggers(ctx, q.TenantID, q.ConsolidationID)
	if err != nil {
		return evtapi.Reconciled{}, err
	}
	out, err := x.evt.ReconcileCases(ctx, evtapi.ReconcileCases{TenantID: q.TenantID, ActorID: q.ActorID, ScopeKind: evtapi.SubjectConsolidation,
		ScopeID: q.ConsolidationID, Triggers: triggers, OccurredAt: q.OccurredAt})
	if err != nil {
		return evtapi.Reconciled{}, err
	}
	for _, h := range houses {
		r, err := x.refreshHouse(ctx, q.TenantID, q.ActorID, h, q.OccurredAt)
		if err != nil {
			return evtapi.Reconciled{}, err
		}
		out.Opened, out.Raised, out.Resolved = append(out.Opened, r.Opened...), append(out.Raised, r.Raised...), append(out.Resolved, r.Resolved...)
	}
	return out, nil
}

// refreshHouse reconciles a shipment's own cases (its conflicts) in its scope.
func (x *ExceptionCases) refreshHouse(ctx context.Context, tenant, actor, shipment string, at time.Time) (evtapi.Reconciled, error) {
	triggers, err := x.viewTriggers(ctx, tenant, evtapi.SubjectShipment, shipment)
	if err != nil {
		return evtapi.Reconciled{}, err
	}
	return x.evt.ReconcileCases(ctx, evtapi.ReconcileCases{TenantID: tenant, ActorID: actor, ScopeKind: evtapi.SubjectShipment, ScopeID: shipment,
		Triggers: triggers, OccurredAt: at})
}

// RefreshShipment refreshes the consolidation a shipment is in, or, when it is in none, the shipment's own cases.
func (x *ExceptionCases) RefreshShipment(ctx context.Context, q RefreshShipmentCases) (evtapi.Reconciled, error) {
	if err := authorizeRefresh(ctx, q.TenantID, q.ActorID); err != nil {
		return evtapi.Reconciled{}, err
	}
	m, found, err := x.sources.membership(ctx, q.TenantID, q.ShipmentID)
	if err != nil {
		return evtapi.Reconciled{}, err
	}
	if found && m.Live {
		return x.refreshConsolidation(ctx, RefreshConsolidationCases{CommandID: q.CommandID, TenantID: q.TenantID, ActorID: q.ActorID,
			ConsolidationID: m.Consolidation.ConsolidationID, OccurredAt: q.OccurredAt})
	}
	if _, _, err := x.sources.shipment(ctx, q.TenantID, q.ShipmentID); err != nil {
		return evtapi.Reconciled{}, err
	}
	return x.refreshHouse(ctx, q.TenantID, q.ActorID, q.ShipmentID, q.OccurredAt)
}

func (x *ExceptionCases) consolidationTriggers(ctx context.Context, tenant, id string) ([]evtapi.Trigger, []string, error) {
	c, err := x.sources.consolidation(ctx, tenant, id)
	if err != nil {
		return nil, nil, err
	}
	evidence := map[string]phyapi.PhysicalLoadEvidence{}
	houseEvidence := func(h string) (phyapi.PhysicalLoadEvidence, error) {
		if e, ok := evidence[h]; ok {
			return e, nil
		}
		e, err := x.sources.phy.GetPhysicalLoadEvidence(ctx, phyapi.GetPhysicalLoadEvidence{TenantID: tenant, ShipmentID: h})
		evidence[h] = e
		return e, err
	}
	out, err := offloadTriggers(id, c.executions, houseEvidence)
	if err != nil {
		return nil, nil, err
	}
	executions := map[string]fulapi.ShipmentExecution{}
	for _, h := range c.members {
		e, err := x.ful.GetShipmentExecution(ctx, fulapi.GetShipmentExecution{TenantID: tenant, ShipmentID: h})
		if errors.Is(err, fulapi.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		executions[h] = e
	}
	out = append(out, rollTriggers(id, c.movements, executions)...)
	out = append(out, capacityTriggers(id, c.bookings, executions)...)
	conflicts, err := x.viewTriggers(ctx, tenant, evtapi.SubjectConsolidation, id)
	if err != nil {
		return nil, nil, err
	}
	return append(out, conflicts...), c.members, nil
}

const caseRole = RoleOps

// onLoadWhenRaised are the pieces each house had on an execution when a discrepancy was raised: its lines loaded by then,
// less what was taken off them by then.
func onLoadWhenRaised(x phyapi.LoadExecution, raised time.Time) map[string]int64 {
	out := map[string]int64{}
	house := map[int]string{}
	for _, l := range x.Lines {
		house[l.LineNo] = l.ShipmentID
		if !l.LoadedAt.After(raised) {
			out[l.ShipmentID] += l.Packs
		}
	}
	for _, r := range x.Reversals {
		if r.ReversedAt.Before(raised) {
			out[house[r.LineNo]] -= r.Packs
		}
	}
	for h, n := range out {
		if n <= 0 {
			delete(out, h)
		}
	}
	return out
}

// offloadTriggers are the OFFLOADED discrepancies of a consolidation's load executions.
func offloadTriggers(consolidation string, executions []phyapi.LoadExecution, houseEvidence func(string) (phyapi.PhysicalLoadEvidence, error)) ([]evtapi.Trigger, error) {
	var out []evtapi.Trigger
	for _, x := range executions {
		if x.State == phyapi.ExecutionCancelled {
			continue
		}
		for _, d := range x.Discrepancies {
			if d.Kind != phyapi.LoadOffloaded {
				continue
			}
			on := onLoadWhenRaised(x, d.RaisedAt)
			houses := slices.Sorted(maps.Keys(on))
			if d.ShipmentID != "" {
				houses = []string{d.ShipmentID}
			}
			t := evtapi.Trigger{Key: fmt.Sprintf("PHY:%s:%d", x.ExecutionID, d.DiscrepancyNo), Kind: evtapi.CaseOffload, Severity: evtapi.SeverityHigh,
				Role: caseRole, SubjectKind: evtapi.SubjectConsolidation, SubjectID: consolidation, ConsolidationID: consolidation, Shipments: houses,
				Since: d.RaisedAt, Where: fmt.Sprintf("POST /v1/load-executions/%s/discrepancies/%d/resolve", x.ExecutionID, d.DiscrepancyNo),
				Why: fmt.Sprintf("the carrier offloaded %d of the %d pieces tendered in %s", d.Observed, d.Expected, x.ExecutionID)}
			if d.ShipmentID != "" {
				t.Why = fmt.Sprintf("the carrier offloaded %d of %s's %d pieces in %s", d.Observed, d.ShipmentID, d.Expected, x.ExecutionID)
			}
			if d.Resolution != "" {
				t.Resolution = strings.TrimSpace("PHY resolved the discrepancy: " + d.Resolution + " " + d.Reason)
				out = append(out, t)
				continue
			}
			departed := true
			for _, h := range houses {
				e, err := houseEvidence(h)
				if err != nil {
					return nil, err
				}
				i := slices.IndexFunc(e.Tenders, func(t phyapi.TenderEvidence) bool { return t.ExecutionID == x.ExecutionID })
				if i < 0 || e.Tenders[i].Departed < on[h] {
					departed = false
				}
			}
			t.Active = !departed
			if departed {
				t.Resolution = "the pieces on the load when it was raised all departed"
			}
			out = append(out, t)
		}
	}
	return out, nil
}

// awaits reports whether a house awaits its customer's answer on its current link, and whether that link departs
// outside its customer's window unaccepted; of its current link to the booking when one is named.
func awaits(e fulapi.ShipmentExecution, booking string) (waiting, outside bool) {
	if e.CurrentLink <= 0 || e.CurrentLink > len(e.Links) {
		return false, false
	}
	c := e.Links[e.CurrentLink-1]
	if booking != "" && c.BookingID != booking {
		return false, false
	}
	accepted := false
	for _, a := range c.Answers {
		if a.Counts {
			accepted = a.Answer == fulapi.AnswerAccepted
		}
	}
	return e.AwaitingCustomer, e.AwaitingCustomer || (c.OutsideWindow && !accepted)
}

// rollTriggers are the carrier's reports that it rolled a container, or the cargo of a bill (十 2: 改期或改配).
func rollTriggers(consolidation string, movements []seaapi.OceanMovement, executions map[string]fulapi.ShipmentExecution) []evtapi.Trigger {
	var out []evtapi.Trigger
	same := func(a, b string) bool { return a != "" && strings.EqualFold(a, b) }
	for _, m := range movements {
		master := func(bill string) bool {
			return slices.ContainsFunc(m.MasterBills, func(b seaapi.MasterBill) bool { return same(b.Number, bill) })
		}
		for _, f := range m.CarrierFacts {
			if f.Kind != seaapi.CarrierRolled {
				continue
			}
			// what it is of: its container, a house's bill, or the master bill (every house of the movement)
			var houses, containers, bills []string
			for _, mv := range movements {
				for _, h := range mv.Houses {
					in := slices.ContainsFunc(h.Containers, func(c seaapi.HouseContainer) bool { return same(c.ContainerNumber, f.ContainerNumber) })
					if mv.MovementID == m.MovementID && master(f.BillNumber) || in || same(h.HBL, f.BillNumber) {
						if !slices.Contains(houses, h.ShipmentID) {
							houses = append(houses, h.ShipmentID)
						}
						bills = append(bills, h.HBL)
						for _, c := range h.Containers {
							containers = append(containers, c.ContainerNumber)
						}
					}
				}
			}
			if f.ContainerNumber != "" {
				containers = append(containers, f.ContainerNumber)
			}
			if f.BillNumber != "" {
				bills = append(bills, f.BillNumber)
			}
			slices.Sort(houses)
			named := func(container, bill string) bool {
				return slices.ContainsFunc(containers, func(c string) bool { return same(c, container) }) ||
					slices.ContainsFunc(bills, func(b string) bool { return same(b, bill) })
			}
			t := evtapi.Trigger{Key: fmt.Sprintf("SEA:%s:%d", m.MovementID, f.FactNo), Kind: evtapi.CaseCapacityChange, Severity: evtapi.SeverityMedium,
				Role: caseRole, SubjectKind: evtapi.SubjectConsolidation, SubjectID: consolidation, ConsolidationID: consolidation, Shipments: houses,
				Since: f.OccurredAt, Where: "GET /v1/ocean-movements/" + m.MovementID, Active: true,
				Why: strings.TrimSpace(fmt.Sprintf("the carrier rolled %s from %s %s", cmp.Or(f.ContainerNumber, f.BillNumber), f.Vessel, f.Voyage))}
			waiting := false
			for _, h := range houses {
				w, outside := awaits(executions[h], "")
				waiting = waiting || w
				if outside {
					t.Severity = evtapi.SeverityHigh
				}
			}
			moved := ""
			for _, mv := range movements {
				for _, later := range mv.CarrierFacts {
					if (later.Kind == seaapi.CarrierLoaded || later.Kind == seaapi.CarrierDeparted) && later.OccurredAt.After(f.OccurredAt) &&
						named(later.ContainerNumber, later.BillNumber) {
						t.Active, t.Resolution = false, fmt.Sprintf("reported %s on %s %s", strings.ToLower(strings.ReplaceAll(later.Kind, "_", " ")), later.Vessel, later.Voyage)
					}
				}
				for _, v := range mv.Containers {
					if !named(v.ContainerNumber, "") {
						continue
					}
					for _, e := range v.Events {
						if e.Kind == seaapi.EventLoaded && e.HappenedAt.After(f.OccurredAt) {
							t.Active, t.Resolution = false, "the terminal reported the container on board"
						}
					}
					for _, r := range v.Rolls {
						if !r.At.Before(f.OccurredAt) {
							moved = r.ToMovementID
						}
					}
				}
			}
			if t.Active && moved != "" && !waiting {
				t.Active, t.Resolution = false, "the container was moved to movement "+moved+" and no customer's answer is awaited"
			}
			out = append(out, t)
		}
	}
	return out
}

// changedBy are the reasons of a capacity version the carrier changed.
var changedBy = []string{bookapi.CapacityScheduleChange, bookapi.CapacityRollover, bookapi.CapacityCarrierReduced, bookapi.CapacitySplit}

// capacityTriggers are the capacity versions the carrier changed of a consolidation's bookings.
func capacityTriggers(consolidation string, bookings []bookapi.CarrierBooking, executions map[string]fulapi.ShipmentExecution) []evtapi.Trigger {
	var out []evtapi.Trigger
	for _, b := range bookings {
		for _, v := range b.CapacityHistory {
			if v.Version < 2 || !slices.Contains(changedBy, v.Reason) {
				continue
			}
			var houses []string
			waiting, outside := false, false
			for _, h := range slices.Sorted(maps.Keys(executions)) {
				e := executions[h]
				if !slices.ContainsFunc(e.Links, func(l fulapi.CapacityLink) bool { return l.BookingID == b.BookingID }) {
					continue
				}
				houses = append(houses, h)
				var current fulapi.CapacityLink
				if e.CurrentLink > 0 && e.CurrentLink <= len(e.Links) {
					current = e.Links[e.CurrentLink-1]
				}
				follows := current.BookingID != "" && (current.BookingID != b.BookingID || current.CapacityVersion >= v.Version)
				w, o := awaits(e, b.BookingID) // an answer awaited on another booking is that booking's
				if !follows || w {
					waiting = true
				}
				outside = outside || o
			}
			t := evtapi.Trigger{Key: fmt.Sprintf("BOOK:%s:%d", b.BookingID, v.Version), Kind: evtapi.CaseCapacityChange, Severity: evtapi.SeverityMedium,
				Role: caseRole, SubjectKind: evtapi.SubjectConsolidation, SubjectID: consolidation, ConsolidationID: consolidation, Shipments: houses,
				Since: cmp.Or(v.ConfirmedAt, v.RecordedAt), Where: "GET /v1/consolidations/" + consolidation + "/workbench",
				Why:    fmt.Sprintf("the carrier's %s of booking %s (capacity version %d)", strings.ToLower(strings.ReplaceAll(v.Reason, "_", " ")), b.BookingID, v.Version),
				Active: waiting}
			if outside {
				t.Severity = evtapi.SeverityHigh
				t.Why += ": a house departs outside the window its customer agreed"
			}
			if !waiting {
				t.Resolution = fmt.Sprintf("the houses follow capacity version %d or another booking, and no customer's answer is awaited", v.Version)
				if len(houses) == 0 {
					t.Resolution = "no house of the consolidation is linked to the booking"
				}
			}
			out = append(out, t)
		}
	}
	return out
}

// viewTriggers are the events a subject's view names as disagreeing with its own evidence. A subject with no
// template has none.
func (x *ExceptionCases) viewTriggers(ctx context.Context, tenant, kind, id string) ([]evtapi.Trigger, error) {
	var view evtapi.MilestoneView
	var err error
	where := "GET /v1/shipments/" + id + "/milestones"
	if kind == evtapi.SubjectConsolidation {
		view, err = x.evt.GetConsolidationMilestones(ctx, evtapi.GetConsolidationMilestones{TenantID: tenant, ConsolidationID: id})
		where = "GET /v1/consolidations/" + id + "/milestones"
	} else {
		view, err = x.evt.GetShipmentMilestones(ctx, evtapi.GetShipmentMilestones{TenantID: tenant, ShipmentID: id})
	}
	if errors.Is(err, evtapi.ErrRejected) { // no template for its mode
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return conflictTriggers(view, where), nil
}

// conflictTriggers are a view's disagreements, one per milestone and event (十 1). A consolidation's are in its scope;
// a shipment's in the shipment's, wherever it goes.
func conflictTriggers(view evtapi.MilestoneView, where string) []evtapi.Trigger {
	var out []evtapi.Trigger
	for _, m := range view.Milestones {
		for _, d := range m.Disagreements {
			var since time.Time
			for _, e := range m.Evidence {
				if e.Classifier == evtapi.Actual && e.RecordedAt.After(since) {
					since = e.RecordedAt
				}
			}
			t := evtapi.Trigger{Key: fmt.Sprintf("EVT:%s:%s:%s:%s", view.SubjectKind, view.SubjectID, m.Code, d), Kind: evtapi.CaseEvidenceConflict,
				Severity: evtapi.SeverityLow, Role: caseRole, SubjectKind: view.SubjectKind, SubjectID: view.SubjectID, Since: since, Where: where, Active: true,
				Why: fmt.Sprintf("sources disagree on %s of %s %s: %s", m.Code, strings.ToLower(view.SubjectKind), view.SubjectID, d)}
			if view.SubjectKind == evtapi.SubjectConsolidation {
				t.ConsolidationID = view.SubjectID
			} else {
				t.Shipments = []string{view.SubjectID}
			}
			out = append(out, t)
		}
	}
	return out
}

// exceptionCaseRoutes are the refresh of a scope's exception cases (V2.144): the platform reads the contexts and EVT
// reconciles its cases; EVT authorizes it ("evt:RefreshCases"). Sent again, it does again what is left to do.
type exceptionCaseRoutes struct{ x *ExceptionCases }

func (p exceptionCaseRoutes) RegisterHTTP(r *httpapi.Routes) {
	op := func(path, calls, summary string) httpapi.Op {
		return httpapi.Op{Path: path, Context: "platform", Calls: calls, Action: "evt:" + evtapi.ActionRefreshCases, Summary: summary}
	}
	httpapi.Command(r, evtKinds, op("/v1/consolidations/{consolidation_id}/exception-cases/refresh", "RefreshConsolidationCases",
		"Open, raise and resolve the exception cases of a consolidation and its houses by what the modules hold now"),
		func(ctx context.Context, q RefreshConsolidationCases) (evtapi.Reconciled, error) {
			out, err := p.x.RefreshConsolidation(ctx, q)
			return out, asEVTKind(err)
		})
	httpapi.Command(r, evtKinds, op("/v1/shipments/{shipment_id}/exception-cases/refresh", "RefreshShipmentCases",
		"Refresh the exception cases of the consolidation a shipment is in, or of the shipment when it is in none"),
		func(ctx context.Context, q RefreshShipmentCases) (evtapi.Reconciled, error) {
			out, err := p.x.RefreshShipment(ctx, q)
			return out, asEVTKind(err)
		})
}

var evtKinds = httpapi.Errors{Unauthenticated: evtapi.ErrUnauthenticated, Unauthorized: evtapi.ErrUnauthorized, NotFound: evtapi.ErrNotFound,
	Conflict: evtapi.ErrConflict, IdempotencyConflict: evtapi.ErrIdempotencyConflict, Rejected: evtapi.ErrRejected}

// asEVTKind gives another module's error EVT's kind of the same name.
func asEVTKind(err error) error {
	if err == nil {
		return nil
	}
	for _, k := range []error{evtapi.ErrNotFound, evtapi.ErrRejected, evtapi.ErrConflict, evtapi.ErrIdempotencyConflict, evtapi.ErrUnauthorized, evtapi.ErrUnauthenticated} {
		if errors.Is(err, k) {
			return err
		}
	}
	for _, m := range []struct {
		to   error
		from []error
	}{
		{evtapi.ErrNotFound, []error{phyapi.ErrNotFound, fulapi.ErrNotFound, seaapi.ErrNotFound, bookapi.ErrNotFound}},
		{evtapi.ErrRejected, []error{phyapi.ErrRejected, fulapi.ErrRejected, seaapi.ErrRejected, bookapi.ErrRejected}},
		{evtapi.ErrUnauthorized, []error{phyapi.ErrUnauthorized, fulapi.ErrUnauthorized, seaapi.ErrUnauthorized, bookapi.ErrUnauthorized}},
	} {
		for _, k := range m.from {
			if errors.Is(err, k) {
				return fmt.Errorf("%w: %w", m.to, err)
			}
		}
	}
	return err
}
