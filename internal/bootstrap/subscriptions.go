package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	eventing "go.idp.xyz/idp-bento-go/eventing"
	airapi "go.idp.xyz/idp-cargo/internal/contexts/air/api"
	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	seaapi "go.idp.xyz/idp-cargo/internal/contexts/sea/api"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// The worker's subscriptions (V2.158; 验收标准_阶段8_费用余下与后台作业.md 六 and, after the review, 六之二; the owner's
// thirty-ninth decision 10): a context follows another's events instead of a client asking it to refresh. Each
// subscriber names the commands it sends by its name and the event, so an event handled again does the same once.
// What it made of each event is kept in the platform's inbox: DONE, or FAILED with the error. A failure does not fail
// the delivery (the relay goes on with the subject's later events and the webhook receives the event): the worker's
// schedule tries a failed event again, backing off, until it is handled; only an inbox that cannot be written fails
// the delivery, which the relay then delivers again. The manual commands stay.

// subscription is a subscriber: wants reports whether an event is one of its own, handle handles it.
type subscription struct {
	name   string
	wants  func(e eventing.Envelope) bool
	handle func(ctx context.Context, e eventing.Envelope) error
}

// subscriptionInbox is the platform's inbox, as the worker uses it.
type subscriptionInbox interface {
	Done(ctx context.Context, tenant, subscriber, event string) (bool, error)
	Record(ctx context.Context, tenant, subscriber, event, source, eventType, subject string, failure error, at time.Time) error
	Due(ctx context.Context, tenant string, now time.Time, limit int) ([]InboxRow, error)
}

// The time the subscriptions take of a delivery: at most subscriptionBudget, and at most half of what is left to the
// relay's publish timeout, so that the case refresh and the webhook after them keep the rest. An inbox call has
// inboxTimeout of its own, after the delivery's time if need be; a retry on the schedule has retryBudget.
const (
	subscriptionBudget = 2 * time.Second
	inboxTimeout       = 2 * time.Second
	retryBudget        = 10 * time.Second
	retriesPerRound    = 50
)

// subscribe hands the event to each subscriber that wants it and has not handled it, and records what came of it.
func (w *CaseWorker) subscribe(ctx context.Context, e eventing.Envelope) error {
	if w.inbox == nil {
		return nil
	}
	var wanted []subscription
	for _, s := range w.subscriptions {
		if s.wants(e) {
			wanted = append(wanted, s)
		}
	}
	if len(wanted) == 0 {
		return nil
	}
	budget := subscriptionBudget
	if deadline, ok := ctx.Deadline(); ok {
		budget = min(budget, time.Until(deadline)/2)
	}
	handling, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	var failed []error
	for _, s := range wanted {
		done, err := w.inboxCall(ctx, func(c context.Context) (err error) {
			done, err := w.inbox.Done(c, e.Scope, s.name, string(e.ID))
			if done {
				return errDone
			}
			return err
		})
		if done {
			continue
		}
		if err != nil {
			failed = append(failed, err)
			continue
		}
		if _, err = w.attempt(ctx, handling, s, e); err != nil {
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}

var errDone = errors.New("done")

// inboxCall runs an inbox call with its own time, also after the delivery's ran out; done reports errDone.
func (w *CaseWorker) inboxCall(ctx context.Context, f func(context.Context) error) (done bool, err error) {
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), inboxTimeout)
	defer cancel()
	err = f(c)
	if errors.Is(err, errDone) {
		return true, nil
	}
	return false, err
}

// attempt has the subscriber handle the event within the handling context and records the outcome; it answers the
// handling's error and the inbox's.
func (w *CaseWorker) attempt(ctx, handling context.Context, s subscription, e eventing.Envelope) (error, error) {
	err := s.handle(w.as(handling, e.Scope), e)
	if err != nil {
		w.logger.Warn("subscription: an event's handling failed; the worker tries it again", "tenant", e.Scope, "subscriber", s.name,
			"event", e.ID, "type", e.Type, "error", err)
	}
	_, rerr := w.inboxCall(ctx, func(c context.Context) error {
		return w.inbox.Record(c, e.Scope, s.name, string(e.ID), e.Source, string(e.Type), subjectOf(e), err, w.now())
	})
	if rerr != nil {
		w.logger.Error("subscription: the inbox was not written; the relay delivers the event again", "tenant", e.Scope, "subscriber", s.name,
			"event", e.ID, "error", rerr)
	}
	return err, rerr
}

