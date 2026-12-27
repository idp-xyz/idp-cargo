package bootstrap

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// The walks of 验收标准_阶段7_报关与舱单.md 二十五 (V2.157): a sea house and an air house each from its customs case to its
// release, through the API alone.

// stage7Day is what both walks share: the people, the clock, and the checks of a release case and a shipment's steps.
type stage7Day struct {
	w                                         *Walk
	admin, ops, docs, dan, lead, comp1, comp2 string
}

func (w *Walk) stage7Day() stage7Day {
	return stage7Day{w: w, admin: w.as("ada", "admin"), ops: w.as("otto", "ops"), docs: w.as("dora", "docs"), dan: w.as("dan", "docs"),
		lead: w.as("lee", "docs", "finance-manager"), comp1: w.as("carla", "compliance"), comp2: w.as("chen", "compliance")}
}

func now7() string { return time.Now().UTC().Format(time.RFC3339Nano) }

// steps answers the shipment's timeline steps by code: their status.
func (d stage7Day) steps(shipment string) map[string]any {
	_, s := d.w.milestones(d.ops, "/v1/shipments/"+shipment+"/milestones")
	out := map[string]any{}
	for k, v := range s {
		out[k] = dig(v, "status")
	}
	return out
}

// agent registers the destination agent in ORG.
func (d stage7Day) agent(id, name, country string) {
	w := d.w
	w.post(d.admin, "/v1/parties", "", M{"party_id": id, "legal_name": name, "country_code": country, "occurred_at": w.hours(0)})
	w.post(d.admin, "/v1/parties/"+id+"/activate", `"1"`, M{"evidence_ref": "registry extract", "occurred_at": w.hours(0)})
	w.post(d.admin, "/v1/parties/"+id+"/roles", `"2"`, M{"legal_entity_id": "LE", "role_code": "OVERSEAS_AGENT", "valid_from": w.hours(0),
		"evidence_ref": "agency agreement", "occurred_at": w.hours(0)})
}

// release opens the house document's release case, overrides the credit FIN has not decided, checks the four conditions
// (want: SCREENING's result), authorizes the agent, records the instruction sent and the agent's release, closes it.
func (d stage7Day) release(caseID, document, agent, screening string) {
	w := d.w
	rel := "/v1/cargo-releases/" + caseID
	w.post(d.docs, "/v1/cargo-releases", "", M{"case_id": caseID, "document_id": document, "occurred_at": now7()})
	w.post(d.lead, rel+"/credit-override", "GET "+rel, M{"reason": "the controller approved the credit", "occurred_at": now7()})
	checked := w.post(d.docs, rel+"/check", "GET "+rel, M{"occurred_at": now7()})
	c := w.get(d.docs, rel)
	var got []string
	if checks := items(c, "checks"); len(checks) > 0 {
		for _, x := range items(checks[len(checks)-1].(map[string]any), "conditions") {
			got = append(got, fmt.Sprint(dig(x, "condition"))+" "+fmt.Sprint(dig(x, "result")))
		}
	}
	want := "CUSTOMS PASSED, DOCUMENT_CONTROL PASSED, CREDIT PASSED, SCREENING " + screening
	w.check("放货案：海关已放行、单证控制、信用（财务经理写原因放行）、筛查四项都过，可以授权", checked["phase"] == "READY" && strings.Join(got, ", ") == want,
		"%v %s", checked["phase"], strings.Join(got, ", "))
	w.post(d.docs, rel+"/authorize", "GET "+rel, M{"agent_party_id": agent, "channel": "EMAIL_PDF", "occurred_at": now7()})
	w.post(d.docs, rel+"/sendings/1/outcome", "GET "+rel, M{"outcome": "SENT", "reference": "mail " + caseID, "occurred_at": now7()})
	w.post(d.docs, rel+"/reports", "GET "+rel, M{"kind": "RELEASED", "delivered_to": "the consignee", "reported_at": now7(), "evidence_ref": "agent mail",
		"evidence_sha256": strings.Repeat("cd", 32), "occurred_at": now7()})
	closed := w.post(d.docs, rel+"/close", "GET "+rel, M{"reason": "the consignee collected the cargo", "occurred_at": now7()})
	w.check("授权给目的港代理、指令发出；代理报告已放货，授权用完，直接结案", closed["phase"] == "CLOSED", "%v", closed)
}

