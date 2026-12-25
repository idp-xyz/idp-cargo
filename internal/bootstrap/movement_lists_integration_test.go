//go:build integration

package bootstrap

import (
	"io"
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"
)

// V2.183 (验收标准_阶段11_界面.md 十四 1, 12), V2.184 (十五 1, 10) and after: over HTTP the air movement, ocean movement, container visit and cargo lot lists need
// their context's read permission, refuse a bad page size or filter, and answer {items, next}; what they list is tested on
// Postgres in AIR's and SEA's own integration tests.
func TestTheMovementListsOverHTTP(t *testing.T) {
	platform := openPlatform(t)
	cfg := APIConfig{TokenKey: []byte("api-test-key-of-thirty-two-bytes!!"), TokenIssuer: "idp-cargo-test", TokenAudience: "idp-cargo-api",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), MarginFloorBP: 2000}
	h, err := platform.API(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	c := apiClient{t: t, srv: srv}
	tenant := "lists-" + time.Now().UTC().Format("20060102T150405.000000000")
	mint := func(perms ...string) string {
		t.Helper()
		token, err := MintDevToken(cfg, tenant, "clerk-1", perms, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	for _, l := range []struct{ path, read, other string }{
		{"/v1/air-movement-summaries", "air:Read", "sea:Read"},
		{"/v1/ocean-movement-summaries", "sea:Read", "air:Read"},
		{"/v1/container-visit-summaries", "sea:Read", "air:Read"},
		{"/v1/cargo-lot-summaries", "phy:Read", "air:Read"},        // V2.184
		{"/v1/load-execution-summaries", "phy:Read", "air:Read"},   // V2.185
		{"/v1/document-summaries", "doc:Read", "air:Read"},         // V2.186
		{"/v1/issuance-authorities", "doc:Read", "air:Read"},       // V2.186
		{"/v1/carrier-evidence-summaries", "phy:Read", "air:Read"}, // V2.187
		{"/v1/carrier-fact-summaries", "sea:Read", "air:Read"},     // V2.187
		{"/v1/exception-case-summaries", "evt:Read", "air:Read"},   // V2.188
		{"/v1/customs-case-summaries", "cus:Read", "doc:Read"},     // V2.192
		{"/v1/house-manifest-summaries", "cus:Read", "doc:Read"},   // V2.192
		{"/v1/cargo-release-summaries", "doc:Read", "cus:Read"},    // V2.192
	} {
		c.expect(l.path+" without "+l.read, c.do("GET", l.path, mint(l.other), ""), 403, "FORBIDDEN")
		c.expect(l.path+" with 201 rows a page", c.do("GET", l.path+"?limit=201", mint(l.read), ""), 422, "")
		r := c.do("GET", l.path+"?limit=5", mint(l.read), "")
		if items, ok := r.body["items"].([]any); r.status != 200 || !ok || len(items) != 0 {
			t.Errorf("%s: %d %v", l.path, r.status, r.body)
		}
	}
	c.expect("a state of no movement", c.do("GET", "/v1/air-movement-summaries?state=SAILED", mint("air:Read"), ""), 422, "")
	c.expect("a status of no visit", c.do("GET", "/v1/container-visit-summaries?status=LOST", mint("sea:Read"), ""), 422, "")
	c.expect("a state of no lot", c.do("GET", "/v1/cargo-lot-summaries?state=LOST", mint("phy:Read"), ""), 422, "")
	c.expect("a kind of no document", c.do("GET", "/v1/document-summaries?kind=AWB", mint("doc:Read"), ""), 422, "")
	c.expect("an issue place not a UN/LOCODE", c.do("GET", "/v1/issuance-authorities?issue_place=Shanghai", mint("doc:Read"), ""), 422, "")
	c.expect("a fact no carrier reports", c.do("GET", "/v1/carrier-evidence-summaries?fact=LANDED", mint("phy:Read"), ""), 422, "")
	c.expect("a day not a day", c.do("GET", "/v1/carrier-fact-summaries?recorded_since=24/12/2026", mint("sea:Read"), ""), 422, "")
	c.expect("a page's next not one", c.do("GET", "/v1/carrier-fact-summaries?after=OM-1", mint("sea:Read"), ""), 422, "")
	c.expect("a status no case has", c.do("GET", "/v1/exception-case-summaries?status=OPEN", mint("evt:Read"), ""), 422, "")
	c.expect("a status no customs case has", c.do("GET", "/v1/customs-case-summaries?status=PENDING", mint("cus:Read"), ""), 422, "")
	c.expect("a filing status no manifest has", c.do("GET", "/v1/house-manifest-summaries?filing_status=OPEN&awaiting_check=true", mint("cus:Read"), ""), 422, "")
	c.expect("a phase no release has", c.do("GET", "/v1/cargo-release-summaries?phase=OPEN", mint("doc:Read"), ""), 422, "")
}
