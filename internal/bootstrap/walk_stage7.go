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
	{"house-manifest", (*Walk).houseManifest},
	{"house-manifest-tracking", (*Walk).houseManifestTracking},
	{"cargo-release", (*Walk).cargoRelease},
	{"screening", (*Walk).screening},
	{"screening-gate", (*Walk).screeningGate},
	{"sea-end-to-end", (*Walk).seaEndToEnd},
	{"air-end-to-end", (*Walk).airEndToEnd},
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
	w.gateAt(docs, decl+"/hand-overs", "GET "+decl, M{"submission_id": "HO-0", "occurred_at": now()}, "O-H01")
	w.post(docs, decl+"/hand-overs", "GET "+decl, M{"submission_id": "HO-1", "occurred_at": now()})
	w.ungateAfter()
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

	// V2.150 (六 V2.150 1-5): customs' receipts, forwarded by the broker; a release and an inspection checked by a second
	// person; the release evidence issued, taken back by a later inspection, issued again
	w.say("回执：报关行转来受理（带报关单号）；放行要第二个人核对；之后查验收回放行，再放行再出一版")
	bill := fmt.Sprint(dig(v, "header", "bill_number", "value"))
	// customs' times follow HO-3's hand-over (not before it: 十二), in steps of 10µs: the walk runs within moments of it
	sent, _ := time.Parse(time.RFC3339Nano, fmt.Sprint(dig(d, "hand_overs", 2, "sent_at")))
	at := func(n int) string { return sent.Add(time.Duration(n) * 10 * time.Microsecond).Format(time.RFC3339Nano) }
	receipt := func(id, kind string, n int) M {
		r := M{"receipt_id": id, "submission_id": "HO-3", "kind": kind, "source": "BROKER", "message_id": "单一窗口回执 " + id, "customs_at": at(n),
			"bill_no": bill, "evidence_ref": "报关行转来的回执 " + id, "evidence_sha256": strings.Repeat("ef", 32), "occurred_at": now()}
		if kind == "ACCEPTED" {
			r["declaration_no"] = "224820261000012345"
		}
		return r
	}
	const cc, rec = "/v1/customs-cases/CC-H01", "/v1/customs-receipts/"
	r := w.post(docs, cc+"/receipts", "", receipt("REC-H01-1", "ACCEPTED", 1))
	d = w.get(docs, decl)
	w.check("受理：号码对上，直接算核对通过；报关单显示已受理和报关单号", r["status"] == "VERIFIED" && d["status"] == "ACCEPTED" &&
		dig(d, "filing", "declaration_no") == "224820261000012345", "%v %v", r, d["filing"])
	r = w.post(docs, cc+"/receipts", "", receipt("REC-H01-2", "RELEASED", 2))
	w.check("放行：等第二个人核对，还不算", r["status"] == "PENDING" && w.get(docs, cc)["status"] == "IN_PROGRESS", "%v", r)
	w.refused("记录的人自己核对放行", docs, rec+"REC-H01-2/verification", "GET "+rec+"REC-H01-2", M{"occurred_at": now()}, 422)
	w.post(dan, rec+"REC-H01-2/verification", "GET "+rec+"REC-H01-2", M{"occurred_at": now()})
	release := w.get(docs, "/v1/shipments/SH-H01/customs-release")
	w.check("放行证据第 1 版：L1，依据报关行转来的放行回执；报关案已放行", release["status"] == "RELEASED" && release["level"] == "L1" &&
		dig(release, "versions", 0, "receipt_ids", 0) == "REC-H01-2" && dig(release, "versions", 0, "sources", 0) == "BROKER" &&
		w.get(docs, cc)["status"] == "RELEASED", "%v", release)
	w.refused("报出去的案取消", docs, cc+"/cancel", "GET "+cc, M{"reason": "客户改主意", "occurred_at": now()}, 422)
	w.post(docs, cc+"/receipts", "", receipt("REC-H01-3", "INSPECTION", 3))
	w.post(dan, rec+"REC-H01-3/verification", "GET "+rec+"REC-H01-3", M{"occurred_at": now()})
	release = w.get(docs, "/v1/shipments/SH-H01/customs-release")
	c := w.get(docs, cc)
	w.check("查验：放行证据出第 2 版收回，写明原因；报关案显示扣货", release["status"] == "REVOKED" && number(release, "version") == 2 &&
		strings.HasPrefix(fmt.Sprint(dig(release, "versions", 1, "reason")), "held") && c["held"] == true && c["status"] == "IN_PROGRESS", "%v %v", release, c)
	// V2.151 (十三): the hold is an exception case of H01's, the documents staff's, until a release after it
	holdCases := func() []any {
		w.post(ops, "/v1/shipments/SH-H01/exception-cases/refresh", "", M{"occurred_at": now()})
		var out []any
		for _, it := range items(w.get(ops, "/v1/exception-cases?shipment_id=SH-H01&all=true"), "items") {
			if dig(it, "kind") == "CUSTOMS_HOLD" {
				out = append(out, it)
			}
		}
		return out
	}
	held := holdCases()
	w.check("跟踪：查验是 H01 的异常“查验或扣货”，高，单证处理", len(held) == 1 && dig(held[0], "severity") == "HIGH" && dig(held[0], "role") == "docs" &&
		dig(held[0], "status") == "PENDING", "%v", held)
	if len(held) == 1 {
		id := fmt.Sprint(dig(held[0], "case_id"))
		w.post(docs, "/v1/exception-cases/"+id+"/take", "GET /v1/exception-cases/"+id, M{"occurred_at": now()})
		w.check("单证员接手这个异常", w.get(docs, "/v1/exception-cases/"+id)["status"] == "IN_PROGRESS", "%v", w.get(docs, "/v1/exception-cases/"+id))
	}
	w.post(docs, cc+"/receipts", "", receipt("REC-H01-4", "RELEASED", 4))
	w.post(dan, rec+"REC-H01-4/verification", "GET "+rec+"REC-H01-4", M{"occurred_at": now()})
	release = w.get(docs, "/v1/shipments/SH-H01/customs-release")
	w.check("查验后再放行：放行证据第 3 版，扣货解除", release["status"] == "RELEASED" && number(release, "version") == 3 && w.get(docs, cc)["status"] == "RELEASED",
		"%v", release)
	held = holdCases()
	_, h01 := w.milestones(ops, "/v1/shipments/SH-H01/milestones")
	_, h02 := w.milestones(ops, "/v1/shipments/SH-H02/milestones")
	w.check("跟踪：放行后异常自动结束；H01 的时间线“海关受理”“海关放行”已完成，没有报关安排的 H02 不适用",
		len(held) == 1 && dig(held[0], "status") == "RESOLVED" && dig(h01["CUSTOMS_ACCEPTED"], "status") == "ACHIEVED" &&
			dig(h01["CUSTOMS_RELEASED"], "status") == "ACHIEVED" && dig(h02["CUSTOMS_RELEASED"], "status") == "NOT_APPLICABLE",
		"%v; H01 %v %v; H02 %v", held, h01["CUSTOMS_ACCEPTED"], h01["CUSTOMS_RELEASED"], h02["CUSTOMS_RELEASED"])
	// the review of V2.151, M2: a case opened with its filer named, the order recording none, makes the steps apply
	w.post(docs, "/v1/customs-cases", "", M{"case_id": "CC-H02", "shipment_id": "SH-H02", "filer": "EXPORTER", "occurred_at": now()})
	_, h02 = w.milestones(ops, "/v1/shipments/SH-H02/milestones")
	w.check("H02 的订单没写谁来报，但开了报关案（写明客户自己报）：报关两步适用，未完成", dig(h02["CUSTOMS_RELEASED"], "status") == "PENDING", "%v", h02["CUSTOMS_RELEASED"])

	w.say("退单：交接作废、放行收回，开“报关退单”异常；改版重交、海关受理后自动结束")
	rejection := receipt("REC-H01-5", "REJECTED", 5)
	rejection["reason"] = "商品编码与申报要素不符"
	w.post(docs, cc+"/receipts", "", rejection)
	cases := func(kind string) []any {
		w.post(ops, "/v1/shipments/SH-H01/exception-cases/refresh", "", M{"occurred_at": now()})
		var out []any
		for _, it := range items(w.get(ops, "/v1/exception-cases?shipment_id=SH-H01&all=true"), "items") {
			if dig(it, "kind") == kind {
				out = append(out, it)
			}
		}
		return out
	}
	rejected := cases("DECLARATION_REJECTED")
	_, h01 = w.milestones(ops, "/v1/shipments/SH-H01/milestones")
	d = w.get(docs, decl)
	w.check("退单：HO-3 作废，报关单显示退单；“报关退单”异常，中；海关放行回到未完成", dig(d, "hand_overs", 2, "status") == "RETURNED" && d["status"] == "REJECTED" &&
		len(rejected) == 1 && dig(rejected[0], "severity") == "MEDIUM" && dig(rejected[0], "status") == "PENDING" &&
		dig(h01["CUSTOMS_RELEASED"], "status") == "PENDING", "%v %v %v", d["status"], rejected, h01["CUSTOMS_RELEASED"])
	data["marks"] = "H01/DE/2"
	w.post(docs, decl+"/draft", "GET "+decl, M{"data": data, "reason": "按退单原因改商品编码说明", "occurred_at": now()})
	w.post(dan, decl+"/prepare", "GET "+decl, M{"occurred_at": now()})
	w.post(docs, decl+"/hand-overs", "GET "+decl, M{"submission_id": "HO-4", "occurred_at": now()})
	w.post(docs, "/v1/hand-overs/HO-4/outcomes", "GET "+decl, M{"outcome": "ACKNOWLEDGED", "evidence_ref": "报关行签收回执 R-91", "occurred_at": now()})
	d = w.get(docs, decl)
	sent, _ = time.Parse(time.RFC3339Nano, fmt.Sprint(dig(d, "hand_overs", 3, "sent_at")))
	again := receipt("REC-H01-6", "ACCEPTED", 1)
	again["submission_id"], again["declaration_no"] = "HO-4", "224820261000012399"
	w.post(docs, cc+"/receipts", "", again)
	rejected = cases("DECLARATION_REJECTED")
	w.check("重交的第 3 版被受理：“报关退单”异常自动结束", len(rejected) == 1 && dig(rejected[0], "status") == "RESOLVED" && w.get(docs, decl)["status"] == "ACCEPTED",
		"%v", rejected)
}

