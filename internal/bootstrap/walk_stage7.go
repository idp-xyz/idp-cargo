package bootstrap

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Stage7 are the walks of stage 7, customs (V2.148 onward), run through the API alone; the trial environment replays
// them (cargo-api -walk-stage7).
var Stage7 = []Stage4Walk{
	{"customs-cases", (*Walk).customsCases},
	{"customs-declaration", (*Walk).customsDeclaration},
}

// customsCases walks 验收标准_阶段7_报关与舱单.md 六 V2.148: the broker in ORG, who files on the orders, the legal entity's
// filing capability (the administrator's alone), the to-do of the shipments waiting for their case, a case a broker
// files (entrusted, with its documents) and one the exporter files.
func (w *Walk) customsCases() {
	w.airWorld(true, airHouses[:2]...)
	admin, ops, docs := w.as("ada", "admin"), w.as("otto", "ops"), w.as("dora", "docs")
	now := func() string { return time.Now().UTC().Format(time.RFC3339Nano) }

	w.say("ORG：报关行和它的海关编码，发货人的统一社会信用代码")
	w.post(admin, "/v1/parties", "", M{"party_id": "broker-cb", "legal_name": "上海报关有限公司", "country_code": "CN", "occurred_at": w.hours(0)})
	w.post(admin, "/v1/parties/broker-cb/activate", `"1"`, M{"evidence_ref": "registry extract", "occurred_at": w.hours(0)})
	w.post(admin, "/v1/parties/broker-cb/identifiers", `"2"`, M{"type": "CN_CUSTOMS", "country": "CN", "value": "3101980001", "evidence_ref": "海关备案"})
	w.post(admin, "/v1/parties/broker-cb/roles", `"3"`, M{"legal_entity_id": "LE", "role_code": "CUSTOMS_BROKER", "valid_from": w.hours(0),
		"evidence_ref": "报关代理协议", "occurred_at": w.hours(0)})
	w.post(admin, "/v1/parties/shipper-co/identifiers", "GET /v1/parties/shipper-co", M{"type": "CN_USCC", "country": "CN", "value": "91350100M000100Y43",
		"evidence_ref": "national enterprise credit system"})

	w.say("COM：HA1 由我们安排报关行，HA2 由客户自己报")
	w.post(ops, "/v1/orders/O-HA1/export-customs", "GET /v1/orders/O-HA1", M{"arrangement": "BROKER", "broker_party_id": "broker-cb", "occurred_at": w.hours(12)})
	w.post(ops, "/v1/orders/O-HA2/export-customs", "GET /v1/orders/O-HA2", M{"arrangement": "EXPORTER", "occurred_at": w.hours(12)})
	missing := func() []string {
		var out []string
		for _, i := range items(w.get(docs, "/v1/to-dos?module=CUS"), "items") {
			if dig(i, "kind") == ToDoMissingCustomsCase {
				out = append(out, dig(i, "shipment_id").(string))
			}
		}
		return out
	}
	w.check("待办：HA1、HA2 缺报关案（单证）", strings.Join(missing(), ",") == "HA1,HA2", "%v", missing())

	w.say("申报能力：只有管理员能录；L2 不开放")
	capability := M{"legal_entity_id": "LE", "filing_kind": "EXPORT_DECLARATION", "level": "L1",
		"brokers": []M{{"party_id": "broker-cb", "valid_from": w.hours(0), "evidence_ref": "报关企业备案回执", "evidence_sha256": strings.Repeat("ab", 32)}}}
	w.refused("操作员录申报能力", ops, "/v1/filing-capabilities", "", capability, 403)
	w.refused("L2", admin, "/v1/filing-capabilities", "", M{"legal_entity_id": "LE", "filing_kind": "EXPORT_DECLARATION", "level": "L2"}, 422)
	w.post(admin, "/v1/filing-capabilities", "", capability)
	in := w.get(docs, "/v1/filing-capabilities?legal_entity_id=LE&filing_kind=EXPORT_DECLARATION")
	w.check("申报能力：L1，报关行海关编码取自组织", in["level_in_force"] == "L1" && number(in, "version") == 1 &&
		dig(in, "brokers", 0, "customs_code") == "3101980001", "%v", in)

	w.say("报关案：HA1 报关行报（委托、随附单证），HA2 客户自己报")
	w.post(docs, "/v1/customs-cases", "", M{"case_id": "CC-HA1", "shipment_id": "HA1", "occurred_at": now()})
	w.refused("同一票货第二个案", docs, "/v1/customs-cases", "", M{"case_id": "CC-HA1-2", "shipment_id": "HA1", "occurred_at": now()}, 409)
	w.post(docs, "/v1/customs-cases", "", M{"case_id": "CC-HA2", "shipment_id": "HA2", "occurred_at": now()})
	w.post(docs, "/v1/customs-cases/CC-HA1/entrustments", "GET /v1/customs-cases/CC-HA1", M{"method": "ELECTRONIC", "reference": "单一窗口电子委托 E-1",
		"valid_from": w.hours(0), "occurred_at": now()})
	w.post(docs, "/v1/customs-cases/CC-HA1/documents", "GET /v1/customs-cases/CC-HA1", M{"document_id": "INV", "document_type": "COMMERCIAL_INVOICE",
		"reference": "INV-HA1", "issued_on": w.At.Format(time.DateOnly), "evidence_ref": "dms://inv-ha1", "occurred_at": now()})
	w.post(docs, "/v1/customs-cases/CC-HA1/documents", "GET /v1/customs-cases/CC-HA1", M{"document_id": "PL", "document_type": "PACKING_LIST",
		"reference": "PL-HA1", "evidence_ref": "dms://pl-ha1", "occurred_at": now()})
	w.refused("客户自己报的案没有委托", docs, "/v1/customs-cases/CC-HA2/entrustments", "GET /v1/customs-cases/CC-HA2", M{"method": "PAPER",
		"reference": "W-1", "valid_from": w.hours(0), "occurred_at": now()}, 422)
	ha1, ha2 := w.get(docs, "/v1/shipments/HA1/customs-case"), w.get(docs, "/v1/customs-cases/CC-HA2")
	w.check("HA1：报关行报，L1，已委托（处理中），两份单证，出口人用信用代码", ha1["status"] == "IN_PROGRESS" && ha1["level"] == "L1" &&
		ha1["broker_customs_code"] == "3101980001" && len(items(ha1, "documents")) == 2 && dig(ha1, "exporter", "identifier") == "91350100M000100Y43", "%v", ha1)
	w.check("HA2：客户自己报，L0", ha2["status"] == "OPEN" && ha2["level"] == "L0" && ha2["filer"] == "EXPORTER", "%v", ha2)
	w.check("待办：开了案就不再提示", len(missing()) == 0, "%v", missing())
}

