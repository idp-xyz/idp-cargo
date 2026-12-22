package bootstrap

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strconv"
	"testing"
	"time"

	comapi "go.idp.xyz/idp-cargo/internal/contexts/com/api"
	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	orgapi "go.idp.xyz/idp-cargo/internal/contexts/org/api"
	seaapi "go.idp.xyz/idp-cargo/internal/contexts/sea/api"
)

// purged fakes the contexts' purges: each kind holds rows due, purged a batch at a time; and the purge log.
type purgedFake struct {
	due    map[string]int
	fail   string
	logged []string
}

func (f *purgedFake) take(kind string, limit int) (int, error) {
	if kind == f.fail {
		return 0, errors.New(kind + " is down")
	}
	n := min(f.due[kind], limit)
	f.due[kind] -= n
	return n, nil
}
func (f *purgedFake) PurgeContactAccessLog(_ context.Context, q comapi.PurgeAccessLog) (int, error) {
	return f.take("com", q.Limit)
}
func (f *purgedFake) PurgeSignatoryAccessLog(_ context.Context, q seaapi.PurgeAccessLog) (int, error) {
	return f.take("sea", q.Limit)
}
func (f *purgedFake) PurgeDispatchContacts(_ context.Context, q docapi.PurgeDispatchContacts) (docapi.PurgeResult, error) {
	n, err := f.take("doc", q.Limit)
	return docapi.PurgeResult{Subjects: n, Rows: 3 * n}, err
}
func (f *purgedFake) Record(_ context.Context, _, module, kind string, rows int) error {
	f.logged = append(f.logged, module+" "+kind+" "+strconv.Itoa(rows))
	return nil
}

type orgPurged struct{ f *purgedFake }

func (o orgPurged) PurgeContactAccessLog(_ context.Context, q orgapi.PurgePersonalData) (int, error) {
	return o.f.take("org", q.Limit)
}
func (o orgPurged) PurgeTransferRegister(_ context.Context, q orgapi.PurgePersonalData) (orgapi.RegisterPurge, error) {
	n, err := o.f.take("register", q.Limit)
	if n == 0 {
		return orgapi.RegisterPurge{}, err
	}
	return orgapi.RegisterPurge{Year: 2023, Keys: n}, err
}

// 验收标准_阶段8 八 2 (V2.160): each kind is purged in batches until one comes short, at most ten a round, each batch
// logged; the day is done when every kind came short, and not before; a failure leaves the day open.
func TestThePurgeDrainsEachKindOnceADay(t *testing.T) {
	now := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	f := &purgedFake{due: map[string]int{"com": 1200, "org": 3, "sea": 0, "doc": 150, "register": 600}}
	w := &CaseWorker{now: func() time.Time { return now }, logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		purge: &purgeSources{com: f, org: orgPurged{f}, sea: f, doc: f, log: f}}
	w.purgePersonalData(context.Background(), "T")
	want := []string{"COM order_contact_access 500", "COM order_contact_access 500", "COM order_contact_access 200", "ORG party_contact_access 3",
		"ORG contact_transfer_reservation 500", "ORG contact_transfer_reservation 100", "DOC dispatch_contact 300", "DOC dispatch_contact 150"}
	if !slices.Equal(f.logged, want) {
		t.Fatalf("logged %v, want %v", f.logged, want)
	}
	if _, done := w.purged["T"]; !done {
		t.Fatal("every kind came short: the day is done")
	}
	f.due["com"], f.logged = 10, nil
	w.purgePersonalData(context.Background(), "T")
	if len(f.logged) != 0 {
		t.Fatalf("again the same day: %v", f.logged)
	}
	now = now.Add(25 * time.Hour)
	f.due["org"], f.fail = 6000, "sea"
	w.purgePersonalData(context.Background(), "T")
	if n := f.due["org"]; n != 1000 {
		t.Fatalf("ten batches of 500 a round: %d left", n)
	}
	// SEA down: the round is tried again in an hour, not at every check (the review's L2)
	f.due["org"], f.due["com"] = 0, 10
	now = now.Add(59 * time.Minute)
	w.purgePersonalData(context.Background(), "T")
	if n := f.due["com"]; n != 10 {
		t.Fatalf("within the hour, nothing runs: COM has %d left", n)
	}
	now = now.Add(2 * time.Minute)
	f.fail = ""
	w.purgePersonalData(context.Background(), "T")
	if n := f.due["com"]; n != 0 || !w.purged["T"].Equal(now) {
		t.Fatalf("after the hour, the round runs and finishes: COM %d, done %v", n, w.purged["T"])
	}
}
