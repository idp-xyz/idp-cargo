package bootstrap

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
)

// Stage6 are the walks of stage 6 through the API alone (验收标准_阶段6_跟踪与里程碑.md 六), each in a tenant of its own;
// the trial environment runs them (cargo-api -walk-stage6). Since V2.143: the milestones of both templates, as EVT
// reads them from the other contexts' facts and from the evidence an operator records.
var Stage6 = []Stage4Walk{
	{"air-milestones", (*Walk).airMilestones},
	{"sea-milestones", (*Walk).seaMilestones},
	{"sea-coload-milestones", (*Walk).seaCoLoadMilestones},
	{"exception-cases", (*Walk).exceptionCases},
	{"time-checks", (*Walk).timeChecks},
	{"air-line", (*Walk).airLine},
	{"sea-line", (*Walk).seaLine},
	{"transit-line", (*Walk).transitLine},
}

// milestones reads a subject's view and answers it with its milestones by code.
func (w *Walk) milestones(tok, path string) (map[string]any, map[string]any) {
	view := w.get(tok, path)
	by := map[string]any{}
	for _, m := range items(view, "milestones") {
		by[fmt.Sprint(dig(m, "code"))] = m
	}
	return view, by
}

// told is a milestone as a person reads it: its status, its pieces of the total where it counts them, how a shipment
// comes by it, and whether its sources disagree: "PARTIALLY_ACHIEVED 4/6 DIRECT".
func told(m any) string {
	out := fmt.Sprint(dig(m, "status"))
	if total := number(m, "total_pieces"); total > 0 {
		out += fmt.Sprintf(" %d/%d", number(m, "pieces"), total)
	}
	if d, _ := dig(m, "derivation").(string); d != "" {
		out += " " + strings.TrimSuffix(d, "_FROM_CONSOLIDATION")
	}
	if dig(m, "conflict") == true {
		out += " CONFLICT"
	}
	return out
}

// tells checks a view's milestones against what each is to tell, and answers what differs.
func tells(by map[string]any, want map[string]string) (bool, string) {
	var differs []string
	for _, code := range sortedKeys(want) {
		if got := told(by[code]); got != want[code] {
			differs = append(differs, fmt.Sprintf("%s: %s, want %s", code, got, want[code]))
		}
	}
	return len(differs) == 0, strings.Join(differs, "; ")
}

func (w *Walk) checkMilestones(point string, by map[string]any, want map[string]string) {
	ok, differs := tells(by, want)
	w.check(point, ok, "%s", differs)
}

// happenedAt is whether a milestone's time of a kind ("planned", "estimated", "actual") is the instant.
func happenedAt(m any, kind string, want time.Time) bool {
	s, _ := dig(m, kind).(string)
	t, err := time.Parse(time.RFC3339, s)
	return err == nil && t.Equal(want)
}

// evidenceBody is evidence an operator records of a subject: the fact at the hour, recorded at that hour, with its
// document.
func (w *Walk) evidenceBody(id, kind, subject, code string, hour int, source, reference string) M {
	return M{"evidence_id": id, "subject_kind": kind, "subject_id": subject, "code": code, "event_at": w.hours(hour),
		"document": M{"source": source, "reference": reference}, "occurred_at": w.hours(hour)}
}

