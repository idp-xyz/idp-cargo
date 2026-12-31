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
	"unicode/utf8"

	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
	cusapi "go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	seaapi "go.idp.xyz/idp-cargo/internal/contexts/sea/api"
	"go.idp.xyz/idp-cargo/internal/foundation/httpapi"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
	"go.idp.xyz/idp-cargo/internal/kernel"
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
//         or the master bill) is reported on board (by a report not released, V2.202) or departed after, or the container was
//         moved to another movement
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
		GetEvtSettings(context.Context, evtapi.GetEvtSettings) (evtapi.EvtSettings, error) // V2.145
	}
	// ExceptionCasesBOOK lists a consolidation's bookings waiting for the carrier (V2.145)
	ExceptionCasesBOOK interface {
		ListBookingsAwaitingCarrier(context.Context, bookapi.ListBookingsAwaitingCarrier) ([]bookapi.BookingSummary, error)
	}
)

// ExceptionCases finds the triggers of a scope and has EVT reconcile its cases.
type ExceptionCases struct {
	sources *EVTSources
	ful     ExceptionCasesFUL
	evt     ExceptionCasesEVT
	book    ExceptionCasesBOOK
	now     func() time.Time // the time checks' "now": a refresh dated before it by more than the skew checks no time
}

// NewExceptionCases assembles the exception cases' refresh.
func NewExceptionCases(sources *EVTSources, ful ExceptionCasesFUL, evt ExceptionCasesEVT, book ExceptionCasesBOOK) (*ExceptionCases, error) {
	if sources == nil || ful == nil || evt == nil || book == nil {
		return nil, errors.New("bootstrap: the exception cases need EVT's sources, FUL, EVT and BOOK")
	}
	return &ExceptionCases{sources: sources, ful: ful, evt: evt, book: book, now: time.Now}, nil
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
	cfg, kinds, err := x.timeChecks(ctx, q.TenantID, q.ActorID, q.OccurredAt)
	if err != nil {
		return evtapi.Reconciled{}, err
	}
	triggers, houses, views, err := x.consolidationTriggers(ctx, q.TenantID, q.ConsolidationID, cfg, q.OccurredAt)
	noCutOffs := errors.Is(err, errNoCutOffs)
	if noCutOffs { // the cut-offs' cases are left as they are; the house's failure is answered below
		if kinds == nil {
			kinds = allKinds
		}
		kinds, err = without(kinds, evtapi.CaseDeadline), nil
	}
	if err != nil {
		return evtapi.Reconciled{}, err
	}
	// a disagreement of a load is the consolidation's: a house's copy of the load's facts names the same event
	consolidations := map[string]bool{}
	for _, t := range triggers {
		if t.Kind == evtapi.CaseEvidenceConflict {
			consolidations[t.Code+"\x00"+t.Event] = true
		}
	}
	out, err := x.evt.ReconcileCases(ctx, evtapi.ReconcileCases{TenantID: q.TenantID, ActorID: q.ActorID, ScopeKind: evtapi.SubjectConsolidation,
		ScopeID: q.ConsolidationID, Triggers: triggers, OccurredAt: q.OccurredAt, Kinds: kinds})
	if err != nil {
		return evtapi.Reconciled{}, err
	}
	// every house is refreshed, also when one of them fails; the first failure is answered after the others
	var failed error
	for _, h := range houses {
		// a house cancelled while still a member is not refreshed: its own cases were closed when it was found cancelled
		// (V2.146) and would open again
		if st, err := x.standing(ctx, q.TenantID, evtapi.WatchedSubject{Kind: evtapi.SubjectShipment, ID: h}); err == nil && st.cancelled {
			continue
		}
		r, err := x.refreshHouse(ctx, q.TenantID, q.ActorID, h, q.OccurredAt, consolidations, cfg, kinds, views[h])
		if err != nil {
			failed = cmp.Or(failed, fmt.Errorf("house %s: %w", h, err))
			continue
		}
		out.Opened, out.Raised, out.Resolved = append(out.Opened, r.Opened...), append(out.Raised, r.Raised...), append(out.Resolved, r.Resolved...)
		out.Due = append(out.Due, r.Due...)
	}
	if failed != nil {
		return evtapi.Reconciled{}, failed
	}
	out.NoTimeChecks, out.NoCutOffs = !slices.Contains(kinds, evtapi.CaseOverdue) && kinds != nil, noCutOffs
	return out, nil
}