// houseManifest walks 验收标准_阶段7_报关与舱单.md 六 V2.151 (V2.152, 十五 and 十六) on the sea world: H01's house bill
// approved in DOC; its house manifest reconciled from it (the worker does so on DOC's events; here by hand), listed as a
// to-do of the documents staff, with what its data lacks.
func (w *Walk) houseManifest() {
	w.twoBoxes(nil)
	ops, docs, dan := w.as("otto", "ops"), w.as("dora", "docs"), w.as("dan", "docs")
	now := func() string { return time.Now().UTC().Format(time.RFC3339Nano) }
	w.say("单证：H01 的分提单定稿")
	w.post(ops, "/v1/ocean-movements/OM-1/finalize-doc-facts", "GET /v1/ocean-movements/OM-1", M{"occurred_at": w.hours(20)})
	w.post(docs, "/v1/issuance-authorities", "", M{"authority_id": "AUTH-HBL", "legal_entity_id": "LE", "kind": "HBL", "issue_place": "CNSHG",
		"qualification": "HBL authority", "validity": M{"from": w.hours(0), "until": nil}, "evidence_ref": "contracts/AUTH-HBL", "occurred_at": w.hours(20)})
	w.post(docs, "/v1/documents", "", M{"document_id": "DOC-HBL-H01", "kind": "HBL", "movement_id": "OM-1", "shipment_id": "SH-H01", "payment_indicator": "PREPAID",
		"release": "EXPRESS", "occurred_at": w.hours(20)})
	before := w.post(docs, "/v1/documents/DOC-HBL-H01/house-manifests/reconcile", "", M{"occurred_at": now()})
	w.check("分单还是草稿：不开分舱单", len(items(before, "manifests")) == 0, "%v", before)
	w.post(dan, "/v1/documents/DOC-HBL-H01/approve", "GET /v1/documents/DOC-HBL-H01", M{"occurred_at": w.hours(21)})

	w.say("分舱单：按核准的分单起草，待办提示单证员")
	r := w.post(docs, "/v1/documents/DOC-HBL-H01/house-manifests/reconcile", "", M{"occurred_at": now()})
	list := w.get(docs, "/v1/documents/DOC-HBL-H01/house-manifests")
	m := items(list, "items")
	var hm map[string]any
	if len(m) == 1 {
		hm, _ = m[0].(map[string]any)
	}
	w.check("一张分单一份分舱单：数据取自分单，L0（法人还没有分舱单申报能力，别人发）", len(items(r, "manifests")) == 1 && hm != nil && hm["level"] == "L0" &&
		dig(hm, "versions", 0, "content", "house_number") != "" && dig(hm, "versions", 0, "content", "master_number") != "", "%v", list)
	again := w.post(docs, "/v1/documents/DOC-HBL-H01/house-manifests/reconcile", "", M{"occurred_at": now()})
	w.check("分单没变，再对一次不动", len(items(again, "manifests")) == 0, "%v", again)
	problems, reminders := fmt.Sprint(dig(hm, "versions", 0, "problems")), fmt.Sprint(dig(hm, "versions", 0, "reminders"))
	w.check("缺什么列出来：发货人的单位电话；收发货人的企业代码只提醒，不算缺（V2.201）", strings.Contains(problems, "shipper.phone") && !strings.Contains(problems, ".code") &&
		strings.Contains(reminders, "shipper.code") && strings.Contains(reminders, "consignee.code"), "%v; %v", problems, reminders)
	if hm != nil {
		path := "/v1/house-manifests/" + fmt.Sprint(hm["manifest_id"])
		w.refused("缺数据的分舱单定稿", dan, path+"/prepare", "GET "+path, M{"occurred_at": now()}, 422)
		todo := false
		for _, i := range items(w.get(docs, "/v1/to-dos?module=CUS"), "items") {
			todo = todo || dig(i, "kind") == ToDoManifestToUpdate && dig(i, "subject") == hm["manifest_id"]
		}
		w.check("待办：L0 的分舱单不用我们交，不提示", !todo, "%v", todo)
	}
}

