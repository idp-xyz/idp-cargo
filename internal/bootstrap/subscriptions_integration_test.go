//go:build integration

package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	eventing "go.idp.xyz/idp-bento-go/eventing"
	airapi "go.idp.xyz/idp-cargo/internal/contexts/air/api"
	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	seaapi "go.idp.xyz/idp-cargo/internal/contexts/sea/api"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
)

// 验收标准_阶段8 六 (V2.158): the sea world's H01 bill drafted on the voyage's first facts. The boxes on board and the
// facts finalized again, the worker refreshes the draft from them, once (DOC's TestAnApprovedBillOutlivesFactsThatLeaveItAsItWas
// covers facts that leave the bill as it was, 六之二 3). A FUL event of a house on a final voyage is handled with nothing
// to do. The inbox keeps each DONE.
func TestEventSubscriptionsV2158(t *testing.T) {
	p := openPlatform(t)
	cfg := APIConfig{TokenKey: []byte("api-test-key-of-thirty-two-bytes!!"), TokenIssuer: "idp-cargo-test", TokenAudience: "idp-cargo-api",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), MarginFloorBP: 2000}
	h, err := p.API(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	worker, err := p.CaseWorker(slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	m, err := p.contexts(margins{})
	if err != nil {
		t.Fatal(err)
	}
	tenant := uniqueTenant("subscriptions-")
	reader := identity.WithPrincipal(context.Background(), identity.Principal{TenantID: tenant, ActorID: "reader", Permissions: []string{"doc:Read", "sea:Read"}})
	finalized := func(id string) eventing.Envelope {
		payload, _ := json.Marshal(map[string]string{"subject_id": "OM-1"})
		return eventing.Envelope{ID: eventing.EventID(id), Source: seaapi.Source, Type: seaapi.OceanDocFactsFinalized, Scope: tenant, Payload: payload}
	}
	draft := func(w *Walk) docapi.DocumentVersion {
		v, err := m.doc.GetDocumentVersion(reader, docapi.GetDocumentVersion{TenantID: tenant, DocumentID: "DOC-HBL-H01"})
		if err != nil {
			w.fail(fmt.Errorf("H01's bill: %w", err))
		}
		return v
	}
	var out strings.Builder
	if err := (Stage4Walk{Name: "subscriptions", run: func(w *Walk) {
		w.twoBoxes(nil)
		ops, docs := w.as("otto", "ops"), w.as("dora", "docs")
		w.post(ops, "/v1/ocean-movements/OM-1/finalize-doc-facts", "GET /v1/ocean-movements/OM-1", M{"occurred_at": w.hours(20)})
		w.post(docs, "/v1/issuance-authorities", "", M{"authority_id": "AUTH-HBL", "legal_entity_id": "LE", "kind": "HBL", "issue_place": "CNSHG",
			"qualification": "HBL authority", "validity": M{"from": w.hours(0), "until": nil}, "evidence_ref": "contracts/AUTH-HBL", "occurred_at": w.hours(20)})
		w.post(docs, "/v1/documents", "", M{"document_id": "DOC-HBL-H01", "kind": "HBL", "movement_id": "OM-1", "shipment_id": "SH-H01",
			"payment_indicator": "PREPAID", "release": "EXPRESS", "occurred_at": w.hours(20)})
		w.loadOnBoard("CV-1", 30)
		w.loadOnBoard("CV-2", 31)
		w.post(ops, "/v1/ocean-movements/OM-1/finalize-doc-facts", "GET /v1/ocean-movements/OM-1", M{"occurred_at": w.hours(32)})
		v := draft(w)
		w.check("草稿还读航次第 1 版资料", v.Version == 1 && v.Doc.Source.Version == 1, "%d %d", v.Version, v.Doc.Source.Version)
		worker.now = func() time.Time { return w.At.Add(32*time.Hour + 30*time.Minute) } // the walk's business time
		w.check("后台程序按第 2 版刷新草稿", worker.subscribe(context.Background(), finalized("E-FIN-2")) == nil, "")
		v = draft(w)
		w.check("草稿第 2 版读航次第 2 版", v.Version == 2 && v.Doc.Source.Version == 2, "%d %d", v.Version, v.Doc.Source.Version)
		w.check("同一事件再投不再刷新", worker.subscribe(context.Background(), finalized("E-FIN-2")) == nil && draft(w).Version == 2, "")

	}}).Run(srv.URL, tenant, cfg, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}

	evidence, _ := json.Marshal(map[string]string{"subject_id": "SH-H02"})
	if err = worker.subscribe(context.Background(), eventing.Envelope{ID: "E-EV-1", Source: fulapi.Source, Type: fulapi.ShipmentLoadEvidenceRecorded,
		Scope: tenant, Payload: evidence}); err != nil {
		t.Fatal(err)
	}
	var rows []string
	if err = inboxRows(p, tenant, &rows); err != nil {
		t.Fatal(err)
	}
	want := "doc.draft E-FIN-2 OM-1 DONE 1,transport.house-facts E-EV-1 SH-H02 DONE 1" // the load evidence is not the house intent's
	if strings.Join(rows, ",") != want {
		t.Fatalf("the inbox: %v, want %s", rows, want)
	}
}

// V2.190 (验收标准_阶段11_界面.md 二十一之二): two houses under one MAWB, the worker following HA1's evidence of hour 22 before
// HA2's of hour 21: the movement's last change stays at hour 22, not the worker's clock, and a one-step operation asked
// at hour 22 goes on with it.
func TestAFollowerDoesNotDateTheMovementAsTheWorkersClock(t *testing.T) {
	p := openPlatform(t)
	cfg := APIConfig{TokenKey: []byte("api-test-key-of-thirty-two-bytes!!"), TokenIssuer: "idp-cargo-test", TokenAudience: "idp-cargo-api",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), MarginFloorBP: 2000}
	h, err := p.API(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	worker, err := p.CaseWorker(slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	m, err := p.contexts(margins{})
	if err != nil {
		t.Fatal(err)
	}
	tenant := uniqueTenant("followers-")
	reader := identity.WithPrincipal(context.Background(), identity.Principal{TenantID: tenant, ActorID: "reader", Permissions: []string{"air:Read"}})
	var out strings.Builder
	if err := (Stage4Walk{Name: "followers", run: func(w *Walk) {
		w.airWorld(false, airHouses[0], airHouses[1])
		w.tender("C-A1", "X-1", []string{"L-HA1", "L-HA2"}, 18)
		w.fulTakes("HA2", 21)
		w.fulTakes("HA1", 22)
		at := func(hour int) time.Time { return w.At.Add(time.Duration(hour) * time.Hour) }
		follow := func(shipment string, hour int) time.Time {
			e := fulEvent("E-"+shipment, fulapi.ShipmentLoadEvidenceRecorded, shipment)
			e.Scope, e.OccurredAt = tenant, at(hour)
			if err := worker.subscribe(context.Background(), e); err != nil {
				w.fail(err)
			}
			mv, err := m.air.GetAirMovement(reader, airapi.GetAirMovement{TenantID: tenant, MovementID: "AM-1"})
			if err != nil {
				w.fail(err)
			}
			return mv.LastChangeAt
		}
		last := follow("HA1", 22)
		w.check("HA1 的计量按它的时间记进 AM-1", last.Equal(at(22)), "%s, want %s", last, at(22))
		last = follow("HA2", 21)
		w.check("HA2 早一小时的计量按 AM-1 的最后变更时间记，不按后台程序的钟", last.Equal(at(22)), "%s, want %s", last, at(22))
		held := 0
		for _, id := range []string{"HA1", "HA2"} {
			if v := houseOf(w.get(w.as("otto", "ops"), "/v1/air-movements/AM-1"), id); number(v, "entry_no") > 2 {
				held++
			}
		}
		w.check("两票都换成了新的计量", held == 2, "%d", held)
	}}).Run(srv.URL, tenant, cfg, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
}

func inboxRows(p *Platform, tenant string, rows *[]string) error {
	db, err := p.newDB()
	if err != nil {
		return err
	}
	return (bento.TenantTransactor{DB: db, Tenant: tenant}).WithinTransaction(context.Background(), func(txCtx context.Context) error {
		e, err := db.RequireExecutor(txCtx)
		if err != nil {
			return err
		}
		r, err := e.Query(txCtx, `SELECT subscriber || ' ' || event_id || ' ' || subject_id || ' ' || status || ' ' || attempts FROM cargo_platform.inbox
            WHERE tenant_id=$1 ORDER BY subscriber, event_id`, tenant)
		if err != nil {
			return err
		}
		defer r.Close()
		for r.Next() {
			var s string
			if err = r.Scan(&s); err != nil {
				return err
			}
			*rows = append(*rows, s)
		}
		return r.Err()
	})
}

// 六之二 1 and 5: the store's failures: listed for the to-dos by subscriber, due to be tried again after their back-off,
// done when tried again with success.
func TestInboxStoreV2158(t *testing.T) {
	p := openPlatform(t)
	ctx := context.Background()
	tenant := uniqueTenant("inbox-store-")
	db, err := p.newDB()
	if err != nil {
		t.Fatal(err)
	}
	s := InboxStore{DB: db}
	at := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	if err = s.Record(ctx, tenant, "doc.draft", "E-1", seaapi.Source, seaapi.OceanDocFactsFinalized, "OM-1", errors.New("DOC refused"), at); err != nil {
		t.Fatal(err)
	}
	if err = s.Record(ctx, tenant, "phy.house-intent", "E-2", fulapi.Source, fulapi.ShipmentPlanAmended, "SH-1", nil, at); err != nil {
		t.Fatal(err)
	}
	if done, err := s.Done(ctx, tenant, "phy.house-intent", "E-2"); !done || err != nil {
		t.Fatalf("done: %v %v", done, err)
	}
	failed, err := s.Failed(ctx, tenant, []string{"doc.draft"}, 50)
	if err != nil || len(failed) != 1 || failed[0].SubjectID != "OM-1" || failed[0].LastError != "DOC refused" || failed[0].Attempts != 1 {
		t.Fatalf("the failures: %+v %v", failed, err)
	}
	if other, err := s.Failed(ctx, tenant, []string{"phy.house-intent"}, 50); err != nil || len(other) != 0 {
		t.Fatalf("another subscriber's: %+v %v", other, err)
	}
	if due, err := s.Due(ctx, tenant, at.Add(59*time.Second), 50); err != nil || len(due) != 0 {
		t.Fatalf("due within its minute: %+v %v", due, err)
	}
	if due, err := s.Due(ctx, tenant, at.Add(time.Minute), 50); err != nil || len(due) != 1 {
		t.Fatalf("due after its minute: %+v %v", due, err)
	}
	if err = s.Record(ctx, tenant, "doc.draft", "E-1", seaapi.Source, seaapi.OceanDocFactsFinalized, "OM-1", errors.New("DOC refused again"), at.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if due, err := s.Due(ctx, tenant, at.Add(2*time.Minute+59*time.Second), 50); err != nil || len(due) != 0 {
		t.Fatalf("the second wait is two minutes: %+v %v", due, err)
	}
	if err = s.Record(ctx, tenant, "doc.draft", "E-1", seaapi.Source, seaapi.OceanDocFactsFinalized, "OM-1", nil, at.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if failed, err = s.Failed(ctx, tenant, []string{"doc.draft"}, 50); err != nil || len(failed) != 0 {
		t.Fatalf("done on the third attempt: %+v %v", failed, err)
	}
	if err = s.Record(ctx, tenant, "phy.house-intent", "E-2", fulapi.Source, fulapi.ShipmentPlanAmended, "SH-1", errors.New("late"), at); err != nil {
		t.Fatalf("a DONE row is left as it is: %v", err)
	}
	var rows []string
	if err = inboxRows(p, tenant, &rows); err != nil || strings.Join(rows, ",") != "doc.draft E-1 OM-1 DONE 3,phy.house-intent E-2 SH-1 DONE 1" {
		t.Fatalf("the inbox: %v %v", rows, err)
	}
}

// 六 6 and 六之二 8: each rule of the inbox, written by hand on the application role; what the migrator may not do.
func TestInboxDatabaseRulesV2158(t *testing.T) {
	p := openPlatform(t)
	ctx := context.Background()
	tenant := uniqueTenant("inbox-")
	db, err := p.newDB()
	if err != nil {
		t.Fatal(err)
	}
	raw := func(name, want string, statements ...string) {
		t.Helper()
		err := (bento.TenantTransactor{DB: db, Tenant: tenant}).WithinTransaction(ctx, func(txCtx context.Context) error {
			e, err := db.RequireExecutor(txCtx)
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
		switch {
		case want == "":
			if err != nil {
				t.Errorf("%s: %v, want it allowed", name, err)
			}
		case !errors.As(err, &pg) || pg.Code+" "+pg.ConstraintName != want:
			t.Errorf("%s: %v, want %q", name, err, want)
		}
	}
	row := func(subscriber, status, errText string) string {
		return `INSERT INTO cargo_platform.inbox (tenant_id,subscriber,event_id,source,event_type,subject_id,status,attempts,last_error,first_at,last_at)
          VALUES ($1,'` + subscriber + `','E-1','idp-cargo.ful','ShipmentPlanAmended.v1','SH-1','` + status + `',1,` + errText + `,now(),now())`
	}
	const update = `UPDATE cargo_platform.inbox SET `
	raw("the same subscriber and event twice", "23505 inbox_pkey", row("a.sub", "DONE", "NULL"), row("a.sub", "DONE", "NULL"))
	raw("a failure without its error", "23514 inbox_error", row("a.sub", "FAILED", "NULL"))
	raw("a failure tried again with success", "", strings.Replace(row("a.sub", "FAILED", "'x'"), "'E-1'", "'E-OK'", 1),
		update+`status='DONE', attempts=2, last_error=NULL, last_at=now() + interval '1 minute' WHERE tenant_id=$1 AND event_id='E-OK'`)
	raw("a DONE row tried again", "23514 inbox_change", row("a.sub", "DONE", "NULL"),
		update+`status='FAILED', attempts=2, last_error='x' WHERE tenant_id=$1 AND event_id='E-1'`)
	raw("attempts not by one", "23514 inbox_change", row("a.sub", "FAILED", "'x'"), update+`attempts=5 WHERE tenant_id=$1 AND event_id='E-1'`)
	raw("the last attempt moved back", "23514 inbox_change", row("a.sub", "FAILED", "'x'"),
		update+`attempts=2, last_at=now() - interval '1 hour' WHERE tenant_id=$1 AND event_id='E-1'`)
	raw("the subject changed (no grant)", "42501 ", row("a.sub", "FAILED", "'x'"), update+`attempts=2, subject_id='SH-2' WHERE tenant_id=$1 AND event_id='E-1'`)
	raw("the event's type changed (no grant)", "42501 ", row("a.sub", "FAILED", "'x'"), update+`attempts=2, event_type='X.v1' WHERE tenant_id=$1 AND event_id='E-1'`)
	raw("a subscriber's name", "23514 inbox_subscriber_check", row("A Sub", "DONE", "NULL"))
	raw("another tenant's row", "42501 ", `INSERT INTO cargo_platform.inbox (tenant_id,subscriber,event_id,source,event_type,subject_id,status,attempts,first_at,last_at)
        SELECT 'elsewhere','a.sub','E-1','s','t','','DONE',1,now(),now() WHERE $1::text IS NOT NULL`)
	raw("a row deleted", "42501 ", row("a.sub", "DONE", "NULL"), `DELETE FROM cargo_platform.inbox WHERE tenant_id=$1 AND event_id='E-1'`)
	if dsn := os.Getenv("IDP_CARGO_MIGRATOR_DSN"); dsn != "" {
		conn, err := pgx.Connect(ctx, dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close(ctx)
		tx, err := conn.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx)
		migrator := func(name, constraint, change string) {
			t.Helper()
			_, err := tx.Exec(ctx, `SAVEPOINT s`)
			if err == nil {
				if _, err = tx.Exec(ctx, `SELECT set_config('app.tenant_id',$1,true)`, tenant); err == nil {
					if _, err = tx.Exec(ctx, row("a.sub", "FAILED", "'x'"), tenant); err == nil {
						_, err = tx.Exec(ctx, change, tenant)
					}
				}
			}
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.ConstraintName != constraint {
				t.Errorf("the migrator's %s: %v", name, err)
			}
			_, _ = tx.Exec(ctx, `ROLLBACK TO SAVEPOINT s`)
		}
		migrator("delete", "inbox_kept", `DELETE FROM cargo_platform.inbox WHERE tenant_id=$1 AND event_id='E-1'`)
		migrator("change of the subject", "inbox_change", update+`attempts=2, subject_id='SH-2' WHERE tenant_id=$1 AND event_id='E-1'`)
		migrator("change of the event's type", "inbox_change", update+`attempts=2, event_type='X.v1' WHERE tenant_id=$1 AND event_id='E-1'`)
	}
}
