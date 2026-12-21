package postgres

import (
	"context"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/evt/api"
)

// WatchStore keeps the worker's record (V2.146, evt/000004): the tenants checked, the events refreshed and the subjects
// found done, each row only inserted.
type WatchStore struct{ DB *bentopg.DB }

// NoteEventRefreshed records an event refreshed for its subjects, and its tenant among those checked; a record that
// exists is left as it is (a second copy of the event, refreshed at the same time).
func (s WatchStore) NoteEventRefreshed(ctx context.Context, n api.NoteEventRefreshed) error {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return err
	}
	if _, err = q.Exec(ctx, `INSERT INTO cargo_evt.check_tenant (tenant_id, first_seen_at) VALUES ($1, $2) ON CONFLICT DO NOTHING`,
		n.TenantID, n.At); err != nil {
		return err
	}
	for _, sub := range n.Subjects {
		if _, err = q.Exec(ctx, `INSERT INTO cargo_evt.event_refreshed (tenant_id, event_id, subject_kind, subject_id, source, event_type, refreshed_at)
            VALUES ($1, $2, $3, $4, $5, $6, $7) ON CONFLICT DO NOTHING`, n.TenantID, n.EventID, sub.Kind, sub.ID, n.Source, n.EventType, n.At); err != nil {
			return err
		}
		// watched from now, unless it is watched already (its latest watch after its latest done)
		if _, err = q.Exec(ctx, `INSERT INTO cargo_evt.subject_watch (tenant_id, subject_kind, subject_id, since)
            SELECT $1, $2, $3, $4 WHERE
              coalesce((SELECT max(w.since) FROM cargo_evt.subject_watch w WHERE w.tenant_id = $1 AND w.subject_kind = $2 AND w.subject_id = $3), '-infinity')
              <= coalesce((SELECT max(d.done_at) FROM cargo_evt.subject_done d WHERE d.tenant_id = $1 AND d.subject_kind = $2 AND d.subject_id = $3), '-infinity')
            ON CONFLICT DO NOTHING`, n.TenantID, sub.Kind, sub.ID, n.At); err != nil {
			return err
		}
	}
	return nil
}

// EventRefreshed reports whether an event was recorded.
func (s WatchStore) EventRefreshed(ctx context.Context, tenant, event string) (bool, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return false, err
	}
	var found bool
	err = q.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM cargo_evt.event_refreshed WHERE tenant_id = $1 AND event_id = $2)`, tenant, event).Scan(&found)
	return found, err
}

// NoteSubjectDone records a subject done at a time, unless an event of it was refreshed after that time.
func (s WatchStore) NoteSubjectDone(ctx context.Context, tenant string, sub api.WatchedSubject, at time.Time) error {
	q, err := s.DB.RequireExecutor(ctx)
	if err != nil {
		return err
	}
	// not when an event of it was refreshed after the time it is found done at: that event's facts were not judged
	_, err = q.Exec(ctx, `INSERT INTO cargo_evt.subject_done (tenant_id, subject_kind, subject_id, done_at) SELECT $1, $2, $3, $4
        WHERE NOT EXISTS (SELECT 1 FROM cargo_evt.event_refreshed e WHERE e.tenant_id = $1 AND e.subject_kind = $2 AND e.subject_id = $3
          AND e.refreshed_at > $4) ON CONFLICT DO NOTHING`, tenant, sub.Kind, sub.ID, at)
	return err
}

// CheckTenants lists the tenants checked, outside any tenant's transaction.
func (s WatchStore) CheckTenants(ctx context.Context) ([]string, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT tenant_id FROM cargo_evt.check_tenant ORDER BY tenant_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var t string
		if err = rows.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// Watched lists a tenant's subjects watched: their latest watch after their latest done.
func (s WatchStore) Watched(ctx context.Context, tenant string) ([]api.WatchedSubject, error) {
	q, err := s.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT w.subject_kind, w.subject_id FROM cargo_evt.subject_watch w WHERE w.tenant_id = $1
      GROUP BY w.subject_kind, w.subject_id
      HAVING max(w.since) > coalesce((SELECT max(d.done_at) FROM cargo_evt.subject_done d
        WHERE d.tenant_id = $1 AND d.subject_kind = w.subject_kind AND d.subject_id = w.subject_id), '-infinity')
      ORDER BY w.subject_kind, w.subject_id`, tenant)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []api.WatchedSubject
	for rows.Next() {
		var w api.WatchedSubject
		if err = rows.Scan(&w.Kind, &w.ID); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}
