package application

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	evt "go.idp.xyz/idp-cargo/internal/contexts/evt/internal/domain"
)

var (
	ErrUnknownCase  = errors.New("evt application: no such exception case")
	ErrCaseRevision = errors.New("evt application: the case changed since it was read; read it again")
)

// CaseStore reads and writes exception cases. A case and its events are only added: Insert fails with ErrWrittenMeanwhile
// when the case of the key is there already, Append with ErrCaseRevision when another event took the number.
type CaseStore interface {
	Get(ctx context.Context, tenant, id string) (evt.Case, bool, error)
	ByKeys(ctx context.Context, tenant string, keys []string) ([]evt.Case, error)
	OfScope(ctx context.Context, tenant, kind, id string) ([]evt.Case, error)
	List(ctx context.Context, tenant string, q api.ListExceptionCases) ([]evt.Case, error)
	Insert(ctx context.Context, c evt.Case) error
	Append(ctx context.Context, tenant, caseID string, e evt.CaseEvent) error
}

// caseCommand is what TakeCase, AssignCase, NoteCase and CancelCase have in common.
type caseCommand struct {
	Type             string
	CommandID        string
	Scope            Scope
	CaseID           string
	ExpectedRevision int64
	OccurredAt       time.Time
	Action           string
	Payload          any
}

// change runs a command that adds one event to a case: the replay check, the authorization, the case read and the
// event checked by the domain, then the event, its Outbox event and the receipt in one transaction.
func (d Deps) change(ctx context.Context, c caseCommand, event func(evt.Case, time.Time) evt.CaseEvent) (Receipt, error) {
	if d.Cases == nil {
		return Receipt{}, ErrMissingDependency
	}
	hash, stored, replayed, err := d.begin(ctx, c.Scope, c.CommandID, c.OccurredAt, struct {
		Type    string
		Payload any
	}{c.Type, c.Payload})
	if err != nil || replayed {
		return stored, err
	}
	if err = d.authorizeCase(ctx, c.Scope, c.Action, c.CaseID); err != nil {
		return Receipt{}, err
	}
	now, err := d.recorded(c.OccurredAt)
	if err != nil {
		return Receipt{}, err
	}
	return d.commit(ctx, c.Scope, c.CommandID, hash, func(txCtx context.Context) (string, []Event, error) {
		k, found, err := d.Cases.Get(txCtx, c.Scope.TenantID, c.CaseID)
		switch {
		case err != nil:
			return "", nil, err
		case !found:
			return "", nil, fmt.Errorf("%w: %s", ErrUnknownCase, c.CaseID)
		case int64(k.Revision()) != c.ExpectedRevision:
			return "", nil, fmt.Errorf("%w: case %s is at revision %d, not %d", ErrCaseRevision, k.ID, k.Revision(), c.ExpectedRevision)
		case c.Type == "CancelCase" && k.Kind == evt.CaseCostDispute: // V2.164: FIN ends it
			return "", nil, fmt.Errorf("%w: case %s is a %s", evt.ErrCasePlatformOnly, k.ID, k.Kind)
		}
		// a case's events are in the order they were recorded: a change dated before the case's last event (an automatic
		// one recorded at the server's time, a person's clock a little behind) is dated at that event
		proposed := event(k, now)
		proposed.At = maxTime(proposed.At, lastAt(k))
		e, err := k.Next(proposed)
		if err != nil {
			return "", nil, err
		}
		e.EnteredAt = now
		if err := d.Cases.Append(txCtx, c.Scope.TenantID, k.ID, e); err != nil {
			return "", nil, err
		}
		return k.ID, []Event{caseEvent(k, e)}, nil
	}, func(r *Receipt) { r.CaseID, r.Revision, r.EvidenceID = r.EvidenceID, int(c.ExpectedRevision)+1, "" })
}

// authorizeCase lets the actor change a case: by the action's permission, on every case ("evt:TakeCase"); else by the
// action's permission for the case's role ("evt:TakeCaseOfDocs": the owner's decision of 2026-12-22, the documentation
// staff handle their own cases alone). A case's role never changes; an unknown case answers as the first refusal.
func (d Deps) authorizeCase(ctx context.Context, s Scope, action, caseID string) error {
	refused := d.Auth.RequireEvidenceAction(ctx, s, action, api.SubjectCase, caseID)
	if refused == nil {
		return nil
	}
	var role string
	err := d.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		k, found, err := d.Cases.Get(txCtx, s.TenantID, caseID)
		if found {
			role = k.Role
		}
		return err
	})
	if err != nil {
		return err
	}
	if role == "" || d.Auth.RequireEvidenceAction(ctx, s, api.ActionOfRole(action, role), api.SubjectCase, caseID) != nil {
		return fmt.Errorf("%w: %v", ErrUnauthorized, refused)
	}
	return nil
}

