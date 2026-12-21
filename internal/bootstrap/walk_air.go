package bootstrap

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// The owner's air consolidations of stage 4 (验收标准_阶段4_执行中的异常.md, scenarios 1, 2 and 4), built through the
// API: C-A1, Pudong to New York on the first day under MAWB 781-12345675 (BK-1: 10 pieces, 500 kg), with HA1 (6
// cartons, 300 kg, revenue 9,000) and HA2 (4 cartons, 200 kg, revenue 6,000), its air freight of 10,000 by weight; C-A2
// on the second day under MAWB 781-23456786 (BK-2: 20 pieces, 1,000 kg) with HB1 (300 kg), its air freight of 9,600.
// HA1's customer agreed to depart within 48 hours of the first day, HA2's within 12.

type airHouse struct {
	id, customer  string
	packs, kg     int64
	revenue       int64 // minor units
	until         time.Duration
	consolidation string
}

var airHouses = []airHouse{
	{"HA1", "party-a", 6, 300, 900_000, 48 * time.Hour, "C-A1"},
	{"HA2", "party-b", 4, 200, 600_000, 12 * time.Hour, "C-A1"},
	{"HB1", "party-c", 6, 300, 900_000, 72 * time.Hour, "C-A2"},
}

// the late house of scenario 4, attached to C-A2 once the capacity was cut
var lateHouse = airHouse{"HC1", "party-d", 2, 100, 300_000, 72 * time.Hour, "C-A2"}

// departs is the first day's flight; C-A2's is a day later.
func (w *Walk) departs() time.Time { return w.At.Add(78 * time.Hour) }

func (w *Walk) flight(number string, etd time.Time) string {
	return number + "/" + strings.ToUpper(etd.UTC().Format("02Jan"))
}

// oneStep sends a one-step operation under its id and answers its record; the walk stops unless it is answered.
func (w *Walk) oneStep(tok, path, id string, body M) map[string]any {
	r := w.send(tok, path, "", id, body)
	if w.err == nil && r.status != 200 {
		w.fail(fmt.Errorf("walk: POST %s (%s): %d %v", path, id, r.status, r.body))
	}
	return r.body
}

