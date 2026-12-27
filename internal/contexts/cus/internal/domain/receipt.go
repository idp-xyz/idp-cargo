package domain

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Customs' receipts, their checks and the release evidence (V2.150; 验收标准_阶段7_报关与舱单.md 六 V2.150, 十一). A
// case's receipts are of its declarations' hand-overs (a broker case) or of the case itself (an exporter's); what they
// say moves a hand-over only once verified and not disputed. The database holds the same rules where it can
// (cus/000003).

type (
	ReceiptKind   string
	ReceiptSource string
	CheckOutcome  string
	ReceiptStatus string
	ReleaseStatus string
)

const (
	ReceiptAccepted           ReceiptKind = "ACCEPTED"
	ReceiptRejected           ReceiptKind = "REJECTED"
	ReceiptInspection         ReceiptKind = "INSPECTION"
	ReceiptHeld               ReceiptKind = "HELD"
	ReceiptReleased           ReceiptKind = "RELEASED"
	ReceiptCleared            ReceiptKind = "CLEARED"
	ReceiptAmendmentApproved  ReceiptKind = "AMENDMENT_APPROVED"
	ReceiptAmendmentRefused   ReceiptKind = "AMENDMENT_REFUSED"
	ReceiptWithdrawalApproved ReceiptKind = "WITHDRAWAL_APPROVED"

	SourceBroker         ReceiptSource = "BROKER"          // forwarded by the case's broker
	SourceCarrier        ReceiptSource = "CARRIER"         // forwarded by the carrier
	SourceOfficialUpload ReceiptSource = "OFFICIAL_UPLOAD" // customs' own document, uploaded by a person
	SourceCustomer       ReceiptSource = "CUSTOMER"        // what the customer says: recorded, never verified

	CheckVerified   CheckOutcome = "VERIFIED"
	CheckNotMatched CheckOutcome = "NOT_MATCHED"
	CheckDisputed   CheckOutcome = "DISPUTED"

	ReceiptPending      ReceiptStatus = "PENDING" // waiting for a second person
	ReceiptVerified     ReceiptStatus = "VERIFIED"
	ReceiptNotMatched   ReceiptStatus = "NOT_MATCHED"
	ReceiptDisputed     ReceiptStatus = "DISPUTED"
	ReceiptUnverifiable ReceiptStatus = "UNVERIFIABLE" // the customer's word

	ReleaseReleased ReleaseStatus = "RELEASED"
	ReleaseRevoked  ReleaseStatus = "REVOKED"

	// A filing's status, from the receipts that count: handed over and no receipt yet (SUBMITTED), then the highest of
	// accepted, released and cleared; or returned by a rejection or a withdrawal.
	FilingSubmitted = "SUBMITTED"
	FilingAccepted  = "ACCEPTED"
	FilingReleased  = "RELEASED"
	FilingCleared   = "CLEARED"
	FilingRejected  = "REJECTED"
	FilingWithdrawn = "WITHDRAWN"

	// A case's status as its receipts make it (never stored): every declaration (withdrawn ones aside) released, none
	// held; every one cleared.
	CaseReleased CaseStatus = "RELEASED"
	CaseCleared  CaseStatus = "CLEARED"

	EventReceiptRecorded = "CustomsReceiptRecorded.v1"
	EventReceiptVerified = "CustomsReceiptVerified.v1"
	EventReceiptDisputed = "CustomsReceiptDisputed.v1"
	EventReleaseIssued   = "CustomsReleaseIssued.v1"
	EventReleaseRevoked  = "CustomsReleaseRevoked.v1"
)

var (
	ErrInvalidReceipt    = errors.New("cus: CUS_RECEIPT_INVALID: invalid customs receipt")
	ErrReceiptSource     = errors.New("cus: CUS_RECEIPT_SOURCE: a broker case's receipt names a hand-over of its declarations (not blocked or failed); an exporter's case takes an official document uploaded or the customer's word")
	ErrNumbersDoNotMatch = errors.New("cus: CUS_NUMBERS_DO_NOT_MATCH: the receipt's numbers are not those of its hand-over")
	ErrSecondPerson      = errors.New("cus: CUS_SECOND_PERSON_REQUIRED: a release, an inspection, a hold and an official document uploaded are verified by another person than who recorded them")
	ErrReceiptChecked    = errors.New("cus: CUS_RECEIPT_CHECKED: the receipt does not take that check (verified or disputed already, or the customer's word)")
	ErrReceiptActedOn    = errors.New("cus: CUS_RECEIPT_ACTED_ON: the receipt returned its hand-over and is not disputed; hand the declaration over again")
	ErrCaseFiled         = errors.New("cus: CUS_CASE_FILED: the case was handed over or has receipts; it is not cancelled")
	ErrReceiptIDTaken    = errors.New("cus: CUS_RECEIPT_ID_TAKEN: another receipt has the id")
	ErrMessageRecorded   = errors.New("cus: CUS_MESSAGE_RECORDED: the source's message number is that of a receipt, not disputed, that says something else")
	ErrAnswered          = errors.New("cus: CUS_ANSWERED_BY_CUSTOMS: customs answered the hand-over (it has receipts); it is not failed nor found not received")

	declarationNo = regexp.MustCompile(`^[0-9]{18}$`)
	unifiedNo     = regexp.MustCompile(`^[0-9A-Z]{1,32}$`)
	receiptKinds  = []ReceiptKind{ReceiptAccepted, ReceiptRejected, ReceiptInspection, ReceiptHeld, ReceiptReleased, ReceiptCleared,
		ReceiptAmendmentApproved, ReceiptAmendmentRefused, ReceiptWithdrawalApproved}
	receiptSources = []ReceiptSource{SourceBroker, SourceCarrier, SourceOfficialUpload, SourceCustomer}
)