// caseEvent is the Outbox event of a case's event.
func caseEvent(k evt.Case, e evt.CaseEvent) Event {
	kind := api.ExceptionCaseChanged
	switch e.Kind {
	case evt.EventOpened:
		kind = api.ExceptionCaseOpened
	case evt.EventResolved, evt.EventCancelled:
		kind = api.ExceptionCaseClosed
	}
	return Event{Type: kind, TenantID: k.TenantID, SubjectKind: api.SubjectCase, SubjectID: k.ID, Code: k.Kind, EventNo: e.No, At: e.At}
}

// TakeCase takes a case for the actor.
func (d Deps) TakeCase(ctx context.Context, c api.TakeCase) (Receipt, error) {
	return d.change(ctx, caseCommand{Type: "TakeCase", CommandID: c.CommandID, Scope: Scope{c.TenantID, c.ActorID}, CaseID: c.CaseID,
		ExpectedRevision: c.ExpectedRevision, OccurredAt: c.OccurredAt, Action: api.ActionTakeCase, Payload: c},
		func(evt.Case, time.Time) evt.CaseEvent {
			return evt.CaseEvent{Kind: evt.EventTaken, Actor: c.ActorID, Assignee: c.ActorID, Reason: strings.TrimSpace(c.Reason), At: stamp(c.OccurredAt)}
		})
}

// AssignCase assigns a case to another person.
func (d Deps) AssignCase(ctx context.Context, c api.AssignCase) (Receipt, error) {
	return d.change(ctx, caseCommand{Type: "AssignCase", CommandID: c.CommandID, Scope: Scope{c.TenantID, c.ActorID}, CaseID: c.CaseID,
		ExpectedRevision: c.ExpectedRevision, OccurredAt: c.OccurredAt, Action: api.ActionAssignCase, Payload: c},
		func(evt.Case, time.Time) evt.CaseEvent {
			return evt.CaseEvent{Kind: evt.EventAssigned, Actor: c.ActorID, Assignee: strings.TrimSpace(c.Assignee), Reason: strings.TrimSpace(c.Reason),
				At: stamp(c.OccurredAt)}
		})
}

// NoteCase notes the handling of a case.
func (d Deps) NoteCase(ctx context.Context, c api.NoteCase) (Receipt, error) {
	return d.change(ctx, caseCommand{Type: "NoteCase", CommandID: c.CommandID, Scope: Scope{c.TenantID, c.ActorID}, CaseID: c.CaseID,
		ExpectedRevision: c.ExpectedRevision, OccurredAt: c.OccurredAt, Action: api.ActionNoteCase, Payload: c},
		func(evt.Case, time.Time) evt.CaseEvent {
			return evt.CaseEvent{Kind: evt.EventNoted, Actor: c.ActorID, Reason: strings.TrimSpace(c.Note), At: stamp(c.OccurredAt)}
		})
}

// CancelCase cancels a case raised in error.
func (d Deps) CancelCase(ctx context.Context, c api.CancelCase) (Receipt, error) {
	return d.change(ctx, caseCommand{Type: "CancelCase", CommandID: c.CommandID, Scope: Scope{c.TenantID, c.ActorID}, CaseID: c.CaseID,
		ExpectedRevision: c.ExpectedRevision, OccurredAt: c.OccurredAt, Action: api.ActionCancelCase, Payload: c},
		func(evt.Case, time.Time) evt.CaseEvent {
			return evt.CaseEvent{Kind: evt.EventCancelled, Actor: c.ActorID, Reason: strings.TrimSpace(c.Reason), At: stamp(c.OccurredAt)}
		})
}

func severityRank(s string) int {
	return map[string]int{evt.SeverityLow: 1, evt.SeverityMedium: 2, evt.SeverityHigh: 3}[s]
}

