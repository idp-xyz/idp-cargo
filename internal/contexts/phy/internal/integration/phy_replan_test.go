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
// re-plans it at 4: PHY refreshes the house in its CLOSED consolidation to the 4 still loaded. SH-1, all of it still on
// its PMC, is not refreshed to 4.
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
		if h.ShipmentID == "SH-2" && (h.TakenBack != nil || h.OffULDWeighingOpen) {
			t.Fatalf("SH-2's cartons off its PMC, not taken back: %+v", h)
		}
	}
}

// TestAHouseLeavesOnceAllItsCartonsComeOffItsULD: all 6 of SH-2's cartons come off its PMC: the house is transferred
// from the CLOSED consolidation to an open one. SH-1, still on its PMC, does not leave, past PHY either.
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

// 八.7b: cartons off a ULD and loaded again are loaded: SH-2's 2 cartons off its PMC are tendered loose, and FUL's plan
// of 4 is not taken in.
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

// 验收标准 八.7b (the owner's sixth decision): what is not loaded may be re-planned, whatever it went through. 4 of SH-2's
// 6 cartons are built on its PMC, 2 stay in the warehouse, never built: the house is refreshed to the 4; a plan of 3 is
// refused (a carton on the PMC is unloaded first). The booking's plan counts SH-2 at 4.
func TestCartonsNeverBuiltAreReplanned(t *testing.T) {
	ctx := context.Background()
	f := buildUpDay(t, 0)
	f.openBuildUp(t, "X-B2", 2, "")
	ok(t, 3)(f.module.RecordCargoLoaded(ctx, f.load("load-X-B2", "X-B2", 2, "L-2", 4, f.at.Add(at4h))))
	at := f.at.Add(6 * time.Hour)
	f.ful.replan("SH-2", 3)
	if _, err := f.module.RefreshHouseIntent(ctx, api.RefreshHouseIntent{CommandID: "refresh-3", TenantID: f.tenant, ActorID: "ops-1",
		ConsolidationID: "C-1", ShipmentID: "SH-2", ExpectedMembershipRevision: 1, OccurredAt: at}); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("a plan below what is built: %v", err)
	}
	f.ful.replan("SH-2", 4)
	ok(t, 2)(f.module.RefreshHouseIntent(ctx, api.RefreshHouseIntent{CommandID: "refresh-4", TenantID: f.tenant, ActorID: "ops-1",
		ConsolidationID: "C-1", ShipmentID: "SH-2", ExpectedMembershipRevision: 1, OccurredAt: at}))
	for _, h := range f.loadPlan(t).Houses {
		if h.ShipmentID == "SH-2" && h.PlannedPacks != 4 {
			t.Fatalf("SH-2 in the booking's plan: %+v", h)
		}
	}
}

// 八.7b: cartons on a tender not delivered yet are released from it before the re-plan. SH-2's 6 cartons are loose on
// an open tender: a plan of 4 is refused; 2 unloaded from the tender, it is taken in.
func TestLooseCartonsAreReleasedBeforeTheReplan(t *testing.T) {
	ctx := context.Background()
	f := buildUpDay(t, 0)
	at := f.at.Add(at4h)
	f.tender(t, "X-T", "C-1", at)
	ok(t, 3)(f.module.RecordCargoLoaded(ctx, f.load("load-x-t", "X-T", 2, "L-2", 6, at)))
	f.ful.replan("SH-2", 4)
	refresh := api.RefreshHouseIntent{CommandID: "refresh-4", TenantID: f.tenant, ActorID: "ops-1", ConsolidationID: "C-1", ShipmentID: "SH-2",
		ExpectedMembershipRevision: 1, OccurredAt: at}
	if _, err := f.module.RefreshHouseIntent(ctx, refresh); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("re-planned while loose on a tender: %v", err)
	}
	ok(t, 4)(f.module.RecordCargoUnloaded(ctx, api.RecordCargoUnloaded{CommandID: "off-x-t", TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-T",
		ExpectedRevision: 3, LineNo: 1, Packs: 2, Reason: "MISLOADED", Evidence: evidence("off-x-t", at), OccurredAt: at}))
	refresh.CommandID = "refresh-4b"
	ok(t, 2)(f.module.RefreshHouseIntent(ctx, refresh))
}

