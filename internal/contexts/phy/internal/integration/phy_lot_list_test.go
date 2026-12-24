//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"go.idp.xyz/idp-cargo/internal/contexts/phy/api"
)

// V2.184 (验收标准_阶段11_界面.md 十五 1, 10): the cargo lot list on Postgres answers a tenant's own lots, the newest first, a
// page at a time (each once), narrowed by state, shipment, the shipment's live consolidation, the facility and the start
// of the id; each row has its received packs, its latest screening and its open discrepancies; another tenant's never
// show; a bad state, mode or page size is refused.
func TestTheCargoLotListOnPostgres(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.create(t, "C-1")
	for i, shipment := range []string{"SH-1", "SH-2"} {
		if _, err := f.module.AttachHouse(ctx, f.attach(fmt.Sprint("attach-", i), "C-1", shipment, 0)); err != nil {
			t.Fatal(err)
		}
		f.ful.allocate(shipment, "C-1")
	}
	at := f.at.Add(3 * time.Hour)
	ok(t, 1)(f.module.ReceiveCargo(ctx, f.receive("rcv-1", "L-1", "SH-1", 0, 6, api.ConditionGood, at)))
	ok(t, 2)(f.module.RecordScreeningResult(ctx, api.RecordScreeningResult{CommandID: "screen-1", TenantID: f.tenant, ActorID: "ops-1", LotID: "L-1",
		ExpectedRevision: 1, Outcome: api.ScreeningPassed, Screener: "PVG security station", Method: "XRAY", Reference: "SC-1",
		Evidence: api.Evidence{Source: "PVG-SECURITY", Reference: "SC-1", OccurredAt: at}, OccurredAt: at}))
	ok(t, 1)(f.module.ReceiveCargo(ctx, f.receive("rcv-2", "L-2", "SH-2", 0, 3, api.ConditionDamaged, at.Add(time.Minute))))
	ids := func(q api.ListCargoLots) []string {
		t.Helper()
		q.TenantID = f.tenant
		l, err := f.module.ListCargoLots(ctx, q)
		if err != nil {
			t.Fatalf("%+v: %v", q, err)
		}
		var out []string
		for _, s := range l.Items {
			out = append(out, s.LotID)
		}
		return append(out, "next:"+l.Next)
	}
	for name, c := range map[string]struct {
		q    api.ListCargoLots
		want []string
	}{
		"all":           {api.ListCargoLots{}, []string{"L-2", "L-1", "next:"}},
		"a page":        {api.ListCargoLots{Limit: 1}, []string{"L-2", "next:L-2"}},
		"the next page": {api.ListCargoLots{Limit: 1, After: "L-2"}, []string{"L-1", "next:"}},
		"shipment":      {api.ListCargoLots{ShipmentID: "SH-1"}, []string{"L-1", "next:"}},
		"consolidation": {api.ListCargoLots{ConsolidationID: "C-1", State: "RECEIVING", Mode: "AIR", FacilityLocation: "CNPVG"}, []string{"L-2", "L-1", "next:"}},
		"another one":   {api.ListCargoLots{ConsolidationID: "C-2"}, []string{"next:"}},
		"id prefix":     {api.ListCargoLots{IDStartsWith: "L-1"}, []string{"L-1", "next:"}},
		"no wildcard":   {api.ListCargoLots{IDStartsWith: "L_"}, []string{"next:"}},
		"received":      {api.ListCargoLots{State: "RECEIVED"}, []string{"next:"}},
	} {
		if got := ids(c.q); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	l, err := f.module.ListCargoLots(ctx, api.ListCargoLots{TenantID: f.tenant, ShipmentID: "SH-1"})
	if err != nil || len(l.Items) != 1 {
		t.Fatalf("%+v %v", l, err)
	}
	if r := l.Items[0]; r.ReceivedPacks != 6 || r.Screening != api.ScreeningPassed || r.ConsolidationID != "C-1" || r.State != "RECEIVING" ||
		r.Facility.Code != "WH-1" || r.Facility.Location.Code != "CNPVG" || r.ExpectedPacks < 1 || r.Mode != "AIR" {
		t.Errorf("L-1's row: %+v", r)
	}
	if l, err := f.module.ListCargoLots(ctx, api.ListCargoLots{TenantID: f.tenant + "-other"}); err != nil || len(l.Items) != 0 {
		t.Errorf("another tenant: %+v %v", l, err)
	}
	for _, bad := range []api.ListCargoLots{{TenantID: f.tenant, State: "LOST"}, {TenantID: f.tenant, Mode: "RAIL"}, {TenantID: f.tenant, Limit: 201}} {
		if _, err := f.module.ListCargoLots(ctx, bad); !errors.Is(err, api.ErrRejected) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}
