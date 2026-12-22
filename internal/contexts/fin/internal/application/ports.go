// Package application runs FIN's use cases. Business rules stay in domain; this package orders the steps: replay
// check, authorization, questions to FUL, RATE, DOC and ORG outside any FIN transaction (rule T3), and one transaction
// for the aggregate, its Outbox events and the command receipt (rule T2).
package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	fin "go.idp.xyz/idp-cargo/internal/contexts/fin/internal/domain"
	"go.idp.xyz/idp-cargo/internal/foundation/settings"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

var (
	ErrUnauthenticated     = errors.New("fin application: unauthenticated")
	ErrUnauthorized        = errors.New("fin application: unauthorized")
	ErrIdempotencyConflict = errors.New("fin application: command id reused with a different payload")
	ErrMissingDependency   = errors.New("fin application: required dependency missing")
	ErrInvalidQuery        = errors.New("fin application: invalid query")
	ErrUnknownSource       = errors.New("fin application: FUL, RATE, DOC or ORG does not know what the command refers to")
	ErrNoPolicy            = errors.New("fin application: FIN_NO_POLICY: the legal entity has no finance policy; open one first")
	ErrNotVerified         = errors.New("fin application: the legal entity is not VERIFIED in ORG")
)

// Scope is the verified caller of a command.
type Scope struct {
	TenantID fin.TenantID
	ActorID  string
}

// Action is an action an Authorizer decides on.
type Action string

// Receipt is a committed command's result.
type Receipt struct {
	CommandID   string
	SubjectID   string
	NewRevision int64
	Version     int
	Number      string // the number of a note issued
	// Notice is what a command answers besides its receipt, kept with it so that a replay answers the same (a settings
	// proposal that tightens the company lists the legal entities whose own, looser values stay).
	Notice      string
	RequestHash string
}

type TxRunner interface {
	WithinTransaction(context.Context, func(context.Context) error) error
}

// PolicyStore loads and writes finance policies; Load locks the policy row.
type PolicyStore interface {
	Load(ctx context.Context, tenant fin.TenantID, legalEntity string) (*fin.FinancePolicy, int64, error)
	Read(ctx context.Context, tenant fin.TenantID, legalEntity string) (*fin.FinancePolicy, int64, error)
	// Find reads a policy and reports whether the legal entity has one.
	Find(ctx context.Context, tenant fin.TenantID, legalEntity string) (*fin.FinancePolicy, bool, error)
	// Shared is Find holding the policy row FOR SHARE until the transaction ends, so that a rate recorded or ended
	// (which lock it FOR NO KEY UPDATE) and a charge converted at the policy's rates take turns.
	Shared(ctx context.Context, tenant fin.TenantID, legalEntity string) (*fin.FinancePolicy, bool, error)
	Insert(context.Context, *fin.FinancePolicy) (int64, error)
	Save(context.Context, *fin.FinancePolicy, int64) (int64, error)
	// LegalEntities lists the legal entities of the tenant that have a policy, in id order, with their functional
	// currencies (read in a query's snapshot).
	LegalEntities(ctx context.Context, tenant fin.TenantID) (map[string]string, error)
}

