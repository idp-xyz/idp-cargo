package bootstrap

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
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
)

// The exception cases' triggers (stage 6, V2.144; 验收标准_阶段6_跟踪与里程碑.md 六 V2.144 and 九, the owner's
// twenty-eighth decision): what the platform finds in the contexts' facts that something went wrong, put into EVT's
// words, one trigger per occurrence, with whether it still waits for something; EVT opens, raises and resolves the
// cases (ReconcileCases). Nothing is written in another context. The refresh is run for a consolidation (its houses
// included) or a shipment in none, by a person now, by the worker on events and on schedule from V2.145.
//
//   - OFFLOAD (甩货或短装, HIGH): PHY's loading discrepancy OFFLOADED of an execution (the carrier carried fewer pieces
//     than tendered): of the house it names, else of every house on the execution. It waits until PHY's discrepancy has
//     its resolution, or the pieces left on the execution of each of those houses have all departed (PHY's count of
//     the house on the execution), whichever comes first (九 3). SEA's carrier report ROLLED of a container: of the houses
//     in it (or the house whose bill it names); it waits until the container is reported on board or departed after,
//     or was moved to another movement.
//   - CAPACITY_CHANGE (改期或改配, MEDIUM; HIGH when a house's link to the booking departs outside the window its
//     customer agreed): a capacity version of a booking allocated to the consolidation that the carrier changed
//     (schedule change, rollover, reduction, split; not a change the forwarder asked for): of the consolidation's houses
//     FUL links to the booking. It waits until each of them follows it (its current link is to the booking at that
//     version or a later one, or to another booking) and none awaits its customer's answer.
//   - EVIDENCE_CONFLICT (LOW): a milestone the view of the consolidation, or of a house in it, marks as disagreeing; the
//     occurrence is the evidence listed (another disagreement is another case). It waits until the view no longer
//     marks it so.
//
// A load's discrepancy of LOAD_CONFLICT (more pieces reported than tendered) is no case: it stays PHY's to-do.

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

// RefreshConsolidation finds a consolidation's triggers and has EVT reconcile its cases.
func (x *ExceptionCases) RefreshConsolidation(ctx context.Context, q RefreshConsolidationCases) (evtapi.Reconciled, error) {
	triggers, err := x.consolidationTriggers(ctx, q.TenantID, q.ConsolidationID)
	if err != nil {
		return evtapi.Reconciled{}, err
	}
	return x.evt.ReconcileCases(ctx, evtapi.ReconcileCases{TenantID: q.TenantID, ActorID: q.ActorID, ScopeKind: evtapi.SubjectConsolidation,
		ScopeID: q.ConsolidationID, Triggers: triggers, OccurredAt: q.OccurredAt})
}

// RefreshShipment refreshes the consolidation a shipment is in, or, when it is in none, the shipment's own cases.
func (x *ExceptionCases) RefreshShipment(ctx context.Context, q RefreshShipmentCases) (evtapi.Reconciled, error) {
	m, found, err := x.sources.membership(ctx, q.TenantID, q.ShipmentID)
	if err != nil {
		return evtapi.Reconciled{}, err
	}
	if found && m.Live {
		return x.RefreshConsolidation(ctx, RefreshConsolidationCases{CommandID: q.CommandID, TenantID: q.TenantID, ActorID: q.ActorID,
			ConsolidationID: m.Consolidation.ConsolidationID, OccurredAt: q.OccurredAt})
	}
	triggers, err := x.viewTriggers(ctx, q.TenantID, evtapi.SubjectShipment, q.ShipmentID, "")
	if err != nil {
		return evtapi.Reconciled{}, err
	}
	return x.evt.ReconcileCases(ctx, evtapi.ReconcileCases{TenantID: q.TenantID, ActorID: q.ActorID, ScopeKind: evtapi.SubjectShipment,
		ScopeID: q.ShipmentID, Triggers: triggers, OccurredAt: q.OccurredAt})
}

