//go:build integration

package integration

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-cargo/internal/contexts/fin/api"

	finmodule "go.idp.xyz/idp-cargo/internal/contexts/fin"
)

// V2.194 (验收标准_阶段11_界面.md 二十五 1, 5): the tenant's posting instructions, the latest first, a page at a time, each with
// what the instruction itself says and what it waits for a person to do; what a legal entity posts to, the ones without a
// key first; nothing of another tenant's.
func TestThePostingListsOnPostgres(t *testing.T) {
	other := creditorWorld(t)
	a := creditorWorld(t)
	ctx, f := a.ctx, a.fixture
	subjects := func() string {
		t.Helper()
		found, err := f.module.ListPostingSubjects(ctx, api.ListPostingSubjects{TenantID: f.tenant, LegalEntityID: "LE"})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, s := range found {
			out = append(out, strings.TrimRight(s.Subject+"="+s.PostingKey+strings.Repeat("*", s.Lines), "="))
		}
		return strings.Join(out, " ")
	}
	// PICKUP is sold and bought on JOB-A, DELIVERY bought on JOB-B; a pool's codes post to no subject of their own
	if got, want := subjects(), "@DEFERRED_COST @DEFERRED_REVENUE @PAYABLE @RECEIVABLE @SUSPENSE COST:DELIVERY=* COST:PICKUP=* REVENUE:PICKUP=*"; got != want {
		t.Errorf("the subjects before any key: %q, want %q", got, want)
	}
	for _, k := range [][2]string{{"@PAYABLE", "2202"}, {"@PAYABLE", "2202.01"}, {"@DEFERRED_COST", "1405"}, {"COST:DELIVERY", "6401"}, {"REVENUE:OLD", "6001"}} {
		a.must(f.module.SetPostingKey(ctx, api.SetPostingKey{CommandID: "key-" + k[0] + k[1], TenantID: f.tenant, ActorID: "fm-1", LegalEntityID: "LE", Subject: k[0],
			PostingKey: k[1], OccurredAt: a.hours(2)}))
	}
	if got, want := subjects(), "@DEFERRED_REVENUE @RECEIVABLE @SUSPENSE COST:PICKUP=* REVENUE:PICKUP=* @DEFERRED_COST=1405 @PAYABLE=2202.01 COST:DELIVERY=6401* REVENUE:OLD=6001"; got != want {
		t.Errorf("the subjects with keys: %q, want %q", got, want)
	}

	// three instructions: the match of CI-R, rejected; its cancellation's reversal, sent; the match issued again, pending
	month := a.hours(3).Format("2006-01")
	a.must(f.module.OpenAccountingPeriod(ctx, api.OpenAccountingPeriod{CommandID: "open", TenantID: f.tenant, ActorID: "fm-1", LegalEntityID: "LE", Period: month, OccurredAt: a.hours(1)}))
	a.must(f.module.RecordCreditorInvoice(ctx, a.record("CI-R", "trucker", "TR-R", 3, "CNY", line("DELIVERY", 30_000))))
	a.must(f.module.MatchCreditorInvoice(ctx, a.match("CI-R", "ap-1", 3, onJob("JOB-B", 1, 1, 30_000, true))))
	generate := func(command, event string) string {
		t.Helper()
		return a.must(f.module.GeneratePostingInstructions(ctx, api.GeneratePostingInstructions{CommandID: command, TenantID: f.tenant, ActorID: "worker", EventType: event,
			SubjectID: "CI-R", OccurredAt: a.hours(4)})).Notice
	}
	send := func(id string) {
		t.Helper()
		if _, err := f.module.SendPostingInstruction(ctx, api.SendPostingInstruction{CommandID: "send-" + id, TenantID: f.tenant, ActorID: "worker", InstructionID: id,
			OccurredAt: a.hours(4)}); err != nil {
			t.Fatal(err)
		}
	}
	matched := generate("gen-matched", api.CreditorInvoiceMatched)
	names := map[string]string{matched: "matched"}
	list := func(m *finmodule.Module, q api.ListPostingInstructionSummaries) (string, api.PostingInstructionList) {
		t.Helper()
		q.TenantID = f.tenant
		page, err := m.ListPostingInstructionSummaries(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, x := range page.Items {
			out = append(out, strings.TrimRight(names[x.InstructionID]+":"+x.Attention, ":"))
		}
		return strings.Join(out, " "), page
	}
	if got, _ := list(f.module, api.ListPostingInstructionSummaries{}); got != "matched" {
		t.Errorf("pending with a month open: %q", got)
	}
	send(matched)
	a.must(f.module.AnswerPostingInstruction(ctx, api.AnswerPostingInstruction{CommandID: "reject", TenantID: f.tenant, ActorID: "worker", InstructionID: matched,
		Reason: "the supplier is not set up in the ERP", OccurredAt: a.hours(4)}))
	if got, page := list(f.module, api.ListPostingInstructionSummaries{Attention: api.PostingToReissue}); got != "matched:TO_REISSUE" || page.Items[0].Total != cny(30_000) ||
		page.Items[0].Reason != "the supplier is not set up in the ERP" || page.Items[0].Period != month {
		t.Errorf("rejected: %q %+v", got, page)
	}
	a.must(f.module.DisputeCreditorInvoice(ctx, api.DisputeCreditorInvoice{CommandID: "dispute", TenantID: f.tenant, ActorID: "ap-1", InvoiceID: "CI-R",
		ExpectedRevision: a.invoice("CI-R").Revision, Reason: "billed twice", OccurredAt: a.hours(4)}))
	a.must(f.module.CancelCreditorInvoice(ctx, api.CancelCreditorInvoice{CommandID: "cancel", TenantID: f.tenant, ActorID: "ap-1", InvoiceID: "CI-R",
		ExpectedRevision: a.invoice("CI-R").Revision, Reason: "billed twice", OccurredAt: a.hours(4), Kind: api.CancelDataCorrection}))
	reversal := generate("gen-cancelled", api.CreditorInvoiceCancelled)
	names[reversal] = "reversal"
	send(reversal)
	again := a.must(f.module.ReissuePostingInstruction(ctx, api.ReissuePostingInstruction{CommandID: "reissue", TenantID: f.tenant, ActorID: "fm-1", InstructionID: matched,
		OccurredAt: a.hours(5)})).Notice
	names[again] = "again"
	for name, c := range map[string]struct {
		q    api.ListPostingInstructionSummaries
		want string
	}{
		"all":               {api.ListPostingInstructionSummaries{}, "again reversal matched"},
		"of a legal entity": {api.ListPostingInstructionSummaries{LegalEntityID: "LE"}, "again reversal matched"},
		"of another":        {api.ListPostingInstructionSummaries{LegalEntityID: "LE-2"}, ""},
		"of a kind":         {api.ListPostingInstructionSummaries{Kind: "AP_MATCH"}, "again reversal matched"},
		"of another kind":   {api.ListPostingInstructionSummaries{Kind: "AR_INVOICE"}, ""},
		"sent":              {api.ListPostingInstructionSummaries{Status: api.PostingSent}, "reversal"},
		"sent in the month": {api.ListPostingInstructionSummaries{Period: month}, "reversal matched"},
		"of an invoice":     {api.ListPostingInstructionSummaries{Source: "ap:CI-R:matched"}, "again matched"},
		"a source's %":      {api.ListPostingInstructionSummaries{Source: "ap:%"}, ""},
		"none waits":        {api.ListPostingInstructionSummaries{Attention: api.PostingAnyAttention}, ""},
		"dated later":       {api.ListPostingInstructionSummaries{From: a.day(24 * 40)}, ""},
		"dated until":       {api.ListPostingInstructionSummaries{To: a.day(24 * 40)}, "again reversal matched"},
		"after the first":   {api.ListPostingInstructionSummaries{After: again}, "reversal matched"},
	} {
		if got, _ := list(f.module, c.q); got != c.want {
			t.Errorf("the instructions, %s: %q, want %q", name, got, c.want)
		}
	}
	if _, page := list(f.module, api.ListPostingInstructionSummaries{Limit: 2}); page.Next != reversal || len(page.Items) != 2 {
		t.Errorf("the first page of two: %+v", page)
	}
	// five hours on, the ERP has not answered the reversal
	later, err := finmodule.New(f.db, f.w, f.w, f.w, f.w, f.w, allow{}, finmodule.WithClock(fixedClock{time.Now().UTC().Add(5 * time.Hour)}))
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := list(later, api.ListPostingInstructionSummaries{Attention: api.PostingAnyAttention}); got != "reversal:UNANSWERED" {
		t.Errorf("five hours on: %q", got)
	}
	// answered, and the month closed: the one issued again waits for the next
	a.must(f.module.AnswerPostingInstruction(ctx, api.AnswerPostingInstruction{CommandID: "ack", TenantID: f.tenant, ActorID: "worker", InstructionID: reversal, Acknowledged: true,
		ERPReference: "ERP-1", OccurredAt: a.hours(5)}))
	a.must(f.module.CloseAccountingPeriod(ctx, api.CloseAccountingPeriod{CommandID: "close", TenantID: f.tenant, ActorID: "fm-1", LegalEntityID: "LE", Period: month, OccurredAt: a.hours(5)}))
	if got, _ := list(later, api.ListPostingInstructionSummaries{}); got != "again:WAITING_FOR_PERIOD reversal matched" {
		t.Errorf("no month open: %q", got)
	}
	// each as the instruction itself says
	_, page := list(f.module, api.ListPostingInstructionSummaries{})
	for _, x := range page.Items {
		v, err := f.module.GetPostingInstruction(ctx, api.GetPostingInstruction{TenantID: f.tenant, InstructionID: x.InstructionID})
		if err != nil {
			t.Fatal(err)
		}
		var debit int64
		for _, l := range v.Lines {
			if l.Side == "DEBIT" {
				debit += l.Functional.Minor
			}
		}
		if x.Total.Minor != debit || x.Total.Currency != v.FunctionalCurrency || x.Kind != v.Kind || x.SourceRef != v.SourceRef || x.BusinessDate != v.BusinessDate || x.Status != v.Status ||
			x.Period != v.Period || x.ERPReference != v.ERPReference || x.Reason != v.Reason || !x.CreatedAt.Equal(v.CreatedAt) {
			t.Errorf("the list says %+v, the instruction %+v", x, v)
		}
	}
	for name, q := range map[string]api.ListPostingInstructionSummaries{"a status unknown": {Status: "X"}, "a kind unknown": {Kind: "X"}, "an attention unknown": {Attention: "X"},
		"a period that is none": {Period: "2026-13"}, "a date that is none": {From: "2026-02-30"}, "a page too long": {Limit: 201}} {
		q.TenantID = f.tenant
		if _, err := f.module.ListPostingInstructionSummaries(ctx, q); !errors.Is(err, api.ErrRejected) {
			t.Errorf("%s: %v", name, err)
		}
	}

	// another tenant's: neither the instructions, nor a cursor of this one's, nor the keys
	if page, err := other.module.ListPostingInstructionSummaries(ctx, api.ListPostingInstructionSummaries{TenantID: other.tenant}); err != nil || len(page.Items) != 0 {
		t.Errorf("the other tenant's: %+v %v", page, err)
	}
	if page, err := other.module.ListPostingInstructionSummaries(ctx, api.ListPostingInstructionSummaries{TenantID: other.tenant, After: again}); err != nil || len(page.Items) != 0 {
		t.Errorf("the other tenant's after this one's: %+v %v", page, err)
	}
	if found, err := other.module.ListPostingSubjects(ctx, api.ListPostingSubjects{TenantID: other.tenant, LegalEntityID: "LE"}); err != nil || len(found) != 8 ||
		slices.ContainsFunc(found, func(s api.PostingSubject) bool { return s.Version != 0 || s.PostingKey != "" }) {
		t.Errorf("the other tenant's subjects: %+v %v", found, err)
	}
	if _, err := f.module.ListPostingSubjects(ctx, api.ListPostingSubjects{LegalEntityID: "LE"}); !errors.Is(err, api.ErrUnauthenticated) {
		t.Errorf("no tenant: %v", err)
	}
}
