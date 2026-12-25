// Package api is the published language of FIN (Freight Job Economics) V0.2, N1 step 8: each legal entity's finance
// policy (functional currency, book, exchange rates, tax treatments of charge codes, number series of notes), the
// freight job of a house shipment with its estimated charges (from the accepted quote, RATE's PricingBasis v1, or
// entered by hand), the debit notes billing them on the issued house document and the credit notes reversing those,
// and its profit; debtors' billing profiles; debtors' credit accounts with manual holds, which DOC asks before issuing
// a house document (CreditStatus v1, C7). It imports only the standard library and the kernel.
//
// FIN asks before its own transaction (T3): FUL's CostDriver v1 for the shipment, RATE's PricingBasis v1 for the
// quote, DOC's TransportDocumentSnapshot v1 for a debit note, ORG's legal entity, party roles and party identity. It
// never writes to them. V0.3 adds settlement: debtor receipts recorded from bank or ERP evidence and allocated to
// debit notes, and debtor statements. V0.4 adds consol cost pools; V0.5 creditor invoices matched to accruals, cost
// variance approval, the release of accruals and the closing of pools; V0.6 creditor payments. Fapiao, postings and
// recognition come later.
package api

import (
	"context"
	"errors"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// OpenFinancePolicy records a legal entity's functional currency and book code, once (UL-08: jobs freeze them). The
// legal entity must be VERIFIED in ORG.
type OpenFinancePolicy struct {
	CommandID          string
	TenantID           string
	ActorID            string
	LegalEntityID      string
	FunctionalCurrency kernel.CurrencyCode
	BookCode           string
	OccurredAt         time.Time
}

// Rate types: ESTIMATE converts estimates; INVOICE and ACCOUNTING come into use with invoices and postings.
const (
	RateEstimate   = "ESTIMATE"
	RateInvoice    = "INVOICE"
	RateAccounting = "ACCOUNTING"
)

// RecordExchangeRate adds an exchange rate to a legal entity's policy: one unit of From is Rate × 10^−Scale units of
// the functional currency in [ValidFrom, ValidUntil), a period of at most a year; FromDigits and ToDigits are the two
// currencies' ISO 4217 minor digits, which the kernel checks. Entries of one type and currency never overlap
// (FIN_RATE_OVERLAP); an entry's rate never changes. OD-5 B: the ACCOUNTING rate is a monthly rate set by the
// accountant.
type RecordExchangeRate struct {
	CommandID        string
	TenantID         string
	ActorID          string
	LegalEntityID    string
	ExpectedRevision int64
	RateType         string
	From             kernel.CurrencyCode
	Rate             int64
	Scale            int
	FromDigits       int
	ToDigits         int
	ValidFrom        time.Time
	ValidUntil       time.Time
	Source           string
	OccurredAt       time.Time
}

// EndExchangeRate ends an entry's period earlier, once, with a reason, to correct a wrong entry: the new end lies
// within the entry's period, and no charge may have been converted at the entry at or after it (FIN_RATE_IN_USE). A
// corrected entry is then recorded from the new end.
type EndExchangeRate struct {
	CommandID        string
	TenantID         string
	ActorID          string
	LegalEntityID    string
	ExpectedRevision int64
	EntryNo          int
	ValidUntil       time.Time
	Reason           string
	OccurredAt       time.Time
}

// OpenFreightJob opens the job of a house shipment under the shipment's legal entity (OD-1 A: one job per shipment
// and legal entity that is not cancelled). FIN reads FUL's CostDriver v1 (the shipment DRAFT or PLANNED, by AIR or
// SEA) and the legal entity's policy; the job freezes the legal entity, functional currency, book and customer.
type OpenFreightJob struct {
	CommandID  string
	TenantID   string
	ActorID    string
	JobID      string
	ShipmentID string
	OccurredAt time.Time
}

// ApplyPricingBasis applies an accepted quote to the job for one of the shipment's orders: FIN reads RATE's
// PricingBasis v1 and FUL's CostDriver v1 first; the quote must back the order in the shipment, for the job's legal
// entity and customer (FIN_NOT_PRICEABLE). Each quote line becomes a charge line with a sell estimate for the
// customer and a cost estimate when it has one, converted at FIN's ESTIMATE rate (FIN_RATE_MISSING). A quote is applied
// to a job once, and a quote and order to one job of the tenant (FIN_BASIS_APPLIED): another shipment of the order, or
// another order of the quote in the same shipment, takes manual lines.
type ApplyPricingBasis struct {
	CommandID        string
	TenantID         string
	ActorID          string
	JobID            string
	ExpectedRevision int64
	QuoteID          string
	OrderID          string
	OccurredAt       time.Time
}

// RateFreightJob asks RATE to rate the job's shipment (PricingBasis v1 SHIPMENT_ESTIMATE, RATE V0.5) at the
// service level given, with an optional via and carrier: FUL's CostDriver v1 gives the route and cargo as planned, and
// RATE prices both sides (the customer's card, then the tariff; the given carrier's cards, else the lowest total). ORG
// confirms the customer as a debtor and each supplier as a creditor. Every rated line becomes a RATED charge line with a
// sell side for the customer and a cost side for the supplier, converted at FIN's ESTIMATE rate; a charge RATE could
// not rate is left to a person (manual lines). A job is priced by its accepted quotes or by one rated estimate
// (FIN_BASIS_APPLIED); a shipment RATE cannot rate is FIN_NOT_PRICEABLE. Receipt.Version is the number of lines added;
// the charges RATE could not rate are listed by RATE's basis (GetPricingBasis with the job's basis id). A command retried
// after FUL's plan changed is an idempotency conflict: ask again with a new command id.
type RateFreightJob struct {
	CommandID        string
	TenantID         string
	ActorID          string
	JobID            string
	ExpectedRevision int64
	ServiceLevel     string
	Via              string
	Carrier          string
	OccurredAt       time.Time
}

// RateConsolCostPool asks RATE to rate the pool's consolidation on the BUY side (PricingBasis v1
// CONSOL_COST_ESTIMATE) for the lane and service level given and its carrier (the carrier's cards; without one, the
// lowest total): PHY's PhysicalCostBasis v1 gives the mode and the cargo of the live houses. Every rated cost becomes a
// RATED pool cost line, ACCRUED for its supplier at the ESTIMATE rate and apportioned by Method; a pool takes one rated
// estimate (FIN_BASIS_APPLIED). As for jobs, RATE's basis lists the costs it could not rate, and a command retried after
// PHY's consolidation changed is an idempotency conflict.
type RateConsolCostPool struct {
	CommandID        string
	TenantID         string
	ActorID          string
	PoolID           string
	ExpectedRevision int64
	Carrier          string
	Origin           string
	Destination      string
	Via              string
	ServiceLevel     string
	Method           string
	OccurredAt       time.Time
}

// ChargeSide is a side entered by hand: the debtor of a sell side (an ORG party in the CUSTOMER or OVERSEAS_AGENT
// role for the job's legal entity) or the creditor of a cost side (CARRIER, CO_LOADER or OVERSEAS_AGENT; empty
// while not known), and the amount, not negative.
type ChargeSide struct {
	PartyID string
	Amount  kernel.Money
}

// RecordChargeLine adds a charge line entered by hand, with a sell side, a cost side or both, and a reason.
type RecordChargeLine struct {
	CommandID        string
	TenantID         string
	ActorID          string
	JobID            string
	ExpectedRevision int64
	ChargeCode       string
	Description      string
	Sell             *ChargeSide
	Cost             *ChargeSide
	Reason           string
	OccurredAt       time.Time
}

// Sides of a charge line.
const (
	SideSell = "SELL"
	SideCost = "COST"
)

// ReviseChargeSide writes the next version of a line's side with a reason; ExpectedSideVersion 0 adds the side the
// line lacks (never a cost on a quote's discount line). A side keeps its debtor or creditor unless Value.PartyID names
// another. Amounts are bounded by 10^15 minor units.
type ReviseChargeSide struct {
	CommandID           string
	TenantID            string
	ActorID             string
	JobID               string
	ExpectedRevision    int64
	LineNo              int
	Side                string
	ExpectedSideVersion int
	Value               ChargeSide
	Reason              string
	OccurredAt          time.Time
	// DataCorrection (since V2.137) states that a cost side's revision corrects our own entry; otherwise FIN names the change
	// by its amount and currency (AMOUNT_INCREASE, AMOUNT_DECREASE, AMOUNT_UNCHANGED, CURRENCY_CHANGE).
	DataCorrection bool `json:",omitempty"`
}

// CancelFreightJob cancels an open job with a reason, such as a cancelled shipment; its applied quotes become free
// for another job.
// RecordRevenueRecognition records a job's revenue recognition date from its departure (V2.162; 验收标准_阶段8 十 1):
// the platform's worker's, once; the date is the departure's in the legal entity's time zone.
type RecordRevenueRecognition struct {
	CommandID        string
	TenantID         string
	ActorID          string
	JobID            string
	ExpectedRevision int64
	RecognizedOn     string // YYYY-MM-DD
	OccurredAt       time.Time
}

// ChangeRevenueRecognition changes a job's revenue recognition date with a reason (十 1): the finance manager's.
type ChangeRevenueRecognition struct {
	CommandID        string
	TenantID         string
	ActorID          string
	JobID            string
	ExpectedRevision int64
	RecognizedOn     string // YYYY-MM-DD
	Reason           string
	OccurredAt       time.Time
}

// CloseFreightJob closes a job: its recognition date recorded, every sell side invoiced, every cost side matched or
// released, its pools closed (十 2). A closed job does not change until it is reopened.
type CloseFreightJob struct {
	CommandID        string
	TenantID         string
	ActorID          string
	JobID            string
	ExpectedRevision int64
	OccurredAt       time.Time
}

// ReopenFreightJob reopens a closed job with a reason (十 3): the finance manager's.
type ReopenFreightJob struct {
	CommandID        string
	TenantID         string
	ActorID          string
	JobID            string
	ExpectedRevision int64
	Reason           string
	OccurredAt       time.Time
}

type CancelFreightJob struct {
	CommandID        string
	TenantID         string
	ActorID          string
	JobID            string
	ExpectedRevision int64
	Reason           string
	OccurredAt       time.Time
}

// Tax treatments of a charge code in a legal entity (the tax adviser confirms each code): international freight
// forwarding is exempt from VAT and takes ordinary fapiao only, domestic services are taxable at a rate, disbursements
// pass through. A charged amount is what the debtor pays; the fapiao splits out the tax.
const (
	TaxExemptIntlFreight = "EXEMPT_INTL_FREIGHT_FORWARDING"
	TaxTaxable           = "TAXABLE"
	TaxPassThrough       = "PASS_THROUGH_DISBURSEMENT"
)

// SetChargeTaxTreatment records the next version of a charge code's tax treatment in a legal entity's policy, in
// force from EffectiveFrom (YYYY-MM-DD), later than the code's latest version; RateBP is a TAXABLE code's VAT rate in
// basis points (1 to 3000). It is refused when a debit note of the legal entity bills the code on or after that date
// (FIN_TAX_TREATMENT_IN_USE).
type SetChargeTaxTreatment struct {
	CommandID        string
	TenantID         string
	ActorID          string
	LegalEntityID    string
	ExpectedRevision int64
	ChargeCode       string
	Treatment        string
	RateBP           int
	EffectiveFrom    string
	OccurredAt       time.Time
}

// Note kinds and states: a debit note is ISSUED until credit notes reverse all its lines.
const (
	KindDebitNote  = "DEBIT_NOTE"
	KindCreditNote = "CREDIT_NOTE"

	NoteIssued    = "ISSUED"
	NoteCancelled = "CANCELLED_BY_CREDIT_NOTE"
)

// RegisterInvoiceSeries fixes a legal entity's numbering of a note kind, once (numbers from idp-platform-go, MD-28): a
// template such as DN{seq:6}, DN{yy}{seq:5} or CN{yyyy}{mm}-{seq:4} — a literal prefix of one to ten capital letters,
// digits or hyphens, then literals, the date tokens {yyyy}, {yy}, {mm}, {q} and one {seq:N} with N from 4 to 10 —
// whose numbers are 5 to 20 capital letters, digits and hyphens. The sequence resets by the finest date token (year,
// quarter, month, or never) and a note takes the period of its invoice date; numbers are drawn at issue without gaps
// within a period. FirstNumber starts the sequence: of a template that never resets, or, for one that resets, of the
// period of FirstPeriodDate (YYYY-MM-DD; needed when FirstNumber is above 1, as FIN keeps no time zone of the legal
// entity to place the registration's instant). The debit and credit note prefixes never start one another.
type RegisterInvoiceSeries struct {
	CommandID        string
	TenantID         string
	ActorID          string
	LegalEntityID    string
	ExpectedRevision int64
	Kind             string
	Template         string
	FirstNumber      int64
	FirstPeriodDate  string
	OccurredAt       time.Time
}

// Buyer kinds of a billing profile.
const (
	BuyerCNEnterprise = "CN_ENTERPRISE"
	BuyerForeign      = "FOREIGN"
)

// SetBillingProfile records the next version of a debtor's billing profile (MD-21): FIN reads the debtor's identity
// from ORG and freezes the invoice title (the registered name; a foreign buyer's English name when ORG has one) and,
// for a Chinese enterprise, the taxpayer number (its unified social credit code in ORG, required). The registered
// address, phone, bank and account are the enterprise's own, optional, never a person's contact (a sole trader, code
// 92..., takes neither phone nor account); EvidenceRef is the reference of the document they were checked against
// (letters, digits, space and . _ : / # -, up to 200; no names). ExpectedVersion is the latest version read, 0 for a new
// profile.
type SetBillingProfile struct {
	CommandID         string
	TenantID          string
	ActorID           string
	DebtorPartyID     string
	ExpectedVersion   int
	BuyerKind         string
	RegisteredAddress string
	RegisteredPhone   string
	BankName          string
	BankAccount       string
	EvidenceRef       string
	OccurredAt        time.Time
}

// IssueDebitNote bills sell sides of a job to one debtor (CargoWise INV): the job's lines in LineNos, whose latest sell
// side is not billed, not zero and the debtor's. FIN asks DOC for the shipment's issued house document, a HAWB, an HBL
// or a house sea waybill, and bills a job of either mode: a surrendered HBL still answers its issued version
// (FIN_NO_ISSUED_DOCUMENT without a house document, or when its valid version was issued after OccurredAt: a note
// backdated before an amendment's issue is refused). FIN asks ORG for the debtor's role and identity; the debtor's
// billing profile must name it as ORG does (FIN_NO_BILLING_PROFILE, FIN_BILLING_PROFILE_STALE). Currency is the
// functional currency, which converts other lines at the INVOICE rate, or the currency of every line, converted into
// the functional currency at the ACCOUNTING rate. Every charge code needs a tax treatment in force at InvoiceDate
// (YYYY-MM-DD, the date of the issue; FIN_TAX_TREATMENT_MISSING). The note freezes the profile version, the credit
// account's payment terms with the due date (due on the invoice date without an account) and the document, and takes
// the next number of the debit note series (FIN_NO_SERIES); its billed sides become INVOICED.
type IssueDebitNote struct {
	CommandID        string
	TenantID         string
	ActorID          string
	JobID            string
	ExpectedRevision int64
	InvoiceID        string
	DebtorPartyID    string
	LineNos          []int
	Currency         kernel.CurrencyCode
	InvoiceDate      string
	OccurredAt       time.Time
}

// IssueCreditNote reverses whole lines of an issued debit note of the job with a reason (CargoWise CRD): LineNos are
// the debit note's lines, each reversed once, at the debit note's amounts, conversion and tax, negated. A credit note
// reduces what the debtor owes, and the lines it leaves on the debit note total more than zero (a discount line goes
// with, or after, the lines it discounts). The note takes the next number of the credit note series. The reversed sides
// return to ESTIMATED at their amount, converted at the ESTIMATE rate in force (FIN_RATE_MISSING without one), to be
// revised or billed again; with WriteOff they return at zero, a waived charge. A debit note with every line reversed
// becomes CANCELLED_BY_CREDIT_NOTE.
type IssueCreditNote struct {
	CommandID        string
	TenantID         string
	ActorID          string
	JobID            string
	ExpectedRevision int64
	InvoiceID        string
	DebitNoteID      string
	LineNos          []int
	Reason           string
	WriteOff         bool
	InvoiceDate      string
	OccurredAt       time.Time
}

// Payment term bases and credit hold reasons.
const (
	TermsFromInvoiceDate = "INVOICE_DATE"
	TermsFromMonthEnd    = "END_OF_MONTH"

	HoldManual    = "MANUAL"
	HoldOverLimit = "OVER_LIMIT"
	HoldOverdue   = "OVERDUE"
)

// SetCreditTerms opens or changes a debtor's credit account with a legal entity: the limit in the functional
// currency and the payment terms. The debtor must hold the CUSTOMER or OVERSEAS_AGENT role for the legal entity in
// ORG. ExpectedRevision is 0 for a new account.
type SetCreditTerms struct {
	CommandID        string
	TenantID         string
	ActorID          string
	LegalEntityID    string
	DebtorPartyID    string
	ExpectedRevision int64
	Limit            kernel.Money
	PaymentDays      int
	PaymentBasis     string
	OccurredAt       time.Time
}

// PlaceCreditHold holds a debtor's credit with a reason (OD-8 A: by a credit controller): DOC then refuses to issue
// the debtor's house documents (C7).
type PlaceCreditHold struct {
	CommandID        string
	TenantID         string
	ActorID          string
	LegalEntityID    string
	DebtorPartyID    string
	ExpectedRevision int64
	Code             string
	Reason           string
	OccurredAt       time.Time
}

// ReleaseCreditHold releases the hold with a reason.
type ReleaseCreditHold struct {
	CommandID        string
	TenantID         string
	ActorID          string
	LegalEntityID    string
	DebtorPartyID    string
	ExpectedRevision int64
	Reason           string
	OccurredAt       time.Time
}

// Evidence sources of a debtor receipt and the reasons to cancel one.
const (
	EvidenceBank = "BANK"
	EvidenceERP  = "ERP"

	ReceiptEnteredInError = "ENTERED_IN_ERROR"
	ReceiptReturned       = "PAYMENT_RETURNED"
)

// RecordDebtorReceipt records money received from a debtor of a legal entity, from bank or ERP evidence (OD-2 B: FIN
// keeps the settlement status of debit notes; the cash book, bank reconciliation and exchange differences stay in the
// ERP). Amount is what the bank account was credited with; BankCharges, in the same currency and not above the amount,
// is what banks deducted on the way and the legal entity bears: the debtor is credited with both. ReceivedOn is the
// civil date received (YYYY-MM-DD), not after the day of the command and not more than 366 days before it.
// EvidenceRef is a reference (a bank statement line, an ERP voucher), never free text; a legal entity records a piece
// of evidence once (FIN_EVIDENCE_USED) until that receipt is cancelled. The debtor must hold the CUSTOMER or
// OVERSEAS_AGENT role for the legal entity in ORG. A payment in another currency than the notes it pays is entered at
// the amount it settles in the notes' currency.
type RecordDebtorReceipt struct {
	CommandID      string
	TenantID       string
	ActorID        string
	ReceiptID      string
	LegalEntityID  string
	DebtorPartyID  string
	Amount         kernel.Money
	BankCharges    kernel.Money
	ReceivedOn     string
	EvidenceSource string
	EvidenceRef    string
	OccurredAt     time.Time
}

// ReceiptAllocation is an amount of a receipt for a debit note.
type ReceiptAllocation struct {
	InvoiceID string
	Amount    kernel.Money
}

// AllocateDebtorReceipt settles debit notes from a receipt: each an ISSUED debit note of the receipt's legal entity,
// debtor and currency (FIN_NOT_ALLOCATABLE), named once, with a positive amount within what the receipt has
// unallocated and the note has open (FIN_OVER_ALLOCATED). Date is the civil date of the command, not before the date
// received or a note's invoice date. What stays unallocated is on account.
type AllocateDebtorReceipt struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ReceiptID        string
	ExpectedRevision int64
	Allocations      []ReceiptAllocation
	Date             string
	OccurredAt       time.Time
}