// retrySubscriptions tries again the tenant's failed events that are due, at most retriesPerRound a round (六之二 1).
func (w *CaseWorker) retrySubscriptions(ctx context.Context, tenant string) {
	if w.inbox == nil || len(w.subscriptions) == 0 {
		return
	}
	var rows []InboxRow
	_, err := w.inboxCall(ctx, func(c context.Context) (err error) {
		rows, err = w.inbox.Due(c, tenant, w.now(), retriesPerRound)
		return err
	})
	if err != nil {
		w.logger.Error("subscription: the failed events were not read", "tenant", tenant, "error", err)
		return
	}
	down := map[string]bool{} // a subscriber whose provider was not reached this round (V2.173's recheck, N4)
	for _, r := range rows {
		if ctx.Err() != nil {
			return
		}
		i := slices.IndexFunc(w.subscriptions, func(s subscription) bool { return s.name == r.Subscriber })
		if i < 0 || down[r.Subscriber] {
			continue
		}
		payload, _ := json.Marshal(map[string]string{"subject_id": r.SubjectID})
		e := eventing.Envelope{ID: eventing.EventID(r.EventID), Source: r.Source, Type: eventing.EventType(r.EventType), Scope: tenant, Payload: payload}
		handling, cancel := context.WithTimeout(ctx, retryBudget)
		if herr, _ := w.attempt(ctx, handling, w.subscriptions[i], e); errors.Is(herr, errProviderDown) {
			down[r.Subscriber] = true // the others wait for the next round instead of each waiting out the provider
		}
		cancel()
	}
}

// The contexts the subscriptions read and command.
type (
	subscriptionFUL interface {
		GetLoadIntent(context.Context, fulapi.GetShipmentPlanSnapshot) (fulapi.LoadIntent, error)
	}
	subscriptionPHY interface {
		GetConsolidation(context.Context, phyapi.GetConsolidation) (phyapi.Consolidation, error)
		RefreshHouseIntent(context.Context, phyapi.RefreshHouseIntent) (phyapi.Receipt, error)
	}
	subscriptionAIR interface {
		FindAirMovementByConsolidation(context.Context, airapi.FindAirMovementByConsolidation) (airapi.AirMovement, error)
		GetAirDocFacts(context.Context, airapi.GetAirDocFacts) (airapi.AirDocFacts, error)
		RefreshHouseWaybillFacts(context.Context, airapi.RefreshHouseWaybillFacts) (airapi.Receipt, error)
	}
	subscriptionSEA interface {
		ListOceanMovementsByConsolidation(context.Context, seaapi.ListOceanMovementsByConsolidation) ([]seaapi.OceanMovement, error)
		GetOceanDocFacts(context.Context, seaapi.GetOceanDocFacts) (seaapi.OceanDocFacts, error)
		RefreshHouseBillFacts(context.Context, seaapi.RefreshHouseBillFacts) (seaapi.Receipt, error)
		GetPendingItems(context.Context, seaapi.GetPendingItems) ([]seaapi.PendingItem, error)
	}
	subscriptionDOC interface {
		ListDocumentsForShipment(context.Context, docapi.ListDocumentsForShipment) ([]docapi.DocumentSummary, error)
		GetDocumentVersion(context.Context, docapi.GetDocumentVersion) (docapi.DocumentVersion, error)
		RefreshDocumentDraft(context.Context, docapi.RefreshDocumentDraft) (docapi.Receipt, error)
	}
)

