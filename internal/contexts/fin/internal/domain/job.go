package domain

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// Job kinds of V0.1: the export house of an air consolidation or of an ocean LCL consolidation.
const (
	KindAirExportHouse    = "AIR_EXPORT_HOUSE"
	KindSeaExportLCLHouse = "SEA_EXPORT_LCL_HOUSE"
)

// Job states: OPEN; CANCELLED when the shipment was cancelled or the job opened by mistake, with nothing invoiced.
// Closure and reopening come with matching, recognition and postings.
const (
	JobOpen      = "OPEN"
	JobCancelled = "CANCELLED"
	JobClosed    = "CLOSED" // V2.162: settled; changed only after reopening
)

// Sides, sources and side statuses: a sell side is an estimate not yet invoiced (ESTIMATED, WIP) or on an issued
// debit note (INVOICED); a cost side version is an estimate (ACCRUED, accrual) or its release (RELEASED, amount zero,
// FIN V0.5). What creditor invoices matched of a cost side is read from their live matches (Matched).
const (
	SideSell = "SELL"
	SideCost = "COST"

	SourceQuote  = "QUOTE"
	SourceRated  = "RATED" // a line of a rated estimate (RATE's PricingBasis v1 SHIPMENT_ESTIMATE or CONSOL_COST_ESTIMATE)
	SourceManual = "MANUAL"

	PurposeQuoteAccepted    = "QUOTE_ACCEPTED"
	PurposeShipmentEstimate = "SHIPMENT_ESTIMATE"

	StatusEstimated = "ESTIMATED"
	StatusInvoiced  = "INVOICED"
	StatusAccrued   = "ACCRUED"
)

// SideVersion is one immutable version of a charge line's sell or cost side: the debtor or creditor (a cost side's
// creditor may not be known yet), the amount in its currency, the local amount in the functional currency at the rate
// it was converted at (none when the currency is the functional one; ESTIMATE for estimates, the debit note's rate
// for an INVOICED side), the status and, from the second version on, the reason. An INVOICED side names the debit
// note line that billed it.
type SideVersion struct {
	Side          string
	No            int
	PartyID       string
	PartyRevision int64
	Amount        kernel.Money
	Local         int64
	FX            *FxSnapshot
	Status        string
	Reason        string
	InvoiceID     string
	InvoiceLineNo int
	ConvertedAt   time.Time // when its rate was applied, for an estimate a credit note returned at its earlier conversion; zero otherwise
	ChangeType    string    // a cost side's change from the version before (V2.137); empty for a first version, a sell side, and before
	By            string
	At            time.Time
	EnteredAt     time.Time
}

// converted is when the side's rate was applied.
func (v SideVersion) converted() time.Time {
	if v.ConvertedAt.IsZero() {
		return v.At
	}
	return v.ConvertedAt
}

// ChargeLine is a charge of the job with at most one sell side and one cost side, each a series of versions. A
// QUOTE line names the applied basis and the quote line it comes from.
type ChargeLine struct {
	No          int
	ChargeCode  string
	Description string
	Source      string
	BasisNo     int
	QuoteLineNo int
	Reason      string
	By          string
	At          time.Time
	EnteredAt   time.Time
	Sell        []SideVersion
	Cost        []SideVersion
}

// Basis is a pricing basis applied to the job: a quote for one order of the shipment, or a rated estimate.
type Basis struct {
	No            int
	BasisID       string
	Purpose       string // QUOTE_ACCEPTED (an empty Purpose reads as it) or SHIPMENT_ESTIMATE
	QuoteID       string
	QuoteRevision int64
	OrderID       string
	PlanVersion   int // the shipment plan version RATE rated (SHIPMENT_ESTIMATE) or re-evaluated the quote on (OD-7 A); 0 for a quote as quoted
	By            string
	At            time.Time
	EnteredAt     time.Time
}

// JobState is a stored job, for persistence.
type JobState struct {
	TenantID           TenantID
	JobID              string
	LegalEntityID      string
	ShipmentID         string
	Kind               string
	FunctionalCurrency kernel.CurrencyCode
	BookCode           string
	CustomerPartyID    string
	PlanVersion        int
	State              string
	OpenedBy           string
	OpenedAt           time.Time
	EnteredAt          time.Time
	CancelReason       string
	CancelledBy        string
	CancelledAt        time.Time
	CancelEnteredAt    time.Time
	Bases              []Basis
	Lines              []ChargeLine
	Notes              []Note
	// V2.162: the revenue recognition dates and the closures, in order
	Recognitions []Recognition
	Closures     []Closure
}

// Recognition is a job's revenue recognition date (V2.162; 验收标准_阶段8 十 1): the departure's, which the worker records
// once, or the finance manager's change with its reason. The latest counts.
type Recognition struct {
	No        int
	On        string // a date, YYYY-MM-DD
	Source    string
	Reason    string
	By        string
	At        time.Time
	EnteredAt time.Time
}

// The sources of a recognition date.
const (
	RecognitionDeparture = "DEPARTURE"
	RecognitionManual    = "MANUAL"
)

// Closure is a job's closing or reopening (V2.162; 十 2, 3), CLOSE and REOPEN in turn.
type Closure struct {
	No        int
	Kind      string
	Reason    string
	By        string
	At        time.Time
	EnteredAt time.Time
}

// The kinds of a closure.
const (
	ClosureClose  = "CLOSE"
	ClosureReopen = "REOPEN"
)

