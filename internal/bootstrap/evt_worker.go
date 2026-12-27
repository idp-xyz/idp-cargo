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
	"sync"
	"time"

	"go.idp.xyz/idp-bento-go/eventing"
	airapi "go.idp.xyz/idp-cargo/internal/contexts/air/api"
	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
	comapi "go.idp.xyz/idp-cargo/internal/contexts/com/api"
	cusapi "go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	finapi "go.idp.xyz/idp-cargo/internal/contexts/fin/api"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	orgapi "go.idp.xyz/idp-cargo/internal/contexts/org/api"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	seaapi "go.idp.xyz/idp-cargo/internal/contexts/sea/api"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
)

// The worker's refresh of the exception cases (V2.146; 验收标准_阶段6_跟踪与里程碑.md 六 V2.145 2, the design's 三 3):
//   - an event a module published names consolidations and shipments (casesOf); the worker records the event and watches
//     those subjects (EVT's record, evt/000004), then refreshes them at its clock: each refresh scope once (a house in a
//     consolidation is its consolidation's refresh). An event recorded already is not refreshed again. A refresh that
//     fails is logged, not answered: the schedule refreshes the subject again; only a failure to record answers an
//     error, and the relay delivers the event again later (the review of V2.146: a refresh never makes the delivery
//     fail, and runs before the webhook, whose rejection cannot skip it);
//   - on the schedule (Sweep), each tenant's watched subjects are refreshed at the worker's clock, each refresh scope
//     once a round, and a subject is done, and no longer watched, when it no longer is, was cancelled, or every timeline
//     step of its view is achieved or not applicable and no case of it is open. A later event watches it again.
// The worker acts as WorkerActor, with "evt:RefreshCases" and "evt:Read" in the event's tenant.

// WorkerActor is who the worker's refreshes are recorded as.
const WorkerActor = "cargo-worker"

// CaseWorker refreshes the exception cases for the worker.
type CaseWorker struct {
	cases   *ExceptionCases
	evt     caseWorkerEVT
	book    caseWorkerBOOK
	now     func() time.Time
	logger  *slog.Logger
	tenants []string // the tenants it refreshes; none: every tenant (V2.147)
	// manifests reconciles a house document's manifests on DOC's events (V2.152, the thirty-fourth decision 4)
	manifests manifestReconciler
	// releases reviews the release cases on CUS's, DOC's and FIN's events (V2.154, 二十 7)
	releases releaseReviewer
	// screens screens the parties and the orders' addresses on ORG's and COM's events, and a batch again on a list's new
	// version and at each sweep (V2.155, 二十一 3, 二十四 1); rescreenAfter is where each tenant's sweep goes on in ORG's
	// parties
	screens       screener
	mu            sync.Mutex
	rescreenAfter map[string]string
	gateSweeps    map[string]gateSweep
	// the subscriptions and the platform's inbox of what they handled (V2.158)
	subscriptions []subscription
	inbox         subscriptionInbox
	// releaseReviews are the tenants whose release cases a sweep reviews, screening having changed: the first event since
	releaseReviews map[string]string
	// V2.159: ORG's register and DOC's dispatches, which the schedule's job settles
	transfers  transferORG
	dispatches transferDOC
	expired    map[string]time.Time // when each tenant's expiry job last finished (V2.159, 七之二 4)
	// V2.160: the three-year purge, and when each tenant's last finished
	purge  *purgeSources
	purged map[string]time.Time
	// V2.162: the departure's revenue recognition date, and where each tenant's walk stopped
	recognitions     recognitionFIN
	recognitionAfter map[string]string
	// V2.163: FIN's posting instructions and the ERP they are sent to (none unless WithERP: 十三之二 3)
	postings finapi.PostingInstructions
	erp      ERP
	// V2.165: the e-invoice provider (none unless WithEInvoice)
	einvoice EInvoiceProvider
	// V2.164: FIN as a creditor invoice's events name the subjects whose cost dispute cases they bear on
	fin caseWorkerFIN
	// V2.176: FIN's credit for the automatic hold; PHY's consolidations for the enrollment of those in transit
	credit   workerCredit
	entities workerEntities
	live     workerConsolidations
	// when each tenant's credit was last checked (the review's M2: at most once an hour)
	creditMu      sync.Mutex
	creditChecked map[string]time.Time
	creditEvery   *time.Duration // nil: DefaultCreditCheckEvery (the recheck's R2)
	// V2.190: the events that wait, and those a scope's latest refresh covers
	backlog waitingEvents
	covered coveredEvents
}

