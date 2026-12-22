package application

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	bentorepo "go.idp.xyz/idp-bento-go/repository"
	fin "go.idp.xyz/idp-cargo/internal/contexts/fin/internal/domain"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// Accounting periods, posting keys and posting instructions (V2.163; 验收标准_阶段8_费用余下与后台作业.md 十一).

// PostingStore keeps the periods, the keys and the instructions, in the caller's transaction.
type PostingStore interface {
	Periods(ctx context.Context, tenant fin.TenantID, entity string) ([]fin.AccountingPeriod, error)
	OpenPeriod(ctx context.Context, tenant fin.TenantID, entity, period, by string) error
	ClosePeriod(ctx context.Context, tenant fin.TenantID, entity, period, by string) (bool, error)
	AwaitingAnswer(ctx context.Context, tenant fin.TenantID, entity, period string) (int, error)
	Keys(ctx context.Context, tenant fin.TenantID, entity string) ([]fin.PostingKeyVersion, error)
	SetKey(ctx context.Context, tenant fin.TenantID, entity, subject, key, by string, at time.Time) (int, error)
	Exists(ctx context.Context, tenant fin.TenantID, kind, source string) (bool, error)
	Posted(ctx context.Context, tenant fin.TenantID, kind, base string) (map[string]int64, int, error)
	Insert(ctx context.Context, tenant fin.TenantID, in fin.PostingInstruction) (string, error)
	RecordStatus(ctx context.Context, tenant fin.TenantID, id string, no int, status, period, reference, reason string) error
	Instructions(ctx context.Context, tenant fin.TenantID, entity, status, pending string, limit int) ([]fin.PostingInstruction, error)
	Instruction(ctx context.Context, tenant fin.TenantID, id string) (fin.PostingInstruction, bool, error)
}

// noEvents is the aggregate of a command that records no event.
type noEvents struct{}

func (noEvents) Pending() []fin.Event { return nil }
func (noEvents) Acknowledge()         {}

// posting runs a command of the periods, keys or instructions: its receipt, then mutate in one transaction.
func (d Deps) posting(ctx context.Context, c Command, kind string, mutate func(context.Context) (Receipt, error)) (Receipt, error) {
	if d.Postings == nil || d.Policies == nil {
		return Receipt{}, ErrMissingDependency
	}
	hash, _, stored, replayed, err := d.begin(ctx, c)
	if err != nil || replayed {
		return stored, err
	}
	return d.write(ctx, c, hash, kind, func(txCtx context.Context) (Receipt, aggregate, error) {
		r, err := mutate(txCtx)
		return r, noEvents{}, err
	})
}

// OpenPeriod opens a legal entity's month (十一 1): the first any month, then the month after the latest.
func (d Deps) OpenPeriod(ctx context.Context, c Command, entity, period string) (Receipt, error) {
	if !fin.ValidPeriod(period) {
		return Receipt{}, fmt.Errorf("%w: the period %q is YYYY-MM", fin.ErrInvalid, period)
	}
	return d.posting(ctx, c, "AccountingPeriod", func(txCtx context.Context) (Receipt, error) {
		if _, err := d.policy(txCtx, c.Scope.TenantID, entity); err != nil {
			return Receipt{}, err
		}
		periods, err := d.Postings.Periods(txCtx, c.Scope.TenantID, entity)
		if err != nil {
			return Receipt{}, err
		}
		if n := len(periods); n > 0 {
			next, _ := time.Parse("2006-01", periods[n-1].Period)
			if want := next.AddDate(0, 1, 0).Format("2006-01"); period != want {
				return Receipt{}, fmt.Errorf("%w: the next period of %s is %s", fin.ErrInvalidTransition, entity, want)
			}
		} else if now := fin.LocalDate(c.OccurredAt)[:7]; period > now { // 十一之二 2: the first month is not ahead
			return Receipt{}, fmt.Errorf("%w: the first period %s is after the current month %s", fin.ErrInvalidTransition, period, now)
		}
		if err = d.Postings.OpenPeriod(txCtx, c.Scope.TenantID, entity, period, c.Scope.ActorID); err != nil {
			return Receipt{}, err
		}
		return Receipt{SubjectID: entity + "/" + period, NewRevision: 1}, nil
	})
}

