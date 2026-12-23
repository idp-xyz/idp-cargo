package bootstrap

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// Stage8 are the walks of stage 8 (V2.166; 验收标准_阶段8_费用余下与后台作业.md 十四): a house's charges settled from its
// debit note to the ERP and its fapiao; a supplier's invoice in dispute; the posting to-dos. Their steps wait for the
// worker (Walk.Settle, or the trial's worker serving their tenants).
var Stage8 = []Stage4Walk{
	{"charges-settled", (*Walk).chargesSettled},
	{"cost-dispute", (*Walk).costDispute},
	{"posting-to-dos", (*Walk).postingToDos},
}

// stage8Day is what the walks share: the people and the house HA2 of C-A1, departed, its HAWB issued, its customer a
// Chinese enterprise billed under the legal entity's tax treatment and series.
type stage8Day struct {
	w                          *Walk
	admin, ops, fin, fm, docs  string
	job, pool, consol, shipper string
}

func (w *Walk) stage8Day() stage8Day {
	w.airWorld(false, airHouses[1])
	d := stage8Day{w: w, admin: w.as("ada", "admin"), ops: w.as("otto", "ops"), fin: w.as("finn", "finance"), fm: w.as("mia", "finance-manager"),
		docs: w.as("dora", "docs"), job: "/v1/fin/jobs/JOB-HA2", pool: "/v1/fin/pools/P-1", consol: "C-A1"}
	dan, lead := w.as("dan", "docs"), w.as("lee", "docs", "finance-manager")

	w.say("组织补齐发货人的统一社会信用代码、收货人的登记号和电话，订单按组织重新取交易方（阶段 7 的做法）")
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
			"reason": "the codes and the phone the HAWB needs", "occurred_at": w.hours(12)})
	}

	w.say("HA2 交运、起飞；分运单签发（阶段 7 的做法）")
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
		"occurred_at": w.hours(23)})
	w.post(dan, "/v1/documents/DOC-HAWB-HA2/approve", "GET /v1/documents/DOC-HAWB-HA2", M{"occurred_at": w.hours(23)})
	w.post(d.docs, "/v1/orders/O-HA2/party-locks", "GET /v1/orders/O-HA2", M{"holder_id": "DOC-HAWB-HA2", "occurred_at": w.hours(23)})
	w.post(lead, "/v1/documents/DOC-HAWB-HA2/issue", "GET /v1/documents/DOC-HAWB-HA2", M{"credit_override_reason": "the controller approved the credit",
		"occurred_at": w.hours(24)})

	w.say("财务：客户 B 是境内企业（统一社会信用代码），开票资料；空运费免税（国际货代），账单号段")
	w.post(d.admin, "/v1/parties/party-b/identifiers", "GET /v1/parties/party-b", M{"type": "CN_USCC", "country": "CN", "value": "91310115MA1K4B7C8E",
		"evidence_ref": "national enterprise credit system"})
	w.post(d.fin, "/v1/fin/billing-profiles/party-b", "", M{"expected_version": 0, "buyer_kind": "CN_ENTERPRISE",
		"registered_address": "上海市浦东新区世纪大道100号", "bank_name": "中国银行上海分行", "bank_account": "4567 8901 2345",
		"evidence_ref": "billing details confirmed by the customer", "occurred_at": w.hours(24)})
	from := w.At.Add(-48 * time.Hour).Format(time.DateOnly)
	w.post(d.fin, "/v1/fin/legal-entities/LE/tax-treatments", "GET /v1/fin/legal-entities/LE/policy", M{"charge_code": "AIR_FREIGHT",
		"treatment": "EXEMPT_INTL_FREIGHT_FORWARDING", "rate_bp": 0, "effective_from": from, "occurred_at": w.hours(24)})
	w.post(d.fin, "/v1/fin/legal-entities/LE/invoice-series", "GET /v1/fin/legal-entities/LE/policy", M{"kind": "DEBIT_NOTE", "template": "DN{seq:6}",
		"first_number": 1, "occurred_at": w.hours(24)})
	return d
}

// months opens the legal entity's months from the walk's start to now (in UTC+8), and answers them in order.
func (d stage8Day) months() []string {
	w := d.w
	zone := time.FixedZone("UTC+8", 8*3600)
	first, last := w.At.In(zone), time.Now().In(zone)
	var out []string
	for m := time.Date(first.Year(), first.Month(), 1, 0, 0, 0, 0, zone); !m.After(last); m = m.AddDate(0, 1, 0) {
		p := m.Format("2006-01")
		w.post(d.fm, "/v1/fin/legal-entities/LE/accounting-periods", "", M{"period": p, "occurred_at": w.hours(24)})
		out = append(out, p)
	}
	return out
}