const maxCheckText = 1000

// ReceiptCheck is a check of a receipt: verified, the numbers not matching (at recording), or disputed.
type ReceiptCheck struct {
	No        int
	Outcome   CheckOutcome
	Reason    string
	By        string
	At        time.Time
	EnteredAt time.Time
}

// CustomsReceipt is what customs answered, as it reached the forwarder: of a hand-over (DeclarationID, SubmissionID)
// or of an exporter's case.
type CustomsReceipt struct {
	ReceiptID      string
	CaseID         string
	DeclarationID  string
	SubmissionID   string
	Kind           ReceiptKind
	Source         ReceiptSource
	MessageID      string
	CustomsAt      time.Time
	UnifiedNo      string
	DeclarationNo  string
	BillNo         string
	EvidenceRef    string
	EvidenceSHA256 string
	Reason         string
	RecordedBy     string
	ReceivedAt     time.Time
	EnteredAt      time.Time
	Checks         []ReceiptCheck
}

// Status is the receipt's last check, PENDING with none, UNVERIFIABLE for the customer's word.
func (r CustomsReceipt) Status() ReceiptStatus {
	if r.Source == SourceCustomer {
		return ReceiptUnverifiable
	}
	if n := len(r.Checks); n > 0 {
		return ReceiptStatus(r.Checks[n-1].Outcome)
	}
	return ReceiptPending
}

// Counts reports whether the receipt moves what it says: verified and not disputed.
func (r CustomsReceipt) Counts() bool { return r.Status() == ReceiptVerified }

// SecondPerson reports whether another person than who recorded it verifies the receipt: a release, an inspection, a
// hold, and any official document uploaded (the owner's thirty-third decision 3).
func (r CustomsReceipt) SecondPerson() bool {
	return r.Source == SourceOfficialUpload || r.Kind == ReceiptReleased || r.Kind == ReceiptInspection || r.Kind == ReceiptHeld
}

// Revision is the receipt's revision: 1, and one more for each check.
func (r CustomsReceipt) Revision() int64 { return int64(1 + len(r.Checks)) }

func (r CustomsReceipt) lastAt() time.Time {
	if n := len(r.Checks); n > 0 {
		return r.Checks[n-1].At
	}
	return r.ReceivedAt
}

func (r CustomsReceipt) valid() error {
	switch {
	case !identifier.MatchString(r.ReceiptID):
		return fmt.Errorf("%w: receipt id %q is 1-64 letters, digits, '.', '_', ':' or '-'", ErrInvalidReceipt, r.ReceiptID)
	case !slices.Contains(receiptKinds, r.Kind):
		return fmt.Errorf("%w: kind %q", ErrInvalidReceipt, r.Kind)
	case !slices.Contains(receiptSources, r.Source):
		return fmt.Errorf("%w: source %q", ErrInvalidReceipt, r.Source)
	case blank(r.MessageID) || utf8.RuneCountInString(r.MessageID) > 128:
		return fmt.Errorf("%w: the source's message number, in at most 128 characters", ErrInvalidReceipt)
	case r.CustomsAt.IsZero() || blank(r.RecordedBy):
		return fmt.Errorf("%w: customs' time on the receipt, and who records it", ErrInvalidReceipt)
	case r.UnifiedNo != "" && !unifiedNo.MatchString(r.UnifiedNo):
		return fmt.Errorf("%w: unified number %q is 1-32 capital letters or digits", ErrInvalidReceipt, r.UnifiedNo)
	case r.DeclarationNo != "" && !declarationNo.MatchString(r.DeclarationNo):
		return fmt.Errorf("%w: declaration number %q is 18 digits", ErrInvalidReceipt, r.DeclarationNo)
	case r.Kind == ReceiptAccepted && r.DeclarationNo == "":
		return fmt.Errorf("%w: an acceptance states the declaration's 18-digit number", ErrInvalidReceipt)
	case (r.Kind == ReceiptRejected || r.Kind == ReceiptAmendmentRefused) && r.Reason == "":
		return fmt.Errorf("%w: a rejection or a refused amendment states customs' reason", ErrInvalidReceipt)
	case r.Source != SourceCustomer && (r.EvidenceRef == "" || !digest.MatchString(r.EvidenceSHA256)):
		return fmt.Errorf("%w: a receipt names its evidence and the file's digest (64 lower-case hex characters); only the customer's word may have none", ErrInvalidReceipt)
	case r.Source == SourceCustomer && r.EvidenceSHA256 != "" && !digest.MatchString(r.EvidenceSHA256):
		return fmt.Errorf("%w: the evidence's digest is 64 lower-case hex characters", ErrInvalidReceipt)
	case (r.Source == SourceBroker || r.Source == SourceCarrier) && r.BillNo == "":
		return fmt.Errorf("%w: a receipt forwarded by the broker or the carrier states the bill number", ErrInvalidReceipt)
	case utf8.RuneCountInString(r.BillNo) > 64, utf8.RuneCountInString(r.EvidenceRef) > 200, utf8.RuneCountInString(r.Reason) > maxText:
		return fmt.Errorf("%w: the bill number in at most 64 characters, the evidence in 200, the reason in %d", ErrInvalidReceipt, maxText)
	}
	return nil
}