// FreightJob is the aggregate root of a house shipment's economics under one legal entity and book (UL-02,
// UL-08, OD-1 A): estimated charges and the debit and credit notes billing them (issued through the job, as they
// change its sell sides; each keeps its own id and number); accruals' matches and pool shares later.
type FreightJob struct {
	state     JobState
	stored    stored
	cancelled []string            // stored debit notes cancelled by a credit note since the job was loaded
	consumed  map[int]Consumption // what creditor invoices consume of each line's cost side, set under the job's lock
	pending   []Event
}

// stored counts what the database holds of a loaded job: bases, lines, side versions per line and notes.
type stored struct {
	bases, lines, notes    int
	recognitions, closures int
	sell, cost             map[int]int
}

const (
	eventJobOpened    = "FreightJobOpened.v1"
	eventLineRecorded = "ChargeLineRecorded.v1"
	eventSideRevised  = "ChargeSideRevised.v1"
	eventJobCancelled = "FreightJobCancelled.v1"
	eventRecognition  = "RevenueRecognitionRecorded.v1" // V2.162
	eventJobClosed    = "FreightJobClosed.v1"
	eventJobReopened  = "FreightJobReopened.v1"
	eventBasisApplied = "PricingBasisApplied.v1"
)

// Converter converts an amount into the job's functional currency at the ESTIMATE rate in force at an instant.
type Converter interface {
	Local(m kernel.Money, rateType string, at time.Time) (int64, *FxSnapshot, error)
}

// OpenJob opens a job for a shipment under a legal entity's policy.
func OpenJob(st JobState, policy *FinancePolicy, by string, at time.Time) (*FreightJob, error) {
	p := policy.State()
	switch {
	case st.TenantID == "" || !identifier(st.JobID) || !identifier(st.ShipmentID) || !identifier(st.CustomerPartyID) || st.PlanVersion < 1 ||
		(st.Kind != KindAirExportHouse && st.Kind != KindSeaExportLCLHouse) || blank(by) || at.IsZero():
		return nil, fmt.Errorf("%w: a job names its shipment, kind, customer and plan version", ErrInvalid)
	case p.TenantID != st.TenantID || p.LegalEntityID != st.LegalEntityID:
		return nil, fmt.Errorf("%w: the policy is another legal entity's", ErrInvalid)
	}
	st.FunctionalCurrency, st.BookCode, st.State, st.OpenedBy, st.OpenedAt = p.FunctionalCurrency, p.BookCode, JobOpen, by, at.UTC()
	st.Bases, st.Lines, st.Notes, st.CancelReason, st.CancelledBy, st.CancelledAt = nil, nil, nil, "", "", time.Time{}
	j := &FreightJob{state: st, stored: stored{sell: map[int]int{}, cost: map[int]int{}}}
	j.record(eventJobOpened, at, 0)
	return j, nil
}

func (j *FreightJob) open(by string, at time.Time) error {
	switch {
	case j.state.State != JobOpen:
		return fmt.Errorf("%w: the job is %s", ErrInvalidTransition, j.state.State)
	case blank(by) || at.IsZero():
		return fmt.Errorf("%w: a change names its author and time", ErrInvalid)
	case at.Before(j.lastChange()):
		return fmt.Errorf("%w: business time %s before the job's last change", ErrInvalid, at.UTC().Format(time.RFC3339))
	}
	return nil
}

// Matched sets what the live matches of creditor invoices consume of the job's cost sides, by line, read under the
// job's lock (lines without matches consume nothing).
func (j *FreightJob) Matched(consumed map[int]Consumption) { j.consumed = consumed }

// Consumed is what creditor invoices consume of a line's cost side, as set.
func (j *FreightJob) Consumed(lineNo int) Consumption { return j.consumed[lineNo] }

// CostStatus is the accrual status of a line's cost side; empty when the line has none.
func (j *FreightJob) CostStatus(lineNo int) string {
	cost := j.state.Lines[lineNo-1].Cost
	if len(cost) == 0 {
		return ""
	}
	return AccrualStatus(cost[len(cost)-1].Status, j.consumed[lineNo])
}

// lastChange is the business time of the job's latest change. Its recognition dates are not among its changes (十之二 6,
// L2): the worker records the departure's at its own time, which would refuse a person's change dated a little before;
// a recognition follows the one before it in time (RecordRecognition).
func (j *FreightJob) lastChange() time.Time {
	last := j.state.OpenedAt
	for _, c := range j.state.Closures {
		last = later(last, c.At)
	}
	for _, b := range j.state.Bases {
		last = later(last, b.At)
	}
	for _, l := range j.state.Lines {
		last = later(last, l.At)
		for _, v := range append(append([]SideVersion(nil), l.Sell...), l.Cost...) {
			last = later(last, v.At)
		}
	}
	return last
}

func (j *FreightJob) side(side string, party string, revision int64, amount kernel.Money, status, reason string, conv Converter, no int,
	by string, at time.Time) (SideVersion, error) {
	if !amount.Currency.Valid() || (side == SideSell && !identifier(party)) || (party != "" && !identifier(party)) || revision < 0 {
		return SideVersion{}, fmt.Errorf("%w: a %s side names its currency and, for a sell side, its debtor", ErrInvalid, side)
	}
	if amount.Minor > MaxAmount || amount.Minor < -MaxAmount {
		return SideVersion{}, fmt.Errorf("%w: an amount beyond %d minor units", ErrInvalid, MaxAmount)
	}
	local, fx, err := conv.Local(amount, RateEstimate, at)
	if err != nil {
		return SideVersion{}, err
	}
	if local > MaxAmount || local < -MaxAmount {
		return SideVersion{}, fmt.Errorf("%w: a local amount beyond %d minor units", ErrInvalid, MaxAmount)
	}
	return SideVersion{Side: side, No: no, PartyID: party, PartyRevision: revision, Amount: amount, Local: local, FX: fx, Status: status, Reason: reason,
		By: by, At: at.UTC()}, nil
}