// keys sets the legal entity's posting keys: the fixed ones and, with codes, the air freight's revenue and cost.
func (d stage8Day) keys(codes bool) {
	keys := map[string]string{"@RECEIVABLE": "1122", "@PAYABLE": "2202", "@DEFERRED_REVENUE": "2203", "@DEFERRED_COST": "1405", "@SUSPENSE": "1901"}
	if codes {
		keys["REVENUE:AIR_FREIGHT"], keys["COST:AIR_FREIGHT"] = "6001.01", "6401.01"
	}
	for _, subject := range slices.Sorted(func(yield func(string) bool) {
		for k := range keys {
			if !yield(k) {
				return
			}
		}
	}) {
		d.w.post(d.fm, "/v1/fin/legal-entities/LE/posting-keys", "", M{"subject": subject, "posting_key": keys[subject], "occurred_at": d.w.hours(24)})
	}
}

// note issues HA2's debit note to customer B: its air freight, in CNY.
func (d stage8Day) note() {
	w := d.w
	w.post(d.fin, d.job+"/debit-notes", "GET "+d.job, M{"invoice_id": "DN-HA2", "debtor_party_id": "party-b", "line_nos": []int{1}, "currency": "CNY",
		"invoice_date": w.At.Add(25 * time.Hour).Format(time.DateOnly), "occurred_at": w.hours(25)})
}

// airlineInvoice records the airline's invoice of C-A1's air freight and matches it final to the pool's line.
func (d stage8Day) airlineInvoice(id string, hour int) {
	w := d.w
	pool := w.get(d.fin, d.pool)
	amount := minor(dig(items(pool, "lines"), 0), "cost")
	w.post(d.fin, "/v1/fin/creditor-invoices", "", M{"invoice_id": id, "legal_entity_id": "LE", "creditor_party_id": "airline-mu",
		"supplier_invoice_no": "MU-" + id, "invoice_date": w.At.Add(time.Duration(hour) * time.Hour).Format(time.DateOnly), "currency": "CNY",
		"lines": []M{{"charge_code": "AIR_FREIGHT", "description": "MAWB freight", "amount": amount}}, "occurred_at": w.hours(hour)})
	inv := "/v1/fin/creditor-invoices/" + id
	w.post(d.fin, inv+"/match", "GET "+inv, M{"matches": []M{{"line_no": 1, "target": M{"kind": "POOL_COST", "id": "P-1", "line_no": 1}, "amount": amount,
		"final": true}}, "occurred_at": w.hours(hour)})
}

// instructions answers the legal entity's posting instructions by kind: their statuses.
func (d stage8Day) instructions() map[string][]string {
	out := map[string][]string{}
	for _, in := range items(d.w.get(d.fm, "/v1/fin/posting-instructions?legal_entity_id=LE"), "items") {
		k := fmt.Sprint(dig(in, "kind"))
		out[k] = append(out[k], fmt.Sprint(dig(in, "status")))
	}
	return out
}

// todos answers the finance team's to-dos of a kind.
func (d stage8Day) todos(kind string) []any {
	var out []any
	for _, t := range items(d.w.get(d.fm, "/v1/to-dos?role=finance"), "items") {
		if dig(t, "kind") == kind {
			out = append(out, t)
		}
	}
	return out
}

// chargesSettled walks 十四 1, the charges settled: the debit note and the airline's invoice, the pool closed, the date
// of the departure, the job closed, the postings acknowledged by the ERP's stub, the fapiao issued, the months closed.
func (w *Walk) chargesSettled() {
	d := w.stage8Day()
	w.say("财务经理开会计月份、设记账键")
	months := d.months()
	d.keys(true)

	w.say("开账单；航空公司发票对上成本池的空运费；成本池分摊、关闭")
	d.note()
	d.airlineInvoice("CI-MU-1", 26)
	w.apportion("P-1", 1, nil, 27)
	w.post(d.fin, d.pool+"/close", "GET "+d.pool, M{"occurred_at": w.hours(28)})

	w.say("后台程序按起飞记下收入确认日；可关单列表里有 HA2，财务关单")
	recorded := w.settled(func() bool { return len(items(w.get(d.fin, d.job), "recognitions")) > 0 })
	job := w.get(d.fin, d.job)
	w.check("收入确认日按起飞（DEPARTURE）记下", recorded && dig(job, "recognitions", 0, "source") == "DEPARTURE", "%v", dig(job, "recognitions"))
	closable := items(w.get(d.fin, "/v1/fin/legal-entities/LE/closable-jobs"), "jobs")
	w.check("可关单列表列出 JOB-HA2", len(closable) == 1 && dig(closable, 0, "job_id") == "JOB-HA2", "%v", closable)
	w.post(d.fin, d.job+"/close", "GET "+d.job, M{"occurred_at": w.hours(29)})
	_, steps := w.milestones(d.ops, "/v1/shipments/HA2/milestones")
	w.check("时间线财务组“费用已结”达成", dig(steps["CHARGES_SETTLED"], "status") == "ACHIEVED" && dig(steps["CHARGES_SETTLED"], "group") == "FINANCE",
		"%v", steps["CHARGES_SETTLED"])

	w.say("记账指令：应收账单、应付对账、成本池余额、收入确认，交 ERP 桩，回执已入账")
	acknowledged := func() bool {
		in := d.instructions()
		for _, kind := range []string{"AR_INVOICE", "AP_MATCH", "POOL_BALANCE", "REVENUE_RECOGNITION"} {
			if len(in[kind]) == 0 || slices.ContainsFunc(in[kind], func(s string) bool { return s != "ACKNOWLEDGED" }) {
				return false
			}
		}
		return true
	}
	w.check("四类指令都已入账", w.settled(acknowledged), "%v", d.instructions())

	w.say("数电票：账单开出后自动申请（有免税的国际货代费，开普票），桩开出")
	f := w.get(d.fin, "/v1/fin/fapiao/FP-DN-HA2")
	number, _ := dig(f, "issued", "number").(string)
	w.check("FP-DN-HA2 已开，普票，20 位票号", dig(f, "state") == "ISSUED" && dig(f, "type") == "ORDINARY" && len(number) == 20, "%v %v %v",
		dig(f, "state"), dig(f, "type"), dig(f, "issued"))

	w.say("月底关账：按月关；关单所在月份关了，工作单不能重开")
	for _, m := range months {
		w.post(d.fm, "/v1/fin/legal-entities/LE/accounting-periods/"+m+"/close", "", M{"occurred_at": w.hours(30)})
	}
	refused := w.refused("关单月份关了，重开被拒", d.fm, d.job+"/reopen", "GET "+d.job, M{"reason": "a late airline invoice", "occurred_at": w.hours(31)}, 422)
	w.check("重开被拒：FIN_PERIOD_CLOSED", strings.Contains(fmt.Sprint(refused), "FIN_PERIOD_CLOSED"), "%v", refused)
}

