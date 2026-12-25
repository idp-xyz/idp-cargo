//go:build integration

package bootstrap

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
	"go.idp.xyz/idp-cargo/internal/foundation/evidence"
)

// 验收标准_阶段8_费用余下与后台作业.md 九 (V2.161): ops uploads an e-mail for BOOK, the same bytes again answer the file
// stored; a file not of its type, of another module, from a person who may not upload, or too large is refused; whoever
// reads BOOK downloads it as stored, nobody else finds it; a file whose bytes changed in the store is not given out. The
// register keeps its rows as written.
func TestEvidenceFilesV2161(t *testing.T) {
	p := openPlatform(t)
	root := t.TempDir()
	cfg := APIConfig{TokenKey: []byte("api-test-key-of-thirty-two-bytes!!"), TokenIssuer: "idp-cargo-test", TokenAudience: "idp-cargo-api",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), MarginFloorBP: 2000, Evidence: evidence.Dir{Root: root}}
	h, err := p.API(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	tenant := uniqueTenant("evidence-")
	mail := []byte("From: bookings@carrier.example\r\nDate: Mon, 21 Dec 2026 10:00:00 +0800\r\nSubject: BK-1 confirmed\r\n\r\nConfirmed.\r\n")
	sum := sha256.Sum256(mail)
	var out strings.Builder
	if err = (Stage4Walk{Name: "evidence", run: func(w *Walk) {
		ops, docs, privacy := w.as("otto", "ops"), w.as("dora", "docs"), w.as("pia", "privacy")
		send := func(method, path, tok, media string, body []byte) (int, []byte, http.Header) {
			req, _ := http.NewRequest(method, srv.URL+path, bytes.NewReader(body))
			req.Header.Set("Authorization", "Bearer "+tok)
			if media != "" {
				req.Header.Set("Content-Type", media)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				w.fail(err)
				return 0, nil, nil
			}
			defer resp.Body.Close()
			b, _ := io.ReadAll(resp.Body)
			return resp.StatusCode, b, resp.Header
		}
		var f EvidenceFile
		status, b, _ := send("POST", "/v1/evidence-files?module=BOOK", ops, "message/rfc822", mail)
		_ = json.Unmarshal(b, &f)
		w.check("ops 上传一封邮件", status == 201 && strings.HasPrefix(f.StorageID, "EV-") && f.SHA256 == hex.EncodeToString(sum[:]) && f.SizeBytes == len(mail) &&
			f.Module == "BOOK" && f.UploadedBy == "otto", "%d %s", status, b)
		var again EvidenceFile
		status, b, _ = send("POST", "/v1/evidence-files?module=book", ops, "message/rfc822; charset=utf-8", mail)
		_ = json.Unmarshal(b, &again)
		w.check("同样的内容再传，答原来的编号", status == 201 && again.StorageID == f.StorageID, "%d %s", status, b)
		for name, c := range map[string]struct {
			tok, module, media string
			body               []byte
			status             int
		}{
			"内容不是 PDF":     {ops, "BOOK", "application/pdf", mail, 422},
			"别的模块":         {ops, "FIN", "message/rfc822", mail, 422},
			"操作员不能上传单证的证据": {ops, "DOC", "application/pdf", []byte("%PDF-1.4 mbl"), 403}, // V2.186: DOC's files, by doc:UploadEvidence
			"Word 文件":      {ops, "BOOK", "application/msword", mail, 422},
			"单证员不能上传订舱的证据": {docs, "BOOK", "message/rfc822", mail, 403},
			"单证员不能上传海运的证据": {docs, "SEA", "message/rfc822", mail, 403}, // V2.183: SEA's files, by sea:UploadEvidence
			"超过 20 MB":     {ops, "BOOK", "application/pdf", append([]byte("%PDF-"), make([]byte, evidence.MaxBytes)...), 413},
		} {
			status, b, _ = send("POST", "/v1/evidence-files?module="+c.module, c.tok, c.media, c.body)
			w.check("拒绝："+name, status == c.status, "%d %s", status, b)
		}
		status, b, _ = send("POST", "/v1/evidence-files?module=SEA", ops, "message/rfc822", mail) // V2.183: a master bill's or a carrier's file
		w.check("ops 上传海运的证据", status == 201 && strings.Contains(string(b), `"module":"SEA"`), "%d %s", status, b)
		status, b, _ = send("POST", "/v1/evidence-files?module=DOC", docs, "application/pdf", []byte("%PDF-1.4 carrier's master bill")) // V2.186, 十七 3
		w.check("单证员上传承运人提单的扫描件", status == 201 && strings.Contains(string(b), `"module":"DOC"`), "%d %s", status, b)
		status, b, hd := send("GET", "/v1/evidence-files/"+f.StorageID, ops, "", nil)
		w.check("ops 下载，原样", status == 200 && bytes.Equal(b, mail) && hd.Get("Content-Type") == "message/rfc822" && hd.Get("X-Content-SHA256") == f.SHA256 &&
			hd.Get("X-Content-Type-Options") == "nosniff" && strings.HasSuffix(hd.Get("Content-Disposition"), `.eml"`), "%d %v", status, hd)
		status, _, _ = send("GET", "/v1/evidence-files/"+f.StorageID, docs, "", nil)
		w.check("能看订舱的单证员也能下载", status == 200, "%d", status)
		status, _, _ = send("GET", "/v1/evidence-files/"+f.StorageID, privacy, "", nil)
		w.check("看不了订舱的人查不到", status == 404, "%d", status)
		status, _, _ = send("GET", "/v1/evidence-files/EV-00000000000000000000000000000000", ops, "", nil)
		w.check("没有的编号查不到", status == 404, "%d", status)
		// V2.192 (二十三 5): CUS's files, by the documents staff and the administrator; a module's file found by its SHA-256
		admin, scan := w.as("ada", "admin"), []byte("%PDF-1.4 the broker's qualification")
		var c EvidenceFile
		status, b, _ = send("POST", "/v1/evidence-files?module=CUS", admin, "application/pdf", scan)
		_ = json.Unmarshal(b, &c)
		w.check("管理员上传报关行的备案回执", status == 201 && c.Module == "CUS", "%d %s", status, b)
		status, b, _ = send("POST", "/v1/evidence-files?module=CUS", docs, "application/pdf", []byte("%PDF-1.4 an entrustment"))
		w.check("单证员上传委托书", status == 201, "%d %s", status, b)
		status, b, _ = send("POST", "/v1/evidence-files?module=CUS", w.as("fay", "finance"), "application/pdf", scan)
		w.check("财务不能上传报关的证据", status == 403, "%d %s", status, b)
		find := func(tok, module, sha string) (int, []EvidenceFile) {
			var l struct {
				Items []EvidenceFile `json:"items"`
			}
			status, b, _ := send("GET", "/v1/evidence-files?module="+module+"&sha256="+sha, tok, "", nil)
			_ = json.Unmarshal(b, &l)
			return status, l.Items
		}
		elsewhere, err := MintDevToken(cfg, "other-"+tenant, "dora", []string{"cus:*"}, time.Hour)
		if err != nil {
			w.fail(err)
		}
		for name, q := range map[string]struct {
			tok, module, sha string
			status, found    int
		}{
			"按摘要找到报关的文件": {docs, "CUS", c.SHA256, 200, 1},
			"模块写小写也行":    {docs, "cus", c.SHA256, 200, 1},
			"别的模块的文件不算":  {docs, "CUS", f.SHA256, 200, 0},
			"没有的摘要":      {docs, "CUS", strings.Repeat("0", 64), 200, 0},
			"看不了报关的人找不到": {privacy, "CUS", c.SHA256, 200, 0},
			"摘要不成样子":     {docs, "CUS", "abc", 422, 0},
			"没有这个模块":     {docs, "FIN", c.SHA256, 422, 0},
			"别家公司的人找不到":  {elsewhere, "CUS", c.SHA256, 200, 0},
		} {
			status, found := find(q.tok, q.module, q.sha)
			w.check(name, status == q.status && len(found) == q.found && (q.found == 0 || found[0].StorageID == c.StorageID), "%d %v", status, found)
		}
		capability := func(ref, sha string) M {
			return M{"legal_entity_id": "LE", "filing_kind": "EXPORT_DECLARATION", "level": "L1",
				"brokers": []M{{"party_id": "broker-cb", "valid_from": w.hours(0), "evidence_ref": ref, "evidence_sha256": sha}}}
		}
		never := "EV-" + strings.Repeat("0", 32)
		w.refused("没有权限的人先被拒", docs, "/v1/filing-capabilities", "", capability(never, c.SHA256), 403)

		key, _ := evidence.Key(tenant, f.StorageID)
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(key)), []byte("From: x\r\nDate: y\r\n\r\nchanged"), 0o600); err != nil {
			w.fail(err)
		}
		status, _, _ = send("GET", "/v1/evidence-files/"+f.StorageID, ops, "", nil)
		w.check("存储里的内容被改过，不给", status == 500, "%d", status)

		// BOOK checks its references against the store (九 4), after authorizing the command (the review's M1), with its code
		// on the problem (M2)
		w.airWorld(false, airHouses...)
		cancel := func(e M) M {
			return M{"reason": "the shipper cancelled", "channel": "EMAIL", "evidence": e, "occurred_at": w.hours(20)}
		}
		bad := M{"sha256": strings.Repeat("ab", 32), "storage_id": "mail/never-uploaded.eml", "media_type": "message/rfc822", "captured_at": w.hours(20)}
		w.refused("没有这个上传人权限的人先被拒", docs, "/v1/bookings/BK-2/cancellation-request", "GET /v1/bookings/BK-2", cancel(bad), 403)
		refused := w.refused("没上传过的证据", ops, "/v1/bookings/BK-2/cancellation-request", "GET /v1/bookings/BK-2", cancel(bad), 422)
		w.check("拒绝的代码是 BOOK_EVIDENCE_UNKNOWN", refused["code"] == "BOOK_EVIDENCE_UNKNOWN", "%v", refused)
		other := w.mail("BK-2 cancelled", 20)
		other["sha256"] = strings.Repeat("cd", 32)
		w.refused("摘要对不上", ops, "/v1/bookings/BK-2/cancellation-request", "GET /v1/bookings/BK-2", cancel(other), 422)
		w.post(ops, "/v1/bookings/BK-2/cancellation-request", "GET /v1/bookings/BK-2", cancel(w.mail("BK-2 cancelled", 20)))

		// CUS and DOC check theirs too (V2.192)
		w.post(admin, "/v1/parties", "", M{"party_id": "broker-cb", "legal_name": "上海报关有限公司", "country_code": "CN", "occurred_at": w.hours(0)})
		w.post(admin, "/v1/parties/broker-cb/activate", `"1"`, M{"evidence_ref": "registry extract", "occurred_at": w.hours(0)})
		w.post(admin, "/v1/parties/broker-cb/identifiers", `"2"`, M{"type": "CN_CUSTOMS", "country": "CN", "value": "3101980001", "evidence_ref": "海关备案"})
		w.post(admin, "/v1/parties/broker-cb/roles", `"3"`, M{"legal_entity_id": "LE", "role_code": "CUSTOMS_BROKER", "valid_from": w.hours(0),
			"evidence_ref": "报关代理协议", "occurred_at": w.hours(0)})
		for name, e := range map[string][2]string{"没上传过的": {never, c.SHA256}, "订舱的": {f.StorageID, f.SHA256}, "摘要对不上的": {c.StorageID, f.SHA256}} {
			refused = w.refused("报关行的资质："+name, admin, "/v1/filing-capabilities", "", capability(e[0], e[1]), 422)
			w.check("拒绝的代码是 CUS_EVIDENCE_UNKNOWN", refused["code"] == "CUS_EVIDENCE_UNKNOWN", "%v", refused)
		}
		w.post(admin, "/v1/filing-capabilities", "", capability(c.StorageID, c.SHA256))
	}}).Run(srv.URL, tenant, cfg, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	db, err := p.newDB()
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ sql, want string }{
		"a file rewritten": {`UPDATE cargo_platform.evidence_file SET size_bytes=1 WHERE tenant_id=$1`, "42501"},
		"a storage id not drawn": {`INSERT INTO cargo_platform.evidence_file (tenant_id,storage_id,module,sha256,media_type,size_bytes,uploaded_by,uploaded_at)
            VALUES ($1,'mail/x.eml','BOOK',repeat('a',64),'message/rfc822',1,'sql',now())`, "23514"},
		"a type not accepted": {`INSERT INTO cargo_platform.evidence_file (tenant_id,storage_id,module,sha256,media_type,size_bytes,uploaded_by,uploaded_at)
            VALUES ($1,'EV-` + strings.Repeat("0", 32) + `','BOOK',repeat('a',64),'text/html',1,'sql',now())`, "23514"},
	} {
		err := (bento.TenantTransactor{DB: db, Tenant: tenant}).WithinTransaction(context.Background(), func(txCtx context.Context) error {
			e, err := db.RequireExecutor(txCtx)
			if err != nil {
				return err
			}
			_, err = e.Exec(txCtx, c.sql, tenant)
			return err
		})
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code != c.want {
			t.Errorf("%s: %v, want %s", name, err, c.want)
		}
	}
}
