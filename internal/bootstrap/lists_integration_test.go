//go:build integration

package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"go.idp.xyz/idp-cargo/internal/contexts/com"
	comapi "go.idp.xyz/idp-cargo/internal/contexts/com/api"
	"go.idp.xyz/idp-cargo/internal/contexts/ful"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	"go.idp.xyz/idp-cargo/internal/contexts/org"
	orgapi "go.idp.xyz/idp-cargo/internal/contexts/org/api"
	"go.idp.xyz/idp-cargo/internal/contexts/rate"
	rateapi "go.idp.xyz/idp-cargo/internal/contexts/rate/api"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// listModules are the modules the list tests seed through.
type listModules struct {
	platform *Platform
	org      *org.Module
	rate     *rate.Module
	com      *com.Module
	ful      *ful.Module
	at       time.Time
}

func openListModules(t *testing.T, platform *Platform) listModules {
	t.Helper()
	orgModule, err := platform.ORG(allowAll{})
	if err != nil {
		t.Fatal(err)
	}
	rateModule, err := platform.RATE(orgModule, allowAll{}, marginFloor(2000))
	if err != nil {
		t.Fatal(err)
	}
	comModule, err := platform.COM(orgModule, rateModule, allowAll{})
	if err != nil {
		t.Fatal(err)
	}
	fulModule, err := platform.FUL(comModule, allowAll{})
	if err != nil {
		t.Fatal(err)
	}
	return listModules{platform: platform, org: orgModule, rate: rateModule, com: comModule, ful: fulModule,
		at: time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Microsecond)}
}

// seed gives the tenant quotes Q-1..Q-n, the last of them priced only, and for each of the others an order O-i
// allocated to an obligation OB-i that a draft shipment SH-i plans, a minute apart.
func (m listModules) seed(t *testing.T, tenant string, n int) {
	t.Helper()
	ctx, at := context.Background(), m.at
	orgModule, rateModule, comModule, fulModule := m.org, m.rate, m.com, m.ful
	kg := func(n int64) kernel.Quantity { return kernel.Quantity{Unit: "KGM", Amount: n} }
	seedORG(t, m.platform, tenant, "party-s")
	if _, err := orgModule.ApproveRole(ctx, orgapi.ApproveRole{CommandID: "customer-role", TenantID: tenant, ActorID: "org-officer",
		LegalEntityID: "LE", PartyID: "party-s", ExpectedRevision: 1, RoleCode: "CUSTOMER", ValidFrom: at, ValidUntil: at.Add(30 * 24 * time.Hour),
		EvidenceRef: "customer-contract", OccurredAt: at}); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= n; i++ {
		q, o, ob, sh := fmt.Sprintf("Q-%d", i), fmt.Sprintf("O-%d", i), fmt.Sprintf("OB-%d", i), fmt.Sprintf("SH-%d", i)
		step := at.Add(time.Duration(i) * time.Minute)
		if _, err := rateModule.CreateQuote(ctx, rateapi.CreateQuote{CommandID: "create-" + q, TenantID: tenant, ActorID: "sales-1", QuoteID: q,
			LegalEntityID: "LE", CustomerPartyID: "party-s", Currency: "USD", Lines: []rateapi.QuoteLine{{ChargeCode: "AIR_FREIGHT", Sell: usd(100_000), Cost: usd(50_000)}},
			Validity: kernel.ValidityInterval{From: at, Until: at.Add(14 * 24 * time.Hour)}, OccurredAt: step}); err != nil {
			t.Fatal(err)
		}
		if i == n {
			continue // the last quote stays priced: neither accepted nor ordered
		}
		if _, err := rateModule.AcceptQuote(ctx, rateapi.AcceptQuote{CommandID: "accept-" + q, TenantID: tenant, ActorID: "sales-1", QuoteID: q,
			ExpectedRevision: 1, EvidenceKind: rateapi.EvidenceSignedDocument, EvidenceRef: "signed-" + q, OccurredAt: step.Add(time.Second)}); err != nil {
			t.Fatal(err)
		}
		if _, err := comModule.RecordCustomerOrder(ctx, comapi.RecordCustomerOrder{CommandID: "record-" + o, TenantID: tenant, ActorID: "sales-1",
			OrderID: o, QuoteID: q, CustomerPartyID: "party-s", OccurredAt: step.Add(2 * time.Second),
			Lines: []comapi.OrderLine{{Description: "Pallets", Packs: 5, PackageType: "PX", GrossWeight: kg(250)}}}); err != nil {
			t.Fatal(err)
		}
		if _, err := comModule.AllocateOrderToObligation(ctx, comapi.AllocateOrderToObligation{CommandID: "allocate-" + ob, TenantID: tenant,
			ActorID: "planner-1", OrderID: o, ExpectedRevision: 1, LineNo: 1, ObligationID: ob, Packs: 5, GrossWeight: kg(250), OccurredAt: step.Add(3 * time.Second)}); err != nil {
			t.Fatal(err)
		}
		if _, err := comModule.ReserveObligationForFulfillment(ctx, comapi.ReserveObligationForFulfillment{CommandID: "reserve-" + ob, TenantID: tenant,
			ActorID: "fulfilment", ObligationID: ob, ObligationVersion: 1, ShipmentID: sh, OccurredAt: step.Add(4 * time.Second)}); err != nil {
			t.Fatal(err)
		}
		if _, err := fulModule.CreateShipmentFromObligation(ctx, fulapi.CreateShipmentFromObligation{CommandID: "create-" + sh, TenantID: tenant,
			ActorID: "planner-1", ShipmentID: sh, ObligationID: ob, ObligationVersion: 1, OccurredAt: step.Add(5 * time.Second)}); err != nil {
			t.Fatal(err)
		}
	}
}

