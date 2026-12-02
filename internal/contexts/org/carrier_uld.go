package org

import (
	"context"
	"errors"
	"regexp"

	"go.idp.xyz/idp-cargo/internal/contexts/org/api"
	"go.idp.xyz/idp-cargo/internal/contexts/org/internal/adapters/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/org/internal/application"
	"go.idp.xyz/idp-cargo/internal/contexts/org/internal/domain"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
)

// The tenant's verified airline ULD data (V2.119): its commands and queries.

var (
	_ api.CarrierULDSpecCommands = (*Module)(nil)
	_ api.CarrierULDSpecQueries  = (*Module)(nil)

	// a ULD type as a path names it; anything else is not found rather than read
	uldTypePath = regexp.MustCompile(`^[ADRPF][A-Z]{2}$`)
)

func (m *Module) ProposeCarrierULDSpec(ctx context.Context, cmd api.ProposeCarrierULDSpec) (api.CarrierULDSpecReceipt, error) {
	figures := make([]domain.ULDFigure, len(cmd.Figures))
	for i, f := range cmd.Figures {
		figures[i] = domain.ULDFigure(f)
	}
	return m.carrierULDSpec(ctx, application.CarrierULDSpecCommand{CommandID: cmd.CommandID, Scope: bookScope(cmd.TenantID, cmd.ActorID),
		Kind: application.ULDSpecPropose, PartyID: domain.PartyID(cmd.PartyID), ULDType: cmd.ULDType, ExpectedRevision: cmd.ExpectedRevision,
		Figures: figures, EvidenceRef: cmd.EvidenceRef, Note: cmd.Note})
}

func (m *Module) VerifyCarrierULDSpec(ctx context.Context, cmd api.VerifyCarrierULDSpec) (api.CarrierULDSpecReceipt, error) {
	return m.carrierULDSpec(ctx, application.CarrierULDSpecCommand{CommandID: cmd.CommandID, Scope: bookScope(cmd.TenantID, cmd.ActorID),
		Kind: application.ULDSpecVerify, PartyID: domain.PartyID(cmd.PartyID), ULDType: cmd.ULDType, ExpectedRevision: cmd.ExpectedRevision,
		Version: cmd.Version})
}

func (m *Module) RejectCarrierULDSpec(ctx context.Context, cmd api.RejectCarrierULDSpec) (api.CarrierULDSpecReceipt, error) {
	return m.carrierULDSpec(ctx, application.CarrierULDSpecCommand{CommandID: cmd.CommandID, Scope: bookScope(cmd.TenantID, cmd.ActorID),
		Kind: application.ULDSpecReject, PartyID: domain.PartyID(cmd.PartyID), ULDType: cmd.ULDType, ExpectedRevision: cmd.ExpectedRevision,
		Version: cmd.Version, Reason: cmd.Reason})
}

func (m *Module) carrierULDSpecs(tenant string) application.CarrierULDSpecs {
	return application.CarrierULDSpecs{
		Tx:       bento.TenantTransactor{DB: m.db, Tenant: tenant},
		Store:    postgres.CarrierULDSpecStore{DB: m.db},
		Parties:  postgres.PartyReader{DB: m.db},
		Auth:     authorizer{m.auth},
		Receipts: postgres.CommandReceipts{DB: m.db},
		Clock:    m.clock,
	}
}

func (m *Module) carrierULDSpec(ctx context.Context, c application.CarrierULDSpecCommand) (api.CarrierULDSpecReceipt, error) {
	r, err := m.carrierULDSpecs(string(c.Scope.TenantID)).Handle(ctx, c)
	if err != nil {
		return api.CarrierULDSpecReceipt{}, classify(err)
	}
	if r.ResultType != application.ResultCarrierULDSpec {
		// the command id was another command's
		return api.CarrierULDSpecReceipt{}, classify(application.ErrIdempotencyConflict)
	}
	return api.CarrierULDSpecReceipt{CommandID: r.CommandID, PartyID: string(r.PartyID), ULDType: r.EntryID, Version: int(r.EntryVersion),
		NewRevision: r.NewRevision}, nil
}

func (m *Module) GetCarrierULDSpec(ctx context.Context, q api.GetCarrierULDSpec) (api.CarrierULDSpec, error) {
	if !uldTypePath.MatchString(q.ULDType) {
		return api.CarrierULDSpec{}, classify(errors.Join(application.ErrInvalidQuery, errors.New("org: a ULD type is an IATA code of a container (A, D, R) or a pallet (P, F)")))
	}
	spec, revision, err := m.carrierULDSpecs(q.TenantID).Get(ctx, domain.TenantID(q.TenantID), domain.PartyID(q.PartyID), q.ULDType)
	if err != nil {
		return api.CarrierULDSpec{}, classify(err)
	}
	return carrierULDSpecView(spec, revision), nil
}

func (m *Module) ListCarrierULDSpecs(ctx context.Context, q api.ListCarrierULDSpecs) ([]api.CarrierULDSpec, error) {
	specs, revisions, err := m.carrierULDSpecs(q.TenantID).List(ctx, domain.TenantID(q.TenantID), domain.PartyID(q.PartyID))
	if err != nil {
		return nil, classify(err)
	}
	out := make([]api.CarrierULDSpec, len(specs))
	for i, s := range specs {
		out[i] = carrierULDSpecView(s, revisions[i])
	}
	return out, nil
}

func uldFigures(figures []domain.ULDFigure) []api.ULDFigure {
	out := make([]api.ULDFigure, len(figures))
	for i, f := range figures {
		out[i] = api.ULDFigure(f)
	}
	return out
}

func carrierULDSpecView(s *domain.CarrierULDSpec, revision int64) api.CarrierULDSpec {
	view := api.CarrierULDSpec{PartyID: string(s.Party()), ULDType: s.ULDType(), Revision: revision, Effective: []api.ULDFigure{}}
	for _, v := range s.Versions() {
		version := api.ULDSpecVersion{Version: v.No, Figures: uldFigures(v.Figures), EvidenceRef: v.EvidenceRef, Note: v.Note, ProposedBy: v.ProposedBy,
			ProposedAt: v.ProposedAt, Decision: v.Decision, DecidedBy: v.DecidedBy, Reason: v.Reason}
		if v.Decision != "" {
			at := v.DecidedAt
			version.DecidedAt = &at
		}
		view.Versions = append(view.Versions, version)
	}
	if v, ok := s.InForce(); ok {
		view.InForce, view.Effective = v.No, uldFigures(v.Figures)
	}
	if v, ok := s.Pending(); ok {
		view.Pending = v.No
	}
	return view
}