func trimmed(r CustomsReceipt) CustomsReceipt {
	r.ReceiptID, r.SubmissionID, r.MessageID = strings.TrimSpace(r.ReceiptID), strings.TrimSpace(r.SubmissionID), strings.TrimSpace(r.MessageID)
	r.UnifiedNo, r.DeclarationNo = strings.ToUpper(strings.TrimSpace(r.UnifiedNo)), strings.TrimSpace(r.DeclarationNo)
	r.BillNo, r.EvidenceRef, r.Reason = strings.TrimSpace(r.BillNo), strings.TrimSpace(r.EvidenceRef), strings.TrimSpace(r.Reason)
	r.CustomsAt = r.CustomsAt.UTC()
	return r
}

// ReleaseEvidence is a version of a shipment's customs release evidence: released, on the receipts that released its
// declarations (or its exporter's case), or revoked, on the receipt that took the release back, with its reason. The
// shipment is the house: one house document per shipment.
type ReleaseEvidence struct {
	Version            int
	CaseID             string
	Status             ReleaseStatus
	Level              Level
	ReceiptIDs         []string
	SubmissionID       string // a revoked version's: the hand-over that took it back (十二 1)
	DeclarationNumbers []string
	Reason             string
	IssuedBy           string
	IssuedAt           time.Time
	EnteredAt          time.Time
}

// ReleaseInForce answers a shipment's release evidence in force: its last version, when released.
func ReleaseInForce(versions []ReleaseEvidence) (ReleaseEvidence, bool) {
	if n := len(versions); n > 0 && versions[n-1].Status == ReleaseReleased {
		return versions[n-1], true
	}
	return ReleaseEvidence{}, false
}

// FilingState is what the receipts that count make of a filing: a hand-over, or an exporter's case's declaration number.
type FilingState struct {
	SubmissionID  string
	Status        string // "" when nothing was filed or answered
	Held          bool
	HeldBy        string // the hold or inspection not lifted
	DeclarationNo string
	UnifiedNo     string
	ReleasedBy    string // the release or clearance it rests on
	Amendment     string // the last answer to an amendment, if any
}

func rank(status string) int {
	return map[string]int{FilingAccepted: 1, FilingReleased: 2, FilingCleared: 3}[status]
}

// Clearance is a case's receipts and its shipment's release evidence, with the case's declarations they are of.
type Clearance struct {
	c              CaseState
	decls          []*Declaration
	receipts       []CustomsReceipt
	releases       []ReleaseEvidence
	storedReceipts int
	storedChecks   map[string]int
	storedReleases int
	changedDecls   []*Declaration
	pending        []Event
}

// RestoreClearance assembles a case's clearance from what is stored: the case, its declarations, its receipts with
// their checks (in the order recorded) and its shipment's release evidence.
func RestoreClearance(c CaseState, decls []*Declaration, receipts []CustomsReceipt, releases []ReleaseEvidence) *Clearance {
	cl := &Clearance{c: c, decls: slices.Clone(decls), receipts: slices.Clone(receipts), releases: slices.Clone(releases),
		storedReceipts: len(receipts), storedChecks: map[string]int{}, storedReleases: len(releases)}
	for i := range cl.receipts {
		cl.receipts[i].Checks = slices.Clone(cl.receipts[i].Checks)
		cl.storedChecks[cl.receipts[i].ReceiptID] = len(cl.receipts[i].Checks)
	}
	return cl
}

// Case answers the case.
func (cl *Clearance) Case() CaseState { return cl.c }

// Receipts answers the case's receipts.
func (cl *Clearance) Receipts() []CustomsReceipt { return slices.Clone(cl.receipts) }

// Releases answers the shipment's release evidence, every version.
func (cl *Clearance) Releases() []ReleaseEvidence { return slices.Clone(cl.releases) }

// Receipt answers a receipt of the case.
func (cl *Clearance) Receipt(id string) (CustomsReceipt, bool) {
	if i := cl.index(id); i >= 0 {
		return cl.receipts[i], true
	}
	return CustomsReceipt{}, false
}

// Recorded answers the receipt already recorded of r's message, if any: the same message again is its first receipt; one
// that says something else under its number is refused (ErrMessageRecorded); a disputed one is recorded again (the review
// of V2.192, H2).
func (cl *Clearance) Recorded(r CustomsReceipt) (CustomsReceipt, bool, error) {
	return ofMessage(cl.receipts, r)
}

func ofMessage(receipts []CustomsReceipt, r CustomsReceipt) (CustomsReceipt, bool, error) {
	r = trimmed(r)
	for _, e := range receipts {
		if e.Source != r.Source || e.MessageID != r.MessageID || e.Status() == ReceiptDisputed {
			continue
		}
		if !e.says(r) {
			return CustomsReceipt{}, false, fmt.Errorf("%w: receipt %s, %s of %s", ErrMessageRecorded, e.ReceiptID, e.Kind, e.CustomsAt.Format(time.RFC3339))
		}
		return e, true, nil
	}
	return CustomsReceipt{}, false, nil
}