// seaEndToEnd walks 二十五 1 (V2.157) on the sea world: H01 from its customs case to its release. The declaration's walk
// first (filed, received, released, held for inspection and released again; a version rejected and filed again,
// accepted); customs releases it again; the two boxes on board, the bill issued; its house manifest another files,
// customs' acceptance recorded; the release case authorized to the destination agent, the agent's release reported,
// closed. Each step on H01's timeline.
func (w *Walk) seaEndToEnd() {
	w.customsDeclaration()
	d := w.stage7Day()
	w.say("海运全程（V2.157）：退单重交后海关受理，再放行（第二个人核对）")
	const decl, cc = "/v1/export-declarations/DECL-H01", "/v1/customs-cases/CC-H01"
	header := w.get(d.docs, decl+"/versions/3")
	bill := fmt.Sprint(dig(header, "header", "bill_number", "value"))
	w.post(d.docs, cc+"/receipts", "", M{"receipt_id": "REC-H01-7", "submission_id": "HO-4", "kind": "RELEASED", "source": "BROKER",
		"message_id": "单一窗口回执 REC-H01-7", "customs_at": now7(), "bill_no": bill, "evidence_ref": "报关行转来的回执 REC-H01-7",
		"evidence_sha256": strings.Repeat("ef", 32), "occurred_at": now7()})
	w.post(d.dan, "/v1/customs-receipts/REC-H01-7/verification", "GET /v1/customs-receipts/REC-H01-7", M{"occurred_at": now7()})
	s := d.steps("SH-H01")
	w.check("时间线：报关已受理、海关已放行", s["CUSTOMS_ACCEPTED"] == "ACHIEVED" && s["CUSTOMS_RELEASED"] == "ACHIEVED", "%v %v", s["CUSTOMS_ACCEPTED"],
		s["CUSTOMS_RELEASED"])

	w.say("两个箱装船，海运单证资料再定稿；分单按新资料刷新后核准、锁交易方、签发")
	w.loadOnBoard("CV-1", 30)
	w.loadOnBoard("CV-2", 31)
	w.post(d.ops, "/v1/ocean-movements/OM-1/finalize-doc-facts", "GET /v1/ocean-movements/OM-1", M{"occurred_at": w.hours(32)})
	w.post(d.docs, "/v1/documents/DOC-HBL-H01/refresh", "GET /v1/documents/DOC-HBL-H01", M{"reason": "the boxes on board", "occurred_at": w.hours(33)})
	w.post(d.dan, "/v1/documents/DOC-HBL-H01/approve", "GET /v1/documents/DOC-HBL-H01", M{"occurred_at": w.hours(33)})
	w.post(d.docs, "/v1/orders/O-H01/party-locks", "GET /v1/orders/O-H01", M{"holder_id": "DOC-HBL-H01", "occurred_at": w.hours(33)})
	w.post(d.lead, "/v1/documents/DOC-HBL-H01/issue", "GET /v1/documents/DOC-HBL-H01", M{"credit_override_reason": "the controller approved the credit",
		"occurred_at": w.hours(34)})
	w.check("分单签发", w.get(d.docs, "/v1/documents/DOC-HBL-H01")["state"] == "ISSUED", "")

	w.say("分舱单：法人没有分舱单申报能力，别人发（L0）；传输人转来海关受理")
	w.post(d.docs, "/v1/documents/DOC-HBL-H01/house-manifests/reconcile", "", M{"occurred_at": now7()})
	path, house := "", ""
	for _, it := range items(w.get(d.docs, "/v1/documents/DOC-HBL-H01/house-manifests"), "items") {
		if dig(it, "status") == "OPEN" {
			path, house = "/v1/house-manifests/"+fmt.Sprint(dig(it, "manifest_id")), fmt.Sprint(dig(it, "versions", 0, "content", "house_number"))
		}
	}
	if path != "" {
		w.post(d.docs, path+"/receipts", "GET "+path, M{"receipt_id": "R-H01-ACC", "kind": "ACCEPTED", "source": "TRANSMITTER", "message_id": "MSG-R-H01-ACC",
			"customs_at": now7(), "house_number": house, "evidence_ref": "transmitter mail", "evidence_sha256": strings.Repeat("ab", 32), "occurred_at": now7()})
	}
	s = d.steps("SH-H01")
	w.check("时间线：分舱单已受理", path != "" && s["HOUSE_MANIFEST_ACCEPTED"] == "ACHIEVED", "%v %v", path, s["HOUSE_MANIFEST_ACCEPTED"])

	w.say("放货：放货案四项都过，授权给目的港代理，代理报告放货后结案")
	d.agent("agent-de", "Hamburg Forwarding Agent GmbH", "DE")
	d.release("REL-H01", "DOC-HBL-H01", "agent-de", "NOT_ENABLED")
}

