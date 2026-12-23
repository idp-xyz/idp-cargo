//go:build integration

package integration

import (
	"context"
	"strings"
	"testing"

	"go.idp.xyz/idp-cargo/internal/contexts/phy/api"
)

// V2.176 (验收标准_阶段10 四之三 2 and its review's L1): the open consolidations list takes the CLOSED ones too, and pages
// on (planned departure, id), so that many departing at one time are each listed once.
func TestTheLiveConsolidationsArePagedByDepartureAndID(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	for _, id := range []string{"C-A", "C-B", "C-C", "C-D", "C-E"} { // all departing at the same time
		f.create(t, id)
	}
	var got []string
	q := api.ListOpenConsolidations{TenantID: f.tenant, AndClosed: true, Limit: 2}
	for page := 0; page < 5; page++ {
		list, err := f.module.ListOpenConsolidations(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range list {
			got = append(got, c.ConsolidationID)
		}
		if len(list) < 2 {
			break
		}
		q.DepartureFrom, q.After = list[len(list)-1].PlannedDeparture, list[len(list)-1].ConsolidationID
	}
	if strings.Join(got, ",") != "C-A,C-B,C-C,C-D,C-E" {
		t.Fatalf("paged: %v", got)
	}
}
