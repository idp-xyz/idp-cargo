package bootstrap

import (
	"strings"
	"time"
)

// Stage7 are the walks of stage 7, customs (V2.148 onward), run through the API alone; the trial environment replays
// them (cargo-api -walk-stage7).
var Stage7 = []Stage4Walk{
	{"customs-cases", (*Walk).customsCases},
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
