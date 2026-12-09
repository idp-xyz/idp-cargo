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

// TestTheBookingsLoadPlanThroughTheAPIOnPostgres (V2.123) runs a booking's load plan through the assembled service, its
// HTTP API alone: the load plan reads BOOK's capacity and FUL's houses through the composition root, before PHY's
// transaction (the review of V2.122, H1). BK-L confirms 500 kg, 10 pieces and one PMC; HL1's 6 cartons (300 kg) are
// built up on the PMC, weighed at 425 kg (110 kg tare, 15 kg nets) and completed; HL2's 4 cartons (200 kg) are tendered
// loose. The plan holds 500 kg against 500: confirmed; the PMC handed over and the loose tender closed behind it (V2.124),
// the confirmation still holds; a PMC handed over is not reworked. V2.125: cartons taken back from the PMC the airline
// holds, its re-weighing, the PMC returned whole. V2.126: the cartons taken back re-planned on another consolidation in
// one step; the PMC broken down and the rest of the house moved whole. V2.127: a carton split off within C-L1 to a second
// booking.
func TestTheBookingsLoadPlanThroughTheAPIOnPostgres(t *testing.T) {
	p := openPlatform(t)
	cfg := APIConfig{TokenKey: []byte("api-test-key-of-thirty-two-bytes!!"), TokenIssuer: "idp-cargo-test", TokenAudience: "idp-cargo-api",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), MarginFloorBP: 2000}
	h, err := p.API(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	tenant := uniqueTenant("cargo-loadplan-")
	var out strings.Builder
	w := &Walk{Base: srv.URL, Tenant: tenant, At: time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Second), Out: &out, Keys: "lp-",
		Mint: func(person string, roles []string) (string, error) {
			perms, err := RolePermissions(roles, nil)
			if err != nil {
				return "", err
			}
			return MintDevToken(cfg, tenant, person, perms, 24*time.Hour)
		}}
	defer func() { t.Log("\n" + out.String()) }()
	admin, ops, wh := w.as("ada", "admin"), w.as("otto", "ops"), w.as("walt", "warehouse")
	ts := func(t time.Time) string { return t.Format(time.RFC3339) }
	departs := w.departs()
	houses := []airHouse{{"HL1", "party-a", 6, 300, 900_000, 48 * time.Hour, "C-L1"}, {"HL2", "party-b", 4, 200, 600_000, 48 * time.Hour, "C-L1"}}

	// ORG: the forwarder, the parties, the airline with its codes
	w.post(admin, "/v1/legal-entities", "", M{"legal_entity_id": "LE", "registered_name": "上海货代有限公司", "jurisdiction": "CN", "evidence_ref": "licence", "occurred_at": w.hours(0)})
	w.post(admin, "/v1/legal-entities/LE/verify", `"1"`, M{"occurred_at": w.hours(0)})
	for _, party := range []struct{ id, name, country, role string }{{"shipper-co", "Shanghai Shipper Co", "CN", "SHIPPER"},
		{"consignee-us", "New York Consignee Inc", "US", "CONSIGNEE"}, {"airline-mu", "China Eastern Airlines", "CN", "CARRIER"},
		{"party-a", "Customer A", "CN", "CUSTOMER"}, {"party-b", "Customer B", "CN", "CUSTOMER"}} {
		w.post(admin, "/v1/parties", "", M{"party_id": party.id, "legal_name": party.name, "country_code": party.country, "occurred_at": w.hours(0)})
		w.post(admin, "/v1/parties/"+party.id+"/activate", `"1"`, M{"evidence_ref": "registry extract", "occurred_at": w.hours(0)})
		revision := `"2"`
		if party.id == "airline-mu" {
			w.post(admin, "/v1/parties/airline-mu/identifiers", `"2"`, M{"type": "IATA_AIRLINE", "country": "ZZ", "value": "MU", "evidence_ref": "IATA directory"})
			w.post(admin, "/v1/parties/airline-mu/identifiers", `"3"`, M{"type": "IATA_AWB_PREFIX", "country": "ZZ", "value": "781", "evidence_ref": "IATA directory"})
			revision = `"4"`
		}
		w.post(admin, "/v1/parties/"+party.id+"/roles", revision, M{"legal_entity_id": "LE", "role_code": party.role, "valid_from": ts(w.At.Add(-time.Hour)),
			"evidence_ref": "contract", "occurred_at": w.hours(0)})
		if party.role == "SHIPPER" || party.role == "CONSIGNEE" {
			w.post(ops, "/v1/parties/"+party.id+"/addresses", `"0"`, M{"address_id": "HQ", "address": M{"short_code": "HQ", "purposes": []string{"OFFICE"},
				"name": party.name, "lines": []string{"1 Harbour Road"}, "city": map[string]string{"CN": "Shanghai", "US": "New York"}[party.country],
				"country_code": party.country}, "default_for": []string{"OFFICE"}})
		}
	}
	for _, house := range houses {
		w.plannedAirHouse(house, 1)
	}

	// PHY, BOOK, AIR: the consolidation; BK-L confirms 500 kg, 10 pieces and one PMC on the main deck; the movement
	w.post(ops, "/v1/consolidations", "", M{"consolidation_id": "C-L1", "mode": "AIR", "kind": "AIR_CONSOL", "operating_legal_entity_id": "LE",
		"origin": iataAt("PVG"), "destination": iataAt("JFK"), "planned_departure": ts(departs), "house_cut_off": ts(departs.Add(-12 * time.Hour)),
		"occurred_at": w.hours(8)})
	evidence := M{"sha256": strings.Repeat("6b", 32), "storage_id": "mail/BK-L.eml", "media_type": "message/rfc822", "captured_at": w.hours(9)}
	capacity := M{"pieces": 10, "gross_weight": kgm(500), "ulds": []M{{"type": "PMC", "count": 1, "deck": "MAIN_DECK", "max_gross_kg": 6800,
		"max_cargo_kg": 6680, "contour": "Q7", "basis": "主舱板位 B77F"}}}
	w.post(ops, "/v1/bookings", "", M{"booking_id": "BK-L", "kind": "AIR_CONSOL", "legal_entity_id": "LE", "carrier_party_id": "airline-mu", "consolidation_id": "C-L1",
		"request": M{"legs": []M{{"loading": iataAt("PVG"), "discharge": iataAt("JFK"), "flight": "MU587", "departure_date": departs.Format(time.DateOnly)}},
			"capacity": capacity}, "occurred_at": w.hours(9)})
	w.post(ops, "/v1/bookings/BK-L/sent", `"1"`, M{"channel": "CARRIER_PORTAL", "evidence": evidence, "occurred_at": w.hours(9)})
	w.post(ops, "/v1/bookings/BK-L/confirmation", `"2"`, M{"answer": M{"channel": "EMAIL", "evidence": evidence, "references": []M{{"type": "MAWB_NUMBER",
		"value": "781-12345675"}}}, "lines": []M{{"capacity": capacity, "legs": []M{airLeg("MU587", departs)}}}, "occurred_at": w.hours(10)})
	w.post(ops, "/v1/air-movements", "", M{"movement_id": "AM-L", "consolidation_id": "C-L1", "booking_id": "BK-L", "occurred_at": w.hours(10)})
	for i, house := range houses {
		w.oneStep(ops, "/v1/operations/attach-house", "OP-ATTACH-"+house.id, M{"consolidation_id": "C-L1", "shipment_id": house.id,
			"house_bill": fmt.Sprintf("SHL%07d", i+1), "occurred_at": w.hours(11)})
		w.receiveAir(wh, "L-"+house.id, house, 12)
	}
	w.post(ops, "/v1/consolidations/C-L1/load-units", "GET /v1/consolidations/C-L1", M{"kind": "ULD", "type_code": "PMC", "deck": "MAIN_DECK",
		"occurred_at": w.hours(12)})
	w.post(ops, "/v1/consolidations/C-L1/close", "GET /v1/consolidations/C-L1", M{"occurred_at": w.hours(13)})

	// the PMC built up with HL1 and completed; HL2 tendered loose
	origin := dig(w.get(ops, "/v1/consolidations/C-L1"), "current", "origin")
	x := "/v1/load-executions/X-L1"
	w.post(ops, "/v1/load-executions", "", M{"execution_id": "X-L1", "consolidation_id": "C-L1", "kind": "BUILD_UP", "facility": M{"location": origin,
		"code": "SHA-WH1"}, "load_unit_no": 1, "occurred_at": w.hours(14)})
	w.post(ops, x+"/start", `"1"`, M{"occurred_at": w.hours(14)})
	w.post(ops, x+"/loaded", "GET "+x, M{"lot_id": "L-HL1", "packs": 6, "evidence": evidenceAt("WMS", "BUILD-HL1", w.hours(14)), "occurred_at": w.hours(14)})
	w.post(ops, x+"/build-up/uld", "GET "+x, M{"uld_number": "PMC12345MU", "owner": "AIRLINE", "tare_kg": 110, "nets_kg": 15, "marked_max_gross_kg": 6800,
		"occurred_at": w.hours(14)})
	w.post(ops, x+"/build-up/checks", "GET "+x, M{"passed": true, "evidence": evidenceAt("WMS", "SVC-1", w.hours(14)), "occurred_at": w.hours(14)})
	w.post(ops, x+"/build-up/weighings", "GET "+x, M{"gross_kg": 425, "scale": "SHA-WH1 platform scale", "ticket": evidenceAt("SCALE-3", "WT-1", w.hours(14)),
		"occurred_at": w.hours(14)})
	w.post(ops, x+"/build-up/complete", "GET "+x, M{"contour_passed": true, "contour": "Q7", "position_pending": true, "tag_destination": "JFK",
		"tag": evidenceAt("PHOTO", "TAG-1", w.hours(14)), "occurred_at": w.hours(14)})
	tender := "/v1/load-executions/X-L2"
	w.post(ops, "/v1/load-executions", "", M{"execution_id": "X-L2", "consolidation_id": "C-L1", "kind": "TENDER", "facility": M{"location": origin,
		"code": "PVG-EASTERN"}, "occurred_at": w.hours(15)})
	w.post(ops, tender+"/start", `"1"`, M{"occurred_at": w.hours(15)})
	w.post(ops, tender+"/loaded", "GET "+tender, M{"lot_id": "L-HL2", "packs": 4, "evidence": evidenceAt("TRUCK-APP", "DLV-HL2", w.hours(15)),
		"occurred_at": w.hours(15)})

	// the load plan: read through BOOK and FUL, confirmed
	plan := "/v1/consolidations/C-L1/load-plans/BK-L"
	got := w.get(ops, plan)
	w.check("the plan reads BOOK's 500 kg and places 300 kg on the PMC and 200 kg loose", w.err == nil && number(got, "allowance_grams") == 500_000 &&
		number(got, "uld_grams") == 300_000 && number(got, "loose_grams") == 200_000 && number(got, "pieces") == 10 && got["confirmable"] == true &&
		len(got["blocks"].([]any)) == 0, "%v", got)
	confirmed := w.post(ops, plan+"/confirm", "", M{"occurred_at": w.hours(16)})
	w.check("confirmed as the first", number(confirmed, "item_no") == 1, "%v", confirmed)
	got = w.get(ops, plan)
	w.check("the confirmation holds", got["holds"] == true && number(got, "latest", "no") == 1, "%v", got)
	// V2.124: the PMC handed over and the loose tender closed behind the confirmation, the gate reading BOOK and FUL first
	w.post(ops, x+"/build-up/hand-over", "GET "+x, M{"evidence": evidenceAt("PVG-TERMINAL", "ULD-RCV-1", w.hours(17)), "occurred_at": w.hours(17)})
	w.post(ops, tender+"/close", "GET "+tender, M{"evidence": evidenceAt("PVG-TERMINAL", "JJD-1", w.hours(17)), "occurred_at": w.hours(17)})
	got = w.get(ops, plan)
	w.check("delivered as confirmed, the confirmation still holds", got["holds"] == true, "%v", got)
	handed := w.get(ops, x)
	w.check("the PMC handed over", len(dig(handed, "build_up", "hand_overs").([]any)) == 1, "%v", handed["build_up"])
	refused := w.send(ops, x+"/build-up/reopen", w.etag(ops, x), w.key(), M{"reason": "a carton is wet", "occurred_at": w.hours(18)})
	w.check("a PMC handed over is not reworked", refused.status == 422, "%d %v", refused.status, refused.body)
	// V2.130 (八.6, 八.6c 1): FUL takes PHY's evidence, the PMC with HL1's 6 cartons and HL2 loose; AIR's houses refreshed on
	// it, the master's gross is the cargo's (the PMC's 300 kg and HL2's 200 kg), the PMC listed apart with its tare and the
	// 425 kg weighed with it
	for _, h := range []string{"HL1", "HL2"} {
		w.post(ops, "/v1/shipments/"+h+"/load-evidence", "GET /v1/shipments/"+h, M{"occurred_at": w.hours(17)})
		w.post(ops, "/v1/air-movements/AM-L/house-waybills/"+h+"/refresh", "GET /v1/air-movements/AM-L", M{"occurred_at": w.hours(17)})
	}
	master := w.get(ops, "/v1/air-movements/AM-L")
	w.check("HL1 is on the PMC in AIR, HL2 loose", dig(houseOf(master, "HL1"), "ulds", 0, "number") == "PMC12345MU" &&
		number(houseOf(master, "HL1"), "ulds", 0, "house_pieces") == 6 && dig(houseOf(master, "HL2"), "ulds") == nil, "%v / %v", houseOf(master, "HL1"),
		houseOf(master, "HL2"))
	w.check("the master's gross is the cargo's, the PMC apart", number(master, "gross_weight", "amount") == 500_000 && number(master, "pieces") == 10 &&
		number(master, "ulds", 0, "tare_kg") == 110 && number(master, "ulds", 0, "gross_kg") == 425 && number(master, "ulds", 0, "cargo_kg") == 300 &&
		master["weights_held"] == nil, "%v", master)
	// V2.125: 2 cartons taken back from the PMC the airline holds, weighed at 100 kg; the airline re-weighs it at 325 kg
	// (200 kg of cargo, as expected); then it returns the PMC whole, which is reopened
	w.post(ops, x+"/unloaded", "GET "+x, M{"line_no": 1, "packs": 2, "reason": "OFFLOADED_BY_FORWARDER", "gross_weight": kgm(100),
		"evidence": evidenceAt("PVG-TERMINAL", "BACK-1", w.hours(18)), "occurred_at": w.hours(18)})
	stale := dig(w.get(ops, x), "build_up", "effective")
	w.check("the PMC's weighing no longer covers it", stale.(M)["covers"] == false && number(stale, "estimated_cargo_grams") == 200_000, "%v", stale)
	// V2.130 (八.6e 1; the review's H1): FUL has not taken PHY's evidence since the cartons came off, so the master is not
	// finalized on the PMC as AIR froze it
	held := w.send(ops, "/v1/air-movements/AM-L/finalize-doc-facts", w.etag(ops, "/v1/air-movements/AM-L"), w.key(), M{"occurred_at": w.hours(18)})
	w.check("the master waits for FUL to take PHY's evidence", held.status == 422 && strings.Contains(fmt.Sprint(held.body), "is behind PHY's"), "%d %v",
		held.status, held.body)
	w.post(ops, x+"/build-up/reweighings", "GET "+x, M{"gross_kg": 325, "weighed_by": "AIRLINE", "evidence": evidenceAt("MU-CARGO", "RWG-1", w.hours(19)),
		"occurred_at": w.hours(19)})
	effective := dig(w.get(ops, x), "build_up", "effective")
	w.check("the airline's re-weighing is its weight", effective.(M)["covers"] == true && number(effective, "reweighing_no") == 1 &&
		number(effective, "cargo_kg") == 200, "%v", effective)
	// V2.132 (八.10, the audit's check 13): the master computed again on the re-weighing: FUL takes PHY's evidence, AIR
	// refreshes HL1; the PMC's 325 kg weighed is 200 kg of cargo and 200 kg chargeable, the master's gross 400 kg with HL2's
	w.post(ops, "/v1/shipments/HL1/load-evidence", "GET /v1/shipments/HL1", M{"occurred_at": w.hours(19)})
	w.post(ops, "/v1/air-movements/AM-L/house-waybills/HL1/refresh", "GET /v1/air-movements/AM-L", M{"occurred_at": w.hours(19)})
	again := w.get(ops, "/v1/air-movements/AM-L")
	w.check("the master on the re-weighing: the PMC 325 kg weighed, 200 kg of cargo and chargeable; the master 400 kg, 8 pieces",
		number(again, "ulds", 0, "gross_kg") == 325 && number(again, "ulds", 0, "cargo_kg") == 200 && number(again, "ulds", 0, "chargeable_kg") == 200 &&
			number(again, "gross_weight", "amount") == 400_000 && number(again, "pieces") == 8 && again["weights_held"] == nil, "%v", again)
	got = w.get(ops, plan)
	w.check("the confirmation no longer holds, the 2 cartons waiting", got["holds"] == false && got["confirmable"] == false, "%v", got)
	// V2.132 (八.10, the audit's check 15): the airline reports the PMC offloaded for the master, naming no house
	w.carrier("X-L1", "OFFLOADED", "", 4, w.flight("MU587", departs), 20)
	openOffloads := func() (n int) {
		for _, d := range items(w.get(ops, "/v1/discrepancies?consolidation_id=C-L1"), "items") {
			if dig(d, "kind") == "OFFLOADED" && (dig(d, "shipment_id") == nil || dig(d, "shipment_id") == "") {
				n++
			}
		}
		return n
	}
	w.check("the airline's offload of the PMC is open, naming no house", openOffloads() == 1, "%d open: %v", openOffloads(), w.get(ops, "/v1/discrepancies?consolidation_id=C-L1"))
	w.post(ops, x+"/build-up/take-back", "GET "+x, M{"reason": "the flight is cancelled", "evidence": evidenceAt("PVG-TERMINAL", "RET-1", w.hours(20)),
		"occurred_at": w.hours(20)})
	returned := w.get(ops, x)
	w.check("the PMC returned is reopened", returned["state"] == "LOADING" && len(dig(returned, "build_up", "take_backs").([]any)) == 1, "%v",
		returned["build_up"])
	// V2.126 (八.7): HL1's 2 cartons taken back from the PMC are re-planned in one step on another consolidation, C-L2; the
	// take-back is the evidence (no airline offload was reported). HL1 keeps the 4 still on the PMC.
	w.post(ops, "/v1/consolidations", "", M{"consolidation_id": "C-L2", "mode": "AIR", "kind": "AIR_CONSOL", "operating_legal_entity_id": "LE",
		"origin": iataAt("PVG"), "destination": iataAt("JFK"), "planned_departure": ts(departs.Add(24 * time.Hour)),
		"house_cut_off": ts(departs.Add(12 * time.Hour)), "occurred_at": w.hours(21)})
	op := w.oneStep(ops, "/v1/operations/replan-offloaded", "OP-REPLAN-HL1", M{"shipment_id": "HL1", "obligation_id": "OB-HL1", "obligation_version": 1,
		"packs": 4, "gross_weight": kgm(200), "new_shipment_id": "HL1-2", "rest_packs": 2, "rest_gross_weight": kgm(100), "to_consolidation_id": "C-L2",
		"reason": "2 cartons taken back from the PMC go on another master", "occurred_at": w.hours(21),
		// V2.128 (八.7c): received, they move to HL1-2's lot under new labels, weighed
		"received_packs_moving": 2, "from_lot_id": "L-HL1", "new_lot_id": "L-HL1-2", "label_reference": "LBL-HL1-2",
		"label_evidence": evidenceAt("WMS", "RELABEL-HL1-2", w.hours(21)),
		"weighing":       M{"gross_weight": kgm(98), "method": "SCALE", "evidence": evidenceAt("WMS", "WEIGH-HL1-2", w.hours(21))}})
	w.check("the 2 cartons re-planned in one step", dig(op, "state") == "DONE", "%v at step %v", dig(op, "state"), dig(op, "next_step"))
	w.check("the airline's offload of the PMC, naming no house, is accepted with HL1's re-plan", openOffloads() == 0, "%d open", openOffloads())
	src, moved2 := w.get(ops, "/v1/cargo-lots/L-HL1"), w.get(ops, "/v1/cargo-lots/L-HL1-2")
	measures := items(src, "measurements")
	w.check("the 2 cartons move to L-HL1-2, weighed, not received again (八.7c)", number(src, "received_packs") == 6 && number(src, "held_packs") == 4 &&
		number(moved2, "held_packs") == 2 && dig(moved2, "lines", 0, "transfer_from_lot_id") == "L-HL1" &&
		number(moved2, "measurements", 0, "gross_weight", "amount") == 98 && len(measures) > 0 && dig(measures[len(measures)-1], "method") == "DERIVED" &&
		dig(moved2, "screening") == dig(src, "screening"), "%v / %v", src, moved2)
	hl1 := w.get(ops, "/v1/shipments/HL1/consol-membership")
	w.check("HL1 keeps the 4 on the PMC in C-L1", dig(hl1, "consolidation", "consolidation_id") == "C-L1" && number(hl1, "entry", "packs") == 4, "%v", hl1)
	hl12 := w.get(ops, "/v1/shipments/HL1-2/consol-membership")
	w.check("HL1-2, the 2 cartons, is in C-L2", dig(hl12, "consolidation", "consolidation_id") == "C-L2" && number(hl12, "entry", "packs") == 2, "%v", hl12)
	// the PMC broken down (八.7a): HL1's other 4 cartons come off it as taken back, and HL1, nothing of it loaded any more,
	// moves whole to C-L2 in one step; its HAWB leaves AM-L
	w.post(ops, x+"/unloaded", "GET "+x, M{"line_no": 1, "packs": 4, "reason": "OFFLOADED_BY_FORWARDER", "gross_weight": kgm(200),
		"evidence": evidenceAt("PVG-TERMINAL", "BACK-2", w.hours(22)), "occurred_at": w.hours(22)})
	moved := w.oneStep(ops, "/v1/operations/change-consolidation", "OP-MOVE-HL1", M{"consolidation_id": "C-L1", "to_consolidation_id": "C-L2",
		"shipment_id": "HL1", "reason": "SPACE_SHORTAGE", "reason_text": "the PMC is broken down; HL1 goes on the next master", "occurred_at": w.hours(22)})
	hl1 = w.get(ops, "/v1/shipments/HL1/consol-membership")
	w.check("HL1 moved whole to C-L2 once all its cartons came off the PMC", dig(moved, "state") == "DONE" &&
		dig(hl1, "consolidation", "consolidation_id") == "C-L2" && houseOf(w.get(ops, "/v1/air-movements/AM-L"), "HL1") == nil, "%v at %v; %v", dig(moved, "state"),
		dig(moved, "next_step"), hl1)
	// V2.127 (八.7a): C-L1 gets a second booking, BK-L2; one of HL2's loose cartons, delivered, is taken back from the
	// tender and split off in one step as HL2-2, staying in C-L1 on BK-L2's line, under AM-L with a HAWB of its own
	capacity2 := M{"pieces": 2, "gross_weight": kgm(100)}
	w.post(ops, "/v1/bookings", "", M{"booking_id": "BK-L2", "kind": "AIR_CONSOL", "legal_entity_id": "LE", "carrier_party_id": "airline-mu",
		"consolidation_id": "C-L1", "request": M{"legs": []M{{"loading": iataAt("PVG"), "discharge": iataAt("JFK"), "flight": "MU587",
			"departure_date": departs.Format(time.DateOnly)}}, "capacity": capacity2}, "occurred_at": w.hours(22)})
	w.post(ops, "/v1/bookings/BK-L2/sent", `"1"`, M{"channel": "CARRIER_PORTAL", "evidence": evidence, "occurred_at": w.hours(22)})
	// AIR keeps one MAWB per consolidation: the second booking is capacity under the same MAWB (two MAWBs per
	// consolidation is V2.128's question)
	w.post(ops, "/v1/bookings/BK-L2/confirmation", `"2"`, M{"answer": M{"channel": "EMAIL", "evidence": evidence, "references": []M{{"type": "MAWB_NUMBER",
		"value": "781-12345675"}}}, "lines": []M{{"capacity": capacity2,
		"legs": []M{airLeg("MU587", departs)}}}, "occurred_at": w.hours(22)})
	// V2.129 (八.6a): the master links BK-L2 too, under the same MAWB
	w.post(ops, "/v1/air-movements/AM-L/link-carrier-booking", "GET /v1/air-movements/AM-L", M{"booking_id": "BK-L2", "occurred_at": w.hours(22)})
	am := w.get(ops, "/v1/air-movements/AM-L")
	w.check("AM-L links BK-L and BK-L2 under one MAWB", fmt.Sprint(am["bookings"]) == "[BK-L BK-L2]", "%v", am["bookings"])
	w.post(ops, tender+"/unloaded", "GET "+tender, M{"line_no": 1, "packs": 1, "reason": "OFFLOADED_BY_FORWARDER",
		"evidence": evidenceAt("PVG-TERMINAL", "BACK-HL2", w.hours(23)), "occurred_at": w.hours(23)})
	w.post(ops, "/v1/hawb-series/LE", "", M{"template": "SHL{seq:7}", "first_number": 10, "occurred_at": w.hours(23)}) // the new house's number
	split := w.oneStep(ops, "/v1/operations/replan-offloaded", "OP-SPLIT-HL2", M{"shipment_id": "HL2", "obligation_id": "OB-HL2", "obligation_version": 1,
		"packs": 3, "gross_weight": kgm(150), "new_shipment_id": "HL2-2", "rest_packs": 1, "rest_gross_weight": kgm(50), "to_consolidation_id": "C-L1",
		"to_booking_id": "BK-L2", "to_capacity_line": 1, "reason": "1 carton taken back goes on BK-L2", "occurred_at": w.hours(23),
		"received_packs_moving": 1, "from_lot_id": "L-HL2", "new_lot_id": "L-HL2-2", "label_reference": "LBL-HL2-2",
		"label_evidence": evidenceAt("WMS", "RELABEL-HL2-2", w.hours(23)),
		"weighing":       M{"gross_weight": kgm(51), "method": "SCALE", "evidence": evidenceAt("WMS", "WEIGH-HL2-2", w.hours(23))}})
	w.check("1 carton split off in one step", dig(split, "state") == "DONE", "%v at step %v", dig(split, "state"), dig(split, "next_step"))
	// V2.136 (SP-L2): FUL's record of the split names the booking its rest is linked to, the consolidation being the same
	w.check("the split's record names BK-L2, no other consolidation", dig(split, "to_booking_id") == "BK-L2" && (dig(split, "to_consolidation_id") == nil || dig(split, "to_consolidation_id") == ""),
		"%v / %v", dig(split, "to_booking_id"), dig(split, "to_consolidation_id"))
	hl22 := w.get(ops, "/v1/shipments/HL2-2/consol-membership")
	w.check("HL2-2 stays in C-L1, split from HL2", dig(hl22, "consolidation", "consolidation_id") == "C-L1" && number(hl22, "entry", "packs") == 1 &&
		dig(hl22, "entry", "split_from_shipment_id") == "HL2", "%v", hl22)
	x22 := w.get(ops, "/v1/shipments/HL2-2/execution")
	links, _ := x22["links"].([]any)
	w.check("HL2-2 is linked to BK-L2's line", len(links) > 0 && dig(links[len(links)-1], "booking_id") == "BK-L2", "%v", x22["links"])
	w.check("HL2-2 has a HAWB of its own under AM-L, on BK-L2's line", dig(houseOf(w.get(ops, "/v1/air-movements/AM-L"), "HL2-2"), "hawb") != nil &&
		dig(houseOf(w.get(ops, "/v1/air-movements/AM-L"), "HL2-2"), "booking_id") == "BK-L2", "%v", houseOf(w.get(ops, "/v1/air-movements/AM-L"), "HL2-2"))
	// the review of V2.127 (M3): the carrier changes BK-L; its houses follow it, HL2-2 stays on BK-L2
	followed := w.oneStep(ops, "/v1/operations/follow-booking-change", "OP-BK-L-CHANGE", M{"booking_id": "BK-L", "reason": "SCHEDULE_CHANGE",
		"answer": M{"channel": "EMAIL", "evidence": evidence}, "lines": []M{{"capacity": capacity, "legs": []M{airLeg("MU587", departs)}}},
		"occurred_at": w.hours(24)})
	x22 = w.get(ops, "/v1/shipments/HL2-2/execution")
	links, _ = x22["links"].([]any)
	w.check("BK-L's change leaves HL2-2 on BK-L2", dig(followed, "state") == "DONE" && dig(links[len(links)-1], "booking_id") == "BK-L2", "%v at %v, %v",
		dig(followed, "state"), dig(followed, "next_step"), x22["links"])
	if err := w.Done(); err != nil {
		t.Fatal(err)
	}
}
