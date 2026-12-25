package postgres

import (
	"context"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	app "go.idp.xyz/idp-cargo/internal/contexts/cus/internal/application"
)

// Lists names the customs cases and the house manifests of the lists for people (V2.192), the latest first.
type Lists struct{ DB *bentopg.DB }

var _ app.ListStore = Lists{}

// Cases names the cases a filter asks for: exactly those of its stored columns; for a status and a view, every case that
// may have it (Queries.CaseSummaries asks the domain). A case is RELEASED or CLEARED exactly while its shipment's last
// release evidence is a release of it (domain.Clearance.follow); it is CLEARED on a clearance that counts, and RELEASED
// beside one only with a filing more; a filing is held on a hold or an inspection that counts.
func (s Lists) Cases(ctx context.Context, tenant string, f app.CaseFilter, after string, limit int) ([]string, error) {
	return ManifestStore{DB: s.DB}.ids(ctx, `SELECT c.case_id FROM cargo_cus.customs_case c
      CROSS JOIN LATERAL (SELECT coalesce((SELECT e.status='RELEASED' AND e.case_id=c.case_id FROM cargo_cus.release_evidence e
          WHERE e.tenant_id=c.tenant_id AND e.shipment_id=c.shipment_id ORDER BY e.version DESC LIMIT 1), false) AS released) r
      WHERE c.tenant_id=$1 AND ($2='' OR c.filer=$2) AND ($3='' OR c.broker_party_id=$3) AND ($4='' OR c.legal_entity_id=$4)
        AND ($5::text[] IS NULL OR c.shipment_id = ANY($5))
        AND CASE $6 WHEN '' THEN true WHEN 'CANCELLED' THEN c.status='CANCELLED'
              WHEN 'CLEARED' THEN r.released AND `+countedReceipt(`'CLEARED'`)+`
              WHEN 'RELEASED' THEN r.released AND (NOT `+countedReceipt(`'CLEARED'`)+`
                OR (SELECT count(DISTINCT coalesce(x.submission_id, x.declaration_no)) FROM cargo_cus.customs_receipt x
                    WHERE x.tenant_id=c.tenant_id AND x.case_id=c.case_id) > 1)
              ELSE c.status=$6 AND NOT r.released END
        AND (NOT $7 OR c.status<>'CANCELLED' AND NOT r.released AND `+countedReceipt(`'INSPECTION','HELD'`)+`)
        AND (NOT $8 OR EXISTS (SELECT 1 FROM cargo_cus.customs_receipt x WHERE x.tenant_id=c.tenant_id AND x.case_id=c.case_id AND x.source<>'CUSTOMER'
              AND NOT EXISTS (SELECT 1 FROM cargo_cus.receipt_check k WHERE k.tenant_id=x.tenant_id AND k.receipt_id=x.receipt_id)))
        AND (NOT $9 OR c.status<>'CANCELLED' AND NOT r.released)
        AND ($10='' OR (c.opened_at, c.case_id) < (SELECT a.opened_at, a.case_id FROM cargo_cus.customs_case a WHERE a.tenant_id=$1 AND a.case_id=$10))
      ORDER BY c.opened_at DESC, c.case_id DESC LIMIT $11`,
		tenant, f.Filer, f.Broker, f.LegalEntity, f.Shipments, f.Status, f.Held, f.AwaitingCheck, f.NotReleased, after, limit)
}

// countedReceipt tells whether case c has a receipt of the kinds whose last check verified it.
func countedReceipt(kinds string) string {
	return `EXISTS (SELECT 1 FROM cargo_cus.customs_receipt x WHERE x.tenant_id=c.tenant_id AND x.case_id=c.case_id AND x.kind IN (` + kinds + `)
                AND (SELECT k.outcome FROM cargo_cus.receipt_check k WHERE k.tenant_id=x.tenant_id AND k.receipt_id=x.receipt_id
                     ORDER BY k.check_no DESC LIMIT 1)='VERIFIED')`
}

// Manifests names the house manifests a filter asks for, as Cases does. A filing status is the domain's
// (domain.Manifest.FilingStatus): of the latest hand-over neither blocked nor failed, filed once a receipt of it that
// counts accepted it or its change; of an L0 manifest, filed once an acceptance counts.
func (s Lists) Manifests(ctx context.Context, tenant string, f app.ManifestFilter, after string, limit int) ([]string, error) {
	return ManifestStore{DB: s.DB}.ids(ctx, `SELECT m.manifest_id FROM cargo_cus.house_manifest m
      LEFT JOIN LATERAL (SELECT x.submission_id, x.status FROM cargo_cus.manifest_submission x WHERE x.tenant_id=m.tenant_id AND x.manifest_id=m.manifest_id
          AND x.status NOT IN ('BLOCKED','FAILED') ORDER BY x.sent_at DESC, x.entered_at DESC, x.submission_id DESC LIMIT 1) h ON true
      CROSS JOIN LATERAL (SELECT m.status='ENDED' AND m.end_reason LIKE 'deleted by customs%' AS deleted,
          EXISTS (SELECT 1 FROM cargo_cus.manifest_receipt x WHERE x.tenant_id=m.tenant_id AND x.manifest_id=m.manifest_id
            AND (x.kind='ACCEPTED' AND m.level='L0' OR x.kind IN ('ACCEPTED','CHANGE_APPROVED') AND x.submission_id=h.submission_id)
            AND (SELECT k.outcome FROM cargo_cus.manifest_receipt_check k WHERE k.tenant_id=x.tenant_id AND k.receipt_id=x.receipt_id
                 ORDER BY k.check_no DESC LIMIT 1)='VERIFIED') AS accepted) r
      WHERE m.tenant_id=$1 AND ($2='' OR m.master_number=$2) AND ($3='' OR m.legal_entity_id=$3) AND ($4::text[] IS NULL OR m.shipment_id = ANY($4))
        AND CASE $5 WHEN '' THEN true WHEN 'DELETED' THEN r.deleted
              WHEN 'FILED' THEN NOT r.deleted AND r.accepted
              WHEN 'RETURNED' THEN NOT r.deleted AND h.status='RETURNED'
              WHEN 'SUBMITTED' THEN NOT r.deleted AND h.status<>'RETURNED' AND NOT r.accepted
              ELSE NOT r.deleted AND NOT r.accepted AND (h.submission_id IS NULL OR m.level='L0') END
        AND (NOT $6 OR m.status='OPEN' AND m.level='L1' AND EXISTS (SELECT 1 FROM cargo_cus.manifest_version v
              WHERE v.tenant_id=m.tenant_id AND v.manifest_id=m.manifest_id AND v.status='DRAFT'))
        AND (NOT $7 OR m.status='OPEN' AND EXISTS (SELECT 1 FROM cargo_cus.manifest_receipt x WHERE x.tenant_id=m.tenant_id AND x.manifest_id=m.manifest_id
              AND NOT EXISTS (SELECT 1 FROM cargo_cus.manifest_receipt_check k WHERE k.tenant_id=x.tenant_id AND k.receipt_id=x.receipt_id)))
        AND ($8='' OR (m.created_at, m.manifest_id) < (SELECT a.created_at, a.manifest_id FROM cargo_cus.house_manifest a WHERE a.tenant_id=$1 AND a.manifest_id=$8))
      ORDER BY m.created_at DESC, m.manifest_id DESC LIMIT $9`,
		tenant, f.MasterNumber, f.LegalEntity, f.Shipments, f.FilingStatus, f.NeedsUpdate, f.AwaitingCheck, after, limit)
}
