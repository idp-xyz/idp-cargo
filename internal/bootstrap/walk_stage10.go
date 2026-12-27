package bootstrap

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Stage10 are the walks of stage 10 (V2.174; 验收标准_阶段10_收尾余项.md 四 3): a person's request from its opening to the
// copy and the close, through the API, with who may handle it; and a carrier's booking replies through the inbound
// connection to BOOK, with what waits on the to-do list. The ERP and the e-invoice provider over HTTP are walked in the
// test of stage 8's charges with a provider in the process (adapters_http_integration_test.go); they need a provider,
// which the trial has not.
var Stage10 = []Stage4Walk{
	{"personal-data", (*Walk).personalData},
	{"booking-reply", (*Walk).bookingReply},
	{"dangerous-goods", (*Walk).dangerousGoods}, // V2.175
	{"credit-hold", (*Walk).creditHold},         // V2.176: the worker serves the walk's tenant
}

// orgOf writes the forwarder's company and parties with their roles, without the address books (the stage 10 walks).
func (w *Walk) orgOf(parties map[string]string) {
	admin := w.as("ada", "admin")
	w.post(admin, "/v1/legal-entities", "", M{"legal_entity_id": "LE", "registered_name": "上海货代有限公司", "jurisdiction": "CN", "evidence_ref": "licence", "occurred_at": w.hours(0)})
	w.post(admin, "/v1/legal-entities/LE/verify", `"1"`, M{"occurred_at": w.hours(0)})
	for _, id := range sortedKeys(parties) {
		w.post(admin, "/v1/parties", "", M{"party_id": id, "legal_name": "Party " + id, "country_code": "CN", "occurred_at": w.hours(0)})
		w.post(admin, "/v1/parties/"+id+"/activate", `"1"`, M{"evidence_ref": "registry extract", "occurred_at": w.hours(0)})
		w.post(admin, "/v1/parties/"+id+"/roles", `"2"`, M{"legal_entity_id": "LE", "role_code": parties[id], "valid_from": w.At.Add(-time.Hour).Format(time.RFC3339),
			"evidence_ref": "contract", "occurred_at": w.hours(0)})
	}
}