// ReconcileCases brings a scope's cases to the triggers found there, in one transaction: a race with a person's change
// of one of its cases is run again, three times at most.
func (d Deps) ReconcileCases(ctx context.Context, c api.ReconcileCases) (api.Reconciled, error) {
	s := Scope{TenantID: c.TenantID, ActorID: c.ActorID}
	if err := ctx.Err(); err != nil {
		return api.Reconciled{}, err
	}
	if d.Tx == nil || d.Cases == nil || d.Outbox == nil || d.Auth == nil || d.Clock == nil {
		return api.Reconciled{}, ErrMissingDependency
	}
	if s.TenantID == "" || strings.TrimSpace(s.ActorID) == "" || c.OccurredAt.IsZero() {
		return api.Reconciled{}, ErrUnauthenticated
	}
	if c.ScopeKind != api.SubjectConsolidation && c.ScopeKind != api.SubjectShipment || strings.TrimSpace(c.ScopeID) == "" {
		return api.Reconciled{}, fmt.Errorf("%w: the scope of a reconciliation is a consolidation or a shipment", evt.ErrInvalidCase)
	}
	if c.CloseReason != "" && (len(c.Triggers) > 0 || strings.TrimSpace(c.CloseReason) == "") {
		return api.Reconciled{}, fmt.Errorf("%w: a scope closed has no triggers, and a reason", evt.ErrInvalidCase)
	}
	for _, t := range c.Triggers {
		if len(c.Kinds) > 0 && !slices.Contains(c.Kinds, t.Kind) {
			return api.Reconciled{}, fmt.Errorf("%w: trigger %s is of kind %s, not one of the kinds judged", evt.ErrInvalidCase, t.Key, t.Kind)
		}
	}
	if _, err := d.entered(ctx, s, api.ActionRefreshCases, c.ScopeKind, c.ScopeID, c.OccurredAt); err != nil {
		return api.Reconciled{}, err
	}
	at := stamp(c.OccurredAt)
	var out api.Reconciled
	var err error
	for attempt := 0; ; attempt++ {
		out, err = d.reconcile(ctx, s, c, at)
		if attempt < 2 && (errors.Is(err, ErrCaseRevision) || errors.Is(err, ErrWrittenMeanwhile)) {
			continue
		}
		return out, err
	}
}

func (d Deps) reconcile(ctx context.Context, s Scope, c api.ReconcileCases, at time.Time) (api.Reconciled, error) {
	var out api.Reconciled
	err := d.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		out = api.Reconciled{}
		keys := make([]string, 0, len(c.Triggers))
		for _, t := range c.Triggers {
			keys = append(keys, t.Key)
		}
		existing, err := d.Cases.ByKeys(txCtx, s.TenantID, keys)
		if err != nil {
			return err
		}
		byKey := map[string]evt.Case{} // the latest occurrence of each key
		for _, k := range existing {
			if prev, ok := byKey[k.Key]; !ok || k.Occurrence > prev.Occurrence {
				byKey[k.Key] = k
			}
		}
		scoped, err := d.Cases.OfScope(txCtx, s.TenantID, c.ScopeKind, c.ScopeID)
		if err != nil {
			return err
		}
		// the handling limits in force at the reconciliation's time (V2.145), read in shared mode under the settings lock
		cfg, _, err := d.settingsAt(txCtx, s.TenantID, at)
		if err != nil {
			return err
		}
		// the time it is recorded: after the reads, so that no event read is recorded after it
		now := d.Clock.Now().UTC().Truncate(time.Microsecond)
		add := func(k evt.Case, e evt.CaseEvent) error {
			e, err := k.Next(e)
			if err != nil {
				return err
			}
			e.EnteredAt = now
			if err := d.Cases.Append(txCtx, s.TenantID, k.ID, e); err != nil {
				return err
			}
			return d.Outbox.EnqueueEVTEvent(txCtx, caseEvent(k, e))
		}
		found := map[string]bool{}
		for _, t := range c.Triggers {
			found[t.Key] = true
			k, known := byKey[t.Key]
			switch {
			case t.Active && (!known || k.Follows()): // the first occurrence, or the next after one the platform resolved (十二 1)
				occurrence := 1
				if known {
					occurrence = k.Occurrence + 1
				}
				limit, _, _ := Minutes(cfg, LimitSettings[t.Kind])
				k, err := evt.Open(s.TenantID, evt.Opening{Key: t.Key, Kind: t.Kind, Severity: t.Severity, Role: t.Role, SubjectKind: t.SubjectKind,
					SubjectID: t.SubjectID, ConsolidationID: t.ConsolidationID, Shipments: t.Shipments, Why: t.Why, Where: t.Where, Since: t.Since,
					Limit: limit, Occurrence: occurrence}, s.ActorID, at)
				if err != nil {
					return err
				}
				k.Events[0].EnteredAt = now
				if err := d.Cases.Insert(txCtx, k); err != nil {
					return err
				}
				if err := d.Outbox.EnqueueEVTEvent(txCtx, caseEvent(k, k.Events[0])); err != nil {
					return err
				}
				out.Opened = append(out.Opened, k.ID)
			case !known || k.Closed():
			case !t.Active:
				resolution := strings.TrimSpace(t.Resolution)
				if resolution == "" {
					resolution = "what was waited for arrived"
				}
				if err := add(k, evt.CaseEvent{Kind: evt.EventResolved, Actor: s.ActorID, Reason: resolution, At: maxTime(at, lastAt(k))}); err != nil {
					return err
				}
				out.Resolved = append(out.Resolved, k.ID)
			case severityRank(t.Severity) > severityRank(k.Severity()):
				if err := add(k, evt.CaseEvent{Kind: evt.EventSeverityRaised, Actor: s.ActorID, Severity: t.Severity, Reason: t.Why,
					At: maxTime(at, lastAt(k))}); err != nil {
					return err
				}
				out.Raised = append(out.Raised, k.ID)
			}
		}
		// the scope's open cases past their handling limit at the reconciliation's time, marked once (V2.145)
		resolved := map[string]bool{}
		for _, id := range out.Resolved {
			resolved[id] = true
		}
		for _, k := range scoped {
			if k.Closed() || resolved[k.ID] || k.DueAt.IsZero() || at.Before(k.DueAt) || k.DuePassed() || !found[k.Key] {
				continue
			}
			k, ok, err := d.Cases.Get(txCtx, s.TenantID, k.ID) // its events as they stand after the raises above
			if err != nil || !ok {
				return cmp.Or(err, ErrUnknownCase)
			}
			if err := add(k, evt.CaseEvent{Kind: evt.EventDuePassed, Actor: s.ActorID, At: maxTime(k.DueAt, lastAt(k))}); err != nil {
				return err
			}
			out.Due = append(out.Due, k.ID)
		}
		// the scope's open cases whose occurrence the platform no longer finds there, of the kinds judged
		for _, k := range scoped {
			if found[k.Key] || k.Closed() || len(c.Kinds) > 0 && !slices.Contains(c.Kinds, k.Kind) {
				continue
			}
			reason := c.CloseReason // the scope was cancelled (V2.146)
			if reason == "" {
				reason = noLongerFound(k.Kind, c.ScopeKind, c.ScopeID)
			}
			if err := add(k, evt.CaseEvent{Kind: evt.EventResolved, Actor: s.ActorID, At: maxTime(at, lastAt(k)), Reason: reason}); err != nil {
				return err
			}
			out.Resolved = append(out.Resolved, k.ID)
		}
		return nil
	})
	if err != nil {
		return api.Reconciled{}, err
	}
	for _, l := range []*[]string{&out.Opened, &out.Raised, &out.Resolved, &out.Due} {
		slices.Sort(*l)
	}
	return out, nil
}