// airWorld builds C-A1 and C-A2 with their houses, bookings, movements, HAWBs, the lots of C-A1 and FIN's jobs and
// pools. With series, the HAWBs are drawn from the legal entity's series; without, they are given (SHA0000001…) and
// the legal entity has no series yet.
func (w *Walk) airWorld(series bool, houses ...airHouse) {
	admin, ops, wh, fin := w.as("ada", "admin"), w.as("otto", "ops"), w.as("walt", "warehouse"), w.as("finn", "finance")
	departs := w.departs()
	ts := func(t time.Time) string { return t.Format(time.RFC3339) }

	// ORG: the forwarder, its customers, the shipper, the consignee, the airline with its codes
	w.post(admin, "/v1/legal-entities", "", M{"legal_entity_id": "LE", "registered_name": "上海货代有限公司", "jurisdiction": "CN", "evidence_ref": "licence", "occurred_at": w.hours(0)})
	w.post(admin, "/v1/legal-entities/LE/verify", `"1"`, M{"occurred_at": w.hours(0)})
	parties := []struct{ id, name, country, role string }{{"shipper-co", "Shanghai Shipper Co", "CN", "SHIPPER"},
		{"consignee-us", "New York Consignee Inc", "US", "CONSIGNEE"}, {"airline-mu", "China Eastern Airlines", "CN", "CARRIER"}}
	for _, h := range append(slices.Clone(houses), lateHouse) { // a copy: houses may be a slice of airHouses, which an append would overwrite
		parties = append(parties, struct{ id, name, country, role string }{h.customer, "Customer of " + h.id, "CN", "CUSTOMER"})
	}
	for _, p := range parties {
		w.post(admin, "/v1/parties", "", M{"party_id": p.id, "legal_name": p.name, "country_code": p.country, "occurred_at": w.hours(0)})
		w.post(admin, "/v1/parties/"+p.id+"/activate", `"1"`, M{"evidence_ref": "registry extract", "occurred_at": w.hours(0)})
		revision := `"2"`
		if p.id == "airline-mu" {
			w.post(admin, "/v1/parties/airline-mu/identifiers", `"2"`, M{"type": "IATA_AIRLINE", "country": "ZZ", "value": "MU", "evidence_ref": "IATA directory"})
			w.post(admin, "/v1/parties/airline-mu/identifiers", `"3"`, M{"type": "IATA_AWB_PREFIX", "country": "ZZ", "value": "781", "evidence_ref": "IATA directory"})
			revision = `"4"`
		}
		w.post(admin, "/v1/parties/"+p.id+"/roles", revision, M{"legal_entity_id": "LE", "role_code": p.role, "valid_from": ts(w.At.Add(-time.Hour)), "evidence_ref": "contract",
			"occurred_at": w.hours(0)})
		if p.role == "SHIPPER" || p.role == "CONSIGNEE" {
			purposes := []string{"OFFICE"}
			if len(w.movement) > 0 { // an order that starts or ends at a door needs the door: the shipper's pick-up, the consignee's delivery address
				purposes = append(purposes, map[string]string{"SHIPPER": "PICKUP", "CONSIGNEE": "DELIVERY"}[p.role])
			}
			w.post(ops, "/v1/parties/"+p.id+"/addresses", `"0"`, M{"address_id": "HQ", "address": M{"short_code": "HQ", "purposes": purposes, "name": p.name,
				"lines": []string{"1 Harbour Road"}, "city": map[string]string{"CN": "Shanghai", "US": "New York"}[p.country], "country_code": p.country},
				"default_for": purposes})
		}
	}

	// RATE, COM, FUL: a quote, an order and a shipment for each house, its departure window as its customer agreed
	for _, h := range houses {
		w.plannedAirHouse(h, 1)
	}

	// PHY, BOOK, AIR: the consolidations, the airline's bookings and MAWBs, the movements
	for _, c := range []struct {
		id, booking, movement, flight, mawb string
		etd                                 time.Time
		pieces, kg                          int64
	}{{"C-A1", "BK-1", "AM-1", "MU587", "781-12345675", departs, 10, 500}, {"C-A2", "BK-2", "AM-2", "MU589", "781-23456786", departs.Add(24 * time.Hour), 20, 1000}} {
		w.post(ops, "/v1/consolidations", "", M{"consolidation_id": c.id, "mode": "AIR", "kind": "AIR_CONSOL", "operating_legal_entity_id": "LE", "origin": iataAt("PVG"),
			"destination": iataAt("JFK"), "planned_departure": ts(c.etd), "house_cut_off": ts(c.etd.Add(-12 * time.Hour)), "occurred_at": w.hours(8)})
		evidence := M{"sha256": strings.Repeat("6b", 32), "storage_id": "mail/" + c.booking + ".eml", "media_type": "message/rfc822", "captured_at": w.hours(9)}
		asked, legs := []M{{"loading": iataAt("PVG"), "discharge": iataAt("JFK"), "flight": c.flight, "departure_date": c.etd.Format(time.DateOnly)}}, []M{airLeg(c.flight, c.etd)}
		if t := w.transit; len(t) == 3 && c.id == "C-A1" { // through the transit point: the first flight there, the onward flight the same day
			onward := c.etd.Add(5 * time.Hour)
			asked = []M{{"loading": iataAt("PVG"), "discharge": iataAt(t[1]), "flight": t[0], "departure_date": c.etd.Format(time.DateOnly)},
				{"loading": iataAt(t[1]), "discharge": iataAt("JFK"), "flight": t[2], "departure_date": onward.Format(time.DateOnly)}}
			legs = []M{{"loading": iataAt("PVG"), "discharge": iataAt(t[1]), "flight": t[0], "etd": ts(c.etd), "eta": ts(c.etd.Add(2 * time.Hour))},
				{"loading": iataAt(t[1]), "discharge": iataAt("JFK"), "flight": t[2], "etd": ts(onward), "eta": ts(onward.Add(13 * time.Hour))}}
		}
		w.post(ops, "/v1/bookings", "", M{"booking_id": c.booking, "kind": "AIR_CONSOL", "legal_entity_id": "LE", "carrier_party_id": "airline-mu", "consolidation_id": c.id,
			"request": M{"legs": asked,
				"capacity": M{"pieces": c.pieces, "gross_weight": kgm(c.kg)}}, "occurred_at": w.hours(9)})
		w.post(ops, "/v1/bookings/"+c.booking+"/sent", `"1"`, M{"channel": "CARRIER_PORTAL", "evidence": evidence, "occurred_at": w.hours(9)})
		w.post(ops, "/v1/bookings/"+c.booking+"/confirmation", `"2"`, M{"answer": M{"channel": "EMAIL", "evidence": evidence,
			"references": []M{{"type": "MAWB_NUMBER", "value": c.mawb}}}, "lines": []M{{"capacity": M{"pieces": c.pieces, "gross_weight": kgm(c.kg)},
			"legs": legs}}, "occurred_at": w.hours(10)})
		w.post(ops, "/v1/air-movements", "", M{"movement_id": c.movement, "consolidation_id": c.id, "booking_id": c.booking, "occurred_at": w.hours(10)})
	}
	if series {
		w.post(ops, "/v1/hawb-series/LE", "", M{"template": "SHA{seq:7}", "first_number": 1, "occurred_at": w.hours(10)})
	}

	// the houses attached in one step: PHY, FUL, and AIR's HAWB under the consolidation's MAWB
	for i, h := range houses {
		body := M{"consolidation_id": h.consolidation, "shipment_id": h.id, "occurred_at": w.hours(11)}
		if !series {
			body["house_bill"] = fmt.Sprintf("SHA%07d", i+1)
		}
		if op := w.oneStep(ops, "/v1/operations/attach-house", "OP-ATTACH-"+h.id, body); w.err == nil && op["state"] != "DONE" {
			w.fail(fmt.Errorf("walk: %s attached: %v", h.id, op))
		}
	}

	// the warehouse receives, weighs and screens C-A1's cartons
	for _, h := range houses {
		if h.consolidation == "C-A1" {
			w.receiveAir(wh, "L-"+h.id, h, 12)
		}
	}

	// FIN: the jobs and their revenue, the pools and their air freight by weight
	w.post(fin, "/v1/fin/legal-entities/LE/policy", "", M{"functional_currency": "CNY", "book_code": "MAIN", "occurred_at": w.hours(10)})
	for _, h := range houses {
		w.job(h.id, h.customer, h.revenue, 12)
	}
	for _, p := range []struct {
		pool, consolidation string
		freight             int64
	}{{"P-1", "C-A1", 1_000_000}, {"P-2", "C-A2", 960_000}} {
		w.post(fin, "/v1/fin/pools", "", M{"pool_id": p.pool, "consolidation_id": p.consolidation, "occurred_at": w.hours(12)})
		w.post(fin, "/v1/fin/pools/"+p.pool+"/costs", "GET /v1/fin/pools/"+p.pool, M{"charge_code": "AIR_FREIGHT", "description": "the airline's air freight",
			"method": "CHARGEABLE", "cost": M{"party_id": "airline-mu", "amount": jcny(p.freight)}, "reason": "the airline's charge", "occurred_at": w.hours(12)})
	}
}

func airLeg(flight string, etd time.Time) M {
	return M{"loading": iataAt("PVG"), "discharge": iataAt("JFK"), "flight": flight, "etd": etd.Format(time.RFC3339), "eta": etd.Add(14 * time.Hour).Format(time.RFC3339)}
}