// personalData: a person asks what the forwarder keeps of them (二 1, 五之一): the privacy staff open the request by
// the e-mail they give, the copy reads the version found of the hit confirmed, a note and the close; the operations
// staff may do none of it.
func (w *Walk) personalData() {
	w.orgOf(map[string]string{"shipper-pd": "SHIPPER"})
	ops, privacy := w.as("otto", "ops"), w.as("pia", "privacy")

	w.say("发货人的单证联系人：先是 Test Person A，后来换成了另一个人")
	w.post(ops, "/v1/parties/shipper-pd/contacts", `"0"`, M{"contact_id": "S-DOCS", "contact": M{"purposes": []string{"DOCUMENTS"}, "name": "Test Person A",
		"email": "docs-a@example.test"}, "default_for": []string{"DOCUMENTS"}})
	w.post(ops, "/v1/parties/shipper-pd/contacts/S-DOCS/change", `"1"`, M{"contact": M{"purposes": []string{"DOCUMENTS"}, "name": "Test Person C",
		"email": "docs-c@example.test"}, "reason": "Person A left"})

	w.say("Person A 来问我们存了他什么：隐私岗按他给的邮件开请求；操作员不能开")
	open := M{"kind": "ACCESS", "requester_reference": "TICKET-" + w.Tenant, "email": "Docs-A@Example.test", "occurred_at": w.hours(1)}
	w.refused("an operator opens a personal data request", ops, "/v1/personal-data-requests", "", open, http.StatusForbidden)
	r := w.post(privacy, "/v1/personal-data-requests", "", open)
	id, _ := r["request_id"].(string)
	hits := items(r, "hits")
	w.check("十 二 1：按邮件在组织联系人里找到他（第 1 版），请求里只有位置，没有邮件本身", id != "" && len(hits) == 1 && dig(hits[0], "context") == "ORG" &&
		fmt.Sprint(dig(hits[0], "versions")) == "[1]" && !strings.Contains(fmt.Sprint(r), "docs-a@"),
		"%v", r)

	w.say("隐私岗确认第 1 处是他本人，出副本：读的是查到的第 1 版，不是现在的联系人")
	copied := w.post(privacy, "/v1/personal-data-requests/"+id+"/copy", "", M{"hits": []int{1}, "occurred_at": w.hours(2)})
	versions := items(items(copied, "items")[0], "versions")
	w.check("十 五之一 修正一：副本是 Test Person A 的第 1 版，没有后来那个人", len(versions) == 1 && dig(versions[0], "values", "name") == "Test Person A" &&
		dig(versions[0], "values", "email") == "docs-a@example.test" && !strings.Contains(fmt.Sprint(copied), "Test Person C"), "%v", copied)
	reads := w.get(privacy, "/v1/parties/shipper-pd/contact-access?read_by=pia&since="+url.QueryEscape(w.At.Add(-time.Hour).Format(time.RFC3339))+
		"&until="+url.QueryEscape(time.Now().Add(time.Hour).Format(time.RFC3339))+"&limit=10")
	w.check("十 二 1：副本的读取记在组织的读取记录里，用途是本人请求", len(items(reads, "items")) == 1 && dig(items(reads, "items")[0], "purpose") == "DATA_SUBJECT_REQUEST",
		"%v", reads)

	w.say("记一笔做了什么，然后关单")
	w.post(privacy, "/v1/personal-data-requests/"+id+"/notes", "", M{"note": "the copy sent to the requester by registered mail", "occurred_at": w.hours(3)})
	closed := w.post(privacy, "/v1/personal-data-requests/"+id+"/close", "", M{"outcome": "answered with a copy", "occurred_at": w.hours(3)})
	w.check("十 二 1：请求关了，留着开单、副本、备注、关单四笔", dig(closed, "status") == "CLOSED" && len(items(closed, "events")) == 4, "%v", dig(closed, "status"))
	w.check("十 二 1：操作员读不到请求", w.status(ops, "/v1/personal-data-requests/"+id) == http.StatusForbidden, "")
	w.check("十 五之一 L4：隐私岗的待办按组织模块也能列", w.status(privacy, "/v1/to-dos?module=ORG") == http.StatusOK, "")
}

