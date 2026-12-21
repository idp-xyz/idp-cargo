package bootstrap

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// twoBoxes runs steps 1 to 6 of the owner's scheme of 2026-11-18 through the API (stage 3, acceptance 4): master data,
// quotes, orders, shipments, C-1 with its two boxes stuffed and sealed, the booking and OM-1 with its houses, containers,
// seals, VGMs and master bill, and FIN's pool apportioned (box A's freight on container 1, box B's on container 2, the
// document fee by shipment). Each house's departure window runs from the vessel's week to 48 hours after it, or as long
// as window says for the house.
func (w *Walk) twoBoxes(window map[string]time.Duration) {
	admin, ops, wh := w.as("ada", "admin"), w.as("otto", "ops"), w.as("walt", "warehouse")
	fin, manager := w.as("finn", "finance"), w.as("mia", "finance-manager")
	houses := []string{"H01", "H02", "H03", "H04", "H05"}
	weights := map[string]int64{"H01": 312, "H02": 300, "H03": 288, "H04": 400, "H05": 350}
	volumes := map[string]int64{"H01": 10_000_000, "H02": 15_000_000, "H03": 5_000_000, "H04": 20_000_000, "H05": 10_000_000}
	sell := map[string][2]int64{"H01": {170_000, 10_000}, "H02": {240_000, 10_000}, "H03": {80_000, 10_000}, "H04": {250_000, 10_000}, "H05": {130_000, 10_000}}
	box := map[string]int{"H01": 1, "H02": 1, "H03": 1, "H04": 2, "H05": 2}
	departs := w.At.Add(72 * time.Hour)
	lower := strings.ToLower

	// 1. ORG: the forwarder's company and the parties, with their roles and the shippers' and consignee's offices
	w.post(admin, "/v1/legal-entities", "", M{"legal_entity_id": "LE", "registered_name": "上海货代有限公司", "jurisdiction": "CN", "evidence_ref": "licence", "occurred_at": w.hours(0)})
	w.post(admin, "/v1/legal-entities/LE/verify", `"1"`, M{"occurred_at": w.hours(0)})
	shippers := 0
	party := func(id, name, country, role string) {
		w.post(admin, "/v1/parties", "", M{"party_id": id, "legal_name": name, "country_code": country, "occurred_at": w.hours(0)})
		w.post(admin, "/v1/parties/"+id+"/activate", `"1"`, M{"evidence_ref": "registry extract", "occurred_at": w.hours(0)})
		w.post(admin, "/v1/parties/"+id+"/roles", `"2"`, M{"legal_entity_id": "LE", "role_code": role, "valid_from": w.At.Add(-time.Hour).Format(time.RFC3339),
			"evidence_ref": "contract", "occurred_at": w.hours(0)})
		if role == "SHIPPER" || role == "CONSIGNEE" {
			purposes := []string{"OFFICE"}
			if len(w.movement) > 0 { // an order that starts or ends at a door needs the door (V2.147, as the air world)
				purposes = append(purposes, map[string]string{"SHIPPER": "PICKUP", "CONSIGNEE": "DELIVERY"}[role])
			}
			w.post(ops, "/v1/parties/"+id+"/addresses", `"0"`, M{"address_id": "HQ", "address": M{"short_code": "HQ", "purposes": purposes, "name": name,
				"lines": []string{"1 Harbour Road"}, "city": map[string]string{"CN": "Shanghai", "DE": "Hamburg"}[country], "country_code": country}, "default_for": purposes})
		}
		switch role { // the registration codes a bill of lading prints: a Chinese shipper's customs code, the consignee's EORI
		case "SHIPPER":
			shippers++
			w.post(admin, "/v1/parties/"+id+"/identifiers", `"3"`, M{"type": "CN_CUSTOMS", "country": "CN", "value": fmt.Sprintf("31059604%02d", shippers),
				"evidence_ref": "registration certificate"})
		case "CONSIGNEE":
			w.post(admin, "/v1/parties/"+id+"/identifiers", `"3"`, M{"type": "EU_EORI", "country": "DE", "value": "DE123456789012345", "evidence_ref": "EORI register"})
		}
	}
	party("line-1", "Evergreen Line", "CN", "CARRIER")
	party("consignee-de", "Hamburg Import GmbH", "DE", "CONSIGNEE")
	for _, h := range houses {
		party("party-"+lower(h), "Customer "+h, "CN", "CUSTOMER")
		party("shipper-"+lower(h), "Shipper "+h, "CN", "SHIPPER")
	}

	// 2. RATE, COM and FUL: a quote, an order and a shipment for each house
	for _, h := range houses {
		q, o, ob, s := "Q-"+h, "O-"+h, "OB-"+h, "SH-"+h
		w.post(ops, "/v1/quotes", "", M{"quote_id": q, "legal_entity_id": "LE", "customer_party_id": "party-" + lower(h), "currency": "USD",
			"lines":      []M{{"charge_code": "OCEAN_FREIGHT", "sell": M{"currency": "USD", "minor": 60_000}, "cost": M{"currency": "USD", "minor": 0}}},
			"valid_from": w.hours(0), "valid_until": w.At.Add(14 * 24 * time.Hour).Format(time.RFC3339), "occurred_at": w.hours(0)})
		w.post(ops, "/v1/quotes/"+q+"/accept", `"1"`, M{"evidence_kind": "EMAIL", "evidence_ref": "mail", "occurred_at": w.hours(1)})
		transport := M{"mode": "SEA", "container_mode": "LCL"}
		if m := w.movement[h]; m != "" {
			transport["movement"] = m
		}
		w.post(ops, "/v1/orders", "", M{"order_id": o, "quote_id": q, "customer_party_id": "party-" + lower(h), "transport": transport,
			"lines": []M{{"description": "Cartons of furniture parts", "packs": 6, "package_type": "CT", "gross_weight": kgm(300)}}, "occurred_at": w.hours(2)})
		w.post(ops, "/v1/orders/"+o+"/obligations", `"1"`, M{"line_no": 1, "obligation_id": ob, "packs": 6, "gross_weight": kgm(300), "occurred_at": w.hours(3)})
		for _, p := range [][2]string{{"SHIPPER", "shipper-" + lower(h)}, {"CONSIGNEE", "consignee-de"}} {
			w.post(ops, "/v1/orders/"+o+"/parties", "GET /v1/orders/"+o, M{"party": M{"role": p[0], "party_id": p[1]}, "occurred_at": w.hours(3)})
		}
		w.post(ops, "/v1/obligations/"+ob+"/reservations", "", M{"obligation_version": 1, "shipment_id": s, "occurred_at": w.hours(4)})
		w.post(ops, "/v1/shipments", "", M{"shipment_id": s, "obligation_id": ob, "obligation_version": 1, "occurred_at": w.hours(5)})
		until := 48 * time.Hour
		if d, ok := window[h]; ok {
			until = d
		}
		w.post(ops, "/v1/shipments/"+s+"/plan", `"1"`, M{"transport_mode": "SEA", "container_mode": "LCL", "origin": loc("CNSHA"), "destination": loc("DEHAM"),
			"departure_window": M{"from": departs.Format(time.RFC3339), "until": departs.Add(until).Format(time.RFC3339)}, "reason": "vessel booked", "occurred_at": w.hours(6)})
		w.post(ops, "/v1/shipments/"+s+"/confirm", `"2"`, M{"occurred_at": w.hours(7)})
	}

	// 3. PHY: C-1 of two containers, the houses attached (and recorded in FUL), closed; the warehouse receives and measures
	w.post(ops, "/v1/consolidations", "", M{"consolidation_id": "C-1", "mode": "SEA", "kind": "SEA_LCL_OWN", "operating_legal_entity_id": "LE", "origin": loc("CNSHA"),
		"destination": loc("DEHAM"), "planned_departure": departs.Add(6 * time.Hour).Format(time.RFC3339), "house_cut_off": departs.Add(-6 * time.Hour).Format(time.RFC3339),
		"occurred_at": w.hours(8)})
	for i := range 2 {
		w.post(ops, "/v1/consolidations/C-1/load-units", fmt.Sprintf(`"%d"`, 1+i), M{"kind": "CONTAINER", "type_code": "22G1", "occurred_at": w.hours(8)})
	}
	for _, h := range houses {
		w.post(ops, "/v1/consolidations/C-1/houses", "", M{"shipment_id": "SH-" + h, "expected_membership_revision": 0, "occurred_at": w.hours(9)})
		w.post(ops, "/v1/shipments/SH-"+h+"/consol-attachments", "GET /v1/shipments/SH-"+h, M{"consolidation_id": "C-1", "occurred_at": w.hours(9)})
	}
	w.post(ops, "/v1/consolidations/C-1/close", "GET /v1/consolidations/C-1", M{"occurred_at": w.hours(13)})
	cfs := M{"location": loc("CNSHG"), "code": "SHA-CFS1"}
	for _, h := range houses {
		lot := "/v1/cargo-lots/L-" + h
		w.post(wh, lot+"/receipts", `"0"`, M{"shipment_id": "SH-" + h, "facility": cfs, "packs": 6, "package_type": "CT", "condition": "GOOD",
			"evidence": evidenceAt("CFS-WMS", "GRN-"+h, w.hours(14)), "occurred_at": w.hours(14)})
		w.post(wh, lot+"/measurements", `"1"`, M{"gross_weight": kgm(weights[h]), "volume": M{"unit": "CMQ", "amount": volumes[h]}, "method": "SCALE",
			"evidence": evidenceAt("CFS-SCALE", "W-"+h, w.hours(14)), "occurred_at": w.hours(14)})
		w.post(wh, lot+"/complete", `"2"`, M{"occurred_at": w.hours(14)})
	}

	// 4. PHY: box A and box B stuffed and sealed; FUL takes the evidence
	for _, x := range []struct {
		id   string
		unit int
	}{{"X-1", 1}, {"X-2", 2}} {
		w.post(wh, "/v1/load-executions", "", M{"execution_id": x.id, "consolidation_id": "C-1", "kind": "STUFFING", "facility": cfs, "load_unit_no": x.unit, "occurred_at": w.hours(15)})
		w.post(wh, "/v1/load-executions/"+x.id+"/start", `"1"`, M{"occurred_at": w.hours(15)})
		for _, h := range houses {
			if box[h] == x.unit {
				w.post(wh, "/v1/load-executions/"+x.id+"/loaded", "GET /v1/load-executions/"+x.id, M{"lot_id": "L-" + h, "packs": 6,
					"evidence": evidenceAt("CFS-TALLY", "T-"+x.id+h, w.hours(15)), "occurred_at": w.hours(15)})
			}
		}
		w.post(wh, "/v1/load-executions/"+x.id+"/close", "GET /v1/load-executions/"+x.id, M{"evidence": evidenceAt("SEAL", "SEAL-"+x.id, w.hours(15)), "occurred_at": w.hours(15)})
	}
	for _, h := range houses {
		w.post(ops, "/v1/shipments/SH-"+h+"/load-evidence", "GET /v1/shipments/SH-"+h, M{"occurred_at": w.hours(16)})
	}

	// 5. BOOK and SEA: the booking of two boxes on EVER GIVEN, OM-1 with its houses and containers, sealed, stuffed, the
	// VGMs, the master bill
	w.seaBooking("BK-1", "C-1", "EVER GIVEN", "0123W", w.At.Add(78*time.Hour), 10)
	w.post(ops, "/v1/ocean-movements", "", M{"movement_id": "OM-1", "consolidation_id": "C-1", "booking_id": "BK-1", "occurred_at": w.hours(11)})
	w.post(ops, "/v1/hbl-series", "", M{"legal_entity_id": "LE", "template": "SHAL{seq:7}", "first_number": 1, "occurred_at": w.hours(11)})
	for _, h := range houses {
		w.post(ops, "/v1/ocean-movements/OM-1/house-bills", "GET /v1/ocean-movements/OM-1", M{"shipment_id": "SH-" + h, "occurred_at": w.hours(11)})
	}
	for i, c := range []struct{ visit, number string }{{"CV-1", "csqu3054383"}, {"CV-2", "temu1234565"}} {
		w.post(ops, "/v1/container-visits", "", M{"visit_id": c.visit, "movement_id": "OM-1", "load_unit_no": 1 + i, "container_number": c.number, "size_type": "22G1",
			"tare_kg": 2180, "max_gross_kg": 30480, "plate_source": "CSC_PLATE", "occurred_at": w.hours(12)})
	}
	for i, v := range []string{"CV-1", "CV-2"} {
		cv := "GET /v1/container-visits/" + v
		w.post(ops, "/v1/container-visits/"+v+"/seals", cv, M{"number": fmt.Sprintf("seal-x-%d", i+1), "party": "SHIPPER", "applied_at": w.hours(15),
			"source": "tally sheet", "occurred_at": w.hours(17)})
		w.post(wh, "/v1/container-visits/"+v+"/stuffing-done", cv, M{"occurred_at": w.hours(18)})
		w.post(ops, "/v1/container-visits/"+v+"/vgm-assertions", cv, M{"mass": kgm([]int64{2900, 3000}[i]), "method": "METHOD_2", "responsible_party_id": "LE",
			"responsible_party_revision": 1, "determined_at": w.hours(19), "signatory": "Ada", "occurred_at": w.hours(19)})
	}
	w.masterBill("OM-1", "linu2611000457", 18)

	// 6. FIN: the jobs and their revenue, the pool of C-1: each box's freight a line of its container, the document fee
	// by shipment, apportioned by one person and submitted by another
	w.post(fin, "/v1/fin/legal-entities/LE/policy", "", M{"functional_currency": "CNY", "book_code": "MAIN", "occurred_at": w.hours(10)})
	w.post(fin, "/v1/fin/legal-entities/LE/exchange-rates", "GET /v1/fin/legal-entities/LE/policy", M{"rate_type": "ESTIMATE", "from": "USD", "rate": 71_234, "scale": 4,
		"from_digits": 2, "to_digits": 2, "valid_from": w.hours(0), "valid_until": w.At.AddDate(0, 1, 0).Format(time.RFC3339), "source": "CFETS central parity", "occurred_at": w.hours(10)})
	for _, h := range houses {
		job := "/v1/fin/jobs/JOB-" + h
		w.post(fin, "/v1/fin/jobs", "", M{"job_id": "JOB-" + h, "shipment_id": "SH-" + h, "occurred_at": w.hours(10)})
		// the scheme's revenue is the two sell lines below (9,200.00 in all), so the quote's pricing basis is not applied
		for i, code := range []string{"OCEAN_FREIGHT", "DOC_FEE"} {
			w.post(fin, job+"/charge-lines", "GET "+job, M{"charge_code": code, "sell": M{"party_id": "party-" + lower(h), "amount": jcny(sell[h][i])},
				"reason": "the customer's price", "occurred_at": w.hours(12)})
		}
	}
	w.post(fin, "/v1/fin/pools", "", M{"pool_id": "P-1", "consolidation_id": "C-1", "occurred_at": w.hours(12)})
	for _, line := range []struct {
		code, method string
		unit         int
		minor        int64
	}{{"OCEAN_FREIGHT", "CHARGEABLE", 1, 300_000}, {"OCEAN_FREIGHT", "CHARGEABLE", 2, 240_000}, {"DOC_FEE", "SHIPMENT", 0, 30_000}} {
		body := M{"charge_code": line.code, "description": "the line's charge", "method": line.method, "cost": M{"party_id": "line-1", "amount": jcny(line.minor)},
			"reason": "the line's charge", "occurred_at": w.hours(16)}
		if line.unit > 0 {
			body["load_unit_no"] = line.unit
		}
		w.post(fin, "/v1/fin/pools/P-1/costs", "GET /v1/fin/pools/P-1", body)
	}
	preview := w.post(fin, "/v1/fin/pools/P-1/previews", "GET /v1/fin/pools/P-1", M{"line_nos": []int{1, 2, 3}, "occurred_at": w.hours(20)})
	w.post(manager, fmt.Sprintf("/v1/fin/pools/P-1/previews/%v/submit", preview["version"]), "GET /v1/fin/pools/P-1", M{"occurred_at": w.hours(20)})
	w.bears("before the roll", map[string]int64{"H01": 106_000, "H02": 156_000, "H03": 56_000, "H04": 166_000, "H05": 86_000})
}