// plannedAirHouse quotes, orders and plans a house: confirmed in FUL, PVG to JFK, departing within its window.
func (w *Walk) plannedAirHouse(h airHouse, hour int) {
	ops := w.as("otto", "ops")
	departs := w.departs()
	q, o, ob := "Q-"+h.id, "O-"+h.id, "OB-"+h.id
	w.post(ops, "/v1/quotes", "", M{"quote_id": q, "legal_entity_id": "LE", "customer_party_id": h.customer, "currency": "CNY",
		"lines":      []M{{"charge_code": "AIR_FREIGHT", "sell": jcny(h.revenue), "cost": jcny(0)}},
		"valid_from": w.hours(0), "valid_until": w.At.Add(14 * 24 * time.Hour).Format(time.RFC3339), "occurred_at": w.hours(hour)})
	w.post(ops, "/v1/quotes/"+q+"/accept", `"1"`, M{"evidence_kind": "EMAIL", "evidence_ref": "mail", "occurred_at": w.hours(hour)})
	transport := M{"mode": "AIR"}
	if m := w.movement[h.id]; m != "" {
		transport["movement"] = m
	}
	w.post(ops, "/v1/orders", "", M{"order_id": o, "quote_id": q, "customer_party_id": h.customer, "transport": transport,
		"lines": []M{{"description": "Cartons of electronics", "packs": h.packs, "package_type": "CT", "gross_weight": kgm(h.kg)}}, "occurred_at": w.hours(hour)})
	w.post(ops, "/v1/orders/"+o+"/obligations", `"1"`, M{"line_no": 1, "obligation_id": ob, "packs": h.packs, "gross_weight": kgm(h.kg), "occurred_at": w.hours(hour)})
	for _, p := range [][2]string{{"SHIPPER", "shipper-co"}, {"CONSIGNEE", "consignee-us"}} {
		w.post(ops, "/v1/orders/"+o+"/parties", "GET /v1/orders/"+o, M{"party": M{"role": p[0], "party_id": p[1]}, "occurred_at": w.hours(hour)})
	}
	w.post(ops, "/v1/obligations/"+ob+"/reservations", "", M{"obligation_version": 1, "shipment_id": h.id, "occurred_at": w.hours(hour)})
	w.post(ops, "/v1/shipments", "", M{"shipment_id": h.id, "obligation_id": ob, "obligation_version": 1, "occurred_at": w.hours(hour)})
	w.post(ops, "/v1/shipments/"+h.id+"/plan", `"1"`, M{"transport_mode": "AIR", "origin": iataAt("PVG"), "destination": iataAt("JFK"),
		"departure_window": M{"from": departs.Add(-6 * time.Hour).Format(time.RFC3339), "until": departs.Add(h.until - 6*time.Hour).Format(time.RFC3339)},
		"reason":           "the customer's dates", "occurred_at": w.hours(hour)})
	w.post(ops, "/v1/shipments/"+h.id+"/confirm", `"2"`, M{"occurred_at": w.hours(hour)})
}

// receiveAir receives a house's cartons at the warehouse of the consolidation's origin: counted, weighed, screened.
func (w *Walk) receiveAir(wh, lot string, h airHouse, hour int) {
	origin := dig(w.get(w.as("otto", "ops"), "/v1/consolidations/"+h.consolidation), "current", "origin")
	path := "/v1/cargo-lots/" + lot
	w.post(wh, path+"/receipts", `"0"`, M{"shipment_id": h.id, "facility": M{"location": origin, "code": "SHA-WH1"}, "packs": h.packs, "package_type": "CT",
		"condition": "GOOD", "evidence": evidenceAt("WMS", "GRN-"+lot, w.hours(hour)), "occurred_at": w.hours(hour)})
	w.post(wh, path+"/measurements", `"1"`, M{"gross_weight": kgm(h.kg), "method": "SCALE", "evidence": evidenceAt("SCALE-3", "W-"+lot, w.hours(hour)),
		"occurred_at": w.hours(hour)})
	w.post(wh, path+"/screenings", `"2"`, M{"outcome": "PASSED", "screener": "PVG cargo security station", "method": "XRAY", "reference": "AQ-" + lot,
		"evidence": evidenceAt("PVG-SECURITY", "AQ-"+lot, w.hours(hour)), "occurred_at": w.hours(hour)})
	w.post(wh, path+"/complete", `"3"`, M{"occurred_at": w.hours(hour)})
}

// job opens a house's job with its revenue from the customer.
func (w *Walk) job(shipment, customer string, revenue int64, hour int) {
	fin := w.as("finn", "finance")
	job := "/v1/fin/jobs/JOB-" + shipment
	w.post(fin, "/v1/fin/jobs", "", M{"job_id": "JOB-" + shipment, "shipment_id": shipment, "occurred_at": w.hours(hour)})
	if revenue > 0 {
		w.post(fin, job+"/charge-lines", "GET "+job, M{"charge_code": "AIR_FREIGHT", "sell": M{"party_id": customer, "amount": jcny(revenue)},
			"reason": "the customer's price", "occurred_at": w.hours(hour)})
	}
}

// tender closes a consolidation and tenders its lots to the airline's terminal.
func (w *Walk) tender(consolidation, execution string, lots []string, hour int) {
	ops := w.as("otto", "ops")
	origin := dig(w.get(ops, "/v1/consolidations/"+consolidation), "current", "origin")
	w.post(ops, "/v1/consolidations/"+consolidation+"/close", "GET /v1/consolidations/"+consolidation, M{"occurred_at": w.hours(hour)})
	x := "/v1/load-executions/" + execution
	w.post(ops, "/v1/load-executions", "", M{"execution_id": execution, "consolidation_id": consolidation, "kind": "TENDER",
		"facility": M{"location": origin, "code": "PVG-EASTERN"}, "occurred_at": w.hours(hour)})
	w.post(ops, x+"/start", `"1"`, M{"occurred_at": w.hours(hour)})
	for _, lot := range lots {
		packs := number(w.get(ops, "/v1/cargo-lots/"+lot), "received_packs")
		w.post(ops, x+"/loaded", "GET "+x, M{"lot_id": lot, "packs": packs, "evidence": evidenceAt("TRUCK-APP", "DLV-"+lot, w.hours(hour)), "occurred_at": w.hours(hour)})
	}
	w.post(ops, x+"/close", "GET "+x, M{"evidence": evidenceAt("PVG-EASTERN", "JJD-"+execution, w.hours(hour)), "occurred_at": w.hours(hour)})
}