// BasisLine is a line of a pricing basis: sell and cost estimates of one charge.
type BasisLine struct {
	LineNo     int
	ChargeCode string
	Sell       kernel.Money
	Cost       kernel.Money
}

// ApplyBasis applies an accepted quote for one of the shipment's orders: every line becomes a charge line with a
// sell side for the job's customer and, when it has a cost, a cost side, both estimates from the quote. A quote is
// applied to a job once, whichever order (FIN_BASIS_APPLIED), and a quote and order to one job of the tenant (the
// database keeps both).
func (j *FreightJob) ApplyBasis(b Basis, customer string, customerRevision int64, lines []BasisLine, conv Converter, by string, at time.Time) error {
	if err := j.open(by, at); err != nil {
		return err
	}
	switch {
	case !identifier(b.BasisID) || !identifier(b.QuoteID) || b.QuoteRevision < 1 || !identifier(b.OrderID) || len(lines) == 0:
		return fmt.Errorf("%w: a basis names its quote, revision, order and lines", ErrInvalid)
	case customer != j.state.CustomerPartyID:
		return fmt.Errorf("%w: the quote is for %s, the job for %s", ErrNotPriceable, customer, j.state.CustomerPartyID)
	}
	for _, o := range j.state.Bases {
		if o.Purpose == PurposeShipmentEstimate {
			return fmt.Errorf("%w: basis %d prices the job by a rated estimate", ErrBasisApplied, o.No)
		}
		if o.QuoteID == b.QuoteID {
			return fmt.Errorf("%w: basis %d applies quote %s to the job for order %s", ErrBasisApplied, o.No, o.QuoteID, o.OrderID)
		}
	}
	b.No, b.By, b.At, b.Purpose = len(j.state.Bases)+1, by, at.UTC(), PurposeQuoteAccepted
	j.state.Bases = append(j.state.Bases, b)
	for _, l := range lines {
		if !ValidChargeCode(l.ChargeCode) || l.LineNo < 1 || l.Cost.Minor < 0 || (l.Sell.Minor < 0 && l.Cost.Minor != 0) {
			return fmt.Errorf("%w: quote line %d", ErrInvalid, l.LineNo)
		}
		line := ChargeLine{No: len(j.state.Lines) + 1, ChargeCode: l.ChargeCode, Source: SourceQuote, BasisNo: b.No, QuoteLineNo: l.LineNo, By: by,
			At: at.UTC()}
		sell, err := j.side(SideSell, customer, customerRevision, l.Sell, StatusEstimated, "", conv, 1, by, at)
		if err != nil {
			return err
		}
		line.Sell = []SideVersion{sell}
		if l.Cost.Minor != 0 {
			cost, err := j.side(SideCost, "", 0, l.Cost, StatusAccrued, "", conv, 1, by, at)
			if err != nil {
				return err
			}
			line.Cost = []SideVersion{cost}
		}
		j.state.Lines = append(j.state.Lines, line)
		j.recordLine(eventLineRecorded, at, line.No, "", 1)
	}
	j.record(eventBasisApplied, at, b.No)
	return nil
}

// EstimateLine is a line of a rated estimate: the sides RATE rated (a side not rated is absent, never zero), the
// creditor of the cost (the supplier whose card priced it) with the revision ORG confirmed, and the basis line.
type EstimateLine struct {
	LineNo           int
	ChargeCode       string
	HasSell          bool
	Sell             kernel.Money
	HasCost          bool
	Cost             kernel.Money
	CreditorPartyID  string
	CreditorRevision int64
}

// ApplyEstimate applies RATE's rated estimate of the shipment (SHIPMENT_ESTIMATE): every rated line becomes a RATED
// charge line with a sell side for the job's customer and a cost side for its supplier, as RATE rated them, converted
// at the ESTIMATE rate. A job is priced by its accepted quotes or by one rated estimate (FIN_BASIS_APPLIED); a charge
// RATE could not rate is left to a person.
func (j *FreightJob) ApplyEstimate(b Basis, customerRevision int64, lines []EstimateLine, conv Converter, by string, at time.Time) error {
	if err := j.open(by, at); err != nil {
		return err
	}
	switch {
	case !identifier(b.BasisID) || b.PlanVersion < 1 || b.QuoteID != "" || b.OrderID != "" || customerRevision < 1:
		return fmt.Errorf("%w: a rated estimate names its basis, the plan version it rated and the customer's revision", ErrInvalid)
	case len(lines) == 0:
		return fmt.Errorf("%w: RATE rated nothing for the shipment", ErrNotPriceable)
	case len(j.state.Bases) > 0:
		return fmt.Errorf("%w: the job is priced by basis %d already", ErrBasisApplied, len(j.state.Bases))
	}
	b.No, b.By, b.At, b.Purpose = 1, by, at.UTC(), PurposeShipmentEstimate
	j.state.Bases = append(j.state.Bases, b)
	for _, l := range lines {
		switch {
		case !ValidChargeCode(l.ChargeCode) || l.LineNo < 1 || (!l.HasSell && !l.HasCost) || (l.HasSell && l.Sell.Minor < 0) || (l.HasCost && l.Cost.Minor < 0):
			return fmt.Errorf("%w: rated line %d", ErrInvalid, l.LineNo)
		case l.HasCost && (!identifier(l.CreditorPartyID) || l.CreditorRevision < 1):
			return fmt.Errorf("%w: rated line %d names its supplier as ORG confirmed it", ErrInvalid, l.LineNo)
		}
		line := ChargeLine{No: len(j.state.Lines) + 1, ChargeCode: l.ChargeCode, Source: SourceRated, BasisNo: b.No, QuoteLineNo: l.LineNo, By: by,
			At: at.UTC()}
		if l.HasSell {
			sell, err := j.side(SideSell, j.state.CustomerPartyID, customerRevision, l.Sell, StatusEstimated, "", conv, 1, by, at)
			if err != nil {
				return err
			}
			line.Sell = []SideVersion{sell}
		}
		if l.HasCost {
			cost, err := j.side(SideCost, l.CreditorPartyID, l.CreditorRevision, l.Cost, StatusAccrued, "", conv, 1, by, at)
			if err != nil {
				return err
			}
			line.Cost = []SideVersion{cost}
		}
		j.state.Lines = append(j.state.Lines, line)
		j.recordLine(eventLineRecorded, at, line.No, "", 1)
	}
	j.record(eventBasisApplied, at, b.No)
	return nil
}

