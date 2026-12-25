package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	eventing "go.idp.xyz/idp-bento-go/eventing"
	finapi "go.idp.xyz/idp-cargo/internal/contexts/fin/api"
)

// Posting instructions to the ERP (V2.163; 验收标准_阶段8_费用余下与后台作业.md 十一; the owner's thirty-ninth decision 3, 4):
// a subscriber has FIN write the instruction each of its events comes to, once per source; at each check the worker
// sends the instructions pending, oldest first, in the period FIN assigns, to the ERP and records its answer. The ERP
// is a port of the platform; a stub acknowledges everything until the real ERP is connected before the pilot. A
// subject without its posting key and an instruction without an open month to post in are the finance team's to-dos.

// ERP is the platform's port to the ERP: it posts an instruction (the same instruction again answers the same) and
// answers whether it was posted, with its reference, or refused, with the reason. An error is a failure to reach it:
// the instruction stays SENT and is sent again.
type ERP interface {
	Post(ctx context.Context, tenant string, in finapi.PostingInstruction) (ERPAnswer, error)
}

// ERPAnswer is the ERP's answer to an instruction.
type ERPAnswer struct {
	Posted    bool
	Reference string
	Reason    string
}

// StubERP acknowledges every instruction, its reference "STUB-" and the instruction's id (十一 4: the trial's stub), but
// one with a line under the posting key StubERPRejects, so that a refusal and its reissue can be tried too (V2.194).
type StubERP struct{}

// StubERPRejects is the posting key the stub refuses, as an ERP refuses an account it does not have.
const StubERPRejects = "STUB-REJECT"

func (StubERP) Post(_ context.Context, _ string, in finapi.PostingInstruction) (ERPAnswer, error) {
	for _, l := range in.Lines {
		if l.PostingKey == StubERPRejects {
			return ERPAnswer{Reason: "the ERP has no account " + StubERPRejects}, nil
		}
	}
	return ERPAnswer{Posted: true, Reference: "STUB-" + in.InstructionID}, nil
}

// postingsPerRound is how many instructions the worker sends a tenant at each check.
const postingsPerRound = 100

// subscribePostings: FIN writes the instruction of each of its events instructions come of.
func subscribePostings(fin finapi.PostingInstructions, now func() time.Time) subscription {
	const name = "fin.posting"
	return subscription{name: name, wants: func(e eventing.Envelope) bool {
		return e.Source == finapi.Source && slices.Contains(finapi.PostingEventTypes, string(e.Type)) && subjectOf(e) != ""
	}, handle: func(ctx context.Context, e eventing.Envelope) error {
		var p finapi.EventPayload
		if err := json.Unmarshal(e.Payload, &p); err != nil {
			return fmt.Errorf("the payload of %s: %w", e.ID, err)
		}
		_, err := fin.GeneratePostingInstructions(ctx, finapi.GeneratePostingInstructions{CommandID: commandOf(name, e), TenantID: e.Scope, ActorID: WorkerActor,
			EventType: string(e.Type), SubjectID: p.SubjectID, JobID: p.JobID, Version: p.Version, OccurredAt: now()})
		return ignore(err, finapi.ErrIdempotencyConflict) // handled before, at another time (as the other subscribers treat it)
	}}
}

// sendPostings sends the tenant's instructions SENT and not answered (an ERP not reached before) to the ERP again, in
// the month they were sent in, then those PENDING with an open month to post in, oldest first, and records the ERP's
// answers (十一之二 1). An instruction without an open month waits, and does not hold up the others (a to-do says so).
func (w *CaseWorker) sendPostings(ctx context.Context, tenant string) {
	if w.postings == nil || w.erp == nil {
		return
	}
	actor := w.as(ctx, tenant)
	for _, q := range []finapi.ListPostingInstructions{{TenantID: tenant, Status: finapi.PostingSent, Limit: postingsPerRound},
		{TenantID: tenant, Sendable: true, Limit: postingsPerRound}} {
		found, err := w.postings.ListPostingInstructions(actor, q)
		if err != nil {
			w.logger.Error("posting: the instructions were not read", "tenant", tenant, "status", q.Status, "error", err)
			return
		}
		for _, in := range found {
			if err = w.sendPosting(actor, tenant, in); err != nil {
				w.logger.Warn("posting: an instruction was not sent", "tenant", tenant, "instruction", in.InstructionID, "error", err)
				if errors.Is(err, errProviderDown) {
					return // the ERP is not reached: the tenant's round stops, and goes again at the next check (五之二 M4)
				}
			}
		}
	}
}

