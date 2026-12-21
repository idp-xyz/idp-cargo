package bootstrap

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"go.idp.xyz/idp-bento-go/eventing"
	airapi "go.idp.xyz/idp-cargo/internal/contexts/air/api"
	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	seaapi "go.idp.xyz/idp-cargo/internal/contexts/sea/api"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
)

// The worker's refresh of the exception cases (V2.146; 验收标准_阶段6_跟踪与里程碑.md 六 V2.145 2, the design's 三 3):
//   - an event a module published refreshes, at the worker's clock, the consolidations and shipments its payload names
//     (casesOf); an event refreshed already is not refreshed again (EVT's record, evt/000004); a failure is answered, and
//     the relay delivers the event again later;
//   - on the schedule (Sweep), every subject an event named is refreshed at the worker's clock until it is done: every
//     timeline step of its view achieved or not applicable and no case of it open. A later event watches it again.
// The worker acts as WorkerActor, with "evt:RefreshCases" and "evt:Read" in the event's tenant.

// WorkerActor is who the worker's refreshes are recorded as.
const WorkerActor = "cargo-worker"

// CaseWorker refreshes the exception cases for the worker.
type CaseWorker struct {
	cases  *ExceptionCases
	evt    caseWorkerEVT
	now    func() time.Time
	logger *slog.Logger
}

type caseWorkerEVT interface {
	evtapi.CaseWatch
	GetConsolidationMilestones(context.Context, evtapi.GetConsolidationMilestones) (evtapi.MilestoneView, error)
	GetShipmentMilestones(context.Context, evtapi.GetShipmentMilestones) (evtapi.MilestoneView, error)
	ListExceptionCases(context.Context, evtapi.ListExceptionCases) ([]evtapi.ExceptionCase, error)
}

// CaseWorker assembles the worker's refresh from the platform's contexts.
func (p *Platform) CaseWorker(logger *slog.Logger) (*CaseWorker, error) {
	c, err := p.contexts(margins{})
	if err != nil {
		return nil, err
	}
	return &CaseWorker{cases: c.cases, evt: c.evt, now: time.Now, logger: cmp.Or(logger, slog.Default())}, nil
}

// as is the worker's principal in a tenant.
func (w *CaseWorker) as(ctx context.Context, tenant string) context.Context {
	return identity.WithPrincipal(ctx, identity.Principal{TenantID: tenant, ActorID: WorkerActor,
		Permissions: []string{"evt:" + evtapi.ActionRefreshCases, "evt:Read"}})
}

// payload holds the ids an event's payload may name.
type payload struct {
	SubjectID           string `json:"subject_id"`
	SubjectKind         string `json:"subject_kind"`
	ConsolidationID     string `json:"consolidation_id"`
	FromConsolidationID string `json:"from_consolidation_id"`
	ShipmentID          string `json:"shipment_id"`
	ConsumerID          string `json:"consumer_id"`
}

// casesOf answers the subjects an event refreshes: the consolidations its payload names (and the one a house moved
// from); else the shipment; FUL's subject is its shipment, BOOK's consumer its consolidation, EVT's evidence its
// subject. The contexts whose facts no trigger reads (COM, ORG, RATE, FIN) and EVT's own case events refresh nothing.
func casesOf(e eventing.Envelope) []evtapi.WatchedSubject {
	var p payload
	if json.Unmarshal(e.Payload, &p) != nil {
		return nil
	}
	consolidation := func(ids ...string) (out []evtapi.WatchedSubject) {
		for _, id := range ids {
			if id = strings.TrimSpace(id); id != "" && !slices.ContainsFunc(out, func(s evtapi.WatchedSubject) bool { return s.ID == id }) {
				out = append(out, evtapi.WatchedSubject{Kind: evtapi.SubjectConsolidation, ID: id})
			}
		}
		return out
	}
	shipment := func(id string) []evtapi.WatchedSubject {
		if id = strings.TrimSpace(id); id == "" {
			return nil
		}
		return []evtapi.WatchedSubject{{Kind: evtapi.SubjectShipment, ID: id}}
	}
	switch e.Source {
	case phyapi.Source, seaapi.Source, airapi.Source, docapi.Source:
		if out := consolidation(p.ConsolidationID, p.FromConsolidationID); len(out) > 0 {
			return out
		}
		return shipment(p.ShipmentID)
	case fulapi.Source:
		if out := consolidation(p.ConsolidationID); len(out) > 0 {
			return out
		}
		return shipment(cmp.Or(p.ShipmentID, p.SubjectID))
	case bookapi.Source:
		return consolidation(p.ConsumerID)
	case evtapi.Source:
		if strings.HasPrefix(string(e.Type), "ExceptionCase") { // its own: no loop
			return nil
		}
		switch p.SubjectKind {
		case evtapi.SubjectConsolidation:
			return consolidation(p.SubjectID)
		case evtapi.SubjectShipment:
			return shipment(p.SubjectID)
		}
	}
	return nil
}

