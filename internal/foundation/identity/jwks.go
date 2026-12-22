package identity

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

// The identity platform's tokens (V2.167; 验收标准_阶段9_试点前.md 二): JWTs the platform signs RS256 or ES256 with the
// keys it publishes as a JWK set, from Issuer for Audience. The tenant and the roles come from claims the deployment
// names; the roles turn into permissions by the platform's role policy, never by permissions the token carries.

// KeySource answers the signing keys by key id; Refresh asks the source again (a key unknown, after a rotation).
type KeySource interface {
	Keys(ctx context.Context) (map[string]crypto.PublicKey, error)
	Refresh(ctx context.Context) (map[string]crypto.PublicKey, error)
}

// JWKSVerifier verifies the identity platform's tokens.
type JWKSVerifier struct {
	Issuer      string
	Audience    string
	Keys        KeySource
	TenantClaim string // default "tenant_id"
	RolesClaim  string // default "roles"
	// Permissions turns the token's roles into permissions (the role policy); unknown roles give none and are answered
	// apart, for the log.
	Permissions func(roles []string) (permissions []string, unknown []string)
	Leeway      time.Duration // default one minute
	MaxLifetime time.Duration // default 12 hours
	Now         func() time.Time
	// Unknown, when set, hears the roles a token named that the policy does not know.
	Unknown func(actor string, roles []string)
}

// Verify checks the token's header, signature (by its key id), issuer, audience, times, subject, tenant and roles.
func (v JWKSVerifier) Verify(ctx context.Context, token string) (Principal, error) {
	fail := func(format string, args ...any) (Principal, error) {
		return Principal{}, fmt.Errorf("%w: %s", ErrInvalidToken, fmt.Sprintf(format, args...))
	}
	if v.Issuer == "" || v.Audience == "" || v.Keys == nil || v.Permissions == nil {
		return fail("the verifier needs an issuer, an audience, a key source and a role policy")
	}
	if len(token) > 16384 {
		return fail("too long")
	}
	if strings.ContainsFunc(token, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return fail("blanks or control characters")
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return fail("not a compact JWS")
	}
	var header struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
		Typ string `json:"typ"`
	}
	if err := decodeJSONPart(parts[0], &header); err != nil {
		return fail("header: %v", err)
	}
	if header.Alg != "RS256" && header.Alg != "ES256" || header.Kid == "" || header.Typ != "" && !strings.EqualFold(header.Typ, "JWT") {
		return fail("header: RS256 or ES256 with a key id")
	}
	signature, err := b64.DecodeString(parts[2])
	if err != nil {
		return fail("signature encoding")
	}
	key, err := v.key(ctx, header.Kid)
	if err != nil {
		return fail("%v", err)
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	switch k := key.(type) {
	case *rsa.PublicKey:
		if header.Alg != "RS256" || k.N.BitLen() < 2048 || rsa.VerifyPKCS1v15(k, crypto.SHA256, digest[:], signature) != nil {
			return fail("signature")
		}
	case *ecdsa.PublicKey:
		if header.Alg != "ES256" || k.Curve != elliptic.P256() || len(signature) != 64 ||
			!ecdsa.Verify(k, digest[:], new(big.Int).SetBytes(signature[:32]), new(big.Int).SetBytes(signature[32:])) {
			return fail("signature")
		}
	default:
		return fail("a key of an unknown type")
	}
	var claims map[string]json.RawMessage
	if err = decodeJSONPart(parts[1], &claims); err != nil {
		return fail("claims: %v", err)
	}
	str := func(name string) string {
		var s string
		_ = json.Unmarshal(claims[name], &s)
		return s
	}
	num := func(name string) (int64, bool) {
		var n float64
		if raw, ok := claims[name]; !ok || json.Unmarshal(raw, &n) != nil {
			return 0, false
		}
		return int64(n), true
	}
	if str("iss") != v.Issuer {
		return fail("issuer")
	}
	var audiences []string
	if s := str("aud"); s != "" {
		audiences = []string{s}
	} else if json.Unmarshal(claims["aud"], &audiences) != nil {
		return fail("audience")
	}
	if !slices.Contains(audiences, v.Audience) {
		return fail("audience")
	}
	now := time.Now
	if v.Now != nil {
		now = v.Now
	}
	leeway, lifetime := v.Leeway, v.MaxLifetime
	if leeway <= 0 {
		leeway = time.Minute
	}
	if lifetime <= 0 {
		lifetime = 12 * time.Hour
	}
	t := now().Unix()
	exp, okExp := num("exp")
	iat, okIat := num("iat")
	switch {
	case !okExp || !okIat:
		return fail("exp and iat")
	case t > exp+int64(leeway.Seconds()):
		return fail("expired")
	case iat > t+int64(leeway.Seconds()):
		return fail("issued in the future")
	case exp-iat > int64(lifetime.Seconds()):
		return fail("lives longer than %s", lifetime)
	}
	if nbf, ok := num("nbf"); ok && nbf > t+int64(leeway.Seconds()) {
		return fail("not yet valid")
	}
	tenantClaim, rolesClaim := v.TenantClaim, v.RolesClaim
	if tenantClaim == "" {
		tenantClaim = "tenant_id"
	}
	if rolesClaim == "" {
		rolesClaim = "roles"
	}
	actor, tenant := str("sub"), str(tenantClaim)
	if !identifier.MatchString(actor) || !identifier.MatchString(tenant) {
		return fail("subject and tenant")
	}
	var roles []string
	if raw, ok := claims[rolesClaim]; ok && json.Unmarshal(raw, &roles) != nil {
		return fail("roles: a list of names")
	}
	permissions, unknown := v.Permissions(roles)
	if len(unknown) > 0 && v.Unknown != nil {
		v.Unknown(actor, unknown)
	}
	for _, p := range permissions {
		if !permission.MatchString(p) {
			return fail("the role policy answered a malformed permission")
		}
	}
	return Principal{TenantID: tenant, ActorID: actor, Permissions: permissions, ExpiresAt: time.Unix(exp, 0).UTC()}, nil
}

