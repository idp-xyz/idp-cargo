// Package postgres is EVT's persistence: the evidence recorded here, its supersessions, the command receipts and the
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
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"go.idp.xyz/idp-bento-go/eventing"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	app "go.idp.xyz/idp-cargo/internal/contexts/evt/internal/application"
	evt "go.idp.xyz/idp-cargo/internal/contexts/evt/internal/domain"
)

// EvidenceStore reads and writes cargo_evt.evidence and cargo_evt.evidence_supersession.
type EvidenceStore struct{ DB *bentopg.DB }

var _ app.EvidenceStore = EvidenceStore{}

const selectEvidence = `SELECT e.evidence_id, e.subject_kind, e.subject_id, e.code, e.classifier, e.event_at, e.document_source, e.document_reference,
    coalesce(e.document_sha256, ''), coalesce(e.transport, ''), coalesce(e.location, ''), coalesce(e.pieces, 0), coalesce(e.total_pieces, 0),
    coalesce(e.note, ''), coalesce(e.supersedes, ''), coalesce(e.rerecords, ''), e.recorded_by, e.recorded_at, e.entered_at,
    s.evidence_id IS NOT NULL, coalesce(s.new_evidence_id, ''), coalesce(s.reason, '')
  FROM cargo_evt.evidence e LEFT JOIN cargo_evt.evidence_supersession s ON s.tenant_id = e.tenant_id AND s.evidence_id = e.evidence_id
  WHERE e.tenant_id = $1 AND `

func scan(tenant string, row pgx.Row) (evt.Recorded, error) {
	r := evt.Recorded{TenantID: tenant}
	var superseded bool
	err := row.Scan(&r.ID, &r.SubjectKind, &r.SubjectID, &r.Code, &r.Classifier, &r.EventAt, &r.Document.Source, &r.Document.Reference, &r.Document.SHA256,
		&r.Transport, &r.Location, &r.Pieces, &r.TotalPieces, &r.Note, &r.Supersedes, &r.Rerecords, &r.By, &r.At, &r.EnteredAt, &superseded, &r.SupersededBy,
		&r.SupersedeReason)
	r.EventAt, r.At, r.EnteredAt = r.EventAt.UTC(), r.At.UTC(), r.EnteredAt.UTC()
	r.Retracted = superseded && r.SupersededBy == ""
	return r, err
}

func (s EvidenceStore) one(ctx context.Context, tenant, where, arg string) (evt.Recorded, bool, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return evt.Recorded{}, false, err
	}
	r, err := scan(tenant, q.QueryRow(ctx, selectEvidence+where, tenant, arg))
	if errors.Is(err, pgx.ErrNoRows) {
		return evt.Recorded{}, false, nil
	}
	return r, err == nil, err
}

func (s EvidenceStore) Get(ctx context.Context, tenant, id string) (evt.Recorded, bool, error) {
	return s.one(ctx, tenant, `e.evidence_id = $2`, id)
}

// Stating reads every record of the fact r is of, corrections that state it included, in the order they were entered:
// the evidence that stands, if any, and the superseded evidence.
func (s EvidenceStore) Stating(ctx context.Context, r evt.Recorded) ([]evt.Recorded, error) {
	return s.list(ctx, r.TenantID, `e.subject_kind = $2 AND e.subject_id = $3 AND e.code = $4 AND e.classifier = $5 AND e.event_at = $6 AND e.document_source = $7
        AND e.document_reference = $8 ORDER BY e.entered_at, e.evidence_id`,
		r.SubjectKind, r.SubjectID, r.Code, r.Classifier, r.EventAt, r.Document.Source, r.Document.Reference)
}

func (s EvidenceStore) OfSubject(ctx context.Context, tenant, kind, subject string) ([]evt.Recorded, error) {
	return s.list(ctx, tenant, `e.subject_kind = $2 AND e.subject_id = $3 ORDER BY e.entered_at, e.evidence_id`, kind, subject)
}

