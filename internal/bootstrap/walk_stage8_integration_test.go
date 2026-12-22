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
)

// 验收标准_阶段8_费用余下与后台作业.md 十四 (V2.166): the walks of stage 8 through the API alone, each in a tenant of its own;
// where a step waits for the worker, the test has a worker serving that tenant handle the events committed so far (the
// relay, through the subscriptions) and run its schedule, as the trial's worker does for the stage8-* tenants.
func TestStage8WalksRunThroughTheAPIAlone(t *testing.T) {
	p := openPlatform(t)
	cfg := APIConfig{TokenKey: []byte("api-test-key-of-thirty-two-bytes!!"), TokenIssuer: "idp-cargo-test", TokenAudience: "idp-cargo-api",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), MarginFloorBP: 2000}
	h, err := p.API(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	for _, s := range Stage8 {
		t.Run(s.Name, func(t *testing.T) {
			tenant := uniqueTenant("stage8-" + s.Name + "-")
			worker, err := p.CaseWorker(logger, tenant)
			if err != nil {
				t.Fatal(err)
			}
			worker.WithERP(StubERP{}).WithEInvoice(StubEInvoice{}) // the trial's stubs (十三之二 3)
			relay, err := p.Relay(RelayConfig{Publishers: []eventing.Publisher{worker}, Batch: 500, LeaseFor: 30 * time.Minute, PublishTimeout: 2 * time.Second,
				MaxAttempts: 50, MaxFailures: 10, RetryBase: time.Second, RetryMax: time.Minute, IdleWait: time.Second, Logger: logger})
			if err != nil {
				t.Fatal(err)
			}
			settle := func() {
				ctx := context.Background()
				// every event committed so far, the other tests' too (the worker passes over their tenants)
				drain := func() {
					for {
						if n, err := relay.RunOnce(ctx); err != nil || n == 0 {
							if err != nil {
								t.Logf("the relay: %v", err)
							}
							return
						}
					}
				}
				drain()
				// the tenant's schedule, as Sweep runs it for a tenant with cases to check, then the watched subjects
				worker.retrySubscriptions(ctx, tenant)
				worker.recognizeRevenue(ctx, tenant)
				worker.sendPostings(ctx, tenant)
				if err := worker.Sweep(ctx); err != nil {
					t.Logf("the worker's schedule: %v", err)
				}
				drain()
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