// ReverseDebtorReceiptAllocation reverses one allocation of a receipt with a reason, once: its debit note is open
// again for the amount, which is back on account. Date is the civil date of the command, on or after the allocation's.
type ReverseDebtorReceiptAllocation struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ReceiptID        string
	ExpectedRevision int64
	AllocationNo     int
	Reason           string
	Date             string
	OccurredAt       time.Time
}

// CancelDebtorReceipt cancels a receipt that settles nothing (its allocations reversed first), entered in error or
// returned by the bank. Date is the civil date of the command.
type CancelDebtorReceipt struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ReceiptID        string
	ExpectedRevision int64
	Reason           string // ReceiptEnteredInError or ReceiptReturned
	Date             string
	OccurredAt       time.Time
}

// Apportionment methods of a consol cost pool (OD-6 A: CHARGEABLE is the default of both modes) and the stages an
// apportionment is based on: the houses' loaded facts (ACTUAL), or the attach plan scope while loading evidence is
// not complete (PLANNED, to be re-apportioned once it is).
const (
	MethodChargeable = "CHARGEABLE"
	MethodVolume     = "VOLUME"
	MethodPieces     = "PIECES"
	MethodManual     = "MANUAL"
	// MethodGrossWeight divides by each house's gross weight in grams (unit GRM; planned at PLANNED, loaded at ACTUAL),
	// as CargoWise's Gross Weight method does (FIN V0.8).
	MethodGrossWeight = "GROSS_WEIGHT"
	// MethodShipment gives each house that takes part an equal share (unit SHP), as CargoWise's Shipment method does
	// (FIN V0.8).
	MethodShipment = "SHIPMENT"
	// MethodContainerCount divides by the number of containers each house is in (unit CNT) and MethodTEU by the tenths
	// of a TEU of those containers (unit DTE; a 20-foot container is 10, a 40-foot 20), as CargoWise's Container Count
	// and TEU methods do (FIN V0.9). They exist at ACTUAL only, with every container sealed: a house's containers are
	// known once it is stuffed.
	MethodContainerCount = "CONTAINER_COUNT"
	MethodTEU            = "TEU"
	// MethodRevenue divides by the revenue of the same charge code on each house's freight job (unit REV: minor units of
	// the functional currency at the estimate rate), as CargoWise's Revenue method does (FIN V0.10). It reads FIN's own
	// jobs, so it exists at both stages.
	MethodRevenue = "REVENUE"
	// MethodRetained keeps lines' costs on the consolidation (FIN V0.5), with a reason, once PHY reports it cancelled
	// or without a house left: the consolidation's own cost, such as dead freight, as CargoWise leaves a consol charge
	// on the consol when it is not apportioned.
	MethodRetained = "RETAINED"

	BasisActual  = "ACTUAL"
	BasisPlanned = "PLANNED"
)

