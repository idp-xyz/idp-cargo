//go:build integration

package bootstrap

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
)

// ULD load units through HTTP alone (V2.121), on PostgreSQL, with the job roles' tokens: the airline's PMC data verified
// in ORG, a booking of "2 块 PMC，合计货重 6,000 kg" confirmed in BOOK, an air consolidation in PHY; the operator plans a
// PMC with no deck named and PHY freezes the reference data's, the airline's and the booking's figures, the booking's
// deck taken; an AKH, which the reference data gives no figure and the booking does not name, rests on nothing but its
// type, its deck to be confirmed; an unknown type and a ULD on a sea consolidation are refused.
func TestULDLoadUnitsThroughHTTPOnPostgres(t *testing.T) {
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
	tenant := uniqueTenant("cargo-phy-uld-")
	seedORG(t, p, tenant, "airline-mu")
	token := func(actor string, roles ...string) string {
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
	admin, ops, docs := token("ada", "admin"), token("otto", "ops"), token("dora", "docs")
	post := func(tok, key, path, ifMatch, body string) apiResponse {
		t.Helper()
		headers := []string{"Idempotency-Key", key}
		if ifMatch != "" {
			headers = append(headers, "If-Match", ifMatch)
		}
		return c.do("POST", path, tok, body, headers...)
	}
	want := func(name string, r apiResponse, status int) apiResponse {
		t.Helper()
		if r.status != status {
			t.Fatalf("%s: %d %v, want %d", name, r.status, r.body, status)
		}
		return r
	}
	at := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Second)
	etd := at.Add(72 * time.Hour)
	ts := func(t time.Time) string { return t.Format(time.RFC3339) }
	occurred := func(m int) string { return fmt.Sprintf(`"occurred_at":%q`, ts(at.Add(time.Duration(m)*time.Minute))) }
	evidence := func(m int) string {
		return fmt.Sprintf(`{"sha256":%q,"storage_id":"mail/line.eml","media_type":"message/rfc822","captured_at":%q}`, strings.Repeat("6b", 32),
			ts(at.Add(time.Duration(m)*time.Minute)))
	}

	// ORG: the airline and its verified PMC data
	want("the designator", post(admin, "mu-1", "/v1/parties/airline-mu/identifiers", `"1"`, `{"type":"IATA_AIRLINE","country":"ZZ","value":"MU","evidence_ref":"IATA directory"}`), 200)
	want("the prefix", post(admin, "mu-2", "/v1/parties/airline-mu/identifiers", `"2"`, `{"type":"IATA_AWB_PREFIX","country":"ZZ","value":"781","evidence_ref":"IATA directory"}`), 200)
	want("the carrier role", post(admin, "mu-3", "/v1/parties/airline-mu/roles", `"3"`, fmt.Sprintf(`{"legal_entity_id":"LE","role_code":"CARRIER","valid_from":%q,"evidence_ref":"carrier contract",%s}`,
		ts(at.Add(-time.Hour)), occurred(0))), 200)
	want("the PMC data", post(ops, "u-1", "/v1/parties/airline-mu/uld-specs", `"0"`, `{"uld_type":"PMC","figures":[{"figure":"MAX_GROSS_KG","scope":"MAIN_DECK","value":6804},`+
		`{"figure":"TARE_KG","scope":"ANY","value":120}],"evidence_ref":"MU ULD manual rev 12, p. 4"}`), 201)
	want("verified", post(admin, "u-2", "/v1/parties/airline-mu/uld-specs/PMC/verify", `"1"`, `{"version":1}`), 200)

	// PHY and BOOK: the air consolidation and its booking of two PMC, confirmed
	want("the consolidation", post(ops, "c-1", "/v1/consolidations", "", fmt.Sprintf(`{"consolidation_id":"C-1","mode":"AIR","kind":"AIR_CONSOL","operating_legal_entity_id":"LE",`+
		`"origin":{"scheme":"IATA","code":"PVG"},"destination":{"scheme":"IATA","code":"JFK"},"planned_departure":%q,"house_cut_off":%q,%s}`, ts(etd), ts(etd.Add(-12*time.Hour)), occurred(1))), 201)
	// line 1: two PMC on the main deck and an AKE on the lower deck; line 2: a PMC whose deck the airline left open and
	// another AKE on the lower deck
	pmcMain := `{"type":"PMC","count":2,"deck":"MAIN_DECK","max_gross_kg":6800,"max_cargo_kg":6680,"contour":"Q7","basis":"主舱板位 B77F"}`
	pmcOpen := `{"type":"PMC","count":1,"max_gross_kg":5000,"basis":"` + strings.Repeat("板", 70) + `"}`
	ake := `{"type":"AKE","count":1,"deck":"LOWER_DECK"}`
	want("draft", post(ops, "b-1", "/v1/bookings", "", fmt.Sprintf(`{"booking_id":"BK-1","kind":"AIR_CONSOL","legal_entity_id":"LE","carrier_party_id":"airline-mu","consolidation_id":"C-1",`+
		`"request":{"legs":[{"loading":{"scheme":"IATA","code":"PVG"},"discharge":{"scheme":"UNLOCODE","code":"USJFK"},"flight":"MU587","departure_date":%q}],`+
		`"capacity":{"gross_weight":{"unit":"KGM","amount":6000},"ulds":[%s,%s,{"type":"AKE","count":2,"deck":"LOWER_DECK"}]},"handling_codes":["GEN"]},%s}`,
		etd.Format(time.DateOnly), pmcMain, pmcOpen, occurred(2))), 201)
	want("sent", post(ops, "b-2", "/v1/bookings/BK-1/sent", `"1"`, `{"channel":"EMAIL","evidence":`+evidence(3)+`,`+occurred(3)+`}`), 200)
	leg := fmt.Sprintf(`"legs":[{"loading":{"scheme":"IATA","code":"PVG"},"discharge":{"scheme":"IATA","code":"JFK"},"flight":"MU587","etd":%q,"eta":%q,`+
		`"cut_offs":[{"kind":"CARGO_ACCEPTANCE","at":%q,"time_zone":"Asia/Shanghai"}]}]`, ts(etd), ts(etd.Add(14*time.Hour)), ts(etd.Add(-5*time.Hour)))
	want("confirm", post(ops, "b-3", "/v1/bookings/BK-1/confirmation", `"2"`, fmt.Sprintf(`{"answer":{"channel":"EMAIL","evidence":%s,"carrier_time":%q,`+
		`"references":[{"type":"MAWB_NUMBER","value":"781-12345675"}]},"lines":[{"capacity":{"gross_weight":{"unit":"KGM","amount":5000},"ulds":[%s,%s]},%s},`+
		`{"capacity":{"gross_weight":{"unit":"KGM","amount":1000},"ulds":[%s,%s]},%s}],%s}`, evidence(4), ts(at.Add(4*time.Minute)), pmcMain, ake, leg,
		pmcOpen, ake, leg, occurred(4))), 200)

	// the ULDs planned
	plan := func(key, ifMatch, body string) apiResponse {
		return post(ops, key, "/v1/consolidations/C-1/load-units", ifMatch, body+`,`+occurred(5)+`}`)
	}
	c.expect("a PMC with no deck named: two entries", plan("l-0", `"1"`, `{"kind":"ULD","type_code":"PMC"`), 422, "")
	want("a PMC on the main deck", plan("l-1", `"1"`, `{"kind":"ULD","type_code":"PMC","deck":"MAIN_DECK"`), 200)
	want("a PMC on the lower deck: line 2's open entry", plan("l-2", `"2"`, `{"kind":"ULD","type_code":"PMC","deck":"LOWER_DECK"`), 200)
	c.expect("an AKE: two entries alike", plan("l-3", `"3"`, `{"kind":"ULD","type_code":"AKE"`), 422, "")
	want("the AKE of line 2, named", plan("l-4", `"3"`, `{"kind":"ULD","type_code":"AKE","booking_id":"BK-1","capacity_line":2`), 200)
	want("an AKH", plan("l-5", `"4"`, `{"kind":"ULD","type_code":"AKH"`), 200)
	c.expect("an unknown type", plan("l-6", `"5"`, `{"kind":"ULD","type_code":"PZZ"`), 422, "")
	c.expect("a container with a deck", plan("l-7", `"5"`, `{"kind":"CONTAINER","type_code":"22G1","deck":"MAIN_DECK"`), 422, "")
	consolidation := want("read the consolidation", c.do("GET", "/v1/consolidations/C-1", docs, ""), 200)
	units := consolidation.body["load_units"].([]any)
	if len(units) != 4 {
		t.Fatalf("units: %v", units)
	}
	uldOf := func(i int) map[string]any { return units[i].(map[string]any)["uld"].(map[string]any) }
	main, lower, akeLine2, akh := uldOf(0), uldOf(1), uldOf(2), uldOf(3)
	figures := fmt.Sprint(main["figures"])
	if main["deck"] != "MAIN_DECK" || main["contour"] != "Q7" || main["booking_id"] != "BK-1" || main["capacity_line"] != float64(1) ||
		main["airline_party_id"] != "airline-mu" || main["airline_version"] != float64(1) || !strings.Contains(figures, "source:REFERENCE") ||
		!strings.Contains(figures, "source:AIRLINE") || !strings.Contains(figures, "basis:主舱板位 B77F") || !strings.Contains(figures, "figure:MAX_CARGO_KG") {
		t.Fatalf("the PMC on the main deck: %v", main)
	}
	if lower["deck"] != "LOWER_DECK" || lower["capacity_line"] != float64(2) || !strings.Contains(fmt.Sprint(lower["figures"]), "scope:ANY source:BOOKING value:5000") {
		t.Fatalf("the PMC on the lower deck, under line 2's open entry: %v", lower)
	}
	if akeLine2["capacity_line"] != float64(2) || akeLine2["deck"] != "LOWER_DECK" {
		t.Fatalf("the AKE named: %v", akeLine2)
	}
	if akh["deck"] != "" || akh["booking_id"] != "" || akh["airline_version"] != float64(0) || len(akh["figures"].([]any)) != 0 {
		t.Fatalf("the AKH: %v", akh)
	}

	// V2.122: the booking's whole cargo allowance, as the composition root answers it to PHY when a ULD completes: BK-1
	// in force for C-1 with its two lines (5,000 and 1,000 kg), the consolidation's one booking; another booking not
	if got, err := (&uldLimits{bookings: &p.bookings, orgs: &p.orgs}).ResolveBookingAllowance(context.Background(),
		phyapi.ResolveBookingAllowance{TenantID: tenant, ConsolidationID: "C-1", BookingID: "BK-1"}); err != nil || !got.InForce || got.Bookings != 1 ||
		fmt.Sprint(got.Allowance) != "[{KGM 5000} {KGM 1000}]" {
		t.Fatalf("BK-1's allowance: %+v %v", got, err)
	}
	if got, err := (&uldLimits{bookings: &p.bookings, orgs: &p.orgs}).ResolveBookingAllowance(context.Background(),
		phyapi.ResolveBookingAllowance{TenantID: tenant, ConsolidationID: "C-1", BookingID: "BK-9"}); err != nil || got.InForce || got.Bookings != 1 {
		t.Fatalf("a booking not the consolidation's: %+v %v", got, err)
	}

	// a ULD on a sea consolidation
	want("a sea consolidation", post(ops, "c-2", "/v1/consolidations", "", fmt.Sprintf(`{"consolidation_id":"C-S","mode":"SEA","kind":"SEA_LCL_OWN","operating_legal_entity_id":"LE",`+
		`"origin":{"scheme":"UNLOCODE","code":"CNSHG"},"destination":{"scheme":"UNLOCODE","code":"DEHAM"},"planned_departure":%q,"house_cut_off":%q,%s}`, ts(etd), ts(etd.Add(-12*time.Hour)), occurred(6))), 201)
	c.expect("a ULD on a sea consolidation", post(ops, "l-9", "/v1/consolidations/C-S/load-units", `"1"`, `{"kind":"ULD","type_code":"PMC",`+occurred(7)+`}`), 422, "")
}
