//go:build integration

package integration

import (
	"context"
	"errors"
	"strings"
	"testing"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/fin/api"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
)

// 验收标准_阶段8_费用余下与后台作业.md 十 (V2.162): a job with charges not invoiced does not close; a job with nothing to bill
// closes once its recognition date is recorded, changes nothing while closed, reopens with a reason and closes again;
// the database keeps the histories in order and refuses a job closed or reopened without its closure, a closed job
// changed, and a close without a recognition date.
func TestJobCloseOnPostgres(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.w.drivers["SH-C"] = fulapi.CostDriver{TenantID: f.tenant, ShipmentID: "SH-C", Kind: fulapi.DriverShipmentPlanned, Revision: 3, Status: fulapi.StatusPlanned,
		PlanVersion: 2, TransportMode: "AIR", LegalEntityID: "LE", CustomerPartyID: "party-a", Packs: 1}
	if _, err := f.module.OpenFinancePolicy(ctx, api.OpenFinancePolicy{CommandID: "policy", TenantID: f.tenant, ActorID: "acct-1", LegalEntityID: "LE",
		FunctionalCurrency: "CNY", BookCode: "MAIN", OccurredAt: f.hours(0)}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.module.RecordExchangeRate(ctx, api.RecordExchangeRate{CommandID: "rate-usd", TenantID: f.tenant, ActorID: "acct-1", LegalEntityID: "LE",
		ExpectedRevision: 1, RateType: api.RateEstimate, From: "USD", Rate: 71_234, Scale: 4, FromDigits: 2, ToDigits: 2, ValidFrom: f.at.AddDate(0, 0, -1),
		ValidUntil: f.at.AddDate(0, 1, 0), Source: "CFETS central parity", OccurredAt: f.hours(0)}); err != nil {
		t.Fatal(err)
	}
	open := func(job, shipment string) {
		t.Helper()
		if _, err := f.module.OpenFreightJob(ctx, api.OpenFreightJob{CommandID: "open-" + job, TenantID: f.tenant, ActorID: "fin-1", JobID: job, ShipmentID: shipment,
			OccurredAt: f.hours(1)}); err != nil {
			t.Fatal(err)
		}
	}
	get := func(job string) api.FreightJob {
		t.Helper()
		j, err := f.module.GetFreightJob(ctx, api.GetFreightJob{TenantID: f.tenant, JobID: job})
		if err != nil {
			t.Fatal(err)
		}
		return j
	}
	open("JOB-A", "SH-A")
	open("JOB-C", "SH-C")
	if _, err := f.module.ApplyPricingBasis(ctx, api.ApplyPricingBasis{CommandID: "apply-a", TenantID: f.tenant, ActorID: "fin-1", JobID: "JOB-A", ExpectedRevision: 1,
		QuoteID: "Q-1", OrderID: "O-A", OccurredAt: f.hours(1)}); err != nil {
		t.Fatal(err)
	}
	awaiting, err := f.module.ListJobsAwaitingRecognition(ctx, api.ListJobsAwaitingRecognition{TenantID: f.tenant})
	if err != nil || len(awaiting) != 2 || awaiting[0].JobID != "JOB-A" || awaiting[1].JobID != "JOB-C" {
		t.Fatalf("awaiting a date: %+v %v", awaiting, err)
	}
	if page, err := f.module.ListJobsAwaitingRecognition(ctx, api.ListJobsAwaitingRecognition{TenantID: f.tenant, After: "JOB-A"}); err != nil || len(page) != 1 {
		t.Fatalf("after JOB-A: %+v %v", page, err)
	}
	recognize := func(job string, revision int64) error {
		_, err := f.module.RecordRevenueRecognition(ctx, api.RecordRevenueRecognition{CommandID: "rec-" + job, TenantID: f.tenant, ActorID: "worker", JobID: job,
			ExpectedRevision: revision, RecognizedOn: "2026-12-20", OccurredAt: f.hours(2)})
		return err
	}
	if err = recognize("JOB-A", get("JOB-A").Revision); err != nil {
		t.Fatal(err)
	}
	a := get("JOB-A")
	_, err = f.module.CloseFreightJob(ctx, api.CloseFreightJob{CommandID: "close-a", TenantID: f.tenant, ActorID: "fin-1", JobID: "JOB-A",
		ExpectedRevision: a.Revision, OccurredAt: f.hours(3)})
	if !errors.Is(err, api.ErrRejected) || !strings.Contains(err.Error(), "FIN_JOB_NOT_CLOSABLE") || !strings.Contains(err.Error(), "sell side not invoiced") {
		t.Fatalf("a job with charges not invoiced: %v", err)
	}

	if err = recognize("JOB-C", get("JOB-C").Revision); err != nil {
		t.Fatal(err)
	}
	c := get("JOB-C")
	if _, err = f.module.CloseFreightJob(ctx, api.CloseFreightJob{CommandID: "close-c", TenantID: f.tenant, ActorID: "fin-1", JobID: "JOB-C",
		ExpectedRevision: c.Revision, OccurredAt: f.hours(3)}); err != nil {
		t.Fatal(err)
	}
	if c = get("JOB-C"); c.State != api.JobClosed || len(c.Closures) != 1 || len(c.Recognitions) != 1 || c.Recognitions[0].On != "2026-12-20" {
		t.Fatalf("closed: %+v", c)
	}
	if _, err = f.module.ChangeRevenueRecognition(ctx, api.ChangeRevenueRecognition{CommandID: "chg-c", TenantID: f.tenant, ActorID: "fm-1", JobID: "JOB-C",
		ExpectedRevision: c.Revision, RecognizedOn: "2026-12-21", Reason: "late", OccurredAt: f.hours(4)}); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("a date changed on a closed job: %v", err)
	}
	if _, err = f.module.ReopenFreightJob(ctx, api.ReopenFreightJob{CommandID: "reopen-c", TenantID: f.tenant, ActorID: "fm-1", JobID: "JOB-C",
		ExpectedRevision: c.Revision, Reason: "a late carrier invoice", OccurredAt: f.hours(4)}); err != nil {
		t.Fatal(err)
	}
	c = get("JOB-C")
	if c.State != api.JobOpen || len(c.Closures) != 2 || c.Closures[1].Kind != "REOPEN" || c.Closures[1].Reason != "a late carrier invoice" {
		t.Fatalf("reopened: %+v", c)
	}
	if _, err = f.module.CloseFreightJob(ctx, api.CloseFreightJob{CommandID: "close-c2", TenantID: f.tenant, ActorID: "fin-1", JobID: "JOB-C",
		ExpectedRevision: c.Revision, OccurredAt: f.hours(5)}); err != nil {
		t.Fatal(err)
	}

	raw := func(name, want string, statements ...string) {
		t.Helper()
		err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
			for _, sql := range statements {
				if _, err := e.Exec(ctx, sql, f.tenant); err != nil {
					return err
				}
			}
			return nil
		})
		if code, constraint := sqlState(err); code+" "+constraint != want {
			t.Errorf("%s: %v, want %q", name, err, want)
		}
	}
	const bump = `UPDATE cargo_fin.freight_job SET revision=revision+1, updated_at=now() WHERE tenant_id=$1 AND job_id=`
	raw("a closed job changed", "23514 freight_job_closed", bump+`'JOB-C'`)
	raw("a job closed without its closure", "23514 freight_job_closure_state", `UPDATE cargo_fin.freight_job SET state='CLOSED', revision=revision+1 WHERE tenant_id=$1 AND job_id='JOB-A'`)
	raw("a closure without its job closed", "23514 freight_job_closure_state", bump+`'JOB-A'`, `INSERT INTO cargo_fin.job_closure (tenant_id,job_id,closure_no,kind,
        recorded_by,recorded_at,entered_at) VALUES ($1,'JOB-A',1,'CLOSE','sql',now(),now())`)
	raw("a reopening first", "23514 job_closure_next", bump+`'JOB-A'`, `INSERT INTO cargo_fin.job_closure (tenant_id,job_id,closure_no,kind,reason,recorded_by,
        recorded_at,entered_at) VALUES ($1,'JOB-A',1,'REOPEN','x','sql',now(),now())`)
	raw("a job with charges not invoiced closed", "23514 freight_job_closable", `UPDATE cargo_fin.freight_job SET state='CLOSED', revision=revision+1 WHERE tenant_id=$1 AND job_id='JOB-A'`,
		`INSERT INTO cargo_fin.job_closure (tenant_id,job_id,closure_no,kind,recorded_by,recorded_at,entered_at) VALUES ($1,'JOB-A',1,'CLOSE','sql',now(),now())`)
	raw("the departure's date second", "23514 job_recognition_next", `INSERT INTO cargo_fin.job_recognition (tenant_id,job_id,recognition_no,recognized_on,source,
        recorded_by,recorded_at,entered_at) VALUES ($1,'JOB-A',2,'2026-12-21','DEPARTURE','sql',now(),now())`)
	raw("a manual date without a reason", "23514 job_recognition_reason", `INSERT INTO cargo_fin.job_recognition (tenant_id,job_id,recognition_no,recognized_on,source,
        recorded_by,recorded_at,entered_at) VALUES ($1,'JOB-A',2,'2026-12-21','MANUAL','sql',now(),now())`)
	raw("a closure rewritten", "42501 ", `UPDATE cargo_fin.job_closure SET reason='x' WHERE tenant_id=$1`)
}