type screener interface {
	ScreenParty(context.Context, cusapi.ScreenParty) (cusapi.ScreeningResult, error)
	ScreenOrder(context.Context, cusapi.ScreenOrder) (cusapi.ScreeningResult, error)
	RescreenAll(context.Context, cusapi.RescreenAll) (cusapi.ScreeningResult, error)
	ScreenShipment(context.Context, cusapi.ScreenShipment) (cusapi.ScreeningResult, error)
}

// gateSweep is a tenant's sweep of its shipments in flight once its gate was set (the review of V2.156, M5): the event
// that set it, and the last shipment screened.
type gateSweep struct{ since, after string }

// gateSweepBatch is the shipments a sweep screens of a tenant, in the order of their ids.
const gateSweepBatch = 50

// partyEvents are ORG's events that change what a party's screening reads.
// (a merge's alias names the merge, not a party, and changes no party's names: not screened; the legal name corrected
// is, the review of V2.155 H4)
var partyEvents = []string{"BusinessPartyRegistered.v1", "BusinessPartyActivated.v1", "PartnerRoleApproved.v1", orgapi.PartyIdentifierRecorded,
	orgapi.PartyIdentifierRetired, "PartyEnglishNameSet.v1", "PartyLegalNameCorrected.v1"}

// rescreenOnEvent and rescreenOnSweep are the subjects a rescreen screens on a list's new version (within the relay's
// time for an event) and at each sweep, until none is left (二十四 1; the review of V2.155, H1).
const rescreenOnEvent, rescreenOnSweep = 10, 100

type releaseReviewer interface {
	ReviewCargoReleases(context.Context, docapi.ReviewCargoReleases) (docapi.ReleaseResult, error)
}

type manifestReconciler interface {
	ReconcileHouseManifests(context.Context, cusapi.ReconcileHouseManifests) (cusapi.ManifestResult, error)
}

type caseWorkerEVT interface {
	evtapi.CaseWatch
	GetConsolidationMilestones(context.Context, evtapi.GetConsolidationMilestones) (evtapi.MilestoneView, error)
	GetShipmentMilestones(context.Context, evtapi.GetShipmentMilestones) (evtapi.MilestoneView, error)
	ListExceptionCases(context.Context, evtapi.ListExceptionCases) ([]evtapi.ExceptionCase, error)
}

type caseWorkerBOOK interface {
	GetCarrierBooking(context.Context, bookapi.GetCarrierBooking) (bookapi.CarrierBooking, error)
}

// CaseWorker assembles the worker's refresh from the platform's contexts.
//
// With tenants (V2.147) it refreshes the cases of those tenants alone, and passes the others' events and subjects over:
// a trial environment whose walks refresh their own cases, at the hours they walk, runs it for the tenant tried by hand.
// An event passed over is not refreshed later by a worker that serves its tenant, as the relay delivers it once.
func (p *Platform) CaseWorker(logger *slog.Logger, tenants ...string) (*CaseWorker, error) {
	c, err := p.contexts(margins{})
	if err != nil {
		return nil, err
	}
	db, err := p.newDB()
	if err != nil {
		return nil, err
	}
	w := &CaseWorker{cases: c.cases, evt: c.evt, book: c.book, now: time.Now, logger: cmp.Or(logger, slog.Default()), tenants: tenants, manifests: c.cus,
		releases: c.doc, screens: c.cus, inbox: InboxStore{DB: db}, transfers: c.org, dispatches: c.doc,
		purge: &purgeSources{com: c.com, org: c.org, sea: c.sea, doc: c.doc, log: PurgeLog{DB: db}, reads: ReadLog{DB: db}, requests: &PersonalData{DB: db}, people: People{DB: db}}, recognitions: c.fin,
		postings: c.fin,                               // V2.163; the ERP is WithERP's (十三之二 3)
		fin:      c.fin,                               // V2.164
		credit:   c.fin, entities: c.org, live: c.phy, // V2.176
		backlog: OutboxBacklog{DB: db}} // V2.190
	// the subscriptions (V2.158): a context follows another's events
	now := func() time.Time { return w.now() } // the worker's clock as it is set
	w.subscriptions = []subscription{subscribeHouseIntent(c.ful, c.phy, now), subscribeHouseFacts(c.ful, c.air, c.sea, now), subscribeDraftRefresh(c.air, c.sea, c.doc, now),
		subscribeTransferOutcomes(c.doc, c.org, now),                               // V2.159
		subscribePostings(c.fin, now),                                              // V2.163
		subscribeFapiao(c.fin, func() EInvoiceProvider { return w.einvoice }, now)} // V2.165: WithEInvoice's provider
	return w, nil
}