// JobStore loads and writes freight jobs; Load locks the job row.
type JobStore interface {
	Load(ctx context.Context, tenant fin.TenantID, job string) (*fin.FreightJob, int64, error)
	Read(ctx context.Context, tenant fin.TenantID, job string) (*fin.FreightJob, int64, error)
	Insert(context.Context, *fin.FreightJob) (int64, error)
	Save(context.Context, *fin.FreightJob, int64) (int64, error)
	ForShipment(ctx context.Context, tenant fin.TenantID, shipment string) ([]*fin.FreightJob, []int64, error)
	// OpenOf lists the jobs of a legal entity that count in credit exposure (the open ones and the closed ones with a
	// debit note issued), of one customer when customer is not empty.
	OpenOf(ctx context.Context, tenant fin.TenantID, legalEntity, customer string) ([]*fin.FreightJob, error)
	// BilledTo lists the jobs of a legal entity with notes to a debtor.
	BilledTo(ctx context.Context, tenant fin.TenantID, legalEntity, debtor string) ([]*fin.FreightJob, error)
	// OfNote reads the job of a note.
	OfNote(ctx context.Context, tenant fin.TenantID, invoiceID string) (*fin.FreightJob, int64, error)
	// WithOpenDebitNotes lists the jobs of a legal entity with an ISSUED debit note (one with a line not reversed).
	WithOpenDebitNotes(ctx context.Context, tenant fin.TenantID, legalEntity string) ([]*fin.FreightJob, error)
	// OpenJobsFor locks the legal entity's jobs of the shipments, in job id order (FOR NO KEY UPDATE), until the
	// transaction ends, then answers each shipment's OPEN job id: job commands and pool apportionments take turns.
	OpenJobsFor(ctx context.Context, tenant fin.TenantID, legalEntity string, shipments []string) (map[string]string, error)
	// PageOf reads, in a query's snapshot, the legal entity's jobs that are not cancelled, in job id order, after the
	// job named (empty for the first), at most limit of them, with their revisions.
	PageOf(ctx context.Context, tenant fin.TenantID, legalEntity, after string, limit int) ([]*fin.FreightJob, []int64, error)
}

// Numbers is the platform's sequence of a tenant's document type (idp-platform-go, MD-28), in FIN's schema: Next takes
// the next value of a period in the command's transaction, Seed starts a sequence after a value, Last answers the last
// value per period. Document types are <kind>/<legal entity>.
type Numbers interface {
	Next(ctx context.Context, tenant, docType, period string) (int64, error)
	Seed(ctx context.Context, tenant, docType, period string, last int64) error
	Last(ctx context.Context, tenant, docType string) (map[string]int64, error)
}

// ProfileStore loads and writes billing profiles and reports whether the debtor has one; a version written twice at
// once is a conflict.
type ProfileStore interface {
	Load(ctx context.Context, tenant fin.TenantID, debtor string) (*fin.BillingProfile, bool, error)
	Read(ctx context.Context, tenant fin.TenantID, debtor string) (*fin.BillingProfile, bool, error)
	Save(context.Context, *fin.BillingProfile) error
}

// CreditStore loads and writes credit accounts; Load locks the account row and reports whether it exists.
type CreditStore interface {
	Load(ctx context.Context, tenant fin.TenantID, legalEntity, debtor string) (*fin.CreditAccount, int64, bool, error)
	Read(ctx context.Context, tenant fin.TenantID, legalEntity, debtor string) (*fin.CreditAccount, int64, error)
	Insert(context.Context, *fin.CreditAccount) (int64, error)
	Save(context.Context, *fin.CreditAccount, int64) (int64, error)
	List(ctx context.Context, tenant fin.TenantID, legalEntity string) ([]*fin.CreditAccount, []int64, error)
}

// OnAccount is what a debtor's recorded receipts have unallocated in a currency.
type OnAccount struct {
	DebtorPartyID string
	Amount        kernel.Money
}

// Settlement is a live allocation of a receipt to a debit note, in the note's currency.
type Settlement struct {
	ReceiptID    string
	AllocationNo int
	Amount       int64
	Date         time.Time
}