// V2.181 (验收标准_阶段11_界面.md 十二 1, 10): on Postgres, the quote, order and shipment lists answer a tenant's own, the
// newest first, a page at a time (Next leads to the rest, each item once), narrowed by status, customer and the start of
// the id; another tenant's never show; a bad status or page size is refused.
func TestTheQuoteOrderAndShipmentListsOnPostgres(t *testing.T) {
	ctx := context.Background()
	m := openListModules(t, openPlatform(t))
	rateModule, comModule, fulModule, at := m.rate, m.com, m.ful, m.at
	a, b := uniqueTenant("cargo-lists-a-"), uniqueTenant("cargo-lists-b-")
	m.seed(t, a, 4) // Q-1..Q-4 (Q-4 priced), O-1..O-3, SH-1..SH-3
	m.seed(t, b, 1) // Q-1 only, in another tenant

	// every page of a list, by Next; each id once, the newest first
	quotes := func(q rateapi.ListQuotes) []string {
		t.Helper()
		var out []string
		for {
			page, err := rateModule.ListQuotes(ctx, q)
			if err != nil {
				t.Fatal(err)
			}
			for _, i := range page.Items {
				out = append(out, i.QuoteID)
			}
			if page.Next == "" {
				return out
			}
			q.After = page.Next
		}
	}
	if got := quotes(rateapi.ListQuotes{TenantID: a, Limit: 3}); !slices.Equal(got, []string{"Q-4", "Q-3", "Q-2", "Q-1"}) {
		t.Errorf("tenant a's quotes, newest first, in pages of 3: %v", got)
	}
	if got := quotes(rateapi.ListQuotes{TenantID: a, Status: "PRICED"}); !slices.Equal(got, []string{"Q-4"}) {
		t.Errorf("the priced quote: %v", got)
	}
	if got := quotes(rateapi.ListQuotes{TenantID: b}); !slices.Equal(got, []string{"Q-1"}) {
		t.Errorf("tenant b sees its own only: %v", got)
	}
	var orders []string
	for q := (comapi.ListOrders{TenantID: a, Limit: 2}); ; {
		page, err := comModule.ListOrders(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		for _, i := range page.Items {
			orders = append(orders, i.OrderID+":"+i.Status)
		}
		if page.Next == "" {
			break
		}
		q.After = page.Next
	}
	if !slices.Equal(orders, []string{"O-3:ALLOCATED", "O-2:ALLOCATED", "O-1:ALLOCATED"}) {
		t.Errorf("tenant a's orders, in pages of 2: %v", orders)
	}
	if page, err := comModule.ListOrders(ctx, comapi.ListOrders{TenantID: a, IDStartsWith: "O-2", CustomerPartyID: "party-s"}); err != nil || len(page.Items) != 1 || page.Items[0].OrderID != "O-2" {
		t.Errorf("an order by the start of its id and its customer: %+v %v", page, err)
	}
	if page, err := comModule.ListOrders(ctx, comapi.ListOrders{TenantID: b}); err != nil || len(page.Items) != 0 {
		t.Errorf("tenant b has no orders: %+v %v", page, err)
	}
	if page, err := comModule.ListOrders(ctx, comapi.ListOrders{TenantID: a, RecordedFrom: at.Add(2 * time.Minute), RecordedUntil: at.Add(3 * time.Minute)}); err != nil ||
		len(page.Items) != 1 || page.Items[0].OrderID != "O-2" {
		t.Errorf("the orders recorded in a time range: %+v %v", page, err)
	}
	departs := at.Add(72 * time.Hour)
	if _, err := fulModule.AmendShipmentPlan(ctx, fulapi.AmendShipmentPlan{CommandID: "plan-SH-2", TenantID: a, ActorID: "planner-1", ShipmentID: "SH-2",
		ExpectedRevision: 1, TransportMode: fulapi.ModeAir, Origin: iataCode("PVG"), Destination: iataCode("FRA"),
		DepartureWindow: kernel.ValidityInterval{From: departs, Until: departs.Add(24 * time.Hour)}, Reason: "flight booked", OccurredAt: at.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	shipments := func(q fulapi.ListShipments) []string {
		t.Helper()
		q.TenantID = a
		page, err := fulModule.ListShipments(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, i := range page.Items {
			out = append(out, i.ShipmentID)
		}
		return out
	}
	for name, c := range map[string]struct {
		q    fulapi.ListShipments
		want []string
	}{
		"by order":                          {fulapi.ListShipments{OrderID: "O-3"}, []string{"SH-3"}},
		"by origin and destination":         {fulapi.ListShipments{Origin: "cnpvg", Destination: "DEFRA"}, []string{"SH-2"}},
		"by a window the departure meets":   {fulapi.ListShipments{DepartsFrom: departs.Add(12 * time.Hour), DepartsUntil: departs.Add(48 * time.Hour)}, []string{"SH-2"}},
		"by a window the departure misses":  {fulapi.ListShipments{DepartsFrom: departs.Add(24 * time.Hour)}, nil},
		"by status, customer and the id":    {fulapi.ListShipments{Status: "DRAFT", CustomerPartyID: "party-s", IDStartsWith: "SH-1"}, []string{"SH-1"}},
		"an id prefix with a LIKE wildcard": {fulapi.ListShipments{IDStartsWith: "SH_"}, nil},
	} {
		if got := shipments(c.q); !slices.Equal(got, c.want) {
			t.Errorf("shipments %s: %v, want %v", name, got, c.want)
		}
	}
	ships, err := fulModule.ListShipments(ctx, fulapi.ListShipments{TenantID: a})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, s := range ships.Items {
		ids = append(ids, s.ShipmentID)
		if s.PlanVersion < 1 || s.Packs != 5 || s.CustomerPartyID != "party-s" || s.Status != "DRAFT" {
			t.Errorf("a shipment's row with its plan: %+v", s)
		}
	}
	if !slices.Equal(ids, []string{"SH-3", "SH-2", "SH-1"}) || ships.Next != "" {
		t.Errorf("tenant a's shipments: %v next %q", ids, ships.Next)
	}
	for _, bad := range []error{
		func() error {
			_, err := rateModule.ListQuotes(ctx, rateapi.ListQuotes{TenantID: a, Status: "SIGNED"})
			return err
		}(),
		func() error {
			_, err := comModule.ListOrders(ctx, comapi.ListOrders{TenantID: a, Limit: 201})
			return err
		}(),
		func() error {
			_, err := fulModule.ListShipments(ctx, fulapi.ListShipments{TenantID: a, Status: "SAILED"})
			return err
		}(),
	} {
		if !errors.Is(bad, rateapi.ErrRejected) && !errors.Is(bad, comapi.ErrRejected) && !errors.Is(bad, fulapi.ErrRejected) {
			t.Errorf("a bad status or page size: %v", bad)
		}
	}
}

// V2.181 (十二 1, 10): over HTTP, each list needs its context's read permission (403 without it), answers {items, next}
// in the contract's names, and refuses a bad parameter.
func TestTheListRoutesOnPostgres(t *testing.T) {
	p := openPlatform(t)
	cfg := APIConfig{TokenKey: []byte("api-test-key-of-thirty-two-bytes!!"), TokenIssuer: "idp-cargo-test", TokenAudience: "idp-cargo-api",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), MarginFloorBP: 2000}
	h, err := p.API(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	c := apiClient{t: t, srv: srv}
	tenant := uniqueTenant("cargo-api-lists-")
	openListModules(t, p).seed(t, tenant, 3)
	mint := func(perms ...string) string {
		t.Helper()
		token, err := MintDevToken(cfg, tenant, "clerk-1", perms, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	reader, none := mint("rate:Read", "com:Read", "ful:Read"), mint("org:Read")
	for _, l := range []struct{ path, id, first string }{
		{"/v1/quotes", "quote_id", "Q-3"},
		{"/v1/orders", "order_id", "O-2"},
		{"/v1/shipments", "shipment_id", "SH-2"},
	} {
		c.expect(l.path+" without the read permission", c.do("GET", l.path, none, ""), 403, "FORBIDDEN")
		r := c.do("GET", l.path+"?limit=1", reader, "")
		items, _ := r.body["items"].([]any)
		if r.status != 200 || len(items) != 1 || r.body["next"] != l.first {
			t.Fatalf("%s?limit=1: %d %v", l.path, r.status, r.body)
		}
		if first, _ := items[0].(map[string]any); first[l.id] != l.first {
			t.Errorf("%s: the first item %v, want %s %s", l.path, first, l.id, l.first)
		}
		c.expect(l.path+" with a bad status", c.do("GET", l.path+"?status=NOPE", reader, ""), 422, "")
		c.expect(l.path+" with a page too long", c.do("GET", l.path+"?limit=500", reader, ""), 422, "")
		c.expect(l.path+" with a tenant", c.do("GET", l.path+"?tenant_id="+tenant, reader, ""), 400, "MALFORMED_REQUEST")
	}
	c.expect("orders in a range that ends before it starts", c.do("GET", "/v1/orders?recorded_from=2026-12-02T00:00:00Z&recorded_until=2026-12-01T00:00:00Z", reader, ""), 422, "")
	c.expect("shipments departing from a time of the wrong form", c.do("GET", "/v1/shipments?departs_from=tomorrow", reader, ""), 400, "MALFORMED_REQUEST")
}
