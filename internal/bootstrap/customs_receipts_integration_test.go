//go:build integration

package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	comapi "go.idp.xyz/idp-cargo/internal/contexts/com/api"
	cusapi "go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
)

const airBill = "781-12345675_SHA0000001" // SH-A's bill number on its declaration (the stand-in DOC's HAWB)

// handedOverWorld is the declarations' world with DECL-A prepared, handed over as HO-1 and received by the broker
// (the declaration at revision 4).
func handedOverWorld(t *testing.T) declarationWorld {
	t.Helper()
	w := newDeclarationWorld(t)
	ctx, tenant, m := w.ctx, w.tenant, w.cus
	now := time.Now().UTC()
	if _, err := m.DraftExportDeclaration(ctx, cusapi.DraftExportDeclaration{CommandID: "draft", TenantID: tenant, ActorID: "docs-1", CaseID: "CC-A",
		DeclarationID: "DECL-A", Data: laptops("12000"), OccurredAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.PrepareDeclarationVersion(ctx, cusapi.PrepareDeclarationVersion{CommandID: "prepare", TenantID: tenant, ActorID: "docs-2",
		DeclarationID: "DECL-A", ExpectedRevision: 1, OccurredAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.HandOverDeclaration(ctx, cusapi.HandOverDeclaration{CommandID: "hand", TenantID: tenant, ActorID: "docs-1", DeclarationID: "DECL-A",
		ExpectedRevision: 2, SubmissionID: "HO-1", OccurredAt: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.RecordHandOverOutcome(ctx, cusapi.RecordHandOverOutcome{CommandID: "received", TenantID: tenant, ActorID: "docs-1", SubmissionID: "HO-1",
		ExpectedRevision: 3, Outcome: cusapi.OutcomeAcknowledged, EvidenceRef: "the broker's mail", OccurredAt: now}); err != nil {
		t.Fatal(err)
	}
	return w
}

// receipt is a receipt the broker forwards of HO-1, received now, at customs' time given.
func receipt(command, id, kind string, customs time.Time) cusapi.RecordCustomsReceipt {
	now := time.Now().UTC()
	r := cusapi.RecordCustomsReceipt{CommandID: command, ActorID: "docs-1", CaseID: "CC-A", ReceiptID: id, SubmissionID: "HO-1", Kind: kind,
		Source: cusapi.ReceiptSourceBroker, MessageID: "MSG-" + id, CustomsAt: customs, BillNo: airBill, EvidenceRef: "回执 " + id,
		EvidenceSHA256: strings.Repeat("ef", 32), OccurredAt: now}
	switch kind {
	case cusapi.ReceiptAccepted:
		r.DeclarationNo = "220120261000012345"
	case cusapi.ReceiptRejected:
		r.Reason = "申报要素不全"
	}
	return r
}

// 验收标准_阶段7_报关与舱单.md 六 V2.150 1-6 (and 十一) with the real ORG, RATE, COM, FUL and CUS and a stand-in for
// DOC: receipts of a hand-over, counted once checked; a second person for a release and a hold; the case and its
// declaration released, the release evidence issued, revoked by a later hold or a dispute, issued again; a later
// rejection returning the hand-over; an exporter's case released on customs' document; a case handed over not
// cancelled, a released one taking no new declaration; each database rule written by hand.
func TestCustomsReceiptsV2150(t *testing.T) {
	w := handedOverWorld(t)
	ctx, tenant, m := w.ctx, w.tenant, w.cus
	now := func() time.Time { return time.Now().UTC() }
	record := func(r cusapi.RecordCustomsReceipt) (cusapi.CustomsReceiptResult, error) {
		r.TenantID = tenant
		return m.RecordCustomsReceipt(ctx, r)
	}
	verify := func(command, id, actor string, revision int64) (cusapi.CustomsReceiptResult, error) {
		return m.VerifyCustomsReceipt(ctx, cusapi.VerifyCustomsReceipt{CommandID: command, TenantID: tenant, ActorID: actor, ReceiptID: id,
			ExpectedRevision: revision, OccurredAt: now()})
	}
	refused := func(err error, code string) bool {
		return errors.Is(err, cusapi.ErrRejected) && strings.Contains(err.Error(), code)
	}
	// customs' times follow the hand-over (十二: not before it was sent), in steps of 10µs: the test runs within moments of it
	ho, err := m.GetExportDeclaration(ctx, cusapi.GetExportDeclaration{TenantID: tenant, DeclarationID: "DECL-A"})
	if err != nil {
		t.Fatal(err)
	}
	step := func(n int) time.Time { return ho.HandOvers[0].SentAt.Add(time.Duration(n) * 10 * time.Microsecond) }

	// the acceptance counts at once: the declaration is accepted with its number
	first1 := receipt("rec-1", "REC-1", cusapi.ReceiptAccepted, step(1))
	res, err := record(first1)
	if err != nil || res.Status != cusapi.ReceiptStatusVerified || res.NewRevision != 2 || res.ReleaseStatus != "" {
		t.Fatalf("the acceptance: %+v %v", res, err)
	}
	d, err := m.GetExportDeclaration(ctx, cusapi.GetExportDeclaration{TenantID: tenant, DeclarationID: "DECL-A"})
	if err != nil || d.Status != cusapi.DeclarationStatusAccepted || d.Filing == nil || d.Filing.DeclarationNo != "220120261000012345" || d.Filing.SubmissionID != "HO-1" {
		t.Fatalf("accepted: %+v %v", d, err)
	}
	// the same message again answers the first receipt; the same command too
	again := receipt("rec-1-again", "REC-1B", cusapi.ReceiptAccepted, step(1))
	again.MessageID = "MSG-REC-1"
	if res, err = record(again); err != nil || res.ReceiptID != "REC-1" {
		t.Fatalf("the message recorded again: %+v %v", res, err)
	}
	first := receipt("rec-1", "REC-1", cusapi.ReceiptAccepted, step(1))
	first.CustomsAt, first.OccurredAt = first1.CustomsAt, first1.OccurredAt
	if res, err = record(first); err != nil || res.ReceiptID != "REC-1" || res.Status != cusapi.ReceiptStatusVerified || res.NewRevision != 2 {
		t.Fatalf("the command sent again: %+v %v", res, err)
	}
	// a bill that is not the version's: recorded, not matched
	wrong := receipt("rec-x", "REC-X", cusapi.ReceiptCleared, step(2))
	wrong.BillNo = "781-12345675_SHA0000009"
	if res, err = record(wrong); err != nil || res.Status != cusapi.ReceiptStatusNotMatched {
		t.Fatalf("a bill not matching: %+v %v", res, err)
	}
	if _, err = verify("verify-x", "REC-X", "docs-2", 2); !refused(err, "CUS_NUMBERS_DO_NOT_MATCH") {
		t.Fatalf("verifying a bill not matching: %v", err)
	}
	caseListHolds(t, ctx, m, tenant) // V2.192
	// refusals: a receipt of no hand-over of the case, received before customs' time, an id taken
	if _, err = record(func() cusapi.RecordCustomsReceipt {
		r := receipt("rec-y", "REC-Y", cusapi.ReceiptHeld, step(9))
		r.SubmissionID = "HO-9"
		return r
	}()); !refused(err, "CUS_RECEIPT_SOURCE") {
		t.Fatalf("a receipt of no hand-over: %v", err)
	}
	if _, err = record(receipt("rec-z", "REC-Z", cusapi.ReceiptHeld, time.Now().Add(time.Hour))); !refused(err, "CUS_OUT_OF_ORDER") {
		t.Fatalf("received before customs' time: %v", err)
	}
	taken := receipt("rec-taken", "REC-1", cusapi.ReceiptHeld, step(9))
	taken.MessageID = "MSG-TAKEN"
	if _, err = record(taken); !errors.Is(err, cusapi.ErrConflict) {
		t.Fatalf("a receipt id taken: %v", err)
	}

	// the release waits for a second person; then the case and the declaration are released, the evidence issued
	if res, err = record(receipt("rec-2", "REC-2", cusapi.ReceiptReleased, step(3))); err != nil || res.Status != cusapi.ReceiptStatusPending {
		t.Fatalf("the release recorded: %+v %v", res, err)
	}
	caseListHolds(t, ctx, m, tenant) // V2.192
	if _, err = verify("verify-2-self", "REC-2", "docs-1", 1); !refused(err, "CUS_SECOND_PERSON_REQUIRED") {
		t.Fatalf("the release verified by who recorded it: %v", err)
	}
	if _, err = verify("verify-2-stale", "REC-2", "docs-2", 2); !errors.Is(err, cusapi.ErrConflict) {
		t.Fatalf("a check at a stale revision: %v", err)
	}
	if _, err = verify("verify-9", "REC-9", "docs-2", 1); !errors.Is(err, cusapi.ErrNotFound) {
		t.Fatalf("an unknown receipt: %v", err)
	}
	if res, err = verify("verify-2", "REC-2", "docs-2", 1); err != nil || res.Status != cusapi.ReceiptStatusVerified || res.ReleaseVersion != 1 ||
		res.ReleaseStatus != cusapi.ReleaseReleased {
		t.Fatalf("the release verified: %+v %v", res, err)
	}
	c, err := m.GetCustomsCase(ctx, cusapi.GetCustomsCase{TenantID: tenant, CaseID: "CC-A"})
	if err != nil || c.Status != cusapi.CaseReleased || c.Held {
		t.Fatalf("the case released: %+v %v", c, err)
	}
	rel, err := m.GetCustomsRelease(ctx, cusapi.GetCustomsRelease{TenantID: tenant, ShipmentID: "SH-A"})
	if err != nil || rel.Status != cusapi.ReleaseReleased || rel.Level != cusapi.LevelL1 || len(rel.Versions) != 1 || rel.Versions[0].ReceiptIDs[0] != "REC-2" ||
		rel.Versions[0].Sources[0] != cusapi.ReceiptSourceBroker || rel.Versions[0].DeclarationNumbers[0] != "220120261000012345" {
		t.Fatalf("the release evidence: %+v %v", rel, err)
	}
	caseListHolds(t, ctx, m, tenant) // V2.192
	// a case handed over is not cancelled; a hand-over customs answered is not failed; a declaration drafted and prepared
	// in a released case moves nothing until it is handed over (十二 1)
	if _, err = m.CancelCustomsCase(ctx, cusapi.CancelCustomsCase{CommandID: "cancel", TenantID: tenant, ActorID: "docs-1", CaseID: "CC-A",
		ExpectedRevision: c.Revision, Reason: "x", OccurredAt: now()}); !refused(err, "CUS_CASE_FILED") {
		t.Fatalf("a case with receipts cancelled: %v", err)
	}
	if _, err = m.RecordHandOverOutcome(ctx, cusapi.RecordHandOverOutcome{CommandID: "failed-1", TenantID: tenant, ActorID: "docs-1", SubmissionID: "HO-1",
		ExpectedRevision: 4, Outcome: cusapi.OutcomeFailed, EvidenceRef: "x", Reason: "x", OccurredAt: now()}); !refused(err, "CUS_ANSWERED_BY_CUSTOMS") {
		t.Fatalf("a hand-over customs answered failed: %v", err)
	}
	if _, err = m.DraftExportDeclaration(ctx, cusapi.DraftExportDeclaration{CommandID: "draft-B", TenantID: tenant, ActorID: "docs-1", CaseID: "CC-A",
		DeclarationID: "DECL-B", Data: laptops("12000"), OccurredAt: now()}); err != nil {
		t.Fatal(err)
	}
	if _, err = m.PrepareDeclarationVersion(ctx, cusapi.PrepareDeclarationVersion{CommandID: "prepare-B", TenantID: tenant, ActorID: "docs-2",
		DeclarationID: "DECL-B", ExpectedRevision: 1, OccurredAt: now()}); err != nil {
		t.Fatal(err)
	}
	if c, _ = m.GetCustomsCase(ctx, cusapi.GetCustomsCase{TenantID: tenant, CaseID: "CC-A"}); c.Status != cusapi.CaseReleased {
		t.Fatalf("a declaration not handed over took the release back: %+v", c)
	}

	caseListHolds(t, ctx, m, tenant) // V2.192
	// a later hold takes the release back; a later release gives it again
	if _, err = record(receipt("rec-3", "REC-3", cusapi.ReceiptHeld, step(4))); err != nil {
		t.Fatal(err)
	}
	if res, err = verify("verify-3", "REC-3", "docs-2", 1); err != nil || res.ReleaseVersion != 2 || res.ReleaseStatus != cusapi.ReleaseRevoked {
		t.Fatalf("the hold verified: %+v %v", res, err)
	}
	if c, _ = m.GetCustomsCase(ctx, cusapi.GetCustomsCase{TenantID: tenant, CaseID: "CC-A"}); c.Status != cusapi.CaseInProgress || !c.Held {
		t.Fatalf("held: %+v", c)
	}
	caseListHolds(t, ctx, m, tenant) // V2.192
	if _, err = record(receipt("rec-4", "REC-4", cusapi.ReceiptReleased, step(5))); err != nil {
		t.Fatal(err)
	}
	if res, err = verify("verify-4", "REC-4", "docs-2", 1); err != nil || res.ReleaseVersion != 3 || res.ReleaseStatus != cusapi.ReleaseReleased {
		t.Fatalf("released again: %+v %v", res, err)
	}

	caseListHolds(t, ctx, m, tenant) // V2.192
	// each database rule, written by hand (while the release evidence is in force)
	fixture, err := w.platform.newDB()
	if err != nil {
		t.Fatal(err)
	}
	raw := func(name, want string, statements ...string) {
		t.Helper()
		err := (bento.TenantTransactor{DB: fixture, Tenant: tenant}).WithinTransaction(ctx, func(txCtx context.Context) error {
			e, err := fixture.RequireExecutor(txCtx)
			if err != nil {
				return err
			}
			for _, sql := range statements {
				if _, err = e.Exec(txCtx, sql, tenant); err != nil {
					return err
				}
			}
			return nil
		})
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code+" "+pg.ConstraintName != want {
			t.Errorf("%s: %v, want %q", name, err, want)
		}
	}
	sha := strings.Repeat("ab", 32)
	const rec = `INSERT INTO cargo_cus.customs_receipt (tenant_id,receipt_id,case_id,declaration_id,submission_id,kind,source,message_id,customs_at,
        unified_no,declaration_no,bill_no,evidence_reference,evidence_sha256,reason,recorded_by,received_at,entered_at) VALUES `
	const chk = `INSERT INTO cargo_cus.receipt_check (tenant_id,receipt_id,check_no,outcome,reason,checked_by,checked_at,entered_at) VALUES `
	const ev = `INSERT INTO cargo_cus.release_evidence (tenant_id,shipment_id,version,case_id,status,level,receipt_ids,declaration_numbers,reason,issued_by,
        issued_at,entered_at) VALUES `
	held := func(id string) string {
		return rec + `($1,'` + id + `','CC-A','DECL-A','HO-1','HELD','BROKER','M-` + id + `',now(),NULL,NULL,'` + airBill + `','x','` + sha + `',NULL,'docs-1',now(),now())`
	}
	raw("an acceptance without its number", "23514 customs_receipt_content",
		rec+`($1,'R-X','CC-A','DECL-A','HO-1','ACCEPTED','BROKER','m1',now(),NULL,NULL,'`+airBill+`','x','`+sha+`',NULL,'docs-1',now(),now())`)
	raw("a broker case's receipt of the case alone", "23514 customs_receipt_of_case",
		rec+`($1,'R-X','CC-A',NULL,NULL,'HELD','OFFICIAL_UPLOAD','m1',now(),NULL,NULL,NULL,'x','`+sha+`',NULL,'docs-1',now(),now())`)
	raw("a receipt received before customs' time", "23514 customs_receipt_time",
		rec+`($1,'R-X','CC-A','DECL-A','HO-1','HELD','BROKER','m1',now() + interval '1 hour',NULL,NULL,'`+airBill+`','x','`+sha+`',NULL,'docs-1',now(),now())`)
	raw("customs' time before its hand-over was sent", "23514 customs_receipt_time",
		rec+`($1,'R-X','CC-A','DECL-A','HO-1','HELD','BROKER','m1',now() - interval '3 days',NULL,NULL,'`+airBill+`','x','`+sha+`',NULL,'docs-1',now(),now())`)
	raw("a receipt received before its case opened", "23514 customs_receipt_time",
		rec+`($1,'R-X','CC-A','DECL-A','HO-1','HELD','BROKER','m1',now() - interval '3 days',NULL,NULL,'`+airBill+`','x','`+sha+`',NULL,'docs-1',now() - interval '2 days',now())`)
	raw("a message recorded twice", "23505 customs_receipt_message",
		rec+`($1,'R-X','CC-A','DECL-A','HO-1','HELD','BROKER','MSG-REC-1',now(),NULL,NULL,'`+airBill+`','x','`+sha+`',NULL,'docs-1',now(),now())`)
	raw("a check that skips one", "23514 receipt_check_next", held("R-X"), chk+`($1,'R-X',2,'VERIFIED',NULL,'docs-2',now(),now())`)
	raw("a hold verified by who recorded it", "23514 receipt_check_second_person", held("R-X"), chk+`($1,'R-X',1,'VERIFIED',NULL,'docs-1',now(),now())`)
	raw("numbers not matching found later", "23514 receipt_check_order", held("R-X"), chk+`($1,'R-X',1,'NOT_MATCHED','x','docs-2',now(),now())`)
	raw("a check after a dispute", "23514 receipt_check_order", held("R-X"), chk+`($1,'R-X',1,'DISPUTED','x','docs-2',now(),now())`,
		chk+`($1,'R-X',2,'VERIFIED',NULL,'docs-2',now(),now())`)
	raw("a verification after a verification", "23514 receipt_check_order", chk+`($1,'REC-1',2,'VERIFIED',NULL,'docs-2',now(),now())`)
	raw("a dispute without its reason", "23514 receipt_check_reason", chk+`($1,'REC-1',2,'DISPUTED',NULL,'docs-2',now(),now())`)
	raw("a hand-over returned with no rejection", "23514 submission_outcome_returned",
		`INSERT INTO cargo_cus.submission_outcome (tenant_id,submission_id,outcome_no,outcome,evidence_reference,reason,recorded_by,recorded_at,entered_at)
         VALUES ($1,'HO-1',2,'RETURNED','REC-1',NULL,'docs-1',now(),now())`)
	raw("a hand-over customs answered failed", "23514 submission_outcome_answered",
		`UPDATE cargo_cus.filing_submission SET status='FAILED' WHERE tenant_id=$1 AND submission_id='HO-1'`,
		`INSERT INTO cargo_cus.submission_outcome (tenant_id,submission_id,outcome_no,outcome,evidence_reference,reason,recorded_by,recorded_at,entered_at)
         VALUES ($1,'HO-1',2,'FAILED','x','x','docs-1',now(),now())`)
	raw("a hand-over sent while the release is in force", "23514 filing_submission_release_revoked",
		`INSERT INTO cargo_cus.filing_submission (tenant_id,submission_id,declaration_id,version,broker_party_id,broker_customs_code,capability_version,status,
         pdf_sha256,block_reason,sent_by,sent_at,entered_at) VALUES ($1,'HO-RAW','DECL-B',1,'broker-1','3101980001',1,'SENT','`+sha+`',NULL,'x',now(),now())`)
	raw("a release revoked on nothing", "23514 release_evidence_cause", ev+`($1,'SH-A',4,'CC-A','REVOKED','L1','{}','{}','x','docs-2',now(),now())`)
	raw("a hand-over returned without its outcome", "23514 filing_submission_outcomes",
		`UPDATE cargo_cus.filing_submission SET status='RETURNED' WHERE tenant_id=$1 AND submission_id='HO-1'`)
	raw("a release evidence version that skips one", "23514 release_evidence_next",
		ev+`($1,'SH-A',5,'CC-A','REVOKED','L1','{REC-3}','{}','x','docs-2',now(),now())`)
	raw("released twice in a row", "23514 release_evidence_next", ev+`($1,'SH-A',4,'CC-A','RELEASED','L1','{REC-4}','{}',NULL,'docs-2',now(),now())`)
	raw("a release dated before the last", "23514 release_evidence_next",
		ev+`($1,'SH-A',4,'CC-A','REVOKED','L1','{REC-3}','{}','x','docs-2',now() - interval '1 day',now())`)
	raw("a release at another level", "23514 release_evidence_of_case", ev+`($1,'SH-A',4,'CC-A','REVOKED','L0','{REC-3}','{}','x','docs-2',now(),now())`)
	raw("a release revoked without its reason", "23514 release_evidence_reason", ev+`($1,'SH-A',4,'CC-A','REVOKED','L1','{REC-3}','{}',NULL,'docs-2',now(),now())`)
	raw("a release on a receipt not verified", "23514 release_evidence_basis",
		held("R-X"), ev+`($1,'SH-A',4,'CC-A','REVOKED','L1','{REC-3}','{}','x','docs-2',now(),now())`,
		ev+`($1,'SH-A',5,'CC-A','RELEASED','L1','{R-X}','{}',NULL,'docs-2',now(),now())`)
	raw("a case with receipts cancelled", "23514 customs_case_filed",
		`UPDATE cargo_cus.customs_case SET status='CANCELLED', cancel_reason='x', cancelled_by='x', cancelled_at=now(), revision=revision+1, updated_at=now()
         WHERE tenant_id=$1 AND case_id='CC-A'`)
	raw("a receipt changed", "42501 ", `UPDATE cargo_cus.customs_receipt SET reason='x' WHERE tenant_id=$1`)
	raw("a check removed", "42501 ", `DELETE FROM cargo_cus.receipt_check WHERE tenant_id=$1`)
	raw("a release version changed", "42501 ", `UPDATE cargo_cus.release_evidence SET reason='x' WHERE tenant_id=$1`)

	// DECL-B handed over: the release is revoked in the same transaction; that hand-over failed: released again (十二 1)
	if _, err = m.HandOverDeclaration(ctx, cusapi.HandOverDeclaration{CommandID: "hand-B", TenantID: tenant, ActorID: "docs-1", DeclarationID: "DECL-B",
		ExpectedRevision: 2, SubmissionID: "HO-B1", OccurredAt: now()}); err != nil {
		t.Fatal(err)
	}
	rel, _ = m.GetCustomsRelease(ctx, cusapi.GetCustomsRelease{TenantID: tenant, ShipmentID: "SH-A"})
	if rel.Status != cusapi.ReleaseRevoked || rel.Version != 4 || rel.Versions[3].SubmissionID != "HO-B1" || !strings.Contains(rel.Versions[3].Reason, "DECL-B") {
		t.Fatalf("revoked by the hand-over: %+v", rel)
	}
	caseListHolds(t, ctx, m, tenant) // V2.192
	if _, err = m.RecordHandOverOutcome(ctx, cusapi.RecordHandOverOutcome{CommandID: "failed-B", TenantID: tenant, ActorID: "docs-1", SubmissionID: "HO-B1",
		ExpectedRevision: 3, Outcome: cusapi.OutcomeFailed, EvidenceRef: "the broker's portal", Reason: "refused by the broker's system", OccurredAt: now()}); err != nil {
		t.Fatal(err)
	}
	if rel, _ = m.GetCustomsRelease(ctx, cusapi.GetCustomsRelease{TenantID: tenant, ShipmentID: "SH-A"}); rel.Status != cusapi.ReleaseReleased || rel.Version != 5 ||
		rel.Versions[4].ReceiptIDs[0] != "REC-4" {
		t.Fatalf("released again once the hand-over failed: %+v", rel)
	}
	caseListHolds(t, ctx, m, tenant) // V2.192
	// the release disputed: revoked; a later rejection returns the hand-over, the declaration takes its next version
	if res, err = m.DisputeCustomsReceipt(ctx, cusapi.DisputeCustomsReceipt{CommandID: "dispute-4", TenantID: tenant, ActorID: "docs-3", ReceiptID: "REC-4",
		ExpectedRevision: 2, Reason: "the slip is of another declaration", OccurredAt: now()}); err != nil || res.Status != cusapi.ReceiptStatusDisputed ||
		res.ReleaseVersion != 6 || res.ReleaseStatus != cusapi.ReleaseRevoked {
		t.Fatalf("the release disputed: %+v %v", res, err)
	}
	caseListHolds(t, ctx, m, tenant) // V2.192
	if res, err = record(receipt("rec-5", "REC-5", cusapi.ReceiptRejected, step(6))); err != nil || res.Status != cusapi.ReceiptStatusVerified {
		t.Fatalf("the rejection: %+v %v", res, err)
	}
	d, _ = m.GetExportDeclaration(ctx, cusapi.GetExportDeclaration{TenantID: tenant, DeclarationID: "DECL-A"})
	if d.Status != cusapi.DeclarationStatusRejected || d.HandOvers[0].Status != cusapi.SubmissionReturned || d.Revision != 5 ||
		d.HandOvers[0].Outcomes[1].EvidenceRef != "REC-5" {
		t.Fatalf("returned: %+v", d)
	}
	if _, err = m.DisputeCustomsReceipt(ctx, cusapi.DisputeCustomsReceipt{CommandID: "dispute-5", TenantID: tenant, ActorID: "docs-3", ReceiptID: "REC-5",
		ExpectedRevision: 2, Reason: "not ours", OccurredAt: now()}); !refused(err, "CUS_RECEIPT_ACTED_ON") {
		t.Fatalf("the rejection that returned the hand-over disputed: %v", err)
	}
	raw("the rejection that returned the hand-over disputed", "23514 receipt_check_returned", chk+`($1,'REC-5',2,'DISPUTED','x','docs-2',now(),now())`)
	caseListHolds(t, ctx, m, tenant) // V2.192
	if _, err = m.HandOverDeclaration(ctx, cusapi.HandOverDeclaration{CommandID: "hand-again", TenantID: tenant, ActorID: "docs-1", DeclarationID: "DECL-A",
		ExpectedRevision: 5, SubmissionID: "HO-2", OccurredAt: now()}); !refused(err, "CUS_VERSION_RETURNED") {
		t.Fatalf("the returned version handed over again: %v", err)
	}
	raw("the returned version handed over again", "23514 filing_submission_not_returned",
		`INSERT INTO cargo_cus.filing_submission (tenant_id,submission_id,declaration_id,version,broker_party_id,broker_customs_code,capability_version,status,
         pdf_sha256,block_reason,sent_by,sent_at,entered_at) VALUES ($1,'HO-RAW','DECL-A',1,'broker-1','3101980001',1,'SENT','`+sha+`',NULL,'x',now(),now())`)
	if _, err = m.SaveDeclarationDraft(ctx, cusapi.SaveDeclarationDraft{CommandID: "next", TenantID: tenant, ActorID: "docs-1", DeclarationID: "DECL-A",
		ExpectedRevision: 5, Data: laptops("12000"), Reason: "customs rejected it: 申报要素不全", OccurredAt: now()}); err != nil {
		t.Fatalf("the next version after the rejection: %v", err)
	}
	list, err := m.ListCustomsReceipts(ctx, cusapi.ListCustomsReceipts{TenantID: tenant, CaseID: "CC-A"})
	if err != nil || len(list.Receipts) != 6 || list.ReleaseNow.Status != cusapi.ReleaseRevoked || len(list.ReleaseNow.Versions) != 6 {
		t.Fatalf("the case's receipts: %d %+v %v", len(list.Receipts), list.ReleaseNow, err)
	}

	// an exporter's case: released on customs' document, uploaded and verified by a second person
	w.contexts.planAir(t, "party-b", "B")
	if _, err = w.com.SetOrderExportCustoms(ctx, comapi.SetOrderExportCustoms{CommandID: "ec-B", TenantID: tenant, ActorID: "cs-1", OrderID: "O-B",
		ExpectedRevision: 3, Arrangement: comapi.CustomsByExporter, OccurredAt: now()}); err != nil {
		t.Fatal(err)
	}
	if _, err = m.OpenCustomsCase(ctx, cusapi.OpenCustomsCase{CommandID: "open-B", TenantID: tenant, ActorID: "docs-1", CaseID: "CC-B", ShipmentID: "SH-B",
		ExporterPartyID: "exporter", OccurredAt: now()}); err != nil {
		t.Fatal(err)
	}
	slip := cusapi.RecordCustomsReceipt{CommandID: "slip", ActorID: "docs-1", CaseID: "CC-B", ReceiptID: "REC-B1", Kind: cusapi.ReceiptReleased,
		Source: cusapi.ReceiptSourceOfficialUpload, MessageID: "放行通知书-1", CustomsAt: now().Add(-time.Minute), DeclarationNo: "220120261000054321",
		EvidenceRef: "放行通知书.pdf", EvidenceSHA256: sha, OccurredAt: now()}
	broker := slip
	broker.CommandID, broker.ReceiptID, broker.Source, broker.BillNo = "slip-broker", "REC-B0", cusapi.ReceiptSourceBroker, airBill
	if _, err = record(broker); !refused(err, "CUS_RECEIPT_SOURCE") {
		t.Fatalf("a broker's receipt of an exporter's case: %v", err)
	}
	if res, err = record(slip); err != nil || res.Status != cusapi.ReceiptStatusPending {
		t.Fatalf("the slip: %+v %v", res, err)
	}
	if res, err = verify("verify-B1", "REC-B1", "docs-2", 1); err != nil || res.ReleaseStatus != cusapi.ReleaseReleased {
		t.Fatalf("the slip verified: %+v %v", res, err)
	}
	if rel, err = m.GetCustomsRelease(ctx, cusapi.GetCustomsRelease{TenantID: tenant, ShipmentID: "SH-B"}); err != nil || rel.Level != cusapi.LevelL0 ||
		rel.Versions[0].Sources[0] != cusapi.ReceiptSourceOfficialUpload {
		t.Fatalf("SH-B's release: %+v %v", rel, err)
	}
	caseListHolds(t, ctx, m, tenant) // V2.192
	raw("a broker's receipt of an exporter's case", "23514 customs_receipt_of_case",
		rec+`($1,'R-X','CC-B',NULL,NULL,'HELD','CARRIER','m1',now(),NULL,NULL,'x','x','`+sha+`',NULL,'docs-1',now(),now())`)
	raw("customs' document of an exporter's case without its number", "23514 customs_receipt_of_case",
		rec+`($1,'R-X','CC-B',NULL,NULL,'CLEARED','OFFICIAL_UPLOAD','m1',now(),NULL,NULL,NULL,'x','`+sha+`',NULL,'docs-1',now(),now())`)
	raw("customs' document verified by who uploaded it", "23514 receipt_check_second_person",
		rec+`($1,'R-X','CC-B',NULL,NULL,'CLEARED','OFFICIAL_UPLOAD','m1',now(),NULL,'220120261000054321',NULL,'x','`+sha+`',NULL,'docs-1',now(),now())`,
		chk+`($1,'R-X',1,'VERIFIED',NULL,'docs-1',now(),now())`)
	raw("a declaration named without its hand-over", "23514 customs_receipt_content",
		rec+`($1,'R-X','CC-B','DECL-A',NULL,'CLEARED','OFFICIAL_UPLOAD','m1',now(),NULL,'220120261000054321',NULL,'x','`+sha+`',NULL,'docs-1',now(),now())`)
	raw("the customer's word checked", "23514 receipt_check_order",
		rec+`($1,'R-X','CC-B',NULL,NULL,'CLEARED','CUSTOMER','m1',now(),NULL,NULL,NULL,NULL,NULL,NULL,'docs-1',now(),now())`,
		chk+`($1,'R-X',1,'VERIFIED',NULL,'docs-2',now(),now())`)

	if dsn := os.Getenv("IDP_CARGO_MIGRATOR_DSN"); dsn != "" {
		conn, err := pgx.Connect(ctx, dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close(ctx)
		for change, want := range map[string]string{
			`UPDATE cargo_cus.customs_receipt SET reason='x' WHERE tenant_id=$1`:  "cus_immutable",
			`DELETE FROM cargo_cus.receipt_check WHERE tenant_id=$1`:              "cus_immutable",
			`UPDATE cargo_cus.release_evidence SET reason='x' WHERE tenant_id=$1`: "cus_immutable",
		} {
			tx, err := conn.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = tx.Exec(ctx, `SELECT set_config('app.tenant_id',$1,true)`, tenant); err == nil {
				_, err = tx.Exec(ctx, change, tenant)
			}
			_ = tx.Rollback(ctx)
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.ConstraintName != want {
				t.Errorf("the migrator's %q: %v, want %s", change[:50], err, want)
			}
		}
	} else {
		t.Error("IDP_CARGO_MIGRATOR_DSN is not set: the triggers behind the grants are not tested")
	}
}

// V2.150: checks of one receipt racing, and a receipt racing the case's cancellation: one wins, the others conflict or
// are refused, never a fault; the release evidence has one version.
func TestCustomsReceiptRacesV2150(t *testing.T) {
	w := handedOverWorld(t)
	ctx, tenant, m := w.ctx, w.tenant, w.cus
	now := func() time.Time { return time.Now().UTC() }
	ho, err := m.GetExportDeclaration(ctx, cusapi.GetExportDeclaration{TenantID: tenant, DeclarationID: "DECL-A"})
	if err != nil {
		t.Fatal(err)
	}
	r := receipt("rec-1", "REC-1", cusapi.ReceiptReleased, ho.HandOvers[0].SentAt.Add(10*time.Microsecond))
	r.TenantID = tenant
	if _, err := m.RecordCustomsReceipt(ctx, r); err != nil {
		t.Fatal(err)
	}
	const n = 6
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = m.VerifyCustomsReceipt(ctx, cusapi.VerifyCustomsReceipt{CommandID: fmt.Sprintf("verify-%d", i), TenantID: tenant,
				ActorID: fmt.Sprintf("docs-%d", i+2), ReceiptID: "REC-1", ExpectedRevision: 1, OccurredAt: now()})
		}()
	}
	wg.Wait()
	verified := 0
	for i, err := range errs {
		switch {
		case err == nil:
			verified++
		case !errors.Is(err, cusapi.ErrConflict):
			t.Fatalf("verification %d: %v", i, err)
		}
	}
	rel, err := m.GetCustomsRelease(ctx, cusapi.GetCustomsRelease{TenantID: tenant, ShipmentID: "SH-A"})
	if verified != 1 || err != nil || len(rel.Versions) != 1 || rel.Status != cusapi.ReleaseReleased {
		t.Fatalf("%d verified: %+v %v", verified, rel, err)
	}
	// the same message recorded at once by several: one receipt
	errs = make([]error, n)
	ids := make([]string, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := receipt(fmt.Sprintf("held-%d", i), fmt.Sprintf("REC-H%d", i), cusapi.ReceiptHeld, ho.HandOvers[0].SentAt.Add(20*time.Microsecond))
			r.TenantID, r.MessageID = tenant, "MSG-HOLD"
			var res cusapi.CustomsReceiptResult
			res, errs[i] = m.RecordCustomsReceipt(ctx, r)
			ids[i] = res.ReceiptID
		}()
	}
	wg.Wait()
	first := ""
	for i, err := range errs {
		switch {
		case err == nil && (first == "" || ids[i] == first):
			first = ids[i]
		case err == nil:
			t.Fatalf("the message recorded as %s and %s", first, ids[i])
		case !errors.Is(err, cusapi.ErrConflict):
			t.Fatalf("record %d: %v", i, err)
		}
	}
	list, err := m.ListCustomsReceipts(ctx, cusapi.ListCustomsReceipts{TenantID: tenant, CaseID: "CC-A"})
	if err != nil || len(list.Receipts) != 2 {
		t.Fatalf("receipts: %d %v", len(list.Receipts), err)
	}
}
