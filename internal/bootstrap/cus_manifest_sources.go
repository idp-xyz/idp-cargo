package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
	cusapi "go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	orgapi "go.idp.xyz/idp-cargo/internal/contexts/org/api"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
)

// What the platform reads for CUS's house manifests (V2.152; 验收标准_阶段7_报关与舱单.md 十五, 十六): DOC's house
// document, its latest approved or issued version as it froze the parties, the cargo, the ports and the conveyance; the
// shipper's organization phone at the address book entry DOC froze (ORG; never a person's contact); and the time limit
// (manifestLimit): by sea from the bookings' CY cut-off, by air from the tenant's setting in EVT (V2.153).

// The reads of house manifests' sources.
type (
	CUSSourcesTransportDocument interface {
		GetTransportDocument(context.Context, docapi.GetTransportDocument) (docapi.TransportDocument, error)
		GetDocumentVersion(context.Context, docapi.GetDocumentVersion) (docapi.DocumentVersion, error)
	}
	CUSSourcesAddresses interface {
		GetPartyAddress(context.Context, orgapi.GetPartyAddress) (orgapi.PartyAddress, error)
	}
	CUSSourcesMembership interface {
		GetConsolMembership(context.Context, phyapi.GetConsolMembership) (phyapi.ConsolMembership, error)
	}
	CUSSourcesBookings interface {
		ListCapacityForConsumer(context.Context, bookapi.ListCapacityForConsumer) ([]bookapi.CarrierBooking, error)
	}
	CUSSourcesSettings interface {
		GetEvtSettings(context.Context, evtapi.GetEvtSettings) (evtapi.EvtSettings, error)
	}
)

// manifestSources are the reads a house manifest takes; nil fields: none known.
type manifestSources struct {
	doc  CUSSourcesTransportDocument
	org  CUSSourcesAddresses
	phy  CUSSourcesMembership
	book CUSSourcesBookings
	// settings are EVT's, for an air manifest's time limit (V2.153; WithSettings once EVT is built); nil: none
	settings CUSSourcesSettings
}

// WithManifests lets CUS's sources answer house manifests (V2.152).
func (s *CUSSources) WithManifests(doc CUSSourcesTransportDocument, org CUSSourcesAddresses, phy CUSSourcesMembership, book CUSSourcesBookings) *CUSSources {
	s.manifests = &manifestSources{doc: doc, org: org, phy: phy, book: book}
	return s
}

// WithSettings lets CUS's sources read EVT's settings in force: an air house manifest's time limit (V2.153).
func (s *CUSSources) WithSettings(evt CUSSourcesSettings) *CUSSources {
	if s.manifests == nil {
		s.manifests = &manifestSources{}
	}
	s.manifests.settings = evt
	return s
}

var _ cusapi.ManifestSources = (*CUSSources)(nil)

// manifestCutOff is the cut-off a sea manifest's time limit is counted back from.
const manifestCutOff = "CY_FULL_CONTAINER"

func houseKind(kind string) bool {
	return kind == docapi.KindHAWB || kind == docapi.KindHBL || kind == docapi.KindHouseSeaWaybill
}