// refresh refreshes one subject at a time in a tenant.
func (w *CaseWorker) refresh(ctx context.Context, tenant string, s evtapi.WatchedSubject, at time.Time) (evtapi.Reconciled, error) {
	ctx = w.as(ctx, tenant)
	if s.Kind == evtapi.SubjectConsolidation {
		return w.cases.RefreshConsolidation(ctx, RefreshConsolidationCases{TenantID: tenant, ActorID: WorkerActor, ConsolidationID: s.ID, OccurredAt: at})
	}
	return w.cases.RefreshShipment(ctx, RefreshShipmentCases{TenantID: tenant, ActorID: WorkerActor, ShipmentID: s.ID, OccurredAt: at})
}

// gone reports an error of a subject that no longer is (a consolidation or a shipment unknown): nothing to refresh.
func gone(err error) bool { return errors.Is(err, evtapi.ErrNotFound) }

// Publish refreshes the subjects of an event once (eventing.Publisher): the relay calls it for each event delivered.
func (w *CaseWorker) Publish(ctx context.Context, e eventing.Envelope) error {
	subjects := casesOf(e)
	if len(subjects) == 0 || e.Scope == "" {
		return nil
	}
	done, err := w.evt.EventRefreshed(ctx, evtapi.EventRefreshed{TenantID: e.Scope, EventID: string(e.ID)})
	if err != nil || done {
		return err
	}
	at := w.now().UTC().Truncate(time.Microsecond)
	for _, s := range subjects {
		if _, err := w.refresh(ctx, e.Scope, s, at); err != nil && !gone(err) {
			return fmt.Errorf("refresh of %s %s for event %s: %w", strings.ToLower(s.Kind), s.ID, e.ID, err)
		}
	}
	return w.evt.NoteEventRefreshed(ctx, evtapi.NoteEventRefreshed{TenantID: e.Scope, EventID: string(e.ID), Source: e.Source,
		EventType: string(e.Type), Subjects: subjects, At: at})
}

// Sweep refreshes at the worker's clock every subject it watches, in every tenant it checks, and records the subjects
// done. A subject's failure is logged and the others refreshed; the first failure is answered.
func (w *CaseWorker) Sweep(ctx context.Context) error {
	tenants, err := w.evt.ListCheckTenants(ctx)
	if err != nil {
		return err
	}
	var failed error
	for _, tenant := range tenants {
		subjects, err := w.evt.ListWatchedSubjects(ctx, evtapi.ListWatchedSubjects{TenantID: tenant})
		if err != nil {
			failed = cmp.Or(failed, err)
			continue
		}
		for _, s := range subjects {
			if err := ctx.Err(); err != nil {
				return err
			}
			at := w.now().UTC().Truncate(time.Microsecond)
			_, err := w.refresh(ctx, tenant, s, at)
			if err == nil || gone(err) {
				var finished bool
				if finished, err = w.done(w.as(ctx, tenant), tenant, s, err != nil); err == nil && finished {
					err = w.evt.NoteSubjectDone(ctx, evtapi.NoteSubjectDone{TenantID: tenant, Subject: s, At: at})
				}
			}
			if err != nil {
				w.logger.Error("exception cases: a watched subject's refresh failed", "tenant", tenant, "kind", s.Kind, "id", s.ID, "error", err)
				failed = cmp.Or(failed, err)
			}
		}
	}
	return failed
}

// done reports whether a subject needs no more checking: it is gone, or every timeline step of its view is achieved or
// not applicable and no case of it is open.
func (w *CaseWorker) done(ctx context.Context, tenant string, s evtapi.WatchedSubject, isGone bool) (bool, error) {
	if isGone {
		return true, nil
	}
	var view evtapi.MilestoneView
	var err error
	filter := evtapi.ListExceptionCases{TenantID: tenant, Limit: 1}
	if s.Kind == evtapi.SubjectConsolidation {
		view, err = w.evt.GetConsolidationMilestones(ctx, evtapi.GetConsolidationMilestones{TenantID: tenant, ConsolidationID: s.ID})
		filter.ConsolidationID = s.ID
	} else {
		view, err = w.evt.GetShipmentMilestones(ctx, evtapi.GetShipmentMilestones{TenantID: tenant, ShipmentID: s.ID})
		filter.ShipmentID = s.ID
	}
	if errors.Is(err, evtapi.ErrRejected) { // no template for its mode: nothing is checked of it
		return true, nil
	}
	if err != nil {
		return false, err
	}
	for _, m := range view.Milestones {
		if m.Group == evtapi.GroupTimeline && m.Status != evtapi.StatusAchieved && m.Status != evtapi.StatusNotApplicable {
			return false, nil
		}
	}
	open, err := w.evt.ListExceptionCases(ctx, filter)
	return err == nil && len(open) == 0, err
}
