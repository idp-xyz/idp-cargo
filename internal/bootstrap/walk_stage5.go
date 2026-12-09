package bootstrap

import (
	"fmt"
	"strings"
	"time"
)

// Stage5 are the owner's stage 5 scenarios that walk through the API alone (验收标准_阶段5_打板与ULD.md 六, as 八
// decided them), each in a tenant of its own; the trial environment runs them (cargo-api -walk-stage5).
var Stage5 = []Stage4Walk{
	{"s1-uld-and-costs", (*Walk).stage5Scenario1},
}

// receiveMeasured receives a house's cartons counted, weighed with their volume (a part's chargeable weight needs it, 验收标准
// 八.10a 2) and screened.
func (w *Walk) receiveMeasured(wh, lot string, h airHouse, cubicCm int64, hour int) {
	origin := dig(w.get(w.as("otto", "ops"), "/v1/consolidations/"+h.consolidation), "current", "origin")
	path := "/v1/cargo-lots/" + lot
	w.post(wh, path+"/receipts", `"0"`, M{"shipment_id": h.id, "facility": M{"location": origin, "code": "SHA-WH1"}, "packs": h.packs, "package_type": "CT",
		"condition": "GOOD", "evidence": evidenceAt("WMS", "GRN-"+lot, w.hours(hour)), "occurred_at": w.hours(hour)})
	w.post(wh, path+"/measurements", `"1"`, M{"gross_weight": kgm(h.kg), "volume": M{"unit": "CMQ", "amount": cubicCm}, "method": "SCALE",
		"evidence": evidenceAt("SCALE-3", "W-"+lot, w.hours(hour)), "occurred_at": w.hours(hour)})
	w.post(wh, path+"/screenings", `"2"`, M{"outcome": "PASSED", "screener": "PVG cargo security station", "method": "XRAY", "reference": "AQ-" + lot,
		"evidence": evidenceAt("PVG-SECURITY", "AQ-"+lot, w.hours(hour)), "occurred_at": w.hours(hour)})
	w.post(wh, path+"/complete", `"3"`, M{"occurred_at": w.hours(hour)})
}

// stage5Org sets up the forwarder LE, its customers, shipper and consignee, and the airline MU with its codes.
func (w *Walk) stage5Org() {
	admin, ops := w.as("ada", "admin"), w.as("otto", "ops")
	w.post(admin, "/v1/legal-entities", "", M{"legal_entity_id": "LE", "registered_name": "上海货代有限公司", "jurisdiction": "CN", "evidence_ref": "licence",
		"occurred_at": w.hours(0)})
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
		w.post(admin, "/v1/parties/"+party.id+"/roles", revision, M{"legal_entity_id": "LE", "role_code": party.role,
			"valid_from": w.At.Add(-time.Hour).Format(time.RFC3339), "evidence_ref": "contract", "occurred_at": w.hours(0)})
		if party.role == "SHIPPER" || party.role == "CONSIGNEE" {
			w.post(ops, "/v1/parties/"+party.id+"/addresses", `"0"`, M{"address_id": "HQ", "address": M{"short_code": "HQ", "purposes": []string{"OFFICE"},
				"name": party.name, "lines": []string{"1 Harbour Road"}, "city": map[string]string{"CN": "Shanghai", "US": "New York"}[party.country],
				"country_code": party.country}, "default_for": []string{"OFFICE"}})
		}
	}
}

