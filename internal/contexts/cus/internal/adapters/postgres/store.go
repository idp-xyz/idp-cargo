// Package postgres is CUS's persistence in cargo_cus: capability versions, customs cases, command receipts and the
// Outbox envelope.
package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"go.idp.xyz/idp-bento-go/eventing"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	app "go.idp.xyz/idp-cargo/internal/contexts/cus/internal/application"
	cus "go.idp.xyz/idp-cargo/internal/contexts/cus/internal/domain"
)

func violates(err error, code, constraint string) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == code && pg.ConstraintName == constraint
}

func null[T comparable](v T) any {
	var zero T
	if v == zero {
		return nil
	}
	return v
}

func nullTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t
}

// Classify puts a refusal the database makes into the application's words.
func Classify(err error) error {
	switch {
	case errors.Is(err, app.ErrCaseExists), errors.Is(err, app.ErrCaseIDTaken), errors.Is(err, app.ErrWrittenMeanwhile),
		errors.Is(err, app.ErrDeclarationIDTaken), errors.Is(err, app.ErrReceiptIDTaken): // classified already
		return err
	case violates(err, "23505", "screening_gate_pkey"), violates(err, "23514", "screening_gate_next"): // the gate set meanwhile (V2.156)
		return fmt.Errorf("%w: %w", app.ErrWrittenMeanwhile, err)
	case violates(err, "23505", "manifest_receipt_pkey"):
		return fmt.Errorf("%w: %w", app.ErrReceiptIDTaken, err)
	case violates(err, "23505", "manifest_submission_pkey"):
		return fmt.Errorf("%w: %w", app.ErrDeclarationIDTaken, err)
	case violates(err, "23505", "house_manifest_pkey"), violates(err, "23505", "house_manifest_one_open"), violates(err, "23505", "manifest_version_pkey"),
		violates(err, "23505", "manifest_version_one_draft"), violates(err, "23505", "manifest_version_one_prepared"),
		violates(err, "23514", "manifest_submission_pending"), violates(err, "23505", "manifest_receipt_message"),
		violates(err, "23505", "manifest_receipt_check_pkey"), violates(err, "23514", "manifest_submission_transmitter_in_force"):
		// written by another command meanwhile, or the capability changed meanwhile (V2.152)
		return fmt.Errorf("%w: %w", app.ErrWrittenMeanwhile, err)
	case violates(err, "23505", "customs_receipt_pkey"):
		return fmt.Errorf("%w: %w", app.ErrReceiptIDTaken, err)
	case violates(err, "23505", "customs_receipt_message"), violates(err, "23505", "receipt_check_pkey"),
		violates(err, "23505", "release_evidence_pkey"), violates(err, "23514", "customs_case_filed"),
		violates(err, "23514", "export_declaration_released"):
		// the same message, check or version written by another command meanwhile; a case handed over, or released,
		// between a command's reads and its writes (V2.150)
		return fmt.Errorf("%w: %w", app.ErrWrittenMeanwhile, err)
	case violates(err, "23505", "export_declaration_pkey"), violates(err, "23505", "filing_submission_pkey"):
		return fmt.Errorf("%w: %w", app.ErrDeclarationIDTaken, err)
	case violates(err, "23505", "declaration_version_pkey"), violates(err, "23505", "declaration_version_one_draft"),
		violates(err, "23505", "filing_submission_one_live"), violates(err, "23514", "filing_submission_broker_in_force"),
		// the case cancelled, or the declaration written, between the command's reads and its writes (review of V2.149, N1)
		violates(err, "23514", "declaration_version_draft"), violates(err, "23514", "declaration_version_next"),
		violates(err, "23514", "filing_submission_of_version"), violates(err, "23514", "filing_submission_time"):
		return fmt.Errorf("%w: %w", app.ErrWrittenMeanwhile, err)
	case violates(err, "23505", "customs_case_one_per_shipment"):
		return fmt.Errorf("%w: %w", app.ErrCaseExists, err)
	case violates(err, "23505", "customs_case_pkey"):
		return fmt.Errorf("%w: %w", app.ErrCaseIDTaken, err)
	case violates(err, "23505", "filing_capability_version_pkey"), violates(err, "23505", "command_receipt_pkey"),
		violates(err, "23514", "filing_capability_next"), violates(err, "23514", "filing_capability_time"),
		violates(err, "23514", "customs_case_broker_in_force"): // a capability written meanwhile, by another command or clock
		return fmt.Errorf("%w: %w", app.ErrWrittenMeanwhile, err)
	}
	return err
}

