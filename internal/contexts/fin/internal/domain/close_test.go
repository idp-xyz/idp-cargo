package domain

import (
	"errors"
	"strings"
	"testing"
)

// 验收标准_阶段8 十 (V2.162): the recognition date (the departure's once, a change with a reason and another date); a job
// is closed only with its date, every sell side invoiced and its pools closed; a closed job changes nothing until it is
// reopened with a reason; it is not cancelled.
func TestAJobClosesWhenSettledAndReopensWithAReason(t *testing.T) {
	p := policy(t)
	j := job(t, p)
	if err := j.Close(nil, "fin-1", hour(2)); !errors.Is(err, ErrNotClosable) || !strings.Contains(err.Error(), "no revenue recognition date") {
		t.Fatalf("without a date: %v", err)
	}
	if err := j.RecordRecognition("2026-12-20", RecognitionDeparture, "", "worker", hour(2)); err != nil {
		t.Fatal(err)
	}
	if err := j.RecordRecognition("2026-12-21", RecognitionDeparture, "", "worker", hour(2)); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("the departure's again: %v", err)
	}
	for name, c := range map[string]struct{ on, reason string }{"no reason": {"2026-12-21", ""}, "the same date": {"2026-12-20", "shut out"},
		"not a date": {"20/12/2026", "x"}} {
		if err := j.RecordRecognition(c.on, RecognitionManual, c.reason, "fm-1", hour(2)); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := j.RecordRecognition("2026-12-21", RecognitionManual, "the cargo left a day later", "fm-1", hour(2)); err != nil {
		t.Fatal(err)
	}
	if r, ok := j.Recognition(); !ok || r.On != "2026-12-21" || r.No != 2 || r.Source != RecognitionManual {
		t.Fatalf("the latest date: %+v", r)
	}
	if err := j.RecordLine("DOC_FEE", "", &SideInput{PartyID: "party-a", PartyRevision: 1, Amount: cny(30_000)}, nil, "document fee", p, "fin-1", hour(3)); err != nil {
		t.Fatal(err)
	}
	err := j.Close([]string{"POOL-1"}, "fin-1", hour(4))
	if !errors.Is(err, ErrNotClosable) || !strings.Contains(err.Error(), "line 1's sell side not invoiced") || !strings.Contains(err.Error(), "pool POOL-1 open") {
		t.Fatalf("a sell side not invoiced, a pool open: %v", err)
	}

	k := job(t, p) // a job with nothing to bill
	if err = k.RecordRecognition("2026-12-20", RecognitionDeparture, "", "worker", hour(2)); err != nil {
		t.Fatal(err)
	}
	if err = k.Close(nil, "fin-1", hour(3)); err != nil || k.State().State != JobClosed {
		t.Fatalf("closed: %v %s", err, k.State().State)
	}
	if err = k.RecordLine("DOC_FEE", "", &SideInput{PartyID: "party-a", PartyRevision: 1, Amount: cny(1)}, nil, "late", p, "fin-1", hour(4)); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("a line on a closed job: %v", err)
	}
	if err = k.Cancel("no", "fin-1", hour(4)); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("a closed job cancelled: %v", err)
	}
	if err = k.RecordRecognition("2026-12-22", RecognitionManual, "x", "fm-1", hour(4)); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("a date changed on a closed job: %v", err)
	}
	if err = k.Reopen("", "fm-1", hour(4)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a reopening without a reason: %v", err)
	}
	if err = k.Reopen("a late carrier invoice", "fm-1", hour(2)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a reopening dated before the close: %v", err)
	}
	if err = k.Reopen("a late carrier invoice", "fm-1", hour(4)); err != nil || k.State().State != JobOpen {
		t.Fatalf("reopened: %v %s", err, k.State().State)
	}
	if err = k.Reopen("again", "fm-1", hour(5)); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("an open job reopened: %v", err)
	}
	if err = k.Close(nil, "fin-1", hour(5)); err != nil {
		t.Fatal(err)
	}
	recognitions, closures := k.AddedHistory()
	if len(recognitions) != 1 || len(closures) != 3 || closures[0].Kind != ClosureClose || closures[1].Kind != ClosureReopen || closures[1].Reason == "" ||
		closures[2].No != 3 {
		t.Fatalf("the history to write: %+v %+v", recognitions, closures)
	}
}