// OpenConsolCostPool opens the consol cost pool of a consolidation (FIN V0.4, FB3): FIN reads PHY's
// PhysicalCostBasis v1; the consolidation must be an air consolidation, an LCL co-load or an LCL consolidation in the
// forwarder's own container (AIR_CONSOL, SEA_LCL_COLOAD or SEA_LCL_OWN) and not cancelled, and its operating legal
// entity, VERIFIED in ORG, becomes the pool's (FIN_CROSS_LEGAL_ENTITY otherwise; cross-entity pools
// come with intercompany charges). One pool per consolidation and legal entity (UL-08); the pool freezes the
// functional currency and book. Matching creditor invoices and closing the pool come with FB4.
type OpenConsolCostPool struct {
	CommandID       string
	TenantID        string
	ActorID         string
	PoolID          string
	ConsolidationID string
	OccurredAt      time.Time
}

// RecordConsolCost adds a cost line of the whole consolidation to the pool, entered by hand with a reason: a charge
// code, the supplier's reference (the MAWB, the co-loader or CFS booking; optional), the line's default apportionment
// method, and the amount, converted at the ESTIMATE rate (FIN_RATE_MISSING). Cost.PartyID names the creditor (CARRIER,
// CO_LOADER or OVERSEAS_AGENT for the pool's legal entity), or stays empty while not known.
//
// Since V2.104 LoadUnitNo names one container of the consolidation (1 to 999; 0, the default, is the whole
// consolidation) in a sea LCL pool: the line is divided only over the houses loaded in that container, by what each has
// in it, once the container is sealed (FIN_POOL_NO_BASIS before), and not by CONTAINER_COUNT or TEU (FIN_INVALID).
// Finance may leave houses of the container out (NotUsed); no house outside it takes part. A house that changes
// container after an apportionment follows its cargo at the next one, and finance may instead attribute its former
// share (its own loss, or the consolidation's exception cost, with a voucher), as for a house that left.
type RecordConsolCost struct {
	CommandID        string
	TenantID         string
	ActorID          string
	PoolID           string
	ExpectedRevision int64
	ChargeCode       string
	Description      string
	SupplierRef      string
	Method           string
	Cost             ChargeSide
	Reason           string
	OccurredAt       time.Time
	LoadUnitNo       int `json:",omitempty"` // left out of the request hash when 0, so earlier commands hash as they did
	// Loose (since V2.131; 验收标准 八.8 1) records the line for the loose cargo of an air consolidation: divided over what
	// each house has loaded in loose tenders; with no LoadUnitNo. Since V2.131 LoadUnitNo may name an air consolidation's
	// ULD: divided over the houses' parts on it once its build-up is completed. A line of an air consolidation apportioned
	// once keeps its scope (八.8 3).
	Loose bool `json:",omitempty"`
}

