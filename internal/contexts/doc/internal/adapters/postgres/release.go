package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	bentorepo "go.idp.xyz/idp-bento-go/repository"
	app "go.idp.xyz/idp-cargo/internal/contexts/doc/internal/application"
	doc "go.idp.xyz/idp-cargo/internal/contexts/doc/internal/domain"
)

// ReleaseStore loads and writes cargo release cases (V2.154, doc/000007).
type ReleaseStore struct{ DB *bentopg.DB }

var _ app.ReleaseStore = ReleaseStore{}

type releaseQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func (s ReleaseStore) read(ctx context.Context, q releaseQuerier, tenant doc.TenantID, id, lock string) (*doc.ReleaseCase, int64, error) {
	st := doc.ReleaseCaseState{TenantID: tenant, CaseID: id}
	var document, kind string
	var reason, closedBy *string
	var closedAt *time.Time
	var revision int64
	err := q.QueryRow(ctx, `SELECT document_id,kind,shipment_id,legal_entity_id,release_type,original_count,status,close_reason,closed_by,closed_at,opened_by,
        opened_at,entered_at,revision FROM cargo_doc.release_case WHERE tenant_id=$1 AND case_id=$2`+lock, string(tenant), id).Scan(&document, &kind,
		&st.ShipmentID, &st.LegalEntityID, &st.ReleaseType, &st.OriginalCount, &st.Status, &reason, &closedBy, &closedAt, &st.OpenedBy, &st.OpenedAt,
		&st.EnteredAt, &revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, 0, fmt.Errorf("%w: release case %s", bentorepo.ErrNotFound, id)
	}
	if err != nil {
		return nil, 0, err
	}
	st.DocumentID, st.Kind, st.CloseReason, st.ClosedBy = doc.DocumentID(document), doc.Kind(kind), deref(reason), deref(closedBy)
	st.OpenedAt, st.EnteredAt = st.OpenedAt.UTC(), st.EnteredAt.UTC()
	if closedAt != nil {
		st.ClosedAt = closedAt.UTC()
	}
	each := func(sql string, scan func(pgx.Rows) error) error {
		rows, err := q.Query(ctx, sql, string(tenant), id)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			if err := scan(rows); err != nil {
				return err
			}
		}
		return rows.Err()
	}
	type conditionRow struct {
		Condition string `json:"condition"`
		Result    string `json:"result"`
		Basis     string `json:"basis"`
	}
	if err = each(`SELECT k.check_no, k.document_version, k.checked_by, k.checked_at, k.entered_at,
        (SELECT json_agg(json_build_object('condition', c.condition, 'result', c.result, 'basis', c.basis) ORDER BY array_position(
          ARRAY['CUSTOMS','DOCUMENT_CONTROL','CREDIT','SCREENING'], c.condition)) FROM cargo_doc.release_check_condition c
          WHERE c.tenant_id = k.tenant_id AND c.case_id = k.case_id AND c.check_no = k.check_no)
        FROM cargo_doc.release_check k WHERE k.tenant_id=$1 AND k.case_id=$2 ORDER BY k.check_no`, func(rows pgx.Rows) error {
		var c doc.ReleaseCheck
		var conditions []byte
		if err := rows.Scan(&c.No, &c.Version, &c.By, &c.At, &c.EnteredAt, &conditions); err != nil {
			return err
		}
		var cs []conditionRow
		if err := json.Unmarshal(conditions, &cs); err != nil {
			return err
		}
		for _, x := range cs {
			c.Conditions = append(c.Conditions, doc.ConditionCheck{Condition: x.Condition, Result: x.Result, Basis: x.Basis})
		}
		c.At, c.EnteredAt = c.At.UTC(), c.EnteredAt.UTC()
		st.Checks = append(st.Checks, c)
		return nil
	}); err != nil {
		return nil, 0, err
	}
	if err = each(`SELECT override_no, reason, overridden_by, overridden_at, entered_at FROM cargo_doc.release_credit_override
        WHERE tenant_id=$1 AND case_id=$2 ORDER BY override_no`, func(rows pgx.Rows) error {
		var o doc.ReleaseCreditOverride
		if err := rows.Scan(&o.No, &o.Reason, &o.By, &o.At, &o.EnteredAt); err != nil {
			return err
		}
		o.At, o.EnteredAt = o.At.UTC(), o.EnteredAt.UTC()
		st.Overrides = append(st.Overrides, o)
		return nil
	}); err != nil {
		return nil, 0, err
	}
	if err = each(`SELECT a.authorization_no, a.check_no, a.agent_party_id, a.release_to, a.valid_until, a.authorized_by, a.authorized_at, a.entered_at,
          r.reason, r.late, r.revoked_by, r.revoked_at, r.entered_at
        FROM cargo_doc.release_authorization a LEFT JOIN cargo_doc.release_revocation r ON r.tenant_id = a.tenant_id AND r.case_id = a.case_id
          AND r.authorization_no = a.authorization_no
        WHERE a.tenant_id=$1 AND a.case_id=$2 ORDER BY a.authorization_no`, func(rows pgx.Rows) error {
		var a doc.ReleaseAuthorization
		var until, revokedAt, revokeEntered *time.Time
		var reason, revokedBy *string
		var late *bool
		if err := rows.Scan(&a.No, &a.CheckNo, &a.AgentPartyID, &a.ReleaseTo, &until, &a.By, &a.At, &a.EnteredAt, &reason, &late, &revokedBy, &revokedAt,
			&revokeEntered); err != nil {
			return err
		}
		a.At, a.EnteredAt = a.At.UTC(), a.EnteredAt.UTC()
		if until != nil {
			a.ValidUntil = until.UTC()
		}
		if reason != nil {
			a.Revocation = &doc.ReleaseRevocation{Reason: *reason, Late: late != nil && *late, By: deref(revokedBy), At: revokedAt.UTC(), EnteredAt: revokeEntered.UTC()}
		}
		st.Authorizations = append(st.Authorizations, a)
		return nil
	}); err != nil {
		return nil, 0, err
	}
	type outcomeRow struct {
		No        int       `json:"outcome_no"`
		Outcome   string    `json:"outcome"`
		Reference *string   `json:"reference"`
		By        string    `json:"recorded_by"`
		At        time.Time `json:"recorded_at"`
		EnteredAt time.Time `json:"entered_at"`
	}
	if err = each(`SELECT s.sending_no, s.kind, s.authorization_no, s.recipient_party_id, s.channel, s.template, s.pdf_sha256, s.status, s.prepared_by,
          s.prepared_at, s.entered_at,
          coalesce((SELECT json_agg(json_build_object('outcome_no', o.outcome_no, 'outcome', o.outcome, 'reference', o.reference, 'recorded_by', o.recorded_by,
            'recorded_at', o.recorded_at, 'entered_at', o.entered_at) ORDER BY o.outcome_no) FROM cargo_doc.release_sending_outcome o
            WHERE o.tenant_id = s.tenant_id AND o.case_id = s.case_id AND o.sending_no = s.sending_no), '[]'::json)
        FROM cargo_doc.release_sending s WHERE s.tenant_id=$1 AND s.case_id=$2 ORDER BY s.sending_no`, func(rows pgx.Rows) error {
		var x doc.ReleaseSending
		var outcomes []byte
		if err := rows.Scan(&x.No, &x.Kind, &x.AuthorizationNo, &x.RecipientPartyID, &x.Channel, &x.Template, &x.PDFSHA256, &x.Status, &x.By, &x.At,
			&x.EnteredAt, &outcomes); err != nil {
			return err
		}
		var os []outcomeRow
		if err := json.Unmarshal(outcomes, &os); err != nil {
			return err
		}
		for _, o := range os {
			x.Outcomes = append(x.Outcomes, doc.SendingOutcome{No: o.No, Outcome: o.Outcome, Reference: deref(o.Reference), By: o.By, At: o.At.UTC(),
				EnteredAt: o.EnteredAt.UTC()})
		}
		x.At, x.EnteredAt = x.At.UTC(), x.EnteredAt.UTC()
		st.Sendings = append(st.Sendings, x)
		return nil
	}); err != nil {
		return nil, 0, err
	}
	if err = each(`SELECT report_no, kind, authorization_no, original_serial, delivered_to, reported_at, evidence_reference, evidence_sha256, recorded_by,
          recorded_at, entered_at FROM cargo_doc.release_report WHERE tenant_id=$1 AND case_id=$2 ORDER BY report_no`, func(rows pgx.Rows) error {
		var p doc.AgentReport
		var authorization, serial *int
		var to *string
		if err := rows.Scan(&p.No, &p.Kind, &authorization, &serial, &to, &p.ReportedAt, &p.EvidenceRef, &p.EvidenceSHA256, &p.By, &p.At, &p.EnteredAt); err != nil {
			return err
		}
		if authorization != nil {
			p.AuthorizationNo = *authorization
		}
		if serial != nil {
			p.OriginalSerial = *serial
		}
		p.DeliveredTo, p.ReportedAt, p.At, p.EnteredAt = deref(to), p.ReportedAt.UTC(), p.At.UTC(), p.EnteredAt.UTC()
		st.Reports = append(st.Reports, p)
		return nil
	}); err != nil {
		return nil, 0, err
	}
	r, err := doc.RestoreReleaseCase(st)
	return r, revision, err
}

