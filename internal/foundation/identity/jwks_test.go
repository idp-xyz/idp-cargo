package identity

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func jwk(kid string, key crypto.PublicKey) map[string]string {
	enc := func(n *big.Int) string { return b64.EncodeToString(n.Bytes()) }
	switch k := key.(type) {
	case *rsa.PublicKey:
		return map[string]string{"kty": "RSA", "kid": kid, "use": "sig", "n": enc(k.N), "e": enc(big.NewInt(int64(k.E)))}
	case *ecdsa.PublicKey:
		pad := func(n *big.Int) string { b := make([]byte, 32); n.FillBytes(b); return b64.EncodeToString(b) }
		return map[string]string{"kty": "EC", "kid": kid, "crv": "P-256", "x": pad(k.X), "y": pad(k.Y)}
	}
	return nil
}

// signJWT signs claims with the key as alg under kid.
func signJWT(t *testing.T, alg, kid string, key crypto.Signer, claims map[string]any) string {
	t.Helper()
	h, _ := json.Marshal(map[string]string{"alg": alg, "kid": kid, "typ": "JWT"})
	c, _ := json.Marshal(claims)
	input := b64.EncodeToString(h) + "." + b64.EncodeToString(c)
	digest := sha256.Sum256([]byte(input))
	var sig []byte
	switch k := key.(type) {
	case *rsa.PrivateKey:
		var err error
		if sig, err = rsa.SignPKCS1v15(rand.Reader, k, crypto.SHA256, digest[:]); err != nil {
			t.Fatal(err)
		}
	case *ecdsa.PrivateKey:
		r, s, err := ecdsa.Sign(rand.Reader, k, digest[:])
		if err != nil {
			t.Fatal(err)
		}
		sig = make([]byte, 64)
		r.FillBytes(sig[:32])
		s.FillBytes(sig[32:])
	}
	return input + "." + b64.EncodeToString(sig)
}

