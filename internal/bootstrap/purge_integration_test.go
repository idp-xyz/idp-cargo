//go:build integration

package bootstrap

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
)

// 验收标准_阶段8_费用余下与后台作业.md 八 (V2.160): the worker's daily purge removes from the three logs of reads of personal
// data (ORG, COM, SEA) the reads three years old and keeps the younger, logging each batch in the platform's purge log;
// it runs once a day. The purge log keeps its rows as written.
func TestThePurgeOfPersonalDataV2160(t *testing.T) {
	dsn := os.Getenv("IDP_CARGO_MIGRATOR_DSN")
	if dsn == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("IDP_CARGO_MIGRATOR_DSN required in CI; skipping forbidden")
		}
		t.Skip("IDP_CARGO_MIGRATOR_DSN not set: reads four years old cannot be written")
	}
	p := openPlatform(t)
	w, err := p.CaseWorker(slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	tenant := uniqueTenant("purge-")
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{`SET LOCAL session_replication_role = replica`, `SELECT set_config('app.tenant_id',$1,true)`,
		`INSERT INTO cargo_org.party_contact_access (tenant_id,party_id,actor_id,action,purpose,contact_ids,recorded_at) VALUES
           ($1,'P-1','reader','ReadPartyContacts','DOCUMENTS','{C-1}',now() - interval '4 years'),($1,'P-1','reader','ReadPartyContacts','DOCUMENTS','{C-1}',now())`,
		`INSERT INTO cargo_com.order_contact_access (tenant_id,order_id,actor_id,action,restricted,purpose,contacts,recorded_at) VALUES
           ($1,'O-1','reader','ReadOrderContacts',false,'DOCUMENTS',1,now() - interval '4 years'),($1,'O-1','reader','ReadOrderContacts',false,'DOCUMENTS',1,now())`,
		`INSERT INTO cargo_sea.vgm_signatory_access (tenant_id,visit_id,version,actor_id,purpose,recorded_at) VALUES
           ($1,'CV-1',1,'reader','CUSTOMS_AUDIT',now() - interval '4 years'),($1,'CV-1',1,'reader','CUSTOMS_AUDIT',now())`,
		// V2.168 (验收标准_阶段9 三之二 3): the read log, purged by the same job and logged as PLATFORM
		`INSERT INTO cargo_platform.read_log (tenant_id,read_id,actor_id,route,item_count,read_at) VALUES
           ($1,'RL-` + strings.Repeat("a", 32) + `','reader','GET /v1/x',150,now() - interval '4 years'),($1,'RL-` + strings.Repeat("b", 32) + `','reader','GET /v1/x',150,now())`,
		// V2.199: the people not seen for three years
		`INSERT INTO cargo_platform.person (tenant_id,actor_id,name,roles,first_seen_at,last_seen_at) VALUES
           ($1,'gone','Someone','{ops}',now() - interval '5 years',now() - interval '4 years'),($1,'here','Another','{ops}',now(),now())`} {
		args := []any{}
		if strings.Contains(sql, "$1") {
			args = append(args, tenant)
		}
		if _, err = tx.Exec(ctx, sql, args...); err != nil {
			break
		}
	}
	if err = errors.Join(err, tx.Commit(ctx)); err != nil {
		t.Fatalf("reads four years old: %v", err)
	}
	db, err := p.newDB()
	if err != nil {
		t.Fatal(err)
	}
	query := func(sql string) (out []string) {
		t.Helper()
		err := (bento.TenantTransactor{DB: db, Tenant: tenant}).WithinTransaction(ctx, func(txCtx context.Context) error {
			e, err := db.RequireExecutor(txCtx)
			if err != nil {
				return err
			}
			rows, err := e.Query(txCtx, sql, tenant)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var s string
				if err = rows.Scan(&s); err != nil {
					return err
				}
				out = append(out, s)
			}
			return rows.Err()
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	const logs = `SELECT 'org ' || count(*) FROM cargo_org.party_contact_access WHERE tenant_id=$1
      UNION ALL SELECT 'com ' || count(*) FROM cargo_com.order_contact_access WHERE tenant_id=$1
      UNION ALL SELECT 'sea ' || count(*) FROM cargo_sea.list_vgm_signatory_access('CV-1', 1) WHERE $1 <> '' -- the app reads the log only so (V2.172)
      UNION ALL SELECT 'reads ' || count(*) FROM cargo_platform.read_log WHERE tenant_id=$1
      UNION ALL SELECT 'people ' || count(*) FROM cargo_platform.person WHERE tenant_id=$1`
	const purges = `SELECT context || ' ' || kind || ' ' || rows FROM cargo_platform.purge_run WHERE tenant_id=$1 ORDER BY context, kind`
	if got := strings.Join(query(logs), ","); got != "org 2,com 2,sea 2,reads 2,people 2" {
		t.Fatalf("before: %s", got)
	}
	w.purgePersonalData(ctx, tenant)
	if got := strings.Join(query(logs), ","); got != "org 1,com 1,sea 1,reads 1,people 1" {
		t.Fatalf("after: %s (the younger reads stay)", got)
	}
	want := "COM order_contact_access 1,ORG party_contact_access 1,PLATFORM person 1,PLATFORM read_log 1,SEA vgm_signatory_access 1"
	if got := strings.Join(query(purges), ","); got != want {
		t.Fatalf("the purge log: %s, want %s", got, want)
	}
	if _, ok := w.purged[tenant]; !ok {
		t.Fatal("the day's purge is done")
	}
	delete(w.purged, tenant)
	w.purgePersonalData(ctx, tenant)
	if got := strings.Join(query(purges), ","); got != want {
		t.Fatalf("nothing more to purge, nothing logged: %s", got)
	}
	err = (bento.TenantTransactor{DB: db, Tenant: tenant}).WithinTransaction(ctx, func(txCtx context.Context) error {
		e, err := db.RequireExecutor(txCtx)
		if err != nil {
			return err
		}
		_, err = e.Exec(txCtx, `UPDATE cargo_platform.purge_run SET rows=9 WHERE tenant_id=$1`, tenant)
		return err
	})
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.Code != "42501" {
		t.Fatalf("the purge log rewritten: %v", err)
	}
}