// WithERP has the worker send FIN's posting instructions to an ERP (V2.163); without one they stay PENDING (十三之二 3).
func (w *CaseWorker) WithERP(erp ERP) *CaseWorker {
	w.erp = erp
	return w
}

// WithEInvoice has the worker ask a provider for each debit note's fapiao (V2.165); without one no fapiao is asked for
// automatically (十三之二 3).
func (w *CaseWorker) WithEInvoice(p EInvoiceProvider) *CaseWorker {
	w.einvoice = p
	return w
}

// serves reports whether the worker refreshes the cases of a tenant.
// A tenant named with a trailing "*" (V2.166) serves every tenant of that prefix: the trial's worker serves the stage 8
// walks' tenants ("stage8-*"), whose steps wait for its subscriptions and its schedule.
func (w *CaseWorker) serves(tenant string) bool {
	if tenant == "" {
		return false
	}
	if len(w.tenants) == 0 || slices.Contains(w.tenants, tenant) {
		return true
	}
	return slices.ContainsFunc(w.tenants, func(t string) bool {
		prefix, ok := strings.CutSuffix(t, "*")
		return ok && prefix != "" && strings.HasPrefix(tenant, prefix)
	})
}

// as is the worker's principal in a tenant.
func (w *CaseWorker) as(ctx context.Context, tenant string) context.Context {
	return identity.WithPrincipal(ctx, identity.Principal{TenantID: tenant, ActorID: WorkerActor,
		Permissions: []string{"evt:" + evtapi.ActionRefreshCases, "evt:Read", "cus:" + cusapi.ActionReconcileHouseManifests,
			"doc:" + docapi.ActionReviewCargoReleases, "cus:" + cusapi.ActionScreenSubjects,
			// the subscriptions (V2.158)
			"ful:Read", "phy:Read", "air:Read", "sea:Read", "doc:Read", "phy:" + phyapi.ActionRefreshHouseIntent,
			"fin:" + finapi.ActionPlaceCreditHold, // the automatic credit hold (V2.176); fin:Read is granted above
			"air:" + airapi.ActionRefreshHouseWaybillFacts, "sea:" + seaapi.ActionRefreshHouseBillFacts, "doc:" + docapi.ActionRefreshDocumentDraft,
			"org:" + orgapi.ActionRecordContactTransferOutcome, // V2.159: by name only
			"fin:" + finapi.ActionRecordRevenueRecognition,     // V2.162: by name only
			"fin:Read", "fin:" + finapi.ActionGeneratePostingInstructions, "fin:" + finapi.ActionSendPostingInstruction, // V2.163: by name only
			"fin:" + finapi.ActionAnswerPostingInstruction,
			"fin:" + finapi.ActionRequestFapiao, "fin:" + finapi.ActionRecordFapiaoIssued, "fin:" + finapi.ActionRecordFapiaoFailed}}) // V2.165
}

// payload holds the ids an event's payload may name.
type payload struct {
	SubjectID           string `json:"subject_id"`
	SubjectKind         string `json:"subject_kind"`
	ConsolidationID     string `json:"consolidation_id"`
	FromConsolidationID string `json:"from_consolidation_id"`
	ShipmentID          string `json:"shipment_id"`
	ConsumerID          string `json:"consumer_id"`
	BookingID           string `json:"booking_id"`
}

// maxSubjectID is the longest id EVT's record holds (evt/000004).
const maxSubjectID = 128

