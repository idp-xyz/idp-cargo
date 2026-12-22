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
