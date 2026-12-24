//go:build integration

package integration

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// V2.185 (验收标准_阶段11_界面.md 十六 1, 10): the load execution list on Postgres answers a tenant's own executions, the
// newest first, a page at a time, narrowed by kind, state, consolidation, facility and the start of the id; each row has
// its live packs, whether a hold is unreleased and its open discrepancies; another tenant's never show; a bad kind,
// state or page size is refused.
func TestTheLoadExecutionListOnPostgres(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.create(t, "C-1")
	if _, err := f.module.AttachHouse(ctx, f.attach("attach-1", "C-1", "SH-1", 0)); err != nil {
		t.Fatal(err)
	}
	f.ful.allocate("SH-1", "C-1")
	ok(t, 2)(f.module.CloseConsolidation(ctx, f.closeCmd("close", "C-1", 1)))
	at := f.at.Add(3 * time.Hour)
	ok(t, 1)(f.module.ReceiveCargo(ctx, f.receive("rcv-1", "L-1", "SH-1", 0, 6, api.ConditionGood, at)))
	ok(t, 2)(f.module.RecordCargoMeasurement(ctx, api.RecordCargoMeasurement{CommandID: "measure-1", TenantID: f.tenant, ActorID: "ops-1", LotID: "L-1",
		ExpectedRevision: 1, GrossWeight: kgm(300), Volume: kernel.Quantity{Unit: "MTQ", Amount: 2}, Method: api.MethodScale,
		PackageGroups: []api.PackageGroup{{Count: 6, PackageType: "CT", LengthMM: 600, WidthMM: 400, HeightMM: 400}}, Evidence: evidence("measure-1", at), OccurredAt: at}))
	ok(t, 3)(f.module.CompleteReceipt(ctx, api.CompleteReceipt{CommandID: "complete-1", TenantID: f.tenant, ActorID: "ops-1", LotID: "L-1",
		ExpectedRevision: 2, OccurredAt: at.Add(10 * time.Minute)}))
	f.tender(t, "X-1", "C-1", at.Add(time.Hour))
	ok(t, 3)(f.module.RecordCargoLoaded(ctx, f.load("load-1", "X-1", 2, "L-1", 4, at.Add(time.Hour))))
	f.tender(t, "X-2", "C-1", at.Add(2*time.Hour))
	ok(t, 3)(f.module.PlaceLoadExecutionOnHold(ctx, api.PlaceLoadExecutionOnHold{CommandID: "hold-2", TenantID: f.tenant, ActorID: "ops-1",
		ExecutionID: "X-2", ExpectedRevision: 2, Reason: api.HoldCustoms, Text: "customs inspection", Evidence: evidence("hold-2", at.Add(2*time.Hour)),
		OccurredAt: at.Add(2 * time.Hour)}))
	ids := func(q api.ListLoadExecutionSummaries) []string {
		t.Helper()
		q.TenantID = f.tenant
		l, err := f.module.ListLoadExecutionSummaries(ctx, q)
		if err != nil {
			t.Fatalf("%+v: %v", q, err)
		}
		var out []string
		for _, s := range l.Items {
			out = append(out, s.ExecutionID)
		}
		return append(out, "next:"+l.Next)
	}
	for name, c := range map[string]struct {
		q    api.ListLoadExecutionSummaries
		want []string
	}{
		"all":           {api.ListLoadExecutionSummaries{}, []string{"X-2", "X-1", "next:"}},
		"a page":        {api.ListLoadExecutionSummaries{Limit: 1}, []string{"X-2", "next:X-2"}},
		"the next page": {api.ListLoadExecutionSummaries{Limit: 1, After: "X-2"}, []string{"X-1", "next:"}},
		"kind":          {api.ListLoadExecutionSummaries{Kind: "TENDER", ConsolidationID: "C-1"}, []string{"X-2", "X-1", "next:"}},
		"stuffing":      {api.ListLoadExecutionSummaries{Kind: "STUFFING"}, []string{"next:"}},
		"on hold":       {api.ListLoadExecutionSummaries{State: "ON_HOLD"}, []string{"X-2", "next:"}},
		"id prefix":     {api.ListLoadExecutionSummaries{IDStartsWith: "X-1"}, []string{"X-1", "next:"}},
		"no wildcard":   {api.ListLoadExecutionSummaries{IDStartsWith: "X_"}, []string{"next:"}},
		"another place": {api.ListLoadExecutionSummaries{FacilityLocation: "DEFRA"}, []string{"next:"}},
	} {
		if got := ids(c.q); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	l, err := f.module.ListLoadExecutionSummaries(ctx, api.ListLoadExecutionSummaries{TenantID: f.tenant})
	if err != nil || len(l.Items) != 2 {
		t.Fatalf("%+v %v", l, err)
	}
	x2, x1 := l.Items[0], l.Items[1]
	if x1.LoadedPacks != 4 || x1.OnHold || x1.State != "LOADING" || x1.Kind != "TENDER" || x1.ConsolidationID != "C-1" || x1.LoadUnitNo != 0 ||
		x2.LoadedPacks != 0 || !x2.OnHold || x2.State != "ON_HOLD" {
		t.Errorf("rows: %+v / %+v", x1, x2)
	}
	if l, err := f.module.ListLoadExecutionSummaries(ctx, api.ListLoadExecutionSummaries{TenantID: f.tenant + "-other"}); err != nil || len(l.Items) != 0 {
		t.Errorf("another tenant: %+v %v", l, err)
	}
	for _, bad := range []api.ListLoadExecutionSummaries{{TenantID: f.tenant, Kind: "TRUCK"}, {TenantID: f.tenant, State: "LOST"}, {TenantID: f.tenant, Limit: 201}} {
		if _, err := f.module.ListLoadExecutionSummaries(ctx, bad); !errors.Is(err, api.ErrRejected) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}