// casesOf answers the subjects an event names: the consolidations its payload names (and the one a house left) and the
// shipment it names; FUL's subject when the event is a shipment's; a booking's consolidation (its consumer, else, when
// the payload names none, the booking to read it from); EVT's evidence its subject; since V2.164 a FIN job's close or
// reopening its shipment (a creditor invoice's events are read in subjectsOf). The contexts whose facts no trigger reads
// (COM, ORG, RATE) and EVT's own case events name nothing.
func casesOf(e eventing.Envelope) (subjects []evtapi.WatchedSubject, booking string) {
	var p payload
	if json.Unmarshal(e.Payload, &p) != nil {
		return nil, ""
	}
	add := func(kind string, ids ...string) {
		for _, id := range ids {
			id = strings.TrimSpace(id)
			s := evtapi.WatchedSubject{Kind: kind, ID: id}
			if id != "" && len(id) <= maxSubjectID && !slices.Contains(subjects, s) {
				subjects = append(subjects, s)
			}
		}
	}
	switch e.Source {
	case phyapi.Source, seaapi.Source, airapi.Source:
		add(evtapi.SubjectConsolidation, p.ConsolidationID, p.FromConsolidationID)
		add(evtapi.SubjectShipment, p.ShipmentID)
	case cusapi.Source: // V2.151: a customs case's events name its shipment: its customs steps and cases
		add(evtapi.SubjectShipment, p.ShipmentID)
	case docapi.Source: // a house's document names its consolidation when issued; the house's refresh finds its own
		add(evtapi.SubjectShipment, p.ShipmentID)
		if len(subjects) == 0 {
			add(evtapi.SubjectConsolidation, p.ConsolidationID)
		}
	case fulapi.Source:
		add(evtapi.SubjectConsolidation, p.ConsolidationID)
		if strings.HasPrefix(string(e.Type), "Shipment") { // a shipment's events; an operation's subject is the operation
			add(evtapi.SubjectShipment, p.SubjectID)
		}
	case bookapi.Source:
		add(evtapi.SubjectConsolidation, p.ConsumerID)
		if len(subjects) == 0 {
			return nil, strings.TrimSpace(p.BookingID)
		}
	case finapi.Source: // V2.164: a job closed or reopened bears on its shipment's finance step
		if e.Type == finapi.FreightJobClosed || e.Type == finapi.FreightJobReopened {
			add(evtapi.SubjectShipment, p.ShipmentID)
		}
	case evtapi.Source:
		if strings.HasPrefix(string(e.Type), "ExceptionCase") { // its own: no loop
			return nil, ""
		}
		switch p.SubjectKind {
		case evtapi.SubjectConsolidation, evtapi.SubjectShipment:
			add(p.SubjectKind, p.SubjectID)
		}
	}
	return subjects, ""
}

// subjectsOf answers an event's subjects, reading a booking's consolidation when its payload names none.
func (w *CaseWorker) subjectsOf(ctx context.Context, e eventing.Envelope) ([]evtapi.WatchedSubject, error) {
	if e.Source == finapi.Source && slices.Contains(creditorEvents, string(e.Type)) { // V2.164: the invoice's shipments and consolidations
		if w.fin == nil || subjectOf(e) == "" {
			return nil, nil
		}
		subjects, err := creditorSubjects(ctx, w.fin, e.Scope, subjectOf(e))
		if errors.Is(err, finapi.ErrNotFound) {
			return nil, nil
		}
		return subjects, err
	}
	subjects, booking := casesOf(e)
	if booking == "" {
		return subjects, nil
	}
	b, err := w.book.GetCarrierBooking(ctx, bookapi.GetCarrierBooking{TenantID: e.Scope, BookingID: booking})
	if errors.Is(err, bookapi.ErrNotFound) {
		return nil, nil
	}
	if err != nil || b.ConsumerID == "" || len(b.ConsumerID) > maxSubjectID {
		return nil, err
	}
	return []evtapi.WatchedSubject{{Kind: evtapi.SubjectConsolidation, ID: b.ConsumerID}}, nil
}

// refreshed is a subject's refresh in a call: how it stands, when its scope was refreshed (each scope at its own time,
// the worker's clock just before it), and whether that refresh succeeded.
type refreshed struct {
	standing
	at time.Time
	ok bool
}

