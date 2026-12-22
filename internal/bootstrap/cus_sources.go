package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	comapi "go.idp.xyz/idp-cargo/internal/contexts/com/api"
	cusapi "go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	orgapi "go.idp.xyz/idp-cargo/internal/contexts/org/api"
)

// CUSSourcesFUL, CUSSourcesCOM and CUSSourcesORG are the reads CUSSources makes of FUL, COM and ORG.
type CUSSourcesFUL interface {
	GetShipmentPlanSnapshot(context.Context, fulapi.GetShipmentPlanSnapshot) (fulapi.ShipmentPlanSnapshot, error)
}

type CUSSourcesCOM interface {
	GetCustomerOrder(context.Context, comapi.GetCustomerOrder) (comapi.CustomerOrder, error)
	GetOrderParties(context.Context, comapi.GetOrderParties) (comapi.OrderParties, error)
}

type CUSSourcesORG interface {
	ResolvePartyRole(context.Context, orgapi.ResolvePartyRole) (orgapi.PartyRole, error)
	GetLegalEntity(context.Context, orgapi.GetLegalEntity) (orgapi.LegalEntityRef, error)
	GetPartyIdentity(context.Context, orgapi.GetPartyIdentity) (orgapi.PartyIdentity, error)
}

// CUSSources is what the other contexts hold, read for CUS by the platform (V2.148): a shipment's legal entity and
// orders (FUL), an order's export customs arrangement and shipper (COM), a party's identifiers and roles and the
// tenant's legal entities (ORG). CUS imports no other context.
type CUSSources struct {
	ful CUSSourcesFUL
	com CUSSourcesCOM
	org CUSSourcesORG
}

var _ cusapi.Sources = (*CUSSources)(nil)

// NewCUSSources assembles CUS's sources.
func NewCUSSources(ful CUSSourcesFUL, com CUSSourcesCOM, org CUSSourcesORG) (*CUSSources, error) {
	if ful == nil || com == nil || org == nil {
		return nil, errors.New("bootstrap: CUS's sources need FUL, COM and ORG")
	}
	return &CUSSources{ful: ful, com: com, org: org}, nil
}

// cusActor is the actor the platform reads COM's order parties as, without contacts.
const cusActor = "platform:cus"

func notFound(err error, kinds ...error) error {
	for _, k := range kinds {
		if errors.Is(err, k) {
			return fmt.Errorf("%w: %w", cusapi.ErrNotFound, err)
		}
	}
	return err
}

func (s *CUSSources) Shipment(ctx context.Context, tenant, id string) (cusapi.ShipmentFacts, error) {
	p, err := s.ful.GetShipmentPlanSnapshot(ctx, fulapi.GetShipmentPlanSnapshot{TenantID: tenant, ShipmentID: id})
	if err != nil {
		return cusapi.ShipmentFacts{}, notFound(err, fulapi.ErrNotFound)
	}
	out := cusapi.ShipmentFacts{ShipmentID: p.ShipmentID, LegalEntityID: p.LegalEntityID, Cancelled: p.Status == fulapi.StatusCancelled}
	for _, o := range p.Obligations {
		if !slices.Contains(out.OrderIDs, o.OrderID) {
			out.OrderIDs = append(out.OrderIDs, o.OrderID)
		}
	}
	slices.Sort(out.OrderIDs)
	return out, nil
}

func (s *CUSSources) Order(ctx context.Context, tenant, id string) (cusapi.OrderFacts, error) {
	o, err := s.com.GetCustomerOrder(ctx, comapi.GetCustomerOrder{TenantID: tenant, OrderID: id})
	if err != nil {
		return cusapi.OrderFacts{}, notFound(err, comapi.ErrNotFound)
	}
	out := cusapi.OrderFacts{OrderID: o.OrderID, LegalEntityID: o.LegalEntityID, Ended: o.Status == "CANCELLED" || o.Status == "CLOSED"}
	if c := o.ExportCustoms; c != nil {
		out.Arrangement, out.BrokerPartyID = c.Arrangement, c.BrokerPartyID
	}
	p, err := s.com.GetOrderParties(ctx, comapi.GetOrderParties{TenantID: tenant, ActorID: cusActor, OrderID: id})
	if err != nil {
		return cusapi.OrderFacts{}, notFound(err, comapi.ErrNotFound)
	}
	for _, v := range p.Parties {
		if v.Role == comapi.PartyShipper && v.Kind == comapi.KindParty {
			out.ShipperPartyID = v.PartyID
		}
	}
	return out, nil
}

func (s *CUSSources) Party(ctx context.Context, tenant, id string) (cusapi.PartyFacts, error) {
	p, err := s.org.GetPartyIdentity(ctx, orgapi.GetPartyIdentity{TenantID: tenant, PartyID: id})
	if err != nil {
		return cusapi.PartyFacts{}, notFound(err, orgapi.ErrNotFound)
	}
	out := cusapi.PartyFacts{PartyID: p.PartyID, Revision: p.Revision, Active: p.Status == "ACTIVE", Identifiers: map[string]string{}}
	for _, i := range p.Identifiers {
		if !i.None && i.Country == "CN" {
			out.Identifiers[i.Type] = i.Value
		}
	}
	return out, nil
}

func (s *CUSSources) HoldsRole(ctx context.Context, tenant, party, role, entity string, at time.Time) (bool, error) {
	_, err := s.org.ResolvePartyRole(ctx, orgapi.ResolvePartyRole{TenantID: tenant, PartyID: party, RoleCode: role, LegalEntityID: entity, At: at})
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, orgapi.ErrRejected):
		return false, nil
	}
	return false, notFound(err, orgapi.ErrNotFound)
}

func (s *CUSSources) LegalEntity(ctx context.Context, tenant, id string) (bool, error) {
	e, err := s.org.GetLegalEntity(ctx, orgapi.GetLegalEntity{TenantID: tenant, LegalEntityID: id})
	if errors.Is(err, orgapi.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return e.Status == orgapi.LegalEntityVerified, nil
}