// houseManifestTracking walks 十七 (V2.153) on the sea world: H01's house manifest another files (L0, opened before the
// capability), customs' acceptance recorded: H01's documents step 分舱单已受理; H02's ours (L1), ORG and its order giving
// it complete data, handed over to the transmitter: its time limit near once the lead is set, a case; customs returns it,
// a case; H01, answered, stays L0 once the capability is L1 (十八 2).
func (w *Walk) houseManifestTracking() {
	w.twoBoxes(nil)
	admin, ops, docs, dan, lee := w.as("ada", "admin"), w.as("otto", "ops"), w.as("dora", "docs"), w.as("dan", "docs"), w.as("lee", "ops-supervisor")
	now := func() string { return time.Now().UTC().Format(time.RFC3339Nano) }
	sha := strings.Repeat("ab", 32)
	manifestOf := func(document string) (string, map[string]any) {
		for _, it := range items(w.get(docs, "/v1/documents/"+document+"/house-manifests"), "items") {
			if dig(it, "status") == "OPEN" {
				return "/v1/house-manifests/" + fmt.Sprint(dig(it, "manifest_id")), it.(map[string]any)
			}
		}
		return "", nil
	}
	cases := func(shipment, kind string) []any {
		var out []any
		for _, it := range items(w.get(ops, "/v1/exception-cases?shipment_id="+shipment+"&all=true"), "items") {
			if dig(it, "kind") == kind {
				out = append(out, it)
			}
		}
		return out
	}
	receipt := func(path, id, submission, kind, house, reason string) {
		body := M{"receipt_id": id, "kind": kind, "source": "TRANSMITTER", "message_id": "MSG-" + id, "customs_at": now(), "house_number": house,
			"evidence_ref": "transmitter mail " + id, "evidence_sha256": sha, "occurred_at": now()}
		if submission != "" {
			body["submission_id"] = submission
		}
		if reason != "" {
			body["reason"] = reason
		}
		w.post(docs, path+"/receipts", "GET "+path, body)
	}
	bill := func(h string, hour int) {
		id := "DOC-HBL-" + h
		w.post(docs, "/v1/documents", "", M{"document_id": id, "kind": "HBL", "movement_id": "OM-1", "shipment_id": "SH-" + h, "payment_indicator": "PREPAID",
			"release": "EXPRESS", "occurred_at": w.hours(hour)})
		w.post(dan, "/v1/documents/"+id+"/approve", "GET /v1/documents/"+id, M{"occurred_at": w.hours(hour)})
		w.post(docs, "/v1/documents/"+id+"/house-manifests/reconcile", "", M{"occurred_at": now()})
	}

	w.say("H01：法人还没有分舱单申报能力，分舱单别人发（L0）；记下海关受理，单证组“分舱单已受理”完成")
	w.post(ops, "/v1/ocean-movements/OM-1/finalize-doc-facts", "GET /v1/ocean-movements/OM-1", M{"occurred_at": w.hours(20)})
	w.post(docs, "/v1/issuance-authorities", "", M{"authority_id": "AUTH-HBL", "legal_entity_id": "LE", "kind": "HBL", "issue_place": "CNSHG",
		"qualification": "HBL authority", "validity": M{"from": w.hours(0), "until": nil}, "evidence_ref": "contracts/AUTH-HBL", "occurred_at": w.hours(20)})
	_, h01 := w.milestones(ops, "/v1/shipments/SH-H01/milestones")
	w.check("单证组有“分舱单已受理”，还没完成", dig(h01["HOUSE_MANIFEST_ACCEPTED"], "status") == "PENDING" &&
		dig(h01["HOUSE_MANIFEST_ACCEPTED"], "group") == "DOCUMENTS", "%v", h01["HOUSE_MANIFEST_ACCEPTED"])
	bill("H01", 21)
	p01, m01 := manifestOf("DOC-HBL-H01")
	w.check("H01 的分舱单 L0", m01 != nil && m01["level"] == "L0", "%v", m01)
	receipt(p01, "R-H01-ACC", "", "ACCEPTED", fmt.Sprint(dig(m01, "versions", 0, "content", "house_number")), "")
	_, h01 = w.milestones(ops, "/v1/shipments/SH-H01/milestones")
	w.check("海关受理（传输人转来）记下后，H01 的“分舱单已受理”完成", dig(h01["HOUSE_MANIFEST_ACCEPTED"], "status") == "ACHIEVED", "%v",
		h01["HOUSE_MANIFEST_ACCEPTED"])

	w.say("ORG：H02 发货人的信用代码和单位电话、收货人的注册号，订单按 ORG 重新取；舱单传输人；分舱单申报能力 L1")
	w.post(admin, "/v1/parties/shipper-h02/identifiers", "GET /v1/parties/shipper-h02", M{"type": "CN_USCC", "country": "CN", "value": "91350100M000100Y43",
		"evidence_ref": "national enterprise credit system"})
	w.post(admin, "/v1/parties/consignee-de/identifiers", "GET /v1/parties/consignee-de", M{"type": "REGISTRATION", "country": "DE", "value": "HRB12345",
		"evidence_ref": "Handelsregister"})
	hq := w.get(ops, "/v1/parties/shipper-h02/addresses/HQ")
	address := M{"phone": "+86 21 5555 0102"}
	for _, k := range []string{"short_code", "purposes", "name", "lines", "city", "region", "postcode", "country_code"} {
		if v := hq[k]; v != nil && v != "" {
			address[k] = v
		}
	}
	w.post(ops, "/v1/parties/shipper-h02/addresses/HQ/change", "GET /v1/parties/shipper-h02/addresses", M{"address": address, "reason": "the office's phone"})
	for _, p := range [][2]string{{"SHIPPER", "shipper-h02"}, {"CONSIGNEE", "consignee-de"}} {
		w.post(ops, "/v1/orders/O-H02/parties", "GET /v1/orders/O-H02", M{"party": M{"role": p[0], "party_id": p[1]},
			"reason": "the codes and the phone a house manifest needs", "occurred_at": w.hours(19)})
	}
	w.post(admin, "/v1/parties", "", M{"party_id": "trans-hm", "legal_name": "上海舱单传输有限公司", "country_code": "CN", "occurred_at": w.hours(0)})
	w.post(admin, "/v1/parties/trans-hm/activate", `"1"`, M{"evidence_ref": "registry extract", "occurred_at": w.hours(0)})
	w.post(admin, "/v1/parties/trans-hm/identifiers", `"2"`, M{"type": "CN_CUSTOMS", "country": "CN", "value": "3101980002", "evidence_ref": "海关备案"})
	w.post(admin, "/v1/parties/trans-hm/roles", `"3"`, M{"legal_entity_id": "LE", "role_code": "MANIFEST_TRANSMITTER", "valid_from": w.hours(0),
		"evidence_ref": "舱单传输协议", "occurred_at": w.hours(0)})
	w.post(admin, "/v1/filing-capabilities", "", M{"legal_entity_id": "LE", "filing_kind": "HOUSE_MANIFEST", "level": "L1",
		"brokers": []M{{"party_id": "trans-hm", "valid_from": w.hours(0), "evidence_ref": "舱单传输人备案", "evidence_sha256": sha}}})
	w.post(docs, "/v1/documents/DOC-HBL-H01/house-manifests/reconcile", "", M{"occurred_at": now()})
	_, m01 = manifestOf("DOC-HBL-H01")
	w.check("H01 已记回执，说明别人在发：能力开了也保持 L0（十八 2）", m01 != nil && m01["level"] == "L0", "%v", m01["level"])

	w.say("H02：我们发（L1），数据齐，定稿、交给传输人")
	bill("H02", 22)
	p02, m02 := manifestOf("DOC-HBL-H02")
	w.check("H02 的分舱单 L1，数据不缺，进待办", m02 != nil && m02["level"] == "L1" && len(items(dig(m02, "versions", 0).(map[string]any), "problems")) == 0 &&
		m02["needs_update"] == true, "%v %v", m02["level"], dig(m02, "versions", 0, "problems"))
	w.check("BK-1 没有截重箱时间：时限未知，写明哪个订舱，不拿开船时间算（V2.201）", m02 != nil && dig(w.get(docs, p02), "no_deadline") == "NO_CY_CUT_OFF" &&
		dig(w.get(docs, p02), "no_deadline_bookings", 0) == "BK-1" && dig(w.get(docs, p02), "deadline_at") == nil, "%v", w.get(docs, p02)["no_deadline"])
	w.post(dan, p02+"/prepare", "GET "+p02, M{"occurred_at": now()})
	w.gateAt(docs, p02+"/hand-overs", "GET "+p02, M{"submission_id": "HMS-H02-0", "transmitter_party_id": "trans-hm", "occurred_at": now()}, "O-H02")
	w.post(docs, p02+"/hand-overs", "GET "+p02, M{"submission_id": "HMS-H02-1", "transmitter_party_id": "trans-hm", "occurred_at": now()})
	w.ungateAfter()
	x := w.get(docs, p02)
	w.check("时限未知不拦交接，交接里不记时限，只记最晚不会晚于", dig(x, "hand_overs", 0, "submission_id") == "HMS-H02-1" && dig(x, "hand_overs", 0, "deadline_at") == nil &&
		dig(x, "hand_overs", 0, "deadline_no_later_than") != nil, "%v", dig(x, "hand_overs", 0))
	w.check("交出以后仍写时限未知和哪个订舱", dig(x, "no_deadline") == "NO_CY_CUT_OFF" && dig(x, "no_deadline_bookings", 0) == "BK-1", "%v", dig(x, "no_deadline"))

	w.say("时限：设提前 8 小时；刷新后报“分舱单时限”（中），交单证")
	w.post(ops, "/v1/shipments/SH-H02/exception-cases/refresh", "", M{"occurred_at": now()})
	w.check("没设提前量不报", len(cases("SH-H02", "MANIFEST_DEADLINE")) == 0, "%v", cases("SH-H02", "MANIFEST_DEADLINE"))
	w.post(lee, "/v1/evt-settings-changes", "", M{"change_id": "HM-LEAD", "reason": "the documents staff's agreed lead",
		"entries": []M{{"scope_kind": "TENANT", "key": "evt.LeadHouseManifest", "value": "AHEAD", "param": 480}}})
	w.post(ops, "/v1/shipments/SH-H02/exception-cases/refresh", "", M{"occurred_at": now()})
	due := cases("SH-H02", "MANIFEST_DEADLINE")
	w.check("时限未知：马上开案，中，单证处理，写明 BK-1 没有截重箱时间", len(due) == 1 && dig(due[0], "severity") == "MEDIUM" && dig(due[0], "status") == "PENDING" &&
		dig(due[0], "role") == "docs" && strings.Contains(fmt.Sprint(dig(due[0], "why")), "BK-1"), "%v", due)

	w.say("船公司补来截重箱时间：开船前 18 小时；登记到 BK-1，时限按它减 24 小时，异常案按时限重新判断")
	departs := w.At.Add(78 * time.Hour)
	w.post(ops, "/v1/bookings/BK-1/carrier-change", "GET /v1/bookings/BK-1", M{"reason": "SCHEDULE_CHANGE", "answer": M{"channel": "EMAIL", "evidence": w.mail("cy-cut-off", 24),
		"references": []M{{"type": "BOOKING_NUMBER", "value": "LINE-BK-1"}}},
		"lines": []M{{"capacity": M{"equipment": []M{{"size_type": "22G1", "count": 2}}}, "legs": []M{{"loading": loc("CNSHA"), "discharge": loc("DEHAM"),
			"vessel": "EVER GIVEN", "voyage": "0123W", "etd": departs.Format(time.RFC3339), "eta": departs.Add(30 * 24 * time.Hour).Format(time.RFC3339),
			"cut_offs": []M{{"kind": "CY_FULL_CONTAINER", "at": departs.Add(-18 * time.Hour).Format(time.RFC3339), "time_zone": "Asia/Shanghai"}}}}}},
		"occurred_at": now()})
	w.post(ops, "/v1/shipments/SH-H02/exception-cases/refresh", "", M{"occurred_at": now()})
	due = cases("SH-H02", "MANIFEST_DEADLINE")
	open, closed := 0, 0
	for _, c := range due {
		switch {
		case dig(c, "status") == "PENDING" && strings.Contains(fmt.Sprint(dig(c, "why")), "CY_FULL_CONTAINER"):
			open++
		case dig(c, "status") == "RESOLVED":
			closed++
		}
	}
	w.check("截重箱时间登记后：“时限未知”的案关闭，按截重箱时间减 24 小时另开一案", len(due) == 2 && open == 1 && closed == 1, "%v", due)

	w.say("海关退回 H02：报“分舱单退回”（中）；“分舱单已受理”没完成")
	receipt(p02, "R-H02-RET", "HMS-H02-1", "RETURNED", fmt.Sprint(dig(m02, "versions", 0, "content", "house_number")), "收货人代码有误")
	w.post(ops, "/v1/shipments/SH-H02/exception-cases/refresh", "", M{"occurred_at": now()})
	back := cases("SH-H02", "MANIFEST_RETURNED")
	_, h02 := w.milestones(ops, "/v1/shipments/SH-H02/milestones")
	w.check("退回：开案，中，单证处理；H02 的“分舱单已受理”未完成", len(back) == 1 && dig(back[0], "severity") == "MEDIUM" && dig(back[0], "role") == "docs" &&
		dig(h02["HOUSE_MANIFEST_ACCEPTED"], "status") == "PENDING", "%v %v", back, h02["HOUSE_MANIFEST_ACCEPTED"])
}

