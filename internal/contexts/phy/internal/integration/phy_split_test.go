//go:build integration

package integration

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/phy/api"
)

// V2.127, stage 5: a house split within its consolidation (验收标准 八.7a), PHY's part, on PostgreSQL.

// TestAShipmentIsSplitFromAHouseOnPostgres: 2 of SH-2's cartons come off its PMC and SH-2 is refreshed to 4; the 2 stay
// in C-1 as SH-2B, split from SH-2's entry 1, carrying SH-2's obligation. Refused through PHY: a split from a house not
// refreshed, another obligation's packs, a second split from the same refresh. Refused past PHY (each in a transaction
// that rolls back, before the split): 3 packs for the 2 given up, another obligation's 2 packs, the right ones dated
// before the refresh; then a second split from the refresh and one from a house never refreshed (V2.127's review H1, L3,
// L4; 验收标准 八.6b 1).
func TestAShipmentIsSplitFromAHouseOnPostgres(t *testing.T) {
	ctx := context.Background()
	f := offTheSecondPMC(t, 2)
	at := f.at.Add(6 * time.Hour)
	split := func(command, shipment string) api.AttachSplitHouse {
		return api.AttachSplitHouse{CommandID: command, TenantID: f.tenant, ActorID: "ops-1", ConsolidationID: "C-1", ShipmentID: shipment,
			FromShipmentID: "SH-2", FromEntryNo: 1, OccurredAt: at}
	}
	f.ful.split("SH-2B", "SH-2", 2)
	if _, err := f.module.AttachSplitHouse(ctx, split("split-early", "SH-2B")); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("split from a house not refreshed: %v", err)
	}
	f.ful.replan("SH-2", 4)
	ok(t, 2)(f.module.RefreshHouseIntent(ctx, api.RefreshHouseIntent{CommandID: "refresh-SH-2", TenantID: f.tenant, ActorID: "ops-1",
		ConsolidationID: "C-1", ShipmentID: "SH-2", ExpectedMembershipRevision: 1, OccurredAt: at}))
	f.ful.replan("SH-2X", 2) // its own obligation
	if _, err := f.module.AttachSplitHouse(ctx, split("split-other", "SH-2X")); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("another obligation's packs as the split: %v", err)
	}
	var pgErr *pgconn.PgError
	raw := func(name string, packs int64, obligation, attached string, constraint string) {
		t.Helper()
		err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
			if _, err := e.Exec(ctx, `INSERT INTO cargo_phy.consol_membership (tenant_id,shipment_id,stage) VALUES ($1,'SH-2D','MAIN')`, f.tenant); err != nil {
				return err
			}
			if _, err := e.Exec(ctx, `INSERT INTO cargo_phy.membership_entry (tenant_id,shipment_id,stage,entry_no,consolidation_id,start_kind,ful_revision,
                  plan_version,packs,gross_weight_unit,gross_weight,attached_by,attached_at,entered_at,split_from_shipment_id,split_from_entry_no)
                  VALUES ($1,'SH-2D','MAIN',1,'C-1','ATTACHED',1,1,$2::bigint,'KGM',50*$2::bigint,'ops-1',$3::timestamptz,now(),'SH-2',1)`,
				f.tenant, packs, attached); err != nil {
				return err
			}
			_, err := e.Exec(ctx, `INSERT INTO cargo_phy.membership_entry_part (tenant_id,shipment_id,stage,entry_no,part_no,obligation_id,obligation_version,
                  order_id,packs,package_type,gross_weight) VALUES ($1,'SH-2D','MAIN',1,1,$2,1,'O-1',$3::bigint,'CT',50*$3::bigint)`,
				f.tenant, obligation, packs)
			return err
		})
		if !errors.As(err, &pgErr) || pgErr.Code+" "+pgErr.ConstraintName != constraint {
			t.Fatalf("%s past PHY: %v", name, err)
		}
	}
	after, before := at.Add(time.Minute).Format(time.RFC3339), at.Add(-time.Minute).Format(time.RFC3339)
	raw("3 packs for the 2 given up", 3, "OB-SH-2", after, "23514 membership_entry_closed_split")
	raw("another obligation's 2 packs", 2, "OB-SH-9", after, "23514 membership_entry_closed_split")
	raw("a split dated before the refresh", 2, "OB-SH-2", before, "23514 membership_entry_closed_split")
	ok(t, 1)(f.module.AttachSplitHouse(ctx, split("split-1", "SH-2B")))
	m := f.membership(t, "SH-2B")
	if !m.Live || m.Consolidation.ConsolidationID != "C-1" || m.Entry.Packs != 2 || m.Entry.SplitFromShipmentID != "SH-2" || m.Entry.SplitFromEntryNo != 1 {
		t.Fatalf("SH-2B split from SH-2: %+v", m)
	}
	f.ful.split("SH-2C", "SH-2", 2)
	if _, err := f.module.AttachSplitHouse(ctx, split("split-2", "SH-2C")); err == nil {
		t.Fatal("a second shipment split from the same refresh")
	}
	raw("a second split from the refresh", 2, "OB-SH-2", after, "23505 membership_entry_one_split")
	err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
		for _, s := range []string{`INSERT INTO cargo_phy.consol_membership (tenant_id,shipment_id,stage) VALUES ($1,'SH-1B','MAIN')`,
			`INSERT INTO cargo_phy.membership_entry (tenant_id,shipment_id,stage,entry_no,consolidation_id,start_kind,ful_revision,plan_version,packs,
              gross_weight_unit,gross_weight,attached_by,attached_at,entered_at,split_from_shipment_id,split_from_entry_no)
              VALUES ($1,'SH-1B','MAIN',1,'C-1','ATTACHED',1,1,2,'KGM',100,'ops-1',now(),now(),'SH-1',1)`} {
			if _, err := e.Exec(ctx, s, f.tenant); err != nil {
				return err
			}
		}
		return nil
	})
	if !errors.As(err, &pgErr) || pgErr.Code+" "+pgErr.ConstraintName != "23514 membership_entry_closed_split" {
		t.Fatalf("a split from a house never refreshed, past PHY: %v", err)
	}
}
