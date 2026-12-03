//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// V2.123, stage 5: the booking's load plan confirmation on PostgreSQL.

// planStub answers what the load plan reads of BOOK and FUL: BK-1 in force, the consolidation's only booking, 6,000 kg
// and 2 PMCs unless a test says otherwise; links as a test sets them.
type planStub struct {
	mu       sync.Mutex
	capacity api.BookingCapacity
	links    map[string]api.HouseLink
}

func newPlanStub() *planStub {
	return &planStub{capacity: api.BookingCapacity{InForce: true, Bookings: 1, CapacityVersion: 1, Weights: []kernel.Quantity{kgm(6000)},
		ULDs: map[string]int64{"PMC": 2}}, links: map[string]api.HouseLink{}}
}

func (s *planStub) set(f func(c *api.BookingCapacity, links map[string]api.HouseLink)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f(&s.capacity, s.links)
}

func (s *planStub) ResolveBookingCapacity(_ context.Context, q api.ResolveBookingCapacity) (api.BookingCapacity, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.capacity
	c.BookingID = q.BookingID
	c.InForce = c.InForce && q.BookingID == "BK-1"
	return c, nil
}

func (s *planStub) ResolveHouseLinks(_ context.Context, q api.ResolveHouseLinks) ([]api.HouseLink, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []api.HouseLink
	for _, id := range q.ShipmentIDs {
		if l, ok := s.links[id]; ok {
			out = append(out, l)
		}
	}
	return out, nil
}

// twoULDs is buildUpDay with SH-2's 6 cartons on the second PMC, both PMCs weighed at 425 kg and completed: 300 kg of
// cargo each, 600 kg in all (revisions 7).
func twoULDs(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	f := buildUpDay(t, 0)
	f.openBuildUp(t, "X-B2", 2, "L-2")
	for i, x := range []string{"X-B1", "X-B2"} {
		f.readyULD(t, x, fmt.Sprintf("PMC1234%dMU", 5+i), 425)
		ok(t, 7)(f.module.CompleteBuildUp(ctx, f.completeULD("complete-"+x, x, 6)))
	}
	return f
}

func (f *fixture) loadPlan(t *testing.T) api.BookingLoadPlan {
	t.Helper()
	p, err := f.module.GetBookingLoadPlan(context.Background(), api.GetBookingLoadPlan{TenantID: f.tenant, ConsolidationID: "C-1", BookingID: "BK-1"})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func (f *fixture) confirmPlan(command string, at time.Time) api.ConfirmBookingLoadPlan {
	return api.ConfirmBookingLoadPlan{CommandID: command, TenantID: f.tenant, ActorID: "ops-1", ConsolidationID: "C-1", BookingID: "BK-1", OccurredAt: at}
}

// TestTheBookingsLoadPlanOnPostgres: the two PMCs carry 600 kg against a booking of 550 kg: blocked, 50 kg over, and
// the confirmation refused. Confirmed at 600 kg; the view shows it holds; the second PMC reworked, it no longer holds.
func TestTheBookingsLoadPlanOnPostgres(t *testing.T) {
	ctx := context.Background()
	f := twoULDs(t)
	at := f.at.Add(5 * time.Hour)
	f.plans.set(func(c *api.BookingCapacity, _ map[string]api.HouseLink) { c.Weights = []kernel.Quantity{kgm(550)} })
	p := f.loadPlan(t)
	if p.Confirmable || p.OccupancyGrams != 600_000 || p.ULDGrams != 600_000 || len(p.ULDs) != 2 || len(p.Houses) != 2 || p.Latest != nil ||
		!strings.Contains(strings.Join(p.Blocks, "; "), "the booking's cargo takes 600 kg against the 550 kg it confirms: 50 kg over") {
		t.Fatalf("over the allowance: %+v", p)
	}
	if _, err := f.module.ConfirmBookingLoadPlan(ctx, f.confirmPlan("confirm-over", at)); !errors.Is(err, api.ErrRejected) ||
		!strings.Contains(err.Error(), "PHY_LOAD_PLAN_BLOCKED") {
		t.Fatalf("confirmed over the allowance: %v", err)
	}
	f.plans.set(func(c *api.BookingCapacity, _ map[string]api.HouseLink) { c.Weights = []kernel.Quantity{kgm(600)} })
	cmd := f.confirmPlan("confirm-1", at)
	r, err := f.module.ConfirmBookingLoadPlan(ctx, cmd)
	if err != nil || r.ItemNo != 1 {
		t.Fatalf("confirmed: %+v %v", r, err)
	}
	if again, err := f.module.ConfirmBookingLoadPlan(ctx, cmd); err != nil || again != r {
		t.Fatalf("replay: %+v %v", again, err)
	}
	p = f.loadPlan(t)
	if l := p.Latest; !p.Holds || l == nil || l.No != 1 || len(l.ULDs) != 2 || l.ULDs[0].CargoKg != 300 || len(l.Houses) != 2 || l.Houses[1].ULDPacks != 6 ||
		l.Basis != p.Basis || l.EnteredAt.IsZero() {
		t.Fatalf("the confirmation read back: %+v", p)
	}
	if n := f.outboxCount(t, api.LoadPlanConfirmed); n != 1 {
		t.Fatalf("the confirmation published %d times", n)
	}
	ok(t, 8)(f.module.ReopenBuildUp(ctx, api.ReopenBuildUp{CommandID: "reopen-2", TenantID: f.tenant, ActorID: "sup-1", ExecutionID: "X-B2",
		ExpectedRevision: 7, Reason: "a carton is wet", OccurredAt: at}))
	if p = f.loadPlan(t); p.Holds || p.Confirmable || !strings.Contains(strings.Join(p.Blocks, "; "), "the ULD of unit 2 holds cargo and is not completed") {
		t.Fatalf("after a rework: %+v", p)
	}
	if _, err := f.module.ConfirmBookingLoadPlan(ctx, f.confirmPlan("confirm-2", at)); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("confirmed with a ULD reworked: %v", err)
	}
}

