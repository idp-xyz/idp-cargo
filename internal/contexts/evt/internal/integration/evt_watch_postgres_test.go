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
	"go.idp.xyz/idp-cargo/internal/contexts/evt/api"
)

// The worker's record (V2.146, evt/000004): through EVT's module, and what the database refuses past it.
func TestTheWorkersRecordOnPostgres(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	at := time.Now().UTC()
	note := api.NoteEventRefreshed{TenantID: f.tenant, EventID: "E-1", Source: "idp-cargo.phy", EventType: "CargoReceived.v1", At: at,
		Subjects: []api.WatchedSubject{{Kind: api.SubjectConsolidation, ID: "C-1"}, {Kind: api.SubjectShipment, ID: "SH-1"}}}
	if err := f.module.NoteEventRefreshed(ctx, note); err != nil {
		t.Fatal(err)
	}
	if err := f.module.NoteEventRefreshed(ctx, note); err != nil { // a second copy, recorded already
		t.Fatalf("recorded twice: %v", err)
	}
	if done, err := f.module.EventRefreshed(ctx, api.EventRefreshed{TenantID: f.tenant, EventID: "E-1"}); err != nil || !done {
		t.Fatalf("recorded: %v %v", done, err)
	}
	if done, _ := f.module.EventRefreshed(ctx, api.EventRefreshed{TenantID: f.tenant, EventID: "E-2"}); done {
		t.Fatal("an event not recorded")
	}
	watched, err := f.module.ListWatchedSubjects(ctx, api.ListWatchedSubjects{TenantID: f.tenant})
	if err != nil || len(watched) != 2 {
		t.Fatalf("watched: %+v %v", watched, err)
	}
	if err := f.module.NoteSubjectDone(ctx, api.NoteSubjectDone{TenantID: f.tenant, Subject: watched[0], At: at.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if after, _ := f.module.ListWatchedSubjects(ctx, api.ListWatchedSubjects{TenantID: f.tenant}); len(after) != 1 || after[0] == watched[0] {
		t.Fatalf("done: %+v", after)
	}
	note.EventID, note.At = "E-3", at.Add(2*time.Minute) // a later event watches it again
	if err := f.module.NoteEventRefreshed(ctx, note); err != nil {
		t.Fatal(err)
	}
	if again, _ := f.module.ListWatchedSubjects(ctx, api.ListWatchedSubjects{TenantID: f.tenant}); len(again) != 2 {
		t.Fatalf("watched again: %+v", again)
	}
	// a done mark dated before an event refreshed of the subject is not written: that event's facts were not judged
	if err := f.module.NoteSubjectDone(ctx, api.NoteSubjectDone{TenantID: f.tenant, Subject: api.WatchedSubject{Kind: api.SubjectShipment, ID: "SH-1"},
		At: at.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if still, _ := f.module.ListWatchedSubjects(ctx, api.ListWatchedSubjects{TenantID: f.tenant}); len(still) != 2 {
		t.Fatalf("done before its last event: %+v", still)
	}
	if tenants, err := f.module.ListCheckTenants(ctx); err != nil || !strings.Contains(strings.Join(tenants, " "), f.tenant) {
		t.Fatalf("checked: %v %v", tenants, err)
	}
	for name, n := range map[string]api.NoteEventRefreshed{
		"no subject":           {TenantID: f.tenant, EventID: "E-9", Source: "s", EventType: "t", At: at},
		"a subject of no kind": {TenantID: f.tenant, EventID: "E-9", Source: "s", EventType: "t", At: at, Subjects: []api.WatchedSubject{{Kind: "CASE", ID: "X"}}},
	} {
		if err := f.module.NoteEventRefreshed(ctx, n); !errors.Is(err, api.ErrRejected) {
			t.Errorf("%s: %v", name, err)
		}
	}

	raw := func(statements ...string) string {
		err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
			for _, s := range statements {
				if _, err := e.Exec(ctx, s, f.tenant); err != nil {
					return err
				}
			}
			return nil
		})
		var pg *pgconn.PgError
		if errors.As(err, &pg) {
			return pg.Code + " " + pg.ConstraintName
		}
		if err != nil {
			return err.Error()
		}
		return ""
	}
	for name, tc := range map[string]struct{ want, statement string }{
		"another tenant checked":           {"42501 ", `INSERT INTO cargo_evt.check_tenant (tenant_id, first_seen_at) VALUES ($1 || '-other', now())`},
		"a tenant's row changed":           {"42501 ", `UPDATE cargo_evt.check_tenant SET first_seen_at = now() WHERE tenant_id = $1`},
		"a tenant's row deleted":           {"42501 ", `DELETE FROM cargo_evt.check_tenant WHERE tenant_id = $1`},
		"another tenant's event":           {"42501 ", `INSERT INTO cargo_evt.event_refreshed (tenant_id, event_id, subject_kind, subject_id, source, event_type, refreshed_at) VALUES ($1 || '-other', 'E-5', 'SHIPMENT', 'SH-1', 's', 't', now())`},
		"an event of a subject of no kind": {"23514 event_refreshed_subject_kind_check", `INSERT INTO cargo_evt.event_refreshed (tenant_id, event_id, subject_kind, subject_id, source, event_type, refreshed_at) VALUES ($1, 'E-5', 'CASE', 'X', 's', 't', now())`},
		"an event recorded twice":          {"23505 event_refreshed_pkey", `INSERT INTO cargo_evt.event_refreshed (tenant_id, event_id, subject_kind, subject_id, source, event_type, refreshed_at) VALUES ($1, 'E-1', 'SHIPMENT', 'SH-1', 's', 't', now())`},
		"an event's record changed":        {"42501 ", `UPDATE cargo_evt.event_refreshed SET refreshed_at = now() WHERE tenant_id = $1`},
		"an event's record deleted":        {"42501 ", `DELETE FROM cargo_evt.event_refreshed WHERE tenant_id = $1`},
		"a subject done changed":           {"42501 ", `UPDATE cargo_evt.subject_done SET done_at = now() WHERE tenant_id = $1`},
		"a subject done deleted":           {"42501 ", `DELETE FROM cargo_evt.subject_done WHERE tenant_id = $1`},
		"a watch changed":                  {"42501 ", `UPDATE cargo_evt.subject_watch SET since = now() WHERE tenant_id = $1`},
		"a watch deleted":                  {"42501 ", `DELETE FROM cargo_evt.subject_watch WHERE tenant_id = $1`},
		"another tenant's watch":           {"42501 ", `INSERT INTO cargo_evt.subject_watch (tenant_id, subject_kind, subject_id, since) VALUES ($1 || '-other', 'SHIPMENT', 'SH-1', now())`},
		"a watch of an id too long":        {"23514 subject_watch_subject_id_check", `INSERT INTO cargo_evt.subject_watch (tenant_id, subject_kind, subject_id, since) VALUES ($1, 'SHIPMENT', repeat('S', 129), now())`},
		"another tenant's subject done":    {"42501 ", `INSERT INTO cargo_evt.subject_done (tenant_id, subject_kind, subject_id, done_at) VALUES ($1 || '-other', 'SHIPMENT', 'SH-1', now())`},
	} {
		if got := raw(tc.statement); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
	// another tenant reads none of this tenant's events, watches or subjects done (only the tenants checked)
	other := newFixture(t)
	for _, table := range []string{"event_refreshed", "subject_watch", "subject_done"} {
		var n int
		if err := other.within(t, func(ctx context.Context, e bentopg.Executor) error {
			return e.QueryRow(ctx, `SELECT count(*) FROM cargo_evt.`+table+` WHERE tenant_id = $1`, f.tenant).Scan(&n)
		}); err != nil || n != 0 {
			t.Errorf("another tenant reads %s: %d %v", table, n, err)
		}
	}
	var mine int
	if err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
		return e.QueryRow(ctx, `SELECT count(*) FROM cargo_evt.subject_watch WHERE tenant_id = $1`, f.tenant).Scan(&mine)
	}); err != nil || mine != 3 { // C-1 and SH-1 from E-1; C-1 again from E-3, after it was done
		t.Errorf("the watches: %d %v", mine, err)
	}
	// an event of a tenant not checked: refused by its key to the tenants checked (a tenant writing its own row first)
	err = other.within(t, func(ctx context.Context, e bentopg.Executor) error {
		_, err := e.Exec(ctx, `INSERT INTO cargo_evt.event_refreshed (tenant_id, event_id, subject_kind, subject_id, source, event_type, refreshed_at)
            VALUES ($1, 'E-1', 'SHIPMENT', 'SH-1', 's', 't', now())`, other.tenant)
		return err
	})
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "23503" {
		t.Errorf("an event of a tenant not checked: %v", err)
	}
}