// airEndToEnd walks 二十五 1 (V2.157) on the air world: HA2 from its customs case to its release, under the screening
// gate. The consolidation tendered and departed, AIR's facts final, the house waybill issued; the gate enabled, the
// consignee listed: the declaration's hand-over blocked until compliance releases and reviews the hold; filed, accepted,
// released; the house manifest ours, handed to the transmitter and accepted; the release case authorized to the agent
// (screened), the agent's release reported, closed.
func (w *Walk) airEndToEnd() {
	w.airWorld(false, airHouses[1])
	d := w.stage7Day()
	sha := strings.Repeat("ab", 32)
	w.say("空运全程（V2.157）：组织补齐报关、舱单要的代码和电话，订单按组织重新取交易方")
	w.post(d.admin, "/v1/parties", "", M{"party_id": "broker-cb", "legal_name": "上海报关有限公司", "country_code": "CN", "occurred_at": w.hours(0)})
	w.post(d.admin, "/v1/parties/broker-cb/activate", `"1"`, M{"evidence_ref": "registry extract", "occurred_at": w.hours(0)})
	w.post(d.admin, "/v1/parties/broker-cb/identifiers", `"2"`, M{"type": "CN_CUSTOMS", "country": "CN", "value": "3101980001", "evidence_ref": "海关备案"})
	w.post(d.admin, "/v1/parties/broker-cb/roles", `"3"`, M{"legal_entity_id": "LE", "role_code": "CUSTOMS_BROKER", "valid_from": w.hours(0),
		"evidence_ref": "报关代理协议", "occurred_at": w.hours(0)})
	w.post(d.admin, "/v1/parties/shipper-co/identifiers", "GET /v1/parties/shipper-co", M{"type": "CN_USCC", "country": "CN", "value": "91350100M000100Y43",
		"evidence_ref": "national enterprise credit system"})
	w.post(d.admin, "/v1/parties/consignee-us/identifiers", "GET /v1/parties/consignee-us", M{"type": "REGISTRATION", "country": "US", "value": "NY-1234567",
		"evidence_ref": "New York registry"})
	hq := w.get(d.ops, "/v1/parties/shipper-co/addresses/HQ")
	address := M{"phone": "+86 21 5555 0101"}
	for _, k := range []string{"short_code", "purposes", "name", "lines", "city", "region", "postcode", "country_code"} {
		if v := hq[k]; v != nil && v != "" {
			address[k] = v
		}
	}
	w.post(d.ops, "/v1/parties/shipper-co/addresses/HQ/change", "GET /v1/parties/shipper-co/addresses", M{"address": address, "reason": "the office's phone"})
	for _, p := range [][2]string{{"SHIPPER", "shipper-co"}, {"CONSIGNEE", "consignee-us"}} {
		w.post(d.ops, "/v1/orders/O-HA2/parties", "GET /v1/orders/O-HA2", M{"party": M{"role": p[0], "party_id": p[1]},
			"reason": "the codes and the phone customs and the house manifest need", "occurred_at": w.hours(12)})
	}
	w.post(d.ops, "/v1/orders/O-HA2/export-customs", "GET /v1/orders/O-HA2", M{"arrangement": "BROKER", "broker_party_id": "broker-cb", "occurred_at": w.hours(12)})

	w.say("交运、起飞；空运单证资料定稿；分运单签发")
	w.tender("C-A1", "X-1", []string{"L-HA2"}, 18)
	w.post(d.ops, "/v1/cargo-lots/L-HA2/measurements", "GET /v1/cargo-lots/L-HA2", M{"gross_weight": kgm(206), "volume": M{"unit": "CMQ", "amount": 1_200_000},
		"method": "TERMINAL_WEIGHT", "evidence": evidenceAt("PVG-EASTERN", "WGT-HA2", w.hours(19)), "occurred_at": w.hours(19)})
	w.carrier("X-1", "DEPARTED", "", 4, w.flight("MU587", w.departs()), 20)
	w.fulTakes("HA2", 21)
	w.post(d.ops, "/v1/air-movements/AM-1/house-waybills/HA2/refresh", "GET /v1/air-movements/AM-1", M{"occurred_at": w.hours(21)})
	w.post(d.ops, "/v1/air-movements/AM-1/finalize-doc-facts", "GET /v1/air-movements/AM-1", M{"occurred_at": w.hours(22)})
	w.post(d.docs, "/v1/issuance-authorities", "", M{"authority_id": "AUTH-HAWB", "legal_entity_id": "LE", "kind": "HAWB", "issue_place": "CNPVG",
		"qualification": "HAWB authority", "validity": M{"from": w.hours(0), "until": nil}, "evidence_ref": "contracts/AUTH-HAWB", "occurred_at": w.hours(22)})
	w.post(d.docs, "/v1/documents", "", M{"document_id": "DOC-HAWB-HA2", "kind": "HAWB", "movement_id": "AM-1", "shipment_id": "HA2", "payment_indicator": "PREPAID",
		"handling_information": "keep dry", "occurred_at": w.hours(23)})
	w.post(d.dan, "/v1/documents/DOC-HAWB-HA2/approve", "GET /v1/documents/DOC-HAWB-HA2", M{"occurred_at": w.hours(23)})
	w.post(d.docs, "/v1/orders/O-HA2/party-locks", "GET /v1/orders/O-HA2", M{"holder_id": "DOC-HAWB-HA2", "occurred_at": w.hours(23)})
	w.post(d.lead, "/v1/documents/DOC-HAWB-HA2/issue", "GET /v1/documents/DOC-HAWB-HA2", M{"credit_override_reason": "the controller approved the credit",
		"occurred_at": w.hours(24)})
	w.check("分运单签发", w.get(d.docs, "/v1/documents/DOC-HAWB-HA2")["state"] == "ISSUED", "")

	w.say("合规：不可靠实体清单列了收货人的名称；开启筛查门")
	w.post(d.comp1, "/v1/screening-lists/CN-UEL/versions", "", M{"kind": "CN_UNRELIABLE_ENTITY", "title": "不可靠实体清单",
		"source_url": "https://www.mofcom.gov.cn/unreliable-entity-list", "retrieved_at": now7(), "sha256": sha,
		"entries": []M{{"name": "New York Consignee Inc", "country": "US"}}, "occurred_at": now7()})
	w.post(d.comp2, "/v1/screening-lists/CN-UEL/versions/1/verify", "", M{"occurred_at": now7()})
	w.post(d.comp1, "/v1/screening-gate", "", M{"enabled": true, "occurred_at": now7()})

	w.say("报关：申报能力、报关案、委托；报关单起草、定稿")
	w.post(d.admin, "/v1/filing-capabilities", "", M{"legal_entity_id": "LE", "filing_kind": "EXPORT_DECLARATION", "level": "L1",
		"brokers": []M{{"party_id": "broker-cb", "valid_from": w.hours(0), "evidence_ref": "报关企业备案回执"}}})
	w.post(d.docs, "/v1/customs-cases", "", M{"case_id": "CC-HA2", "shipment_id": "HA2", "occurred_at": now7()})
	w.post(d.docs, "/v1/customs-cases/CC-HA2/entrustments", "GET /v1/customs-cases/CC-HA2", M{"method": "ELECTRONIC", "reference": "单一窗口电子委托 E-HA2",
		"valid_from": w.hours(0), "occurred_at": now7()})
	const decl = "/v1/export-declarations/DECL-HA2"
	data := M{"customs_of_exit": "2244", "trade_mode": "0110", "trade_country": "US", "destination_country": "US", "currency": "USD", "transaction_mode": "FOB"}
	w.post(d.docs, "/v1/customs-cases/CC-HA2/declarations", "", M{"declaration_id": "DECL-HA2", "data": data, "occurred_at": now7()})
	v := w.get(d.docs, decl+"/versions/1")
	head := func(f string) string { s, _ := dig(v, "header", f, "value").(string); return s }
	packs, _ := strconv.ParseInt(head("packs"), 10, 64)
	gross, _ := strconv.ParseFloat(head("gross_kg"), 64)
	grams := int64(gross*1000 + 0.5)
	kg := func(g int64) string { return strconv.FormatFloat(float64(g)/1000, 'f', -1, 64) }
	data["net_kg"], data["total_amount"] = kg(grams*9/10), "1600"
	data["lines"] = []M{{"hs_code": "8471300000", "name": "便携式电脑", "elements": "1|0|笔记本|无品牌", "quantity": "40", "unit": "台", "legal_quantity": "40",
		"legal_unit": "台", "packs": packs, "gross_kg": kg(grams), "net_kg": kg(grams * 9 / 10), "unit_price": "40", "total": "1600", "currency": "USD",
		"origin": "CN", "destination": "US", "source_of_goods": "31159"}}
	w.post(d.docs, decl+"/draft", "GET "+decl, M{"data": data, "occurred_at": now7()})
	w.post(d.dan, decl+"/prepare", "GET "+decl, M{"occurred_at": now7()})

	w.say("筛查门：订单的交易方没筛过、收货人命中名单，交报关资料被拦；合规按订单筛查，放行、复核后交接")
	r := w.refused("交易方没筛过、收货人扣留时交报关资料", d.docs, decl+"/hand-overs", "GET "+decl, M{"submission_id": "HO-0", "occurred_at": now7()}, 422)
	w.check("拦下：写明没筛过的交易方", strings.Contains(fmt.Sprint(r), "was never screened"), "%v", r)
	screened := w.post(d.comp1, "/v1/orders/O-HA2/screening", "", M{"reason": "the declaration to hand over", "occurred_at": now7()})
	held := ""
	for _, x := range items(screened, "cases") {
		if c := w.get(d.comp1, "/v1/screening-cases/"+fmt.Sprint(x)); c["subject_id"] == "consignee-us" {
			held = fmt.Sprint(x)
		}
	}
	r = w.refused("收货人扣留时交报关资料", d.docs, decl+"/hand-overs", "GET "+decl, M{"submission_id": "HO-0", "occurred_at": now7()}, 422)
	w.check("拦下：写明扣留的收货人和筛查案", held != "" && strings.Contains(fmt.Sprint(r), "party consignee-us: screening case "+held+" is HELD"), "%v", r)
	w.post(d.comp1, "/v1/screening-cases/"+held+"/release", "GET /v1/screening-cases/"+held, M{"reason": "a namesake: another New York Consignee",
		"basis": "New York registry extract NY-1234567", "occurred_at": now7()})
	w.post(d.comp2, "/v1/screening-cases/"+held+"/review", "GET /v1/screening-cases/"+held, M{"reason": "agreed", "occurred_at": now7()})
	w.post(d.docs, decl+"/hand-overs", "GET "+decl, M{"submission_id": "HO-1", "occurred_at": now7()})
	w.post(d.docs, "/v1/hand-overs/HO-1/outcomes", "GET "+decl, M{"outcome": "ACKNOWLEDGED", "evidence_ref": "报关行签收回执 R-HA2", "occurred_at": now7()})

	w.say("回执：海关受理；放行（第二个人核对）")
	bill := fmt.Sprint(dig(w.get(d.docs, decl+"/versions/1"), "header", "bill_number", "value"))
	receipt := func(id, kind string) M {
		r := M{"receipt_id": id, "submission_id": "HO-1", "kind": kind, "source": "BROKER", "message_id": "单一窗口回执 " + id, "customs_at": now7(),
			"bill_no": bill, "evidence_ref": "报关行转来的回执 " + id, "evidence_sha256": strings.Repeat("ef", 32), "occurred_at": now7()}
		if kind == "ACCEPTED" {
			r["declaration_no"] = "224420261000054321"
		}
		return r
	}
	w.post(d.docs, "/v1/customs-cases/CC-HA2/receipts", "", receipt("REC-HA2-1", "ACCEPTED"))
	w.post(d.docs, "/v1/customs-cases/CC-HA2/receipts", "", receipt("REC-HA2-2", "RELEASED"))
	w.post(d.dan, "/v1/customs-receipts/REC-HA2-2/verification", "GET /v1/customs-receipts/REC-HA2-2", M{"occurred_at": now7()})
	s := d.steps("HA2")
	w.check("时间线：报关已受理、海关已放行", s["CUSTOMS_ACCEPTED"] == "ACHIEVED" && s["CUSTOMS_RELEASED"] == "ACHIEVED", "%v %v", s["CUSTOMS_ACCEPTED"],
		s["CUSTOMS_RELEASED"])

	w.say("分舱单：我们发（L1），交给舱单传输人，海关受理")
	w.post(d.admin, "/v1/parties", "", M{"party_id": "trans-hm", "legal_name": "上海舱单传输有限公司", "country_code": "CN", "occurred_at": w.hours(0)})
	w.post(d.admin, "/v1/parties/trans-hm/activate", `"1"`, M{"evidence_ref": "registry extract", "occurred_at": w.hours(0)})
	w.post(d.admin, "/v1/parties/trans-hm/identifiers", `"2"`, M{"type": "CN_CUSTOMS", "country": "CN", "value": "3101980002", "evidence_ref": "海关备案"})
	w.post(d.admin, "/v1/parties/trans-hm/roles", `"3"`, M{"legal_entity_id": "LE", "role_code": "MANIFEST_TRANSMITTER", "valid_from": w.hours(0),
		"evidence_ref": "舱单传输协议", "occurred_at": w.hours(0)})
	w.post(d.admin, "/v1/filing-capabilities", "", M{"legal_entity_id": "LE", "filing_kind": "HOUSE_MANIFEST", "level": "L1",
		"brokers": []M{{"party_id": "trans-hm", "valid_from": w.hours(0), "evidence_ref": "舱单传输人备案", "evidence_sha256": sha}}})
	w.post(d.docs, "/v1/documents/DOC-HAWB-HA2/house-manifests/reconcile", "", M{"occurred_at": now7()})
	path, house := "", ""
	var problems any
	for _, it := range items(w.get(d.docs, "/v1/documents/DOC-HAWB-HA2/house-manifests"), "items") {
		if dig(it, "status") == "OPEN" {
			path, house = "/v1/house-manifests/"+fmt.Sprint(dig(it, "manifest_id")), fmt.Sprint(dig(it, "versions", 0, "content", "house_number"))
			problems = dig(it, "versions", 0, "problems")
		}
	}
	w.check("空运分舱单：L1，数据不缺", path != "" && len(items(map[string]any{"p": problems}, "p")) == 0, "%v %v", path, problems)
	if path != "" {
		x := w.get(d.docs, path)
		w.check("没设空运时限的写明没有设（V2.201）；这票已经报关，也写明", dig(x, "no_deadline") == "AIR_LIMIT_NOT_SET" && dig(x, "deadline_at") == nil &&
			dig(x, "export_declaration") == "DECLARED", "%v %v", dig(x, "no_deadline"), dig(x, "export_declaration"))
		w.post(d.dan, path+"/prepare", "GET "+path, M{"occurred_at": now7()})
		w.post(d.docs, path+"/hand-overs", "GET "+path, M{"submission_id": "HMS-HA2-1", "transmitter_party_id": "trans-hm", "occurred_at": now7()})
		w.post(d.docs, path+"/receipts", "GET "+path, M{"receipt_id": "R-HA2-ACC", "submission_id": "HMS-HA2-1", "kind": "ACCEPTED", "source": "TRANSMITTER",
			"message_id": "MSG-R-HA2-ACC", "customs_at": now7(), "house_number": house, "evidence_ref": "transmitter mail", "evidence_sha256": sha, "occurred_at": now7()})
	}
	s = d.steps("HA2")
	w.check("时间线：分舱单已受理", s["HOUSE_MANIFEST_ACCEPTED"] == "ACHIEVED", "%v", s["HOUSE_MANIFEST_ACCEPTED"])

	w.say("放货：目的港代理先筛查；放货案四项都过（筛查门开着：筛查通过），授权、代理报告放货、结案")
	d.agent("agent-us", "New York Forwarding Agent LLC", "US")
	w.post(d.comp1, "/v1/parties/agent-us/screening", "", M{"reason": "the destination agent", "occurred_at": now7()})
	d.release("REL-HA2", "DOC-HAWB-HA2", "agent-us", "PASSED")
}
