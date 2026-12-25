//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"go.idp.xyz/idp-cargo/internal/contexts/fin/api"
)

// receipts lays the ground of the receipts' list in a tenant of its own, under the same ids in each: billedTwice, party-a's
// money with bank charges allocated in part (one of the two allocations reversed), agent-ny's not allocated, and one of
// party-a recorded in error and cancelled.
func receipts(t *testing.T) *billing {
	t.Helper()
	b := billedTwice(t)
	ctx := context.Background()
	must := func(_ api.Receipt, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	earlier := b.receipt("RC-1", "party-a", 6, cny(500_000), cny(1_000), api.EvidenceBank, "BANK/1")
	earlier.ReceivedOn = b.date(-48) // in the bank two days before it was recorded
	b.received(t, earlier)
	must(b.module.AllocateDebtorReceipt(ctx, b.allocation("allocate-1", "RC-1", 1, 7, to("DN-1", cny(300_000)))))
	must(b.module.AllocateDebtorReceipt(ctx, b.allocation("allocate-2", "RC-1", 2, 7, to("DN-1", cny(50_000)))))
	must(b.module.ReverseDebtorReceiptAllocation(ctx, api.ReverseDebtorReceiptAllocation{CommandID: "reverse", TenantID: b.tenant, ActorID: "cash-1", ReceiptID: "RC-1",
		ExpectedRevision: 3, AllocationNo: 2, Reason: "for another note", Date: b.date(7), OccurredAt: b.hours(7)}))
	b.received(t, b.receipt("RC-2", "agent-ny", 8, usd(20_000), usd(0), api.EvidenceERP, "V-9"))
	b.received(t, b.receipt("RC-3", "party-a", 9, cny(7), cny(0), api.EvidenceBank, "BANK/2"))
	must(b.module.CancelDebtorReceipt(ctx, api.CancelDebtorReceipt{CommandID: "cancel", TenantID: b.tenant, ActorID: "cash-1", ReceiptID: "RC-3",
		ExpectedRevision: 1, Reason: api.ReceiptEnteredInError, Date: b.date(10), OccurredAt: b.hours(10)}))
	return b
}

// V2.193 (验收标准_阶段11_界面.md 二十四 1): the tenant's debtor receipts, the latest first, a page at a time, each with what
// the receipt itself says; another tenant under the same ids is not counted.
func TestTheReceiptListOnPostgres(t *testing.T) {
	other := receipts(t)
	b := receipts(t)
	ctx := context.Background()
	list := func(q api.ListDebtorReceiptSummaries) (string, api.DebtorReceiptList) {
		t.Helper()
		q.TenantID = b.tenant
		page, err := b.module.ListDebtorReceiptSummaries(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, x := range page.Items {
			ids = append(ids, fmt.Sprintf("%s:%d", x.ReceiptID, x.Unallocated.Minor))
		}
		return strings.Join(ids, " "), page
	}
	const all = "RC-3:0 RC-2:20000 RC-1:201000" // 500,000 + 1,000 - 300,000
	for name, c := range map[string]struct {
		q    api.ListDebtorReceiptSummaries
		want string
	}{
		"all":               {api.ListDebtorReceiptSummaries{}, all},
		"of a debtor":       {api.ListDebtorReceiptSummaries{DebtorPartyID: "party-a"}, "RC-3:0 RC-1:201000"},
		"of a legal entity": {api.ListDebtorReceiptSummaries{LegalEntityID: "LE"}, all},
		"of another":        {api.ListDebtorReceiptSummaries{LegalEntityID: "LE-2"}, ""},
		"recorded":          {api.ListDebtorReceiptSummaries{State: api.ReceiptRecorded}, "RC-2:20000 RC-1:201000"},
		"cancelled":         {api.ListDebtorReceiptSummaries{State: api.ReceiptCancelled}, "RC-3:0"},
		"on account":        {api.ListDebtorReceiptSummaries{OnAccount: true}, "RC-2:20000 RC-1:201000"},
		"from a day":        {api.ListDebtorReceiptSummaries{From: b.date(8)}, "RC-3:0 RC-2:20000"},
		"to a day":          {api.ListDebtorReceiptSummaries{To: b.date(-48)}, "RC-1:201000"},
		"that day only":     {api.ListDebtorReceiptSummaries{From: b.date(-48), To: b.date(-48)}, "RC-1:201000"},
		"after the first":   {api.ListDebtorReceiptSummaries{After: "RC-3"}, "RC-2:20000 RC-1:201000"},
	} {
		if got, _ := list(c.q); got != c.want {
			t.Errorf("the receipts, %s: %q, want %q", name, got, c.want)
		}
	}
	_, page := list(api.ListDebtorReceiptSummaries{DebtorPartyID: "party-a", State: api.ReceiptRecorded, Limit: 1})
	if page.Next != "" || !reflect.DeepEqual(page.Items[0], api.DebtorReceiptSummary{ReceiptID: "RC-1", LegalEntityID: "LE", DebtorPartyID: "party-a", Amount: cny(500_000),
		BankCharges: cny(1_000), Unallocated: cny(201_000), ReceivedOn: b.date(-48), EvidenceSource: api.EvidenceBank, EvidenceRef: "BANK/1", State: api.ReceiptRecorded,
		RecordedAt: b.hours(6), Revision: 4}) {
		t.Errorf("the receipt's page: %+v", page)
	}
	if _, page = list(api.ListDebtorReceiptSummaries{Limit: 2}); page.Next != "RC-2" || len(page.Items) != 2 {
		t.Errorf("the first page of two: %+v", page)
	}
	// each as the receipt itself says
	_, page = list(api.ListDebtorReceiptSummaries{})
	for _, x := range page.Items {
		v, err := b.module.GetDebtorReceipt(ctx, api.GetDebtorReceipt{TenantID: b.tenant, ReceiptID: x.ReceiptID})
		if err != nil || v.Unallocated != x.Unallocated || v.Amount != x.Amount || v.BankCharges != x.BankCharges || v.State != x.State || v.ReceivedOn != x.ReceivedOn || v.Revision != x.Revision {
			t.Errorf("%s: the list says %+v, the receipt %+v %v", x.ReceiptID, x, v, err)
		}
	}
	// each allocation names its note by its number, one taken back too (the review, L6)
	v, err := b.module.GetDebtorReceipt(ctx, api.GetDebtorReceipt{TenantID: b.tenant, ReceiptID: "RC-1"})
	if err != nil || len(v.Allocations) == 0 {
		t.Fatalf("RC-1: %+v %v", v, err)
	}
	for _, a := range v.Allocations {
		if n, err := b.module.GetDebtorInvoice(ctx, api.GetDebtorInvoice{TenantID: b.tenant, InvoiceID: a.InvoiceID}); err != nil || n.Number == "" || a.InvoiceNumber != n.Number {
			t.Errorf("RC-1's allocation %d says number %q, the note %q %v", a.AllocationNo, a.InvoiceNumber, n.Number, err)
		}
	}
	if of, err := b.module.ListDebtorReceipts(ctx, api.ListDebtorReceipts{TenantID: b.tenant, LegalEntityID: "LE", DebtorPartyID: "party-a"}); err != nil ||
		!slices.ContainsFunc(of, func(r api.DebtorReceipt) bool {
			return r.ReceiptID == "RC-1" && len(r.Allocations) == len(v.Allocations) && r.Allocations[0].InvoiceNumber == v.Allocations[0].InvoiceNumber
		}) {
		t.Errorf("the debtor's receipts: %+v %v", of, err)
	}
	for name, q := range map[string]api.ListDebtorReceiptSummaries{"a state unknown": {State: "X"}, "a page too long": {Limit: 201}, "a date that is none": {From: "2026-02-30"},
		"another": {To: "yesterday"}} {
		q.TenantID = b.tenant
		if _, err := b.module.ListDebtorReceiptSummaries(ctx, q); !errors.Is(err, api.ErrRejected) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := b.module.ListDebtorReceiptSummaries(ctx, api.ListDebtorReceiptSummaries{}); !errors.Is(err, api.ErrUnauthenticated) {
		t.Errorf("no tenant: %v", err)
	}
	if page, err := other.module.ListDebtorReceiptSummaries(ctx, api.ListDebtorReceiptSummaries{TenantID: other.tenant}); err != nil || len(page.Items) != 3 {
		t.Errorf("the other tenant's own: %+v %v", page, err)
	}
}

// V2.193: the tenant's creditor payments, as the receipts.
func TestThePaymentListOnPostgres(t *testing.T) {
	payables(t)
	a := payables(t) // PAY-1: 50,000 paid at 8 h, 20,000 of it allocated, 5,000 more reversed
	ctx := a.ctx
	earlier := a.pay("PAY-2", "trucker", "V-2", 10, cny(3_000))
	earlier.PaidOn = a.day(-48)
	a.must(a.module.RecordCreditorPayment(ctx, earlier))
	a.must(a.module.CancelCreditorPayment(ctx, api.CancelCreditorPayment{CommandID: "cancel-pay", TenantID: a.tenant, ActorID: "ap-1", PaymentID: "PAY-2", ExpectedRevision: 1,
		Reason: api.PaymentReturned, Date: a.day(11), OccurredAt: a.hours(11)}))
	list := func(q api.ListCreditorPaymentSummaries) (string, api.CreditorPaymentList) {
		t.Helper()
		q.TenantID = a.tenant
		page, err := a.module.ListCreditorPaymentSummaries(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, x := range page.Items {
			ids = append(ids, fmt.Sprintf("%s:%d", x.PaymentID, x.Unallocated.Minor))
		}
		return strings.Join(ids, " "), page
	}
	for name, c := range map[string]struct {
		q    api.ListCreditorPaymentSummaries
		want string
	}{
		"all":               {api.ListCreditorPaymentSummaries{}, "PAY-2:0 PAY-1:30000"},
		"of a creditor":     {api.ListCreditorPaymentSummaries{CreditorPartyID: "airline-mu"}, "PAY-1:30000"},
		"of a legal entity": {api.ListCreditorPaymentSummaries{LegalEntityID: "LE"}, "PAY-2:0 PAY-1:30000"},
		"of another":        {api.ListCreditorPaymentSummaries{LegalEntityID: "LE-2"}, ""},
		"cancelled":         {api.ListCreditorPaymentSummaries{State: api.PaymentCancelled}, "PAY-2:0"},
		"on account":        {api.ListCreditorPaymentSummaries{OnAccount: true}, "PAY-1:30000"},
		"from a day":        {api.ListCreditorPaymentSummaries{From: a.day(8)}, "PAY-1:30000"},
		"to a day":          {api.ListCreditorPaymentSummaries{To: a.day(-48)}, "PAY-2:0"},
		"after the first":   {api.ListCreditorPaymentSummaries{After: "PAY-2"}, "PAY-1:30000"},
	} {
		if got, _ := list(c.q); got != c.want {
			t.Errorf("the payments, %s: %q, want %q", name, got, c.want)
		}
	}
	_, page := list(api.ListCreditorPaymentSummaries{Limit: 1})
	if page.Next != "PAY-2" || len(page.Items) != 1 {
		t.Errorf("the first payment's page: %+v", page)
	}
	_, page = list(api.ListCreditorPaymentSummaries{})
	for _, x := range page.Items {
		if v := a.payment(x.PaymentID); v.Unallocated != x.Unallocated || v.Amount != x.Amount || v.State != x.State || v.PaidOn != x.PaidOn || v.EvidenceRef != x.EvidenceRef ||
			v.EvidenceSource != x.EvidenceSource || !v.RecordedAt.Equal(x.RecordedAt) || v.Revision != x.Revision {
			t.Errorf("%s: the list says %+v, the payment %+v", x.PaymentID, x, v)
		}
	}
	if v := a.payment("PAY-1"); len(v.Allocations) != 2 || v.Allocations[0].SupplierInvoiceNo != "MU-0001" || v.Allocations[1].SupplierInvoiceNo != "MU-0001" {
		t.Errorf("PAY-1's allocations: %+v", v.Allocations)
	}
	for name, q := range map[string]api.ListCreditorPaymentSummaries{"a state unknown": {State: "X"}, "a page too long": {Limit: 201}, "a date that is none": {To: "2026-13-01"}} {
		q.TenantID = a.tenant
		if _, err := a.module.ListCreditorPaymentSummaries(ctx, q); !errors.Is(err, api.ErrRejected) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