// seaBooking books two boxes of a consolidation with the line, from its draft to the carrier's confirmation.
func (w *Walk) seaBooking(id, consolidation, vessel, voyage string, etd time.Time, hour int) {
	ops := w.as("otto", "ops")
	evidence := M{"sha256": strings.Repeat("6b", 32), "storage_id": "mail/line.eml", "media_type": "message/rfc822", "captured_at": w.hours(hour)}
	w.post(ops, "/v1/bookings", "", M{"booking_id": id, "kind": "SEA_LCL_CONSOL_EQUIPMENT", "legal_entity_id": "LE", "carrier_party_id": "line-1", "consolidation_id": consolidation,
		"request": M{"legs": []M{{"loading": loc("CNSHA"), "discharge": loc("DEHAM"), "departure_date": etd.Format(time.DateOnly)}},
			"capacity": M{"equipment": []M{{"size_type": "22G1", "count": 2}}}}, "occurred_at": w.hours(hour)})
	w.post(ops, "/v1/bookings/"+id+"/sent", `"1"`, M{"channel": "CARRIER_PORTAL", "evidence": evidence, "occurred_at": w.hours(hour)})
	w.post(ops, "/v1/bookings/"+id+"/confirmation", `"2"`, M{"answer": M{"channel": "EMAIL", "evidence": evidence,
		"references": []M{{"type": "BOOKING_NUMBER", "value": "LINE-" + id}}},
		"lines": []M{{"capacity": M{"equipment": []M{{"size_type": "22G1", "count": 2}}}, "legs": []M{{"loading": loc("CNSHA"), "discharge": loc("DEHAM"),
			"vessel": vessel, "voyage": voyage, "etd": etd.Format(time.RFC3339), "eta": etd.Add(30 * 24 * time.Hour).Format(time.RFC3339),
			"cut_offs": []M{{"kind": "VGM", "at": etd.Add(-36 * time.Hour).Format(time.RFC3339), "time_zone": "Asia/Shanghai"},
				{"kind": "SHIPPING_INSTRUCTIONS_DOCUMENTS", "at": etd.Add(-48 * time.Hour).Format(time.RFC3339), "time_zone": "Asia/Shanghai"}}}}}},
		"occurred_at": w.hours(hour)})
}