func (w *CaseWorker) sendPosting(ctx context.Context, tenant string, in finapi.PostingInstruction) error {
	sent := in
	if in.Status == finapi.PostingPending { // SENT already: posted again in its month, without the command
		var err error
		sent, err = w.postings.SendPostingInstruction(ctx, finapi.SendPostingInstruction{CommandID: "posting:send:" + in.InstructionID, TenantID: tenant,
			ActorID: WorkerActor, InstructionID: in.InstructionID, OccurredAt: w.now()})
		if errors.Is(err, finapi.ErrRejected) && strings.Contains(err.Error(), "FIN_NO_OPEN_PERIOD") {
			return nil // a month closed meanwhile: it waits for the next (the finance team's to-do)
		}
		if err != nil {
			return err
		}
	}
	answer, err := w.erp.Post(ctx, tenant, sent)
	if err != nil {
		return fmt.Errorf("the ERP: %w", err) // SENT: sent again at the next check
	}
	// an answer without its reference or reason is recorded as it came, said so (the recheck of V2.163, L-a)
	if answer.Posted && strings.TrimSpace(answer.Reference) == "" {
		answer.Reference = "the ERP named no reference"
	}
	if !answer.Posted && strings.TrimSpace(answer.Reason) == "" {
		answer.Reason = "the ERP gave no reason"
	}
	_, err = w.postings.AnswerPostingInstruction(ctx, finapi.AnswerPostingInstruction{CommandID: "posting:answer:" + in.InstructionID, TenantID: tenant,
		ActorID: WorkerActor, InstructionID: in.InstructionID, Acknowledged: answer.Posted, ERPReference: answer.Reference, Reason: answer.Reason,
		OccurredAt: w.now()})
	return err
}

// The finance team's posting to-dos (十一 2, 3; 十一之二 1).
const (
	ToDoPostingKeyMissing = "POSTING_KEY_MISSING"
	ToDoNoOpenPeriod      = "POSTING_NO_OPEN_PERIOD"
	ToDoPostingRejected   = "POSTING_REJECTED"
	ToDoPostingUnanswered = "POSTING_UNANSWERED" // V2.173 五之二 M3
)

// WorkbenchPostings is FIN's instructions and periods, as the to-dos read them.
type WorkbenchPostings interface {
	ListPostingInstructions(ctx context.Context, q finapi.ListPostingInstructions) ([]finapi.PostingInstruction, error)
	ListAccountingPeriods(ctx context.Context, q finapi.ListAccountingPeriods) ([]finapi.AccountingPeriod, error)
}

// WithPostings has the to-do lists show the legal entities whose instructions wait for a month to post in (V2.163).
func (w *Workbench) WithPostings(p WorkbenchPostings) *Workbench {
	w.postings = p
	return w
}

