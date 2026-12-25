package bootstrap

import (
	"context"
	"sync"

	"github.com/jackc/pgx/v5"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
)

// The events one refresh covers (V2.190; 验收标准_阶段11_界面.md 二十一 4). A refresh reads its scope whole, a
// consolidation with every house in it, as the contexts hold it now; an event of the scope that was committed before the
// refresh began has nothing to add. With a backlog the same consolidation was read again for each of its events. Before
// a refresh the worker notes which events of the tenant wait in the outbox: they are committed, no clock is compared.
// Once the refresh succeeded, those of its scope are not refreshed again when their turn comes; they are recorded and
// their subjects watched as before. An event the worker did not see waiting is refreshed as before.

// waitingEvents answers the ids of a tenant's events that wait in the outbox, those handled first first.
type waitingEvents interface {
	Waiting(ctx context.Context, tenant string) ([]string, error)
}

// maxWaiting is how many waiting events a refresh notes, and maxCovered of how many scopes: one more forgets them all,
// and their events are refreshed as if they had not been seen.
const maxWaiting, maxCovered = 500, 500

// OutboxBacklog reads the events that wait in Bento's outbox.
type OutboxBacklog struct{ DB *bentopg.DB }

func (o OutboxBacklog) Waiting(ctx context.Context, tenant string) ([]string, error) {
	q, err := o.DB.ReadExecutor(ctx)
	if err != nil {
		return nil, err
	}
	// the order of the outbox's index of its active rows
	rows, err := q.Query(ctx, `SELECT event_id FROM `+pgx.Identifier{o.DB.Schema(), "outbox"}.Sanitize()+`
        WHERE status IN ('PENDING', 'LEASED') AND scope = $1 ORDER BY recorded_at, enqueued_seq LIMIT $2`, tenant, maxWaiting)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// refreshScope is a tenant's scope of a refresh.
type refreshScope struct {
	tenant string
	scope  evtapi.WatchedSubject
}

// coveredEvents are, per scope, the events its latest successful refresh covers. The relay and the schedule use it at
// once.
type coveredEvents struct {
	mu     sync.Mutex
	scopes map[refreshScope]map[string]bool
}

// cover notes that a refresh of the scope succeeded that began after the waiting events were read.
func (c *coveredEvents) cover(tenant string, scope evtapi.WatchedSubject, waiting map[string]bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	key := refreshScope{tenant, scope}
	if len(waiting) == 0 {
		delete(c.scopes, key)
		return
	}
	if _, known := c.scopes[key]; c.scopes == nil || !known && len(c.scopes) >= maxCovered {
		c.scopes = map[refreshScope]map[string]bool{}
	}
	c.scopes[key] = waiting
}

// covers reports whether the scope's latest refresh covers the event.
func (c *coveredEvents) covers(tenant string, scope evtapi.WatchedSubject, event string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return event != "" && c.scopes[refreshScope{tenant, scope}][event]
}

// waitingNow reads the events that wait before a refresh; a failure is logged and covers nothing.
func (w *CaseWorker) waitingNow(ctx context.Context, tenant string) map[string]bool {
	if w.backlog == nil {
		return nil
	}
	ids, err := w.backlog.Waiting(ctx, tenant)
	if err != nil {
		w.logger.Warn("exception cases: the waiting events could not be read; each is refreshed", "tenant", tenant, "error", err)
		return nil
	}
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out
}