// CapabilityStore reads and writes cargo_cus.filing_capability_version and its brokers.
type CapabilityStore struct{ DB *bentopg.DB }

var _ app.CapabilityStore = CapabilityStore{}

type brokerRow struct {
	PartyID     string     `json:"party_id"`
	CustomsCode string     `json:"customs_code"`
	ValidFrom   time.Time  `json:"valid_from"`
	ValidUntil  *time.Time `json:"valid_until"`
	EvidenceRef string     `json:"evidence_reference"`
	EvidenceSHA *string    `json:"evidence_sha256"`
}

const selectCapability = `SELECT v.version, v.status, v.level, coalesce(v.reason, ''), v.recorded_by, v.recorded_at,
    (SELECT coalesce(json_agg(b ORDER BY b.party_id), '[]') FROM cargo_cus.filing_capability_broker b
      WHERE b.tenant_id=v.tenant_id AND b.legal_entity_id=v.legal_entity_id AND b.filing_kind=v.filing_kind AND b.version=v.version)
  FROM cargo_cus.filing_capability_version v WHERE v.tenant_id=$1 AND v.legal_entity_id=$2 AND v.filing_kind=$3`

func (s CapabilityStore) versions(ctx context.Context, tenant, entity string, kind cus.Kind, tail string, args ...any) ([]cus.CapabilityVersion, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, selectCapability+tail, append([]any{tenant, entity, string(kind)}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []cus.CapabilityVersion
	for rows.Next() {
		v := cus.CapabilityVersion{TenantID: tenant, LegalEntityID: entity, Kind: kind}
		var status, level string
		var brokers []byte
		if err := rows.Scan(&v.Version, &status, &level, &v.Reason, &v.RecordedBy, &v.RecordedAt, &brokers); err != nil {
			return nil, err
		}
		v.Status, v.Level, v.RecordedAt = cus.CapabilityStatus(status), cus.Level(level), v.RecordedAt.UTC()
		var bs []brokerRow
		if err := json.Unmarshal(brokers, &bs); err != nil {
			return nil, err
		}
		for _, b := range bs {
			x := cus.Broker{PartyID: b.PartyID, CustomsCode: b.CustomsCode, From: b.ValidFrom.UTC(), EvidenceRef: b.EvidenceRef}
			if b.ValidUntil != nil {
				x.Until = b.ValidUntil.UTC()
			}
			if b.EvidenceSHA != nil {
				x.EvidenceSHA256 = *b.EvidenceSHA
			}
			v.Brokers = append(v.Brokers, x)
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func one(vs []cus.CapabilityVersion, err error) (cus.CapabilityVersion, bool, error) {
	if err != nil || len(vs) == 0 {
		return cus.CapabilityVersion{}, false, err
	}
	return vs[0], true, nil
}

// Lock takes the capability's lock, the one cargo_cus.check_capability_next (exclusive) and check_case_opened (shared)
// take, and answers the database's time once it holds it.
func (s CapabilityStore) Lock(ctx context.Context, tenant, entity string, kind cus.Kind, shared bool) (time.Time, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return time.Time{}, err
	}
	lock := "pg_advisory_xact_lock"
	if shared {
		lock = "pg_advisory_xact_lock_shared"
	}
	if _, err = q.Exec(ctx, `SELECT `+lock+`(hashtextextended(concat_ws(chr(31), 'cargo_cus.filing_capability', $1::text, $2::text, $3::text), 0))`,
		tenant, entity, string(kind)); err != nil {
		return time.Time{}, err
	}
	var at time.Time
	err = q.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&at)
	return at.UTC(), err
}

func (s CapabilityStore) Latest(ctx context.Context, tenant, entity string, kind cus.Kind) (cus.CapabilityVersion, bool, error) {
	return one(s.versions(ctx, tenant, entity, kind, ` ORDER BY v.version DESC LIMIT 1`))
}

func (s CapabilityStore) At(ctx context.Context, tenant, entity string, kind cus.Kind, at time.Time) (cus.CapabilityVersion, bool, error) {
	return one(s.versions(ctx, tenant, entity, kind, ` AND v.recorded_at <= $4 ORDER BY v.version DESC LIMIT 1`, at))
}

func (s CapabilityStore) List(ctx context.Context, tenant, entity string, kind cus.Kind) ([]cus.CapabilityVersion, error) {
	return s.versions(ctx, tenant, entity, kind, ` ORDER BY v.version`)
}

func (s CapabilityStore) Insert(ctx context.Context, v cus.CapabilityVersion) error {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return err
	}
	if _, err = q.Exec(ctx, `INSERT INTO cargo_cus.filing_capability_version (tenant_id,legal_entity_id,filing_kind,version,status,level,reason,
        recorded_by,recorded_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, v.TenantID, v.LegalEntityID, string(v.Kind), v.Version, string(v.Status),
		string(v.Level), null(v.Reason), v.RecordedBy, v.RecordedAt); err != nil {
		return Classify(err)
	}
	for _, b := range v.Brokers {
		if _, err = q.Exec(ctx, `INSERT INTO cargo_cus.filing_capability_broker (tenant_id,legal_entity_id,filing_kind,version,party_id,customs_code,
            valid_from,valid_until,evidence_reference,evidence_sha256) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, v.TenantID, v.LegalEntityID,
			string(v.Kind), v.Version, b.PartyID, b.CustomsCode, b.From, nullTime(b.Until), b.EvidenceRef, null(b.EvidenceSHA256)); err != nil {
			return err
		}
	}
	return nil
}

