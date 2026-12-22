// Package inbox keeps the events the worker's subscribers handled (V2.158; 验收标准_阶段8_费用余下与后台作业.md 六; the
// owner's thirty-ninth decision 10): one row per tenant, subscriber and event in cargo_platform.inbox, DONE or FAILED
// with its attempts and last error. A DONE event is not handled again; a FAILED one is tried again when the relay
// delivers it again. It is shared by the platform and depends on no context.
package inbox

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
	Done   = "DONE"
	Failed = "FAILED"
)

// Row is a subscriber's handling of an event.
type Row struct {
	TenantID   string
	Subscriber string
	EventID    string
	Source     string
	EventType  string
	Status     string
	Attempts   int
	LastError  string
	FirstAt    time.Time
	LastAt     time.Time
}

// Store reads and writes the inbox of a tenant, each call in a transaction of its own.
type Store struct{ DB *bentopg.DB }

func (s Store) tx(ctx context.Context, tenant string, f func(context.Context, bentopg.Executor) error) error {
	return bento.TenantTransactor{DB: s.DB, Tenant: tenant}.WithinTransaction(ctx, func(txCtx context.Context) error {
		e, err := s.DB.RequireExecutor(txCtx)
		if err != nil {
			return err
		}
		return f(txCtx, e)
	})
}

// Done reports whether the subscriber handled the event.
func (s Store) Done(ctx context.Context, tenant, subscriber, event string) (bool, error) {
	var status string
	err := s.tx(ctx, tenant, func(ctx context.Context, e bentopg.Executor) error {
		return e.QueryRow(ctx, `SELECT status FROM cargo_platform.inbox WHERE tenant_id=$1 AND subscriber=$2 AND event_id=$3`, tenant, subscriber, event).
			Scan(&status)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return status == Done, err
}

// Record writes the outcome of a subscriber's attempt: done, or failed with its error. A first attempt inserts the
// row; a later one, of a FAILED row, counts one more attempt.
func (s Store) Record(ctx context.Context, tenant, subscriber, event, source, eventType string, failure error, at time.Time) error {
	status, last := Done, any(nil)
	if failure != nil {
		msg := failure.Error()
		if utf8.RuneCountInString(msg) > 1000 {
			msg = string([]rune(msg)[:1000])
		}
		if msg == "" {
			msg = "failed"
		}
		status, last = Failed, msg
	}
	at = at.UTC().Truncate(time.Microsecond)
	return s.tx(ctx, tenant, func(ctx context.Context, e bentopg.Executor) error {
		_, err := e.Exec(ctx, `INSERT INTO cargo_platform.inbox (tenant_id,subscriber,event_id,source,event_type,status,attempts,last_error,first_at,last_at)
            VALUES ($1,$2,$3,$4,$5,$6,1,$7,$8,$8)
            ON CONFLICT (tenant_id,subscriber,event_id) DO UPDATE SET status=EXCLUDED.status, attempts=cargo_platform.inbox.attempts+1,
              last_error=EXCLUDED.last_error, last_at=greatest(EXCLUDED.last_at, cargo_platform.inbox.last_at)
            WHERE cargo_platform.inbox.status = 'FAILED'`, tenant, subscriber, event, source, eventType, status, last, at)
		return err
	})
}

// Failed lists the tenant's subscriptions that failed last, the latest first, at most limit.
func (s Store) Failed(ctx context.Context, tenant string, limit int) ([]Row, error) {
	var out []Row
	err := s.tx(ctx, tenant, func(ctx context.Context, e bentopg.Executor) error {
		rows, err := e.Query(ctx, `SELECT subscriber,event_id,source,event_type,attempts,last_error,first_at,last_at FROM cargo_platform.inbox
            WHERE tenant_id=$1 AND status='FAILED' ORDER BY last_at DESC, subscriber, event_id LIMIT $2`, tenant, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			r := Row{TenantID: tenant, Status: Failed}
			if err = rows.Scan(&r.Subscriber, &r.EventID, &r.Source, &r.EventType, &r.Attempts, &r.LastError, &r.FirstAt, &r.LastAt); err != nil {
				return err
			}
			out = append(out, r)
		}
		return rows.Err()
	})
	return out, err
}