// says reports whether two receipts say the same of customs: the kind, the hand-over, customs' time (to the microsecond
// it is kept at), the numbers and the reason. The file is not compared: a mail saved twice makes two.
func (r CustomsReceipt) says(o CustomsReceipt) bool {
	return r.Kind == o.Kind && r.SubmissionID == o.SubmissionID && r.CustomsAt.Truncate(time.Microsecond).Equal(o.CustomsAt.Truncate(time.Microsecond)) &&
		r.UnifiedNo == o.UnifiedNo && r.DeclarationNo == o.DeclarationNo && sameBill(r.BillNo, o.BillNo) && r.Reason == o.Reason
}

func (cl *Clearance) index(id string) int {
	return slices.IndexFunc(cl.receipts, func(r CustomsReceipt) bool { return r.ReceiptID == id })
}

// Filed reports whether the case was handed over (a hand-over the broker may hold, or returned) or has receipts: it is
// then not cancelled (三 1: before it is filed).
func (cl *Clearance) Filed() bool {
	if len(cl.receipts) > 0 {
		return true
	}
	for _, d := range cl.decls {
		for _, s := range d.state.Submissions {
			if s.Status.Live() || s.Status == SubmissionReturned {
				return true
			}
		}
	}
	return false
}

// Declared reports whether customs has the shipment's export declaration, as far as the forwarder knows (V2.201;
// 验收标准_阶段12_试点准备.md 九 3; Order 172, article 30: its house manifest is then changed by application only): a receipt not
// disputed that says so, checked already or not (a customer's word too, on the strict side), other than a rejection or a
// withdrawal approved, and none of these since: the hand-over it is of still with the broker, or, of an exporter's case, no
// return that counts of the same number at or after it. cargo_cus.export_declared (cus/000009) reads the same.
func (cl *Clearance) Declared() bool {
	if cl.c.Status == CaseCancelled {
		return false
	}
	returns := func(r CustomsReceipt) bool { return r.Kind == ReceiptRejected || r.Kind == ReceiptWithdrawalApproved }
	return slices.ContainsFunc(cl.receipts, func(r CustomsReceipt) bool {
		if returns(r) || r.Status() == ReceiptDisputed {
			return false
		}
		if r.SubmissionID != "" {
			f, ok := cl.filingOf(r.SubmissionID)
			return ok && f.sub.Status.Live()
		}
		return !slices.ContainsFunc(cl.receipts, func(e CustomsReceipt) bool {
			return returns(e) && e.Counts() && (r.DeclarationNo == "" || e.DeclarationNo == r.DeclarationNo) && !e.CustomsAt.Before(r.CustomsAt)
		})
	})
}

// WithBroker reports whether a declaration of the case is with the broker: handed over, neither failed nor returned. Whether
// it is with customs already the broker knows.
func (cl *Clearance) WithBroker() bool {
	return slices.ContainsFunc(cl.decls, func(d *Declaration) bool {
		return slices.ContainsFunc(d.state.Submissions, func(s Submission) bool { return s.Status.Live() })
	})
}

// filing is a hand-over a receipt may be of: one of the case's declarations', neither blocked nor failed.
type filing struct {
	decl *Declaration
	sub  Submission
	bill string
}

func (cl *Clearance) filingOf(submission string) (filing, bool) {
	for _, d := range cl.decls {
		for _, s := range d.state.Submissions {
			if s.SubmissionID != submission || s.Status == SubmissionBlocked || s.Status == SubmissionFailed {
				continue
			}
			f := filing{decl: d, sub: s}
			if s.Version >= 1 && s.Version <= len(d.state.Versions) {
				f.bill = d.state.Versions[s.Version-1].Content.Header.BillNumber.Value
			}
			return f, true
		}
	}
	return filing{}, false
}

// filingKey names a filing: a broker case's hand-over, or an exporter's case's declaration number (十二 2).
type filingKey struct{ submission, number string }

func keyOf(r CustomsReceipt) filingKey {
	if r.SubmissionID != "" {
		return filingKey{submission: r.SubmissionID}
	}
	return filingKey{number: r.DeclarationNo}
}

func sameBill(a, b string) bool {
	return strings.EqualFold(strings.Join(strings.Fields(a), ""), strings.Join(strings.Fields(b), ""))
}