// ReviseConsolCost writes the next version of a pool cost line with a reason; the line keeps its creditor unless
// Value.PartyID names another. ExpectedVersion is the line's latest version read (FIN_COST_VERSION).
type ReviseConsolCost struct {
	CommandID        string
	TenantID         string
	ActorID          string
	PoolID           string
	ExpectedRevision int64
	LineNo           int
	ExpectedVersion  int
	Value            ChargeSide
	Reason           string
	OccurredAt       time.Time
	// MoveToLoadUnit moves the line, from this version on, to LoadUnitNo (since V2.104; 0 is the whole consolidation);
	// without it the line keeps its container. Both are left out of the request hash when unset.
	MoveToLoadUnit bool `json:",omitempty"`
	LoadUnitNo     int  `json:",omitempty"`
	Loose          bool `json:",omitempty"` // with MoveToLoadUnit, to the loose cargo (since V2.131)
	// CreditVoucher (since V2.132) is the carrier's credit note. Since V2.137 (the owner's seventeenth decision) no carrier's
	// document is asked before the carrier's invoice; it is kept as a reference when given.
	CreditVoucher string `json:",omitempty"`
	// DataCorrection (since V2.137) states that the revision corrects our own entry; otherwise FIN names the change by its
	// amount and currency (AMOUNT_INCREASE, AMOUNT_DECREASE, AMOUNT_UNCHANGED, CURRENCY_CHANGE).
	DataCorrection bool `json:",omitempty"`
}

// ManualShare is a hand-given share of one house shipment, in the line's currency.
type ManualShare struct {
	ShipmentID string
	Amount     int64
}

// Who is responsible for a consolidation's exception cost in an attribution; PENDING is a cost whose cause is not
// established yet, which does not stop the close of the pool.
const (
	PartyCarrier       = "CARRIER"
	PartyWarehouse     = "WAREHOUSE"
	PartyOwnOperations = "OWN_OPERATIONS"
	PartyPending       = "PENDING"
)

// AttributionStatement states who bears a house's former share of one cost line (since FIN V2.93), in the line's
// currency: the house's re-routing loss, which its own job bears, and the consolidation's exception cost with the party
// responsible for it (empty when Exception is 0) and a free reference. Voucher is required, except that under F3
// ONLY_WHEN_AMOUNT_MOVES (since FIN V2.97) an attribution that is not a correction and has both at 0 (all of the line
// goes to the cargo that remains) has none; Reason and Voucher are both required when the statement replaces a
// different attribution in force on the line (a correction), whatever F3 says.
type AttributionStatement struct {
	LineNo         int
	ShipmentID     string
	Loss           int64
	Exception      int64
	Party          string
	PartyReference string
	Voucher        string
	Reason         string
}

// PreviewConsolCostApportionment computes the division of pool cost lines' latest versions over the house jobs
// (LineNos; every line when empty) and stores it as a preview, as ApportionConsolCosts did in one step until FIN V2.91:
// it is submitted by SubmitConsolCostApportionment, and nothing else is written (no share, no job cost, no current
// apportionment). It is refused with FIN_POOL_IN_WORK while PHY's basis shows a container of the consolidation in
// REWORK. The preview records a fingerprint of what it was computed on: the basis revision, each load unit and packing
// list with its digest and its reworks with their ends, the live houses and their jobs and figures, each cost line's
// version and cost, and, for a line by REVENUE, the revenue it read. The receipt's Version is the preview's number. FIN
// reads PHY's PhysicalCostBasis v1 first: the basis is the houses' loaded facts when every house has
// loading evidence (ACTUAL), the attach plan scope otherwise (PLANNED). Every live house needs an OPEN job of the
// pool's legal entity (FIN_POOL_JOB_MISSING). Method overrides each line's default: CHARGEABLE weighs by the air
// chargeable weight or the LCL W/M freight tonnes, by the reference data's rule in force for the pool's mode, which the
// line records (since V2.118; 6000 cm³ per kg to 500 g, and 1 m³ per 1000 kg, in MEASURE-2026-12-S1); VOLUME by volume; PIECES
// by packs (FIN_POOL_UNIT, FIN_POOL_NO_BASIS); MANUAL divides one line by Manual shares, naming every house once and
// summing to the line's amount (FIN_MANUAL_SHARES), with a reason. Shares conserve the line's amount and its local
// amount exactly (largest remainder, ties to the first shipment). A new apportionment supersedes earlier ones line by
// line. Since FIN V0.5 each line's current cost is divided (what creditor invoices matched plus what is still
// accrued); RETAINED keeps the lines' costs on the consolidation with a reason, and only once PHY reports it cancelled
// or without houses. Since FIN V0.8 GROSS_WEIGHT weighs by each house's gross weight in grams and SHIPMENT gives each
// house that takes part the same share (the minor units left over go to the first houses in shipment order), and
// NotUsed names live houses of PHY's basis that take no part in these lines, as CargoWise's Is Used box: the quantities,
// the amounts and the stage are those of the houses that take part (ACTUAL when every one of them has loaded packs), and
// a house left out keeps a share of each line marked not used, with quantity 0, no unit and amounts 0 (every live house
// still needs an OPEN job). A house is named once (FIN_INVALID), each is there now and not every house is left out
// (FIN_NOT_USED_HOUSES since V2.191), and RETAINED takes none.
// MANUAL names the houses that take part and no other. To leave different houses out of different lines, apportion
// the lines in separate commands. A house left out of a line stays out of it: a command that names no NotUsed keeps,
// line by line, the houses the line's latest apportionment left out (those still live), until AllHouses takes every
// live house in again or another NotUsed replaces the list; AllHouses with NotUsed is refused, and so is a carried
// list that leaves no house taking part. Since FIN V0.9 CONTAINER_COUNT weighs by the number of containers each
// house that takes part is in and TEU by the tenths of a TEU of those containers, from the load units PHY's basis
// tells. They need every house that takes part loaded (stage ACTUAL) and every load unit of the consolidation sealed
// (status CLOSED in PHY): otherwise they are refused with FIN_POOL_NO_BASIS, because a house part-loaded into the
// sealed units would be counted in fewer containers than it ends up in. A unit that was planned and never opened is
// removed in PHY first; a stuffing opened on a unit and left empty is given up in PHY (CancelLoadExecution), and the
// unit is then removed or stuffed again. They are refused too when no house that takes part is in a container. TEU is
// refused with FIN_POOL_UNIT when a unit a house that takes part is in is missing from the basis's load units or is
// given without a TEU. A command that names no
// LineNos takes every line, so on a pool with a line by CONTAINER_COUNT or TEU it is refused as a whole until the
// containers are sealed: name the other lines to apportion them earlier. A cost line can carry any method but RETAINED
// as its default through RecordConsolCost and through RateConsolCostPool (its Method applies to every rated line); no
// other command names a line's method. Since FIN V0.10 REVENUE weighs each house that takes part by the revenue of its
// freight job under the cost line's own charge code, in the functional currency: each sell side's local amount as it
// was converted when that version was written, at the ESTIMATE rate in force at its business time. A rate recorded
// later does not move it; a revision of the side, or a re-rating or re-evaluation that writes a new version, converts
// again and does move it, and the close then asks for a new apportionment. An invoice issued for the job does not
// change it. It is accepted at PLANNED and at ACTUAL. A house without revenue under the code gets
// a zero share; when none that takes part has any, or one has a negative revenue under it (a quote's discount line),
// the command is refused with FIN_POOL_NO_BASIS naming the code. Each share records the revenue it used (quantity,
// unit REV). The revenue is read in the command's transaction under the jobs' locks, and the close of the pool reads it
// again: a line by REVENUE whose houses' revenue has changed since is refused with FIN_POOL_NOT_CLOSABLE until it is
// apportioned again.
//
// Since FIN V2.93 a house that PHY lists among the former houses of the consolidation and that holds a used share on
// the apportionment in force of a line has a former share on it, pending finance's confirmation: it is not in the
// house's profit, and a preview of the line is refused with FIN_ATTRIBUTION_MISSING, naming the line, the house and the
// former share (the loss it would bear by default, for reference), until Attributions state who bears it. For each such
// house an attribution gives its re-routing loss (a share its own job bears, which must be OPEN), the consolidation's
// exception cost with the party responsible (CARRIER, WAREHOUSE, OWN_OPERATIONS, or PENDING while that is not
// established) and a voucher; a loss or an exception cost below 0, or losses and exception costs above the line's cost,
// are refused naming the line. What remains of the line's cost is divided over the live houses by the line's method
// (MANUAL: the manual shares sum to it); the line's local cost is divided over the remainder and each loss and
// exception cost by the same largest remainder, in proportion to the amounts in the line's currency. With no live house
// the remainder is to be allocated on the line. An attribution in force is carried when the line is apportioned again
// and none is stated for the house; the remainder follows a change of the line's cost, and the preview is refused when
// the carried amounts no longer fit. A statement that differs from the one in force is a correction and needs a reason.
// Each attribution records the house's departure as its business date. A RETAINED line takes attributions too and
// retains the remainder.
type PreviewConsolCostApportionment struct {
	CommandID        string
	TenantID         string
	ActorID          string
	PoolID           string
	ExpectedRevision int64
	LineNos          []int
	Method           string
	Manual           []ManualShare
	NotUsed          []string `json:",omitempty"` // left out of the request hash when empty, so earlier commands hash as they did
	AllHouses        bool     `json:",omitempty"` // likewise when false
	Reason           string
	// Attributions state who bears the former share of each house that left the consolidation (FIN V2.93); likewise.
	Attributions []AttributionStatement `json:",omitempty"`
	OccurredAt   time.Time
}

