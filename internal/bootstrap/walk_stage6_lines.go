package bootstrap

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// The walks of whole lines (V2.147; 验收标准_阶段6_跟踪与里程碑.md 六 V2.146): through the API alone, each person with the
// token of their job role, to the delivery, the milestone views and the exception cases checked at each step. The cases
// are refreshed through the API at each step, as cargo-worker would on the events; each refresh is dated at the step's
// hour, a look back that checks no time (the cut-offs and the overdue milestones are the time-checks walk's).

// unfinished lists the timeline steps of a view that are neither achieved nor not applicable, as "CODE STATUS".
func unfinished(view map[string]any) []string {
	var out []string
	for code, m := range view {
		if dig(m, "group") != "TIMELINE" {
			continue
		}
		if s := fmt.Sprint(dig(m, "status")); s != "ACHIEVED" && s != "NOT_APPLICABLE" {
			out = append(out, code+" "+s)
		}
	}
	sort.Strings(out)
	return out
}

// refreshCases refreshes the cases of a consolidation or a shipment at an hour and answers the cases open in it, as
// "KIND SEVERITY".
func (w *Walk) refreshCases(path string, hour int) []string {
	ops := w.as("otto", "ops")
	w.post(ops, path+"/exception-cases/refresh", "", M{"occurred_at": w.hours(hour)})
	query := "consolidation_id=" + strings.TrimPrefix(path, "/v1/consolidations/")
	if strings.HasPrefix(path, "/v1/shipments/") {
		query = "shipment_id=" + strings.TrimPrefix(path, "/v1/shipments/")
	}
	var out []string
	for _, c := range items(w.get(ops, "/v1/exception-cases?"+query), "items") {
		out = append(out, fmt.Sprintf("%v %v", dig(c, "kind"), dig(c, "severity")))
	}
	sort.Strings(out)
	return out
}

// record records an operator's evidence of a step of a subject at an hour.
func (w *Walk) record(id, kind, subject, code string, hour int) {
	w.post(w.as("otto", "ops"), "/v1/evidence", "", w.evidenceBody(id, kind, subject, code, hour, "destination agent e-mail", "MAIL-"+id))
}

