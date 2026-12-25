//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	finmodule "go.idp.xyz/idp-cargo/internal/contexts/fin"
	"go.idp.xyz/idp-cargo/internal/contexts/fin/api"
)

// receivables lays the ground of the lists' test in a tenant of its own, under the same ids in each.
func receivables(t *testing.T) *billing {
	t.Helper()
	ctx := context.Background()
	b := billedTwice(t)
	must := func(r api.Receipt, err error) int64 {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return r.NewRevision
	}
	b.job = must(b.module.IssueCreditNote(ctx, b.credit("CN-1", "DN-1", 5, 2)))
	b.received(t, b.receipt("R-1", "party-a", 6, cny(105_000), cny(0), "BANK", "R1"))
	r1 := must(b.module.AllocateDebtorReceipt(ctx, b.allocation("alloc-1", "R-1", 1, 6, to("DN-1", cny(100_000)))))
	r1 = must(b.module.AllocateDebtorReceipt(ctx, b.allocation("alloc-2", "R-1", r1, 6, to("DN-1", cny(5_000)))))
	must(b.module.ReverseDebtorReceiptAllocation(ctx, api.ReverseDebtorReceiptAllocation{CommandID: "reverse-2", TenantID: b.tenant, ActorID: "cash-1", ReceiptID: "R-1",
		ExpectedRevision: r1, AllocationNo: 2, Reason: "for another note", Date: b.date(7), OccurredAt: b.hours(7)}))
	b.received(t, b.receipt("R-2", "agent-ny", 6, usd(20_000), usd(0), "BANK", "R2"))
	must(b.module.AllocateDebtorReceipt(ctx, b.allocation("alloc-3", "R-2", 1, 6, to("DN-2", usd(20_000)))))
	must(b.module.OpenFreightJob(ctx, api.OpenFreightJob{CommandID: "open-b", TenantID: b.tenant, ActorID: "fin-1", JobID: "JOB-B", ShipmentID: "SH-B", OccurredAt: b.hours(3)}))
	return b
}

