//go:build integration

package integration

import (
	"context"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/phy/internal/domain"
)

// V2.139 (验收标准_阶段5收尾_状况组合.md 三 7; the owner, 2026-12-10): the rules written both in PHY's domain and in the
// database agree on the same inputs. A condition: every candidate is valid to both or to neither; every pair of
// combinations takes an anomaly away to both or to neither (64 pairs).
func TestTheDomainAndTheDatabaseAgreeOnConditions(t *testing.T) {
	f := newFixture(t)
	candidates := append(slicesOf(domain.Conditions), "", "good", "WET+DAMAGED", "DAMAGED+DAMAGED", "DAMAGED+", "+WET", "GOOD+WET", "BROKEN", "DAMAGED WET",
		"OPENED+DAMAGED", "WET+OPENED+DAMAGED")
	err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
		for _, c := range candidates {
			var valid *bool
			if err := e.QueryRow(ctx, `SELECT cargo_phy.condition_valid($1)`, c).Scan(&valid); err != nil {
				return err
			}
			if (valid != nil && *valid) != domain.Condition(c).Valid() {
				t.Errorf("%q: the database %v, the domain %v", c, deref(valid), domain.Condition(c).Valid())
			}
		}
		for _, from := range domain.Conditions {
			for _, to := range domain.Conditions {
				var removes bool
				if err := e.QueryRow(ctx, `SELECT cargo_phy.condition_removes($1, $2)`, string(from), string(to)).Scan(&removes); err != nil {
					return err
				}
				if removes != to.Removes(from) {
					t.Errorf("%s to %s: the database takes an anomaly away %v, the domain %v", from, to, removes, to.Removes(from))
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// countsAgree checks that a lot's packs by combination read through PHY (the domain's count) are the database's
// (cargo_phy.lot_condition_packs).
func (f *fixture) countsAgree(t *testing.T, lot string) {
	t.Helper()
	var db string
	err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
		rows, err := e.Query(ctx, `SELECT condition, packs FROM cargo_phy.lot_condition_packs($1, $2) ORDER BY array_position(ARRAY['GOOD','DAMAGED',
            'OPENED','WET','DAMAGED+OPENED','DAMAGED+WET','OPENED+WET','DAMAGED+OPENED+WET'], condition)`, f.tenant, lot)
		if err != nil {
			return err
		}
		got, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (string, error) {
			var c string
			var n int64
			err := r.Scan(&c, &n)
			return fmt.Sprintf("{%s %d}", c, n), err
		})
		db = fmt.Sprint(got)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if view := fmt.Sprint(f.lot(t, lot).Conditions); view != db {
		t.Fatalf("lot %s by combination: the domain %s, the database %s", lot, view, db)
	}
}

func slicesOf(cs []domain.Condition) []string {
	out := make([]string, 0, len(cs))
	for _, c := range cs {
		out = append(out, string(c))
	}
	return out
}

func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}
