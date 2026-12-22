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
	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
)

// releaseWorld walks the release cases of the stage 7 walk in a tenant of its own: REL-H01 closed, REL-H02 authorized
// in force (its instruction PREPARED, an original reported surrendered).
func releaseWorld(t *testing.T) (*Platform, string, string, APIConfig) {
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
	tenant := uniqueTenant("cargo-release-")
	var out strings.Builder
	if err := (Stage4Walk{Name: "cargo-release", run: (*Walk).cargoRelease}).Run(srv.URL, tenant, cfg, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	return p, tenant, srv.URL, cfg
}

// 验收标准_阶段7_报关与舱单.md 二十, doc/000007: each database rule of the release cases, written by hand on the
// application role; what the application role may not change, by the migrator.
func TestCargoReleaseDatabaseRulesV2154(t *testing.T) {
	p, tenant, _, _ := releaseWorld(t)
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
	check := func(c string, no int, results ...string) []string {
		out := []string{fmt.Sprintf(`INSERT INTO cargo_doc.release_check (tenant_id,case_id,check_no,document_version,checked_by,checked_at,entered_at)
          VALUES ($1,'%s',%d,1,'x',now(),now())`, c, no)}
		for i, cond := range []string{"CUSTOMS", "DOCUMENT_CONTROL", "CREDIT", "SCREENING"} {
			r := "PASSED"
			if i < len(results) {
				r = results[i]
			}
			out = append(out, fmt.Sprintf(`INSERT INTO cargo_doc.release_check_condition (tenant_id,case_id,check_no,condition,result,basis)
              VALUES ($1,'%s',%d,'%s','%s','x')`, c, no, cond, r))
		}
		return out
	}
	next := func(c, table, column string) int {
		var n int
		err := (bento.TenantTransactor{DB: db, Tenant: tenant}).WithinTransaction(ctx, func(txCtx context.Context) error {
			e, err := db.RequireExecutor(txCtx)
			if err != nil {
				return err
			}
			return e.QueryRow(txCtx, fmt.Sprintf(`SELECT coalesce(max(%s),0)+1 FROM cargo_doc.%s WHERE tenant_id=$1 AND case_id='%s'`, column, table, c), tenant).Scan(&n)
		})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	revoke := []string{`INSERT INTO cargo_doc.release_revocation (tenant_id,case_id,authorization_no,reason,late,revoked_by,revoked_at,entered_at)
        VALUES ($1,'REL-H02',1,'x',false,'x',now(),now())`, fmt.Sprintf(`INSERT INTO cargo_doc.release_sending (tenant_id,case_id,sending_no,kind,authorization_no,
        recipient_party_id,channel,template,pdf_sha256,status,prepared_by,prepared_at,entered_at)
        VALUES ($1,'REL-H02',%d,'REVOCATION',1,'agent-de','EMAIL_PDF','T','%s','PREPARED','x',now(),now())`, next("REL-H02", "release_sending", "sending_no"), sha)}
	authorization := func(no, checkNo int) string {
		return fmt.Sprintf(`INSERT INTO cargo_doc.release_authorization (tenant_id,case_id,authorization_no,check_no,agent_party_id,release_to,authorized_by,
          authorized_at,entered_at) VALUES ($1,'REL-H02',%d,%d,'agent-de','x','x',now(),now())`, no, checkNo)
	}
	h02 := next("REL-H02", "release_check", "check_no")
	raw("a case of another kind than its document", "23514 release_case_opened",
		`INSERT INTO cargo_doc.release_case (tenant_id,case_id,document_id,kind,shipment_id,legal_entity_id,release_type,original_count,status,opened_by,opened_at,
           entered_at) VALUES ($1,'REL-X','DOC-HBL-H01','HAWB','SH-H01','LE','EXPRESS',0,'OPEN','x',now(),now())`)
	raw("a second open case of a document", "23505 release_case_one_open",
		`INSERT INTO cargo_doc.release_case (tenant_id,case_id,document_id,kind,shipment_id,legal_entity_id,release_type,original_count,status,opened_by,opened_at,
           entered_at) VALUES ($1,'REL-X','DOC-HBL-H02','HBL','SH-H02','LE','ORIGINALS',3,'OPEN','x',now(),now())`)
	raw("a case closed while authorized", "23514 release_case_change",
		`UPDATE cargo_doc.release_case SET status='CLOSED', close_reason='x', closed_by='x', closed_at=now(), revision=revision+1 WHERE tenant_id=$1 AND case_id='REL-H02'`)
	raw("a check of a closed case", "23514 release_case_open", check("REL-H01", next("REL-H01", "release_check", "check_no"))...)
	raw("a check that skips one", "23514 release_check_next", check("REL-H02", h02+1)...)
	raw("a check without its conditions", "23514 release_check_conditions", check("REL-H02", h02)[0])
	raw("an authorization while one is in force", "23514 release_authorization_in_force", append(check("REL-H02", h02), authorization(2, h02))...)
	raw("an authorization on a check that does not pass", "23514 release_authorization_check",
		append(append(cloned(revoke), check("REL-H02", h02, "PASSED", "FAILED")...), authorization(2, h02))...)
	raw("an authorization without its instruction", "23514 release_sent", append(append(cloned(revoke), check("REL-H02", h02)...), authorization(2, h02))...)
	raw("a revocation said late without a release reported", "23514 release_revocation_of_authorization",
		`INSERT INTO cargo_doc.release_revocation (tenant_id,case_id,authorization_no,reason,late,revoked_by,revoked_at,entered_at)
         VALUES ($1,'REL-H02',1,'x',true,'x',now(),now())`)
	raw("a revocation without its notice", "23514 release_sent", revoke[0])
	raw("a second instruction of an authorization", "23514 release_sending_of_authorization", fmt.Sprintf(`INSERT INTO cargo_doc.release_sending (tenant_id,case_id,
        sending_no,kind,authorization_no,recipient_party_id,channel,template,pdf_sha256,status,prepared_by,prepared_at,entered_at)
        VALUES ($1,'REL-H02',%d,'INSTRUCTION',1,'agent-de','EMAIL_PDF','T','%s','PREPARED','x',now(),now())`, next("REL-H02", "release_sending", "sending_no"), sha))
	raw("an outcome that skips one", "23514 release_outcome_next", `INSERT INTO cargo_doc.release_sending_outcome (tenant_id,case_id,sending_no,outcome_no,outcome,
        reference,recorded_by,recorded_at,entered_at) VALUES ($1,'REL-H02',1,5,'SENT','x','x',now(),now())`)
	raw("SENT without its reference", "23514 release_sending_outcome_reference", `INSERT INTO cargo_doc.release_sending_outcome (tenant_id,case_id,sending_no,
        outcome_no,outcome,reference,recorded_by,recorded_at,entered_at) VALUES ($1,'REL-H02',1,1,'SENT',NULL,'x',now(),now())`)
	raw("a sending's status without its outcome", "23514 release_sending_status",
		`UPDATE cargo_doc.release_sending SET status='SENT' WHERE tenant_id=$1 AND case_id='REL-H02' AND sending_no=1`)
	report := func(kind, authorization, serial, to string) string {
		return fmt.Sprintf(`INSERT INTO cargo_doc.release_report (tenant_id,case_id,report_no,kind,authorization_no,original_serial,delivered_to,reported_at,
          evidence_reference,evidence_sha256,recorded_by,recorded_at,entered_at) VALUES ($1,'REL-H02',%d,'%s',%s,%s,%s,now(),'x','%s','x',now(),now())`,
			next("REL-H02", "release_report", "report_no"), kind, authorization, serial, to, sha)
	}
	raw("an original the document does not have", "23514 release_report_of_case", report("ORIGINAL_SURRENDERED", "NULL", "5", "NULL"))
	raw("an original reported twice", "23505 release_report_original_once", report("ORIGINAL_SURRENDERED", "NULL", "2", "NULL"))
	raw("a release under another authorization", "23514 release_report_of_case", report("RELEASED", "7", "NULL", "'x'"))
	raw("a report of a released cargo without to whom", "23514 release_report_kind", report("RELEASED", "1", "NULL", "NULL"))
	raw("a check changed", "42501 ", `UPDATE cargo_doc.release_check_condition SET result='PASSED' WHERE tenant_id=$1`)
	raw("a sending's digest changed", "42501 ", fmt.Sprintf(`UPDATE cargo_doc.release_sending SET pdf_sha256='%s' WHERE tenant_id=$1`, strings.Repeat("cd", 32)))
	if dsn := os.Getenv("IDP_CARGO_MIGRATOR_DSN"); dsn != "" {
		conn, err := pgx.Connect(ctx, dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close(ctx)
		for change, want := range map[string]string{
			`UPDATE cargo_doc.release_check_condition SET result='PASSED' WHERE tenant_id=$1`:                     "",
			`DELETE FROM cargo_doc.release_report WHERE tenant_id=$1`:                                             "",
			`UPDATE cargo_doc.release_sending SET channel='PORTAL' WHERE tenant_id=$1`:                            "release_sending_frozen",
			`UPDATE cargo_doc.release_case SET document_id='DOC-HBL-H01', revision=revision+1 WHERE tenant_id=$1`: "release_case_change",
			`UPDATE cargo_doc.release_authorization SET valid_until=now() + interval '1 day' WHERE tenant_id=$1`:  "",
			`DELETE FROM cargo_doc.release_case WHERE tenant_id=$1 AND case_id='REL-H01'`:                         "",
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
			if !errors.As(err, &pg) || pg.ConstraintName != want || (want == "" && pg.Code != "23001") {
				t.Errorf("the migrator's %q: %v, want %q", change[:50], err, want)
			}
		}
	} else {
		t.Error("IDP_CARGO_MIGRATOR_DSN is not set: the triggers behind the grants are not tested")
	}
}

func cloned(xs []string) []string { return append([]string(nil), xs...) }

// V2.154: authorizations of one case racing at one revision: one authorizes, the others conflict, none faults.
func TestCargoReleaseRacesV2154(t *testing.T) {
	p, tenant, _, _ := releaseWorld(t)
	ctx := identity.WithPrincipal(context.Background(), identity.Principal{TenantID: tenant, ActorID: "docs-1", Permissions: []string{"doc:*", "com:Read"}})
	m, err := p.contexts(margins{floor: 2000})
	if err != nil {
		t.Fatal(err)
	}
	c, err := m.doc.GetCargoRelease(ctx, docapi.GetCargoRelease{TenantID: tenant, CaseID: "REL-H02"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.doc.RevokeCargoRelease(ctx, docapi.RevokeCargoRelease{CommandID: "rev", TenantID: tenant, ActorID: "docs-1", CaseID: "REL-H02",
		ExpectedRevision: c.Revision, Reason: "a race to come", Channel: docapi.ChannelEmailPDF, OccurredAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	c, _ = m.doc.GetCargoRelease(ctx, docapi.GetCargoRelease{TenantID: tenant, CaseID: "REL-H02"})
	const n = 6
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = m.doc.AuthorizeCargoRelease(ctx, docapi.AuthorizeCargoRelease{CommandID: fmt.Sprintf("auth-%d", i), TenantID: tenant, ActorID: "docs-1",
				CaseID: "REL-H02", ExpectedRevision: c.Revision, AgentPartyID: "agent-de", ReleaseTo: "the holder of original 2", Channel: docapi.ChannelEmailPDF,
				OccurredAt: time.Now().UTC()})
		}()
	}
	wg.Wait()
	ok := 0
	for i, err := range errs {
		switch {
		case err == nil:
			ok++
		case !errors.Is(err, docapi.ErrConflict):
			t.Fatalf("authorization %d: %v", i, err)
		}
	}
	c, err = m.doc.GetCargoRelease(ctx, docapi.GetCargoRelease{TenantID: tenant, CaseID: "REL-H02"})
	if ok != 1 || err != nil || len(c.Authorizations) != 2 || c.Phase != docapi.ReleasePhaseAuthorized {
		t.Fatalf("%d authorized: %d authorizations, %s, %v", ok, len(c.Authorizations), c.Phase, err)
	}
}
