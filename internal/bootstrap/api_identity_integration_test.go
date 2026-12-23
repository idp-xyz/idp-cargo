//go:build integration

package bootstrap

import (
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

	"go.idp.xyz/idp-cargo/internal/foundation/identity"
)

// 验收标准_阶段9 二 (V2.167): the API served with the identity platform's verifier alone takes the platform's tokens, the
// tenant and roles from their claims, the permissions from the role policy; it refuses development tokens, and the
// permissions a token carries count for nothing.
func TestTheAPITakesTheIdentityPlatformsTokens(t *testing.T) {
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	b64 := base64.RawURLEncoding
	jwks := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{"kty": "RSA", "kid": "k1", "use": "sig",
			"n": b64.EncodeToString(key.N.Bytes()), "e": b64.EncodeToString(big.NewInt(int64(key.E)).Bytes())}}})
	}))
	defer jwks.Close()
	tenant := uniqueTenant("identity-")
	token := func(roles []string, perms []string) string {
		h, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "k1", "typ": "JWT"})
		c, _ := json.Marshal(map[string]any{"iss": "https://idp.example/realms/cargo", "aud": "idp-cargo-api", "sub": "u-1", "tenant_id": tenant,
			"roles": roles, "permissions": perms, "iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix()})
		input := b64.EncodeToString(h) + "." + b64.EncodeToString(c)
		digest := sha256.Sum256([]byte(input))
		sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
		if err != nil {
			t.Fatal(err)
		}
		return input + "." + b64.EncodeToString(sig)
	}
	p := openPlatform(t)
	cfg := APIConfig{Platform: identity.JWKSVerifier{Issuer: "https://idp.example/realms/cargo", Audience: "idp-cargo-api",
		Keys: &identity.HTTPJWKS{URL: jwks.URL}, Permissions: DefaultRolePolicy().Permissions},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), MarginFloorBP: 2000}
	h, err := p.API(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	get := func(bearer, path string) int {
		req, _ := http.NewRequest(http.MethodGet, srv.URL+path, nil)
		req.Header.Set("Authorization", "Bearer "+bearer)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		return res.StatusCode
	}
	if got := get(token([]string{"finance"}, nil), "/v1/fin/legal-entities/LE/accounting-periods"); got != http.StatusOK {
		t.Fatalf("the finance role's read: %d", got)
	}
	if got := get(token([]string{"warehouse"}, []string{"*"}), "/v1/fin/legal-entities/LE/accounting-periods"); got != http.StatusForbidden {
		t.Fatalf("the warehouse role, the token's own permissions ignored: %d", got)
	}
	dev, err := identity.SignHS256([]byte(strings.Repeat("k", 32)), identity.Claims{Issuer: "dev", Audience: "idp-cargo-api", Subject: "u-1",
		TenantID: tenant, Permissions: []string{"*"}, IssuedAt: time.Now().Unix(), ExpiresAt: time.Now().Add(time.Hour).Unix()})
	if err != nil {
		t.Fatal(err)
	}
	if got := get(dev, "/v1/fin/legal-entities/LE/accounting-periods"); got != http.StatusUnauthorized {
		t.Fatalf("a development token without -dev-tokens: %d", got)
	}
}