// planEvents are FUL's events of a changed plan; with the load evidence, of new measures a transport takes.
var (
	planEvents     = []string{fulapi.ShipmentPlanConfirmed, fulapi.ShipmentPlanAmended, fulapi.ShipmentPartChanged}
	measureEvents  = append(slices.Clone(planEvents), fulapi.ShipmentLoadEvidenceRecorded)
	houseDocKinds  = map[string][]string{airapi.Source: {docapi.KindHAWB}, seaapi.Source: {docapi.KindHBL, docapi.KindHouseSeaWaybill}}
	draftStates    = []string{docapi.StateDraft, docapi.StateApproved, docapi.StateAmending}
	factsFinalized = map[string]string{airapi.Source: airapi.AirDocFactsFinalized, seaapi.Source: seaapi.OceanDocFactsFinalized}
)

func subjectOf(e eventing.Envelope) string {
	var p struct {
		SubjectID string `json:"subject_id"`
	}
	_ = json.Unmarshal(e.Payload, &p)
	return p.SubjectID
}

func commandOf(subscriber string, e eventing.Envelope, more ...string) string {
	return strings.Join(append([]string{"sub", subscriber, string(e.ID)}, more...), ":")
}

func fulEventOf(types []string) func(eventing.Envelope) bool {
	return func(e eventing.Envelope) bool {
		return e.Source == fulapi.Source && slices.Contains(types, string(e.Type)) && subjectOf(e) != ""
	}
}

// plannedIntent reads the shipment's load intent; ok only when its plan is PLANNED in a consolidation. A plan amended
// is DRAFT until confirmed again, whose event follows (六之二 2).
func plannedIntent(ctx context.Context, ful subscriptionFUL, tenant, shipment string) (fulapi.LoadIntent, bool, error) {
	intent, err := ful.GetLoadIntent(ctx, fulapi.GetShipmentPlanSnapshot{TenantID: tenant, ShipmentID: shipment})
	if err != nil {
		return fulapi.LoadIntent{}, false, ignore(err, fulapi.ErrNotFound)
	}
	return intent, intent.Status == fulapi.StatusPlanned && intent.ConsolidationID != "", nil
}

// followed sends a follower's refresh, once, at the business time of the change it follows, not the worker's (V2.189;
// 验收标准_阶段11 二十之二 10): the change may be a step of a one-step operation, whose next steps on the same record carry
// that time and would be refused after a later one. The latest of three times is taken: the event's, when it says one (a
// failed event tried again does not); read, of what FUL answers with, its latest plan and measures, which a later change
// than the event may have made (a backlog; the recheck, N4); and last, the record's last change, when another house's
// follower dated it after this event (V2.190, 二十一之二). The worker's clock is taken only when none is known, or when the
// latest is older than the record window admits: the contexts would refuse it for good, and no operation of that date is
// under way (V2.190's recheck, N1).
//
// A refusal is answered, never sent again at the worker's clock (二十一之三): with last, and the record at the revision
// read, it is about the plan, not the time (but for a carrier's fact SEA recorded since the reading, which the next try
// reads). AIR refused HA1-2's earlier event while FUL still had it on the booking's former
// version; sent again at the clock, the refresh met the operation's next step done and dated the movement after the
// operation, whose last step was then refused. The failed event is tried again on the schedule.
func followed(e eventing.Envelope, read, last time.Time, now func() time.Time, send func(at time.Time) error) error {
	at := e.OccurredAt
	for _, t := range []time.Time{read, last} {
		if t.After(at) {
			at = t
		}
	}
	if clock := now().Truncate(time.Microsecond); at.Before(clock.Add(-kernel.DefaultRecordWindow.MaxBackdate)) { // also when none is known
		at = clock
	}
	return send(at.UTC())
}

// nothingToRefresh is whether PHY, AIR or SEA answers a refresh that the record holds what FUL reports already.
func nothingToRefresh(err error) bool {
	return errors.Is(err, phyapi.ErrNothingToRefresh) || errors.Is(err, airapi.ErrNothingToRefresh) || errors.Is(err, seaapi.ErrNothingToRefresh)
}

