package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-bento-go/eventing"
	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
	cusapi "go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	orgapi "go.idp.xyz/idp-cargo/internal/contexts/org/api"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
)

// manifestReads stands in for DOC, ORG's address book, PHY's membership and BOOK's capacity.
type manifestReads struct {
	documents map[string]docapi.TransportDocument
	versions  map[string]docapi.DocumentVersion // document|version
	addresses map[string]orgapi.PartyAddress
	live      bool
	bookings  []bookapi.CarrierBooking
}

func (r manifestReads) GetTransportDocument(_ context.Context, q docapi.GetTransportDocument) (docapi.TransportDocument, error) {
	d, ok := r.documents[q.DocumentID]
	if !ok {
		return d, docapi.ErrNotFound
	}
	return d, nil
}

func (r manifestReads) GetDocumentVersion(_ context.Context, q docapi.GetDocumentVersion) (docapi.DocumentVersion, error) {
	v, ok := r.versions[q.DocumentID+"|"+string(rune('0'+q.Version))]
	if !ok {
		return v, docapi.ErrNotFound
	}
	return v, nil
}

func (r manifestReads) GetPartyAddress(_ context.Context, q orgapi.GetPartyAddress) (orgapi.PartyAddress, error) {
	a, ok := r.addresses[q.AddressID]
	if !ok || a.Version != q.Version {
		return a, orgapi.ErrNotFound
	}
	return a, nil
}

func (r manifestReads) GetConsolMembership(_ context.Context, q phyapi.GetConsolMembership) (phyapi.ConsolMembership, error) {
	return phyapi.ConsolMembership{ShipmentID: q.ShipmentID, Live: r.live, Consolidation: phyapi.ConsolidationSnapshot{ConsolidationID: "C-1"}}, nil
}

func (r manifestReads) ListCapacityForConsumer(context.Context, bookapi.ListCapacityForConsumer) ([]bookapi.CarrierBooking, error) {
	return r.bookings, nil
}

func leg(etd time.Time, cutOffs ...bookapi.CutOff) bookapi.CapacityLeg {
	return bookapi.CapacityLeg{ETD: etd, CutOffs: cutOffs}
}

func capacityBooking(id string, legs ...bookapi.CapacityLeg) bookapi.CarrierBooking {
	return bookapi.CarrierBooking{BookingID: id, Capacity: bookapi.CapacityVersion{Lines: []bookapi.CapacityLineView{{Line: 1, Legs: legs}}}}
}

