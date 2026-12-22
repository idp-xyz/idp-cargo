//go:build integration

package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	eventing "go.idp.xyz/idp-bento-go/eventing"
	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	seaapi "go.idp.xyz/idp-cargo/internal/contexts/sea/api"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
)

// subscriptionWorld walks the sea world to H01's bill drafted on the voyage's first facts, the boxes then on board and
// the facts finalized again (the worker does not run in a walk).
func subscriptionWorld(t *testing.T) (*Platform, string) {
	t.Helper()
	p := openPlatform(t)
	cfg := APIConfig{TokenKey: []byte("api-test-key-of-thirty-two-bytes!!"), TokenIssuer: "idp-cargo-test", TokenAudience: "idp-cargo-api",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), MarginFloorBP: 2000}
	h, err := p.API(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	tenant := uniqueTenant("subscriptions-")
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
	}}).Run(srv.URL, tenant, cfg, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	return p, tenant
}

// 验收标准_阶段8 六 (V2.158): on the voyage's facts finalized again the worker refreshes H01's draft from them, once; a FUL
// event of a house on a final voyage is handled with nothing to do; the inbox keeps both DONE.
func TestEventSubscriptionsV2158(t *testing.T) {
	p, tenant := subscriptionWorld(t)
	ctx := identity.WithPrincipal(context.Background(), identity.Principal{TenantID: tenant, ActorID: "reader", Permissions: []string{"doc:Read", "sea:Read"}})
	m, err := p.contexts(margins{})
	if err != nil {
		t.Fatal(err)
	}
	w, err := p.CaseWorker(slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	draft := func() docapi.DocumentVersion {
		t.Helper()
		v, err := m.doc.GetDocumentVersion(ctx, docapi.GetDocumentVersion{TenantID: tenant, DocumentID: "DOC-HBL-H01"})
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	facts, err := m.sea.GetOceanDocFacts(ctx, seaapi.GetOceanDocFacts{TenantID: tenant, MovementID: "OM-1"})
	if err != nil || facts.Version != 2 {
		t.Fatalf("the voyage's facts: %v %v", facts.Version, err)
	}
	if v := draft(); v.Doc.Source.Version != 1 {
		t.Fatalf("H01's draft reads the voyage's version %d", v.Doc.Source.Version)
	}
	payload, _ := json.Marshal(map[string]string{"subject_id": "OM-1"})
	finalized := eventing.Envelope{ID: "E-FIN-2", Source: seaapi.Source, Type: seaapi.OceanDocFactsFinalized, Scope: tenant, Payload: payload}
	if err = w.subscribe(context.Background(), finalized); err != nil {
		t.Fatal(err)
	}
	v := draft()
	if v.Doc.Source.Version != 2 || v.Version != 2 {
		t.Fatalf("H01's draft after the facts finalized again: version %d from the voyage's version %d", v.Version, v.Doc.Source.Version)
	}
	if err = w.subscribe(context.Background(), finalized); err != nil || draft().Version != 2 {
		t.Fatalf("the event delivered again: %v, version %d", err, draft().Version)
	}
	evidence, _ := json.Marshal(map[string]string{"subject_id": "SH-H02"})
	if err = w.subscribe(context.Background(), eventing.Envelope{ID: "E-EV-1", Source: fulapi.Source, Type: fulapi.ShipmentLoadEvidenceRecorded,
		Scope: tenant, Payload: evidence}); err != nil {
		t.Fatal(err)
	}
	db, err := p.newDB()
	if err != nil {
		t.Fatal(err)
	}
	var rows []string
	err = (bento.TenantTransactor{DB: db, Tenant: tenant}).WithinTransaction(context.Background(), func(txCtx context.Context) error {
		e, err := db.RequireExecutor(txCtx)
		if err != nil {
			return err
		}
		r, err := e.Query(txCtx, `SELECT subscriber || ' ' || event_id || ' ' || status || ' ' || attempts FROM cargo_platform.inbox WHERE tenant_id=$1
            ORDER BY subscriber, event_id`, tenant)
		if err != nil {
			return err
		}
		defer r.Close()
		for r.Next() {
			var s string
			if err = r.Scan(&s); err != nil {
				return err
			}
			rows = append(rows, s)
		}
		return r.Err()
	})
	want := "doc.draft E-FIN-2 DONE 1,transport.house-facts E-EV-1 DONE 1" // the load evidence is not the house intent's event
	if err != nil || strings.Join(rows, ",") != want {
		t.Fatalf("the inbox: %v %v, want %s", rows, err, want)
	}
}

// 六 6: each rule of the inbox, written by hand on the application role; what the migrator may not do.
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
		if !errors.As(err, &pg) || pg.Code+" "+pg.ConstraintName != want {
			t.Errorf("%s: %v, want %q", name, err, want)
		}
	}
	row := func(subscriber, status, errText string) string {
		return `INSERT INTO cargo_platform.inbox (tenant_id,subscriber,event_id,source,event_type,status,attempts,last_error,first_at,last_at)
          VALUES ($1,'` + subscriber + `','E-1','idp-cargo.ful','ShipmentPlanAmended.v1','` + status + `',1,` + errText + `,now(),now())`
	}
	raw("the same subscriber and event twice", "23505 inbox_pkey", row("a.sub", "DONE", "NULL"), row("a.sub", "DONE", "NULL"))
	raw("a failure without its error", "23514 inbox_error", row("a.sub", "FAILED", "NULL"))
	raw("a DONE row tried again", "23514 inbox_change", row("a.sub", "DONE", "NULL"),
		`UPDATE cargo_platform.inbox SET status='FAILED', attempts=2, last_error='x' WHERE tenant_id=$1`)
	raw("attempts not by one", "23514 inbox_change", row("a.sub", "FAILED", "'x'"),
		`UPDATE cargo_platform.inbox SET attempts=5 WHERE tenant_id=$1`)
	raw("a subscriber's name", "23514 inbox_subscriber_check", row("A Sub", "DONE", "NULL"))
	raw("another tenant's row", "42501 ", `INSERT INTO cargo_platform.inbox (tenant_id,subscriber,event_id,source,event_type,status,attempts,first_at,last_at)
        SELECT 'elsewhere','a.sub','E-1','s','t','DONE',1,now(),now() WHERE $1::text IS NOT NULL`)
	raw("a row deleted", "42501 ", row("a.sub", "DONE", "NULL"), `DELETE FROM cargo_platform.inbox WHERE tenant_id=$1`)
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
		if _, err = tx.Exec(ctx, `SELECT set_config('app.tenant_id',$1,true)`, tenant); err == nil {
			if _, err = tx.Exec(ctx, row("a.sub", "DONE", "NULL"), tenant); err == nil {
				_, err = tx.Exec(ctx, `DELETE FROM cargo_platform.inbox WHERE tenant_id=$1`, tenant)
			}
		}
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.ConstraintName != "inbox_kept" {
			t.Errorf("the migrator's delete: %v", err)
		}
	}
}