// The air export consolidation's milestones (V2.143): HA1, door to door, and HA2, whose order states no movement, in
// C-A1. The airline flies 8 of the 10 cartons on the first flight and HA1's other 2 on the next; the operator records
// what no part of the system holds, corrects and retracts it.
func (w *Walk) airMilestones() {
	ops, wh, privacy := w.as("otto", "ops"), w.as("walt", "warehouse"), w.as("pia", "privacy") // the privacy officer holds no evt:Read (the administrator does since V2.145, for EVT's settings)
	w.say("阶段 6（V2.143）：空运出口集拼的里程碑")
	w.movement = map[string]string{"HA1": "DOOR_TO_DOOR"}
	w.airWorld(true, airHouses[:2]...)
	first, second := w.flight("MU587", w.departs()), w.flight("MU587", w.departs().Add(24*time.Hour))

	view, ha1 := w.milestones(ops, "/v1/shipments/HA1/milestones")
	w.check("1. HA1 的视图是空运出口集拼模板，23 步（含 V2.151 的报关两步、V2.153 的“分舱单已受理”），服务范围门到门", view["template"] == "AIR_EXPORT_CONSOL" && view["service_scope"] == "DOOR_TO_DOOR" &&
		len(ha1) == 23, "%v %v, %d 步", view["template"], view["service_scope"], len(ha1))
	w.checkMilestones("   收货后：计划确认、订舱确认（集拼）、货到仓库 6/6、安检 6/6、并入集拼、主单号已达成；起飞已预计；其余未到", ha1, map[string]string{
		"PICKED_UP": "PENDING DIRECT", "PLAN_CONFIRMED": "ACHIEVED DIRECT", "BOOKING_CONFIRMED": "ACHIEVED INHERITED", "RECEIVED": "ACHIEVED 6/6 DIRECT",
		"SCREENED": "ACHIEVED 6/6 DIRECT", "ATTACHED": "ACHIEVED DIRECT", "BUILT_UP": "PENDING DIRECT", "DEPARTED": "ESTIMATED DIRECT",
		"ARRIVED": "ESTIMATED DIRECT", "DELIVERED": "PENDING DIRECT", "HOUSE_DOCUMENT_ISSUED": "PENDING DIRECT", "MASTER_NUMBER_ASSIGNED": "ACHIEVED INHERITED"})
	w.check("   起飞的计划和预计时间都是订舱确认的航班时刻", happenedAt(ha1["DEPARTED"], "planned", w.departs()) && happenedAt(ha1["DEPARTED"], "estimated", w.departs()) &&
		happenedAt(ha1["PLAN_CONFIRMED"], "actual", w.At.Add(time.Hour)), "%v", ha1["DEPARTED"])
	_, ha2 := w.milestones(ops, "/v1/shipments/HA2/milestones")
	w.checkMilestones("2. HA2 的订单没写服务范围：上门提货、派送、签收不适用", ha2, map[string]string{"PICKED_UP": "NOT_APPLICABLE", "OUT_FOR_DELIVERY": "NOT_APPLICABLE",
		"DELIVERED": "NOT_APPLICABLE", "COLLECTED": "PENDING DIRECT"})

	// the operator records the pick-up at the shipper's door, with the trucker's note
	pickUp := w.evidenceBody("E-PU", "SHIPMENT", "HA1", "PICKED_UP", 6, "trucker's POD", "PU-HA1")
	pickUp["occurred_at"] = w.hours(13)
	r := w.send(ops, "/v1/evidence", "", "walk-pick-up", pickUp)
	again := w.send(ops, "/v1/evidence", "", "walk-pick-up", pickUp)
	pickUp["event_at"] = w.hours(7)
	other := w.send(ops, "/v1/evidence", "", "walk-pick-up", pickUp)
	_, ha1 = w.milestones(wh, "/v1/shipments/HA1/milestones")
	w.check("3. 操作员录入上门提货（附司机回单）：已达成，证据列出录入人和凭证；同一请求重发得到同一结果，换了内容被拒",
		r.status == 201 && again.status == 201 && again.body["evidence_id"] == "E-PU" && other.status == 409 && told(ha1["PICKED_UP"]) == "ACHIEVED DIRECT" &&
			dig(ha1["PICKED_UP"], "evidence", 0, "by") == "otto" && dig(ha1["PICKED_UP"], "evidence", 0, "reference") == "PU-HA1" &&
			dig(ha1["PICKED_UP"], "evidence", 0, "origin") == "OPERATOR", "%d %d %d, %s, %v", r.status, again.status, other.status, told(ha1["PICKED_UP"]),
		dig(ha1["PICKED_UP"], "evidence"))
	for what, c := range map[string]struct {
		tok    string
		body   M
		status int
	}{
		"仓库人员只能看不能录":      {wh, w.evidenceBody("E-X1", "SHIPMENT", "HA1", "COLLECTED", 13, "agent e-mail", "X1"), 403},
		"系统里已有的事实（起飞）不能录": {ops, w.evidenceBody("E-X2", "SHIPMENT", "HA1", "DEPARTED", 13, "agent e-mail", "X2"), 422},
		"HA2 不适用的上门提货不能录": {ops, w.evidenceBody("E-X3", "SHIPMENT", "HA2", "PICKED_UP", 13, "agent e-mail", "X3"), 422},
		"货票的里程碑不能录在集拼上":   {ops, w.evidenceBody("E-X4", "CONSOLIDATION", "C-A1", "DELIVERED", 13, "agent e-mail", "X4"), 422},
		"对象不存在":           {ops, w.evidenceBody("E-X5", "SHIPMENT", "NOPE", "COLLECTED", 13, "agent e-mail", "X5"), 404},
		"没有凭证":            {ops, w.evidenceBody("E-X6", "SHIPMENT", "HA1", "COLLECTED", 13, "", ""), 422},
	} {
		w.refused(what, c.tok, "/v1/evidence", "", c.body, c.status)
	}
	denied := w.do("GET", "/v1/shipments/HA1/milestones", privacy, "", "", nil)
	listed := w.get(ops, "/v1/evidence?subject_kind=SHIPMENT&subject_id=HA1")
	w.check("4. 该拒的都拒了，什么也没写；没有跟踪读取权限的人看不到视图", w.err == nil && denied.status == 403 && len(items(listed, "items")) == 1, "%d, %d 条证据",
		denied.status, len(items(listed, "items")))

	// the first day: tendered, 8 fly, 2 of HA1's offloaded
	w.dayOne()
	_, c := w.milestones(ops, "/v1/consolidations/C-A1/milestones")
	w.check("5. 交运后集拼的视图 9 步：散货备妥、交航司 10/10；第一班起飞 8/10，部分达成", len(c) == 9 && told(c["BUILT_UP"]) == "ACHIEVED 10/10" &&
		told(c["HANDED_OVER"]) == "ACHIEVED 10/10" && told(c["DEPARTED"]) == "PARTIALLY_ACHIEVED 8/10" && dig(c["DEPARTED"], "evidence", 0, "transport") == first,
		"%d 步, %s, %s, %s, %v", len(c), told(c["BUILT_UP"]), told(c["HANDED_OVER"]), told(c["DEPARTED"]), dig(c["DEPARTED"], "evidence"))
	_, ha1 = w.milestones(ops, "/v1/shipments/HA1/milestones")
	_, ha2 = w.milestones(ops, "/v1/shipments/HA2/milestones")
	w.check("6. 货票按自己的件数：HA1 起飞 4/6 部分达成，HA2 4/4 已达成；备妥和交航司按它的货所在的那次交运，6/6", told(ha1["DEPARTED"]) == "PARTIALLY_ACHIEVED 4/6 DIRECT" &&
		told(ha2["DEPARTED"]) == "ACHIEVED 4/4 DIRECT" && told(ha1["BUILT_UP"]) == "ACHIEVED 6/6 DIRECT" && told(ha1["HANDED_OVER"]) == "ACHIEVED 6/6 DIRECT",
		"HA1 %s, HA2 %s, %s, %s", told(ha1["DEPARTED"]), told(ha2["DEPARTED"]), told(ha1["BUILT_UP"]), told(ha1["HANDED_OVER"]))

	// the first flight lands; the other 2 fly the next day and land
	w.carrier("X-1", "ARRIVED", "", 8, first, 34)
	w.carrier("X-1", "DEPARTED", "", 2, second, 36)
	_, ha1 = w.milestones(ops, "/v1/shipments/HA1/milestones")
	w.check("7. 第二班起飞后 HA1 起飞 6/6 已达成，实际时间是第一班；到达 4/6", told(ha1["DEPARTED"]) == "ACHIEVED 6/6 DIRECT" && happenedAt(ha1["DEPARTED"], "actual", w.At.Add(20*time.Hour)) &&
		told(ha1["ARRIVED"]) == "PARTIALLY_ACHIEVED 4/6 DIRECT", "%s, %s", told(ha1["DEPARTED"]), told(ha1["ARRIVED"]))
	w.carrier("X-1", "ARRIVED", "", 2, second, 42)
	_, c = w.milestones(ops, "/v1/consolidations/C-A1/milestones")
	w.check("   两班都到后集拼起飞、到达 10/10", told(c["DEPARTED"]) == "ACHIEVED 10/10" && told(c["ARRIVED"]) == "ACHIEVED 10/10", "%s, %s", told(c["DEPARTED"]), told(c["ARRIVED"]))

	// the destination, as the agent reports it: recorded for the consolidation, then for the house
	w.post(ops, "/v1/evidence", "", w.evidenceBody("E-RCF", "CONSOLIDATION", "C-A1", "RECEIVED_FROM_FLIGHT", 43, "airline tracking page", "RCF-78112345675"))
	for _, e := range []struct {
		id, code  string
		hour      int
		reference string
	}{{"E-REL", "DESTINATION_RELEASED", 44, "MAIL-REL"}, {"E-NFD", "ARRIVAL_NOTIFIED", 44, "MAIL-NFD"}, {"E-OFD", "OUT_FOR_DELIVERY", 45, "MAIL-OFD"}} {
		w.post(ops, "/v1/evidence", "", w.evidenceBody(e.id, "SHIPMENT", "HA1", e.code, e.hour, "destination agent e-mail", e.reference))
	}
	part := func(id string, hour int, pieces int64) {
		body := w.evidenceBody(id, "SHIPMENT", "HA1", "DELIVERED", hour, "POD", "POD-"+id)
		body["pieces"], body["total_pieces"] = pieces, 6
		body["document"] = M{"source": "POD", "reference": "POD-" + id, "sha256": strings.Repeat("ab", 32)}
		w.post(ops, "/v1/evidence", "", body)
	}
	part("E-D1", 46, 4)
	_, ha1 = w.milestones(ops, "/v1/shipments/HA1/milestones")
	_, ha2 = w.milestones(ops, "/v1/shipments/HA2/milestones")
	w.checkMilestones("8. 目的站：集拼录的目的站收货传给两票货；HA1 放行、到货通知、派送已达成，签收 4/6 部分达成", ha1, map[string]string{
		"RECEIVED_FROM_FLIGHT": "ACHIEVED INHERITED", "DESTINATION_RELEASED": "ACHIEVED DIRECT", "ARRIVAL_NOTIFIED": "ACHIEVED DIRECT",
		"OUT_FOR_DELIVERY": "ACHIEVED DIRECT", "DELIVERED": "PARTIALLY_ACHIEVED 4/6 DIRECT", "COLLECTED": "PENDING DIRECT"})
	w.check("   HA2 也收到了目的站收货", told(ha2["RECEIVED_FROM_FLIGHT"]) == "ACHIEVED INHERITED" &&
		dig(ha2["RECEIVED_FROM_FLIGHT"], "evidence", 0, "consolidation_id") == "C-A1", "%s", told(ha2["RECEIVED_FROM_FLIGHT"]))
	part("E-D2", 47, 2)
	_, ha1 = w.milestones(ops, "/v1/shipments/HA1/milestones")
	w.check("9. 另外 2 件签收后：签收 6/6 已达成，实际时间是第一次签收", told(ha1["DELIVERED"]) == "ACHIEVED 6/6 DIRECT" && happenedAt(ha1["DELIVERED"], "actual", w.At.Add(46*time.Hour)) &&
		dig(ha1["DELIVERED"], "evidence", 0, "document_sha") != nil, "%s %v", told(ha1["DELIVERED"]), dig(ha1["DELIVERED"], "actual"))

	// the same document entered again is the evidence recorded first; a correction and a retraction leave the old readable
	same := w.post(ops, "/v1/evidence", "", w.evidenceBody("E-REL-AGAIN", "SHIPMENT", "HA1", "DESTINATION_RELEASED", 44, "destination agent e-mail", "MAIL-REL"))
	w.post(ops, "/v1/evidence/E-REL/supersession", "", M{"new_id": "E-REL-2", "reason": "the agent wrote the wrong hour", "occurred_at": w.hours(47),
		"correction": M{"event_at": w.hours(43), "document": M{"source": "destination agent e-mail", "reference": "MAIL-REL-FIX"}}})
	w.post(ops, "/v1/evidence/E-NFD/supersession", "", M{"reason": "the notice was another shipment's", "occurred_at": w.hours(47)})
	twice := w.refused("更正过的证据再更正", ops, "/v1/evidence/E-REL/supersession", "", M{"reason": "again", "occurred_at": w.hours(47)}, 422)
	_, ha1 = w.milestones(ops, "/v1/shipments/HA1/milestones")
	listed = w.get(ops, "/v1/evidence?subject_kind=SHIPMENT&subject_id=HA1")
	var superseded, retracted int
	for _, e := range items(listed, "items") {
		if s, _ := dig(e, "superseded_by").(string); s != "" {
			superseded++
		}
		if dig(e, "retracted") == true {
			retracted++
		}
	}
	w.check("10. 同一凭证重复录入只记一次；更正后放行时间按新证据，撤销后到货通知回到未到；原证据仍可查，更正过的不能再更正",
		same["evidence_id"] == "E-REL" && happenedAt(ha1["DESTINATION_RELEASED"], "actual", w.At.Add(43*time.Hour)) && len(items(ha1["DESTINATION_RELEASED"], "evidence")) == 1 &&
			told(ha1["ARRIVAL_NOTIFIED"]) == "PENDING DIRECT" && len(items(listed, "items")) == 7 && superseded == 1 && retracted == 1 &&
			strings.Contains(fmt.Sprint(twice), "EVT_EVIDENCE_SUPERSEDED"), "%v, %s, %s, %d 条证据（%d 条被更正，%d 条被撤销）, %v", same["evidence_id"],
		told(ha1["DESTINATION_RELEASED"]), told(ha1["ARRIVAL_NOTIFIED"]), len(items(listed, "items")), superseded, retracted, twice)

	// two sources that give two times for the release: both listed, the disagreement said; retracting one ends it
	call := w.evidenceBody("E-REL-CALL", "SHIPMENT", "HA1", "DESTINATION_RELEASED", 45, "broker's call", "CALL-1")
	call["occurred_at"] = w.hours(47)
	w.post(ops, "/v1/evidence", "", call)
	_, ha1 = w.milestones(ops, "/v1/shipments/HA1/milestones")
	disagree := told(ha1["DESTINATION_RELEASED"])
	w.post(ops, "/v1/evidence/E-REL-CALL/supersession", "", M{"reason": "the broker meant another shipment", "occurred_at": w.hours(47)})
	_, ha1 = w.milestones(ops, "/v1/shipments/HA1/milestones")
	w.check("11. 两个来源对放行时间说法不一：两条都列出并标明冲突；撤销其中一条后冲突消失", disagree == "ACHIEVED DIRECT CONFLICT" &&
		told(ha1["DESTINATION_RELEASED"]) == "ACHIEVED DIRECT", "%s, 然后 %s", disagree, told(ha1["DESTINATION_RELEASED"]))
}

