package http

import (
	"math"
	nethttp "net/http"
	"strconv"
	"sync"
	"time"

	"go.idp.xyz/idp-cargo/internal/foundation/httpapi"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
)

// Rate limits (V2.168; 验收标准_阶段9_试点前.md 三 1): a token bucket per tenant and actor and one per tenant, refilled at
// PerSecond up to Burst; a request over either answers 429 with Retry-After. The health checks and the documents are
// outside /v1 and not limited.

// Rate is a bucket's refill per second and its size; zero, no limit.
type Rate struct {
	PerSecond float64
	Burst     int
}

// RateLimit is the limits of a server: per tenant and actor, and per tenant.
type RateLimit struct {
	PerActor  Rate
	PerTenant Rate
}

type bucket struct {
	tokens float64
	at     time.Time
}

type limiter struct {
	limit  RateLimit
	now    func() time.Time
	mu     sync.Mutex
	actor  map[string]*bucket
	tenant map[string]*bucket
	swept  time.Time
}

// sweep drops, once a minute at most, the buckets refilled whole: their keys come back full (the review's L2).
func (l *limiter) sweep(now time.Time) {
	if now.Sub(l.swept) < time.Minute {
		return
	}
	l.swept = now
	for _, s := range []struct {
		buckets map[string]*bucket
		rate    Rate
	}{{l.actor, l.limit.PerActor}, {l.tenant, l.limit.PerTenant}} {
		if s.rate.PerSecond <= 0 {
			continue
		}
		full := time.Duration(float64(s.rate.Burst) / s.rate.PerSecond * float64(time.Second))
		for k, b := range s.buckets {
			if now.Sub(b.at) >= full {
				delete(s.buckets, k)
			}
		}
	}
}

// take takes a token of a key's bucket, answering how long until one is there when none is.
func take(buckets map[string]*bucket, key string, r Rate, now time.Time) time.Duration {
	if r.PerSecond <= 0 || r.Burst <= 0 {
		return 0
	}
	b, ok := buckets[key]
	if !ok {
		b = &bucket{tokens: float64(r.Burst), at: now}
		buckets[key] = b
	}
	b.tokens = math.Min(float64(r.Burst), b.tokens+now.Sub(b.at).Seconds()*r.PerSecond)
	b.at = now
	if b.tokens >= 1 {
		b.tokens--
		return 0
	}
	return time.Duration((1 - b.tokens) / r.PerSecond * float64(time.Second))
}

// allow answers 0 when the principal may go on, else how long to wait; full buckets idle a while are dropped.
func (l *limiter) allow(p identity.Principal) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.sweep(now)
	key := p.TenantID + "\x00" + p.ActorID
	if wait := take(l.actor, key, l.limit.PerActor, now); wait > 0 {
		return wait // the tenant's bucket untouched
	}
	if wait := take(l.tenant, p.TenantID, l.limit.PerTenant, now); wait > 0 {
		if b := l.actor[key]; b != nil { // the actor's token given back: the request does not go through
			b.tokens++
		}
		return wait
	}
	return 0
}

// limited answers 429 to a verified principal over its limits.
func limited(limit RateLimit, now func() time.Time, next nethttp.Handler) nethttp.Handler {
	if (limit.PerActor.PerSecond <= 0 || limit.PerActor.Burst <= 0) && (limit.PerTenant.PerSecond <= 0 || limit.PerTenant.Burst <= 0) {
		return next
	}
	if now == nil {
		now = time.Now
	}
	l := &limiter{limit: limit, now: now, actor: map[string]*bucket{}, tenant: map[string]*bucket{}}
	return nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
		p, ok := identity.PrincipalFrom(r.Context())
		if !ok {
			next.ServeHTTP(w, r)
			return
		}
		if wait := l.allow(p); wait > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
			httpapi.WriteProblem(w, r, nethttp.StatusTooManyRequests, "RATE_LIMITED", "too many requests: try again after Retry-After seconds")
			return
		}
		next.ServeHTTP(w, r)
	})
}
