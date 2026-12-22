package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	app "go.idp.xyz/idp-cargo/internal/contexts/cus/internal/application"
	cus "go.idp.xyz/idp-cargo/internal/contexts/cus/internal/domain"
)

// DeclarationStore reads and writes cargo_cus.export_declaration with its versions, hand-overs and their outcomes (V2.149).
type DeclarationStore struct{ DB *bentopg.DB }

var _ app.DeclarationStore = DeclarationStore{}

type versionRow struct {
	Version           int             `json:"version"`
	Status            string          `json:"status"`
	Content           json.RawMessage `json:"content"`
	SHA256            *string         `json:"sha256"`
	Reason            *string         `json:"reason"`
	DraftedBy         string          `json:"drafted_by"`
	DraftedAt         time.Time       `json:"drafted_at"`
	DraftEnteredAt    time.Time       `json:"draft_entered_at"`
	PreparedBy        *string         `json:"prepared_by"`
	PreparedAt        *time.Time      `json:"prepared_at"`
	PreparedEnteredAt *time.Time      `json:"prepared_entered_at"`
}

type outcomeRow struct {
	No          int       `json:"outcome_no"`
	Outcome     string    `json:"outcome"`
	EvidenceRef *string   `json:"evidence_reference"`
	EvidenceSHA *string   `json:"evidence_sha256"`
	Reason      *string   `json:"reason"`
	RecordedBy  string    `json:"recorded_by"`
	RecordedAt  time.Time `json:"recorded_at"`
	EnteredAt   time.Time `json:"entered_at"`
}

type submissionRow struct {
	SubmissionID      string       `json:"submission_id"`
	Version           int          `json:"version"`
	BrokerPartyID     string       `json:"broker_party_id"`
	BrokerCustomsCode *string      `json:"broker_customs_code"`
	CapabilityVersion *int         `json:"capability_version"`
	Status            string       `json:"status"`
	PDFSHA256         *string      `json:"pdf_sha256"`
	BlockReason       *string      `json:"block_reason"`
	SentBy            string       `json:"sent_by"`
	SentAt            time.Time    `json:"sent_at"`
	EnteredAt         time.Time    `json:"entered_at"`
	Outcomes          []outcomeRow `json:"outcomes"`
}

const selectDeclaration = `SELECT d.declaration_id, d.case_id, d.shipment_id, d.created_by, d.created_at, d.revision,
    (SELECT json_agg(v ORDER BY v.version) FROM cargo_cus.declaration_version v WHERE v.tenant_id=d.tenant_id AND v.declaration_id=d.declaration_id),
    (SELECT coalesce(json_agg(json_build_object('submission_id', s.submission_id, 'version', s.version, 'broker_party_id', s.broker_party_id,
        'broker_customs_code', s.broker_customs_code, 'capability_version', s.capability_version, 'status', s.status, 'pdf_sha256', s.pdf_sha256,
        'block_reason', s.block_reason, 'sent_by', s.sent_by, 'sent_at', s.sent_at, 'entered_at', s.entered_at,
        'outcomes', (SELECT coalesce(json_agg(o ORDER BY o.outcome_no), '[]') FROM cargo_cus.submission_outcome o
          WHERE o.tenant_id=s.tenant_id AND o.submission_id=s.submission_id)) ORDER BY s.sent_at, s.submission_id), '[]')
      FROM cargo_cus.filing_submission s WHERE s.tenant_id=d.tenant_id AND s.declaration_id=d.declaration_id)
  FROM cargo_cus.export_declaration d WHERE d.tenant_id=$1 AND d.declaration_id=$2`

