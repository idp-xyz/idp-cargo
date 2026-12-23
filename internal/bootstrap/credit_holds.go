package bootstrap

import (
	"context"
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
// open debit notes is more than autoHoldOverdueDays past due in China time (OVERDUE), the reason saying what it saw and
// that the hold is the worker's. A hold is released by a person only, as before (OD-8 A); while its cause stands, the
// next check holds the debtor again, so the limit is raised or the money received first. The worker's principal holds
// fin:PlaceCreditHold, nothing more of FIN's commands.

// autoHoldOverdueDays is how many days past due an open debit note holds its debtor's credit. A fixed figure, not a FIN
// setting (FIN's settings are an approved catalogue whose values the database lists; 四之三 records the choice): the
// accountant confirms it (the external confirmations list). Source: CargoWise's credit control stops credit on overdue
// debts; the figure is Cargo's, not checked against it.
const autoHoldOverdueDays = 30

// workerEntities is ORG's legal entities, whose credit accounts the automatic hold reads.
type workerEntities interface {
	ListLegalEntities(ctx context.Context, q orgapi.ListLegalEntities) ([]orgapi.LegalEntityRef, error)
}

// workerCredit is FIN's credit as the automatic hold reads and places it.
type workerCredit interface {
	ListCreditExposure(ctx context.Context, q finapi.ListCreditExposure) ([]finapi.CreditAccount, error)
	ListOpenDebtorItems(ctx context.Context, q finapi.ListOpenDebtorItems) ([]finapi.DebtorInvoice, error)
	PlaceCreditHold(ctx context.Context, cmd finapi.PlaceCreditHold) (finapi.Receipt, error)
}

// chinaTime is the business calendar's zone (FIN's dates are China's).
var chinaTime = time.FixedZone("CST", 8*3600)

func moneyText(m kernel.Money) string {
	return fmt.Sprintf("%s %d.%02d", m.Currency, m.Minor/100, abs(m.Minor%100))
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
	actor := w.as(ctx, tenant)
	// FIN lists a legal entity's accounts: each of the tenant's legal entities in turn
	entities, err := w.entities.ListLegalEntities(actor, orgapi.ListLegalEntities{TenantID: tenant})
	if err != nil {
		w.logger.Error("credit: the legal entities were not read", "tenant", tenant, "error", err)
		return
	}
	var accounts []finapi.CreditAccount
	for _, le := range entities {
		some, err := w.credit.ListCreditExposure(actor, finapi.ListCreditExposure{TenantID: tenant, LegalEntityID: le.LegalEntityID})
		if err != nil {
			w.logger.Error("credit: the accounts were not read", "tenant", tenant, "legal_entity", le.LegalEntityID, "error", err)
			continue
		}
		accounts = append(accounts, some...)
	}
	today := w.now().In(chinaTime).Format(time.DateOnly)
	for _, a := range accounts {
		if a.Status == finapi.CreditOnHold || len(a.Terms) == 0 {
			continue
		}
		code, reason := "", ""
		if a.OverLimit {
			limit := a.Terms[len(a.Terms)-1].Limit
			code, reason = finapi.HoldOverLimit, fmt.Sprintf("automatic, by the worker: the exposure %s is over the limit %s", moneyText(a.Exposure), moneyText(limit))
		} else {
			items, err := w.credit.ListOpenDebtorItems(actor, finapi.ListOpenDebtorItems{TenantID: tenant, LegalEntityID: a.LegalEntityID, DebtorPartyID: a.DebtorPartyID})
			if err != nil {
				w.logger.Error("credit: the open items were not read", "tenant", tenant, "debtor", a.DebtorPartyID, "error", err)
				continue
			}
			if d, n, late := overdue(items, today); late {
				code, reason = finapi.HoldOverdue, fmt.Sprintf("automatic, by the worker: debit note %s was due %s, %d days ago (more than %d)", n, d.DueDate,
					daysBetween(d.DueDate, today), autoHoldOverdueDays)
			}
		}
		if code == "" {
			continue
		}
		_, err := w.credit.PlaceCreditHold(actor, finapi.PlaceCreditHold{CommandID: fmt.Sprintf("credit:auto-hold:%s:%s:%d", a.LegalEntityID, a.DebtorPartyID, a.Revision),
			TenantID: tenant, ActorID: WorkerActor, LegalEntityID: a.LegalEntityID, DebtorPartyID: a.DebtorPartyID, ExpectedRevision: a.Revision, Code: code,
			Reason: reason, OccurredAt: w.now()})
		if err != nil {
			w.logger.Warn("credit: an automatic hold was not placed; the next check tries again", "tenant", tenant, "debtor", a.DebtorPartyID, "error", err)
			continue
		}
		w.logger.Info("credit: held automatically", "tenant", tenant, "legal_entity", a.LegalEntityID, "debtor", a.DebtorPartyID, "code", code)
	}
}

// overdue answers the oldest open debit note more than autoHoldOverdueDays past due on the date today.
func overdue(items []finapi.DebtorInvoice, today string) (finapi.DebtorInvoice, string, bool) {
	var oldest finapi.DebtorInvoice
	found := false
	for _, d := range items {
		if d.DueDate == "" || d.Open.Minor <= 0 || daysBetween(d.DueDate, today) <= autoHoldOverdueDays {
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
	from := time.Time{}
	for {
		page, err := w.live.ListOpenConsolidations(actor, phyapi.ListOpenConsolidations{TenantID: tenant, AndClosed: true, DepartureFrom: from, Limit: 200})
		if err != nil {
			return 0, err
		}
		fresh := 0
		for _, c := range page {
			if !seen[c.ConsolidationID] {
				seen[c.ConsolidationID], fresh = true, fresh+1
				subjects = append(subjects, evtapi.WatchedSubject{Kind: evtapi.SubjectConsolidation, ID: c.ConsolidationID})
			}
			if c.PlannedDeparture.After(from) {
				from = c.PlannedDeparture
			}
		}
		if len(page) < 200 || fresh == 0 {
			break
		}
	}
	enrolled := 0
	for _, s := range subjects {
		event := "enroll-in-transit:" + s.ID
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
		if _, err := w.refreshScopes(ctx, tenant, subjects); err != nil {
			w.logger.Error("enroll: a refresh failed; the schedule refreshes it again", "tenant", tenant, "error", err)
		}
	}
	return enrolled, nil
}