// carrier records what the airline reported of a tender: pieces departed on a flight, or a house's pieces offloaded.
func (w *Walk) carrier(execution, fact, shipment string, pieces int64, flight string, hour int) {
	body := M{"fact": fact, "pieces": pieces, "transport": flight, "evidence": evidenceAt("MU-CARGO", "FSU-"+fact+"-"+flight, w.hours(hour)), "occurred_at": w.hours(hour)}
	if shipment != "" {
		body["shipment_id"] = shipment
	}
	w.post(w.as("otto", "ops"), "/v1/load-executions/"+execution+"/carrier-evidence", "GET /v1/load-executions/"+execution, body)
}

// fulTakes has FUL take PHY's latest evidence of a shipment and answers FUL's execution of it.
func (w *Walk) fulTakes(shipment string, hour int) map[string]any {
	ops := w.as("otto", "ops")
	w.post(ops, "/v1/shipments/"+shipment+"/load-evidence", "GET /v1/shipments/"+shipment, M{"occurred_at": w.hours(hour)})
	return w.get(ops, "/v1/shipments/"+shipment+"/execution")
}

// openOffload is the number of the execution's open offload discrepancy.
func (w *Walk) openOffload(execution string) int64 {
	for _, d := range items(w.get(w.as("otto", "ops"), "/v1/load-executions/"+execution), "discrepancies") {
		if dig(d, "kind") == "OFFLOADED" && dig(d, "resolution") == "" {
			return number(d, "discrepancy_no")
		}
	}
	w.fail(fmt.Errorf("walk: no open offload in %s", execution))
	return 0
}

// dayOne: C-A1 closed and its ten cartons tendered; the airline flies 8 on the first day's flight and offloads 2 of
// HA1's; FUL takes the evidence of both houses.
func (w *Walk) dayOne() {
	w.tender("C-A1", "X-1", []string{"L-HA1", "L-HA2"}, 18)
	first := w.flight("MU587", w.departs())
	w.carrier("X-1", "DEPARTED", "", 8, first, 20)
	w.carrier("X-1", "OFFLOADED", "HA1", 2, first, 20)
	w.fulTakes("HA1", 21)
	w.fulTakes("HA2", 21)
}

// toDos lists the to-dos of the query as "MODULE:KIND:shipment" and answers them with the list.
func (w *Walk) toDos(tok, query string) ([]string, []any) {
	list := items(w.get(tok, "/v1/to-dos?"+query), "items")
	var out []string
	for _, i := range list {
		out = append(out, fmt.Sprintf("%v:%v:%v", dig(i, "module"), dig(i, "kind"), dig(i, "shipment_id")))
	}
	slices.Sort(out)
	return out, list
}

func flightsOf(execution map[string]any) string {
	var out []string
	for _, f := range items(execution, "flights") {
		out = append(out, fmt.Sprintf("%v: %d departed, %d offloaded", dig(f, "transport"), number(f, "departed"), number(f, "offloaded")))
	}
	return strings.Join(out, "; ")
}

// houseOf is a movement's live house of a shipment.
func houseOf(movement map[string]any, shipment string) map[string]any {
	for _, h := range items(movement, "houses") {
		if dig(h, "shipment_id") == shipment {
			m, _ := h.(map[string]any)
			return m
		}
	}
	return nil
}

// apportion previews a pool's line, with the attributions given, and has another person submit it.
func (w *Walk) apportion(pool string, line int, attributions []M, hour int) {
	fin, manager := w.as("finn", "finance"), w.as("mia", "finance-manager")
	body := M{"line_nos": []int{line}, "occurred_at": w.hours(hour)}
	if len(attributions) > 0 {
		body["attributions"] = attributions
	}
	preview := w.post(fin, "/v1/fin/pools/"+pool+"/previews", "GET /v1/fin/pools/"+pool, body)
	w.post(manager, fmt.Sprintf("/v1/fin/pools/%s/previews/%v/submit", pool, preview["version"]), "GET /v1/fin/pools/"+pool, M{"occurred_at": w.hours(hour)})
}

// costs checks each house's job: its cost and its profit, in minor units.
func (w *Walk) costs(stage string, want map[string][2]int64) {
	fin := w.as("finn", "finance")
	for _, h := range sortedKeys(want) {
		p := w.get(fin, "/v1/fin/jobs/JOB-"+h+"/profit")
		cost, profit := minor(p, "pool_cost"), minor(p, "profit")
		w.check(fmt.Sprintf("%s：%s 成本 %s、毛利 %s", stage, h, yuan(want[h][0]), yuan(want[h][1])), cost == want[h][0] && profit == want[h][1],
			"成本 %s、毛利 %s", yuan(cost), yuan(profit))
	}
}

