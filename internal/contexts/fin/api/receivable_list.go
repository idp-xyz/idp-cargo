package api

import (
	"context"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// The lists of V2.190 (验收标准_阶段11_界面.md 二十一 1), each a page of the tenant's records, the latest first: After is the
// Next of the page before, Limit 1 to 200 (0: 50). An empty field does not narrow a list.

// ListFreightJobSummaries asks for jobs: of a legal entity, a customer, a shipment, a state, or the open ones with
// revenue not yet billed (Unbilled).
type ListFreightJobSummaries struct {
	TenantID        string
	LegalEntityID   string
	CustomerPartyID string
	ShipmentID      string
	State           string
	Unbilled        bool
	After           string
	Limit           int
}

// FreightJobSummary is a job's row. It holds no amount: a job's amounts need fin:ReadProfit. UnbilledLines are the lines
// an open job may still bill: their sell side is an estimate, and not zero.
type FreightJobSummary struct {
	JobID              string
	Kind               string
	ShipmentID         string
	LegalEntityID      string
	CustomerPartyID    string
	FunctionalCurrency string
	State              string
	OpenedAt           time.Time
	UnbilledLines      int
	Revision           int64
}

// FreightJobList is a page of jobs; Next is the After of the next page, empty on the last.
type FreightJobList struct {
	Items []FreightJobSummary
	Next  string
}

// ListDebtorInvoiceSummaries asks for debit and credit notes: of a legal entity, a debtor, a shipment, a kind, a state,
// the debit notes with something left to settle (Open), or of those the ones past due today in China (Overdue).
type ListDebtorInvoiceSummaries struct {
	TenantID      string
	LegalEntityID string
	DebtorPartyID string
	ShipmentID    string
	Kind          string
	State         string
	Open          bool
	Overdue       bool
	After         string
	Limit         int
}

// DebtorInvoiceSummary is a note's row. Open is what is left to settle of a debit note, after its credit notes and the
// receipts allocated to it, and zero for a credit note; DaysOverdue counts from its due date to today in China while
// something is left, 0 when it is not past due.
type DebtorInvoiceSummary struct {
	InvoiceID        string
	Kind             string
	Number           string
	JobID            string
	ShipmentID       string
	LegalEntityID    string
	DebtorPartyID    string
	InvoiceDate      string
	DueDate          string
	Total            kernel.Money
	Open             kernel.Money
	DaysOverdue      int
	State            string
	DocumentNumber   string
	CreditsInvoiceID string
	WriteOff         bool
	IssuedAt         time.Time
}

// DebtorInvoiceList is a page of notes; Next is the After of the next page, empty on the last.
type DebtorInvoiceList struct {
	Items []DebtorInvoiceSummary
	Next  string
}

// ListFapiaoSummaries asks for fapiao records: of a legal entity, a debtor or a state.
type ListFapiaoSummaries struct {
	TenantID      string
	LegalEntityID string
	DebtorPartyID string
	State         string
	After         string
	Limit         int
}

// FapiaoSummary is a fapiao record's row; the buyer's address, telephone and bank account are the record's alone.
type FapiaoSummary struct {
	FapiaoID      string
	Type          string
	LegalEntityID string
	DebtorPartyID string
	BuyerTitle    string
	Gross         kernel.Money
	VAT           kernel.Money
	State         string
	RequestedAt   time.Time
	Number        string // the platform's, once issued
	FailReason    string
	Revision      int64
}

// FapiaoList is a page of fapiao records; Next is the After of the next page, empty on the last.
type FapiaoList struct {
	Items []FapiaoSummary
	Next  string
}

// ReceivableListQueries are FIN's lists for people (V2.190).
type ReceivableListQueries interface {
	ListFreightJobSummaries(context.Context, ListFreightJobSummaries) (FreightJobList, error)
	ListDebtorInvoiceSummaries(context.Context, ListDebtorInvoiceSummaries) (DebtorInvoiceList, error)
	ListFapiaoSummaries(context.Context, ListFapiaoSummaries) (FapiaoList, error)
}