func scanDeclaration(tenant string, row pgx.Row) (*cus.Declaration, int64, error) {
	s := cus.DeclarationState{TenantID: tenant}
	var revision int64
	var versions, subs []byte
	err := row.Scan(&s.DeclarationID, &s.CaseID, &s.ShipmentID, &s.CreatedBy, &s.CreatedAt, &revision, &versions, &subs)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, app.ErrUnknownDeclaration
	}
	if err != nil {
		return nil, 0, err
	}
	s.CreatedAt = s.CreatedAt.UTC()
	var vs []versionRow
	var ss []submissionRow
	if err = json.Unmarshal(versions, &vs); err != nil {
		return nil, 0, err
	}
	if err = json.Unmarshal(subs, &ss); err != nil {
		return nil, 0, err
	}
	for _, v := range vs {
		x := cus.Version{No: v.Version, Status: cus.VersionStatus(v.Status), SHA256: deref(v.SHA256), Reason: deref(v.Reason), DraftedBy: v.DraftedBy,
			DraftedAt: v.DraftedAt.UTC(), DraftEnteredAt: v.DraftEnteredAt.UTC(), PreparedBy: deref(v.PreparedBy)}
		if err = json.Unmarshal(v.Content, &x.Content); err != nil {
			return nil, 0, err
		}
		if x.Content.Lines == nil {
			x.Content.Lines = []cus.Line{}
		}
		if v.PreparedAt != nil {
			x.PreparedAt = v.PreparedAt.UTC()
		}
		if v.PreparedEnteredAt != nil {
			x.PreparedEnteredAt = v.PreparedEnteredAt.UTC()
		}
		s.Versions = append(s.Versions, x)
	}
	for _, r := range ss {
		x := cus.Submission{SubmissionID: r.SubmissionID, Version: r.Version, BrokerPartyID: r.BrokerPartyID, BrokerCustomsCode: deref(r.BrokerCustomsCode),
			Status: cus.SubmissionStatus(r.Status), PDFSHA256: deref(r.PDFSHA256), BlockReason: deref(r.BlockReason), SentBy: r.SentBy,
			SentAt: r.SentAt.UTC(), EnteredAt: r.EnteredAt.UTC()}
		if r.CapabilityVersion != nil {
			x.CapabilityVersion = *r.CapabilityVersion
		}
		for _, o := range r.Outcomes {
			x.Outcomes = append(x.Outcomes, cus.ResultOf{No: o.No, Outcome: cus.Outcome(o.Outcome), EvidenceRef: deref(o.EvidenceRef),
				EvidenceSHA256: deref(o.EvidenceSHA), Reason: deref(o.Reason), RecordedBy: o.RecordedBy, RecordedAt: o.RecordedAt.UTC(), EnteredAt: o.EnteredAt.UTC()})
		}
		s.Submissions = append(s.Submissions, x)
	}
	d, err := cus.RestoreDeclaration(s)
	return d, revision, err
}

func (s DeclarationStore) Get(ctx context.Context, tenant, id string) (*cus.Declaration, int64, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, 0, err
	}
	return scanDeclaration(tenant, q.QueryRow(ctx, selectDeclaration, tenant, id))
}

func (s DeclarationStore) Lock(ctx context.Context, tenant, id string) (*cus.Declaration, int64, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return nil, 0, err
	}
	return scanDeclaration(tenant, q.QueryRow(ctx, selectDeclaration+` FOR UPDATE OF d`, tenant, id))
}

func (s DeclarationStore) OfSubmission(ctx context.Context, tenant, submission string) (string, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return "", err
	}
	var id string
	err = q.QueryRow(ctx, `SELECT declaration_id FROM cargo_cus.filing_submission WHERE tenant_id=$1 AND submission_id=$2`, tenant, submission).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", app.ErrUnknownDeclaration
	}
	return id, err
}