// Scenario 1 (六 场景 1, with 八.6c 1 and 八.8): C-U1 books one PMC and loose cargo. HU1's 8 cartons (400 kg) and HU2's
// 6 (300 kg) are built on PMC12345MU, its tare 110 kg by its number and nets 15 kg, weighed at 825 kg; HU3's 3 cartons
// (150 kg) go loose. The PMC is handed over, the loose tender closed. The master's gross is the cargo's, 850 kg, the PMC
// listed apart with its tare and the 825 kg weighed with it; the airline's BUP freight of 2,400 on the PMC goes to HU1
// and HU2 by chargeable weight (1,371.43 and 1,028.57), its loose freight of 600 to HU3 alone.
func (w *Walk) stage5Scenario1() {
	ops, wh, fin := w.as("otto", "ops"), w.as("walt", "warehouse"), w.as("finn", "finance")
	departs := w.departs()
	houses := []airHouse{{"HU1", "party-a", 8, 400, 900_000, 48 * time.Hour, "C-U1"}, {"HU2", "party-b", 6, 300, 700_000, 48 * time.Hour, "C-U1"},
		{"HU3", "party-a", 3, 150, 400_000, 48 * time.Hour, "C-U1"}}
	w.stage5Org()
	for _, h := range houses {
		w.plannedAirHouse(h, 1)
	}

	// the consolidation, BK-U1's confirmation of one PMC and 850 kg, the movement, the houses received
	w.post(ops, "/v1/consolidations", "", M{"consolidation_id": "C-U1", "mode": "AIR", "kind": "AIR_CONSOL", "operating_legal_entity_id": "LE",
		"origin": iataAt("PVG"), "destination": iataAt("JFK"), "planned_departure": departs.Format(time.RFC3339),
		"house_cut_off": departs.Add(-12 * time.Hour).Format(time.RFC3339), "occurred_at": w.hours(8)})
	evidence := M{"sha256": strings.Repeat("7c", 32), "storage_id": "mail/BK-U1.eml", "media_type": "message/rfc822", "captured_at": w.hours(9)}
	capacity := M{"pieces": 17, "gross_weight": kgm(850), "ulds": []M{{"type": "PMC", "count": 1, "deck": "MAIN_DECK", "max_gross_kg": 6800,
		"max_cargo_kg": 6680, "contour": "Q7", "basis": "主舱板位 B77F"}}}
	w.post(ops, "/v1/bookings", "", M{"booking_id": "BK-U1", "kind": "AIR_CONSOL", "legal_entity_id": "LE", "carrier_party_id": "airline-mu",
		"consolidation_id": "C-U1", "request": M{"legs": []M{{"loading": iataAt("PVG"), "discharge": iataAt("JFK"), "flight": "MU587",
			"departure_date": departs.Format(time.DateOnly)}}, "capacity": capacity}, "occurred_at": w.hours(9)})
	w.post(ops, "/v1/bookings/BK-U1/sent", `"1"`, M{"channel": "CARRIER_PORTAL", "evidence": evidence, "occurred_at": w.hours(9)})
	w.post(ops, "/v1/bookings/BK-U1/confirmation", `"2"`, M{"answer": M{"channel": "EMAIL", "evidence": evidence, "references": []M{{"type": "MAWB_NUMBER",
		"value": "781-12345675"}}}, "lines": []M{{"capacity": capacity, "legs": []M{airLeg("MU587", departs)}}}, "occurred_at": w.hours(10)})
	w.post(ops, "/v1/air-movements", "", M{"movement_id": "AM-U1", "consolidation_id": "C-U1", "booking_id": "BK-U1", "occurred_at": w.hours(10)})
	for i, h := range houses {
		w.oneStep(ops, "/v1/operations/attach-house", "OP-ATTACH-"+h.id, M{"consolidation_id": "C-U1", "shipment_id": h.id,
			"house_bill": fmt.Sprintf("SHU%07d", i+1), "occurred_at": w.hours(11)})
		w.receiveMeasured(wh, "L-"+h.id, h, []int64{1_200_000, 900_000, 600_000}[i], 12)
	}
	w.post(ops, "/v1/consolidations/C-U1/load-units", "GET /v1/consolidations/C-U1", M{"kind": "ULD", "type_code": "PMC", "deck": "MAIN_DECK",
		"occurred_at": w.hours(12)})
	w.post(ops, "/v1/consolidations/C-U1/close", "GET /v1/consolidations/C-U1", M{"occurred_at": w.hours(13)})

	// the PMC built up with HU1 and HU2, weighed and completed; HU3 tendered loose; the load plan confirmed
	origin := dig(w.get(ops, "/v1/consolidations/C-U1"), "current", "origin")
	x := "/v1/load-executions/X-U1"
	w.post(ops, "/v1/load-executions", "", M{"execution_id": "X-U1", "consolidation_id": "C-U1", "kind": "BUILD_UP", "facility": M{"location": origin,
		"code": "SHA-WH1"}, "load_unit_no": 1, "occurred_at": w.hours(14)})
	w.post(ops, x+"/start", `"1"`, M{"occurred_at": w.hours(14)})
	for _, h := range houses[:2] {
		w.post(ops, x+"/loaded", "GET "+x, M{"lot_id": "L-" + h.id, "packs": h.packs, "evidence": evidenceAt("WMS", "BUILD-"+h.id, w.hours(14)),
			"occurred_at": w.hours(14)})
	}
	w.post(ops, x+"/build-up/uld", "GET "+x, M{"uld_number": "PMC12345MU", "owner": "AIRLINE", "tare_kg": 110, "nets_kg": 15, "marked_max_gross_kg": 6800,
		"occurred_at": w.hours(14)})
	w.post(ops, x+"/build-up/checks", "GET "+x, M{"passed": true, "evidence": evidenceAt("WMS", "SVC-U1", w.hours(14)), "occurred_at": w.hours(14)})
	w.post(ops, x+"/build-up/weighings", "GET "+x, M{"gross_kg": 825, "scale": "SHA-WH1 platform scale", "ticket": evidenceAt("SCALE-3", "WT-U1", w.hours(14)),
		"occurred_at": w.hours(14)})
	w.post(ops, x+"/build-up/complete", "GET "+x, M{"contour_passed": true, "contour": "Q7", "position_pending": true, "tag_destination": "JFK",
		"tag": evidenceAt("PHOTO", "TAG-U1", w.hours(14)), "occurred_at": w.hours(14)})
	built := w.get(ops, x)
	w.check("PMC12345MU 完成打板：实称 825 千克，货重 700 千克（825 − 自重 110 − 网具 15）", number(built, "build_up", "completions", 0, "gross_kg") == 825 &&
		number(built, "build_up", "completions", 0, "cargo_kg") == 700, "%v", built["build_up"])
	tender := "/v1/load-executions/X-U2"
	w.post(ops, "/v1/load-executions", "", M{"execution_id": "X-U2", "consolidation_id": "C-U1", "kind": "TENDER", "facility": M{"location": origin,
		"code": "PVG-EASTERN"}, "occurred_at": w.hours(15)})
	w.post(ops, tender+"/start", `"1"`, M{"occurred_at": w.hours(15)})
	w.post(ops, tender+"/loaded", "GET "+tender, M{"lot_id": "L-HU3", "packs": 3, "evidence": evidenceAt("TRUCK-APP", "DLV-HU3", w.hours(15)),
		"occurred_at": w.hours(15)})
	plan := "/v1/consolidations/C-U1/load-plans/BK-U1"
	got := w.get(ops, plan)
	w.check("订舱装载计划：板上 700 千克、散货 150 千克，对订舱 850 千克，可以确认", number(got, "uld_grams") == 700_000 && number(got, "loose_grams") == 150_000 &&
		got["confirmable"] == true, "%v", got)
	w.post(ops, plan+"/confirm", "", M{"occurred_at": w.hours(16)})
	w.post(ops, x+"/build-up/hand-over", "GET "+x, M{"evidence": evidenceAt("PVG-TERMINAL", "ULD-RCV-U1", w.hours(17)), "occurred_at": w.hours(17)})
	w.post(ops, tender+"/close", "GET "+tender, M{"evidence": evidenceAt("PVG-TERMINAL", "JJD-U1", w.hours(17)), "occurred_at": w.hours(17)})

	// the master: FUL takes PHY's evidence, AIR's houses are refreshed on it
	for _, h := range houses {
		w.post(ops, "/v1/shipments/"+h.id+"/load-evidence", "GET /v1/shipments/"+h.id, M{"occurred_at": w.hours(18)})
		w.post(ops, "/v1/air-movements/AM-U1/house-waybills/"+h.id+"/refresh", "GET /v1/air-movements/AM-U1", M{"occurred_at": w.hours(18)})
	}
	master := w.get(ops, "/v1/air-movements/AM-U1")
	w.check("主单毛重只算货 850 千克（八.6c 1），PMC12345MU 另列自重 110、实称 825，17 件", number(master, "gross_weight", "amount") == 850_000 &&
		number(master, "pieces") == 17 && dig(master, "ulds", 0, "number") == "PMC12345MU" && number(master, "ulds", 0, "tare_kg") == 110 &&
		number(master, "ulds", 0, "gross_kg") == 825 && master["weights_held"] == nil, "%v", master)

	// FIN: the jobs, the pool, the PMC's BUP freight and the loose freight
	w.post(fin, "/v1/fin/legal-entities/LE/policy", "", M{"functional_currency": "CNY", "book_code": "MAIN", "occurred_at": w.hours(10)})
	for _, h := range houses {
		w.job(h.id, h.customer, h.revenue, 19)
	}
	pool := "/v1/fin/pools/P-U1"
	w.post(fin, "/v1/fin/pools", "", M{"pool_id": "P-U1", "consolidation_id": "C-U1", "occurred_at": w.hours(19)})
	w.post(fin, pool+"/costs", "GET "+pool, M{"charge_code": "AIR_FREIGHT", "description": "the airline's BUP freight of PMC12345MU", "method": "CHARGEABLE",
		"load_unit_no": 1, "cost": M{"party_id": "airline-mu", "amount": jcny(240_000)}, "reason": "the airline's BUP rate", "occurred_at": w.hours(19)})
	w.post(fin, pool+"/costs", "GET "+pool, M{"charge_code": "AIR_FREIGHT", "description": "the airline's loose freight", "method": "GROSS_WEIGHT",
		"loose": true, "cost": M{"party_id": "airline-mu", "amount": jcny(60_000)}, "reason": "the airline's loose rate", "occurred_at": w.hours(19)})
	w.apportion("P-U1", 1, nil, 20)
	w.apportion("P-U1", 2, nil, 20)
	for _, c := range []struct {
		h    string
		want int64
	}{{"HU1", 137_143}, {"HU2", 102_857}, {"HU3", 60_000}} {
		h, want := c.h, c.want
		p := w.get(fin, "/v1/fin/jobs/JOB-"+h+"/profit")
		w.check(fmt.Sprintf("%s 分到的成本 %s（板费按板上计费重 400 : 300，散货费只给散货）", h, yuan(want)), minor(p, "pool_cost") == want, "%s", yuan(minor(p, "pool_cost")))
	}
	// 八.8 3: the PMC's line, apportioned, keeps its ULD
	w.refused("板费分摊之后不能改成整票费用", fin, pool+"/costs/1/revise", "GET "+pool, M{"expected_version": 1, "value": M{"amount": jcny(240_000)},
		"reason": "to close the pool", "move_to_load_unit": true, "load_unit_no": 0, "occurred_at": w.hours(21)}, 422)
}
