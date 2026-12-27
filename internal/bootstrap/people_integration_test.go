//go:build integration

package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// 验收标准_阶段12 六 1, 2 (V2.199): whoever asks who it is with a name in the token is one of the tenant's people, by the
// name the token has now; the tenant's others read the name, no other tenant does; without a name nothing is kept.
func TestThePeopleWhoSignedInOnPostgres(t *testing.T) {
	p := openPlatform(t)
	cfg := APIConfig{TokenKey: []byte("api-test-key-of-thirty-two-bytes!!"), TokenIssuer: "idp-cargo-test", TokenAudience: "idp-cargo-api",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), MarginFloorBP: 2000}
	h, err := p.API(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	get := func(path, token string, out any) int {
		t.Helper()
		req, _ := http.NewRequest("GET", srv.URL+path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if out != nil && res.StatusCode == 200 {
			if err = json.NewDecoder(res.Body).Decode(out); err != nil {
				t.Fatal(err)
			}
		}
		return res.StatusCode
	}
	session := func(tenant, actor, name, role string) string {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"tenant_id": tenant, "actor_id": actor, "name": name, "roles": []string{role}})
		res, err := http.Post(srv.URL+"/dev/sessions", "application/json", strings.NewReader(string(body)))
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var s DevSessionToken
		if err = json.NewDecoder(res.Body).Decode(&s); err != nil || s.Token == "" {
			t.Fatalf("a session: %d %v", res.StatusCode, err)
		}
		return s.Token
	}
	type person struct {
		ActorID string   `json:"actor_id"`
		Name    string   `json:"name"`
		Roles   []string `json:"roles"`
		Recent  bool     `json:"recent"`
	}
	people := func(token string) []person {
		t.Helper()
		var list struct{ Items []person }
		if code := get("/v1/people", token, &list); code != 200 {
			t.Fatalf("/v1/people: %d", code)
		}
		return list.Items
	}
	tenant, other := uniqueTenant("people-"), uniqueTenant("people-other-")
	const dora = "0b8f7c1e-0000-4000-8000-000000000001"
	docs := session(tenant, dora, "单证 Dora", "docs")
	if got := people(docs); len(got) != 0 {
		t.Fatalf("before anyone asked who it is: %+v", got)
	}
	for range 2 {
		if code := get("/v1/me", docs, nil); code != 200 {
			t.Fatalf("/v1/me: %d", code)
		}
	}
	want := []person{{dora, "单证 Dora", []string{"docs"}, true}}
	ops := session(tenant, "ops-1", "Otto", "ops")
	if got := people(ops); !reflect.DeepEqual(got, want) {
		t.Fatalf("a colleague reads: %+v", got)
	}
	// another name and role at the next sign-in, seen last
	get("/v1/me", ops, nil)
	get("/v1/me", session(tenant, dora, "李朵", "ops-supervisor"), nil)
	want = []person{{dora, "李朵", []string{"ops-supervisor"}, true}, {"ops-1", "Otto", []string{"ops"}, true}}
	if got := people(docs); !reflect.DeepEqual(got, want) {
		t.Fatalf("renamed at the platform: %+v", got)
	}
	stranger := session(other, "x-1", "Xenia", "admin")
	get("/v1/me", stranger, nil)
	if got := people(stranger); len(got) != 1 || got[0].ActorID != "x-1" {
		t.Fatalf("another tenant reads: %+v", got)
	}
	db, err := p.newDB()
	if err != nil {
		t.Fatal(err)
	}
	store, ctx := People{DB: db}, context.Background()
	if err = store.Seen(ctx, identity.Principal{TenantID: tenant, ActorID: "nameless"}); err != nil {
		t.Fatal(err)
	}
	if got := people(docs); len(got) != 2 {
		t.Fatalf("a token without a name: %+v", got)
	}

	// 六 7: a personal data request finds the person by the name, however written
	found, err := store.FindPersonalData(ctx, tenant, kernel.NewPersonalDataValues([]string{"  李朵 "}, nil, nil))
	if err != nil || len(found) != 1 || found[0].Subject != dora || found[0].Context != "PLATFORM" || found[0].Kind != "PERSON" || !found[0].ToCheck() {
		t.Fatalf("found by name: %+v %v", found, err)
	}
	if none, err := store.FindPersonalData(ctx, tenant, kernel.NewPersonalDataValues(nil, []string{"021 5555 0001"}, nil)); err != nil || len(none) != 0 {
		t.Fatalf("a phone finds no account: %+v %v", none, err)
	}
	if kept, err := store.ReadPersonalData(ctx, tenant, dora); err != nil || len(kept) != 1 || kept[0].Values["name"] != "李朵" {
		t.Fatalf("what is kept: %+v %v", kept, err)
	}
	if gone, err := store.ReadPersonalData(ctx, tenant, "nameless"); err != nil || len(gone) != 0 {
		t.Fatalf("nobody kept: %+v %v", gone, err)
	}
}

