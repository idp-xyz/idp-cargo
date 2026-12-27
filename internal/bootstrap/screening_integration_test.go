//go:build integration

package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	cusapi "go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
)

// screeningWorld walks the screening of the stage 7 walk in a tenant of its own: CN-UEL and US-EL active at version 1;
// defense-x released and reviewed, defense-y's hit confirmed, hamburg a hint.
func screeningWorld(t *testing.T) (*Platform, string) {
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
	tenant := uniqueTenant("screening-")
	var out strings.Builder
	if err := (Stage4Walk{Name: "screening", run: (*Walk).screening}).Run(srv.URL, tenant, cfg, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	return p, tenant
}

// 验收标准_阶段7_报关与舱单.md 二十一, cus/000005: each database rule of screening, written by hand on the application
// role; what the application role may not change, by the migrator.
func TestScreeningDatabaseRulesV2155(t *testing.T) {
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
	sha := strings.Repeat("ab", 32)
	of := func(subject string) string {
		return fmt.Sprintf(`(SELECT case_id FROM cargo_cus.screening_case WHERE tenant_id=$1 AND subject_id='%s')`, subject)
	}
	version := func(list string, no int, status string) string {
		return fmt.Sprintf(`INSERT INTO cargo_cus.screening_list_version (tenant_id,list_id,version,source_url,retrieved_at,sha256,status,imported_by,imported_at,entered_at)
          VALUES ($1,'%s',%d,'https://example.org/list','2026-01-01','%s','%s','carla',now(),now())`, list, no, sha, status)
	}
	entry := func(list string, no int) string {
		return fmt.Sprintf(`INSERT INTO cargo_cus.screening_list_entry (tenant_id,list_id,version,entry_no,name) VALUES ($1,'%s',%d,1,'Example Defense Ltd')`, list, no)
	}
	// a case held on CN-UEL's first entry at a level, its operator named
	heldAt := func(id, operator, level string) []string {
		return []string{
			fmt.Sprintf(`INSERT INTO cargo_cus.screening_case (tenant_id,case_id,subject_kind,subject_id,created_at) VALUES ($1,'%s','PARTY','%s',now())`, id, id),
			fmt.Sprintf(`INSERT INTO cargo_cus.screening_run (tenant_id,case_id,run_no,reason,subject_name,operator,lists,outcome,screened_by,screened_at,entered_at)
              VALUES ($1,'%s',1,'x','Example Defense Ltd',%s,'[{"list_id":"CN-UEL","version":1}]','HELD','x',now(),now())`, id, operator),
			fmt.Sprintf(`INSERT INTO cargo_cus.screening_match (tenant_id,case_id,run_no,match_no,list_id,list_version,entry_no,entity,level,holds,matched_on)
              VALUES ($1,'%s',1,1,'CN-UEL',1,1,'CN-UEL/x','%s',true,'name')`, id, level),
		}
	}
	held := func(id, operator string) []string { return heldAt(id, operator, "HIGH") }
	decision := func(c string, no int, kind, by, extra string) string {
		basis, report, detail := "NULL", "NULL", "NULL"
		switch kind {
		case "RELEASE":
			basis = "'registry extract'"
		case "CONFIRM":
			report, detail = "'REPORTED'", "'report 1'"
		}
		if extra == "no basis" {
			basis = "NULL"
		}
		at := "now()"
		if extra == "early" {
			at = "now() - interval '1 day'"
		}
		return fmt.Sprintf(`INSERT INTO cargo_cus.screening_decision (tenant_id,case_id,decision_no,run_no,kind,reason,basis,report,report_detail,decided_by,decided_at,entered_at)
          VALUES ($1,%s,%d,1,'%s','x',%s,%s,%s,'%s',%s,now())`, c, no, kind, basis, report, detail, by, at)
	}
	run := func(c string, no int, outcome, lists, at string) string {
		return fmt.Sprintf(`INSERT INTO cargo_cus.screening_run (tenant_id,case_id,run_no,reason,subject_name,lists,outcome,screened_by,screened_at,entered_at)
          VALUES ($1,%s,%d,'x','Hamburg Import GmbH','%s','%s','x',%s,now())`, c, no, lists, outcome, at)
	}

	// lists and their versions
	raw("a list's revision by two", "23514 screening_list_change", `UPDATE cargo_cus.screening_list SET revision=revision+2 WHERE tenant_id=$1 AND list_id='CN-UEL'`)
	raw("a version that skips one", "23514 screening_version_next", version("CN-UEL", 5, "IMPORTED"), entry("CN-UEL", 5))
	raw("a version imported active", "23514 screening_version_next", version("CN-UEL", 2, "ACTIVE"), entry("CN-UEL", 2))
	raw("a version verified by its importer", "23514 screening_version_verified", version("CN-UEL", 2, "IMPORTED"), entry("CN-UEL", 2),
		`UPDATE cargo_cus.screening_list_version SET status='ACTIVE', verified_by='carla', verified_at=now() WHERE tenant_id=$1 AND list_id='CN-UEL' AND version=2`)
	raw("two versions imported", "23505 screening_version_one_imported", version("CN-UEL", 2, "IMPORTED"), entry("CN-UEL", 2), version("CN-UEL", 3, "IMPORTED"))
	raw("two versions active", "23505 screening_version_one_active", version("CN-UEL", 2, "IMPORTED"), entry("CN-UEL", 2),
		`UPDATE cargo_cus.screening_list_version SET status='ACTIVE', verified_by='chen', verified_at=now() WHERE tenant_id=$1 AND list_id='CN-UEL' AND version=2`)
	raw("an active version imported again", "23514 screening_version_change",
		`UPDATE cargo_cus.screening_list_version SET status='IMPORTED', verified_by=NULL, verified_at=NULL WHERE tenant_id=$1 AND list_id='US-EL'`)
	raw("a version without its entries", "23514 screening_versions_ordered", version("CN-UEL", 2, "IMPORTED"))
	raw("a version superseded by none", "23514 screening_versions_ordered",
		`UPDATE cargo_cus.screening_list_version SET status='SUPERSEDED' WHERE tenant_id=$1 AND list_id='US-EL'`)
	raw("an entry added to an active version", "23514 screening_entry_with_version", strings.Replace(entry("CN-UEL", 1), ",1,'Example", ",9,'Example", 1))

	// cases and runs
	raw("a second case of a subject", "23505 screening_case_of_subject",
		`INSERT INTO cargo_cus.screening_case (tenant_id,case_id,subject_kind,subject_id,created_at) VALUES ($1,'SC-X','PARTY','hamburg',now())`)
	raw("an order's address without its order", "23514 screening_case_order",
		`INSERT INTO cargo_cus.screening_case (tenant_id,case_id,subject_kind,subject_id,created_at) VALUES ($1,'SC-X','ORDER_ADDRESS','O-1:SHIPPER:ADDRESS',now())`)
	raw("a case's revision by two", "23514 screening_case_change", `UPDATE cargo_cus.screening_case SET revision=revision+2 WHERE tenant_id=$1 AND subject_id='hamburg'`)
	raw("a run that skips one", "23514 screening_run_next", run(of("hamburg"), 3, "CLEAR", "[]", "now()"))
	raw("a run dated before the last", "23514 screening_run_next", run(of("hamburg"), 2, "CLEAR", "[]", "now() - interval '1 day'"))
	raw("a run held without a match that holds", "23514 screening_run_outcome", run(of("hamburg"), 2, "HELD", "[]", "now()"))
	raw("a run clear with a match", "23514 screening_run_outcome", run(of("hamburg"), 2, "CLEAR", `[{"list_id":"US-EL","version":1}]`, "now()"),
		fmt.Sprintf(`INSERT INTO cargo_cus.screening_match (tenant_id,case_id,run_no,match_no,list_id,list_version,entry_no,entity,level,holds,matched_on)
          VALUES ($1,%s,2,1,'US-EL',1,1,'US-EL/x','HIGH',false,'name')`, of("hamburg")))
	raw("a foreign list's match that holds", "23514 screening_match_of_run", run(of("hamburg"), 2, "HELD", `[{"list_id":"US-EL","version":1}]`, "now()"),
		fmt.Sprintf(`INSERT INTO cargo_cus.screening_match (tenant_id,case_id,run_no,match_no,list_id,list_version,entry_no,entity,level,holds,matched_on)
          VALUES ($1,%s,2,1,'US-EL',1,1,'US-EL/x','HIGH',true,'name')`, of("hamburg")))
	raw("a match of a run written before", "23514 screening_match_of_run",
		fmt.Sprintf(`INSERT INTO cargo_cus.screening_match (tenant_id,case_id,run_no,match_no,list_id,list_version,entry_no,entity,level,holds,matched_on)
          VALUES ($1,%s,1,2,'US-EL',1,1,'US-EL/x','LOW',false,'name')`, of("hamburg")))
	raw("a match of a list the run did not read", "23514 screening_match_of_run", run(of("hamburg"), 2, "HELD", `[{"list_id":"US-EL","version":1}]`, "now()"),
		fmt.Sprintf(`INSERT INTO cargo_cus.screening_match (tenant_id,case_id,run_no,match_no,list_id,list_version,entry_no,entity,level,holds,matched_on)
          VALUES ($1,%s,2,1,'CN-UEL',1,1,'CN-UEL/x','HIGH',true,'name')`, of("hamburg")))

	// decisions
	raw("a release by the operator who entered the address", "23514 screening_decision_of_run", append(held("SC-Z", "'otto'"), decision("'SC-Z'", 1, "RELEASE", "otto", ""))...)
	raw("a review by the person who released", "23514 screening_decision_of_run", append(held("SC-Z", "NULL"), decision("'SC-Z'", 1, "RELEASE", "carla", ""),
		decision("'SC-Z'", 2, "REVIEW", "carla", ""))...)
	raw("a review without a release", "23514 screening_decision_of_run", append(held("SC-Z", "NULL"), decision("'SC-Z'", 1, "REVIEW", "chen", ""))...)
	raw("a decision dated before its run", "23514 screening_decision_of_run", append(held("SC-Z", "NULL"), decision("'SC-Z'", 1, "RELEASE", "carla", "early"))...)
	raw("a decision that skips one", "23514 screening_decision_of_run", append(held("SC-Z", "NULL"), decision("'SC-Z'", 2, "RELEASE", "carla", ""))...)
	raw("a release without its basis", "23514 screening_decision_fields", append(held("SC-Z", "NULL"), decision("'SC-Z'", 1, "RELEASE", "carla", "no basis"))...)
	raw("a decision on a run not held", "23514 screening_decision_of_run", decision(of("hamburg"), 1, "RELEASE", "carla", ""))
	raw("a second release of a run", "23514 screening_decision_of_run", decision(of("defense-x"), 3, "RELEASE", "chen", ""))
	raw("a decision after a confirmed hit", "23514 screening_decision_of_run", decision(of("defense-y"), 2, "RELEASE", "chen", ""))
	// the review of V2.155 and the thirty-seventh decision (二十四): lists verified and read whole; decisions tightened
	both := `[{"list_id":"CN-UEL","version":1},{"list_id":"US-EL","version":1}]`
	raw("a run that leaves out an active list", "23514 screening_run_lists", run(of("hamburg"), 2, "CLEAR", "[]", "now()"))
	raw("a match of a version not verified", "23514 screening_match_of_run", version("CN-UEL", 2, "IMPORTED"), entry("CN-UEL", 2),
		run(of("hamburg"), 2, "HELD", `[{"list_id":"CN-UEL","version":2},{"list_id":"US-EL","version":1}]`, "now()"),
		fmt.Sprintf(`INSERT INTO cargo_cus.screening_match (tenant_id,case_id,run_no,match_no,list_id,list_version,entry_no,entity,level,holds,matched_on)
          VALUES ($1,%s,2,1,'CN-UEL',2,1,'CN-UEL/x','HIGH',true,'name')`, of("hamburg")))
	raw("a review of a MEDIUM release", "23514 screening_decision_of_run", append(heldAt("SC-Z", "NULL", "MEDIUM"), decision("'SC-Z'", 1, "RELEASE", "carla", ""),
		decision("'SC-Z'", 2, "REVIEW", "chen", ""))...)
	raw("a review by the run's operator", "23514 screening_decision_of_run", append(held("SC-Z", "'otto'"), decision("'SC-Z'", 1, "RELEASE", "carla", ""),
		decision("'SC-Z'", 2, "REVIEW", "otto", ""))...)
	raw("a confirmation after a review", "23514 screening_decision_of_run", decision(of("defense-x"), 3, "CONFIRM", "chen", ""))
	raw("a release after a confirmed hit, on a later run", "23514 screening_decision_of_run",
		fmt.Sprintf(`INSERT INTO cargo_cus.screening_run (tenant_id,case_id,run_no,reason,subject_name,lists,outcome,screened_by,screened_at,entered_at)
          VALUES ($1,%s,2,'x','Example Defense Co','%s','HELD','x',now(),now())`, of("defense-y"), both),
		fmt.Sprintf(`INSERT INTO cargo_cus.screening_match (tenant_id,case_id,run_no,match_no,list_id,list_version,entry_no,entity,level,holds,matched_on)
          SELECT $1,%s,2,1,'CN-UEL',1,1,entity,'MEDIUM',true,'confirmed' FROM cargo_cus.screening_match WHERE tenant_id=$1 AND case_id=%s
          AND run_no=1 AND holds LIMIT 1`, of("defense-y"), of("defense-y")),
		strings.Replace(decision(of("defense-y"), 2, "RELEASE", "chen", ""), "VALUES ($1,"+of("defense-y")+",2,1,", "VALUES ($1,"+of("defense-y")+",2,2,", 1))
	raw("a run changed", "42501 ", `UPDATE cargo_cus.screening_run SET outcome='CLEAR' WHERE tenant_id=$1`)
	raw("a decision deleted", "42501 ", `DELETE FROM cargo_cus.screening_decision WHERE tenant_id=$1`)
	raw("an entry changed", "42501 ", `UPDATE cargo_cus.screening_list_entry SET name='x' WHERE tenant_id=$1`)
	raw("a list's title changed", "42501 ", `UPDATE cargo_cus.screening_list SET title='x' WHERE tenant_id=$1`)

	if dsn := os.Getenv("IDP_CARGO_MIGRATOR_DSN"); dsn != "" {
		conn, err := pgx.Connect(ctx, dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close(ctx)
		for change, want := range map[string]string{
			`UPDATE cargo_cus.screening_run SET outcome='CLEAR' WHERE tenant_id=$1`:                                               "cus_immutable",
			`UPDATE cargo_cus.screening_match SET holds=false WHERE tenant_id=$1`:                                                 "cus_immutable",
			`UPDATE cargo_cus.screening_list_entry SET name='x' WHERE tenant_id=$1`:                                               "cus_immutable",
			`DELETE FROM cargo_cus.screening_decision WHERE tenant_id=$1`:                                                         "cus_immutable",
			`DELETE FROM cargo_cus.screening_case WHERE tenant_id=$1`:                                                             "cus_immutable",
			`DELETE FROM cargo_cus.screening_list_version WHERE tenant_id=$1 AND list_id='US-EL'`:                                 "cus_immutable",
			`UPDATE cargo_cus.screening_list SET title='x', revision=revision+1 WHERE tenant_id=$1`:                               "screening_list_change",
			`UPDATE cargo_cus.screening_list_version SET sha256=repeat('cd',32) WHERE tenant_id=$1`:                               "screening_version_change",
			`UPDATE cargo_cus.screening_case SET subject_id='x', revision=revision+1 WHERE tenant_id=$1 AND subject_id='hamburg'`: "screening_case_change",
		} {
			tx, err := conn.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = tx.Exec(ctx, `SELECT set_config('app.tenant_id',$1,true)`, tenant); err == nil {
				_, err = tx.Exec(ctx, change, tenant)
			}
			_ = tx.Rollback(ctx)
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.ConstraintName != want || (want == "cus_immutable" && pg.Code != "23001") {
				t.Errorf("the migrator's %q: %v, want %q", change[:50], err, want)
			}
		}
	}
}

// 二十一 1, 4 (V2.155): six compliance people verify the same imported version at once: one makes it active, the
// version before superseded; six screens of a party at once on the new version record one run.
func TestScreeningRacesV2155(t *testing.T) {
	p, tenant := screeningWorld(t)
	as := func(actor string) context.Context {
		return identity.WithPrincipal(context.Background(), identity.Principal{TenantID: tenant, ActorID: actor, Permissions: []string{"cus:Read",
			"cus:" + cusapi.ActionImportScreeningList, "cus:" + cusapi.ActionVerifyScreeningList, "cus:" + cusapi.ActionScreenSubjects, "org:Read", "com:Read"}})
	}
	m, err := p.contexts(margins{floor: 2000})
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.cus.ImportScreeningList(as("carla"), cusapi.ImportScreeningList{CommandID: "import-2", TenantID: tenant, ActorID: "carla", ListID: "CN-UEL",
		Kind: "CN_UNRELIABLE_ENTITY", Title: "不可靠实体清单", SourceURL: "https://www.mofcom.gov.cn/unreliable-entity-list", RetrievedAt: time.Now().UTC(),
		SHA256: strings.Repeat("cd", 32), Entries: []cusapi.ScreeningListEntry{{Name: "Example Defense Ltd", Identifiers: []string{"HK-1234567"}, Country: "HK"},
			{Name: "Another Listed Trading Co", Country: "HK"}}, OccurredAt: time.Now().UTC()})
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
			actor := fmt.Sprintf("checker-%d", i)
			_, errs[i] = m.cus.VerifyScreeningList(as(actor), cusapi.VerifyScreeningList{CommandID: "verify-" + actor, TenantID: tenant, ActorID: actor,
				ListID: "CN-UEL", Version: 2, OccurredAt: time.Now().UTC()})
		}()
	}
	wg.Wait()
	ok := 0
	for i, err := range errs {
		switch {
		case err == nil:
			ok++
		case !errors.Is(err, cusapi.ErrConflict) && !errors.Is(err, cusapi.ErrRejected):
			t.Errorf("verify %d: %v", i, err)
		}
	}
	l, err := m.cus.GetScreeningList(as("carla"), cusapi.GetScreeningList{TenantID: tenant, ListID: "CN-UEL"})
	if ok != 1 || err != nil || len(l.Versions) != 2 || l.Versions[0].Status != "SUPERSEDED" || l.Versions[1].Status != "ACTIVE" {
		t.Fatalf("one verification wins (%d): %+v %v", ok, l, err)
	}
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = m.cus.ScreenParty(as("carla"), cusapi.ScreenParty{CommandID: fmt.Sprintf("screen-%d", i), TenantID: tenant, ActorID: "carla",
				PartyID: "defense-x", Reason: "the list's new version", OccurredAt: time.Now().UTC()})
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil && !errors.Is(err, cusapi.ErrConflict) {
			t.Errorf("screen %d: %v", i, err)
		}
	}
	db, err := p.newDB()
	if err != nil {
		t.Fatal(err)
	}
	var runs int
	err = (bento.TenantTransactor{DB: db, Tenant: tenant}).WithinTransaction(context.Background(), func(txCtx context.Context) error {
		e, err := db.RequireExecutor(txCtx)
		if err != nil {
			return err
		}
		return e.QueryRow(txCtx, `SELECT count(*) FROM cargo_cus.screening_run r JOIN cargo_cus.screening_case c USING (tenant_id, case_id)
            WHERE r.tenant_id=$1 AND c.subject_id='defense-x'`, tenant).Scan(&runs)
	})
	if err != nil || runs != 2 {
		t.Fatalf("the screens on the new version record one run: %d runs, %v", runs, err)
	}
	// V2.196: the compliance staff's reads name the entries matched, each in its own version; a gate's do not
	found, err := m.cus.ListScreeningOfSubjects(as("carla"), cusapi.ListScreeningOfSubjects{TenantID: tenant, PartyIDs: []string{"defense-x"}})
	if err != nil || len(found) != 1 || len(found[0].Runs) != 2 || len(found[0].Runs[1].Matches) == 0 || found[0].Runs[1].Matches[0].EntryName != "" {
		t.Fatalf("what a gate reads: %+v %v", found, err)
	}
	one, err := m.cus.GetScreeningCase(as("carla"), cusapi.GetScreeningCase{TenantID: tenant, CaseID: found[0].CaseID})
	if err != nil {
		t.Fatal(err)
	}
	versions := map[int]bool{}
	for _, r := range one.Runs {
		for _, x := range r.Matches {
			if versions[x.Version] = true; x.EntryName == "" || (x.ListID == "CN-UEL" && x.EntryName != "Example Defense Ltd") {
				t.Errorf("run %d, %s version %d entry %d is named %q", r.No, x.ListID, x.Version, x.EntryNo, x.EntryName)
			}
		}
	}
	if !versions[1] || !versions[2] {
		t.Errorf("the case matched versions %v", versions)
	}
	holds, err := m.cus.ListScreeningHolds(as("carla"), cusapi.ListScreeningHolds{TenantID: tenant})
	if err != nil || len(holds) == 0 {
		t.Fatalf("the cases held: %+v %v", holds, err)
	}
	for i, c := range holds {
		// 二十七 1: held since the first run of the hold, both runs of defense-x being held; the longest held first
		if c.HeldSince.IsZero() || (c.CaseID == one.CaseID && !c.HeldSince.Equal(one.Runs[0].At)) {
			t.Errorf("case %s is held since %v, its runs %+v", c.CaseID, c.HeldSince, c.Runs)
		}
		if i > 0 && holds[i-1].Status != cusapi.ScreeningConfirmed && c.Status != cusapi.ScreeningConfirmed && c.HeldSince.Before(holds[i-1].HeldSince) {
			t.Errorf("case %s, held since %v, comes after one held since %v", c.CaseID, c.HeldSince, holds[i-1].HeldSince)
		}
		for _, r := range c.Runs {
			for _, x := range r.Matches {
				if x.EntryName == "" {
					t.Errorf("case %s, entry %d of %s has no name", c.CaseID, x.EntryNo, x.ListID)
				}
			}
		}
	}
	first, err := m.cus.ListScreeningHolds(as("carla"), cusapi.ListScreeningHolds{TenantID: tenant, Limit: 1})
	if err != nil || len(first) != 1 || first[0].CaseID != holds[0].CaseID {
		t.Errorf("the longest held alone: %+v %v", first, err)
	}
	// 二十七 3: the entries of a version, for whoever checks it against its source
	entries := func(q cusapi.ListScreeningEntries) cusapi.ScreeningListEntries {
		q.TenantID, q.ListID = tenant, "CN-UEL"
		page, err := m.cus.ListScreeningEntries(as("carla"), q)
		if err != nil {
			t.Fatal(err)
		}
		return page
	}
	if p1 := entries(cusapi.ListScreeningEntries{Version: 2, Limit: 1}); len(p1.Items) != 1 || p1.Items[0].Name != "Example Defense Ltd" || p1.Items[0].Country != "HK" || p1.Next != "1" {
		t.Errorf("the first page of entries: %+v", p1)
	} else if p2 := entries(cusapi.ListScreeningEntries{Version: 2, Limit: 1, After: p1.Next}); len(p2.Items) != 1 || p2.Items[0].EntryNo != 2 || p2.Next != "" {
		t.Errorf("the last page of entries: %+v", p2)
	}
	if found := entries(cusapi.ListScreeningEntries{Version: 2, Text: " hk-123 "}); len(found.Items) != 1 || found.Items[0].EntryNo != 1 {
		t.Errorf("the entry of an identifier: %+v", found)
	}
	if found := entries(cusapi.ListScreeningEntries{Version: 2, Text: "100%"}); len(found.Items) != 0 {
		t.Errorf("a text nobody has: %+v", found)
	}
	if _, err := m.cus.ListScreeningEntries(as("carla"), cusapi.ListScreeningEntries{TenantID: tenant, ListID: "CN-UEL", Version: 9}); !errors.Is(err, cusapi.ErrNotFound) {
		t.Errorf("a version that is not there: %v", err)
	}
	// 二十四 1: the rescreen in batches of two, each subject on its own, until nothing is left on version 1
	next, batches := "", 0
	for more := true; more && batches < 20; batches++ {
		r, err := m.cus.RescreenAll(as("carla"), cusapi.RescreenAll{CommandID: fmt.Sprintf("rescreen-%d", batches), TenantID: tenant, ActorID: "carla",
			Reason: "the list's version 2", After: next, Limit: 2, OccurredAt: time.Now().UTC()})
		if err != nil {
			t.Fatalf("batch %d: %v", batches, err)
		}
		next, more = r.Next, r.More
	}
	var stale int
	err = (bento.TenantTransactor{DB: db, Tenant: tenant}).WithinTransaction(context.Background(), func(txCtx context.Context) error {
		e, err := db.RequireExecutor(txCtx)
		if err != nil {
			return err
		}
		return e.QueryRow(txCtx, `SELECT count(*) FROM cargo_cus.screening_case c WHERE c.tenant_id=$1 AND NOT (SELECT r.lists FROM cargo_cus.screening_run r
            WHERE r.tenant_id = c.tenant_id AND r.case_id = c.case_id ORDER BY r.run_no DESC LIMIT 1) @> '[{"list_id":"CN-UEL","version":2}]'`, tenant).Scan(&stale)
	})
	if err != nil || stale != 0 || batches < 2 {
		t.Fatalf("after %d batches, %d cases still on version 1: %v", batches, stale, err)
	}
}