// bookingReply: a carrier's booking replies through its DCSA_BOOKING connection (四 1): RECEIVED records the
// acknowledgement, a CONFIRMED that lines up with the request records the confirmation, the same again is recorded only,
// a DECLINED records the carrier's decline, a CONFIRMED that does not line up waits on the to-do list with what the
// carrier confirmed, and a REJECTED records the rejection.
func (w *Walk) bookingReply() {
	w.orgOf(map[string]string{"line-1": "CARRIER"})
	admin, ops := w.as("ada", "admin"), w.as("otto", "ops")
	departs := w.At.Add(78 * time.Hour)
	cst := time.FixedZone("CST", 8*3600) // the port of loading's time: the request's departure date is its date there
	for _, id := range []string{"BK-R1", "BK-R2"} {
		w.post(ops, "/v1/bookings", "", M{"booking_id": id, "kind": "SEA_LCL_CONSOL_EQUIPMENT", "legal_entity_id": "LE", "carrier_party_id": "line-1",
			"consolidation_id": "C-" + id, "request": M{"legs": []M{{"loading": loc("CNSHA"), "discharge": loc("DEHAM"), "departure_date": departs.In(cst).Format(time.DateOnly)}},
				"capacity": M{"equipment": []M{{"size_type": "22G1", "count": 2}}}, "forwarder_reference": id}, "occurred_at": w.hours(1)})
		w.post(ops, "/v1/bookings/"+id+"/sent", `"1"`, M{"channel": "CARRIER_PORTAL", "evidence": w.mail("booking "+id, 1), "occurred_at": w.hours(1)})
	}

	w.say("管理员给船公司开订舱回复的入站连接（DCSA_BOOKING）")
	c := w.post(admin, "/v1/inbound-connections", "", M{"name": "Evergreen booking replies", "format": "DCSA_BOOKING", "carrier_party_id": "line-1", "occurred_at": w.hours(2)})
	conn, _ := c["connection_id"].(string)
	key, _ := base64.StdEncoding.DecodeString(fmt.Sprint(c["key"]))
	send := func(id string, notice M) (int, map[string]any) {
		body, _ := json.Marshal(M{"specversion": "1.0", "type": "org.dcsa.booking.v2", "time": time.Now().UTC().Format(time.RFC3339), "data": notice})
		return w.inbound(conn, key, w.Keys+id, body, "")
	}
	confirmed := func(booking, number string, units int) M {
		return M{"bookingStatus": "CONFIRMED", "carrierBookingReference": number, "booking": M{"references": []M{{"type": "CR", "value": booking}},
			"confirmedEquipments": []M{{"ISOEquipmentCode": "22G1", "units": units}},
			"transportPlan": []M{{"transportPlanStage": "MNC", "transportPlanStageSequenceNumber": 1, "modeOfTransport": "VESSEL",
				"loadLocation": M{"UNLocationCode": "CNSHA"}, "dischargeLocation": M{"UNLocationCode": "DEHAM"}, "vesselName": "EVER GIVEN",
				"carrierExportVoyageNumber": "0123W", "plannedDepartureDate": departs.In(cst).Format(time.RFC3339),
				"plannedArrivalDate": departs.Add(30 * 24 * time.Hour).In(cst).Format(time.RFC3339)}},
			"shipmentCutOffTimes": []M{{"cutOffDateTimeCode": "VCO", "cutOffDateTime": departs.Add(-36 * time.Hour).In(cst).Format(time.RFC3339)}}}}
	}

	w.say("船公司回 RECEIVED：BK-R1 记成承运人已收到")
	status, rc := send("BR-1", M{"bookingStatus": "RECEIVED", "carrierBookingRequestReference": "REQ-R1", "booking": M{"references": []M{{"type": "CR", "value": "BK-R1"}}}})
	w.check("十 四 1：RECEIVED 记成承运人已收到", status == http.StatusOK && outcomesOf(rc) == "DONE:APPLIED" &&
		dig(w.get(ops, "/v1/bookings/BK-R1"), "status") == "ACKNOWLEDGED", "%d %s", status, outcomesOf(rc))

	w.say("船公司确认 BK-R1：两个 22G1、船名航次、VGM 截止，和订舱一致，直接记确认")
	status, rc = send("BR-2", confirmed("BK-R1", "LINU-R1", 2))
	booking := w.get(ops, "/v1/bookings/BK-R1")
	numbered := false
	for _, ref := range items(booking, "references") {
		numbered = numbered || dig(ref, "type") == "BOOKING_NUMBER" && dig(ref, "value") == "LINU-R1"
	}
	w.check("十 四 1：对得上的确认直接记，订舱号记下", status == http.StatusOK && outcomesOf(rc) == "DONE:APPLIED" && dig(booking, "status") == "CONFIRMED" && numbered,
		"%d %s %v", status, outcomesOf(rc), dig(booking, "status"))

	w.say("同一个确认再来一次：只记下；船公司随后取消了 BK-R1（DECLINED）：记成承运人取消")
	status, rc = send("BR-2b", confirmed("BK-R1", "LINU-R1", 2))
	w.check("十 四 1：订舱已有的确认再来只记下", status == http.StatusOK && outcomesOf(rc) == "DONE:RECORDED", "%d %s", status, outcomesOf(rc))
	dated := confirmed("BK-R1", "LINU-R1", 2)
	leg := dated["booking"].(M)["transportPlan"].([]M)[0]
	leg["plannedDepartureDate"], leg["plannedArrivalDate"] = departs.In(cst).Format(time.DateOnly), departs.Add(30*24*time.Hour).UTC().Format(time.DateOnly)
	status, rc = send("BR-2d", dated)
	w.check("十二 八 1：只写日期的同一个确认（DCSA 2.0.4 的写法）也只记下", status == http.StatusOK && outcomesOf(rc) == "DONE:RECORDED", "%d %s", status, outcomesOf(rc))
	status, rc = send("BR-2c", M{"bookingStatus": "DECLINED", "carrierBookingReference": "linu-r1", "reason": "vessel omitted"})
	w.check("十 四 1：DECLINED 按订舱号（大小写不论）找到订舱，记成承运人取消", status == http.StatusOK && outcomesOf(rc) == "DONE:APPLIED" &&
		dig(w.get(ops, "/v1/bookings/BK-R1"), "status") == "DECLINED_BY_CARRIER", "%d %s", status, outcomesOf(rc))

	w.say("船公司确认 BK-R2 却只给一个 22G1：对不上，进待办，写明报文里确认的是什么")
	status, rc = send("BR-3", confirmed("BK-R2", "LINU-R2", 1))
	todo := false
	for _, t := range items(w.get(ops, "/v1/to-dos?module=PLATFORM"), "items") {
		todo = todo || dig(t, "kind") == ToDoInbound && strings.Contains(fmt.Sprint(dig(t, "why")), "equipment 1x22G1")
	}
	w.check("十 四 1：对不上的确认进入站待办，写明确认内容，订舱不动", status == http.StatusOK && outcomesOf(rc) == "TO_DO:TO_DO" && todo &&
		dig(w.get(ops, "/v1/bookings/BK-R2"), "status") == "REQUESTED", "%d %s", status, outcomesOf(rc))

	w.say("船公司又回 REJECTED：BK-R2 记成拒绝，带原因")
	status, rc = send("BR-4", M{"bookingStatus": "REJECTED", "booking": M{"references": []M{{"type": "CR", "value": "BK-R2"}}},
		"feedbacks": []M{{"code": "NO_SPACE", "message": "no space on the vessel"}}})
	w.check("十 四 1：REJECTED 记成拒绝", status == http.StatusOK && outcomesOf(rc) == "DONE:APPLIED" && dig(w.get(ops, "/v1/bookings/BK-R2"), "status") == "REJECTED",
		"%d %s", status, outcomesOf(rc))

	// V2.201 (阶段 12 九 5): the carrier declines a cancellation: said on the to-do list, recorded by hand, and the booking is
	// confirmed as it was, its capacity as before; it takes another change since
	w.say("要求取消 BK-R3，船公司不同意：待办写明登记“取消被拒”；登记后订舱回到已确认，舱位不变")
	w.post(ops, "/v1/bookings", "", M{"booking_id": "BK-R3", "kind": "SEA_LCL_CONSOL_EQUIPMENT", "legal_entity_id": "LE", "carrier_party_id": "line-1",
		"consolidation_id": "C-BK-R3", "request": M{"legs": []M{{"loading": loc("CNSHA"), "discharge": loc("DEHAM"), "departure_date": departs.In(cst).Format(time.DateOnly)}},
			"capacity": M{"equipment": []M{{"size_type": "22G1", "count": 2}}}, "forwarder_reference": "BK-R3"}, "occurred_at": w.hours(1)})
	w.post(ops, "/v1/bookings/BK-R3/sent", `"1"`, M{"channel": "CARRIER_PORTAL", "evidence": w.mail("booking BK-R3", 1), "occurred_at": w.hours(1)})
	status, rc = send("BR-5", confirmed("BK-R3", "LINU-R3", 2))
	w.check("BK-R3 已确认", status == http.StatusOK && outcomesOf(rc) == "DONE:APPLIED", "%d %s", status, outcomesOf(rc))
	const r3 = "/v1/bookings/BK-R3"
	now := func() string { return time.Now().UTC().Format(time.RFC3339Nano) }
	was := w.get(ops, r3)
	w.post(ops, r3+"/cancellation-request", "GET "+r3, M{"reason": "the customer postponed", "channel": "EMAIL", "evidence": w.mail("cancel BK-R3", 2), "occurred_at": now()})
	status, rc = send("BR-6", M{"bookingStatus": "CONFIRMED", "bookingCancellationStatus": "CANCELLATION_DECLINED", "carrierBookingReference": "LINU-R3", "reason": "gated in"})
	told := false
	for _, t := range items(w.get(ops, "/v1/to-dos?module=PLATFORM"), "items") {
		told = told || dig(t, "kind") == ToDoInbound && strings.Contains(fmt.Sprint(dig(t, "why")), r3+"/cancellation-refused")
	}
	w.check("阶段 12 九 5：船公司不同意取消，待办写明用“取消被拒”登记", status == http.StatusOK && outcomesOf(rc) == "TO_DO:TO_DO" && told, "%d %s", status, outcomesOf(rc))
	w.refused("取消被拒不写原因", ops, r3+"/cancellation-refused", "GET "+r3, M{"answer": M{"channel": "EMAIL", "evidence": w.mail("refused BK-R3", 3)}, "occurred_at": now()}, 422)
	w.post(ops, r3+"/cancellation-refused", "GET "+r3, M{"answer": M{"channel": "EMAIL", "evidence": w.mail("refused BK-R3", 3), "reason_text": "gated in"}, "occurred_at": now()})
	is := w.get(ops, r3)
	w.check("阶段 12 九 5：订舱回到已确认，舱位还是原来那一版", dig(is, "status") == "CONFIRMED" && fmt.Sprint(dig(is, "capacity")) == fmt.Sprint(dig(was, "capacity")), "%v", dig(is, "status"))
	w.post(ops, r3+"/cancellation-request", "GET "+r3, M{"reason": "the customer asks again", "channel": "EMAIL", "evidence": w.mail("cancel BK-R3 again", 4), "occurred_at": now()})
	w.check("以后还能再要求取消", dig(w.get(ops, r3), "status") == "CANCELLATION_REQUESTED", "%v", dig(w.get(ops, r3), "status"))
}