// refreshHouse reconciles a shipment's own cases (its conflicts, its own entries overdue) in its scope, leaving out the
// events its consolidation's own view names. A shipment whose view cannot be made (no template for its mode) is not
// reconciled: nothing is known of its disagreements.
func (x *ExceptionCases) refreshHouse(ctx context.Context, tenant, actor, shipment string, at time.Time, consolidations map[string]bool,
	cfg evtSettings, kinds []string, read *houseView) (evtapi.Reconciled, error) {
	if read == nil {
		view, where, ok, err := x.view(ctx, tenant, evtapi.SubjectShipment, shipment)
		if err != nil {
			return evtapi.Reconciled{}, err
		}
		if !ok { // no timeline template (ROAD, RAIL): its cost disputes still (V2.164, 十二之二 3)
			return x.disputesOnly(ctx, tenant, actor, evtapi.WatchedSubject{Kind: evtapi.SubjectShipment, ID: shipment}, nil, at) // what it did (N2)
		}
		read = &houseView{view, where}
	}
	view, where := read.view, read.where
	triggers := slices.DeleteFunc(conflictTriggers(view, where), func(t evtapi.Trigger) bool { return consolidations[t.Code+"\x00"+t.Event] })
	triggers = append(triggers, overdueTriggers(view, where, nil, cfg, at)...)
	customs, err := x.sources.customsOf(ctx, tenant, shipment) // V2.151: the house's customs cases
	if err != nil {
		return evtapi.Reconciled{}, err
	}
	triggers = append(triggers, customs.triggers()...)
	disputes, err := x.sources.disputeTriggers(ctx, tenant, evtapi.SubjectShipment, shipment, nil) // V2.164: its jobs' cost disputes
	if err != nil {
		return evtapi.Reconciled{}, err
	}
	triggers = append(triggers, disputes...)
	manifests, err := x.sources.manifestsOf(ctx, tenant, shipment) // V2.153: the house's house manifest cases
	if err != nil {
		return evtapi.Reconciled{}, err
	}
	checks := cfg
	if kinds != nil && !slices.Contains(kinds, evtapi.CaseManifestDeadline) {
		checks = nil
	}
	more, err := manifests.triggers(checks, at, func(m cusapi.HouseManifest) (cusapi.ManifestTimeLimit, error) {
		return manifestLimit(ctx, x.sources.phy, x.sources.book, tenant, shipment, manifestMode(m), cfg, 0)
	})
	if err != nil {
		return evtapi.Reconciled{}, err
	}
	triggers = append(triggers, more...)
	return x.evt.ReconcileCases(ctx, evtapi.ReconcileCases{TenantID: tenant, ActorID: actor, ScopeKind: evtapi.SubjectShipment, ScopeID: shipment,
		Triggers: triggers, OccurredAt: at, Kinds: kinds})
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
	if _, _, _, err := x.sources.shipment(ctx, q.TenantID, q.ShipmentID); err != nil {
		return evtapi.Reconciled{}, err
	}
	cfg, kinds, err := x.timeChecks(ctx, q.TenantID, q.ActorID, q.OccurredAt)
	if err != nil {
		return evtapi.Reconciled{}, err
	}
	out, err := x.refreshHouse(ctx, q.TenantID, q.ActorID, q.ShipmentID, q.OccurredAt, nil, cfg, kinds, nil)
	out.NoTimeChecks = err == nil && kinds != nil
	return out, err
}