// noLongerFound is why a case of a kind is resolved when the platform no longer finds its trigger in its scope.
func noLongerFound(kind, scopeKind, scopeID string) string {
	switch kind {
	case evt.CaseEvidenceConflict:
		return "the sources agree, or the evidence that disagreed was corrected or retracted"
	case evt.CaseDeadline: // V2.145: a trigger of the time checks is found again only as it was
		return "the cut-off moved, the booking is no longer the consolidation's, or the cut-off is no longer checked"
	case evt.CaseOverdue:
		return "the milestone's time moved, or it is no longer checked"
	case evt.CaseBookingUnanswered:
		return "the carrier answered, the request was sent again, or the wait is no longer checked"
	case evt.CaseCustomsHold: // V2.151
		return "the hold is no longer customs' word that counts: its receipt disputed, or the customs case gone"
	case evt.CaseDeclarationRejected:
		return "the rejection no longer counts, or the declaration or its customs case is gone"
	case evt.CaseManifestReturned: // V2.153
		return "the return no longer counts, or the house manifest is gone"
	case evt.CaseManifestDeadline:
		return "the house manifest is gone, or its time limit moved, became known or no longer applies"
	case evt.CaseCostDispute: // V2.164
		return "FIN recorded the dispute resolved, or the invoice cancelled"
	}
	return fmt.Sprintf("no longer found in %s %s", strings.ToLower(scopeKind), scopeID)
}

func lastAt(k evt.Case) time.Time { return k.Events[len(k.Events)-1].At }

func maxTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return b
	}
	return a
}

// CaseQueries are EVT's reads of cases.
type CaseQueries struct {
	Tx    TxRunner
	Cases CaseStore
}

// Get reads a case.
func (q CaseQueries) Get(ctx context.Context, tenant, id string) (evt.Case, error) {
	if tenant == "" {
		return evt.Case{}, ErrUnauthenticated
	}
	if strings.TrimSpace(id) == "" {
		return evt.Case{}, ErrInvalidQuery
	}
	var k evt.Case
	found := false
	err := q.Tx.WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		k, found, err = q.Cases.Get(txCtx, tenant, id)
		return err
	})
	if err == nil && !found {
		err = fmt.Errorf("%w: %s", ErrUnknownCase, id)
	}
	return k, err
}

// List reads a consolidation's or a shipment's cases.
func (q CaseQueries) List(ctx context.Context, f api.ListExceptionCases) ([]evt.Case, error) {
	if f.TenantID == "" {
		return nil, ErrUnauthenticated
	}
	if f.Limit < 0 || f.Limit > 500 {
		return nil, fmt.Errorf("%w: a limit of 1 to 500", ErrInvalidQuery)
	}
	if f.Limit == 0 {
		f.Limit = 200
	}
	var out []evt.Case
	err := q.Tx.WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		out, err = q.Cases.List(txCtx, f.TenantID, f)
		return err
	})
	return out, err
}