// subscribeHouseIntent: PHY takes FUL's changed plan into the membership of an OPEN consolidation, when the plan version is not
// the one PHY verified (六 3).
func subscribeHouseIntent(ful subscriptionFUL, phy subscriptionPHY, now func() time.Time) subscription {
	const name = "phy.house-intent"
	return subscription{name: name, wants: fulEventOf(planEvents), handle: func(ctx context.Context, e eventing.Envelope) error {
		shipment := subjectOf(e)
		intent, planned, err := plannedIntent(ctx, ful, e.Scope, shipment)
		if err != nil || !planned {
			return err
		}
		c, err := phy.GetConsolidation(ctx, phyapi.GetConsolidation{TenantID: e.Scope, ConsolidationID: intent.ConsolidationID})
		if err != nil || c.State != phyapi.StateOpen {
			return ignore(err, phyapi.ErrNotFound)
		}
		i := slices.IndexFunc(c.Members, func(m phyapi.Member) bool { return m.ShipmentID == shipment })
		if i < 0 || c.Members[i].PlanVersion == intent.PlanVersion {
			return nil
		}
		err = followed(e, intent.ConfirmedAt, c.Members[i].AttachedAt, now, func(at time.Time) error {
			_, err := phy.RefreshHouseIntent(ctx, phyapi.RefreshHouseIntent{CommandID: commandOf(name, e), TenantID: e.Scope, ActorID: WorkerActor,
				ConsolidationID: c.ConsolidationID, ShipmentID: shipment, ExpectedMembershipRevision: c.Members[i].MembershipRevision, OccurredAt: at})
			return err
		})
		return ignore(err, phyapi.ErrIdempotencyConflict, phyapi.ErrNothingToRefresh)
	}}
}

// subscribeHouseFacts: AIR or SEA takes FUL's changed plan, or the measures FUL newly relays, into the house of each movement
// not yet final that holds it; a movement with nothing to refresh answers so, which is handled (六 3; 六之二 2: a
// consolidation sails on a movement per booking line once a container rolled).
func subscribeHouseFacts(ful subscriptionFUL, air subscriptionAIR, sea subscriptionSEA, now func() time.Time) subscription {
	const name = "transport.house-facts"
	return subscription{name: name, wants: fulEventOf(measureEvents), handle: func(ctx context.Context, e eventing.Envelope) error {
		shipment := subjectOf(e)
		intent, planned, err := plannedIntent(ctx, ful, e.Scope, shipment)
		if err != nil || !planned {
			return err
		}
		read := intent.ConfirmedAt
		if intent.MeasuredAt.After(read) {
			read = intent.MeasuredAt
		}
		switch intent.TransportMode {
		case "AIR":
			m, err := air.FindAirMovementByConsolidation(ctx, airapi.FindAirMovementByConsolidation{TenantID: e.Scope, ConsolidationID: intent.ConsolidationID})
			if err != nil || m.State != airapi.StateOpen || !slices.ContainsFunc(m.Houses, func(h airapi.House) bool { return h.ShipmentID == shipment }) {
				return ignore(err, airapi.ErrNotFound)
			}
			err = followed(e, read, m.LastChangeAt, now, func(at time.Time) error {
				_, err := air.RefreshHouseWaybillFacts(ctx, airapi.RefreshHouseWaybillFacts{CommandID: commandOf(name, e), TenantID: e.Scope, ActorID: WorkerActor,
					MovementID: m.MovementID, ExpectedRevision: m.Revision, ShipmentID: shipment, OccurredAt: at})
				return err
			})
			return ignore(err, airapi.ErrIdempotencyConflict, airapi.ErrNothingToRefresh)
		case "SEA":
			movements, err := sea.ListOceanMovementsByConsolidation(ctx, seaapi.ListOceanMovementsByConsolidation{TenantID: e.Scope, ConsolidationID: intent.ConsolidationID})
			if err != nil {
				return ignore(err, seaapi.ErrNotFound)
			}
			var failed []error
			for _, m := range movements {
				if m.State != seaapi.StateOpen || !slices.ContainsFunc(m.Houses, func(h seaapi.House) bool { return h.ShipmentID == shipment }) {
					continue
				}
				err = followed(e, read, m.LastChangeAt, now, func(at time.Time) error {
					_, err := sea.RefreshHouseBillFacts(ctx, seaapi.RefreshHouseBillFacts{CommandID: commandOf(name, e, m.MovementID), TenantID: e.Scope,
						ActorID: WorkerActor, MovementID: m.MovementID, ExpectedRevision: m.Revision, ShipmentID: shipment, OccurredAt: at})
					return err
				})
				if err = ignore(err, seaapi.ErrIdempotencyConflict, seaapi.ErrNothingToRefresh); err == nil {
					err = followSeal(ctx, e, sea, m, shipment, commandOf(name, e, m.MovementID, "seal"), now)
				}
				if err != nil {
					failed = append(failed, fmt.Errorf("movement %s: %w", m.MovementID, err))
				}
			}
			return errors.Join(failed...)
		}
		return nil
	}}
}

