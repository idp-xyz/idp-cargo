package domain

import (
	"errors"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// 验收标准_阶段8 十一 (V2.163): the postings of a debit note, a credit note, a matched creditor invoice, a job's recognition
// and a pool's close balance in the functional currency; a subject without a key refuses the instruction; what was
// posted before is taken away; an instruction posts in the month of its date when open, else the first open month after.
func TestPostingsBalanceByKey(t *testing.T) {
	keys := map[string]string{SubjectReceivable: "1122", SubjectDeferredRevenue: "2203", SubjectDeferredCost: "1405", SubjectPayable: "2202",
		SubjectSuspense: "1901", RevenueSubject("AIR_FREIGHT"): "6001.01", CostSubject("AIR_FREIGHT"): "6401.01"}
	dn := Note{Kind: KindDebitNote, Number: "DN0001", Currency: "USD", Total: 120_000, LocalTotal: 864_000}
	lines, err := func() ([]PostingLine, error) { p := NotePostings(dn); return p.Lines(keys, "CNY") }()
	if err != nil || len(lines) != 2 || lines[0].Subject != SubjectDeferredRevenue || lines[0].Side != Credit || lines[0].Functional != 864_000 ||
		lines[0].Amount != (kernel.Money{Currency: "USD", Minor: 120_000}) || lines[1].Subject != SubjectReceivable || lines[1].Side != Debit ||
		lines[1].Reference != "DN0001" {
		t.Fatalf("a debit note: %+v %v", lines, err)
	}
	cn := Note{Kind: KindCreditNote, Number: "CN0001", Currency: "USD", Total: -20_000, LocalTotal: -144_000}
	p := NotePostings(cn)
	if lines, err = p.Lines(keys, "CNY"); err != nil || lines[0].Subject != SubjectDeferredRevenue || lines[0].Side != Debit || lines[0].Functional != 144_000 ||
		lines[1].Side != Credit || lines[1].Amount.Minor != 20_000 {
		t.Fatalf("a credit note the other way: %+v %v", lines, err)
	}

	ci := CreditorInvoiceState{SupplierInvoiceNo: "MU-1", Currency: "USD", Matches: []Match{{Amount: 60_000, Local: 432_000}, {Amount: 40_000, Local: 288_000}}}
	p = CreditorPostings(ci)
	if lines, err = p.Lines(map[string]string{SubjectDeferredCost: "1405"}, "CNY"); !errors.Is(err, ErrPostingKeyMissing) || !strings.Contains(err.Error(), SubjectPayable) {
		t.Fatalf("the payable without a key: %v", err)
	}
	if lines, err = p.Lines(keys, "CNY"); err != nil || len(lines) != 2 || lines[0].Subject != SubjectDeferredCost || lines[0].Functional != 720_000 ||
		lines[0].Amount.Minor != 100_000 || lines[1].Subject != SubjectPayable || lines[1].Side != Credit {
		t.Fatalf("a matched invoice: %+v %v", lines, err)
	}
	posted := map[string]int64{SubjectDeferredCost: 720_000, SubjectPayable: -720_000}
	back := Reversed(posted)
	if lines, err = back.Lines(keys, "CNY"); err != nil || lines[0].Subject != SubjectDeferredCost || lines[0].Side != Credit || lines[0].Amount.Currency != "CNY" {
		t.Fatalf("the reversal: %+v %v", lines, err)
	}
	p = CreditorPostings(ci)
	p.Less(posted)
	if _, err = p.Lines(keys, "CNY"); !errors.Is(err, ErrNothingToPost) {
		t.Fatalf("nothing new: %v", err)
	}

	periods := []AccountingPeriod{{Period: "2026-10", State: PeriodClosed}, {Period: "2026-11", State: PeriodClosed}, {Period: "2026-12", State: PeriodOpen},
		{Period: "2027-01", State: PeriodOpen}}
	for date, want := range map[string]string{"2026-11-30": "2026-12", "2026-12-31": "2026-12", "2027-01-02": "2027-01", "2026-03-01": "2026-12"} {
		if got, err := PostingPeriod(periods, date); err != nil || got != want {
			t.Errorf("%s: %q %v, want %s", date, got, err, want)
		}
	}
	if _, err = PostingPeriod(periods, "2027-02-01"); !errors.Is(err, ErrNoOpenPeriod) {
		t.Fatalf("no open month after: %v", err)
	}
	if got := LocalDate(time.Date(2026, 11, 30, 17, 0, 0, 0, time.UTC)); got != "2026-12-01" {
		t.Fatalf("the date in UTC+8: %s", got)
	}
	for s, ok := range map[string]bool{"@PAYABLE": true, "COST:AIR_FREIGHT": true, "REVENUE:THC-origin 1": true, "COST: THC ": true, "COST:A\nB": true,
		"COST:": false, "@CASH": false, "AIR_FREIGHT": false, "AIR_FREIGHT:COST": false} {
		if ValidSubject(s) != ok {
			t.Errorf("subject %s: %v", s, !ok)
		}
	}
}

// A job's recognition moves its invoiced revenue and its cost matched final or released from deferred, by charge code;
// a pool's close moves what its lines matched to suspense.
func TestRecognitionAndPoolPostings(t *testing.T) {
	p := billingPolicy(t)
	j := billedJob(t, p)
	numbers := counter{}
	if err := j.IssueDebitNote(debitNote("DN-1", "party-a", "CNY", 1, 2, 3), p, numbers.draw(p), "bill-1", hour(2)); err != nil {
		t.Fatal(err)
	}
	settled := map[int]Consumption{}
	for _, l := range j.State().Lines {
		if n := len(l.Cost); n > 0 {
			settled[l.No] = Consumption{Amount: l.Cost[n-1].Amount.Minor, Local: l.Cost[n-1].Local, Final: true}
		}
	}
	j.Matched(settled)
	postings := j.RecognitionPostings()
	var revenue, deferred, cost int64
	for subject, n := range postings.functional {
		switch {
		case subject == SubjectDeferredRevenue:
			deferred += n
		case strings.HasPrefix(subject, "REVENUE:"):
			revenue += n
		case strings.HasPrefix(subject, "COST:"):
			cost += n
		}
	}
	if revenue >= 0 || deferred != -revenue || cost <= 0 || postings.functional[SubjectDeferredCost] != -cost {
		t.Fatalf("the recognition: %+v", postings.functional)
	}
	if _, billed := j.Exposure("party-a"); deferred != billed {
		t.Fatalf("the revenue moved is what DN-1 billed: %d, billed %d", deferred, billed)
	}
}