func (x *ExceptionCases) consolidationTriggers(ctx context.Context, tenant, id string) ([]evtapi.Trigger, error) {
	c, err := x.sources.consolidation(ctx, tenant, id)
	if err != nil {
		return nil, err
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
		return nil, err
	}
	out = append(out, rollTriggers(id, c.movements)...)
	executions := map[string]fulapi.ShipmentExecution{}
	for _, h := range c.members {
		e, err := x.ful.GetShipmentExecution(ctx, fulapi.GetShipmentExecution{TenantID: tenant, ShipmentID: h})
		if errors.Is(err, fulapi.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		executions[h] = e
	}
	out = append(out, capacityTriggers(id, c.bookings, executions)...)
	conflicts, err := x.viewTriggers(ctx, tenant, evtapi.SubjectConsolidation, id, id)
	if err != nil {
		return nil, err
	}
	out = append(out, conflicts...)
	for _, h := range c.members {
		conflicts, err := x.viewTriggers(ctx, tenant, evtapi.SubjectShipment, h, id)
		if err != nil {
			return nil, err
		}
		out = append(out, conflicts...)
	}
	return out, nil
}

const caseRole = RoleOps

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
			houses := []string{d.ShipmentID}
			if d.ShipmentID == "" {
				houses = nil
				for _, l := range x.Lines {
					if l.LivePacks > 0 && !slices.Contains(houses, l.ShipmentID) {
						houses = append(houses, l.ShipmentID)
					}
				}
				slices.Sort(houses)
			}
			t := evtapi.Trigger{Key: fmt.Sprintf("PHY:%s:%d", x.ExecutionID, d.DiscrepancyNo), Kind: evtapi.CaseOffload, Severity: evtapi.SeverityHigh,
				Role: caseRole, SubjectKind: evtapi.SubjectConsolidation, SubjectID: consolidation, ConsolidationID: consolidation, Shipments: houses,
				Since: d.RaisedAt, Where: fmt.Sprintf("POST /v1/load-executions/%s/discrepancies/%d/resolve", x.ExecutionID, d.DiscrepancyNo),
				Why: fmt.Sprintf("the carrier carried %d of the %d pieces tendered in %s", d.Observed, d.Expected, x.ExecutionID)}
			if d.ShipmentID != "" {
				t.Why = fmt.Sprintf("the carrier offloaded %d pieces of %s from %s", d.Observed, d.ShipmentID, x.ExecutionID)
			}
			switch {
			case d.Resolution != "":
				t.Resolution = strings.TrimSpace("PHY resolved the discrepancy: " + d.Resolution + " " + d.Reason)
			default:
				departed := true
				for _, h := range houses {
					e, err := houseEvidence(h)
					if err != nil {
						return nil, err
					}
					i := slices.IndexFunc(e.Tenders, func(t phyapi.TenderEvidence) bool { return t.ExecutionID == x.ExecutionID })
					if i >= 0 && e.Tenders[i].Departed < livePacks(e.Tenders[i].Lines) {
						departed = false
					}
				}
				t.Active = !departed
				if departed {
					t.Resolution = "the pieces left on the load departed"
				}
			}
			out = append(out, t)
		}
	}
	return out, nil
}

