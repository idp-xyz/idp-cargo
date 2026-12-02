//go:build integration

package bootstrap

import (
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// PHY's settings through HTTP alone (V2.120), on PostgreSQL, with the job roles' tokens: the warehouse staff, who hold
// phy:*, may not propose (granted by name only); the supervisor tightens the receiving weight tolerance to 3%, in force
// at once; the supervisor's raise of the build-up tolerance to 3% waits, and the supervisor may not approve it; the
// administrator approves it; the settings in force, the changes and the catalogue are read; another tenant sees the
// defaults.
func TestPhySettingsThroughHTTPWithTheJobRolesOnPostgres(t *testing.T) {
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
	tenant, other := uniqueTenant("cargo-phy-settings-a-"), uniqueTenant("cargo-phy-settings-b-")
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
	admin, sup, warehouse := token(tenant, "ada", "admin"), token(tenant, "sam", "ops-supervisor"), token(tenant, "wes", "warehouse")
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
	change := func(id, key string, param int) string {
		return fmt.Sprintf(`{"change_id":%q,"entries":[{"scope_kind":"TENANT","key":%q,"value":"PERCENT","param":%d}],"reason":"the warehouse's scales"}`, id, key, param)
	}
	c.expect("the warehouse staff propose", post(warehouse, "s-0", "/v1/phy-settings-changes", change("W1", "phy.P1", 300)), 403, "FORBIDDEN")
	tight := want("the supervisor tightens", post(sup, "s-1", "/v1/phy-settings-changes", change("TIGHT", "phy.P1", 300)), 201)
	if tight.body["settings_version"] != float64(1) || tight.body["change_id"] != "TIGHT" {
		t.Fatalf("a tightening in force at once: %v", tight.body)
	}
	raise := want("the supervisor raises the build-up tolerance", post(sup, "s-2", "/v1/phy-settings-changes", change("RAISE", "phy.P3", 300)), 201)
	if _, versioned := raise.body["settings_version"]; versioned && raise.body["settings_version"] != float64(0) {
		t.Fatalf("a raise waits: %v", raise.body)
	}
	c.expect("the supervisor approves", post(sup, "s-3", "/v1/phy-settings-changes/RAISE/approve", `{}`), 403, "FORBIDDEN")
	c.expect("a figure above 100%", post(sup, "s-4", "/v1/phy-settings-changes", change("BAD", "phy.P2", 10001)), 422, "")
	if r := want("the administrator approves", post(admin, "s-5", "/v1/phy-settings-changes/RAISE/approve", `{}`), 200); r.body["settings_version"] != float64(2) {
		t.Fatalf("approve: %v", r.body)
	}
	settings := want("read the settings", c.do("GET", "/v1/phy-settings", warehouse, ""), 200)
	if settings.body["version"] != float64(2) || !strings.Contains(fmt.Sprint(settings.body["items"]), "param:300") {
		t.Fatalf("in force: %v", settings.body)
	}
	if list := want("the changes", c.do("GET", "/v1/phy-settings-changes", admin, ""), 200); len(list.body["items"].([]any)) != 2 {
		t.Fatalf("changes: %v", list.body)
	}
	want("the catalogue", c.do("GET", "/v1/phy-settings-catalogue", sup, ""), 200)
	if others := want("another tenant", c.do("GET", "/v1/phy-settings", token(other, "wes", "warehouse"), ""), 200); others.body["version"] != float64(0) {
		t.Fatalf("another tenant's settings: %v", others.body)
	}
}
