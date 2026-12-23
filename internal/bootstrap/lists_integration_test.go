//go:build integration

package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	comapi "go.idp.xyz/idp-cargo/internal/contexts/com/api"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	orgapi "go.idp.xyz/idp-cargo/internal/contexts/org/api"
	rateapi "go.idp.xyz/idp-cargo/internal/contexts/rate/api"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// V2.181 (验收标准_阶段11_界面.md 十二 1, 10): on Postgres, the quote, order and shipment lists answer a tenant's own, the
// newest first, a page at a time (Next leads to the rest, each item once), narrowed by status, customer and the start of
// the id; another tenant's never show; a bad status or page size is refused.
func TestTheQuoteOrderAndShipmentListsOnPostgres(t *testing.T) {
	ctx := context.Background()
	platform := openPlatform(t)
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
	at := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Microsecond)
	kg := func(n int64) kernel.Quantity { return kernel.Quantity{Unit: "KGM", Amount: n} }
	seed := func(tenant string, n int) {
		seedORG(t, platform, tenant, "party-s")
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
	a, b := uniqueTenant("cargo-lists-a-"), uniqueTenant("cargo-lists-b-")
	seed(a, 4) // Q-1..Q-4 (Q-4 priced), O-1..O-3, SH-1..SH-3
	seed(b, 1) // Q-1 only, in another tenant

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
	ships, err := fulModule.ListShipments(ctx, fulapi.ListShipments{TenantID: a})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, s := range ships.Items {
		ids = append(ids, s.ShipmentID)
		if s.PlanVersion < 1 || s.Packs != 5 || s.CustomerPartyID != "party-s" {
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