// The ocean LCL export's milestones (V2.143): the two boxes of C-1 on EVER GIVEN. What SEA holds of the containers
// (the empty pick-up, the gate-in, the VGM) is the consolidation's once both containers have it; the carrier's reports
// are read as SEA holds them; the house bill's issue comes from DOC; the destination is recorded by the operator.
func (w *Walk) seaMilestones() {
	ops, dora, dan, lead := w.as("otto", "ops"), w.as("dora", "docs"), w.as("dan", "docs"), w.as("lee", "docs", "finance-manager")
	w.say("阶段 6（V2.143）：海运出口拼箱的里程碑")
	w.twoBoxes(nil)
	etd := w.At.Add(78 * time.Hour)

	view, c := w.milestones(ops, "/v1/consolidations/C-1/milestones")
	w.check("1. C-1 的视图是海运出口拼箱模板，集拼自己的 12 步；自己的箱，“交拼箱公司货站”不适用", view["template"] == "OCEAN_LCL_EXPORT" && len(c) == 12 &&
		told(c["HANDED_OVER"]) == "NOT_APPLICABLE", "%v, %d 步, %s", view["template"], len(c), told(c["HANDED_OVER"]))
	w.checkMilestones("   装箱封箱后：订舱确认、装箱 30/30、封箱 30/30、VGM 提交 30/30、主单号已达成；开航已预计；提空箱、进港未到", c, map[string]string{
		"BOOKING_CONFIRMED": "ACHIEVED", "EMPTY_PICKED_UP": "PENDING", "STUFFED": "ACHIEVED 30/30", "SEALED": "ACHIEVED 30/30", "VGM_SUBMITTED": "ACHIEVED 30/30",
		"GATED_IN": "PENDING", "LOADED_ON_BOARD": "PENDING", "DEPARTED": "ESTIMATED", "ARRIVED": "ESTIMATED", "DEVANNED": "PENDING",
		"MASTER_NUMBER_ASSIGNED": "ACHIEVED"})
	w.check("   开航的计划和预计时间是订舱确认的船期；提空箱、进港取自海运模块，这里不能录", happenedAt(c["DEPARTED"], "planned", etd) && happenedAt(c["DEPARTED"], "estimated", etd) &&
		dig(c["EMPTY_PICKED_UP"], "enterable") != true && dig(c["GATED_IN"], "enterable") != true && dig(c["DEVANNED"], "enterable") == true, "%v", c["DEPARTED"])
	w.refused("提空箱已由海运模块记录，这里不能录", ops, "/v1/evidence", "", w.evidenceBody("E-X1", "CONSOLIDATION", "C-1", "EMPTY_PICKED_UP", 21, "depot slip", "X1"), 422)

	// the depot's slips of the empty containers, entered in SEA afterwards: one box, then both
	empty := func(visit string, happened int) {
		w.post(ops, "/v1/container-visits/"+visit+"/events", "GET /v1/container-visits/"+visit, M{"kind": "EMPTY_PICKED_UP", "location": "CNSHG",
			"happened_at": w.hours(happened), "source": "depot", "reference": "EIR-" + visit, "occurred_at": w.hours(21)})
	}
	empty("CV-1", 13)
	_, c = w.milestones(ops, "/v1/consolidations/C-1/milestones")
	one := told(c["EMPTY_PICKED_UP"])
	empty("CV-2", 14)
	_, c = w.milestones(ops, "/v1/consolidations/C-1/milestones")
	w.check("2. 提空箱：一个箱提了还不算，两个箱都提了才算，时间是先提的那个", one == "PENDING" && told(c["EMPTY_PICKED_UP"]) == "ACHIEVED" &&
		happenedAt(c["EMPTY_PICKED_UP"], "actual", w.At.Add(13*time.Hour)) && len(items(c["EMPTY_PICKED_UP"], "evidence")) == 2, "%s, 然后 %s", one, told(c["EMPTY_PICKED_UP"]))

	// both boxes gated in and loaded; the line reports the departure and, at the other end, the discharge
	w.loadOnBoard("CV-1", 30)
	w.loadOnBoard("CV-2", 31)
	fact := func(kind string, happened int, of M) {
		body := M{"kind": kind, "vessel": "EVER GIVEN", "voyage": "0123W", "source": "line's tracking page", "reference": kind + "-OM-1", "sha256": strings.Repeat("7d", 32),
			"happened_at": w.hours(happened), "occurred_at": w.hours(happened)}
		for k, v := range of {
			body[k] = v
		}
		w.post(ops, "/v1/ocean-movements/OM-1/carrier-facts", "GET /v1/ocean-movements/OM-1", body)
	}
	fact("DEPARTED", 33, M{"container_number": "CSQU3054383"})
	_, c = w.milestones(ops, "/v1/consolidations/C-1/milestones")
	_, h01 := w.milestones(ops, "/v1/shipments/SH-H01/milestones")
	_, h04 := w.milestones(ops, "/v1/shipments/SH-H04/milestones")
	w.checkMilestones("3. 两个箱进港、装船 30/30；船公司只报了箱 A 开航：集拼开航 18/30 部分达成，到港仍是预计", c, map[string]string{"GATED_IN": "ACHIEVED 30/30",
		"LOADED_ON_BOARD": "ACHIEVED 30/30", "DEPARTED": "PARTIALLY_ACHIEVED 18/30", "ARRIVED": "ESTIMATED"})
	w.check("   箱 A 里的 H01 已开航 6/6，箱 B 里的 H04 还没有；证据来自海运模块，带船名航次", told(h01["DEPARTED"]) == "ACHIEVED 6/6 DIRECT" &&
		told(h04["DEPARTED"]) == "ESTIMATED DIRECT" && told(h04["LOADED_ON_BOARD"]) == "ACHIEVED 6/6 DIRECT" && dig(c["DEPARTED"], "evidence", 0, "source") == "SEA" &&
		dig(c["DEPARTED"], "evidence", 0, "transport") == "EVER GIVEN 0123W" && happenedAt(c["DEPARTED"], "actual", w.At.Add(33*time.Hour)),
		"H01 %s, H04 %s, %v", told(h01["DEPARTED"]), told(h04["DEPARTED"]), dig(c["DEPARTED"], "evidence"))
	fact("DEPARTED", 34, M{"container_number": "TEMU1234565", "reference": "DEPARTED-OM-1-B"})
	_, c = w.milestones(ops, "/v1/consolidations/C-1/milestones")
	w.check("   箱 B 也报开航后集拼开航 30/30", told(c["DEPARTED"]) == "ACHIEVED 30/30", "%s", told(c["DEPARTED"]))

	// the house bill of H01: drafted, approved by a colleague, issued
	w.post(ops, "/v1/ocean-movements/OM-1/finalize-doc-facts", "GET /v1/ocean-movements/OM-1", M{"occurred_at": w.hours(34)})
	w.post(dora, "/v1/issuance-authorities", "", M{"authority_id": "AUTH-HBL", "legal_entity_id": "LE", "kind": "HBL", "issue_place": "CNSHG",
		"qualification": "HBL authority", "validity": M{"from": w.hours(0), "until": nil}, "evidence_ref": "contracts/AUTH-HBL", "occurred_at": w.hours(35)})
	w.post(dora, "/v1/documents", "", M{"document_id": "DOC-HBL-H01", "kind": "HBL", "movement_id": "OM-1", "shipment_id": "SH-H01", "payment_indicator": "PREPAID",
		"release": "EXPRESS", "occurred_at": w.hours(35)})
	w.post(dan, "/v1/documents/DOC-HBL-H01/approve", "GET /v1/documents/DOC-HBL-H01", M{"occurred_at": w.hours(35)})
	w.post(dora, "/v1/orders/O-H01/party-locks", "GET /v1/orders/O-H01", M{"holder_id": "DOC-HBL-H01", "occurred_at": w.hours(35)})
	w.post(lead, "/v1/documents/DOC-HBL-H01/issue", "GET /v1/documents/DOC-HBL-H01", M{"credit_override_reason": "the controller approved the credit", "occurred_at": w.hours(36)})

	view, h01 = w.milestones(dora, "/v1/shipments/SH-H01/milestones")
	w.check("4. H01 的视图 25 步（含 V2.151 的报关两步、V2.153 的“分舱单已受理”），订单没写服务范围", view["template"] == "OCEAN_LCL_EXPORT" && len(h01) == 25 && (view["service_scope"] == nil || view["service_scope"] == ""), "%v, %d 步, %v",
		view["template"], len(h01), view["service_scope"])
	w.checkMilestones("   H01：货到货站 6/6、并入拼箱；装箱、封箱、VGM、进港、装船、开航按它所在的箱 6/6；订舱、提空箱、主单号随集拼；提单已签发；上门提货、签收不适用", h01, map[string]string{
		"PICKED_UP": "NOT_APPLICABLE", "PLAN_CONFIRMED": "ACHIEVED DIRECT", "BOOKING_CONFIRMED": "ACHIEVED INHERITED", "RECEIVED": "ACHIEVED 6/6 DIRECT",
		"ATTACHED": "ACHIEVED DIRECT", "EMPTY_PICKED_UP": "ACHIEVED INHERITED", "STUFFED": "ACHIEVED 6/6 DIRECT", "SEALED": "ACHIEVED 6/6 DIRECT",
		"VGM_SUBMITTED": "ACHIEVED 6/6 DIRECT", "GATED_IN": "ACHIEVED 6/6 DIRECT", "LOADED_ON_BOARD": "ACHIEVED 6/6 DIRECT", "DEPARTED": "ACHIEVED 6/6 DIRECT",
		"ARRIVED": "ESTIMATED DIRECT", "HOUSE_DOCUMENT_ISSUED": "ACHIEVED DIRECT", "MASTER_NUMBER_ASSIGNED": "ACHIEVED INHERITED", "DELIVERED": "NOT_APPLICABLE"})
	w.check("   提单签发的证据来自单证模块，时间是签发时间", dig(h01["HOUSE_DOCUMENT_ISSUED"], "evidence", 0, "source") == "DOC" &&
		happenedAt(h01["HOUSE_DOCUMENT_ISSUED"], "actual", w.At.Add(36*time.Hour)), "%v", dig(h01["HOUSE_DOCUMENT_ISSUED"], "evidence"))

	// the other end: discharged as the line reports; unpacked, released, notified and collected as the agent reports
	fact("DISCHARGED", 44, M{"bill_number": "LINU2611000457"})
	w.post(ops, "/v1/evidence", "", w.evidenceBody("E-DEV", "CONSOLIDATION", "C-1", "DEVANNED", 45, "destination agent e-mail", "MAIL-DEV"))
	for _, e := range []struct {
		id, code string
		hour     int
	}{{"E-REL", "DESTINATION_RELEASED", 46}, {"E-NFD", "ARRIVAL_NOTIFIED", 46}, {"E-COL", "COLLECTED", 47}} {
		w.post(ops, "/v1/evidence", "", w.evidenceBody(e.id, "SHIPMENT", "SH-H01", e.code, e.hour, "destination agent e-mail", "MAIL-"+e.id))
	}
	w.refused("到港的货票不录签收", ops, "/v1/evidence", "", w.evidenceBody("E-X2", "SHIPMENT", "SH-H01", "DELIVERED", 47, "POD", "X2"), 422)
	_, h01 = w.milestones(ops, "/v1/shipments/SH-H01/milestones")
	_, h04 = w.milestones(ops, "/v1/shipments/SH-H04/milestones")
	w.checkMilestones("5. 目的港：船公司按主单报卸船（两个箱）；拆箱是集拼录的，传给箱里有货的货票；H01 放行、到货通知、提货已达成", h01, map[string]string{
		"ARRIVED": "ACHIEVED 6/6 DIRECT", "DEVANNED": "ACHIEVED INHERITED", "DESTINATION_RELEASED": "ACHIEVED DIRECT", "ARRIVAL_NOTIFIED": "ACHIEVED DIRECT",
		"COLLECTED": "ACHIEVED DIRECT"})
	w.checkMilestones("   箱 B 里的 H04 也到港、拆箱了，自己的放行和提货还没有；它的提单没签发", h04, map[string]string{"ARRIVED": "ACHIEVED 6/6 DIRECT",
		"DEVANNED": "ACHIEVED INHERITED", "DESTINATION_RELEASED": "PENDING DIRECT", "COLLECTED": "PENDING DIRECT", "HOUSE_DOCUMENT_ISSUED": "PENDING DIRECT"})
}

