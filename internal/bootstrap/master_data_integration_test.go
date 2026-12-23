//go:build integration

package bootstrap

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// V2.180 (验收标准_阶段11_界面.md 十一 2, 十一之二): on Postgres, the commands whose revision source the contract corrects
// take the ETag of the GET it now names (adding an address or a contact: the address book's; proposing a ULD type: that
// type's, 0 when it has none), a second person verifies the type at its ETag, and the party's page answers its roles.
func TestTheMasterDataCommandsTakeTheRevisionsTheContractNames(t *testing.T) {
	p := openPlatform(t)
	cfg := APIConfig{TokenKey: []byte("api-test-key-of-thirty-two-bytes!!"), TokenIssuer: "idp-cargo-test", TokenAudience: "idp-cargo-api",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), MarginFloorBP: 2000}
	h, err := p.API(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	tenant := uniqueTenant("stage11-master-")
	n := 0
	call := func(method, path, token, ifMatch, body string, out any) (int, string) {
		t.Helper()
		req, _ := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		if method == "POST" {
			n++
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Idempotency-Key", tenant+"-"+string(rune('a'+n%26))+strings.Repeat("x", n/26))
		}
		if ifMatch != "" {
			req.Header.Set("If-Match", ifMatch)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		if out != nil && res.StatusCode < 300 {
			if err := json.Unmarshal(raw, out); err != nil {
				t.Fatalf("%s: %v", path, err)
			}
		}
		if res.StatusCode >= 300 && res.StatusCode != 404 {
			t.Logf("%s %s: %d %s", method, path, res.StatusCode, raw)
		}
		return res.StatusCode, res.Header.Get("ETag")
	}
	session := func(actor string) string {
		var s DevSessionToken
		if code, _ := call("POST", "/dev/sessions", "", "", `{"tenant_id":"`+tenant+`","actor_id":"`+actor+`","name":"`+actor+`","roles":["admin","ops"]}`, &s); code != 201 {
			t.Fatalf("/dev/sessions: %d", code)
		}
		return s.Token
	}
	a1, a2 := session("admin-1"), session("admin-2")
	at := `"occurred_at":"` + time.Now().UTC().Format(time.RFC3339) + `"`
	ok := func(what string, code int) {
		t.Helper()
		if code >= 300 {
			t.Fatalf("%s: %d", what, code)
		}
	}

	// the contract names these sources
	raw, err := OpenAPIDocument()
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"/v1/parties/{party_id}/addresses": "GET /v1/parties/{party_id}/addresses",
		"/v1/parties/{party_id}/contacts":  "GET /v1/parties/{party_id}/contacts",
		"/v1/parties/{party_id}/uld-specs": "GET /v1/parties/{party_id}/uld-specs/{uld_type}",
	} {
		post, _ := doc["paths"].(map[string]any)[path].(map[string]any)["post"].(map[string]any)
		if post["x-revision-from"] != want {
			t.Errorf("POST %s: x-revision-from %v, want %s", path, post["x-revision-from"], want)
		}
	}

	code, _ := call("POST", "/v1/parties", a1, "", `{"party_id":"P1","legal_name":"艾克美","country_code":"CN",`+at+`}`, nil)
	ok("register P1", code)
	_, book := call("GET", "/v1/parties/P1/addresses", a1, "", "", nil)
	code, _ = call("POST", "/v1/parties/P1/addresses", a1, book, `{"address_id":"HQ","address":{"short_code":"SHA-HQ","name":"艾克美","lines":["世纪大道 100 号"],"city":"上海","country_code":"CN","purposes":["OFFICE"]}}`, nil)
	ok("add an address at the address book's ETag "+book, code)
	_, contacts := call("GET", "/v1/parties/P1/contacts?purpose=BOOKING", a1, "", "", nil)
	code, _ = call("POST", "/v1/parties/P1/contacts", a1, contacts, `{"contact_id":"C1","contact":{"name":"张三","phone":"021-1234","purposes":["BOOKING"]}}`, nil)
	ok("add a contact at the contacts' ETag "+contacts, code)

	// an airline, its legal entity, its role: then a ULD type proposed by one and verified by the other
	ok("register LE", first(call("POST", "/v1/legal-entities", a1, "", `{"legal_entity_id":"LE","registered_name":"上海货代","jurisdiction":"CN","evidence_ref":"执照",`+at+`}`, nil)))
	_, le := call("GET", "/v1/legal-entities/LE", a1, "", "", nil)
	ok("verify LE", first(call("POST", "/v1/legal-entities/LE/verify", a2, le, `{`+at+`}`, nil)))
	ok("register MU", first(call("POST", "/v1/parties", a1, "", `{"party_id":"MU","legal_name":"东航","country_code":"CN",`+at+`}`, nil)))
	_, rev := call("GET", "/v1/parties/MU", a1, "", "", nil)
	ok("MU's designator", first(call("POST", "/v1/parties/MU/identifiers", a1, rev, `{"type":"IATA_AIRLINE","country":"ZZ","value":"MU","evidence_ref":"IATA"}`, nil)))
	_, rev = call("GET", "/v1/parties/MU", a1, "", "", nil)
	ok("activate MU", first(call("POST", "/v1/parties/MU/activate", a1, rev, `{"evidence_ref":"协议",`+at+`}`, nil)))
	_, rev = call("GET", "/v1/parties/MU", a1, "", "", nil)
	ok("MU a carrier", first(call("POST", "/v1/parties/MU/roles", a1, rev, `{"legal_entity_id":"LE","role_code":"CARRIER","valid_from":"2026-01-01T00:00:00Z","evidence_ref":"协议",`+at+`}`, nil)))
	var party struct {
		Roles []struct {
			RoleCode      string `json:"role_code"`
			LegalEntityID string `json:"legal_entity_id"`
		} `json:"roles"`
	}
	if code, _ := call("GET", "/v1/parties/MU", a1, "", "", &party); code != 200 || len(party.Roles) != 1 || party.Roles[0].RoleCode != "CARRIER" || party.Roles[0].LegalEntityID != "LE" {
		t.Fatalf("the party's page answers its roles: %d %+v", code, party)
	}
	if code, _ := call("GET", "/v1/parties/MU/uld-specs/PMC", a1, "", "", nil); code != 404 {
		t.Fatalf("a ULD type not there yet: %d", code)
	}
	ok("propose PMC at revision 0", first(call("POST", "/v1/parties/MU/uld-specs", a1, `"0"`, `{"uld_type":"PMC","figures":[{"figure":"MAX_GROSS_KG","scope":"ANY","value":6800}],"evidence_ref":"手册"}`, nil)))
	_, spec := call("GET", "/v1/parties/MU/uld-specs/PMC", a1, "", "", nil)
	if code, _ := call("POST", "/v1/parties/MU/uld-specs/PMC/verify", a1, spec, `{"version":1}`, nil); code != 422 {
		t.Errorf("the proposer verifies their own version: %d, want 422", code)
	}
	ok("another verifies PMC at its ETag "+spec, first(call("POST", "/v1/parties/MU/uld-specs/PMC/verify", a2, spec, `{"version":1}`, nil)))
}

func first(code int, _ string) int { return code }
