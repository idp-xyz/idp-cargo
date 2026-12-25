package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"go.idp.xyz/idp-cargo/internal/contexts/fin/api"
	fin "go.idp.xyz/idp-cargo/internal/contexts/fin/internal/domain"
)

// attention is what an instruction waits for a person to do: rejected and not issued again, pending without an open month
// to post in (as Instructions' filters read them), or sent before $1 and not answered.
const attention = `CASE WHEN s.status='REJECTED' AND NOT ` + reissued + ` THEN 'TO_REISSUE'
      WHEN s.status='PENDING' AND NOT EXISTS (SELECT 1 FROM cargo_fin.accounting_period p WHERE p.tenant_id=i.tenant_id AND p.legal_entity_id=i.legal_entity_id
        AND p.state='OPEN' AND p.period >= to_char(i.business_date, 'YYYY-MM')) THEN 'WAITING_FOR_PERIOD'
      WHEN s.status='SENT' AND s.recorded_at < $1 THEN 'UNANSWERED' ELSE '' END`

// Postings answers posting instructions, the latest written first (V2.194). An instruction balances, so that its total is
// what its debits come to.
func (s ReceivableLists) Postings(ctx context.Context, f api.ListPostingInstructionSummaries, unansweredSince time.Time, limit int) ([]api.PostingInstructionSummary, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT i.instruction_id,i.legal_entity_id,i.kind,i.source_ref,i.business_date::text,i.functional_currency,
          (SELECT coalesce(sum(l.functional_minor),0)::bigint FROM cargo_fin.posting_instruction_line l WHERE l.tenant_id=i.tenant_id AND l.instruction_id=i.instruction_id AND l.side='DEBIT'),
          s.status,s.recorded_at,coalesce(s.period,''),coalesce(s.erp_reference,''),coalesce(s.reason,''),a.attention,i.created_at
      FROM cargo_fin.posting_instruction i `+latestStatus+` CROSS JOIN LATERAL (SELECT `+attention+` AS attention) a
      WHERE i.tenant_id=$2 AND ($3='' OR i.legal_entity_id=$3) AND ($4='' OR i.kind=$4) AND ($5='' OR s.status=$5) AND ($6='' OR s.period=$6)
        AND ($7='' OR starts_with(i.source_ref,$7)) AND ($8='' OR a.attention=$8 OR ($8='ANY' AND a.attention<>''))
        AND ($9='' OR i.business_date>=nullif($9,'')::date) AND ($10='' OR i.business_date<=nullif($10,'')::date)
        AND ($11='' OR (i.created_at,i.instruction_id) < (SELECT b.created_at,b.instruction_id FROM cargo_fin.posting_instruction b WHERE b.tenant_id=$2 AND b.instruction_id=$11))
      ORDER BY i.created_at DESC, i.instruction_id DESC LIMIT $12`,
		unansweredSince, f.TenantID, f.LegalEntityID, f.Kind, f.Status, f.Period, f.Source, f.Attention, f.From, f.To, f.After, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (p api.PostingInstructionSummary, err error) {
		err = row.Scan(&p.InstructionID, &p.LegalEntityID, &p.Kind, &p.SourceRef, &p.BusinessDate, &p.Total.Currency, &p.Total.Minor, &p.Status, &p.StatusAt, &p.Period,
			&p.ERPReference, &p.Reason, &p.Attention, &p.CreatedAt)
		p.StatusAt, p.CreatedAt = p.StatusAt.UTC(), p.CreatedAt.UTC()
		return p, err
	})
}

// Subjects answers what a legal entity posts to (V2.194): its own accounts, the revenue and the cost of each charge code on
// a line of its jobs not cancelled, and any subject it has a key for; without a key first, then by subject.
func (s ReceivableLists) Subjects(ctx context.Context, tenant, entity string) ([]api.PostingSubject, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `WITH used AS (
        SELECT CASE v.side WHEN 'SELL' THEN 'REVENUE:' ELSE 'COST:' END || c.charge_code AS subject, count(*)::int AS lines
        FROM cargo_fin.freight_job j JOIN cargo_fin.charge_line c ON c.tenant_id=j.tenant_id AND c.job_id=j.job_id
          JOIN cargo_fin.charge_side_version v ON v.tenant_id=c.tenant_id AND v.job_id=c.job_id AND v.line_no=c.line_no AND v.version_no=1
        WHERE j.tenant_id=$1 AND j.legal_entity_id=$2 AND j.state<>'CANCELLED' GROUP BY 1),
      keyed AS (SELECT DISTINCT ON (k.subject) k.subject,k.version_no,k.posting_key,k.set_by,k.set_at FROM cargo_fin.posting_key k
        WHERE k.tenant_id=$1 AND k.legal_entity_id=$2 ORDER BY k.subject,k.version_no DESC),
      named AS (SELECT unnest($3::text[]) AS subject UNION SELECT subject FROM used UNION SELECT subject FROM keyed)
      SELECT n.subject,coalesce(u.lines,0),coalesce(k.version_no,0),coalesce(k.posting_key,''),coalesce(k.set_by,''),k.set_at
      FROM named n LEFT JOIN used u USING (subject) LEFT JOIN keyed k USING (subject)
      ORDER BY k.subject IS NOT NULL, n.subject COLLATE "C"`,
		tenant, entity, []string{fin.SubjectReceivable, fin.SubjectPayable, fin.SubjectSuspense, fin.SubjectDeferredRevenue, fin.SubjectDeferredCost})
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (p api.PostingSubject, err error) {
		var at *time.Time
		if err = row.Scan(&p.Subject, &p.Lines, &p.Version, &p.PostingKey, &p.SetBy, &at); err == nil && at != nil {
			p.SetAt = at.UTC()
		}
		return p, err
	})
}
