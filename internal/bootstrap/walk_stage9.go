package bootstrap

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Stage9 are the walks of stage 9 (V2.171; 验收标准_阶段9_试点前.md 六 4): a carrier's track-and-trace events through
// the inbound connection to SEA and to the consolidation's timeline, with what waits on the to-do list; and who may read
// what, with or without a token. The tokens are whatever the walk's Mint makes: development tokens on the trial, the
// identity platform's in the walk's test (with the rate limits on, checked there).
var Stage9 = []Stage4Walk{
	{"carrier-inbound", (*Walk).carrierInbound},
	{"airline-status", (*Walk).airlineStatus},
	{"access", (*Walk).access},
}

// RunAs runs the walk as the Walk given, its tokens from its own Mint (V2.171).
func (s Stage4Walk) RunAs(w *Walk) error {
	s.run(w)
	if err := w.Done(); err != nil {
		return fmt.Errorf("%s: %w", s.Name, err)
	}
	return nil
}

// inbound sends a message to the receiving end, signed with the connection's key (no bearer token), and answers its
// status and body.
func (w *Walk) inbound(connection string, key []byte, id string, body []byte, signature string) (int, map[string]any) {
	if w.err != nil {
		return 0, nil
	}
	ts := strconv.FormatInt(time.Now().Unix(), 10)
	if signature == "" {
		signature = Signature(key, ts, id, body)
	}
	req, err := http.NewRequest(http.MethodPost, w.Base+"/v1/inbound/"+connection+"/messages", bytes.NewReader(body))
	if err != nil {
		w.fail(err)
		return 0, nil
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Cargo-Message-Id", id)
	req.Header.Set("X-Cargo-Timestamp", ts)
	req.Header.Set("X-Cargo-Signature", signature)
	client := w.Client
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(req)
	if err != nil {
		w.fail(err)
		return 0, nil
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	return res.StatusCode, out
}

// outcomesOf reads an inbound answer's events as "OUTCOME,OUTCOME,...".
func outcomesOf(rc map[string]any) string {
	var s []string
	for _, e := range items(rc, "events") {
		s = append(s, fmt.Sprint(dig(e, "outcome")))
	}
	return fmt.Sprintf("%v:%s", dig(rc, "status"), strings.Join(s, ","))
}

func (w *Walk) carrierInbound() {
	w.twoBoxes(nil)
	admin, ops := w.as("ada", "admin"), w.as("otto", "ops")

	w.say("管理员给船公司开入站连接（DCSA 跟踪事件）；操作员不能开")
	open := M{"name": "Evergreen track and trace", "format": "DCSA_TNT", "carrier_party_id": "line-1", "occurred_at": w.hours(19)}
	w.refused("an operator opens a connection", ops, "/v1/inbound-connections", "", open, http.StatusForbidden)
	c := w.post(admin, "/v1/inbound-connections", "", open)
	id, _ := c["connection_id"].(string)
	key, _ := base64.StdEncoding.DecodeString(fmt.Sprint(c["key"]))
	w.check("九 五 5：开连接只有按名字授权的管理员能做，密钥只在开连接时给一次", id != "" && len(key) == 32, "%v", id)
	if list := w.get(ops, "/v1/inbound-connections"); len(items(list, "items")) != 1 || dig(items(list, "items")[0], "key") != nil {
		w.check("九 五 5：连接的列表不含密钥", false, "%v", list)
	}

	w.say("船公司发来跟踪事件：CV-1 进场、装船，船开航（提单 LINU2611000457），还有一个不是我们的箱子")
	call := M{"UNLocationCode": "CNSHG", "carrierExportVoyageNumber": "0123W", "vessel": M{"vesselName": "EVER GIVEN"}}
	at := func(h int) string { return w.At.Add(time.Duration(h) * time.Hour).Format(time.RFC3339) }
	events := []M{
		// the line's own code of the port of Shanghai (十二 八 7, V2.200)
		{"eventType": "EQUIPMENT", "eventClassifierCode": "ACT", "eventDateTime": at(20), "equipmentEventTypeCode": "GTIN", "equipmentReference": "CSQU3054383",
			"emptyIndicatorCode": "LADEN", "eventLocation": M{"UNLocationCode": "CNSHA"}},
		{"eventType": "EQUIPMENT", "eventClassifierCode": "ACT", "eventDateTime": at(21), "equipmentEventTypeCode": "LOAD", "equipmentReference": "CSQU3054383", "transportCall": call},
		{"eventType": "TRANSPORT", "eventClassifierCode": "ACT", "eventDateTime": at(22), "transportEventTypeCode": "DEPA", "transportCall": call,
			"documentReferences": []M{{"documentReferenceType": "TRD", "documentReferenceValue": "LINU2611000457"}}},
		{"eventType": "EQUIPMENT", "eventClassifierCode": "ACT", "eventDateTime": at(20), "equipmentEventTypeCode": "GTIN", "equipmentReference": "MSKU9070323",
			"emptyIndicatorCode": "LADEN", "eventLocation": M{"UNLocationCode": "CNSHG"}},
	}
	body, _ := json.Marshal(events)
	message := w.Keys + "EG-1"
	status, rc := w.inbound(id, key, message, body, "")
	w.check("九 五 3：进场、装船、开航按现有命令记进海运，不认识的箱子进待办", status == http.StatusOK && outcomesOf(rc) == "TO_DO:APPLIED,APPLIED,APPLIED,TO_DO",
		"%d %s", status, outcomesOf(rc))
	visit := w.get(ops, "/v1/container-visits/CV-1")
	gateIn := false
	for _, e := range items(visit, "events") {
		gateIn = gateIn || dig(e, "kind") == "GATE_IN_TERMINAL" && dig(e, "source") == "inbound:"+id
	}
	w.check("九 五 3：CV-1 的进场记在集装箱上，来源是这个连接", gateIn, "%v", items(visit, "events"))
	kinds := map[string]bool{}
	for _, f := range items(w.get(ops, "/v1/ocean-movements/OM-1/carrier-facts"), "carrier_facts") {
		if dig(f, "source") == "inbound:"+id {
			kinds[fmt.Sprint(dig(f, "kind"))] = true
		}
	}
	w.check("九 五 3：装船、开航记成承运人事实", kinds["LOADED_ON_BOARD"] && kinds["DEPARTED"], "%v", kinds)

	status, again := w.inbound(id, key, message, body, "")
	w.check("九 五 1：同一消息再来只收一次", status == http.StatusOK && dig(again, "duplicate") == true, "%d %v", status, again)
	status, _ = w.inbound(id, key, w.Keys+"EG-2", body, "sha256="+strings.Repeat("0", 64))
	w.check("九 五 1：签名不对的拒收（401）", status == http.StatusUnauthorized, "%d", status)

	w.say("时间线：拼箱 C-1 的进场、装船、开航来自承运人的报文")
	var milestones map[string]any
	w.settled(func() bool {
		_, milestones = w.milestones(ops, "/v1/consolidations/C-1/milestones")
		return strings.HasPrefix(told(milestones["DEPARTED"]), "ACHIEVED") && strings.HasPrefix(told(milestones["GATED_IN"]), "PARTIALLY_ACHIEVED")
	})
	w.check("九 六 4：入站消息到了时间线（进场一箱、装船一箱、开航）", strings.HasPrefix(told(milestones["DEPARTED"]), "ACHIEVED") &&
		strings.HasPrefix(told(milestones["GATED_IN"]), "PARTIALLY_ACHIEVED") && strings.HasPrefix(told(milestones["LOADED_ON_BOARD"]), "PARTIALLY_ACHIEVED"),
		"DEPARTED %s, GATED_IN %s, LOADED_ON_BOARD %s", told(milestones["DEPARTED"]), told(milestones["GATED_IN"]), told(milestones["LOADED_ON_BOARD"]))

	w.say("操作员的待办里有这条消息；不是我们的箱子，写明理由关掉")
	todo := false
	for _, t := range items(w.get(ops, "/v1/to-dos?module=PLATFORM"), "items") {
		todo = todo || dig(t, "kind") == ToDoInbound && strings.Contains(fmt.Sprint(dig(t, "why")), "MSKU9070323")
	}
	w.check("九 五 4：对不上的进入站待办，写明原因", todo, "")
	path := "/v1/inbound-messages/" + id + "/" + message
	gone := w.post(ops, path+"/dismiss", "", M{"reason": "MSKU9070323 is another forwarder's container", "occurred_at": w.hours(23)})
	still := false
	for _, t := range items(w.get(ops, "/v1/to-dos?module=PLATFORM"), "items") {
		still = still || dig(t, "kind") == ToDoInbound
	}
	w.check("九 五 4：关掉以后待办没有了", dig(gone, "status") == "DISMISSED" && !still, "%v", dig(gone, "status"))
}

// airlineStatus: the airline's statuses of C-A1's master through its connection: DEP to PHY's evidence of the closed
// tender, RCF to EVT's timeline of the consolidation (五之三 7, 五之四 N5); another airline's connection reaches neither.
func (w *Walk) airlineStatus() {
	w.airWorld(false, airHouses[1])
	admin, ops := w.as("ada", "admin"), w.as("otto", "ops")
	w.tender("C-A1", "X-1", []string{"L-HA2"}, 18)

	w.say("管理员给东航开空运状态的入站连接；另开一个别家航司的")
	open := func(name, carrier string) (string, []byte) {
		c := w.post(admin, "/v1/inbound-connections", "", M{"name": name, "format": "AIR_STATUS", "carrier_party_id": carrier, "occurred_at": w.hours(17)})
		key, _ := base64.StdEncoding.DecodeString(fmt.Sprint(c["key"]))
		id, _ := c["connection_id"].(string)
		return id, key
	}
	mu, muKey := open("China Eastern status", "airline-mu")
	other, otherKey := open("another airline", "airline-cx")
	flight := w.flight("MU587", w.departs())
	at := func(h int) string { return w.At.Add(time.Duration(h) * time.Hour).Format(time.RFC3339) }
	body, _ := json.Marshal([]M{
		{"awb": "781-12345675", "status": "DEP", "at": at(20), "airport": "PVG", "flight": flight, "pieces": 4, "weight_kg": 206},
		{"awb": "781-12345675", "status": "RCF", "at": at(30), "airport": "JFK", "flight": flight, "pieces": 4},
		{"awb": "781-12345675", "status": "NFD", "at": at(31), "airport": "JFK", "flight": flight, "pieces": 4},
	})
	status, rc := w.inbound(other, otherKey, w.Keys+"CX-1", body, "")
	w.check("九 五之三 1：别家航司的连接碰不到东航的主单", status == http.StatusOK && outcomesOf(rc) == "TO_DO:TO_DO,TO_DO,RECORDED", "%d %s", status, outcomesOf(rc))
	status, rc = w.inbound(mu, muKey, w.Keys+"MU-1", body, "")
	w.check("九 五 3：离港记进实物的承运人证据，到达卸机记进跟踪，到货通知只记下", status == http.StatusOK && outcomesOf(rc) == "DONE:APPLIED,APPLIED,RECORDED",
		"%d %s", status, outcomesOf(rc))
	departed := false
	for _, e := range items(w.get(ops, "/v1/load-executions/X-1"), "carrier_evidence") {
		departed = departed || dig(e, "fact") == "DEPARTED" && dig(e, "evidence", "source") == "inbound:"+mu
	}
	w.check("九 五 3：X-1 的离港证据来自这个连接", departed, "")
	var milestones map[string]any
	w.settled(func() bool {
		_, milestones = w.milestones(ops, "/v1/consolidations/C-A1/milestones")
		return strings.HasPrefix(told(milestones["RECEIVED_FROM_FLIGHT"]), "ACHIEVED")
	})
	w.check("九 六 4：航司的到达卸机到了时间线", strings.HasPrefix(told(milestones["RECEIVED_FROM_FLIGHT"]), "ACHIEVED"), "%s", told(milestones["RECEIVED_FROM_FLIGHT"]))
}

func (w *Walk) access() {
	ops, wh := w.as("otto", "ops"), w.as("walt", "warehouse")
	w.say("没有令牌、令牌不对的一律 401；有令牌也只读得到自己的权限")
	w.check("九 二 5：没有令牌的请求 401", w.status("", "/v1/to-dos") == http.StatusUnauthorized, "")
	w.check("九 二 1：认不出的令牌 401", w.status("x.y.z", "/v1/to-dos") == http.StatusUnauthorized, "")
	w.check("九 二 2：有令牌的能读自己的待办", w.status(ops, "/v1/to-dos") == http.StatusOK, "")
	w.check("九 三 2：仓库读不到交易方的联系人（要按名字授权）", w.status(wh, "/v1/parties/shipper-co/contacts?purpose=DOCUMENTS") == http.StatusForbidden, "")
	w.check("九 二 3：仓库读不到费用", w.status(wh, "/v1/fin/jobs/JOB-H01") == http.StatusForbidden, "")
	w.refused("九 五 6：仓库看得到入站消息，不能重放（要 evt:ResolveInboundMessages）", wh, "/v1/inbound-messages/IC-"+strings.Repeat("0", 32)+"/M-1/replay", "",
		M{"occurred_at": w.hours(1)}, http.StatusForbidden)
}