// refreshScopes refreshes the scopes of some subjects in a tenant, each scope once and each at the worker's clock when
// its turn comes, and answers each subject's refresh and the first failure; a subject's failure does not stop the
// others. A cancelled subject's open cases are resolved, the subject being cancelled; a subject gone has nothing to
// refresh. For an event (its id; empty on the schedule), a scope whose latest refresh covers it is not refreshed again
// (V2.190).
func (w *CaseWorker) refreshScopes(ctx context.Context, tenant string, subjects []evtapi.WatchedSubject, event string) (map[evtapi.WatchedSubject]refreshed, error) {
	ctx = w.as(ctx, tenant)
	var waiting map[string]bool // read before the first refresh of the call: what waits then is committed before each of them
	noted := false
	out := map[evtapi.WatchedSubject]refreshed{}
	scopes := map[evtapi.WatchedSubject]refreshed{}
	var failed error
	for _, s := range subjects {
		st, err := w.cases.standing(ctx, tenant, s)
		if err != nil {
			failed = cmp.Or(failed, fmt.Errorf("%s %s: %w", strings.ToLower(s.Kind), s.ID, err))
			continue
		}
		at := w.now().UTC().Truncate(time.Microsecond)
		switch {
		case st.gone:
			out[s] = refreshed{st, at, true}
			continue
		case st.cancelled: // its own cases, whatever consolidation it was in
			st.scope = s
		}
		if r, done := scopes[st.scope]; done {
			out[s] = refreshed{st, r.at, r.ok}
			continue
		}
		if !st.cancelled && w.covered.covers(tenant, st.scope, event) {
			scopes[st.scope] = refreshed{st, at, true}
			out[s] = scopes[st.scope]
			continue
		}
		if !noted {
			waiting, noted = w.waitingNow(ctx, tenant), true
		}
		whole := true // the refresh judged all it judges: with a house unread the cut-offs wait for the next event (V2.190's review, L9)
		switch {
		case st.cancelled:
			err = w.cases.CloseCancelled(ctx, tenant, WorkerActor, s, at)
		case st.scope.Kind == evtapi.SubjectConsolidation:
			var done evtapi.Reconciled
			done, err = w.cases.RefreshConsolidation(ctx, RefreshConsolidationCases{TenantID: tenant, ActorID: WorkerActor, ConsolidationID: st.scope.ID, OccurredAt: at})
			whole = !done.NoCutOffs
		default:
			_, err = w.cases.RefreshShipment(ctx, RefreshShipmentCases{TenantID: tenant, ActorID: WorkerActor, ShipmentID: st.scope.ID, OccurredAt: at})
		}
		if err != nil {
			failed = cmp.Or(failed, fmt.Errorf("refresh of %s %s: %w", strings.ToLower(st.scope.Kind), st.scope.ID, err))
		}
		if err == nil && whole && !st.cancelled {
			w.covered.cover(tenant, st.scope, waiting)
		}
		scopes[st.scope] = refreshed{st, at, err == nil}
		out[s] = scopes[st.scope]
	}
	return out, failed
}

// Publish records an event and refreshes its subjects once (eventing.Publisher): the relay calls it for each event
// delivered, before the webhook. Only a failure to record is answered: EVT's record of the refresh, or the inbox of the
// subscriptions (V2.158, 六之二 1: a subscriber's failure is recorded and tried again on the schedule). The
// subscriptions take at most 2 s and half the time left to the delivery (the relay's publish timeout), the refresh at
// most half of what is left after them, so that the webhook keeps the rest.
func (w *CaseWorker) Publish(ctx context.Context, e eventing.Envelope) error {
	if !w.serves(e.Scope) {
		return nil
	}
	w.reconcileManifests(ctx, e)
	w.reviewReleases(ctx, e)
	w.screen(ctx, e)
	return errors.Join(w.subscribe(ctx, e), w.refreshEvent(ctx, e))
}

// refreshEvent refreshes the exception cases of the subjects the event names, once per event.
func (w *CaseWorker) refreshEvent(ctx context.Context, e eventing.Envelope) error {
	subjects, err := w.subjectsOf(w.as(ctx, e.Scope), e)
	if err != nil || len(subjects) == 0 {
		return err
	}
	done, err := w.evt.EventRefreshed(ctx, evtapi.EventRefreshed{TenantID: e.Scope, EventID: string(e.ID)})
	if err != nil || done {
		return err
	}
	at := w.now().UTC().Truncate(time.Microsecond)
	if err := w.evt.NoteEventRefreshed(ctx, evtapi.NoteEventRefreshed{TenantID: e.Scope, EventID: string(e.ID), Source: e.Source,
		EventType: string(e.Type), Subjects: subjects, At: at}); err != nil {
		return err
	}
	refreshCtx := ctx
	if deadline, ok := ctx.Deadline(); ok {
		var cancel context.CancelFunc
		refreshCtx, cancel = context.WithDeadline(ctx, time.Now().Add(time.Until(deadline)/2))
		defer cancel()
	}
	if _, err := w.refreshScopes(refreshCtx, e.Scope, subjects, string(e.ID)); err != nil {
		w.logger.Error("exception cases: an event's refresh failed; the schedule refreshes it again", "tenant", e.Scope, "event", e.ID,
			"type", e.Type, "error", err)
	}
	return nil
}