// mismatches lists what of a receipt's numbers is not its filing's: the bill against the version handed over, the
// unified and the declaration's numbers against those the filing's receipts that count state.
func (cl *Clearance) mismatches(r CustomsReceipt) []string {
	var out []string
	if f, ok := cl.filingOf(r.SubmissionID); ok && r.BillNo != "" && !sameBill(r.BillNo, f.bill) {
		out = append(out, fmt.Sprintf("bill number %q is not %q, of the version handed over", r.BillNo, f.bill))
	}
	for _, e := range cl.receipts {
		if e.ReceiptID == r.ReceiptID || keyOf(e) != keyOf(r) || !e.Counts() {
			continue
		}
		if r.UnifiedNo != "" && e.UnifiedNo != "" && e.UnifiedNo != r.UnifiedNo {
			out = append(out, fmt.Sprintf("unified number %q is not %q, as receipt %s states", r.UnifiedNo, e.UnifiedNo, e.ReceiptID))
		}
		if r.DeclarationNo != "" && e.DeclarationNo != "" && e.DeclarationNo != r.DeclarationNo {
			out = append(out, fmt.Sprintf("declaration number %q is not %q, as receipt %s states", r.DeclarationNo, e.DeclarationNo, e.ReceiptID))
		}
	}
	return slices.Compact(out)
}

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// Record records a receipt received at at, with its checks at recording: the numbers not matching; else verified, when
// no second person is needed. The customer's word is recorded only. A receipt that counts moves what it says.
func (cl *Clearance) Record(r CustomsReceipt, at, entered time.Time) error {
	r = trimmed(r)
	if err := r.valid(); err != nil {
		return err
	}
	if at.IsZero() || entered.IsZero() {
		return fmt.Errorf("%w: when the receipt was received", ErrInvalidReceipt)
	}
	if cl.c.Status == CaseCancelled {
		return ErrCaseClosed
	}
	if cl.index(r.ReceiptID) >= 0 {
		return fmt.Errorf("%w: %s", ErrReceiptIDTaken, r.ReceiptID)
	}
	r.CaseID, r.ReceivedAt, r.EnteredAt, r.Checks = cl.c.CaseID, at.UTC(), entered.UTC(), nil
	if r.CustomsAt.After(r.ReceivedAt) {
		return fmt.Errorf("%w: a receipt is not received before customs' time on it", ErrOutOfOrder)
	}
	if r.ReceivedAt.Before(cl.c.OpenedAt) {
		return fmt.Errorf("%w: a receipt is not received before its case opened", ErrOutOfOrder)
	}
	if cl.c.Filer == FilerBroker {
		f, ok := cl.filingOf(r.SubmissionID)
		if !ok {
			return fmt.Errorf("%w: hand-over %q", ErrReceiptSource, r.SubmissionID)
		}
		if r.CustomsAt.Before(f.sub.SentAt) { // the review of V2.150, 5
			return fmt.Errorf("%w: customs' time on a receipt is not before its hand-over was sent (%s)", ErrOutOfOrder, f.sub.SentAt.Format(time.RFC3339))
		}
		r.DeclarationID = f.decl.state.DeclarationID
	} else {
		if r.SubmissionID != "" || (r.Source != SourceOfficialUpload && r.Source != SourceCustomer) {
			return ErrReceiptSource
		}
		if r.Source != SourceCustomer && r.DeclarationNo == "" { // 十二 2: each number is a filing
			return fmt.Errorf("%w: customs' document of an exporter's case states the declaration's 18-digit number", ErrInvalidReceipt)
		}
	}
	if r.Source != SourceCustomer {
		check := ReceiptCheck{No: 1, Outcome: CheckVerified, By: r.RecordedBy, At: r.ReceivedAt, EnteredAt: r.EnteredAt}
		if m := cl.mismatches(r); len(m) > 0 {
			check.Outcome, check.Reason = CheckNotMatched, clip(strings.Join(m, "; "), maxCheckText)
			r.Checks = []ReceiptCheck{check}
		} else if !r.SecondPerson() {
			r.Checks = []ReceiptCheck{check}
		}
	}
	cl.receipts = append(cl.receipts, r)
	cl.event(EventReceiptRecorded, r, at)
	return cl.settle(r, r.RecordedBy, at, entered)
}

// Verify verifies a receipt waiting for it, or one whose numbers did not match and now do; by another person than who
// recorded it when the receipt needs one.
func (cl *Clearance) Verify(id, by string, at, entered time.Time) error {
	i := cl.index(id)
	if i < 0 {
		return fmt.Errorf("%w: no receipt %s", ErrInvalidReceipt, id)
	}
	r := &cl.receipts[i]
	switch {
	case r.Status() != ReceiptPending && r.Status() != ReceiptNotMatched:
		return fmt.Errorf("%w: receipt %s is %s", ErrReceiptChecked, id, r.Status())
	case blank(by) || at.IsZero() || entered.IsZero():
		return fmt.Errorf("%w: who verified the receipt, and when", ErrInvalidReceipt)
	case at.Before(r.lastAt()):
		return fmt.Errorf("%w: a check is not dated before the receipt was received or last checked", ErrOutOfOrder)
	}
	if m := cl.mismatches(*r); len(m) > 0 {
		return fmt.Errorf("%w: %s", ErrNumbersDoNotMatch, strings.Join(m, "; "))
	}
	if r.SecondPerson() && strings.TrimSpace(by) == r.RecordedBy {
		return ErrSecondPerson
	}
	r.Checks = append(r.Checks, ReceiptCheck{No: len(r.Checks) + 1, Outcome: CheckVerified, By: strings.TrimSpace(by), At: at.UTC(), EnteredAt: entered.UTC()})
	cl.event(EventReceiptVerified, *r, at)
	return cl.settle(*r, by, at, entered)
}

