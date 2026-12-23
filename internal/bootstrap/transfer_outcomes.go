package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	eventing "go.idp.xyz/idp-bento-go/eventing"
	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	orgapi "go.idp.xyz/idp-cargo/internal/contexts/org/api"
)

// ORG settles the cross-border reservations from DOC's outcomes (V2.159; 验收标准_阶段8_费用余下与后台作业.md 七; the
// owner's thirty-ninth decision 9). The API client reserves a dispatch's cross-border contacts in ORG before sending
// (T6); DOC records what came of the sending. The worker now tells ORG:
//   - a subscription records DOC's outcome of a dispatch ORG holds a reservation for: SENT or UNKNOWN keep the
//     reservation (ORG then refuses its release), FAILED releases it;
//   - a job on the schedule expires the reservation of a dispatch left PREPARED 30 days after ORG entered it (DOC then
//     records SENT only after a new reservation), and records an outcome DOC holds that ORG does not;
//   - the documents team's to-do lists a dispatch whose outcome has not been known for 7 days.

// The days the job and the to-do count.
const (
	transferExpiryDays  = 30
	unknownOutcomeDays  = 7
	transfersPerRound   = 100
	ToDoDispatchUnknown = "DISPATCH_OUTCOME_UNKNOWN"
)

// The contexts the settlement reads and commands.
type (
	transferDOC interface {
		GetDispatch(context.Context, docapi.GetDispatch) (docapi.DocumentDispatch, error)
	}
	transferORG = orgapi.ContactTransferOutcomes
)

// dispatchEvents are DOC's events of an outcome recorded.
var dispatchEvents = []string{docapi.DocumentDispatched, docapi.DocumentDispatchFailed, docapi.DocumentDispatchOutcomeUnknown}

// subscribeTransferOutcomes: ORG records DOC's outcome of a dispatch (七 2). DOC's state as it stands is what is recorded,
// so an event delivered late, again or out of order records nothing ORG holds already.
func subscribeTransferOutcomes(doc transferDOC, org transferORG, now func() time.Time) subscription {
	const name = "org.transfer-outcome"
	return subscription{name: name, wants: func(e eventing.Envelope) bool {
		return e.Source == docapi.Source && slices.Contains(dispatchEvents, string(e.Type)) && subjectOf(e) != ""
	}, handle: func(ctx context.Context, e eventing.Envelope) error {
		return settleTransfer(ctx, doc, org, e.Scope, subjectOf(e), commandOf(name, e), false, now)
	}}
}

// settleTransfer records in ORG's register what DOC holds of a dispatch, when ORG holds a reservation for it and not
// that outcome yet. With expire, a dispatch DOC holds PREPARED, or does not know, is EXPIRED.
func settleTransfer(ctx context.Context, doc transferDOC, org transferORG, tenant, dispatch, command string, expire bool, now func() time.Time) error {
	held, err := org.GetContactTransferOutcome(ctx, orgapi.GetContactTransferOutcome{TenantID: tenant, DispatchID: dispatch})
	if err != nil || held.Year == 0 { // never reserved: no contact of it went abroad
		return err
	}
	outcome := ""
	d, err := doc.GetDispatch(ctx, docapi.GetDispatch{TenantID: tenant, DispatchID: dispatch})
	switch {
	case errors.Is(err, docapi.ErrNotFound):
		outcome = orgapi.TransferExpired // a reservation for a dispatch DOC does not hold
	case err != nil:
		return err
	case d.State == docapi.DispatchPrepared:
		outcome = orgapi.TransferExpired
	default:
		outcome = d.State // SENT, UNKNOWN or FAILED, ORG's names
	}
	if (outcome == orgapi.TransferExpired && (!expire || !held.Held)) || outcome == held.Outcome {
		return nil
	}
	// decided on ORG's latest outcome: another recorded meanwhile wins (七之二 1). ORG refusing SENT or UNKNOWN of a
	// reservation released is not ignored: the persons went abroad uncounted, the documents team's to-do says so
	expected := held.OutcomeNo
	_, err = org.RecordContactTransferOutcome(ctx, orgapi.RecordContactTransferOutcome{CommandID: command, TenantID: tenant, ActorID: WorkerActor,
		DispatchID: dispatch, Outcome: outcome, ExpectedOutcomeNo: &expected, OccurredAt: now().UTC().Truncate(time.Microsecond)})
	return ignore(err, orgapi.ErrIdempotencyConflict, orgapi.ErrDispatchNotReserved, orgapi.ErrConflict)
}

