package postgres

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	fin "go.idp.xyz/idp-cargo/internal/contexts/fin/internal/domain"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// PostingStore keeps the accounting periods, the posting keys and the posting instructions (V2.163), in the caller's
// transaction.
type PostingStore struct{ DB *bentopg.DB }

// Periods lists a legal entity's periods in order.
func (s PostingStore) Periods(ctx context.Context, tenant fin.TenantID, entity string) ([]fin.AccountingPeriod, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT period, state, opened_by, opened_at, coalesce(closed_by,''), closed_at FROM cargo_fin.accounting_period
      WHERE tenant_id=$1 AND legal_entity_id=$2 ORDER BY period`, string(tenant), entity)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []fin.AccountingPeriod
	for rows.Next() {
		var p fin.AccountingPeriod
		var closed *time.Time
		if err = rows.Scan(&p.Period, &p.State, &p.OpenedBy, &p.OpenedAt, &p.ClosedBy, &closed); err != nil {
			return nil, err
		}
		p.OpenedAt = p.OpenedAt.UTC()
		if closed != nil {
			p.ClosedAt = closed.UTC()
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// OpenPeriod opens a legal entity's period (the database checks the order).
func (s PostingStore) OpenPeriod(ctx context.Context, tenant fin.TenantID, entity, period, by string) error {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `INSERT INTO cargo_fin.accounting_period (tenant_id,legal_entity_id,period,state,opened_by,opened_at) VALUES ($1,$2,$3,'OPEN',$4,now())`,
		string(tenant), entity, period, by)
	return err
}

// ClosePeriod closes an OPEN period; false when there was none.
func (s PostingStore) ClosePeriod(ctx context.Context, tenant fin.TenantID, entity, period, by string) (bool, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return false, err
	}
	tag, err := q.Exec(ctx, `UPDATE cargo_fin.accounting_period SET state='CLOSED', closed_by=$4, closed_at=now()
      WHERE tenant_id=$1 AND legal_entity_id=$2 AND period=$3 AND state='OPEN'`, string(tenant), entity, period, by)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// Keys answers a legal entity's posting keys, the latest version of each subject.
func (s PostingStore) Keys(ctx context.Context, tenant fin.TenantID, entity string) ([]fin.PostingKeyVersion, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT DISTINCT ON (subject) subject, version_no, posting_key, set_by, set_at FROM cargo_fin.posting_key
      WHERE tenant_id=$1 AND legal_entity_id=$2 ORDER BY subject, version_no DESC`, string(tenant), entity)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []fin.PostingKeyVersion
	for rows.Next() {
		var k fin.PostingKeyVersion
		if err = rows.Scan(&k.Subject, &k.Version, &k.Key, &k.SetBy, &k.SetAt); err != nil {
			return nil, err
		}
		k.SetAt = k.SetAt.UTC()
		out = append(out, k)
	}
	return out, rows.Err()
}

// SetKey records a subject's next posting key version, under the legal entity's lock of its keys.
func (s PostingStore) SetKey(ctx context.Context, tenant fin.TenantID, entity, subject, key, by string, at time.Time) (int, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return 0, err
	}
	if _, err = q.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('cargo_fin.posting_key:' || $1 || ':' || $2))`, string(tenant), entity); err != nil {
		return 0, err
	}
	var n int
	err = q.QueryRow(ctx, `INSERT INTO cargo_fin.posting_key (tenant_id,legal_entity_id,subject,version_no,posting_key,set_by,set_at)
      VALUES ($1,$2,$3,(SELECT coalesce(max(version_no),0)+1 FROM cargo_fin.posting_key WHERE tenant_id=$1 AND legal_entity_id=$2 AND subject=$3),$4,$5,$6)
      RETURNING version_no`, string(tenant), entity, subject, key, by, at).Scan(&n)
	return n, err
}

// Exists reports whether an instruction of the kind and source is stored.
func (s PostingStore) Exists(ctx context.Context, tenant fin.TenantID, kind, source string) (bool, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return false, err
	}
	var found bool
	err = q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM cargo_fin.posting_instruction WHERE tenant_id=$1 AND kind=$2 AND source_ref=$3)`,
		string(tenant), kind, source).Scan(&found)
	return found, err
}