// ClosePeriod closes an OPEN month of a legal entity once every month before it is closed and no instruction sent in
// it awaits the ERP's answer (十一 1). A closed month is never opened again.
func (d Deps) ClosePeriod(ctx context.Context, c Command, entity, period string) (Receipt, error) {
	return d.posting(ctx, c, "AccountingPeriod", func(txCtx context.Context) (Receipt, error) {
		periods, err := d.Postings.Periods(txCtx, c.Scope.TenantID, entity)
		if err != nil {
			return Receipt{}, err
		}
		for _, p := range periods {
			if p.Period < period && p.State == fin.PeriodOpen {
				return Receipt{}, fmt.Errorf("%w: %s of %s is open: the months are closed in order", fin.ErrInvalidTransition, p.Period, entity)
			}
		}
		waiting, err := d.Postings.AwaitingAnswer(txCtx, c.Scope.TenantID, entity, period)
		if err != nil {
			return Receipt{}, err
		}
		if waiting > 0 {
			return Receipt{}, fmt.Errorf("%w: %d instruction(s) sent in %s await the ERP's answer", fin.ErrInvalidTransition, waiting, period)
		}
		closed, err := d.Postings.ClosePeriod(txCtx, c.Scope.TenantID, entity, period, c.Scope.ActorID)
		if err != nil {
			return Receipt{}, err
		}
		if !closed {
			return Receipt{}, fmt.Errorf("%w: %s of %s is not open", fin.ErrInvalidTransition, period, entity)
		}
		return Receipt{SubjectID: entity + "/" + period, NewRevision: 2}, nil
	})
}

// SetPostingKey records the next version of a subject's posting key (十一 2): a charge code's revenue or cost key, or
// the legal entity's fixed ones.
func (d Deps) SetPostingKey(ctx context.Context, c Command, entity, subject, key string) (Receipt, error) {
	switch {
	case !fin.ValidSubject(subject):
		return Receipt{}, fmt.Errorf("%w: the posting subject %q (REVENUE: or COST: and a charge code, or @RECEIVABLE, @PAYABLE, @SUSPENSE, "+
			"@DEFERRED_REVENUE, @DEFERRED_COST)", fin.ErrInvalid, subject)
	case !fin.ValidKey(key):
		return Receipt{}, fmt.Errorf("%w: the posting key %q (letters, digits, dot, dash, underscore; 64 at most)", fin.ErrInvalid, key)
	}
	return d.posting(ctx, c, "PostingKey", func(txCtx context.Context) (Receipt, error) {
		if _, err := d.policy(txCtx, c.Scope.TenantID, entity); err != nil {
			return Receipt{}, err
		}
		n, err := d.Postings.SetKey(txCtx, c.Scope.TenantID, entity, subject, key, c.Scope.ActorID, c.OccurredAt)
		if err != nil {
			return Receipt{}, err
		}
		return Receipt{SubjectID: entity + "/" + subject, NewRevision: int64(n), Version: n}, nil
	})
}

// PostingEvent is a FIN event an instruction may come of: its type, subject, the job of a note and the version.
type PostingEvent struct {
	Type      string
	SubjectID string
	JobID     string
	Version   int
}

// The FIN events instructions come of.
const (
	eventNoteIssued        = "DebtorInvoiceIssued.v1"
	eventCreditIssued      = "CreditNoteIssued.v1"
	eventCreditorMatchedV1 = "CreditorInvoiceMatched.v1"
	eventCreditorCancelled = "CreditorInvoiceCancelled.v1"
	eventRecognized        = "RevenueRecognitionRecorded.v1"
	eventJobClosedV1       = "FreightJobClosed.v1"
	eventPoolClosedV1      = "ConsolCostPoolClosed.v1"
)

