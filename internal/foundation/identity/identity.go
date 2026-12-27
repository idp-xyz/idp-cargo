// Package identity carries the verified caller of an inbound request. A Verifier turns a bearer token into a
// Principal; the transport puts the Principal on the request context, and authorization and the contexts' inbound
// adapters read it from there. Tenant and actor come from the Principal, never from a request body.
//
// HS256Verifier is a development and test verifier: a token signed with a shared key. The production verifier for
// the IDP identity platform (its issuer, keys and claims) plugs in through the same interface once those are known.
//
// Authorize and Require decide a context's actions from the principal's permissions, standing in for the IDP policy
// service until it is connected: a permission is "<context>:<Action>", "<context>:*" or "*", and the principal must
// be the tenant and actor a command names. (Foundation packages import no other, so the decision lives beside the
// principal it reads.)
package identity

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
)

// ErrInvalidToken is any token a Verifier refuses; the cause stays out of responses.
var ErrInvalidToken = errors.New("identity: invalid token")

// ErrNotReady says that a Verifier cannot check a token yet, which says nothing of the token (V2.197): the identity
// platform's keys have not been read since the start. It is a 503, not a 401, on which the UI would sign the person out.
var ErrNotReady = errors.New("identity: the identity platform's keys are not read yet")

// Principal is a verified caller: the tenant it acts in, the actor (subject) and the permissions it was granted,
// each "<context>:<Action>", "<context>:*" or "*". Since V2.178 (验收标准_阶段11 九 5) it also carries what the UI shows
// of the person, granting nothing: the role names the token gave and the person's name, when the token has one.
type Principal struct {
	TenantID    string
	ActorID     string
	Permissions []string
	ExpiresAt   time.Time
	Roles       []string
	Name        string
}

// maxName is the length of a name the UI shows: a longer name claim is cut, never refused.
const maxName = 100

// displayName answers a name claim fit to show: without control characters, trimmed, at most maxName runes; nothing for one
// that shows nothing (V2.199's review, L2).
func displayName(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune { // controls, and format characters: bidi overrides, zero-width (V2.178's review, L4)
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s))
	if r := []rune(s); len(r) > maxName {
		s = strings.TrimSpace(string(r[:maxName]))
	}
	return s
}

// Verifier verifies a bearer token.
type Verifier interface {
	Verify(ctx context.Context, token string) (Principal, error)
}

type principalKey struct{}

// WithPrincipal returns a context carrying p.
func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

// PrincipalFrom answers the principal on ctx, if any.
func PrincipalFrom(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(Principal)
	return p, ok
}