func (s *CUSSources) HouseDocumentForManifest(ctx context.Context, tenant, id string) (cusapi.HouseDocumentManifestFacts, error) {
	if s.manifests == nil || s.manifests.doc == nil {
		return cusapi.HouseDocumentManifestFacts{}, fmt.Errorf("%w: no house document is known", cusapi.ErrNotFound)
	}
	t, err := s.manifests.doc.GetTransportDocument(ctx, docapi.GetTransportDocument{TenantID: tenant, DocumentID: id})
	if err != nil {
		return cusapi.HouseDocumentManifestFacts{}, notFound(err, docapi.ErrNotFound)
	}
	if !houseKind(t.Kind) {
		return cusapi.HouseDocumentManifestFacts{}, fmt.Errorf("%w: document %s is a %s, not a house document", cusapi.ErrNotFound, id, t.Kind)
	}
	out := cusapi.HouseDocumentManifestFacts{DocumentID: id, DocumentKind: t.Kind, ShipmentID: t.ShipmentID, LegalEntityID: t.LegalEntityID,
		Cancelled: t.State == docapi.StateCancelled, Mode: "SEA"}
	if t.Kind == docapi.KindHAWB {
		out.Mode = "AIR"
	}
	for _, v := range t.Versions { // the latest approved or issued version
		if (v.Status == docapi.VersionApproved || v.Status == docapi.VersionIssued) && v.Version > out.Version {
			out.Version = v.Version
		}
	}
	if out.Version == 0 {
		return out, nil
	}
	dv, err := s.manifests.doc.GetDocumentVersion(ctx, docapi.GetDocumentVersion{TenantID: tenant, DocumentID: id, Version: out.Version})
	if err != nil {
		return cusapi.HouseDocumentManifestFacts{}, notFound(err, docapi.ErrNotFound)
	}
	c := dv.Doc
	out.SHA256, out.HouseNumber = dv.SHA256, c.Number
	out.MasterNumber = c.MasterBill
	if out.Mode == "AIR" {
		out.MasterNumber = c.MAWB
		out.PortOfLoading, out.PortOfDischarge = c.Origin.Code, c.Destination.Code
		if len(c.Flights) > 0 {
			out.Conveyance = c.Flights[0].Flight
		}
	} else {
		out.PortOfLoading, out.PortOfDischarge, out.Conveyance, out.Voyage = c.PortOfLoading, c.PortOfDischarge, c.Vessel, c.Voyage
	}
	if out.Shipper, err = s.manifestParty(ctx, tenant, c.Shipper, true); err != nil {
		return cusapi.HouseDocumentManifestFacts{}, err
	}
	if out.Consignee, err = s.manifestParty(ctx, tenant, c.Consignee, false); err != nil {
		return cusapi.HouseDocumentManifestFacts{}, err
	}
	if c.Notify != nil {
		n, err := s.manifestParty(ctx, tenant, *c.Notify, false)
		if err != nil {
			return cusapi.HouseDocumentManifestFacts{}, err
		}
		out.Notify = &n
	}
	out.Packs, out.GrossGrams = c.Cargo.Pieces, c.Cargo.GrossGrams
	var goods []string
	for _, l := range c.Cargo.Lines {
		if out.PackageType == "" {
			out.PackageType = l.PackageType
		}
		if d := strings.TrimSpace(l.GoodsDescription); d != "" && !slices.Contains(goods, d) {
			goods = append(goods, d)
		}
	}
	out.Description = strings.Join(goods, "; ")
	return out, nil
}

// manifestParty is a party as DOC froze it; the shipper's phone is its organization's at the address DOC froze.
func (s *CUSSources) manifestParty(ctx context.Context, tenant string, p docapi.Party, phone bool) (cusapi.ManifestPartyFacts, error) {
	out := cusapi.ManifestPartyFacts{Name: p.LegalName, Country: p.CountryCode, ToOrder: p.ToOrder, Identifiers: map[string]string{}}
	if p.EnglishName != "" {
		out.Name = p.EnglishName
	}
	for _, i := range p.Identifiers {
		if !i.None {
			out.Identifiers[i.Type] = i.Value
		}
	}
	if a := p.Address; a != nil {
		parts := append(slices.Clone(a.Lines), a.City, a.Region, a.Postcode)
		out.Address = strings.Join(slices.DeleteFunc(parts, func(x string) bool { return strings.TrimSpace(x) == "" }), ", ")
		if phone && a.ORGAddressID != "" && s.manifests.org != nil {
			got, err := s.manifests.org.GetPartyAddress(ctx, orgapi.GetPartyAddress{TenantID: tenant, PartyID: p.PartyID, AddressID: a.ORGAddressID,
				Version: a.ORGVersion})
			switch {
			case errors.Is(err, orgapi.ErrNotFound): // gone: no phone
			case err != nil:
				return cusapi.ManifestPartyFacts{}, err
			case !got.Address.Residential:
				out.Phone = got.Address.Phone
			}
		}
	}
	return out, nil
}