// reconcileManifests brings a house document's manifests to DOC's data on each event of its own (V2.152, the
// thirty-fourth decision 4; not its dispatches'): as a command named by the event, dated at the worker's clock; the event
// delivered again finds the command done (its id taken), which is not a failure (the review of V2.152, L9). A failure
// is logged: the documents staff can reconcile by hand.
func (w *CaseWorker) reconcileManifests(ctx context.Context, e eventing.Envelope) {
	var p docapi.EventPayload
	// a DOC event's subject is its document (document_id names a dispatch's)
	if w.manifests == nil || e.Source != docapi.Source || !strings.HasPrefix(string(e.Type), "TransportDocument") || json.Unmarshal(e.Payload, &p) != nil ||
		p.SubjectID == "" || !houseKind(p.Kind) {
		return
	}
	_, err := w.manifests.ReconcileHouseManifests(w.as(ctx, e.Scope), cusapi.ReconcileHouseManifests{CommandID: "manifests:" + string(e.ID),
		TenantID: e.Scope, ActorID: WorkerActor, DocumentID: p.SubjectID, OccurredAt: w.now().UTC().Truncate(time.Microsecond)})
	if err != nil && !errors.Is(err, cusapi.ErrIdempotencyConflict) {
		w.logger.Error("house manifests: an event's reconciliation failed", "tenant", e.Scope, "event", e.ID, "document", p.SubjectID, "error", err)
	}
}

// reviewReleases has DOC check again the release cases under an authorization in force when what their conditions
// read changed (V2.154, 二十 7): the shipment's on CUS's events and on DOC's events of its documents; the tenant's on FIN's
// credit events. As a command named by the event; the event delivered again finds it done.
func (w *CaseWorker) reviewReleases(ctx context.Context, e eventing.Envelope) {
	if w.releases == nil {
		return
	}
	var p struct {
		ShipmentID string `json:"shipment_id"`
	}
	shipment := ""
	switch {
	// screening changed (a run, a decision, the gate set): the tenant's live authorizations reviewed once at the next
	// sweep, not at each of the runs a rescreen records (the review of V2.156, M2; its recheck, N1)
	case e.Source == cusapi.Source && (e.Type == cusapi.PartyScreened || e.Type == cusapi.ScreeningDecided || e.Type == cusapi.ScreeningGateSet):
		w.mu.Lock()
		if w.releaseReviews == nil {
			w.releaseReviews = map[string]string{}
		}
		if _, marked := w.releaseReviews[e.Scope]; !marked {
			w.releaseReviews[e.Scope] = string(e.ID)
		}
		w.mu.Unlock()
		return
	case e.Source == cusapi.Source || e.Source == docapi.Source && strings.HasPrefix(string(e.Type), "TransportDocument"):
		if json.Unmarshal(e.Payload, &p) != nil || p.ShipmentID == "" {
			return
		}
		shipment = p.ShipmentID
	case e.Source == finapi.Source && (e.Type == finapi.CreditHoldPlaced || e.Type == finapi.CreditHoldReleased || e.Type == finapi.CreditTermsSet):
	default:
		return
	}
	_, err := w.releases.ReviewCargoReleases(w.as(ctx, e.Scope), docapi.ReviewCargoReleases{CommandID: "releases:" + string(e.ID), TenantID: e.Scope,
		ActorID: WorkerActor, ShipmentID: shipment, OccurredAt: w.now().UTC().Truncate(time.Microsecond)})
	if err != nil && !errors.Is(err, docapi.ErrIdempotencyConflict) {
		w.logger.Error("release cases: an event's review failed", "tenant", e.Scope, "event", e.ID, "shipment", shipment, "error", err)
	}
}

