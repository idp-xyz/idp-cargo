package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	comapi "go.idp.xyz/idp-cargo/internal/contexts/com/api"
	cusapi "go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
)

// The customs condition of DOC's release cases (V2.154; 验收标准_阶段7_报关与舱单.md 二十 2), read for DOC as EVT's facts
// are: the shipment's release evidence in CUS, in force (PASSED); its filing held (FAILED); a case not released yet, or
// no case while an order needs an export declaration or none says, not known (UNKNOWN: DDD-030); every order saying
// no export declaration is needed (PASSED).

// DOCReleaseCUS, DOCReleaseFUL and DOCReleaseCOM are the reads of the customs condition.
type (
	DOCReleaseCUS interface {
		ListCustomsCasesOfShipments(context.Context, cusapi.ListCustomsCasesOfShipments) ([]cusapi.CaseOfShipment, error)
		ListCustomsReceipts(context.Context, cusapi.ListCustomsReceipts) (cusapi.CaseReceipts, error)
	}
	DOCReleaseFUL interface {
		GetShipmentPlanSnapshotV2(context.Context, fulapi.GetShipmentPlanSnapshot) (fulapi.ShipmentPlanSnapshotV2, error)
	}
	DOCReleaseCOM interface {
		GetCustomerOrder(context.Context, comapi.GetCustomerOrder) (comapi.CustomerOrder, error)
	}
)

// DOCReleaseSources answers DOC's release cases.
type DOCReleaseSources struct {
	CUS DOCReleaseCUS
	FUL DOCReleaseFUL
	COM DOCReleaseCOM
}

var _ docapi.ReleaseSources = DOCReleaseSources{}

func (s DOCReleaseSources) CustomsRelease(ctx context.Context, tenant, shipment string, _ time.Time) (string, string, error) {
	cases, err := s.CUS.ListCustomsCasesOfShipments(ctx, cusapi.ListCustomsCasesOfShipments{TenantID: tenant, ShipmentIDs: []string{shipment}})
	if err != nil {
		return "", "", err
	}
	if len(cases) > 0 {
		c := cases[0]
		rec, err := s.CUS.ListCustomsReceipts(ctx, cusapi.ListCustomsReceipts{TenantID: tenant, CaseID: c.CaseID})
		if err != nil {
			return "", "", err
		}
		switch {
		case rec.ReleaseNow.Status == cusapi.ReleaseReleased:
			return docapi.ResultPassed, fmt.Sprintf("CUS: release evidence version %d of case %s in force", rec.ReleaseNow.Version, c.CaseID), nil
		case rec.Held:
			return docapi.ResultFailed, fmt.Sprintf("CUS: customs holds a filing of case %s", c.CaseID), nil
		}
		return docapi.ResultUnknown, fmt.Sprintf("CUS: case %s is %s, customs has not released it (DDD-030)", c.CaseID, rec.Status), nil
	}
	plan, err := s.FUL.GetShipmentPlanSnapshotV2(ctx, fulapi.GetShipmentPlanSnapshot{TenantID: tenant, ShipmentID: shipment})
	if errors.Is(err, fulapi.ErrNotFound) {
		return docapi.ResultUnknown, "FUL does not know the shipment", nil
	}
	if err != nil {
		return "", "", err
	}
	orders, none, said := ordersOf(plan), 0, map[string]bool{}
	for _, id := range orders {
		o, err := s.COM.GetCustomerOrder(ctx, comapi.GetCustomerOrder{TenantID: tenant, OrderID: id})
		if err != nil {
			return "", "", err
		}
		if o.ExportCustoms != nil && o.ExportCustoms.Arrangement != "" {
			said[o.ExportCustoms.Arrangement] = true
			if o.ExportCustoms.Arrangement == comapi.CustomsNone {
				none++
			}
		}
	}
	switch {
	case len(orders) > 0 && none == len(orders):
		return docapi.ResultPassed, "the orders need no export declaration (" + strings.Join(orders, ", ") + ")", nil
	case said[comapi.CustomsByBroker] || said[comapi.CustomsByExporter]:
		return docapi.ResultUnknown, "an order needs an export declaration and the shipment has no customs case", nil
	}
	return docapi.ResultUnknown, "the shipment has no customs case and its orders do not say who files the export declaration", nil
}