// airLine: C-A1's ten cartons, two of HA1's offloaded by the airline on the first day's flight; the forwarder takes them
// back and re-plans them in one step as HA1-2 on C-A2's flight the next day; both flights land, the destination agent
// reports the receipt, the release and the notice, HA1 and HA1-2 are delivered to the door and HA2 collected.
func (w *Walk) airLine() {
	ops := w.as("otto", "ops")
	w.say("阶段 6（V2.147）：空运集拼被甩 2 件后改配到下一班，走到签收")
	w.movement = map[string]string{"HA1": "DOOR_TO_DOOR"}
	w.airWorld(true, airHouses[:2]...)
	w.record("E-PICK-HA1", "SHIPMENT", "HA1", "PICKED_UP", 10)
	_, c := w.milestones(ops, "/v1/consolidations/C-A1/milestones")
	_, ha1 := w.milestones(ops, "/v1/shipments/HA1/milestones")
	w.check("1. 收货、安检、并入集拼后：HA1 上门提货、收货、安检、并入已达成，起飞是订舱的预计时间；没有异常案",
		told(ha1["PICKED_UP"]) == "ACHIEVED DIRECT" && strings.HasPrefix(told(ha1["RECEIVED"]), "ACHIEVED") && strings.HasPrefix(told(ha1["SCREENED"]), "ACHIEVED") &&
			strings.HasPrefix(told(ha1["ATTACHED"]), "ACHIEVED") && told(c["DEPARTED"]) == "ESTIMATED" && len(w.refreshCases("/v1/consolidations/C-A1", 13)) == 0,
		"HA1 %v, C-A1 %s", unfinished(ha1), told(c["DEPARTED"]))

	// the first day: tendered, accepted and manifested by the airline; 8 fly, 2 of HA1's offloaded
	w.tender("C-A1", "X-1", []string{"L-HA1", "L-HA2"}, 18)
	first := w.flight("MU587", w.departs())
	w.carrier("X-1", "ACCEPTED", "", 10, first, 19)
	w.carrier("X-1", "MANIFESTED", "", 10, first, 19)
	w.carrier("X-1", "DEPARTED", "", 8, first, 20)
	w.carrier("X-1", "OFFLOADED", "HA1", 2, first, 20)
	w.fulTakes("HA1", 21)
	w.fulTakes("HA2", 21)
	cases := w.refreshCases("/v1/consolidations/C-A1", 21)
	_, c = w.milestones(ops, "/v1/consolidations/C-A1/milestones")
	_, ha1 = w.milestones(ops, "/v1/shipments/HA1/milestones")
	w.check("2. 第一班起飞 8 件、甩下 HA1 的 2 件：集拼起飞 8/10，HA1 4/6；开一个甩货案，高",
		told(c["DEPARTED"]) == "PARTIALLY_ACHIEVED 8/10" && told(ha1["DEPARTED"]) == "PARTIALLY_ACHIEVED 4/6 DIRECT" && fmt.Sprint(cases) == "[OFFLOAD HIGH]",
		"C-A1 %s, HA1 %s, %v", told(c["DEPARTED"]), told(ha1["DEPARTED"]), cases)

	// the forwarder takes the 2 cartons back and re-plans them in one step on C-A2's flight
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
		"reason": "the 2 cartons go on C-A2's flight the next day", "occurred_at": w.hours(23),
		// the 2 cartons taken back move to HA1-2's lot under new labels, weighed (V2.128): HA1 holds 4 since
		"received_packs_moving": 2, "from_lot_id": "L-HA1", "new_lot_id": "L-HA1-2", "label_reference": "LBL-HA1-2",
		"label_evidence": evidenceAt("WMS", "RELABEL-HA1-2", w.hours(23)),
		"weighing":       M{"gross_weight": kgm(100), "method": "SCALE", "evidence": evidenceAt("WMS", "WEIGH-HA1-2", w.hours(23))}})
	w.post(ops, "/v1/consolidations/C-A1/reconcile", "GET /v1/consolidations/C-A1", M{"occurred_at": w.hours(24)})
	cases = w.refreshCases("/v1/consolidations/C-A1", 24)
	_, ha1 = w.milestones(ops, "/v1/shipments/HA1/milestones")
	w.check("3. 一步式改配做完：HA1 改成 4 件、起飞 4/4；余下 2 件成了 HA1-2，在 C-A2；甩货案自动解决",
		dig(op, "state") == "DONE" && told(ha1["DEPARTED"]) == "ACHIEVED 4/4 DIRECT" && len(cases) == 0, "%v, HA1 %s, %v", dig(op, "state"), told(ha1["DEPARTED"]), cases)

	// C-A2: HA1-2's lot tendered and flown the next day; its pick-up was HA1's, recorded for it too
	w.record("E-PICK-HA1-2", "SHIPMENT", "HA1-2", "PICKED_UP", 24)
	w.tender("C-A2", "X-2", []string{"L-HA1-2"}, 26)
	second := w.flight("MU589", w.departs().Add(24*time.Hour))
	w.carrier("X-2", "ACCEPTED", "", 2, second, 27)
	w.carrier("X-2", "MANIFESTED", "", 2, second, 27)
	w.carrier("X-2", "DEPARTED", "", 2, second, 36)
	w.fulTakes("HA1-2", 37)
	w.carrier("X-1", "ARRIVED", "", 8, first, 34)
	w.carrier("X-2", "ARRIVED", "", 2, second, 44)
	_, ha12 := w.milestones(ops, "/v1/shipments/HA1-2/milestones")
	_, c = w.milestones(ops, "/v1/consolidations/C-A1/milestones")
	w.check("4. 两班都到：C-A1 起飞、到达 8/8；HA1-2 在 C-A2 的航班上起飞、到达 2/2",
		told(c["DEPARTED"]) == "ACHIEVED 8/8" && told(c["ARRIVED"]) == "ACHIEVED 8/8" && told(ha12["DEPARTED"]) == "ACHIEVED 2/2 DIRECT" &&
			told(ha12["ARRIVED"]) == "ACHIEVED 2/2 DIRECT", "C-A1 %s %s, HA1-2 %s %s", told(c["DEPARTED"]), told(c["ARRIVED"]), told(ha12["DEPARTED"]), told(ha12["ARRIVED"]))

	// the destination: the receipt from each flight; each house released, notified and collected from the airline;
	// HA1 and HA1-2, door to door, out for delivery and delivered
	w.record("E-RCF-1", "CONSOLIDATION", "C-A1", "RECEIVED_FROM_FLIGHT", 35)
	w.record("E-RCF-2", "CONSOLIDATION", "C-A2", "RECEIVED_FROM_FLIGHT", 45)
	for _, h := range []struct {
		id   string
		door bool
		hour int
	}{{"HA1", true, 36}, {"HA2", false, 36}, {"HA1-2", true, 45}} {
		w.record("E-REL-"+h.id, "SHIPMENT", h.id, "DESTINATION_RELEASED", h.hour)
		w.record("E-NFD-"+h.id, "SHIPMENT", h.id, "ARRIVAL_NOTIFIED", h.hour)
		w.record("E-COL-"+h.id, "SHIPMENT", h.id, "COLLECTED", h.hour+1)
		if h.door {
			w.record("E-OFD-"+h.id, "SHIPMENT", h.id, "OUT_FOR_DELIVERY", h.hour+1)
			w.record("E-DLV-"+h.id, "SHIPMENT", h.id, "DELIVERED", h.hour+2)
		}
	}
	cases1, cases2 := w.refreshCases("/v1/consolidations/C-A1", 47), w.refreshCases("/v1/consolidations/C-A2", 47)
	views := map[string][]string{}
	for _, s := range []string{"shipments/HA1", "shipments/HA2", "shipments/HA1-2", "consolidations/C-A1", "consolidations/C-A2"} {
		if _, v := w.milestones(ops, "/v1/"+s+"/milestones"); len(unfinished(v)) > 0 {
			views[s] = unfinished(v)
		}
	}
	w.check("5. 三票货都走到签收或提货：两个集拼和三票货的时间线上每一步都已达成或不适用；没有未结的异常案",
		len(views) == 0 && len(cases1)+len(cases2) == 0, "%v, C-A1 %v, C-A2 %v", views, cases1, cases2)
}

