//go:build integration

package bootstrap

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
)

// 验收标准_阶段9 三 3 (V2.168): a large read logged with the database's time; the log kept three years: a row younger is
// neither deleted nor changed, and the purge takes none of them.
func TestTheReadLogV2168(t *testing.T) {
	p := openPlatform(t)
	db, err := p.newDB()
	if err != nil {
		t.Fatal(err)
	}
	tenant := uniqueTenant("reads-")
	log := ReadLog{DB: db}
	ctx := context.Background()
	if err = log.Record(ctx, tenant, "fm-1", "GET /v1/fin/posting-instructions", 250); err != nil {
		t.Fatal(err)
	}
	if n, err := log.Purge(ctx, tenant, 100); err != nil || n != 0 {
		t.Fatalf("the purge of a young read: %d %v", n, err)
	}
	raw := func(sql string) error {
		return bento.TenantTransactor{DB: db, Tenant: tenant}.WithinTransaction(ctx, func(txCtx context.Context) error {
			e, err := db.RequireExecutor(txCtx)
			if err != nil {
				return err
			}
			_, err = e.Exec(txCtx, sql, tenant)
			return err
		})
	}
	var pgErr *pgconn.PgError
	if err = raw(`DELETE FROM cargo_platform.read_log WHERE tenant_id=$1`); !errors.As(err, &pgErr) || pgErr.ConstraintName != "read_log_kept" {
		t.Fatalf("a young read deleted: %v", err)
	}
	if err = raw(`UPDATE cargo_platform.read_log SET item_count=1 WHERE tenant_id=$1`); !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Fatalf("a read rewritten: %v", err)
	}
	var n int
	tx := bento.TenantTransactor{DB: db, Tenant: tenant}
	err = tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		e, err := db.RequireExecutor(txCtx)
		if err != nil {
			return err
		}
		return e.QueryRow(txCtx, `SELECT count(*) FROM cargo_platform.read_log WHERE tenant_id=$1 AND item_count=250 AND read_at > now() - interval '1 minute'`,
			tenant).Scan(&n)
	})
	if err != nil || n != 1 {
		t.Fatalf("the read logged: %d %v", n, err)
	}
}
