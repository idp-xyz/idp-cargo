//go:build integration

package integration

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-cargo/internal/contexts/phy/api"
)

// 验收标准_阶段10 五之四 M2 and V2.175's recheck, N1: through PHY, a lot on a completed ULD takes no record with
// dangerous goods (refused, not a server's error), a record without items it takes; once the ULD is reopened, it takes
// one with items.
func TestDangerousGoodsOnACompletedULDWaitForItsReopening(t *testing.T) {
	ctx := context.Background()
	f := buildUpDay(t, 0)
	f.readyULD(t, "X-B1", "PMC12345MU", 425)
	ok(t, 7)(f.module.CompleteBuildUp(ctx, f.completeULD("complete-1", "X-B1", 6)))
	at := f.at.Add(5 * time.Hour)
	record := func(command string, items []api.DangerousGoodsItem) (api.Receipt, error) {
		return f.module.RecordDangerousGoods(ctx, api.RecordDangerousGoods{CommandID: command, TenantID: f.tenant, ActorID: "wh-1", LotID: "L-1",
			ExpectedRevision: f.lot(t, "L-1").Revision, Items: items, Evidence: evidence("dgd-"+command, at), OccurredAt: at})
	}
	petrol := []api.DangerousGoodsItem{{UNNumber: "UN1203", Class: "3", PackingGroup: "II"}}
	if _, err := record("dg-on-completed", petrol); !errors.Is(err, api.ErrRejected) || !strings.Contains(err.Error(), "reopen it") {
		t.Fatalf("a record with items on a completed ULD: %v", err)
	}
	if _, err := record("dg-none", nil); err != nil {
		t.Fatalf("a record without items on a completed ULD: %v", err)
	}
	ok(t, 8)(f.module.ReopenBuildUp(ctx, api.ReopenBuildUp{CommandID: "reopen-1", TenantID: f.tenant, ActorID: "sup-1", ExecutionID: "X-B1",
		ExpectedRevision: 7, Reason: "the shipper declared dangerous goods", OccurredAt: at}))
	if _, err := record("dg-after-reopen", petrol); err != nil {
		t.Fatalf("a record with items once the ULD is reopened: %v", err)
	}
	if lot := f.lot(t, "L-1"); len(lot.DangerousGoods) != 1 || len(lot.DangerousGoodsRecords) != 2 {
		t.Fatalf("the lot's records: %+v", lot.DangerousGoodsRecords)
	}
}
