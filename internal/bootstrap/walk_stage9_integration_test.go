//go:build integration

package bootstrap

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	eventing "go.idp.xyz/idp-bento-go/eventing"
	"go.idp.xyz/idp-cargo/internal/foundation/evidence"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
	transport "go.idp.xyz/idp-cargo/internal/transport/http"
)

// 验收标准_阶段9_试点前.md 六 4 (V2.171): the walks of stage 9 through the API as the pilot runs it: the identity platform's
// tokens alone (no development tokens), the rate limits on, the evidence store configured. Each walk has a tenant of its
// own and a worker serving it. The rate limits are checked apart, with a burst one person sends.
func TestStage9WalksRunAsThePilotRuns(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	b64 := base64.RawURLEncoding
	jwks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{"kty": "RSA", "kid": "k1", "use": "sig",
			"n": b64.EncodeToString(key.N.Bytes()), "e": b64.EncodeToString(big.NewInt(int64(key.E)).Bytes())}}})
	}))
	t.Cleanup(jwks.Close)
	policy := DefaultRolePolicy()
	sign := func(tenant, person string, roles []string) (string, error) {
		h, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "k1", "typ": "at+jwt"})
		c, _ := json.Marshal(map[string]any{"iss": "https://idp.example/realms/cargo", "aud": "idp-cargo-api", "sub": person, "tenant_id": tenant,
			"roles": roles, "iat": time.Now().Unix(), "exp": time.Now().Add(2 * time.Hour).Unix()})
		input := b64.EncodeToString(h) + "." + b64.EncodeToString(c)
		digest := sha256.Sum256([]byte(input))
		sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
		return input + "." + b64.EncodeToString(sig), err
	}
	p := openPlatform(t)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	cfg := APIConfig{Platform: identity.JWKSVerifier{Issuer: "https://idp.example/realms/cargo", Audience: "idp-cargo-api",
		Keys: &identity.HTTPJWKS{URL: jwks.URL}, Permissions: policy.Permissions}, Logger: logger, MarginFloorBP: 2000,
		Evidence: evidence.Dir{Root: t.TempDir()}, RateLimit: transport.RateLimit{PerActor: transport.Rate{PerSecond: 200, Burst: 400}}}
	h, err := p.API(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	for _, s := range Stage9 {
		t.Run(s.Name, func(t *testing.T) {
			tenant := uniqueTenant("stage9-" + s.Name + "-")
			worker, err := p.CaseWorker(logger, tenant)
			if err != nil {
				t.Fatal(err)
			}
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
				if err := worker.Sweep(ctx); err != nil {
					t.Logf("the worker's schedule: %v", err)
				}
				drain()
			}
			var out strings.Builder
			w := &Walk{Base: srv.URL, Tenant: tenant, At: time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Second), Out: &out, Keys: "walk-",
				Settle: settle, Mint: func(person string, roles []string) (string, error) { return sign(tenant, person, roles) }}
			err = s.RunAs(w)
			t.Log("\n" + out.String())
			if err != nil {
				t.Fatal(err)
			}
		})
	}

	// 三 1: one person's burst over the limit answers 429 with Retry-After; a development token is refused (二 4)
	limited := APIConfig{Platform: cfg.Platform, Logger: logger, MarginFloorBP: 2000, RateLimit: transport.RateLimit{PerActor: transport.Rate{PerSecond: 1, Burst: 3}}}
	lh, err := p.API(limited)
	if err != nil {
		t.Fatal(err)
	}
	lsrv := httptest.NewServer(lh)
	t.Cleanup(lsrv.Close)
	tenant := uniqueTenant("stage9-limits-")
	tok, err := sign(tenant, "otto", []string{"ops"})
	if err != nil {
		t.Fatal(err)
	}
	var codes []int
	var retry string
	for range 5 {
		req, _ := http.NewRequest(http.MethodGet, lsrv.URL+"/v1/to-dos", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		codes = append(codes, res.StatusCode)
		if res.StatusCode == http.StatusTooManyRequests {
			retry = res.Header.Get("Retry-After")
		}
	}
	if codes[0] != http.StatusOK || codes[4] != http.StatusTooManyRequests || retry == "" {
		t.Fatalf("a burst of five over a burst of three: %v, Retry-After %q", codes, retry)
	}
	dev, err := identity.SignHS256([]byte(strings.Repeat("k", 32)), identity.Claims{Issuer: "idp-cargo-dev", Audience: "idp-cargo-api", Subject: "otto",
		TenantID: tenant, Permissions: []string{"*"}, IssuedAt: time.Now().Unix(), ExpiresAt: time.Now().Add(time.Hour).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	req, _ := http.NewRequest(http.MethodGet, lsrv.URL+"/v1/to-dos", nil)
	req.Header.Set("Authorization", "Bearer "+dev)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("a development token where only the platform's are taken: %d", res.StatusCode)
	}
}