// masterBill records a movement's master bill.
func (w *Walk) masterBill(movement, number string, hour int) {
	ops := w.as("otto", "ops")
	w.post(ops, "/v1/ocean-movements/"+movement+"/master-bills", "GET /v1/ocean-movements/"+movement, M{"number": number, "kind": "CARRIER_MBL",
		"evidence": M{"sha256": strings.Repeat("9c", 32), "storage_id": "mail/mbl.pdf", "media_type": "application/pdf", "captured_at": w.hours(hour)}, "occurred_at": w.hours(hour)})
}

// loadOnBoard records a container gated in an hour before it is loaded on board, at the hour.
func (w *Walk) loadOnBoard(visit string, hour int) {
	ops := w.as("otto", "ops")
	for i, kind := range []string{"GATE_IN_TERMINAL", "LOADED_ON_BOARD"} {
		w.post(ops, "/v1/container-visits/"+visit+"/events", "GET /v1/container-visits/"+visit, M{"kind": kind, "location": "CNSHG", "happened_at": w.hours(hour - 1 + i),
			"source": "terminal", "reference": kind + "-" + visit, "occurred_at": w.hours(hour - 1 + i)})
	}
}

// bears checks what each house's job bears of the pools, as FIN's job profit tells it.
func (w *Walk) bears(stage string, want map[string]int64) {
	fin := w.as("finn", "finance")
	for _, h := range sortedKeys(want) {
		p := w.get(fin, "/v1/fin/jobs/JOB-"+h+"/profit")
		w.check(fmt.Sprintf("%s, %s bears %s", stage, h, yuan(want[h])), minor(p, "pool_cost") == want[h], "%s", yuan(minor(p, "pool_cost")))
	}
}

