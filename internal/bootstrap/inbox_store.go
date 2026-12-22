package bootstrap

// The platform's inbox of the events the worker's subscribers handled (V2.158; 验收标准_阶段8_费用余下与后台作业.md 六;
// the owner's thirty-ninth decision 10): one row per tenant, subscriber and event in cargo_platform.inbox, DONE or
// FAILED with its attempts and last error. A DONE event is not handled again; a FAILED one is tried again when the
// relay delivers it again.

import (
	"context"
	"errors"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
)

const (
	inboxDone   = "DONE"
	inboxFailed = "FAILED"
)

// InboxRow is a subscriber's handling of an event.
type InboxRow struct {
	TenantID   string
	Subscriber string
	EventID    string
	Source     string
	EventType  string
	SubjectID  string
	Status     string
	Attempts   int
	LastError  string
	FirstAt    time.Time
	LastAt     time.Time
}

// InboxStore reads and writes the inbox of a tenant, each call in a transaction of its own.
type InboxStore struct{ DB *bentopg.DB }

func (s InboxStore) tx(ctx context.Context, tenant string, f func(context.Context, bentopg.Executor) error) error {
	return bento.TenantTransactor{DB: s.DB, Tenant: tenant}.WithinTransaction(ctx, func(txCtx context.Context) error {
		e, err := s.DB.RequireExecutor(txCtx)
		if err != nil {
			return err
		}
		return f(txCtx, e)
	})
}

// Done reports whether the subscriber handled the event.
func (s InboxStore) Done(ctx context.Context, tenant, subscriber, event string) (bool, error) {
	var status string
	err := s.tx(ctx, tenant, func(ctx context.Context, e bentopg.Executor) error {
		return e.QueryRow(ctx, `SELECT status FROM cargo_platform.inbox WHERE tenant_id=$1 AND subscriber=$2 AND event_id=$3`, tenant, subscriber, event).
			Scan(&status)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return status == inboxDone, err
}

// Record writes the outcome of a subscriber's attempt: done, or failed with its error. A first attempt inserts the
// row; a later one, of a FAILED row, counts one more attempt.
func (s InboxStore) Record(ctx context.Context, tenant, subscriber, event, source, eventType, subject string, failure error, at time.Time) error {
	status, last := inboxDone, any(nil)
	if failure != nil {
		msg := failure.Error()
		if utf8.RuneCountInString(msg) > 1000 {
			msg = string([]rune(msg)[:1000])
		}
		if msg == "" {
			msg = "failed"
		}
		status, last = inboxFailed, msg
	}
	at = at.UTC().Truncate(time.Microsecond)
	return s.tx(ctx, tenant, func(ctx context.Context, e bentopg.Executor) error {
		_, err := e.Exec(ctx, `INSERT INTO cargo_platform.inbox (tenant_id,subscriber,event_id,source,event_type,subject_id,status,attempts,last_error,first_at,last_at)
            VALUES ($1,$2,$3,$4,$5,$9,$6,1,$7,$8,$8)
            ON CONFLICT (tenant_id,subscriber,event_id) DO UPDATE SET status=EXCLUDED.status, attempts=cargo_platform.inbox.attempts+1,
              last_error=EXCLUDED.last_error, last_at=greatest(EXCLUDED.last_at, cargo_platform.inbox.last_at)
            WHERE cargo_platform.inbox.status = 'FAILED'`, tenant, subscriber, event, source, eventType, status, last, at, subject)
		return err
	})
}

// Failed lists the tenant's events the subscribers named failed on last, the latest first, at most limit.
func (s InboxStore) Failed(ctx context.Context, tenant string, subscribers []string, limit int) ([]InboxRow, error) {
	return s.failed(ctx, tenant, `subscriber = ANY($2) ORDER BY last_at DESC, subscriber, event_id LIMIT $3`, subscribers, limit)
}

// Due lists the tenant's failed rows due to be tried again at now, the longest waiting first, at most limit: a row
// waits 1, 2, 4 ... minutes after its last attempt, at most an hour (六之二 1).
func (s InboxStore) Due(ctx context.Context, tenant string, now time.Time, limit int) ([]InboxRow, error) {
	return s.failed(ctx, tenant, `last_at + least(interval '1 hour', interval '1 minute' * power(2, least(attempts - 1, 6))) <= $2
            ORDER BY last_at, subscriber, event_id LIMIT $3`, now.UTC(), limit)
}

func (s InboxStore) failed(ctx context.Context, tenant, where string, arg any, limit int) ([]InboxRow, error) {
	var out []InboxRow
	err := s.tx(ctx, tenant, func(ctx context.Context, e bentopg.Executor) error {
		rows, err := e.Query(ctx, `SELECT subscriber,event_id,source,event_type,subject_id,attempts,last_error,first_at,last_at FROM cargo_platform.inbox
            WHERE tenant_id=$1 AND status='FAILED' AND `+where, tenant, arg, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			r := InboxRow{TenantID: tenant, Status: inboxFailed}
			if err = rows.Scan(&r.Subscriber, &r.EventID, &r.Source, &r.EventType, &r.SubjectID, &r.Attempts, &r.LastError, &r.FirstAt, &r.LastAt); err != nil {
				return err
			}
			r.FirstAt, r.LastAt = r.FirstAt.UTC(), r.LastAt.UTC()
			out = append(out, r)
		}
		return rows.Err()
	})
	return out, err
}