// identifiers: tenant and actor ids as the contexts take them (no blanks or control characters, 1 to 128 bytes).
var identifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:@/-]{0,127}$`)

// permission: "*", "<context>:*" or "<context>:<Action>".
var permission = regexp.MustCompile(`^(\*|[a-z]{2,8}:(\*|[A-Z][A-Za-z]{1,63}))$`)

// ValidPermission reports whether a permission has the form a principal may hold: "*", "<context>:*" or
// "<context>:<Action>" (V2.167's review, L3: the role policy is checked by it at start, as the tokens are at use).
func ValidPermission(p string) bool { return permission.MatchString(p) }

// Claims is the payload of a token HS256Verifier accepts.
type Claims struct {
	Issuer      string   `json:"iss"`
	Audience    string   `json:"aud"`
	Subject     string   `json:"sub"`
	TenantID    string   `json:"tenant_id"`
	Permissions []string `json:"permissions"`
	IssuedAt    int64    `json:"iat"`
	NotBefore   int64    `json:"nbf,omitempty"`
	ExpiresAt   int64    `json:"exp"`
	// Roles and Name (V2.178) are what the UI shows; the permissions are what is granted
	Roles []string `json:"roles,omitempty"`
	Name  string   `json:"name,omitempty"`
}

// HS256Verifier verifies compact JWS tokens signed HMAC-SHA256 with Key (at least 32 bytes), from Issuer for
// Audience, valid now (with Leeway for clock skew) and for at most MaxLifetime from their issue.
type HS256Verifier struct {
	Key         []byte
	Issuer      string
	Audience    string
	Leeway      time.Duration
	MaxLifetime time.Duration
	Now         func() time.Time
}

const minKeyBytes = 32

var b64 = base64.RawURLEncoding.Strict()

// Verify checks the token's header, signature, issuer, audience, times, tenant, subject and permissions.
func (v HS256Verifier) Verify(_ context.Context, token string) (Principal, error) {
	fail := func(format string, args ...any) (Principal, error) {
		return Principal{}, fmt.Errorf("%w: %s", ErrInvalidToken, fmt.Sprintf(format, args...))
	}
	if len(v.Key) < minKeyBytes || v.Issuer == "" || v.Audience == "" {
		return fail("the verifier needs a key of %d bytes or more, an issuer and an audience", minKeyBytes)
	}
	if len(token) > 8192 {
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
		Typ string `json:"typ"`
	}
	if err := decodePart(parts[0], &header, "alg", "typ"); err != nil {
		return fail("header: %v", err)
	}
	if header.Alg != "HS256" || (header.Typ != "" && header.Typ != "JWT") {
		return fail("algorithm %q, type %q", header.Alg, header.Typ)
	}
	sig, err := b64.DecodeString(parts[2])
	if err != nil {
		return fail("signature encoding")
	}
	mac := hmac.New(sha256.New, v.Key)
	mac.Write([]byte(parts[0] + "." + parts[1]))
	if !hmac.Equal(sig, mac.Sum(nil)) {
		return fail("signature")
	}
	var c Claims
	if err = decodePart(parts[1], &c, "iss", "aud", "sub", "tenant_id", "permissions", "iat", "nbf", "exp", "roles", "name"); err != nil {
		return fail("claims: %v", err)
	}
	now := time.Now
	if v.Now != nil {
		now = v.Now
	}
	t, leeway := now(), v.Leeway
	maxLifetime := v.MaxLifetime
	if maxLifetime == 0 {
		maxLifetime = 24 * time.Hour
	}
	exp, iat, nbf := time.Unix(c.ExpiresAt, 0), time.Unix(c.IssuedAt, 0), time.Unix(c.NotBefore, 0)
	switch {
	case c.Issuer != v.Issuer || c.Audience != v.Audience:
		return fail("issuer or audience")
	case c.ExpiresAt == 0 || c.IssuedAt == 0 || !t.Before(exp.Add(leeway)) || t.Add(leeway).Before(iat) || (c.NotBefore != 0 && t.Add(leeway).Before(nbf)):
		return fail("not valid now")
	case exp.Sub(iat) > maxLifetime || !exp.After(iat):
		return fail("lifetime")
	case !identifier.MatchString(c.TenantID) || !identifier.MatchString(c.Subject):
		return fail("tenant or subject")
	}
	for _, p := range c.Permissions {
		if !permission.MatchString(p) {
			return fail("permission %q", p)
		}
	}
	for _, r := range c.Roles {
		if !identifier.MatchString(r) {
			return fail("role %q", r)
		}
	}
	return Principal{TenantID: c.TenantID, ActorID: c.Subject, Permissions: slices.Clone(c.Permissions), ExpiresAt: exp.UTC(),
		Roles: slices.Clone(c.Roles), Name: displayName(c.Name)}, nil
}

// decodePart decodes a token part: one JSON object whose keys are among known, each once and in its exact case
// (encoding/json would take "TENANT_ID" for "tenant_id", and the last of two equal keys), with nothing after it.
func decodePart(part string, v any, known ...string) error {
	raw, err := b64.DecodeString(part)
	if err != nil {
		return err
	}
	d := json.NewDecoder(strings.NewReader(string(raw)))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return errors.New("not an object")
	}
	seen := map[string]bool{}
	for d.More() {
		t, err := d.Token()
		if err != nil {
			return err
		}
		key, _ := t.(string)
		if !slices.Contains(known, key) || seen[key] {
			return fmt.Errorf("key %q unknown or repeated", key)
		}
		seen[key] = true
		var skip json.RawMessage
		if err = d.Decode(&skip); err != nil {
			return err
		}
	}
	if _, err = d.Token(); err != nil { // '}'
		return err
	}
	if _, err = d.Token(); err != io.EOF {
		return errors.New("data after the object")
	}
	return json.Unmarshal(raw, v)
}

// SignHS256 signs claims for HS256Verifier: for development and tests, never for production identities.
func SignHS256(key []byte, c Claims) (string, error) {
	if len(key) < minKeyBytes {
		return "", fmt.Errorf("identity: a signing key has %d bytes or more", minKeyBytes)
	}
	header, err := json.Marshal(map[string]string{"alg": "HS256", "typ": "JWT"})
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(c)
	if err != nil {
		return "", err
	}
	signing := b64.EncodeToString(header) + "." + b64.EncodeToString(payload)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(signing))
	return signing + "." + b64.EncodeToString(mac.Sum(nil)), nil
}

// ErrDenied is every refusal; the contexts' authorizer ports wrap it as unauthorized.
var ErrDenied = errors.New("identity: denied")

// ActionRead is the action of a context's queries: "<context>:Read".
const ActionRead = "Read"

// Allowed reports whether p holds the permission for action in the bounded context bc.
func Allowed(p Principal, bc, action string) bool {
	return slices.Contains(p.Permissions, "*") || slices.Contains(p.Permissions, bc+":*") ||
		slices.Contains(p.Permissions, bc+":"+action)
}

// AllowedNamed reports whether p holds the permission for action in bc by name: "<context>:<Action>" itself, which
// the wildcards do not grant.
func AllowedNamed(p Principal, bc, action string) bool {
	return slices.Contains(p.Permissions, bc+":"+action)
}

// Authorize lets the principal on ctx perform action in the bounded context bc as tenant and actor: the principal
// must be that tenant and actor and hold the permission.
func Authorize(ctx context.Context, bc, tenantID, actorID, action string) error {
	p, ok := PrincipalFrom(ctx)
	switch {
	case !ok:
		return fmt.Errorf("%w: no verified principal", ErrDenied)
	case p.TenantID != tenantID || p.ActorID != actorID:
		return fmt.Errorf("%w: the principal acts for another tenant or actor", ErrDenied)
	case !Allowed(p, bc, action):
		return fmt.Errorf("%w: %s:%s", ErrDenied, bc, action)
	}
	return nil
}

// AuthorizeNamed is Authorize for an action that is granted by name only: the principal must hold
// "<context>:<Action>" itself, and the wildcards "<context>:*" and "*" do not grant it. It is for reads of personal
// data that is kept apart, which a general grant must not include.
func AuthorizeNamed(ctx context.Context, bc, tenantID, actorID, action string) error {
	p, ok := PrincipalFrom(ctx)
	switch {
	case !ok:
		return fmt.Errorf("%w: no verified principal", ErrDenied)
	case p.TenantID != tenantID || p.ActorID != actorID:
		return fmt.Errorf("%w: the principal acts for another tenant or actor", ErrDenied)
	case !slices.Contains(p.Permissions, bc+":"+action):
		return fmt.Errorf("%w: %s:%s, which is granted by name only", ErrDenied, bc, action)
	}
	return nil
}

// Require is Authorize for the principal's own tenant and actor, as queries ask it.
func Require(ctx context.Context, bc, action string) (Principal, error) {
	p, ok := PrincipalFrom(ctx)
	if !ok {
		return Principal{}, fmt.Errorf("%w: no verified principal", ErrDenied)
	}
	if !Allowed(p, bc, action) {
		return Principal{}, fmt.Errorf("%w: %s:%s", ErrDenied, bc, action)
	}
	return p, nil
}