// cargoRelease walks 二十 (V2.154) on the sea world: H01's HBL issued EXPRESS; its release case blocked while customs
// is not known and FIN has no decision (DDD-030); the orders need no declaration and the credit overridden: ready;
// authorized to the destination agent by the documentation staff, the instruction's PDF as recorded, sent; the agent's
// release reported (DDD-031: the authorization is not the delivery); revoked late (DDD-032); checked again, closed.
// H02's HBL issued as originals: released only once an original is surrendered (DDD-028).
func (w *Walk) cargoRelease() {
	w.twoBoxes(nil)
	admin, ops, dora, dan, lead := w.as("ada", "admin"), w.as("otto", "ops"), w.as("dora", "docs"), w.as("dan", "docs"), w.as("lee", "docs", "finance-manager")
	now := func() string { return time.Now().UTC().Format(time.RFC3339Nano) }
	sha := strings.Repeat("ab", 32)
	conditions := func(c map[string]any) string {
		checks := items(c, "checks")
		if len(checks) == 0 {
			return ""
		}
		var out []string
		for _, x := range items(checks[len(checks)-1].(map[string]any), "conditions") {
			out = append(out, fmt.Sprint(dig(x, "condition"))+" "+fmt.Sprint(dig(x, "result")))
		}
		return strings.Join(out, ", ")
	}

	w.say("单证：两个箱装船后，H01 的分单（电放）、H02 的分单（凭正本 3 份）签发；组织：目的港代理")
	w.loadOnBoard("CV-1", 30)
	w.loadOnBoard("CV-2", 31)
	w.post(ops, "/v1/ocean-movements/OM-1/finalize-doc-facts", "GET /v1/ocean-movements/OM-1", M{"occurred_at": w.hours(32)})
	w.post(dora, "/v1/issuance-authorities", "", M{"authority_id": "AUTH-HBL", "legal_entity_id": "LE", "kind": "HBL", "issue_place": "CNSHG",
		"qualification": "HBL authority", "validity": M{"from": w.hours(0), "until": nil}, "evidence_ref": "contracts/AUTH-HBL", "occurred_at": w.hours(32)})
	issue := func(h, release string, originals int, hour int) {
		id := "DOC-HBL-" + h
		body := M{"document_id": id, "kind": "HBL", "movement_id": "OM-1", "shipment_id": "SH-" + h, "payment_indicator": "PREPAID", "release": release,
			"occurred_at": w.hours(hour)}
		if originals > 0 {
			body["originals"] = originals
		}
		w.post(dora, "/v1/documents", "", body)
		w.post(dan, "/v1/documents/"+id+"/approve", "GET /v1/documents/"+id, M{"occurred_at": w.hours(hour)})
		w.post(dora, "/v1/orders/O-"+h+"/party-locks", "GET /v1/orders/O-"+h, M{"holder_id": id, "occurred_at": w.hours(hour)})
		w.post(lead, "/v1/documents/"+id+"/issue", "GET /v1/documents/"+id, M{"credit_override_reason": "the controller approved the credit",
			"occurred_at": w.hours(hour + 1)})
	}
	issue("H01", "EXPRESS", 0, 33)
	issue("H02", "ORIGINALS", 3, 34)
	w.post(admin, "/v1/parties", "", M{"party_id": "agent-de", "legal_name": "Hamburg Forwarding Agent GmbH", "country_code": "DE", "occurred_at": w.hours(0)})
	w.post(admin, "/v1/parties/agent-de/activate", `"1"`, M{"evidence_ref": "registry extract", "occurred_at": w.hours(0)})
	w.post(admin, "/v1/parties/agent-de/roles", `"2"`, M{"legal_entity_id": "LE", "role_code": "OVERSEAS_AGENT", "valid_from": w.hours(0),
		"evidence_ref": "agency agreement", "occurred_at": w.hours(0)})

	w.say("放货案：海关不知道（没有报关案、订单没写）、财务没有结论，受阻；授权被拒")
	rel := "/v1/cargo-releases/REL-H01"
	opened := w.post(dora, "/v1/cargo-releases", "", M{"case_id": "REL-H01", "document_id": "DOC-HBL-H01", "occurred_at": now()})
	c := w.get(dora, rel)
	w.check("四项逐项记：海关不知道、单证控制通过（电放，指名收货人）、信用不知道、筛查未启用；受阻（DDD-030）", opened["phase"] == "BLOCKED" &&
		conditions(c) == "CUSTOMS UNKNOWN, DOCUMENT_CONTROL PASSED, CREDIT UNKNOWN, SCREENING NOT_ENABLED", "%v %s", opened, conditions(c))
	authorize := M{"agent_party_id": "agent-de", "channel": "EMAIL_PDF", "occurred_at": now()}
	w.refused("受阻时授权", dora, rel+"/authorize", "GET "+rel, authorize, 422)
	w.refused("同一张分单再开一个案", dora, "/v1/cargo-releases", "", M{"case_id": "REL-H01-2", "document_id": "DOC-HBL-H01", "occurred_at": now()}, 422)

	w.say("订单写明不用报关；财务没有结论，按签发的规则写原因放行信用；重查：可以授权")
	w.post(ops, "/v1/orders/O-H01/export-customs", "GET /v1/orders/O-H01", M{"arrangement": "NONE", "occurred_at": w.hours(36)})
	w.post(lead, rel+"/credit-override", "GET "+rel, M{"reason": "the controller approved the credit", "occurred_at": now()})
	checked := w.post(dora, rel+"/check", "GET "+rel, M{"occurred_at": now()})
	c = w.get(dora, rel)
	w.check("重查：四项都过（筛查未启用），可以授权", checked["phase"] == "READY" && conditions(c) == "CUSTOMS PASSED, DOCUMENT_CONTROL PASSED, CREDIT PASSED, SCREENING NOT_ENABLED",
		"%v %s", checked, conditions(c))

	w.say("单证员授权放给指名收货人、指定目的港代理；放货指令按发送的做法记下，PDF 和记下的摘要一致")
	w.refused("代理不是海外代理", dora, rel+"/authorize", "GET "+rel, M{"agent_party_id": "consignee-de", "channel": "EMAIL_PDF", "occurred_at": now()}, 422)
	authorize["occurred_at"] = now()
	got := w.post(dora, rel+"/authorize", "GET "+rel, authorize)
	c = w.get(dora, rel)
	pdf := w.get(dora, rel+"/sendings/1/pdf")
	w.check("授权：整票，放给指名收货人；放货指令待发送，PDF 摘要和记下的一致", got["phase"] == "AUTHORIZED" && dig(c, "authorizations", 0, "release_to") != "" &&
		dig(c, "sendings", 0, "kind") == "INSTRUCTION" && dig(c, "sendings", 0, "status") == "PREPARED" && pdf["sha256"] == dig(c, "sendings", 0, "pdf_sha256"),
		"%v %v %v", got, dig(c, "sendings", 0), pdf["sha256"])
	w.refused("授权在效时再授权", dora, rel+"/authorize", "GET "+rel, M{"agent_party_id": "agent-de", "channel": "EMAIL_PDF", "occurred_at": now()}, 422)
	w.post(dora, rel+"/sendings/1/outcome", "GET "+rel, M{"outcome": "SENT", "reference": "mail 4711", "occurred_at": now()})

	w.say("代理报告已放货（授权不等于交货，DDD-031）；之后撤销记作迟到的撤销（DDD-032）")
	_, h01 := w.milestones(ops, "/v1/shipments/SH-H01/milestones")
	w.check("授权不改时间线：目的港放货仍未完成", dig(h01["DESTINATION_RELEASED"], "status") == "PENDING", "%v", h01["DESTINATION_RELEASED"])
	w.post(dora, rel+"/reports", "GET "+rel, M{"kind": "RELEASED", "delivered_to": "Hamburg Import GmbH", "reported_at": now(), "evidence_ref": "agent mail",
		"evidence_sha256": sha, "occurred_at": now()})
	revoked := w.post(dora, rel+"/revoke", "GET "+rel, M{"reason": "the consignee's bank called the payment back", "channel": "EMAIL_PDF", "occurred_at": now()})
	c = w.get(dora, rel)
	w.check("撤销：迟到的撤销照记，撤销通知待发送", revoked["phase"] == "REVOKED" && dig(c, "authorizations", 0, "late") == true &&
		dig(c, "sendings", 1, "kind") == "REVOCATION", "%v %v", revoked, dig(c, "authorizations", 0))
	w.post(dora, rel+"/check", "GET "+rel, M{"occurred_at": now()})
	closed := w.post(dora, rel+"/close", "GET "+rel, M{"reason": "the consignee collected the cargo", "occurred_at": now()})
	w.check("重查后结案", closed["phase"] == "CLOSED", "%v", closed)

	w.say("H02 凭正本：正本没交回，单证控制不通过（DDD-028）；代理报告收回一份正本后可以授权")
	w.post(ops, "/v1/orders/O-H02/export-customs", "GET /v1/orders/O-H02", M{"arrangement": "NONE", "occurred_at": w.hours(36)})
	rel2 := "/v1/cargo-releases/REL-H02"
	w.post(dora, "/v1/cargo-releases", "", M{"case_id": "REL-H02", "document_id": "DOC-HBL-H02", "occurred_at": now()})
	w.post(lead, rel2+"/credit-override", "GET "+rel2, M{"reason": "the controller approved the credit", "occurred_at": now()})
	w.post(dora, rel2+"/check", "GET "+rel2, M{"occurred_at": now()})
	c = w.get(dora, rel2)
	w.check("正本没收回：单证控制不通过，受阻", c["phase"] == "BLOCKED" && strings.Contains(conditions(c), "DOCUMENT_CONTROL FAILED"), "%s", conditions(c))
	w.post(dora, rel2+"/reports", "GET "+rel2, M{"kind": "ORIGINAL_SURRENDERED", "original_serial": 2, "reported_at": now(), "evidence_ref": "agent scan of original 2",
		"evidence_sha256": sha, "occurred_at": now()})
	got = w.post(dora, rel2+"/authorize", "GET "+rel2, M{"agent_party_id": "agent-de", "release_to": "the holder of original 2", "channel": "PRINT_HANDOVER",
		"occurred_at": now()})
	w.check("一份正本在目的港交回：授权", got["phase"] == "AUTHORIZED", "%v", got)
}

