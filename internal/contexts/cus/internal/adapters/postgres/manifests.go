package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	app "go.idp.xyz/idp-cargo/internal/contexts/cus/internal/application"
	cus "go.idp.xyz/idp-cargo/internal/contexts/cus/internal/domain"
)

// ManifestStore reads and writes cargo_cus.house_manifest with its versions, hand-overs, outcomes, receipts and their
// checks (V2.152).
type ManifestStore struct{ DB *bentopg.DB }

var _ app.ManifestStore = ManifestStore{}

func (s ManifestStore) read(ctx context.Context, tenant, id string, lock bool) (*cus.Manifest, int64, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if lock && err == nil {
		q, err = s.DB.RequireExecutor(ctx)
	}
	if err != nil {
		return nil, 0, err
	}
	sql := `SELECT document_id, shipment_id, legal_entity_id, level, status, end_reason, created_by, created_at, revision
        FROM cargo_cus.house_manifest WHERE tenant_id=$1 AND manifest_id=$2`
	if lock {
		sql += ` FOR UPDATE`
	}
	st := cus.ManifestState{TenantID: tenant, ManifestID: id}
	var level, status string
	var reason *string
	var revision int64
	err = q.QueryRow(ctx, sql, tenant, id).Scan(&st.DocumentID, &st.ShipmentID, &st.LegalEntityID, &level, &status, &reason, &st.CreatedBy, &st.CreatedAt, &revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, fmt.Errorf("%w: house manifest %s", app.ErrUnknownManifest, id)
	}
	if err != nil {
		return nil, 0, err
	}
	st.Level, st.Status, st.EndReason, st.CreatedAt = cus.Level(level), cus.ManifestStatus(status), deref(reason), st.CreatedAt.UTC()
	rows, err := q.Query(ctx, `SELECT version, purpose, status, content, sha256, reason, drafted_by, drafted_at, draft_entered_at, prepared_by, prepared_at,
        prepared_entered_at
        FROM cargo_cus.manifest_version WHERE tenant_id=$1 AND manifest_id=$2 ORDER BY version`, tenant, id)
	if err != nil {
		return nil, 0, err
	}
	for rows.Next() {
		var v cus.ManifestVersion
		var purpose, vstatus string
		var content []byte
		var sha, vreason, preparedBy *string
		var preparedAt, preparedEntered *time.Time
		if err = rows.Scan(&v.No, &purpose, &vstatus, &content, &sha, &vreason, &v.DraftedBy, &v.DraftedAt, &v.DraftEnteredAt, &preparedBy, &preparedAt,
			&preparedEntered); err != nil {
			rows.Close()
			return nil, 0, err
		}
		if err = json.Unmarshal(content, &v.Content); err != nil {
			rows.Close()
			return nil, 0, err
		}
		v.Purpose, v.Status, v.SHA256, v.Reason, v.PreparedBy = cus.ManifestPurpose(purpose), cus.VersionStatus(vstatus), deref(sha), deref(vreason), deref(preparedBy)
		v.DraftedAt, v.DraftEnteredAt = v.DraftedAt.UTC(), v.DraftEnteredAt.UTC()
		if preparedAt != nil {
			v.PreparedAt, v.PreparedEnteredAt = preparedAt.UTC(), preparedEntered.UTC()
		}
		st.Versions = append(st.Versions, v)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, 0, err
	}
	rows, err = q.Query(ctx, `SELECT s.submission_id, s.version, s.transmitter_party_id, s.transmitter_code, s.capability_version, s.status, s.pdf_sha256,
            s.block_reason, s.deadline_at, s.deadline_source, s.no_later_than, s.change_situation, s.change_evidence_reference, s.change_evidence_sha256, s.sent_by, s.sent_at,
            s.entered_at,
            coalesce((SELECT json_agg(json_build_object('outcome_no', o.outcome_no, 'outcome', o.outcome, 'evidence_reference', o.evidence_reference,
              'evidence_sha256', o.evidence_sha256, 'reason', o.reason, 'recorded_by', o.recorded_by, 'recorded_at', o.recorded_at, 'entered_at', o.entered_at)
              ORDER BY o.outcome_no) FROM cargo_cus.manifest_submission_outcome o WHERE o.tenant_id = s.tenant_id AND o.submission_id = s.submission_id), '[]'::json)
        FROM cargo_cus.manifest_submission s WHERE s.tenant_id=$1 AND s.manifest_id=$2 ORDER BY s.sent_at, s.entered_at, s.submission_id`, tenant, id)
	if err != nil {
		return nil, 0, err
	}
	for rows.Next() {
		var x cus.ManifestSubmission
		var code, pdf, block, dsrc, situation, evRef, evSHA *string
		var capability *int
		var deadline, latest *time.Time
		var sstatus string
		var outcomes []byte
		if err = rows.Scan(&x.SubmissionID, &x.Version, &x.BrokerPartyID, &code, &capability, &sstatus, &pdf, &block, &deadline, &dsrc, &latest, &situation,
			&evRef, &evSHA, &x.SentBy, &x.SentAt, &x.EnteredAt, &outcomes); err != nil {
			rows.Close()
			return nil, 0, err
		}
		x.BrokerCustomsCode, x.PDFSHA256, x.BlockReason, x.Status = deref(code), deref(pdf), deref(block), cus.SubmissionStatus(sstatus)
		if capability != nil {
			x.CapabilityVersion = *capability
		}
		if deadline != nil {
			x.Deadline = cus.Deadline{At: deadline.UTC(), Source: deref(dsrc)}
		} else if latest != nil {
			x.Deadline = cus.Deadline{NoLaterThan: latest.UTC()}
		}
		if situation != nil {
			x.Change = &cus.ChangeApplication{Situation: *situation, EvidenceRef: deref(evRef), EvidenceSHA256: deref(evSHA)}
		}
		x.SentAt, x.EnteredAt = x.SentAt.UTC(), x.EnteredAt.UTC()
		var os []outcomeRow
		if err = json.Unmarshal(outcomes, &os); err != nil {
			rows.Close()
			return nil, 0, err
		}
		for _, o := range os {
			x.Outcomes = append(x.Outcomes, cus.ResultOf{No: o.No, Outcome: cus.Outcome(o.Outcome), EvidenceRef: deref(o.EvidenceRef),
				EvidenceSHA256: deref(o.EvidenceSHA), Reason: deref(o.Reason), RecordedBy: o.RecordedBy, RecordedAt: o.RecordedAt.UTC(), EnteredAt: o.EnteredAt.UTC()})
		}
		st.Submissions = append(st.Submissions, x)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, 0, err
	}
	rows, err = q.Query(ctx, `SELECT r.receipt_id, r.submission_id, r.kind, r.source, r.message_id, r.customs_at, r.house_number, r.evidence_reference,
            r.evidence_sha256, r.reason, r.recorded_by, r.received_at, r.entered_at,
            coalesce((SELECT json_agg(json_build_object('check_no', k.check_no, 'outcome', k.outcome, 'reason', k.reason, 'checked_by', k.checked_by,
              'checked_at', k.checked_at, 'entered_at', k.entered_at) ORDER BY k.check_no) FROM cargo_cus.manifest_receipt_check k
              WHERE k.tenant_id = r.tenant_id AND k.receipt_id = r.receipt_id), '[]'::json)
        FROM cargo_cus.manifest_receipt r WHERE r.tenant_id=$1 AND r.manifest_id=$2 ORDER BY r.entered_at, r.receipt_id`, tenant, id)
	if err != nil {
		return nil, 0, err
	}
	for rows.Next() {
		var r cus.CustomsReceipt
		var sub, rreason *string
		var kind, source string
		var checks []byte
		if err = rows.Scan(&r.ReceiptID, &sub, &kind, &source, &r.MessageID, &r.CustomsAt, &r.BillNo, &r.EvidenceRef, &r.EvidenceSHA256, &rreason, &r.RecordedBy,
			&r.ReceivedAt, &r.EnteredAt, &checks); err != nil {
			rows.Close()
			return nil, 0, err
		}
		r.CaseID, r.SubmissionID, r.Kind, r.Source, r.Reason = id, deref(sub), cus.ReceiptKind(kind), cus.ReceiptSource(source), deref(rreason)
		r.CustomsAt, r.ReceivedAt, r.EnteredAt = r.CustomsAt.UTC(), r.ReceivedAt.UTC(), r.EnteredAt.UTC()
		var cs []checkRow
		if err = json.Unmarshal(checks, &cs); err != nil {
			rows.Close()
			return nil, 0, err
		}
		for _, c := range cs {
			r.Checks = append(r.Checks, cus.ReceiptCheck{No: c.No, Outcome: cus.CheckOutcome(c.Outcome), Reason: deref(c.Reason), By: c.By, At: c.At.UTC(),
				EnteredAt: c.EnteredAt.UTC()})
		}
		st.Receipts = append(st.Receipts, r)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, 0, err
	}
	m, err := cus.RestoreManifest(st)
	return m, revision, err
}

