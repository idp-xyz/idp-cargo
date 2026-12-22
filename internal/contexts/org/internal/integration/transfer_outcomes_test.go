//go:build integration

package integration

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"go.idp.xyz/idp-cargo/internal/contexts/org/api"
)

// 验收标准_阶段8_费用余下与后台作业.md 七 (V2.159): the register records DOC's outcomes of its dispatches. SENT and UNKNOWN keep
// the reservation, whose release is then refused; FAILED and EXPIRED release it in the same command; an outcome of a
// dispatch that reserved nothing is refused. The platform lists the reservations held without being sent, oldest first.
// The database keeps the outcomes as written, in order, and refuses a release after SENT or UNKNOWN.
func TestTransferOutcomesOnPostgres(t *testing.T) {
	module, tenant, sql := registerModule(t)
	ctx := context.Background()
	now := time.Now().UTC()
	reserve := func(dispatch string, keys ...string) {
		t.Helper()
		if _, err := module.ReserveContactTransfers(ctx, api.ReserveContactTransfers{CommandID: "r-" + dispatch, TenantID: string(tenant), ActorID: "test-approved",
			DispatchID: dispatch, ContactKeys: keys, OccurredAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	record := func(command, dispatch, outcome string) (api.TransferReceipt, error) {
		return module.RecordContactTransferOutcome(ctx, api.RecordContactTransferOutcome{CommandID: command, TenantID: string(tenant), ActorID: "test-approved",
			DispatchID: dispatch, Outcome: outcome, OccurredAt: now})
	}
	release := func(dispatch string) error {
		_, err := module.ReleaseContactTransfers(ctx, api.ReleaseContactTransfers{CommandID: "rel-" + dispatch, TenantID: string(tenant), ActorID: "test-approved",
			DispatchID: dispatch, OccurredAt: now})
		return err
	}
	get := func(dispatch string) api.ContactTransferOutcome {
		t.Helper()
		v, err := module.GetContactTransferOutcome(ctx, api.GetContactTransferOutcome{TenantID: string(tenant), DispatchID: dispatch})
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	reserve("D-SENT", "ORG:p:a")
	reserve("D-UNK", "ORG:p:b")
	reserve("D-FAIL", "ORG:p:c")
	reserve("D-HELD", "ORG:p:a", "ORG:p:d") // a counted already, d the fourth person

	r, err := record("o-1", "D-SENT", api.TransferSent)
	if err != nil || r.Persons != 4 {
		t.Fatalf("SENT: %+v %v", r, err)
	}
	if again, err := record("o-1", "D-SENT", api.TransferSent); err != nil || again != r {
		t.Fatalf("SENT replayed: %+v %v", again, err)
	}
	if v := get("D-SENT"); v.Outcome != api.TransferSent || v.OutcomeNo != 1 || !v.Held || v.Year == 0 {
		t.Fatalf("D-SENT: %+v", v)
	}
	// the recheck's N1: the same outcome again, under another command id (a retry whose first write elsewhere failed),
	// is done, with no second row
	if _, err = record("o-1-retry", "D-SENT", api.TransferSent); err != nil || get("D-SENT").OutcomeNo != 1 {
		t.Fatalf("SENT again: %v, %+v", err, get("D-SENT"))
	}
	if err = release("D-SENT"); !errors.Is(err, api.ErrDispatchTransferred) || !errors.Is(err, api.ErrRejected) {
		t.Fatalf("a release after SENT: %v", err)
	}
	if _, err = record("o-2", "D-UNK", api.TransferUnknown); err != nil {
		t.Fatal(err)
	}
	if err = release("D-UNK"); !errors.Is(err, api.ErrDispatchTransferred) {
		t.Fatalf("a release after UNKNOWN: %v", err)
	}
	if r, err = record("o-3", "D-UNK", api.TransferFailed); err != nil || r.Persons != 3 {
		t.Fatalf("FAILED after UNKNOWN releases: %+v %v", r, err)
	}
	if v := get("D-UNK"); v.Outcome != api.TransferFailed || v.OutcomeNo != 2 || v.Held {
		t.Fatalf("D-UNK: %+v", v)
	}
	if err = release("D-FAIL"); err != nil {
		t.Fatalf("the client's release before DOC's outcome: %v", err)
	}
	if r, err = record("o-4", "D-FAIL", api.TransferFailed); err != nil || r.Persons != 2 {
		t.Fatalf("FAILED after the client released: %+v %v", r, err)
	}
	if _, err = record("o-5", "D-NONE", api.TransferSent); !errors.Is(err, api.ErrDispatchNotReserved) || !errors.Is(err, api.ErrRejected) {
		t.Fatalf("an outcome of a dispatch never reserved: %v", err)
	}
	if _, err = record("o-6", "D-HELD", "LOST"); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("an outcome not known: %v", err)
	}
	held, err := module.ListHeldContactTransfers(ctx, api.ListHeldContactTransfers{TenantID: string(tenant), EnteredBefore: time.Now().Add(time.Hour)})
	if err != nil || len(held) != 1 || held[0].DispatchID != "D-HELD" || held[0].OutcomeNo != 0 || !held[0].Held {
		t.Fatalf("held, not sent: %+v %v", held, err)
	}
	if held, err = module.ListHeldContactTransfers(ctx, api.ListHeldContactTransfers{TenantID: string(tenant), EnteredBefore: now.Add(-time.Hour)}); err != nil || len(held) != 0 {
		t.Fatalf("held, entered before an hour ago: %+v %v", held, err)
	}
	if r, err = record("o-7", "D-HELD", api.TransferExpired); err != nil || r.Persons != 1 {
		t.Fatalf("EXPIRED releases what only it held (d; a stays with D-SENT): %+v %v", r, err)
	}
	// 七之二 1: the outcomes follow each other; SENT and UNKNOWN only while the reservation is held; the caller's number
	for name, c := range map[string]struct{ dispatch, outcome string }{
		"FAILED after SENT":      {"D-SENT", api.TransferFailed},
		"EXPIRED after SENT":     {"D-SENT", api.TransferExpired},
		"SENT after FAILED":      {"D-UNK", api.TransferSent},
		"SENT after EXPIRED":     {"D-HELD", api.TransferSent},
		"SENT of a released one": {"D-FAIL", api.TransferSent},
	} {
		if _, err = record("o-x-"+name, c.dispatch, c.outcome); !errors.Is(err, api.ErrRejected) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err = record("o-sent-expired", "D-HELD", api.TransferSent); !errors.Is(err, api.ErrReservationReleased) {
		t.Fatalf("SENT after EXPIRED says the reservation was released (the recheck's N3): %v", err)
	}
	if _, err = record("o-8", "D-HELD", api.TransferFailed); err != nil {
		t.Fatalf("FAILED after EXPIRED: %v", err)
	}
	reserve("D-LATE", "ORG:p:e")
	if err = release("D-LATE"); err != nil {
		t.Fatal(err)
	}
	if _, err = record("o-9", "D-LATE", api.TransferUnknown); !errors.Is(err, api.ErrReservationReleased) {
		t.Fatalf("UNKNOWN after the client released: %v", err)
	}
	reserve("D-RACE", "ORG:p:f")
	stale := 0
	if _, err = record("o-10", "D-RACE", api.TransferUnknown); err != nil {
		t.Fatal(err)
	}
	if _, err = module.RecordContactTransferOutcome(ctx, api.RecordContactTransferOutcome{CommandID: "o-11", TenantID: string(tenant), ActorID: "test-approved",
		DispatchID: "D-RACE", Outcome: api.TransferFailed, ExpectedOutcomeNo: &stale, OccurredAt: now}); !errors.Is(err, api.ErrConflict) {
		t.Fatalf("an outcome decided on no outcome, after UNKNOWN: %v", err)
	}
	reserve("D-RAW", "ORG:p:g")

	constraint := func(err error) string {
		var pg *pgconn.PgError
		if errors.As(err, &pg) {
			return pg.Code + " " + pg.ConstraintName
		}
		return ""
	}
	for name, tc := range map[string]struct{ statement, want string }{
		"an outcome changed": {`UPDATE cargo_org.contact_transfer_outcome SET outcome='FAILED' WHERE tenant_id=$T AND dispatch_id='D-SENT'`, "42501 "},
		"an outcome deleted": {`DELETE FROM cargo_org.contact_transfer_outcome WHERE tenant_id=$T`, "42501 "},
		"an outcome out of order": {`INSERT INTO cargo_org.contact_transfer_outcome (tenant_id,dispatch_id,outcome_no,outcome,recorded_by,recorded_at,entered_at)
            VALUES ($T,'D-SENT',3,'FAILED','sql',now(),now())`, "23514 contact_transfer_outcome_next"},
		"an outcome dated before the last": {`INSERT INTO cargo_org.contact_transfer_outcome (tenant_id,dispatch_id,outcome_no,outcome,recorded_by,recorded_at,entered_at)
            VALUES ($T,'D-SENT',2,'FAILED','sql',now() - interval '1 day',now())`, "23514 contact_transfer_outcome_next"},
		"an outcome of no dispatch": {`INSERT INTO cargo_org.contact_transfer_outcome (tenant_id,dispatch_id,outcome_no,outcome,recorded_by,recorded_at,entered_at)
            VALUES ($T,'D-NONE',1,'FAILED','sql',now(),now())`, "23503 contact_transfer_outcome_tenant_id_dispatch_id_fkey"},
		"an outcome not known": {`INSERT INTO cargo_org.contact_transfer_outcome (tenant_id,dispatch_id,outcome_no,outcome,recorded_by,recorded_at,entered_at)
            VALUES ($T,'D-RAW',1,'LOST','sql',now(),now())`, "23514 contact_transfer_outcome_outcome_check"},
		"FAILED after SENT, the register moved on": {`UPDATE cargo_org.contact_transfer_register SET revision=revision+1 WHERE tenant_id=$T;
            INSERT INTO cargo_org.contact_transfer_outcome (tenant_id,dispatch_id,outcome_no,outcome,recorded_by,recorded_at,entered_at)
            VALUES ($T,'D-SENT',2,'FAILED','sql',now(),now())`, "23514 contact_transfer_outcome_follows"},
		"SENT of a released reservation": {`UPDATE cargo_org.contact_transfer_register SET revision=revision+1 WHERE tenant_id=$T;
            INSERT INTO cargo_org.contact_transfer_outcome (tenant_id,dispatch_id,outcome_no,outcome,recorded_by,recorded_at,entered_at)
            VALUES ($T,'D-LATE',1,'SENT','sql',now(),now())`, "23514 contact_transfer_outcome_follows"},
		"an outcome outside the lock": {`INSERT INTO cargo_org.contact_transfer_outcome (tenant_id,dispatch_id,outcome_no,outcome,recorded_by,recorded_at,entered_at)
            VALUES ($T,'D-RAW',1,'SENT','sql',now(),now())`, "23514 contact_transfer_outcome_under_lock"},
		"a release after SENT": {`UPDATE cargo_org.contact_transfer_register SET revision=revision+1 WHERE tenant_id=$T;
            UPDATE cargo_org.contact_transfer_reservation SET released_by='sql',released_at=now(),release_entered_at=now()
            WHERE tenant_id=$T AND dispatch_id='D-SENT'`, "23514 contact_transfer_release_locked"},
	} {
		if got := constraint(sql(tc.statement)); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}
