// Package org is DOC's anticorruption layer for ORG (ORG -> DOC): the issuing legal entity (LegalEntityRef v1),
// a destination agent in the OVERSEAS_AGENT role with its office address and a recipient's country (PartyRef v1),
// and the tenant's ContactTransferRegister v1. ORG's error kinds are kept as text only.
package org

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	app "go.idp.xyz/idp-cargo/internal/contexts/doc/internal/application"
	doc "go.idp.xyz/idp-cargo/internal/contexts/doc/internal/domain"
	orgapi "go.idp.xyz/idp-cargo/internal/contexts/org/api"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// ORG is what DOC asks ORG.
type ORG interface {
	orgapi.Queries
	orgapi.LegalEntityQueries
	orgapi.AddressBookQueries
	orgapi.PartyIdentityQueries
	orgapi.ContactTransferRegisterQueries
	// DOC's outcome told synchronously (V2.159, 七之二 2), decided on ORG's latest
	RecordContactTransferOutcome(ctx context.Context, cmd orgapi.RecordContactTransferOutcome) (orgapi.TransferReceipt, error)
	GetContactTransferOutcome(ctx context.Context, q orgapi.GetContactTransferOutcome) (orgapi.ContactTransferOutcome, error)
}

// Directory reads ORG. Call it outside DOC's transactions.
type Directory struct{ ORG ORG }

var _ app.Directory = Directory{}

func unknown(what string, err error) error {
	if errors.Is(err, orgapi.ErrNotFound) || errors.Is(err, orgapi.ErrRejected) {
		return fmt.Errorf("%w: %s: %v", app.ErrUnknownSource, what, err.Error())
	}
	return err
}

func (d Directory) Issuer(ctx context.Context, tenant doc.TenantID, legalEntity string) (doc.Issuer, error) {
	le, err := d.ORG.GetLegalEntity(ctx, orgapi.GetLegalEntity{TenantID: string(tenant), LegalEntityID: legalEntity})
	if err != nil {
		return doc.Issuer{}, unknown("legal entity "+legalEntity, err)
	}
	return doc.Issuer{LegalEntityID: le.LegalEntityID, Revision: le.Revision, Name: le.RegisteredName, Jurisdiction: le.Jurisdiction,
		Verified: le.Status == orgapi.LegalEntityVerified}, nil
}

func (d Directory) Country(ctx context.Context, tenant doc.TenantID, party string) (string, error) {
	got, err := d.ORG.GetPartyIdentity(ctx, orgapi.GetPartyIdentity{TenantID: string(tenant), PartyID: party})
	if err != nil {
		return "", unknown("party "+party, err)
	}
	if got.PartyID != party || len(got.CountryCode) != 2 {
		return "", fmt.Errorf("%w: party %s has no registration country", app.ErrUnknownSource, party)
	}
	return got.CountryCode, nil
}

// TransferOutcome reads ORG's latest outcome of a dispatch.
func (d Directory) TransferOutcome(ctx context.Context, tenant doc.TenantID, dispatch string) (string, int, error) {
	got, err := d.ORG.GetContactTransferOutcome(ctx, orgapi.GetContactTransferOutcome{TenantID: string(tenant), DispatchID: dispatch})
	return got.Outcome, got.OutcomeNo, err
}