func (s ManifestStore) Get(ctx context.Context, tenant, id string) (*cus.Manifest, int64, error) {
	return s.read(ctx, tenant, id, false)
}

func (s ManifestStore) Lock(ctx context.Context, tenant, id string) (*cus.Manifest, int64, error) {
	return s.read(ctx, tenant, id, true)
}

func (s ManifestStore) ids(ctx context.Context, sql string, args ...any) ([]string, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s ManifestStore) OfDocument(ctx context.Context, tenant, document string) ([]string, error) {
	return s.ids(ctx, `SELECT manifest_id FROM cargo_cus.house_manifest WHERE tenant_id=$1 AND document_id=$2 ORDER BY created_at, manifest_id`, tenant, document)
}

func (s ManifestStore) ToUpdate(ctx context.Context, tenant string, limit int) ([]string, error) {
	return s.ids(ctx, `SELECT m.manifest_id FROM cargo_cus.house_manifest m WHERE m.tenant_id=$1 AND m.status='OPEN' AND m.level='L1'
        AND EXISTS (SELECT 1 FROM cargo_cus.manifest_version v WHERE v.tenant_id=m.tenant_id AND v.manifest_id=m.manifest_id AND v.status='DRAFT')
        ORDER BY m.updated_at, m.manifest_id LIMIT $2`, tenant, limit)
}