// The milestones of a co-loader's consolidation (the owner's twenty-seventh decision, 1): H01 (6 cartons) and H02 (4)
// are tendered to the co-loader's CFS and sail under its bill; the forwarder has no container. The empty pick-up, the
// stuffing, the seal, the VGM and the gate-in do not apply; the tender is "handed over"; on board, departed and
// arrived are as the co-loader reports them.
func (w *Walk) seaCoLoadMilestones() {
	admin, ops, wh := w.as("ada", "admin"), w.as("otto", "ops"), w.as("walt", "warehouse")
	w.say("阶段 6（V2.143）：交拼箱公司的海运集拼的里程碑")
	etd := w.At.Add(78 * time.Hour)
	packs := map[string]int64{"H01": 6, "H02": 4}
	houses := []string{"H01", "H02"}
	lower := strings.ToLower

	w.post(admin, "/v1/legal-entities", "", M{"legal_entity_id": "LE", "registered_name": "上海货代有限公司", "jurisdiction": "CN", "evidence_ref": "licence", "occurred_at": w.hours(0)})
	w.post(admin, "/v1/legal-entities/LE/verify", `"1"`, M{"occurred_at": w.hours(0)})
	party := func(id, name, role string) {
		w.post(admin, "/v1/parties", "", M{"party_id": id, "legal_name": name, "country_code": "CN", "occurred_at": w.hours(0)})
		w.post(admin, "/v1/parties/"+id+"/activate", `"1"`, M{"evidence_ref": "registry extract", "occurred_at": w.hours(0)})
		w.post(admin, "/v1/parties/"+id+"/roles", `"2"`, M{"legal_entity_id": "LE", "role_code": role, "valid_from": w.At.Add(-time.Hour).Format(time.RFC3339),
			"evidence_ref": "contract", "occurred_at": w.hours(0)})
	}
	party("coloader-x", "Shanghai Consol Co", "CO_LOADER")
	for _, h := range houses {
		party("party-"+lower(h), "Customer "+h, "CUSTOMER")
		q, o, ob, s := "Q-"+h, "O-"+h, "OB-"+h, "SH-"+h
		w.post(ops, "/v1/quotes", "", M{"quote_id": q, "legal_entity_id": "LE", "customer_party_id": "party-" + lower(h), "currency": "USD",
			"lines":      []M{{"charge_code": "OCEAN_FREIGHT", "sell": M{"currency": "USD", "minor": 60_000}, "cost": M{"currency": "USD", "minor": 0}}},
			"valid_from": w.hours(0), "valid_until": w.At.Add(14 * 24 * time.Hour).Format(time.RFC3339), "occurred_at": w.hours(0)})
		w.post(ops, "/v1/quotes/"+q+"/accept", `"1"`, M{"evidence_kind": "EMAIL", "evidence_ref": "mail", "occurred_at": w.hours(1)})
		w.post(ops, "/v1/orders", "", M{"order_id": o, "quote_id": q, "customer_party_id": "party-" + lower(h), "transport": M{"mode": "SEA", "container_mode": "LCL"},
			"lines": []M{{"description": "Cartons of furniture parts", "packs": packs[h], "package_type": "CT", "gross_weight": kgm(300)}}, "occurred_at": w.hours(2)})
		w.post(ops, "/v1/orders/"+o+"/obligations", `"1"`, M{"line_no": 1, "obligation_id": ob, "packs": packs[h], "gross_weight": kgm(300), "occurred_at": w.hours(3)})
		w.post(ops, "/v1/obligations/"+ob+"/reservations", "", M{"obligation_version": 1, "shipment_id": s, "occurred_at": w.hours(4)})
		w.post(ops, "/v1/shipments", "", M{"shipment_id": s, "obligation_id": ob, "obligation_version": 1, "occurred_at": w.hours(5)})
		w.post(ops, "/v1/shipments/"+s+"/plan", `"1"`, M{"transport_mode": "SEA", "container_mode": "LCL", "origin": loc("CNSHA"), "destination": loc("DEHAM"),
			"departure_window": M{"from": etd.Add(-6 * time.Hour).Format(time.RFC3339), "until": etd.Add(48 * time.Hour).Format(time.RFC3339)}, "reason": "vessel booked",
			"occurred_at": w.hours(6)})
		w.post(ops, "/v1/shipments/"+s+"/confirm", `"2"`, M{"occurred_at": w.hours(7)})
	}

	// PHY: the co-load consolidation, its houses, the cartons received at the forwarder's CFS
	w.post(ops, "/v1/consolidations", "", M{"consolidation_id": "C-1", "mode": "SEA", "kind": "SEA_LCL_COLOAD", "operating_legal_entity_id": "LE", "origin": loc("CNSHA"),
		"destination": loc("DEHAM"), "planned_departure": etd.Format(time.RFC3339), "house_cut_off": etd.Add(-12 * time.Hour).Format(time.RFC3339), "occurred_at": w.hours(8)})
	for _, h := range houses {
		w.post(ops, "/v1/consolidations/C-1/houses", "", M{"shipment_id": "SH-" + h, "expected_membership_revision": 0, "occurred_at": w.hours(9)})
		w.post(ops, "/v1/shipments/SH-"+h+"/consol-attachments", "GET /v1/shipments/SH-"+h, M{"consolidation_id": "C-1", "occurred_at": w.hours(9)})
	}
	cfs := M{"location": loc("CNSHG"), "code": "SHA-CFS1"}
	for _, h := range houses {
		lot := "/v1/cargo-lots/L-" + h
		w.post(wh, lot+"/receipts", `"0"`, M{"shipment_id": "SH-" + h, "facility": cfs, "packs": packs[h], "package_type": "CT", "condition": "GOOD",
			"evidence": evidenceAt("CFS-WMS", "GRN-"+h, w.hours(14)), "occurred_at": w.hours(14)})
		w.post(wh, lot+"/measurements", `"1"`, M{"gross_weight": kgm(300), "volume": M{"unit": "CMQ", "amount": 5_000_000}, "method": "SCALE",
			"evidence": evidenceAt("CFS-SCALE", "W-"+h, w.hours(14)), "occurred_at": w.hours(14)})
		w.post(wh, lot+"/complete", `"2"`, M{"occurred_at": w.hours(14)})
	}

	// BOOK and SEA: the space bought from the co-loader, the movement under its bill
	evidence := M{"sha256": strings.Repeat("6b", 32), "storage_id": "mail/coloader.eml", "media_type": "message/rfc822", "captured_at": w.hours(10)}
	space := M{"gross_weight": kgm(600), "volume": M{"unit": "DMQ", "amount": 10_000}}
	w.post(ops, "/v1/bookings", "", M{"booking_id": "BK-1", "kind": "SEA_LCL_CO_LOAD", "legal_entity_id": "LE", "carrier_party_id": "coloader-x", "consolidation_id": "C-1",
		"request": M{"legs": []M{{"loading": loc("CNSHA"), "discharge": loc("DEHAM"), "departure_date": etd.Format(time.DateOnly)}}, "capacity": space}, "occurred_at": w.hours(10)})
	w.post(ops, "/v1/bookings/BK-1/sent", `"1"`, M{"channel": "EMAIL", "evidence": evidence, "occurred_at": w.hours(10)})
	w.post(ops, "/v1/bookings/BK-1/confirmation", `"2"`, M{"answer": M{"channel": "EMAIL", "evidence": evidence, "references": []M{{"type": "BOOKING_NUMBER", "value": "CO-BK-1"}}},
		"lines": []M{{"capacity": space, "legs": []M{{"loading": loc("CNSHA"), "discharge": loc("DEHAM"), "vessel": "EVER GIVEN", "voyage": "0123W",
			"etd": etd.Format(time.RFC3339), "eta": etd.Add(30 * 24 * time.Hour).Format(time.RFC3339)}}}}, "occurred_at": w.hours(11)})

	view, c := w.milestones(ops, "/v1/consolidations/C-1/milestones")
	w.check("1. 交拼箱公司的集拼：提空箱、装箱、封箱、VGM、进港五步不适用；“交拼箱公司货站”未到", view["co_load"] == true && len(c) == 12 &&
		told(c["EMPTY_PICKED_UP"]) == "NOT_APPLICABLE" && told(c["STUFFED"]) == "NOT_APPLICABLE" && told(c["SEALED"]) == "NOT_APPLICABLE" &&
		told(c["VGM_SUBMITTED"]) == "NOT_APPLICABLE" && told(c["GATED_IN"]) == "NOT_APPLICABLE" && told(c["HANDED_OVER"]) == "PENDING" &&
		told(c["BOOKING_CONFIRMED"]) == "ACHIEVED" && told(c["DEPARTED"]) == "ESTIMATED", "%v, %d 步, %s %s %s", view["co_load"], len(c), told(c["STUFFED"]),
		told(c["HANDED_OVER"]), told(c["DEPARTED"]))

	// H01's cartons tendered to the co-loader's CFS; H02's wait in the warehouse
	x := "/v1/load-executions/X-1"
	w.post(ops, "/v1/consolidations/C-1/close", "GET /v1/consolidations/C-1", M{"occurred_at": w.hours(15)})
	w.post(ops, "/v1/load-executions", "", M{"execution_id": "X-1", "consolidation_id": "C-1", "kind": "TENDER", "facility": M{"location": loc("CNSHG"), "code": "COLOADER-CFS"},
		"occurred_at": w.hours(16)})
	w.post(ops, x+"/start", `"1"`, M{"occurred_at": w.hours(16)})
	w.post(ops, x+"/loaded", "GET "+x, M{"lot_id": "L-H01", "packs": 6, "evidence": evidenceAt("TRUCK-APP", "DLV-H01", w.hours(16)), "occurred_at": w.hours(16)})
	w.post(ops, x+"/close", "GET "+x, M{"evidence": evidenceAt("COLOADER-CFS", "RCPT-X-1", w.hours(17)), "occurred_at": w.hours(17)})
	_, c = w.milestones(ops, "/v1/consolidations/C-1/milestones")
	_, h01 := w.milestones(ops, "/v1/shipments/SH-H01/milestones")
	_, h02 := w.milestones(ops, "/v1/shipments/SH-H02/milestones")
	w.check("2. H01 的 6 件交到拼箱公司货站，H02 的 4 件还在仓库：集拼 6/10 部分达成，H01 6/6 已达成，H02 未到", told(c["HANDED_OVER"]) == "PARTIALLY_ACHIEVED 6/10" &&
		told(h01["HANDED_OVER"]) == "ACHIEVED 6/6 DIRECT" && told(h02["HANDED_OVER"]) == "PENDING DIRECT" && told(h01["STUFFED"]) == "NOT_APPLICABLE",
		"集拼 %s, H01 %s, H02 %s", told(c["HANDED_OVER"]), told(h01["HANDED_OVER"]), told(h02["HANDED_OVER"]))

	// the movement under the co-loader's bill; the co-loader reports the loading and the departure by its bill
	w.post(ops, "/v1/ocean-movements", "", M{"movement_id": "OM-1", "consolidation_id": "C-1", "booking_id": "BK-1", "occurred_at": w.hours(18)})
	w.post(ops, "/v1/ocean-movements/OM-1/master-bills", "GET /v1/ocean-movements/OM-1", M{"number": "cosu6400123450", "kind": "COLOAD_BILL",
		"evidence": M{"sha256": strings.Repeat("9c", 32), "storage_id": "mail/coload-bill.pdf", "media_type": "application/pdf", "captured_at": w.hours(19)}, "occurred_at": w.hours(19)})
	fact := func(kind string, happened int) {
		w.post(ops, "/v1/ocean-movements/OM-1/carrier-facts", "GET /v1/ocean-movements/OM-1", M{"kind": kind, "bill_number": "COSU6400123450", "vessel": "EVER GIVEN",
			"voyage": "0123W", "source": "co-loader's e-mail", "reference": kind + "-OM-1", "sha256": strings.Repeat("7d", 32), "happened_at": w.hours(happened),
			"occurred_at": w.hours(happened)})
	}
	fact("LOADED_ON_BOARD", 30)
	fact("DEPARTED", 33)
	_, c = w.milestones(ops, "/v1/consolidations/C-1/milestones")
	_, h01 = w.milestones(ops, "/v1/shipments/SH-H01/milestones")
	_, h02 = w.milestones(ops, "/v1/shipments/SH-H02/milestones")
	w.check("3. 拼箱公司按它的提单报装船、开航：交过去的 6 件算，集拼 6/10；H01 已开航，没交货的 H02 没有；主单号是拼箱公司的提单号",
		told(c["LOADED_ON_BOARD"]) == "PARTIALLY_ACHIEVED 6/10" && told(c["DEPARTED"]) == "PARTIALLY_ACHIEVED 6/10" && told(h01["DEPARTED"]) == "ACHIEVED 6/6 DIRECT" &&
			told(h02["DEPARTED"]) == "ESTIMATED DIRECT" && told(c["MASTER_NUMBER_ASSIGNED"]) == "ACHIEVED" && happenedAt(h01["DEPARTED"], "actual", w.At.Add(33*time.Hour)),
		"集拼 %s %s, H01 %s, H02 %s, %s", told(c["LOADED_ON_BOARD"]), told(c["DEPARTED"]), told(h01["DEPARTED"]), told(h02["DEPARTED"]), told(c["MASTER_NUMBER_ASSIGNED"]))
	w.post(ops, "/v1/evidence", "", w.evidenceBody("E-DEV", "CONSOLIDATION", "C-1", "DEVANNED", 45, "destination agent e-mail", "MAIL-DEV"))
	_, h01 = w.milestones(ops, "/v1/shipments/SH-H01/milestones")
	_, h02 = w.milestones(ops, "/v1/shipments/SH-H02/milestones")
	w.check("4. 目的港拆箱录在集拼上：传给交了货的 H01，不传给没交货的 H02", told(h01["DEVANNED"]) == "ACHIEVED INHERITED" && told(h02["DEVANNED"]) == "PENDING INHERITED",
		"H01 %s, H02 %s", told(h01["DEVANNED"]), told(h02["DEVANNED"]))
}