// screening walks 二十一 (V2.155): two compliance people make a Chinese list active (not the one who imported it); a
// party of the same name is held (HIGH), the operator cannot release it, one compliance person releases and another
// reviews; a party matching without its suffix is held (MEDIUM) and its hit confirmed with its report; a foreign list
// only hints; the compliance staff's to-do lists the holds. An address entered on an order is screened with the order:
// held, the person who entered it does not release it.
func (w *Walk) screening() {
	w.twoBoxes(nil)
	admin, ops := w.as("ada", "admin"), w.as("otto", "ops")
	comp1, comp2 := w.as("carla", "compliance"), w.as("chen", "compliance")
	now := func() string { return time.Now().UTC().Format(time.RFC3339Nano) }
	party := func(id, name, country, role string) {
		w.post(admin, "/v1/parties", "", M{"party_id": id, "legal_name": name, "country_code": country, "occurred_at": w.hours(0)})
		w.post(admin, "/v1/parties/"+id+"/activate", `"1"`, M{"evidence_ref": "registry extract", "occurred_at": w.hours(0)})
		w.post(admin, "/v1/parties/"+id+"/roles", `"2"`, M{"legal_entity_id": "LE", "role_code": role, "valid_from": w.hours(0), "evidence_ref": "contract",
			"occurred_at": w.hours(0)})
	}
	party("defense-x", "EXAMPLE DEFENSE LTD", "HK", "CONSIGNEE")
	party("defense-y", "Example Defense Co., Ltd.", "HK", "CONSIGNEE")
	party("hamburg", "Hamburg Import GmbH", "DE", "CONSIGNEE")
	sha := strings.Repeat("ab", 32)

	w.say("合规：导入不可靠实体清单，同一人不能核对；另一人核对后启用")
	list := M{"kind": "CN_UNRELIABLE_ENTITY", "title": "不可靠实体清单", "source_url": "https://www.mofcom.gov.cn/unreliable-entity-list",
		"retrieved_at": now(), "sha256": sha, "entries": []M{{"name": "Example Defense Ltd", "identifiers": []string{"HK-1234567"}, "country": "HK"},
			{"name": "Some Other Aerospace Corp", "country": "US"}}, "occurred_at": now()}
	w.refused("操作员导入名单", ops, "/v1/screening-lists/CN-UEL/versions", "", list, 403)
	w.post(comp1, "/v1/screening-lists/CN-UEL/versions", "", list)
	w.refused("导入的人自己核对", comp1, "/v1/screening-lists/CN-UEL/versions/1/verify", "", M{"occurred_at": now()}, 422)
	w.post(comp2, "/v1/screening-lists/CN-UEL/versions/1/verify", "", M{"occurred_at": now()})
	l := w.get(comp1, "/v1/screening-lists/CN-UEL")
	w.check("名单第 1 版启用，记了来源和摘要，条目 2 条", dig(l, "versions", 0, "status") == "ACTIVE" && number(dig(l, "versions", 0).(map[string]any), "entries") == 2 &&
		l["holds"] == true, "%v", l)

	w.say("筛查：名称相同，高匹配，扣留；操作员不能放行；合规放行后要另一合规人员复核")
	r := w.post(comp1, "/v1/parties/defense-x/screening", "", M{"reason": "a new consignee", "occurred_at": now()})
	cid := fmt.Sprint(r["case_id"])
	c := w.get(comp1, "/v1/screening-cases/"+cid)
	w.check("高匹配：扣留", c["status"] == "HELD" && dig(c, "runs", 0, "matches", 0, "level") == "HIGH", "%v", c["status"])
	todo := func() bool {
		for _, i := range items(w.get(comp1, "/v1/to-dos?module=CUS"), "items") {
			if dig(i, "kind") == ToDoScreeningHold && dig(i, "subject") == cid {
				return true
			}
		}
		return false
	}
	w.check("合规人员的待办有这个扣留", todo(), "%v", todo())
	w.check("操作员看不到筛查案的明细（只给合规岗位）", w.status(ops, "/v1/screening-cases/"+cid) == 403, "")
	w.refused("操作员放行", ops, "/v1/screening-cases/"+cid+"/release", w.etag(comp1, "/v1/screening-cases/"+cid), M{"reason": "x", "basis": "y", "occurred_at": now()}, 403)
	w.post(comp1, "/v1/screening-cases/"+cid+"/release", "GET /v1/screening-cases/"+cid, M{"reason": "a namesake: registered elsewhere",
		"basis": "Hong Kong companies registry extract", "occurred_at": now()})
	w.refused("放行的人自己复核", comp1, "/v1/screening-cases/"+cid+"/review", "GET /v1/screening-cases/"+cid, M{"reason": "agreed", "occurred_at": now()}, 422)
	reviewed := w.post(comp2, "/v1/screening-cases/"+cid+"/review", "GET /v1/screening-cases/"+cid, M{"reason": "agreed on the extract", "occurred_at": now()})
	w.check("复核后放行", reviewed["status"] == "RELEASED", "%v", reviewed)

	w.say("去掉公司后缀后相同：中匹配，扣留；确认命中，记下报告")
	r = w.post(comp1, "/v1/parties/defense-y/screening", "", M{"reason": "a new consignee", "occurred_at": now()})
	cy := fmt.Sprint(r["case_id"])
	c = w.get(comp1, "/v1/screening-cases/"+cy)
	w.check("中匹配：扣留", c["status"] == "HELD" && dig(c, "runs", 0, "matches", 0, "level") == "MEDIUM", "%v", c["status"])
	confirmed := w.post(comp2, "/v1/screening-cases/"+cy+"/confirm", "GET /v1/screening-cases/"+cy, M{"reason": "the listed entity's subsidiary",
		"report": "REPORTED", "report_detail": "MOFCOM report 2026-118", "occurred_at": now()})
	w.check("确认命中：仍扣留，记了报告", confirmed["status"] == "CONFIRMED_HIT", "%v", confirmed)

	w.say("外国名单只提示，不扣留")
	us := M{"kind": "US_LIST", "title": "Entity List", "source_url": "https://www.bis.doc.gov/entity-list", "retrieved_at": now(), "sha256": sha,
		"entries": []M{{"name": "Hamburg Import GmbH", "country": "DE"}}, "occurred_at": now()}
	w.post(comp1, "/v1/screening-lists/US-EL/versions", "", us)
	w.post(comp2, "/v1/screening-lists/US-EL/versions/1/verify", "", M{"occurred_at": now()})
	r = w.post(comp1, "/v1/parties/hamburg/screening", "", M{"reason": "a new consignee", "occurred_at": now()})
	c = w.get(comp1, "/v1/screening-cases/"+fmt.Sprint(r["case_id"]))
	w.check("美国名单的高匹配只提示", c["status"] == "HINT" && dig(c, "runs", 0, "matches", 0, "holds") == false, "%v", c["status"])

	w.say("订单上手填的收货人地址：按订单筛查，扣留；填地址的人不能放行；另两位合规人员放行、复核")
	olga := w.as("olga", "ops", "compliance")
	w.post(olga, "/v1/orders/O-H02/parties", "GET /v1/orders/O-H02", M{"party": M{"role": "CONSIGNEE", "party_id": "consignee-de",
		"address": M{"override": M{"name": "Example Defense Ltd", "lines": []string{"Lager 7, Freihafen"}, "city": "Hamburg", "postcode": "20457",
			"country_code": "DE"}, "reason": "the consignee's warehouse"}}, "reason": "the consignee's warehouse", "occurred_at": now()})
	r = w.post(comp1, "/v1/orders/O-H02/screening", "", M{"reason": "an address entered on the order", "occurred_at": now()})
	co := ""
	for _, x := range items(r, "cases") {
		if got := w.get(comp1, "/v1/screening-cases/"+fmt.Sprint(x)); got["subject_id"] == "O-H02:CONSIGNEE:ADDRESS" {
			co = fmt.Sprint(x)
		}
	}
	w.check("按订单筛查：订单上的交易方和手填的地址各一个筛查案", len(items(r, "cases")) >= 2 && co != "", "%v", r)
	if co == "" {
		return
	}
	c = w.get(comp1, "/v1/screening-cases/"+co)
	w.check("收货人地址：高匹配，扣留，记了填地址的人", c["status"] == "HELD" && c["subject_id"] == "O-H02:CONSIGNEE:ADDRESS" &&
		dig(c, "runs", 0, "operator") == "olga", "%v %v %v", c["status"], c["subject_id"], dig(c, "runs", 0, "operator"))
	w.refused("填地址的人自己放行", olga, "/v1/screening-cases/"+co+"/release", "GET /v1/screening-cases/"+co, M{"reason": "x", "basis": "y", "occurred_at": now()}, 422)
	w.post(comp1, "/v1/screening-cases/"+co+"/release", "GET /v1/screening-cases/"+co, M{"reason": "the consignee's own warehouse, not the listed entity",
		"basis": "the warehouse lease and the consignee's registry extract", "occurred_at": now()})
	reviewed = w.post(comp2, "/v1/screening-cases/"+co+"/review", "GET /v1/screening-cases/"+co, M{"reason": "agreed", "occurred_at": now()})
	w.check("另两位合规人员放行、复核", reviewed["status"] == "RELEASED", "%v", reviewed)
}

