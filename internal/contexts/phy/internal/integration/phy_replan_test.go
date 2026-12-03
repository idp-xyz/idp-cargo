//go:build integration

package integration

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/phy/api"
)

// V2.126, stage 5: the re-plan of cargo off a ULD (验收标准 八.7, 八.7a), PHY's part, on PostgreSQL.

// offTheSecondPMC is twoULDs with the second PMC reopened for rework and n of SH-2's cartons weighed off it (as
// MISLOADED: before the hand-over), at 5h: X-B2 is at revision 9.
func offTheSecondPMC(t *testing.T, n int64) *fixture {
	t.Helper()
	ctx := context.Background()
	f := twoULDs(t)
	at := f.at.Add(5 * time.Hour)
	ok(t, 8)(f.module.ReopenBuildUp(ctx, api.ReopenBuildUp{CommandID: "reopen-X-B2", TenantID: f.tenant, ActorID: "sup-1", ExecutionID: "X-B2",
		ExpectedRevision: 7, Reason: "cartons leave the booking", OccurredAt: at}))
	ok(t, 9)(f.module.RecordCargoUnloaded(ctx, api.RecordCargoUnloaded{CommandID: "off-X-B2", TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-B2",
		ExpectedRevision: 8, LineNo: 1, Packs: n, Reason: "MISLOADED", GrossWeight: kgm(50 * n), Evidence: evidence("off-X-B2", at), OccurredAt: at}))
	return f
}

// TestAHouseIsRefreshedAfterCartonsComeOffItsULD: 2 of SH-2's cartons come off its PMC before the hand-over and FUL
// re-plans it at 4: PHY refreshes the house in its CLOSED consolidation to the 4 still loaded. SH-1, nothing of it off
// a ULD nor taken back, stays frozen.
func TestAHouseIsRefreshedAfterCartonsComeOffItsULD(t *testing.T) {
	ctx := context.Background()
	f := offTheSecondPMC(t, 2)
	at := f.at.Add(6 * time.Hour)
	f.ful.replan("SH-1", 4)
	if _, err := f.module.RefreshHouseIntent(ctx, api.RefreshHouseIntent{CommandID: "refresh-SH-1", TenantID: f.tenant, ActorID: "ops-1",
		ConsolidationID: "C-1", ShipmentID: "SH-1", ExpectedMembershipRevision: 1, OccurredAt: at}); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("a house with nothing off a ULD refreshed in its CLOSED consolidation: %v", err)
	}
	f.ful.replan("SH-2", 4)
	ok(t, 2)(f.module.RefreshHouseIntent(ctx, api.RefreshHouseIntent{CommandID: "refresh-SH-2", TenantID: f.tenant, ActorID: "ops-1",
		ConsolidationID: "C-1", ShipmentID: "SH-2", ExpectedMembershipRevision: 1, OccurredAt: at}))
	m := f.membership(t, "SH-2")
	if !m.Live || m.Entry.Packs != 4 || m.Entry.Start != "REFRESHED" {
		t.Fatalf("SH-2 refreshed to the cartons still on its PMC: %+v", m.Entry)
	}
	basis, err := f.module.GetPhysicalCostBasis(ctx, api.GetPhysicalCostBasis{TenantID: f.tenant, ConsolidationID: "C-1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range basis.Houses {
		if h.ShipmentID == "SH-2" && (h.OffULDPacks != 2 || h.TakenBack != nil) {
			t.Fatalf("SH-2's cartons off its PMC, not taken back: %+v", h)
		}
	}
}

