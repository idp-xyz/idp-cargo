//go:build integration

package integration

import (
	"context"
	"errors"
	"slices"
	"testing"

	"go.idp.xyz/idp-cargo/internal/contexts/sea/api"
)

// V2.183 (验收标准_阶段11_界面.md 十四 1, 12): the ocean movement list and the container visit list on Postgres answer a
// tenant's own, the newest first, a page at a time, narrowed by their filters; each movement's row has its current master
// bill, its booking's first leg, its live houses and containers; another tenant's never show; a bad filter or page size
// is refused.
func TestTheOceanListsOnPostgres(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.twoContainersReady(t) // OM-1 of C-1: two houses, master bill MAEU123456789, CV-1 and CV-2 with their VGM
	f.w.booking("BK-2", "C-2", "EVER GLORY", "9811012", "0456W", 1, f.hours(96))
	if _, err := f.open("OM-2", "C-2", "BK-2"); err != nil {
		t.Fatal(err)
	}
	movements := func(q api.ListOceanMovements) []string {
		t.Helper()
		q.TenantID = f.tenant
		l, err := f.module.ListOceanMovements(ctx, q)
		if err != nil {
			t.Fatalf("%+v: %v", q, err)
		}
		var out []string
		for _, s := range l.Items {
			out = append(out, s.MovementID)
		}
		return append(out, "next:"+l.Next)
	}
	for name, c := range map[string]struct {
		q    api.ListOceanMovements
		want []string
	}{
		"all":           {api.ListOceanMovements{}, []string{"OM-2", "OM-1", "next:"}},
		"a page":        {api.ListOceanMovements{Limit: 1}, []string{"OM-2", "next:OM-2"}},
		"the next page": {api.ListOceanMovements{Limit: 1, After: "OM-2"}, []string{"OM-1", "next:"}},
		"consolidation": {api.ListOceanMovements{ConsolidationID: "C-1"}, []string{"OM-1", "next:"}},
		"master bill":   {api.ListOceanMovements{MasterStartsWith: "MAEU"}, []string{"OM-1", "next:"}},
		"route":         {api.ListOceanMovements{Origin: "CNSHG", Destination: "DEHAM", State: "OPEN", Kind: "SEA_LCL_OWN"}, []string{"OM-2", "OM-1", "next:"}},
		"another port":  {api.ListOceanMovements{Destination: "NLRTM"}, []string{"next:"}},
		"id prefix":     {api.ListOceanMovements{IDStartsWith: "OM_"}, []string{"next:"}},
	} {
		if got := movements(c.q); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	l, err := f.module.ListOceanMovements(ctx, api.ListOceanMovements{TenantID: f.tenant, ConsolidationID: "C-1"})
	if err != nil || len(l.Items) != 1 {
		t.Fatalf("%+v %v", l, err)
	}
	if r := l.Items[0]; r.MasterBillNumber != "MAEU123456789" || r.MasterBillKind != api.MasterBillCarrierMBL || r.Vessel != "EVER GIVEN" || r.Voyage != "0123W" ||
		r.ETD == nil || !r.ETD.Equal(f.hours(72)) || r.LiveHouses != 2 || r.LiveContainers != 2 || r.CarrierRole != "CARRIER" || r.Origin.Code != "CNSHG" {
		t.Errorf("OM-1's row: %+v", r)
	}

	visits := func(q api.ListContainerVisitSummaries) []string {
		t.Helper()
		q.TenantID = f.tenant
		l, err := f.module.ListContainerVisitSummaries(ctx, q)
		if err != nil {
			t.Fatalf("%+v: %v", q, err)
		}
		var out []string
		for _, s := range l.Items {
			out = append(out, s.VisitID+" "+s.Status)
		}
		return append(out, "next:"+l.Next)
	}
	for name, c := range map[string]struct {
		q    api.ListContainerVisitSummaries
		want []string
	}{
		"all":              {api.ListContainerVisitSummaries{}, []string{"CV-2 VGM_SUBMITTED", "CV-1 VGM_SUBMITTED", "next:"}},
		"a page":           {api.ListContainerVisitSummaries{Limit: 1}, []string{"CV-2 VGM_SUBMITTED", "next:CV-2"}},
		"the next page":    {api.ListContainerVisitSummaries{Limit: 1, After: "CV-2"}, []string{"CV-1 VGM_SUBMITTED", "next:"}},
		"status":           {api.ListContainerVisitSummaries{Status: "STUFFED"}, []string{"next:"}},
		"another status":   {api.ListContainerVisitSummaries{Status: "VGM_SUBMITTED", Limit: 1}, []string{"CV-2 VGM_SUBMITTED", "next:CV-2"}},
		"container prefix": {api.ListContainerVisitSummaries{ContainerStartsWith: "TEMU"}, []string{"CV-2 VGM_SUBMITTED", "next:"}},
		"movement and LE":  {api.ListContainerVisitSummaries{MovementID: "OM-1", ConsolidationID: "C-1", LegalEntityID: "LE"}, []string{"CV-2 VGM_SUBMITTED", "CV-1 VGM_SUBMITTED", "next:"}},
		"another movement": {api.ListContainerVisitSummaries{MovementID: "OM-2"}, []string{"next:"}},
	} {
		if got := visits(c.q); !slices.Equal(got, c.want) {
			t.Errorf("visits, %s: %v, want %v", name, got, c.want)
		}
	}
	if l, err := f.module.ListContainerVisitSummaries(ctx, api.ListContainerVisitSummaries{TenantID: f.tenant, ContainerStartsWith: "CSQU"}); err != nil ||
		len(l.Items) != 1 || l.Items[0].ContainerNumber != "CSQU3054383" || l.Items[0].LoadUnitNo != 1 || l.Items[0].StuffedAt == nil || l.Items[0].ReleasedAt != nil {
		t.Errorf("CV-1's row: %+v %v", l, err)
	}

	other := f.tenant + "-other"
	if l, err := f.module.ListOceanMovements(ctx, api.ListOceanMovements{TenantID: other}); err != nil || len(l.Items) != 0 {
		t.Errorf("another tenant's movements: %+v %v", l, err)
	}
	if l, err := f.module.ListContainerVisitSummaries(ctx, api.ListContainerVisitSummaries{TenantID: other}); err != nil || len(l.Items) != 0 {
		t.Errorf("another tenant's visits: %+v %v", l, err)
	}
	for _, bad := range []api.ListOceanMovements{{TenantID: f.tenant, State: "SAILED"}, {TenantID: f.tenant, Kind: "FCL"}, {TenantID: f.tenant, Limit: 201}} {
		if _, err := f.module.ListOceanMovements(ctx, bad); !errors.Is(err, api.ErrRejected) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	for _, bad := range []api.ListContainerVisitSummaries{{TenantID: f.tenant, Status: "LOST"}, {TenantID: f.tenant, Limit: -1}} {
		if _, err := f.module.ListContainerVisitSummaries(ctx, bad); !errors.Is(err, api.ErrRejected) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}