func (s ManifestStore) OfShipments(ctx context.Context, tenant string, shipments []string) ([]string, error) {
	return s.ids(ctx, `SELECT manifest_id FROM cargo_cus.house_manifest WHERE tenant_id=$1 AND shipment_id = ANY($2) ORDER BY created_at, manifest_id`,
		tenant, shipments)
}

func (s ManifestStore) OfSubmission(ctx context.Context, tenant, submission string) (string, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return "", err
	}
	var id string
	err = q.QueryRow(ctx, `SELECT manifest_id FROM cargo_cus.manifest_submission WHERE tenant_id=$1 AND submission_id=$2`, tenant, submission).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("%w: hand-over %s", app.ErrUnknownManifest, submission)
	}
	return id, err
}

func (s ManifestStore) Insert(ctx context.Context, m *cus.Manifest) error {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return err
	}
	st := m.State()
	v := st.Versions[0]
	if _, err = q.Exec(ctx, `INSERT INTO cargo_cus.house_manifest (tenant_id,manifest_id,document_id,master_number,shipment_id,legal_entity_id,level,status,
        created_by,created_at,entered_at,revision,updated_at) VALUES ($1,$2,$3,$4,$5,$6,$7,'OPEN',$8,$9,$10,1,$10)`, st.TenantID, st.ManifestID, st.DocumentID,
		v.Content.MasterNumber, st.ShipmentID, st.LegalEntityID, string(st.Level), st.CreatedBy, st.CreatedAt, v.DraftEnteredAt); err != nil {
		return Classify(err)
	}
	return s.write(ctx, q, m)
}

// Save writes what the manifest changed and moves it to the revision after expected (ended, when it ended).
func (s ManifestStore) Save(ctx context.Context, m *cus.Manifest, expected int64) (int64, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return 0, err
	}
	if err = s.write(ctx, q, m); err != nil {
		return 0, err
	}
	st := m.State()
	tag, err := q.Exec(ctx, `UPDATE cargo_cus.house_manifest SET revision=revision+1, level=$6, status=$4, end_reason=$5, updated_at=now()
        WHERE tenant_id=$1 AND manifest_id=$2 AND revision=$3`, st.TenantID, st.ManifestID, expected, string(st.Status), null(st.EndReason), string(st.Level))
	if err != nil {
		return 0, Classify(err)
	}
	if tag.RowsAffected() != 1 {
		return 0, app.ErrRevision
	}
	return expected + 1, nil
}