func (x *ExceptionCases) consolidationTriggers(ctx context.Context, tenant, id string, cfg evtSettings, at time.Time) ([]evtapi.Trigger, []string,
	map[string]*houseView, error) {
	c, err := x.sources.consolidation(ctx, tenant, id)
	if err != nil {
		return nil, nil, nil, err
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
		return nil, nil, nil, err
	}
	executions := map[string]fulapi.ShipmentExecution{}
	linked := map[string]link{} // each house's booking and line, by its current link
	for _, h := range c.members {
		e, err := x.ful.GetShipmentExecution(ctx, fulapi.GetShipmentExecution{TenantID: tenant, ShipmentID: h})
		if errors.Is(err, fulapi.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, nil, nil, err
		}
		executions[h] = e
		if e.CurrentLink > 0 && e.CurrentLink <= len(e.Links) && e.Links[e.CurrentLink-1].BookingID != "" {
			linked[h] = link{e.Links[e.CurrentLink-1].BookingID, e.Links[e.CurrentLink-1].Line}
		}
	}
	out = append(out, rollTriggers(id, c.movements, executions)...)
	out = append(out, capacityTriggers(id, c.bookings, executions)...)
	// the houses' views: their own conflicts and steps (refreshHouse) and the cut-offs of their bookings
	// (a house whose view fails is refreshed after the others and answers its failure; without it no cut-off is judged)
	houses, views := map[string]*houseView{}, map[string]evtapi.MilestoneView{}
	var viewFailed error
	for _, h := range c.members {
		v, where, ok, err := x.view(ctx, tenant, evtapi.SubjectShipment, h)
		if err != nil {
			viewFailed = cmp.Or(viewFailed, err)
			continue
		}
		if ok {
			houses[h], views[h] = &houseView{v, where}, v
		}
	}
	view, where, ok, err := x.view(ctx, tenant, evtapi.SubjectConsolidation, id)
	if err != nil {
		return nil, nil, nil, err
	}
	if ok {
		out = append(out, conflictTriggers(view, where)...)
		out = append(out, overdueTriggers(view, where, c.members, cfg, at)...)
		if viewFailed == nil {
			out = append(out, deadlineTriggers(id, c.bookings, view, views, linked, c.members, cfg, at)...)
		}
	}
	if value, _ := cfg.minutes(evtapi.SettingBookingUnanswered); value == evtapi.SettingAfter {
		awaiting, err := x.book.ListBookingsAwaitingCarrier(ctx, bookapi.ListBookingsAwaitingCarrier{TenantID: tenant, SentBefore: at, Limit: 200,
			ConsumerID: id})
		if err != nil {
			return nil, nil, nil, err
		}
		out = append(out, unansweredTriggers(id, awaiting, c.members, cfg, at)...)
	}
	disputes, err := x.sources.disputeTriggers(ctx, tenant, evtapi.SubjectConsolidation, id, c.members) // V2.164: its pools' cost disputes
	if err != nil {
		return nil, nil, nil, err
	}
	out = append(out, disputes...)
	if viewFailed != nil {
		return out, c.members, houses, errNoCutOffs
	}
	return out, c.members, houses, nil
}

// errNoCutOffs says a consolidation's triggers were found without its cut-offs: a house's view failed.
var errNoCutOffs = errors.New("bootstrap: a house's view failed: the cut-offs are not judged")

// standing is how a watched subject stands for the worker (V2.146): the scope its refresh is (a house in a consolidation
// is its consolidation's refresh), and whether it no longer is or was cancelled, each read of the subject itself.
type standing struct {
	scope     evtapi.WatchedSubject
	gone      bool
	cancelled bool
}