// DebtorReceiptStore loads and writes debtor receipts; Load locks the receipt row.
type DebtorReceiptStore interface {
	Load(ctx context.Context, tenant fin.TenantID, receipt string) (*fin.DebtorReceipt, int64, error)
	Read(ctx context.Context, tenant fin.TenantID, receipt string) (*fin.DebtorReceipt, int64, error)
	Insert(context.Context, *fin.DebtorReceipt) (int64, error)
	Save(context.Context, *fin.DebtorReceipt, int64) (int64, error)
	// OfDebtor lists a debtor's receipts with a legal entity, in the order received.
	OfDebtor(ctx context.Context, tenant fin.TenantID, legalEntity, debtor string) ([]*fin.DebtorReceipt, []int64, error)
	// OnAccount sums what the recorded receipts of a legal entity have unallocated, per debtor and currency (of one
	// debtor when debtor is not empty).
	OnAccount(ctx context.Context, tenant fin.TenantID, legalEntity, debtor string) ([]OnAccount, error)
	// SettlementNotes locks the jobs of the notes, in order of job id, until the transaction ends, then reads what an
	// allocation needs of each note: job commands and allocations to a job's notes take turns.
	SettlementNotes(ctx context.Context, tenant fin.TenantID, invoiceIDs []string) ([]fin.SettlementNote, error)
	// Settlements lists the live allocations to a debit note.
	Settlements(ctx context.Context, tenant fin.TenantID, invoiceID string) ([]Settlement, error)
}

type Receipts interface {
	Find(ctx context.Context, tenant fin.TenantID, commandID string) (Receipt, bool, error)
	Save(ctx context.Context, tenant fin.TenantID, r Receipt, kind string) error
}

type IntegrationOutbox interface {
	EnqueueFINEvent(context.Context, fin.Event) error
}

type Authorization interface {
	RequireFinAction(ctx context.Context, s Scope, action Action, subject string) error
}

// Clock tells the time FIN records a command (T1).
type Clock interface{ Now() time.Time }

// CostOrder is an order a shipment plans parts of, with the accepted quote FUL kept for it.
type CostOrder struct {
	OrderID       string
	QuoteID       string
	QuoteRevision int64
}

// CostDriver is what FIN reads of FUL's CostDriver v1 (kind SHIPMENT_PLANNED).
type CostDriver struct {
	ShipmentID      string
	Status          string // DRAFT, PLANNED or CANCELLED
	PlanVersion     int
	TransportMode   string
	Origin          kernel.LocationCode
	Destination     kernel.LocationCode
	LegalEntityID   string
	CustomerPartyID string
	Packs           int64
	GrossWeight     kernel.Quantity
	Volume          kernel.Quantity
	Orders          []CostOrder
}

// Shipments reads FUL's CostDriver v1 (FUL -> FIN), outside FIN's transactions.
type Shipments interface {
	CostDriver(ctx context.Context, tenant fin.TenantID, shipment string) (CostDriver, error)
}

// PricingBasis is what FIN reads of RATE's PricingBasis v1 of purpose QUOTE_ACCEPTED. PlanVersion is the shipment plan
// version RATE re-evaluated the quote on (N1-RATE OD-7 A); 0 for the quote as quoted.
type PricingBasis struct {
	BasisID          string
	QuoteID          string
	QuoteRevision    int64
	LegalEntityID    string
	CustomerPartyID  string
	CustomerRevision int64
	PlanVersion      int
	Lines            []fin.BasisLine
}

// ShippedCargo is the cargo of a shipment at a plan version, as FUL plans it, on which RATE re-evaluates a quote's
// per-unit lines (OD-7 A).
type ShippedCargo struct {
	ShipmentID  string
	PlanVersion int
	Pieces      int64
	GrossGrams  int64
	VolumeCM3   int64
}

// Pricing reads RATE's PricingBasis v1 (RATE -> FIN), outside FIN's transactions: an accepted quote as quoted, or, with
// shipped, re-evaluated on the cargo shipped.
type Pricing interface {
	QuoteBasis(ctx context.Context, tenant fin.TenantID, quote string, shipped *ShippedCargo) (PricingBasis, error)
}

// Directory reads ORG (ORG -> FIN), outside FIN's transactions: whether a legal entity is VERIFIED, the revision of
// a party ORG confirms in one of the roles for a legal entity at an instant (fin.ErrPartyRole otherwise), and a party's
// identity (names, country and unified social credit code).
type Directory interface {
	LegalEntityVerified(ctx context.Context, tenant fin.TenantID, legalEntity string) (bool, error)
	PartyInRole(ctx context.Context, tenant fin.TenantID, party, legalEntity string, roles []string, at time.Time) (int64, error)
	PartyIdentity(ctx context.Context, tenant fin.TenantID, party string) (fin.PartyIdentity, error)
}

