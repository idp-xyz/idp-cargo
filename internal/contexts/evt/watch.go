package evt

import (
	"context"
	"fmt"
	"strings"

	"go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	"go.idp.xyz/idp-cargo/internal/contexts/evt/internal/adapters/postgres"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
)

// EVT V2.146: the worker's record (api.CaseWatch). The platform's worker alone calls it; it has no route.

var _ api.CaseWatch = (*Module)(nil)

func (m *Module) watch() postgres.WatchStore { return postgres.WatchStore{DB: m.db} }

func validSubject(s api.WatchedSubject) bool {
	return (s.Kind == api.SubjectShipment || s.Kind == api.SubjectConsolidation) && strings.TrimSpace(s.ID) != "" && len(s.ID) <= 128
}

// NoteEventRefreshed records an event refreshed for its subjects, in its tenant's transaction.
func (m *Module) NoteEventRefreshed(ctx context.Context, n api.NoteEventRefreshed) error {
	if n.TenantID == "" || strings.TrimSpace(n.EventID) == "" || n.At.IsZero() || len(n.Subjects) == 0 {
		return fmt.Errorf("%w: an event refreshed names its tenant, its id, its subjects and the time", api.ErrRejected)
	}
	for _, s := range n.Subjects {
		if !validSubject(s) {
			return fmt.Errorf("%w: subject %s %q", api.ErrRejected, s.Kind, s.ID)
		}
	}
	n.At = stored(n.At)
	return wrap(bento.TenantTransactor{DB: m.db, Tenant: n.TenantID}.WithinTransaction(ctx, func(txCtx context.Context) error {
		return m.watch().NoteEventRefreshed(txCtx, n)
	}))
}

// EventRefreshed reports whether an event was refreshed already.
func (m *Module) EventRefreshed(ctx context.Context, q api.EventRefreshed) (bool, error) {
	if q.TenantID == "" || q.EventID == "" {
		return false, fmt.Errorf("%w: tenant and event", api.ErrRejected)
	}
	var found bool
	err := bento.TenantTransactor{DB: m.db, Tenant: q.TenantID, Snapshot: true}.WithinTransaction(ctx, func(txCtx context.Context) error {
		var err error
		found, err = m.watch().EventRefreshed(txCtx, q.TenantID, q.EventID)
		return err
	})
	return found, wrap(err)
}

// NoteSubjectDone records a subject done.
func (m *Module) NoteSubjectDone(ctx context.Context, n api.NoteSubjectDone) error {
	if n.TenantID == "" || !validSubject(n.Subject) || n.At.IsZero() {
		return fmt.Errorf("%w: a subject done names its tenant, the subject and the time", api.ErrRejected)
	}
	return wrap(bento.TenantTransactor{DB: m.db, Tenant: n.TenantID}.WithinTransaction(ctx, func(txCtx context.Context) error {
		return m.watch().NoteSubjectDone(txCtx, n.TenantID, n.Subject, stored(n.At))
	}))
}

// ListCheckTenants lists the tenants the worker checks.
func (m *Module) ListCheckTenants(ctx context.Context) ([]string, error) {
	out, err := m.watch().CheckTenants(ctx)
	return out, wrap(err)
}

// ListWatchedSubjects lists a tenant's subjects the worker checks.
func (m *Module) ListWatchedSubjects(ctx context.Context, q api.ListWatchedSubjects) ([]api.WatchedSubject, error) {
	if q.TenantID == "" {
		return nil, fmt.Errorf("%w: tenant", api.ErrRejected)
	}
	var out []api.WatchedSubject
	err := bento.TenantTransactor{DB: m.db, Tenant: q.TenantID, Snapshot: true}.WithinTransaction(ctx, func(txCtx context.Context) error {
		var err error
		out, err = m.watch().Watched(txCtx, q.TenantID)
		return err
	})
	return out, wrap(err)
}
