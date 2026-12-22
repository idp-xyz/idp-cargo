package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	comapi "go.idp.xyz/idp-cargo/internal/contexts/com/api"
	cusapi "go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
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

// CUSSourcesDOC is the read CUSSources makes of DOC for a declaration (V2.149).
type CUSSourcesDOC interface {
	ListDocumentsForShipment(context.Context, docapi.ListDocumentsForShipment) ([]docapi.DocumentSummary, error)
	GetDocumentVersion(context.Context, docapi.GetDocumentVersion) (docapi.DocumentVersion, error)
}

// CUSSources is what the other contexts hold, read for CUS by the platform (V2.148): a shipment's legal entity and
// orders (FUL), an order's export customs arrangement and shipper (COM), a party's identifiers and roles and the
// tenant's legal entities (ORG); for a declaration (V2.149) the shipment's house document (DOC), the order's Incoterms
// rule (COM) and a party's name (ORG). CUS imports no other context.
type CUSSources struct {
	ful CUSSourcesFUL
	com CUSSourcesCOM
	org CUSSourcesORG
	doc CUSSourcesDOC // nil: no house document is known
	// house manifests' reads (V2.152, WithManifests); nil: none answered
	manifests *manifestSources
}

var (
	_ cusapi.Sources            = (*CUSSources)(nil)
	_ cusapi.DeclarationSources = (*CUSSources)(nil)
)

// NewCUSSources assembles CUS's sources; doc may be nil, when no house document is to be read.
func NewCUSSources(ful CUSSourcesFUL, com CUSSourcesCOM, org CUSSourcesORG, doc CUSSourcesDOC) (*CUSSources, error) {
	if ful == nil || com == nil || org == nil {
		return nil, errors.New("bootstrap: CUS's sources need FUL, COM and ORG")
	}
	return &CUSSources{ful: ful, com: com, org: org, doc: doc}, nil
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
	out := cusapi.OrderFacts{OrderID: o.OrderID}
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

// HouseDocument reads the shipment's house document (an HAWB, an HBL or a house sea waybill, not cancelled), at its
// valid issued version, else its latest (V2.149).
func (s *CUSSources) HouseDocument(ctx context.Context, tenant, shipment string) (cusapi.HouseDocumentFacts, error) {
	if s.doc == nil {
		return cusapi.HouseDocumentFacts{}, cusapi.ErrNotFound
	}
	docs, err := s.doc.ListDocumentsForShipment(ctx, docapi.ListDocumentsForShipment{TenantID: tenant, ShipmentID: shipment})
	if err != nil {
		return cusapi.HouseDocumentFacts{}, notFound(err, docapi.ErrNotFound)
	}
	id, mode := "", ""
	for _, d := range docs {
		m := map[string]string{docapi.KindHAWB: "AIR", docapi.KindHBL: "SEA", docapi.KindHouseSeaWaybill: "SEA"}[d.Kind]
		if m != "" && d.State != docapi.StateCancelled {
			id, mode = d.DocumentID, m
		}
	}
	if id == "" {
		return cusapi.HouseDocumentFacts{}, fmt.Errorf("%w: shipment %s has no house document", cusapi.ErrNotFound, shipment)
	}
	v, err := s.doc.GetDocumentVersion(ctx, docapi.GetDocumentVersion{TenantID: tenant, DocumentID: id})
	if err != nil {
		return cusapi.HouseDocumentFacts{}, notFound(err, docapi.ErrNotFound)
	}
	c := v.Doc
	out := cusapi.HouseDocumentFacts{DocumentID: id, Version: v.Version, SHA256: v.SHA256, Mode: mode, HouseNumber: c.Number, Packs: c.Cargo.Pieces,
		GrossGrams: c.Cargo.GrossGrams}
	if mode == "AIR" {
		out.MasterNumber, out.PortOfLoading, out.PortOfDischarge = c.MAWB, c.Origin.Code, c.Destination.Code
		if len(c.Flights) > 0 {
			out.Conveyance, out.Voyage = c.Flights[0].Flight, c.Flights[0].ETD.Format(time.DateOnly)
		}
	} else {
		out.MasterNumber, out.Conveyance, out.Voyage, out.PortOfLoading, out.PortOfDischarge = c.MasterBill, c.Vessel, c.Voyage, c.PortOfLoading, c.PortOfDischarge
	}
	types := map[string]bool{}
	for _, l := range c.Cargo.Lines {
		types[l.PackageType] = true
	}
	if len(types) == 1 {
		for t := range types {
			out.PackageType = t
		}
	}
	if c.Consignee.ToOrder == "" {
		out.Consignee = c.Consignee.EnglishName
		if out.Consignee == "" {
			out.Consignee = c.Consignee.LegalName
		}
		for _, i := range c.Consignee.Identifiers {
			if i.Type == orgapi.IdentifierAEO && !i.None {
				out.ConsigneeAEO = i.Value
			}
		}
	}
	return out, nil
}

// Incoterms reads the Incoterms rule an order froze ("" when it has none).
func (s *CUSSources) Incoterms(ctx context.Context, tenant, order string) (string, error) {
	o, err := s.com.GetCustomerOrder(ctx, comapi.GetCustomerOrder{TenantID: tenant, OrderID: order})
	if err != nil {
		return "", notFound(err, comapi.ErrNotFound)
	}
	return o.Terms.IncotermsRule, nil
}

// PartyName reads a party's legal name.
func (s *CUSSources) PartyName(ctx context.Context, tenant, party string) (string, error) {
	p, err := s.org.GetPartyIdentity(ctx, orgapi.GetPartyIdentity{TenantID: tenant, PartyID: party})
	if err != nil {
		return "", notFound(err, orgapi.ErrNotFound)
	}
	return p.LegalName, nil
}