// costDispute walks 十四 1, a supplier's invoice in dispute: the finance team's case on the consolidation, not cancelled
// by hand, ended once FIN records the dispute resolved.
func (w *Walk) costDispute() {
	d := w.stage8Day()
	d.airlineInvoice("CI-MU-2", 26)
	inv := "/v1/fin/creditor-invoices/CI-MU-2"
	w.say("航空公司发票提出争议：财务的待办里出现“费用争议”")
	w.post(d.fin, inv+"/dispute", "GET "+inv, M{"reason": "the chargeable weight is wrong", "occurred_at": w.hours(27)})
	opened := w.settled(func() bool { return len(d.todos("COST_DISPUTE")) == 1 })
	todos := d.todos("COST_DISPUTE")
	w.check("费用争议异常：财务的，拼箱 C-A1 下，指到这张发票", opened && strings.Contains(fmt.Sprint(dig(todos, 0, "where")), "CI-MU-2"), "%v", todos)
	var cases []any
	for _, c := range items(w.get(d.fm, "/v1/exception-cases?consolidation_id=C-A1&role=finance"), "items") {
		if dig(c, "kind") == "COST_DISPUTE" {
			cases = append(cases, c)
		}
	}
	if len(cases) == 1 {
		id := fmt.Sprint(dig(cases, 0, "case_id"))
		refused := w.send(d.fm, "/v1/exception-cases/"+id+"/cancel", "GET /v1/exception-cases/"+id, w.key(), M{"reason": "raised in error",
			"occurred_at": time.Now().UTC().Format(time.RFC3339Nano)})
		w.check("手工撤销被拒", refused.status == 403 || refused.status == 422, "%d %v", refused.status, refused.body)
	} else {
		w.check("费用争议异常一个", false, "%v", cases)
	}
	w.say("争议解决：异常随之结束")
	w.post(d.fin, inv+"/resolve-dispute", "GET "+inv, M{"reason": "the airline corrected the weight", "occurred_at": w.hours(28)})
	w.check("异常结束，待办里没有了", w.settled(func() bool { return len(d.todos("COST_DISPUTE")) == 0 }), "%v", d.todos("COST_DISPUTE"))
}

// postingToDos walks 十四 1, the posting to-dos: an instruction waiting for a month to be opened, a subject without its
// posting key; the month opened, the instruction is sent.
func (w *Walk) postingToDos() {
	d := w.stage8Day()
	w.say("只设了固定记账键，没开月份：开账单，指令等着；收入确认缺空运费的记账键")
	d.keys(false)
	d.note()
	waiting := w.settled(func() bool { return len(d.todos("POSTING_NO_OPEN_PERIOD")) == 1 })
	w.check("待办：法人 LE 的指令等着开月份", waiting && dig(d.todos("POSTING_NO_OPEN_PERIOD"), 0, "subject") == "LE", "%v", d.todos("POSTING_NO_OPEN_PERIOD"))
	missing := w.settled(func() bool { return len(d.todos("POSTING_KEY_MISSING")) > 0 })
	w.check("待办：缺 REVENUE:AIR_FREIGHT 的记账键", missing && strings.Contains(fmt.Sprint(d.todos("POSTING_KEY_MISSING")), "REVENUE:AIR_FREIGHT"), "%v",
		d.todos("POSTING_KEY_MISSING"))
	w.say("开月份：等着的指令发出，入账")
	d.months()
	w.check("应收账单指令已入账", w.settled(func() bool {
		ar := d.instructions()["AR_INVOICE"]
		return len(ar) == 1 && ar[0] == "ACKNOWLEDGED"
	}), "%v", d.instructions())
}
