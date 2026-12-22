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

// ClearanceStore reads and writes cargo_cus.customs_receipt with its checks, and cargo_cus.release_evidence (V2.150).
type ClearanceStore struct{ DB *bentopg.DB }

var _ app.ClearanceStore = ClearanceStore{}

type checkRow struct {
	No        int       `json:"check_no"`
	Outcome   string    `json:"outcome"`
	Reason    *string   `json:"reason"`
	By        string    `json:"checked_by"`
	At        time.Time `json:"checked_at"`
	EnteredAt time.Time `json:"entered_at"`
}

func (s ClearanceStore) Receipts(ctx context.Context, tenant, caseID string) ([]cus.CustomsReceipt, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT r.receipt_id, r.case_id, r.declaration_id, r.submission_id, r.kind, r.source, r.message_id, r.customs_at,
            r.unified_no, r.declaration_no, r.bill_no, r.evidence_reference, r.evidence_sha256, r.reason, r.recorded_by, r.received_at, r.entered_at,
            coalesce((SELECT json_agg(json_build_object('check_no', k.check_no, 'outcome', k.outcome, 'reason', k.reason, 'checked_by', k.checked_by,
              'checked_at', k.checked_at, 'entered_at', k.entered_at) ORDER BY k.check_no) FROM cargo_cus.receipt_check k
              WHERE k.tenant_id = r.tenant_id AND k.receipt_id = r.receipt_id), '[]'::json)
        FROM cargo_cus.customs_receipt r WHERE r.tenant_id=$1 AND r.case_id=$2 ORDER BY r.entered_at, r.receipt_id`, tenant, caseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []cus.CustomsReceipt
	for rows.Next() {
		var r cus.CustomsReceipt
		var decl, sub, unified, declNo, bill, evidence, sum, reason *string
		var kind, source string
		var checks []byte
		if err := rows.Scan(&r.ReceiptID, &r.CaseID, &decl, &sub, &kind, &source, &r.MessageID, &r.CustomsAt, &unified, &declNo, &bill, &evidence, &sum,
			&reason, &r.RecordedBy, &r.ReceivedAt, &r.EnteredAt, &checks); err != nil {
			return nil, err
		}
		r.Kind, r.Source = cus.ReceiptKind(kind), cus.ReceiptSource(source)
		r.DeclarationID, r.SubmissionID, r.UnifiedNo, r.DeclarationNo, r.BillNo = deref(decl), deref(sub), deref(unified), deref(declNo), deref(bill)
		r.EvidenceRef, r.EvidenceSHA256, r.Reason = deref(evidence), deref(sum), deref(reason)
		r.CustomsAt, r.ReceivedAt, r.EnteredAt = r.CustomsAt.UTC(), r.ReceivedAt.UTC(), r.EnteredAt.UTC()
		var cs []checkRow
		if err := json.Unmarshal(checks, &cs); err != nil {
			return nil, err
		}
		for _, c := range cs {
			r.Checks = append(r.Checks, cus.ReceiptCheck{No: c.No, Outcome: cus.CheckOutcome(c.Outcome), Reason: deref(c.Reason), By: c.By, At: c.At.UTC(),
				EnteredAt: c.EnteredAt.UTC()})
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s ClearanceStore) Of(ctx context.Context, tenant, receiptID string) (string, string, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return "", "", err
	}
	var caseID string
	var sub *string
	err = q.QueryRow(ctx, `SELECT case_id, submission_id FROM cargo_cus.customs_receipt WHERE tenant_id=$1 AND receipt_id=$2`, tenant, receiptID).Scan(&caseID, &sub)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", fmt.Errorf("%w: %s", app.ErrUnknownReceipt, receiptID)
	}
	return caseID, deref(sub), err
}

func (s ClearanceStore) Releases(ctx context.Context, tenant, shipmentID string) ([]cus.ReleaseEvidence, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT version, case_id, status, level, receipt_ids, submission_id, declaration_numbers, reason, issued_by, issued_at, entered_at
        FROM cargo_cus.release_evidence WHERE tenant_id=$1 AND shipment_id=$2 ORDER BY version`, tenant, shipmentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []cus.ReleaseEvidence
	for rows.Next() {
		var v cus.ReleaseEvidence
		var status, level string
		var reason, sub *string
		if err := rows.Scan(&v.Version, &v.CaseID, &status, &level, &v.ReceiptIDs, &sub, &v.DeclarationNumbers, &reason, &v.IssuedBy, &v.IssuedAt,
			&v.EnteredAt); err != nil {
			return nil, err
		}
		v.Status, v.Level, v.Reason, v.IssuedAt, v.EnteredAt = cus.ReleaseStatus(status), cus.Level(level), deref(reason), v.IssuedAt.UTC(), v.EnteredAt.UTC()
		v.SubmissionID = deref(sub)
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s ClearanceStore) SaveReceipts(ctx context.Context, tenant string, receipts []cus.CustomsReceipt, checks map[string][]cus.ReceiptCheck) error {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return err
	}
	insertChecks := func(id string, cs []cus.ReceiptCheck) error {
		for _, c := range cs {
			if _, err := q.Exec(ctx, `INSERT INTO cargo_cus.receipt_check (tenant_id,receipt_id,check_no,outcome,reason,checked_by,checked_at,entered_at)
                VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, tenant, id, c.No, string(c.Outcome), null(c.Reason), c.By, c.At, c.EnteredAt); err != nil {
				return Classify(err)
			}
		}
		return nil
	}
	for _, r := range receipts {
		if _, err := q.Exec(ctx, `INSERT INTO cargo_cus.customs_receipt (tenant_id,receipt_id,case_id,declaration_id,submission_id,kind,source,message_id,
              customs_at,unified_no,declaration_no,bill_no,evidence_reference,evidence_sha256,reason,recorded_by,received_at,entered_at)
            VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)`, tenant, r.ReceiptID, r.CaseID, null(r.DeclarationID),
			null(r.SubmissionID), string(r.Kind), string(r.Source), r.MessageID, r.CustomsAt, null(r.UnifiedNo), null(r.DeclarationNo), null(r.BillNo),
			null(r.EvidenceRef), null(r.EvidenceSHA256), null(r.Reason), r.RecordedBy, r.ReceivedAt, r.EnteredAt); err != nil {
			return Classify(err)
		}
		if err := insertChecks(r.ReceiptID, r.Checks); err != nil {
			return err
		}
	}
	for id, cs := range checks {
		if err := insertChecks(id, cs); err != nil {
			return err
		}
	}
	return nil
}

func (s ClearanceStore) SaveReleases(ctx context.Context, tenant, shipmentID string, releases []cus.ReleaseEvidence) error {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return err
	}
	for _, v := range releases {
		numbers, ids := v.DeclarationNumbers, v.ReceiptIDs
		if numbers == nil {
			numbers = []string{}
		}
		if ids == nil {
			ids = []string{}
		}
		if _, err := q.Exec(ctx, `INSERT INTO cargo_cus.release_evidence (tenant_id,shipment_id,version,case_id,status,level,receipt_ids,submission_id,
              declaration_numbers,reason,issued_by,issued_at,entered_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`, tenant, shipmentID,
			v.Version, v.CaseID, string(v.Status), string(v.Level), ids, null(v.SubmissionID), numbers, null(v.Reason), v.IssuedBy, v.IssuedAt, v.EnteredAt); err != nil {
			return Classify(err)
		}
	}
	return nil
}
