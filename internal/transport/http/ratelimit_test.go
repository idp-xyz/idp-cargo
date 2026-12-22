package http

import (
	"context"
	nethttp "net/http"
	"net/http/httptest"
	"testing"
	"time"

	"go.idp.xyz/idp-cargo/internal/foundation/identity"
)

// 验收标准_阶段9 三 1 (V2.168): a token bucket per tenant and actor and one per tenant; over either, 429 with Retry-After;
// the buckets refill with time; no limit, no limiter.
func TestTheRateLimits(t *testing.T) {
	now := time.Date(2026, 12, 23, 8, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	ok := nethttp.HandlerFunc(func(w nethttp.ResponseWriter, _ *nethttp.Request) { w.WriteHeader(nethttp.StatusOK) })
	h := limited(RateLimit{PerActor: Rate{PerSecond: 2, Burst: 3}, PerTenant: Rate{PerSecond: 10, Burst: 4}}, clock, ok)
	call := func(tenant, actor string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(nethttp.MethodGet, "/v1/x", nil)
		r = r.WithContext(identity.WithPrincipal(context.Background(), identity.Principal{TenantID: tenant, ActorID: actor}))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for i := range 3 {
		if got := call("T1", "alice").Code; got != nethttp.StatusOK {
			t.Fatalf("alice's request %d: %d", i+1, got)
		}
	}
	if w := call("T1", "alice"); w.Code != nethttp.StatusTooManyRequests || w.Header().Get("Retry-After") != "1" {
		t.Fatalf("alice over her burst: %d %q", w.Code, w.Header().Get("Retry-After"))
	}
	if got := call("T1", "bob").Code; got != nethttp.StatusOK {
		t.Fatalf("bob in the same tenant: %d", got)
	}
	if got := call("T1", "carol").Code; got != nethttp.StatusTooManyRequests {
		t.Fatalf("the tenant over its burst: %d", got)
	}
	if got := call("T2", "alice").Code; got != nethttp.StatusOK {
		t.Fatalf("another tenant: %d", got)
	}
	now = now.Add(time.Second)
	if got := call("T1", "alice").Code; got != nethttp.StatusOK {
		t.Fatalf("a second later: %d", got)
	}
	// L2: a minute on, the buckets refilled whole are dropped, the tenant's too
	l := &limiter{limit: RateLimit{PerActor: Rate{PerSecond: 2, Burst: 3}, PerTenant: Rate{PerSecond: 10, Burst: 4}}, now: clock,
		actor: map[string]*bucket{}, tenant: map[string]*bucket{}}
	l.allow(identity.Principal{TenantID: "T3", ActorID: "dora"})
	now = now.Add(2 * time.Minute)
	l.allow(identity.Principal{TenantID: "T4", ActorID: "erin"})
	if len(l.actor) != 1 || len(l.tenant) != 1 || l.actor["T4\x00erin"] == nil {
		t.Fatalf("after the sweep: %d actors, %d tenants", len(l.actor), len(l.tenant))
	}
	if limited(RateLimit{}, clock, ok) == nil {
		t.Fatal("no limits")
	}
	if w := httptest.NewRecorder(); true {
		limited(RateLimit{}, clock, ok).ServeHTTP(w, httptest.NewRequest(nethttp.MethodGet, "/v1/x", nil))
		if w.Code != nethttp.StatusOK {
			t.Fatalf("no limits: %d", w.Code)
		}
	}
}
