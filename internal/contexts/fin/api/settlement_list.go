package api

import (
	"context"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// The lists of V2.193 (验收标准_阶段11_界面.md 二十四 1), as V2.190's: a page of the tenant's records, the latest recorded
// first. What a creditor was paid tells a cost: its list is "fin:ReadProfit", the receipts' "fin:Read".

// ListDebtorReceiptSummaries asks for debtor receipts: of a legal entity, a debtor, a state, received from From to To
// (civil dates, both included, either left out), or the ones with money not allocated yet (OnAccount).
type ListDebtorReceiptSummaries struct {
	TenantID      string
	LegalEntityID string
	DebtorPartyID string
	State         string
	OnAccount     bool
	From          string
	To            string
	After         string
	Limit         int
}

// DebtorReceiptSummary is a receipt's row. Unallocated is what is on account: the amount received and the bank charges
// less the allocations in force, and zero once cancelled.
type DebtorReceiptSummary struct {
	ReceiptID      string
	LegalEntityID  string
	DebtorPartyID  string
	Amount         kernel.Money
	BankCharges    kernel.Money
	Unallocated    kernel.Money
	ReceivedOn     string
	EvidenceSource string
	EvidenceRef    string
	State          string
	RecordedAt     time.Time
	Revision       int64
}

// DebtorReceiptList is a page of receipts; Next is the After of the next page, empty on the last.
type DebtorReceiptList struct {
	Items []DebtorReceiptSummary
	Next  string
}

// ListCreditorPaymentSummaries asks for creditor payments: of a legal entity, a creditor, a state, paid from From to To
// (civil dates, both included, either left out), or the ones with money not allocated yet (OnAccount).
type ListCreditorPaymentSummaries struct {
	TenantID        string
	LegalEntityID   string
	CreditorPartyID string
	State           string
	OnAccount       bool
	From            string
	To              string
	After           string
	Limit           int
}

// CreditorPaymentSummary is a payment's row. Unallocated is what is on account (paid in advance): the amount less the
// allocations in force, and zero once cancelled.
type CreditorPaymentSummary struct {
	PaymentID       string
	LegalEntityID   string
	CreditorPartyID string
	Amount          kernel.Money
	Unallocated     kernel.Money
	PaidOn          string
	EvidenceSource  string
	EvidenceRef     string
	State           string
	RecordedAt      time.Time
	Revision        int64
}

// CreditorPaymentList is a page of payments; Next is the After of the next page, empty on the last.
type CreditorPaymentList struct {
	Items []CreditorPaymentSummary
	Next  string
}

// SettlementListQueries are FIN's lists of the money received and paid for people (V2.193).
type SettlementListQueries interface {
	ListDebtorReceiptSummaries(context.Context, ListDebtorReceiptSummaries) (DebtorReceiptList, error)
	ListCreditorPaymentSummaries(context.Context, ListCreditorPaymentSummaries) (CreditorPaymentList, error)
}