// Scenario 1: the airline flies HA1's 2 offloaded cartons on the next day's flight under the same master.
func (w *Walk) scenario1() {
	ops := w.as("otto", "ops")
	w.say("场景 1：空运甩货，航司下一班带走")
	w.airWorld(true, airHouses...)
	before := w.get(ops, "/v1/air-movements/AM-1")
	w.dayOne()
	ha1 := w.get(ops, "/v1/shipments/HA1/execution")
	first, second := w.flight("MU587", w.departs()), w.flight("MU587", w.departs().Add(24*time.Hour))
	w.check("1. 第一天以后，HA1 部分离港：第一天 4 件，还有 2 件待起飞",
		dig(ha1, "execution_status") == "PARTIALLY_DEPARTED" && number(ha1, "departed_packs") == 4 && number(ha1, "awaiting_later_flight") == 2 &&
			flightsOf(ha1) == first+": 4 departed, 2 offloaded", "%v, %d 件离港, %d 件待起飞, %s", dig(ha1, "execution_status"), number(ha1, "departed_packs"),
		number(ha1, "awaiting_later_flight"), flightsOf(ha1))
	got, list := w.toDos(ops, "consolidation_id=C-A1&role=ops")
	i := slices.IndexFunc(list, func(t any) bool { return dig(t, "kind") == "PIECES_AWAITING_FLIGHT" && dig(t, "shipment_id") == "HA1" })
	w.check("2. 待办清单上有“HA1 2 件待起飞”", i >= 0 && strings.HasPrefix(fmt.Sprint(dig(list[max(i, 0)], "why")), "2 of 6 pieces"), "%v", got)
	bench := w.get(ops, "/v1/consolidations/C-A1/workbench")
	w.check("   工作台：HA1 计划 6、装 6、起飞 4、甩下 2，HA2 4/4/4/0", workbenchHouse(bench, "HA1") == "6/6/4/2" && workbenchHouse(bench, "HA2") == "4/4/4/0",
		"HA1 %s, HA2 %s", workbenchHouse(bench, "HA1"), workbenchHouse(bench, "HA2"))
	w.check("   工作台：订舱 BK-1 第 1 版、主单和分单、甩货差异、成本池、各模块的待办", benchShows(bench) == "BK-1 v1; AM-1 781-12345675; HA1 SHA0000001, HA2 SHA0000002; OFFLOADED HA1; P-1; 2 to-dos",
		"%s", benchShows(bench))

	w.carrier("X-1", "DEPARTED", "", 2, second, 44)
	ha1 = w.fulTakes("HA1", 45)
	w.check("3. 第二天以后，HA1 已离港，两班各几件都看得到",
		dig(ha1, "execution_status") == "DEPARTED" && number(ha1, "departed_packs") == 6 && flightsOf(ha1) == first+": 4 departed, 2 offloaded; "+second+": 2 departed, 0 offloaded",
		"%v, %s", dig(ha1, "execution_status"), flightsOf(ha1))
	got, _ = w.toDos(ops, "consolidation_id=C-A1")
	w.check("   待办消失", !slices.Contains(got, "FUL:PIECES_AWAITING_FLIGHT:HA1"), "%v", got)

	w.post(ops, fmt.Sprintf("/v1/load-executions/X-1/discrepancies/%d/resolve", w.openOffload("X-1")), "GET /v1/load-executions/X-1",
		M{"resolution": "ACCEPTED", "reason": "the airline flew the 2 cartons on " + second + " under the same master", "occurred_at": w.hours(45)})
	w.post(ops, "/v1/consolidations/C-A1/reconcile", "GET /v1/consolidations/C-A1", M{"occurred_at": w.hours(46)})
	c := w.get(ops, "/v1/consolidations/C-A1")
	w.check("4. 集拼接受差异后核对通过", dig(c, "state") == "RECONCILED", "%v", dig(c, "state"))
	after := w.get(ops, "/v1/air-movements/AM-1")
	same := dig(after, "mawb") == dig(before, "mawb") && len(items(after, "houses")) == 2
	for _, h := range []string{"HA1", "HA2"} {
		same = same && dig(houseOf(after, h), "hawb") == dig(houseOf(before, h), "hawb") && dig(houseOf(after, h), "hawb") != nil
	}
	w.check("5. 主单、分单不变", same, "%v %v", dig(after, "mawb"), items(after, "houses"))
	w.apportion("P-1", 1, nil, 46)
	w.costs("6. 费用不变", map[string][2]int64{"HA1": {600_000, 300_000}, "HA2": {400_000, 200_000}})
}

// workbenchHouse is a house on the workbench as planned/loaded/departed/offloaded.
func workbenchHouse(bench map[string]any, shipment string) string {
	for _, h := range items(bench, "houses") {
		if dig(h, "shipment_id") == shipment {
			return fmt.Sprintf("%d/%d/%d/%d", number(h, "planned_packs"), number(h, "loaded_packs"), number(h, "departed_packs"), number(h, "offloaded_packs"))
		}
	}
	return "absent"
}

// benchShows tells what a workbench shows: its bookings and their versions, its movements and masters, the houses'
// bills, the open discrepancies, the pool and the number of to-dos.
func benchShows(bench map[string]any) string {
	var bookings, movements, bills, open []string
	for _, b := range items(bench, "bookings") {
		bookings = append(bookings, fmt.Sprintf("%v v%d", dig(b, "booking_id"), number(b, "capacity_version")))
	}
	for _, m := range items(bench, "movements") {
		movements = append(movements, fmt.Sprintf("%v %v", dig(m, "movement_id"), dig(m, "master_bill")))
	}
	for _, h := range items(bench, "houses") {
		for _, b := range items(h, "house_bills") {
			bills = append(bills, fmt.Sprintf("%v %v", dig(h, "shipment_id"), dig(b, "number")))
		}
	}
	for _, d := range items(bench, "discrepancies") {
		open = append(open, fmt.Sprintf("%v %v", dig(d, "kind"), dig(d, "shipment_id")))
	}
	return fmt.Sprintf("%s; %s; %s; %s; %v; %d to-dos", strings.Join(bookings, ", "), strings.Join(movements, ", "), strings.Join(bills, ", "),
		strings.Join(open, ", "), dig(bench, "pool", "pool_id"), len(items(bench, "to_dos")))
}

// The ways of scenario 2's cost: the airline corrects its charge to 8,000, or finance attributes HA1's former share of
// 2,000 as HA1's re-routing loss, as C-A1's exception cost (our operations responsible), or to the cargo that remains.
const (
	AirlineCorrects   = "airline-corrects"
	HA1sLoss          = "ha1-loss"
	ExceptionCost     = "exception-cost"
	TheCargoRemaining = "cargo-remaining"
)