// 验收标准_阶段9 二 (V2.167): the identity platform's RS256 and ES256 tokens verified by the keys its JWK set publishes,
// a rotated key found by a refresh (at most once a minute); issuer, audience, times and lifetime checked; the tenant
// and the roles from the claims the deployment names, the roles turned into permissions by the role policy alone;
// development tokens only beside it when asked.
func TestTheIdentityPlatformsTokens(t *testing.T) {
	rsaKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	ecKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	rotated, _ := rsa.GenerateKey(rand.Reader, 2048)
	published := []map[string]string{jwk("rsa-1", &rsaKey.PublicKey), jwk("ec-1", &ecKey.PublicKey)}
	var fetches atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fetches.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": published})
	}))
	defer srv.Close()
	now := time.Date(2026, 12, 23, 8, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	keys := &HTTPJWKS{URL: srv.URL, Now: clock}
	var unknownSeen []string
	v := JWKSVerifier{Issuer: "https://idp.example/realms/cargo", Audience: "idp-cargo-api", Keys: keys, TenantClaim: "org", RolesClaim: "groups", Now: clock,
		Permissions: func(roles []string) ([]string, []string) {
			var perms, unknown []string
			for _, r := range roles {
				switch r {
				case "ops":
					perms = append(perms, "com:*", "ful:*")
				case "finance":
					perms = append(perms, "fin:*")
				default:
					unknown = append(unknown, r)
				}
			}
			return perms, unknown
		},
		Unknown: func(_ string, roles []string) { unknownSeen = append(unknownSeen, roles...) }}
	claims := func(changes map[string]any) map[string]any {
		c := map[string]any{"iss": "https://idp.example/realms/cargo", "aud": []string{"account", "idp-cargo-api"}, "sub": "u-123", "org": "tenant-a",
			"groups": []string{"ops", "auditor"}, "permissions": []string{"*"}, "iat": now.Add(-time.Minute).Unix(), "exp": now.Add(time.Hour).Unix()}
		for k, x := range changes {
			if x == nil {
				delete(c, k)
			} else {
				c[k] = x
			}
		}
		return c
	}
	p, err := v.Verify(context.Background(), signJWT(t, "RS256", "rsa-1", rsaKey, claims(nil)))
	if err != nil || p.TenantID != "tenant-a" || p.ActorID != "u-123" || !slices.Equal(p.Permissions, []string{"com:*", "ful:*"}) ||
		!slices.Equal(unknownSeen, []string{"auditor"}) {
		t.Fatalf("an RS256 token: %+v %v (unknown %v)", p, err, unknownSeen)
	}
	// V2.178: the role names and the person's name, for the UI only (the permissions are the policy's)
	if p, err = v.Verify(context.Background(), signJWT(t, "RS256", "rsa-1", rsaKey, claims(map[string]any{"name": "  王\u0007小\u202e\u200b二\u0085  "}))); err != nil ||
		p.Name != "王小二" || len(p.Roles) == 0 {
		t.Fatalf("the name and roles: %+v %v", p, err)
	}
	if p, err = v.Verify(context.Background(), signJWT(t, "ES256", "ec-1", ecKey, claims(map[string]any{"groups": []string{"finance"}, "aud": "idp-cargo-api"}))); err != nil ||
		!slices.Equal(p.Permissions, []string{"fin:*"}) {
		t.Fatalf("an ES256 token: %+v %v", p, err)
	}
	for name, token := range map[string]string{
		"another issuer":        signJWT(t, "RS256", "rsa-1", rsaKey, claims(map[string]any{"iss": "https://evil.example"})),
		"another audience":      signJWT(t, "RS256", "rsa-1", rsaKey, claims(map[string]any{"aud": "other-api"})),
		"expired":               signJWT(t, "RS256", "rsa-1", rsaKey, claims(map[string]any{"exp": now.Add(-2 * time.Minute).Unix()})),
		"living a day":          signJWT(t, "RS256", "rsa-1", rsaKey, claims(map[string]any{"exp": now.Add(24 * time.Hour).Unix()})),
		"no tenant":             signJWT(t, "RS256", "rsa-1", rsaKey, claims(map[string]any{"org": nil})),
		"signed by another key": signJWT(t, "RS256", "rsa-1", rotated, claims(nil)),
		"ES256 under an RSA id": signJWT(t, "ES256", "rsa-1", ecKey, claims(nil)),
		"none":                  b64.EncodeToString([]byte(`{"alg":"none","kid":"rsa-1"}`)) + "." + b64.EncodeToString([]byte(`{}`)) + ".",
	} {
		if _, err := v.Verify(context.Background(), token); !errors.Is(err, ErrInvalidToken) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// a rotated key: published since, found by a refresh; an unknown id refreshes at most once a minute
	published = append(published, jwk("rsa-2", &rotated.PublicKey))
	now = now.Add(2 * time.Minute) // the rotation, later than the last read
	before := fetches.Load()
	if _, err = v.Verify(context.Background(), signJWT(t, "RS256", "rsa-2", rotated, claims(nil))); err != nil || fetches.Load() != before+1 {
		t.Fatalf("a rotated key: %v (fetches %d -> %d)", err, before, fetches.Load())
	}
	for range 3 {
		_, _ = v.Verify(context.Background(), signJWT(t, "RS256", "rsa-9", rotated, claims(nil)))
	}
	if fetches.Load() != before+1 {
		t.Fatalf("unknown key ids refreshed the set %d times", fetches.Load()-before-1)
	}

	dev := HS256Verifier{Key: []byte(strings.Repeat("k", 32)), Issuer: "dev", Audience: "idp-cargo-api", Now: clock}
	devToken, err := SignHS256(dev.Key, Claims{Issuer: "dev", Audience: "idp-cargo-api", Subject: "dev-1", TenantID: "tenant-a",
		Permissions: []string{"com:*"}, IssuedAt: now.Unix(), ExpiresAt: now.Add(time.Hour).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	platformOnly := EitherVerifier{Platform: v}
	if _, err = platformOnly.Verify(context.Background(), devToken); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("a development token without -dev-tokens: %v", err)
	}
	both := EitherVerifier{Platform: v, Dev: dev}
	if p, err = both.Verify(context.Background(), devToken); err != nil || p.ActorID != "dev-1" {
		t.Fatalf("a development token with -dev-tokens: %+v %v", p, err)
	}
	if _, err = both.Verify(context.Background(), signJWT(t, "RS256", "rsa-1", rsaKey, claims(nil))); err != nil {
		t.Fatalf("the platform's token beside development tokens: %v", err)
	}
	if _, err = ParseJWKS([]byte(`{"keys":[{"kty":"RSA","kid":"small","n":"AQAB","e":"AQAB"}]}`)); err == nil {
		t.Fatal("a JWK set with no usable key")
	}
}

// 验收标准_阶段9 二之二 (V2.167's review): the JWK set's reads. A failing set is read once a minute however many unknown
// key ids come; a known key's token never waits for a read in flight; a read on age drops a key withdrawn; a redirect
// off https is refused; times out of range, at+jwt and key ids named twice.
func TestTheJWKSetsReads(t *testing.T) {
	k1, _ := rsa.GenerateKey(rand.Reader, 2048)
	k2, _ := rsa.GenerateKey(rand.Reader, 2048)
	var (
		mu        sync.Mutex
		published = []map[string]string{jwk("k1", &k1.PublicKey), jwk("k2", &k2.PublicKey)}
		status    = http.StatusOK
		gate      chan struct{}
		fetches   atomic.Int32
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fetches.Add(1)
		mu.Lock()
		g, code, keys := gate, status, published
		mu.Unlock()
		if g != nil {
			<-g
		}
		if code != http.StatusOK {
			w.WriteHeader(code)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": keys})
	}))
	defer srv.Close()
	keys := &HTTPJWKS{URL: srv.URL, MaxAge: 20 * time.Millisecond, RetryAfter: 20 * time.Millisecond}
	v := JWKSVerifier{Issuer: "iss", Audience: "aud", Keys: keys, Permissions: func([]string) ([]string, []string) { return []string{"com:Read"}, nil }}
	claims := func(changes map[string]any) map[string]any {
		now := time.Now()
		c := map[string]any{"iss": "iss", "aud": "aud", "sub": "u-1", "tenant_id": "t1", "iat": now.Add(-time.Minute).Unix(), "exp": now.Add(time.Hour).Unix()}
		for k, x := range changes {
			c[k] = x
		}
		return c
	}
	ctx := context.Background()
	token := func(kid string, key *rsa.PrivateKey, changes map[string]any) string {
		return signJWT(t, "RS256", kid, key, claims(changes))
	}

	// a failing set: twenty unknown ids, one read
	mu.Lock()
	status = http.StatusInternalServerError
	mu.Unlock()
	for range 20 {
		if _, err := v.Verify(ctx, token("k1", k1, nil)); !errors.Is(err, ErrNotReady) || errors.Is(err, ErrInvalidToken) { // V2.197: not the token's fault
			t.Fatalf("no set read: %v", err)
		}
	}
	if err := v.Ready(); !errors.Is(err, ErrNotReady) {
		t.Fatalf("ready without the platform's keys: %v", err)
	}
	if n := fetches.Load(); n != 1 {
		t.Fatalf("a failing set read %d times", n)
	}

	// the background reads: the set comes, then k1 withdrawn is dropped on age
	mu.Lock()
	status = http.StatusOK
	mu.Unlock()
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	go keys.Run(runCtx)
	eventually := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal(what)
			}
		}
	}
	eventually("the set read in the background", func() bool { return keys.Current()["k1"] != nil })
	if err := v.Ready(); err != nil {
		t.Fatalf("not ready with the platform's keys: %v", err)
	}
	if _, err := v.Verify(ctx, token("k1", k1, nil)); err != nil {
		t.Fatalf("k1: %v", err)
	}
	mu.Lock()
	published = []map[string]string{jwk("k2", &k2.PublicKey)}
	mu.Unlock()
	eventually("k1 withdrawn still trusted", func() bool { return keys.Current()["k1"] == nil })
	stop()

	// a slow read in flight: a known key's token does not wait
	slow := &HTTPJWKS{URL: srv.URL}
	sv := v
	sv.Keys = slow
	if _, err := sv.Verify(ctx, token("k2", k2, nil)); err != nil {
		t.Fatalf("the first read: %v", err)
	}
	mu.Lock()
	gate = make(chan struct{})
	mu.Unlock()
	slow.MinRefresh = time.Nanosecond
	waiting := make(chan struct{})
	go func() {
		defer close(waiting)
		_, _ = sv.Verify(ctx, token("k9", k2, nil))
	}()
	eventually("the unknown id's read", func() bool { slow.mu.Lock(); defer slow.mu.Unlock(); return slow.inflight != nil })
	began := time.Now()
	if _, err := sv.Verify(ctx, token("k2", k2, nil)); err != nil || time.Since(began) > time.Second {
		t.Fatalf("a known key during a slow read: %v after %s", err, time.Since(began))
	}
	if _, err := sv.Verify(ctx, token("k8", k2, nil)); err == nil || time.Since(began) > time.Second {
		t.Fatalf("another unknown id during the read: %v after %s", err, time.Since(began))
	}
	mu.Lock()
	close(gate)
	gate = nil
	mu.Unlock()
	<-waiting

	// a redirect off https
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{jwk("k1", &k1.PublicKey)}})
	}))
	defer plain.Close()
	tls := httptest.NewTLSServer(http.RedirectHandler(plain.URL, http.StatusFound))
	defer tls.Close()
	redirected := &HTTPJWKS{URL: tls.URL, Client: tls.Client()}
	if keys := redirected.Unknown(ctx, "k1"); keys != nil {
		t.Fatalf("a set read through a redirect off https: %v", keys)
	}

	// the token's own fields
	for name, c := range map[string]struct {
		changes map[string]any
		typ     string
		ok      bool
	}{
		"iat out of range": {map[string]any{"iat": -9.3e18, "exp": time.Now().Add(87600 * time.Hour).Unix()}, "", false},
		"exp before iat":   {map[string]any{"iat": time.Now().Unix(), "exp": time.Now().Add(-time.Second).Unix()}, "", false},
		"nbf not a number": {map[string]any{"nbf": "soon"}, "", false},
		"nbf null":         {map[string]any{"nbf": nil}, "", false},
		"an access token":  {nil, "at+jwt", true},
		"another JWT type": {nil, "dpop+jwt", false},
		"application type": {nil, "application/at+jwt", true},
	} {
		raw := token("k2", k2, c.changes)
		if c.typ != "" {
			raw = signTyped(t, k2, "k2", c.typ, claims(c.changes))
		}
		if _, err := sv.Verify(ctx, raw); (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := ParseJWKS([]byte(`{"keys":[` + mustJSON(jwk("k1", &k1.PublicKey)) + `,` + mustJSON(jwk("k1", &k2.PublicKey)) + `]}`)); err == nil {
		t.Fatal("a key id named twice")
	}
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// signTyped signs an RS256 token with a typ in its header.
func signTyped(t *testing.T, key *rsa.PrivateKey, kid, typ string, claims map[string]any) string {
	t.Helper()
	header, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": kid, "typ": typ})
	body, _ := json.Marshal(claims)
	signing := b64.EncodeToString(header) + "." + b64.EncodeToString(body)
	digest := sha256.Sum256([]byte(signing))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return signing + "." + b64.EncodeToString(sig)
}
