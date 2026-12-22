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