// Scenario 2: the next flight is full; HA1's 2 offloaded cartons are taken back and re-planned in one step as HA1-2
// under C-A2's master; C-A1's air freight is told one of the four ways.
func (w *Walk) scenario2(way string) {
	ops, fin := w.as("otto", "ops"), w.as("finn", "finance")
	w.say("场景 2：空运甩货，改走别的主单（%s）", map[string]string{AirlineCorrects: "航司改单，空运费改成 8,000", HA1sLoss: "归那票货的改配损失",
		ExceptionCost: "归 C-A1 的改配异常成本，责任方我方", TheCargoRemaining: "由剩下的货重摊"}[way])
	w.airWorld(true, airHouses...)
	before := w.get(ops, "/v1/air-movements/AM-1")
	w.dayOne()
	w.apportion("P-1", 1, nil, 21) // finance apportions C-A1's freight once tendered: HA1 6,000, HA2 4,000
	w.costs("甩货前", map[string][2]int64{"HA1": {600_000, 300_000}, "HA2": {400_000, 200_000}})

	// the forwarder takes the 2 cartons back from the terminal and re-plans them in one step
	var line int64
	for _, l := range items(w.get(ops, "/v1/load-executions/X-1"), "lines") {
		if dig(l, "shipment_id") == "HA1" {
			line = number(l, "line_no")
		}
	}
	w.post(ops, "/v1/load-executions/X-1/unloaded", "GET /v1/load-executions/X-1", M{"line_no": line, "packs": 2, "reason": "OFFLOADED_BY_FORWARDER",
		"evidence": evidenceAt("PVG-EASTERN", "RELEASE-2CT", w.hours(22)), "occurred_at": w.hours(22)})
	op := w.oneStep(ops, "/v1/operations/replan-offloaded", "OP-REPLAN-HA1", M{"shipment_id": "HA1", "obligation_id": "OB-HA1", "obligation_version": 1,
		"packs": 4, "gross_weight": kgm(200), "new_shipment_id": "HA1-2", "rest_packs": 2, "rest_gross_weight": kgm(100), "to_consolidation_id": "C-A2",
		"reason": "the next flight is full; the 2 cartons go on C-A2's master", "occurred_at": w.hours(23)})
	w.check("一步式“交货后甩货改配”做完", dig(op, "state") == "DONE", "%v at step %v", dig(op, "state"), dig(op, "next_step"))
	am1, am2 := w.get(ops, "/v1/air-movements/AM-1"), w.get(ops, "/v1/air-movements/AM-2")
	w.check("HA1 改成 4 件，分单号不变；余下的 2 件是 HA1-2，在 C-A2 的主单下有新分单",
		number(houseOf(am1, "HA1"), "pieces") == 4 && dig(houseOf(am1, "HA1"), "hawb") == dig(houseOf(before, "HA1"), "hawb") &&
			number(houseOf(am2, "HA1-2"), "pieces") == 2 && dig(houseOf(am2, "HA1-2"), "hawb") != nil && dig(houseOf(am2, "HA1-2"), "hawb") != dig(houseOf(am1, "HA1"), "hawb"),
		"AM-1 %v, AM-2 %v", houseOf(am1, "HA1"), houseOf(am2, "HA1-2"))
	w.post(ops, "/v1/consolidations/C-A1/reconcile", "GET /v1/consolidations/C-A1", M{"occurred_at": w.hours(24)})
	w.check("C-A1 按 HA1 4 件核对通过", dig(w.get(ops, "/v1/consolidations/C-A1"), "state") == "RECONCILED", "%v", dig(w.get(ops, "/v1/consolidations/C-A1"), "state"))

	// C-A2: HA1-2 received again from the terminal, HB1; tendered and flown the next day
	w.receiveAir(w.as("walt", "warehouse"), "L-HA1-2", airHouse{id: "HA1-2", packs: 2, kg: 100, consolidation: "C-A2"}, 25)
	w.receiveAir(w.as("walt", "warehouse"), "L-HB1", airHouses[2], 25)
	w.tender("C-A2", "X-2", []string{"L-HA1-2", "L-HB1"}, 26)
	w.carrier("X-2", "DEPARTED", "", 8, w.flight("MU589", w.departs().Add(24*time.Hour)), 44)
	w.fulTakes("HA1-2", 45)
	w.job("HA1-2", "", 0, 45)
	w.apportion("P-2", 1, nil, 45)

	// the history of HA1
	ha1, ha12 := w.get(ops, "/v1/shipments/HA1/execution"), w.get(ops, "/v1/shipments/HA1-2/execution")
	record := w.get(ops, "/v1/operations/OP-REPLAN-HA1")
	w.check("3. HA1 的历史：原来 6 件、甩下 2 件、改单成 4 件，余下的 HA1-2 去了 C-A2",
		number(ha1, "planned_packs") == 4 && flightsOf(ha1) == w.flight("MU587", w.departs())+": 4 departed, 2 offloaded" &&
			dig(ha12, "consolidation_id") == "C-A2" && len(items(record, "steps")) > 0 && dig(record, "state") == "DONE" && w.membership("HA1") == "C-A1 6, C-A1 4",
		"计划 %d, %s, HA1-2 在 %v, 集拼里的记录 %s", number(ha1, "planned_packs"), flightsOf(ha1), dig(ha12, "consolidation_id"), w.membership("HA1"))

	// FIN: C-A1's freight, one of the four ways
	switch way {
	case AirlineCorrects:
		w.post(fin, "/v1/fin/pools/P-1/costs/1/revise", "GET /v1/fin/pools/P-1", M{"expected_version": 1, "value": M{"party_id": "airline-mu", "amount": jcny(800_000)},
			"reason": "the airline's charges correction to the weight flown", "occurred_at": w.hours(46)})
		w.apportion("P-1", 1, nil, 46)
		w.costs("航司改单", map[string][2]int64{"HA1": {400_000, 500_000}, "HA2": {400_000, 200_000}})
	default:
		pending := w.get(fin, "/v1/fin/pools/P-1/pending")
		w.check("HA1 离开的 2 件原来的份额 2,000 待财务确认", poolPending(pending) == 200_000, "%v", items(pending, "items"))
		w.refused("财务确认之前，C-A1 的成本池不能关", fin, "/v1/fin/pools/P-1/close", "GET /v1/fin/pools/P-1", M{"occurred_at": w.hours(46)}, 422)
		attribution := M{"line_no": 1, "shipment_id": "HA1", "reason": "HA1's 2 cartons left C-A1 for C-A2", "voucher": "finance's note on HA1's re-plan"}
		want := map[string][2]int64{}
		switch way {
		case HA1sLoss:
			attribution["loss"] = 200_000
			want = map[string][2]int64{"HA1": {600_000, 300_000}, "HA2": {400_000, 200_000}}
		case ExceptionCost:
			attribution["exception"], attribution["party"] = 200_000, "OWN_OPERATIONS"
			want = map[string][2]int64{"HA1": {400_000, 500_000}, "HA2": {400_000, 200_000}}
		case TheCargoRemaining:
			want = map[string][2]int64{"HA1": {500_000, 400_000}, "HA2": {500_000, 100_000}}
		}
		w.apportion("P-1", 1, []M{attribution}, 46)
		w.costs(map[string]string{HA1sLoss: "归 HA1 的改配损失", ExceptionCost: "归 C-A1 的改配异常成本", TheCargoRemaining: "由剩下的货重摊"}[way], want)
		if way == ExceptionCost {
			p := w.get(fin, "/v1/fin/consolidations/C-A1/profit")
			w.check("   C-A1 的改配异常成本 2,000", minor(p, "exceptions") == 200_000, "%s", yuan(minor(p, "exceptions")))
		}
	}
	p := w.get(fin, "/v1/fin/consolidations/C-A1/profit")
	w.check("C-A1 的空运费行合计守恒", minor(p, "apportioned")+minor(p, "losses")+minor(p, "exceptions") == minor(p, "pooled") &&
		minor(p, "former_shares_pending") == 0, "分摊 %s、损失 %s、异常 %s、池 %s、待确认 %s", yuan(minor(p, "apportioned")), yuan(minor(p, "losses")),
		yuan(minor(p, "exceptions")), yuan(minor(p, "pooled")), yuan(minor(p, "former_shares_pending")))
	a12 := w.get(fin, "/v1/fin/jobs/JOB-HA1-2/profit")
	w.check("HA1-2 的成本 2,400 来自 C-A2，记在它自己的工作单上；客户的收入仍在 HA1 的工作单上",
		minor(a12, "pool_cost") == 240_000 && minor(a12, "revenue") == 0 && minor(w.get(fin, "/v1/fin/jobs/JOB-HA1/profit"), "revenue") == 900_000,
		"HA1-2 成本 %s、收入 %s", yuan(minor(a12, "pool_cost")), yuan(minor(a12, "revenue")))
	w.costs("HB1 在 C-A2", map[string][2]int64{"HB1": {720_000, 180_000}})
}