// Dispute marks a receipt disputed, with its reason: it no longer counts. One that returned its hand-over is not.
func (cl *Clearance) Dispute(id, reason, by string, at, entered time.Time) error {
	i := cl.index(id)
	if i < 0 {
		return fmt.Errorf("%w: no receipt %s", ErrInvalidReceipt, id)
	}
	r := &cl.receipts[i]
	reason = strings.TrimSpace(reason)
	switch {
	case r.Status() == ReceiptDisputed || r.Status() == ReceiptUnverifiable:
		return fmt.Errorf("%w: receipt %s is %s", ErrReceiptChecked, id, r.Status())
	case reason == "" || utf8.RuneCountInString(reason) > maxCheckText:
		return fmt.Errorf("%w: a dispute states its reason, in at most %d characters", ErrInvalidReceipt, maxCheckText)
	case blank(by) || at.IsZero() || entered.IsZero():
		return fmt.Errorf("%w: who disputed the receipt, and when", ErrInvalidReceipt)
	case at.Before(r.lastAt()):
		return fmt.Errorf("%w: a check is not dated before the receipt was received or last checked", ErrOutOfOrder)
	case cl.returnedBy(id):
		return ErrReceiptActedOn
	}
	r.Checks = append(r.Checks, ReceiptCheck{No: len(r.Checks) + 1, Outcome: CheckDisputed, Reason: reason, By: strings.TrimSpace(by), At: at.UTC(),
		EnteredAt: entered.UTC()})
	cl.event(EventReceiptDisputed, *r, at)
	return cl.settle(*r, by, at, entered)
}

// returnedBy reports whether a receipt returned its hand-over.
func (cl *Clearance) returnedBy(id string) bool {
	for _, d := range cl.decls {
		for _, s := range d.state.Submissions {
			for _, o := range s.Outcomes {
				if o.Outcome == OutcomeReturned && o.EvidenceRef == id {
					return true
				}
			}
		}
	}
	return false
}

// Answered reports whether customs answered a hand-over: it has receipts. Such a hand-over is not failed, nor found not
// received (the review of V2.150, 1).
func (cl *Clearance) Answered(submission string) bool {
	return slices.ContainsFunc(cl.receipts, func(r CustomsReceipt) bool { return r.SubmissionID == submission })
}

// settle moves what a receipt just recorded, verified or disputed moves: the hand-over it is of is returned once its
// latest rejection or withdrawal that counts is not older than what customs accepted, released or cleared of it (looked
// at again on every change of its receipts: a disputed acceptance lets an older rejection count); the release evidence
// follows the case.
func (cl *Clearance) settle(r CustomsReceipt, by string, at, entered time.Time) error {
	if f, ok := cl.filingOf(r.SubmissionID); ok && f.sub.Status.Live() {
		if last := cl.terminal(keyOf(r)); last != nil {
			if err := f.decl.Return(r.SubmissionID, last.ReceiptID, string(last.Kind), strings.TrimSpace(by), at, entered); err != nil {
				return err
			}
			if !slices.Contains(cl.changedDecls, f.decl) {
				cl.changedDecls = append(cl.changedDecls, f.decl)
			}
		}
	}
	return cl.follow(cause{receipt: &r}, by, at, entered)
}

// terminal answers a filing's latest rejection or withdrawal that counts, when no acceptance, release or clearance of
// it that counts is later by customs' time.
func (cl *Clearance) terminal(k filingKey) *CustomsReceipt {
	var last *CustomsReceipt
	for i := range cl.receipts {
		r := &cl.receipts[i]
		if keyOf(*r) == k && r.Counts() && (r.Kind == ReceiptRejected || r.Kind == ReceiptWithdrawalApproved) &&
			(last == nil || !r.CustomsAt.Before(last.CustomsAt)) {
			last = r
		}
	}
	if last == nil || cl.supersededBy(*last) {
		return nil
	}
	return last
}

// supersededBy reports whether a receipt is older, by customs' time, than an acceptance, a release or a clearance of its
// filing that counts: it is recorded, and moves nothing back.
func (cl *Clearance) supersededBy(r CustomsReceipt) bool {
	return slices.ContainsFunc(cl.receipts, func(e CustomsReceipt) bool {
		return keyOf(e) == keyOf(r) && e.Counts() && rank(filingOf(e.Kind)) > 0 && e.CustomsAt.After(r.CustomsAt)
	})
}

func filingOf(k ReceiptKind) string {
	switch k {
	case ReceiptAccepted:
		return FilingAccepted
	case ReceiptReleased:
		return FilingReleased
	case ReceiptCleared:
		return FilingCleared
	}
	return ""
}