// 十之二 (the review of V2.162): a sell side at zero does not keep a job open (M1); a cost held by an invoice disputed or
// awaiting a variance approval does (H2); a recognition is
// dated after the one before it, a person's change dated before the worker's record is not refused for it (L2); the
// histories written are stored once acknowledged (L3).
func TestAJobsCloseWeighsZeroSidesHeldCostsAndExposure(t *testing.T) {
	p := policy(t)
	j := job(t, p)
	if err := j.RecordRecognition("2026-12-20", RecognitionDeparture, "", "worker", hour(5)); err != nil {
		t.Fatal(err)
	}
	// a line recorded at hour 3, before the worker's record at hour 5 (L2)
	if err := j.RecordLine("DOC_FEE", "", &SideInput{PartyID: "party-a", PartyRevision: 1, Amount: cny(0)}, nil, "free of charge", p, "fin-1", hour(3)); err != nil {
		t.Fatalf("a change dated before the worker's record: %v", err)
	}
	if err := j.RecordRecognition("2026-12-21", RecognitionManual, "a day later", "fm-1", hour(4)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a recognition dated before the one before it: %v", err)
	}
	if why := j.Closable(nil); len(why) != 0 {
		t.Fatalf("a sell side at zero keeps the job open: %v", why)
	}
	recognitions, _ := j.AddedHistory()
	j.Acknowledge()
	if again, _ := j.AddedHistory(); len(recognitions) != 1 || len(again) != 0 {
		t.Fatalf("the history acknowledged: %d then %d", len(recognitions), len(again))
	}

	k := job(t, p)
	if err := k.RecordLine("TRUCKING", "", nil, &SideInput{PartyID: "party-b", PartyRevision: 1, Amount: cny(10_000)}, "trucking", p, "fin-1", hour(3)); err != nil {
		t.Fatal(err)
	}
	if err := k.RecordRecognition("2026-12-20", RecognitionDeparture, "", "worker", hour(4)); err != nil {
		t.Fatal(err)
	}
	k.Matched(map[int]Consumption{1: {Amount: 10_000, Local: 10_000, Final: true, Held: true}})
	if why := k.Closable(nil); len(why) != 1 || !strings.Contains(why[0], "held") {
		t.Fatalf("a cost held by its invoice: %v", why)
	}
	k.Matched(map[int]Consumption{1: {Amount: 10_000, Local: 10_000, Final: true}})
	if why := k.Closable(nil); len(why) != 0 {
		t.Fatalf("the cost settled: %v", why)
	}
}

// 十之二 1 (H1): a closed job's debit notes stay owed: its exposure is the same before and after the close.
func TestAClosedJobsDebitNotesStayInItsExposure(t *testing.T) {
	p := billingPolicy(t)
	j := billedJob(t, p)
	numbers := counter{}
	for _, in := range []DebitNoteInput{debitNote("DN-1", "party-a", "CNY", 1, 2, 3), debitNote("DN-2", "agent-ny", "USD", 4)} {
		if err := j.IssueDebitNote(in, p, numbers.draw(p), "bill-1", hour(2)); err != nil {
			t.Fatal(err)
		}
	}
	settled := map[int]Consumption{}
	for _, l := range j.State().Lines {
		if n := len(l.Cost); n > 0 {
			settled[l.No] = Consumption{Amount: l.Cost[n-1].Amount.Minor, Local: l.Cost[n-1].Local, Final: true}
		}
	}
	j.Matched(settled)
	_, before := j.Exposure("party-a")
	if err := j.RecordRecognition("2026-11-11", RecognitionDeparture, "", "worker", hour(3)); err != nil {
		t.Fatal(err)
	}
	if err := j.Close(nil, "fin-1", hour(3)); err != nil {
		t.Fatal(err)
	}
	if _, after := j.Exposure("party-a"); before != 884_000 || after != before {
		t.Fatalf("billed to party-a before and after the close: %d %d", before, after)
	}
}