// PostingEvents are the FIN events GeneratePostings takes.
var PostingEvents = []string{eventNoteIssued, eventCreditIssued, eventCreditorMatchedV1, eventCreditorCancelled, eventRecognized, eventJobClosedV1,
	eventPoolClosedV1}

// GeneratePostings writes the instruction a FIN event comes to (十一 2), once per source: a debit or credit note's, a
// creditor invoice's as matched or cancelled, a job's recognition at its date or at its close, a pool's at its close.
// What earlier instructions of the job, the invoice or the pool posted is taken away, so that an event delivered again,
// late or out of order posts the difference once. A subject without its posting key refuses it (ErrPostingKeyMissing):
// the platform tries again once the finance manager has set the key. The receipt's notice names the instruction written.
func (d Deps) GeneratePostings(ctx context.Context, c Command, e PostingEvent) (Receipt, error) {
	return d.posting(ctx, c, "PostingInstruction", func(txCtx context.Context) (Receipt, error) {
		made, err := d.generate(txCtx, c.Scope.TenantID, e)
		if errors.Is(err, fin.ErrNothingToPost) {
			err = nil
		}
		return Receipt{SubjectID: e.SubjectID, NewRevision: 1, Notice: made}, err
	})
}

// draft is an instruction to write: what it posts, where from, and the legal entity's figures.
type draft struct {
	kind, source, date, entity string
	postings                   fin.Postings
	currency                   kernel.CurrencyCode
}