// screen has CUS screen what an event changed (V2.155, 二十一 3): a party on ORG's events of it, an order's addresses
// when COM sets one of its parties, every subject again when a list's version is made active. As a command named by
// the event; the event delivered again finds it done.
func (w *CaseWorker) screen(ctx context.Context, e eventing.Envelope) {
	if w.screens == nil {
		return
	}
	var p struct {
		SubjectID string `json:"subject_id"`
	}
	_ = json.Unmarshal(e.Payload, &p)
	at, id, scope := w.now().UTC().Truncate(time.Microsecond), "screen:"+string(e.ID), w.as(ctx, e.Scope)
	var err error
	switch {
	case e.Source == orgapi.Source && slices.Contains(partyEvents, string(e.Type)) && p.SubjectID != "":
		_, err = w.screens.ScreenParty(scope, cusapi.ScreenParty{CommandID: id, TenantID: e.Scope, ActorID: WorkerActor, PartyID: p.SubjectID,
			Reason: "ORG: " + string(e.Type), OccurredAt: at})
	case e.Source == comapi.Source && e.Type == comapi.OrderPartySet && p.SubjectID != "":
		_, err = w.screens.ScreenOrder(scope, cusapi.ScreenOrder{CommandID: id, TenantID: e.Scope, ActorID: WorkerActor, OrderID: p.SubjectID,
			Reason: "COM: an order party set", OccurredAt: at})
	case e.Source == cusapi.Source && e.Type == cusapi.ScreeningListVersionVerified:
		_, err = w.screens.RescreenAll(scope, cusapi.RescreenAll{CommandID: id, TenantID: e.Scope, ActorID: WorkerActor,
			Reason: "a list's new version made active", Limit: rescreenOnEvent, OccurredAt: at})
	case e.Source == cusapi.Source && e.Type == cusapi.ScreeningGateSet: // V2.156, the thirty-sixth decision 1
		_, err = w.screens.RescreenAll(scope, cusapi.RescreenAll{CommandID: id, TenantID: e.Scope, ActorID: WorkerActor,
			Reason: "the screening gate set", Limit: rescreenOnEvent, OccurredAt: at})
		w.mu.Lock() // the shipments in flight screened at the next sweeps (the review of V2.156, M5)
		if w.gateSweeps == nil {
			w.gateSweeps = map[string]gateSweep{}
		}
		w.gateSweeps[e.Scope] = gateSweep{since: string(e.ID)}
		w.mu.Unlock()
	default:
		return
	}
	if err != nil && !errors.Is(err, cusapi.ErrIdempotencyConflict) && !errors.Is(err, cusapi.ErrNotFound) {
		w.logger.Error("screening: an event's screening failed", "tenant", e.Scope, "event", e.ID, "type", e.Type, "error", err)
	}
}

// rescreen screens a batch of the tenant's subjects not screened against the lists' active versions (二十四 1): the
// stale cases, then a page of ORG's trading parties never screened, from where the last sweep stopped (kept in memory:
// a restarted worker begins ORG's parties again, screening only those without a case). A failure is logged; the next
// sweep tries again.
func (w *CaseWorker) rescreen(ctx context.Context, tenant string) {
	if w.screens == nil {
		return
	}
	w.mu.Lock()
	after := w.rescreenAfter[tenant]
	w.mu.Unlock()
	at := w.now().UTC().Truncate(time.Microsecond)
	r, err := w.screens.RescreenAll(w.as(ctx, tenant), cusapi.RescreenAll{CommandID: "rescreen:" + at.Format(time.RFC3339Nano), TenantID: tenant,
		ActorID: WorkerActor, Reason: "the sweep: not screened against the lists' active versions", After: after, Limit: rescreenOnSweep, OccurredAt: at})
	if err != nil {
		w.logger.Error("screening: a sweep's rescreen failed", "tenant", tenant, "error", err)
	}
	w.mu.Lock()
	if w.rescreenAfter == nil {
		w.rescreenAfter = map[string]string{}
	}
	w.rescreenAfter[tenant] = r.Next // "" once ORG's parties are all seen: the next sweep begins them again
	w.mu.Unlock()
}

// reviewAfterScreening reviews the tenant's live release authorizations once after screening changed (the recheck of
// V2.156, N1): as a command named by the first event since the last review.
func (w *CaseWorker) reviewAfterScreening(ctx context.Context, tenant string) {
	w.mu.Lock()
	since, pending := w.releaseReviews[tenant]
	delete(w.releaseReviews, tenant)
	w.mu.Unlock()
	if !pending || w.releases == nil {
		return
	}
	_, err := w.releases.ReviewCargoReleases(w.as(ctx, tenant), docapi.ReviewCargoReleases{CommandID: "releases-screening:" + since, TenantID: tenant,
		ActorID: WorkerActor, OccurredAt: w.now().UTC().Truncate(time.Microsecond)})
	if err != nil && !errors.Is(err, docapi.ErrIdempotencyConflict) {
		w.logger.Error("release cases: the review after screening changed failed", "tenant", tenant, "error", err)
	}
}