// CaseStore reads and writes cargo_cus.customs_case with its orders, entrustments and documents.
type CaseStore struct{ DB *bentopg.DB }

var _ app.CaseStore = CaseStore{}

type entrustmentRow struct {
	Version     int        `json:"version"`
	Method      string     `json:"method"`
	Reference   string     `json:"reference"`
	EvidenceSHA *string    `json:"evidence_sha256"`
	ValidFrom   time.Time  `json:"valid_from"`
	ValidUntil  *time.Time `json:"valid_until"`
	Reason      *string    `json:"reason"`
	RecordedBy  string     `json:"recorded_by"`
	RecordedAt  time.Time  `json:"recorded_at"`
	EnteredAt   time.Time  `json:"entered_at"`
}

type documentRow struct {
	DocumentID  string    `json:"document_id"`
	Version     int       `json:"version"`
	Type        string    `json:"document_type"`
	Reference   string    `json:"reference"`
	IssuedOn    *string   `json:"issued_on"`
	Authority   *string   `json:"issuing_authority"`
	EvidenceRef string    `json:"evidence_reference"`
	EvidenceSHA *string   `json:"evidence_sha256"`
	Reason      *string   `json:"reason"`
	RecordedBy  string    `json:"recorded_by"`
	RecordedAt  time.Time `json:"recorded_at"`
	EnteredAt   time.Time `json:"entered_at"`
}

const selectCase = `SELECT c.case_id, c.shipment_id, c.legal_entity_id, c.exporter_party_id, c.exporter_party_revision, c.exporter_identifier_type,
    c.exporter_identifier, c.filer, c.level, coalesce(c.capability_version, 0), coalesce(c.broker_party_id, ''), coalesce(c.broker_customs_code, ''),
    c.status, coalesce(c.cancel_reason, ''), coalesce(c.cancelled_by, ''), c.cancelled_at, c.opened_by, c.opened_at, c.entered_at, c.revision,
    (SELECT coalesce(array_agg(o.order_id ORDER BY o.order_id), '{}') FROM cargo_cus.customs_case_order o WHERE o.tenant_id=c.tenant_id AND o.case_id=c.case_id),
    (SELECT coalesce(json_agg(e ORDER BY e.version), '[]') FROM cargo_cus.case_entrustment e WHERE e.tenant_id=c.tenant_id AND e.case_id=c.case_id),
    (SELECT coalesce(json_agg(d ORDER BY d.document_id, d.version), '[]') FROM cargo_cus.case_supporting_document d
      WHERE d.tenant_id=c.tenant_id AND d.case_id=c.case_id)
  FROM cargo_cus.customs_case c WHERE c.tenant_id=$1 `

