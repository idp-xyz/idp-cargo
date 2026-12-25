package bootstrap

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
	"go.idp.xyz/idp-cargo/internal/foundation/evidence"
	"go.idp.xyz/idp-cargo/internal/foundation/httpapi"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
)

// The evidence files (V2.161; 验收标准_阶段8_费用余下与后台作业.md 九; the owner's thirty-ninth decision 11): a person
// uploads the e-mail, PDF or image a record cites; the platform checks it, stores its bytes in the evidence store under
// the tenant and a storage id, and registers it in cargo_platform.evidence_file with its module, SHA-256, media type
// and size. Whoever reads the module reads its files. BOOK checks each reference against the register.

// EvidenceModules are the modules files are uploaded for: BOOK first (九 6), SEA for its master bills and carrier facts
// (V2.183, 十四之二 6), DOC for the carrier's master bills it records (V2.186, 十七 3) and the agents' release reports, CUS for
// customs' receipts, the hand-overs' answers, entrustments and supporting documents (V2.192, 二十三 5).
var EvidenceModules = []string{"BOOK", "SEA", "DOC", "CUS"}

// ActionUploadEvidence is the permission to upload a module's evidence ("book:UploadEvidence").
const ActionUploadEvidence = "UploadEvidence"

// EvidenceFile is a file registered.
type EvidenceFile struct {
	StorageID  string    `json:"storage_id"`
	Module     string    `json:"module"`
	SHA256     string    `json:"sha256"`
	MediaType  string    `json:"media_type"`
	SizeBytes  int       `json:"size_bytes"`
	UploadedBy string    `json:"uploaded_by"`
	UploadedAt time.Time `json:"uploaded_at"`
}

// EvidenceFiles registers the files and keeps their bytes in Store; a nil Store is no store configured.
type EvidenceFiles struct {
	DB    *bentopg.DB
	Store evidence.Store
}

// ErrEvidenceNotConfigured answers an upload or a download without a store.
var ErrEvidenceNotConfigured = errors.New("bootstrap: EVIDENCE_STORE_NOT_CONFIGURED")

func (f EvidenceFiles) tx(ctx context.Context, tenant string, do func(context.Context, bentopg.Executor) error) error {
	return bento.TenantTransactor{DB: f.DB, Tenant: tenant}.WithinTransaction(ctx, func(txCtx context.Context) error {
		e, err := f.DB.RequireExecutor(txCtx)
		if err != nil {
			return err
		}
		return do(txCtx, e)
	})
}

var sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)

const evidenceColumns = `storage_id,module,sha256,media_type,size_bytes,uploaded_by,uploaded_at`

func scanEvidence(row pgx.Row) (EvidenceFile, error) {
	var x EvidenceFile
	err := row.Scan(&x.StorageID, &x.Module, &x.SHA256, &x.MediaType, &x.SizeBytes, &x.UploadedBy, &x.UploadedAt)
	x.UploadedAt = x.UploadedAt.UTC()
	return x, err
}

// Upload checks a file, stores its bytes and registers it; the same bytes for the same module answer the file stored.
func (f EvidenceFiles) Upload(ctx context.Context, tenant, actor, module, media string, body []byte) (EvidenceFile, error) {
	if f.Store == nil {
		return EvidenceFile{}, ErrEvidenceNotConfigured
	}
	if err := evidence.Check(media, body); err != nil {
		return EvidenceFile{}, err
	}
	sum := sha256.Sum256(body)
	sha := hex.EncodeToString(sum[:])
	if x, found, err := f.bySHA(ctx, tenant, module, sha); err != nil || found {
		return x, err
	}
	id, err := evidence.NewStorageID()
	if err != nil {
		return EvidenceFile{}, err
	}
	key, err := evidence.Key(tenant, id)
	if err != nil {
		return EvidenceFile{}, err
	}
	if err = f.Store.Put(ctx, key, media, body); err != nil {
		return EvidenceFile{}, err
	}
	var x EvidenceFile
	inserted := false
	err = f.tx(ctx, tenant, func(ctx context.Context, e bentopg.Executor) error {
		var err error
		x, err = scanEvidence(e.QueryRow(ctx, `INSERT INTO cargo_platform.evidence_file (tenant_id,`+evidenceColumns+`)
            VALUES ($1,$2,$3,$4,$5,$6,$7,now()) ON CONFLICT (tenant_id,module,sha256) DO NOTHING RETURNING `+evidenceColumns,
			tenant, id, module, sha, media, len(body), actor))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // the same bytes registered meanwhile: theirs stands
		}
		inserted = err == nil
		return err
	})
	if err != nil || inserted {
		return x, err
	}
	x, _, err = f.bySHA(ctx, tenant, module, sha)
	return x, err
}