// dangerousGoods: the warehouse records the dangerous goods it finds on two houses (四之二), flammable liquid (3) and an
// oxidizer (5.1); the PMC built with both does not complete; the oxidizer comes off, the PMC is weighed again and
// completes. Only the warehouse records dangerous goods (by name).
func (w *Walk) dangerousGoods() {
	ops, wh := w.as("otto", "ops"), w.as("walt", "warehouse")
	departs := w.departs()
	houses := []airHouse{{"HU1", "party-a", 8, 400, 900_000, 48 * time.Hour, "C-U1"}, {"HU2", "party-b", 6, 300, 700_000, 48 * time.Hour, "C-U1"}}
	w.stage5Org()
	for _, h := range houses {
		w.plannedAirHouse(h, 1)
	}
	w.post(ops, "/v1/consolidations", "", M{"consolidation_id": "C-U1", "mode": "AIR", "kind": "AIR_CONSOL", "operating_legal_entity_id": "LE",
		"origin": iataAt("PVG"), "destination": iataAt("JFK"), "planned_departure": departs.Format(time.RFC3339),
		"house_cut_off": departs.Add(-12 * time.Hour).Format(time.RFC3339), "occurred_at": w.hours(8)})
	evidence := w.mail("BK-U1", 9)
	capacity := M{"pieces": 14, "gross_weight": kgm(700), "ulds": []M{{"type": "PMC", "count": 1, "deck": "MAIN_DECK", "max_gross_kg": 6800,
		"max_cargo_kg": 6680, "contour": "Q7", "basis": "主舱板位 B77F"}}}
	w.post(ops, "/v1/bookings", "", M{"booking_id": "BK-U1", "kind": "AIR_CONSOL", "legal_entity_id": "LE", "carrier_party_id": "airline-mu",
		"consolidation_id": "C-U1", "request": M{"legs": []M{{"loading": iataAt("PVG"), "discharge": iataAt("JFK"), "flight": "MU587",
			"departure_date": departs.Format(time.DateOnly)}}, "capacity": capacity, "handling_codes": []string{"DGR"}}, "occurred_at": w.hours(9)})
	w.post(ops, "/v1/bookings/BK-U1/sent", `"1"`, M{"channel": "CARRIER_PORTAL", "evidence": evidence, "occurred_at": w.hours(9)})
	w.post(ops, "/v1/bookings/BK-U1/confirmation", `"2"`, M{"answer": M{"channel": "EMAIL", "evidence": evidence, "references": []M{{"type": "MAWB_NUMBER",
		"value": "781-12345675"}}}, "lines": []M{{"capacity": capacity, "legs": []M{airLeg("MU587", departs)}}}, "occurred_at": w.hours(10)})
	for i, h := range houses {
		w.oneStep(ops, "/v1/operations/attach-house", "OP-ATTACH-"+h.id, M{"consolidation_id": "C-U1", "shipment_id": h.id,
			"house_bill": fmt.Sprintf("SHU%07d", i+1), "occurred_at": w.hours(11)})
		w.receiveMeasured(wh, "L-"+h.id, h, []int64{1_200_000, 900_000}[i], 12)
	}

	w.say("仓库收运检查：HU1 是易燃液体（3 类），HU2 是氧化剂（5.1 类），按托运人的危险品申报单记下；操作员不能记")
	dg := func(un, class string) M {
		return M{"items": []M{{"un_number": un, "class": class, "packing_group": "II"}}, "evidence": evidenceAt("DGD", "DGD-"+un, w.hours(12)),
			"occurred_at": w.hours(12)}
	}
	w.refused("an operator records dangerous goods", ops, "/v1/cargo-lots/L-HU1/dangerous-goods", "GET /v1/cargo-lots/L-HU1", dg("UN1203", "3"), http.StatusForbidden)
	w.post(wh, "/v1/cargo-lots/L-HU1/dangerous-goods", "GET /v1/cargo-lots/L-HU1", dg("UN1203", "3"))
	w.post(wh, "/v1/cargo-lots/L-HU2/dangerous-goods", "GET /v1/cargo-lots/L-HU2", dg("UN1479", "5.1"))
	lot := w.get(ops, "/v1/cargo-lots/L-HU2")
	w.check("十 四之二 1：批次上记着危险品和申报单", len(items(lot, "dangerous_goods")) == 1 && dig(items(lot, "dangerous_goods")[0], "class") == "5.1" &&
		len(items(lot, "dangerous_goods_records")) == 1, "%v", lot["dangerous_goods"])
	w.post(ops, "/v1/consolidations/C-U1/load-units", "GET /v1/consolidations/C-U1", M{"kind": "ULD", "type_code": "PMC", "deck": "MAIN_DECK",
		"occurred_at": w.hours(12)})
	w.post(ops, "/v1/consolidations/C-U1/close", "GET /v1/consolidations/C-U1", M{"occurred_at": w.hours(13)})

	w.say("两票打在同一块 PMC 上：完成打板被拒，写明 3 类和 5.1 类不能同板")
	origin := dig(w.get(ops, "/v1/consolidations/C-U1"), "current", "origin")
	x := "/v1/load-executions/X-U1"
	w.post(ops, "/v1/load-executions", "", M{"execution_id": "X-U1", "consolidation_id": "C-U1", "kind": "BUILD_UP", "facility": M{"location": origin,
		"code": "SHA-WH1"}, "load_unit_no": 1, "occurred_at": w.hours(14)})
	w.post(ops, x+"/start", `"1"`, M{"occurred_at": w.hours(14)})
	for _, h := range houses {
		w.post(ops, x+"/loaded", "GET "+x, M{"lot_id": "L-" + h.id, "packs": h.packs, "evidence": evidenceAt("WMS", "BUILD-"+h.id, w.hours(14)),
			"occurred_at": w.hours(14)})
	}
	w.post(ops, x+"/build-up/uld", "GET "+x, M{"uld_number": "PMC12345MU", "owner": "AIRLINE", "tare_kg": 110, "nets_kg": 15, "marked_max_gross_kg": 6800,
		"occurred_at": w.hours(14)})
	w.post(ops, x+"/build-up/checks", "GET "+x, M{"passed": true, "evidence": evidenceAt("WMS", "SVC-U1", w.hours(14)), "occurred_at": w.hours(14)})
	w.post(ops, x+"/build-up/weighings", "GET "+x, M{"gross_kg": 825, "scale": "SHA-WH1 platform scale", "ticket": evidenceAt("SCALE-3", "WT-U1", w.hours(14)),
		"occurred_at": w.hours(14)})
	complete := M{"contour_passed": true, "contour": "Q7", "position_pending": true, "tag_destination": "JFK", "tag": evidenceAt("PHOTO", "TAG-U1", w.hours(14)),
		"occurred_at": w.hours(14)}
	refused := w.refused("a PMC with classes 3 and 5.1", ops, x+"/build-up/complete", "GET "+x, complete, http.StatusUnprocessableEntity)
	w.check("十 四之二 2：3 类和 5.1 类同板，完成打板被拒，写明哪两票", strings.Contains(fmt.Sprint(refused), "UN1203 (class 3, lot L-HU1) and UN1479 (class 5.1, lot L-HU2) may not share a ULD"),
		"%v", refused)

	w.say("把 HU2 拆下来另走，重新过磅后完成打板")
	w.post(ops, x+"/unloaded", "GET "+x, M{"line_no": 2, "packs": 6, "reason": "UNSTUFFED", "gross_weight": kgm(300),
		"evidence": evidenceAt("WMS", "OFF-HU2", w.hours(15)), "occurred_at": w.hours(15)})
	w.post(ops, x+"/build-up/weighings", "GET "+x, M{"gross_kg": 525, "scale": "SHA-WH1 platform scale", "ticket": evidenceAt("SCALE-3", "WT-U1b", w.hours(15)),
		"occurred_at": w.hours(15)})
	complete["occurred_at"] = w.hours(15)
	w.post(ops, x+"/build-up/complete", "GET "+x, complete)
	built := w.get(ops, x)
	w.check("十 四之二 2：分开以后完成打板，板上只有 HU1（货重 400 千克）", number(built, "build_up", "completions", 0, "cargo_kg") == 400, "%v", built["build_up"])
}

