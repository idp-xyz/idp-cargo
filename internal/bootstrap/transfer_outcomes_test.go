package bootstrap

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"slices"
	"testing"
	"time"

	eventing "go.idp.xyz/idp-bento-go/eventing"
	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	orgapi "go.idp.xyz/idp-cargo/internal/contexts/org/api"
)

// settled fakes ORG's register and DOC's dispatches, and records ORG's commands.
type settled struct {
	org      map[string]orgapi.ContactTransferOutcome
	doc      map[string]string // dispatch state; absent: DOC does not know it
	held     []orgapi.ContactTransferOutcome
	answer   error
	got      []string
	listedAt time.Time
}

func (s *settled) GetDispatch(_ context.Context, q docapi.GetDispatch) (docapi.DocumentDispatch, error) {
	state, ok := s.doc[q.DispatchID]
	if !ok {
		return docapi.DocumentDispatch{}, docapi.ErrNotFound
	}
	return docapi.DocumentDispatch{DispatchID: q.DispatchID, State: state}, nil
}
func (s *settled) GetContactTransferOutcome(_ context.Context, q orgapi.GetContactTransferOutcome) (orgapi.ContactTransferOutcome, error) {
	return s.org[q.DispatchID], nil
}
func (s *settled) ListHeldContactTransfers(_ context.Context, q orgapi.ListHeldContactTransfers) ([]orgapi.ContactTransferOutcome, error) {
	s.listedAt = q.EnteredBefore
	return s.held, nil
}
func (s *settled) RecordContactTransferOutcome(_ context.Context, c orgapi.RecordContactTransferOutcome) (orgapi.TransferReceipt, error) {
	s.got = append(s.got, c.DispatchID+" "+c.Outcome+" "+c.CommandID)
	return orgapi.TransferReceipt{}, s.answer
}

func dispatchEvent(id, typ, dispatch string) eventing.Envelope {
	p, _ := json.Marshal(map[string]string{"subject_id": dispatch})
	return eventing.Envelope{ID: eventing.EventID(id), Source: docapi.Source, Type: eventing.EventType(typ), Scope: "T", Payload: p}
}

// 验收标准_阶段8 七 2 (V2.159): ORG records DOC's state of a dispatch it holds a reservation for, when it does not hold that
// outcome yet; a dispatch never reserved, or still PREPARED, records nothing.
func TestORGRecordsDOCsOutcomes(t *testing.T) {
	now := func() time.Time { return time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC) }
	reserved := orgapi.ContactTransferOutcome{Year: 2026, Held: true}
	s := &settled{org: map[string]orgapi.ContactTransferOutcome{"D-SENT": reserved, "D-AGAIN": {Year: 2026, Held: true, Outcome: "SENT", OutcomeNo: 1},
		"D-PREP": reserved, "D-FAIL": {Year: 2026, Held: true, Outcome: "UNKNOWN", OutcomeNo: 1}, "D-REFUSED": reserved},
		doc: map[string]string{"D-SENT": "SENT", "D-AGAIN": "SENT", "D-PREP": "PREPARED", "D-FAIL": "FAILED", "D-NEVER": "SENT", "D-REFUSED": "SENT"}}
	sub := subscribeTransferOutcomes(s, s, now)
	if !sub.wants(dispatchEvent("E", docapi.DocumentDispatchOutcomeUnknown, "D-1")) || sub.wants(dispatchEvent("E", docapi.DocumentDispatchPrepared, "D-1")) ||
		sub.wants(fulEvent("E", docapi.DocumentDispatched, "D-1")) {
		t.Fatal("the events the subscriber wants")
	}
	for i, d := range []string{"D-SENT", "D-AGAIN", "D-PREP", "D-FAIL", "D-NEVER"} {
		if err := sub.handle(context.Background(), dispatchEvent("E"+string(rune('1'+i)), docapi.DocumentDispatched, d)); err != nil {
			t.Fatalf("%s: %v", d, err)
		}
	}
	s.answer = orgapi.ErrDispatchNotReserved
	if err := sub.handle(context.Background(), dispatchEvent("E9", docapi.DocumentDispatched, "D-REFUSED")); err != nil {
		t.Fatalf("a dispatch ORG answers never reserved: %v", err)
	}
	want := []string{"D-SENT SENT sub:org.transfer-outcome:E1", "D-FAIL FAILED sub:org.transfer-outcome:E4", "D-REFUSED SENT sub:org.transfer-outcome:E9"}
	if !slices.Equal(s.got, want) {
		t.Fatalf("recorded %v, want %v", s.got, want)
	}
}

// 七 3: the schedule's job lists the reservations ORG entered 30 days ago or more, held without being sent, and settles
// each from DOC's state: PREPARED, or unknown to DOC, is EXPIRED; an outcome DOC holds and ORG does not is recorded.
func TestTheJobExpiresReservationsLeftUnsent(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	reserved := orgapi.ContactTransferOutcome{Year: 2026, Held: true}
	s := &settled{org: map[string]orgapi.ContactTransferOutcome{"D-PREP": reserved, "D-GONE": reserved, "D-MISSED": reserved,
		"D-FAILED": {Year: 2026, Held: true, Outcome: "FAILED", OutcomeNo: 2}},
		doc:  map[string]string{"D-PREP": "PREPARED", "D-MISSED": "SENT", "D-FAILED": "FAILED"},
		held: []orgapi.ContactTransferOutcome{{DispatchID: "D-PREP"}, {DispatchID: "D-GONE"}, {DispatchID: "D-MISSED"}, {DispatchID: "D-FAILED", OutcomeNo: 2}}}
	w := &CaseWorker{now: func() time.Time { return now }, logger: slog.New(slog.NewTextHandler(io.Discard, nil)), transfers: s, dispatches: s}
	w.expireTransfers(context.Background(), "T")
	if !s.listedAt.Equal(now.Add(-30 * 24 * time.Hour)) {
		t.Fatalf("listed those entered before %v", s.listedAt)
	}
	want := []string{"D-PREP EXPIRED job:transfer-expiry:D-PREP:1", "D-GONE EXPIRED job:transfer-expiry:D-GONE:1", "D-MISSED SENT job:transfer-expiry:D-MISSED:1"}
	if !slices.Equal(s.got, want) {
		t.Fatalf("recorded %v, want %v (not the one FAILED already)", s.got, want)
	}
}
