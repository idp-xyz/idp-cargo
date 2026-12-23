package bootstrap

import (
	"context"
	"io"
	"log/slog"
	"strconv"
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
	// the settings in force by legal entity and item (V2.177); an item not given takes its default; settingsErr fails
	// the read of a legal entity's settings
	settings    map[string]map[string]string
	settingsErr map[string]error
	itemsRead   []string
	// overdueAt, when given, answers fin.F11 by legal entity and time (the zero time: now), for the settings' history
	overdueAt func(le string, at time.Time) string
	// pastErr fails a read of the settings as of a past time
	pastErr error
}

func (f *fakeCredit) ListCreditExposure(_ context.Context, q finapi.ListCreditExposure) ([]finapi.CreditAccount, error) {
	var out []finapi.CreditAccount
	for _, a := range f.accounts {
		if a.LegalEntityID == q.LegalEntityID {
			out = append(out, a)
		}
	}
	return out, nil
}
func (f *fakeCredit) ListOpenDebtorItems(_ context.Context, q finapi.ListOpenDebtorItems) ([]finapi.DebtorInvoice, error) {
	f.itemsRead = append(f.itemsRead, q.DebtorPartyID)
	return f.items[q.DebtorPartyID], nil
}
func (f *fakeCredit) GetFinSettings(_ context.Context, q finapi.GetFinSettings) (finapi.FinSettings, error) {
	if err := f.settingsErr[q.ScopeID]; err != nil {
		return finapi.FinSettings{}, err
	}
	if !q.AsOf.IsZero() && f.pastErr != nil {
		return finapi.FinSettings{}, f.pastErr
	}
	out := finapi.FinSettings{TenantID: q.TenantID, ScopeKind: q.ScopeKind, ScopeID: q.ScopeID}
	for key, def := range map[string]string{finapi.SettingAutoHoldOverLimit: finapi.AutoHold, finapi.SettingAutoHoldOverdue: finapi.AfterThirty} {
		v, set := f.settings[q.ScopeID][key]
		if !set {
			v = def
		}
		if key == finapi.SettingAutoHoldOverdue && f.overdueAt != nil {
			v, set = f.overdueAt(q.ScopeID, q.AsOf), true
		}
		out.Items = append(out.Items, finapi.FinSetting{Key: key, Value: v, Default: !set})
	}
	return out, nil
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
	if late.DebtorPartyID != "late" || late.Code != finapi.HoldOverdue || !strings.Contains(late.Reason, "debit note INV-0001 was due 2026-11-01, 52 days ago (more than 30, setting fin.F11 AFTER_30_DAYS)") {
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

type entities []string

func (e entities) ListLegalEntities(context.Context, orgapi.ListLegalEntities) ([]orgapi.LegalEntityRef, error) {
	var out []orgapi.LegalEntityRef
	for _, id := range e {
		out = append(out, orgapi.LegalEntityRef{LegalEntityID: id})
	}
	return out, nil
}

// 验收标准_阶段10 七 (V2.177): the worker follows the settings in force for each account's legal entity: fin.F10
// DO_NOT_HOLD leaves a debtor over its limit, fin.F11 names the days (or DO_NOT_HOLD, and the open items are then not
// read), the reason names the setting; a legal entity whose settings cannot be read is left until the next check.
func TestTheWorkerFollowsTheLegalEntitysCreditSettings(t *testing.T) {
	cny := func(minor int64) kernel.Money { return kernel.Money{Currency: "CNY", Minor: minor} }
	terms := []finapi.CreditTerms{{Limit: cny(10_000_00)}}
	account := func(le, debtor string, over bool) finapi.CreditAccount {
		return finapi.CreditAccount{LegalEntityID: le, DebtorPartyID: debtor, Revision: 1, Status: finapi.CreditOK, Terms: terms, Exposure: cny(20_000_00), OverLimit: over}
	}
	f := &fakeCredit{accounts: []finapi.CreditAccount{
		account("NO-LIMIT-RULE", "over-a", true),    // F10 DO_NOT_HOLD: left
		account("NO-LIMIT-RULE", "late-a", false),   // its 31 days late note still holds it (F11 default, 30 days)
		account("FIFTEEN", "late-b", false),         // F11 AFTER_15_DAYS: 16 days late, held
		account("FIFTEEN", "late-c", false),         // 15 days late exactly: left
		account("NO-OVERDUE-RULE", "late-d", false), // F11 DO_NOT_HOLD: left, its items not read
		account("NO-OVERDUE-RULE", "over-d", true),  // F10 default: held over the limit
		account("UNREADABLE", "over-e", true),       // the settings cannot be read: left
	}, items: map[string][]finapi.DebtorInvoice{
		"late-a": {{InvoiceID: "DN-A", Number: "INV-A", DueDate: "2026-11-22", Open: cny(10_00)}},
		"late-b": {{InvoiceID: "DN-B", Number: "INV-B", DueDate: "2026-12-07", Open: cny(10_00)}},
		"late-c": {{InvoiceID: "DN-C", Number: "INV-C", DueDate: "2026-12-08", Open: cny(10_00)}},
		"late-d": {{InvoiceID: "DN-D", Number: "INV-D", DueDate: "2026-09-01", Open: cny(10_00)}},
	}, settings: map[string]map[string]string{
		"NO-LIMIT-RULE":   {finapi.SettingAutoHoldOverLimit: finapi.AutoDoNotHold},
		"FIFTEEN":         {finapi.SettingAutoHoldOverdue: finapi.AfterFifteen},
		"NO-OVERDUE-RULE": {finapi.SettingAutoHoldOverdue: finapi.AutoDoNotHold},
	}, settingsErr: map[string]error{"UNREADABLE": context.DeadlineExceeded}}
	now := time.Date(2026, 12, 23, 2, 0, 0, 0, time.UTC) // 23 December in China
	w := &CaseWorker{now: func() time.Time { return now }, logger: slog.New(slog.NewTextHandler(io.Discard, nil)), credit: f,
		entities: entities{"NO-LIMIT-RULE", "FIFTEEN", "NO-OVERDUE-RULE", "UNREADABLE"}}
	w.holdCredit(context.Background(), "T")
	held := map[string]string{}
	for _, h := range f.holds {
		held[h.DebtorPartyID] = h.Code + " " + h.Reason
	}
	want := map[string]string{
		"late-a": finapi.HoldOverdue + " automatic, by the worker: debit note INV-A was due 2026-11-22, 31 days ago (more than 30, setting fin.F11 AFTER_30_DAYS)",
		"late-b": finapi.HoldOverdue + " automatic, by the worker: debit note INV-B was due 2026-12-07, 16 days ago (more than 15, setting fin.F11 AFTER_15_DAYS)",
		"over-d": finapi.HoldOverLimit + " automatic, by the worker: the exposure CNY 20000.00 is over the limit CNY 10000.00 (setting fin.F10 HOLD)",
	}
	if len(held) != len(want) {
		t.Fatalf("held: %v", held)
	}
	for debtor, w := range want {
		if !strings.HasPrefix(held[debtor], w) {
			t.Errorf("%s: %q, want %q…", debtor, held[debtor], w)
		}
	}
	for _, d := range f.itemsRead {
		if d == "late-d" || d == "over-d" {
			t.Errorf("the open items of %s were read under fin.F11 DO_NOT_HOLD", d)
		}
	}
	// a release under a shorter setting: the notes past 15 days at the release are left, a later one holds
	released := time.Date(2026, 12, 20, 2, 0, 0, 0, time.UTC)
	f2 := &fakeCredit{accounts: []finapi.CreditAccount{{LegalEntityID: "FIFTEEN", DebtorPartyID: "late-f", Revision: 2, Status: finapi.CreditOK, Terms: terms,
		Holds: []finapi.CreditHold{{HoldNo: 1, Code: finapi.HoldOverdue, PlacedBy: WorkerActor, ReleasedBy: "mia", ReleasedAt: released}}}},
		items: map[string][]finapi.DebtorInvoice{"late-f": {
			{InvoiceID: "DN-F1", Number: "INV-F1", DueDate: "2026-12-01", Open: cny(10_00)}, // 19 days at the release: left
			{InvoiceID: "DN-F2", Number: "INV-F2", DueDate: "2026-12-06", Open: cny(10_00)}, // 14 days at the release, 17 now: held
		}},
		settings: map[string]map[string]string{"FIFTEEN": {finapi.SettingAutoHoldOverdue: finapi.AfterFifteen}}}
	w2 := &CaseWorker{now: func() time.Time { return now }, logger: slog.New(slog.NewTextHandler(io.Discard, nil)), credit: f2, entities: entities{"FIFTEEN"}}
	w2.holdCredit(context.Background(), "T")
	if len(f2.holds) != 1 || !strings.Contains(f2.holds[0].Reason, "debit note INV-F2") {
		t.Fatalf("after a release under 15 days: %+v", f2.holds)
	}
	for _, v := range []string{finapi.AfterSevenDays, finapi.AfterFifteen, finapi.AfterThirty, finapi.AfterFortyFive, finapi.AfterSixty, finapi.AfterNinety} {
		if d, ok := finapi.OverdueDays(v); !ok || !strings.HasPrefix(v, "AFTER_"+strconv.Itoa(d)+"_") {
			t.Errorf("%s: %d days, %v", v, d, ok)
		}
	}
	if _, ok := finapi.OverdueDays(finapi.AutoDoNotHold); ok {
		t.Error("DO_NOT_HOLD has days")
	}
}

// V2.177's review, M1: "overdue at the release" is measured with fin.F11's days in force at the release (else at the
// hold's placing, when the release fell under DO_NOT_HOLD), not with today's days: loosening after a release does not
// hold for a note the release covered, and tightening does not exempt a note that was not overdue then.
func TestTheReleaseIsMeasuredWithTheDaysInForceThen(t *testing.T) {
	cny := func(minor int64) kernel.Money { return kernel.Money{Currency: "CNY", Minor: minor} }
	terms := []finapi.CreditTerms{{Limit: cny(100_000_00)}}
	placed, released := time.Date(2026, 11, 20, 2, 0, 0, 0, time.UTC), time.Date(2026, 12, 1, 2, 0, 0, 0, time.UTC)
	now := time.Date(2026, 12, 23, 2, 0, 0, 0, time.UTC)
	changed := time.Date(2026, 12, 10, 2, 0, 0, 0, time.UTC) // the setting changed after the release
	account := func(le, debtor string) finapi.CreditAccount {
		return finapi.CreditAccount{LegalEntityID: le, DebtorPartyID: debtor, Revision: 2, Status: finapi.CreditOK, Terms: terms,
			Holds: []finapi.CreditHold{{HoldNo: 1, Code: finapi.HoldOverdue, PlacedBy: WorkerActor, PlacedAt: placed, ReleasedBy: "mia", ReleasedAt: released}}}
	}
	history := map[string][]struct {
		from  time.Time
		value string
	}{
		"LOOSENED":  {{time.Time{}, finapi.AfterThirty}, {changed, finapi.AfterFortyFive}},
		"TIGHTENED": {{time.Time{}, finapi.AfterThirty}, {changed, finapi.AfterFifteen}},
		// overdue holds were off at the release, on again since: the days at the hold's placing measure it
		"OFF-AT-RELEASE": {{time.Time{}, finapi.AfterThirty}, {placed.Add(time.Hour), finapi.AutoDoNotHold}, {changed, finapi.AfterThirty}},
	}
	f := &fakeCredit{accounts: []finapi.CreditAccount{account("LOOSENED", "covered"), account("TIGHTENED", "not-covered"), account("OFF-AT-RELEASE", "covered-off")},
		items: map[string][]finapi.DebtorInvoice{
			"covered":     {{InvoiceID: "DN-1", Number: "INV-1", DueDate: "2026-10-27", Open: cny(10_00)}}, // 35 days at the release (over 30), 57 now
			"not-covered": {{InvoiceID: "DN-2", Number: "INV-2", DueDate: "2026-11-11", Open: cny(10_00)}}, // 20 days at the release (not over 30), 42 now
			"covered-off": {{InvoiceID: "DN-3", Number: "INV-3", DueDate: "2026-10-27", Open: cny(10_00)}}, // 35 days at the release, over the 30 at placing
		},
		overdueAt: func(le string, at time.Time) string {
			if at.IsZero() {
				at = now
			}
			v := ""
			for _, h := range history[le] {
				if !h.from.After(at) {
					v = h.value
				}
			}
			return v
		}}
	w := &CaseWorker{now: func() time.Time { return now }, logger: slog.New(slog.NewTextHandler(io.Discard, nil)), credit: f,
		entities: entities{"LOOSENED", "TIGHTENED", "OFF-AT-RELEASE"}}
	w.holdCredit(context.Background(), "T")
	if len(f.holds) != 1 || f.holds[0].DebtorPartyID != "not-covered" || !strings.Contains(f.holds[0].Reason, "debit note INV-2 was due 2026-11-11, 42 days ago (more than 15") {
		t.Fatalf("the holds: %+v", f.holds)
	}
}

// V2.177's review, L5: a value of fin.F10 or fin.F11 the worker does not know leaves the legal entity until the next
// check, logged, instead of turning the rule off without a word.
func TestAnUnknownCreditSettingLeavesTheLegalEntity(t *testing.T) {
	cny := func(minor int64) kernel.Money { return kernel.Money{Currency: "CNY", Minor: minor} }
	f := &fakeCredit{accounts: []finapi.CreditAccount{{LegalEntityID: "LE", DebtorPartyID: "over", Revision: 1, Status: finapi.CreditOK,
		Terms: []finapi.CreditTerms{{Limit: cny(1_00)}}, Exposure: cny(10_00), OverLimit: true}},
		settings: map[string]map[string]string{"LE": {finapi.SettingAutoHoldOverdue: "AFTER_20_DAYS"}}}
	var log strings.Builder
	w := &CaseWorker{now: time.Now, logger: slog.New(slog.NewTextHandler(&log, nil)), credit: f, entities: entities{"LE"}}
	w.holdCredit(context.Background(), "T")
	if len(f.holds) != 0 || !strings.Contains(log.String(), "a value the worker does not know") {
		t.Fatalf("holds %+v, log %s", f.holds, log.String())
	}
	if _, err := w.creditPolicyOf(context.Background(), "T", "LE"); err == nil {
		t.Fatal("an unknown value read as a policy")
	}
}

// The recheck of V2.177, R1: when the settings at a release cannot be read, the overdue rule waits for the next check and
// the over-limit rule still holds the debtor.
func TestAFailedReadAtTheReleaseLeavesTheOverLimitRule(t *testing.T) {
	cny := func(minor int64) kernel.Money { return kernel.Money{Currency: "CNY", Minor: minor} }
	released := time.Date(2026, 12, 1, 2, 0, 0, 0, time.UTC)
	f := &fakeCredit{accounts: []finapi.CreditAccount{{LegalEntityID: "LE", DebtorPartyID: "over", Revision: 3, Status: finapi.CreditOK,
		Terms: []finapi.CreditTerms{{Limit: cny(1_00)}}, Exposure: cny(10_00), OverLimit: true,
		Holds: []finapi.CreditHold{{HoldNo: 1, Code: finapi.HoldOverdue, PlacedBy: WorkerActor, PlacedAt: released.Add(-time.Hour), ReleasedBy: "mia", ReleasedAt: released}}}},
		items:   map[string][]finapi.DebtorInvoice{"over": {{InvoiceID: "DN-1", Number: "INV-1", DueDate: "2026-11-01", Open: cny(10_00)}}},
		pastErr: context.DeadlineExceeded}
	w := &CaseWorker{now: func() time.Time { return time.Date(2026, 12, 23, 2, 0, 0, 0, time.UTC) }, logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		credit: f, entities: entities{"LE"}}
	w.holdCredit(context.Background(), "T")
	if len(f.holds) != 1 || f.holds[0].Code != finapi.HoldOverLimit || strings.Contains(f.holds[0].Reason, "debit note") {
		t.Fatalf("the holds: %+v", f.holds)
	}
}