// SideInput is a side entered by hand: the debtor or creditor (ORG confirmed it), its revision and the amount.
type SideInput struct {
	PartyID       string
	PartyRevision int64
	Amount        kernel.Money
}

// RecordLine adds a MANUAL charge line with a sell side, a cost side or both, and a reason. A manual sell side is
// not negative: a discount is a quote line RATE approved (R9).
func (j *FreightJob) RecordLine(code, description string, sell, cost *SideInput, reason string, conv Converter, by string, at time.Time) error {
	if err := j.open(by, at); err != nil {
		return err
	}
	switch {
	case !ValidChargeCode(code) || (description != "" && !text(description)) || !text(reason) || (sell == nil && cost == nil):
		return fmt.Errorf("%w: a manual line names its charge code, a side and a reason", ErrInvalid)
	case sell != nil && sell.Amount.Minor < 0, cost != nil && cost.Amount.Minor < 0:
		return fmt.Errorf("%w: a manual amount is not negative; a discount comes from an approved quote", ErrInvalid)
	}
	line := ChargeLine{No: len(j.state.Lines) + 1, ChargeCode: code, Description: description, Source: SourceManual, Reason: reason, By: by, At: at.UTC()}
	if sell != nil {
		v, err := j.side(SideSell, sell.PartyID, sell.PartyRevision, sell.Amount, StatusEstimated, "", conv, 1, by, at)
		if err != nil {
			return err
		}
		line.Sell = []SideVersion{v}
	}
	if cost != nil {
		v, err := j.side(SideCost, cost.PartyID, cost.PartyRevision, cost.Amount, StatusAccrued, "", conv, 1, by, at)
		if err != nil {
			return err
		}
		line.Cost = []SideVersion{v}
	}
	j.state.Lines = append(j.state.Lines, line)
	j.recordLine(eventLineRecorded, at, line.No, "", 1)
	return nil
}

// ReviseSide writes the next version of a line's sell or cost side with a reason; expected version 0 adds the
// side a line lacks. A sell side stays non-negative unless the line is a quote's discount.
func (j *FreightJob) ReviseSide(lineNo int, side string, expected int, in SideInput, reason string, conv Converter, by string, at time.Time) error {
	return j.ReviseSideAs(lineNo, side, expected, in, reason, false, conv, by, at)
}

// ReviseSideAs is ReviseSide stating whether a cost side's revision corrects our own entry (DATA_CORRECTION; V2.137).
func (j *FreightJob) ReviseSideAs(lineNo int, side string, expected int, in SideInput, reason string, correction bool, conv Converter, by string,
	at time.Time) error {
	if err := j.open(by, at); err != nil {
		return err
	}
	if lineNo < 1 || lineNo > len(j.state.Lines) || (side != SideSell && side != SideCost) || !text(reason) {
		return fmt.Errorf("%w: a revision names a line of the job, the side and a reason", ErrInvalid)
	}
	line := &j.state.Lines[lineNo-1]
	versions, status := &line.Sell, StatusEstimated
	if side == SideCost {
		versions, status = &line.Cost, StatusAccrued
	}
	if expected != len(*versions) {
		return fmt.Errorf("%w: %s side of line %d is at version %d", ErrSideVersion, side, lineNo, len(*versions))
	}
	if n := len(*versions); n > 0 && (*versions)[n-1].Status == StatusInvoiced {
		return fmt.Errorf("%w: line %d, debit note %s", ErrInvoiced, lineNo, (*versions)[n-1].InvoiceID)
	}
	if side == SideCost {
		c := j.consumed[lineNo]
		switch status := j.CostStatus(lineNo); {
		case status == StatusMatched || status == StatusReleased:
			return fmt.Errorf("%w: the cost side of line %d is %s", ErrAccrualClosed, lineNo, status)
		case c.Amount > 0 && (in.Amount.Currency != (*versions)[len(*versions)-1].Amount.Currency || in.Amount.Minor < c.Amount || !c.names(in.PartyID)):
			return fmt.Errorf("%w: creditor invoices of %v consume %d %s of the cost side of line %d", ErrAccrualMatched, c.Creditors, c.Amount,
				(*versions)[len(*versions)-1].Amount.Currency, lineNo)
		}
	}
	discountLine := line.Source == SourceQuote && len(line.Sell) > 0 && line.Sell[0].Amount.Minor < 0
	switch {
	case side == SideCost && discountLine:
		return fmt.Errorf("%w: a discount line has no cost (R9)", ErrInvalid)
	case in.Amount.Minor < 0 && !(side == SideSell && discountLine):
		return fmt.Errorf("%w: a %s amount is not negative except on a quote's discount line", ErrInvalid, side)
	}
	v, err := j.side(side, in.PartyID, in.PartyRevision, in.Amount, status, reason, conv, expected+1, by, at)
	if err != nil {
		return err
	}
	switch {
	case correction && (side != SideCost || len(*versions) == 0):
		return fmt.Errorf("%w: a data correction is stated only on a cost side's revision, correcting its version before", ErrInvalid)
	case side == SideCost && len(*versions) > 0: // a first cost version names no change
		v.ChangeType = changeType((*versions)[len(*versions)-1].Amount, in.Amount, correction)
	}
	*versions = append(*versions, v)
	j.recordLine(eventSideRevised, at, lineNo, side, v.No)
	return nil
}