// sweepGate screens a batch of the tenant's shipments in flight (the ones EVT watches) after its gate was set: the parties
// and the addresses of their orders, so that what the gate then blocks was screened (the review of V2.156, M5). Kept in
// memory: a restarted worker does not finish it; a shipment never screened is refused naming how to screen it.
func (w *CaseWorker) sweepGate(ctx context.Context, tenant string, subjects []evtapi.WatchedSubject) {
	w.mu.Lock()
	g, pending := w.gateSweeps[tenant]
	w.mu.Unlock()
	if !pending || w.screens == nil {
		return
	}
	var ids []string
	for _, s := range subjects {
		if s.Kind == evtapi.SubjectShipment && s.ID > g.after && !slices.Contains(ids, s.ID) {
			ids = append(ids, s.ID)
		}
	}
	slices.Sort(ids)
	if len(ids) > gateSweepBatch {
		ids = ids[:gateSweepBatch]
	}
	for _, id := range ids {
		_, err := w.screens.ScreenShipment(w.as(ctx, tenant), cusapi.ScreenShipment{CommandID: "gate-sweep:" + g.since + ":" + id, TenantID: tenant,
			ActorID: WorkerActor, ShipmentID: id, Reason: "the screening gate set: a shipment in flight", OccurredAt: w.now().UTC().Truncate(time.Microsecond)})
		if err != nil && !errors.Is(err, cusapi.ErrIdempotencyConflict) && !errors.Is(err, cusapi.ErrNotFound) {
			w.logger.Error("screening: a shipment in flight's screening failed", "tenant", tenant, "shipment", id, "error", err)
		}
		g.after = id
	}
	w.mu.Lock()
	if len(ids) < gateSweepBatch {
		delete(w.gateSweeps, tenant)
	} else {
		w.gateSweeps[tenant] = g
	}
	w.mu.Unlock()
}

// Sweep refreshes at the worker's clock every subject it watches, in every tenant it checks and serves, each refresh scope once,
// and records the subjects done: only after their scope's refresh succeeded, dated at that refresh (EVT keeps watching a
// subject an event was refreshed for after it). A failure is logged and the others refreshed; the first is answered.
func (w *CaseWorker) Sweep(ctx context.Context) error {
	tenants, err := w.evt.ListCheckTenants(ctx)
	if err != nil {
		return err
	}
	var failed error
	for _, tenant := range tenants {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !w.serves(tenant) {
			continue
		}
		w.retrySubscriptions(ctx, tenant) // V2.158, 六之二 1: first, whatever the exception cases' read answers
		w.expireTransfers(ctx, tenant)    // V2.159, 七 3
		w.purgePersonalData(ctx, tenant)  // V2.160, 八
		w.recognizeRevenue(ctx, tenant)   // V2.162, 十 1
		w.sendPostings(ctx, tenant)       // V2.163, 十一 4
		w.holdCredit(ctx, tenant)         // V2.176, 阶段10 四之三 1
		subjects, err := w.evt.ListWatchedSubjects(ctx, evtapi.ListWatchedSubjects{TenantID: tenant})
		if err != nil {
			failed = cmp.Or(failed, err)
			continue
		}
		results, err := w.refreshScopes(ctx, tenant, subjects, "")
		if err != nil {
			w.logger.Error("exception cases: a watched subject's refresh failed", "tenant", tenant, "error", err)
			failed = cmp.Or(failed, err)
		}
		for _, s := range subjects {
			r, found := results[s]
			if !found || !r.ok {
				continue
			}
			finished, err := w.done(w.as(ctx, tenant), tenant, s, r.standing)
			if err == nil && finished {
				err = w.evt.NoteSubjectDone(ctx, evtapi.NoteSubjectDone{TenantID: tenant, Subject: s, At: r.at})
			}
			if err != nil {
				w.logger.Error("exception cases: a watched subject's check failed", "tenant", tenant, "kind", s.Kind, "id", s.ID, "error", err)
				failed = cmp.Or(failed, err)
			}
		}
		w.rescreen(ctx, tenant) // after the tenant's exception cases (the recheck of V2.155, L-d)
		w.sweepGate(ctx, tenant, subjects)
		w.reviewAfterScreening(ctx, tenant)
	}
	return failed
}

// done reports whether a subject needs no more checking: it no longer is, it was cancelled, or every timeline step of
// its view is achieved or not applicable and no case of it is open.
func (w *CaseWorker) done(ctx context.Context, tenant string, s evtapi.WatchedSubject, st standing) (bool, error) {
	if st.gone || st.cancelled {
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