// RecordTransferOutcome records the outcome in ORG under DOC's command id, decided on ORG's latest outcome number:
// ORG refuses SENT and UNKNOWN once the reservation is released, which DOC refuses too; another outcome recorded
// meanwhile is a conflict; the same outcome recorded already is done; a FAILED dispatch never reserved has nothing to
// release. A command id ORG holds for another request is checked against ORG's latest outcome (the recheck's N2).
func (d Directory) RecordTransferOutcome(ctx context.Context, tenant doc.TenantID, actor, dispatch, outcome, command string, expected int, at time.Time) error {
	_, err := d.ORG.RecordContactTransferOutcome(ctx, orgapi.RecordContactTransferOutcome{CommandID: "doc:" + command, TenantID: string(tenant), ActorID: actor,
		DispatchID: dispatch, Outcome: outcome, ExpectedOutcomeNo: &expected, OccurredAt: at})
	switch {
	case err == nil:
		return nil
	case errors.Is(err, orgapi.ErrIdempotencyConflict):
		latest, _, rerr := d.TransferOutcome(ctx, tenant, dispatch)
		if rerr != nil {
			return rerr
		}
		if latest != outcome {
			return fmt.Errorf("%w: ORG holds command %s for another request, and %s as the dispatch's outcome", doc.ErrInvalidDispatch, "doc:"+command, latest)
		}
		return nil
	case errors.Is(err, orgapi.ErrDispatchNotReserved) && outcome == doc.DispatchFailed:
		return nil
	case errors.Is(err, orgapi.ErrDispatchNotReserved), errors.Is(err, orgapi.ErrReservationReleased):
		return fmt.Errorf("%w: %v", doc.ErrTransferNotReserved, err.Error())
	case errors.Is(err, orgapi.ErrConflict):
		return fmt.Errorf("%w: ORG: %v", doc.ErrConflict, err.Error())
	case errors.Is(err, orgapi.ErrUnauthorized), errors.Is(err, orgapi.ErrUnauthenticated):
		return fmt.Errorf("%w: ORG: %v", app.ErrUnauthorized, err.Error())
	case errors.Is(err, orgapi.ErrRejected):
		return fmt.Errorf("%w: ORG: %v", doc.ErrInvalidDispatch, err.Error())
	}
	return err
}

func (d Directory) Register(ctx context.Context, tenant doc.TenantID, dispatch string) (doc.RegisterView, error) {
	got, err := d.ORG.GetContactTransferRegister(ctx, orgapi.GetContactTransferRegister{TenantID: string(tenant), DispatchID: dispatch})
	if err != nil {
		return doc.RegisterView{}, err
	}
	out := doc.RegisterView{Year: got.Year, Persons: got.Persons, State: got.State, DispatchKeys: got.DispatchKeys}
	if got.Safeguard != nil {
		out.SafeguardKind = got.Safeguard.Kind
	}
	return out, nil
}

func (d Directory) Consents(ctx context.Context, tenant doc.TenantID, actor, party string) (map[string]app.ORGConsent, error) {
	got, err := d.ORG.GetPartyContacts(ctx, orgapi.GetPartyContacts{TenantID: string(tenant), ActorID: actor, PartyID: party, Purpose: kernel.PurposeDocuments})
	if err != nil {
		return nil, unknown("contacts of "+party, err)
	}
	out := map[string]app.ORGConsent{}
	for _, c := range got.Contacts {
		v := app.ORGConsent{Erased: c.Status == orgapi.StatusErased}
		if k := c.Consent; k != nil {
			v.Consent = &doc.Consent{NoticeVersion: k.NoticeVersion, ProvideToOthers: k.ProvideToOthers, CrossBorder: k.CrossBorder, Basis: k.Basis,
				ORGRevision: k.Revision}
		}
		out[c.ContactID] = v
	}
	return out, nil
}

func (d Directory) Agent(ctx context.Context, tenant doc.TenantID, party, legalEntity string, at time.Time) (doc.Party, error) {
	role, err := d.ORG.ResolvePartyRole(ctx, orgapi.ResolvePartyRole{TenantID: string(tenant), PartyID: party, RoleCode: orgapi.RoleOverseasAgent,
		LegalEntityID: legalEntity, At: at})
	if err != nil {
		return doc.Party{}, unknown("destination agent "+party, err)
	}
	out := doc.Party{Named: true, PartyID: role.Ref.PartyID, PartyRevision: role.Ref.PartyRevision, LegalName: role.LegalName, EnglishName: role.EnglishName,
		CountryCode: role.CountryCode}
	for _, i := range role.Identifiers {
		out.Identifiers = append(out.Identifiers, doc.Identifier{Type: i.Type, Country: i.Country, Value: i.Value, None: i.None})
	}
	book, err := d.ORG.GetPartyAddresses(ctx, orgapi.GetPartyAddresses{TenantID: string(tenant), PartyID: party})
	if err != nil {
		return doc.Party{}, unknown("addresses of "+party, err)
	}
	for _, a := range book.Addresses {
		if slices.Contains(a.DefaultFor, orgapi.AddressOffice) {
			out.Address = &doc.Address{Source: "ORG", ORGAddressID: a.AddressID, ORGVersion: a.Version, Name: a.Name, Lines: append([]string(nil), a.Lines...),
				City: a.City, Region: a.Region, Postcode: a.Postcode, CountryCode: a.CountryCode, UNLocode: a.UNLocode}
		}
	}
	return out, nil
}
