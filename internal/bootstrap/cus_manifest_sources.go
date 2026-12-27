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
func (s *CUSSources) ManifestDeadline(ctx context.Context, tenant, shipment, mode string) (cusapi.ManifestTimeLimit, error) {
	if s.manifests == nil || s.manifests.phy == nil || s.manifests.book == nil {
		return cusapi.ManifestTimeLimit{}, nil
	}
	var air evtSettings
	version := 0
	if mode == "AIR" {
		if s.manifests.settings == nil {
			return cusapi.ManifestTimeLimit{}, nil
		}
		got, err := s.manifests.settings.GetEvtSettings(ctx, evtapi.GetEvtSettings{TenantID: tenant, ActorID: WorkerActor, AsOf: time.Now().UTC()})
		if err != nil {
			return cusapi.ManifestTimeLimit{}, err
		}
		air, version = evtSettings{}, got.Version
		for _, it := range got.Items {
			air[it.Key] = it
		}
	}
	return manifestLimit(ctx, s.manifests.phy, s.manifests.book, tenant, shipment, mode, air, version)
}

// manifestLimit is a house manifest's time limit, counted from the confirmed bookings allocated to the shipment's
// consolidation, on the first leg of each of their lines, and the earliest of them, so that with several bookings the limit is
// never later than the house's own (the review of V2.152, L10):
//   - by sea, the CY cut-off less 24 hours (Order 172, article 21: 24 hours before the loading on board; the thirty-fourth
//     decision 3). A line without its CY cut-off leaves the limit unknown (V2.201; 验收标准_阶段12_试点准备.md 九 2): the ship sails
//     after it is loaded, so that its departure less 24 hours is too late a limit. It is what the limit is not later than, as is
//     another line's CY cut-off, less 24 hours;
//   - by air, the departure less the tenant's evt.HouseManifestAirLimit (V2.153: none preset, the thirty-third decision 6);
//     none while it is not set.
//
// Without a limit it answers why. The air rule names the change that set the figure and, given (version > 0), the settings
// version in force (十六 5; the review of V2.153, M2).
func manifestLimit(ctx context.Context, phy CUSSourcesMembership, book CUSSourcesBookings, tenant, shipment, mode string, cfg evtSettings,
	version int) (cusapi.ManifestTimeLimit, error) {
	none := func(why string) (cusapi.ManifestTimeLimit, error) { return cusapi.ManifestTimeLimit{Unknown: why}, nil }
	var before time.Duration
	var rule string
	switch mode {
	case "SEA":
		before, rule = 24*time.Hour, "less 24 hours (Order 172 article 21)"
	case "AIR":
		value, minutes := cfg.minutes(evtapi.SettingHouseManifestAirLimit)
		if value != evtapi.SettingAhead || minutes <= 0 {
			if cfg[evtapi.SettingHouseManifestAirLimit].ChangeID != "" { // the tenant's own word
				return none(cusapi.NoLimitAirNotChecked)
			}
			return none(cusapi.NoLimitAirNotSet)
		}
		set := "change " + cfg[evtapi.SettingHouseManifestAirLimit].ChangeID
		if version > 0 {
			set += fmt.Sprintf(", settings version %d", version)
		}
		before, rule = minutes, fmt.Sprintf("less %d min (%s, %s, not verified)", int64(minutes/time.Minute), evtapi.SettingHouseManifestAirLimit, set)
	default:
		return cusapi.ManifestTimeLimit{}, nil
	}
	m, err := phy.GetConsolMembership(ctx, phyapi.GetConsolMembership{TenantID: tenant, ShipmentID: shipment})
	if errors.Is(err, phyapi.ErrNotFound) || err == nil && !m.Live {
		return none(cusapi.NoLimitBooking)
	}
	if err != nil {
		return cusapi.ManifestTimeLimit{}, err
	}
	bookings, err := book.ListCapacityForConsumer(ctx, bookapi.ListCapacityForConsumer{TenantID: tenant, ConsolidationID: m.Consolidation.ConsolidationID})
	if err != nil {
		return cusapi.ManifestTimeLimit{}, err
	}
	var earliest, latest time.Time // of what the limit counts from; of a line without it, its departure
	var source string
	var lacking []string
	lines := 0
	for _, b := range bookings {
		for _, l := range b.Capacity.Lines {
			if len(l.Legs) == 0 {
				continue
			}
			lines++
			leg := l.Legs[0]
			at, what := leg.ETD, "ETD"
			if mode == "SEA" {
				at, what = time.Time{}, manifestCutOff
				for _, co := range leg.CutOffs {
					if co.Kind == manifestCutOff && !co.At.IsZero() && (at.IsZero() || co.At.Before(at)) {
						at = co.At
					}
				}
				if at.IsZero() {
					if !slices.Contains(lacking, b.BookingID) {
						lacking = append(lacking, b.BookingID)
					}
					if !leg.ETD.IsZero() && (latest.IsZero() || leg.ETD.Before(latest)) {
						latest = leg.ETD
					}
				}
			}
			if !at.IsZero() && (earliest.IsZero() || at.Before(earliest)) {
				earliest, source = at, fmt.Sprintf("booking %s line %d leg 1 %s %s, %s", b.BookingID, l.Line, what, at.UTC().Format(time.RFC3339), rule)
			}
		}
	}
	switch {
	case lines == 0:
		return none(cusapi.NoLimitBooking)
	case len(lacking) > 0:
		if !earliest.IsZero() && (latest.IsZero() || earliest.Before(latest)) {
			latest = earliest
		}
		out := cusapi.ManifestTimeLimit{Unknown: cusapi.NoLimitCYCutOff, Bookings: lacking}
		if !latest.IsZero() {
			out.NoLaterThan = latest.Add(-before).UTC()
		}
		return out, nil
	case earliest.IsZero():
		return none(cusapi.NoLimitDeparture)
	}
	return cusapi.ManifestTimeLimit{At: earliest.Add(-before).UTC(), Source: source}, nil
}