func scanCase(tenant string, row pgx.Row) (*cus.Case, int64, error) {
	s := cus.CaseState{TenantID: tenant}
	var filer, level, status string
	var cancelledAt *time.Time
	var revision int64
	var entrustments, documents []byte
	err := row.Scan(&s.CaseID, &s.ShipmentID, &s.LegalEntityID, &s.Exporter.PartyID, &s.Exporter.PartyRevision, &s.Exporter.IdentifierType,
		&s.Exporter.Identifier, &filer, &level, &s.CapabilityVersion, &s.BrokerPartyID, &s.BrokerCustomsCode, &status, &s.CancelReason, &s.CancelledBy,
		&cancelledAt, &s.OpenedBy, &s.OpenedAt, &s.EnteredAt, &revision, &s.OrderIDs, &entrustments, &documents)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, app.ErrUnknownCase
	}
	if err != nil {
		return nil, 0, err
	}
	s.Filer, s.Level, s.Status, s.OpenedAt, s.EnteredAt = cus.Filer(filer), cus.Level(level), cus.CaseStatus(status), s.OpenedAt.UTC(), s.EnteredAt.UTC()
	if cancelledAt != nil {
		s.CancelledAt = cancelledAt.UTC()
	}
	var es []entrustmentRow
	var ds []documentRow
	if err = json.Unmarshal(entrustments, &es); err != nil {
		return nil, 0, err
	}
	if err = json.Unmarshal(documents, &ds); err != nil {
		return nil, 0, err
	}
	for _, e := range es {
		x := cus.Entrustment{Version: e.Version, Method: e.Method, Reference: e.Reference, From: e.ValidFrom.UTC(), Reason: deref(e.Reason),
			EvidenceSHA256: deref(e.EvidenceSHA), RecordedBy: e.RecordedBy, RecordedAt: e.RecordedAt.UTC(), EnteredAt: e.EnteredAt.UTC()}
		if e.ValidUntil != nil {
			x.Until = e.ValidUntil.UTC()
		}
		s.Entrustments = append(s.Entrustments, x)
	}
	for _, d := range ds {
		s.Documents = append(s.Documents, cus.Document{DocumentID: d.DocumentID, Version: d.Version, Type: d.Type, Reference: d.Reference,
			IssuedOn: deref(d.IssuedOn), Authority: deref(d.Authority), EvidenceRef: d.EvidenceRef, EvidenceSHA256: deref(d.EvidenceSHA),
			Reason: deref(d.Reason), RecordedBy: d.RecordedBy, RecordedAt: d.RecordedAt.UTC(), EnteredAt: d.EnteredAt.UTC()})
	}
	c, err := cus.RestoreCase(s)
	return c, revision, err
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func (s CaseStore) get(ctx context.Context, tenant, where, lock string, args ...any) (*cus.Case, int64, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, 0, err
	}
	return scanCase(tenant, q.QueryRow(ctx, selectCase+where+lock, append([]any{tenant}, args...)...))
}

func (s CaseStore) Get(ctx context.Context, tenant, id string) (*cus.Case, int64, error) {
	return s.get(ctx, tenant, `AND c.case_id=$2`, "", id)
}

func (s CaseStore) Lock(ctx context.Context, tenant, id string) (*cus.Case, int64, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return nil, 0, err
	}
	return scanCase(tenant, q.QueryRow(ctx, selectCase+`AND c.case_id=$2 FOR UPDATE OF c`, tenant, id))
}