func (s EvidenceStore) list(ctx context.Context, tenant, where string, args ...any) ([]evt.Recorded, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, selectEvidence+where, append([]any{tenant}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []evt.Recorded
	for rows.Next() {
		r, err := scan(tenant, rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func null[T comparable](v T) any {
	var zero T
	if v == zero {
		return nil
	}
	return v
}

func violates(err error, code, constraint string) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.Code == code && pg.ConstraintName == constraint
}

// Insert writes evidence. An evidence id that is taken is ErrDuplicateID; a correction or a new record of evidence
// another command corrected or recorded anew meanwhile is evt.ErrSuperseded; the same fact recorded by a command that
// committed meanwhile is ErrWrittenMeanwhile.
func (s EvidenceStore) Insert(ctx context.Context, r evt.Recorded) error {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `INSERT INTO cargo_evt.evidence (tenant_id,evidence_id,subject_kind,subject_id,code,classifier,event_at,document_source,
        document_reference,document_sha256,transport,location,pieces,total_pieces,note,supersedes,rerecords,recorded_by,recorded_at,entered_at)
        VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20)`,
		r.TenantID, r.ID, r.SubjectKind, r.SubjectID, r.Code, r.Classifier, r.EventAt, r.Document.Source, r.Document.Reference, null(r.Document.SHA256),
		null(r.Transport), null(r.Location), null(r.Pieces), null(r.TotalPieces), null(r.Note), null(r.Supersedes), null(r.Rerecords), r.By, r.At, r.EnteredAt)
	switch {
	case violates(err, "23505", "evidence_pkey"):
		return app.ErrDuplicateID
	case violates(err, "23505", "evidence_corrects_once"), violates(err, "23505", "evidence_once") && r.Supersedes != "":
		return evt.ErrSuperseded // the same correction of the same evidence is the same fact: the other command's stands
	case violates(err, "23505", "evidence_once"), violates(err, "23505", "evidence_rerecords_once"):
		return app.ErrWrittenMeanwhile
	}
	return err
}

// Supersede writes a supersession. Evidence superseded already, by this or a concurrent command, is evt.ErrSuperseded.
func (s EvidenceStore) Supersede(ctx context.Context, x evt.Supersession) error {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `INSERT INTO cargo_evt.evidence_supersession (tenant_id,evidence_id,new_evidence_id,reason,superseded_by,superseded_at,entered_at)
        VALUES ($1,$2,$3,$4,$5,$6,$7)`, x.TenantID, x.EvidenceID, null(x.NewID), x.Reason, x.By, x.At, x.EnteredAt)
	if violates(err, "23505", "evidence_supersession_pkey") {
		return evt.ErrSuperseded
	}
	return err
}

// Classify puts a refusal the database makes when a command's transaction commits into the application's words: other
// evidence of the fact was committed meanwhile.
func Classify(err error) error {
	if violates(err, "23505", "evidence_one_stands") {
		return fmt.Errorf("%w: %w", app.ErrWrittenMeanwhile, err)
	}
	return err
}

// CommandReceipts stores the result of every committed EVT command for replays.
type CommandReceipts struct{ DB *bentopg.DB }

var _ app.Receipts = CommandReceipts{}

func (s CommandReceipts) Find(ctx context.Context, tenant, id string) (app.Receipt, bool, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return app.Receipt{}, false, err
	}
	r := app.Receipt{CommandID: id}
	var kind, result string
	var revision, version *int
	err = q.QueryRow(ctx, `SELECT request_sha256,result_type,result_id,result_revision,result_settings_version FROM cargo_evt.command_receipt
        WHERE tenant_id=$1 AND command_id=$2`, tenant, id).Scan(&r.RequestHash, &kind, &result, &revision, &version)
	if errors.Is(err, pgx.ErrNoRows) {
		return app.Receipt{}, false, nil
	}
	switch {
	case kind == "Case" && revision != nil:
		r.CaseID, r.Revision = result, *revision
	case kind == "EvtSettings" && revision != nil:
		r.SettingsChangeID, r.Revision = result, *revision
		if version != nil {
			r.SettingsVersion = *version
		}
	default:
		r.EvidenceID = result
	}
	return r, err == nil, err
}

func (s CommandReceipts) Save(ctx context.Context, tenant string, r app.Receipt) error {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return err
	}
	kind, result, revision, version := "Evidence", r.EvidenceID, any(nil), any(nil)
	switch {
	case r.CaseID != "":
		kind, result, revision = "Case", r.CaseID, r.Revision
	case r.SettingsChangeID != "":
		kind, result, revision = "EvtSettings", r.SettingsChangeID, r.Revision
		if r.SettingsVersion > 0 { // a command that made no version has none
			version = r.SettingsVersion
		}
	}
	_, err = q.Exec(ctx, `INSERT INTO cargo_evt.command_receipt (tenant_id,command_id,request_sha256,result_type,result_id,result_revision,
        result_settings_version) VALUES ($1,$2,$3,$4,$5,$6,$7)`, tenant, r.CommandID, r.RequestHash, kind, result, revision, version)
	if violates(err, "23505", "command_receipt_pkey") { // the same command, sent twice at once: the other one committed
		return app.ErrWrittenMeanwhile
	}
	return err
}

// Outbox writes EVT events to the Bento Outbox in the command's transaction.
type Outbox struct {
	Writer     eventing.OutboxWriter
	CommandID  string
	RecordedAt time.Time
}

func (o Outbox) EnqueueEVTEvent(ctx context.Context, e app.Event) error {
	envelope, err := EVTEnvelope(o.CommandID, e, o.RecordedAt)
	if err != nil {
		return err
	}
	return o.Writer.Enqueue(ctx, envelope)
}

// EVTEnvelope maps an EVT event to its Bento envelope. The event ID is derived from the command, the type and the
// evidence, so a retried command yields the same event ID. All events of a subject share its partition.
func EVTEnvelope(commandID string, e app.Event, recordedAt time.Time) (eventing.Envelope, error) {
	subject := e.SubjectKind + ":" + e.SubjectID
	digest := sha256.Sum256([]byte(commandID + "\x00" + e.Type + "\x00" + e.TenantID + "\x00" + subject + "\x00" + e.EvidenceID + "\x00" + e.NewEvidenceID +
		"\x00" + strconv.Itoa(e.EventNo)))
	payload, err := json.Marshal(api.EventPayload{TenantID: e.TenantID, SubjectKind: e.SubjectKind, SubjectID: e.SubjectID, EvidenceID: e.EvidenceID,
		Code: e.Code, NewEvidenceID: e.NewEvidenceID, EventNo: e.EventNo})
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