func (d Deps) generate(ctx context.Context, tenant fin.TenantID, e PostingEvent) (string, error) {
	var dr draft
	switch e.Type {
	case eventNoteIssued, eventCreditIssued:
		j, _, err := d.Jobs.Load(ctx, tenant, e.JobID)
		if err != nil {
			return "", err
		}
		st := j.State()
		for _, n := range st.Notes {
			if n.ID == e.SubjectID {
				kind := fin.PostingARInvoice
				if n.Kind == fin.KindCreditNote {
					kind = fin.PostingARCredit
				}
				dr = draft{kind: kind, source: "note:" + n.ID + ":issued", date: n.InvoiceDate.Format(time.DateOnly), entity: st.LegalEntityID,
					postings: fin.NotePostings(n), currency: st.FunctionalCurrency}
			}
		}
		if dr.kind == "" {
			return "", fmt.Errorf("%w: note %s of job %s", ErrUnknownSource, e.SubjectID, e.JobID)
		}
	case eventCreditorMatchedV1, eventCreditorCancelled:
		ci, _, err := d.Creditors.Load(ctx, tenant, e.SubjectID)
		if err != nil {
			return "", err
		}
		st := ci.State()
		p, err := d.policy(ctx, tenant, st.LegalEntityID)
		if err != nil {
			return "", err
		}
		// what the invoice posts as it stands: its matches, or nothing once cancelled
		var want fin.Postings
		date, end := st.InvoiceDate.Format(time.DateOnly), "matched"
		if st.State != fin.CreditorCancelled && len(st.Matches) > 0 {
			want = fin.CreditorPostings(st)
		}
		if e.Type == eventCreditorCancelled {
			date, end = fin.LocalDate(st.CancelledAt), "cancelled"
		}
		dr = draft{kind: fin.PostingAPMatch, source: "ap:" + st.InvoiceID + ":" + end, date: date, entity: st.LegalEntityID, postings: want,
			currency: p.State().FunctionalCurrency}
		if err = d.less(ctx, tenant, &dr, "ap:"+st.InvoiceID); err != nil {
			return "", err
		}
	case eventRecognized, eventJobClosedV1:
		j, _, err := d.Jobs.Load(ctx, tenant, e.SubjectID)
		if err != nil {
			return "", err
		}
		if err = d.matched(ctx, tenant, fin.TargetJobCost, e.SubjectID, j.Matched); err != nil {
			return "", err
		}
		st := j.State()
		r, ok := j.Recognition()
		if !ok {
			return "", fmt.Errorf("%w: job %s has no recognition date", fin.ErrNothingToPost, e.SubjectID)
		}
		source, date := "job:"+st.JobID+":R"+strconv.Itoa(e.Version), r.On
		if e.Type == eventJobClosedV1 {
			if e.Version < 1 || e.Version > len(st.Closures) {
				return "", fmt.Errorf("%w: closure %d of job %s", ErrUnknownSource, e.Version, st.JobID)
			}
			source, date = "job:"+st.JobID+":C"+strconv.Itoa(e.Version), fin.LocalDate(st.Closures[e.Version-1].At)
			if date < r.On {
				date = r.On
			}
		}
		dr = draft{kind: fin.PostingRecognition, source: source, date: date, entity: st.LegalEntityID, postings: j.RecognitionPostings(),
			currency: st.FunctionalCurrency}
		if err = d.less(ctx, tenant, &dr, "job:"+st.JobID); err != nil {
			return "", err
		}
	case eventPoolClosedV1:
		pool, _, err := d.Pools.Load(ctx, tenant, e.SubjectID)
		if err != nil {
			return "", err
		}
		if err = d.matched(ctx, tenant, fin.TargetPoolCost, e.SubjectID, pool.Matched); err != nil {
			return "", err
		}
		st := pool.State()
		if e.Version < 1 || e.Version > len(st.Closures) {
			return "", fmt.Errorf("%w: closure %d of pool %s", ErrUnknownSource, e.Version, st.PoolID)
		}
		dr = draft{kind: fin.PostingPoolBalance, source: "pool:" + st.PoolID + ":C" + strconv.Itoa(e.Version), date: fin.LocalDate(st.Closures[e.Version-1].At),
			entity: st.LegalEntityID, postings: pool.PoolPostings(), currency: st.FunctionalCurrency}
		if err = d.less(ctx, tenant, &dr, "pool:"+st.PoolID); err != nil {
			return "", err
		}
	default:
		return "", fmt.Errorf("%w: FIN posts nothing of %s", fin.ErrNothingToPost, e.Type)
	}
	if done, err := d.Postings.Exists(ctx, tenant, dr.kind, dr.source); err != nil || done {
		return "", err
	}
	keys, err := d.Postings.Keys(ctx, tenant, dr.entity)
	if err != nil {
		return "", err
	}
	byKey := map[string]string{}
	for _, k := range keys {
		byKey[k.Subject] = k.Key
	}
	lines, err := dr.postings.Lines(byKey, dr.currency)
	if err != nil {
		return "", fmt.Errorf("%w (%s %s)", err, dr.kind, dr.source)
	}
	return d.Postings.Insert(ctx, tenant, fin.PostingInstruction{LegalEntityID: dr.entity, Kind: dr.kind, SourceRef: dr.source, BusinessDate: dr.date,
		Currency: dr.currency, Lines: lines})
}

// less takes away what the instructions of the draft's kind and base posted before (unless the draft's own source is
// written already, which the caller then skips).
func (d Deps) less(ctx context.Context, tenant fin.TenantID, dr *draft, base string) error {
	if done, err := d.Postings.Exists(ctx, tenant, dr.kind, dr.source); err != nil || done {
		return err
	}
	posted, _, err := d.Postings.Posted(ctx, tenant, dr.kind, base)
	if err != nil {
		return err
	}
	dr.postings.Less(posted)
	return nil
}