// screeningGate walks 二十三 (V2.156; the owner's thirty-sixth decision): before the gate is enabled a house bill is
// issued though its consignee is listed (only a hint to the operations staff); a compliance person enables it (not the
// operator); a bill whose parties were never screened, then whose consignee is held, is not issued, the refusal naming
// the party and its case; released and reviewed, it is; the release case's screening condition reads the gate, and the
// agent is screened at the authorization; disabling the gate states its reason.
func (w *Walk) screeningGate() {
	w.twoBoxes(nil)
	admin, ops, dora, dan, lead := w.as("ada", "admin"), w.as("otto", "ops"), w.as("dora", "docs"), w.as("dan", "docs"), w.as("lee", "docs", "finance-manager")
	comp1, comp2 := w.as("carla", "compliance"), w.as("chen", "compliance")
	now := func() string { return time.Now().UTC().Format(time.RFC3339Nano) }
	w.say("单证：装船后 H01 的分单签发（筛查门没开：只筛不拦）")
	w.loadOnBoard("CV-1", 30)
	w.loadOnBoard("CV-2", 31)
	w.post(ops, "/v1/ocean-movements/OM-1/finalize-doc-facts", "GET /v1/ocean-movements/OM-1", M{"occurred_at": w.hours(32)})
	w.post(dora, "/v1/issuance-authorities", "", M{"authority_id": "AUTH-HBL", "legal_entity_id": "LE", "kind": "HBL", "issue_place": "CNSHG",
		"qualification": "HBL authority", "validity": M{"from": w.hours(0), "until": nil}, "evidence_ref": "contracts/AUTH-HBL", "occurred_at": w.hours(32)})
	draft := func(h string, hour int) {
		id := "DOC-HBL-" + h
		w.post(dora, "/v1/documents", "", M{"document_id": id, "kind": "HBL", "movement_id": "OM-1", "shipment_id": "SH-" + h, "payment_indicator": "PREPAID",
			"release": "EXPRESS", "occurred_at": w.hours(hour)})
		w.post(dan, "/v1/documents/"+id+"/approve", "GET /v1/documents/"+id, M{"occurred_at": w.hours(hour)})
		w.post(dora, "/v1/orders/O-"+h+"/party-locks", "GET /v1/orders/O-"+h, M{"holder_id": id, "occurred_at": w.hours(hour)})
	}
	issue := M{"credit_override_reason": "the controller approved the credit", "occurred_at": now()}
	draft("H01", 33)
	w.post(lead, "/v1/documents/DOC-HBL-H01/issue", "GET /v1/documents/DOC-HBL-H01", issue)

	w.say("合规：不可靠实体清单列了收货人的名称；筛查：扣留；操作员的待办里提示")
	sha := strings.Repeat("ab", 32)
	w.post(comp1, "/v1/screening-lists/CN-UEL/versions", "", M{"kind": "CN_UNRELIABLE_ENTITY", "title": "不可靠实体清单",
		"source_url": "https://www.mofcom.gov.cn/unreliable-entity-list", "retrieved_at": now(), "sha256": sha,
		"entries": []M{{"name": "Hamburg Import GmbH", "country": "DE"}}, "occurred_at": now()})
	w.post(comp2, "/v1/screening-lists/CN-UEL/versions/1/verify", "", M{"occurred_at": now()})
	held := w.post(comp1, "/v1/parties/consignee-de/screening", "", M{"reason": "the consignee", "occurred_at": now()})
	cid := fmt.Sprint(held["case_id"])
	hint := func() bool {
		for _, i := range items(w.get(ops, "/v1/to-dos?module=CUS"), "items") {
			if dig(i, "kind") == ToDoScreeningHint && dig(i, "subject") == "consignee-de" {
				return true
			}
		}
		return false
	}
	w.check("收货人扣留；操作员的待办提示：接单、订舱、收货照常，单证、报关、舱单、放货会被拦", w.get(comp1, "/v1/screening-cases/"+cid)["status"] == "HELD" && hint(),
		"%v", held)

	w.say("开启筛查门：操作员不能开；合规开启，留记录")
	w.refused("操作员开启筛查门", ops, "/v1/screening-gate", "", M{"enabled": true, "occurred_at": now()}, 403)
	w.post(comp1, "/v1/screening-gate", "", M{"enabled": true, "occurred_at": now()})
	g := w.get(comp1, "/v1/screening-gate")
	w.check("筛查门开着，第 1 版", g["enabled"] == true && dig(g, "versions", 0, "by") == "carla", "%v", g)

	w.say("收货人扣留时：开门前签发的 H01 分单不能出 PDF，数据照看（第三十八次决定）")
	w.check("H01 分单出 PDF 被拦，写明收货人和筛查案；分单数据照看", w.status(dora, "/v1/documents/DOC-HBL-H01/versions/1/pdf") == 422 &&
		w.get(dora, "/v1/documents/DOC-HBL-H01")["state"] == "ISSUED", "")

	w.say("发送开门前签发的 H01 分单：收货人扣留，拦")
	r := w.refused("收货人扣留时发送分单", dora, "/v1/dispatches", "", M{"dispatch_id": "DSP-H01-1", "document_id": "DOC-HBL-H01", "version": 0,
		"recipient_party": "consignee-de", "recipient_role": "CONSIGNEE", "channel": "EMAIL_PDF", "occurred_at": now()}, 422)
	w.check("拦下发送：写明扣留的收货人和筛查案", strings.Contains(fmt.Sprint(r), "the house document is not sent") && strings.Contains(fmt.Sprint(r), cid), "%v", r)

	w.say("签发 H02 的分单：订单的交易方没筛过、收货人扣留，都拦，写明交易方和筛查案")
	draft("H02", 34)
	issue["occurred_at"] = now()
	r = w.refused("交易方没筛过、收货人扣留时签发", lead, "/v1/documents/DOC-HBL-H02/issue", "GET /v1/documents/DOC-HBL-H02", issue, 422)
	w.check("拦下：写明没筛过的交易方，和扣留的收货人及其筛查案", strings.Contains(fmt.Sprint(r), "was never screened") &&
		strings.Contains(fmt.Sprint(r), "party consignee-de: screening case "+cid+" is HELD"), "%v", r)
	w.post(comp1, "/v1/orders/O-H02/screening", "", M{"reason": "the house bill to issue", "occurred_at": now()})
	r = w.refused("只剩收货人扣留时签发", lead, "/v1/documents/DOC-HBL-H02/issue", "GET /v1/documents/DOC-HBL-H02", issue, 422)
	w.check("按订单筛过后：只拦扣留的收货人", !strings.Contains(fmt.Sprint(r), "was never screened") && strings.Contains(fmt.Sprint(r), cid), "%v", r)
	w.post(comp1, "/v1/screening-cases/"+cid+"/release", "GET /v1/screening-cases/"+cid, M{"reason": "a namesake: another Hamburg Import",
		"basis": "Handelsregister extract HRB 12345", "occurred_at": now()})
	w.post(comp2, "/v1/screening-cases/"+cid+"/review", "GET /v1/screening-cases/"+cid, M{"reason": "agreed", "occurred_at": now()})
	issue["occurred_at"] = now()
	issued := w.post(lead, "/v1/documents/DOC-HBL-H02/issue", "GET /v1/documents/DOC-HBL-H02", issue)
	w.check("合规放行、复核后签发", w.get(dora, "/v1/documents/DOC-HBL-H02")["state"] == "ISSUED", "%v", issued)

	w.say("放货案：筛查一项按订单的交易方算；授权时另查目的港代理")
	w.post(admin, "/v1/parties", "", M{"party_id": "agent-de", "legal_name": "Hamburg Forwarding Agent GmbH", "country_code": "DE", "occurred_at": w.hours(0)})
	w.post(admin, "/v1/parties/agent-de/activate", `"1"`, M{"evidence_ref": "registry extract", "occurred_at": w.hours(0)})
	w.post(admin, "/v1/parties/agent-de/roles", `"2"`, M{"legal_entity_id": "LE", "role_code": "OVERSEAS_AGENT", "valid_from": w.hours(0),
		"evidence_ref": "agency agreement", "occurred_at": w.hours(0)})
	w.post(ops, "/v1/orders/O-H02/export-customs", "GET /v1/orders/O-H02", M{"arrangement": "NONE", "occurred_at": w.hours(36)})
	rel := "/v1/cargo-releases/REL-H02"
	w.post(dora, "/v1/cargo-releases", "", M{"case_id": "REL-H02", "document_id": "DOC-HBL-H02", "occurred_at": now()})
	w.post(lead, rel+"/credit-override", "GET "+rel, M{"reason": "the controller approved the credit", "occurred_at": now()})
	checked := w.post(dora, rel+"/check", "GET "+rel, M{"occurred_at": now()})
	c := w.get(dora, rel)
	last := items(c, "checks")
	screening := ""
	if n := len(last); n > 0 {
		for _, x := range items(last[n-1].(map[string]any), "conditions") {
			if dig(x, "condition") == "SCREENING" {
				screening = fmt.Sprint(dig(x, "result"))
			}
		}
	}
	w.check("筛查一项：订单的交易方都清了，通过", checked["phase"] == "READY" && screening == "PASSED", "%v %s", checked, screening)
	r = w.refused("代理没筛过时授权", dora, rel+"/authorize", "GET "+rel, M{"agent_party_id": "agent-de", "channel": "EMAIL_PDF", "occurred_at": now()}, 422)
	w.check("拦下：写明代理没筛过", strings.Contains(fmt.Sprint(r), "party agent-de was never screened"), "%v", r)
	w.post(comp1, "/v1/parties/agent-de/screening", "", M{"reason": "the destination agent", "occurred_at": now()})
	got := w.post(dora, rel+"/authorize", "GET "+rel, M{"agent_party_id": "agent-de", "channel": "EMAIL_PDF", "occurred_at": now()})
	w.check("代理筛过后授权", got["phase"] == "AUTHORIZED", "%v", got)

	w.say("关闭筛查门要写原因；开关都留记录")
	w.refused("不写原因关闭", comp2, "/v1/screening-gate", "", M{"enabled": false, "occurred_at": now()}, 422)
	w.post(comp2, "/v1/screening-gate", "", M{"enabled": false, "reason": "the pilot ends", "occurred_at": now()})
	g = w.get(comp1, "/v1/screening-gate")
	w.check("筛查门关了，第 2 版写了原因", g["enabled"] == false && len(items(g, "versions")) == 2 && dig(g, "versions", 1, "reason") == "the pilot ends", "%v", g)
}