// HouseDocument is what FIN reads of DOC's TransportDocumentSnapshot v1: the valid issued version of a shipment's
// house document.
type HouseDocument struct {
	fin.DocumentRef
	ShipmentID    string
	LegalEntityID string
}

// Documents reads DOC (DOC -> FIN), outside FIN's transactions: the shipment's house document version valid at an
// instant (the valid one now with a zero instant); fin.ErrNoIssuedDocument when there is none.
type Documents interface {
	HouseDocument(ctx context.Context, tenant fin.TenantID, shipment string, at time.Time) (HouseDocument, error)
}

// Physical reads PHY's PhysicalCostBasis v1 (PHY -> FIN), outside FIN's transactions: the consolidation and its live
// houses' attach scope and loaded facts.
type Physical interface {
	CostBasis(ctx context.Context, tenant fin.TenantID, consolidation string) (fin.CostBasis, error)
}

// ClosingCandidates lists a tenant's OPEN jobs with a recognition date, by job id after after (V2.162, 十之二 5).
type ClosingCandidates interface {
	Recognized(ctx context.Context, tenant fin.TenantID, entity, after string, limit int) ([]string, error)
}

// Memberships answers the consolidations a house was in (V2.162, 十之二 4): a job closes once their pools are closed.
type Memberships interface {
	ConsolidationsOf(ctx context.Context, tenant fin.TenantID, shipment string) ([]string, error)
}

// PoolShare is a job's share of a pool cost line under the latest apportionment that covers the line.
// ConsolidationID is the pool's consolidation: PHY's basis of it says whether the job's house left it.
type PoolShare struct {
	PoolID          string
	ConsolidationID string
	LineNo          int
	LineVersion     int
	ChargeCode      string
	Method          string
	Stage           string
	Quantity        int64
	Unit            string
	Amount          kernel.Money
	Local           int64
}

// PoolLoss is a re-routing loss a job bears on a pool cost line under the latest apportionment that covers the line
// (FIN V2.93): an attribution's loss, in the line's currency and in the functional currency.
type PoolLoss struct {
	PoolID     string
	LineNo     int
	Voucher    string
	DepartedAt time.Time
	Amount     kernel.Money
	Local      int64
}

// PoolHolding is a used share (Loss false) or a re-routing loss (Loss true) a job bears on a pool line.
type PoolHolding struct {
	PoolID string
	LineNo int
	Loss   bool
	Closed bool
}

// PoolStore loads and writes consol cost pools; Load locks the pool row. A second pool of a consolidation and legal
// entity is a conflict.
type PoolStore interface {
	Load(ctx context.Context, tenant fin.TenantID, pool string) (*fin.ConsolCostPool, int64, error)
	Read(ctx context.Context, tenant fin.TenantID, pool string) (*fin.ConsolCostPool, int64, error)
	Insert(context.Context, *fin.ConsolCostPool) (int64, error)
	Save(context.Context, *fin.ConsolCostPool, int64) (int64, error)
	// ForConsolidation lists a consolidation's pools in the order opened.
	ForConsolidation(ctx context.Context, tenant fin.TenantID, consolidation string) ([]*fin.ConsolCostPool, []int64, error)
	// SharesOfJob lists a job's shares under each pool line's latest apportionment, by pool and line.
	SharesOfJob(ctx context.Context, tenant fin.TenantID, job string) ([]PoolShare, error)
	// LossesOfJob lists the re-routing losses a job bears under each pool line's latest apportionment, by pool and
	// line.
	LossesOfJob(ctx context.Context, tenant fin.TenantID, job string) ([]PoolLoss, error)
	// HoldingsOfJob lists what stops a job from being cancelled: its used shares and its losses under each pool line's
	// latest apportionment, with whether the pool is closed.
	HoldingsOfJob(ctx context.Context, tenant fin.TenantID, job string) ([]PoolHolding, error)
	// OpenPools lists the tenant's open pools in pool id order, with their revisions (read in a query's snapshot).
	OpenPools(ctx context.Context, tenant fin.TenantID) ([]*fin.ConsolCostPool, []int64, error)
	// RevisionsOf answers the revision of each of the pools named.
	RevisionsOf(ctx context.Context, tenant fin.TenantID, pools []string) (map[string]int64, error)
}

