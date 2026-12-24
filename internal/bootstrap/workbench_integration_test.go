//go:build integration

package bootstrap

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	seamodule "go.idp.xyz/idp-cargo/internal/contexts/sea"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// The consolidation workbench and the to-do list (V2.116) on the one-step day: the carrier cuts BK-1 to 300 kg and 6
// pieces and then delays its flight beyond the houses' windows (both followed in one step), and a change of SH-B to C-3
// stops at PHY's first step. C-1's workbench shows SH-A and SH-B with their HAWBs, BK-1 at its third capacity version, the
// capacity 300 kg and 6 pieces short, and the to-dos: the stopped operation, the two dates awaiting the customers and
// the capacity short, which the list filters by role, module and shipment. A person who may read only PHY and FUL sees
// the rest left out.
func TestTheWorkbenchAndTheToDosWithEveryContext(t *testing.T) {
	d := newOneStepDay(t, "workbench")
	ctx := d.ctx
	kg := kernel.Quantity{Unit: "KGM", Amount: 300}
	change := func(id, reason string, etd time.Time, h int) {
		t.Helper()
		o, err := d.runner().FollowBookingChange(d.ops, FollowBookingChangeInOneStep{CommandID: id, TenantID: d.tenant, ActorID: "ops-1", BookingID: "BK-1",
			Reason: reason, Answer: bookapi.Answer{Channel: bookapi.ChannelEmail, Evidence: bookapi.Evidence{SHA256: strings.Repeat("5c", 32), StorageID: "mail/" + id + ".eml",
				MediaType: "message/rfc822", CapturedAt: d.hours(h)}},
			Lines: []bookapi.CapacityLine{{Capacity: bookapi.Capacity{Pieces: 6, GrossWeight: kg}, Legs: []bookapi.ConfirmedLeg{{Loading: iataCode("PVG"),
				Discharge: iataCode("JFK"), Flight: "MU587", ETD: etd, ETA: etd.Add(14 * time.Hour)}}}}, OccurredAt: d.hours(h)})
		if err != nil || o.State != fulapi.OperationDone {
			t.Fatalf("%s: %v %s", id, err, steps(o))
		}
	}
	change("OP-CUT", bookapi.CapacityCarrierReduced, d.departs.Add(6*time.Hour), 14)
	change("OP-DELAY", bookapi.CapacityScheduleChange, d.departs.Add(60*time.Hour), 15)
	if o, err := d.change("OP-MOVE-B", "SH-B", "C-1", "C-3", 16); err != nil || o.State != fulapi.OperationStopped || o.NextStep != 1 {
		t.Fatalf("SH-B to C-3: %v %s", err, steps(o))
	}

	seaModule := d.modules.SEA.(*seamodule.Module)
	finModule, err := d.platform.FIN(d.contexts.org, d.contexts.rate, d.ful, &DocumentSnapshots{}, d.phy, allowAll{})
	if err != nil {
		t.Fatal(err)
	}
	docModule, err := d.platform.DOC(d.air, seaModule, d.com, d.contexts.org, finModule, allowAll{})
	if err != nil {
		t.Fatal(err)
	}
	w, err := NewWorkbench(d.phy, d.ful, d.book, d.air, seaModule, docModule, finModule)
	if err != nil {
		t.Fatal(err)
	}
	reader := identity.WithPrincipal(ctx, identity.Principal{TenantID: d.tenant, ActorID: "ops-1", Permissions: []string{"phy:*", "ful:*", "air:*", "sea:*",
		"book:*", "doc:Read", "fin:ReadProfit"}})
	bench, err := w.GetConsolidationWorkbench(reader, GetConsolidationWorkbench{TenantID: d.tenant, ActorID: "ops-1", ConsolidationID: "C-1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(bench.Houses) != 2 || len(bench.Houses[0].HouseBills) != 1 || len(bench.Houses[1].HouseBills) != 1 || bench.Houses[0].PlannedPacks != 6 ||
		!bench.Houses[0].AwaitingCustomer || bench.Houses[0].BookingID != "BK-1" {
		t.Fatalf("C-1's houses: %+v", bench.Houses)
	}
	if len(bench.Bookings) != 1 || bench.Bookings[0].CapacityVersion != 3 || bench.Capacity.ShortGrossWeight.Amount != 300_000 || bench.Capacity.ShortPieces != 6 {
		t.Fatalf("C-1's capacity: %+v %+v", bench.Bookings, bench.Capacity)
	}
	if len(bench.Movements) != 1 || bench.Movements[0].MovementID != "AM-1" || bench.Movements[0].MasterBill != "781-12345675" || bench.Houses[0].HouseBills[0].MovementID != "AM-1" ||
		len(bench.Omitted) != 0 || len(bench.Unavailable) != 0 || bench.Capacity.Compared != ComparedPiecesAndWeight {
		t.Fatalf("C-1's movement: %+v, omitted %v, unavailable %v", bench.Movements, bench.Omitted, bench.Unavailable)
	}
	kinds := func(items []ToDo) []string {
		var out []string
		for _, i := range items {
			out = append(out, i.Module+":"+i.Kind+":"+i.ShipmentID)
		}
		slices.Sort(out)
		return out
	}
	if got := kinds(bench.ToDos); fmt.Sprint(got) != "[BOOK:CAPACITY_SHORT: FUL:DATE_CHANGE_AWAITING_CUSTOMER:SH-A FUL:DATE_CHANGE_AWAITING_CUSTOMER:SH-B FUL:ONE_STEP_STOPPED:SH-B]" {
		t.Fatalf("C-1's to-dos: %v", got)
	}
	list := func(q ListToDos) []string {
		t.Helper()
		q.TenantID, q.ActorID = d.tenant, "ops-1"
		l, err := w.ListToDos(reader, q)
		if err != nil {
			t.Fatal(err)
		}
		return kinds(l.Items)
	}
	for name, c := range map[string]struct {
		q    ListToDos
		want string
	}{
		"of SH-B, its consolidation found": {ListToDos{ShipmentID: "SH-B"}, "[BOOK:CAPACITY_SHORT: FUL:DATE_CHANGE_AWAITING_CUSTOMER:SH-B FUL:ONE_STEP_STOPPED:SH-B]"},
		"of FUL in C-1":                    {ListToDos{ConsolidationID: "C-1", Module: "FUL"}, "[FUL:DATE_CHANGE_AWAITING_CUSTOMER:SH-A FUL:DATE_CHANGE_AWAITING_CUSTOMER:SH-B FUL:ONE_STEP_STOPPED:SH-B]"},
		"for documentation in C-1":         {ListToDos{ConsolidationID: "C-1", Role: RoleDocs}, "[]"},
		"of the tenant":                    {ListToDos{}, "[FUL:DATE_CHANGE_AWAITING_CUSTOMER:SH-A FUL:DATE_CHANGE_AWAITING_CUSTOMER:SH-B FUL:ONE_STEP_STOPPED:SH-B]"},
	} {
		if got := list(c.q); fmt.Sprint(got) != c.want {
			t.Errorf("%s: %v, want %s", name, got, c.want)
		}
	}

	// a person who may read only PHY and FUL: the rest left out; without FUL, no workbench
	clerk := identity.WithPrincipal(ctx, identity.Principal{TenantID: d.tenant, ActorID: "clerk-1", Permissions: []string{"phy:Read", "ful:Read"}})
	if b, err := w.GetConsolidationWorkbench(clerk, GetConsolidationWorkbench{TenantID: d.tenant, ActorID: "clerk-1", ConsolidationID: "C-1"}); err != nil ||
		fmt.Sprint(b.Omitted) != "[AIR BOOK FIN DOC]" || len(b.Bookings) != 0 || len(b.Houses[0].HouseBills) != 0 || len(b.Movements) != 0 {
		t.Fatalf("the clerk's workbench: %v %+v", err, b)
	}
	stranger := identity.WithPrincipal(ctx, identity.Principal{TenantID: d.tenant, ActorID: "wh-9", Permissions: []string{"phy:Read"}})
	if _, err := w.GetConsolidationWorkbench(stranger, GetConsolidationWorkbench{TenantID: d.tenant, ActorID: "wh-9", ConsolidationID: "C-1"}); !errors.Is(err, fulapi.ErrUnauthorized) {
		t.Fatalf("without FUL's Read: %v", err)
	}
	_ = phyapi.StateOpen
}

// The workbench, the to-do list and the abandonment on behalf through cargo-api with tokens: ops-2, who did not ask for
// the stopped operation, may not abandon it with ful:*; lead-1, granted ful:AbandonOthersExecutionOperation by name,
// abandons it on ops-1's behalf.
func TestTheWorkbenchAndAnAbandonmentOnBehalfThroughTheAPI(t *testing.T) {
	d := newOneStepDay(t, "workbench-api")
	if o, err := d.change("OP-MOVE-B", "SH-B", "C-1", "C-3", 16); err != nil || o.State != fulapi.OperationStopped {
		t.Fatalf("SH-B to C-3: %v %s", err, steps(o))
	}
	cfg := APIConfig{TokenKey: []byte("api-test-key-of-thirty-two-bytes!!"), TokenIssuer: "idp-cargo-test", TokenAudience: "idp-cargo-api",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), MarginFloorBP: 2000}
	h, err := d.platform.API(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	c := apiClient{t: t, srv: srv}
	mint := func(actor string, perms ...string) string {
		t.Helper()
		token, err := MintDevToken(cfg, d.tenant, actor, perms, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}
	ops := mint("ops-1", Roles["ops"]...)
	other := mint("ops-2", Roles["ops"]...)
	lead := mint("lead-1", Roles["ops-supervisor"]...)
	bench := c.do("GET", "/v1/consolidations/C-1/workbench", ops, "")
	if houses, _ := bench.body["houses"].([]any); bench.status != 200 || len(houses) != 2 {
		t.Fatalf("the workbench: %d %v", bench.status, bench.body)
	}
	todos := c.do("GET", "/v1/to-dos?consolidation_id=C-1&role=ops", ops, "")
	if items, _ := todos.body["items"].([]any); todos.status != 200 || len(items) == 0 {
		t.Fatalf("the to-dos: %d %v", todos.status, todos.body)
	} else if i := slices.IndexFunc(items, func(x any) bool { return dig(x, "kind") == "ONE_STEP_STOPPED" }); i < 0 ||
		dig(items[i], "where") != "POST /v1/operations/OP-MOVE-B/resume by ops-1, or /abandon" { // V2.189
		t.Fatalf("the stopped operation's to-do: %v", items)
	}
	record := c.do("GET", "/v1/operations/OP-MOVE-B", ops, "")
	abandon := func(token, key string) apiResponse {
		return c.do("POST", "/v1/operations/OP-MOVE-B/abandon", token, `{"reason":"ops-1 is away; SH-B stays on C-1","occurred_at":"`+d.hours(17).Format(time.RFC3339)+`"}`,
			"Idempotency-Key", key, "If-Match", fmt.Sprintf(`"%v"`, record.body["revision"]))
	}
	c.expect("abandoned by another operator", abandon(other, "abandon-1"), 403, "FORBIDDEN")
	if done := abandon(lead, "abandon-2"); done.status != 200 {
		t.Fatalf("abandoned by the supervisor: %d %v", done.status, done.body)
	}
	if got := c.do("GET", "/v1/operations/OP-MOVE-B", ops, ""); got.body["state"] != fulapi.OperationAbandoned || got.body["abandoned_by"] != "lead-1" ||
		got.body["abandoned_on_behalf"] != true {
		t.Fatalf("the record: %v", got.body)
	}
}