// ApportionConsolCostInOneStep is a preview and its submission in one command (since FIN V2.98), allowed while the
// legal entity's setting F4 is ONE_STEP_WITHOUT_OPENED_OR_LEFT. It takes the input of a preview without attributions
// (lines, method, manual shares, houses left out, all houses, reason) and, in one transaction, reads PHY's basis, locks
// the jobs, reads the policy, the revenue of a line by REVENUE and the settings, makes the checks of a preview and of a
// submission, and writes an apportionment that names no preview, with the settings version in force and ActorID as its
// submitter. Nothing is stored as a preview. It carries the attributions in force as a submission would (F9 included)
// and states none. The receipt's Version is the apportionment's number, and ConsolCostsApportioned.v1, which names the
// apportionment's number and no preview, is its event, as for a submission. It is refused with FIN_ONE_STEP_REFUSED,
// naming the reason and the way out (preview the lines and submit the preview), while F4 does not allow it, while the
// pool holds a former share pending finance's confirmation, while a line apportioned has not been apportioned from a
// preview since a rework ended, and while a carried attribution has to be stated again (F9 RECONFIRM, or KEEP_RATIO
// with a cost not above 0); with FIN_POOL_IN_WORK while a container is in rework; and with FIN_CONFIRMER_ASKED_REWORK
// as a submission is. Its action is authorized as the other actions of the pool are.
type ApportionConsolCostInOneStep struct {
	CommandID        string
	TenantID         string
	ActorID          string
	PoolID           string
	ExpectedRevision int64
	LineNos          []int
	Method           string
	Manual           []ManualShare
	NotUsed          []string `json:",omitempty"` // left out of the request hash when empty, as in a preview
	AllHouses        bool     `json:",omitempty"` // likewise when false
	Reason           string
	OccurredAt       time.Time
}

// SubmitConsolCostApportionment writes the apportionment of a preview (PreviewNo, the receipt's Version of the preview
// command), as ApportionConsolCosts wrote one until FIN V2.91, linked to the preview; its receipt's Version is the
// apportionment's number and ConsolCostsApportioned.v1 is its event. FIN reads PHY's basis and the pool again and
// refuses with FIN_PREVIEW_STALE, naming what changed, when what the preview was computed on is not the same: preview
// again. It is refused with FIN_POOL_IN_WORK while a container is in rework, with FIN_PREVIEW_SUBMITTED when the
// preview was submitted already, and with FIN_CONFIRMER_ASKED_REWORK when ActorID asked for a rework of the
// consolidation's containers that has ended and that no earlier submitted apportionment carried as ended: another
// finance user submits. Since FIN V2.93 a preview that carries a new or changed attribution of a house that left is
// refused with FIN_ATTRIBUTION_CONFIRMER, naming the house and the person, when ActorID asked for the rework that
// unloaded that house (whatever the rework's end) or ended its place in the consolidation (detached or transferred it):
// another finance user submits. An attribution carried unchanged needs no such check.
type SubmitConsolCostApportionment struct {
	CommandID        string
	TenantID         string
	ActorID          string
	PoolID           string
	ExpectedRevision int64
	PreviewNo        int
	OccurredAt       time.Time
}

// Receipt confirms a committed command; replaying the command returns it again. SubjectID is the legal entity (policy),
// the job (job and note commands), the debtor (billing profile), <legal entity>/<debtor> (credit account), the debtor
// receipt, the pool (pool commands), the creditor invoice, the creditor payment or the fapiao record; Version is the
// rate entry recorded or ended, the tax treatment set, the series registered, the variance threshold set, the pricing
// basis applied, the charge line recorded, the side version written (a release's too), the billing profile version, the
// terms version set, the hold placed or released, the last allocation written or the one reversed, the pool cost line
// recorded, the cost version written, the preview stored or the apportionment made, the closure made or reopened, the
// matches of an invoice, or its dispute opened or resolved, the last allocation of a creditor payment written or the
// one reversed (0 for opening a policy, job or pool, cancelling a job, issuing a note, recording or cancelling a debtor
// receipt, a creditor invoice or a creditor payment, approving a variance, and fapiao record commands); Number is the
// number of a note issued. For a billing profile NewRevision is its version.
type Receipt struct {
	CommandID   string
	SubjectID   string
	NewRevision int64
	Version     int
	Number      string
	// Notice is what a command says besides its receipt, the same on a replay: a settings proposal that tightens the
	// company names the legal entities whose own values stay looser as approved exceptions.
	Notice string
}

// FinSettingEntry is one value proposed for one setting in one scope: the company (ScopeKind TENANT, no ScopeID) or a
// legal entity (LEGAL_ENTITY and its ID). Threshold is the parameter of the value that asks for one (F1
// NOT_ABOVE_THRESHOLD): an amount in the legal entity's functional currency, which is refused in another currency.
type FinSettingEntry struct {
	ScopeKind string
	ScopeID   string
	Key       string
	Value     string
	Threshold *kernel.Money
}

// ProposeFinSettingsChange proposes the entries together, with a reason, as the change set ChangeID (the command's
// subject; Receipt.SubjectID). The proposal is recorded at FIN's clock, never at a business time; EffectiveAt is when
// it is to take effect, not before now (zero: at once). A change set that only tightens or keeps is approved on the
// spot (Receipt.Version is the settings version it made); one that loosens a value, or sets a legal entity's value
// looser than the company's, waits for ApproveFinSettingsChange by another actor. The configuration it would make is
// checked as a whole, each legal entity named must have a finance policy, and the actor needs the permission
// ConfigureSettings, granted by name only. Receipt.NewRevision is the records of the change set: 1, or 2 when it was
// approved on the spot.
//
// OnboardingID (V2.102, batch F) holds the change set for that onboarding: it is not approved when it is proposed, not even when it
// only tightens, its approver is never its proposer, and until it is approved or cancelled no other change set of the tenant is
// proposed or approved (SETTINGS_ONBOARDING_WAITING: confirm the onboarding, or withdraw it). It is the platform's onboarding that
// holds one, in the consultant's own name: the action is ActionProposeHeldSettings, granted only with the platform's mark besides
// ConfigureSettings by name, so that no one else can freeze a tenant's settings with a made-up onboarding.
type ProposeFinSettingsChange struct {
	CommandID    string
	TenantID     string
	ActorID      string
	ChangeID     string
	Entries      []FinSettingEntry
	Reason       string
	EffectiveAt  time.Time
	OnboardingID string `json:",omitempty"`
}

// ApproveFinSettingsChange approves a change set that waits for a second person. The approver is not the proposer
// (SETTINGS_SAME_ACTOR: have another approver approve it) and needs the permission ApproveSettings, granted by name
// only. The change set takes effect at its effective time, or at the approval when that is later. Receipt.Version is
// the settings version it made.
//
// A tenant whose onboarding declared a single administrator (DeclareFinSingleAdministrator) may have a loosening
// approved by its own proposer, but only with a written risk acknowledgement of 1 to 2000 characters in
// RiskAcknowledgement (SETTINGS_ACKNOWLEDGEMENT: give it); the acknowledgement is stored with the approval and listed in
// the exception report. Another approver gives none, and without the declaration the proposer is refused as before.
type ApproveFinSettingsChange struct {
	CommandID           string
	TenantID            string
	ActorID             string
	ChangeID            string
	RiskAcknowledgement string `json:",omitempty"`
}