// 十之二 (the review of V2.162): a job whose cost is held by an invoice awaiting its variance approval does not close
// (H2), nor one whose house was in a consolidation with a pool open, as PHY's memberships tell it, or holding a share
// in an open pool (M2); the jobs that may be closed are listed (M3); the database refuses a job closed with its cost
// held or a share in an open pool, and a closed job's recognition date changed.
func TestJobCloseWaitsForHeldCostsAndPools(t *testing.T) {
	a := creditorWorld(t)
	ctx, f := a.ctx, a.fixture
	f.w.mu.Lock()
	f.w.drivers["SH-D"] = withShipment(f.w.drivers["SH-A"], "SH-D")
	f.w.memberships["SH-D"] = []string{"CONSOL-2"}
	f.w.mu.Unlock()
	a.must(f.module.OpenFreightJob(ctx, api.OpenFreightJob{CommandID: "open-d", TenantID: f.tenant, ActorID: "fin-1", JobID: "JOB-D", ShipmentID: "SH-D",
		OccurredAt: a.hours(1)}))
	a.must(f.module.RecordChargeLine(ctx, api.RecordChargeLine{CommandID: "delivery-d", TenantID: f.tenant, ActorID: "fin-1", JobID: "JOB-D", ExpectedRevision: 1,
		ChargeCode: "DELIVERY", Cost: &api.ChargeSide{PartyID: "trucker", Amount: cny(30_000)}, Reason: "delivery", OccurredAt: a.hours(1)}))
	// matched final 150.00 CNY above the accrual, beyond the threshold: the variance awaits an approval
	a.must(f.module.RecordCreditorInvoice(ctx, a.record("CI-D", "trucker", "TR-D", 3, "CNY", line("DELIVERY", 45_000))))
	a.must(f.module.MatchCreditorInvoice(ctx, a.match("CI-D", "ap-1", 3, onJob("JOB-D", 1, 1, 45_000, true))))
	a.must(f.module.RecordCreditorInvoice(ctx, a.record("CI-B", "trucker", "TR-B", 3, "CNY", line("DELIVERY", 30_000))))
	a.must(f.module.MatchCreditorInvoice(ctx, a.match("CI-B", "ap-1", 3, onJob("JOB-B", 1, 1, 30_000, true))))
	for _, job := range []string{"JOB-B", "JOB-D"} {
		a.must(f.module.RecordRevenueRecognition(ctx, api.RecordRevenueRecognition{CommandID: "rec-" + job, TenantID: f.tenant, ActorID: "worker", JobID: job,
			ExpectedRevision: a.job(job).Revision, RecognizedOn: "2026-12-20", OccurredAt: a.hours(4)}))
	}
	closing := func(job, command string) error {
		_, err := f.module.CloseFreightJob(ctx, api.CloseFreightJob{CommandID: command, TenantID: f.tenant, ActorID: "fin-1", JobID: job,
			ExpectedRevision: a.job(job).Revision, OccurredAt: a.hours(5)})
		return err
	}
	a.rejected("a cost held by its invoice", closing("JOB-D", "close-d1"), "held")
	a.rejected("a pool holding the job's share open", closing("JOB-B", "close-b1"), "pool P-1 open")
	raw := func(name, want string, statements ...string) {
		t.Helper()
		err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
			for _, sql := range statements {
				if _, err := e.Exec(ctx, sql, f.tenant); err != nil {
					return err
				}
			}
			return nil
		})
		if code, constraint := sqlState(err); code+" "+constraint != want {
			t.Errorf("%s: %v, want %q", name, err, want)
		}
	}
	closeRaw := func(job string) []string {
		return []string{`UPDATE cargo_fin.freight_job SET state='CLOSED', revision=revision+1 WHERE tenant_id=$1 AND job_id='` + job + `'`,
			`INSERT INTO cargo_fin.job_closure (tenant_id,job_id,closure_no,kind,recorded_by,recorded_at,entered_at) VALUES ($1,'` + job + `',1,'CLOSE','sql',now(),now())`}
	}
	raw("a job closed with its cost held", "23514 freight_job_closable", closeRaw("JOB-D")...)
	raw("a job closed with a share in an open pool", "23514 freight_job_closable", closeRaw("JOB-B")...)

	a.must(f.module.ApproveCostVariance(ctx, api.ApproveCostVariance{CommandID: "approve-d", TenantID: f.tenant, ActorID: "controller", InvoiceID: "CI-D",
		ExpectedRevision: a.invoice("CI-D").Revision, Reason: "waiting time agreed", OccurredAt: a.hours(5)}))
	a.must(f.module.OpenConsolCostPool(ctx, api.OpenConsolCostPool{CommandID: "pool-2", TenantID: f.tenant, ActorID: "fin-1", PoolID: "P-2",
		ConsolidationID: "CONSOL-2", OccurredAt: a.hours(5)}))
	a.rejected("the pool of a consolidation the house was in open", closing("JOB-D", "close-d2"), "P-2 (consolidation CONSOL-2) open")
	listed, err := f.module.ListClosableJobs(ctx, api.ListClosableJobs{TenantID: f.tenant, LegalEntityID: "LE"})
	if err != nil || len(listed.Jobs) != 0 || listed.Next != "" {
		t.Fatalf("nothing closable yet: %+v %v", listed, err)
	}
	f.w.mu.Lock()
	f.w.memberships["SH-D"] = nil // the house left it, as PHY now tells (a stand-in for the pool closed)
	f.w.mu.Unlock()
	listed, err = f.module.ListClosableJobs(ctx, api.ListClosableJobs{TenantID: f.tenant, LegalEntityID: "LE"})
	if err != nil || len(listed.Jobs) != 1 || listed.Jobs[0].JobID != "JOB-D" || listed.Jobs[0].Revision != a.job("JOB-D").Revision {
		t.Fatalf("JOB-D closable: %+v %v", listed, err)
	}
	if page, err := f.module.ListClosableJobs(ctx, api.ListClosableJobs{TenantID: f.tenant, LegalEntityID: "LE", Limit: 1}); err != nil || page.Next == "" {
		t.Fatalf("a page of one candidate: %+v %v", page, err)
	}
	if err = closing("JOB-D", "close-d3"); err != nil {
		t.Fatal(err)
	}
	raw("a closed job's recognition date changed", "23514 job_recognition_open", `INSERT INTO cargo_fin.job_recognition (tenant_id,job_id,recognition_no,
        recognized_on,source,reason,recorded_by,recorded_at,entered_at) VALUES ($1,'JOB-D',2,'2026-12-21','MANUAL','late','sql',now(),now())`)
}
