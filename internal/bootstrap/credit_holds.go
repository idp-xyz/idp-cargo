package bootstrap

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"

	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	finapi "go.idp.xyz/idp-cargo/internal/contexts/fin/api"
	orgapi "go.idp.xyz/idp-cargo/internal/contexts/org/api"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
)

// The automatic credit hold (V2.176; 验收标准_阶段10_收尾余项.md 四之三 1): at each check the worker holds, for each of a
// tenant's credit accounts not on hold, the debtor's credit when its exposure is over its limit (OVER_LIMIT) or one of its
// open debit notes is past due by more than the days the legal entity's settings name, in China time (OVERDUE), the
// reason saying what it saw, under which setting, and that the hold is the worker's. Since V2.177 (七) the two rules are
// FIN's settings fin.F10 and fin.F11, in force for the legal entity of the account (its own value, else the company's,
// else the default: HOLD, and 30 days); DO_NOT_HOLD turns a rule off. A legal entity whose settings cannot be read is
// left until the next check. A hold is released by a person only, as before (OD-8 A), and the worker respects the
// release of a hold until its own cause changes (the review's M1, its recheck's R1): a person's release of an OVER_LIMIT
// hold stands until the limit is set after that hold was placed; of an OVERDUE hold, for the notes already past the
// days in force when it was released (V2.177's review, M1: not today's days); a MANUAL hold's release exempts neither
// rule. A value of F10 or F11 the worker does not know leaves the legal entity until the next check, logged. It checks a tenant at most once in its cadence (an
// hour by default; the review's M2: FIN's exposure reads every billed job), counting a tenant checked once FIN lists an
// account of it (one with credit terms or not). The worker's principal holds fin:PlaceCreditHold, nothing more of FIN's commands.

// creditPolicy is what a legal entity's settings say of the automatic hold (V2.177): whether over the limit holds, and
// after how many days past due a note holds (overdueDays 0: never). The values are written into the reasons.
type creditPolicy struct {
	overLimit    bool
	overdueDays  int
	overLimitSet string
	overdueSet   string
}

// creditPolicyOf answers the policy of a legal entity from FIN's settings in force for it.
func (w *CaseWorker) creditPolicyOf(ctx context.Context, tenant, le string) (creditPolicy, error) {
	in, err := w.credit.GetFinSettings(ctx, finapi.GetFinSettings{TenantID: tenant, ScopeKind: "LEGAL_ENTITY", ScopeID: le})
	if err != nil {
		return creditPolicy{}, err
	}
	p := creditPolicy{}
	for _, it := range in.Items {
		switch it.Key {
		case finapi.SettingAutoHoldOverLimit:
			p.overLimitSet, p.overLimit = it.Value, it.Value == finapi.AutoHold
			if it.Value != finapi.AutoHold && it.Value != finapi.AutoDoNotHold { // a value the worker does not know (the review's L5)
				return creditPolicy{}, fmt.Errorf("%s is %q, a value the worker does not know", it.Key, it.Value)
			}
		case finapi.SettingAutoHoldOverdue:
			p.overdueSet = it.Value
			p.overdueDays, _ = finapi.OverdueDays(it.Value)
			if p.overdueDays == 0 && it.Value != finapi.AutoDoNotHold {
				return creditPolicy{}, fmt.Errorf("%s is %q, a value the worker does not know", it.Key, it.Value)
			}
		}
	}
	if p.overLimitSet == "" || p.overdueSet == "" {
		return creditPolicy{}, fmt.Errorf("FIN's settings for legal entity %s do not answer %s and %s", le, finapi.SettingAutoHoldOverLimit, finapi.SettingAutoHoldOverdue)
	}
	return p, nil
}

// overdueDaysAt answers fin.F11's days in force for a legal entity at a time (0: DO_NOT_HOLD then).
func (w *CaseWorker) overdueDaysAt(ctx context.Context, tenant, le string, at time.Time) (int, error) {
	in, err := w.credit.GetFinSettings(ctx, finapi.GetFinSettings{TenantID: tenant, ScopeKind: "LEGAL_ENTITY", ScopeID: le, AsOf: at})
	if err != nil {
		return 0, err
	}
	for _, it := range in.Items {
		if it.Key == finapi.SettingAutoHoldOverdue {
			days, _ := finapi.OverdueDays(it.Value)
			return days, nil
		}
	}
	return 0, fmt.Errorf("FIN's settings for legal entity %s at %s do not answer %s", le, at.Format(time.RFC3339), finapi.SettingAutoHoldOverdue)
}