// DeclareFinSingleAdministrator records that the tenant declared a single administrator in the onboarding OnboardingID,
// proposed by ProposedBy and confirmed by ActorID, the customer's owner (two different people), who named AdministratorID
// as the one administrator (not the consultant ProposedBy). Only that administrator may approve their own loosening. It is the platform's
// onboarding that calls it, once the owner has confirmed; it needs the permission DeclareSingleAdministrator, granted by
// name only and not by ConfigureSettings, so that a configurer alone cannot make it. It is recorded once for each
// onboarding, never withdrawn, and idempotent by command id. Receipt.SubjectID is the onboarding.
type DeclareFinSingleAdministrator struct {
	CommandID       string
	TenantID        string
	ActorID         string
	OnboardingID    string
	ProposedBy      string
	AdministratorID string
}

// ReviewFinSelfApprovedSettingsChange records the review of a change set that its own proposer approved as the tenant's single
// administrator (V2.102, batch F), one by one: Conclusion is ACCEPTED or NOT_ACCEPTED, and a NOT_ACCEPTED has a Note (1 to 2000
// characters; given for ACCEPTED too, it has the same length). The reviewer is never the person who approved it, needs the
// permission ReviewSettingsExceptions, granted by name only, and reviews a change set once: a review is immutable and replayed by its
// command id. A NOT_ACCEPTED changes no setting: undoing the change is a normal change set (ProposeFinSettingsChange). Receipt.SubjectID
// is the change set.
type ReviewFinSelfApprovedSettingsChange struct {
	CommandID  string
	TenantID   string
	ActorID    string
	ChangeID   string
	Conclusion string
	Note       string `json:",omitempty"`
}

// RefuseFinSettingsChange is an approver's refusal of a change set that waits for approval, with a reason: it is
// recorded as a cancellation of kind refused, status REFUSED, and cannot be approved. A change set approved already is
// cancelled instead (CancelFinSettingsChange) while it is not in force. It needs the permission ApproveSettings,
// granted by name only.
type RefuseFinSettingsChange struct {
	CommandID string
	TenantID  string
	ActorID   string
	ChangeID  string
	Reason    string
}

// CancelFinSettingsChange cancels a change set that is not in force yet, proposed or approved with a time to come, with
// a reason. One in force cannot be cancelled: a rollback is a new change set. It needs the permission
// ConfigureSettings or the permission ApproveSettings (so that an approver can clear a far-off change set that stands in
// the way); the role it was cancelled in is recorded.
type CancelFinSettingsChange struct {
	CommandID string
	TenantID  string
	ActorID   string
	ChangeID  string
	Reason    string
}

// RequestCostReview asks finance to review the costs of a loss-making job (FIN V2.99). ProfitVersion is the profit
// version the requester saw (JobProfit.ProfitVersion). In one transaction FIN locks the job, reads the settings and
// computes the profit; it refuses, each with its way out, a job that is not OPEN (FIN_REVIEW_JOB_NOT_OPEN), a profit
// not below 0 (FIN_REVIEW_NOT_A_LOSS), another profit version (FIN_REVIEW_STALE: read it again) and a job with a
// request not yet resolved (FIN_REVIEW_OPEN, naming it). It records the figures, the basis, the settings version and
// the profit version as they were, with FIN's clock, and the actor as the requester, and changes no amount. The
// receipt's SubjectID is the request (CRR-<n>), its NewRevision 1 and its Version the number n; a replay answers it
// again. It needs the permission RequestCostReview.
type RequestCostReview struct {
	CommandID     string
	TenantID      string
	ActorID       string
	JobID         string
	ProfitVersion string
	Reason        string
}

// Outcomes of a cost review's resolution: finance corrected the costs through the ordinary commands, or found them
// right.
const (
	ReviewCostCorrected = "COST_CORRECTED"
	ReviewNoChange      = "NO_CHANGE"
)

// ResolveCostReview ends a request with its outcome and a note: by a person other than the requester
// (FIN_REVIEW_SAME_ACTOR), once (FIN_REVIEW_RESOLVED). It changes no amount; COST_CORRECTED only says that finance
// corrected the costs through the ordinary commands. The receipt's SubjectID is the request and its NewRevision 2. It
// needs the permission ResolveCostReview.
type ResolveCostReview struct {
	CommandID string
	TenantID  string
	ActorID   string
	RequestID string
	Outcome   string
	Note      string
}

// MarkAfterTheFactReviewed marks a legal entity's ISO week (YYYY-Www, Monday 00:00 to Monday 00:00 UTC by the
// apportionments' system time) reviewed, with a note of 1 to 2000 characters (FIN V2.102, batch B). It records the size
// and the digest of the week's list as it is then, so that a list that changes later is visible in
// GetAfterTheFactReview. The reviewer is neither the submitter nor the previewer of any line of that list
// (FIN_AFTER_THE_FACT_REVIEWER: another person reviews), a week is reviewed again when its list differs from the latest
// review's, in size or digest, and is refused only when it is the list already reviewed (FIN_AFTER_THE_FACT_REVIEWED: there is
// nothing new to review), each review keeping its own number, from 1 without a gap, its size and its digest, and only once it has ended, from the next Monday at 00:00 UTC by FIN's clock (FIN_AFTER_THE_FACT_WEEK_NOT_ENDED: review it
// from that Monday; a week that has not begun is FIN_AFTER_THE_FACT_WEEK_NOT_BEGUN). The receipt's SubjectID is "<legal entity>/<week>", its
// NewRevision the review's number (1 for the first) and its Version the list's size. It needs the permission ReviewAfterTheFact, granted by name only, and
// ReadProfit as well, so that the reviewer can read the list they sign.
//
// Conclusion (batch F) is ACCEPTED or NOT_ACCEPTED, and a NOT_ACCEPTED has a note: the note is 1 to 2000 characters when given. The review
// records the lines it covers, that is the list at that time; GetAfterTheFactReview says, for each line, the review that covers it. A
// NOT_ACCEPTED changes nothing else: what it found is put right by the ordinary commands.
type MarkAfterTheFactReviewed struct {
	CommandID     string
	TenantID      string
	ActorID       string
	LegalEntityID string
	Week          string
	Conclusion    string
	Note          string `json:",omitempty"`
}

