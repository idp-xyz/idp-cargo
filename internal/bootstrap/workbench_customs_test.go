package bootstrap

import (
	"context"
	"slices"
	"strings"
	"testing"

	comapi "go.idp.xyz/idp-cargo/internal/contexts/com/api"
	cusapi "go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
)

type customsStandIn struct {
	departing []fulapi.ShipmentToDepart
	orders    map[string]string // order: its arrangement
	cases     []string          // shipments with a case
}

func (s customsStandIn) ListShipmentsToDepart(_ context.Context, q fulapi.ListShipmentsToDepart) ([]fulapi.ShipmentToDepart, error) {
	var out []fulapi.ShipmentToDepart
	for _, d := range s.departing {
		if len(q.ShipmentIDs) == 0 || slices.Contains(q.ShipmentIDs, d.ShipmentID) {
			out = append(out, d)
		}
	}
	return out, nil
}

func (s customsStandIn) GetCustomerOrder(_ context.Context, q comapi.GetCustomerOrder) (comapi.CustomerOrder, error) {
	o := comapi.CustomerOrder{OrderID: q.OrderID}
	if a := s.orders[q.OrderID]; a != "" { // "BROKER" or "BROKER:<the broker>"
		arrangement, broker, _ := strings.Cut(a, ":")
		o.ExportCustoms = &comapi.ExportCustoms{Arrangement: arrangement, BrokerPartyID: broker}
	}
	return o, nil
}

func (s customsStandIn) ListCustomsCasesOfShipments(_ context.Context, q cusapi.ListCustomsCasesOfShipments) ([]cusapi.CaseOfShipment, error) {
	var out []cusapi.CaseOfShipment
	for _, id := range q.ShipmentIDs {
		if slices.Contains(s.cases, id) {
			out = append(out, cusapi.CaseOfShipment{ShipmentID: id, CaseID: "CC-" + id})
		}
	}
	return out, nil
}

// V2.148 (and review finding 9): a shipment still to depart whose order needs an export declaration and that has no
// case waits for its case (documentation); one whose orders disagree waits for its orders (the operator); one with a
// case, one whose orders need none and one whose order has not decided wait for nothing.
func TestCustomsToDos(t *testing.T) {
	s := customsStandIn{
		departing: []fulapi.ShipmentToDepart{
			{ShipmentID: "SH-1", OrderIDs: []string{"O-1"}},         // BROKER, no case
			{ShipmentID: "SH-2", OrderIDs: []string{"O-2"}},         // EXPORTER, a case
			{ShipmentID: "SH-3", OrderIDs: []string{"O-3", "O-4"}},  // BROKER and NONE
			{ShipmentID: "SH-4", OrderIDs: []string{"O-5"}},         // undecided
			{ShipmentID: "SH-5", OrderIDs: []string{"O-6"}},         // NONE
			{ShipmentID: "SH-6", OrderIDs: []string{"O-1", "O-7"}},  // BROKER and EXPORTER
			{ShipmentID: "SH-7", OrderIDs: []string{"O-8", "O-5"}},  // EXPORTER and undecided: the filer is named when opening
			{ShipmentID: "SH-8", OrderIDs: []string{"O-9", "O-10"}}, // two brokers
			{ShipmentID: "SH-9", OrderIDs: []string{"O-9", "O-1"}},  // a broker named on one order only
		},
		orders: map[string]string{"O-1": "BROKER", "O-2": "EXPORTER", "O-3": "BROKER", "O-4": "NONE", "O-6": "NONE", "O-7": "EXPORTER", "O-8": "EXPORTER",
			"O-9": "BROKER:broker-1", "O-10": "BROKER:broker-2"},
		cases: []string{"SH-2"},
	}
	w := (&Workbench{}).WithCustoms(s, s, s)
	var got []string
	w.customsToDos(w.reading(context.Background(), "T", "docs-1"), ListToDos{TenantID: "T"}, nil, func(t ToDo) {
		got = append(got, t.ShipmentID+" "+t.Kind+" "+t.Role)
	})
	want := []string{"SH-1 MISSING_CUSTOMS_CASE docs", "SH-3 CUSTOMS_ORDERS_DISAGREE ops", "SH-6 CUSTOMS_ORDERS_DISAGREE ops", "SH-7 MISSING_CUSTOMS_CASE docs",
		"SH-8 CUSTOMS_ORDERS_DISAGREE ops", "SH-9 MISSING_CUSTOMS_CASE docs"}
	if !slices.Equal(got, want) {
		t.Fatalf("to-dos = %v, want %v", got, want)
	}
	got = nil
	w.customsToDos(w.reading(context.Background(), "T", "docs-1"), ListToDos{TenantID: "T", ShipmentID: "SH-3"}, []string{"SH-3"}, func(t ToDo) {
		got = append(got, t.ShipmentID+" "+t.Kind)
	})
	if !slices.Equal(got, []string{"SH-3 CUSTOMS_ORDERS_DISAGREE"}) {
		t.Fatalf("SH-3's to-dos = %v", got)
	}
}
