package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	comapi "go.idp.xyz/idp-cargo/internal/contexts/com/api"
	cusapi "go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	orgapi "go.idp.xyz/idp-cargo/internal/contexts/org/api"
)

// What CUS screens (V2.155; 验收标准_阶段7_报关与舱单.md 二十一 2): an ORG party as it stands (its legal and English
// names, its identifiers, its country), each address an order overrides (its name, the party's identifiers, who entered
// it: the operator who may not release it), and the parties in force with a trading role. An order's address is named
// by the order, the party's role and its slot: "O-1:CONSIGNEE:ADDRESS", ":PICKUP", ":DELIVERY".

// tradingRoles are the roles whose parties are screened: shipper, consignee, customer, notify party, overseas agent.
var tradingRoles = []string{"SHIPPER", "CONSIGNEE", "CUSTOMER", "NOTIFY_PARTY", orgapi.RoleOverseasAgent}

// CUSSourcesParties is ORG's list of parties, for rescreening them all.
type CUSSourcesParties interface {
	ListParties(context.Context, orgapi.ListParties) (orgapi.PartyList, error)
}

var _ cusapi.ScreeningSources = (*CUSSources)(nil)

func (s *CUSSources) PartyForScreening(ctx context.Context, tenant, party string) (cusapi.ScreeningSubjectFacts, error) {
	p, err := s.org.GetPartyIdentity(ctx, orgapi.GetPartyIdentity{TenantID: tenant, PartyID: party})
	if errors.Is(err, orgapi.ErrNotFound) {
		return cusapi.ScreeningSubjectFacts{}, fmt.Errorf("%w: party %s", cusapi.ErrNotFound, party)
	}
	if err != nil {
		return cusapi.ScreeningSubjectFacts{}, err
	}
	out := cusapi.ScreeningSubjectFacts{Kind: cusapi.SubjectParty, ID: party, Name: p.LegalName, Country: p.CountryCode}
	if p.EnglishName != "" && p.EnglishName != p.LegalName {
		out.Aliases = []string{p.EnglishName}
	}
	var last time.Time
	for _, i := range p.Identifiers {
		if i.Value != "" {
			out.Identifiers = append(out.Identifiers, i.Value)
		}
		// who last recorded an identifier does not release the party's hold (the owner's thirty-seventh decision 3)
		if i.RecordedBy != "" && !i.RecordedAt.Before(last) {
			out.Operator, last = i.RecordedBy, i.RecordedAt
		}
	}
	return out, nil
}

// orderScreeningRoles are the order's roles whose parties are screened with the order (二十四 1).
var orderScreeningRoles = []string{"SHIPPER", "CONSIGNEE", "NOTIFY_PARTY"}

// OrderPartiesForScreening answers the ORG parties an order names: its customer, shipper, consignee and notify party.
func (s *CUSSources) OrderPartiesForScreening(ctx context.Context, tenant, order string) ([]string, error) {
	o, err := s.com.GetOrderParties(ctx, comapi.GetOrderParties{TenantID: tenant, OrderID: order})
	if errors.Is(err, comapi.ErrNotFound) {
		return nil, fmt.Errorf("%w: order %s", cusapi.ErrNotFound, order)
	}
	if err != nil {
		return nil, err
	}
	var out []string
	if o.CustomerPartyID != "" {
		out = append(out, o.CustomerPartyID)
	}
	for _, p := range o.Parties {
		if p.PartyID != "" && slices.Contains(orderScreeningRoles, p.Role) && !slices.Contains(out, p.PartyID) {
			out = append(out, p.PartyID)
		}
	}
	return out, nil
}

func (s *CUSSources) OrderAddressesForScreening(ctx context.Context, tenant, order string) ([]cusapi.ScreeningSubjectFacts, error) {
	o, err := s.com.GetOrderParties(ctx, comapi.GetOrderParties{TenantID: tenant, OrderID: order})
	if errors.Is(err, comapi.ErrNotFound) {
		return nil, fmt.Errorf("%w: order %s", cusapi.ErrNotFound, order)
	}
	if err != nil {
		return nil, err
	}
	var out []cusapi.ScreeningSubjectFacts
	for _, p := range o.Parties {
		for i, a := range []*comapi.FrozenAddress{p.Address, p.Pickup, p.Delivery} {
			if a == nil || a.Source != comapi.FromOrder {
				continue
			}
			slot := []string{"ADDRESS", "PICKUP", "DELIVERY"}[i]
			name := strings.TrimSpace(a.Address.Name)
			if name == "" {
				name = p.LegalName
			}
			f := cusapi.ScreeningSubjectFacts{Kind: cusapi.SubjectOrderAddress, ID: order + ":" + p.Role + ":" + slot, OrderID: order, Operator: a.OverriddenBy,
				Name: name, Country: a.Address.CountryCode}
			if p.LegalName != "" && p.LegalName != name {
				f.Aliases = append(f.Aliases, p.LegalName)
			}
			for _, i := range p.Identifiers {
				if i.Value != "" {
					f.Identifiers = append(f.Identifiers, i.Value)
				}
			}
			out = append(out, f)
		}
	}
	return out, nil
}

func (s *CUSSources) TradingParties(ctx context.Context, tenant, after string, limit int) ([]string, string, error) {
	list, ok := s.org.(CUSSourcesParties)
	if !ok {
		return nil, "", nil
	}
	page, err := list.ListParties(ctx, orgapi.ListParties{TenantID: tenant, Status: "ACTIVE", After: after, Limit: limit})
	if err != nil {
		return nil, "", err
	}
	var out []string
	for _, p := range page.Parties {
		if slices.ContainsFunc(p.Roles, func(r orgapi.ApprovedRole) bool { return slices.Contains(tradingRoles, r.RoleCode) }) {
			out = append(out, p.PartyID)
		}
	}
	return out, page.Next, nil
}

var _ cusapi.ScreeningDocumentParties = (*CUSSources)(nil)

// DocumentPartiesForScreening answers the ORG parties the shipment's house documents print, as their current version
// froze them (V2.156: the gate judges what a document prints, not only the orders' parties now).
func (s *CUSSources) DocumentPartiesForScreening(ctx context.Context, tenant, shipment string) ([]string, error) {
	if s.doc == nil {
		return nil, nil
	}
	docs, err := s.doc.ListDocumentsForShipment(ctx, docapi.ListDocumentsForShipment{TenantID: tenant, ShipmentID: shipment})
	if err != nil {
		return nil, notFound(err, docapi.ErrNotFound)
	}
	var out []string
	for _, d := range docs {
		if (d.Kind != docapi.KindHAWB && d.Kind != docapi.KindHBL && d.Kind != docapi.KindHouseSeaWaybill) || d.State == docapi.StateCancelled {
			continue
		}
		v, err := s.doc.GetDocumentVersion(ctx, docapi.GetDocumentVersion{TenantID: tenant, DocumentID: d.DocumentID})
		if errors.Is(err, docapi.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, p := range []*docapi.Party{&v.Doc.Shipper, &v.Doc.Consignee, v.Doc.Notify} {
			if p != nil && p.PartyID != "" && !slices.Contains(out, p.PartyID) {
				out = append(out, p.PartyID)
			}
		}
	}
	return out, nil
}