// customsDeclaration walks 验收标准_阶段7_报关与舱单.md 六 V2.149 on the sea world: H01's house bill drafted in DOC, its
// case opened and entrusted to the broker; the declaration drafted with its facts from the case, ORG, the order and the
// house bill, saved with the goods lines, prepared; the PDF handed over; no answer, found not received; a corrected
// version handed over again and received; a hand-over blocked while the capability is suspended.
func (w *Walk) customsDeclaration() {
	w.twoBoxes(nil)
	admin, ops, docs, dan := w.as("ada", "admin"), w.as("otto", "ops"), w.as("dora", "docs"), w.as("dan", "docs")
	now := func() string { return time.Now().UTC().Format(time.RFC3339Nano) }

	w.say("单证：H01 的分提单草稿（海运单证事实先定稿）")
	w.post(ops, "/v1/ocean-movements/OM-1/finalize-doc-facts", "GET /v1/ocean-movements/OM-1", M{"occurred_at": w.hours(20)})
	w.post(docs, "/v1/issuance-authorities", "", M{"authority_id": "AUTH-HBL", "legal_entity_id": "LE", "kind": "HBL", "issue_place": "CNSHG",
		"qualification": "HBL authority", "validity": M{"from": w.hours(0), "until": nil}, "evidence_ref": "contracts/AUTH-HBL", "occurred_at": w.hours(20)})
	w.post(docs, "/v1/documents", "", M{"document_id": "DOC-HBL-H01", "kind": "HBL", "movement_id": "OM-1", "shipment_id": "SH-H01", "payment_indicator": "PREPAID",
		"release": "EXPRESS", "occurred_at": w.hours(20)})

	w.say("报关行、申报能力、H01 的报关案和委托")
	w.post(admin, "/v1/parties", "", M{"party_id": "broker-cb", "legal_name": "上海报关有限公司", "country_code": "CN", "occurred_at": w.hours(0)})
	w.post(admin, "/v1/parties/broker-cb/activate", `"1"`, M{"evidence_ref": "registry extract", "occurred_at": w.hours(0)})
	w.post(admin, "/v1/parties/broker-cb/identifiers", `"2"`, M{"type": "CN_CUSTOMS", "country": "CN", "value": "3101980001", "evidence_ref": "海关备案"})
	w.post(admin, "/v1/parties/broker-cb/roles", `"3"`, M{"legal_entity_id": "LE", "role_code": "CUSTOMS_BROKER", "valid_from": w.hours(0),
		"evidence_ref": "报关代理协议", "occurred_at": w.hours(0)})
	w.post(ops, "/v1/orders/O-H01/export-customs", "GET /v1/orders/O-H01", M{"arrangement": "BROKER", "broker_party_id": "broker-cb", "occurred_at": w.hours(20)})
	capability := M{"legal_entity_id": "LE", "filing_kind": "EXPORT_DECLARATION", "level": "L1",
		"brokers": []M{{"party_id": "broker-cb", "valid_from": w.hours(0), "evidence_ref": "报关企业备案回执"}}}
	w.post(admin, "/v1/filing-capabilities", "", capability)
	w.post(docs, "/v1/customs-cases", "", M{"case_id": "CC-H01", "shipment_id": "SH-H01", "occurred_at": now()})
	w.post(docs, "/v1/customs-cases/CC-H01/entrustments", "GET /v1/customs-cases/CC-H01", M{"method": "ELECTRONIC", "reference": "单一窗口电子委托 E-1",
		"valid_from": w.hours(0), "occurred_at": now()})

	w.say("报关单：起草（来源字段自动取），按发票和装箱单补商品行")
	const decl = "/v1/export-declarations/DECL-H01"
	data := M{"customs_of_exit": "2248", "trade_mode": "0110", "trade_country": "DE", "destination_country": "DE", "currency": "USD", "transaction_mode": "FOB"}
	w.post(docs, "/v1/customs-cases/CC-H01/declarations", "", M{"declaration_id": "DECL-H01", "data": data, "occurred_at": now()})
	v := w.get(docs, decl+"/versions/0")
	header := func(f string) string { s, _ := dig(v, "header", f, "value").(string); return s }
	source := func(f string) string { s, _ := dig(v, "header", f, "source").(string); return s }
	w.check("草稿：提运单号、船名航次、件数毛重来自分提单，出口人和申报单位编码来自报关案，名称来自组织；还不能定稿",
		strings.Contains(header("bill_number"), "*") && source("bill_number") == "DOC" && source("conveyance") == "DOC" && header("conveyance") != "" &&
			source("exporter_code") == "CASE" && source("exporter_name") == "ORG" && header("declaring_unit_code") == "3101980001" &&
			source("packs") == "DOC" && len(items(v, "problems")) > 0, "%v", v["header"])
	packs, _ := strconv.ParseInt(header("packs"), 10, 64)
	gross, _ := strconv.ParseFloat(header("gross_kg"), 64)
	grams := int64(gross*1000 + 0.5)
	kgOf := func(g int64) string { return strconv.FormatFloat(float64(g)/1000, 'f', -1, 64) }
	half, halfPacks := grams/2, packs/2
	lines := []M{
		{"hs_code": "9403900000", "name": "家具零件", "elements": "1|0|木制|无品牌", "quantity": "100", "unit": "千克", "legal_quantity": kgOf(half * 9 / 10),
			"legal_unit": "千克", "packs": halfPacks, "gross_kg": kgOf(half), "net_kg": kgOf(half * 9 / 10), "unit_price": "12.5", "total": "1250",
			"currency": "USD", "origin": "CN", "destination": "DE", "source_of_goods": "31159"},
		{"hs_code": "7318150000", "name": "螺钉", "elements": "1|0|钢制", "quantity": "2000", "unit": "个", "legal_quantity": kgOf((grams - half) * 9 / 10),
			"legal_unit": "千克", "packs": packs - halfPacks, "gross_kg": kgOf(grams - half), "net_kg": kgOf((grams - half) * 9 / 10), "unit_price": "0.375",
			"total": "750", "currency": "USD", "origin": "CN", "destination": "DE", "source_of_goods": "31159"}}
	data["net_kg"], data["total_amount"], data["lines"] = kgOf(half*9/10+(grams-half)*9/10), "2000", lines
	w.post(docs, decl+"/draft", "GET "+decl, M{"data": data, "occurred_at": now()})
	w.post(dan, decl+"/prepare", "GET "+decl, M{"occurred_at": now()})
	v = w.get(docs, decl+"/versions/1")
	w.check("定稿：第 1 版冻结，带内容摘要，没有待补的问题", v["status"] == "PREPARED" && len(fmt.Sprint(v["sha256"])) == 64 && len(items(v, "problems")) == 0,
		"%v %v", v["status"], v["problems"])

	w.say("交给报关行：报关资料 PDF 的摘要随交接记下；没有回音，查明没收到；改一版重交，报关行签收")
	pdf := w.get(docs, decl+"/versions/1/pdf")
	raw, _ := base64.StdEncoding.DecodeString(fmt.Sprint(pdf["pdf"]))
	sum := sha256.Sum256(raw)
	w.check("报关资料 PDF：同一版本每次出的字节相同，摘要对得上", strings.HasPrefix(string(raw), "%PDF-1.4") && pdf["sha256"] == hex.EncodeToString(sum[:]) &&
		w.get(docs, decl+"/versions/1/pdf")["sha256"] == pdf["sha256"], "%v", pdf["sha256"])
	w.post(docs, decl+"/hand-overs", "GET "+decl, M{"submission_id": "HO-1", "occurred_at": now()})
	d := w.get(docs, decl)
	w.check("已交给报关行：交接记下报关行、海关编码、申报能力版本和 PDF 摘要", d["status"] == "SUBMITTED" && dig(d, "hand_overs", 0, "pdf_sha256") == pdf["sha256"] &&
		dig(d, "hand_overs", 0, "broker_customs_code") == "3101980001" && dig(d, "hand_overs", 0, "status") == "SENT", "%v", d["hand_overs"])
	w.post(docs, "/v1/hand-overs/HO-1/outcomes", "GET "+decl, M{"outcome": "UNKNOWN", "occurred_at": now()})
	w.refused("结果未知时再交同一版", docs, decl+"/hand-overs", "GET "+decl, M{"submission_id": "HO-2", "occurred_at": now()}, 422)
	w.post(docs, "/v1/hand-overs/HO-1/outcomes", "GET "+decl, M{"outcome": "NOT_RECEIVED", "evidence_ref": "报关行回复邮件", "reason": "报关行没收到", "occurred_at": now()})
	data["marks"] = "H01/DE"
	w.post(docs, decl+"/draft", "GET "+decl, M{"data": data, "reason": "补上唛头", "occurred_at": now()})
	w.post(dan, decl+"/prepare", "GET "+decl, M{"occurred_at": now()})
	v = w.get(docs, decl+"/versions/2")
	w.check("第 2 版：写明原因，列出和第 1 版的差别（唛头）", v["reason"] == "补上唛头" && len(items(v, "changes")) == 2 &&
		dig(v, "changes", 0, "field") == "header.marks.source" && dig(v, "changes", 1, "to") == "H01/DE", "%v", v["changes"])

	w.post(admin, "/v1/filing-capabilities/suspend", "", M{"legal_entity_id": "LE", "filing_kind": "EXPORT_DECLARATION", "reason": "报关行信用降级"})
	w.refused("申报能力暂停时交接", docs, decl+"/hand-overs", "GET "+decl, M{"submission_id": "HO-2", "occurred_at": now()}, 422)
	d = w.get(docs, decl)
	w.check("申报受阻：拒绝，并记一条受阻的交接", dig(d, "hand_overs", 1, "status") == "BLOCKED" && strings.Contains(fmt.Sprint(dig(d, "hand_overs", 1, "block_reason")),
		"CUS_BROKER_NOT_IN_CAPABILITY"), "%v", d["hand_overs"])
	capability["reason"] = "信用恢复"
	w.post(admin, "/v1/filing-capabilities", "", capability)
	w.post(docs, decl+"/hand-overs", "GET "+decl, M{"submission_id": "HO-3", "occurred_at": now()})
	w.post(docs, "/v1/hand-overs/HO-3/outcomes", "GET "+decl, M{"outcome": "ACKNOWLEDGED", "evidence_ref": "报关行签收回执 R-88", "occurred_at": now()})
	d = w.get(docs, decl)
	states := []string{}
	for _, h := range items(d, "hand_overs") {
		states = append(states, fmt.Sprint(dig(h, "submission_id"))+" "+fmt.Sprint(dig(h, "status")))
	}
	w.check("报关行已签收第 2 版：HO-1 没收到、HO-2 受阻、HO-3 已签收", strings.Join(states, ", ") == "HO-1 FAILED, HO-2 BLOCKED, HO-3 ACKNOWLEDGED" &&
		dig(d, "hand_overs", 2, "version") == float64(2), "%v", states)
}