// cases reads the exception cases of a query (all, or open only) as "KIND SEVERITY STATUS [houses]", by kind.
func (w *Walk) cases(tok, query string, all bool) (map[string]map[string]any, []string) {
	path := "/v1/exception-cases?" + query
	if all {
		path += "&all=true"
	}
	by := map[string]map[string]any{}
	var told []string
	for _, c := range items(w.get(tok, path), "items") {
		m, _ := c.(map[string]any)
		by[fmt.Sprint(m["kind"])] = m
		told = append(told, fmt.Sprintf("%v %v %v %v", m["kind"], m["severity"], m["status"], m["shipments"]))
	}
	sort.Strings(told)
	return by, told
}

// The exception cases (V2.144; 验收标准_阶段6_跟踪与里程碑.md 六 V2.144 and 九): the airline delays C-A1's flight a day,
// which HA2's customer must agree to; then it offloads 2 of HA1's cartons, which fly the next day; then two sources
// give two times for HA2's release. Each is a case when the consolidation's cases are refreshed, shown in the to-do
// list in place of the to-dos it stands for, handled by a person, and resolved when the fact waited for arrives, or
// cancelled with the reason.
func (w *Walk) exceptionCases() {
	ops, lee, wh := w.as("otto", "ops"), w.as("lee", "ops-supervisor"), w.as("walt", "warehouse")
	w.say("阶段 6（V2.144）：异常案")
	w.airWorld(true, airHouses[:2]...)
	refresh := func(tok, path string, hour int) map[string]any {
		return w.post(tok, path+"/exception-cases/refresh", "", M{"occurred_at": w.hours(hour)})
	}

	// the delay, followed in one step: HA2's 12-hour window is exceeded
	w.oneStep(ops, "/v1/operations/follow-booking-change", "OP-DELAY", M{"booking_id": "BK-1", "reason": "SCHEDULE_CHANGE",
		"answer": M{"channel": "EMAIL", "evidence": M{"sha256": strings.Repeat("5c", 32), "storage_id": "mail/delay.eml", "media_type": "message/rfc822",
			"captured_at": w.hours(13)}},
		"lines": []M{{"capacity": M{"pieces": 10, "gross_weight": kgm(500)}, "legs": []M{airLeg("MU587", w.departs().Add(24*time.Hour))}}}, "occurred_at": w.hours(13)})
	before, _ := w.toDos(ops, "consolidation_id=C-A1")
	r := refresh(ops, "/v1/consolidations/C-A1", 13)
	_, open := w.cases(ops, "consolidation_id=C-A1", false)
	after, list := w.toDos(ops, "consolidation_id=C-A1")
	w.check("1. 航司推迟航班、货票跟上后刷新：开一个改期改配案，HA2 超出客户窗口所以为高；开案前待办是“等客户答复”，开案后只显示这个案",
		len(items(r, "opened")) == 1 && fmt.Sprint(open) == "[CAPACITY_CHANGE HIGH PENDING [HA1 HA2]]" && slices.Contains(before, "FUL:DATE_CHANGE_AWAITING_CUSTOMER:HA2") &&
			!slices.Contains(after, "FUL:DATE_CHANGE_AWAITING_CUSTOMER:HA2") && slices.ContainsFunc(list, func(i any) bool { return dig(i, "kind") == "CAPACITY_CHANGE" && dig(i, "severity") == "HIGH" }),
		"%v, %v, 之前 %v, 之后 %v", r, open, before, after)
	ha2 := w.get(ops, "/v1/shipments/HA2/execution")
	w.post(ops, "/v1/shipments/HA2/date-answers", "GET /v1/shipments/HA2", M{"link_no": number(ha2, "current_link"), "answer": "ACCEPTED",
		"evidence_ref": "mail/ha2-accepts-the-next-day.eml", "occurred_at": w.hours(14)})
	r = refresh(ops, "/v1/consolidations/C-A1", 14)
	all, _ := w.cases(ops, "consolidation_id=C-A1", true)
	change := all["CAPACITY_CHANGE"]
	w.check("2. HA2 的客户接受新日期后再刷新：案自动解决，写明等来的事实", len(items(r, "resolved")) == 1 && change["status"] == "RESOLVED" &&
		strings.Contains(fmt.Sprint(dig(change, "events", 1, "reason")), "no customer's answer is awaited"), "%v, %v", r, change)

	// the first day: 2 of HA1's cartons offloaded
	w.dayOne()
	before, _ = w.toDos(ops, "consolidation_id=C-A1")
	r = refresh(ops, "/v1/shipments/HA1", 21) // a house's refresh is its consolidation's
	_, open = w.cases(ops, "consolidation_id=C-A1", false)
	after, _ = w.toDos(ops, "consolidation_id=C-A1")
	whToDos, _ := w.toDos(wh, "consolidation_id=C-A1&role=warehouse")
	w.check("3. 甩货后刷新：开一个甩货案，高；待办里集拼模块的差异和货票模块的“待起飞”换成这个案；仓库的待办里没有它",
		len(items(r, "opened")) == 1 && fmt.Sprint(open) == "[OFFLOAD HIGH PENDING [HA1]]" && slices.Contains(before, "FUL:PIECES_AWAITING_FLIGHT:HA1") &&
			!slices.Contains(after, "FUL:PIECES_AWAITING_FLIGHT:HA1") && !slices.ContainsFunc(after, func(s string) bool { return strings.HasPrefix(s, "PHY:OFFLOADED") }) &&
			slices.ContainsFunc(before, func(s string) bool { return strings.HasPrefix(s, "PHY:OFFLOADED") }) && slices.Contains(after, "EVT:OFFLOAD:") &&
			!slices.ContainsFunc(whToDos, func(s string) bool { return strings.HasPrefix(s, "EVT:") }),
		"%v, %v, 之前 %v, 之后 %v, 仓库 %v", r, open, before, after, whToDos)
	all, _ = w.cases(ops, "consolidation_id=C-A1", false)
	id := fmt.Sprint(all["OFFLOAD"]["case_id"])
	c := "/v1/exception-cases/" + id
	denied := w.send(wh, c+"/take", "GET "+c, w.key(), M{"occurred_at": w.hours(22)})
	w.post(ops, c+"/take", "GET "+c, M{"occurred_at": w.hours(22)})
	stale := w.send(ops, c+"/notes", `"1"`, w.key(), M{"note": "x", "occurred_at": w.hours(22)})
	noReason := w.refused("从别人手里接手不写原因", lee, c+"/take", "GET "+c, M{"occurred_at": w.hours(23)}, 422)
	w.post(lee, c+"/take", "GET "+c, M{"reason": "otto is off today", "occurred_at": w.hours(23)})
	w.post(lee, c+"/notes", "GET "+c, M{"note": "MU confirmed the 2 cartons on tomorrow's MU587", "occurred_at": w.hours(23)})
	k := w.get(ops, c)
	w.check("4. 接手、改由主管接手（写明原因）、记处理记录；仓库人员不能接手，用旧版本号改被拒，不写原因接手被拒",
		denied.status == 403 && stale.status == 409 && strings.Contains(fmt.Sprint(noReason), "EVT_CASE_CHANGE_REFUSED") && k["status"] == "IN_PROGRESS" &&
			k["assignee"] == "lee" && number(k, "revision") == 4, "%d %d %v, %v %v r%d", denied.status, stale.status, noReason, k["status"], k["assignee"], number(k, "revision"))

	// the other 2 fly the next day
	w.carrier("X-1", "DEPARTED", "", 2, w.flight("MU587", w.departs().Add(24*time.Hour)), 44)
	w.fulTakes("HA1", 45)
	r = refresh(ops, "/v1/consolidations/C-A1", 45)
	k = w.get(ops, c)
	after, _ = w.toDos(ops, "consolidation_id=C-A1")
	w.check("5. 被甩的 2 件第二天起飞后刷新：甩货案自动解决；集拼模块的差异还没处理，重新出现在待办里",
		len(items(r, "resolved")) == 1 && k["status"] == "RESOLVED" && strings.Contains(fmt.Sprint(dig(k, "events", 4, "reason")), "departed") &&
			slices.ContainsFunc(after, func(s string) bool { return strings.HasPrefix(s, "PHY:OFFLOADED") }) && !slices.Contains(after, "EVT:OFFLOAD:"),
		"%v, %v %v, %v", r, k["status"], dig(k, "events"), after)

	// two sources, two times for HA2's release
	for _, e := range []struct {
		id, source string
		hour       int
	}{{"E-MAIL", "destination agent e-mail", 44}, {"E-CALL", "broker's call", 45}} {
		body := w.evidenceBody(e.id, "SHIPMENT", "HA2", "DESTINATION_RELEASED", e.hour, e.source, "REL-"+e.id)
		body["occurred_at"] = w.hours(46)
		w.post(ops, "/v1/evidence", "", body)
	}
	r = refresh(ops, "/v1/shipments/HA2", 46)
	all, _ = w.cases(ops, "shipment_id=HA2", false) // a house's own conflict follows the house: it is listed by the house
	conflict := all["EVIDENCE_CONFLICT"]
	cc := "/v1/exception-cases/" + fmt.Sprint(conflict["case_id"])
	noReason = w.refused("不写原因取消", ops, cc+"/cancel", "GET "+cc, M{"occurred_at": w.hours(46)}, 422)
	w.post(ops, cc+"/cancel", "GET "+cc, M{"reason": "the broker's call was about another shipment; it is retracted", "occurred_at": w.hours(46)})
	w.post(ops, "/v1/evidence/E-CALL/supersession", "", M{"reason": "about another shipment", "occurred_at": w.hours(47)})
	again := refresh(ops, "/v1/consolidations/C-A1", 47)
	_, open = w.cases(ops, "shipment_id=HA2", false)
	_, everything := w.cases(ops, "shipment_id=HA2", true)
	toDos, _ := w.toDos(ops, "consolidation_id=C-A1&module=EVT")
	w.check("6. 两个来源对 HA2 的放行时间说法不一：开一个证据冲突案，低；取消要写原因；撤销那条证据后再刷新不会重开",
		len(items(r, "opened")) == 1 && conflict["severity"] == "LOW" && fmt.Sprint(conflict["shipments"]) == "[HA2]" &&
			strings.Contains(fmt.Sprint(noReason), "EVT_CASE_CHANGE_REFUSED") && len(items(again, "opened"))+len(items(again, "resolved")) == 0 && len(open) == 0 &&
			fmt.Sprint(everything) == "[CAPACITY_CHANGE HIGH RESOLVED [HA1 HA2] EVIDENCE_CONFLICT LOW CANCELLED [HA2]]" && len(toDos) == 0,
		"%v, %v, %v, 再刷新 %v, 未结 %v, 全部 %v, 待办 %v", r, conflict, noReason, again, open, everything, toDos)
}

