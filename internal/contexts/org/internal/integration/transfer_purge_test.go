//go:build integration

package integration

import (
	"context"
	"errors"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"go.idp.xyz/idp-cargo/internal/contexts/org/api"
	org "go.idp.xyz/idp-cargo/internal/contexts/org/internal/domain"
)

// 验收标准_阶段8_费用余下与后台作业.md 八 (V2.160): the register's contact keys are purged three years after ORG entered
// them, a batch at a time under the year's lock, each batch with the year's purge record; the register then reports the
// year's keys purged. The database refuses a delete without the purge, of a key entered less than three years ago, and a
// purge record outside the lock or out of order.
func TestTransferRegisterPurgeOnPostgres(t *testing.T) {
	module, tenant, sql := registerModule(t)
	ctx := context.Background()
	now := time.Now().UTC()
	year := org.TransferYear(now)
	for d, keys := range map[string][]string{"D-1": {"ORG:p:a", "ORG:p:b"}, "D-2": {"ORG:p:c"}} {
		if _, err := module.ReserveContactTransfers(ctx, api.ReserveContactTransfers{CommandID: "r-" + d, TenantID: string(tenant), ActorID: "test-approved",
			DispatchID: d, ContactKeys: keys, OccurredAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := module.RecordContactTransferOutcome(ctx, api.RecordContactTransferOutcome{CommandID: "o-1", TenantID: string(tenant), ActorID: "test-approved",
		DispatchID: "D-1", Outcome: api.TransferSent, OccurredAt: now}); err != nil {
		t.Fatal(err)
	}
	purge := func(limit int) api.RegisterPurge {
		t.Helper()
		r, err := module.PurgeTransferRegister(ctx, api.PurgePersonalData{TenantID: string(tenant), Limit: limit})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := purge(10); r != (api.RegisterPurge{}) {
		t.Fatalf("purged before three years: %+v", r)
	}
	constraint := func(err error) string {
		var pg *pgconn.PgError
		if errors.As(err, &pg) {
			return pg.Code + " " + pg.ConstraintName
		}
		return ""
	}
	y := strconv.Itoa(year)
	bump := `UPDATE cargo_org.contact_transfer_register SET revision=revision+1 WHERE tenant_id=$T AND year=` + y + `;`
	record := `INSERT INTO cargo_org.contact_transfer_purge (tenant_id,year,purge_no,keys,purged_at) VALUES ($T,` + y + `,1,1,now());`
	for name, tc := range map[string]struct{ statement, want string }{
		"a key deleted without its purge": {bump + `DELETE FROM cargo_org.contact_transfer_reservation WHERE tenant_id=$T AND dispatch_id='D-2'`, "23001 "},
		"a key entered today purged":      {bump + record + `DELETE FROM cargo_org.contact_transfer_reservation WHERE tenant_id=$T AND dispatch_id='D-2'`, "23001 "},
		"a purge record outside the lock": {record, "23514 contact_transfer_purge_under_lock"},
		"a purge record out of order":     {bump + `INSERT INTO cargo_org.contact_transfer_purge (tenant_id,year,purge_no,keys,purged_at) VALUES ($T,` + y + `,2,1,now())`, "23514 contact_transfer_purge_next"},
		"a purge record of no key":        {bump + `INSERT INTO cargo_org.contact_transfer_purge (tenant_id,year,purge_no,keys,purged_at) VALUES ($T,` + y + `,1,0,now())`, "23514 contact_transfer_purge_keys_check"},
	} {
		if got := constraint(sql(tc.statement)); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
	dsn := os.Getenv("IDP_CARGO_MIGRATOR_DSN")
	if dsn == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("IDP_CARGO_MIGRATOR_DSN required in CI; skipping forbidden")
		}
		t.Skip("IDP_CARGO_MIGRATOR_DSN not set: the purge of keys four years old is not tried")
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `SET LOCAL session_replication_role = replica`); err == nil {
		_, err = tx.Exec(ctx, `UPDATE cargo_org.contact_transfer_reservation SET entered_at = entered_at - interval '4 years' WHERE tenant_id=$1 AND dispatch_id='D-1'`,
			string(tenant))
	}
	if err = errors.Join(err, tx.Commit(ctx)); err != nil {
		t.Fatalf("keys four years old: %v", err)
	}
	if r := purge(1); r != (api.RegisterPurge{Year: year, Keys: 1}) {
		t.Fatalf("the first batch: %+v", r)
	}
	if r := purge(10); r != (api.RegisterPurge{Year: year, Keys: 1}) {
		t.Fatalf("the second batch: %+v", r)
	}
	if r := purge(10); r != (api.RegisterPurge{}) {
		t.Fatalf("nothing left: %+v", r)
	}
	register, err := module.GetContactTransferRegister(ctx, api.GetContactTransferRegister{TenantID: string(tenant), Year: year})
	if err != nil || register.Persons != 1 || register.PurgedKeys != 2 {
		t.Fatalf("the register after the purge: %+v %v", register, err)
	}
	if v, err := module.GetContactTransferOutcome(ctx, api.GetContactTransferOutcome{TenantID: string(tenant), DispatchID: "D-1"}); err != nil || v.Held ||
		v.Outcome != api.TransferSent {
		t.Fatalf("D-1's marker and outcome stay: %+v %v", v, err)
	}
	if got := constraint(sql(`UPDATE cargo_org.contact_transfer_purge SET keys=9 WHERE tenant_id=$T`)); got != "42501 " {
		t.Errorf("a purge record changed: %q", got)
	}
}