// CreditorInvoiceStore loads and writes creditor invoices (Load locks the invoice row; a second invoice not cancelled
// with a supplier number of the creditor and legal entity is fin.ErrInvoiceNumber) and reads the accruals they match.
type CreditorInvoiceStore interface {
	Load(ctx context.Context, tenant fin.TenantID, invoice string) (*fin.CreditorInvoice, int64, error)
	Read(ctx context.Context, tenant fin.TenantID, invoice string) (*fin.CreditorInvoice, int64, error)
	Insert(context.Context, *fin.CreditorInvoice) (int64, error)
	Save(context.Context, *fin.CreditorInvoice, int64) (int64, error)
	// List lists a legal entity's invoices, of one creditor when creditor is not empty, in the order dated.
	List(ctx context.Context, tenant fin.TenantID, legalEntity, creditor string) ([]*fin.CreditorInvoice, []int64, error)
	// Targets locks the pools, then the jobs, of the accruals named, each in id order (FOR NO KEY UPDATE), until the
	// transaction ends, then reads what a match needs of each; accruals FIN does not know are left out.
	Targets(ctx context.Context, tenant fin.TenantID, keys []fin.TargetKey) ([]fin.AccrualTarget, error)
	// Consumed reads what live matches consume of a job's cost sides or a pool's cost lines (kind TargetJobCost or
	// TargetPoolCost), by line.
	Consumed(ctx context.Context, tenant fin.TenantID, kind, id string) (map[int]fin.Consumption, error)
	// OpenAccruals lists the accruals of a legal entity's open jobs and pools still expecting an invoice, naming the
	// creditor or none when creditor is not empty.
	OpenAccruals(ctx context.Context, tenant fin.TenantID, legalEntity, creditor string) ([]fin.AccrualTarget, error)
	// LatestMatch answers when an invoice of the legal entity was last matched (zero when none was).
	LatestMatch(ctx context.Context, tenant fin.TenantID, legalEntity string) (time.Time, error)
	// LatestMatchEntered answers the system time of the legal entity's latest match (match_entered_at), zero when none
	// was: a threshold set or approved is not stamped before it (V2.100).
	LatestMatchEntered(ctx context.Context, tenant fin.TenantID, legalEntity string) (time.Time, error)
}

// PaidAllocation is a live allocation of a creditor payment to an invoice, in the invoice's currency.
type PaidAllocation struct {
	PaymentID    string
	AllocationNo int
	Amount       int64
	Date         time.Time
}