func (s ReleaseStore) Load(ctx context.Context, tenant doc.TenantID, id string) (*doc.ReleaseCase, int64, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return nil, 0, err
	}
	return s.read(ctx, q, tenant, id, ` FOR UPDATE`)
}

func (s ReleaseStore) Read(ctx context.Context, tenant doc.TenantID, id string) (*doc.ReleaseCase, int64, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, 0, err
	}
	return s.read(ctx, q, tenant, id, "")
}

func (s ReleaseStore) ids(ctx context.Context, sql string, args ...any) ([]string, error) {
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

func (s ReleaseStore) OfDocument(ctx context.Context, tenant doc.TenantID, document string) ([]string, error) {
	return s.ids(ctx, `SELECT case_id FROM cargo_doc.release_case WHERE tenant_id=$1 AND document_id=$2 ORDER BY opened_at, case_id`, string(tenant), document)
}

func (s ReleaseStore) OfShipments(ctx context.Context, tenant doc.TenantID, shipments []string) ([]string, error) {
	return s.ids(ctx, `SELECT case_id FROM cargo_doc.release_case WHERE tenant_id=$1 AND shipment_id = ANY($2) ORDER BY opened_at, case_id`, string(tenant),
		shipments)
}

func (s ReleaseStore) Authorized(ctx context.Context, tenant doc.TenantID, limit int) ([]string, error) {
	// a live authorization: in force now and not used by the agent; the latest updated first (the review of V2.154, M2)
	return s.ids(ctx, `SELECT c.case_id FROM cargo_doc.release_case c WHERE c.tenant_id=$1 AND c.status='OPEN'
        AND EXISTS (SELECT 1 FROM cargo_doc.release_authorization a WHERE a.tenant_id = c.tenant_id AND a.case_id = c.case_id
          AND cargo_doc.release_live(a.tenant_id, a.case_id, a.authorization_no, statement_timestamp()))
        ORDER BY c.updated_at DESC, c.case_id LIMIT $2`, string(tenant), limit)
}

// Insert writes a new case at revision 1 with what it holds; another open case of the document is ErrReleaseCaseExists.
func (s ReleaseStore) Insert(ctx context.Context, r *doc.ReleaseCase) (int64, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return 0, err
	}
	st := r.State()
	_, err = q.Exec(ctx, `INSERT INTO cargo_doc.release_case (tenant_id,case_id,document_id,kind,shipment_id,legal_entity_id,release_type,original_count,status,
        opened_by,opened_at,entered_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, string(st.TenantID), st.CaseID, string(st.DocumentID), string(st.Kind),
		st.ShipmentID, st.LegalEntityID, st.ReleaseType, st.OriginalCount, st.Status, st.OpenedBy, st.OpenedAt, st.EnteredAt)
	if err = releaseError(err, st.CaseID); err != nil {
		return 0, err
	}
	if err = s.write(ctx, q, r); err != nil {
		return 0, err
	}
	return 1, nil
}

// Save writes what the case changed and moves it to the revision after expected.
func (s ReleaseStore) Save(ctx context.Context, r *doc.ReleaseCase, expected int64) (int64, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return 0, err
	}
	if err = s.write(ctx, q, r); err != nil {
		return 0, err
	}
	st := r.State()
	var revision int64
	err = q.QueryRow(ctx, `UPDATE cargo_doc.release_case SET status=$3, close_reason=$4, closed_by=$5, closed_at=$6, revision=revision+1, updated_at=now()
        WHERE tenant_id=$1 AND case_id=$2 AND revision=$7 RETURNING revision`, string(st.TenantID), st.CaseID, st.Status, orNull(st.CloseReason),
		orNull(st.ClosedBy), orNull(st.ClosedAt), expected).Scan(&revision)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, fmt.Errorf("%w: release case %s", bentorepo.ErrConflict, st.CaseID)
	}
	return revision, releaseError(err, st.CaseID)
}

// write writes the records added (checks with their conditions, overrides, the reports before the revocations that
// count them, authorizations, revocations, sendings), then the outcomes and the sendings' statuses.
func (s ReleaseStore) write(ctx context.Context, q bentopg.Executor, r *doc.ReleaseCase) error {
	st, ch := r.State(), r.Changed()
	t, id := string(st.TenantID), st.CaseID
	exec := func(sql string, args ...any) error {
		_, err := q.Exec(ctx, sql, args...)
		return releaseError(err, id)
	}
	for _, c := range ch.Checks {
		if err := exec(`INSERT INTO cargo_doc.release_check (tenant_id,case_id,check_no,document_version,checked_by,checked_at,entered_at)
            VALUES ($1,$2,$3,$4,$5,$6,$7)`, t, id, c.No, c.Version, c.By, c.At, c.EnteredAt); err != nil {
			return err
		}
		for _, x := range c.Conditions {
			if err := exec(`INSERT INTO cargo_doc.release_check_condition (tenant_id,case_id,check_no,condition,result,basis) VALUES ($1,$2,$3,$4,$5,$6)`,
				t, id, c.No, x.Condition, x.Result, x.Basis); err != nil {
				return err
			}
		}
	}
	for _, o := range ch.Overrides {
		if err := exec(`INSERT INTO cargo_doc.release_credit_override (tenant_id,case_id,override_no,reason,overridden_by,overridden_at,entered_at)
            VALUES ($1,$2,$3,$4,$5,$6,$7)`, t, id, o.No, o.Reason, o.By, o.At, o.EnteredAt); err != nil {
			return err
		}
	}
	for _, p := range ch.Reports {
		var authorization, serial any
		if p.AuthorizationNo > 0 {
			authorization = p.AuthorizationNo
		}
		if p.OriginalSerial > 0 {
			serial = p.OriginalSerial
		}
		if err := exec(`INSERT INTO cargo_doc.release_report (tenant_id,case_id,report_no,kind,authorization_no,original_serial,delivered_to,reported_at,
            evidence_reference,evidence_sha256,recorded_by,recorded_at,entered_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`, t, id, p.No, p.Kind,
			authorization, serial, orNull(p.DeliveredTo), p.ReportedAt, p.EvidenceRef, p.EvidenceSHA256, p.By, p.At, p.EnteredAt); err != nil {
			return err
		}
	}
	revoke := func(a doc.ReleaseAuthorization) error {
		v := a.Revocation
		return exec(`INSERT INTO cargo_doc.release_revocation (tenant_id,case_id,authorization_no,reason,late,revoked_by,revoked_at,entered_at)
            VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, t, id, a.No, v.Reason, v.Late, v.By, v.At, v.EnteredAt)
	}
	for _, a := range ch.Revoked {
		if err := revoke(a); err != nil {
			return err
		}
	}
	for _, a := range ch.Authorizations {
		var until any
		if !a.ValidUntil.IsZero() {
			until = a.ValidUntil
		}
		if err := exec(`INSERT INTO cargo_doc.release_authorization (tenant_id,case_id,authorization_no,check_no,agent_party_id,release_to,valid_until,
            authorized_by,authorized_at,entered_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, t, id, a.No, a.CheckNo, a.AgentPartyID, a.ReleaseTo, until,
			a.By, a.At, a.EnteredAt); err != nil {
			return err
		}
		if a.Revocation != nil {
			if err := revoke(a); err != nil {
				return err
			}
		}
	}
	for _, x := range ch.Sendings {
		if err := exec(`INSERT INTO cargo_doc.release_sending (tenant_id,case_id,sending_no,kind,authorization_no,recipient_party_id,channel,template,pdf_sha256,
            status,prepared_by,prepared_at,entered_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'PREPARED',$10,$11,$12)`, t, id, x.No, x.Kind, x.AuthorizationNo,
			x.RecipientPartyID, x.Channel, x.Template, x.PDFSHA256, x.By, x.At, x.EnteredAt); err != nil {
			return err
		}
	}
	for no, os := range ch.Outcomes {
		for _, o := range os {
			if err := exec(`INSERT INTO cargo_doc.release_sending_outcome (tenant_id,case_id,sending_no,outcome_no,outcome,reference,recorded_by,recorded_at,
                entered_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`, t, id, no, o.No, o.Outcome, orNull(o.Reference), o.By, o.At, o.EnteredAt); err != nil {
				return err
			}
		}
	}
	for _, x := range append(ch.SendingStatus, ch.Sendings...) {
		if x.Status == doc.DispatchPrepared {
			continue
		}
		if err := exec(`UPDATE cargo_doc.release_sending SET status=$4 WHERE tenant_id=$1 AND case_id=$2 AND sending_no=$3`, t, id, x.No, x.Status); err != nil {
			return err
		}
	}
	return nil
}

// releaseError puts the database's refusals of a release case into DOC's words: another open case of the document, a
// case or a record written meanwhile.
func releaseError(err error, id string) error {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return err
	}
	switch {
	case pgErr.Code == "23505" && pgErr.ConstraintName == "release_case_one_open":
		return fmt.Errorf("%w: %w", app.ErrReleaseCaseExists, err)
	case pgErr.Code == "23505" && pgErr.ConstraintName == "release_case_pkey":
		return fmt.Errorf("%w: release case %s", bentorepo.ErrAlreadyExists, id)
	case pgErr.Code == "23505", pgErr.Code == "23514" && (pgErr.ConstraintName == "release_authorization_in_force" || pgErr.ConstraintName == "release_case_open"):
		return fmt.Errorf("%w: release case %s written meanwhile: %w", bentorepo.ErrConflict, id, err)
	}
	return err
}