// TestALoadOntoAULDOfAnotherBooking (八.3a 4): SH-2 is linked to BK-2; its lot is refused on the PMC planned against BK-1.
// Linked to BK-1, it loads.
func TestALoadOntoAULDOfAnotherBooking(t *testing.T) {
	ctx := context.Background()
	f := buildUpDay(t, 0)
	f.openBuildUp(t, "X-B2", 2, "")
	f.plans.set(func(_ *api.BookingCapacity, links map[string]api.HouseLink) {
		links["SH-2"] = api.HouseLink{ShipmentID: "SH-2", BookingID: "BK-2", Line: 1, LinkNo: 1}
	})
	if _, err := f.module.RecordCargoLoaded(ctx, f.load("load-x-b2", "X-B2", 2, "L-2", 6, f.at.Add(at4h))); !errors.Is(err, api.ErrRejected) ||
		!strings.Contains(err.Error(), "PHY_ULD_BOOKING") {
		t.Fatalf("another booking's house onto the PMC: %v", err)
	}
	f.plans.set(func(_ *api.BookingCapacity, links map[string]api.HouseLink) {
		links["SH-2"] = api.HouseLink{ShipmentID: "SH-2", BookingID: "BK-1", Line: 1, LinkNo: 2}
	})
	ok(t, 3)(f.module.RecordCargoLoaded(ctx, f.load("load-x-b2-again", "X-B2", 2, "L-2", 6, f.at.Add(at4h))))
}

