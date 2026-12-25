package postgres

import (
	"context"
	"strings"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
)

// Listing reads pages of a tenant's documents and issuance authorities for people (V2.186).
type Listing struct{ DB *bentopg.DB }

// DocumentFilter narrows a document list; an empty field does not narrow it.
type DocumentFilter struct {
	Kind, State, Consolidation, Shipment, LegalEntity, NumberPrefix string
}

// DocumentRowRecord is one document's row.
type DocumentRowRecord struct {
	DocumentID, Kind, State, Number, MovementID, ConsolidationID, ShipmentID, LegalEntityID string
	CurrentVersion, LatestVersion                                                           int
	LatestStatus                                                                            string
	Revision                                                                                int64
	CreatedAt, UpdatedAt                                                                    time.Time
}

func likePrefix(p string) string {
	if p = strings.TrimSpace(p); p == "" {
		return ""
	}
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(p) + "%"
}

// Documents answers at most limit documents, the newest first (created_at, then document_id, both descending), after the
// document after when given, narrowed by f. The latest version's status is DOC's own (Document.Status; V2.186's review,
// L2): an issued latest version is ISSUED, or CANCELLED with the document; an unissued one discarded, or left by a
// cancellation, is DISCARDED; else APPROVED or DRAFT as the document's state and the version's approval say.
func (s Listing) Documents(ctx context.Context, tenant string, f DocumentFilter, after string, limit int) ([]DocumentRowRecord, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT d.document_id,d.kind,d.state,d.number,d.movement_id,d.consolidation_id,coalesce(d.shipment_id,''),d.legal_entity_id,
          CASE WHEN d.state='CANCELLED' THEN 0 ELSE coalesce((SELECT max(i.version_no) FROM cargo_doc.document_version_issue i
            WHERE i.tenant_id=d.tenant_id AND i.document_id=d.document_id),0) END,
          v.latest,
          CASE WHEN EXISTS (SELECT 1 FROM cargo_doc.document_version_issue x WHERE x.tenant_id=d.tenant_id AND x.document_id=d.document_id AND x.version_no=v.latest)
                 THEN CASE WHEN d.state='CANCELLED' THEN 'CANCELLED' ELSE 'ISSUED' END
               WHEN EXISTS (SELECT 1 FROM cargo_doc.document_version_discard x WHERE x.tenant_id=d.tenant_id AND x.document_id=d.document_id AND x.version_no=v.latest)
                 OR d.state NOT IN ('DRAFT','APPROVED','AMENDING') THEN 'DISCARDED'
               WHEN d.state='APPROVED' OR (d.state='AMENDING' AND EXISTS (SELECT 1 FROM cargo_doc.document_version_approval x
                 WHERE x.tenant_id=d.tenant_id AND x.document_id=d.document_id AND x.version_no=v.latest)) THEN 'APPROVED'
               ELSE 'DRAFT' END,
          d.revision,d.created_at,d.updated_at
      FROM cargo_doc.transport_document d
      CROSS JOIN LATERAL (SELECT coalesce(max(dv.version_no),0) AS latest FROM cargo_doc.document_version dv
                          WHERE dv.tenant_id=d.tenant_id AND dv.document_id=d.document_id) v
      WHERE d.tenant_id=$1 AND ($2='' OR d.kind=$2) AND ($3='' OR d.state=$3) AND ($4='' OR d.consolidation_id=$4)
        AND ($5='' OR d.shipment_id=$5) AND ($6='' OR d.legal_entity_id=$6) AND ($7='' OR d.number LIKE $7)
        AND ($8='' OR (d.created_at, d.document_id) < (SELECT a.created_at, a.document_id FROM cargo_doc.transport_document a
                                                       WHERE a.tenant_id=$1 AND a.document_id=$8))
      ORDER BY d.created_at DESC, d.document_id DESC LIMIT $9`,
		tenant, f.Kind, f.State, f.Consolidation, f.Shipment, f.LegalEntity, likePrefix(f.NumberPrefix), after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DocumentRowRecord
	for rows.Next() {
		var r DocumentRowRecord
		if err = rows.Scan(&r.DocumentID, &r.Kind, &r.State, &r.Number, &r.MovementID, &r.ConsolidationID, &r.ShipmentID, &r.LegalEntityID,
			&r.CurrentVersion, &r.LatestVersion, &r.LatestStatus, &r.Revision, &r.CreatedAt, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// AuthorityFilter narrows an authority list; an empty field does not narrow it, and a non-zero InForceAt keeps the
// authorities valid then and not withdrawn by then.
type AuthorityFilter struct {
	LegalEntity, Kind, IssuePlace string
	InForceAt                     time.Time
}

// AuthorityRowRecord is one authority's row.
type AuthorityRowRecord struct {
	AuthorityID, LegalEntityID, Kind, IssuePlace, AirlinePartyID, Qualification, EvidenceRef string
	ValidFrom                                                                                time.Time
	ValidUntil                                                                               *time.Time
	RecordedBy                                                                               string
	RecordedAt                                                                               time.Time
	WithdrawnBy, WithdrawReason                                                              string
	WithdrawnAt                                                                              *time.Time
	Revision                                                                                 int64
}

// Authorities answers at most limit authorities, the latest recorded first (recorded_at, then authority_id, both
// descending), after the authority after when given, narrowed by f.
func (s Listing) Authorities(ctx context.Context, tenant string, f AuthorityFilter, after string, limit int) ([]AuthorityRowRecord, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	var at *time.Time
	if !f.InForceAt.IsZero() {
		at = &f.InForceAt
	}
	rows, err := q.Query(ctx, `SELECT a.authority_id,a.legal_entity_id,a.kind,a.issue_place,coalesce(a.airline_party_id,''),a.qualification,a.evidence_ref,
          a.valid_from,a.valid_until,a.recorded_by,a.recorded_at,coalesce(a.withdrawn_by,''),coalesce(a.withdraw_reason,''),a.withdrawn_at,a.revision
      FROM cargo_doc.issuance_authority a
      WHERE a.tenant_id=$1 AND ($2='' OR a.legal_entity_id=$2) AND ($3='' OR a.kind=$3) AND ($4='' OR a.issue_place=$4)
        AND ($5::timestamptz IS NULL OR (a.valid_from <= $5 AND (a.valid_until IS NULL OR a.valid_until > $5)
                                         AND (a.withdrawn_at IS NULL OR a.withdrawn_at > $5)))
        AND ($6='' OR (a.recorded_at, a.authority_id) < (SELECT b.recorded_at, b.authority_id FROM cargo_doc.issuance_authority b
                                                         WHERE b.tenant_id=$1 AND b.authority_id=$6))
      ORDER BY a.recorded_at DESC, a.authority_id DESC LIMIT $7`,
		tenant, f.LegalEntity, f.Kind, f.IssuePlace, at, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AuthorityRowRecord
	for rows.Next() {
		var r AuthorityRowRecord
		if err = rows.Scan(&r.AuthorityID, &r.LegalEntityID, &r.Kind, &r.IssuePlace, &r.AirlinePartyID, &r.Qualification, &r.EvidenceRef,
			&r.ValidFrom, &r.ValidUntil, &r.RecordedBy, &r.RecordedAt, &r.WithdrawnBy, &r.WithdrawReason, &r.WithdrawnAt, &r.Revision); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ReleaseFilter narrows a list of release cases; an empty field does not narrow it.
type ReleaseFilter struct {
	Phase, Document, LegalEntity, Agent string
	Shipments                           []string
}

// Releases names the release cases a filter asks for, the latest opened first (V2.192): exactly those of its stored
// columns, and of a phase at a time every one that may be in it; domain.ReleaseCase.Phase decides.
func (s Listing) Releases(ctx context.Context, tenant string, f ReleaseFilter, at time.Time, after string, limit int) ([]string, error) {
	return ReleaseStore{DB: s.DB}.ids(ctx, `SELECT c.case_id FROM cargo_doc.release_case c
      LEFT JOIN LATERAL (SELECT x.authorization_no, x.agent_party_id, x.valid_until, v.revoked_at IS NOT NULL AS revoked FROM cargo_doc.release_authorization x
          LEFT JOIN cargo_doc.release_revocation v ON v.tenant_id=x.tenant_id AND v.case_id=x.case_id AND v.authorization_no=x.authorization_no
          WHERE x.tenant_id=c.tenant_id AND x.case_id=c.case_id ORDER BY x.authorization_no DESC LIMIT 1) a ON true
      WHERE c.tenant_id=$1 AND ($2='' OR c.document_id=$2) AND ($3='' OR c.legal_entity_id=$3) AND ($4='' OR a.agent_party_id=$4)
        AND ($5::text[] IS NULL OR c.shipment_id = ANY($5))
        AND CASE $6 WHEN '' THEN true WHEN 'CLOSED' THEN c.status='CLOSED' ELSE c.status='OPEN' AND CASE $6
              WHEN 'AUTHORIZED' THEN cargo_doc.release_in_force(c.tenant_id, c.case_id, a.authorization_no, $7)
              WHEN 'CONDITIONS_CHANGED' THEN cargo_doc.release_live(c.tenant_id, c.case_id, a.authorization_no, $7)
              WHEN 'REVOKED' THEN a.revoked
              WHEN 'EXPIRED' THEN NOT a.revoked AND a.valid_until<=$7
              ELSE NOT cargo_doc.release_in_force(c.tenant_id, c.case_id, a.authorization_no, $7) END END
        AND ($8='' OR (c.opened_at, c.case_id) < (SELECT b.opened_at, b.case_id FROM cargo_doc.release_case b WHERE b.tenant_id=$1 AND b.case_id=$8))
      ORDER BY c.opened_at DESC, c.case_id DESC LIMIT $9`,
		tenant, f.Document, f.LegalEntity, f.Agent, f.Shipments, f.Phase, at, after, limit)
}

// Number is a document's number.
func (s Listing) Number(ctx context.Context, tenant, document string) (string, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return "", err
	}
	var number string
	err = q.QueryRow(ctx, `SELECT number FROM cargo_doc.transport_document WHERE tenant_id=$1 AND document_id=$2`, tenant, document).Scan(&number)
	return number, err
}