// yuan is an amount in minor units as the owner writes it: 6,000 or 2,400.50.
func yuan(minor int64) string {
	sign := ""
	if minor < 0 {
		sign, minor = "-", -minor
	}
	whole, cents := minor/100, minor%100
	s := fmt.Sprint(whole)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	if cents != 0 {
		s += fmt.Sprintf(".%02d", cents)
	}
	return sign + s
}

func sortedKeys[V any](m map[string]V) []string { return slices.Sorted(maps.Keys(m)) }

// Scenario 3 (验收标准_阶段4_执行中的异常.md): V2.109's two boxes, box B (H04 and H05) rolled to EVER GLORY a week later.
// H04's customer agreed to depart within two weeks, H05's within 48 hours: the houses follow the new booking, H05 waits
// for its customer's answer and its HBL is not issued before it; H04 is not held. The costs are V2.109's.
func (w *Walk) scenario3() {
	ops, dora, dan, lead := w.as("otto", "ops"), w.as("dora", "docs"), w.as("dan", "docs"), w.as("lee", "docs", "finance-manager")
	fin, manager := w.as("finn", "finance"), w.as("mia", "finance-manager")
	w.say("场景 3：海运甩柜，货票跟上，客户改期答复")
	w.twoBoxes(map[string]time.Duration{"H04": 14 * 24 * time.Hour})

	// the carrier rolls box B: BK-2 on EVER GLORY a week later, OM-2, box B rolled there; the houses follow in FUL
	w.seaBooking("BK-2", "C-1", "EVER GLORY", "0130W", w.At.Add(240*time.Hour), 23)
	w.post(ops, "/v1/ocean-movements", "", M{"movement_id": "OM-2", "consolidation_id": "C-1", "booking_id": "BK-2", "occurred_at": w.hours(23)})
	w.post(ops, "/v1/container-visits/CV-2/roll", "GET /v1/container-visits/CV-2", M{"to_movement_id": "OM-2", "reason": "shut out at the terminal; rolled to EVER GLORY 0130W",
		"occurred_at": w.hours(24)})
	for _, s := range []string{"SH-H04", "SH-H05"} {
		w.post(ops, "/v1/shipments/"+s+"/capacity-links", "GET /v1/shipments/"+s, M{"booking_id": "BK-2", "line": 1, "occurred_at": w.hours(25)})
	}
	h04, h05 := w.get(ops, "/v1/shipments/SH-H04/execution"), w.get(ops, "/v1/shipments/SH-H05/execution")
	w.check("1. 货票上 H04、H05 这一段改关联到新的订舱", currentLink(h04) == "BK-2 v1" && currentLink(h05) == "BK-2 v1", "H04 %s, H05 %s", currentLink(h04), currentLink(h05))
	got, list := w.toDos(ops, "consolidation_id=C-1&module=FUL")
	w.check("2. H05 进待办清单“出运时间超出客户窗口”", slices.Contains(got, "FUL:DATE_CHANGE_AWAITING_CUSTOMER:SH-H05"), "%v", got)

	// OM-1 sails with box A; OM-2 its master bill, box B loaded, finalized: H05's facts drift from its window
	w.loadOnBoard("CV-1", 26)
	w.post(ops, "/v1/ocean-movements/OM-1/finalize-doc-facts", "GET /v1/ocean-movements/OM-1", M{"occurred_at": w.hours(26)})
	refresh := func(shipment string, hour int) {
		w.post(ops, "/v1/ocean-movements/OM-2/house-bills/"+shipment+"/refresh", "GET /v1/ocean-movements/OM-2", M{"occurred_at": w.hours(hour)})
	}
	w.masterBill("OM-2", "linu2612000777", 30)
	w.loadOnBoard("CV-2", 40)
	w.post(ops, "/v1/ocean-movements/OM-2/finalize-doc-facts", "GET /v1/ocean-movements/OM-2", M{"occurred_at": w.hours(40)})

	// DOC: H05's HBL drafted, approved by a colleague, its parties locked; its issue is refused until the answer
	w.post(dora, "/v1/issuance-authorities", "", M{"authority_id": "AUTH-HBL", "legal_entity_id": "LE", "kind": "HBL", "issue_place": "CNSHG",
		"qualification": "HBL authority", "validity": M{"from": w.hours(0), "until": nil}, "evidence_ref": "contracts/AUTH-HBL", "occurred_at": w.hours(41)})
	bill := func(h string, hour int) {
		id := "DOC-HBL-" + h
		w.post(dora, "/v1/documents", "", M{"document_id": id, "kind": "HBL", "movement_id": "OM-2", "shipment_id": "SH-" + h, "payment_indicator": "PREPAID",
			"release": "EXPRESS", "occurred_at": w.hours(hour)})
		w.post(dan, "/v1/documents/"+id+"/approve", "GET /v1/documents/"+id, M{"occurred_at": w.hours(hour)})
		w.post(dora, "/v1/orders/O-"+h+"/party-locks", "GET /v1/orders/O-"+h, M{"holder_id": id, "occurred_at": w.hours(hour)})
	}
	issue := M{"credit_override_reason": "the controller approved the credit", "occurred_at": w.hours(42)}
	bill("H05", 41)
	refused := w.refused("H05's HBL issued before the customer's answer", lead, "/v1/documents/DOC-HBL-H05/issue", "GET /v1/documents/DOC-HBL-H05", issue, 422)
	w.check("3. 签发 H05 的提单被拒，写明要先记客户的答复", strings.Contains(fmt.Sprint(refused), "DATE_CHANGE_UNANSWERED") &&
		strings.Contains(fmt.Sprint(refused), "record the customer's answer"), "%v", refused)

	// the customer accepts the later vessel: FUL records it, SEA takes it, the movement is finalized again, the draft
	// refreshed and approved again, and issued
	w.post(ops, "/v1/shipments/SH-H05/date-answers", "GET /v1/shipments/SH-H05", M{"link_no": number(h05, "current_link"), "answer": "ACCEPTED",
		"evidence_ref": "mail/h05-accepts-ever-glory.eml", "occurred_at": w.hours(42)})
	refresh("SH-H05", 43)
	w.post(ops, "/v1/ocean-movements/OM-2/finalize-doc-facts", "GET /v1/ocean-movements/OM-2", M{"occurred_at": w.hours(43)})
	w.post(dora, "/v1/documents/DOC-HBL-H05/refresh", "GET /v1/documents/DOC-HBL-H05", M{"reason": "the customer accepted EVER GLORY", "occurred_at": w.hours(43)})
	if dig(w.get(dora, "/v1/documents/DOC-HBL-H05"), "state") == "DRAFT" {
		w.post(dan, "/v1/documents/DOC-HBL-H05/approve", "GET /v1/documents/DOC-HBL-H05", M{"occurred_at": w.hours(43)})
	}
	issue["occurred_at"] = w.hours(44)
	w.post(lead, "/v1/documents/DOC-HBL-H05/issue", "GET /v1/documents/DOC-HBL-H05", issue)
	got, _ = w.toDos(ops, "consolidation_id=C-1&module=FUL")
	w.check("4. 操作员记下“客户接受新日期”后可以签发", dig(w.get(dora, "/v1/documents/DOC-HBL-H05"), "state") == "ISSUED" &&
		!slices.Contains(got, "FUL:DATE_CHANGE_AWAITING_CUSTOMER:SH-H05"), "%v, %v", dig(w.get(dora, "/v1/documents/DOC-HBL-H05"), "state"), got)

	// H04 is not held: no to-do, its HBL issued without an answer
	bill("H04", 44)
	w.post(lead, "/v1/documents/DOC-HBL-H04/issue", "GET /v1/documents/DOC-HBL-H04", issue)
	w.check("5. H04 不受影响", !slices.Contains(got, "FUL:DATE_CHANGE_AWAITING_CUSTOMER:SH-H04") && dig(w.get(dora, "/v1/documents/DOC-HBL-H04"), "state") == "ISSUED" &&
		len(list) > 0, "%v, %v", got, dig(w.get(dora, "/v1/documents/DOC-HBL-H04"), "state"))

	// the costs as V2.109's: box B's storage fee of 300.00 falls on H04 and H05 by 20:10
	w.post(fin, "/v1/fin/pools/P-1/costs", "GET /v1/fin/pools/P-1", M{"charge_code": "STORAGE", "description": "storage of box B", "method": "CHARGEABLE", "load_unit_no": 2,
		"cost": M{"party_id": "line-1", "amount": jcny(30_000)}, "reason": "storage of box B until EVER GLORY", "occurred_at": w.hours(45)})
	preview := w.post(fin, "/v1/fin/pools/P-1/previews", "GET /v1/fin/pools/P-1", M{"line_nos": []int{4}, "occurred_at": w.hours(45)})
	w.post(manager, fmt.Sprintf("/v1/fin/pools/P-1/previews/%v/submit", preview["version"]), "GET /v1/fin/pools/P-1", M{"occurred_at": w.hours(45)})
	w.bears("after the roll", map[string]int64{"H01": 106_000, "H02": 156_000, "H03": 56_000, "H04": 186_000, "H05": 96_000})
	var revenue, cost int64
	for _, h := range []string{"H01", "H02", "H03", "H04", "H05"} {
		p := w.get(fin, "/v1/fin/jobs/JOB-"+h+"/profit")
		revenue, cost = revenue+minor(p, "revenue"), cost+minor(p, "pool_cost")
	}
	w.check("6. 费用同 V2.109：收入 9,200，成本 6,000，毛利 3,200", revenue == 920_000 && cost == 600_000, "收入 %s，成本 %s", yuan(revenue), yuan(cost))
}
