//go:build integration

package bootstrap

import (
	"io"
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"
)

// SEA's settings through HTTP alone with the job roles' tokens (V2.195), on PostgreSQL: the consultant proposes a looser
// value and the administrator approves it, and both read what they decide, by name, and nothing else of SEA; a change
// approved by its own proposer is reviewed by the supervisor and by nobody else; the profiles of an onboarding are read
// by who reads the onboardings.
func TestSeaSettingsThroughHTTPWithTheJobRolesOnPostgres(t *testing.T) {
	p := openPlatform(t)
	cfg := APIConfig{TokenKey: []byte("api-test-key-of-thirty-two-bytes!!"), TokenIssuer: "idp-cargo-test", TokenAudience: "idp-cargo-api",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), MarginFloorBP: 2000}
	h, err := p.API(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	c := apiClient{t: t, srv: srv}
	tenant, other := uniqueTenant("cargo-sea-settings-a-"), uniqueTenant("cargo-sea-settings-b-")
	token := func(tenant, actor string, roles ...string) string {
		t.Helper()
		perms, err := RolePermissions(roles, nil)
		if err != nil {
			t.Fatal(err)
		}
		tok, err := MintDevToken(cfg, tenant, actor, perms, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	admin, consultant, sup := token(tenant, "ada", "admin"), token(tenant, "cora", "consultant"), token(tenant, "sam", "ops-supervisor")
	ops, privacy, stranger := token(tenant, "otto", "ops"), token(tenant, "pia", "compliance"), token(other, "ada", "admin")
	post := func(tok, key, path, body string) apiResponse {
		t.Helper()
		return c.do("POST", path, tok, body, "Idempotency-Key", key)
	}
	want := func(name string, r apiResponse, status int) apiResponse {
		t.Helper()
		if r.status != status {
			t.Fatalf("%s: %d %v, want %d", name, r.status, r.body, status)
		}
		return r
	}
	const changes = "/v1/sea-settings-changes"
	strict := `{"change_id":"SS-0","entries":[{"scope_kind":"TENANT","key":"sea.S1","value":"SUPERVISOR_ONLY"}],"reason":"a supervisor releases"}`
	loose := `{"change_id":"SS-1","entries":[{"scope_kind":"TENANT","key":"sea.S1","value":"WITH_REASON"}],"reason":"the supervisor is away"}`
	c.expect("the supervisor proposes", post(sup, "s-0", changes, strict), 403, "FORBIDDEN")
	want("the consultant tightens, in force at once", post(consultant, "s-1", changes, strict), 201)
	want("the consultant loosens", post(consultant, "s-2", changes, loose), 201)

	reads := []string{changes, "/v1/sea-settings-catalogue", "/v1/sea-settings?scope_kind=TENANT", changes + "/SS-1/impact"}
	for name, tok := range map[string]string{"the administrator": admin, "the consultant": consultant, "the operator": ops} {
		for _, path := range reads {
			want(name+": "+path, c.do("GET", path, tok, ""), 200)
		}
	}
	for name, tok := range map[string]string{"the administrator": admin, "the consultant": consultant} {
		for _, path := range []string{"/v1/ocean-movement-summaries", "/v1/container-visit-summaries", "/v1/carrier-fact-summaries"} {
			c.expect(name+": "+path, c.do("GET", path, tok, ""), 403, "FORBIDDEN")
		}
	}
	for _, path := range reads {
		c.expect("the compliance staff: "+path, c.do("GET", path, privacy, ""), 403, "FORBIDDEN")
	}
	if items, _ := want("another tenant's changes", c.do("GET", changes, stranger, ""), 200).body["items"].([]any); len(items) != 0 {
		t.Fatalf("another tenant reads %v", items)
	}
	c.expect("another tenant's change", c.do("GET", changes+"/SS-1/impact", stranger, ""), 404, "NOT_FOUND")
	c.expect("the proposer approves", post(token(tenant, "cora", "consultant", "admin"), "s-3", changes+"/SS-1/approve", `{}`), 422, "SETTINGS_SAME_ACTOR")
	want("the administrator approves", post(admin, "s-4", changes+"/SS-1/approve", `{}`), 200)

	// the review of a self-approval is the supervisor's, by name: what it asks is told to nobody else
	const reviews = "/v1/sea-settings-self-approvals?from=2026-01-01T00:00:00Z&to=2030-01-01T00:00:00Z"
	want("the supervisor's reviews", c.do("GET", reviews, sup, ""), 200)
	for name, tok := range map[string]string{"the administrator": admin, "the consultant": consultant, "the operator": ops} {
		c.expect(name+"'s reviews", c.do("GET", reviews, tok, ""), 403, "FORBIDDEN")
	}
	c.expect("a change nobody approved for themselves", post(sup, "s-5", changes+"/SS-1/review-self-approval", `{"conclusion":"ACCEPTED"}`), 422, "SETTINGS_NOT_SELF_APPROVED")

	// the profiles: the consultant who proposes one and the administrator who confirms it
	const profiles = "/v1/onboarding-profiles"
	for name, tok := range map[string]string{"the administrator": admin, "the consultant": consultant} {
		items, _ := want(name+": "+profiles, c.do("GET", profiles, tok, ""), 200).body["items"].([]any)
		if len(items) != 3 {
			t.Fatalf("%s reads the profiles %v", name, items)
		}
		first := items[0].(map[string]any)
		if values, _ := first["items"].([]any); first["id"] != "STANDARD" || first["for_zh"] == "" || len(values) != len(standardItems) {
			t.Fatalf("the first profile: %v", first)
		}
	}
	c.expect("the operator: "+profiles, c.do("GET", profiles, ops, ""), 403, "FORBIDDEN")
}