// poolPending is the sum of a pool's pending former shares.
func poolPending(pending map[string]any) int64 {
	var sum int64
	for _, i := range items(pending, "items") {
		if strings.Contains(fmt.Sprint(dig(i, "kind")), "FORMER") || strings.Contains(fmt.Sprint(dig(i, "kind")), "TAKEN_BACK") {
			sum += minor(i, "amount")
		}
	}
	return sum
}

// membership is a shipment's entries in consolidations, the earliest first, as PHY keeps them: "C-A1 6, C-A1 4".
func (w *Walk) membership(shipment string) string {
	m := w.get(w.as("otto", "ops"), "/v1/shipments/"+shipment+"/consol-membership")
	entries := append(items(m, "history"), dig(m, "entry"))
	slices.SortFunc(entries, func(a, b any) int { return int(number(a, "entry_no") - number(b, "entry_no")) })
	var out []string
	for _, e := range slices.CompactFunc(entries, func(a, b any) bool { return number(a, "entry_no") == number(b, "entry_no") }) {
		out = append(out, fmt.Sprintf("%v %d", dig(e, "consolidation_id"), number(e, "packs")))
	}
	return strings.Join(out, ", ")
}

// Scenario 4: the airline delays C-A1's flight a day, then cuts its capacity from 500 to 300 kg; HA2 moves to C-A2 in
// one step, its HAWB number kept; a late house's attachment stops at AIR's step for want of a HAWB series and is
// finished by the same request once the series is registered.
func (w *Walk) scenario4() {
	ops := w.as("otto", "ops")
	w.say("场景 4：订舱变更")
	w.airWorld(false, airHouses...)
	before := w.get(ops, "/v1/air-movements/AM-1")
	change := func(id, reason string, kg int64, etd time.Time, hour int) map[string]any {
		return w.oneStep(ops, "/v1/operations/follow-booking-change", id, M{"booking_id": "BK-1", "reason": reason,
			"answer": M{"channel": "EMAIL", "evidence": M{"sha256": strings.Repeat("5c", 32), "storage_id": "mail/" + id + ".eml", "media_type": "message/rfc822",
				"captured_at": w.hours(hour)}},
			"lines": []M{{"capacity": M{"pieces": 10, "gross_weight": kgm(kg)}, "legs": []M{airLeg("MU587", etd)}}}, "occurred_at": w.hours(hour)})
	}

	// the delay: the flight a day later
	delayed := w.departs().Add(24 * time.Hour)
	op := change("OP-DELAY", "SCHEDULE_CHANGE", 500, delayed, 13)
	booking, am1 := w.get(ops, "/v1/bookings/BK-1"), w.get(ops, "/v1/air-movements/AM-1")
	ha1, ha2 := w.get(ops, "/v1/shipments/HA1/execution"), w.get(ops, "/v1/shipments/HA2/execution")
	w.check("改期：订舱记下新版本，空运重新关联，HA1、HA2 都跟上新航班",
		dig(op, "state") == "DONE" && number(booking, "capacity", "version") == 2 && number(am1, "capacity_version") == 2 &&
			currentLink(ha1) == "BK-1 v2" && currentLink(ha2) == "BK-1 v2", "%v, 订舱 v%d, AM-1 v%d, HA1 %s, HA2 %s", dig(op, "state"),
		number(booking, "capacity", "version"), number(am1, "capacity_version"), currentLink(ha1), currentLink(ha2))
	w.check("   工作台：订舱第 2 版", strings.HasPrefix(benchShows(w.get(ops, "/v1/consolidations/C-A1/workbench")), "BK-1 v2;"), "%s",
		benchShows(w.get(ops, "/v1/consolidations/C-A1/workbench")))
	got, _ := w.toDos(ops, "consolidation_id=C-A1")
	w.check("   推迟后超出窗口的 HA2 进待办，HA1 不进", slices.Contains(got, "FUL:DATE_CHANGE_AWAITING_CUSTOMER:HA2") &&
		!slices.Contains(got, "FUL:DATE_CHANGE_AWAITING_CUSTOMER:HA1"), "%v", got)
	w.post(ops, "/v1/shipments/HA2/date-answers", "GET /v1/shipments/HA2", M{"link_no": number(ha2, "current_link"), "answer": "ACCEPTED",
		"evidence_ref": "mail/ha2-accepts-the-next-day.eml", "occurred_at": w.hours(14)})
	got, _ = w.toDos(ops, "consolidation_id=C-A1")
	w.check("   客户接受新日期后，HA2 不再等答复", !slices.Contains(got, "FUL:DATE_CHANGE_AWAITING_CUSTOMER:HA2"), "%v", got)

	// the cut: 300 kg booked against the 500 planned
	op = change("OP-CUT", "CARRIER_REDUCED", 300, delayed, 15)
	bench := w.get(ops, "/v1/consolidations/C-A1/workbench")
	w.check("缩舱：工作台上订了 300 千克、计划 500 千克，差 200 千克",
		dig(op, "state") == "DONE" && minor0(bench, "capacity", "booked_gross_weight") == 300_000 && minor0(bench, "capacity", "planned_gross_weight") == 500_000 &&
			minor0(bench, "capacity", "short_gross_weight") == 200_000, "%v", dig(bench, "capacity"))
	_, list := w.toDos(ops, "consolidation_id=C-A1&module=BOOK")
	short := ""
	for _, i := range list {
		if dig(i, "kind") == "CAPACITY_SHORT" {
			short = fmt.Sprintf("%v %v", dig(i, "consolidation_id"), dig(i, "shipments"))
		}
	}
	w.check("   待办清单列出这个集拼和它的票", short == "C-A1 [HA1 HA2]", "%q", short)
	op = w.oneStep(ops, "/v1/operations/change-consolidation", "OP-MOVE-HA2", M{"consolidation_id": "C-A1", "to_consolidation_id": "C-A2", "shipment_id": "HA2",
		"reason": "SPACE_SHORTAGE", "reason_text": "the airline cut C-A1 to 300 kg", "occurred_at": w.hours(16)})
	am1, am2 := w.get(ops, "/v1/air-movements/AM-1"), w.get(ops, "/v1/air-movements/AM-2")
	w.check("   一步式“换集拼”把 HA2 换到 C-A2，分单号不变",
		dig(op, "state") == "DONE" && houseOf(am1, "HA2") == nil && dig(houseOf(am2, "HA2"), "hawb") == dig(houseOf(before, "HA2"), "hawb") && dig(houseOf(before, "HA2"), "hawb") != nil,
		"%v, AM-2 %v, 原来 %v", dig(op, "state"), houseOf(am2, "HA2"), houseOf(before, "HA2"))
	bench = w.get(ops, "/v1/consolidations/C-A1/workbench")
	w.check("   C-A1 不再缺舱位", minor0(bench, "capacity", "short_gross_weight") == 0, "%v", dig(bench, "capacity"))

	// C-A1 closes, tenders and reconciles as usual
	w.tender("C-A1", "X-1", []string{"L-HA1"}, 17)
	w.carrier("X-1", "DEPARTED", "", 6, w.flight("MU587", delayed), 40)
	w.fulTakes("HA1", 41)
	w.post(ops, "/v1/consolidations/C-A1/reconcile", "GET /v1/consolidations/C-A1", M{"occurred_at": w.hours(41)})
	w.check("   C-A1 之后正常关闭、交货、核对", dig(w.get(ops, "/v1/consolidations/C-A1"), "state") == "RECONCILED", "%v", dig(w.get(ops, "/v1/consolidations/C-A1"), "state"))

	// a failure half-way: HC1's attachment to C-A2 stops at AIR's step, the legal entity having no HAWB series
	w.plannedAirHouse(lateHouse, 18)
	attach := M{"consolidation_id": "C-A2", "shipment_id": "HC1", "occurred_at": w.hours(18)}
	op = w.oneStep(ops, "/v1/operations/attach-house", "OP-ATTACH-HC1", attach)
	stopped := fmt.Sprintf("%v at step %d", dig(op, "state"), number(op, "next_step"))
	got, list = w.toDos(ops, "shipment_id=HC1")
	why := ""
	for _, i := range list {
		if dig(i, "kind") == "ONE_STEP_STOPPED" {
			why = fmt.Sprint(dig(i, "why"))
		}
	}
	w.check("中途失败：PHY、FUL 两步做完，第三步 AIR 失败；待办上写明停在哪一步",
		stopped == "STOPPED at step 3" && strings.Contains(why, "stopped at step 3 (AIR AssociateHouseWaybill)") && strings.Contains(why, "series"),
		"%s; %v; %q", stopped, got, why)
	w.post(ops, "/v1/hawb-series/LE", "", M{"template": "SHA{seq:7}", "first_number": 4, "occurred_at": w.hours(19)})
	op = w.oneStep(ops, "/v1/operations/attach-house", "OP-ATTACH-HC1", attach)
	steps := items(op, "steps")
	once := len(steps) == 3
	for _, s := range steps {
		once = once && dig(s, "state") == "DONE"
	}
	am2 = w.get(ops, "/v1/air-movements/AM-2")
	w.check("   用同一个请求编号重发，补完余下的步骤，不会重复做已做的",
		dig(op, "state") == "DONE" && once && dig(houseOf(am2, "HC1"), "hawb") == "SHA0000004" && w.membership("HC1") == "C-A2 2",
		"%v %v, HAWB %v, 集拼里的记录 %s", dig(op, "state"), steps, dig(houseOf(am2, "HC1"), "hawb"), w.membership("HC1"))
}

// currentLink is a shipment's current capacity link as "BOOKING vN".
func currentLink(execution map[string]any) string {
	n := number(execution, "current_link")
	links := items(execution, "links")
	if n < 1 || int(n) > len(links) {
		return "none"
	}
	l := links[n-1]
	return fmt.Sprintf("%v v%d", dig(l, "booking_id"), number(l, "capacity_version"))
}

// minor0 reads a quantity's amount.
func minor0(v any, path ...any) int64 { return number(v, append(path, "amount")...) }
