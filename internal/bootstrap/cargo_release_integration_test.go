//go:build integration

package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"go.idp.xyz/idp-bento-go/eventing"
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
        VALUES ($1,'REL-H02',%d,'REVOCATION',1,'agent-de','EMAIL_PDF','IDP-REL-REVOKE-V1','%s','PREPARED','x',now(),now())`, next("REL-H02", "release_sending", "sending_no"), sha)}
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
	// the recheck of V2.154 (N1): an authorization backdated into the time the one before was in force, now expired
	dated := func(no int, at string) []string {
		out := check("REL-N", no)
		for i := range out {
			out[i] = strings.Replace(out[i], "now(),now())", at+","+at+")", 1)
		}
		return out
	}
	expired := append([]string{`INSERT INTO cargo_doc.release_case (tenant_id,case_id,document_id,kind,shipment_id,legal_entity_id,release_type,original_count,
        status,opened_by,opened_at,entered_at) VALUES ($1,'REL-N','DOC-HBL-H01','HBL','SH-H01','LE','EXPRESS',0,'OPEN','x',now() - interval '10 hours',
        now() - interval '10 hours')`}, dated(1, "now() - interval '10 hours'")...)
	expired = append(expired, `INSERT INTO cargo_doc.release_authorization (tenant_id,case_id,authorization_no,check_no,agent_party_id,release_to,authorized_by,
        authorized_at,valid_until,entered_at) VALUES ($1,'REL-N',1,1,'agent-de','x','x',now() - interval '10 hours',now() - interval '1 hour',now() - interval '10 hours')`)
	expired = append(expired, dated(2, "now() - interval '2 hours'")...)
	raw("an authorization backdated into one expired since", "23514 release_authorization_in_force", append(expired,
		`INSERT INTO cargo_doc.release_authorization (tenant_id,case_id,authorization_no,check_no,agent_party_id,release_to,authorized_by,
          authorized_at,entered_at) VALUES ($1,'REL-N',2,2,'agent-de','x','x',now() - interval '2 hours',now())`)...)
	raw("an authorization on a check that does not pass", "23514 release_authorization_check",
		append(append(cloned(revoke), check("REL-H02", h02, "PASSED", "FAILED")...), authorization(2, h02))...)
	raw("an authorization without its instruction", "23514 release_sent", append(append(cloned(revoke), check("REL-H02", h02)...), authorization(2, h02))...)
	raw("a revocation said late without a release reported", "23514 release_revocation_of_authorization",
		`INSERT INTO cargo_doc.release_revocation (tenant_id,case_id,authorization_no,reason,late,revoked_by,revoked_at,entered_at)
         VALUES ($1,'REL-H02',1,'x',true,'x',now(),now())`)
	raw("a revocation without its notice", "23514 release_sent", revoke[0])
	raw("a second instruction of an authorization", "23514 release_sending_of_authorization", fmt.Sprintf(`INSERT INTO cargo_doc.release_sending (tenant_id,case_id,
        sending_no,kind,authorization_no,recipient_party_id,channel,template,pdf_sha256,status,prepared_by,prepared_at,entered_at)
        VALUES ($1,'REL-H02',%d,'INSTRUCTION',1,'agent-de','EMAIL_PDF','IDP-REL-V1','%s','PREPARED','x',now(),now())`, next("REL-H02", "release_sending", "sending_no"), sha))
	raw("a notice on the instruction's template", "23514 release_sending_of_authorization", revoke[0], strings.Replace(revoke[1], "IDP-REL-REVOKE-V1", "IDP-REL-V1", 1))
	// the review of V2.154 (H2, L2): a record dated ahead of the database's clock; a case on another shipment
	raw("a revocation dated ahead of the clock", "23514 release_time_ahead", strings.Replace(revoke[0], "now(),now())", "now() + interval '1 day',now())", 1))
	raw("a case on another shipment than its document's", "23514 release_case_opened",
		`INSERT INTO cargo_doc.release_case (tenant_id,case_id,document_id,kind,shipment_id,legal_entity_id,release_type,original_count,status,opened_by,opened_at,
           entered_at) VALUES ($1,'REL-X','DOC-HBL-H01','HBL','SH-H02','LE','EXPRESS',0,'OPEN','x',now(),now())`)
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
	released := report("RELEASED", "1", "NULL", "'x'")
	again := strings.Replace(released, fmt.Sprintf("'REL-H02',%d,", next("REL-H02", "release_report", "report_no")),
		fmt.Sprintf("'REL-H02',%d,", next("REL-H02", "release_report", "report_no")+1), 1)
	raw("a release reported twice under an authorization", "23505 release_report_released_once", released, again)
	raw("a case closed after its release reported, dated ahead", "23514 release_case_change", released,
		`UPDATE cargo_doc.release_case SET status='CLOSED', close_reason='x', closed_by='x', closed_at=now() + interval '1 day', revision=revision+1
         WHERE tenant_id=$1 AND case_id='REL-H02'`)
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

// 二十 7–8, 二十二 1–2 and the review of V2.154 (H1, M5): the worker's review writes. H01's bill is authorized for
// release, then issued again: the worker's review on DOC's event records the document control failing (the
// authorization was on the version before), the case's phase is CONDITIONS_CHANGED and on the to-do list; a check by
// hand does not bring it back; the event delivered again records nothing. The agent's release under that authorization
// spends it: off the to-do list, the case closes without a revocation. A case of a cancelled document with none live is
// closed by the review.
func TestCargoReleaseReviewV2154(t *testing.T) {
	p, tenant, _, _ := releaseWorld(t)
	ctx := identity.WithPrincipal(context.Background(), identity.Principal{TenantID: tenant, ActorID: "docs-1", Permissions: []string{"doc:*",
		"doc:" + docapi.ActionOverrideCreditCheck, "com:Read", "sea:Read", "air:Read", "phy:Read", "ful:Read", "book:Read", "fin:Read", "org:Read", "cus:Read"}})
	docs2 := identity.WithPrincipal(context.Background(), identity.Principal{TenantID: tenant, ActorID: "docs-2", Permissions: []string{"doc:*",
		"doc:" + docapi.ActionOverrideCreditCheck, "com:Read", "sea:Read", "air:Read", "phy:Read", "ful:Read", "book:Read", "fin:Read", "org:Read", "cus:Read"}})
	m, err := p.contexts(margins{floor: 2000})
	if err != nil {
		t.Fatal(err)
	}
	var logged strings.Builder
	w, err := p.CaseWorker(slog.New(slog.NewTextHandler(&logged, &slog.HandlerOptions{Level: slog.LevelError})))
	if err != nil {
		t.Fatal(err)
	}
	must := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	get := func(id string) docapi.CargoRelease {
		t.Helper()
		c, err := m.doc.GetCargoRelease(ctx, docapi.GetCargoRelease{TenantID: tenant, CaseID: id})
		must("read "+id, err)
		return c
	}
	review := func(event, typ string, payload map[string]string) {
		t.Helper()
		b, _ := json.Marshal(payload)
		w.reviewReleases(context.Background(), eventing.Envelope{ID: eventing.EventID(event), Source: docapi.Source, Type: eventing.EventType(typ), Scope: tenant, Payload: b})
		if logged.Len() > 0 {
			t.Fatalf("the review failed: %s", logged.String())
		}
	}
	toRevoke := func(id string) bool {
		t.Helper()
		rows, err := m.doc.ListCargoReleasesToRevoke(ctx, docapi.ListCargoReleasesToRevoke{TenantID: tenant, Limit: 50})
		must("to revoke", err)
		return slices.ContainsFunc(rows, func(c docapi.CargoRelease) bool { return c.CaseID == id })
	}
	now := func() time.Time { return time.Now().UTC() }

	if rows := releaseListHolds(t, ctx, m.doc, tenant); rows["REL-H01"].ReportedAt.IsZero() || !rows["REL-H01"].LateRevocation || len(rows) != 2 { // V2.192
		t.Fatalf("the rows: %+v", rows)
	}
	// H01 again: a case on its bill, the credit overridden, authorized
	r, err := m.doc.OpenCargoRelease(ctx, docapi.OpenCargoRelease{CommandID: "open-b", TenantID: tenant, ActorID: "docs-1", CaseID: "REL-H01-B",
		DocumentID: "DOC-HBL-H01", OccurredAt: now()})
	must("open", err)
	// the credit by the roles as they are: the finance manager's, not the documents staff's nor another finance person's (V2.192)
	override := docapi.OverrideCargoReleaseCredit{CommandID: "credit-b", TenantID: tenant, CaseID: "REL-H01-B", ExpectedRevision: r.Revision,
		Reason: "the controller approved the credit", OccurredAt: now()}
	for _, role := range []string{"docs", "finance", "finance-manager"} {
		override.ActorID = role + "-1"
		r, err = m.doc.OverrideCargoReleaseCredit(identity.WithPrincipal(context.Background(), identity.Principal{TenantID: tenant, ActorID: override.ActorID,
			Permissions: Roles[role]}), override)
		if role != "finance-manager" && !errors.Is(err, docapi.ErrUnauthorized) {
			t.Fatalf("a credit override by %s: %v", role, err)
		}
	}
	must("credit override", err)
	releaseListHolds(t, ctx, m.doc, tenant) // V2.192
	r, err = m.doc.CheckCargoRelease(ctx, docapi.CheckCargoRelease{CommandID: "check-b", TenantID: tenant, ActorID: "docs-1", CaseID: "REL-H01-B",
		ExpectedRevision: r.Revision, OccurredAt: now()})
	must("check", err)
	releaseListHolds(t, ctx, m.doc, tenant) // V2.192
	r, err = m.doc.AuthorizeCargoRelease(ctx, docapi.AuthorizeCargoRelease{CommandID: "auth-b", TenantID: tenant, ActorID: "docs-1", CaseID: "REL-H01-B",
		ExpectedRevision: r.Revision, AgentPartyID: "agent-de", Channel: docapi.ChannelEmailPDF, OccurredAt: now()})
	if err != nil || r.Phase != docapi.ReleasePhaseAuthorized {
		t.Fatalf("authorized: %+v %v", r, err)
	}
	_, err = m.doc.OverrideCargoReleaseCredit(ctx, docapi.OverrideCargoReleaseCredit{CommandID: "credit-b2", TenantID: tenant, ActorID: "docs-1",
		CaseID: "REL-H01-B", ExpectedRevision: r.Revision, Reason: "again", OccurredAt: now()})
	if err != nil {
		t.Fatalf("an override while FIN has no decision is recorded: %v", err)
	}
	r.Revision++
	releaseListHolds(t, ctx, m.doc, tenant) // V2.192
	// nothing changed: the review records nothing
	checks := len(get("REL-H01-B").Checks)
	review("E-0", docapi.TransportDocumentIssued, map[string]string{"subject_id": "DOC-HBL-H01", "shipment_id": "SH-H01"})
	if c := get("REL-H01-B"); len(c.Checks) != checks || c.Phase != docapi.ReleasePhaseAuthorized {
		t.Fatalf("a review with nothing changed: %d checks, %s", len(c.Checks), c.Phase)
	}

	// the bill issued again (version 2)
	d, err := m.doc.GetTransportDocument(ctx, docapi.GetTransportDocument{TenantID: tenant, DocumentID: "DOC-HBL-H01"})
	must("the bill", err)
	_, err = m.doc.OpenDocumentAmendment(ctx, docapi.OpenDocumentAmendment{CommandID: "amend-h01", TenantID: tenant, ActorID: "docs-1", DocumentID: "DOC-HBL-H01",
		ExpectedRevision: d.Revision, Reason: "the consignee's address corrected", OccurredAt: now()})
	must("open the amendment", err)
	_, err = m.doc.ApproveTransportDocument(docs2, docapi.ApproveTransportDocument{CommandID: "approve-h01", TenantID: tenant, ActorID: "docs-2",
		DocumentID: "DOC-HBL-H01", ExpectedRevision: d.Revision + 1, OccurredAt: now()})
	must("approve the amendment", err)
	_, err = m.doc.IssueDocumentAmendment(docs2, docapi.IssueDocumentAmendment{CommandID: "issue-h01", TenantID: tenant, ActorID: "docs-2", DocumentID: "DOC-HBL-H01",
		ExpectedRevision: d.Revision + 2, CreditOverrideReason: "the controller approved the credit", OccurredAt: now()})
	must("issue the amendment", err)
	review("E-1", docapi.TransportDocumentAmended, map[string]string{"subject_id": "DOC-HBL-H01", "shipment_id": "SH-H01"})
	c := get("REL-H01-B")
	last := c.Checks[len(c.Checks)-1]
	if c.Phase != docapi.ReleasePhaseConditionsChanged || len(c.Checks) != checks+1 || last.By != WorkerActor || last.Conditions[1].Result != docapi.ResultFailed ||
		!strings.Contains(last.Conditions[1].Basis, "issued again (version 2)") || !toRevoke("REL-H01-B") {
		t.Fatalf("after the bill issued again: %s %d checks %+v", c.Phase, len(c.Checks), last)
	}
	review("E-1", docapi.TransportDocumentAmended, map[string]string{"subject_id": "DOC-HBL-H01", "shipment_id": "SH-H01"})
	if n := len(get("REL-H01-B").Checks); n != checks+1 {
		t.Fatalf("the event delivered again: %d checks", n)
	}
	r, err = m.doc.CheckCargoRelease(ctx, docapi.CheckCargoRelease{CommandID: "check-b2", TenantID: tenant, ActorID: "docs-1", CaseID: "REL-H01-B",
		ExpectedRevision: c.Revision, OccurredAt: now()})
	if err != nil || r.Phase != docapi.ReleasePhaseConditionsChanged {
		t.Fatalf("a check by hand does not bring the authorization back: %+v %v", r, err)
	}

	releaseListHolds(t, ctx, m.doc, tenant) // V2.192
	// the agent released under it before: spent, off the to-do list, closed without a revocation
	sendings := len(get("REL-H01-B").Sendings)
	r, err = m.doc.RecordCargoReleaseReport(ctx, docapi.RecordCargoReleaseReport{CommandID: "report-b", TenantID: tenant, ActorID: "docs-1", CaseID: "REL-H01-B",
		ExpectedRevision: r.Revision, Kind: docapi.ReportReleased, AuthorizationNo: 1, DeliveredTo: "Hamburg Import GmbH", ReportedAt: now(),
		EvidenceRef: "agent mail", EvidenceSHA256: strings.Repeat("cd", 32), OccurredAt: now()})
	must("the agent's release", err)
	if toRevoke("REL-H01-B") {
		t.Fatal("a spent authorization is still to revoke")
	}
	releaseListHolds(t, ctx, m.doc, tenant) // V2.192
	r, err = m.doc.CloseCargoRelease(ctx, docapi.CloseCargoRelease{CommandID: "close-b", TenantID: tenant, ActorID: "docs-1", CaseID: "REL-H01-B",
		ExpectedRevision: r.Revision, Reason: "the consignee collected the cargo", OccurredAt: now()})
	if c := get("REL-H01-B"); err != nil || c.Phase != docapi.ReleasePhaseClosed || len(c.Sendings) != sendings {
		t.Fatalf("closed without a revocation: %+v %v (%d sendings, %d before)", r, err, len(c.Sendings), sendings)
	}

	releaseListHolds(t, ctx, m.doc, tenant) // V2.192
	// a case of the cancelled bill, none live: closed by the review
	_, err = m.doc.OpenCargoRelease(ctx, docapi.OpenCargoRelease{CommandID: "open-c", TenantID: tenant, ActorID: "docs-1", CaseID: "REL-H01-C",
		DocumentID: "DOC-HBL-H01", OccurredAt: now()})
	must("open again", err)
	d, err = m.doc.GetTransportDocument(ctx, docapi.GetTransportDocument{TenantID: tenant, DocumentID: "DOC-HBL-H01"})
	must("the bill", err)
	_, err = m.doc.CancelTransportDocument(ctx, docapi.CancelTransportDocument{CommandID: "cancel-h01", TenantID: tenant, ActorID: "docs-1", DocumentID: "DOC-HBL-H01",
		ExpectedRevision: d.Revision, Reason: "the shipment is cancelled", OccurredAt: now()})
	must("cancel the bill", err)
	review("E-2", docapi.TransportDocumentCancelled, map[string]string{"subject_id": "DOC-HBL-H01", "shipment_id": "SH-H01"})
	if c := get("REL-H01-C"); c.Phase != docapi.ReleasePhaseClosed || c.Status != "CLOSED" {
		t.Fatalf("a case of a cancelled bill: %s %s", c.Phase, c.Status)
	}
}

// V2.192 (验收标准_阶段11_界面.md 二十三 1, 5): the release cases' list through an expiry and a revocation in time, with a
// tenant of the same ids kept out; a malformed question refused; an agent's report whose evidence the store does not hold
// refused, after the permission.
func TestCargoReleaseListV2192(t *testing.T) {
	p, tenant, _, _ := releaseWorld(t)
	_, second, _, _ := releaseWorld(t)
	as := func(tenant, actor string) context.Context {
		return identity.WithPrincipal(context.Background(), identity.Principal{TenantID: tenant, ActorID: actor, Permissions: []string{"doc:*",
			"doc:" + docapi.ActionOverrideCreditCheck, "com:Read", "sea:Read", "air:Read", "phy:Read", "ful:Read", "book:Read", "fin:Read", "org:Read", "cus:Read"}})
	}
	ctx := as(tenant, "docs-1")
	db, err := p.newDB()
	if err != nil {
		t.Fatal(err)
	}
	m, err := p.contexts(margins{floor: 2000, evidence: EvidenceFiles{DB: db}})
	if err != nil {
		t.Fatal(err)
	}
	now := func() time.Time { return time.Now().UTC() }
	done := func(r docapi.ReleaseResult, err error) docapi.ReleaseResult {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	phase := func(want string) {
		t.Helper()
		if r := releaseListHolds(t, ctx, m.doc, tenant)["REL-H01-L"]; r.Phase != want {
			t.Fatalf("REL-H01-L is %s, want %s", r.Phase, want)
		}
	}
	r := done(m.doc.OpenCargoRelease(ctx, docapi.OpenCargoRelease{CommandID: "open-l", TenantID: tenant, ActorID: "docs-1", CaseID: "REL-H01-L",
		DocumentID: "DOC-HBL-H01", OccurredAt: now()}))
	phase(docapi.ReleasePhaseBlocked)
	r = done(m.doc.OverrideCargoReleaseCredit(ctx, docapi.OverrideCargoReleaseCredit{CommandID: "credit-l", TenantID: tenant, ActorID: "docs-1", CaseID: "REL-H01-L",
		ExpectedRevision: r.Revision, Reason: "the controller approved the credit", OccurredAt: now()}))
	check := func(id string) {
		t.Helper()
		r = done(m.doc.CheckCargoRelease(ctx, docapi.CheckCargoRelease{CommandID: id, TenantID: tenant, ActorID: "docs-1", CaseID: "REL-H01-L",
			ExpectedRevision: r.Revision, OccurredAt: now()}))
	}
	authorize := func(id string, until time.Time) {
		t.Helper()
		var cut *time.Time
		if !until.IsZero() {
			cut = &until
		}
		r = done(m.doc.AuthorizeCargoRelease(ctx, docapi.AuthorizeCargoRelease{CommandID: id, TenantID: tenant, ActorID: "docs-1", CaseID: "REL-H01-L",
			ExpectedRevision: r.Revision, AgentPartyID: "agent-de", ValidUntil: cut, Channel: docapi.ChannelEmailPDF, OccurredAt: now()}))
	}
	check("check-l1")
	phase(docapi.ReleasePhaseReady)
	until := now().Add(8 * time.Second).Truncate(time.Microsecond)
	authorize("auth-l1", until)
	if now().Before(until.Add(-3 * time.Second)) { // on a loaded machine the list may be read after the cut-off: the expiry below is what counts
		phase(docapi.ReleasePhaseAuthorized)
	}
	time.Sleep(time.Until(until) + 50*time.Millisecond)
	phase(docapi.ReleasePhaseExpired)
	check("check-l2")
	phase(docapi.ReleasePhaseReady)
	authorize("auth-l2", time.Time{})
	phase(docapi.ReleasePhaseAuthorized)
	// the agent's report: its evidence a file never uploaded, refused with its code; the agent's mail recorded as given
	report := docapi.RecordCargoReleaseReport{CommandID: "report-l", TenantID: tenant, ActorID: "docs-1", CaseID: "REL-H01-L", ExpectedRevision: r.Revision,
		Kind: docapi.ReportReleased, AuthorizationNo: 2, DeliveredTo: "Hamburg Import GmbH", ReportedAt: now(), EvidenceRef: "EV-" + strings.Repeat("0", 32),
		EvidenceSHA256: strings.Repeat("cd", 32), OccurredAt: now()}
	if _, err = m.doc.RecordCargoReleaseReport(ctx, report); !errors.Is(err, docapi.ErrRejected) || !errors.Is(err, docapi.ErrEvidenceUnknown) {
		t.Fatalf("evidence never uploaded: %v", err)
	}
	reader := identity.WithPrincipal(context.Background(), identity.Principal{TenantID: tenant, ActorID: "docs-1", Permissions: []string{"doc:Read"}})
	if _, err = m.doc.RecordCargoReleaseReport(reader, report); !errors.Is(err, docapi.ErrUnauthorized) {
		t.Fatalf("without the permission: %v", err)
	}
	r = done(m.doc.RevokeCargoRelease(ctx, docapi.RevokeCargoRelease{CommandID: "revoke-l", TenantID: tenant, ActorID: "docs-1", CaseID: "REL-H01-L",
		ExpectedRevision: r.Revision, Reason: "the consignee's bank called the payment back", Channel: docapi.ChannelEmailPDF, OccurredAt: now()}))
	phase(docapi.ReleasePhaseRevoked)
	check("check-l3")
	phase(docapi.ReleasePhaseReady)

	if rows := releaseListHolds(t, as(second, "docs-1"), m.doc, second); len(rows) != 2 || rows["REL-H02"].Phase != docapi.ReleasePhaseAuthorized {
		t.Fatalf("another tenant's: %+v", rows)
	}
	for name, q := range map[string]docapi.ListCargoReleaseSummaries{"an unknown phase": {Phase: "OPEN"}, "a page too long": {Limit: 201}, "a negative page": {Limit: -1},
		"an empty shipment": {ShipmentIDs: "SH-H01,"}, "too many shipments": {ShipmentIDs: strings.Repeat("S,", 100) + "S"},
		"an id too long": {AgentPartyID: strings.Repeat("x", 129)}} {
		q.TenantID = tenant
		if _, err := m.doc.ListCargoReleaseSummaries(ctx, q); !errors.Is(err, docapi.ErrRejected) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := m.doc.ListCargoReleaseSummaries(ctx, docapi.ListCargoReleaseSummaries{}); !errors.Is(err, docapi.ErrUnauthenticated) {
		t.Errorf("no tenant: %v", err)
	}
}