// SendPosting assigns an instruction PENDING (or SENT and not answered) the period it posts in (十一 3) and records it
// SENT: its business month when open, else the first open month after it; ErrNoOpenPeriod while there is none. An
// instruction SENT already keeps its period. It answers the instruction as sent.
func (d Deps) SendPosting(ctx context.Context, c Command, id string) (fin.PostingInstruction, error) {
	var out fin.PostingInstruction
	_, err := d.posting(ctx, c, "PostingInstruction", func(txCtx context.Context) (Receipt, error) {
		in, found, err := d.Postings.Instruction(txCtx, c.Scope.TenantID, id)
		switch {
		case err != nil:
			return Receipt{}, err
		case !found:
			return Receipt{}, fmt.Errorf("%w: posting instruction %s", bentorepo.ErrNotFound, id)
		case in.Status == fin.PostingSent:
			out = in
			return Receipt{SubjectID: id, NewRevision: int64(in.StatusNo)}, nil
		case in.Status != fin.PostingPending:
			return Receipt{}, fmt.Errorf("%w: instruction %s is %s", fin.ErrInvalidTransition, id, in.Status)
		}
		periods, err := d.Postings.Periods(txCtx, c.Scope.TenantID, in.LegalEntityID)
		if err != nil {
			return Receipt{}, err
		}
		if in.Period, err = fin.PostingPeriod(periods, in.BusinessDate); err != nil {
			return Receipt{}, err
		}
		if err = d.Postings.RecordStatus(txCtx, c.Scope.TenantID, id, in.StatusNo+1, fin.PostingSent, in.Period, "", ""); err != nil {
			return Receipt{}, err
		}
		in.Status, in.StatusNo = fin.PostingSent, in.StatusNo+1
		out = in
		return Receipt{SubjectID: id, NewRevision: int64(in.StatusNo)}, nil
	})
	if err != nil {
		return fin.PostingInstruction{}, err
	}
	if out.ID == "" { // a replay: the instruction as it stands
		var found bool
		err = d.read(ctx, func(txCtx context.Context) (err error) {
			out, found, err = d.Postings.Instruction(txCtx, c.Scope.TenantID, id)
			return err
		})
		if err == nil && !found {
			err = fmt.Errorf("%w: posting instruction %s", bentorepo.ErrNotFound, id)
		}
	}
	return out, err
}

// AnswerPosting records the ERP's answer to an instruction SENT: ACKNOWLEDGED with its reference, or REJECTED with the
// reason. An answer the instruction holds already is done.
func (d Deps) AnswerPosting(ctx context.Context, c Command, id string, acknowledged bool, reference, reason string) (Receipt, error) {
	reference, reason = strings.TrimSpace(reference), strings.TrimSpace(reason)
	status := fin.PostingAcknowledged
	switch {
	case acknowledged && reference == "":
		return Receipt{}, fmt.Errorf("%w: an acknowledgement names the ERP's reference", fin.ErrInvalid)
	case !acknowledged && reason == "":
		return Receipt{}, fmt.Errorf("%w: a rejection names the ERP's reason", fin.ErrInvalid)
	case !acknowledged:
		status, reference = fin.PostingRejected, ""
	default:
		reason = ""
	}
	return d.posting(ctx, c, "PostingInstruction", func(txCtx context.Context) (Receipt, error) {
		in, found, err := d.Postings.Instruction(txCtx, c.Scope.TenantID, id)
		switch {
		case err != nil:
			return Receipt{}, err
		case !found:
			return Receipt{}, fmt.Errorf("%w: posting instruction %s", bentorepo.ErrNotFound, id)
		case in.Status == status:
			return Receipt{SubjectID: id, NewRevision: int64(in.StatusNo)}, nil
		case in.Status != fin.PostingSent:
			return Receipt{}, fmt.Errorf("%w: instruction %s is %s", fin.ErrInvalidTransition, id, in.Status)
		}
		if err = d.Postings.RecordStatus(txCtx, c.Scope.TenantID, id, in.StatusNo+1, status, in.Period, reference, reason); err != nil {
			return Receipt{}, err
		}
		return Receipt{SubjectID: id, NewRevision: int64(in.StatusNo + 1)}, nil
	})
}

// reopenable refuses reopening a closed job whose close fell in a closed month of its legal entity (十一 1); the
// database checks it again under the lock of the legal entity's periods (十一之二 2).
func (d Deps) reopenable(ctx context.Context, tenant fin.TenantID, j *fin.FreightJob) error {
	st := j.State()
	if d.Postings == nil || st.State != fin.JobClosed || len(st.Closures) == 0 {
		return nil // a job not closed: the domain answers it
	}
	month := fin.LocalDate(st.Closures[len(st.Closures)-1].At)[:7]
	if closed, err := d.monthClosed(ctx, tenant, st.LegalEntityID, month); err != nil || closed {
		if err == nil {
			err = fmt.Errorf("%w: job %s was closed in %s, which is closed: post the change in an open month instead", fin.ErrPeriodClosed, st.JobID, month)
		}
		return err
	}
	return nil
}

