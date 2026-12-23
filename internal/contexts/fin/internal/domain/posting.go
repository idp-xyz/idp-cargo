package domain

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// Posting instructions (V2.163; 验收标准_阶段8_费用余下与后台作业.md 十一; the owner's thirty-ninth decision 3, 4): what FIN
// tells the ERP to post, by posting key, never by account, in the functional currency. The model (待会计确认; work in
// progress later):
//   - a debit note: receivable against deferred revenue; a credit note the other way;
//   - a creditor invoice matched (its lines are matched at once): deferred cost against payable; cancelled, the other way;
//   - a job's revenue recognition: its invoiced revenue and matched cost moved from deferred to each charge code's revenue
//     and cost keys, at its recognition date; what is invoiced or matched after, at the job's close, the difference;
//   - a pool's closing: what creditor invoices matched of its lines, to suspense against deferred cost (the ERP divides
//     it); a pool closed again, the difference.

// Posting kinds and sides.
const (
	PostingARInvoice   = "AR_INVOICE"
	PostingARCredit    = "AR_CREDIT"
	PostingAPMatch     = "AP_MATCH"
	PostingRecognition = "REVENUE_RECOGNITION"
	PostingPoolBalance = "POOL_BALANCE"
	Debit              = "DEBIT"
	Credit             = "CREDIT"
)

// The legal entity's posting subjects; a charge code's are RevenueSubject and CostSubject.
const (
	SubjectReceivable      = "@RECEIVABLE"
	SubjectPayable         = "@PAYABLE"
	SubjectSuspense        = "@SUSPENSE"
	SubjectDeferredRevenue = "@DEFERRED_REVENUE"
	SubjectDeferredCost    = "@DEFERRED_COST"
)

// RevenueSubject and CostSubject are a charge code's posting subjects, the code as FIN writes it (十一之二 4).
func RevenueSubject(code string) string { return "REVENUE:" + code }
func CostSubject(code string) string    { return "COST:" + code }

var (
	// ErrPostingKeyMissing refuses an instruction whose subjects have no posting key yet; the finance manager sets them.
	ErrPostingKeyMissing = errors.New("fin: FIN_POSTING_KEY_MISSING: a posting subject has no posting key; the finance manager sets it")
	// ErrNothingToPost answers a source that leaves nothing to post (no amount, or nothing new since the last).
	ErrNothingToPost = errors.New("fin: FIN_NOTHING_TO_POST")
)

// PostingLine is a line of an instruction: its subject, the key it posts to, the side, the amount in its currency and
// in the functional currency.
type PostingLine struct {
	Subject    string
	Key        string
	Side       string
	Amount     kernel.Money
	Functional int64
	Reference  string
}

// Postings accumulates what an instruction posts, by subject, signed in the functional currency (a debit positive);
// the amount in another currency is kept for a subject of one currency.
type Postings struct {
	functional map[string]int64
	original   map[string]kernel.Money
	reference  map[string]string
}

// Add posts a signed functional amount to a subject (a debit positive), with the original amount and a reference.
func (p *Postings) Add(subject string, functional int64, original kernel.Money, reference string) {
	if p.functional == nil {
		p.functional, p.original, p.reference = map[string]int64{}, map[string]kernel.Money{}, map[string]string{}
	}
	p.functional[subject] += functional
	if o, ok := p.original[subject]; !ok || o.Currency == original.Currency {
		p.original[subject] = kernel.Money{Currency: original.Currency, Minor: o.Minor + original.Minor}
	} else {
		p.original[subject] = kernel.Money{} // two currencies: only the functional amount
	}
	if reference != "" {
		p.reference[subject] = reference
	}
}

// Less takes away what earlier instructions posted, by subject (signed as Add).
func (p *Postings) Less(posted map[string]int64) {
	for subject, n := range posted {
		if p.functional == nil {
			p.functional, p.original, p.reference = map[string]int64{}, map[string]kernel.Money{}, map[string]string{}
		}
		p.functional[subject] -= n
		p.original[subject] = kernel.Money{}
	}
}