// CreditorPaymentStore loads and writes creditor payments (Load locks the payment row; a second live payment with a
// piece of evidence of the legal entity is fin.ErrEvidenceUsed) and reads what they pay.
type CreditorPaymentStore interface {
	Load(ctx context.Context, tenant fin.TenantID, payment string) (*fin.CreditorPayment, int64, error)
	Read(ctx context.Context, tenant fin.TenantID, payment string) (*fin.CreditorPayment, int64, error)
	Insert(context.Context, *fin.CreditorPayment) (int64, error)
	Save(context.Context, *fin.CreditorPayment, int64) (int64, error)
	// OfCreditor lists a creditor's payments by a legal entity, in the order paid.
	OfCreditor(ctx context.Context, tenant fin.TenantID, legalEntity, creditor string) ([]*fin.CreditorPayment, []int64, error)
	// OnAccount sums what the recorded payments to a creditor have unallocated, per currency.
	OnAccount(ctx context.Context, tenant fin.TenantID, legalEntity, creditor string) ([]kernel.Money, error)
	// PayableInvoices locks the creditor invoices, in order of id, until the transaction ends (as invoice commands lock
	// them), then reads what an allocation needs of each: invoice commands and allocations to an invoice take turns.
	PayableInvoices(ctx context.Context, tenant fin.TenantID, invoiceIDs []string) ([]fin.PayableInvoice, error)
	// Paid lists the live allocations to a creditor invoice, in the order of their dates.
	Paid(ctx context.Context, tenant fin.TenantID, invoiceID string) ([]PaidAllocation, error)
	// OpenItems reads a creditor's invoices by a legal entity, not cancelled, with something open, in the order dated.
	OpenItems(ctx context.Context, tenant fin.TenantID, legalEntity, creditor string) ([]fin.PayableInvoice, error)
}

// FapiaoStore loads and writes fapiao records (FB6; Load locks the record row) and reads the debit notes they cover.
type FapiaoStore interface {
	Load(ctx context.Context, tenant fin.TenantID, fapiao string) (*fin.FapiaoRecord, int64, error)
	Read(ctx context.Context, tenant fin.TenantID, fapiao string) (*fin.FapiaoRecord, int64, error)
	// Insert writes a requested record; a debit note another live record covers is fin.ErrFapiaoCovers.
	Insert(context.Context, *fin.FapiaoRecord) (int64, error)
	// Save writes a move of the record; a number the legal entity recorded already is fin.ErrFapiaoNumber.
	Save(context.Context, *fin.FapiaoRecord, int64) (int64, error)
	// Notes locks the jobs of the debit notes, in order of job id, until the transaction ends, then reads what a request
	// needs of each note: credit notes and fapiao requests on a job's notes take turns. Notes FIN does not know are left out.
	Notes(ctx context.Context, tenant fin.TenantID, invoiceIDs []string) ([]fin.FapiaoNote, error)
	// Covering answers the requested or issued record that covers a debit note, if any.
	Covering(ctx context.Context, tenant fin.TenantID, invoiceID string) (string, bool, error)
	// OfDebtor lists a debtor's records with a legal entity, in the order requested.
	OfDebtor(ctx context.Context, tenant fin.TenantID, legalEntity, debtor string) ([]*fin.FapiaoRecord, []int64, error)
}

// SettingsStore keeps a tenant's settings change sets, their approvals and their cancellations. Lock takes the tenant's
// settings lock until the transaction ends: every command that changes or reads a tenant's change sets to decide takes
// it first, so that what a command checks is what it commits against. Load reads the ledger in the command's
// transaction, Read in a query's snapshot. The rows are only inserted.
type SettingsStore interface {
	Lock(ctx context.Context, tenant fin.TenantID) error
	// LockShared takes the same lock in shared mode: a decision that reads the settings holds it until its transaction
	// ends.
	LockShared(ctx context.Context, tenant fin.TenantID) error
	Load(ctx context.Context, tenant fin.TenantID) (*settings.Ledger, error)
	Read(ctx context.Context, tenant fin.TenantID) (*settings.Ledger, error)
	// InsertChange writes a proposal with its entries and, when it only tightens, its approval.
	InsertChange(ctx context.Context, tenant fin.TenantID, c settings.ChangeSet) error
	InsertApproval(ctx context.Context, tenant fin.TenantID, id string, a settings.Approval) error
	InsertCancellation(ctx context.Context, tenant fin.TenantID, id string, c settings.Cancellation) error
	// Declarations lists the declarations of a single administrator in a query's snapshot, DeclarationsForWrite in a write
	// transaction (under the settings lock); InsertDeclaration records one.
	Declarations(ctx context.Context, tenant fin.TenantID) ([]settings.Declaration, error)
	DeclarationsForWrite(ctx context.Context, tenant fin.TenantID) ([]settings.Declaration, error)
	InsertDeclaration(ctx context.Context, tenant fin.TenantID, d settings.Declaration) error
	// Reviews lists the reviews of self-approved change sets in a query's snapshot, ReviewsForWrite in a write transaction (under
	// the settings lock); InsertReview records one, with the approver it repeats.
	Reviews(ctx context.Context, tenant fin.TenantID) ([]settings.SelfReview, error)
	ReviewsForWrite(ctx context.Context, tenant fin.TenantID) ([]settings.SelfReview, error)
	InsertReview(ctx context.Context, tenant fin.TenantID, r settings.SelfReview, approvedBy string) error
	// WorkActors lists who submitted apportionments and stated attributions in a period (the exception report).
	WorkActors(ctx context.Context, tenant fin.TenantID, from, to time.Time) ([]ActorWork, error)
}