// followSeal refreshes a house of a sea movement once more when PHY sealed a container again and the refresh just sent
// left its seal behind (V2.191; V2.190's recheck, N3): SEA takes no seal at a time before the container's own last change
// (its VGM, its gate-in), so this one is dated then. Only for a seal left behind: dated so every time, the movement would
// be ahead of a one-step operation still under way. A seal left for another reason (its form) stays a pending item. Only
// the containers the house is in count: another house's, changed later, would date this one's seal too late (V2.191's
// review, L10).
func followSeal(ctx context.Context, e eventing.Envelope, sea subscriptionSEA, was seaapi.OceanMovement, shipment, command string, now func() time.Time) error {
	if !slices.ContainsFunc(was.Containers, func(c seaapi.ContainerVisit) bool { return c.ExecutionID != "" }) {
		return nil
	}
	items, err := sea.GetPendingItems(ctx, seaapi.GetPendingItems{TenantID: e.Scope, MovementID: was.MovementID})
	if err != nil || !slices.ContainsFunc(items, func(i seaapi.PendingItem) bool { return i.Kind == seaapi.PendingSealNotOnContainer }) {
		return err
	}
	movements, err := sea.ListOceanMovementsByConsolidation(ctx, seaapi.ListOceanMovementsByConsolidation{TenantID: e.Scope, ConsolidationID: was.ConsolidationID})
	if err != nil {
		return err
	}
	i := slices.IndexFunc(movements, func(m seaapi.OceanMovement) bool { return m.MovementID == was.MovementID })
	if i < 0 {
		return nil
	}
	h := slices.IndexFunc(movements[i].Houses, func(h seaapi.House) bool { return h.ShipmentID == shipment })
	if h < 0 {
		return nil
	}
	var changed time.Time
	for _, c := range movements[i].Containers {
		if !slices.ContainsFunc(movements[i].Houses[h].Containers, func(in seaapi.HouseContainer) bool { return in.LoadUnitNo == c.LoadUnitNo }) {
			continue
		}
		if c.LastChangeAt.After(changed) && slices.ContainsFunc(items, func(i seaapi.PendingItem) bool {
			return i.Kind == seaapi.PendingSealNotOnContainer && i.SubjectID == c.ContainerNumber
		}) {
			changed = c.LastChangeAt
		}
	}
	if !changed.After(movements[i].LastChangeAt) {
		return nil
	}
	err = followed(e, changed, movements[i].LastChangeAt, now, func(at time.Time) error {
		_, err := sea.RefreshHouseBillFacts(ctx, seaapi.RefreshHouseBillFacts{CommandID: command, TenantID: e.Scope, ActorID: WorkerActor, MovementID: was.MovementID,
			ExpectedRevision: movements[i].Revision, ShipmentID: shipment, OccurredAt: at})
		return err
	})
	return ignore(err, seaapi.ErrIdempotencyConflict, seaapi.ErrNothingToRefresh)
}