func (f EvidenceFiles) bySHA(ctx context.Context, tenant, module, sha string) (EvidenceFile, bool, error) {
	var x EvidenceFile
	err := f.tx(ctx, tenant, func(ctx context.Context, e bentopg.Executor) error {
		var err error
		x, err = scanEvidence(e.QueryRow(ctx, `SELECT `+evidenceColumns+` FROM cargo_platform.evidence_file WHERE tenant_id=$1 AND module=$2 AND sha256=$3`,
			tenant, module, sha))
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return EvidenceFile{}, false, nil
	}
	return x, err == nil, err
}

// Find answers a file registered; found false when the tenant has none of that id.
func (f EvidenceFiles) Find(ctx context.Context, tenant, storageID string) (EvidenceFile, bool, error) {
	var x EvidenceFile
	err := f.tx(ctx, tenant, func(ctx context.Context, e bentopg.Executor) error {
		var err error
		x, err = scanEvidence(e.QueryRow(ctx, `SELECT `+evidenceColumns+` FROM cargo_platform.evidence_file WHERE tenant_id=$1 AND storage_id=$2`,
			tenant, storageID))
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return EvidenceFile{}, false, nil
	}
	return x, err == nil, err
}

// EvidenceFile answers BOOK's check of a reference (bookapi.EvidenceStore).
func (f EvidenceFiles) EvidenceFile(ctx context.Context, tenant, storageID string) (string, string, string, bool, error) {
	x, found, err := f.Find(ctx, tenant, storageID)
	return x.SHA256, x.MediaType, x.Module, found, err
}

// Read answers a file's bytes, refused when they no longer have its SHA-256.
func (f EvidenceFiles) Read(ctx context.Context, tenant string, x EvidenceFile) ([]byte, error) {
	if f.Store == nil {
		return nil, ErrEvidenceNotConfigured
	}
	key, err := evidence.Key(tenant, x.StorageID)
	if err != nil {
		return nil, err
	}
	body, err := f.Store.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	if sum := sha256.Sum256(body); hex.EncodeToString(sum[:]) != x.SHA256 {
		return nil, fmt.Errorf("bootstrap: evidence %s no longer has its SHA-256", x.StorageID)
	}
	return body, nil
}

// evidenceExtensions name a downloaded file by its type.
var evidenceExtensions = map[string]string{evidence.MediaPDF: ".pdf", evidence.MediaMail: ".eml", evidence.MediaPNG: ".png", evidence.MediaJPEG: ".jpg",
	evidence.MediaJSON: ".json"}

// evidenceRoutes are the evidence files' routes: an upload, whose body is the file, a download, and the file of a module
// with a SHA-256 (V2.192: an entrustment records its document's digest only).
type evidenceRoutes struct {
	files  *EvidenceFiles
	logger *slog.Logger
}

func (e evidenceRoutes) RegisterHTTP(r *httpapi.Routes) {
	mux := r.LegacyMux("platform")
	mux.HandleFunc("POST /v1/evidence-files", e.upload)
	mux.HandleFunc("GET /v1/evidence-files", e.find)
	mux.HandleFunc("GET /v1/evidence-files/{storage_id}", e.download)
}

func (e evidenceRoutes) upload(w http.ResponseWriter, r *http.Request) {
	if e.files == nil || e.files.Store == nil {
		httpapi.WriteProblem(w, r, http.StatusServiceUnavailable, "EVIDENCE_STORE_NOT_CONFIGURED", "the evidence store is not configured")
		return
	}
	module := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("module")))
	if !slices.Contains(EvidenceModules, module) {
		httpapi.WriteProblem(w, r, http.StatusUnprocessableEntity, "EVIDENCE_MODULE", fmt.Sprintf("module is one of %v", EvidenceModules))
		return
	}
	p, err := identity.Require(r.Context(), strings.ToLower(module), ActionUploadEvidence)
	if err != nil {
		httpapi.WriteProblem(w, r, http.StatusForbidden, "FORBIDDEN", err.Error())
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		httpapi.WriteProblem(w, r, http.StatusUnsupportedMediaType, "EVIDENCE_MEDIA_TYPE", "a Content-Type: PDF, e-mail (message/rfc822), PNG or JPEG")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, evidence.MaxBytes))
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		httpapi.WriteProblem(w, r, http.StatusRequestEntityTooLarge, "BODY_TOO_LARGE", fmt.Sprintf("at most %d bytes", evidence.MaxBytes))
		return
	case err != nil: // the body did not arrive whole (the review's L1)
		httpapi.WriteProblem(w, r, http.StatusBadRequest, "BODY_INCOMPLETE", "the file did not arrive whole")
		return
	}
	x, err := e.files.Upload(r.Context(), p.TenantID, p.ActorID, module, media, body)
	switch {
	case errors.Is(err, evidence.ErrRefused):
		httpapi.WriteProblem(w, r, http.StatusUnprocessableEntity, "EVIDENCE_REFUSED", err.Error())
	case err != nil:
		e.logger.Error("evidence: a file was not stored", "tenant", p.TenantID, "module", module, "error", err)
		httpapi.WriteProblem(w, r, http.StatusInternalServerError, "INTERNAL", "the file was not stored")
	default:
		httpapi.WriteJSON(w, http.StatusCreated, x)
	}
}

