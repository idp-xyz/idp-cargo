package bootstrap

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	finapi "go.idp.xyz/idp-cargo/internal/contexts/fin/api"
	orgapi "go.idp.xyz/idp-cargo/internal/contexts/org/api"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

type fakeCredit struct {
	accounts []finapi.CreditAccount
	items    map[string][]finapi.DebtorInvoice
	holds    []finapi.PlaceCreditHold
	who      []string
}

func (f *fakeCredit) ListCreditExposure(_ context.Context, _ finapi.ListCreditExposure) ([]finapi.CreditAccount, error) {
	return f.accounts, nil
}
func (f *fakeCredit) ListOpenDebtorItems(_ context.Context, q finapi.ListOpenDebtorItems) ([]finapi.DebtorInvoice, error) {
	return f.items[q.DebtorPartyID], nil
}
func (f *fakeCredit) PlaceCreditHold(ctx context.Context, cmd finapi.PlaceCreditHold) (finapi.Receipt, error) {
	f.holds = append(f.holds, cmd)
	p, _ := identity.PrincipalFrom(ctx)
	f.who = append(f.who, strings.Join(p.Permissions, ","))
	return finapi.Receipt{}, nil
}

type oneEntity struct{}

func (oneEntity) ListLegalEntities(context.Context, orgapi.ListLegalEntities) ([]orgapi.LegalEntityRef, error) {
	return []orgapi.LegalEntityRef{{LegalEntityID: "LE"}}, nil
}

// 验收标准_阶段10 四之三 1 (V2.176): the worker holds a debtor over its limit (OVER_LIMIT) or with a debit note more than
// 30 days past due in China time (OVERDUE), the reason saying so and that the hold is the worker's; a debtor on hold, one
// without terms, one 30 days past due exactly, or one whose note is settled, is left as it is.
func TestTheWorkerHoldsCreditOverItsLimitOrOverdue(t *testing.T) {
	cny := func(minor int64) kernel.Money { return kernel.Money{Currency: "CNY", Minor: minor} }
	terms := []finapi.CreditTerms{{Limit: cny(10_000_00)}}
	f := &fakeCredit{accounts: []finapi.CreditAccount{
		{LegalEntityID: "LE", DebtorPartyID: "over", Revision: 3, Status: finapi.CreditOK, Terms: terms, Exposure: cny(12_345_67), OverLimit: true},
		{LegalEntityID: "LE", DebtorPartyID: "late", Revision: 2, Status: finapi.CreditOK, Terms: terms, Exposure: cny(1_000_00)},
		{LegalEntityID: "LE", DebtorPartyID: "held", Revision: 5, Status: finapi.CreditOnHold, Terms: terms, OverLimit: true},
		{LegalEntityID: "LE", DebtorPartyID: "noterms", Revision: 1, Status: finapi.CreditOK, OverLimit: true},
		{LegalEntityID: "LE", DebtorPartyID: "edge", Revision: 1, Status: finapi.CreditOK, Terms: terms},
		{LegalEntityID: "LE", DebtorPartyID: "paid", Revision: 1, Status: finapi.CreditOK, Terms: terms},
	}, items: map[string][]finapi.DebtorInvoice{
		"late": {{InvoiceID: "DN-2", Number: "INV-0002", DueDate: "2026-11-20", Open: cny(100_00)}, {InvoiceID: "DN-1", Number: "INV-0001", DueDate: "2026-11-01", Open: cny(50_00)}},
		"edge": {{InvoiceID: "DN-3", Number: "INV-0003", DueDate: "2026-11-23", Open: cny(100_00)}},
		"paid": {{InvoiceID: "DN-4", Number: "INV-0004", DueDate: "2026-10-01", Open: cny(0)}},
	}}
	// 2026-12-23 00:30 in China, 2026-12-22 16:30 UTC: China's date counts
	now := time.Date(2026, 12, 22, 16, 30, 0, 0, time.UTC)
	w := &CaseWorker{now: func() time.Time { return now }, logger: slog.New(slog.NewTextHandler(io.Discard, nil)), credit: f, entities: oneEntity{}}
	w.holdCredit(context.Background(), "T")
	if len(f.holds) != 2 {
		t.Fatalf("the holds: %+v", f.holds)
	}
	over, late := f.holds[0], f.holds[1]
	if over.DebtorPartyID != "over" || over.Code != finapi.HoldOverLimit || over.ExpectedRevision != 3 || over.ActorID != WorkerActor ||
		over.CommandID != "credit:auto-hold:LE:over:3" || !strings.Contains(over.Reason, "automatic, by the worker: the exposure CNY 12345.67 is over the limit CNY 10000.00") {
		t.Fatalf("over the limit: %+v", over)
	}
	if late.DebtorPartyID != "late" || late.Code != finapi.HoldOverdue || !strings.Contains(late.Reason, "debit note INV-0001 was due 2026-11-01, 52 days ago (more than 30)") {
		t.Fatalf("overdue: %+v", late)
	}
	if !strings.Contains(f.who[0], "fin:"+finapi.ActionPlaceCreditHold) {
		t.Fatalf("the worker's principal: %v", f.who[0])
	}
}