// Posted answers what the instructions of a kind whose source starts with base and a colon posted, by subject, signed
// (a debit positive), and how many there are. An instruction the ERP rejected counts until it is issued again, then its
// reissue counts in its place (十一之二 1 after the recheck): the later differences and the reissue post it once.
func (s PostingStore) Posted(ctx context.Context, tenant fin.TenantID, kind, base string) (map[string]int64, int, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return nil, 0, err
	}
	var n int
	if err = q.QueryRow(ctx, `SELECT count(*) FROM cargo_fin.posting_instruction i `+latestStatus+`
      WHERE i.tenant_id=$1 AND i.kind=$2 AND left(i.source_ref, length($3) + 1) = $3 || ':' AND NOT (s.status = 'REJECTED' AND `+reissued+`)`,
		string(tenant), kind, base).Scan(&n); err != nil {
		return nil, 0, err
	}
	rows, err := q.Query(ctx, `SELECT l.subject, sum(CASE WHEN l.side='DEBIT' THEN l.functional_minor ELSE -l.functional_minor END)::bigint
      FROM cargo_fin.posting_instruction_line l JOIN cargo_fin.posting_instruction i ON i.tenant_id=l.tenant_id AND i.instruction_id=l.instruction_id
      `+latestStatus+`
      WHERE i.tenant_id=$1 AND i.kind=$2 AND left(i.source_ref, length($3) + 1) = $3 || ':' AND NOT (s.status = 'REJECTED' AND `+reissued+`)
      GROUP BY l.subject`,
		string(tenant), kind, base)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var subject string
		var sum int64
		if err = rows.Scan(&subject, &sum); err != nil {
			return nil, 0, err
		}
		out[subject] = sum
	}
	return out, n, rows.Err()
}

