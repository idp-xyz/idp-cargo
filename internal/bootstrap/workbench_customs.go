package bootstrap

import (
	"context"
	"fmt"
	"slices"
	"strings"

	comapi "go.idp.xyz/idp-cargo/internal/contexts/com/api"
	cusapi "go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
)

// ToDoMissingCustomsCase is the to-do of a shipment still to depart whose order needs an export declaration (BROKER or
// EXPORTER, the owner's thirty-third decision 1) and that has no customs case (V2.148).
const ToDoMissingCustomsCase = "MISSING_CUSTOMS_CASE"

// ToDoCustomsOrdersDisagree is the to-do of a shipment still to depart without a customs case whose orders disagree on
// who files (one needs no declaration and another does, or one has a broker file and another the exporter): the case
// cannot be opened until the orders agree (V2.148).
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
	arrangement := map[string]string{}
	needing := map[string]string{}  // shipment: the arrangement its orders record
	disagree := map[string]string{} // shipment: what its orders record, order by order
	for _, row := range rows {
		recorded := map[string]bool{}
		var each []string
		for _, id := range row.OrderIDs {
			a, read := arrangement[id]
			if !read {
				o, err := w.comOrders.GetCustomerOrder(ctx, comapi.GetCustomerOrder{TenantID: q.TenantID, OrderID: id})
				if err != nil {
					r.failed("COM", err)
					return
				}
				if o.ExportCustoms != nil {
					a = o.ExportCustoms.Arrangement
				}
				arrangement[id] = a
			}
			if a != "" {
				recorded[a] = true
				each = append(each, id+" "+a)
			}
			if a == comapi.CustomsByBroker || a == comapi.CustomsByExporter {
				needing[row.ShipmentID] = a
			}
		}
		if _, needs := needing[row.ShipmentID]; needs && len(recorded) > 1 {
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