func (x *ExceptionCases) standing(ctx context.Context, tenant string, s evtapi.WatchedSubject) (standing, error) {
	out := standing{scope: s}
	if s.Kind == evtapi.SubjectConsolidation {
		c, err := x.sources.phy.GetConsolidation(ctx, phyapi.GetConsolidation{TenantID: tenant, ConsolidationID: s.ID})
		switch {
		case errors.Is(err, phyapi.ErrNotFound):
			out.gone = true
			return out, nil
		case err != nil:
			return out, err
		}
		out.cancelled = c.State == phyapi.StateCancelled
		return out, nil
	}
	plan, err := x.sources.ful.GetShipmentPlanSnapshotV2(ctx, fulapi.GetShipmentPlanSnapshot{TenantID: tenant, ShipmentID: s.ID})
	switch {
	case errors.Is(err, fulapi.ErrNotFound):
		out.gone = true
		return out, nil
	case err != nil:
		return out, err
	}
	out.cancelled = plan.Status == fulapi.StatusCancelled
	m, found, err := x.sources.membership(ctx, tenant, s.ID)
	if err != nil {
		return out, err
	}
	if found && m.Live {
		out.scope = evtapi.WatchedSubject{Kind: evtapi.SubjectConsolidation, ID: m.Consolidation.ConsolidationID}
	}
	return out, nil
}

// CloseCancelled resolves the open cases of a cancelled consolidation or shipment (V2.146): the subject being cancelled,
// nothing of it is waited for.
func (x *ExceptionCases) CloseCancelled(ctx context.Context, tenant, actor string, s evtapi.WatchedSubject, at time.Time) error {
	if err := authorizeRefresh(ctx, tenant, actor); err != nil {
		return err
	}
	_, err := x.evt.ReconcileCases(ctx, evtapi.ReconcileCases{TenantID: tenant, ActorID: actor, ScopeKind: s.Kind, ScopeID: s.ID, OccurredAt: at,
		CloseReason: "the " + strings.ToLower(s.Kind) + " was cancelled", Kinds: without(allKinds, evtapi.CaseCostDispute)})
	if err != nil {
		return err
	}
	_, err = x.disputesOnly(ctx, tenant, actor, s, nil, at) // V2.164, 十二之二 2: FIN alone ends a dispute
	return err
}

// houseView is a house's milestones read once in a refresh, and where they are read.
type houseView struct {
	view  evtapi.MilestoneView
	where string
}

// allKinds are every kind of case; without leaves one out.
var allKinds = []string{evtapi.CaseOffload, evtapi.CaseCapacityChange, evtapi.CaseEvidenceConflict, evtapi.CaseDeadline, evtapi.CaseOverdue,
	evtapi.CaseBookingUnanswered, evtapi.CaseCustomsHold, evtapi.CaseDeclarationRejected, evtapi.CaseManifestReturned, evtapi.CaseManifestDeadline,
	evtapi.CaseCostDispute}

func without(kinds []string, kind string) []string {
	return slices.DeleteFunc(slices.Clone(kinds), func(k string) bool { return k == kind })
}