// Insert stores an instruction with its lines and its first status, PENDING; its id is drawn.
func (s PostingStore) Insert(ctx context.Context, tenant fin.TenantID, in fin.PostingInstruction) (string, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return "", err
	}
	b := make([]byte, 16)
	if _, err = rand.Read(b); err != nil {
		return "", err
	}
	id := "PI-" + hex.EncodeToString(b)
	if _, err = q.Exec(ctx, `INSERT INTO cargo_fin.posting_instruction (tenant_id,instruction_id,legal_entity_id,kind,source_ref,business_date,functional_currency,created_at)
      VALUES ($1,$2,$3,$4,$5,$6,$7,now())`, /* the database stamps created_at */ string(tenant), id, in.LegalEntityID, in.Kind, in.SourceRef, in.BusinessDate, string(in.Currency)); err != nil {
		return "", err
	}
	for i, l := range in.Lines {
		if _, err = q.Exec(ctx, `INSERT INTO cargo_fin.posting_instruction_line (tenant_id,instruction_id,line_no,subject,posting_key,side,amount_minor,currency,
          functional_minor,reference) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, string(tenant), id, i+1, l.Subject, l.Key, l.Side, l.Amount.Minor,
			string(l.Amount.Currency), l.Functional, orNull(l.Reference)); err != nil {
			return "", err
		}
	}
	_, err = q.Exec(ctx, `INSERT INTO cargo_fin.posting_instruction_status (tenant_id,instruction_id,status_no,status,recorded_at) VALUES ($1,$2,1,'PENDING',now())`,
		string(tenant), id)
	return id, err
}

// RecordStatus records an instruction's next status (the database checks the order and the period).
func (s PostingStore) RecordStatus(ctx context.Context, tenant fin.TenantID, id string, no int, status, period, reference, reason string) error {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return err
	}
	_, err = q.Exec(ctx, `INSERT INTO cargo_fin.posting_instruction_status (tenant_id,instruction_id,status_no,status,period,erp_reference,reason,recorded_at)
      VALUES ($1,$2,$3,$4,$5,$6,$7,now())`, string(tenant), id, no, status, orNull(period), orNull(reference), orNull(reason))
	return err
}

const instructionColumns = `i.instruction_id, i.legal_entity_id, i.kind, i.source_ref, to_char(i.business_date,'YYYY-MM-DD'), i.functional_currency, i.created_at,
  s.status, s.status_no, s.recorded_at, coalesce(s.period,''), coalesce(s.erp_reference,''), coalesce(s.reason,''),
  (SELECT coalesce(json_agg(json_build_object('subject',l.subject,'key',l.posting_key,'side',l.side,'amount',l.amount_minor,'currency',l.currency,
     'functional',l.functional_minor,'reference',coalesce(l.reference,'')) ORDER BY l.line_no),'[]') FROM cargo_fin.posting_instruction_line l
     WHERE l.tenant_id=i.tenant_id AND l.instruction_id=i.instruction_id),
  ` + reissued

const latestStatus = `JOIN LATERAL (SELECT * FROM cargo_fin.posting_instruction_status x WHERE x.tenant_id=i.tenant_id AND x.instruction_id=i.instruction_id
  ORDER BY x.status_no DESC LIMIT 1) s ON true`

// Instruction filters: the PENDING ones with an open month to post in (the worker sends them), those without one (they
// wait for the finance manager to open a month), and the REJECTED ones not issued again (the finance team's to-do).
const (
	PendingSendable   = "SENDABLE"
	PendingWaiting    = "WAITING"
	RejectedToReissue = "TO_REISSUE"
)

// reissued is whether instruction i was issued again (an instruction whose source is i's and ":re").
const reissued = `EXISTS (SELECT 1 FROM cargo_fin.posting_instruction r WHERE r.tenant_id=i.tenant_id AND r.kind=i.kind
     AND left(r.source_ref, length(i.source_ref) + 3) = i.source_ref || ':re')`

// Instructions lists a legal entity's instructions (any entity when ""), those of a status when given, or of a
// pending filter, oldest first, at most limit.
func (s PostingStore) Instructions(ctx context.Context, tenant fin.TenantID, entity, status, pending string, limit int) ([]fin.PostingInstruction, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return nil, err
	}
	switch pending {
	case PendingSendable, PendingWaiting:
		status = fin.PostingPending
	case RejectedToReissue:
		status = fin.PostingRejected
	}
	rows, err := q.Query(ctx, `SELECT `+instructionColumns+` FROM cargo_fin.posting_instruction i `+latestStatus+`
      WHERE i.tenant_id=$1 AND ($2 = '' OR i.legal_entity_id=$2) AND ($3 = '' OR s.status=$3)
        AND ($5 NOT IN ('SENDABLE','WAITING') OR ($5 = 'SENDABLE') = EXISTS (SELECT 1 FROM cargo_fin.accounting_period p WHERE p.tenant_id=i.tenant_id
          AND p.legal_entity_id=i.legal_entity_id AND p.state='OPEN' AND p.period >= to_char(i.business_date, 'YYYY-MM')))
        AND ($5 <> 'TO_REISSUE' OR NOT `+reissued+`)
      ORDER BY i.created_at, i.instruction_id LIMIT $4`,
		string(tenant), entity, status, limit, pending)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []fin.PostingInstruction
	for rows.Next() {
		in, err := scanInstruction(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	return out, rows.Err()
}

// Instruction answers one instruction; ok false when there is none.
func (s PostingStore) Instruction(ctx context.Context, tenant fin.TenantID, id string) (fin.PostingInstruction, bool, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return fin.PostingInstruction{}, false, err
	}
	in, err := scanInstruction(q.QueryRow(ctx, `SELECT `+instructionColumns+` FROM cargo_fin.posting_instruction i `+latestStatus+`
      WHERE i.tenant_id=$1 AND i.instruction_id=$2`, string(tenant), id))
	if errors.Is(err, pgx.ErrNoRows) {
		return fin.PostingInstruction{}, false, nil
	}
	return in, err == nil, err
}

func scanInstruction(row pgx.Row) (fin.PostingInstruction, error) {
	var in fin.PostingInstruction
	var lines []byte
	var currency string
	err := row.Scan(&in.ID, &in.LegalEntityID, &in.Kind, &in.SourceRef, &in.BusinessDate, &currency, &in.CreatedAt, &in.Status, &in.StatusNo, &in.StatusAt, &in.Period,
		&in.ERPReference, &in.Reason, &lines, &in.Reissued)
	if err != nil {
		return fin.PostingInstruction{}, err
	}
	in.CreatedAt, in.StatusAt, in.Currency = in.CreatedAt.UTC(), in.StatusAt.UTC(), kernel.CurrencyCode(currency)
	var ls []struct {
		Subject    string `json:"subject"`
		Key        string `json:"key"`
		Side       string `json:"side"`
		Amount     int64  `json:"amount"`
		Currency   string `json:"currency"`
		Functional int64  `json:"functional"`
		Reference  string `json:"reference"`
	}
	if err = json.Unmarshal(lines, &ls); err != nil {
		return fin.PostingInstruction{}, err
	}
	for _, l := range ls {
		in.Lines = append(in.Lines, fin.PostingLine{Subject: l.Subject, Key: l.Key, Side: l.Side, Functional: l.Functional, Reference: l.Reference,
			Amount: kernel.Money{Currency: kernel.CurrencyCode(l.Currency), Minor: l.Amount}})
	}
	return in, nil
}

// AwaitingAnswer counts a legal entity's instructions SENT in a period and not answered: the period is not closed
// while the ERP may still post in it.
func (s PostingStore) AwaitingAnswer(ctx context.Context, tenant fin.TenantID, entity, period string) (int, error) {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return 0, err
	}
	var n int
	err = q.QueryRow(ctx, `SELECT count(*) FROM cargo_fin.posting_instruction i `+latestStatus+`
      WHERE i.tenant_id=$1 AND i.legal_entity_id=$2 AND s.status='SENT' AND s.period=$3`, string(tenant), entity, period).Scan(&n)
	return n, err
}
