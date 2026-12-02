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

// The airline ULD data and a booking's ULDs through HTTP alone (stage 5, V2.119), on PostgreSQL, with the job roles'
// tokens: the operator proposes an airline's PMC figures, the operator and the finance staff may not verify them, the
// administrator does; the supervisor's own AKE proposal waits for someone else; a second version is rejected with its
// reason and the first stays in force; another tenant sees nothing. Then a booking of "2 块 PMC，合计货重 6,000 kg" with
// no pieces, confirmed with one PMC: a partial confirmation, the ULDs read back as written.
func TestAirlineULDDataAndBookingULDsThroughHTTPOnPostgres(t *testing.T) {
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
	tenant, other := uniqueTenant("cargo-uld-api-a-"), uniqueTenant("cargo-uld-api-b-")
	seedORG(t, p, tenant, "airline-mu")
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
	admin, ops, sup, finance := token(tenant, "ada", "admin"), token(tenant, "otto", "ops"), token(tenant, "sam", "ops-supervisor"), token(tenant, "finn", "finance")
	post := func(tok, key, path, ifMatch, body string) apiResponse {
		t.Helper()
		headers := []string{"Idempotency-Key", key}
		if ifMatch != "" {
			headers = append(headers, "If-Match", ifMatch)
		}
		return c.do("POST", path, tok, body, headers...)
	}
	want := func(name string, r apiResponse, status int, etag string) apiResponse {
		t.Helper()
		if r.status != status || (etag != "" && r.header.Get("ETag") != etag) {
			t.Fatalf("%s: %d %s %v, want %d %s", name, r.status, r.header.Get("ETag"), r.body, status, etag)
		}
		return r
	}

	// ORG: the airline, its PMC figures proposed by the operator and verified by the administrator
	want("the designator", post(admin, "mu-1", "/v1/parties/airline-mu/identifiers", `"1"`, `{"type":"IATA_AIRLINE","country":"ZZ","value":"MU","evidence_ref":"IATA directory"}`), 200, `"2"`)
	pmc := `{"uld_type":"PMC","figures":[{"figure":"MAX_GROSS_KG","scope":"MAIN_DECK","value":6804},{"figure":"MAX_GROSS_KG","scope":"LOWER_DECK","value":5035},` +
		`{"figure":"TARE_KG","scope":"ANY","value":120}],"evidence_ref":"MU ULD manual rev 12, p. 4"}`
	c.expect("the finance staff proposes", post(finance, "u-0", "/v1/parties/airline-mu/uld-specs", `"0"`, pmc), 403, "FORBIDDEN")
	proposed := want("propose", post(ops, "u-1", "/v1/parties/airline-mu/uld-specs", `"0"`, pmc), 201, `"1"`)
	if proposed.body["version"] != float64(1) || proposed.body["uld_type"] != "PMC" {
		t.Fatalf("the proposal's receipt: %v", proposed.body)
	}
	c.expect("a second version while one waits", post(sup, "u-2", "/v1/parties/airline-mu/uld-specs", `"1"`, pmc), 409, "")
	c.expect("the operator verifies", post(ops, "u-3", "/v1/parties/airline-mu/uld-specs/PMC/verify", `"1"`, `{"version":1}`), 403, "FORBIDDEN")
	c.expect("the finance staff verifies", post(finance, "u-4", "/v1/parties/airline-mu/uld-specs/PMC/verify", `"1"`, `{"version":1}`), 403, "FORBIDDEN")
	want("the administrator verifies", post(admin, "u-5", "/v1/parties/airline-mu/uld-specs/PMC/verify", `"1"`, `{"version":1}`), 200, `"2"`)

	// the supervisor's own AKE proposal waits for someone else
	ake := `{"uld_type":"AKE","figures":[{"figure":"TARE_KG","scope":"ANY","value":70}],"evidence_ref":"MU ULD manual rev 12, p. 2"}`
	want("the supervisor proposes AKE", post(sup, "u-6", "/v1/parties/airline-mu/uld-specs", `"0"`, ake), 201, `"1"`)
	c.expect("the supervisor verifies their own", post(sup, "u-7", "/v1/parties/airline-mu/uld-specs/AKE/verify", `"1"`, `{"version":1}`), 422, "")

	// a second PMC version, rejected with its reason: the first stays in force
	changed := strings.Replace(pmc, "6804", "6033", 1)
	want("a second PMC version", post(sup, "u-8", "/v1/parties/airline-mu/uld-specs", `"2"`, changed), 201, `"3"`)
	c.expect("a rejection without its reason", post(admin, "u-9", "/v1/parties/airline-mu/uld-specs/PMC/reject", `"3"`, `{"version":2}`), 422, "")
	want("reject", post(admin, "u-10", "/v1/parties/airline-mu/uld-specs/PMC/reject", `"3"`, `{"version":2,"reason":"the notice is for another aircraft"}`), 200, `"4"`)
	spec := want("read PMC", c.do("GET", "/v1/parties/airline-mu/uld-specs/PMC", finance, ""), 200, `"4"`)
	if spec.body["in_force"] != float64(1) || spec.body["pending"] != float64(0) || !strings.Contains(fmt.Sprint(spec.body["effective"]), "6804") ||
		!strings.Contains(fmt.Sprint(spec.body["versions"]), "the notice is for another aircraft") {
		t.Fatalf("PMC: %v", spec.body)
	}
	if list := want("the airline's data", c.do("GET", "/v1/parties/airline-mu/uld-specs", ops, ""), 200, ""); len(list.body["items"].([]any)) != 2 {
		t.Fatalf("list: %v", list.body)
	}
	c.expect("no data for PAG", c.do("GET", "/v1/parties/airline-mu/uld-specs/PAG", ops, ""), 404, "NOT_FOUND")
	c.expect("another tenant", c.do("GET", "/v1/parties/airline-mu/uld-specs/PMC", token(other, "ada", "admin"), ""), 404, "NOT_FOUND")

	// BOOK: two PMC and 6,000 kg of cargo, no pieces; the airline confirms one PMC
	at := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	etd := at.Add(72 * time.Hour)
	ts := func(t time.Time) string { return t.Format(time.RFC3339) }
	occurred := func(m int) string { return fmt.Sprintf(`"occurred_at":%q`, ts(at.Add(time.Duration(m)*time.Minute))) }
	evidence := func(m int) string {
		return fmt.Sprintf(`{"sha256":%q,"storage_id":"mail/line.eml","media_type":"message/rfc822","captured_at":%q}`, strings.Repeat("6b", 32),
			ts(at.Add(time.Duration(m)*time.Minute)))
	}
	want("the prefix", post(admin, "mu-2", "/v1/parties/airline-mu/identifiers", `"2"`, `{"type":"IATA_AWB_PREFIX","country":"ZZ","value":"781","evidence_ref":"IATA directory"}`), 200, `"3"`)
	want("the carrier role", post(admin, "mu-3", "/v1/parties/airline-mu/roles", `"3"`, fmt.Sprintf(`{"legal_entity_id":"LE","role_code":"CARRIER","valid_from":%q,"evidence_ref":"carrier contract",%s}`,
		ts(at.Add(-time.Hour)), occurred(0))), 200, `"4"`)
	want("the consolidation", post(ops, "c-1", "/v1/consolidations", "", fmt.Sprintf(`{"consolidation_id":"C-1","mode":"AIR","kind":"AIR_CONSOL","operating_legal_entity_id":"LE",`+
		`"origin":{"scheme":"IATA","code":"PVG"},"destination":{"scheme":"IATA","code":"JFK"},"planned_departure":%q,"house_cut_off":%q,%s}`, ts(etd), ts(etd.Add(-12*time.Hour)), occurred(1))), 201, `"1"`)
	uld := `{"type":"PMC","count":2,"deck":"MAIN_DECK","max_gross_kg":6804,"max_cargo_kg":6684,"contour":"Q7","basis":"主舱板位 B77F"}`
	draft := fmt.Sprintf(`{"booking_id":"BK-1","kind":"AIR_CONSOL","legal_entity_id":"LE","carrier_party_id":"airline-mu","consolidation_id":"C-1",`+
		`"request":{"legs":[{"loading":{"scheme":"IATA","code":"PVG"},"discharge":{"scheme":"UNLOCODE","code":"USJFK"},"flight":"MU587","departure_date":%q}],`+
		`"capacity":{"gross_weight":{"unit":"KGM","amount":6000},"ulds":[%s]},"handling_codes":["GEN"]},%s}`, etd.Format(time.DateOnly), uld, occurred(2))
	c.expect("a ULD without its count", post(ops, "b-0", "/v1/bookings", "", strings.Replace(draft, `"count":2`, `"count":0`, 1)), 422, "")
	want("draft", post(ops, "b-1", "/v1/bookings", "", draft), 201, `"1"`)
	want("sent", post(ops, "b-2", "/v1/bookings/BK-1/sent", `"1"`, `{"channel":"EMAIL","evidence":`+evidence(3)+`,`+occurred(3)+`}`), 200, `"2"`)
	one := strings.Replace(uld, `"count":2`, `"count":1`, 1)
	confirmation := fmt.Sprintf(`{"answer":{"channel":"EMAIL","evidence":%s,"carrier_time":%q,"references":[{"type":"MAWB_NUMBER","value":"781-12345675"}]},`+
		`"lines":[{"capacity":{"gross_weight":{"unit":"KGM","amount":3000},"ulds":[%s]},"legs":[{"loading":{"scheme":"IATA","code":"PVG"},`+
		`"discharge":{"scheme":"IATA","code":"JFK"},"flight":"MU587","etd":%q,"eta":%q,"cut_offs":[{"kind":"CARGO_ACCEPTANCE","at":%q,"time_zone":"Asia/Shanghai"}]}]}],%s}`,
		evidence(4), ts(at.Add(4*time.Minute)), one, ts(etd), ts(etd.Add(14*time.Hour)), ts(etd.Add(-5*time.Hour)), occurred(4))
	want("confirm one PMC", post(ops, "b-3", "/v1/bookings/BK-1/confirmation", `"2"`, confirmation), 200, `"3"`)
	booking := want("read the booking", c.do("GET", "/v1/bookings/BK-1", finance, ""), 200, `"3"`)
	request, capacity := fmt.Sprint(booking.body["request"]), fmt.Sprint(booking.body["capacity"])
	if !strings.Contains(capacity, "PARTIAL_CONFIRMATION") || !strings.Contains(request, "count:2") || !strings.Contains(capacity, "count:1") ||
		!strings.Contains(request, "主舱板位 B77F") || !strings.Contains(capacity, "contour:Q7") {
		t.Fatalf("the booking's ULDs: %s / %s", request, capacity)
	}
}
