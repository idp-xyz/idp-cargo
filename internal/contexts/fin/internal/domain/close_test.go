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
