//go:build integration

package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	cusapi "go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
)

// 验收标准_阶段7_报关与舱单.md 二十三, cus/000006: each database rule of the screening gate, written by hand on the
// application role on a tenant whose gate the screening walk never set; what the migrator may not change.
func TestScreeningGateDatabaseRulesV2156(t *testing.T) {
	p, tenant := screeningWorld(t)
	ctx := context.Background()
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
	gate := func(version int, enabled, reason, at string) string {
		return `INSERT INTO cargo_cus.screening_gate (tenant_id,version,enabled,reason,set_by,set_at,entered_at) VALUES ($1,` +
			strconv.Itoa(version) + `,` + enabled + `,` + reason + `,'carla',` + at + `,now())`
	}
	raw("a first version that disables", "23514 screening_gate_next", gate(1, "false", "'x'", "now()"))
	raw("a first version numbered 2", "23514 screening_gate_next", gate(2, "true", "NULL", "now()"))
	raw("enabled twice", "23514 screening_gate_next", gate(1, "true", "NULL", "now()"), gate(2, "true", "NULL", "now()"))
	raw("disabled without its reason", "23514 screening_gate_reason", gate(1, "true", "NULL", "now()"), gate(2, "false", "NULL", "now()"))
	raw("dated before the last", "23514 screening_gate_next", gate(1, "true", "NULL", "now()"), gate(2, "false", "'x'", "now() - interval '1 day'"))
	raw("dated ahead of the clock", "23514 screening_gate_next", gate(1, "true", "NULL", "now() + interval '1 day'"))
	raw("a version changed", "42501 ", `UPDATE cargo_cus.screening_gate SET reason='x' WHERE tenant_id=$1`)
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
			if _, err = tx.Exec(ctx, gate(1, "true", "NULL", "now()"), tenant); err == nil {
				_, err = tx.Exec(ctx, `UPDATE cargo_cus.screening_gate SET enabled=false, reason='x' WHERE tenant_id=$1`, tenant)
			}
		}
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.ConstraintName != "cus_immutable" {
			t.Errorf("the migrator's change of a version: %v", err)
		}
	}
}

// 二十三 1 (V2.156): six compliance people enable the gate at once: one version is written, the others refused or in
// conflict, none faults.
func TestScreeningGateRacesV2156(t *testing.T) {
	p, tenant := screeningWorld(t)
	m, err := p.contexts(margins{floor: 2000})
	if err != nil {
		t.Fatal(err)
	}
	const n = 6
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			actor := fmt.Sprintf("compliance-%d", i)
			ctx := identity.WithPrincipal(context.Background(), identity.Principal{TenantID: tenant, ActorID: actor,
				Permissions: []string{"cus:Read", "cus:" + cusapi.ActionManageScreeningGate}})
			_, errs[i] = m.cus.SetScreeningGate(ctx, cusapi.SetScreeningGate{CommandID: "gate-" + actor, TenantID: tenant, ActorID: actor, Enabled: true,
				OccurredAt: time.Now().UTC()})
		}()
	}
	wg.Wait()
	ok := 0
	for i, err := range errs {
		switch {
		case err == nil:
			ok++
		case !errors.Is(err, cusapi.ErrConflict) && !errors.Is(err, cusapi.ErrRejected):
			t.Errorf("enable %d: %v", i, err)
		}
	}
	g, err := m.cus.GetScreeningGate(context.Background(), cusapi.GetScreeningGate{TenantID: tenant})
	if ok != 1 || err != nil || len(g.Versions) != 1 || !g.Enabled {
		t.Fatalf("one enabling wins (%d): %+v %v", ok, g, err)
	}
}