// 验收标准_阶段12 六 1, 6 (V2.199): the database stamps the times, writes a person once a day, and deletes nobody seen in
// the last three years.
func TestThePeopleAreKeptThreeYearsOnPostgres(t *testing.T) {
	p := openPlatform(t)
	db, err := p.newDB()
	if err != nil {
		t.Fatal(err)
	}
	ctx, tenant, store := context.Background(), uniqueTenant("people-kept-"), People{DB: db}
	conn, err := pgx.Connect(ctx, os.Getenv("IDP_CARGO_MIGRATOR_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	// seen sets when a person was seen, which the application cannot
	seen := func(actor, ago string) {
		t.Helper()
		tx, err := conn.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, sql := range []string{`SET LOCAL session_replication_role = replica`, `SELECT set_config('app.tenant_id','` + tenant + `',true)`,
			`UPDATE cargo_platform.person SET first_seen_at=now()-interval '` + ago + `', last_seen_at=now()-interval '` + ago + `' WHERE tenant_id='` + tenant + `' AND actor_id='` + actor + `'`} {
			if _, err = tx.Exec(ctx, sql); err != nil {
				break
			}
		}
		if err = errors.Join(err, tx.Commit(ctx)); err != nil {
			t.Fatal(err)
		}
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
	ago := func(actor string) (days int) {
		t.Helper()
		err := bento.TenantTransactor{DB: db, Tenant: tenant}.WithinTransaction(ctx, func(txCtx context.Context) error {
			e, err := db.RequireExecutor(txCtx)
			if err != nil {
				return err
			}
			return e.QueryRow(txCtx, `SELECT extract(day FROM now()-last_seen_at)::int FROM cargo_platform.person WHERE tenant_id=$1 AND actor_id=$2`, tenant, actor).Scan(&days)
		})
		if err != nil {
			t.Fatal(err)
		}
		return days
	}
	for _, id := range []string{"old", "young", "today"} {
		if err = store.Seen(ctx, identity.Principal{TenantID: tenant, ActorID: id, Name: "Person " + id, Roles: []string{"ops", "ops", "docs"}}); err != nil {
			t.Fatal(err)
		}
	}
	seen("old", "3 years 1 day")
	seen("young", "2 years 364 days")
	seen("today", "3 hours")
	before := ago("young")
	if n, err := store.Purge(ctx, tenant, 10); err != nil || n != 1 {
		t.Fatalf("the purge: %d %v", n, err)
	}
	list, err := store.List(ctx, tenant)
	if err != nil || len(list) != 2 || list[0].ActorID != "today" || !list[0].Recent || list[1].ActorID != "young" || list[1].Recent || !reflect.DeepEqual(list[1].Roles, []string{"docs", "ops"}) {
		t.Fatalf("who is left: %+v %v", list, err)
	}
	// seen again: the day is written; a second time the same day, not
	if err = store.Seen(ctx, identity.Principal{TenantID: tenant, ActorID: "young", Name: "Person young", Roles: []string{"docs", "ops"}}); err != nil || before < 1000 || ago("young") != 0 {
		t.Fatalf("seen again: %v, %d days before, %d now", err, before, ago("young"))
	}
	writes := func(id, name string, back string) (written bool) {
		t.Helper()
		seen(id, back)
		at := func() (row string) {
			if err := conn.QueryRow(ctx, `SELECT xmin::text FROM cargo_platform.person WHERE tenant_id=$1 AND actor_id=$2`, tenant, id).Scan(&row); err != nil {
				t.Fatal(err)
			}
			return row
		}
		was := at()
		if err := store.Seen(ctx, identity.Principal{TenantID: tenant, ActorID: id, Name: name, Roles: []string{"ops", "docs"}}); err != nil {
			t.Fatal(err)
		}
		return at() != was
	}
	if writes("today", "Person today", "23 hours") || !writes("today", "Person today", "25 hours") || !writes("today", "Another name", "1 hour") {
		t.Fatal("a person is written once a day, or at once when the name changed")
	}
	// a request that finds more people than it lists says so (V2.199's review, L3)
	if err = raw(`INSERT INTO cargo_platform.personal_data_request (tenant_id,request_id,kind,requester_reference,looked_for,hits,incomplete,status,opened_by,opened_at)
          VALUES ($1,'PDR-' || md5($1),'ACCESS','R-1','{name}','[]','{PLATFORM}','OPEN','p-1',now())`); err != nil {
		t.Fatal(err)
	}
	var pgErr *pgconn.PgError
	if err = raw(`DELETE FROM cargo_platform.person WHERE tenant_id=$1`); !errors.As(err, &pgErr) || pgErr.ConstraintName != "person_kept" {
		t.Fatalf("a person seen lately deleted: %v", err)
	}
	if err = raw(`UPDATE cargo_platform.person SET first_seen_at=now() WHERE tenant_id=$1`); !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Fatalf("the first sign-in rewritten: %v", err)
	}
}