// seaLine: C-1's two boxes booked on EVER GIVEN; the line rolls box B (H04, H05) at the terminal; the forwarder books
// EVER GLORY a week later and moves the box and its houses there; H05's customer, outside its window, accepts the later
// vessel; both vessels sail and discharge; the destination agent reports the devanning, the release and the notices,
// each of the five houses is collected, and H05, port to door, delivered.
func (w *Walk) seaLine() {
	ops := w.as("otto", "ops")
	w.say("阶段 6（V2.147）：海运拼箱被甩柜后改到下一航次，走到提货")
	w.movement = map[string]string{"H05": "PORT_TO_DOOR"}
	w.twoBoxes(map[string]time.Duration{"H04": 14 * 24 * time.Hour})
	for i, visit := range []string{"CV-1", "CV-2"} {
		w.post(ops, "/v1/container-visits/"+visit+"/events", "GET /v1/container-visits/"+visit, M{"kind": "EMPTY_PICKED_UP", "location": "CNSHG",
			"happened_at": w.hours(13 + i), "source": "depot", "reference": "EIR-" + visit, "occurred_at": w.hours(21)})
	}
	_, c := w.milestones(ops, "/v1/consolidations/C-1/milestones")
	w.checkMilestones("1. 两个箱提空箱、装箱、封箱、VGM 后：这几步 30/30 已达成，开航是订舱的预计时间；没有异常案", c, map[string]string{
		"EMPTY_PICKED_UP": "ACHIEVED", "STUFFED": "ACHIEVED 30/30", "SEALED": "ACHIEVED 30/30", "VGM_SUBMITTED": "ACHIEVED 30/30", "DEPARTED": "ESTIMATED"})
	w.check("   没有异常案", len(w.refreshCases("/v1/consolidations/C-1", 21)) == 0, "")

	// box A gated in and loaded on EVER GIVEN; the line reports box B rolled
	fact := func(movement, kind, vessel, voyage string, hour int, of M) {
		body := M{"kind": kind, "vessel": vessel, "voyage": voyage, "source": "line's tracking page", "reference": fmt.Sprintf("%s-%s-%d", kind, movement, hour),
			"sha256": strings.Repeat("7d", 32), "happened_at": w.hours(hour), "occurred_at": w.hours(hour)}
		for k, v := range of {
			body[k] = v
		}
		w.post(ops, "/v1/ocean-movements/"+movement+"/carrier-facts", "GET /v1/ocean-movements/"+movement, body)
	}
	w.loadOnBoard("CV-1", 23)
	fact("OM-1", "ROLLED", "EVER GIVEN", "0123W", 23, M{"container_number": "TEMU1234565"})
	cases := w.refreshCases("/v1/consolidations/C-1", 23)
	h05, h01 := w.get(ops, "/v1/exception-cases?shipment_id=SH-H05"), w.get(ops, "/v1/exception-cases?shipment_id=SH-H01")
	w.check("2. 船公司报箱 B 被甩：开一个改期改配案，中；案上是箱 B 里的 H04、H05，箱 A 的 H01 没有", fmt.Sprint(cases) == "[CAPACITY_CHANGE MEDIUM]" &&
		len(items(h05, "items")) == 1 && len(items(h01, "items")) == 0 && fmt.Sprint(dig(items(h05, "items")[0], "shipments")) == "[SH-H04 SH-H05]",
		"%v, H05 %v, H01 %d", cases, items(h05, "items"), len(items(h01, "items")))

	// the forwarder books EVER GLORY, moves box B there and links its houses to the new booking; EVER GIVEN sails with box A
	w.seaBooking("BK-2", "C-1", "EVER GLORY", "0130W", w.At.Add(240*time.Hour), 24)
	w.post(ops, "/v1/ocean-movements", "", M{"movement_id": "OM-2", "consolidation_id": "C-1", "booking_id": "BK-2", "occurred_at": w.hours(24)})
	w.post(ops, "/v1/container-visits/CV-2/roll", "GET /v1/container-visits/CV-2", M{"to_movement_id": "OM-2", "reason": "shut out at the terminal; rolled to EVER GLORY 0130W",
		"occurred_at": w.hours(25)})
	for _, s := range []string{"SH-H04", "SH-H05"} {
		w.post(ops, "/v1/shipments/"+s+"/capacity-links", "GET /v1/shipments/"+s, M{"booking_id": "BK-2", "line": 1, "occurred_at": w.hours(26)})
	}
	fact("OM-1", "DEPARTED", "EVER GIVEN", "0123W", 27, M{"container_number": "CSQU3054383"})
	cases = w.refreshCases("/v1/consolidations/C-1", 27)
	_, v01 := w.milestones(ops, "/v1/shipments/SH-H01/milestones")
	_, v05 := w.milestones(ops, "/v1/shipments/SH-H05/milestones")
	w.check("3. 箱 B 改到 EVER GLORY，H04、H05 跟上新订舱；EVER GIVEN 带箱 A 开航：H01 开航 6/6，H05 没有；H05 的出运超出客户的窗口，案升为高",
		told(v01["DEPARTED"]) == "ACHIEVED 6/6 DIRECT" && !strings.HasPrefix(told(v05["DEPARTED"]), "ACHIEVED") && fmt.Sprint(cases) == "[CAPACITY_CHANGE HIGH]",
		"H01 %s, H05 %s %v, %v", told(v01["DEPARTED"]), told(v05["DEPARTED"]), dig(v05["DEPARTED"], "estimated"), cases)

	// H05's customer accepts the later vessel; EVER GLORY's master bill, box B gated in, loaded and sailed
	link := number(w.get(ops, "/v1/shipments/SH-H05/execution"), "current_link")
	w.post(ops, "/v1/shipments/SH-H05/date-answers", "GET /v1/shipments/SH-H05", M{"link_no": link, "answer": "ACCEPTED",
		"evidence_ref": "mail/h05-accepts-ever-glory.eml", "occurred_at": w.hours(28)})
	cases = w.refreshCases("/v1/consolidations/C-1", 28)
	all := items(w.get(ops, "/v1/exception-cases?consolidation_id=C-1&all=true"), "items")
	events := items(all[0], "events")
	w.check("4. 客户接受新船期后，箱已改到新航次、没有要等的客户答复：案自动解决，写明原因", len(cases) == 0 && len(all) == 1 && dig(all[0], "status") == "RESOLVED" &&
		dig(events[len(events)-1], "reason") == "the container was moved to movement OM-2 and no customer's answer is awaited", "%v, %v", cases, all)
	w.masterBill("OM-2", "linu2612000777", 29)
	w.loadOnBoard("CV-2", 31)
	fact("OM-2", "DEPARTED", "EVER GLORY", "0130W", 32, M{"container_number": "TEMU1234565"})
	cases = w.refreshCases("/v1/consolidations/C-1", 32)
	_, c = w.milestones(ops, "/v1/consolidations/C-1/milestones")
	_, v05 = w.milestones(ops, "/v1/shipments/SH-H05/milestones")
	w.check("5. EVER GLORY 报箱 B 开航：H05 开航 6/6，集拼开航 30/30；没有新案", told(v05["DEPARTED"]) == "ACHIEVED 6/6 DIRECT" && told(c["DEPARTED"]) == "ACHIEVED 30/30" &&
		len(cases) == 0, "H05 %s, C-1 %s, %v", told(v05["DEPARTED"]), told(c["DEPARTED"]), cases)

	// both vessels discharge by their master bills; the agent devans and reports each house released, notified, collected
	fact("OM-1", "DISCHARGED", "EVER GIVEN", "0123W", 40, M{"bill_number": "LINU2611000457"})
	fact("OM-2", "DISCHARGED", "EVER GLORY", "0130W", 42, M{"bill_number": "LINU2612000777"})
	w.record("E-DEV", "CONSOLIDATION", "C-1", "DEVANNED", 43)
	for _, h := range []string{"H01", "H02", "H03", "H04", "H05"} {
		w.record("E-REL-"+h, "SHIPMENT", "SH-"+h, "DESTINATION_RELEASED", 44)
		w.record("E-NFD-"+h, "SHIPMENT", "SH-"+h, "ARRIVAL_NOTIFIED", 44)
		w.record("E-COL-"+h, "SHIPMENT", "SH-"+h, "COLLECTED", 45)
	}
	w.record("E-OFD-H05", "SHIPMENT", "SH-H05", "OUT_FOR_DELIVERY", 45)
	w.record("E-DLV-H05", "SHIPMENT", "SH-H05", "DELIVERED", 46)
	cases = w.refreshCases("/v1/consolidations/C-1", 46)
	_, v05 = w.milestones(ops, "/v1/shipments/SH-H05/milestones")
	_, v04 := w.milestones(ops, "/v1/shipments/SH-H04/milestones")
	w.checkMilestones("6. 目的港：H05 港到门，提货后派送、签收已达成", v05, map[string]string{"COLLECTED": "ACHIEVED DIRECT", "OUT_FOR_DELIVERY": "ACHIEVED DIRECT",
		"DELIVERED": "ACHIEVED DIRECT"})
	w.check("   H04 港到港，派送、签收不适用", told(v04["DELIVERED"]) == "NOT_APPLICABLE" && told(v04["OUT_FOR_DELIVERY"]) == "NOT_APPLICABLE", "%s, %s",
		told(v04["DELIVERED"]), told(v04["OUT_FOR_DELIVERY"]))
	views := map[string][]string{}
	for _, s := range []string{"consolidations/C-1", "shipments/SH-H01", "shipments/SH-H02", "shipments/SH-H03", "shipments/SH-H04", "shipments/SH-H05"} {
		if _, v := w.milestones(ops, "/v1/"+s+"/milestones"); len(unfinished(v)) > 0 {
			views[s] = unfinished(v)
		}
	}
	w.check("7. 两条船都卸船，拆箱、放行、到货通知、提货都有了，H05 签收了：集拼和五票货的时间线上每一步都已达成或不适用；没有未结的异常案",
		len(views) == 0 && len(cases) == 0, "%v, %v", views, cases)
}