// ManifestDeadline answers a house manifest's time limit (manifestLimit), by air with EVT's setting in force now.
func (s *CUSSources) ManifestDeadline(ctx context.Context, tenant, shipment, mode string) (time.Time, string, error) {
	if s.manifests == nil || s.manifests.phy == nil || s.manifests.book == nil {
		return time.Time{}, "", nil
	}
	var air evtSettings
	version := 0
	if mode == "AIR" {
		if s.manifests.settings == nil {
			return time.Time{}, "", nil
		}
		got, err := s.manifests.settings.GetEvtSettings(ctx, evtapi.GetEvtSettings{TenantID: tenant, ActorID: WorkerActor, AsOf: time.Now().UTC()})
		if err != nil {
			return time.Time{}, "", err
		}
		air, version = evtSettings{}, got.Version
		for _, it := range got.Items {
			air[it.Key] = it
		}
	}
	return manifestLimit(ctx, s.manifests.phy, s.manifests.book, tenant, shipment, mode, air, version)
}

// manifestLimit is a house manifest's time limit, counted from the confirmed bookings allocated to the shipment's
// consolidation (none out of one, or with no booking): on the first leg of each of their lines, by sea the CY cut-off,
// else the departure; by air the departure; the earliest of them, so that with several bookings the limit is never later
// than the house's own (the review of V2.152, L10), less
//   - by sea, 24 hours (Order 172 article 21, a third party's copy, to be checked; the thirty-fourth decision 3);
//   - by air, the tenant's evt.HouseManifestAirLimit (V2.153: not verified, none preset, the thirty-third decision 6);
//     none while it is not set.
//
// The air rule names the change that set the figure and, given (version > 0), the settings version in force (十六 5; the
// review of V2.153, M2).
func manifestLimit(ctx context.Context, phy CUSSourcesMembership, book CUSSourcesBookings, tenant, shipment, mode string, cfg evtSettings,
	version int) (time.Time, string, error) {
	var before time.Duration
	var rule string
	switch mode {
	case "SEA":
		before, rule = 24*time.Hour, "less 24 hours (Order 172 article 21, a third party's copy, to be checked)"
	case "AIR":
		value, minutes := cfg.minutes(evtapi.SettingHouseManifestAirLimit)
		if value != evtapi.SettingAhead || minutes <= 0 {
			return time.Time{}, "", nil
		}
		set := "set by change " + cfg[evtapi.SettingHouseManifestAirLimit].ChangeID
		if version > 0 {
			set += fmt.Sprintf(", settings version %d", version)
		}
		before, rule = minutes, fmt.Sprintf("less %d minutes (the tenant's %s, %s, not verified)", int64(minutes/time.Minute),
			evtapi.SettingHouseManifestAirLimit, set)
	default:
		return time.Time{}, "", nil
	}
	m, err := phy.GetConsolMembership(ctx, phyapi.GetConsolMembership{TenantID: tenant, ShipmentID: shipment})
	if errors.Is(err, phyapi.ErrNotFound) || err == nil && !m.Live {
		return time.Time{}, "", nil
	}
	if err != nil {
		return time.Time{}, "", err
	}
	bookings, err := book.ListCapacityForConsumer(ctx, bookapi.ListCapacityForConsumer{TenantID: tenant, ConsolidationID: m.Consolidation.ConsolidationID})
	if err != nil {
		return time.Time{}, "", err
	}
	var earliest time.Time
	var source string
	for _, b := range bookings {
		for _, l := range b.Capacity.Lines {
			if len(l.Legs) == 0 {
				continue
			}
			leg := l.Legs[0]
			at, what := leg.ETD, "ETD"
			if mode == "SEA" {
				what = "ETD (no CY cut-off)"
				for _, co := range leg.CutOffs {
					if co.Kind == manifestCutOff && !co.At.IsZero() && (what != manifestCutOff || co.At.Before(at)) {
						at, what = co.At, manifestCutOff
					}
				}
			}
			if !at.IsZero() && (earliest.IsZero() || at.Before(earliest)) {
				earliest, source = at, fmt.Sprintf("booking %s line %d leg 1 %s %s, %s", b.BookingID, l.Line, what, at.UTC().Format(time.RFC3339), rule)
			}
		}
	}
	if earliest.IsZero() {
		return time.Time{}, "", nil
	}
	return earliest.Add(-before).UTC(), source, nil
}