// rollTriggers are the carrier's reports that it rolled a container.
func rollTriggers(consolidation string, movements []seaapi.OceanMovement) []evtapi.Trigger {
	var out []evtapi.Trigger
	for _, m := range movements {
		for _, f := range m.CarrierFacts {
			if f.Kind != seaapi.CarrierRolled {
				continue
			}
			var houses []string
			for _, mv := range movements {
				for _, h := range mv.Houses {
					in := slices.ContainsFunc(h.Containers, func(c seaapi.HouseContainer) bool {
						return f.ContainerNumber != "" && strings.EqualFold(c.ContainerNumber, f.ContainerNumber)
					})
					if (in || (f.BillNumber != "" && strings.EqualFold(h.HBL, f.BillNumber))) && !slices.Contains(houses, h.ShipmentID) {
						houses = append(houses, h.ShipmentID)
					}
				}
			}
			slices.Sort(houses)
			t := evtapi.Trigger{Key: fmt.Sprintf("SEA:%s:%d", m.MovementID, f.FactNo), Kind: evtapi.CaseOffload, Severity: evtapi.SeverityHigh, Role: caseRole,
				SubjectKind: evtapi.SubjectConsolidation, SubjectID: consolidation, ConsolidationID: consolidation, Shipments: houses, Since: f.OccurredAt,
				Why:   strings.TrimSpace(fmt.Sprintf("the carrier rolled %s from %s %s", cmp.Or(f.ContainerNumber, f.BillNumber), f.Vessel, f.Voyage)),
				Where: "GET /v1/ocean-movements/" + m.MovementID, Active: true}
			for _, mv := range movements {
				for _, later := range mv.CarrierFacts {
					if (later.Kind == seaapi.CarrierLoaded || later.Kind == seaapi.CarrierDeparted) && later.OccurredAt.After(f.OccurredAt) &&
						f.ContainerNumber != "" && strings.EqualFold(later.ContainerNumber, f.ContainerNumber) {
						t.Active, t.Resolution = false, fmt.Sprintf("the container was reported %s on %s %s", strings.ToLower(later.Kind), later.Vessel, later.Voyage)
					}
				}
				for _, v := range mv.Containers {
					if f.ContainerNumber == "" || !strings.EqualFold(v.ContainerNumber, f.ContainerNumber) {
						continue
					}
					for _, e := range v.Events {
						if e.Kind == seaapi.EventLoaded && e.HappenedAt.After(f.OccurredAt) {
							t.Active, t.Resolution = false, "the terminal reported the container on board"
						}
					}
					for _, r := range v.Rolls {
						if !r.At.Before(f.OccurredAt) && t.Active {
							t.Active, t.Resolution = false, "the container was moved to movement "+r.ToMovementID
						}
					}
				}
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
				if !follows || e.AwaitingCustomer {
					waiting = true
				}
				if e.AwaitingCustomer || (current.BookingID == b.BookingID && current.OutsideWindow) {
					outside = true
				}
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

// viewTriggers are the milestones of a subject's view that sources disagree on. A subject with no template has none.
func (x *ExceptionCases) viewTriggers(ctx context.Context, tenant, kind, id, consolidation string) ([]evtapi.Trigger, error) {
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
	return conflictTriggers(view, consolidation, where), nil
}

// conflictTriggers are a view's milestones marked as disagreeing: the occurrence is the evidence that stood then.
func conflictTriggers(view evtapi.MilestoneView, consolidation, where string) []evtapi.Trigger {
	var out []evtapi.Trigger
	for _, m := range view.Milestones {
		if !m.Conflict {
			continue
		}
		var said []string
		var since time.Time
		for _, e := range m.Evidence {
			if e.Classifier != evtapi.Actual {
				continue
			}
			said = append(said, strings.Join([]string{e.Origin, e.Source, e.Reference, e.EvidenceID, e.Part, e.Transport, e.EventAt.UTC().Format(time.RFC3339Nano),
				fmt.Sprint(e.Pieces, "/", e.TotalPieces)}, "|"))
			if e.RecordedAt.After(since) {
				since = e.RecordedAt
			}
		}
		slices.Sort(said)
		sum := sha256.Sum256([]byte(strings.Join(said, "\n")))
		t := evtapi.Trigger{Key: fmt.Sprintf("EVT:%s:%s:%s:%s", view.SubjectKind, view.SubjectID, m.Code, hex.EncodeToString(sum[:6])),
			Kind: evtapi.CaseEvidenceConflict, Severity: evtapi.SeverityLow, Role: caseRole, SubjectKind: view.SubjectKind, SubjectID: view.SubjectID,
			ConsolidationID: consolidation, Since: since, Where: where, Active: true,
			Why: fmt.Sprintf("sources disagree on %s of %s %s", m.Code, strings.ToLower(view.SubjectKind), view.SubjectID)}
		if view.SubjectKind == evtapi.SubjectShipment {
			t.Shipments = []string{view.SubjectID}
		}
		out = append(out, t)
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