// Lines resolves the subjects' posting keys and answers the lines, subjects in order, the zero ones left out:
// ErrPostingKeyMissing names the subjects without a key, ErrNothingToPost answers no line; the lines balance.
func (p *Postings) Lines(keys map[string]string, functional kernel.CurrencyCode) ([]PostingLine, error) {
	subjects := make([]string, 0, len(p.functional))
	for s, n := range p.functional {
		if n != 0 {
			subjects = append(subjects, s)
		}
	}
	sort.Strings(subjects)
	var missing []string
	var out []PostingLine
	var balance int64
	for _, s := range subjects {
		key, ok := keys[s]
		if !ok || key == "" {
			missing = append(missing, s)
			continue
		}
		n := p.functional[s]
		balance += n
		side := Debit
		if n < 0 {
			side, n = Credit, -n
		}
		amount := p.original[s]
		if amount.Currency == "" || amount.Minor == 0 {
			amount = kernel.Money{Currency: functional, Minor: n}
		} else if amount.Minor < 0 {
			amount.Minor = -amount.Minor
		}
		out = append(out, PostingLine{Subject: s, Key: key, Side: side, Amount: amount, Functional: n, Reference: p.reference[s]})
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("%w: %s", ErrPostingKeyMissing, strings.Join(missing, ", "))
	}
	if len(out) == 0 {
		return nil, ErrNothingToPost
	}
	if balance != 0 {
		return nil, fmt.Errorf("%w: the instruction does not balance (%d)", ErrInvalid, balance)
	}
	for i := range out {
		out[i].Amount.Minor = abs(out[i].Amount.Minor)
	}
	return out, nil
}

func abs(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}

// NotePostings are a debit note's (receivable against deferred revenue) or a credit note's (the other way: its totals
// are negative, as Remaining sums them).
func NotePostings(n Note) Postings {
	var p Postings
	p.Add(SubjectReceivable, n.LocalTotal, kernel.Money{Currency: n.Currency, Minor: n.Total}, n.Number)
	p.Add(SubjectDeferredRevenue, -n.LocalTotal, kernel.Money{Currency: n.Currency, Minor: -n.Total}, n.Number)
	return p
}

// RecognitionPostings are a job's invoiced revenue (its sell sides' latest versions INVOICED) and matched cost (what
// the matches of its cost sides consume, once matched final or released) moved from deferred to each charge code's
// revenue and cost subjects; the matches are set (Matched) before.
func (j *FreightJob) RecognitionPostings() Postings {
	var p Postings
	for _, l := range j.state.Lines {
		if n := len(l.Sell); n > 0 && l.Sell[n-1].Status == StatusInvoiced {
			v := l.Sell[n-1]
			p.Add(RevenueSubject(l.ChargeCode), -v.Local, kernel.Money{Currency: v.Amount.Currency, Minor: -v.Amount.Minor}, "")
			p.Add(SubjectDeferredRevenue, v.Local, kernel.Money{Currency: v.Amount.Currency, Minor: v.Amount.Minor}, "")
		}
		// the cost is told once nothing more is to be invoiced of it: matched final or released
		if st := j.CostStatus(l.No); st == StatusMatched || st == StatusReleased {
			c := j.Consumed(l.No)
			p.Add(CostSubject(l.ChargeCode), c.Local, kernel.Money{}, "")
			p.Add(SubjectDeferredCost, -c.Local, kernel.Money{}, "")
		}
	}
	return p
}

// CreditorPostings are a matched creditor invoice's: deferred cost against payable, in the functional currency (the
// matches' amounts at the accounting rate), the invoice's own currency kept.
func CreditorPostings(c CreditorInvoiceState) Postings {
	var p Postings
	var amount, local int64
	for _, m := range c.Matches {
		amount, local = amount+m.Amount, local+m.Local
	}
	reference := c.SupplierInvoiceNo
	p.Add(SubjectDeferredCost, local, kernel.Money{Currency: c.Currency, Minor: amount}, reference)
	p.Add(SubjectPayable, -local, kernel.Money{Currency: c.Currency, Minor: -amount}, reference)
	return p
}