// ReleaseCost releases what no creditor invoice will consume of a line's cost side, with a reason (an approved act:
// the command is authorized on its own): the next version is RELEASED with amount zero in the side's currency, and the
// side's cost is what invoices matched. A side matched final or released already is refused.
func (j *FreightJob) ReleaseCost(lineNo, expected int, reason string, by string, at time.Time) error {
	if err := j.open(by, at); err != nil {
		return err
	}
	if lineNo < 1 || lineNo > len(j.state.Lines) || len(j.state.Lines[lineNo-1].Cost) == 0 || !text(reason) {
		return fmt.Errorf("%w: a release names a line of the job with a cost side and a reason", ErrInvalid)
	}
	line := &j.state.Lines[lineNo-1]
	if expected != len(line.Cost) {
		return fmt.Errorf("%w: COST side of line %d is at version %d", ErrSideVersion, lineNo, len(line.Cost))
	}
	if status := j.CostStatus(lineNo); status == StatusMatched || status == StatusReleased {
		return fmt.Errorf("%w: the cost side of line %d is %s", ErrAccrualClosed, lineNo, status)
	}
	last := line.Cost[len(line.Cost)-1]
	v := SideVersion{Side: SideCost, No: expected + 1, PartyID: last.PartyID, PartyRevision: last.PartyRevision,
		Amount: kernel.Money{Currency: last.Amount.Currency}, Status: StatusReleased, Reason: reason, By: by, At: at.UTC(), ChangeType: ChangeCancellation}
	line.Cost = append(line.Cost, v)
	j.recordLine(eventAccrualReleased, at, lineNo, SideCost, v.No)
	return nil
}

// Cancel cancels an OPEN job with a reason when none of its sell sides is invoiced (credit notes return them first)
// and no creditor invoice matched, nor a person released, any of its cost sides; its applied quotes are free for
// another job.
func (j *FreightJob) Cancel(reason, by string, at time.Time) error {
	if err := j.open(by, at); err != nil {
		return err
	}
	if !text(reason) {
		return fmt.Errorf("%w: a cancellation needs a reason", ErrInvalid)
	}
	for _, l := range j.state.Lines {
		if n := len(l.Sell); n > 0 && l.Sell[n-1].Status == StatusInvoiced {
			return fmt.Errorf("%w: line %d, debit note %s", ErrInvoiced, l.No, l.Sell[n-1].InvoiceID)
		}
		if status := j.CostStatus(l.No); status != "" && status != StatusAccrued {
			return fmt.Errorf("%w: the cost side of line %d is %s", ErrAccrualMatched, l.No, status)
		}
	}
	j.state.State, j.state.CancelReason, j.state.CancelledBy, j.state.CancelledAt = JobCancelled, reason, by, at.UTC()
	j.record(eventJobCancelled, at, 0)
	return nil
}

// Profit is a job's economics in the functional currency, per charge code and in total: revenue from the latest sell
// sides (invoiced ones at their debit note's local amount; Invoiced is that part), cost from the cost sides: what
// creditor invoices matched, at their ACCOUNTING rates (Matched), plus what is still accrued of the latest versions
// (Accrued).
type Profit struct {
	Currency kernel.CurrencyCode
	Lines    []CodeProfit
	Revenue  int64
	Invoiced int64
	Cost     int64
	Matched  int64
	Accrued  int64
	Profit   int64
}

// CodeProfit is the estimated revenue, cost and profit of one charge code.
type CodeProfit struct {
	ChargeCode string
	Revenue    int64
	Cost       int64
	Profit     int64
}

// Profit sums the latest versions of the sides.
func (j *FreightJob) Profit() Profit {
	out := Profit{Currency: j.state.FunctionalCurrency}
	index := map[string]int{}
	for _, l := range j.state.Lines {
		i, ok := index[l.ChargeCode]
		if !ok {
			i = len(out.Lines)
			index[l.ChargeCode] = i
			out.Lines = append(out.Lines, CodeProfit{ChargeCode: l.ChargeCode})
		}
		if n := len(l.Sell); n > 0 {
			out.Lines[i].Revenue += l.Sell[n-1].Local
			if l.Sell[n-1].Status == StatusInvoiced {
				out.Invoiced += l.Sell[n-1].Local
			}
		}
		if n := len(l.Cost); n > 0 {
			v, c := l.Cost[n-1], j.consumed[l.No]
			_, local := CurrentCost(v.Amount.Minor, v.Local, v.Status, c)
			out.Lines[i].Cost += local
			out.Matched += c.Local
			out.Accrued += local - c.Local
		}
	}
	for i := range out.Lines {
		out.Lines[i].Profit = out.Lines[i].Revenue - out.Lines[i].Cost
		out.Revenue += out.Lines[i].Revenue
		out.Cost += out.Lines[i].Cost
	}
	out.Profit = out.Revenue - out.Cost
	return out
}

