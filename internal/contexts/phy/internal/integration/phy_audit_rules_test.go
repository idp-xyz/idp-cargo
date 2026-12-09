//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/phy/api"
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

// V2.134 (the review of V2.132, L2): an offload the airline reports for a whole ULD, naming no house, is listed for each
// house that was on the ULD when it was handed over; SH-2's 3 cartons came off PMC 1 before the hand-over (moved to PMC 2),
// so PMC 1's offload is SH-1's, not SH-2's.
func TestAnUnnamedOffloadIsTheHousesOnTheULDAtItsHandOver(t *testing.T) {
	ctx := context.Background()
	f := buildUpDay(t, 0) // PMC 1 (X-B1) holds SH-1's 6 cartons
	f.openBuildUp(t, "X-B2", 2, "")
	at := f.at.Add(at4h)
	rev := func(x string) int64 { t.Helper(); return f.execution(t, x).Revision }
	must := func(_ api.Receipt, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(f.module.RecordCargoLoaded(ctx, f.load("load-x1-sh2", "X-B1", rev("X-B1"), "L-2", 3, at)))
	must(f.module.RecordCargoLoaded(ctx, f.load("load-x2-sh2a", "X-B2", rev("X-B2"), "L-2", 3, at)))
	must(f.module.RecordCargoUnloaded(ctx, api.RecordCargoUnloaded{CommandID: "off-x1-sh2", TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-B1",
		ExpectedRevision: rev("X-B1"), LineNo: 2, Packs: 3, Reason: "MISLOADED", GrossWeight: kgm(150), Evidence: evidence("off-x1-sh2", at), OccurredAt: at}))
	must(f.module.RecordCargoLoaded(ctx, f.load("load-x2-sh2b", "X-B2", rev("X-B2"), "L-2", 3, at)))
	for i, x := range []string{"X-B1", "X-B2"} {
		must(f.module.RecordBuildUpULD(ctx, f.recordULD("uld-"+x, x, rev(x), fmt.Sprintf("PMC1234%dMU", 5+i))))
		must(f.module.RecordServiceabilityCheck(ctx, f.checkULD("check-"+x, x, rev(x), true, "")))
		must(f.module.WeighBuildUp(ctx, f.weighULD("weigh-"+x, x, rev(x), 425)))
		must(f.module.CompleteBuildUp(ctx, f.completeULD("complete-"+x, x, rev(x))))
	}
	handed := f.at.Add(5 * time.Hour)
	must(f.module.ConfirmBookingLoadPlan(ctx, f.confirmPlan("confirm-1", handed)))
	for _, x := range []string{"X-B1", "X-B2"} {
		must(f.module.HandOverULD(ctx, f.handOver("hand-"+x, x, rev(x), handed)))
	}
	must(f.module.RecordCarrierLoadEvidence(ctx, f.carrierReport("fsu-ofld", "X-B1", rev("X-B1"), api.CarrierOffloaded, 6, "MU587/02DEC",
		handed.Add(time.Hour))))
	offloads := func(shipment string) (n int) {
		t.Helper()
		open, err := f.module.ListOpenDiscrepancies(ctx, api.ListOpenDiscrepancies{TenantID: f.tenant, ShipmentID: shipment})
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range open {
			if d.ExecutionID == "X-B1" && d.Kind == "OFFLOADED" && d.ShipmentID == "" {
				n++
			}
		}
		return n
	}
	if sh1, sh2 := offloads("SH-1"), offloads("SH-2"); sh1 != 1 || sh2 != 0 {
		t.Fatalf("PMC 1's unnamed offload listed %d times for SH-1 (on it at the hand-over), %d for SH-2 (off it before)", sh1, sh2)
	}
}

// V2.135 (TB-L1): a confirmation's ULD row counts its ULD's effective weighing confirmed not before that weighing's
// acceptance. The PMC re-weighed at 400 kg (275 kg of cargo against 200 expected) and the variance accepted 30 minutes
// later: a second confirmation written past PHY between the two is refused on the PMC's row; dated after the acceptance,
// the row is accepted (and the transaction rolled back).
func TestAConfirmationCountsAReweighingNotBeforeItsAcceptance(t *testing.T) {
	ctx := context.Background()
	f, at := handedOverPMCs(t)
	back := at.Add(time.Hour)
	ok(t, 9)(f.module.RecordCargoUnloaded(ctx, api.RecordCargoUnloaded{CommandID: "back-1", TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-B1",
		ExpectedRevision: 8, LineNo: 1, Packs: 2, Reason: "OFFLOADED_BY_FORWARDER", GrossWeight: kgm(100), Evidence: evidence("back-1", back), OccurredAt: back}))
	weighed := back.Add(time.Hour)
	ok(t, 10)(f.module.RecordULDReweighing(ctx, f.reweigh("rwg-1", "X-B1", 9, 400, weighed)))
	accepted := weighed.Add(30 * time.Minute)
	ok(t, 11)(f.module.AcceptULDReweighing(ctx, api.AcceptULDReweighing{CommandID: "accept-rwg-1", TenantID: f.tenant, ActorID: "sup-1",
		ExecutionID: "X-B1", ExpectedRevision: 10, ReweighingNo: 1, Reason: "the airline's certified scale", OccurredAt: accepted}))
	confirmation := func(when time.Time) []string {
		ts := "'" + when.Format(time.RFC3339Nano) + "'"
		return []string{
			`INSERT INTO cargo_phy.load_plan_confirmation (tenant_id,consolidation_id,booking_id,confirmation_no,capacity_version,allowance_g,uld_g,loose_g,
              pieces,basis,confirmed_by,confirmed_at,entered_at) SELECT tenant_id,consolidation_id,booking_id,2,capacity_version,allowance_g,uld_g,loose_g,
              pieces,basis,confirmed_by,` + ts + `,now() FROM cargo_phy.load_plan_confirmation WHERE tenant_id=$1 AND confirmation_no=1`,
			`INSERT INTO cargo_phy.load_plan_confirmation_line (tenant_id,consolidation_id,booking_id,confirmation_no,line_no,allowance_g,uld_g,loose_g)
              SELECT tenant_id,consolidation_id,booking_id,2,line_no,allowance_g,uld_g,loose_g FROM cargo_phy.load_plan_confirmation_line
              WHERE tenant_id=$1 AND confirmation_no=1`,
			`INSERT INTO cargo_phy.load_plan_confirmation_uld (tenant_id,consolidation_id,booking_id,confirmation_no,execution_id,completion_no,cargo_kg,
              line_no,reweighing_no) SELECT tenant_id,consolidation_id,booking_id,2,execution_id,completion_no,275,line_no,1
              FROM cargo_phy.load_plan_confirmation_uld WHERE tenant_id=$1 AND confirmation_no=1 AND execution_id='X-B1'`,
		}
	}
	f.refused(t, "the PMC's row confirmed before its re-weighing's acceptance", "23514", "load_plan_confirmation_uld_rules",
		confirmation(weighed.Add(15*time.Minute))...)
	errRollback := errors.New("rolled back")
	err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
		for _, s := range confirmation(accepted.Add(15 * time.Minute)) {
			if _, err := e.Exec(ctx, s, f.tenant); err != nil {
				return err
			}
		}
		return errRollback
	})
	if !errors.Is(err, errRollback) {
		t.Fatalf("the PMC's row confirmed after the acceptance: %v", err)
	}
}