// PoolPostings are a pool's: what creditor invoices matched of its lines, to suspense against deferred cost; the
// matches are set (Matched) before.
func (p *ConsolCostPool) PoolPostings() Postings {
	var out Postings
	for _, l := range p.state.Lines {
		if n := p.Consumed(l.No).Local; n != 0 {
			out.Add(SubjectSuspense, n, kernel.Money{}, "")
			out.Add(SubjectDeferredCost, -n, kernel.Money{}, "")
		}
	}
	return out
}

// Reversed answers the postings turned the other way, the original amounts dropped.
func Reversed(posted map[string]int64) Postings {
	var p Postings
	for subject, n := range posted {
		p.Add(subject, -n, kernel.Money{}, "")
	}
	return p
}

// Accounting periods and instruction statuses.
const (
	PeriodOpen          = "OPEN"
	PeriodClosed        = "CLOSED"
	PostingPending      = "PENDING"
	PostingSent         = "SENT"
	PostingAcknowledged = "ACKNOWLEDGED"
	PostingRejected     = "REJECTED"
)

var (
	// ErrNoOpenPeriod answers an instruction whose business month and every month after it are not open: it waits.
	ErrNoOpenPeriod = errors.New("fin: FIN_NO_OPEN_PERIOD: no accounting period is open for the instruction's month or after it")
	// ErrPeriodClosed refuses a job reopened in a closed month (十一 1).
	ErrPeriodClosed = errors.New("fin: FIN_PERIOD_CLOSED: the accounting period is closed")
	periodPattern   = regexp.MustCompile(`^[0-9]{4}-(0[1-9]|1[0-2])$`)
	subjectPattern  = regexp.MustCompile(`(?s)^(@(RECEIVABLE|PAYABLE|SUSPENSE|DEFERRED_REVENUE|DEFERRED_COST)|(REVENUE|COST):.{1,64})$`)
	keyPattern      = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)
)

// ValidPeriod, ValidSubject and ValidKey check a period (YYYY-MM), a posting subject and a posting key.
func ValidPeriod(p string) bool  { return periodPattern.MatchString(p) }
func ValidSubject(s string) bool { return subjectPattern.MatchString(s) }
func ValidKey(k string) bool     { return keyPattern.MatchString(k) }

// AccountingPeriod is a legal entity's month, OPEN or CLOSED.
type AccountingPeriod struct {
	Period   string
	State    string
	OpenedBy string
	OpenedAt time.Time
	ClosedBy string
	ClosedAt time.Time
}

// PostingKeyVersion is a version of a subject's posting key.
type PostingKeyVersion struct {
	Subject string
	Version int
	Key     string
	SetBy   string
	SetAt   time.Time
}

// PostingInstruction is an instruction with its lines and its latest status.
type PostingInstruction struct {
	ID            string
	LegalEntityID string
	Kind          string
	SourceRef     string
	BusinessDate  string
	Currency      kernel.CurrencyCode
	CreatedAt     time.Time
	Lines         []PostingLine
	Status        string
	StatusNo      int
	StatusAt      time.Time // when the status was recorded (V2.173: an instruction SENT long ago is a to-do)
	Period        string
	ERPReference  string
	Reason        string
	Reissued      bool // a rejected instruction written again (十一之二 1)
}

// PostingPeriod is the period an instruction of a business date posts in (十一 3): its month when open, else the first
// open month after it; ErrNoOpenPeriod when there is none.
func PostingPeriod(periods []AccountingPeriod, businessDate string) (string, error) {
	if len(businessDate) < 7 || !ValidPeriod(businessDate[:7]) {
		return "", fmt.Errorf("%w: the business date %q", ErrInvalid, businessDate)
	}
	month := businessDate[:7]
	best := ""
	for _, p := range periods {
		if p.State == PeriodOpen && p.Period >= month && (best == "" || p.Period < best) {
			best = p.Period
		}
	}
	if best == "" {
		return "", fmt.Errorf("%w: %s", ErrNoOpenPeriod, month)
	}
	return best, nil
}

// LocalDate is the date in UTC+8 the platform tells business days in (待会计确认, as the recognition date).
func LocalDate(at time.Time) string {
	return at.In(time.FixedZone("UTC+8", 8*3600)).Format(time.DateOnly)
}