// V2.152 (十六 5): a sea manifest's time limit is the earliest CY cut-off of the consolidation's bookings' first legs, less
// 24 hours; none by air, out of a consolidation, or with no booking. V2.201 (验收标准_阶段12_试点准备.md 九 2, 4): a line without its
// CY cut-off leaves it unknown, never counted from the departure, which with the other cut-offs says what it is not later
// than; each absence says why.
func TestManifestDeadline(t *testing.T) {
	ctx := context.Background()
	at := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
	cy := func(h int) bookapi.CutOff {
		return bookapi.CutOff{Kind: "CY_FULL_CONTAINER", At: at.Add(time.Duration(h) * time.Hour)}
	}
	doc := bookapi.CutOff{Kind: "DOCUMENTATION", At: at.Add(-48 * time.Hour)}
	for _, c := range []struct {
		name     string
		mode     string
		live     bool
		bookings []bookapi.CarrierBooking
		want     time.Time
		source   string
		unknown  string
		lacking  string
		latest   time.Time
	}{
		{"the earliest CY cut-off of two bookings", "SEA", true, []bookapi.CarrierBooking{capacityBooking("B-1", leg(at.Add(72*time.Hour), cy(10), doc)),
			capacityBooking("B-2", leg(at.Add(60*time.Hour), cy(2)), leg(at.Add(90*time.Hour), cy(-30)))}, at.Add(-22 * time.Hour), "booking B-2 line 1 leg 1 CY_FULL_CONTAINER",
			"", "", time.Time{}},
		{"no CY cut-off: not later than by the earliest departure", "SEA", true, []bookapi.CarrierBooking{capacityBooking("B-1", leg(at.Add(72*time.Hour), doc)),
			capacityBooking("B-2", leg(at.Add(48*time.Hour)))}, time.Time{}, "", cusapi.NoLimitCYCutOff, "B-1,B-2", at.Add(24 * time.Hour)},
		{"one line's cut-off, another's earlier departure", "SEA", true, []bookapi.CarrierBooking{capacityBooking("B-1", leg(at.Add(120*time.Hour), cy(96))),
			capacityBooking("B-2", leg(at.Add(48*time.Hour)))}, time.Time{}, "", cusapi.NoLimitCYCutOff, "B-2", at.Add(24 * time.Hour)},
		{"one line's cut-off, another's later departure", "SEA", true, []bookapi.CarrierBooking{capacityBooking("B-1", leg(at.Add(72*time.Hour), cy(48))),
			capacityBooking("B-2", leg(at.Add(96*time.Hour)))}, time.Time{}, "", cusapi.NoLimitCYCutOff, "B-2", at.Add(24 * time.Hour)},
		{"neither cut-off nor departure", "SEA", true, []bookapi.CarrierBooking{capacityBooking("B-1", leg(time.Time{}))}, time.Time{}, "", cusapi.NoLimitCYCutOff,
			"B-1", time.Time{}},
		{"by air", "AIR", true, []bookapi.CarrierBooking{capacityBooking("B-1", leg(at, cy(0)))}, time.Time{}, "", "", "", time.Time{}},
		{"out of a consolidation", "SEA", false, []bookapi.CarrierBooking{capacityBooking("B-1", leg(at, cy(0)))}, time.Time{}, "", cusapi.NoLimitBooking, "", time.Time{}},
		{"no booking", "SEA", true, nil, time.Time{}, "", cusapi.NoLimitBooking, "", time.Time{}},
		{"a booking without legs", "SEA", true, []bookapi.CarrierBooking{capacityBooking("B-1")}, time.Time{}, "", cusapi.NoLimitBooking, "", time.Time{}},
	} {
		r := manifestReads{live: c.live, bookings: c.bookings}
		s := (&CUSSources{}).WithManifests(r, r, r, r)
		got, err := s.ManifestDeadline(ctx, "T", "SH-1", c.mode)
		if err != nil || !got.At.Equal(c.want) || !strings.HasPrefix(got.Source, c.source) || (c.source != "" && !strings.Contains(got.Source, "Order 172")) ||
			got.Unknown != c.unknown || strings.Join(got.Bookings, ",") != c.lacking || !got.NoLaterThan.Equal(c.latest) {
			t.Errorf("%s: %+v %v, want %v %q %s %s %v", c.name, got, err, c.want, c.source, c.unknown, c.lacking, c.latest)
		}
	}
}

// V2.152 (十六 1): a house manifest's facts are DOC's latest approved or issued version; the shipper's phone is its
// organization's at the address DOC froze, never at a residence; a master document is no house document.
func TestHouseDocumentForManifest(t *testing.T) {
	ctx := context.Background()
	shipper := docapi.Party{PartyID: "P-S", LegalName: "上海样例贸易", EnglishName: "SHANGHAI EXAMPLE TRADING", CountryCode: "CN",
		Identifiers: []docapi.Identifier{{Type: "CN_USCC", Country: "CN", Value: "91350100M000100Y43"}, {Type: "EORI", None: true}},
		Address:     &docapi.Address{ORGAddressID: "A-1", ORGVersion: 2, Lines: []string{"1 Road", ""}, City: "Shanghai", CountryCode: "CN"}}
	content := docapi.DocumentContent{Number: "SHAL0001", MasterBill: "LINU1", Shipper: shipper,
		Consignee: docapi.Party{LegalName: "Hamburg Import GmbH", CountryCode: "DE", Identifiers: []docapi.Identifier{{Type: "REGISTRATION", Value: "HRB1"}}},
		Cargo: docapi.Cargo{Pieces: 6, GrossGrams: 312_000, Lines: []docapi.CargoLine{{PackageType: "CT", GoodsDescription: "Furniture parts"},
			{PackageType: "PK", GoodsDescription: "Furniture parts"}, {GoodsDescription: " Screws "}}},
		PortOfLoading: "CNSHG", PortOfDischarge: "DEHAM", Vessel: "EVER GIVEN", Voyage: "0123W"}
	r := manifestReads{
		documents: map[string]docapi.TransportDocument{
			"HBL-1": {Kind: docapi.KindHBL, ShipmentID: "SH-1", LegalEntityID: "LE", Versions: []docapi.VersionSummary{{Version: 1, Status: docapi.VersionIssued},
				{Version: 2, Status: docapi.VersionApproved}, {Version: 3, Status: docapi.VersionDraft}}},
			"HBL-D": {Kind: docapi.KindHBL, Versions: []docapi.VersionSummary{{Version: 1, Status: docapi.VersionDraft}}},
			"MBL-1": {Kind: "MBL"},
		},
		versions:  map[string]docapi.DocumentVersion{"HBL-1|2": {Version: 2, SHA256: "abc", Doc: content}},
		addresses: map[string]orgapi.PartyAddress{"A-1": {Version: 2, Address: orgapi.Address{Phone: "+86 21 5555 0000"}}},
	}
	s := (&CUSSources{}).WithManifests(r, r, r, r)
	f, err := s.HouseDocumentForManifest(ctx, "T", "HBL-1")
	if err != nil {
		t.Fatal(err)
	}
	if f.Version != 2 || f.SHA256 != "abc" || f.Mode != "SEA" || f.HouseNumber != "SHAL0001" || f.MasterNumber != "LINU1" || f.Conveyance != "EVER GIVEN" ||
		f.Voyage != "0123W" || f.Packs != 6 || f.PackageType != "CT" || f.Description != "Furniture parts; Screws" || f.Shipper.Name != "SHANGHAI EXAMPLE TRADING" ||
		f.Shipper.Phone != "+86 21 5555 0000" || f.Shipper.Address != "1 Road, Shanghai" || f.Shipper.Identifiers["CN_USCC"] == "" ||
		len(f.Shipper.Identifiers) != 1 || f.Consignee.Phone != "" || f.Consignee.Identifiers["REGISTRATION"] != "HRB1" {
		t.Fatalf("facts: %+v", f)
	}
	r.addresses["A-1"] = orgapi.PartyAddress{Version: 2, Address: orgapi.Address{Phone: "+86 138 0000 0000", Residential: true}}
	if f, _ = s.HouseDocumentForManifest(ctx, "T", "HBL-1"); f.Shipper.Phone != "" {
		t.Fatalf("a residence's phone: %q", f.Shipper.Phone)
	}
	if f, err = s.HouseDocumentForManifest(ctx, "T", "HBL-D"); err != nil || f.Version != 0 {
		t.Fatalf("a draft only: %+v %v", f, err)
	}
	for _, id := range []string{"MBL-1", "HBL-X"} {
		if _, err = s.HouseDocumentForManifest(ctx, "T", id); !errors.Is(err, cusapi.ErrNotFound) {
			t.Fatalf("%s: %v", id, err)
		}
	}
}

