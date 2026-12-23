//go:build integration

package bootstrap

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-cargo/internal/foundation/identity"
)

// V2.178 (验收标准_阶段11_界面.md 九): through the API on PostgreSQL, the UI logs in with a development session (only
// where development tokens are taken), reads who it is, the enumerations and the reference data, and is served from its
// directory beside /v1.
func TestTheUIsRoutesOnPostgres(t *testing.T) {
	p := openPlatform(t)
	ui := t.TempDir()
	if err := os.WriteFile(filepath.Join(ui, "index.html"), []byte("<!doctype html><title>CargoPai</title>"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := APIConfig{TokenKey: []byte("api-test-key-of-thirty-two-bytes!!"), TokenIssuer: "idp-cargo-test", TokenAudience: "idp-cargo-api",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), MarginFloorBP: 2000, UIDir: ui}
	h, err := p.API(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	call := func(method, path, token, body string, out any) int {
		t.Helper()
		req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		if method == "POST" {
			req.Header.Set("Content-Type", "application/json")
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if out != nil && res.StatusCode < 300 {
			if err := json.NewDecoder(res.Body).Decode(out); err != nil {
				t.Fatalf("%s: %v", path, err)
			}
		}
		if path != "/" && strings.HasPrefix(path, "/v1/") && res.Header.Get("Cache-Control") != "no-store" && res.StatusCode == 200 {
			t.Errorf("%s: Cache-Control %q", path, res.Header.Get("Cache-Control"))
		}
		return res.StatusCode
	}
	var conf UIConfig
	if code := call("GET", "/ui-config", "", "", &conf); code != 200 || !conf.DevLogin || conf.OIDC != nil || conf.APIVersion != APIVersion {
		t.Fatalf("/ui-config: %d %+v", code, conf)
	}
	tenant := uniqueTenant("stage11-ui-")
	var session DevSessionToken
	if code := call("POST", "/dev/sessions", "", `{"tenant_id":"`+tenant+`","actor_id":"dora-1","name":"单证 Dora","roles":["docs"]}`, &session); code != 201 {
		t.Fatalf("/dev/sessions: %d", code)
	}
	var me struct {
		TenantID     string    `json:"tenant_id"`
		ActorID      string    `json:"actor_id"`
		Name         string    `json:"name"`
		Roles        []string  `json:"roles"`
		Permissions  []string  `json:"permissions"`
		NamedActions []string  `json:"named_actions"`
		ExpiresAt    time.Time `json:"expires_at"`
		ServerTime   time.Time `json:"server_time"`
	}
	if code := call("GET", "/v1/me", session.Token, "", &me); code != 200 || me.TenantID != tenant || me.ActorID != "dora-1" || me.Name != "单证 Dora" ||
		!slices.Equal(me.Roles, []string{"docs"}) || !slices.Contains(me.Permissions, "doc:*") || !slices.Contains(me.NamedActions, "cus:ConfirmScreeningHit") ||
		me.ServerTime.IsZero() || !me.ExpiresAt.After(me.ServerTime) {
		t.Fatalf("/v1/me: %d %+v", code, me)
	}
	if code := call("GET", "/v1/me", "", "", nil); code != 401 {
		t.Errorf("/v1/me without a token: %d", code)
	}
	var enums Enumerations
	if code := call("GET", "/v1/enumerations", session.Token, "", &enums); code != 200 || len(enums.Items) != 5+len(masterData)+len(commercial) || enums.Items[1].Field != "to_do.kind" {
		t.Fatalf("/v1/enumerations: %d %+v", code, enums)
	}
	var locs struct{ Items []map[string]any }
	if code := call("GET", "/v1/reference/locations?q=pvg", session.Token, "", &locs); code != 200 || len(locs.Items) == 0 || locs.Items[0]["un_locode"] != "CNPVG" {
		t.Fatalf("locations by an airport code: %d %+v", code, locs)
	}
	if code := call("GET", "/v1/reference/locations?q=shanghai&limit=3", session.Token, "", &locs); code != 200 || len(locs.Items) != 3 {
		t.Fatalf("locations by a name: %d %+v", code, locs)
	}
	for _, q := range []string{"/v1/reference/locations", "/v1/reference/locations?q=CN&limit=51", "/v1/reference/locations?q=" + strings.Repeat("x", 65)} {
		if code := call("GET", q, session.Token, "", nil); code != 422 {
			t.Errorf("%s: %d", q, code)
		}
	}
	var list struct {
		Items []map[string]any
	}
	for path, want := range map[string]string{"/v1/reference/currencies": "CNY", "/v1/reference/units": "KGM", "/v1/reference/container-types": "22G1",
		"/v1/reference/uld-types": "PMC", "/v1/reference/countries": "CN"} {
		list.Items = nil
		var raw json.RawMessage
		if code := call("GET", path, session.Token, "", &raw); code != 200 || !strings.Contains(string(raw), `"`+want+`"`) {
			t.Errorf("%s: %d %s", path, code, raw)
		}
	}
	if code := call("GET", "/orders/ORD-1", "", "", nil); code != 200 {
		t.Errorf("the UI's route: %d", code)
	}
	if code := call("GET", "/dev/sessions", "", "", nil); code != 404 {
		t.Errorf("GET /dev/sessions: %d", code)
	}

	// without development tokens there is no development session
	platformOnly := APIConfig{Platform: refuse{}, Logger: cfg.Logger, MarginFloorBP: 2000}
	h2, err := p.API(platformOnly)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	h2.ServeHTTP(w, httptest.NewRequest("POST", "/dev/sessions", strings.NewReader(`{}`)))
	if w.Code != 404 {
		t.Errorf("/dev/sessions without development tokens: %d", w.Code)
	}
	w = httptest.NewRecorder()
	h2.ServeHTTP(w, httptest.NewRequest("GET", "/docs", nil))
	if w.Code != 404 {
		t.Errorf("/docs in production: %d", w.Code)
	}
}

type refuse struct{}

func (refuse) Verify(context.Context, string) (identity.Principal, error) {
	return identity.Principal{}, identity.ErrInvalidToken
}