// transitLine: C-A1 booked through Seoul, MU5041 to Incheon and MU5087 on to New York the same day (the twenty-seventh
// decision, 2: until the carrier's reports carry the place, a departure counts on the first leg, an arrival on the
// last). Both houses fly whole; their arrival at Incheon is not the arrival; they are delivered at New York.
func (w *Walk) transitLine() {
	ops := w.as("otto", "ops")
	w.say("阶段 6（V2.147）：空运经仁川中转，走到签收")
	w.transit = []string{"MU5041", "ICN", "MU5087"}
	w.movement = map[string]string{"HA1": "DOOR_TO_DOOR", "HA2": "DOOR_TO_DOOR"}
	w.airWorld(true, airHouses[:2]...)
	for _, h := range []string{"HA1", "HA2"} {
		w.record("E-PICK-"+h, "SHIPMENT", h, "PICKED_UP", 10)
	}
	first, onward := w.flight("MU5041", w.departs()), w.flight("MU5087", w.departs().Add(5*time.Hour))
	w.tender("C-A1", "X-1", []string{"L-HA1", "L-HA2"}, 18)
	w.carrier("X-1", "ACCEPTED", "", 10, first, 19)
	w.carrier("X-1", "MANIFESTED", "", 10, first, 19)
	w.carrier("X-1", "DEPARTED", "", 10, first, 20)
	w.fulTakes("HA1", 21)
	_, c := w.milestones(ops, "/v1/consolidations/C-A1/milestones")
	_, ha1 := w.milestones(ops, "/v1/shipments/HA1/milestones")
	w.check("1. 第一程 MU5041 起飞：集拼和 HA1 起飞已达成（10/10、6/6）；到达还是预计，预计时间是第二程的到达",
		told(c["DEPARTED"]) == "ACHIEVED 10/10" && told(ha1["DEPARTED"]) == "ACHIEVED 6/6 DIRECT" && told(c["ARRIVED"]) == "ESTIMATED" &&
			happenedAt(c["ARRIVED"], "estimated", w.departs().Add(18*time.Hour)), "C-A1 %s %s %v, HA1 %s", told(c["DEPARTED"]), told(c["ARRIVED"]),
		dig(c["ARRIVED"], "estimated"), told(ha1["DEPARTED"]))

	w.carrier("X-1", "ARRIVED", "", 10, first, 22)
	_, c = w.milestones(ops, "/v1/consolidations/C-A1/milestones")
	_, ha1 = w.milestones(ops, "/v1/shipments/HA1/milestones")
	w.check("2. 到了仁川（第一程到达）不算到达：集拼和 HA1 到达都还没有", !strings.HasPrefix(told(c["ARRIVED"]), "ACHIEVED") &&
		!strings.HasPrefix(told(ha1["ARRIVED"]), "ACHIEVED"), "C-A1 %s, HA1 %s", told(c["ARRIVED"]), told(ha1["ARRIVED"]))

	w.carrier("X-1", "DEPARTED", "", 10, onward, 25)
	w.carrier("X-1", "ARRIVED", "", 10, onward, 38)
	w.fulTakes("HA1", 38)
	_, c = w.milestones(ops, "/v1/consolidations/C-A1/milestones")
	_, ha1 = w.milestones(ops, "/v1/shipments/HA1/milestones")
	w.check("3. 第二程 MU5087 到纽约：到达 10/10、HA1 6/6，实际时间是第二程的到达；起飞仍是第一程的时间", told(c["ARRIVED"]) == "ACHIEVED 10/10" &&
		told(ha1["ARRIVED"]) == "ACHIEVED 6/6 DIRECT" && happenedAt(c["ARRIVED"], "actual", w.At.Add(38*time.Hour)) &&
		happenedAt(c["DEPARTED"], "actual", w.At.Add(20*time.Hour)), "C-A1 %s %v %v, HA1 %s", told(c["ARRIVED"]), dig(c["ARRIVED"], "actual"),
		dig(c["DEPARTED"], "actual"), told(ha1["ARRIVED"]))

	w.record("E-RCF", "CONSOLIDATION", "C-A1", "RECEIVED_FROM_FLIGHT", 39)
	for _, h := range []string{"HA1", "HA2"} {
		w.record("E-REL-"+h, "SHIPMENT", h, "DESTINATION_RELEASED", 40)
		w.record("E-NFD-"+h, "SHIPMENT", h, "ARRIVAL_NOTIFIED", 40)
		w.record("E-COL-"+h, "SHIPMENT", h, "COLLECTED", 41)
		w.record("E-OFD-"+h, "SHIPMENT", h, "OUT_FOR_DELIVERY", 41)
		w.record("E-DLV-"+h, "SHIPMENT", h, "DELIVERED", 42)
	}
	cases := w.refreshCases("/v1/consolidations/C-A1", 42)
	views := map[string][]string{}
	for _, s := range []string{"consolidations/C-A1", "shipments/HA1", "shipments/HA2"} {
		if _, v := w.milestones(ops, "/v1/"+s+"/milestones"); len(unfinished(v)) > 0 {
			views[s] = unfinished(v)
		}
	}
	w.check("4. 两票货都签收：集拼和两票货的时间线上每一步都已达成或不适用；整条线没有开过异常案",
		len(views) == 0 && len(cases) == 0 && len(items(w.get(ops, "/v1/exception-cases?consolidation_id=C-A1&all=true"), "items")) == 0, "%v, %v", views, cases)
}