// TestLoadPlanDatabaseRules writes confirmations past PHY on the application role, each refused by its rule, and one
// as PHY writes it.
func TestLoadPlanDatabaseRules(t *testing.T) {
	ctx := context.Background()
	f := twoULDs(t)
	f.create(t, "C-2")
	f.tender(t, "X-T", "C-1", f.at.Add(at4h))
	basis := strings.Repeat("a", 64)
	header := func(consolidation, booking string, no int, allowance, uld, pieces int64, at string) string {
		return fmt.Sprintf(`INSERT INTO cargo_phy.load_plan_confirmation (tenant_id,consolidation_id,booking_id,confirmation_no,capacity_version,allowance_g,
          uld_g,loose_g,pieces,basis,confirmed_by,confirmed_at,entered_at) VALUES ($1,'%s','%s',%d,1,%d,%d,0,%d,'%s','ops-1',%s,now())`,
			consolidation, booking, no, allowance, uld, pieces, basis, at)
	}
	good := header("C-1", "BK-1", 1, 600_000, 600_000, 12, "now()")
	uld := func(booking, execution string, completion int, cargo int64) string {
		return fmt.Sprintf(`INSERT INTO cargo_phy.load_plan_confirmation_uld (tenant_id,consolidation_id,booking_id,confirmation_no,execution_id,completion_no,
          cargo_kg) VALUES ($1,'C-1','%s',1,'%s',%d,%d)`, booking, execution, completion, cargo)
	}
	house := func(shipment string, entry int, planned, onULDs, loose int64) string {
		return fmt.Sprintf(`INSERT INTO cargo_phy.load_plan_confirmation_house (tenant_id,consolidation_id,booking_id,confirmation_no,shipment_id,entry_no,
          link_no,planned_packs,uld_packs,loose_packs,loose_g) VALUES ($1,'C-1','BK-1',1,'%s',%d,0,%d,%d,%d,0)`, shipment, entry, planned, onULDs, loose)
	}
	asPHY := []string{good, uld("BK-1", "X-B1", 1, 300), uld("BK-1", "X-B2", 1, 300), house("SH-1", 1, 6, 6, 0), house("SH-2", 1, 6, 6, 0)}
	run := func(stmts ...string) error {
		return f.within(t, func(ctx context.Context, e bentopg.Executor) error {
			for _, s := range stmts {
				if _, err := e.Exec(ctx, s, f.tenant); err != nil {
					return err
				}
			}
			return nil
		})
	}
	refused := func(err error) string {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			return strings.TrimSpace(pgErr.Code+" "+pgErr.ConstraintName) + ": " + pgErr.Message
		}
		if err != nil {
			return "not a database refusal: " + err.Error()
		}
		return ""
	}
	matches := func(got, want string) bool {
		code, _, _ := strings.Cut(got, ": ")
		for _, w := range strings.Split(want, "|") {
			head, words, said := strings.Cut(w, ": ")
			if code == w || said && code == head && strings.Contains(got, words) || !strings.Contains(w, " ") && strings.HasPrefix(got, w) {
				return true
			}
		}
		return false
	}
	before := "'" + f.at.Add(time.Hour).Format(time.RFC3339Nano) + "'"
	for name, tc := range map[string]struct {
		stmts []string
		want  string
	}{
		"a confirmation of an OPEN consolidation":        {[]string{header("C-2", "BK-1", 1, 600_000, 0, 0, "now()")}, "23514 load_plan_confirmation_rules"},
		"a confirmation numbered 2 first":                {[]string{header("C-1", "BK-1", 2, 600_000, 600_000, 12, "now()")}, "23514 load_plan_confirmation_rules"},
		"a confirmation dated before the latest version": {[]string{header("C-1", "BK-1", 1, 600_000, 600_000, 12, before)}, "23514 load_plan_confirmation_rules"},
		"a confirmation over its allowance":              {[]string{header("C-1", "BK-1", 1, 500_000, 600_000, 12, "now()")}, "23514 load_plan_confirmation_allowance"},
		"a ULD row without its header":                   {[]string{uld("BK-1", "X-B1", 1, 300)}, "23514 load_plan_confirmation_uld_rules"},
		"a ULD row of another cargo weight":              {[]string{good, uld("BK-1", "X-B1", 1, 299)}, "23514 load_plan_confirmation_uld_rules"},
		"a ULD row of a tender":                          {[]string{good, uld("BK-1", "X-B1", 1, 300), `INSERT INTO cargo_phy.load_plan_confirmation_uld (tenant_id,consolidation_id,booking_id,confirmation_no,execution_id,completion_no,cargo_kg) SELECT $1,'C-1','BK-1',1,execution_id,1,300 FROM cargo_phy.load_execution WHERE tenant_id=$1 AND kind='TENDER' LIMIT 1`}, "23514 load_plan_confirmation_uld_rules|23503"},
		"a ULD row of a unit of another booking":         {[]string{header("C-1", "BK-2", 1, 600_000, 300_000, 6, "now()"), uld("BK-2", "X-B1", 1, 300)}, "23514 load_plan_confirmation_uld_rules"},
		"a house row of another entry":                   {[]string{good, house("SH-1", 2, 6, 6, 0)}, "23514 load_plan_confirmation_house_rules"},
		"a house row of other planned packs":             {[]string{good, house("SH-1", 1, 5, 5, 0)}, "23514 load_plan_confirmation_house_rules"},
		"a house row with packs said loose":              {[]string{good, house("SH-1", 1, 6, 5, 1)}, "23514 load_plan_confirmation_house_loose|23514 load_plan_confirmation_house_rules"},
		"a confirmation whose ULDs do not add up":        {[]string{good, uld("BK-1", "X-B1", 1, 300), house("SH-1", 1, 6, 6, 0), house("SH-2", 1, 6, 6, 0)}, "23514 load_plan_confirmation_rows: ULD weight"},
		"a confirmation whose pieces do not add up":      {[]string{header("C-1", "BK-1", 1, 600_000, 600_000, 11, "now()"), asPHY[1], asPHY[2], asPHY[3], asPHY[4]}, "23514 load_plan_confirmation_rows: pieces"},
		"a ULD holding a house not counted":              {[]string{header("C-1", "BK-1", 1, 600_000, 600_000, 6, "now()"), asPHY[1], asPHY[2], asPHY[3]}, "23514 load_plan_confirmation_rows: holds a house it does not"},
		"houses on a ULD not counted":                    {[]string{header("C-1", "BK-1", 1, 600_000, 300_000, 12, "now()"), asPHY[1], asPHY[3], asPHY[4]}, "23514 load_plan_confirmation_rows: ULDs it does not count"},
		"another tenant's confirmation":                  {[]string{strings.Replace(good, "($1,", "($1 || '-x',", 1)}, "42501|23503|23514"},
	} {
		if got := refused(run(tc.stmts...)); !matches(got, tc.want) {
			t.Errorf("%s: refused as %q, want %q", name, got, tc.want)
		}
	}
	if err := run(asPHY...); err != nil {
		t.Fatalf("a confirmation as PHY writes it: %v", err)
	}
	for name, stmt := range map[string]string{
		"a confirmation changed": `UPDATE cargo_phy.load_plan_confirmation SET allowance_g=1 WHERE tenant_id=$1`,
		"a ULD row deleted":      `DELETE FROM cargo_phy.load_plan_confirmation_uld WHERE tenant_id=$1`,
		"a house row changed":    `UPDATE cargo_phy.load_plan_confirmation_house SET loose_g=1 WHERE tenant_id=$1`,
		"a confirmation deleted": `DELETE FROM cargo_phy.load_plan_confirmation WHERE tenant_id=$1`,
	} {
		if got := refused(run(stmt)); !matches(got, "42501|23001") {
			t.Errorf("%s: refused as %q", name, got)
		}
	}
	// PHY reads the one written past it, and sees it does not hold: its basis is not the facts'
	if p := f.loadPlan(t); p.Latest == nil || p.Latest.No != 1 || p.Holds {
		t.Fatalf("the confirmation written past PHY: %+v", p)
	}
	// a carton of SH-2 comes off the second PMC: a house with a pack not placed is not confirmed
	at := f.at.Add(5 * time.Hour)
	ok(t, 8)(f.module.ReopenBuildUp(ctx, api.ReopenBuildUp{CommandID: "reopen-2", TenantID: f.tenant, ActorID: "sup-1", ExecutionID: "X-B2",
		ExpectedRevision: 7, Reason: "a carton is wet", OccurredAt: at}))
	ok(t, 9)(f.module.RecordCargoUnloaded(ctx, api.RecordCargoUnloaded{CommandID: "unload-2", TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-B2",
		ExpectedRevision: 8, LineNo: 1, Packs: 1, Reason: "OFFLOADED_BY_FORWARDER", GrossWeight: kgm(50), Evidence: evidence("unload-2", at), OccurredAt: at}))
	second := func(s string) string { return strings.Replace(s, "'BK-1',1,", "'BK-1',2,", 1) }
	pending := []string{header("C-1", "BK-1", 2, 600_000, 300_000, 12, "now()"), second(uld("BK-1", "X-B1", 1, 300)), second(house("SH-1", 1, 6, 6, 0)),
		second(house("SH-2", 1, 6, 5, 0))}
	if got := refused(run(pending...)); !matches(got, "23514 load_plan_confirmation_house_placed") {
		t.Errorf("a house with a pack not placed: refused as %q", got)
	}
}
