//go:build integration

package integration

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-cargo/internal/contexts/sea/api"
)

// V2.187 (验收标准_阶段11_界面.md 十八 1, 11): the carrier facts of the tenant's ocean movements, the latest recorded first,
// a page at a time, narrowed by kind, movement, consolidation, the start of the vessel and the day recorded since; each
// row has its consolidation, the bill, the vessel and voyage and the source; another tenant's never show; bad filters
// are refused.
func TestTheCarrierFactListOnPostgres(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.publishOwnFacts(t)
	const master = "MAEU123456789"
	if _, err := f.carrierFact("dep-1", "OM-1", 5, api.CarrierDeparted, "", master, "DEP-1", 6, 6); err != nil {
		t.Fatal(err)
	}
	// the discharge's vessel as the line typed it, in mixed case (V2.187's review, M1)
	if _, err := f.module.RecordOceanCarrierFact(ctx, api.RecordOceanCarrierFact{CommandID: "dis-1", TenantID: f.tenant, ActorID: "line-1", MovementID: "OM-1",
		ExpectedRevision: 5, Kind: api.CarrierDischarged, BillNumber: master, Vessel: "Ever Given", Voyage: "0123W", Source: "line", Reference: "DIS-1",
		SHA256: strings.Repeat("cd", 32), HappenedAt: f.hours(7), OccurredAt: f.hours(7)}); err != nil {
		t.Fatal(err)
	}
	consolidation := f.get(t, "OM-1").ConsolidationID
	kinds := func(q api.ListCarrierFactSummaries) []string {
		t.Helper()
		q.TenantID = f.tenant
		l, err := f.module.ListCarrierFactSummaries(ctx, q)
		if err != nil {
			t.Fatalf("%+v: %v", q, err)
		}
		var out []string
		for _, s := range l.Items {
			out = append(out, s.Kind)
		}
		return append(out, "next:"+l.Next)
	}
	tomorrow := time.Now().UTC().Add(48 * time.Hour).Format("2006-01-02")
	for name, c := range map[string]struct {
		q    api.ListCarrierFactSummaries
		want []string
	}{
		"all":            {api.ListCarrierFactSummaries{}, []string{"DISCHARGED", "DEPARTED", "next:"}},
		"a page":         {api.ListCarrierFactSummaries{Limit: 1}, []string{"DISCHARGED", "next:OM-1#2"}},
		"the next page":  {api.ListCarrierFactSummaries{Limit: 1, After: "OM-1#2"}, []string{"DEPARTED", "next:"}},
		"kind":           {api.ListCarrierFactSummaries{Kind: api.CarrierDeparted}, []string{"DEPARTED", "next:"}},
		"movement":       {api.ListCarrierFactSummaries{MovementID: "OM-1"}, []string{"DISCHARGED", "DEPARTED", "next:"}},
		"another":        {api.ListCarrierFactSummaries{MovementID: "OM-2"}, []string{"next:"}},
		"consolidation":  {api.ListCarrierFactSummaries{ConsolidationID: consolidation}, []string{"DISCHARGED", "DEPARTED", "next:"}},
		"vessel":         {api.ListCarrierFactSummaries{VesselStartsWith: "ever"}, []string{"DISCHARGED", "DEPARTED", "next:"}},
		"vessel, voyage": {api.ListCarrierFactSummaries{VesselStartsWith: "Ever given 0123"}, []string{"DISCHARGED", "DEPARTED", "next:"}},
		"no wildcard":    {api.ListCarrierFactSummaries{VesselStartsWith: "EVER_"}, []string{"next:"}},
		"since tomorrow": {api.ListCarrierFactSummaries{RecordedSince: tomorrow}, []string{"next:"}},
	} {
		if got := kinds(c.q); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	l, err := f.module.ListCarrierFactSummaries(ctx, api.ListCarrierFactSummaries{TenantID: f.tenant, Kind: api.CarrierDischarged})
	if err != nil || len(l.Items) != 1 {
		t.Fatalf("%+v %v", l, err)
	}
	if r := l.Items[0]; r.MovementID != "OM-1" || r.FactNo != 2 || r.ConsolidationID != consolidation || r.BillNumber != master || r.Vessel != "Ever Given" ||
		r.Voyage != "0123W" || r.Source != "line" || r.Reference != "DIS-1" || r.RecordedBy != "line-1" || r.OccurredAt.IsZero() || r.RecordedAt.IsZero() {
		t.Errorf("the row: %+v", r)
	}
	if l, err := f.module.ListCarrierFactSummaries(ctx, api.ListCarrierFactSummaries{TenantID: f.tenant + "-other"}); err != nil || len(l.Items) != 0 {
		t.Errorf("another tenant: %+v %v", l, err)
	}
	for _, bad := range []api.ListCarrierFactSummaries{{TenantID: f.tenant, Kind: "LANDED"}, {TenantID: f.tenant, After: "OM-1"},
		{TenantID: f.tenant, RecordedSince: "2026/12/24"}, {TenantID: f.tenant, Limit: 201}} {
		if _, err := f.module.ListCarrierFactSummaries(ctx, bad); !errors.Is(err, api.ErrRejected) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}