// creditHold: a customer whose open jobs' revenue is over its credit limit is held by the worker at its next check
// (四之三 1), its reason saying what the worker saw; another within its limit is not. Once the limit is raised, the
// finance manager releases the hold, and the next check leaves it released.
func (w *Walk) creditHold() {
	w.twoBoxes(nil)
	fin, manager := w.as("finn", "finance"), w.as("mia", "finance-manager")
	debtor := func(party string) string { return "/v1/fin/legal-entities/LE/debtors/" + party }
	w.say("给两个客户开信用账户：party-h01 额度 1 元（它的未结收入远超额度），party-h02 额度 100 万元")
	w.post(fin, debtor("party-h01")+"/credit-terms", `"0"`, M{"limit": jcny(100), "payment_days": 30, "payment_basis": "INVOICE_DATE", "occurred_at": w.hours(21)})
	w.post(fin, debtor("party-h02")+"/credit-terms", `"0"`, M{"limit": jcny(100_000_000), "payment_days": 30, "payment_basis": "INVOICE_DATE", "occurred_at": w.hours(21)})

	w.say("后台程序检查：超额度的自动冻结，写明敞口和额度；额度内的不动")
	held := w.settled(func() bool { return dig(w.get(fin, debtor("party-h01")+"/credit"), "status") == "ON_HOLD" })
	account := w.get(fin, debtor("party-h01")+"/credit")
	holds := items(account, "holds")
	w.check("十 四之三 1：超额度的客户被后台程序自动冻结，理由写明敞口和额度", held && len(holds) == 1 && dig(holds[0], "code") == "OVER_LIMIT" &&
		strings.Contains(fmt.Sprint(dig(holds[0], "reason")), "automatic, by the worker: the exposure CNY") &&
		strings.Contains(fmt.Sprint(dig(holds[0], "reason")), "over the limit CNY 1.00"), "%v", account)
	w.check("十 四之三 1：额度内的客户不冻结", dig(w.get(fin, debtor("party-h02")+"/credit"), "status") == "OK", "")

	w.say("财务把额度调到 100 万元，财务经理解冻；下一轮检查不再冻结")
	now := func() string { return time.Now().UTC().Format(time.RFC3339Nano) } // after the worker's hold, dated at its clock
	w.post(fin, debtor("party-h01")+"/credit-terms", "GET "+debtor("party-h01")+"/credit", M{"limit": jcny(100_000_000), "payment_days": 30,
		"payment_basis": "INVOICE_DATE", "occurred_at": now()})
	w.post(manager, debtor("party-h01")+"/credit-holds/release", "GET "+debtor("party-h01")+"/credit", M{"reason": "limit raised after review", "occurred_at": now()})
	w.settled(func() bool { return false }) // a full check
	w.check("十 四之三 1：额度调高、解冻以后，后台程序不再冻结", dig(w.get(fin, debtor("party-h01")+"/credit"), "status") == "OK", "")

	// V2.177 (七): the rules are the company's settings fin.F10 and fin.F11
	// the proposer holds both settings permissions, so that only the four-eyes rule refuses its own approval (the review's L3)
	consultant, admin := w.as("cora", "consultant", "admin"), w.as("ada", "admin")
	w.say("公司把逾期冻结收紧到 15 天：收紧的设置提议人自己生效")
	tightened := w.post(consultant, "/v1/fin/settings-changes", "", M{"change_id": "CREDIT-15-DAYS", "reason": "the company's credit policy",
		"entries": []M{{"scope_kind": "TENANT", "key": "fin.F11", "value": "AFTER_15_DAYS"}}})
	w.check("十 七：收紧（逾期 15 天冻结）提议人自己生效", number(tightened, "version") > 0, "%v", tightened)
	w.say("公司决定不按超额度自动冻结：顾问提议把 fin.F10 改成 DO_NOT_HOLD（放宽，要另一人批准），提议人自己批不了，管理员批准")
	proposed := w.post(consultant, "/v1/fin/settings-changes", "", M{"change_id": "CREDIT-NO-LIMIT-HOLD", "reason": "the company holds over-limit accounts by hand",
		"entries": []M{{"scope_kind": "TENANT", "key": "fin.F10", "value": "DO_NOT_HOLD"}}})
	own := w.send(consultant, "/v1/fin/settings-changes/CREDIT-NO-LIMIT-HOLD/approve", "", w.key(), M{})
	approved := w.post(admin, "/v1/fin/settings-changes/CREDIT-NO-LIMIT-HOLD/approve", "", M{})
	inForce := map[string]any{}
	for _, it := range items(w.get(fin, "/v1/fin/settings?scope_kind=LEGAL_ENTITY&scope_id=LE"), "items") {
		inForce[fmt.Sprint(dig(it, "key"))] = dig(it, "value")
	}
	w.check("十 七：放宽的设置等另一人批准（提议人有批准权也不行）；批准后法人 LE 的 fin.F10 是 DO_NOT_HOLD，fin.F11 是公司的 15 天", number(proposed, "version") == 0 &&
		own.status == http.StatusUnprocessableEntity && strings.Contains(fmt.Sprint(own.body), "SETTINGS_SAME_ACTOR") && number(approved, "version") > 0 && inForce["fin.F10"] == "DO_NOT_HOLD" && inForce["fin.F11"] == "AFTER_15_DAYS",
		"%v, %d %v, %v, %v", proposed, own.status, own.body, approved, inForce)
	w.say("把 party-h02 的额度降到 1 元（敞口超过额度）；后台程序按设置不再冻结")
	w.post(fin, debtor("party-h02")+"/credit-terms", "GET "+debtor("party-h02")+"/credit", M{"limit": jcny(100), "payment_days": 30,
		"payment_basis": "INVOICE_DATE", "occurred_at": now()})
	w.settled(func() bool { return false }) // a full check
	h02 := w.get(fin, debtor("party-h02")+"/credit")
	w.check("十 七：fin.F10 = DO_NOT_HOLD 时，超额度的客户不被自动冻结", dig(h02, "status") == "OK" && dig(h02, "over_limit") == true, "%v", h02)
}