type reconciled struct {
	got []cusapi.ReconcileHouseManifests
}

func (r *reconciled) ReconcileHouseManifests(_ context.Context, c cusapi.ReconcileHouseManifests) (cusapi.ManifestResult, error) {
	r.got = append(r.got, c)
	return cusapi.ManifestResult{}, nil
}

// V2.152 (the thirty-fourth decision 4): the worker reconciles a house document's manifests on each of DOC's events of
// it, as a command named by the event; never on another document's, a dispatch's, or another context's events.
func TestTheWorkerReconcilesHouseManifests(t *testing.T) {
	r := &reconciled{}
	w := &CaseWorker{manifests: r, now: time.Now, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	event := func(id, source, kind string, of ...string) eventing.Envelope {
		p, _ := json.Marshal(docapi.EventPayload{TenantID: "T", SubjectID: "DOC-" + id, Kind: kind})
		kinds := append(of, docapi.TransportDocumentApproved)
		return eventing.Envelope{ID: eventing.EventID(id), Source: source, Type: eventing.EventType(kinds[0]), Scope: "T", Payload: p}
	}
	for _, e := range []eventing.Envelope{event("E1", docapi.Source, docapi.KindHBL), event("E2", docapi.Source, docapi.KindHAWB, docapi.TransportDocumentIssued),
		event("E3", docapi.Source, docapi.KindHouseSeaWaybill, docapi.TransportDocumentCancelled), event("E4", docapi.Source, "MBL"),
		event("E5", "cus", docapi.KindHBL), event("E6", docapi.Source, docapi.KindHBL, docapi.DocumentDispatched)} {
		w.reconcileManifests(context.Background(), e)
	}
	var got []string
	for _, c := range r.got {
		got = append(got, c.CommandID+" "+c.DocumentID+" "+c.ActorID)
	}
	want := []string{"manifests:E1 DOC-E1 " + WorkerActor, "manifests:E2 DOC-E2 " + WorkerActor, "manifests:E3 DOC-E3 " + WorkerActor}
	if !slices.Equal(got, want) {
		t.Fatalf("reconciled %v, want %v", got, want)
	}
}

type manifestsToUpdate struct{ customsStandIn }

func (manifestsToUpdate) ListHouseManifestsToUpdate(context.Context, cusapi.ListHouseManifestsToUpdate) ([]cusapi.HouseManifest, error) {
	return []cusapi.HouseManifest{
		{ManifestID: "HM-1", DocumentID: "HBL-1", ShipmentID: "SH-1", MasterNumber: "MB-1", Versions: []cusapi.ManifestVersion{{Version: 1, Purpose: "FILE"}}},
		{ManifestID: "HM-2", DocumentID: "HBL-2", ShipmentID: "SH-2", MasterNumber: "MB-1",
			Versions: []cusapi.ManifestVersion{{Version: 1, Purpose: "FILE"}, {Version: 2, Purpose: "DELETE"}}},
	}, nil
}

type receiptsToCheck struct{ customsStandIn }

func (receiptsToCheck) ListCustomsCaseSummaries(_ context.Context, q cusapi.ListCustomsCaseSummaries) (cusapi.CustomsCaseList, error) {
	if !q.AwaitingCheck || q.ShipmentIDs != "" && q.ShipmentIDs != "SH-2" {
		return cusapi.CustomsCaseList{}, cusapi.ErrRejected
	}
	return cusapi.CustomsCaseList{Items: []cusapi.CustomsCaseSummary{{CaseID: "CC-1", ShipmentID: "SH-1", ReceiptsToCheck: 2}, {CaseID: "CC-2", ShipmentID: "SH-2", ReceiptsToCheck: 1}}}, nil
}

func (receiptsToCheck) ListHouseManifestSummaries(_ context.Context, q cusapi.ListHouseManifestSummaries) (cusapi.HouseManifestList, error) {
	if !q.AwaitingCheck || q.ShipmentIDs != "" && q.ShipmentIDs != "SH-2" {
		return cusapi.HouseManifestList{}, cusapi.ErrRejected
	}
	return cusapi.HouseManifestList{Items: []cusapi.HouseManifestSummary{{ManifestID: "HM-1", ShipmentID: "SH-1", ReceiptsToCheck: 1}}}, nil
}

// V2.192 (验收标准_阶段11_界面.md 二十三 16): each customs case and house manifest with a receipt that waits for another person is a
// to-do of the documents staff's, of the scope asked, leading to its receipts.
func TestReceiptToDos(t *testing.T) {
	w := (&Workbench{}).WithCustoms(receiptsToCheck{}, customsStandIn{}, customsStandIn{})
	read := func(scope []string) (got []string) {
		r := w.reading(context.Background(), "T", "docs-1")
		w.receiptToDos(r, ListToDos{TenantID: "T"}, scope, func(t ToDo) {
			got = append(got, strings.Join([]string{t.Subject, t.ShipmentID, t.Kind, t.Role, t.Where}, " "))
		})
		if len(r.unavailable) != 0 {
			t.Fatalf("unavailable: %v", r.unavailable)
		}
		return got
	}
	if got, want := read(nil), []string{"CC-1 SH-1 CUSTOMS_RECEIPT_TO_CHECK docs GET /v1/customs-cases/CC-1/receipts",
		"CC-2 SH-2 CUSTOMS_RECEIPT_TO_CHECK docs GET /v1/customs-cases/CC-2/receipts",
		"HM-1 SH-1 CUSTOMS_RECEIPT_TO_CHECK docs POST /v1/house-manifests/HM-1/receipts/{receipt_id}/verification"}; !slices.Equal(got, want) {
		t.Fatalf("to-dos: %v", got)
	}
	if got := read([]string{"SH-2"}); len(got) != 1 || !strings.HasPrefix(got[0], "CC-2 ") {
		t.Fatalf("SH-2's to-dos: %v", got)
	}
	if got := read([]string{}); len(got) != 0 {
		t.Fatalf("an empty consolidation's to-dos: %v", got)
	}
}

// V2.152 (the thirty-fourth decision 4): each house manifest with a draft is a to-do of the documents staff's, of the
// scope asked.
func TestManifestToDos(t *testing.T) {
	w := (&Workbench{}).WithCustoms(manifestsToUpdate{}, customsStandIn{}, customsStandIn{})
	var got []string
	add := func(t ToDo) { got = append(got, t.Subject+" "+t.ShipmentID+" "+t.Kind+" "+t.Role+" "+t.Why) }
	w.manifestToDos(w.reading(context.Background(), "T", "docs-1"), ListToDos{TenantID: "T"}, nil, add)
	if len(got) != 2 || !strings.HasPrefix(got[0], "HM-1 SH-1 MANIFEST_TO_UPDATE docs") || !strings.Contains(got[1], "version 2 drafted (delete)") {
		t.Fatalf("to-dos: %v", got)
	}
	got = nil
	w.manifestToDos(w.reading(context.Background(), "T", "docs-1"), ListToDos{TenantID: "T", ShipmentID: "SH-2"}, []string{"SH-2"}, add)
	if len(got) != 1 || !strings.HasPrefix(got[0], "HM-2 ") {
		t.Fatalf("SH-2's to-dos: %v", got)
	}
}