// find answers the module's file with a SHA-256: one item, or none when the person does not read the module, as download.
func (e evidenceRoutes) find(w http.ResponseWriter, r *http.Request) {
	if e.files == nil || e.files.Store == nil {
		httpapi.WriteProblem(w, r, http.StatusServiceUnavailable, "EVIDENCE_STORE_NOT_CONFIGURED", "the evidence store is not configured")
		return
	}
	p, ok := identity.PrincipalFrom(r.Context())
	if !ok {
		httpapi.WriteProblem(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "a verified token")
		return
	}
	module, sha := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("module"))), r.URL.Query().Get("sha256")
	if !slices.Contains(EvidenceModules, module) || !sha256Hex.MatchString(sha) {
		httpapi.WriteProblem(w, r, http.StatusUnprocessableEntity, "EVIDENCE_MODULE", fmt.Sprintf("module is one of %v, sha256 is 64 lower-case hexadecimal characters", EvidenceModules))
		return
	}
	out := struct {
		Items []EvidenceFile `json:"items"`
	}{Items: []EvidenceFile{}}
	if identity.Authorize(r.Context(), strings.ToLower(module), p.TenantID, p.ActorID, identity.ActionRead) == nil {
		x, found, err := e.files.bySHA(r.Context(), p.TenantID, module, sha)
		if err != nil {
			e.logger.Error("evidence: a file was not found", "tenant", p.TenantID, "error", err)
			httpapi.WriteProblem(w, r, http.StatusInternalServerError, "INTERNAL", "the file was not read")
			return
		}
		if found {
			out.Items = append(out.Items, x)
		}
	}
	httpapi.WriteJSON(w, http.StatusOK, out)
}

