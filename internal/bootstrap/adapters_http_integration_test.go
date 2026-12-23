//go:build integration

package bootstrap

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	eventing "go.idp.xyz/idp-bento-go/eventing"
)

// 验收标准_阶段10 三 (V2.173): the walk of a house's charges settled (stage 8) with the worker sending its posting
// instructions and asking its fapiao through Cargo's HTTP contracts, to a provider that checks each signature and answers
// POSTED and ISSUED: the walk's checks hold as with the stubs, and the provider saw each instruction and fapiao.
func TestChargesSettledThroughTheHTTPProviders(t *testing.T) {
	key := []byte(strings.Repeat("p", 32))
	var mu sync.Mutex
	got := map[string]int{}
	provider := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if ProviderSignature(key, r.Header.Get("X-Cargo-Timestamp"), r.Method, r.URL.EscapedPath(), r.Header.Get("X-Cargo-Tenant"), body) != r.Header.Get("X-Cargo-Signature") {
			http.Error(w, "unsigned", http.StatusUnauthorized)
			return
		}
		var in struct {
			Instruction struct {
				InstructionID string `json:"instruction_id"`
			} `json:"instruction"`
			Fapiao struct {
				FapiaoID string `json:"fapiao_id"`
			} `json:"fapiao"`
		}
		_ = json.Unmarshal(body, &in)
		mu.Lock()
		got[r.Method+" "+r.URL.Path]++
		mu.Unlock()
		switch {
		case r.URL.Path == "/postings":
			fmt.Fprintf(w, `{"status":"POSTED","reference":"ERP-%s"}`, in.Instruction.InstructionID)
		case r.URL.Path == "/fapiao":
			sum := sha256.Sum256([]byte(in.Fapiao.FapiaoID))
			n := new(big.Int).SetBytes(sum[:8]).String()
			fmt.Fprintf(w, `{"status":"ISSUED","number":"%020s","date":"%s","evidence_ref":"vendor:%s"}`, n[:min(20, len(n))], time.Now().In(time.FixedZone("CST", 8*3600)).Format(time.DateOnly), in.Fapiao.FapiaoID)
		default:
			http.NotFound(w, r)
		}
	}))
	defer provider.Close()
	p := openPlatform(t)
	cfg := APIConfig{TokenKey: []byte("api-test-key-of-thirty-two-bytes!!"), TokenIssuer: "idp-cargo-test", TokenAudience: "idp-cargo-api",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), MarginFloorBP: 2000}
	h, err := p.API(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	tenant := uniqueTenant("stage10-http-")
	worker, err := p.CaseWorker(logger, tenant)
	if err != nil {
		t.Fatal(err)
	}
	hp := HTTPProvider{URL: provider.URL, Key: key, Client: provider.Client()}
	worker.WithERP(HTTPERP{hp}).WithEInvoice(HTTPEInvoice{hp})
	relay, err := p.Relay(RelayConfig{Publishers: []eventing.Publisher{worker}, Batch: 500, LeaseFor: 30 * time.Minute, PublishTimeout: 2 * time.Second,
		MaxAttempts: 50, MaxFailures: 10, RetryBase: time.Second, RetryMax: time.Minute, IdleWait: time.Second, Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	settle := func() {
		ctx := context.Background()
		drain := func() {
			for {
				if n, err := relay.RunOnce(ctx); err != nil || n == 0 {
					return
				}
			}
		}
		drain()
		worker.retrySubscriptions(ctx, tenant)
		worker.recognizeRevenue(ctx, tenant)
		worker.sendPostings(ctx, tenant)
		if err := worker.Sweep(ctx); err != nil {
			t.Logf("the worker's schedule: %v", err)
		}
		drain()
	}
	var walk Stage4Walk
	for _, s := range Stage8 {
		if s.Name == "charges-settled" {
			walk = s
		}
	}
	var out strings.Builder
	err = walk.RunSettled(srv.URL, tenant, cfg, &out, settle)
	t.Log("\n" + out.String())
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if got["POST /postings"] == 0 || got["POST /fapiao"] == 0 {
		t.Fatalf("the provider saw: %v", got)
	}
}