func (v JWKSVerifier) key(ctx context.Context, kid string) (crypto.PublicKey, error) {
	keys, err := v.Keys.Keys(ctx)
	if err != nil {
		return nil, fmt.Errorf("the identity platform's keys: %w", err)
	}
	if k, ok := keys[kid]; ok {
		return k, nil
	}
	if keys, err = v.Keys.Refresh(ctx); err != nil { // a key published since, after a rotation
		return nil, fmt.Errorf("the identity platform's keys: %w", err)
	}
	if k, ok := keys[kid]; ok {
		return k, nil
	}
	return nil, errors.New("a key id the identity platform does not publish")
}

func decodeJSONPart(part string, v any) error {
	raw, err := b64.DecodeString(part)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, v)
}

// HTTPJWKS reads the identity platform's JWK set from URL and keeps it; asked to refresh, it reads it again at most
// once per MinRefresh (default one minute), so that tokens of unknown key ids cannot make it hammer the platform.
type HTTPJWKS struct {
	URL        string
	Client     *http.Client // default: a client with a 5-second timeout
	MinRefresh time.Duration
	Now        func() time.Time

	mu      sync.Mutex
	keys    map[string]crypto.PublicKey
	fetched time.Time
}

// Keys answers the keys read last, reading them first when there are none.
func (s *HTTPJWKS) Keys(ctx context.Context) (map[string]crypto.PublicKey, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.keys != nil {
		return s.keys, nil
	}
	return s.fetch(ctx)
}

// Refresh reads the keys again unless they were read within MinRefresh.
func (s *HTTPJWKS) Refresh(ctx context.Context) (map[string]crypto.PublicKey, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	every := s.MinRefresh
	if every <= 0 {
		every = time.Minute
	}
	if s.keys != nil && s.now().Sub(s.fetched) < every {
		return s.keys, nil
	}
	return s.fetch(ctx)
}

func (s *HTTPJWKS) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *HTTPJWKS) fetch(ctx context.Context) (map[string]crypto.PublicKey, error) {
	client := s.Client
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL, nil)
	if err != nil {
		return nil, err
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the JWK set answered %d", res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	keys, err := ParseJWKS(body)
	if err != nil {
		return nil, err
	}
	s.keys, s.fetched = keys, s.now()
	return keys, nil
}

// ParseJWKS reads a JWK set's signing keys: RSA (2048 bits or more) and EC P-256, each with its key id; keys of other
// kinds, or for encryption, are left out.
func ParseJWKS(body []byte) (map[string]crypto.PublicKey, error) {
	var set struct {
		Keys []struct {
			Kty string `json:"kty"`
			Kid string `json:"kid"`
			Use string `json:"use"`
			N   string `json:"n"`
			E   string `json:"e"`
			Crv string `json:"crv"`
			X   string `json:"x"`
			Y   string `json:"y"`
		} `json:"keys"`
	}
	if err := json.Unmarshal(body, &set); err != nil {
		return nil, fmt.Errorf("the JWK set: %w", err)
	}
	out := map[string]crypto.PublicKey{}
	raw := func(s string) *big.Int {
		b, err := b64.DecodeString(s)
		if err != nil || len(b) == 0 {
			return nil
		}
		return new(big.Int).SetBytes(b)
	}
	for _, k := range set.Keys {
		if k.Kid == "" || k.Use != "" && k.Use != "sig" {
			continue
		}
		switch k.Kty {
		case "RSA":
			n, e := raw(k.N), raw(k.E)
			if n == nil || e == nil || n.BitLen() < 2048 || !e.IsInt64() || e.Int64() < 3 || e.Int64() > 1<<31 {
				continue
			}
			out[k.Kid] = &rsa.PublicKey{N: n, E: int(e.Int64())}
		case "EC":
			x, y := raw(k.X), raw(k.Y)
			if k.Crv != "P-256" || x == nil || y == nil {
				continue
			}
			pub := &ecdsa.PublicKey{Curve: elliptic.P256(), X: x, Y: y}
			if _, err := pub.ECDH(); err != nil { // the point is on the curve
				continue
			}
			out[k.Kid] = pub
		}
	}
	if len(out) == 0 {
		return nil, errors.New("the JWK set has no signing key this platform takes (RSA 2048 or more, EC P-256)")
	}
	return out, nil
}

// EitherVerifier verifies the identity platform's tokens and, when Dev is set (cargo-api -dev-tokens), development
// tokens too, by the algorithm the token's header names.
type EitherVerifier struct {
	Platform Verifier // nil: none
	Dev      Verifier // nil: none
}

func (v EitherVerifier) Verify(ctx context.Context, token string) (Principal, error) {
	head, _, _ := strings.Cut(token, ".")
	var header struct {
		Alg string `json:"alg"`
	}
	_ = decodeJSONPart(head, &header)
	switch {
	case header.Alg == "HS256" && v.Dev != nil:
		return v.Dev.Verify(ctx, token)
	case header.Alg != "HS256" && v.Platform != nil:
		return v.Platform.Verify(ctx, token)
	}
	return Principal{}, fmt.Errorf("%w: a token this server does not take (%q)", ErrInvalidToken, header.Alg)
}
