package bootstrap

import (
	"context"
	"fmt"
	"slices"
	"strings"

	airapi "go.idp.xyz/idp-cargo/internal/contexts/air/api"
	comapi "go.idp.xyz/idp-cargo/internal/contexts/com/api"
	cusapi "go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	seaapi "go.idp.xyz/idp-cargo/internal/contexts/sea/api"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
)

// ToDoMissingCustomsCase is the to-do of a shipment still to depart whose order needs an export declaration (BROKER or
// EXPORTER, the owner's thirty-third decision 1) and that has no customs case (V2.148).
const ToDoMissingCustomsCase = "MISSING_CUSTOMS_CASE"

// ToDoCustomsOrdersDisagree is the to-do of a shipment still to depart without a customs case whose orders disagree on
// who files (one needs no declaration and another does, one has a broker file and another the exporter, or they name
// two brokers): the case cannot be opened until the orders agree (V2.148).
const ToDoCustomsOrdersDisagree = "CUSTOMS_ORDERS_DISAGREE"

// departuresLimit is how many shipments still to depart the tenant's list reads: FUL answers at most 100 at once.
const departuresLimit = 100

// WorkbenchCUS, WorkbenchCOMOrders and WorkbenchFULDepartures are the reads of the customs to-dos.
type WorkbenchCUS interface {
	ListCustomsCasesOfShipments(context.Context, cusapi.ListCustomsCasesOfShipments) ([]cusapi.CaseOfShipment, error)
}

type WorkbenchCOMOrders interface {
	GetCustomerOrder(context.Context, comapi.GetCustomerOrder) (comapi.CustomerOrder, error)
}

type WorkbenchFULDepartures interface {
	ListShipmentsToDepart(context.Context, fulapi.ListShipmentsToDepart) ([]fulapi.ShipmentToDepart, error)
}

// WithCustoms has the to-do lists show the shipments that wait for a customs case (V2.148).
func (w *Workbench) WithCustoms(cus WorkbenchCUS, com WorkbenchCOMOrders, ful WorkbenchFULDepartures) *Workbench {
	w.cus, w.comOrders, w.departures = cus, com, ful
	return w
}