// ActorWork is what an actor did in FIN in a period: the apportionments they submitted, and of those the ones that state
// an attribution of their own, which is to confirm it.
type ActorWork struct {
	Actor     string
	Submitted int
	Confirmed int
}

// Deps are the ports every FIN command uses.
type Deps struct {
	Tx TxRunner
	// Snapshot runs queries (Reader) in one read-only snapshot, so a view never mixes rows from before and after a
	// commit; commands never use it.
	Snapshot  TxRunner
	Policies  PolicyStore
	Jobs      JobStore
	Credit    CreditStore
	Receipts  Receipts
	Outbox    IntegrationOutbox
	Auth      Authorization
	Clock     Clock
	Window    kernel.RecordWindow
	Shipments Shipments
	Pricing   Pricing
	Rating    Rating
	Directory Directory
	Documents Documents
	Numbers   Numbers
	Profiles  ProfileStore
	// DebtorReceipts holds the money received from debtors; Receipts above are the command receipts.
	DebtorReceipts DebtorReceiptStore
	// Pools holds consol cost pools; Physical answers PHY's PhysicalCostBasis v1. Pool commands check them.
	Pools    PoolStore
	Physical Physical
	// Memberships (V2.162) answers the consolidations a house was in; nil leaves a job's close to the pools' shares.
	Memberships Memberships
	// Closing (V2.162) lists the jobs that may be closed: OPEN with a recognition date.
	Closing ClosingCandidates
	// Postings (V2.163) keeps the accounting periods, the posting keys and the posting instructions.
	Postings PostingStore
	// Creditors holds creditor invoices and answers what they consume of accruals; job and pool commands read it under
	// their lock.
	Creditors CreditorInvoiceStore
	// Payments holds creditor payments (FIN V0.6).
	Payments CreditorPaymentStore
	// Fapiao holds fapiao records (FIN V0.7); credit notes check it under their job's lock.
	Fapiao FapiaoStore
	// Settings holds the change sets of FIN's settings (FIN V2.96).
	Settings SettingsStore
	// CostReviews holds the cost review requests and their resolutions (FIN V2.99).
	CostReviews CostReviewStore
	// AfterTheFact holds the marks of the weeks reviewed and reads the weekly list (FIN V2.102, batch B).
	AfterTheFact AfterTheFactStore
}

// Command is what every FIN command carries: Subject is the legal entity, the job, <legal entity>/<debtor> or the
// debtor receipt.
type Command struct {
	CommandID        string
	Scope            Scope
	Action           Action
	Subject          string
	ExpectedRevision int64
	OccurredAt       time.Time
	Payload          any
}