// timeChecks answers the settings a refresh checks the time with, and the kinds of case it judges: all, when it is
// dated now (within the record window's skew); when it looks back further, none of the time checks (十二), whose cases
// it leaves as they are.
func (x *ExceptionCases) timeChecks(ctx context.Context, tenant, actor string, at time.Time) (evtSettings, []string, error) {
	if at.Before(x.now().Add(-kernel.DefaultRecordWindow.Skew)) {
		return evtSettings{}, []string{evtapi.CaseOffload, evtapi.CaseCapacityChange, evtapi.CaseEvidenceConflict, evtapi.CaseCustomsHold,
			evtapi.CaseDeclarationRejected, evtapi.CaseManifestReturned, evtapi.CaseCostDispute}, nil
	}
	cfg, err := x.settingsAt(ctx, tenant, actor, at)
	return cfg, nil, err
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
			// the pieces on the load when the offload happened, as the carrier reports it: an offload recorded after the
			// pieces were taken back is of the pieces on the load then
			// (a time stated by the schedule or the day may lie before the load was closed: not before its close)
			happened := d.RaisedAt
			for _, e := range x.CarrierEvidence {
				if e.EvidenceNo == d.EvidenceNo && !e.Evidence.OccurredAt.IsZero() && e.Evidence.OccurredAt.Before(happened) {
					happened = e.Evidence.OccurredAt
				}
			}
			if !x.ClosedAt.IsZero() && happened.Before(x.ClosedAt) && !x.ClosedAt.After(d.RaisedAt) {
				happened = x.ClosedAt
			}
			on := onLoadWhenRaised(x, happened)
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
			// what it is of: its container (the houses in it), a house's bill, or the master bill (every house of the
			// movement); what reports it later: the container, the bill it names, the bills of houses wholly in the container
			var houses, containers, bills []string
			for _, mv := range movements {
				for _, h := range mv.Houses {
					in := slices.ContainsFunc(h.Containers, func(c seaapi.HouseContainer) bool { return same(c.ContainerNumber, f.ContainerNumber) })
					if mv.MovementID == m.MovementID && master(f.BillNumber) || in || same(h.HBL, f.BillNumber) {
						if !slices.Contains(houses, h.ShipmentID) {
							houses = append(houses, h.ShipmentID)
						}
						whole := len(h.Containers) > 0 && !slices.ContainsFunc(h.Containers, func(c seaapi.HouseContainer) bool { return !same(c.ContainerNumber, f.ContainerNumber) })
						if in && whole {
							bills = append(bills, h.HBL)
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
			from := alphanumeric(transportOf("", f.Vessel, f.Voyage))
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
					if (later.Kind == seaapi.CarrierLoaded && !later.Released || later.Kind == seaapi.CarrierDeparted) && later.OccurredAt.After(f.OccurredAt) &&
						named(later.ContainerNumber, later.BillNumber) && (from == "" || alphanumeric(transportOf("", later.Vessel, later.Voyage)) != from) {
						t.Active, t.Resolution = false, fmt.Sprintf("reported %s on %s %s", strings.ToLower(strings.ReplaceAll(later.Kind, "_", " ")), later.Vessel, later.Voyage)
					}
				}
				for _, v := range mv.Containers {
					if !named(v.ContainerNumber, "") {
						continue
					}
					for _, e := range v.Events {
						if e.Kind == seaapi.EventLoaded && e.HappenedAt.After(f.OccurredAt) && mv.MovementID != m.MovementID {
							t.Active, t.Resolution = false, "the terminal reported the container on board for movement "+mv.MovementID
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
				// an answer awaited on a link to this booking, or on a link made since this change (the house moved because
				// of it), is this change's; one on a link to another booking made before it is that booking's
				w, o := awaits(e, b.BookingID)
				if current.BookingID != b.BookingID && !current.LinkedAt.Before(cmp.Or(v.ConfirmedAt, v.RecordedAt)) {
					w, o = awaits(e, "")
				}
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

// view reads a subject's milestones and where they are read; ok is false when its mode has no template (it has no
// disagreements and nothing overdue).
func (x *ExceptionCases) view(ctx context.Context, tenant, kind, id string) (evtapi.MilestoneView, string, bool, error) {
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
		return evtapi.MilestoneView{}, "", false, nil
	}
	if err != nil {
		return evtapi.MilestoneView{}, "", false, err
	}
	return view, where, true, nil
}

// keyPart is an event's label as a trigger key holds it: a label longer than 120 characters (an operator's long text
// as a flight or voyage) is its first 80 and a digest of the whole.
func keyPart(label string) string {
	if utf8.RuneCountInString(label) <= 120 {
		return label
	}
	sum := sha256.Sum256([]byte(label))
	return string([]rune(label)[:80]) + "~" + hex.EncodeToString(sum[:8])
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
			t := evtapi.Trigger{Key: fmt.Sprintf("EVT:%s:%s:%s:%s", view.SubjectKind, view.SubjectID, m.Code, keyPart(d)), Kind: evtapi.CaseEvidenceConflict,
				Code: m.Code, Event: d,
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
