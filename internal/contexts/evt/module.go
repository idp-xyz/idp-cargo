// Package evt assembles the EVT (tracking: evidence and milestones) bounded context, V0.1 (V2.143). Code outside EVT
// uses it through package api; everything under internal/ is private to EVT.
package evt

import (
	"context"
	"errors"
	"fmt"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	bentooutbox "go.idp.xyz/idp-bento-go/postgres/outbox"
	bentorepo "go.idp.xyz/idp-bento-go/repository"
	"go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	evthttp "go.idp.xyz/idp-cargo/internal/contexts/evt/internal/adapters/http"
	"go.idp.xyz/idp-cargo/internal/contexts/evt/internal/adapters/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/evt/internal/application"
	"go.idp.xyz/idp-cargo/internal/contexts/evt/internal/domain"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
	"go.idp.xyz/idp-cargo/internal/foundation/httpapi"
	"go.idp.xyz/idp-cargo/internal/foundation/settings"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// Module wires EVT's use cases to PostgreSQL through IDP-Bento-Go and to what the other contexts hold of a subject,
// which the platform gives it as api.Sources: EVT imports no other context.
type Module struct {
	db      *bentopg.DB
	outbox  *bentooutbox.Store
	sources api.Sources
	auth    api.Authorizer
	clock   bento.SystemClock
	window  kernel.RecordWindow
}

// Option configures a Module.
type Option func(*Module)

// WithRecordWindow sets how far a command's business time, and the time of a fact it records, may lie before the time
// EVT records it (T1).
func WithRecordWindow(w kernel.RecordWindow) Option { return func(m *Module) { m.window = w } }

var (
	_ api.Commands        = (*Module)(nil)
	_ api.Queries         = (*Module)(nil)
	_ api.CaseListQueries = (*Module)(nil)
)

// New assembles EVT.
func New(db *bentopg.DB, sources api.Sources, auth api.Authorizer, opts ...Option) (*Module, error) {
	if db == nil || sources == nil || auth == nil {
		return nil, errors.New("evt: module needs a database, the other contexts' facts and an authorizer")
	}
	outbox, err := bentooutbox.NewStore(db)
	if err != nil {
		return nil, err
	}
	m := &Module{db: db, outbox: outbox, sources: sources, auth: auth, window: kernel.DefaultRecordWindow}
	for _, opt := range opts {
		opt(m)
	}
	if !m.window.Valid() {
		return nil, errors.New("evt: the record window must not be negative")
	}
	return m, nil
}

type authorizer struct{ a api.Authorizer }

func (a authorizer) RequireEvidenceAction(ctx context.Context, s application.Scope, action, kind, subject string) error {
	return a.a.AuthorizeEvidenceAction(ctx, s.TenantID, s.ActorID, action, kind, subject)
}

func (m *Module) deps(tenant, commandID string) application.Deps {
	return application.Deps{
		Tx:       bento.TenantTransactor{DB: m.db, Tenant: tenant},
		Evidence: postgres.EvidenceStore{DB: m.db},
		Receipts: postgres.CommandReceipts{DB: m.db},
		Outbox:   postgres.Outbox{Writer: m.outbox, CommandID: commandID, RecordedAt: m.clock.Now()},
		Auth:     authorizer{m.auth},
		Clock:    m.clock,
		Window:   m.window,
		Sources:  m.sources,
		Settings: postgres.SettingsStore{DB: m.db},
	}
}

func (m *Module) queries(tenant string) application.Queries {
	return application.Queries{Tx: bento.TenantTransactor{DB: m.db, Tenant: tenant, Snapshot: true}, Evidence: postgres.EvidenceStore{DB: m.db},
		Sources: m.sources, Settings: postgres.SettingsStore{DB: m.db}, Clock: m.clock}
}

func (m *Module) RecordEvidence(ctx context.Context, cmd api.RecordEvidence) (api.Receipt, error) {
	r, err := m.deps(cmd.TenantID, cmd.CommandID).Record(ctx, cmd)
	return receipt(r, err)
}

func (m *Module) SupersedeEvidence(ctx context.Context, cmd api.SupersedeEvidence) (api.Receipt, error) {
	r, err := m.deps(cmd.TenantID, cmd.CommandID).Supersede(ctx, cmd)
	return receipt(r, err)
}

func (m *Module) GetShipmentMilestones(ctx context.Context, q api.GetShipmentMilestones) (api.MilestoneView, error) {
	v, err := m.queries(q.TenantID).ShipmentMilestones(ctx, q.TenantID, q.ShipmentID)
	return v, wrap(err)
}

func (m *Module) GetConsolidationMilestones(ctx context.Context, q api.GetConsolidationMilestones) (api.MilestoneView, error) {
	v, err := m.queries(q.TenantID).ConsolidationMilestones(ctx, q.TenantID, q.ConsolidationID)
	return v, wrap(err)
}

func (m *Module) ListEvidence(ctx context.Context, q api.ListEvidence) ([]api.Evidence, error) {
	v, err := m.queries(q.TenantID).EvidenceOf(ctx, q.TenantID, q.SubjectKind, q.SubjectID)
	return v, wrap(err)
}

// RegisterHTTP registers EVT's routes.
func (m *Module) RegisterHTTP(r *httpapi.Routes) { evthttp.Register(r, m) }

func receipt(r application.Receipt, err error) (api.Receipt, error) {
	if err != nil {
		return api.Receipt{}, wrap(err)
	}
	return api.Receipt{CommandID: r.CommandID, EvidenceID: r.EvidenceID}, nil
}

// wrap maps an error to EVT's public error kinds, keeping the cause.
func wrap(err error) error {
	if err == nil {
		return nil
	}
	err = postgres.Classify(err)
	var kind error
	switch {
	case errors.Is(err, application.ErrUnauthenticated):
		kind = api.ErrUnauthenticated
	case errors.Is(err, application.ErrUnauthorized):
		kind = api.ErrUnauthorized
	case errors.Is(err, application.ErrIdempotencyConflict):
		kind = api.ErrIdempotencyConflict
	case errors.Is(err, application.ErrUnknownEvidence), errors.Is(err, application.ErrUnknownSubject), errors.Is(err, api.ErrNotFound),
		errors.Is(err, application.ErrUnknownCase), errors.Is(err, bentorepo.ErrNotFound):
		kind = api.ErrNotFound
	case errors.Is(err, application.ErrDuplicateID), errors.Is(err, application.ErrWrittenMeanwhile), errors.Is(err, application.ErrCaseRevision),
		errors.Is(err, bentorepo.ErrAlreadyExists), errors.Is(err, settings.ErrDuplicate):
		kind = api.ErrConflict
	case errors.Is(err, domain.ErrInvalidEvidence), errors.Is(err, domain.ErrNotEnterable), errors.Is(err, domain.ErrSuperseded),
		errors.Is(err, application.ErrNoTemplate), errors.Is(err, application.ErrRecordedBefore), errors.Is(err, application.ErrRecordedOtherwise), errors.Is(err, application.ErrRecordedAlready), errors.Is(err, application.ErrInvalidQuery),
		errors.Is(err, kernel.ErrOutsideRecordWindow), errors.Is(err, domain.ErrInvalidCase), errors.Is(err, domain.ErrCaseClosed),
		errors.Is(err, domain.ErrCaseChange), errors.Is(err, settings.ErrRefused), errors.Is(err, domain.ErrCasePlatformOnly):
		kind = api.ErrRejected
	default:
		return err
	}
	return fmt.Errorf("%w: %w", kind, err)
}