// closableIn refuses closing a job in a closed month of its legal entity (十一之二 2): it could not be reopened.
func (d Deps) closableIn(ctx context.Context, tenant fin.TenantID, j *fin.FreightJob, at time.Time) error {
	if d.Postings == nil {
		return nil
	}
	month := fin.LocalDate(at)[:7]
	if closed, err := d.monthClosed(ctx, tenant, j.State().LegalEntityID, month); err != nil || closed {
		if err == nil {
			err = fmt.Errorf("%w: %s is closed: a job is closed in an open month", fin.ErrPeriodClosed, month)
		}
		return err
	}
	return nil
}

func (d Deps) monthClosed(ctx context.Context, tenant fin.TenantID, entity, month string) (bool, error) {
	periods, err := d.Postings.Periods(ctx, tenant, entity)
	if err != nil {
		return false, err
	}
	for _, p := range periods {
		if p.Period == month && p.State == fin.PeriodClosed {
			return true, nil
		}
	}
	return false, nil
}

// ReissuePosting writes again, once, an instruction the ERP rejected (十一之二 1): the same kind, date and amounts by
// subject, under the subjects' keys now, its source the rejected one's and ":re" with a number; the rejected one stays as
// it is. Until then the rejected one counts as posted in the later differences, so the reissue completes them.
// The receipt's notice names the new instruction.
func (d Deps) ReissuePosting(ctx context.Context, c Command, id string) (Receipt, error) {
	return d.posting(ctx, c, "PostingInstruction", func(txCtx context.Context) (Receipt, error) {
		in, found, err := d.Postings.Instruction(txCtx, c.Scope.TenantID, id)
		switch {
		case err != nil:
			return Receipt{}, err
		case !found:
			return Receipt{}, fmt.Errorf("%w: posting instruction %s", bentorepo.ErrNotFound, id)
		case in.Status != fin.PostingRejected:
			return Receipt{}, fmt.Errorf("%w: instruction %s is %s; only a rejected one is issued again", fin.ErrInvalidTransition, id, in.Status)
		case in.Reissued: // once: its reissue counts in its place (十一之二 1); a reissue rejected is issued again in turn
			return Receipt{}, fmt.Errorf("%w: instruction %s was issued again already", fin.ErrInvalidTransition, id)
		}
		source := ""
		for n := 1; ; n++ {
			source = in.SourceRef + ":re" + strconv.Itoa(n)
			done, err := d.Postings.Exists(txCtx, c.Scope.TenantID, in.Kind, source)
			if err != nil {
				return Receipt{}, err
			}
			if !done {
				break
			}
		}
		keys, err := d.Postings.Keys(txCtx, c.Scope.TenantID, in.LegalEntityID)
		if err != nil {
			return Receipt{}, err
		}
		byKey := map[string]string{}
		for _, k := range keys {
			byKey[k.Subject] = k.Key
		}
		var p fin.Postings
		for _, l := range in.Lines {
			n := l.Functional
			amount := l.Amount
			if l.Side == fin.Credit {
				n, amount.Minor = -n, -amount.Minor
			}
			p.Add(l.Subject, n, amount, l.Reference)
		}
		lines, err := p.Lines(byKey, in.Currency)
		if err != nil {
			return Receipt{}, err
		}
		made, err := d.Postings.Insert(txCtx, c.Scope.TenantID, fin.PostingInstruction{LegalEntityID: in.LegalEntityID, Kind: in.Kind, SourceRef: source,
			BusinessDate: in.BusinessDate, Currency: in.Currency, Lines: lines})
		if err != nil {
			return Receipt{}, err
		}
		return Receipt{SubjectID: id, NewRevision: 1, Notice: made}, nil
	})
}
