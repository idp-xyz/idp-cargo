//go:build integration

package integration

import (
	"context"
	"testing"
)

// V2.134 (验收标准_阶段5收尾_低项 一 V2.134 1; the audit of V2.132, SP-C5): an entry marked as written by a refresh after
// the consolidation closed is one only while the consolidation is CLOSED (membership_entry_after_close, 000018). The
// same refresh of a house of an OPEN consolidation, written past PHY, is refused so marked and accepted unmarked.
func TestARefreshMarkedAfterTheCloseNeedsAClosedConsolidation(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.create(t, "C-1")
	if _, err := f.module.AttachHouse(ctx, f.attach("attach", "C-1", "SH-1", 0)); err != nil {
		t.Fatal(err)
	}
	refresh := func(afterClose string) []string {
		return []string{
			`UPDATE cargo_phy.membership_entry SET end_kind='REFRESHED',ended_by='raw-1',ended_at=attached_at,end_entered_at=now(),successor_no=2
              WHERE tenant_id=$1 AND shipment_id='SH-1' AND entry_no=1`,
			`INSERT INTO cargo_phy.membership_entry (tenant_id,shipment_id,stage,entry_no,consolidation_id,start_kind,predecessor_no,ful_revision,
              plan_version,packs,gross_weight_unit,gross_weight,volume_unit,volume,attached_by,attached_at,entered_at,refreshed_after_close)
              SELECT tenant_id,shipment_id,stage,2,consolidation_id,'REFRESHED',1,ful_revision,plan_version,packs,gross_weight_unit,gross_weight,
                volume_unit,volume,'raw-1',attached_at,now(),` + afterClose + ` FROM cargo_phy.membership_entry
              WHERE tenant_id=$1 AND shipment_id='SH-1' AND entry_no=1`,
			`INSERT INTO cargo_phy.membership_entry_part (tenant_id,shipment_id,stage,entry_no,part_no,obligation_id,obligation_version,order_id,packs,
              package_type,gross_weight,volume) SELECT tenant_id,shipment_id,stage,2,part_no,obligation_id,obligation_version,order_id,packs,
              package_type,gross_weight,volume FROM cargo_phy.membership_entry_part WHERE tenant_id=$1 AND shipment_id='SH-1' AND entry_no=1`,
		}
	}
	f.refused(t, "a refresh of an OPEN consolidation's house marked as after its close", "23514", "membership_entry_after_close", refresh("true")...)
	if err := f.rawTx(t, refresh("false")...); err != nil {
		t.Fatalf("the same refresh unmarked: %v", err)
	}
}