// EstimatedRevenue is the job's revenue per charge code in the functional currency (minor units) at the ESTIMATE rate:
// for each code, the sum over its charge lines of the local amount of the line's sell side as it was converted when it
// was an estimate. That is the rate in force at the business time of the version (side converts with RateEstimate at
// the time of the command that wrote it): a rate recorded later does not move the figure, while a revision of the
// side, or a re-rating or re-evaluation that writes a new version, converts again and does. A line without a sell
// side, or with a zero one, adds nothing; a code that sells nothing is absent.
//
// This is not Profit's revenue. Profit follows the latest sell version, and once a line is invoiced that version
// carries the debit note's local amount at the invoice's or the accounting rate, so issuing an invoice moves it. An
// apportionment by revenue records the figure it divided on and the close compares it again, and an invoice issued in
// between must not refuse the close. So an INVOICED side is read through the version the debit note replaced: the
// latest version before it that is not INVOICED, which has the same amount (IssueDebitNote copies it) at the estimate
// rate (a credit note returns a side to a copy of that estimate, so an invoiced side always has one behind it). An
// INVOICED version with no such version before it cannot be written by IssueDebitNote; if a stored job had one, its
// own local amount is used, the nearest figure that is always defined. While nothing is invoiced the two agree, and a
// line in the functional currency has no rate, so they agree for it always.
func (j *FreightJob) EstimatedRevenue() map[string]int64 {
	out := map[string]int64{}
	for _, l := range j.state.Lines {
		n := len(l.Sell)
		if n == 0 {
			continue
		}
		v := l.Sell[n-1]
		if v.Status == StatusInvoiced {
			for k := n - 2; k >= 0; k-- {
				if l.Sell[k].Status != StatusInvoiced {
					v = l.Sell[k]
					break
				}
			}
		}
		if v.Local != 0 {
			out[l.ChargeCode] += v.Local
		}
	}
	return out
}

// Exposure is a debtor's exposure on the job in the functional currency while the job is open or closed: the sell not
// yet billed (ESTIMATED sides, WIP) and what is open of its debit notes, their unreversed lines' local amount in
// proportion to what receipts have not settled. A closed job's debit notes are still owed (十之二 1); a cancelled job
// counts nothing.
func (j *FreightJob) Exposure(debtor string) (unbilled, billed int64) {
	if j.state.State != JobOpen && j.state.State != JobClosed {
		return 0, 0
	}
	for _, l := range j.state.Lines {
		if n := len(l.Sell); n > 0 && l.Sell[n-1].PartyID == debtor && l.Sell[n-1].Status != StatusInvoiced {
			unbilled += l.Sell[n-1].Local
		}
	}
	for _, n := range j.state.Notes {
		if n.Kind == KindDebitNote && n.State == NoteIssued && n.DebtorPartyID == debtor {
			amount, local := j.Remaining(n.ID)
			billed += proportion(local, amount-n.Settled, amount)
		}
	}
	return unbilled, billed
}

// Debtors lists the debtors of the job's sell sides, as their latest versions name them.
func (j *FreightJob) Debtors() []string {
	var out []string
	for _, l := range j.state.Lines {
		if n := len(l.Sell); n > 0 && !slices.Contains(out, l.Sell[n-1].PartyID) {
			out = append(out, l.Sell[n-1].PartyID)
		}
	}
	return out
}

func (j *FreightJob) record(kind string, at time.Time, version int) {
	j.recordLine(kind, at, 0, "", version)
}

// recordLine records an event of the job; line and side events name the line, the side and its version.
func (j *FreightJob) recordLine(kind string, at time.Time, line int, side string, version int) {
	j.pending = append(j.pending, Event{Type: kind, At: at.UTC(), TenantID: j.state.TenantID, SubjectID: j.state.JobID,
		LegalEntityID: j.state.LegalEntityID, Version: version, ShipmentID: j.state.ShipmentID, LineNo: line, Side: side})
}

// Stamp records when FIN entered what was written since the job was loaded (T1).
func (j *FreightJob) Stamp(entered time.Time) {
	e := entered.UTC()
	st := &j.state
	if st.EnteredAt.IsZero() {
		st.EnteredAt = e
	}
	if st.State == JobCancelled && st.CancelEnteredAt.IsZero() {
		st.CancelEnteredAt = e
	}
	for i := range st.Bases {
		if st.Bases[i].EnteredAt.IsZero() {
			st.Bases[i].EnteredAt = e
		}
	}
	for i := range st.Recognitions { // V2.162
		if st.Recognitions[i].EnteredAt.IsZero() {
			st.Recognitions[i].EnteredAt = e
		}
	}
	for i := range st.Closures {
		if st.Closures[i].EnteredAt.IsZero() {
			st.Closures[i].EnteredAt = e
		}
	}
	for i := range st.Lines {
		l := &st.Lines[i]
		if l.EnteredAt.IsZero() {
			l.EnteredAt = e
		}
		for k := range l.Sell {
			if l.Sell[k].EnteredAt.IsZero() {
				l.Sell[k].EnteredAt = e
			}
		}
		for k := range l.Cost {
			if l.Cost[k].EnteredAt.IsZero() {
				l.Cost[k].EnteredAt = e
			}
		}
	}
	for i := range st.Notes {
		if st.Notes[i].EnteredAt.IsZero() {
			st.Notes[i].EnteredAt = e
		}
	}
}