func (s DeclarationStore) OfCase(ctx context.Context, tenant, caseID string) ([]string, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT declaration_id FROM cargo_cus.export_declaration WHERE tenant_id=$1 AND case_id=$2 ORDER BY declaration_id`, tenant, caseID)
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

func (s DeclarationStore) Insert(ctx context.Context, d *cus.Declaration) error {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return err
	}
	st := d.State()
	v := st.Versions[0]
	if _, err = q.Exec(ctx, `INSERT INTO cargo_cus.export_declaration (tenant_id,declaration_id,case_id,shipment_id,created_by,created_at,entered_at,revision,
        updated_at) VALUES ($1,$2,$3,$4,$5,$6,$7,1,$7)`, st.TenantID, st.DeclarationID, st.CaseID, st.ShipmentID, st.CreatedBy, st.CreatedAt,
		v.DraftEnteredAt); err != nil {
		return Classify(err)
	}
	return s.write(ctx, q, d)
}

// Save writes what the declaration changed at the revision after expected: the version it superseded first (one
// prepared version at a time), the draft, the versions added, the hand-overs, their statuses, their outcomes.
func (s DeclarationStore) Save(ctx context.Context, d *cus.Declaration, expected int64) (int64, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return 0, err
	}
	st := d.State()
	tag, err := q.Exec(ctx, `UPDATE cargo_cus.export_declaration SET revision=revision+1, updated_at=now() WHERE tenant_id=$1 AND declaration_id=$2 AND revision=$3`,
		st.TenantID, st.DeclarationID, expected)
	if err != nil {
		return 0, err
	}
	if tag.RowsAffected() != 1 {
		return 0, app.ErrRevision
	}
	return expected + 1, s.write(ctx, q, d)
}

func (s DeclarationStore) write(ctx context.Context, q bentopg.Executor, d *cus.Declaration) error {
	st := d.State()
	added, draft, superseded, subs, changed, outcomes := d.Changed()
	if superseded > 0 {
		if _, err := q.Exec(ctx, `UPDATE cargo_cus.declaration_version SET status='SUPERSEDED' WHERE tenant_id=$1 AND declaration_id=$2 AND version=$3`,
			st.TenantID, st.DeclarationID, superseded); err != nil {
			return err
		}
	}
	if draft != nil {
		content, err := json.Marshal(draft.Content)
		if err != nil {
			return err
		}
		if _, err = q.Exec(ctx, `UPDATE cargo_cus.declaration_version SET status=$4, content=$5, sha256=$6, reason=$7, drafted_by=$8, drafted_at=$9,
            draft_entered_at=$10, prepared_by=$11, prepared_at=$12, prepared_entered_at=$13 WHERE tenant_id=$1 AND declaration_id=$2 AND version=$3`,
			st.TenantID, st.DeclarationID, draft.No, string(draft.Status), content, null(draft.SHA256), null(draft.Reason), draft.DraftedBy, draft.DraftedAt,
			draft.DraftEnteredAt, null(draft.PreparedBy), nullTime(draft.PreparedAt), nullTime(draft.PreparedEnteredAt)); err != nil {
			return err
		}
	}
	for _, v := range added {
		content, err := json.Marshal(v.Content)
		if err != nil {
			return err
		}
		if _, err = q.Exec(ctx, `INSERT INTO cargo_cus.declaration_version (tenant_id,declaration_id,version,status,content,reason,drafted_by,drafted_at,
            draft_entered_at) VALUES ($1,$2,$3,'DRAFT',$4,$5,$6,$7,$8)`, st.TenantID, st.DeclarationID, v.No, content, null(v.Reason), v.DraftedBy, v.DraftedAt,
			v.DraftEnteredAt); err != nil {
			return Classify(err)
		}
		if v.Status != cus.VersionDraft { // a version added and prepared at once: never, but written as it is
			if _, err = q.Exec(ctx, `UPDATE cargo_cus.declaration_version SET status=$4, sha256=$5, prepared_by=$6, prepared_at=$7, prepared_entered_at=$8
                WHERE tenant_id=$1 AND declaration_id=$2 AND version=$3`, st.TenantID, st.DeclarationID, v.No, string(v.Status), v.SHA256, v.PreparedBy,
				v.PreparedAt, v.PreparedEnteredAt); err != nil {
				return err
			}
		}
	}
	for _, x := range subs {
		if _, err := q.Exec(ctx, `INSERT INTO cargo_cus.filing_submission (tenant_id,submission_id,declaration_id,version,broker_party_id,broker_customs_code,
            capability_version,status,pdf_sha256,block_reason,sent_by,sent_at,entered_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`, st.TenantID,
			x.SubmissionID, st.DeclarationID, x.Version, x.BrokerPartyID, null(x.BrokerCustomsCode), null(x.CapabilityVersion), string(x.Status),
			null(x.PDFSHA256), null(x.BlockReason), x.SentBy, x.SentAt, x.EnteredAt); err != nil {
			return Classify(err)
		}
	}
	for _, x := range changed {
		if _, err := q.Exec(ctx, `UPDATE cargo_cus.filing_submission SET status=$3 WHERE tenant_id=$1 AND submission_id=$2`, st.TenantID, x.SubmissionID,
			string(x.Status)); err != nil {
			return err
		}
	}
	for _, x := range st.Submissions {
		for _, o := range outcomes[x.SubmissionID] {
			if _, err := q.Exec(ctx, `INSERT INTO cargo_cus.submission_outcome (tenant_id,submission_id,outcome_no,outcome,evidence_reference,evidence_sha256,
                reason,recorded_by,recorded_at,entered_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, st.TenantID, x.SubmissionID, o.No, string(o.Outcome),
				null(o.EvidenceRef), null(o.EvidenceSHA256), null(o.Reason), o.RecordedBy, o.RecordedAt, o.EnteredAt); err != nil {
				return err
			}
		}
	}
	return nil
}
