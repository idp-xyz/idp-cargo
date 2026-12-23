//go:build integration

package bootstrap

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// V2.182 (验收标准_阶段11_界面.md 十三 1, 11): the booking list on Postgres answers a tenant's own, the newest first, a page at
// a time (each once), narrowed by status, consolidation and the start of the id; another tenant's never show; a bad
// status or page size is refused; over HTTP it needs book:Read and answers {items, next}.
func TestTheBookingListOnPostgres(t *testing.T) {
	ctx := context.Background()
	platform := openPlatform(t)
	m := openListModules(t, platform)
	_, phyModule, err := platform.FULAndPHY(m.com, allowAll{}, allowAll{})
	if err != nil {
		t.Fatal(err)
	}
	bookModule, err := platform.BOOK(m.org, allowAll{})
	if err != nil {
		t.Fatal(err)
	}
	departs := m.at.Add(80 * time.Hour)
	seed := func(tenant string, bookings ...string) {
		seedORG(t, platform, tenant, "airline-mu")
		s := slice{org: m.org, rate: m.rate, com: m.com, ful: m.ful, tenant: tenant, at: m.at, departs: departs}
		s.airline(t)
		for _, c := range []string{"C-1", "C-2"} {
			if _, err := phyModule.CreateConsolidation(ctx, phyapi.CreateConsolidation{CommandID: "consol-" + c, TenantID: tenant, ActorID: "ops-1",
				ConsolidationID: c, Mode: phyapi.ModeAir, Kind: phyapi.KindAirConsol, OperatingLegalEntityID: "LE", Origin: iataCode("PVG"),
				Destination: iataCode("JFK"), PlannedDeparture: departs, HouseCutOff: departs.Add(-12 * time.Hour), OccurredAt: m.at.Add(time.Hour)}); err != nil {
				t.Fatal(err)
			}
		}
		for i, id := range bookings {
			consolidation := "C-1"
			if i == len(bookings)-1 {
				consolidation = "C-2"
			}
			if i == 0 {
				s.bookAir(t, bookModule, id, consolidation, "781-12345675", departs) // sent and confirmed, with its MAWB
				continue
			}
			if _, err := bookModule.DraftCarrierBooking(ctx, bookapi.DraftCarrierBooking{CommandID: "draft-" + id, TenantID: tenant, ActorID: "ops-1",
				BookingID: id, Kind: bookapi.KindAirConsol, LegalEntityID: "LE", CarrierPartyID: "airline-mu", ConsolidationID: consolidation,
				Request: bookapi.Request{Legs: []bookapi.RequestedLeg{{Loading: iataCode("PVG"), Discharge: iataCode("JFK"), Flight: "MU587",
					DepartureDate: departs.Format(time.DateOnly)}}, Capacity: bookapi.Capacity{Pieces: 5, GrossWeight: kernel.Quantity{Unit: "KGM", Amount: 200}}},
				OccurredAt: m.at.Add(time.Duration(12+i) * time.Hour)}); err != nil {
				t.Fatal(err)
			}
		}
	}
	a, b := uniqueTenant("cargo-bookings-a-"), uniqueTenant("cargo-bookings-b-")
	seed(a, "BK-1", "BK-2", "BK-3")
	seed(b)

	ids := func(q bookapi.ListCarrierBookings) []string {
		t.Helper()
		var out []string
		for {
			page, err := bookModule.ListCarrierBookings(ctx, q)
			if err != nil {
				t.Fatal(err)
			}
			for _, i := range page.Items {
				out = append(out, i.BookingID+":"+i.Status)
			}
			if page.Next == "" {
				return out
			}
			q.After = page.Next
		}
	}
	if got := ids(bookapi.ListCarrierBookings{TenantID: a, Limit: 2}); !slices.Equal(got, []string{"BK-3:DRAFT", "BK-2:DRAFT", "BK-1:CONFIRMED"}) {
		t.Errorf("tenant a's bookings, newest first, in pages of 2: %v", got)
	}
	if got := ids(bookapi.ListCarrierBookings{TenantID: a, Status: "CONFIRMED"}); !slices.Equal(got, []string{"BK-1:CONFIRMED"}) {
		t.Errorf("the confirmed booking: %v", got)
	}
	if got := ids(bookapi.ListCarrierBookings{TenantID: a, ConsolidationID: "C-2"}); !slices.Equal(got, []string{"BK-3:DRAFT"}) {
		t.Errorf("the bookings of C-2: %v", got)
	}
	if got := ids(bookapi.ListCarrierBookings{TenantID: a, IDStartsWith: "BK-2", CarrierPartyID: "airline-mu", LegalEntityID: "LE", Kind: bookapi.KindAirConsol}); !slices.Equal(got, []string{"BK-2:DRAFT"}) {
		t.Errorf("a booking by the start of its id, carrier, legal entity and kind: %v", got)
	}
	if got := ids(bookapi.ListCarrierBookings{TenantID: a, Mode: "AIR"}); len(got) != 3 {
		t.Errorf("tenant a's air bookings: %v", got)
	}
	if got := ids(bookapi.ListCarrierBookings{TenantID: a, Mode: "SEA"}); len(got) != 0 {
		t.Errorf("tenant a has no sea booking: %v", got)
	}
	if got := ids(bookapi.ListCarrierBookings{TenantID: b}); len(got) != 0 {
		t.Errorf("tenant b has no bookings: %v", got)
	}
	page, err := bookModule.ListCarrierBookings(ctx, bookapi.ListCarrierBookings{TenantID: a, Status: "CONFIRMED"})
	if err != nil || len(page.Items) != 1 || page.Items[0].MAWBNumber != "781-12345675" || page.Items[0].ConsolidationID != "C-1" {
		t.Errorf("the confirmed booking's row: %+v %v", page, err)
	}
	for _, bad := range []bookapi.ListCarrierBookings{{TenantID: a, Status: "SAILED"}, {TenantID: a, Kind: "TRUCK"}, {TenantID: a, Mode: "RAIL"}, {TenantID: a, Limit: 201}} {
		if _, err := bookModule.ListCarrierBookings(ctx, bad); !errors.Is(err, bookapi.ErrRejected) {
			t.Errorf("%+v: %v", bad, err)
		}
	}

	// over HTTP
	cfg := APIConfig{TokenKey: []byte("api-test-key-of-thirty-two-bytes!!"), TokenIssuer: "idp-cargo-test", TokenAudience: "idp-cargo-api",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), MarginFloorBP: 2000}
	h, err := platform.API(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	c := apiClient{t: t, srv: srv}
	mint := func(perms ...string) string {
		t.Helper()
		token, err := MintDevToken(cfg, a, "clerk-1", perms, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	c.expect("without book:Read", c.do("GET", "/v1/carrier-bookings", mint("phy:Read"), ""), 403, "FORBIDDEN")
	r := c.do("GET", "/v1/carrier-bookings?limit=1", mint("book:Read"), "")
	items, _ := r.body["items"].([]any)
	first, _ := func() (map[string]any, bool) {
		if len(items) == 0 {
			return nil, false
		}
		m, ok := items[0].(map[string]any)
		return m, ok
	}()
	if r.status != 200 || len(items) != 1 || r.body["next"] != "BK-3" || first["booking_id"] != "BK-3" || first["consolidation_id"] != "C-2" {
		t.Fatalf("GET /v1/carrier-bookings?limit=1: %d %v", r.status, r.body)
	}
	c.expect("a bad status", c.do("GET", "/v1/carrier-bookings?status=NOPE", mint("book:Read"), ""), 422, "")
}