// The review of V2.176, M1, M2, L4, and its recheck's R1: a person's release of a hold stands for that hold's own rule
// until its cause changes (an OVER_LIMIT release until the limit is set after that hold was placed, an OVERDUE release
// for the notes overdue at it); a MANUAL release exempts nothing; a tenant is checked at most once in its cadence;
// amounts are written in their currency's decimals.
func TestTheWorkerRespectsAPersonsRelease(t *testing.T) {
	cny := func(minor int64) kernel.Money { return kernel.Money{Currency: "CNY", Minor: minor} }
	placed, released := time.Date(2026, 12, 9, 2, 0, 0, 0, time.UTC), time.Date(2026, 12, 10, 2, 0, 0, 0, time.UTC) // 10 December in China
	hold := func(code string) []finapi.CreditHold {
		return []finapi.CreditHold{{HoldNo: 1, Code: code, PlacedBy: WorkerActor, PlacedAt: placed, ReleasedBy: "mia", ReleasedAt: released}}
	}
	terms := func(limit int64, set time.Time) []finapi.CreditTerms {
		return []finapi.CreditTerms{{Version: 1, Limit: cny(limit), SetAt: set}}
	}
	f := &fakeCredit{accounts: []finapi.CreditAccount{
		// an over-limit hold released, the limit not set since it was placed: left
		{LegalEntityID: "LE", DebtorPartyID: "kept-over", Revision: 4, Status: finapi.CreditOK, OverLimit: true, Exposure: cny(500_00), Holds: hold(finapi.HoldOverLimit),
			Terms: terms(100_00, placed.Add(-time.Hour))},
		// A: the limit raised after the hold was placed, then released; over the new limit later: held
		{LegalEntityID: "LE", DebtorPartyID: "raised-then-over", Revision: 5, Status: finapi.CreditOK, OverLimit: true, Exposure: cny(5_000_00), Holds: hold(finapi.HoldOverLimit),
			Terms: terms(1_000_00, placed.Add(time.Hour))},
		// B: a manual hold released earlier exempts nothing: over its limit, held
		{LegalEntityID: "LE", DebtorPartyID: "manual-then-over", Revision: 2, Status: finapi.CreditOK, OverLimit: true, Exposure: cny(500_00), Holds: hold(finapi.HoldManual),
			Terms: terms(100_00, placed.Add(-48*time.Hour))},
		// C: over the limit and overdue: held over the limit, the reason naming the overdue note too
		{LegalEntityID: "LE", DebtorPartyID: "over-and-late", Revision: 3, Status: finapi.CreditOK, OverLimit: true, Exposure: cny(500_00),
			Terms: terms(100_00, placed.Add(-48*time.Hour))},
		// C, later: the over-limit hold released with the limit raised; the overdue note still holds it
		{LegalEntityID: "LE", DebtorPartyID: "released-over-late", Revision: 6, Status: finapi.CreditOK, Exposure: cny(500_00), Holds: hold(finapi.HoldOverLimit),
			Terms: terms(1_000_00, placed.Add(time.Hour))},
		// an overdue hold released: the note overdue at the release is left, one passing its 30 days since holds it
		{LegalEntityID: "LE", DebtorPartyID: "late", Revision: 2, Status: finapi.CreditOK, Holds: hold(finapi.HoldOverdue), Terms: terms(100_000_00, time.Time{})},
		{LegalEntityID: "LE", DebtorPartyID: "late-old", Revision: 2, Status: finapi.CreditOK, Holds: hold(finapi.HoldOverdue), Terms: terms(100_000_00, time.Time{})},
	}, items: map[string][]finapi.DebtorInvoice{
		"over-and-late":      {{InvoiceID: "DN-9", Number: "INV-9", DueDate: "2026-10-19", Open: cny(10_00)}},
		"released-over-late": {{InvoiceID: "DN-8", Number: "INV-8", DueDate: "2026-10-19", Open: cny(10_00)}},
		"late":               {{InvoiceID: "DN-1", Number: "INV-1", DueDate: "2026-11-01", Open: cny(10_00)}, {InvoiceID: "DN-2", Number: "INV-2", DueDate: "2026-11-15", Open: cny(10_00)}},
		"late-old":           {{InvoiceID: "DN-3", Number: "INV-3", DueDate: "2026-11-01", Open: cny(10_00)}},
	}}
	now := time.Date(2026, 12, 23, 2, 0, 0, 0, time.UTC)
	w := &CaseWorker{now: func() time.Time { return now }, logger: slog.New(slog.NewTextHandler(io.Discard, nil)), credit: f, entities: oneEntity{}}
	w.holdCredit(context.Background(), "T")
	held := map[string]string{}
	for _, h := range f.holds {
		held[h.DebtorPartyID] = h.Code + " " + h.Reason
	}
	want := map[string]string{
		"raised-then-over":   finapi.HoldOverLimit + " automatic, by the worker: the exposure CNY 5000.00 is over the limit CNY 1000.00",
		"manual-then-over":   finapi.HoldOverLimit,
		"over-and-late":      "and debit note INV-9 was due 2026-10-19, 65 days ago",
		"released-over-late": finapi.HoldOverdue + " automatic, by the worker: debit note INV-8",
		"late":               finapi.HoldOverdue + " automatic, by the worker: debit note INV-2",
	}
	if len(held) != len(want) {
		t.Fatalf("held: %v", held)
	}
	for debtor, w := range want {
		if !strings.Contains(held[debtor], w) {
			t.Errorf("%s: %q, want %q", debtor, held[debtor], w)
		}
	}
	if !strings.Contains(held["late"], "a person then releases the hold") {
		t.Errorf("the overdue reason: %q", held["late"])
	}
	// within the hour the tenant is not checked again
	f.holds = nil
	now = now.Add(30 * time.Minute)
	w.holdCredit(context.Background(), "T")
	if len(f.holds) != 0 {
		t.Fatalf("checked again within the hour: %+v", f.holds)
	}
	for m, want := range map[kernel.Money]string{{Currency: "JPY", Minor: 12345}: "JPY 12345", {Currency: "KWD", Minor: 1234}: "KWD 1.234",
		{Currency: "CNY", Minor: 1234567}: "CNY 12345.67"} {
		if got := moneyText(m); got != want {
			t.Errorf("%+v: %q, want %q", m, got, want)
		}
	}
}