// RestoreJob rebuilds a stored job.
func RestoreJob(st JobState) (*FreightJob, error) {
	st.Bases = append([]Basis(nil), st.Bases...)
	st.Lines = slices.Clone(st.Lines)
	st.Notes = slices.Clone(st.Notes)
	st.Recognitions, st.Closures = slices.Clone(st.Recognitions), slices.Clone(st.Closures)
	s := stored{bases: len(st.Bases), lines: len(st.Lines), notes: len(st.Notes), recognitions: len(st.Recognitions), closures: len(st.Closures),
		sell: map[int]int{}, cost: map[int]int{}}
	for i, r := range st.Recognitions {
		if r.No != i+1 {
			return nil, fmt.Errorf("%w: recognition %d stored as %d", ErrInvalid, i+1, r.No)
		}
	}
	for i, c := range st.Closures {
		if c.No != i+1 {
			return nil, fmt.Errorf("%w: closure %d stored as %d", ErrInvalid, i+1, c.No)
		}
	}
	notes := map[string]*Note{}
	for i := range st.Notes {
		n := &st.Notes[i]
		n.Lines = append([]NoteLine(nil), n.Lines...)
		notes[n.ID] = n
		for k, l := range n.Lines {
			if l.No != k+1 || l.JobLineNo < 1 || l.JobLineNo > len(st.Lines) {
				return nil, fmt.Errorf("%w: line %d of note %s", ErrInvalid, k+1, n.ID)
			}
		}
	}
	for i, b := range st.Bases {
		if b.No != i+1 {
			return nil, fmt.Errorf("%w: basis %d", ErrInvalid, i+1)
		}
	}
	for i := range st.Lines {
		l := &st.Lines[i]
		l.Sell, l.Cost = append([]SideVersion(nil), l.Sell...), append([]SideVersion(nil), l.Cost...)
		if l.No != i+1 || len(l.Sell)+len(l.Cost) == 0 {
			return nil, fmt.Errorf("%w: charge line %d", ErrInvalid, i+1)
		}
		for k, v := range l.Sell {
			if v.No != k+1 || v.Side != SideSell {
				return nil, fmt.Errorf("%w: sell side of line %d", ErrInvalid, i+1)
			}
			if v.Status == StatusInvoiced {
				n := notes[v.InvoiceID]
				if n == nil || v.InvoiceLineNo < 1 || v.InvoiceLineNo > len(n.Lines) || n.Lines[v.InvoiceLineNo-1].JobLineNo != l.No {
					return nil, fmt.Errorf("%w: invoiced sell side of line %d", ErrInvalid, i+1)
				}
			}
		}
		for k, v := range l.Cost {
			if v.No != k+1 || v.Side != SideCost {
				return nil, fmt.Errorf("%w: cost side of line %d", ErrInvalid, i+1)
			}
		}
		s.sell[l.No], s.cost[l.No] = len(l.Sell), len(l.Cost)
	}
	return &FreightJob{state: st, stored: s}, nil
}

// State returns a copy for persistence and read models.
func (j *FreightJob) State() JobState {
	st := j.state
	st.Bases = append([]Basis(nil), st.Bases...)
	st.Lines = slices.Clone(st.Lines)
	for i := range st.Lines {
		st.Lines[i].Sell = append([]SideVersion(nil), st.Lines[i].Sell...)
		st.Lines[i].Cost = append([]SideVersion(nil), st.Lines[i].Cost...)
	}
	st.Notes = slices.Clone(st.Notes)
	for i := range st.Notes {
		st.Notes[i].Lines = append([]NoteLine(nil), st.Notes[i].Lines...)
	}
	return st
}

// AddedNotes returns the notes issued since the job was loaded and the stored debit notes cancelled since, in their
// new state.
func (j *FreightJob) AddedNotes() (notes []Note, cancelled []Note) {
	st := j.State()
	for _, id := range j.cancelled {
		for _, n := range st.Notes[:j.stored.notes] {
			if n.ID == id {
				cancelled = append(cancelled, n)
			}
		}
	}
	return st.Notes[j.stored.notes:], cancelled
}

// Added returns what was written since the job was loaded: bases, new lines and new side versions (of any line).
// AddedHistory returns the recognition dates and closures recorded since the job was loaded (V2.162).
func (j *FreightJob) AddedHistory() ([]Recognition, []Closure) {
	return j.state.Recognitions[j.stored.recognitions:], j.state.Closures[j.stored.closures:]
}

func (j *FreightJob) Added() (bases []Basis, lines []ChargeLine, sides []SideVersion, lineOf []int) {
	st := j.State()
	bases = st.Bases[j.stored.bases:]
	lines = st.Lines[j.stored.lines:]
	for _, l := range st.Lines {
		for _, v := range l.Sell[min(j.stored.sell[l.No], len(l.Sell)):] {
			sides, lineOf = append(sides, v), append(lineOf, l.No)
		}
		for _, v := range l.Cost[min(j.stored.cost[l.No], len(l.Cost)):] {
			sides, lineOf = append(sides, v), append(lineOf, l.No)
		}
	}
	return bases, lines, sides, lineOf
}

func (j *FreightJob) Pending() []Event { return append([]Event(nil), j.pending...) }