// releaseDays answers the days that measured "overdue at the release" of an OVERDUE hold a person released: fin.F11's
// days in force at the release, else (DO_NOT_HOLD then) at the hold's placing, else today's (the review of V2.177, M1).
// The settings at a past time do not change, so one check reads each legal entity and time once (history; the recheck's
// R2).
func (w *CaseWorker) releaseDays(ctx context.Context, tenant, le string, hold finapi.CreditHold, today int, history map[string]int) (int, error) {
	for _, at := range []time.Time{hold.ReleasedAt, hold.PlacedAt} {
		if at.IsZero() {
			continue
		}
		key := le + "@" + at.UTC().Format(time.RFC3339Nano)
		days, known := history[key]
		if !known {
			var err error
			if days, err = w.overdueDaysAt(ctx, tenant, le, at); err != nil {
				return 0, err
			}
			history[key] = days
		}
		if days > 0 {
			return days, nil
		}
	}
	return today, nil
}

// DefaultCreditCheckEvery is how often the worker checks a tenant's credit unless WithCreditCheckEvery sets another
// cadence (the review's M2; the trial checks every 30 seconds).
const DefaultCreditCheckEvery = time.Hour

// WithCreditCheckEvery sets how often the worker checks a tenant's credit; 0 checks at every sweep (the recheck's R2).
func (w *CaseWorker) WithCreditCheckEvery(every time.Duration) *CaseWorker {
	w.creditEvery = &every
	return w
}

// workerEntities is ORG's legal entities, whose credit accounts the automatic hold reads.
type workerEntities interface {
	ListLegalEntities(ctx context.Context, q orgapi.ListLegalEntities) ([]orgapi.LegalEntityRef, error)
}

// workerCredit is FIN's credit as the automatic hold reads and places it.
type workerCredit interface {
	ListCreditExposure(ctx context.Context, q finapi.ListCreditExposure) ([]finapi.CreditAccount, error)
	ListOpenDebtorItems(ctx context.Context, q finapi.ListOpenDebtorItems) ([]finapi.DebtorInvoice, error)
	PlaceCreditHold(ctx context.Context, cmd finapi.PlaceCreditHold) (finapi.Receipt, error)
	GetFinSettings(ctx context.Context, q finapi.GetFinSettings) (finapi.FinSettings, error) // the rules in force (V2.177)
}

// chinaTime is the business calendar's zone (FIN's dates are China's).
var chinaTime = time.FixedZone("CST", 8*3600)

// moneyText writes an amount in its currency's own decimals (the review's L4).
func moneyText(m kernel.Money) string {
	digits, ok := kernel.MinorDigits(m.Currency)
	if !ok || digits == 0 {
		return fmt.Sprintf("%s %d", m.Currency, m.Minor)
	}
	unit := int64(1)
	for range digits {
		unit *= 10
	}
	sign := ""
	if m.Minor < 0 {
		sign = "-"
	}
	return fmt.Sprintf("%s %s%d.%0*d", m.Currency, sign, abs(m.Minor)/unit, digits, abs(m.Minor)%unit)
}

func abs(n int64) int64 {
	if n < 0 {
		return -n
	}
	return n
}