// The time checks (V2.145; 验收标准_阶段6_跟踪与里程碑.md 六 V2.145 and 十一): nothing is checked until the supervisor sets
// a number; then a cut-off near without its milestone is a case, MEDIUM, in place of BOOK's to-do of that cut-off, and
// marked past its handling limit; a booking long unanswered is a case in place of BOOK's to-do; an arrival notice
// estimated hours ago and not recorded is overdue, resolved when it is recorded; a shorter lead loosens, so the
// administrator approves it, and the cut-off is no longer near. The checks run at the refresh's time: now.
func (w *Walk) timeChecks() {
	ops, lee, ada := w.as("otto", "ops"), w.as("lee", "ops-supervisor"), w.as("ada", "admin")
	w.say("阶段 6（V2.145）：定时检查")
	w.airWorld(true, airHouses[:1]...)
	now := func(after time.Duration) string { return time.Now().UTC().Add(after).Format(time.RFC3339Nano) }
	refresh := func(path string, after time.Duration) map[string]any {
		return w.post(ops, path+"/exception-cases/refresh", "", M{"occurred_at": now(after)})
	}
	// C-T1: a booking confirmed with the airline's cut-offs 25 hours from now, and another sent 8 hours ago, unanswered
	departs := time.Now().UTC().Add(30 * time.Hour).Truncate(time.Minute)
	cutOff := departs.Add(-5 * time.Hour)
	w.post(ops, "/v1/consolidations", "", M{"consolidation_id": "C-T1", "mode": "AIR", "kind": "AIR_CONSOL", "operating_legal_entity_id": "LE", "origin": iataAt("PVG"),
		"destination": iataAt("JFK"), "planned_departure": departs.Format(time.RFC3339), "house_cut_off": departs.Add(-12 * time.Hour).Format(time.RFC3339),
		"occurred_at": w.hours(30)})
	evidence := M{"sha256": strings.Repeat("7c", 32), "storage_id": "mail/BK-T1.eml", "media_type": "message/rfc822", "captured_at": w.hours(30)}
	for _, b := range []struct {
		id   string
		hour int
	}{{"BK-T1", 30}, {"BK-T2", 40}} {
		w.post(ops, "/v1/bookings", "", M{"booking_id": b.id, "kind": "AIR_CONSOL", "legal_entity_id": "LE", "carrier_party_id": "airline-mu", "consolidation_id": "C-T1",
			"request": M{"legs": []M{{"loading": iataAt("PVG"), "discharge": iataAt("JFK"), "flight": "MU591", "departure_date": departs.Format(time.DateOnly)}},
				"capacity": M{"pieces": 10, "gross_weight": kgm(500)}}, "occurred_at": w.hours(b.hour)})
		w.post(ops, "/v1/bookings/"+b.id+"/sent", `"1"`, M{"channel": "CARRIER_PORTAL", "evidence": evidence, "occurred_at": w.hours(b.hour)})
	}
	leg := airLeg("MU591", departs)
	leg["cut_offs"] = []M{{"kind": "CARGO_ACCEPTANCE", "at": cutOff.Format(time.RFC3339), "time_zone": "Asia/Shanghai"},
		{"kind": "DOCUMENTS", "at": cutOff.Format(time.RFC3339), "time_zone": "Asia/Shanghai"}}
	w.post(ops, "/v1/bookings/BK-T1/confirmation", `"2"`, M{"answer": M{"channel": "EMAIL", "evidence": evidence,
		"references": []M{{"type": "MAWB_NUMBER", "value": "781-34567890"}}}, "lines": []M{{"capacity": M{"pieces": 10, "gross_weight": kgm(500)},
		"legs": []M{leg}}}, "occurred_at": w.hours(31)})
	subjects := func(list []any, module, kind string) []string {
		var out []string
		for _, i := range list {
			if dig(i, "module") == module && dig(i, "kind") == kind {
				out = append(out, fmt.Sprint(dig(i, "subject")))
			}
		}
		return out
	}
	r := refresh("/v1/consolidations/C-T1", 0)
	_, before := w.toDos(ops, "consolidation_id=C-T1")
	w.check("1. 没有设置时刷新不开案；待办照旧有收货截止、单证截止和等答复的订舱",
		len(items(r, "opened")) == 0 && len(subjects(before, "BOOK", "CUT_OFF_DUE")) == 2 && fmt.Sprint(subjects(before, "BOOK", "AWAITING_CARRIER")) == "[BK-T2]",
		"%v, %v", r, before)

	change := func(id string, entries ...M) M {
		return M{"change_id": id, "entries": entries, "reason": "the operators' agreed timings"}
	}
	entry := func(key, value string, minutes int) M {
		e := M{"scope_kind": "TENANT", "key": key, "value": value}
		if minutes > 0 {
			e["param"] = minutes
		}
		return e
	}
	denied := w.send(ops, "/v1/evt-settings-changes", "", w.key(), change("OPS-1", entry("evt.LeadVGM", "AHEAD", 60)))
	set := w.post(lee, "/v1/evt-settings-changes", "", change("TIME-1", entry("evt.LeadCargoAcceptance", "AHEAD", 1800),
		entry("evt.OverdueArrivalNotified", "AFTER", 60), entry("evt.BookingUnanswered", "AFTER", 120), entry("evt.LimitDeadline", "WITHIN", 1)))
	settings := w.get(ops, "/v1/evt-settings")
	inForce := map[string]any{}
	for _, it := range items(settings, "items") {
		inForce[fmt.Sprint(dig(it, "key"))] = it
	}
	w.check("2. 操作员不能改规则设置；主管设了收货截止提前 30 小时、到货通知容忍 1 小时、订舱等答复 2 小时、截止案时限 1 分钟，都是收紧，当场生效",
		denied.status == 403 && number(set, "settings_version") == 1 && number(settings, "version") == 1 && dig(inForce["evt.LeadCargoAcceptance"], "value") == "AHEAD" &&
			dig(inForce["evt.LeadVGM"], "value") == "NOT_CHECKED" && dig(inForce["evt.LeadVGM"], "default") == true,
		"%d, %v, %v", denied.status, set, settings)

	r = refresh("/v1/consolidations/C-T1", time.Second)
	cases, open := w.cases(ops, "consolidation_id=C-T1", false)
	_, after := w.toDos(ops, "consolidation_id=C-T1")
	deadline := cases["DEADLINE"]
	w.check("3. 刷新：收货截止 25 小时后到、还没交航司，开截止案，中，1 分钟时限；订舱等了 8 小时，开久未答复案；待办里这两条换成案，单证截止照旧",
		len(items(r, "opened")) == 2 && len(open) == 2 && deadline["severity"] == "MEDIUM" && deadline["due_at"] != nil && cases["BOOKING_UNANSWERED"]["severity"] == "MEDIUM" &&
			len(subjects(after, "BOOK", "CUT_OFF_DUE")) == 1 && len(subjects(after, "BOOK", "AWAITING_CARRIER")) == 0 && len(subjects(after, "EVT", "DEADLINE")) == 1 &&
			len(subjects(after, "EVT", "BOOKING_UNANSWERED")) == 1,
		"%v, %v, %v", r, open, after)

	r = refresh("/v1/consolidations/C-T1", 90*time.Second)
	dc := "/v1/exception-cases/" + fmt.Sprint(deadline["case_id"])
	k := w.get(ops, dc)
	_, after = w.toDos(ops, "consolidation_id=C-T1")
	marked := slices.ContainsFunc(after, func(i any) bool { return dig(i, "kind") == "DEADLINE" && dig(i, "due_passed") == true })
	w.check("4. 一分半钟后再刷新：截止案过了处理时限，案上记一条“超时”，待办里标出",
		len(items(r, "due")) == 1 && k["due_passed"] == true && dig(k, "events", len(items(k, "events"))-1, "kind") == "DUE_PASSED" && marked, "%v, %v, %v", r, k, after)

	// HA1's arrival notice, estimated 8 hours ago and not recorded since; then recorded
	estimate := w.evidenceBody("E-NFD-EST", "SHIPMENT", "HA1", "ARRIVAL_NOTIFIED", 40, "destination agent e-mail", "ETA-NFD")
	estimate["classifier"] = "ESTIMATED"
	w.post(ops, "/v1/evidence", "", estimate)
	r = refresh("/v1/shipments/HA1", 2*time.Minute)
	all, _ := w.cases(ops, "shipment_id=HA1", false)
	overdue := all["OVERDUE"]
	w.post(ops, "/v1/evidence", "", w.evidenceBody("E-NFD", "SHIPMENT", "HA1", "ARRIVAL_NOTIFIED", 47, "destination agent e-mail", "NFD-1"))
	again := refresh("/v1/shipments/HA1", 2*time.Minute)
	o := w.get(ops, "/v1/exception-cases/"+fmt.Sprint(overdue["case_id"]))
	w.check("5. HA1 的到货通知预计 8 小时前、一直没录：开超期案，中，在货票上；录了到货通知再刷新，案自动解决",
		len(items(r, "opened")) == 1 && overdue["severity"] == "MEDIUM" && overdue["subject_kind"] == "SHIPMENT" && len(items(again, "resolved")) == 1 &&
			o["status"] == "RESOLVED" && strings.Contains(fmt.Sprint(dig(o, "events", 1, "reason")), "ARRIVAL_NOTIFIED is recorded"), "%v, %v, %v, %v", r, overdue, again, o)

	// a shorter lead warns later: it loosens; the supervisor may not approve it, the administrator does
	shorter := w.post(lee, "/v1/evt-settings-changes", "", change("TIME-2", entry("evt.LeadCargoAcceptance", "AHEAD", 60)))
	own := w.send(lee, "/v1/evt-settings-changes/TIME-2/approve", "", w.key(), M{})
	approved := w.post(ada, "/v1/evt-settings-changes/TIME-2/approve", "", M{})
	r = refresh("/v1/consolidations/C-T1", 3*time.Minute)
	k = w.get(ops, dc)
	w.check("6. 主管把提前量改成 1 小时是放宽：要等批准，主管自己不能批，管理员批准后生效；再刷新，截止不再临近，截止案自动解决",
		number(shorter, "settings_version") == 0 && own.status == 403 && number(approved, "settings_version") == 2 && k["status"] == "RESOLVED" &&
			strings.Contains(fmt.Sprint(dig(k, "events", len(items(k, "events"))-1, "reason")), "no longer near"), "%v, %d, %v, %v, %v", shorter, own.status, approved, r, k)

	// the lead back to 30 hours: the same cut-off near again is its next case (十二 1); a refresh dated hours back checks
	// no time and leaves the time checks' cases alone
	w.post(lee, "/v1/evt-settings-changes", "", change("TIME-3", entry("evt.LeadCargoAcceptance", "AHEAD", 1800)))
	r = refresh("/v1/consolidations/C-T1", 4*time.Minute)
	cases, _ = w.cases(ops, "consolidation_id=C-T1", false)
	back := w.post(ops, "/v1/consolidations/C-T1/exception-cases/refresh", "", M{"occurred_at": w.hours(40)})
	_, still := w.cases(ops, "consolidation_id=C-T1", false)
	w.check("7. 提前量改回 30 小时：同一个截止又临近，开这个截止的第二个案（前一个留着）；往回补刷新（8 小时前）不做定时检查并在回答里说明，已有的案不动",
		len(items(r, "opened")) == 1 && number(cases["DEADLINE"], "occurrence") == 2 && cases["DEADLINE"]["case_id"] != deadline["case_id"] &&
			len(items(back, "opened"))+len(items(back, "resolved")) == 0 && back["no_time_checks"] == true && r["no_time_checks"] == nil && len(still) == 2,
		"%v, %v, %v, %v", r, cases["DEADLINE"], back, still)
}