// TestAHouseLeavesOnceAllItsCartonsComeOffItsULD: all 6 of SH-2's cartons come off its PMC: the house is transferred
// from the CLOSED consolidation to an open one. SH-1, still on its PMC, does not leave; past PHY, a house of a CLOSED air
// consolidation with nothing off its ULDs is not detached.
func TestAHouseLeavesOnceAllItsCartonsComeOffItsULD(t *testing.T) {
	ctx := context.Background()
	f := offTheSecondPMC(t, 6)
	f.create(t, "C-2")
	at := f.at.Add(6 * time.Hour)
	if _, err := f.module.TransferHouse(ctx, f.transfer("transfer-SH-1", "C-1", "C-2", "SH-1", 1, api.ReasonSpaceShortage, "", at)); !errors.Is(err,
		api.ErrRejected) {
		t.Fatalf("a house still on its PMC transferred: %v", err)
	}
	f.ful.allocate("SH-2", "C-2")
	ok(t, 2)(f.module.TransferHouse(ctx, f.transfer("transfer-SH-2", "C-1", "C-2", "SH-2", 1, api.ReasonSpaceShortage, "", at)))
	if m := f.membership(t, "SH-2"); !m.Live || m.Consolidation.ConsolidationID != "C-2" {
		t.Fatalf("SH-2 transferred: %+v", m)
	}
	err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
		_, err := e.Exec(ctx, `UPDATE cargo_phy.membership_entry SET end_kind='DETACHED',end_reason='SHUT_OUT',ended_by='ops-1',ended_at=now(),
          end_entered_at=now() WHERE tenant_id=$1 AND shipment_id='SH-1' AND ended_at IS NULL`, f.tenant)
		return err
	})
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23514" || !strings.HasPrefix(pgErr.ConstraintName, "membership_entry_") {
		t.Fatalf("SH-1 detached past PHY: %v", err)
	}
}

// The review of V2.126 (H1): cartons off a ULD and loaded again did not leave: SH-2's 2 cartons off its PMC are tendered
// loose, and FUL's plan of 4 is not taken in.
func TestCartonsOffAULDAndLoadedAgainLeaveNothingToReplan(t *testing.T) {
	ctx := context.Background()
	f := offTheSecondPMC(t, 2)
	at := f.at.Add(6 * time.Hour)
	f.tender(t, "X-T", "C-1", at)
	ok(t, 3)(f.module.RecordCargoLoaded(ctx, f.load("load-x-t", "X-T", 2, "L-2", 2, at)))
	f.ful.replan("SH-2", 4)
	if _, err := f.module.RefreshHouseIntent(ctx, api.RefreshHouseIntent{CommandID: "refresh-SH-2", TenantID: f.tenant, ActorID: "ops-1",
		ConsolidationID: "C-1", ShipmentID: "SH-2", ExpectedMembershipRevision: 1, OccurredAt: at}); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("refreshed on cartons loaded again: %v", err)
	}
	basis, err := f.module.GetPhysicalCostBasis(ctx, api.GetPhysicalCostBasis{TenantID: f.tenant, ConsolidationID: "C-1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range basis.Houses {
		if h.ShipmentID == "SH-2" && h.OffULDPacks != 0 {
			t.Fatalf("SH-2's cartons off its PMC and loaded again counted: %+v", h)
		}
	}
}

// The review of V2.126 (M2): a house whose cartons came off its ULD weighed beyond the tolerance leaves once the
// discrepancy is accepted.
func TestAHouseOffAULDLeavesOnceItsWeighingIsAccepted(t *testing.T) {
	ctx := context.Background()
	f := twoULDs(t)
	at := f.at.Add(5 * time.Hour)
	ok(t, 8)(f.module.ReopenBuildUp(ctx, api.ReopenBuildUp{CommandID: "reopen-X-B2", TenantID: f.tenant, ActorID: "sup-1", ExecutionID: "X-B2",
		ExpectedRevision: 7, Reason: "SH-2 leaves", OccurredAt: at}))
	ok(t, 9)(f.module.RecordCargoUnloaded(ctx, api.RecordCargoUnloaded{CommandID: "off-X-B2", TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-B2",
		ExpectedRevision: 8, LineNo: 1, Packs: 6, Reason: "MISLOADED", GrossWeight: kgm(340), Evidence: evidence("off-X-B2", at), OccurredAt: at}))
	f.create(t, "C-2")
	f.ful.allocate("SH-2", "C-2")
	if _, err := f.module.TransferHouse(ctx, f.transfer("transfer-early", "C-1", "C-2", "SH-2", 1, api.ReasonSpaceShortage, "", at)); !errors.Is(err,
		api.ErrRejected) {
		t.Fatalf("left with its unload's weighing open: %v", err)
	}
	ok(t, 10)(f.module.AcceptUnloadWeighing(ctx, api.AcceptUnloadWeighing{CommandID: "accept-off", TenantID: f.tenant, ActorID: "sup-1", ExecutionID: "X-B2",
		ExpectedRevision: 9, ReversalNo: 1, Reason: "the scale was checked", OccurredAt: at}))
	ok(t, 2)(f.module.TransferHouse(ctx, f.transfer("transfer-SH-2", "C-1", "C-2", "SH-2", 1, api.ReasonSpaceShortage, "", at)))
}
