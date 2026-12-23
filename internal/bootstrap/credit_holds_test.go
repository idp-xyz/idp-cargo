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