// Commands is FIN's command entry point.
type Commands interface {
	OpenFinancePolicy(ctx context.Context, cmd OpenFinancePolicy) (Receipt, error)
	RecordExchangeRate(ctx context.Context, cmd RecordExchangeRate) (Receipt, error)
	EndExchangeRate(ctx context.Context, cmd EndExchangeRate) (Receipt, error)
	OpenFreightJob(ctx context.Context, cmd OpenFreightJob) (Receipt, error)
	ApplyPricingBasis(ctx context.Context, cmd ApplyPricingBasis) (Receipt, error)
	RateFreightJob(ctx context.Context, cmd RateFreightJob) (Receipt, error)
	RateConsolCostPool(ctx context.Context, cmd RateConsolCostPool) (Receipt, error)
	RecordChargeLine(ctx context.Context, cmd RecordChargeLine) (Receipt, error)
	ReviseChargeSide(ctx context.Context, cmd ReviseChargeSide) (Receipt, error)
	CancelFreightJob(ctx context.Context, cmd CancelFreightJob) (Receipt, error)
	ChangeRevenueRecognition(ctx context.Context, cmd ChangeRevenueRecognition) (Receipt, error) // V2.162
	CloseFreightJob(ctx context.Context, cmd CloseFreightJob) (Receipt, error)
	OpenAccountingPeriod(ctx context.Context, cmd OpenAccountingPeriod) (Receipt, error)
	CloseAccountingPeriod(ctx context.Context, cmd CloseAccountingPeriod) (Receipt, error)
	SetPostingKey(ctx context.Context, cmd SetPostingKey) (Receipt, error)
	ReissuePostingInstruction(ctx context.Context, cmd ReissuePostingInstruction) (Receipt, error)
	ReopenFreightJob(ctx context.Context, cmd ReopenFreightJob) (Receipt, error)
	SetCreditTerms(ctx context.Context, cmd SetCreditTerms) (Receipt, error)
	PlaceCreditHold(ctx context.Context, cmd PlaceCreditHold) (Receipt, error)
	ReleaseCreditHold(ctx context.Context, cmd ReleaseCreditHold) (Receipt, error)
	SetChargeTaxTreatment(ctx context.Context, cmd SetChargeTaxTreatment) (Receipt, error)
	RegisterInvoiceSeries(ctx context.Context, cmd RegisterInvoiceSeries) (Receipt, error)
	SetBillingProfile(ctx context.Context, cmd SetBillingProfile) (Receipt, error)
	IssueDebitNote(ctx context.Context, cmd IssueDebitNote) (Receipt, error)
	IssueCreditNote(ctx context.Context, cmd IssueCreditNote) (Receipt, error)
	RecordDebtorReceipt(ctx context.Context, cmd RecordDebtorReceipt) (Receipt, error)
	AllocateDebtorReceipt(ctx context.Context, cmd AllocateDebtorReceipt) (Receipt, error)
	ReverseDebtorReceiptAllocation(ctx context.Context, cmd ReverseDebtorReceiptAllocation) (Receipt, error)
	CancelDebtorReceipt(ctx context.Context, cmd CancelDebtorReceipt) (Receipt, error)
	OpenConsolCostPool(ctx context.Context, cmd OpenConsolCostPool) (Receipt, error)
	RecordConsolCost(ctx context.Context, cmd RecordConsolCost) (Receipt, error)
	ReviseConsolCost(ctx context.Context, cmd ReviseConsolCost) (Receipt, error)
	PreviewConsolCostApportionment(ctx context.Context, cmd PreviewConsolCostApportionment) (Receipt, error)
	SubmitConsolCostApportionment(ctx context.Context, cmd SubmitConsolCostApportionment) (Receipt, error)
	ApportionConsolCostInOneStep(ctx context.Context, cmd ApportionConsolCostInOneStep) (Receipt, error)
	SetCostVarianceThreshold(ctx context.Context, cmd SetCostVarianceThreshold) (Receipt, error)
	ApproveCostVarianceThreshold(ctx context.Context, cmd ApproveCostVarianceThreshold) (Receipt, error)
	RefuseCostVarianceThreshold(ctx context.Context, cmd RefuseCostVarianceThreshold) (Receipt, error)
	RecordCreditorInvoice(ctx context.Context, cmd RecordCreditorInvoice) (Receipt, error)
	MatchCreditorInvoice(ctx context.Context, cmd MatchCreditorInvoice) (Receipt, error)
	ApproveCostVariance(ctx context.Context, cmd ApproveCostVariance) (Receipt, error)
	DisputeCreditorInvoice(ctx context.Context, cmd DisputeCreditorInvoice) (Receipt, error)
	ResolveCreditorInvoiceDispute(ctx context.Context, cmd ResolveCreditorInvoiceDispute) (Receipt, error)
	CancelCreditorInvoice(ctx context.Context, cmd CancelCreditorInvoice) (Receipt, error)
	ReleaseJobAccrual(ctx context.Context, cmd ReleaseJobAccrual) (Receipt, error)
	ReleasePoolAccrual(ctx context.Context, cmd ReleasePoolAccrual) (Receipt, error)
	RequestPoolAccrualRelease(ctx context.Context, cmd RequestPoolAccrualRelease) (Receipt, error)
	ConfirmPoolAccrualRelease(ctx context.Context, cmd ConfirmPoolAccrualRelease) (Receipt, error)
	CloseConsolCostPool(ctx context.Context, cmd CloseConsolCostPool) (Receipt, error)
	ReopenConsolCostPool(ctx context.Context, cmd ReopenConsolCostPool) (Receipt, error)
	RecordCreditorPayment(ctx context.Context, cmd RecordCreditorPayment) (Receipt, error)
	AllocateCreditorPayment(ctx context.Context, cmd AllocateCreditorPayment) (Receipt, error)
	ReverseCreditorPaymentAllocation(ctx context.Context, cmd ReverseCreditorPaymentAllocation) (Receipt, error)
	CancelCreditorPayment(ctx context.Context, cmd CancelCreditorPayment) (Receipt, error)
	RequestFapiao(ctx context.Context, cmd RequestFapiao) (Receipt, error)
	RecordFapiaoIssued(ctx context.Context, cmd RecordFapiaoIssued) (Receipt, error)
	RecordFapiaoFailed(ctx context.Context, cmd RecordFapiaoFailed) (Receipt, error)
	RecordRedLetter(ctx context.Context, cmd RecordRedLetter) (Receipt, error)
	ProposeFinSettingsChange(ctx context.Context, cmd ProposeFinSettingsChange) (Receipt, error)
	ApproveFinSettingsChange(ctx context.Context, cmd ApproveFinSettingsChange) (Receipt, error)
	CancelFinSettingsChange(ctx context.Context, cmd CancelFinSettingsChange) (Receipt, error)
	RefuseFinSettingsChange(ctx context.Context, cmd RefuseFinSettingsChange) (Receipt, error)
	DeclareFinSingleAdministrator(ctx context.Context, cmd DeclareFinSingleAdministrator) (Receipt, error)
	ReviewFinSelfApprovedSettingsChange(ctx context.Context, cmd ReviewFinSelfApprovedSettingsChange) (Receipt, error)
	RequestCostReview(ctx context.Context, cmd RequestCostReview) (Receipt, error)
	ResolveCostReview(ctx context.Context, cmd ResolveCostReview) (Receipt, error)
	MarkAfterTheFactReviewed(ctx context.Context, cmd MarkAfterTheFactReviewed) (Receipt, error)
}

// Actions an Authorizer decides on: the command names.
const (
	ActionOpenFinancePolicy  = "OpenFinancePolicy"
	ActionRecordExchangeRate = "RecordExchangeRate"
	ActionEndExchangeRate    = "EndExchangeRate"
	ActionOpenFreightJob     = "OpenFreightJob"
	ActionApplyPricingBasis  = "ApplyPricingBasis"
	ActionRateFreightJob     = "RateFreightJob"
	ActionRateConsolCostPool = "RateConsolCostPool"
	ActionRecordChargeLine   = "RecordChargeLine"
	ActionReviseChargeSide   = "ReviseChargeSide"
	ActionCancelFreightJob   = "CancelFreightJob"
	// V2.162: the departure's recognition date is the platform's worker's; changing it and reopening are the finance
	// manager's, by name; closing is the finance staff's
	ActionRecordRevenueRecognition = "RecordRevenueRecognition"
	ActionChangeRevenueRecognition = "ChangeRevenueRecognition"
	ActionCloseFreightJob          = "CloseFreightJob"
	ActionReopenFreightJob         = "ReopenFreightJob"
	// V2.163 (验收标准_阶段8 十一): the accounting periods and the posting keys are the finance manager's, by name; the
	// posting instructions are the platform's worker's, by name
	ActionOpenAccountingPeriod        = "OpenAccountingPeriod"
	ActionCloseAccountingPeriod       = "CloseAccountingPeriod"
	ActionSetPostingKey               = "SetPostingKey"
	ActionGeneratePostingInstructions = "GeneratePostingInstructions"
	ActionSendPostingInstruction      = "SendPostingInstruction"
	ActionAnswerPostingInstruction    = "AnswerPostingInstruction"
	ActionReissuePostingInstruction   = "ReissuePostingInstruction" // the finance manager's, by name (十一之二 1)
	ActionSetCreditTerms              = "SetCreditTerms"
	ActionPlaceCreditHold             = "PlaceCreditHold"
	ActionReleaseCreditHold           = "ReleaseCreditHold"

	ActionSetChargeTaxTreatment = "SetChargeTaxTreatment"
	ActionRegisterInvoiceSeries = "RegisterInvoiceSeries"
	ActionSetBillingProfile     = "SetBillingProfile"
	ActionIssueDebitNote        = "IssueDebitNote"
	ActionIssueCreditNote       = "IssueCreditNote"

	ActionRecordDebtorReceipt            = "RecordDebtorReceipt"
	ActionAllocateDebtorReceipt          = "AllocateDebtorReceipt"
	ActionReverseDebtorReceiptAllocation = "ReverseDebtorReceiptAllocation"
	ActionCancelDebtorReceipt            = "CancelDebtorReceipt"

	ActionOpenConsolCostPool             = "OpenConsolCostPool"
	ActionRecordConsolCost               = "RecordConsolCost"
	ActionReviseConsolCost               = "ReviseConsolCost"
	ActionPreviewConsolCostApportionment = "PreviewConsolCostApportionment"
	ActionSubmitConsolCostApportionment  = "SubmitConsolCostApportionment"
	ActionApportionConsolCostInOneStep   = "ApportionConsolCostInOneStep"

	ActionSetCostVarianceThreshold      = "SetCostVarianceThreshold"
	ActionRecordCreditorInvoice         = "RecordCreditorInvoice"
	ActionMatchCreditorInvoice          = "MatchCreditorInvoice"
	ActionApproveCostVariance           = "ApproveCostVariance"
	ActionApproveOwnCostVariance        = "ApproveOwnCostVariance" // asked besides ApproveCostVariance when the approver matched the invoice
	ActionDisputeCreditorInvoice        = "DisputeCreditorInvoice"
	ActionResolveCreditorInvoiceDispute = "ResolveCreditorInvoiceDispute"
	ActionCancelCreditorInvoice         = "CancelCreditorInvoice"
	ActionReleaseJobAccrual             = "ReleaseJobAccrual"
	ActionReleasePoolAccrual            = "ReleasePoolAccrual"
	ActionRequestPoolAccrualRelease     = "RequestPoolAccrualRelease" // since V2.137
	ActionConfirmPoolAccrualRelease     = "ConfirmPoolAccrualRelease" // since V2.137
	ActionCloseConsolCostPool           = "CloseConsolCostPool"
	ActionReopenConsolCostPool          = "ReopenConsolCostPool"

	ActionRecordCreditorPayment            = "RecordCreditorPayment"
	ActionAllocateCreditorPayment          = "AllocateCreditorPayment"
	ActionReverseCreditorPaymentAllocation = "ReverseCreditorPaymentAllocation"
	ActionCancelCreditorPayment            = "CancelCreditorPayment"

	ActionRequestFapiao      = "RequestFapiao"
	ActionRecordFapiaoIssued = "RecordFapiaoIssued"
	ActionRecordFapiaoFailed = "RecordFapiaoFailed"
	ActionRecordRedLetter    = "RecordRedLetter"

	// ConfigureSettings proposes and cancels a change of FIN's settings; ApproveSettings approves one. Both are granted
	// by name only: "fin:*" and "*" do not include them, so that a general grant never lets a person change how the
	// controls work, or approve it.
	ActionConfigureSettings = "ConfigureSettings"
	ActionApproveSettings   = "ApproveSettings"
	// ActionDeclareSingleAdministrator (V2.102) is granted by name only too; the platform's onboarding holds it.
	ActionDeclareSingleAdministrator = "DeclareSingleAdministrator"
	// ActionProposeHeldSettings and ActionApproveHeldSettings (V2.102, batch F) are the platform's onboarding's too: it proposes a change set held
	// for an onboarding in the consultant's own name, and approves it in the owner's own name. Each needs the platform's mark, besides
	// ConfigureSettings (proposing) or ApproveSettings (approving) by name, which no token carries.
	ActionProposeHeldSettings = "ProposeHeldSettings"
	ActionApproveHeldSettings = "ApproveHeldSettings"
	// ActionReviewSettingsExceptions (V2.102, batch F) reviews a single administrator's self-approval, and reads the reviews and what still
	// waits for one. It is granted by name only: "fin:*" and "*" do not include it.
	ActionReviewSettingsExceptions = "ReviewSettingsExceptions"

	// ReadProfit reads the profit queries and the cost review requests; RequestCostReview and ResolveCostReview are the
	// two commands of the cost review. "fin:*" grants all three: none changes an amount or how a control works, and the
	// rule that the resolver is not the requester is the domain's.
	ActionReadProfit        = "ReadProfit"
	ActionRequestCostReview = "RequestCostReview"
	ActionResolveCostReview = "ResolveCostReview"

	// ReviewAfterTheFact marks a week of the after-the-fact review list reviewed (FIN V2.102, batch B). It is granted by
	// name only: "fin:*" and "*" do not include it, so that a general grant never lets a person sign off the weekly
	// compensation of the LEAN profile. That the reviewer is neither the submitter nor the previewer of a line of the
	// week is the domain's rule, not a permission. The list itself is read with ReadProfit.
	ActionReviewAfterTheFact = "ReviewAfterTheFact"
)

