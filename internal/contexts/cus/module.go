// Package cus assembles the CUS (customs coordination) bounded context, V0.1 (V2.148): a legal entity's filing
// capability and a shipment's customs case. Code outside CUS uses it through package api; everything under internal/
// is private to CUS.
package cus

import (
	"context"
	"errors"
	"fmt"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	bentooutbox "go.idp.xyz/idp-bento-go/postgres/outbox"
	"go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	cushttp "go.idp.xyz/idp-cargo/internal/contexts/cus/internal/adapters/http"
	cuspdf "go.idp.xyz/idp-cargo/internal/contexts/cus/internal/adapters/pdf"
	"go.idp.xyz/idp-cargo/internal/contexts/cus/internal/adapters/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/cus/internal/application"
	"go.idp.xyz/idp-cargo/internal/contexts/cus/internal/domain"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
	"go.idp.xyz/idp-cargo/internal/foundation/httpapi"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// Module wires CUS's use cases to PostgreSQL through IDP-Bento-Go and to what the other contexts hold, which the
// platform gives it as api.Sources: CUS imports no other context.
type Module struct {
	db       *bentopg.DB
	outbox   *bentooutbox.Store
	sources  api.Sources
	decl     api.DeclarationSources // the sources when they also answer a declaration's (V2.149)
	manifest api.ManifestSources    // the sources when they also answer a house manifest's (V2.152)
	screen   api.ScreeningSources   // the sources when they also answer screening's (V2.155)
	auth     api.Authorizer
	clock    bento.SystemClock
	window   kernel.RecordWindow
	renderer cuspdf.Renderer
	evidence api.EvidenceStore // the platform's evidence store (V2.192); nil records references as given
}

// Option configures a Module.
type Option func(*Module)

// WithRecordWindow sets how far a command's business time may lie before the time CUS records it (T1).
func WithRecordWindow(w kernel.RecordWindow) Option { return func(m *Module) { m.window = w } }

// WithEvidence has CUS check the evidence its commands name in the platform's evidence store (V2.192; 验收标准_阶段11_界面.md
// 二十三 5): a file of the store is CUS's, with that SHA-256.
func WithEvidence(s api.EvidenceStore) Option { return func(m *Module) { m.evidence = s } }

var (
	_ api.Commands = (*Module)(nil)
	_ api.Queries  = (*Module)(nil)
)

// New assembles CUS.
func New(db *bentopg.DB, sources api.Sources, auth api.Authorizer, opts ...Option) (*Module, error) {
	if db == nil || sources == nil || auth == nil {
		return nil, errors.New("cus: module needs a database, the other contexts' facts and an authorizer")
	}
	outbox, err := bentooutbox.NewStore(db)
	if err != nil {
		return nil, err
	}
	m := &Module{db: db, outbox: outbox, sources: sources, auth: auth, window: kernel.DefaultRecordWindow}
	m.decl, _ = sources.(api.DeclarationSources)
	m.manifest, _ = sources.(api.ManifestSources)
	m.screen, _ = sources.(api.ScreeningSources)
	for _, opt := range opts {
		opt(m)
	}
	if !m.window.Valid() {
		return nil, errors.New("cus: the record window must not be negative")
	}
	return m, nil
}

type authorizer struct{ a api.Authorizer }

func (a authorizer) RequireCustomsAction(ctx context.Context, s application.Scope, action, subject string) error {
	return a.a.AuthorizeCustomsAction(ctx, s.TenantID, s.ActorID, action, subject)
}

func (m *Module) deps(tenant, commandID string) application.Deps {
	return application.Deps{
		Tx:           bento.TenantTransactor{DB: m.db, Tenant: tenant},
		Capabilities: postgres.CapabilityStore{DB: m.db},
		Cases:        postgres.CaseStore{DB: m.db},
		Receipts:     postgres.CommandReceipts{DB: m.db},
		Outbox:       postgres.Outbox{Writer: m.outbox, CommandID: commandID, RecordedAt: m.clock.Now()},
		Auth:         authorizer{m.auth},
		Clock:        m.clock,
		Window:       m.window,
		Sources:      m.sources,
		Declarations: postgres.DeclarationStore{DB: m.db},
		DeclSources:  m.decl,
		Renderer:     m.renderer,
		Clearances:   postgres.ClearanceStore{DB: m.db},
		// house manifests (V2.152)
		Manifests:        postgres.ManifestStore{DB: m.db},
		ManifestSources:  m.manifest,
		Screening:        postgres.ScreeningStore{DB: m.db},
		ScreeningSources: m.screen,
		ManifestRenderer: m.renderer,
		Evidence:         m.evidence,
	}
}

func (m *Module) queries(tenant string) application.Queries {
	return application.Queries{Tx: bento.TenantTransactor{DB: m.db, Tenant: tenant, Snapshot: true}, Capabilities: postgres.CapabilityStore{DB: m.db},
		Cases: postgres.CaseStore{DB: m.db}, Clock: m.clock, Declarations: postgres.DeclarationStore{DB: m.db}, Clearances: postgres.ClearanceStore{DB: m.db},
		Manifests: postgres.ManifestStore{DB: m.db}, Screening: postgres.ScreeningStore{DB: m.db}, Lists: postgres.Lists{DB: m.db}}
}

func (m *Module) RecordFilingCapability(ctx context.Context, cmd api.RecordFilingCapability) (api.Receipt, error) {
	return receipt(m.deps(cmd.TenantID, cmd.CommandID).RecordFilingCapability(ctx, cmd))
}

func (m *Module) SuspendFilingCapability(ctx context.Context, cmd api.SuspendFilingCapability) (api.Receipt, error) {
	return receipt(m.deps(cmd.TenantID, cmd.CommandID).SuspendFilingCapability(ctx, cmd))
}

func (m *Module) OpenCustomsCase(ctx context.Context, cmd api.OpenCustomsCase) (api.Receipt, error) {
	return receipt(m.deps(cmd.TenantID, cmd.CommandID).OpenCustomsCase(ctx, cmd))
}

func (m *Module) RecordEntrustment(ctx context.Context, cmd api.RecordEntrustment) (api.Receipt, error) {
	return receipt(m.deps(cmd.TenantID, cmd.CommandID).RecordEntrustment(ctx, cmd))
}

func (m *Module) AddSupportingDocument(ctx context.Context, cmd api.AddSupportingDocument) (api.Receipt, error) {
	return receipt(m.deps(cmd.TenantID, cmd.CommandID).AddSupportingDocument(ctx, cmd))
}

func (m *Module) CancelCustomsCase(ctx context.Context, cmd api.CancelCustomsCase) (api.Receipt, error) {
	return receipt(m.deps(cmd.TenantID, cmd.CommandID).CancelCustomsCase(ctx, cmd))
}

func (m *Module) GetFilingCapability(ctx context.Context, q api.GetFilingCapability) (api.FilingCapability, error) {
	v, found, at, err := m.queries(q.TenantID).CapabilityAt(ctx, q.TenantID, q.LegalEntityID, q.FilingKind, q.At)
	if err != nil {
		return api.FilingCapability{}, wrap(err)
	}
	if !found {
		return api.FilingCapability{LegalEntityID: q.LegalEntityID, FilingKind: q.FilingKind, At: at, LevelInForce: api.LevelL0,
			Brokers: []api.CapabilityBroker{}}, nil
	}
	return capabilityView(v, at), nil
}

func (m *Module) ListFilingCapabilityVersions(ctx context.Context, q api.ListFilingCapabilityVersions) ([]api.FilingCapability, error) {
	vs, err := m.queries(q.TenantID).CapabilityVersions(ctx, q.TenantID, q.LegalEntityID, q.FilingKind)
	if err != nil {
		return nil, wrap(err)
	}
	out := make([]api.FilingCapability, 0, len(vs))
	for _, v := range vs {
		out = append(out, capabilityView(v, v.RecordedAt))
	}
	return out, nil
}

func capabilityView(v domain.CapabilityVersion, at time.Time) api.FilingCapability {
	out := api.FilingCapability{LegalEntityID: v.LegalEntityID, FilingKind: string(v.Kind), At: at, LevelInForce: string(v.LevelAt(at)), Version: v.Version,
		Status: string(v.Status), Level: string(v.Level), Reason: v.Reason, RecordedBy: v.RecordedBy, RecordedAt: v.RecordedAt,
		Brokers: []api.CapabilityBroker{}}
	for _, b := range v.Brokers {
		out.Brokers = append(out.Brokers, api.CapabilityBroker{PartyID: b.PartyID, CustomsCode: b.CustomsCode, ValidFrom: b.From, ValidUntil: b.Until,
			EvidenceRef: b.EvidenceRef, EvidenceSHA256: b.EvidenceSHA256, InForce: v.Status == domain.Active && b.Valid(at)})
	}
	return out
}

func (m *Module) GetCustomsCase(ctx context.Context, q api.GetCustomsCase) (api.CustomsCase, error) {
	c, revision, err := m.queries(q.TenantID).Case(ctx, q.TenantID, q.CaseID)
	if err != nil {
		return api.CustomsCase{}, wrap(err)
	}
	return m.withClearance(ctx, q.TenantID, caseView(c, revision))
}

func (m *Module) FindCustomsCaseOfShipment(ctx context.Context, q api.FindCustomsCaseOfShipment) (api.CustomsCase, error) {
	c, revision, err := m.queries(q.TenantID).CaseOfShipment(ctx, q.TenantID, q.ShipmentID)
	if err != nil {
		return api.CustomsCase{}, wrap(err)
	}
	return m.withClearance(ctx, q.TenantID, caseView(c, revision))
}

func (m *Module) ListCustomsCasesOfShipments(ctx context.Context, q api.ListCustomsCasesOfShipments) ([]api.CaseOfShipment, error) {
	got, err := m.queries(q.TenantID).CasesOfShipments(ctx, q.TenantID, q.ShipmentIDs)
	if err != nil {
		return nil, wrap(err)
	}
	out := make([]api.CaseOfShipment, 0, len(got))
	for _, c := range got {
		out = append(out, api.CaseOfShipment{ShipmentID: c.ShipmentID, CaseID: c.CaseID, Status: string(c.Status)})
	}
	return out, nil
}

func caseView(c *domain.Case, revision int64) api.CustomsCase {
	s := c.State()
	out := api.CustomsCase{CaseID: s.CaseID, Revision: revision, Status: string(s.Status), ShipmentID: s.ShipmentID, LegalEntityID: s.LegalEntityID,
		OrderIDs: s.OrderIDs, Exporter: api.Exporter{PartyID: s.Exporter.PartyID, PartyRevision: s.Exporter.PartyRevision,
			IdentifierType: s.Exporter.IdentifierType, Identifier: s.Exporter.Identifier},
		Filer: string(s.Filer), Level: string(s.Level), CapabilityVersion: s.CapabilityVersion, BrokerPartyID: s.BrokerPartyID,
		BrokerCustomsCode: s.BrokerCustomsCode, Entrustments: []api.Entrustment{}, Documents: []api.SupportingDocument{}, OpenedBy: s.OpenedBy,
		OpenedAt: s.OpenedAt, CancelReason: s.CancelReason, CancelledBy: s.CancelledBy, CancelledAt: s.CancelledAt}
	for _, e := range s.Entrustments {
		out.Entrustments = append(out.Entrustments, api.Entrustment{Version: e.Version, Method: e.Method, Reference: e.Reference,
			EvidenceSHA256: e.EvidenceSHA256, ValidFrom: e.From, ValidUntil: e.Until, Reason: e.Reason, RecordedBy: e.RecordedBy, RecordedAt: e.RecordedAt})
	}
	for _, d := range s.Documents {
		out.Documents = append(out.Documents, api.SupportingDocument{DocumentID: d.DocumentID, Version: d.Version, DocumentType: d.Type,
			Reference: d.Reference, IssuedOn: d.IssuedOn, IssuingAuthority: d.Authority, EvidenceRef: d.EvidenceRef, EvidenceSHA256: d.EvidenceSHA256,
			Reason: d.Reason, RecordedBy: d.RecordedBy, RecordedAt: d.RecordedAt})
	}
	return out
}

// RegisterHTTP registers CUS's routes.
func (m *Module) RegisterHTTP(r *httpapi.Routes) { cushttp.Register(r, m) }

func receipt(r application.Receipt, err error) (api.Receipt, error) {
	if err != nil {
		return api.Receipt{}, wrap(err)
	}
	return api.Receipt{CommandID: r.CommandID, LegalEntityID: r.LegalEntityID, FilingKind: r.Kind, Version: r.Version, CaseID: r.CaseID,
		NewRevision: r.Revision}, nil
}

// wrap maps an error to CUS's public error kinds, keeping the cause.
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
	case errors.Is(err, application.ErrUnknownCase), errors.Is(err, application.ErrUnknownSubject), errors.Is(err, api.ErrNotFound),
		errors.Is(err, application.ErrUnknownDeclaration), errors.Is(err, application.ErrUnknownReceipt),
		errors.Is(err, application.ErrUnknownManifest), errors.Is(err, application.ErrUnknownScreening):
		kind = api.ErrNotFound
	case errors.Is(err, application.ErrCaseExists), errors.Is(err, application.ErrCaseIDTaken), errors.Is(err, application.ErrRevision),
		errors.Is(err, application.ErrWrittenMeanwhile), errors.Is(err, application.ErrDeclarationIDTaken), errors.Is(err, application.ErrReceiptIDTaken),
		errors.Is(err, domain.ErrReceiptIDTaken):
		kind = api.ErrConflict
	case application.IsRefusal(err), errors.Is(err, kernel.ErrOutsideRecordWindow), errors.Is(err, api.ErrEvidenceUnknown):
		kind = api.ErrRejected
	default:
		return err
	}
	return fmt.Errorf("%w: %w", kind, err)
}