// V2.190 (验收标准_阶段11_界面.md 二十一 1): the tenant's jobs, debit and credit notes and fapiao records, the latest
// first, a page at a time. JOB-A is billed to party-a (DN-1, its document fee credited by CN-1 and billed again by DN-3,
// which CN-2 cancels) and to agent-ny (DN-2, settled); a receipt settles DN-1 in part, another allocation is reversed.
func TestTheReceivableListsOnPostgres(t *testing.T) {
	ctx := context.Background()
	other := receivables(t) // another tenant under the same ids: none of its lines, notes or records is counted in b's (the review, L10)
	b := receivables(t)
	must := func(r api.Receipt, err error) int64 {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return r.NewRevision
	}

	jobs := func(q api.ListFreightJobSummaries) (string, api.FreightJobList) {
		t.Helper()
		q.TenantID = b.tenant
		page, err := b.module.ListFreightJobSummaries(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, j := range page.Items {
			ids = append(ids, fmt.Sprintf("%s:%d", j.JobID, j.UnbilledLines))
		}
		return strings.Join(ids, " "), page
	}
	// the document fee CN-1 returned may be billed again; JOB-B has no line yet
	if got, page := jobs(api.ListFreightJobSummaries{}); got != "JOB-B:0 JOB-A:1" || page.Next != "" {
		t.Fatalf("the jobs: %s, next %q", got, page.Next)
	}
	for _, x := range []*billing{other, b} {
		x.issued(t, x.debit("DN-3", "JOB-A", 8, "party-a", "CNY", 2))
		x.job = must(x.module.IssueCreditNote(ctx, x.credit("CN-2", "DN-3", 9, 1)))
	}
	for name, c := range map[string]struct {
		q    api.ListFreightJobSummaries
		want string
	}{
		"of a customer":     {api.ListFreightJobSummaries{CustomerPartyID: "party-a"}, "JOB-B:0 JOB-A:1"},
		"of another":        {api.ListFreightJobSummaries{CustomerPartyID: "agent-ny"}, ""},
		"of a shipment":     {api.ListFreightJobSummaries{ShipmentID: "SH-B"}, "JOB-B:0"},
		"of a legal entity": {api.ListFreightJobSummaries{LegalEntityID: "LE-2"}, ""},
		"open":              {api.ListFreightJobSummaries{State: "OPEN", LegalEntityID: "LE"}, "JOB-B:0 JOB-A:1"},
		"closed":            {api.ListFreightJobSummaries{State: "CLOSED"}, ""},
		"with revenue left": {api.ListFreightJobSummaries{Unbilled: true}, "JOB-A:1"},
		"after the first":   {api.ListFreightJobSummaries{After: "JOB-B"}, "JOB-A:1"},
		"after none":        {api.ListFreightJobSummaries{After: "JOB-404"}, ""},
	} {
		if got, _ := jobs(c.q); got != c.want {
			t.Errorf("the jobs %s: %q, want %q", name, got, c.want)
		}
	}
	if _, page := jobs(api.ListFreightJobSummaries{Limit: 1}); page.Next != "JOB-B" || !reflect.DeepEqual(page.Items[0], api.FreightJobSummary{JobID: "JOB-B", Kind: page.Items[0].Kind,
		ShipmentID: "SH-B", LegalEntityID: "LE", CustomerPartyID: "party-a", FunctionalCurrency: "CNY", State: "OPEN", OpenedAt: b.hours(3), Revision: 1}) || page.Items[0].Kind == "" {
		t.Errorf("the first job's page: %+v", page)
	}

	// the notes, and what each has open, as the note itself says; forty days on, DN-1 is past due by China's date
	later := b.at.Add(40 * 24 * time.Hour)
	aged, err := finmodule.New(b.db, b.w, b.w, b.w, b.w, b.w, allow{}, finmodule.WithClock(fixedClock{later}))
	if err != nil {
		t.Fatal(err)
	}
	notes := func(m *finmodule.Module, q api.ListDebtorInvoiceSummaries) (string, api.DebtorInvoiceList) {
		t.Helper()
		q.TenantID = b.tenant
		page, err := m.ListDebtorInvoiceSummaries(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, n := range page.Items {
			ids = append(ids, fmt.Sprintf("%s:%d", n.InvoiceID, n.Open.Minor))
		}
		return strings.Join(ids, " "), page
	}
	const all = "CN-2:0 DN-3:0 CN-1:0 DN-2:0 DN-1:764000" // DN-1 and DN-2 at one time: by their ids
	for name, c := range map[string]struct {
		m    *finmodule.Module
		q    api.ListDebtorInvoiceSummaries
		want string
	}{
		"all":                {b.module, api.ListDebtorInvoiceSummaries{}, all},
		"debit notes":        {b.module, api.ListDebtorInvoiceSummaries{Kind: api.KindDebitNote}, "DN-3:0 DN-2:0 DN-1:764000"},
		"credit notes":       {b.module, api.ListDebtorInvoiceSummaries{Kind: api.KindCreditNote}, "CN-2:0 CN-1:0"},
		"cancelled":          {b.module, api.ListDebtorInvoiceSummaries{State: api.NoteCancelled}, "DN-3:0"},
		"of a debtor":        {b.module, api.ListDebtorInvoiceSummaries{DebtorPartyID: "agent-ny"}, "DN-2:0"},
		"of a shipment":      {b.module, api.ListDebtorInvoiceSummaries{ShipmentID: "SH-A"}, all},
		"of another":         {b.module, api.ListDebtorInvoiceSummaries{ShipmentID: "SH-B"}, ""},
		"of a legal entity":  {b.module, api.ListDebtorInvoiceSummaries{LegalEntityID: "LE-2"}, ""},
		"open":               {b.module, api.ListDebtorInvoiceSummaries{Open: true}, "DN-1:764000"},
		"overdue today":      {b.module, api.ListDebtorInvoiceSummaries{Overdue: true}, ""},
		"overdue forty days": {aged, api.ListDebtorInvoiceSummaries{Overdue: true}, "DN-1:764000"},
	} {
		if got, _ := notes(c.m, c.q); got != c.want {
			t.Errorf("the notes, %s: %q, want %q", name, got, c.want)
		}
	}
	var pages []string
	for after := ""; ; {
		got, page := notes(b.module, api.ListDebtorInvoiceSummaries{Limit: 1, After: after})
		pages = append(pages, got)
		if after = page.Next; after == "" {
			break
		}
	}
	if got := strings.Join(pages, " "); got != all {
		t.Errorf("the notes page by page: %s", got)
	}
	_, page := notes(aged, api.ListDebtorInvoiceSummaries{})
	for _, n := range page.Items {
		full, err := b.module.GetDebtorInvoice(ctx, api.GetDebtorInvoice{TenantID: b.tenant, InvoiceID: n.InvoiceID})
		if err != nil {
			t.Fatal(err)
		}
		want := api.DebtorInvoiceSummary{InvoiceID: full.InvoiceID, Kind: full.Kind, Number: full.Number, JobID: full.JobID, ShipmentID: full.ShipmentID,
			LegalEntityID: full.LegalEntityID, DebtorPartyID: full.DebtorPartyID, InvoiceDate: full.InvoiceDate, DueDate: full.DueDate, Total: full.Total, Open: full.Open,
			State: full.State, DocumentNumber: full.Document.Number, CreditsInvoiceID: full.CreditsInvoiceID, WriteOff: full.WriteOff, IssuedAt: full.IssuedAt.UTC()}
		if full.Kind == api.KindCreditNote {
			want.Open.Currency = full.Total.Currency // a zero in its currency: the note itself leaves it out
		}
		if n.InvoiceID == "DN-1" {
			due, _ := time.Parse(time.DateOnly, full.DueDate)
			today, _ := time.Parse(time.DateOnly, later.In(time.FixedZone("CST", 8*3600)).Format(time.DateOnly))
			if want.DaysOverdue = int(today.Sub(due).Hours() / 24); want.DaysOverdue < 9 {
				t.Fatalf("forty days on, thirty days' terms: %d days overdue", want.DaysOverdue)
			}
		}
		if !reflect.DeepEqual(n, want) {
			t.Errorf("%s's row: %+v\nwant %+v", n.InvoiceID, n, want)
		}
	}

	// the fapiao: one that failed, asked for again
	must(other.module.RequestFapiao(ctx, other.fapiao("FP-1", "party-a", api.FapiaoOrdinary, 10, "DN-1")))
	must(b.module.RequestFapiao(ctx, b.fapiao("FP-1", "party-a", api.FapiaoOrdinary, 10, "DN-1")))
	must(b.module.RecordFapiaoFailed(ctx, api.RecordFapiaoFailed{CommandID: "fail-FP-1", TenantID: b.tenant, ActorID: "bill-2", FapiaoID: "FP-1", ExpectedRevision: 1,
		Reason: "the platform was closed", OccurredAt: b.hours(11)}))
	must(b.module.RequestFapiao(ctx, b.fapiao("FP-2", "party-a", api.FapiaoOrdinary, 12, "DN-1")))
	for name, c := range map[string]struct {
		q    api.ListFapiaoSummaries
		want string
	}{
		"all":               {api.ListFapiaoSummaries{}, "FP-2 FP-1"},
		"failed":            {api.ListFapiaoSummaries{State: "FAILED"}, "FP-1"},
		"of a debtor":       {api.ListFapiaoSummaries{DebtorPartyID: "agent-ny"}, ""},
		"of a legal entity": {api.ListFapiaoSummaries{LegalEntityID: "LE"}, "FP-2 FP-1"},
		"after the first":   {api.ListFapiaoSummaries{After: "FP-2"}, "FP-1"},
	} {
		c.q.TenantID = b.tenant
		page, err := b.module.ListFapiaoSummaries(ctx, c.q)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, r := range page.Items {
			ids = append(ids, r.FapiaoID)
			full := b.fapiaoRecord(t, r.FapiaoID)
			if r.Gross != full.Gross || r.VAT != full.VAT || r.State != full.State || r.Type != full.Type || r.Revision != full.Revision || r.BuyerTitle != "上海甲贸易有限公司" ||
				(r.FapiaoID == "FP-1") != (r.FailReason == "the platform was closed") {
				t.Errorf("%s's row: %+v, the record %+v", r.FapiaoID, r, full)
			}
		}
		if got := strings.Join(ids, " "); got != c.want {
			t.Errorf("the fapiao, %s: %q, want %q", name, got, c.want)
		}
	}

	// refused, and another tenant's
	long := strings.Repeat("x", 129)
	for name, err := range map[string]error{
		"a job's state unknown":    second(b.module.ListFreightJobSummaries(ctx, api.ListFreightJobSummaries{TenantID: b.tenant, State: "X"})),
		"201 jobs":                 second(b.module.ListFreightJobSummaries(ctx, api.ListFreightJobSummaries{TenantID: b.tenant, Limit: 201})),
		"a note's kind unknown":    second(b.module.ListDebtorInvoiceSummaries(ctx, api.ListDebtorInvoiceSummaries{TenantID: b.tenant, Kind: "X", State: api.NoteIssued})),
		"a note's state unknown":   second(b.module.ListDebtorInvoiceSummaries(ctx, api.ListDebtorInvoiceSummaries{TenantID: b.tenant, Kind: api.KindDebitNote, State: "X"})),
		"an id too long":           second(b.module.ListDebtorInvoiceSummaries(ctx, api.ListDebtorInvoiceSummaries{TenantID: b.tenant, ShipmentID: long})),
		"a fapiao's state unknown": second(b.module.ListFapiaoSummaries(ctx, api.ListFapiaoSummaries{TenantID: b.tenant, State: "OPEN"})),
	} {
		if !errors.Is(err, api.ErrRejected) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := b.module.ListFapiaoSummaries(ctx, api.ListFapiaoSummaries{}); !errors.Is(err, api.ErrUnauthenticated) {
		t.Errorf("no tenant: %v", err)
	}
	if page, err := b.module.ListFapiaoSummaries(ctx, api.ListFapiaoSummaries{TenantID: other.tenant}); err != nil || len(page.Items) != 1 || page.Items[0].State != "REQUESTED" {
		t.Errorf("the other tenant's fapiao: %v %+v", err, page)
	}
	if page, err := b.module.ListDebtorInvoiceSummaries(ctx, api.ListDebtorInvoiceSummaries{TenantID: b.tenant + "-none"}); err != nil || page.Items == nil || len(page.Items) != 0 {
		t.Errorf("a tenant without notes: %v %+v", err, page)
	}
}

func second[T any](_ T, err error) error { return err }