// 八.7b 4: cartons built again are not re-planned on their earlier unload. All 6 of SH-2's cartons come off its PMC and
// 4 are built on it again: at most 2 are re-planned (a plan of 3 is refused, one of 4 taken in).
func TestCartonsBuiltAgainAreNotReplanned(t *testing.T) {
	ctx := context.Background()
	f := offTheSecondPMC(t, 6)
	at := f.at.Add(5 * time.Hour)
	ok(t, 10)(f.module.RecordCargoLoaded(ctx, f.load("reload-X-B2", "X-B2", 9, "L-2", 4, at)))
	f.ful.replan("SH-2", 3)
	if _, err := f.module.RefreshHouseIntent(ctx, api.RefreshHouseIntent{CommandID: "refresh-3", TenantID: f.tenant, ActorID: "ops-1",
		ConsolidationID: "C-1", ShipmentID: "SH-2", ExpectedMembershipRevision: 1, OccurredAt: at}); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("3 kept while 4 are built again: %v", err)
	}
	f.ful.replan("SH-2", 4)
	ok(t, 2)(f.module.RefreshHouseIntent(ctx, api.RefreshHouseIntent{CommandID: "refresh-4", TenantID: f.tenant, ActorID: "ops-1",
		ConsolidationID: "C-1", ShipmentID: "SH-2", ExpectedMembershipRevision: 1, OccurredAt: at}))
}

// The review of the rework (M3, L8; 八.7b 2): part of what is not loaded is re-planned. 4 of SH-2's 6 cartons are built,
// 2 are not: the house keeps 5 (the 4 built and 1 not), 1 moves. A refresh dated before the house's latest unload is
// refused.
func TestPartOfWhatIsNotLoadedIsReplanned(t *testing.T) {
	ctx := context.Background()
	f := buildUpDay(t, 0)
	f.openBuildUp(t, "X-B2", 2, "")
	ok(t, 3)(f.module.RecordCargoLoaded(ctx, f.load("load-X-B2", "X-B2", 2, "L-2", 4, f.at.Add(at4h))))
	at := f.at.Add(6 * time.Hour)
	f.ful.replan("SH-2", 5)
	ok(t, 2)(f.module.RefreshHouseIntent(ctx, api.RefreshHouseIntent{CommandID: "refresh-5", TenantID: f.tenant, ActorID: "ops-1",
		ConsolidationID: "C-1", ShipmentID: "SH-2", ExpectedMembershipRevision: 1, OccurredAt: at}))
	if m := f.membership(t, "SH-2"); m.Entry.Packs != 5 {
		t.Fatalf("SH-2 keeps 5: %+v", m.Entry)
	}
	g := offTheSecondPMC(t, 2)
	g.ful.replan("SH-2", 4)
	if _, err := g.module.RefreshHouseIntent(ctx, api.RefreshHouseIntent{CommandID: "refresh-early", TenantID: g.tenant, ActorID: "ops-1",
		ConsolidationID: "C-1", ShipmentID: "SH-2", ExpectedMembershipRevision: 1, OccurredAt: g.at.Add(4*time.Hour + 30*time.Minute)}); !errors.Is(err,
		api.ErrRejected) {
		t.Fatalf("a refresh dated before the unload: %v", err)
	}
}

// The review of the rework (H2): past PHY, a house does not leave in a transaction that writes the open weighing of its
// unload after its leaving: the database checks the weighing again at commit.
func TestAHouseDoesNotLeaveBeforeItsWeighingPastPHY(t *testing.T) {
	ctx := context.Background()
	f := twoULDs(t)
	at := f.at.Add(5 * time.Hour)
	ok(t, 8)(f.module.ReopenBuildUp(ctx, api.ReopenBuildUp{CommandID: "reopen-X-B2", TenantID: f.tenant, ActorID: "sup-1", ExecutionID: "X-B2",
		ExpectedRevision: 7, Reason: "SH-2 leaves", OccurredAt: at}))
	err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
		for _, s := range []string{
			`INSERT INTO cargo_phy.reversal_line (tenant_id,execution_id,reversal_no,line_no,packs,gross_weight,reason,evidence_source,evidence_reference,
              evidence_occurred_at,reversed_by,reversed_at,entered_at,weighed_weight) VALUES ($1,'X-B2',1,1,6,300,'MISLOADED','x','x',now(),'ops-1',now(),
              now(),340)`,
			`UPDATE cargo_phy.membership_entry SET end_kind='DETACHED',end_reason='SHUT_OUT',ended_by='ops-1',ended_at=now(),end_entered_at=now()
              WHERE tenant_id=$1 AND shipment_id='SH-2' AND ended_at IS NULL`,
			`INSERT INTO cargo_phy.build_up_unload_weighing (tenant_id,execution_id,reversal_no,expected_g,weighed_g,tolerance_bp,tolerance_floor_kg,
              settings_version,tolerance_g,estimated,variance) SELECT $1,'X-B2',1,300000,340000,200,5,1,6000,l.basis = 'APPORTIONED',true
              FROM cargo_phy.load_line l WHERE l.tenant_id=$1 AND l.execution_id='X-B2' AND l.line_no=1`,
		} {
			if _, err := e.Exec(ctx, s, f.tenant); err != nil {
				return err
			}
		}
		return nil
	})
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code+" "+pgErr.ConstraintName != "23514 membership_entry_off_uld_weighing" {
		t.Fatalf("left with its weighing written after, past PHY: %v", err)
	}
}
