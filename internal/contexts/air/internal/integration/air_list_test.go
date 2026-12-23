//go:build integration

package integration

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"go.idp.xyz/idp-cargo/internal/contexts/air/api"
)

// V2.183 (验收标准_阶段11_界面.md 十四 1, 12): the movement list on Postgres answers a tenant's own, the newest first, a page
// at a time (each once), narrowed by state, consolidation, origin (a UN/LOCODE or an IATA code), the start of the id or
// of the MAWB number; each row has its MAWB booking's first flight and its live houses; another tenant's never show; a
// bad state or page size is refused.
func TestTheAirMovementListOnPostgres(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	etd := f.at.Add(72 * time.Hour)
	f.w.booking("BK-1", "C-1", "781-12345675", 1, etd)
	f.w.booking("BK-2", "C-2", "781-00000011", 1, etd)
	f.w.booking("BK-3", "C-3", "781-00000022", 1, etd)
	for _, m := range [][3]string{{"M-1", "C-1", "BK-1"}, {"M-2", "C-2", "BK-2"}, {"M-3", "C-3", "BK-3"}} {
		if _, err := f.open(m[0], m[1], m[2]); err != nil {
			t.Fatalf("open %s: %v", m[0], err)
		}
	}
	f.w.plan("SH-1", "C-1", 1)
	if _, err := f.associate("assoc-1", "M-1", "SH-1", "SHA0000001", f.get(t, "M-1").Revision); err != nil {
		t.Fatal(err)
	}
	ids := func(l api.AirMovementList) []string {
		var out []string
		for _, s := range l.Items {
			out = append(out, s.MovementID)
		}
		return out
	}
	list := func(q api.ListAirMovements) api.AirMovementList {
		t.Helper()
		q.TenantID = f.tenant
		l, err := f.module.ListAirMovements(ctx, q)
		if err != nil {
			t.Fatalf("%+v: %v", q, err)
		}
		return l
	}
	if got := ids(list(api.ListAirMovements{})); !slices.Equal(got, []string{"M-3", "M-2", "M-1"}) {
		t.Errorf("the newest first: %v", got)
	}
	first := list(api.ListAirMovements{Limit: 2})
	second := list(api.ListAirMovements{Limit: 2, After: first.Next})
	if !slices.Equal(ids(first), []string{"M-3", "M-2"}) || first.Next != "M-2" || !slices.Equal(ids(second), []string{"M-1"}) || second.Next != "" {
		t.Errorf("pages: %v next %q, %v next %q", ids(first), first.Next, ids(second), second.Next)
	}
	for name, c := range map[string]struct {
		q    api.ListAirMovements
		want []string
	}{
		"consolidation":     {api.ListAirMovements{ConsolidationID: "C-2"}, []string{"M-2"}},
		"MAWB prefix":       {api.ListAirMovements{MAWBStartsWith: "781-0000002"}, []string{"M-3"}},
		"id prefix":         {api.ListAirMovements{IDStartsWith: "M-1"}, []string{"M-1"}},
		"a wildcard is not": {api.ListAirMovements{IDStartsWith: "M_"}, nil},
		"origin IATA":       {api.ListAirMovements{Origin: "PVG", Limit: 1}, []string{"M-3"}},
		"origin UN/LOCODE":  {api.ListAirMovements{Origin: "CNPVG", Destination: "JFK", State: "OPEN", Limit: 1}, []string{"M-3"}},
		"another airport":   {api.ListAirMovements{Destination: "FRA"}, nil},
		"cancelled":         {api.ListAirMovements{State: "CANCELLED"}, nil},
	} {
		if got := ids(list(c.q)); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	row := list(api.ListAirMovements{IDStartsWith: "M-1"}).Items[0]
	if row.MAWB != "781-12345675" || row.ConsolidationID != "C-1" || row.BookingID != "BK-1" || row.Flight != "MU587" || row.FlightETD == nil ||
		!row.FlightETD.Equal(etd) || row.LiveHouses != 1 || row.Origin.IATA != "PVG" || row.Destination.Code.Code != "USJFK" || row.State != "OPEN" {
		t.Errorf("M-1's row: %+v", row)
	}
	if l, err := f.module.ListAirMovements(ctx, api.ListAirMovements{TenantID: f.tenant + "-other"}); err != nil || len(l.Items) != 0 {
		t.Errorf("another tenant: %+v %v", l, err)
	}
	for _, bad := range []api.ListAirMovements{{TenantID: f.tenant, State: "SAILED"}, {TenantID: f.tenant, Limit: 201}, {TenantID: f.tenant, Origin: "SHANGHAI"}} {
		if _, err := f.module.ListAirMovements(ctx, bad); !errors.Is(err, api.ErrRejected) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}