func (s CaseStore) OfShipment(ctx context.Context, tenant, shipment string) (*cus.Case, int64, error) {
	return s.get(ctx, tenant, `AND c.shipment_id=$2 AND c.status <> 'CANCELLED'`, "", shipment)
}

func (s CaseStore) OfShipments(ctx context.Context, tenant string, shipments []string) ([]app.CaseOfShipment, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT shipment_id, case_id, status FROM cargo_cus.customs_case
      WHERE tenant_id=$1 AND shipment_id = ANY($2) AND status <> 'CANCELLED' ORDER BY shipment_id`, tenant, shipments)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []app.CaseOfShipment
	for rows.Next() {
		var r app.CaseOfShipment
		var status string
		if err := rows.Scan(&r.ShipmentID, &r.CaseID, &status); err != nil {
			return nil, err
		}
		r.Status = cus.CaseStatus(status)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s CaseStore) Insert(ctx context.Context, c *cus.Case) error {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return err
	}
	st := c.State()
	if _, err = q.Exec(ctx, `INSERT INTO cargo_cus.customs_case (tenant_id,case_id,shipment_id,legal_entity_id,exporter_party_id,exporter_party_revision,
        exporter_identifier_type,exporter_identifier,filer,level,capability_version,broker_party_id,broker_customs_code,status,opened_by,opened_at,
        entered_at,revision,updated_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,1,$17)`, st.TenantID, st.CaseID, st.ShipmentID,
		st.LegalEntityID, st.Exporter.PartyID, st.Exporter.PartyRevision, st.Exporter.IdentifierType, st.Exporter.Identifier, string(st.Filer),
		string(st.Level), null(st.CapabilityVersion), null(st.BrokerPartyID), null(st.BrokerCustomsCode), string(st.Status), st.OpenedBy, st.OpenedAt,
		st.EnteredAt); err != nil {
		return Classify(err)
	}
	for _, o := range st.OrderIDs {
		if _, err = q.Exec(ctx, `INSERT INTO cargo_cus.customs_case_order (tenant_id,case_id,order_id) VALUES ($1,$2,$3)`, st.TenantID, st.CaseID, o); err != nil {
			return err
		}
	}
	return s.additions(ctx, q, c)
}

// Save writes the case's status and what it added, at the revision after expected.
func (s CaseStore) Save(ctx context.Context, c *cus.Case, expected int64) (int64, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return 0, err
	}
	st := c.State()
	tag, err := q.Exec(ctx, `UPDATE cargo_cus.customs_case SET status=$4, cancel_reason=$5, cancelled_by=$6, cancelled_at=$7, revision=revision+1,
        updated_at=now() WHERE tenant_id=$1 AND case_id=$2 AND revision=$3`, st.TenantID, st.CaseID, expected, string(st.Status), null(st.CancelReason),
		null(st.CancelledBy), nullTime(st.CancelledAt))
	if err != nil {
		return 0, err
	}
	if tag.RowsAffected() != 1 {
		return 0, app.ErrRevision
	}
	return expected + 1, s.additions(ctx, q, c)
}

func (s CaseStore) additions(ctx context.Context, q bentopg.Executor, c *cus.Case) error {
	st := c.State()
	for _, e := range c.AddedEntrustments() {
		if _, err := q.Exec(ctx, `INSERT INTO cargo_cus.case_entrustment (tenant_id,case_id,version,method,reference,evidence_sha256,valid_from,valid_until,
            reason,recorded_by,recorded_at,entered_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, st.TenantID, st.CaseID, e.Version, e.Method,
			e.Reference, null(e.EvidenceSHA256), e.From, nullTime(e.Until), null(e.Reason), e.RecordedBy, e.RecordedAt, e.EnteredAt); err != nil {
			return err
		}
	}
	for _, d := range c.AddedDocuments() {
		if _, err := q.Exec(ctx, `INSERT INTO cargo_cus.case_supporting_document (tenant_id,case_id,document_id,version,document_type,reference,issued_on,
            issuing_authority,evidence_reference,evidence_sha256,reason,recorded_by,recorded_at,entered_at)
            VALUES ($1,$2,$3,$4,$5,$6,$7::date,$8,$9,$10,$11,$12,$13,$14)`, st.TenantID, st.CaseID, d.DocumentID, d.Version, d.Type, d.Reference,
			null(d.IssuedOn), null(d.Authority), d.EvidenceRef, null(d.EvidenceSHA256), null(d.Reason), d.RecordedBy, d.RecordedAt, d.EnteredAt); err != nil {
			return err
		}
	}
	return nil
}