func (e evidenceRoutes) download(w http.ResponseWriter, r *http.Request) {
	if e.files == nil || e.files.Store == nil {
		httpapi.WriteProblem(w, r, http.StatusServiceUnavailable, "EVIDENCE_STORE_NOT_CONFIGURED", "the evidence store is not configured")
		return
	}
	p, ok := identity.PrincipalFrom(r.Context())
	if !ok {
		httpapi.WriteProblem(w, r, http.StatusUnauthorized, "UNAUTHENTICATED", "a verified token")
		return
	}
	x, found, err := e.files.Find(r.Context(), p.TenantID, r.PathValue("storage_id"))
	if err != nil {
		e.logger.Error("evidence: a file was not found", "tenant", p.TenantID, "error", err)
		httpapi.WriteProblem(w, r, http.StatusInternalServerError, "INTERNAL", "the file was not read")
		return
	}
	// whoever reads the module reads its files; a file of a module the person does not read is as if none
	if !found || identity.Authorize(r.Context(), strings.ToLower(x.Module), p.TenantID, p.ActorID, identity.ActionRead) != nil {
		httpapi.WriteProblem(w, r, http.StatusNotFound, "NOT_FOUND", "no such evidence file")
		return
	}
	body, err := e.files.Read(r.Context(), p.TenantID, x)
	if err != nil {
		e.logger.Error("evidence: a file was not read as stored", "tenant", p.TenantID, "storage_id", x.StorageID, "error", err)
		httpapi.WriteProblem(w, r, http.StatusInternalServerError, "EVIDENCE_UNREADABLE", "the file could not be read as stored")
		return
	}
	w.Header().Set("Content-Type", x.MediaType)
	w.Header().Set("X-Content-Type-Options", "nosniff") // the review's L2
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-SHA256", x.SHA256)
	w.Header().Set("Content-Disposition", `attachment; filename="`+x.StorageID+evidenceExtensions[x.MediaType]+`"`)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

// EvidenceStoreFromEnv reads the evidence store from the environment (V2.161; 验收标准_阶段8 九 1): IDP_CARGO_EVIDENCE_DIR, a
// local directory (development, the trial), or IDP_CARGO_EVIDENCE_S3_ENDPOINT with _BUCKET, _REGION, _ACCESS_KEY and
// _SECRET_KEY, an object store compatible with S3; neither, none (uploads answer that it is not configured).
func EvidenceStoreFromEnv(getenv func(string) string) (evidence.Store, error) {
	dir, endpoint := getenv("IDP_CARGO_EVIDENCE_DIR"), getenv("IDP_CARGO_EVIDENCE_S3_ENDPOINT")
	switch {
	case dir != "" && endpoint != "":
		return nil, errors.New("bootstrap: IDP_CARGO_EVIDENCE_DIR or IDP_CARGO_EVIDENCE_S3_ENDPOINT, not both")
	case dir != "":
		if !filepath.IsAbs(dir) {
			return nil, errors.New("bootstrap: IDP_CARGO_EVIDENCE_DIR is an absolute path")
		}
		return evidence.Dir{Root: dir}, nil
	case endpoint != "":
		s := evidence.S3{Endpoint: endpoint, Bucket: getenv("IDP_CARGO_EVIDENCE_S3_BUCKET"), Region: getenv("IDP_CARGO_EVIDENCE_S3_REGION"),
			AccessKey: getenv("IDP_CARGO_EVIDENCE_S3_ACCESS_KEY"), SecretKey: getenv("IDP_CARGO_EVIDENCE_S3_SECRET_KEY")}
		if s.Bucket == "" || s.Region == "" || s.AccessKey == "" || s.SecretKey == "" {
			return nil, errors.New("bootstrap: the S3 evidence store needs _BUCKET, _REGION, _ACCESS_KEY and _SECRET_KEY")
		}
		return s, nil
	}
	return nil, nil
}
