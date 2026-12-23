//go:build integration

package integration

import (
	"context"
	"errors"
	"testing"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/sea/api"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// 验收标准_阶段10 五之一 修正三 (V2.172's review, M1): a search for where a person signed answers only from a log another
// transaction committed: searched and answered in one transaction, or logged in a savepoint rolled back, it answers
// nothing; the module's search logs each signature found for the person's own request, under one search id, and finds
// the name in any case, spacing or width.
func TestASearchOfSignatoriesAnswersOnlyFromACommittedLog(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.stuffOwnContainer(t)
	const log = `SELECT cargo_sea.log_vgm_signatory_search(ARRAY['ada lovelace'], 'nobody-in-particular')::text`
	const found = `SELECT count(*) FROM cargo_sea.found_vgm_signatories($1::uuid)`
	rollback := errors.New("roll back")
	for _, end := range []error{rollback, nil} {
		var search *string
		var n int
		err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
			if err := e.QueryRow(ctx, log).Scan(&search); err != nil {
				return err
			}
			if err := e.QueryRow(ctx, found, search).Scan(&n); err != nil {
				return err
			}
			return end
		})
		if !errors.Is(err, end) || search == nil || n != 0 {
			t.Fatalf("searched and answered in one transaction (ending %v): %v signatures, %v", end, n, err)
		}
	}
	// nor by selecting the log's entries the transaction wrote (the recheck of M1)
	for _, end := range []error{rollback, nil} {
		var n int
		err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
			var search *string
			if err := e.QueryRow(ctx, log).Scan(&search); err != nil {
				return err
			}
			if err := e.QueryRow(ctx, `SELECT count(*) FROM cargo_sea.vgm_signatory_access WHERE search_id=$1::uuid`, search).Scan(&n); err != nil {
				return err
			}
			return end
		})
		if !errors.Is(err, end) || n != 0 {
			t.Fatalf("the transaction's own entries selected (ending %v): %d, %v", end, n, err)
		}
	}
	var n int
	if err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
		var search *string
		if _, err := e.Exec(ctx, `SAVEPOINT p`); err != nil {
			return err
		}
		if err := e.QueryRow(ctx, log).Scan(&search); err != nil {
			return err
		}
		if _, err := e.Exec(ctx, `ROLLBACK TO SAVEPOINT p`); err != nil {
			return err
		}
		return e.QueryRow(ctx, found, search).Scan(&n)
	}); err != nil || n != 0 {
		t.Fatalf("logged in a savepoint rolled back: %d signatures, %v", n, err)
	}

	hits, err := f.module.FindPersonalData(ctx, api.FindPersonalData{TenantID: f.tenant, ActorID: "dpo",
		Values: kernel.NewPersonalDataValues([]string{"  ＡＤＡ\u00a0LOVELACE "}, nil, nil)})
	if err != nil || len(hits) != 1 || hits[0].Subject != "CV-1" || len(hits[0].Versions) != 1 || hits[0].Kind != "VGM_SIGNATORY" {
		t.Fatalf("the module's search: %+v %v", hits, err)
	}
	var logged, searches int
	if err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
		return e.QueryRow(ctx, `SELECT count(*) FILTER (WHERE actor_id='dpo' AND purpose='DATA_SUBJECT_REQUEST'), count(DISTINCT search_id) FILTER (WHERE actor_id='dpo')
            FROM cargo_sea.vgm_signatory_access WHERE tenant_id=$1 AND visit_id='CV-1'`, f.tenant).Scan(&logged, &searches)
	}); err != nil || logged != 1 || searches != 1 {
		t.Fatalf("the search's log: %d entries, %d searches, %v", logged, searches, err)
	}
	if none, err := f.module.FindPersonalData(ctx, api.FindPersonalData{TenantID: f.tenant, ActorID: "dpo",
		Values: kernel.NewPersonalDataValues([]string{"Grace Hopper"}, nil, nil)}); err != nil || len(none) != 0 {
		t.Fatalf("a name never signed: %+v %v", none, err)
	}
}