// CommandReceipts stores the result of every committed CUS command for replays.
type CommandReceipts struct{ DB *bentopg.DB }

var _ app.Receipts = CommandReceipts{}

func (s CommandReceipts) Find(ctx context.Context, tenant, id string) (app.Receipt, bool, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return app.Receipt{}, false, err
	}
	r := app.Receipt{CommandID: id}
	var kind, result string
	var revision *int64
	err = q.QueryRow(ctx, `SELECT request_sha256,result_type,result_id,result_revision FROM cargo_cus.command_receipt WHERE tenant_id=$1 AND command_id=$2`,
		tenant, id).Scan(&r.RequestHash, &kind, &result, &revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return app.Receipt{}, false, nil
	}
	if err != nil {
		return app.Receipt{}, false, err
	}
	if revision == nil {
		return app.Receipt{}, false, fmt.Errorf("cus: receipt %s has no revision", id)
	}
	switch kind {
	case "Capability":
		k, entity, _ := strings.Cut(result, ":")
		r.Kind, r.LegalEntityID, r.Version = k, entity, int(*revision)
	case "Manifest": // manifests|version|hand-over|receipt|blocked (V2.152)
		parts := strings.SplitN(result, "|", 5)
		if len(parts) != 5 {
			return app.Receipt{}, false, fmt.Errorf("cus: receipt %s names %q", id, result)
		}
		v, err := strconv.Atoi(parts[1])
		if err != nil {
			return app.Receipt{}, false, err
		}
		r.ManifestID, r.Version, r.SubmissionID, r.ReceiptID, r.Blocked, r.Revision = parts[0], v, parts[2], parts[3], parts[4] == "B", *revision
	case "CustomsReceipt": // case|receipt (V2.150)
		caseID, receiptID, ok := strings.Cut(result, "|")
		if !ok {
			return app.Receipt{}, false, fmt.Errorf("cus: receipt %s names %q", id, result)
		}
		r.CaseID, r.ReceiptID, r.Revision = caseID, receiptID, *revision
	case "Declaration", "Blocked": // declaration|version|hand-over
		parts := strings.SplitN(result, "|", 3)
		if len(parts) != 3 {
			return app.Receipt{}, false, fmt.Errorf("cus: receipt %s names %q", id, result)
		}
		v, err := strconv.Atoi(parts[1])
		if err != nil {
			return app.Receipt{}, false, err
		}
		r.DeclarationID, r.Version, r.SubmissionID, r.Revision, r.Blocked = parts[0], v, parts[2], *revision, kind == "Blocked"
	default:
		r.CaseID, r.Revision = result, *revision
	}
	return r, true, nil
}

func (s CommandReceipts) Save(ctx context.Context, tenant string, r app.Receipt) error {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return err
	}
	kind, result, revision := "Case", r.CaseID, r.Revision
	switch {
	case r.ManifestID != "" || r.CaseID == "" && r.Kind == "" && r.DeclarationID == "" && r.ReceiptID == "":
		blocked := ""
		if r.Blocked {
			blocked = "B"
		}
		kind, result = "Manifest", strings.Join([]string{r.ManifestID, strconv.Itoa(r.Version), r.SubmissionID, r.ReceiptID, blocked}, "|")
	case r.ReceiptID != "":
		kind, result = "CustomsReceipt", r.CaseID+"|"+r.ReceiptID
	case r.DeclarationID != "":
		kind, result = "Declaration", r.DeclarationID+"|"+strconv.Itoa(r.Version)+"|"+r.SubmissionID
		if r.Blocked {
			kind = "Blocked"
		}
	case r.CaseID == "":
		kind, result, revision = "Capability", r.Kind+":"+r.LegalEntityID, int64(r.Version)
	}
	_, err = q.Exec(ctx, `INSERT INTO cargo_cus.command_receipt (tenant_id,command_id,request_sha256,result_type,result_id,result_revision)
        VALUES ($1,$2,$3,$4,$5,$6)`, tenant, r.CommandID, r.RequestHash, kind, result, revision)
	if violates(err, "23505", "command_receipt_pkey") { // the same command, sent twice at once: the other one committed
		return app.ErrWrittenMeanwhile
	}
	return err
}