// expireTransfers is the schedule's job (七 3), once a day for each tenant (七之二 4): the dispatches ORG entered 30 days
// ago or more that still hold their keys without being recorded SENT or UNKNOWN, at most transfersPerRound a round, each
// settled from DOC's state. A round that read a full page runs again at the next check.
func (w *CaseWorker) expireTransfers(ctx context.Context, tenant string) {
	if w.transfers == nil || w.dispatches == nil {
		return
	}
	if last, ok := w.expired[tenant]; ok && w.now().Sub(last) < 24*time.Hour {
		return
	}
	actor := w.as(ctx, tenant)
	held, err := w.transfers.ListHeldContactTransfers(actor, orgapi.ListHeldContactTransfers{TenantID: tenant,
		EnteredBefore: w.now().Add(-transferExpiryDays * 24 * time.Hour), Limit: transfersPerRound})
	if err != nil {
		w.logger.Error("transfers: the reservations held were not read", "tenant", tenant, "error", err)
		return
	}
	for _, h := range held {
		if ctx.Err() != nil {
			return
		}
		command := "job:transfer-expiry:" + h.DispatchID + ":" + strconv.Itoa(h.OutcomeNo+1)
		if err := settleTransfer(actor, w.dispatches, w.transfers, tenant, h.DispatchID, command, true, w.now); err != nil {
			w.logger.Error("transfers: a reservation was not settled; the next round tries again", "tenant", tenant, "dispatch", h.DispatchID, "error", err)
		}
	}
	if len(held) < transfersPerRound {
		if w.expired == nil {
			w.expired = map[string]time.Time{}
		}
		w.expired[tenant] = w.now()
	}
}

// WorkbenchDispatches is DOC's reading of the dispatches to follow up, as the to-dos read it (V2.159).
type WorkbenchDispatches = docapi.DispatchFollowUp

// WithDispatches has the to-do lists show the dispatches whose outcome has not been known for 7 days (V2.159).
func (w *Workbench) WithDispatches(d WorkbenchDispatches) *Workbench {
	w.dispatches = d
	return w
}

// dispatchToDos adds to the tenant-wide list of a person who reads DOC the dispatches whose outcome has not been
// known for 7 days: the documents team finds out whether they were sent and records it (七 3). A person who may not
// read DOC is told DOC was left out (V2.179).
func (w *Workbench) dispatchToDos(r *reading, q ListToDos, now time.Time, add func(ToDo)) {
	if w.dispatches == nil || !r.can("DOC") {
		return
	}
	found, err := w.dispatches.ListDispatchesOutcomeUnknown(r.ctx, docapi.ListDispatchesOutcomeUnknown{TenantID: q.TenantID,
		Before: now.Add(-unknownOutcomeDays * 24 * time.Hour), Limit: transfersPerRound})
	if err != nil {
		r.failed("DOC", err)
		return
	}
	r.limit("dispatches of unknown outcome", len(found), transfersPerRound)
	for _, d := range found {
		var since time.Time
		if n := len(d.Outcomes); n > 0 {
			since = d.Outcomes[n-1].EnteredAt // DOC's clock, as the list selects (the recheck's N4)
		}
		add(ToDo{Module: "DOC", Kind: ToDoDispatchUnknown, Role: RoleDocs, Subject: d.DispatchID, Since: since,
			Why: fmt.Sprintf("the outcome of dispatch %s of document %s (%s to the %s) has not been known since %s: find out whether it was sent and record it",
				d.DispatchID, d.DocumentID, d.Channel, d.Recipient.Role, since.Format(time.RFC3339)),
			Where: "GET /v1/dispatches/" + d.DispatchID})
	}
}