// subscribeDraftRefresh: DOC refreshes the drafts of the house documents of a movement whose facts were finalized again (六 3;
// 六之二 3, 4):
//   - a draft reading an older version of the movement's facts is refreshed only when its content changes, so an
//     approved draft whose house the new version leaves as it was stays approved (DOC issues it as approved);
//   - a draft reading another movement, whose latest facts no longer hold the house, follows the house here; one whose
//     former movement still holds it is left to a person.
func subscribeDraftRefresh(air subscriptionAIR, sea subscriptionSEA, doc subscriptionDOC, now func() time.Time) subscription {
	const name = "doc.draft"
	// houses answers a movement's latest facts: their version and the shipments of their houses
	houses := func(ctx context.Context, source, tenant, movement string) (int, []string, error) {
		var shipments []string
		if source == airapi.Source {
			f, err := air.GetAirDocFacts(ctx, airapi.GetAirDocFacts{TenantID: tenant, MovementID: movement})
			for _, h := range f.Houses {
				shipments = append(shipments, h.ShipmentID)
			}
			return f.Version, shipments, ignore(err, airapi.ErrNotFound)
		}
		f, err := sea.GetOceanDocFacts(ctx, seaapi.GetOceanDocFacts{TenantID: tenant, MovementID: movement})
		for _, h := range f.Houses {
			shipments = append(shipments, h.ShipmentID)
		}
		return f.Version, shipments, ignore(err, seaapi.ErrNotFound)
	}
	return subscription{name: name, wants: func(e eventing.Envelope) bool {
		return factsFinalized[e.Source] != "" && string(e.Type) == factsFinalized[e.Source] && subjectOf(e) != ""
	}, handle: func(ctx context.Context, e eventing.Envelope) error {
		movement := subjectOf(e)
		version, shipments, err := houses(ctx, e.Source, e.Scope, movement)
		if err != nil || version == 0 {
			return err
		}
		var failed []error
		for _, shipment := range shipments {
			docs, err := doc.ListDocumentsForShipment(ctx, docapi.ListDocumentsForShipment{TenantID: e.Scope, ShipmentID: shipment})
			if err != nil {
				failed = append(failed, err)
				continue
			}
			for _, d := range docs {
				if !slices.Contains(houseDocKinds[e.Source], d.Kind) || !slices.Contains(draftStates, d.State) {
					continue
				}
				v, err := doc.GetDocumentVersion(ctx, docapi.GetDocumentVersion{TenantID: e.Scope, DocumentID: d.DocumentID, Version: d.LatestVersion})
				if err != nil {
					failed = append(failed, err)
					continue
				}
				refresh := docapi.RefreshDocumentDraft{CommandID: commandOf(name, e, d.DocumentID), TenantID: e.Scope, ActorID: WorkerActor,
					DocumentID: d.DocumentID, ExpectedRevision: d.Revision, OccurredAt: now().UTC().Truncate(time.Microsecond)}
				if from := v.Doc.Source.MovementID; from == movement {
					if v.Doc.Source.Version >= version {
						continue
					}
					refresh.OnlyIfChanged = true
					refresh.Reason = fmt.Sprintf("movement %s's facts finalized again (version %d)", movement, version)
				} else {
					_, held, err := houses(ctx, e.Source, e.Scope, from)
					if err != nil {
						failed = append(failed, err)
						continue
					}
					if slices.Contains(held, shipment) {
						continue
					}
					refresh.MovementID = movement
					refresh.Reason = fmt.Sprintf("the house moved from movement %s to %s (facts version %d)", from, movement, version)
				}
				_, err = doc.RefreshDocumentDraft(ctx, refresh)
				if err = ignore(err, docapi.ErrIdempotencyConflict, docapi.ErrNothingToRefresh); err != nil {
					failed = append(failed, fmt.Errorf("document %s: %w", d.DocumentID, err))
				}
			}
		}
		return errors.Join(failed...)
	}}
}

// ignore answers nil for the errors a subscriber treats as handled.
func ignore(err error, kinds ...error) error {
	for _, k := range kinds {
		if errors.Is(err, k) {
			return nil
		}
	}
	return err
}
