package api

import (
	"context"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// The lists of V2.191 (验收标准_阶段11_界面.md 二十二 1), as V2.190's: a page of the tenant's records, the latest first.
// They hold costs: fin:ReadProfit.

// ListCreditorInvoiceSummaries asks for creditor invoices: of a legal entity, a creditor, a state, the matched ones whose
// variance awaits approval (AwaitingApproval), or the ones not cancelled with something left to pay (Open).
type ListCreditorInvoiceSummaries struct {
	TenantID         string
	LegalEntityID    string
	CreditorPartyID  string
	State            string
	AwaitingApproval bool
	Open             bool
	After            string
	Limit            int
}

// CreditorInvoiceSummary is a creditor invoice's row. Open is what is left to pay of it, after the allocations of
// payments in force, and zero once cancelled. AwaitingApproval is set while a MATCHED invoice's variance waits.
type CreditorInvoiceSummary struct {
	InvoiceID         string
	LegalEntityID     string
	CreditorPartyID   string
	SupplierInvoiceNo string
	InvoiceDate       string
	Total             kernel.Money
	Open              kernel.Money
	State             string
	AwaitingApproval  bool
	RecordedAt        time.Time
	Revision          int64
}

// CreditorInvoiceList is a page of creditor invoices; Next is the After of the next page, empty on the last.
type CreditorInvoiceList struct {
	Items []CreditorInvoiceSummary
	Next  string
}

// ListConsolCostPoolSummaries asks for cost pools: of a legal entity, a consolidation, a mode, a state, or the open ones
// with a line never apportioned (Unapportioned).
type ListConsolCostPoolSummaries struct {
	TenantID        string
	LegalEntityID   string
	ConsolidationID string
	Mode            string
	State           string
	Unapportioned   bool
	After           string
	Limit           int
}

// ConsolCostPoolSummary is a pool's row. It holds no amount: what a pool costs and who bears it is read with PHY's basis,
// on the pool and the consolidation's profit. LinesAccrued are the lines still expecting a creditor's invoice,
// LinesNotApportioned the ones no apportionment has divided yet that cost something, both 0 once the pool is closed.
type ConsolCostPoolSummary struct {
	PoolID              string
	ConsolidationID     string
	LegalEntityID       string
	Mode                string
	FunctionalCurrency  string
	State               string
	OpenedAt            time.Time
	Lines               int
	LinesAccrued        int
	LinesNotApportioned int
	LastApportionment   int // its number, 0 before the first
	Revision            int64
}

// ConsolCostPoolList is a page of pools; Next is the After of the next page, empty on the last.
type ConsolCostPoolList struct {
	Items []ConsolCostPoolSummary
	Next  string
}

// PayableListQueries are FIN's lists of the costs for people (V2.191).
type PayableListQueries interface {
	ListCreditorInvoiceSummaries(context.Context, ListCreditorInvoiceSummaries) (CreditorInvoiceList, error)
	ListConsolCostPoolSummaries(context.Context, ListConsolCostPoolSummaries) (ConsolCostPoolList, error)
}