// write writes the versions (the one superseded first), the hand-overs, the receipts and checks, then the outcomes
// (a return's sees its receipt verified) and the statuses.
func (s ManifestStore) write(ctx context.Context, q bentopg.Executor, m *cus.Manifest) error {
	st := m.State()
	ch := m.Changed()
	exec := func(sql string, args ...any) error {
		_, err := q.Exec(ctx, sql, args...)
		return Classify(err)
	}
	if ch.Superseded > 0 {
		if err := exec(`UPDATE cargo_cus.manifest_version SET status='SUPERSEDED' WHERE tenant_id=$1 AND manifest_id=$2 AND version=$3`, st.TenantID,
			st.ManifestID, ch.Superseded); err != nil {
			return err
		}
	}
	version := func(v cus.ManifestVersion) error {
		content, err := json.Marshal(v.Content)
		if err != nil {
			return err
		}
		return exec(`UPDATE cargo_cus.manifest_version SET purpose=$4, status=$5, content=$6, sha256=$7, reason=$8, drafted_by=$9, drafted_at=$10,
            draft_entered_at=$11, prepared_by=$12, prepared_at=$13, prepared_entered_at=$14 WHERE tenant_id=$1 AND manifest_id=$2 AND version=$3`, st.TenantID,
			st.ManifestID, v.No, string(v.Purpose), string(v.Status), content, null(v.SHA256), null(v.Reason), v.DraftedBy, v.DraftedAt, v.DraftEnteredAt,
			null(v.PreparedBy), nullTime(v.PreparedAt), nullTime(v.PreparedEnteredAt))
	}
	if ch.Draft != nil {
		if err := version(*ch.Draft); err != nil {
			return err
		}
	}
	for _, v := range ch.Versions {
		content, err := json.Marshal(v.Content)
		if err != nil {
			return err
		}
		if err = exec(`INSERT INTO cargo_cus.manifest_version (tenant_id,manifest_id,version,purpose,status,content,reason,drafted_by,drafted_at,draft_entered_at)
            VALUES ($1,$2,$3,$4,'DRAFT',$5,$6,$7,$8,$9)`, st.TenantID, st.ManifestID, v.No, string(v.Purpose), content, null(v.Reason), v.DraftedBy, v.DraftedAt,
			v.DraftEnteredAt); err != nil {
			return err
		}
		if v.Status != cus.VersionDraft {
			if err = version(v); err != nil {
				return err
			}
		}
	}
	for _, x := range ch.Subs {
		var situation, evRef, evSHA any
		if x.Change != nil {
			situation, evRef, evSHA = x.Change.Situation, x.Change.EvidenceRef, x.Change.EvidenceSHA256
		}
		if err := exec(`INSERT INTO cargo_cus.manifest_submission (tenant_id,submission_id,manifest_id,version,transmitter_party_id,transmitter_code,
            capability_version,status,pdf_sha256,block_reason,deadline_at,deadline_source,change_situation,change_evidence_reference,change_evidence_sha256,
            sent_by,sent_at,entered_at,no_later_than)
            VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)`, st.TenantID, x.SubmissionID, st.ManifestID, x.Version, x.BrokerPartyID,
			null(x.BrokerCustomsCode), null(x.CapabilityVersion), string(x.Status), null(x.PDFSHA256), null(x.BlockReason), nullTime(x.Deadline.At),
			null(x.Deadline.Source), situation, evRef, evSHA, x.SentBy, x.SentAt, x.EnteredAt, nullTime(x.Deadline.NoLaterThan)); err != nil {
			return err
		}
	}
	insertChecks := func(id string, cs []cus.ReceiptCheck) error {
		for _, c := range cs {
			if err := exec(`INSERT INTO cargo_cus.manifest_receipt_check (tenant_id,receipt_id,check_no,outcome,reason,checked_by,checked_at,entered_at)
                VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, st.TenantID, id, c.No, string(c.Outcome), null(c.Reason), c.By, c.At, c.EnteredAt); err != nil {
				return err
			}
		}
		return nil
	}
	for _, r := range ch.Receipts {
		if err := exec(`INSERT INTO cargo_cus.manifest_receipt (tenant_id,receipt_id,manifest_id,submission_id,kind,source,message_id,customs_at,house_number,
              evidence_reference,evidence_sha256,reason,recorded_by,received_at,entered_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
			st.TenantID, r.ReceiptID, st.ManifestID, null(r.SubmissionID), string(r.Kind), string(r.Source), r.MessageID, r.CustomsAt, r.BillNo, r.EvidenceRef,
			r.EvidenceSHA256, null(r.Reason), r.RecordedBy, r.ReceivedAt, r.EnteredAt); err != nil {
			return err
		}
		if err := insertChecks(r.ReceiptID, r.Checks); err != nil {
			return err
		}
	}
	for id, cs := range ch.Checks {
		if err := insertChecks(id, cs); err != nil {
			return err
		}
	}
	for _, x := range ch.SubStatus {
		if err := exec(`UPDATE cargo_cus.manifest_submission SET status=$3 WHERE tenant_id=$1 AND submission_id=$2`, st.TenantID, x.SubmissionID,
			string(x.Status)); err != nil {
			return err
		}
	}
	for _, x := range st.Submissions {
		for _, o := range ch.Outcomes[x.SubmissionID] {
			if err := exec(`INSERT INTO cargo_cus.manifest_submission_outcome (tenant_id,submission_id,outcome_no,outcome,evidence_reference,evidence_sha256,reason,
                recorded_by,recorded_at,entered_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, st.TenantID, x.SubmissionID, o.No, string(o.Outcome),
				null(o.EvidenceRef), null(o.EvidenceSHA256), null(o.Reason), o.RecordedBy, o.RecordedAt, o.EnteredAt); err != nil {
				return err
			}
		}
	}
	return nil
}