// holdCredit holds the credit of a tenant's debtors over their limit or overdue.
func (w *CaseWorker) holdCredit(ctx context.Context, tenant string) {
	if w.credit == nil || w.entities == nil {
		return
	}
	every := DefaultCreditCheckEvery
	if w.creditEvery != nil {
		every = *w.creditEvery
	}
	w.creditMu.Lock()
	last, checked := w.creditChecked[tenant]
	w.creditMu.Unlock()
	if checked && w.now().Sub(last) < every {
		return
	}
	actor := w.as(ctx, tenant)
	// FIN lists a legal entity's accounts: each of the tenant's legal entities in turn
	entities, err := w.entities.ListLegalEntities(actor, orgapi.ListLegalEntities{TenantID: tenant})
	if err != nil {
		w.logger.Error("credit: the legal entities were not read", "tenant", tenant, "error", err)
		return
	}
	var accounts []finapi.CreditAccount
	policies := map[string]creditPolicy{}
	for _, le := range entities {
		some, err := w.credit.ListCreditExposure(actor, finapi.ListCreditExposure{TenantID: tenant, LegalEntityID: le.LegalEntityID})
		if err != nil {
			w.logger.Error("credit: the accounts were not read", "tenant", tenant, "legal_entity", le.LegalEntityID, "error", err)
			continue
		}
		accounts = append(accounts, some...)
		if len(some) == 0 {
			continue
		}
		p, err := w.creditPolicyOf(actor, tenant, le.LegalEntityID)
		if err != nil { // its accounts are left until the next check
			w.logger.Error("credit: the settings were not read", "tenant", tenant, "legal_entity", le.LegalEntityID, "error", err)
			continue
		}
		policies[le.LegalEntityID] = p
	}
	if len(accounts) > 0 { // a tenant without an account is looked at again at the next sweep (the recheck's R2)
		w.creditMu.Lock()
		if w.creditChecked == nil {
			w.creditChecked = map[string]time.Time{}
		}
		w.creditChecked[tenant] = w.now()
		w.creditMu.Unlock()
	}
	today := w.now().In(chinaTime).Format(time.DateOnly)
	history := map[string]int{} // fin.F11's days by legal entity and past time, read once in this check
	for _, a := range accounts {
		policy, known := policies[a.LegalEntityID]
		if !known || a.Status == finapi.CreditOnHold || len(a.Terms) == 0 {
			continue
		}
		terms := a.Terms[len(a.Terms)-1]
		// each rule respects the release of a hold that named it (the recheck's R1)
		overLimitRelease, overdueRelease := releasedByPerson(a.Holds, finapi.HoldOverLimit), releasedByPerson(a.Holds, finapi.HoldOverdue)
		overLimit := policy.overLimit && a.OverLimit && (overLimitRelease == nil || terms.SetAt.After(overLimitRelease.PlacedAt))
		var items []finapi.DebtorInvoice
		if policy.overdueDays > 0 { // fin.F11 DO_NOT_HOLD: the open items are not read
			items, err = w.credit.ListOpenDebtorItems(actor, finapi.ListOpenDebtorItems{TenantID: tenant, LegalEntityID: a.LegalEntityID, DebtorPartyID: a.DebtorPartyID})
			if err != nil { // the over-limit rule does not wait on the open items (the second recheck's nit 2)
				w.logger.Error("credit: the open items were not read", "tenant", tenant, "debtor", a.DebtorPartyID, "error", err)
				items = nil
			}
		}
		since, sinceDays := "", 0
		if overdueRelease != nil && policy.overdueDays > 0 {
			since = overdueRelease.ReleasedAt.In(chinaTime).Format(time.DateOnly)
			if sinceDays, err = w.releaseDays(actor, tenant, a.LegalEntityID, *overdueRelease, policy.overdueDays, history); err != nil {
				// the overdue side waits for the next check; the over-limit rule does not (the recheck's R1)
				w.logger.Error("credit: the settings at a release were not read; the overdue rule waits for the next check", "tenant", tenant, "debtor", a.DebtorPartyID, "error", err)
				items = nil
			}
		}
		d, n, late := overdue(items, today, since, policy.overdueDays, sinceDays)
		lateText := ""
		if late {
			lateText = fmt.Sprintf("debit note %s was due %s, %d days ago (more than %d, setting %s %s)", n, d.DueDate, daysBetween(d.DueDate, today),
				policy.overdueDays, finapi.SettingAutoHoldOverdue, policy.overdueSet)
		}
		code, reason := "", ""
		switch {
		case overLimit:
			code, reason = finapi.HoldOverLimit, fmt.Sprintf("automatic, by the worker: the exposure %s is over the limit %s (setting %s %s)",
				moneyText(a.Exposure), moneyText(terms.Limit), finapi.SettingAutoHoldOverLimit, policy.overLimitSet)
			if late {
				reason += "; and " + lateText
			}
			reason += "; a person's release of this hold stands until the limit is set again"
			if policy.overdueDays > 0 {
				reason += ", and leaves an overdue note to hold the debtor"
			}
		case late:
			code, reason = finapi.HoldOverdue, "automatic, by the worker: "+lateText+"; allocating a receipt or a credit note to the note removes the "+
				"cause, and a person then releases the hold; a release stands for the notes overdue at it"
		}
		if code == "" {
			continue
		}
		_, err = w.credit.PlaceCreditHold(actor, finapi.PlaceCreditHold{CommandID: fmt.Sprintf("credit:auto-hold:%s:%s:%d", a.LegalEntityID, a.DebtorPartyID, a.Revision),
			TenantID: tenant, ActorID: WorkerActor, LegalEntityID: a.LegalEntityID, DebtorPartyID: a.DebtorPartyID, ExpectedRevision: a.Revision, Code: code,
			Reason: reason, OccurredAt: w.now()})
		if err != nil {
			w.logger.Warn("credit: an automatic hold was not placed; the next check tries again", "tenant", tenant, "debtor", a.DebtorPartyID, "error", err)
			continue
		}
		w.logger.Info("credit: held automatically", "tenant", tenant, "legal_entity", a.LegalEntityID, "debtor", a.DebtorPartyID, "code", code)
	}
}