// postingToDos adds to the tenant-wide list of a person who reads FIN a legal entity whose pending instructions have no
// month open to post in (the finance manager opens the next month), and each instruction the ERP rejected (set right
// what it says, then issue it again). A person who may not read FIN is told FIN was left out (V2.179).
func (w *Workbench) postingToDos(r *reading, q ListToDos, add func(ToDo)) {
	if w.postings == nil || !r.can("FIN") {
		return
	}
	rejected, err := w.postings.ListPostingInstructions(r.ctx, finapi.ListPostingInstructions{TenantID: q.TenantID, ToReissue: true,
		Limit: postingsPerRound})
	if err != nil {
		r.failed("FIN", err)
		return
	}
	for _, in := range rejected {
		if in.Reissued {
			continue
		}
		add(ToDo{Module: "FIN", Kind: ToDoPostingRejected, Role: RoleFinance, Subject: in.InstructionID, Since: in.CreatedAt,
			Why: fmt.Sprintf("the ERP rejected posting instruction %s (%s %s, %s): %s; set it right and issue it again: until then the later "+
				"instructions count it as posted (a cancellation's reversal included), so the ERP is right only once it is issued again", in.InstructionID,
				in.Kind, in.SourceRef, in.BusinessDate, in.Reason),
			Where: "POST /v1/fin/posting-instructions/" + in.InstructionID + "/reissue"})
	}
	// sent and not answered for four hours: the ERP not reached, refusing the key, answering out of the contract or
	// PENDING for long (五之二 M3); the worker's log says why, by the instruction's id
	sent, err := w.postings.ListPostingInstructions(r.ctx, finapi.ListPostingInstructions{TenantID: q.TenantID, Status: finapi.PostingSent, Limit: postingsPerRound})
	if err != nil {
		r.failed("FIN", err)
		return
	}
	r.limit("sent posting instructions", len(sent), postingsPerRound)
	for _, in := range sent {
		if w.now().Sub(in.StatusAt) < finapi.PostingUnansweredAfter {
			continue
		}
		add(ToDo{Module: "FIN", Kind: ToDoPostingUnanswered, Role: RoleFinance, Subject: in.InstructionID, Since: in.StatusAt,
			Why: fmt.Sprintf("posting instruction %s (%s %s, %s) was sent to the ERP %s and has no answer: the worker sends it again at each check; "+
				"its log says why under the instruction's id (the ERP not reached, the key refused, an answer out of the contract, or PENDING)",
				in.InstructionID, in.Kind, in.SourceRef, in.BusinessDate, in.StatusAt.Format(time.RFC3339)),
			Where: "GET /v1/fin/posting-instructions/" + in.InstructionID})
	}
	pending, err := w.postings.ListPostingInstructions(r.ctx, finapi.ListPostingInstructions{TenantID: q.TenantID, WaitingForPeriod: true,
		Limit: postingsPerRound})
	if err != nil {
		r.failed("FIN", err)
		return
	}
	r.limit("pending posting instructions", len(pending), postingsPerRound)
	type waiting struct {
		months []string
		since  time.Time
	}
	byEntity := map[string]*waiting{}
	periods := map[string][]finapi.AccountingPeriod{}
	for _, in := range pending {
		ps, read := periods[in.LegalEntityID]
		if !read {
			if ps, err = w.postings.ListAccountingPeriods(r.ctx, finapi.ListAccountingPeriods{TenantID: q.TenantID, LegalEntityID: in.LegalEntityID}); err != nil {
				r.failed("FIN", err)
				return
			}
			periods[in.LegalEntityID] = ps
		}
		month := in.BusinessDate[:min(7, len(in.BusinessDate))]
		if slices.ContainsFunc(ps, func(p finapi.AccountingPeriod) bool { return p.State == finapi.PeriodOpen && p.Period >= month }) {
			continue // a month opened meanwhile: it is sent at the next check
		}
		x := byEntity[in.LegalEntityID]
		if x == nil {
			x = &waiting{since: in.CreatedAt}
			byEntity[in.LegalEntityID] = x
		}
		if !slices.Contains(x.months, month) {
			x.months = append(x.months, month)
		}
	}
	entities := make([]string, 0, len(byEntity))
	for e := range byEntity {
		entities = append(entities, e)
	}
	sort.Strings(entities)
	for _, e := range entities {
		x := byEntity[e]
		sort.Strings(x.months)
		add(ToDo{Module: "FIN", Kind: ToDoNoOpenPeriod, Role: RoleFinance, Subject: e, Since: x.since,
			Why: fmt.Sprintf("posting instructions of %s for %s wait: no accounting period is open for that month or after it; open the next month",
				e, strings.Join(x.months, ", ")),
			Where: "POST /v1/fin/legal-entities/" + e + "/accounting-periods"})
	}
}
