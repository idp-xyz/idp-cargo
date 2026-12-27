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
	"log/slog"
	"math"
	"math/big"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// The identity platform's tokens (V2.167; 验收标准_阶段9_试点前.md 二): JWTs the platform signs RS256 or ES256 with the
// keys it publishes as a JWK set, from Issuer for Audience. The tenant and the roles come from claims the deployment
// names; the roles turn into permissions by the platform's role policy, never by permissions the token carries.

// KeySource answers the signing keys by key id (验收标准_阶段9 二之二): Current never waits for a read; Unknown is told of a
// key id the current keys lack and answers the keys after the read it may start, waiting for that read only when it
// started it, at most until ctx ends.
type KeySource interface {
	Current() map[string]crypto.PublicKey
	Unknown(ctx context.Context, kid string) map[string]crypto.PublicKey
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
	if header.Alg != "RS256" && header.Alg != "ES256" || header.Kid == "" {
		return fail("header: RS256 or ES256 with a key id")
	}
	switch strings.ToLower(header.Typ) {
	case "", "jwt", "at+jwt", "application/at+jwt": // a JWT, or an access token of RFC 9068 (the review's L2)
	default:
		return fail("header: the token's type")
	}
	signature, err := b64.DecodeString(parts[2])
	if err != nil {
		return fail("signature encoding")
	}
	key, err := v.key(ctx, header.Kid)
	if errors.Is(err, ErrNotReady) {
		return Principal{}, err
	}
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
	// num answers a time claim: present, and a number of seconds within ±2^53 (the review's L1: no overflow)
	num := func(name string) (n int64, present, ok bool) {
		raw, present := claims[name]
		var f float64
		if !present || string(raw) == "null" || json.Unmarshal(raw, &f) != nil || math.IsNaN(f) || math.Abs(f) > 1<<53 {
			return 0, present, false
		}
		return int64(f), true, true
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
	exp, _, okExp := num("exp")
	iat, _, okIat := num("iat")
	nbf, hasNbf, okNbf := num("nbf")
	switch {
	case !okExp || !okIat || exp <= iat:
		return fail("exp and iat")
	case hasNbf && !okNbf:
		return fail("nbf")
	case t > exp+int64(leeway.Seconds()):
		return fail("expired")
	case iat > t+int64(leeway.Seconds()):
		return fail("issued in the future")
	case exp-iat > int64(lifetime.Seconds()):
		return fail("lives longer than %s", lifetime)
	}
	if hasNbf && nbf > t+int64(leeway.Seconds()) {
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
	// what the UI shows (V2.178): the roles named and the person's name (OIDC's "name"), granting nothing
	return Principal{TenantID: tenant, ActorID: actor, Permissions: permissions, ExpiresAt: time.Unix(exp, 0).UTC(), Roles: roles,
		Name: displayName(str("name"))}, nil
}

// Ready answers ErrNotReady until the platform's keys were read once: before that no one can be let in (V2.197).
func (v JWKSVerifier) Ready() error {
	if v.Keys == nil || v.Keys.Current() == nil {
		return ErrNotReady
	}
	return nil
}

func (v JWKSVerifier) key(ctx context.Context, kid string) (crypto.PublicKey, error) {
	keys := v.Keys.Current()
	if k, ok := keys[kid]; ok {
		return k, nil
	}
	keys = v.Keys.Unknown(ctx, kid) // a key published since, after a rotation
	if k, ok := keys[kid]; ok {
		return k, nil
	}
	if keys == nil {
		return nil, ErrNotReady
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

// HTTPJWKS reads the identity platform's JWK set from URL (验收标准_阶段9 二之二): Run reads it at once and then every
// MaxAge (10 minutes), a set read replacing the last whole, so that a key withdrawn stops counting; after a failed read
// the last set stays and the read is tried again after RetryAfter (30 seconds). A key id the set lacks starts a read at
// most once per MinRefresh (a minute), stamped before it starts, whatever its outcome. One read at a time, on its own
// timeout; the tokens' checks read the set through an atomic pointer and never wait for a read. The set is read over
// https only: a redirect elsewhere is refused.
type HTTPJWKS struct {
	URL        string
	Client     *http.Client // default: a client with a 5-second timeout; its redirects are held to https either way
	MinRefresh time.Duration
	MaxAge     time.Duration
	RetryAfter time.Duration
	Now        func() time.Time
	Logger     *slog.Logger // hears the failed reads

	keys      atomic.Pointer[map[string]crypto.PublicKey]
	mu        sync.Mutex
	attempted time.Time
	inflight  chan struct{} // closed when the read in flight ends
	failed    bool          // the last read failed
}

// Current answers the keys read last, nil before the first read.
func (s *HTTPJWKS) Current() map[string]crypto.PublicKey {
	if k := s.keys.Load(); k != nil {
		return *k
	}
	return nil
}

// Unknown starts a read unless one is in flight or one started within MinRefresh, and then waits for it (until ctx
// ends); otherwise it answers the current keys at once.
func (s *HTTPJWKS) Unknown(ctx context.Context, _ string) map[string]crypto.PublicKey {
	every := s.MinRefresh
	if every <= 0 {
		every = time.Minute
	}
	s.mu.Lock()
	if s.inflight != nil || !s.attempted.IsZero() && s.now().Sub(s.attempted) < every {
		s.mu.Unlock()
		return s.Current()
	}
	done := s.startLocked()
	s.mu.Unlock()
	select {
	case <-done:
	case <-ctx.Done():
	}
	return s.Current()
}

// Run reads the set at once, then every MaxAge, or RetryAfter after a failed read, until ctx ends.
func (s *HTTPJWKS) Run(ctx context.Context) {
	maxAge, retry := s.MaxAge, s.RetryAfter
	if maxAge <= 0 {
		maxAge = 10 * time.Minute
	}
	if retry <= 0 {
		retry = 30 * time.Second
	}
	for {
		s.mu.Lock()
		done := s.inflight
		if done == nil {
			done = s.startLocked()
		}
		s.mu.Unlock()
		select {
		case <-done:
		case <-ctx.Done():
			return
		}
		s.mu.Lock()
		wait := maxAge
		if s.failed {
			wait = retry
		}
		s.mu.Unlock()
		t := time.NewTimer(wait)
		select {
		case <-t.C:
		case <-ctx.Done():
			t.Stop()
			return
		}
	}
}

// startLocked starts a read, s.mu held.
func (s *HTTPJWKS) startLocked() chan struct{} {
	s.attempted = s.now()
	done := make(chan struct{})
	s.inflight = done
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		keys, err := s.fetch(ctx)
		cancel()
		if err == nil {
			s.keys.Store(&keys)
		} else if s.Logger != nil {
			s.Logger.Error("the identity platform's JWK set was not read; the keys read last stay", "url", s.URL, "error", err)
		}
		s.mu.Lock()
		s.failed, s.inflight = err != nil, nil
		s.mu.Unlock()
		close(done)
	}()
	return done
}

func (s *HTTPJWKS) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *HTTPJWKS) client() *http.Client {
	c := http.Client{Timeout: 5 * time.Second}
	if s.Client != nil {
		c = *s.Client
	}
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error { // the review's M2
		if req.URL.Scheme != "https" {
			return errors.New("the JWK set redirects off https")
		}
		if len(via) >= 5 {
			return errors.New("the JWK set redirects too often")
		}
		return nil
	}
	return &c
}

func (s *HTTPJWKS) fetch(ctx context.Context) (map[string]crypto.PublicKey, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL, nil)
	if err != nil {
		return nil, err
	}
	res, err := s.client().Do(req)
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
	return ParseJWKS(body)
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
	named := map[string]bool{}
	for _, k := range set.Keys {
		if k.Kid == "" || k.Use != "" && k.Use != "sig" {
			continue
		}
		if named[k.Kid] { // the review's L4: which of two keys a token means is not for this side to guess
			return nil, fmt.Errorf("the JWK set names key id %q twice", k.Kid)
		}
		named[k.Kid] = true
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