// gate shows the screening gate at a hand-over (V2.156, 二十三 3): enabled by a compliance person, the hand-over of an
// order whose parties were never screened is refused, naming them; screened with the order, it goes on (the caller
// hands over); ungate disables the gate again with its reason, so the walk goes on as before.
func (w *Walk) gateAt(tok, path, ifMatch string, body M, order string) {
	comp := w.as("carla", "compliance")
	now := func() string { return time.Now().UTC().Format(time.RFC3339Nano) }
	w.say("筛查门开着（V2.156）：订单的交易方没筛过，拦下，写明是谁；合规按订单筛过再交")
	w.post(comp, "/v1/screening-gate", "", M{"enabled": true, "occurred_at": now()})
	w.refused("没有交接权限的人：先查权限，看不到筛查情况", w.as("walt", "warehouse"), path, ifMatch, body, 403)
	r := w.refused("交易方没筛过时交接", tok, path, ifMatch, body, 422)
	w.check("拦下：写明没筛过的交易方", strings.Contains(fmt.Sprint(r), "was never screened"), "%v", r)
	w.post(comp, "/v1/orders/"+order+"/screening", "", M{"reason": "the hand-over", "occurred_at": now()})
}

func (w *Walk) ungateAfter() {
	w.post(w.as("chen", "compliance"), "/v1/screening-gate", "", M{"enabled": false, "reason": "the walk goes on without the gate",
		"occurred_at": time.Now().UTC().Format(time.RFC3339Nano)})
}