// fold makes a filing's state from its receipts that count: the highest of accepted, released and cleared, never
// back; held while a hold or an inspection is not followed, by customs' time, by a release or a clearance; returned by
// the rejection or the withdrawal that returned its hand-over (an exporter's case's number: by its latest, when not
// older than what customs accepted, released or cleared).
func (cl *Clearance) fold(k filingKey, handedOver bool) FilingState {
	st := FilingState{SubmissionID: k.submission, DeclarationNo: k.number}
	top := 0
	var released, held time.Time
	for _, r := range cl.receipts {
		if keyOf(r) != k || !r.Counts() {
			continue
		}
		if st.UnifiedNo == "" {
			st.UnifiedNo = r.UnifiedNo
		}
		if st.DeclarationNo == "" {
			st.DeclarationNo = r.DeclarationNo
		}
		switch r.Kind {
		case ReceiptAccepted, ReceiptReleased, ReceiptCleared:
			top = max(top, rank(filingOf(r.Kind)))
			if r.Kind != ReceiptAccepted && !r.CustomsAt.Before(released) {
				released, st.ReleasedBy = r.CustomsAt, r.ReceiptID
			}
		case ReceiptInspection, ReceiptHeld:
			if !r.CustomsAt.Before(held) {
				held, st.HeldBy = r.CustomsAt, r.ReceiptID
			}
		case ReceiptAmendmentApproved, ReceiptAmendmentRefused:
			st.Amendment = string(r.Kind)
		}
	}
	st.Status = map[int]string{1: FilingAccepted, 2: FilingReleased, 3: FilingCleared}[top]
	if st.Status == "" && handedOver {
		st.Status = FilingSubmitted
	}
	if st.HeldBy != "" && st.ReleasedBy != "" && released.After(held) { // a release after the hold lifts it (六 V2.150 3)
		st.HeldBy = ""
	}
	st.Held = st.HeldBy != ""
	terminal := func(kind ReceiptKind) {
		st.Status, st.Held, st.HeldBy = FilingRejected, false, ""
		if kind == ReceiptWithdrawalApproved {
			st.Status = FilingWithdrawn
		}
	}
	if k.submission != "" {
		if f, ok := cl.filingOf(k.submission); ok && f.sub.Status == SubmissionReturned {
			for _, o := range f.sub.Outcomes {
				if r, found := cl.Receipt(o.EvidenceRef); o.Outcome == OutcomeReturned && found {
					terminal(r.Kind)
				}
			}
		}
	} else if last := cl.terminal(k); last != nil {
		terminal(last.Kind)
	}
	return st
}

// DeclarationFiling answers a declaration's filing: its last hand-over neither blocked nor failed, as its receipts make
// it; nothing when it has none.
func (cl *Clearance) DeclarationFiling(declarationID string) FilingState {
	for _, d := range cl.decls {
		if d.state.DeclarationID != declarationID {
			continue
		}
		for i := len(d.state.Submissions) - 1; i >= 0; i-- {
			if s := d.state.Submissions[i]; s.Status != SubmissionBlocked && s.Status != SubmissionFailed {
				return cl.fold(filingKey{submission: s.SubmissionID}, true)
			}
		}
	}
	return FilingState{}
}

// CaseFilings answers an exporter's case's filings, one per declaration number its receipts that count state, in the
// numbers' order (十二 2; the recheck of V2.150, N1: a receipt waiting or not matched moves nothing).
func (cl *Clearance) CaseFilings() []FilingState {
	var numbers []string
	for _, r := range cl.receipts {
		if r.SubmissionID == "" && r.DeclarationNo != "" && r.Counts() {
			numbers = append(numbers, r.DeclarationNo)
		}
	}
	slices.Sort(numbers)
	var out []FilingState
	for _, n := range slices.Compact(numbers) {
		out = append(out, cl.fold(filingKey{number: n}, false))
	}
	return out
}

// filings answers the filings the case's status counts: an exporter's case's numbers; a broker case's declarations
// handed over (a hand-over neither blocked nor failed: 十二 1), withdrawn ones aside in both.
func (cl *Clearance) filings() []FilingState {
	var all []FilingState
	if cl.c.Filer == FilerExporter {
		all = cl.CaseFilings()
	} else {
		for _, d := range cl.decls {
			if st := cl.DeclarationFiling(d.state.DeclarationID); st.Status != "" {
				all = append(all, st)
			}
		}
	}
	return slices.DeleteFunc(all, func(st FilingState) bool { return st.Status == FilingWithdrawn })
}

// CaseStatus answers the case's status as its receipts make it: RELEASED when every filing it counts is released or
// cleared and none is held; CLEARED when every one is cleared; else the stored status. Held reports a filing held.
func (cl *Clearance) CaseStatus() (status CaseStatus, held bool) {
	if cl.c.Status == CaseCancelled {
		return CaseCancelled, false
	}
	states := cl.filings()
	lowest := 3
	for _, st := range states {
		held = held || st.Held
		lowest = min(lowest, rank(st.Status))
	}
	switch {
	case len(states) == 0 || held || lowest < 2:
		return cl.c.Status, held
	case lowest == 3:
		return CaseCleared, false
	}
	return CaseReleased, false
}

// Release answers the release evidence in force, if any.
func (cl *Clearance) Release() (ReleaseEvidence, bool) { return ReleaseInForce(cl.releases) }

// cause is what moved the release evidence: a receipt recorded, verified or disputed, or a hand-over sent or failed.
type cause struct {
	receipt    *CustomsReceipt
	submission string
	why        string
}

// AfterHandOver makes the release evidence follow a declaration's hand-over sent or failed (十二 1): the case then has a
// filing more, or one less.
func (cl *Clearance) AfterHandOver(submission, why, by string, at, entered time.Time) error {
	return cl.follow(cause{submission: submission, why: why}, by, at, entered)
}