// Acknowledge is permitted only after the transaction holding the job and its Outbox events commits.
func (j *FreightJob) Acknowledge() {
	j.pending, j.cancelled = nil, nil
	j.stored = stored{bases: len(j.state.Bases), lines: len(j.state.Lines), notes: len(j.state.Notes), recognitions: len(j.state.Recognitions),
		closures: len(j.state.Closures), sell: map[int]int{}, cost: map[int]int{}}
	for _, l := range j.state.Lines {
		j.stored.sell[l.No], j.stored.cost[l.No] = len(l.Sell), len(l.Cost)
	}
}

// ErrNotClosable refuses closing a job that does not meet the conditions (V2.162; 十 2).
var ErrNotClosable = errors.New("fin: FIN_JOB_NOT_CLOSABLE: a job is closed with its revenue recognition date, every sell side invoiced, every cost side matched or released and its pools closed")

// Recognition answers the job's latest revenue recognition date (V2.162).
func (j *FreightJob) Recognition() (Recognition, bool) {
	if n := len(j.state.Recognitions); n > 0 {
		return j.state.Recognitions[n-1], true
	}
	return Recognition{}, false
}

// RecordRecognition records an OPEN job's revenue recognition date (V2.162; 十 1): the departure's only as the first,
// a manual change with its reason and a date that changes.
func (j *FreightJob) RecordRecognition(on, source, reason, by string, at time.Time) error {
	if err := j.open(by, at); err != nil {
		return err
	}
	if _, err := time.Parse(time.DateOnly, on); err != nil {
		return fmt.Errorf("%w: the recognition date %q", ErrInvalid, on)
	}
	latest, recorded := j.Recognition()
	if recorded && at.Before(latest.At) {
		return fmt.Errorf("%w: a recognition date recorded at %s, before the one recorded at %s", ErrInvalid, at.UTC().Format(time.RFC3339),
			latest.At.Format(time.RFC3339))
	}
	switch source {
	case RecognitionDeparture:
		if recorded {
			return fmt.Errorf("%w: the job's recognition date is recorded already (%s)", ErrInvalidTransition, latest.On)
		}
		reason = ""
	case RecognitionManual:
		if !text(reason) {
			return fmt.Errorf("%w: a recognition date changed by hand needs a reason", ErrInvalid)
		}
		if recorded && latest.On == on {
			return fmt.Errorf("%w: the recognition date is %s already", ErrInvalid, on)
		}
	default:
		return fmt.Errorf("%w: a recognition date is the departure's or MANUAL", ErrInvalid)
	}
	j.state.Recognitions = append(j.state.Recognitions, Recognition{No: len(j.state.Recognitions) + 1, On: on, Source: source, Reason: reason, By: by,
		At: at.UTC()})
	j.record(eventRecognition, at, len(j.state.Recognitions))
	return nil
}

// Closable answers what keeps an OPEN job from closing (V2.162; 十 2 and, after the review, 十之二): its recognition
// date, the sell sides neither invoiced nor at zero, the cost sides neither matched nor released or held by an invoice
// disputed or awaiting a variance approval (the matches are set before), and the open pools the caller names.
func (j *FreightJob) Closable(openPools []string) []string {
	var why []string
	if _, ok := j.Recognition(); !ok {
		why = append(why, "no revenue recognition date")
	}
	for _, l := range j.state.Lines {
		if n := len(l.Sell); n > 0 && l.Sell[n-1].Status != StatusInvoiced && l.Sell[n-1].Amount.Minor != 0 {
			why = append(why, fmt.Sprintf("line %d's sell side not invoiced", l.No))
		}
		if status := j.CostStatus(l.No); status != "" && status != StatusMatched && status != StatusReleased {
			why = append(why, fmt.Sprintf("line %d's cost side %s", l.No, status))
		}
		if j.consumed[l.No].Held {
			why = append(why, fmt.Sprintf("line %d's cost held: an invoice matched to it is disputed or awaits a variance approval", l.No))
		}
	}
	for _, p := range openPools {
		why = append(why, "pool "+p+" open")
	}
	return why
}

// Close closes an OPEN job that is closable (V2.162; 十 2).
func (j *FreightJob) Close(openPools []string, by string, at time.Time) error {
	if err := j.open(by, at); err != nil {
		return err
	}
	if why := j.Closable(openPools); len(why) > 0 {
		return fmt.Errorf("%w: %s", ErrNotClosable, strings.Join(why, "; "))
	}
	j.state.State = JobClosed
	j.state.Closures = append(j.state.Closures, Closure{No: len(j.state.Closures) + 1, Kind: ClosureClose, By: by, At: at.UTC()})
	j.record(eventJobClosed, at, len(j.state.Closures))
	return nil
}

// Reopen reopens a CLOSED job with a reason (V2.162; 十 3).
func (j *FreightJob) Reopen(reason, by string, at time.Time) error {
	switch {
	case j.state.State != JobClosed:
		return fmt.Errorf("%w: the job is %s", ErrInvalidTransition, j.state.State)
	case !text(reason):
		return fmt.Errorf("%w: a reopening needs a reason", ErrInvalid)
	case blank(by) || at.IsZero():
		return fmt.Errorf("%w: a change names its author and time", ErrInvalid)
	case at.Before(j.lastChange()):
		return fmt.Errorf("%w: business time %s before the job's last change", ErrInvalid, at.UTC().Format(time.RFC3339))
	}
	j.state.State = JobOpen
	j.state.Closures = append(j.state.Closures, Closure{No: len(j.state.Closures) + 1, Kind: ClosureReopen, Reason: reason, By: by, At: at.UTC()})
	j.record(eventJobReopened, at, len(j.state.Closures))
	return nil
}