// customsToDos adds a to-do for each shipment still to depart, of the scope (the consolidation's houses, the shipment,
// or the tenant's first hundred when scope is nil), whose orders need an export declaration and that has no customs
// case. A failed read is named in Unavailable.
func (w *Workbench) customsToDos(r *reading, q ListToDos, scope []string, add func(ToDo)) {
	if w.cus == nil || w.comOrders == nil || w.departures == nil || (scope != nil && len(scope) == 0) {
		return
	}
	ctx := r.ctx
	rows, err := w.departures.ListShipmentsToDepart(ctx, fulapi.ListShipmentsToDepart{TenantID: q.TenantID, ShipmentIDs: scope, Limit: departuresLimit})
	if err != nil {
		r.failed("FUL", err)
		return
	}
	if scope == nil {
		r.limit("FUL shipments to depart", len(rows), departuresLimit)
	}
	arrangement := map[string]comapi.ExportCustoms{}
	needing := map[string]string{}  // shipment: the arrangement its orders record
	disagree := map[string]string{} // shipment: what its orders record, order by order
	for _, row := range rows {
		recorded, brokers := map[string]bool{}, map[string]bool{}
		var each []string
		for _, id := range row.OrderIDs {
			c, read := arrangement[id]
			if !read {
				o, err := w.comOrders.GetCustomerOrder(ctx, comapi.GetCustomerOrder{TenantID: q.TenantID, OrderID: id})
				if err != nil {
					r.failed("COM", err)
					return
				}
				if o.ExportCustoms != nil {
					c = *o.ExportCustoms
				}
				arrangement[id] = c
			}
			if a := c.Arrangement; a != "" {
				recorded[a] = true
				each = append(each, strings.TrimSpace(id+" "+a+" "+c.BrokerPartyID))
			}
			if c.BrokerPartyID != "" {
				brokers[c.BrokerPartyID] = true
			}
			if c.Arrangement == comapi.CustomsByBroker || c.Arrangement == comapi.CustomsByExporter {
				needing[row.ShipmentID] = c.Arrangement
			}
		}
		// orders that need no declaration beside one that does, a broker's and the exporter's, or two brokers
		if _, needs := needing[row.ShipmentID]; needs && (len(recorded) > 1 || len(brokers) > 1) {
			disagree[row.ShipmentID] = strings.Join(each, ", ")
		}
	}
	if len(needing) == 0 {
		return
	}
	ids := make([]string, 0, len(needing))
	for id := range needing {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	cases, err := w.cus.ListCustomsCasesOfShipments(ctx, cusapi.ListCustomsCasesOfShipments{TenantID: q.TenantID, ShipmentIDs: ids})
	if err != nil {
		r.failed("CUS", err)
		return
	}
	for _, c := range cases {
		delete(needing, c.ShipmentID)
	}
	for _, id := range ids {
		a, ok := needing[id]
		switch {
		case !ok:
		case disagree[id] != "":
			add(ToDo{Module: "CUS", Kind: ToDoCustomsOrdersDisagree, Role: RoleOps, ShipmentID: id, Subject: id, Where: "POST /v1/orders/{order_id}/export-customs",
				Why: fmt.Sprintf("the shipment's orders disagree on who files the export declaration (%s); its customs case opens once they agree", disagree[id])})
		default:
			add(ToDo{Module: "CUS", Kind: ToDoMissingCustomsCase, Role: RoleDocs, ShipmentID: id, Subject: id, Where: "POST /v1/customs-cases",
				Why: fmt.Sprintf("the order needs an export declaration (%s files it) and the shipment has no customs case", a)})
		}
	}
}

// ToDoReceiptToCheck is the to-do of a customs case or a house manifest with a receipt that waits for another person than
// who recorded it: until then a release or a hold does not count (V2.192, 验收标准_阶段11_界面.md 二十三 16).
const ToDoReceiptToCheck = "CUSTOMS_RECEIPT_TO_CHECK"

// WorkbenchReceipts is CUS's lists of the cases and the house manifests with a receipt to check (V2.192), when the CUS the
// workbench reads has them.
type WorkbenchReceipts interface {
	ListCustomsCaseSummaries(context.Context, cusapi.ListCustomsCaseSummaries) (cusapi.CustomsCaseList, error)
	ListHouseManifestSummaries(context.Context, cusapi.ListHouseManifestSummaries) (cusapi.HouseManifestList, error)
}

// receiptToDos adds a to-do for each customs case and each house manifest with receipts to check, of the scope (the
// consolidation's houses, the shipment, or the tenant's when scope is nil). A failed read is named in Unavailable.
func (w *Workbench) receiptToDos(r *reading, q ListToDos, scope []string, add func(ToDo)) {
	cus, ok := w.cus.(WorkbenchReceipts)
	if !ok || (scope != nil && len(scope) == 0) {
		return
	}
	const limit = 200
	shipments := ""
	if len(scope) <= 100 { // as many as the lists take; more are picked from the tenant's
		shipments = strings.Join(scope, ",")
	}
	outside := func(shipment string) bool { return scope != nil && !slices.Contains(scope, shipment) }
	why := func(what string, n int) string {
		return fmt.Sprintf("%s has %d receipt(s) waiting for the check of another person than who recorded them; until then they do not count", what, n)
	}
	cases, err := cus.ListCustomsCaseSummaries(r.ctx, cusapi.ListCustomsCaseSummaries{TenantID: q.TenantID, ShipmentIDs: shipments, AwaitingCheck: true, Limit: limit})
	if err != nil {
		r.failed("CUS", err)
		return
	}
	r.limit("CUS customs cases with a receipt to check", len(cases.Items), limit)
	for _, c := range cases.Items {
		if !outside(c.ShipmentID) {
			add(ToDo{Module: "CUS", Kind: ToDoReceiptToCheck, Role: RoleDocs, ShipmentID: c.ShipmentID, Subject: c.CaseID,
				Where: "GET /v1/customs-cases/" + c.CaseID + "/receipts", Why: why("customs case "+c.CaseID, c.ReceiptsToCheck)})
		}
	}
	manifests, err := cus.ListHouseManifestSummaries(r.ctx, cusapi.ListHouseManifestSummaries{TenantID: q.TenantID, ShipmentIDs: shipments, AwaitingCheck: true, Limit: limit,
		NoTimeLimits: true})
	if err != nil {
		r.failed("CUS", err)
		return
	}
	r.limit("CUS house manifests with a receipt to check", len(manifests.Items), limit)
	for _, m := range manifests.Items {
		if !outside(m.ShipmentID) {
			add(ToDo{Module: "CUS", Kind: ToDoReceiptToCheck, Role: RoleDocs, ShipmentID: m.ShipmentID, Subject: m.ManifestID,
				Where: "POST /v1/house-manifests/" + m.ManifestID + "/receipts/{receipt_id}/verification", Why: why("house manifest "+m.ManifestID, m.ReceiptsToCheck)})
		}
	}
}

// ToDoManifestToUpdate is the to-do of a house manifest with a draft for the documents staff to prepare and hand over
// to the transmitter: DOC's house document was approved, issued, amended or cancelled, or the house left its master
// (V2.152, the thirty-fourth decision 4).
const ToDoManifestToUpdate = "MANIFEST_TO_UPDATE"

// WorkbenchManifests is CUS's read of the house manifests to update (V2.152), when the CUS the workbench reads has it.
type WorkbenchManifests interface {
	ListHouseManifestsToUpdate(context.Context, cusapi.ListHouseManifestsToUpdate) ([]cusapi.HouseManifest, error)
}

// manifestToDos adds a to-do for each house manifest with a draft (L1, open) of the scope (the consolidation's houses,
// the shipment, or the tenant's when scope is nil). A failed read is named in Unavailable.
func (w *Workbench) manifestToDos(r *reading, q ListToDos, scope []string, add func(ToDo)) {
	cus, ok := w.cus.(WorkbenchManifests)
	if !ok || (scope != nil && len(scope) == 0) {
		return
	}
	const limit = 200
	rows, err := cus.ListHouseManifestsToUpdate(r.ctx, cusapi.ListHouseManifestsToUpdate{TenantID: q.TenantID, Limit: limit})
	if err != nil {
		r.failed("CUS", err)
		return
	}
	r.limit("CUS house manifests to update", len(rows), limit)
	for _, m := range rows {
		if scope != nil && !slices.Contains(scope, m.ShipmentID) {
			continue
		}
		v := m.Versions[len(m.Versions)-1]
		why := fmt.Sprintf("house manifest of %s under master %s: version %d drafted (%s) to prepare and hand over to the transmitter", m.DocumentID,
			m.MasterNumber, v.Version, strings.ToLower(v.Purpose))
		add(ToDo{Module: "CUS", Kind: ToDoManifestToUpdate, Role: RoleDocs, ShipmentID: m.ShipmentID, Subject: m.ManifestID,
			Where: "GET /v1/house-manifests/" + m.ManifestID, Why: why})
	}
}

// ToDoReleaseToRevoke is the to-do of a release case whose conditions changed under an authorization in force: the
// documentation staff revoke it, the notice sent to the agent (V2.154, the owner's thirty-fifth decision 2).
const ToDoReleaseToRevoke = "RELEASE_TO_REVOKE"

// WorkbenchReleases is DOC's read of the release cases to revoke (V2.154), when the DOC the workbench reads has it.
type WorkbenchReleases interface {
	ListCargoReleasesToRevoke(context.Context, docapi.ListCargoReleasesToRevoke) ([]docapi.CargoRelease, error)
}

// releaseToDos adds a to-do for each release case to revoke, of the scope (the consolidation's houses, the shipment,
// or the tenant's when scope is nil). A failed read is named in Unavailable.
func (w *Workbench) releaseToDos(r *reading, q ListToDos, scope []string, add func(ToDo)) {
	doc, ok := w.doc.(WorkbenchReleases)
	if !ok || (scope != nil && len(scope) == 0) {
		return
	}
	const limit = 200
	rows, err := doc.ListCargoReleasesToRevoke(r.ctx, docapi.ListCargoReleasesToRevoke{TenantID: q.TenantID, Limit: limit})
	if err != nil {
		r.failed("DOC", err)
		return
	}
	r.limit("DOC release cases to revoke", len(rows), limit)
	for _, c := range rows {
		if scope != nil && !slices.Contains(scope, c.ShipmentID) {
			continue
		}
		var problems []string
		if n := len(c.Checks); n > 0 {
			for _, x := range c.Checks[n-1].Conditions {
				if x.Result != docapi.ResultPassed && x.Result != docapi.ResultNotEnabled {
					problems = append(problems, x.Condition+" "+x.Result+": "+x.Basis)
				}
			}
		}
		add(ToDo{Module: "DOC", Kind: ToDoReleaseToRevoke, Role: RoleDocs, ShipmentID: c.ShipmentID, Subject: c.CaseID,
			Where: "POST /v1/cargo-releases/" + c.CaseID + "/revoke",
			Why:   fmt.Sprintf("release case %s of %s is authorized and its conditions changed: %s", c.CaseID, c.DocumentID, strings.Join(problems, "; "))})
	}
}

// ToDoScreeningHint is the operations staff's hint of a party or an order's address held by screening (V2.156, 二十三 4):
// orders, bookings and receipts go on; the house documents, declarations, manifests and releases are blocked while the
// tenant's gate is enabled.
const ToDoScreeningHint = "SCREENING_HOLD_HINT"

// ToDoScreeningHit is the same hint of a confirmed hit, which nobody releases: nothing to wait for (the review of V2.196, L9).
const ToDoScreeningHit = "SCREENING_HIT_HINT"

// ToDoScreeningHold is the compliance staff's to-do of a screening case held or waiting for its review (V2.155,
// 二十一 5): released, reviewed or its hit confirmed by them.
const ToDoScreeningHold = "SCREENING_HOLD"

// WorkbenchScreening is CUS's read of the screening holds (V2.155), when the CUS the workbench reads has it.
type WorkbenchScreening interface {
	ListScreeningHolds(context.Context, cusapi.ListScreeningHolds) ([]cusapi.ScreeningCase, error)
}

// screeningToDos adds a to-do for each case held or waiting for its review (a confirmed hit stays on the list of holds,
// not in the to-dos: it is decided). Only the tenant-wide list has them: a hold is the party's, not a shipment's.
func (w *Workbench) screeningToDos(r *reading, q ListToDos, scope []string, add func(ToDo)) {
	cus, ok := w.cus.(WorkbenchScreening)
	if !ok || scope != nil {
		return
	}
	const limit = 200
	rows, err := cus.ListScreeningHolds(r.ctx, cusapi.ListScreeningHolds{TenantID: q.TenantID, Limit: limit})
	if err != nil {
		r.failed("CUS", err)
		return
	}
	r.limit("CUS screening holds", len(rows), limit)
	for _, c := range rows {
		what := "party " + c.SubjectID
		if c.SubjectKind == cusapi.SubjectOrderAddress {
			what = "the order's address " + c.SubjectID
		}
		kind, next := ToDoScreeningHint, "the compliance staff decide"
		if c.Status == cusapi.ScreeningConfirmed {
			kind, next = ToDoScreeningHit, "a confirmed hit is not released"
		}
		add(ToDo{Module: "CUS", Kind: kind, Role: RoleOps, Subject: c.SubjectID, Where: "GET /v1/screening-gate",
			Why: fmt.Sprintf("%s is held by screening (case %s, %s): its orders, bookings and receipts go on; its house documents, declarations, "+
				"house manifests and releases are blocked while the screening gate is enabled; %s", what, c.CaseID, c.Status, next)})
		if c.Status != cusapi.ScreeningHeld && c.Status != cusapi.ScreeningPendingReview {
			continue
		}
		state := "held by a list"
		if c.Status == cusapi.ScreeningPendingReview {
			state = "released, waiting for another compliance person's review of a HIGH match"
		}
		add(ToDo{Module: "CUS", Kind: ToDoScreeningHold, Role: RoleCompliance, Subject: c.CaseID, Where: "GET /v1/screening-cases/" + c.CaseID,
			Why: fmt.Sprintf("screening case %s (%s %s): %s", c.CaseID, strings.ToLower(c.SubjectKind), c.SubjectID, state)})
	}
}

// ToDoSubscriptionFailed is the to-do of an event a subscriber failed on (V2.158, 验收标准_阶段8 六 5; 六之二 5): the
// subscriber, the event, the attempts and the last error, to the role that can set right what it refused. The worker
// tries the event again on its schedule; the to-do goes when it succeeds.
const ToDoSubscriptionFailed = "SUBSCRIPTION_FAILED"

// WorkbenchInbox is the platform's inbox of the worker's subscriptions, as the to-dos read it.
type WorkbenchInbox interface {
	Failed(ctx context.Context, tenant string, subscribers []string, limit int) ([]InboxRow, error)
}

// WithInbox has the to-do lists show the subscriptions that failed (V2.158).
func (w *Workbench) WithInbox(i WorkbenchInbox) *Workbench {
	w.inbox = i
	return w
}

// subscriberDesks are the roles the subscribers' failures go to, with what a person reads to see them.
var subscriberDesks = []struct {
	subscriber, role string
	reads            func(r *reading) bool
}{
	{"phy.house-intent", RoleOps, func(r *reading) bool { return r.reads("FUL") && r.reads("PHY") }},
	{"transport.house-facts", RoleOps, func(r *reading) bool { return r.reads("FUL") && (r.reads("AIR") || r.reads("SEA")) }},
	{"doc.draft", RoleDocs, func(r *reading) bool { return r.reads("DOC") }},
	{"org.transfer-outcome", RoleDocs, func(r *reading) bool { return r.reads("DOC") }}, // V2.159
	{"fin.posting", RoleFinance, func(r *reading) bool { return r.reads("FIN") }},       // V2.163
	{"fin.fapiao", RoleFinance, func(r *reading) bool { return r.reads("FIN") }},        // V2.165
}

// reads reports whether the person reads a module, without noting it omitted: a failed subscription of a module the
// person does not read is not theirs.
func (r *reading) reads(module string) bool { return r.allowed(module, identity.ActionRead) }

// subscriptionToDos adds to the tenant-wide list the 50 latest events the subscribers whose contexts the person reads
// failed on.
func (w *Workbench) subscriptionToDos(r *reading, q ListToDos, add func(ToDo)) {
	if w.inbox == nil {
		return
	}
	roles := map[string]string{}
	var subscribers []string
	for _, d := range subscriberDesks {
		if d.reads(r) {
			roles[d.subscriber] = d.role
			subscribers = append(subscribers, d.subscriber)
		}
	}
	if len(subscribers) == 0 {
		return
	}
	const limit = 50
	rows, err := w.inbox.Failed(r.ctx, q.TenantID, subscribers, limit)
	if err != nil {
		r.failed("PLATFORM", err)
		return
	}
	r.limit("failed subscriptions", len(rows), limit)
	for _, x := range rows {
		t := ToDo{Module: "PLATFORM", Kind: ToDoSubscriptionFailed, Role: roles[x.Subscriber], Subject: x.SubjectID, Since: x.FirstAt,
			Why: fmt.Sprintf("subscriber %s failed %d times on %s event %s (%s): %s; the worker tries it again", x.Subscriber, x.Attempts,
				x.Source, x.EventType, x.EventID, x.LastError)}
		switch x.Source {
		case fulapi.Source:
			t.ShipmentID, t.Where = x.SubjectID, "GET /v1/shipments/"+x.SubjectID
		case airapi.Source:
			t.Where = "GET /v1/air-movements/" + x.SubjectID
		case seaapi.Source:
			t.Where = "GET /v1/ocean-movements/" + x.SubjectID
		case docapi.Source: // a dispatch (V2.159)
			t.Where = "GET /v1/dispatches/" + x.SubjectID
		}
		if x.Subscriber == "fin.fapiao" { // V2.165, 十三之二 2: the debit note
			t.Where = "GET /v1/fin/debtor-invoices/" + x.SubjectID
		}
		if x.Subscriber == "fin.posting" && strings.Contains(x.LastError, "FIN_POSTING_KEY_MISSING") { // V2.163, 十一 2
			t.Kind, t.Where = ToDoPostingKeyMissing, "POST /v1/fin/legal-entities/{legal_entity_id}/posting-keys"
			t.Why = fmt.Sprintf("FIN's posting instruction of %s event %s waits for a posting key: %s; set it and the worker writes the instruction",
				x.EventType, x.EventID, x.LastError)
		}
		add(t)
	}
}
