package bootstrap

import (
	"strings"
	"testing"

	transport "go.idp.xyz/idp-cargo/internal/transport/http"
)

// 验收标准_阶段9 三 1 (V2.168): the API's limits from the environment: defaults when unset, "0" for none, a malformed
// value refused.
func TestTheRateLimitsFromTheEnvironment(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	got, err := RateLimitFromEnv(env(nil))
	if err != nil || got.PerActor != (transport.Rate{PerSecond: 20, Burst: 40}) || got.PerTenant != (transport.Rate{PerSecond: 200, Burst: 400}) {
		t.Fatalf("the defaults: %+v %v", got, err)
	}
	if got, err = RateLimitFromEnv(env(map[string]string{"IDP_CARGO_RATE_PER_ACTOR": "0", "IDP_CARGO_RATE_PER_TENANT": "50, 80"})); err != nil ||
		got.PerActor != (transport.Rate{}) || got.PerTenant != (transport.Rate{PerSecond: 50, Burst: 80}) {
		t.Fatalf("set: %+v %v", got, err)
	}
	for _, bad := range []string{"20", "x,1", "20,0", "-1,5", "NaN,40", "Inf,40", "1e-12,40", "20,2000000"} { // L1
		if _, err = RateLimitFromEnv(env(map[string]string{"IDP_CARGO_RATE_PER_ACTOR": bad})); err == nil || !strings.Contains(err.Error(), "IDP_CARGO_RATE_PER_ACTOR") {
			t.Errorf("%q: %v", bad, err)
		}
	}
}