// Authorizer decides whether a verified actor may perform an action on a subject.
type Authorizer interface {
	AuthorizeFinAction(ctx context.Context, tenantID, actorID, action, subjectID string) error
}

// Error kinds returned by Commands and Queries, wrapped around the original cause.
var (
	ErrUnauthenticated     = errors.New("fin: unauthenticated")
	ErrUnauthorized        = errors.New("fin: unauthorized")
	ErrNotFound            = errors.New("fin: not found")
	ErrConflict            = errors.New("fin: conflicts with the stored state")
	ErrIdempotencyConflict = errors.New("fin: command id reused with a different payload")
	ErrRejected            = errors.New("fin: rejected by business rules")
)

// RevenueRecognitions is the platform's (V2.162; not a route): the worker records the departure's recognition date of
// the jobs still without one.
type RevenueRecognitions interface {
	RecordRevenueRecognition(ctx context.Context, cmd RecordRevenueRecognition) (Receipt, error)
	ListJobsAwaitingRecognition(ctx context.Context, q ListJobsAwaitingRecognition) ([]JobAwaitingRecognition, error)
}

// ListJobsAwaitingRecognition asks for a tenant's OPEN jobs without a recognition date, by job id after After, at most
// Limit (500): the worker walks them a page a round.
type ListJobsAwaitingRecognition struct {
	TenantID string
	After    string
	Limit    int
}

// JobAwaitingRecognition is a job without a recognition date: its shipment, its legal entity and its revision.
type JobAwaitingRecognition struct {
	JobID         string
	ShipmentID    string
	LegalEntityID string
	Kind          string
	Revision      int64
}

// OpenAccountingPeriod opens a legal entity's month (V2.163; 验收标准_阶段8 十一 1): the first any month, then the month
// after the latest. Period is YYYY-MM.
type OpenAccountingPeriod struct {
	CommandID     string
	TenantID      string
	ActorID       string
	LegalEntityID string
	Period        string
	OccurredAt    time.Time
}

// CloseAccountingPeriod closes an OPEN month once the months before it are closed and no instruction sent in it awaits
// the ERP's answer. A closed month is not opened again.
type CloseAccountingPeriod struct {
	CommandID     string
	TenantID      string
	ActorID       string
	LegalEntityID string
	Period        string
	OccurredAt    time.Time
}

// SetPostingKey records the next version of a posting subject's key: a charge code's "REVENUE:<code>" or
// "COST:<code>" (the code as FIN writes it), or the legal entity's @RECEIVABLE, @PAYABLE, @SUSPENSE, @DEFERRED_REVENUE
// or @DEFERRED_COST.
type SetPostingKey struct {
	CommandID     string
	TenantID      string
	ActorID       string
	LegalEntityID string
	Subject       string
	PostingKey    string
	OccurredAt    time.Time
}

// GeneratePostingInstructions writes the instruction a FIN event comes to, once per source (the platform's; not a
// route): EventType, SubjectID, JobID and Version are the event's. The receipt's Notice names the instruction written.
type GeneratePostingInstructions struct {
	CommandID  string
	TenantID   string
	ActorID    string
	EventType  string
	SubjectID  string
	JobID      string
	Version    int
	OccurredAt time.Time
}

// SendPostingInstruction assigns an instruction its period and records it SENT (the platform's; not a route).
type SendPostingInstruction struct {
	CommandID     string
	TenantID      string
	ActorID       string
	InstructionID string
	OccurredAt    time.Time
}

// AnswerPostingInstruction records the ERP's answer: Acknowledged with its reference, or rejected with the reason (the
// platform's; not a route).
type AnswerPostingInstruction struct {
	CommandID     string
	TenantID      string
	ActorID       string
	InstructionID string
	Acknowledged  bool
	ERPReference  string
	Reason        string
	OccurredAt    time.Time
}

// ReissuePostingInstruction writes again an instruction the ERP rejected, under the posting keys now (十一之二 1). The
// receipt's Notice names the new instruction.
type ReissuePostingInstruction struct {
	CommandID     string
	TenantID      string
	ActorID       string
	InstructionID string
	OccurredAt    time.Time
}

// PostingInstructions is the platform's (V2.163; not a route): its worker generates the instructions of FIN's events,
// sends those pending to the ERP and records the answers.
type PostingInstructions interface {
	GeneratePostingInstructions(ctx context.Context, cmd GeneratePostingInstructions) (Receipt, error)
	SendPostingInstruction(ctx context.Context, cmd SendPostingInstruction) (PostingInstruction, error)
	AnswerPostingInstruction(ctx context.Context, cmd AnswerPostingInstruction) (Receipt, error)
	ListPostingInstructions(ctx context.Context, q ListPostingInstructions) ([]PostingInstruction, error)
	ListAccountingPeriods(ctx context.Context, q ListAccountingPeriods) ([]AccountingPeriod, error)
}

// PostingEventTypes are the FIN events instructions come of.
var PostingEventTypes = []string{DebtorInvoiceIssued, CreditNoteIssued, CreditorInvoiceMatched, CreditorInvoiceCancelled, RevenueRecognitionRecorded,
	FreightJobClosed, ConsolCostPoolClosed}
