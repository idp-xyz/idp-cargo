//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"go.idp.xyz/idp-cargo/internal/contexts/phy/api"
)

// V2.138 (验收标准_阶段5收尾_状况组合.md 二; the owner's seventeenth decision D and twentieth decision) on PostgreSQL: a lot
// of SH-1 receives 6 good cartons, 2 wet ones and 1 damaged and wet; 2 good ones are found wet (in effect, waiting for a
// claim decision); 3 wet ones are recorded dry (waiting for another person's review, then confirmed); the work list shows
// what waits; then the database's rules of phy/000022 by raw writes.
func TestChangesOfConditionOnPostgres(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.create(t, "C-1")
	if _, err := f.module.AttachHouse(ctx, f.attach("attach-0", "C-1", "SH-1", 0)); err != nil {
		t.Fatal(err)
	}
	f.ful.allocate("SH-1", "C-1")
	at := f.at.Add(3 * time.Hour)
	ok(t, 1)(f.module.ReceiveCargo(ctx, f.receive("rcv-1", "L-1", "SH-1", 0, 6, api.ConditionGood, at)))
	ok(t, 2)(f.module.ReceiveCargo(ctx, f.receive("rcv-2", "L-1", "SH-1", 1, 2, "WET", at)))
	ok(t, 3)(f.module.ReceiveCargo(ctx, f.receive("rcv-3", "L-1", "SH-1", 2, 1, "DAMAGED+WET", at)))
	if _, err := f.module.ReceiveCargo(ctx, f.receive("rcv-4", "L-1", "SH-1", 3, 1, "WET+DAMAGED", at)); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("a combination out of order received: %v", err)
	}
	conditions := func(want string) {
		t.Helper()
		if got := fmt.Sprint(f.lot(t, "L-1").Conditions); got != want {
			t.Fatalf("conditions %s, want %s", got, want)
		}
	}
	conditions("[{GOOD 6} {WET 2} {DAMAGED+WET 1}]")

	change := func(id string, revision int64, packs int64, from, to, by string) api.RecordConditionChange {
		return api.RecordConditionChange{CommandID: id, TenantID: f.tenant, ActorID: by, LotID: "L-1", ExpectedRevision: revision, Packs: packs, From: from,
			To: to, FoundAt: "WH-1 aisle 3, at the weekly count", Evidence: evidence(id, at), OccurredAt: at}
	}
	if r := ok(t, 4)(f.module.RecordConditionChange(ctx, change("wet-1", 3, 2, api.ConditionGood, "WET", "wh-1"))); r.ItemNo != 1 {
		t.Fatalf("the first change: %+v", r)
	}
	conditions("[{GOOD 4} {WET 4} {DAMAGED+WET 1}]")
	if r := ok(t, 5)(f.module.RecordConditionChange(ctx, change("dry-1", 4, 3, "WET", api.ConditionGood, "wh-1"))); r.ItemNo != 2 {
		t.Fatalf("the second change: %+v", r)
	}
	conditions("[{GOOD 4} {WET 4} {DAMAGED+WET 1}]") // waiting for its review
	if _, err := f.module.RecordConditionChange(ctx, change("dry-2", 5, 2, "DAMAGED+WET", "DAMAGED", "wh-1")); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("2 damaged and wet cartons of 1: %v", err)
	}
	// the work list: by the shipment and by the consolidation
	for _, q := range []api.ListConditionChangesToSettle{{TenantID: f.tenant, ShipmentID: "SH-1"}, {TenantID: f.tenant, ConsolidationID: "C-1"}} {
		list, err := f.module.ListConditionChangesToSettle(ctx, q)
		if err != nil || len(list) != 2 || list[0].ChangeNo != 1 || list[0].Awaiting != api.AwaitingConditionClaim || list[1].ChangeNo != 2 ||
			list[1].Awaiting != api.AwaitingConditionReview || list[0].LotID != "L-1" || list[0].ShipmentID != "SH-1" {
			t.Fatalf("to settle (%+v): %+v %v", q, list, err)
		}
	}
	review := api.ReviewConditionChange{CommandID: "review-own", TenantID: f.tenant, ActorID: "wh-1", LotID: "L-1", ExpectedRevision: 5, ChangeNo: 2,
		Confirm: true, OccurredAt: at}
	if _, err := f.module.ReviewConditionChange(ctx, review); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("reviewed by the person who recorded it: %v", err)
	}
	review.CommandID, review.ActorID, review.Note = "review-1", "ops-2", "seen dry"
	ok(t, 6)(f.module.ReviewConditionChange(ctx, review))
	conditions("[{GOOD 7} {WET 1} {DAMAGED+WET 1}]")
	ok(t, 7)(f.module.RecordConditionClaim(ctx, api.RecordConditionClaim{CommandID: "claim-1", TenantID: f.tenant, ActorID: "ops-1", LotID: "L-1",
		ExpectedRevision: 6, ChangeNo: 1, Decision: "CLAIM", Reference: "CLM-2026-7", OccurredAt: at}))
	if list, err := f.module.ListConditionChangesToSettle(ctx, api.ListConditionChangesToSettle{TenantID: f.tenant}); err != nil || len(list) != 0 {
		t.Fatalf("settled: %+v %v", list, err)
	}
	l := f.lot(t, "L-1")
	if c := l.ConditionChanges; len(c) != 2 || c[0].State != api.ConditionChangeInEffect || c[0].ClaimDecision != "CLAIM" || c[0].AwaitingClaim ||
		c[1].State != api.ConditionChangeInEffect || c[1].ReviewedBy != "ops-2" || c[1].ReviewNote != "seen dry" || c[1].FoundAt == "" {
		t.Fatalf("the changes read back: %+v", c)
	}
	f.countsAgree(t, "L-1") // V2.139: the domain's count is the database's
	if events := f.outboxCount(t, api.CargoConditionChanged); events != 2 {
		t.Fatalf("CargoConditionChanged.v1: %d", events)
	}

	// the database's rules (phy/000022): one raw write each, then the control, written as PHY writes a change
	insert := func(no int, packs int64, from, to, extra, values string) string {
		return fmt.Sprintf(`INSERT INTO cargo_phy.lot_condition_change (tenant_id,lot_id,change_no,packs,from_condition,to_condition,found_at,
            evidence_source,evidence_reference,evidence_occurred_at,recorded_by,recorded_at,entered_at%s) VALUES ($1,'L-1',%d,%d,'%s','%s','x','WMS','R-1',
            now(),'x',now(),now()%s)`, extra, no, packs, from, to, values)
	}
	f.refused(t, "a combination out of order", "23514", "lot_condition_change_from_condition_check", insert(3, 1, "WET+DAMAGED", "DAMAGED", "", ""))
	f.refused(t, "the same condition", "23514", "lot_condition_change_conditions", insert(3, 1, "WET", "WET", "", ""))
	f.refused(t, "a change out of turn", "23514", "lot_condition_change_order", insert(9, 1, "WET", "DAMAGED+WET", "", ""))
	f.refused(t, "a change written reviewed", "23514", "lot_condition_change_order", insert(3, 1, "WET", "GOOD", ",reviewed_by,reviewed_at,review_entered_at,rejected",
		",'y',now(),now(),false"))
	f.refused(t, "more packs than the combination holds", "23514", "lot_condition_packs", insert(3, 2, "DAMAGED+WET", "DAMAGED+OPENED+WET", "", ""))
	f.refused(t, "a review of a change that needs none", "23514", "lot_condition_change_review",
		`UPDATE cargo_phy.lot_condition_change SET reviewed_by='y',reviewed_at=now(),review_entered_at=now(),rejected=false WHERE tenant_id=$1 AND change_no=1`)
	f.refused(t, "a review by the person who recorded it", "23514", "lot_condition_change_reviewer", insert(3, 1, "WET", "GOOD", "", ""),
		`UPDATE cargo_phy.lot_condition_change SET reviewed_by='x',reviewed_at=now(),review_entered_at=now(),rejected=false WHERE tenant_id=$1 AND change_no=3`)
	f.refused(t, "a rejection with no reason", "23514", "lot_condition_change_review", insert(3, 1, "WET", "GOOD", "", ""),
		`UPDATE cargo_phy.lot_condition_change SET reviewed_by='y',reviewed_at=now(),review_entered_at=now(),rejected=true WHERE tenant_id=$1 AND change_no=3`)
	f.refused(t, "a review written again", "23001", "lot_condition_change_settled_once",
		`UPDATE cargo_phy.lot_condition_change SET reviewed_by='z' WHERE tenant_id=$1 AND change_no=2`)
	f.refused(t, "a claim on a change that adds no anomaly", "23514", "lot_condition_change_claim",
		`UPDATE cargo_phy.lot_condition_change SET claim_decision='NO_CLAIM',claim_note='x',claim_by='y',claim_at=now(),claim_entered_at=now()
            WHERE tenant_id=$1 AND change_no=2`)
	f.refused(t, "a claim on a change waiting for its review", "23514", "lot_condition_change_claim", insert(3, 1, "WET", "DAMAGED", "", ""),
		`UPDATE cargo_phy.lot_condition_change SET claim_decision='NO_CLAIM',claim_note='x',claim_by='y',claim_at=now(),claim_entered_at=now()
            WHERE tenant_id=$1 AND change_no=3`)
	f.refused(t, "a claim with no reference", "23514", "lot_condition_change_claim", insert(3, 1, "GOOD", "OPENED", "", ""),
		`UPDATE cargo_phy.lot_condition_change SET claim_decision='CLAIM',claim_by='y',claim_at=now(),claim_entered_at=now() WHERE tenant_id=$1 AND change_no=3`)
	f.refused(t, "a claim decided again", "23001", "lot_condition_change_settled_once",
		`UPDATE cargo_phy.lot_condition_change SET claim_decision='NO_CLAIM',claim_reference=NULL,claim_note='x' WHERE tenant_id=$1 AND change_no=1`)
	f.refused(t, "a change rewritten", "42501", "", `UPDATE cargo_phy.lot_condition_change SET packs=1 WHERE tenant_id=$1 AND change_no=1`)
	f.refused(t, "a change removed", "42501", "", `DELETE FROM cargo_phy.lot_condition_change WHERE tenant_id=$1`)
	// the V2.138 review, L1: the rules without a raw write before
	f.refused(t, "evidence after the change", "23514", "lot_condition_change_evidence_time",
		`INSERT INTO cargo_phy.lot_condition_change (tenant_id,lot_id,change_no,packs,from_condition,to_condition,found_at,evidence_source,
            evidence_reference,evidence_occurred_at,recorded_by,recorded_at,entered_at) VALUES ($1,'L-1',3,1,'GOOD','OPENED','x','WMS','R-1',
            now() + interval '1 hour','x',now(),now())`)
	// a transfer of a combination the lot does not hold, the lot's packs whole
	f.refused(t, "a transfer of a combination not held", "23514", "lot_condition_packs",
		`INSERT INTO cargo_phy.lot_transfer (tenant_id,lot_id,transfer_no,to_lot_id,to_shipment_id,packs,label_reference,evidence_source,evidence_reference,
            evidence_occurred_at,transferred_by,transferred_at,entered_at,damaged_packs,damaged_condition,package_type,receipt_lines,operation_id)
            VALUES ($1,'L-1',1,'L-1B','SH-1B',1,'LBL-1','WMS','R-1',now(),'x',now(),now(),1,'DAMAGED','CT',3,'OP-RAW')`)
	closeLot := `UPDATE cargo_phy.cargo_lot SET state='CLOSED',closed_by='x',closed_at=now(),closed_entered_at=now(),revision=revision+1
        WHERE tenant_id=$1 AND lot_id='L-1'`
	f.refused(t, "a change of a closed lot", "23514", "lot_condition_change_open_lot", closeLot, insert(3, 1, "GOOD", "OPENED", "", ""))
	f.refused(t, "a confirmation on a closed lot", "23514", "lot_condition_change_open_lot", insert(3, 1, "WET", "GOOD", "", ""), closeLot,
		`UPDATE cargo_phy.lot_condition_change SET reviewed_by='y',reviewed_at=now(),review_entered_at=now(),rejected=false WHERE tenant_id=$1 AND change_no=3`)
	f.refused(t, "a claim before its review", "23514", "lot_condition_change_claim", insert(3, 1, "WET", "DAMAGED", "", ""),
		`UPDATE cargo_phy.lot_condition_change SET reviewed_by='y',reviewed_at=now() + interval '1 hour',review_entered_at=now(),rejected=false
            WHERE tenant_id=$1 AND change_no=3`,
		`UPDATE cargo_phy.lot_condition_change SET claim_decision='NO_CLAIM',claim_note='x',claim_by='y',claim_at=now(),claim_entered_at=now()
            WHERE tenant_id=$1 AND change_no=3`)
	f.refused(t, "a review by the recorder, spaced", "23514", "lot_condition_change_reviewer", insert(3, 1, "WET", "GOOD", "", ""),
		`UPDATE cargo_phy.lot_condition_change SET reviewed_by='x ',reviewed_at=now(),review_entered_at=now(),rejected=false WHERE tenant_id=$1 AND change_no=3`)
	if err := f.rawTx(t, insert(3, 1, "GOOD", "OPENED", "", "")); err != nil {
		t.Fatalf("a change as PHY writes it: %v", err)
	}
	// a confirmation of packs no longer held (the update's own commit check; the re-check, N3): the lot holds 1 damaged and
	// wet carton; change 4 (dried) waits and change 5 takes the carton to DAMAGED+OPENED+WET, both committed; then change 4
	// is confirmed
	// (two transactions, as two commands: a change waiting for its review is recorded of packs the lot could give then,
	// which the database checks too since V2.140)
	if err := errors.Join(f.rawTx(t, insert(4, 1, "DAMAGED+WET", "DAMAGED", "", "")),
		f.rawTx(t, insert(5, 1, "DAMAGED+WET", "DAMAGED+OPENED+WET", "", ""))); err != nil {
		t.Fatalf("changes 4 and 5: %v", err)
	}
	f.refused(t, "a change waiting for its review of packs the lot no longer holds", "23514", "lot_condition_change_free",
		insert(6, 1, "DAMAGED+WET", "DAMAGED", "", ""))
	f.refused(t, "a confirmation of packs no longer held", "23514", "lot_condition_packs",
		`UPDATE cargo_phy.lot_condition_change SET reviewed_by='y',reviewed_at=now(),review_entered_at=now(),rejected=false WHERE tenant_id=$1 AND change_no=4`)
}