// Outbox writes CUS events to the Bento Outbox in the command's transaction.
type Outbox struct {
	Writer     eventing.OutboxWriter
	CommandID  string
	RecordedAt time.Time
}

func (o Outbox) EnqueueCUSEvent(ctx context.Context, e cus.Event) error {
	envelope, err := CUSEnvelope(o.CommandID, e, o.RecordedAt)
	if err != nil {
		return err
	}
	return o.Writer.Enqueue(ctx, envelope)
}

// CUSEnvelope maps a CUS event to its Bento envelope. The event ID is derived from the command, the type and what the
// event names, so a retried command yields the same event ID. A case's events share its partition; a capability's
// share the capability's.
func CUSEnvelope(commandID string, e cus.Event, recordedAt time.Time) (eventing.Envelope, error) {
	subject := "case:" + e.CaseID
	switch {
	case e.ManifestID != "": // a house manifest's (V2.152)
		subject = "manifest:" + e.ManifestID
	case e.ScreeningListID != "": // screening's (V2.155)
		subject = "screening-list:" + e.ScreeningListID
	case e.ScreeningCaseID != "":
		subject = "screening:" + e.ScreeningCaseID
	case e.ScreeningGate: // the screening gate's (V2.156)
		subject = "screening-gate"
	case e.CaseID == "":
		subject = "capability:" + e.LegalEntityID + "/" + string(e.Kind)
	}
	digest := sha256.Sum256([]byte(commandID + "\x00" + e.Type + "\x00" + e.TenantID + "\x00" + subject + "\x00" + strconv.Itoa(e.Version) + "\x00" +
		e.DocumentID + "\x00" + strconv.Itoa(e.DocumentVersion) + "\x00" + e.DeclarationID + "\x00" + e.SubmissionID + "\x00" + e.Outcome + "\x00" +
		e.ReceiptID + "\x00" + e.ReceiptKind + "\x00" + e.ManifestID + "\x00" + e.ScreeningListID + "\x00" + e.ScreeningCaseID))
	payload, err := json.Marshal(api.EventPayload{TenantID: e.TenantID, LegalEntityID: e.LegalEntityID, FilingKind: string(e.Kind), Version: e.Version,
		CaseID: e.CaseID, ShipmentID: e.ShipmentID, DocumentID: e.DocumentID, DocumentVersion: e.DocumentVersion, DeclarationID: e.DeclarationID,
		SubmissionID: e.SubmissionID, Outcome: e.Outcome, ReceiptID: e.ReceiptID, ReceiptKind: e.ReceiptKind, ManifestID: e.ManifestID,
		ScreeningListID: e.ScreeningListID, ScreeningCaseID: e.ScreeningCaseID})
	if err != nil {
		return eventing.Envelope{}, err
	}
	envelope := eventing.Envelope{
		SpecVersion: eventing.SpecVersionV1, ID: eventing.EventID(hex.EncodeToString(digest[:])),
		Source: api.Source, Type: eventing.EventType(e.Type), Version: 1,
		Scope: e.TenantID, Subject: subject, PartitionKey: e.TenantID + ":" + subject,
		OccurredAt: e.At.UTC(), RecordedAt: recordedAt.UTC(),
		ContentType: eventing.JSONContentType, Payload: payload,
	}
	return envelope, envelope.Validate()
}
