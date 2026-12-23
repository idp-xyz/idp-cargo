//go:build integration

package bootstrap

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	eventing "go.idp.xyz/idp-bento-go/eventing"
	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"

	"go.idp.xyz/idp-cargo/internal/foundation/evidence"
)

// 验收标准_阶段10_收尾余项.md 四 3 (V2.174): the walks of stage 10 through the API, with the evidence store the inbound
// messages are kept in, each walk in a tenant of its own.
func TestStage10Walks(t *testing.T) {
	p := openPlatform(t)
	cfg := APIConfig{TokenKey: []byte("api-test-key-of-thirty-two-bytes!!"), TokenIssuer: "idp-cargo-test", TokenAudience: "idp-cargo-api",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), MarginFloorBP: 2000, Evidence: evidence.Dir{Root: t.TempDir()}}
	h, err := p.API(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, s := range Stage10 {
		t.Run(s.Name, func(t *testing.T) {
			tenant := uniqueTenant("stage10-" + s.Name + "-")
			worker, err := p.CaseWorker(logger, tenant) // V2.176: the automatic credit hold is the worker's
			if err != nil {
				t.Fatal(err)
			}
			worker.WithCreditCheckEvery(0) // the credit checked at every settle (the recheck's R2)
			relay, err := p.Relay(RelayConfig{Publishers: []eventing.Publisher{worker}, Batch: 500, LeaseFor: 30 * time.Minute, PublishTimeout: 2 * time.Second,
				MaxAttempts: 50, MaxFailures: 10, RetryBase: time.Second, RetryMax: time.Minute, IdleWait: time.Second, Logger: logger})
			if err != nil {
				t.Fatal(err)
			}
			settle := func() {
				ctx := context.Background()
				for {
					if n, err := relay.RunOnce(ctx); err != nil || n == 0 {
						break
					}
				}
				if err := worker.Sweep(ctx); err != nil {
					t.Logf("the worker's schedule: %v", err)
				}
			}
			var out strings.Builder
			err = s.RunSettled(srv.URL, tenant, cfg, &out, settle)
			t.Log("\n" + out.String())
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

// 验收标准_阶段10 四之三 2 (V2.176): a consolidation no event of which the worker saw (a database upgraded from before
// V2.146) is listed in the scheduled checks by the enrollment, once; a second run enrolls nothing.
func TestTheConsolidationsInTransitAreEnrolled(t *testing.T) {
	p := openPlatform(t)
	cfg := APIConfig{TokenKey: []byte("api-test-key-of-thirty-two-bytes!!"), TokenIssuer: "idp-cargo-test", TokenAudience: "idp-cargo-api",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), MarginFloorBP: 2000, Evidence: evidence.Dir{Root: t.TempDir()}}
	h, err := p.API(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	tenant := uniqueTenant("stage10-enroll-")
	var out strings.Builder
	walk := Stage4Walk{"enroll", func(w *Walk) {
		w.stage5Org()
		for i, id := range []string{"C-E1", "C-E2"} {
			w.post(w.as("otto", "ops"), "/v1/consolidations", "", M{"consolidation_id": id, "mode": "AIR", "kind": "AIR_CONSOL", "operating_legal_entity_id": "LE",
				"origin": iataAt("PVG"), "destination": iataAt("JFK"), "planned_departure": w.departs().Add(time.Duration(i) * time.Hour).Format(time.RFC3339),
				"house_cut_off": w.departs().Add(-12 * time.Hour).Format(time.RFC3339), "occurred_at": w.hours(8)})
		}
	}}
	if err = walk.Run(srv.URL, tenant, cfg, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	worker, err := p.CaseWorker(slog.New(slog.NewTextHandler(io.Discard, nil)), tenant)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if n, err := worker.EnrollInTransit(ctx, tenant); err != nil || n != 2 {
		t.Fatalf("the enrollment: %d %v", n, err)
	}
	watched, err := worker.evt.ListWatchedSubjects(ctx, evtapi.ListWatchedSubjects{TenantID: tenant})
	got := map[string]bool{}
	for _, s := range watched {
		got[s.Kind+"/"+s.ID] = true
	}
	if err != nil || !got[evtapi.SubjectConsolidation+"/C-E1"] || !got[evtapi.SubjectConsolidation+"/C-E2"] {
		t.Fatalf("the watched subjects: %+v %v", watched, err)
	}
	if n, err := worker.EnrollInTransit(ctx, tenant); err != nil || n != 0 {
		t.Fatalf("enrolled again: %d %v", n, err)
	}
}

// V2.177's review, L3 (验收标准_阶段10 七): fin.F11's days reach the worker through FIN's own settings, now and as of an
// earlier time (the release's measure, M1): the company tightens to 15 days over HTTP; the worker reads 15 for the legal
// entity now, 30 before the change, and the over-limit rule still on.
func TestTheWorkerReadsTheCreditSettingsFromFin(t *testing.T) {
	p := openPlatform(t)
	cfg := APIConfig{TokenKey: []byte("api-test-key-of-thirty-two-bytes!!"), TokenIssuer: "idp-cargo-test", TokenAudience: "idp-cargo-api",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), MarginFloorBP: 2000, Evidence: evidence.Dir{Root: t.TempDir()}}
	h, err := p.API(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	tenant := uniqueTenant("stage10-credit-settings-")
	var out strings.Builder
	var before time.Time
	walk := Stage4Walk{"credit-settings", func(w *Walk) {
		w.stage5Org()
		w.post(w.as("finn", "finance"), "/v1/fin/legal-entities/LE/policy", "", M{"functional_currency": "CNY", "book_code": "MAIN", "occurred_at": w.hours(10)})
		before = time.Now().UTC()
		r := w.post(w.as("cora", "consultant"), "/v1/fin/settings-changes", "", M{"change_id": "CREDIT-15", "reason": "the company's credit policy",
			"entries": []M{{"scope_kind": "TENANT", "key": "fin.F11", "value": "AFTER_15_DAYS"}}})
		w.check("十 七：收紧的设置提议人自己生效", number(r, "version") > 0, "%v", r)
	}}
	if err = walk.Run(srv.URL, tenant, cfg, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	worker, err := p.CaseWorker(slog.New(slog.NewTextHandler(io.Discard, nil)), tenant)
	if err != nil {
		t.Fatal(err)
	}
	actor := worker.as(context.Background(), tenant)
	policy, err := worker.creditPolicyOf(actor, tenant, "LE")
	if err != nil || policy.overdueDays != 15 || !policy.overLimit || policy.overdueSet != "AFTER_15_DAYS" {
		t.Fatalf("the policy now: %+v, %v", policy, err)
	}
	if days, err := worker.overdueDaysAt(actor, tenant, "LE", before.Add(-time.Second)); err != nil || days != 30 {
		t.Fatalf("the days before the change: %d, %v", days, err)
	}
}