// releasedByPerson is the hold of a code a person released last; nil when none was (the worker never releases).
func releasedByPerson(holds []finapi.CreditHold, code string) *finapi.CreditHold {
	var last *finapi.CreditHold
	for i, h := range holds {
		if h.Code == code && !h.ReleasedAt.IsZero() && h.ReleasedBy != WorkerActor && (last == nil || h.ReleasedAt.After(last.ReleasedAt)) {
			last = &holds[i]
		}
	}
	return last
}

// overdue answers the oldest open debit note more than days past due on the date today (days 0: none); with a release
// date (since), only a note not yet more than sinceDays past due then (a person released the hold of the notes overdue
// then, as the days in force at the release measured it).
func overdue(items []finapi.DebtorInvoice, today, since string, days, sinceDays int) (finapi.DebtorInvoice, string, bool) {
	var oldest finapi.DebtorInvoice
	found := false
	for _, d := range items {
		if days <= 0 || d.DueDate == "" || d.Open.Minor <= 0 || daysBetween(d.DueDate, today) <= days {
			continue
		}
		if since != "" && daysBetween(d.DueDate, since) > sinceDays { // overdue already at the release
			continue
		}
		if !found || d.DueDate < oldest.DueDate {
			oldest, found = d, true
		}
	}
	return oldest, cmpText(oldest.Number, oldest.InvoiceID), found
}

func cmpText(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

// daysBetween is the number of days from the date from to the date to (YYYY-MM-DD); 0 when either is not a date.
func daysBetween(from, to string) int {
	f, err1 := time.Parse(time.DateOnly, from)
	t, err2 := time.Parse(time.DateOnly, to)
	if err1 != nil || err2 != nil {
		return 0
	}
	return int(t.Sub(f).Hours() / 24)
}

// workerConsolidations is PHY's consolidations as the enrollment lists them.
type workerConsolidations interface {
	ListOpenConsolidations(ctx context.Context, q phyapi.ListOpenConsolidations) ([]phyapi.ConsolidationSummary, error)
}

// EnrollInTransit lists a tenant's consolidations neither reconciled nor cancelled in the worker's scheduled checks, as an
// event of each would (V2.176; 四之三 2: a database upgraded from before V2.146 holds consolidations no event has named
// since; the pilot's database starts empty and every consolidation is enrolled by its own events). A consolidation
// enrolled already is left as it is. It answers how many it enrolled.
func (w *CaseWorker) EnrollInTransit(ctx context.Context, tenant string) (int, error) {
	if w.live == nil {
		return 0, fmt.Errorf("enroll: PHY is not composed here")
	}
	actor := w.as(ctx, tenant)
	var subjects []evtapi.WatchedSubject
	seen := map[string]bool{}
	// keyset paging by planned departure and id (the review's L1: many consolidations may share a departure)
	from, after := time.Time{}, ""
	for {
		page, err := w.live.ListOpenConsolidations(actor, phyapi.ListOpenConsolidations{TenantID: tenant, AndClosed: true, DepartureFrom: from,
			After: after, Limit: 200})
		if err != nil {
			return 0, err
		}
		for _, c := range page {
			if !seen[c.ConsolidationID] {
				seen[c.ConsolidationID] = true
				subjects = append(subjects, evtapi.WatchedSubject{Kind: evtapi.SubjectConsolidation, ID: c.ConsolidationID})
			}
		}
		if len(page) < 200 {
			break
		}
		from, after = page[len(page)-1].PlannedDeparture, page[len(page)-1].ConsolidationID
	}
	enrolled := 0
	for _, s := range subjects {
		event := "enroll-in-transit:" + s.ID
		if len(event) > 128 { // EVT's event ids are 128 characters at most (the review's L2)
			sum := sha256.Sum256([]byte(s.ID))
			event = "enroll-in-transit:sha256:" + hex.EncodeToString(sum[:16])
		}
		done, err := w.evt.EventRefreshed(ctx, evtapi.EventRefreshed{TenantID: tenant, EventID: event})
		if err != nil {
			return enrolled, err
		}
		if done {
			continue
		}
		if err = w.evt.NoteEventRefreshed(ctx, evtapi.NoteEventRefreshed{TenantID: tenant, EventID: event, Source: "idp-cargo.platform",
			EventType: "InTransitEnrolled.v1", Subjects: []evtapi.WatchedSubject{s}, At: w.now().UTC().Truncate(time.Microsecond)}); err != nil {
			return enrolled, err
		}
		enrolled++
	}
	if len(subjects) > 0 {
		if _, err := w.refreshScopes(ctx, tenant, subjects, ""); err != nil {
			w.logger.Error("enroll: a refresh failed; the schedule refreshes it again", "tenant", tenant, "error", err)
		}
	}
	return enrolled, nil
}