func (d Deps) begin(ctx context.Context, c Command) (hash string, entered time.Time, stored Receipt, replayed bool, err error) {
	if err = ctx.Err(); err != nil {
		return
	}
	if d.Tx == nil || d.Policies == nil || d.Jobs == nil || d.Credit == nil || d.Numbers == nil || d.Profiles == nil || d.Receipts == nil || d.Outbox == nil ||
		d.Auth == nil || d.Clock == nil || d.DebtorReceipts == nil {
		return "", time.Time{}, Receipt{}, false, ErrMissingDependency
	}
	if c.Scope.TenantID == "" || strings.TrimSpace(c.Scope.ActorID) == "" || c.CommandID == "" || c.OccurredAt.IsZero() {
		return "", time.Time{}, Receipt{}, false, ErrUnauthenticated
	}
	if scoped, ok := d.Tx.(interface{ TenantScope() string }); ok && scoped.TenantScope() != string(c.Scope.TenantID) {
		return "", time.Time{}, Receipt{}, false, ErrUnauthorized
	}
	blob, err := json.Marshal(c.Payload)
	if err != nil {
		return "", time.Time{}, Receipt{}, false, err
	}
	sum := sha256.Sum256(blob)
	hash = hex.EncodeToString(sum[:])
	if err = d.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		r, ok, err := d.Receipts.Find(txCtx, c.Scope.TenantID, c.CommandID)
		if err != nil || !ok {
			return err
		}
		if r.RequestHash != hash {
			return ErrIdempotencyConflict
		}
		stored, replayed = r, true
		return nil
	}); err != nil || replayed {
		return hash, time.Time{}, stored, replayed, err
	}
	if err = d.Auth.RequireFinAction(ctx, c.Scope, c.Action, c.Subject); err != nil {
		return "", time.Time{}, Receipt{}, false, fmt.Errorf("%w: %v", ErrUnauthorized, err)
	}
	entered = d.Clock.Now().UTC().Truncate(time.Microsecond)
	if err = d.Window.Check(c.OccurredAt, entered); err != nil {
		return "", time.Time{}, Receipt{}, false, fmt.Errorf("%w: business time %s, recorded %s", err, c.OccurredAt.Format(time.RFC3339), entered.Format(time.RFC3339))
	}
	return hash, entered, Receipt{}, false, nil
}

type aggregate interface {
	Pending() []fin.Event
	Acknowledge()
}

// write commits mutate's aggregate, its Outbox events and the receipt in one transaction.
func (d Deps) write(ctx context.Context, c Command, hash, kind string, mutate func(context.Context) (Receipt, aggregate, error)) (Receipt, error) {
	return d.writeAfter(ctx, c, hash, kind, nil, mutate)
}

// writeAfter is write with a first step in the transaction, before the command's receipt is looked for: the settings'
// commands take their tenant's lock there, so that a second copy of a command waits for the first and then answers its
// receipt, as a replay does.
func (d Deps) writeAfter(ctx context.Context, c Command, hash, kind string, first func(context.Context) error,
	mutate func(context.Context) (Receipt, aggregate, error)) (Receipt, error) {
	var result Receipt
	var changed aggregate
	err := d.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		if first != nil {
			if err := first(txCtx); err != nil {
				return err
			}
		}
		r, ok, err := d.Receipts.Find(txCtx, c.Scope.TenantID, c.CommandID)
		if err != nil {
			return err
		}
		if ok {
			if r.RequestHash != hash {
				return ErrIdempotencyConflict
			}
			result = r
			return nil
		}
		receipt, agg, err := mutate(txCtx)
		if err != nil {
			return err
		}
		for _, e := range agg.Pending() {
			if err = d.Outbox.EnqueueFINEvent(txCtx, e); err != nil {
				return err
			}
		}
		receipt.CommandID, receipt.RequestHash = c.CommandID, hash
		if err = d.Receipts.Save(txCtx, c.Scope.TenantID, receipt, kind); err != nil {
			return err
		}
		result, changed = receipt, agg
		return nil
	})
	if err != nil {
		return Receipt{}, err
	}
	if changed != nil {
		changed.Acknowledge()
	}
	return result, nil
}

// read runs fn in a read transaction.
func (d Deps) read(ctx context.Context, fn func(context.Context) error) error {
	return d.Tx.WithinTransaction(ctx, fn)
}