// follow issues the release evidence once the case is released and revokes it once it is not. While the case is still
// released, the version in force is revoked and issued again on the receipts that count when it no longer covers the
// filings the case counts: a receipt it rests on no longer counts, its filing is no longer counted (withdrawn, or filed
// again: the recheck of V2.150, N2), or a filing was released since (a clearance after a release changes nothing).
// A version is dated by what moved it, never before the last one.
func (cl *Clearance) follow(c cause, by string, at, entered time.Time) error {
	status, held := cl.CaseStatus()
	released := status == CaseReleased || status == CaseCleared
	current, inForce := cl.Release()
	counted := map[filingKey]bool{}
	for _, st := range cl.filings() {
		if st.SubmissionID != "" {
			counted[filingKey{submission: st.SubmissionID}] = true
		} else {
			counted[filingKey{number: st.DeclarationNo}] = true
		}
	}
	covered := map[filingKey]bool{}
	stale := inForce && slices.ContainsFunc(current.ReceiptIDs, func(id string) bool {
		r, ok := cl.Receipt(id)
		covered[keyOf(r)] = ok
		return !ok || !r.Counts() || !counted[keyOf(r)]
	})
	stale = stale || (inForce && len(covered) != len(counted)) // a filing released since the version: issued again with it
	if released == inForce && !stale {
		return nil
	}
	if n := len(cl.releases); n > 0 && at.Before(cl.releases[n-1].IssuedAt) { // the review of V2.150, 11
		at = cl.releases[n-1].IssuedAt
	}
	if inForce {
		ev := ReleaseEvidence{Status: ReleaseRevoked}
		switch {
		case c.receipt != nil && c.receipt.Status() == ReceiptDisputed:
			r := *c.receipt
			ev.ReceiptIDs = []string{r.ReceiptID}
			ev.Reason = fmt.Sprintf("receipt %s (%s) disputed: %s", r.ReceiptID, r.Kind, r.Checks[len(r.Checks)-1].Reason)
		case c.receipt != nil && held:
			ev.ReceiptIDs = []string{c.receipt.ReceiptID}
			ev.Reason = fmt.Sprintf("held: receipt %s (%s) at %s", c.receipt.ReceiptID, c.receipt.Kind, c.receipt.CustomsAt.Format(time.RFC3339))
		case c.receipt != nil && released:
			ev.ReceiptIDs = []string{c.receipt.ReceiptID}
			ev.Reason = fmt.Sprintf("receipt %s (%s) changed what the release rests on: issued again", c.receipt.ReceiptID, c.receipt.Kind)
		case c.receipt != nil:
			ev.ReceiptIDs = []string{c.receipt.ReceiptID}
			ev.Reason = fmt.Sprintf("the case is no longer released: receipt %s (%s)", c.receipt.ReceiptID, c.receipt.Kind)
		default:
			ev.SubmissionID, ev.Reason = c.submission, c.why
		}
		ev.Reason = clip(ev.Reason, maxCheckText)
		cl.issue(ev, c, by, at, entered)
	}
	if released {
		ev := ReleaseEvidence{Status: ReleaseReleased}
		for _, st := range cl.filings() {
			ev.ReceiptIDs = append(ev.ReceiptIDs, st.ReleasedBy)
			if st.DeclarationNo != "" {
				ev.DeclarationNumbers = append(ev.DeclarationNumbers, st.DeclarationNo)
			}
		}
		cl.issue(ev, c, by, at, entered)
	}
	return nil
}

// issue adds a release evidence version and its event.
func (cl *Clearance) issue(ev ReleaseEvidence, c cause, by string, at, entered time.Time) {
	ev.Version, ev.CaseID, ev.Level, ev.IssuedBy, ev.IssuedAt, ev.EnteredAt = len(cl.releases)+1, cl.c.CaseID, cl.c.Level, strings.TrimSpace(by),
		at.UTC(), entered.UTC()
	cl.releases = append(cl.releases, ev)
	e := Event{Type: EventReleaseIssued, At: at.UTC(), TenantID: cl.c.TenantID, CaseID: cl.c.CaseID, ShipmentID: cl.c.ShipmentID, Version: ev.Version,
		SubmissionID: c.submission}
	if ev.Status == ReleaseRevoked {
		e.Type = EventReleaseRevoked
	}
	if c.receipt != nil {
		e.ReceiptID, e.ReceiptKind, e.SubmissionID = c.receipt.ReceiptID, string(c.receipt.Kind), c.receipt.SubmissionID
	}
	cl.pending = append(cl.pending, e)
}

func (cl *Clearance) event(kind string, r CustomsReceipt, at time.Time) {
	cl.pending = append(cl.pending, Event{Type: kind, At: at.UTC(), TenantID: cl.c.TenantID, CaseID: cl.c.CaseID, ShipmentID: cl.c.ShipmentID,
		DeclarationID: r.DeclarationID, SubmissionID: r.SubmissionID, ReceiptID: r.ReceiptID, ReceiptKind: string(r.Kind)})
}

// Pending returns the events not yet written, the declarations' included.
func (cl *Clearance) Pending() []Event {
	out := slices.Clone(cl.pending)
	for _, d := range cl.changedDecls {
		out = append(out, d.Pending()...)
	}
	return out
}

// Changed tells the store what to write: the receipts added (with their checks), the checks added to stored receipts,
// the release evidence versions added, and the declarations whose hand-overs were returned.
func (cl *Clearance) Changed() (receipts []CustomsReceipt, checks map[string][]ReceiptCheck, releases []ReleaseEvidence, decls []*Declaration) {
	receipts = slices.Clone(cl.receipts[cl.storedReceipts:])
	checks = map[string][]ReceiptCheck{}
	for _, r := range cl.receipts[:cl.storedReceipts] {
		if n := cl.storedChecks[r.ReceiptID]; len(r.Checks) > n {
			checks[r.ReceiptID] = slices.Clone(r.Checks[n:])
		}
	}
	return receipts, checks, slices.Clone(cl.releases[cl.storedReleases:]), slices.Clone(cl.changedDecls)
}
