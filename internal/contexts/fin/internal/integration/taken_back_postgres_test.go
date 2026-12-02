//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"testing"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/fin/api"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// V2.113 on PostgreSQL: the world of the former share (CNY 1,000.00 by CHARGEABLE over SH-A 300 kg, SH-B 200 kg and
// SH-C 150 kg: 461.54 / 307.69 / 230.77), but the airline offloads 1 of SH-C's 3 cartons (50 kg) and ops-5 takes it back
// from the terminal. The part of SH-C's share for it, 230.77 × 50 / 150 = 76.92, is pending from then: SH-C's job and the
// consolidation count it apart (F6 standard), and a preview without its attribution is refused. Attributed as SH-C's
// re-routing loss, the remainder 923.08 is divided over the cargo as it is (SH-C at 100 kg): SH-A and SH-B bear what they
// did, SH-C 153.85 and the loss, and the share records what it saw of the take-back.
func TestThePartForPiecesTakenBackIsAttributedOnPostgres(t *testing.T) {
	u := formerWorld(t)
	u.changeBasis(func(b *phyapi.PhysicalCostBasis) {
		b.Houses[2] = ownHouse(u.fixture, "SH-C", 3, 150, 600_000, 2, 100, 400_000)
		b.Houses[2].TakenBack = &phyapi.HouseTakenBack{Packs: 1, GrossWeight: kernel.Quantity{Unit: "GRM", Amount: 50_000},
			Volume: kernel.Quantity{Unit: "CMQ", Amount: 200_000}, TakenBy: []string{"ops-5"}, LastAt: u.hours(5)}
	})
	if c := u.jobProfit("JOB-C"); c.PoolCost.Minor != 15_385 || c.FormerSharesPending.Minor != 7_692 || len(c.FormerShares) != 1 || c.FormerShares[0].Amount.Minor != 7_692 {
		t.Fatalf("SH-C's job before the attribution: %+v", c)
	}
	e, err := u.module.GetConsolProfit(u.ctx, api.GetConsolProfit{TenantID: u.tenant, ConsolidationID: "CONSOL-U"})
	if err != nil || e.FormerSharesPending.Minor != 7_692 || e.Apportioned.Minor != 92_308 {
		t.Fatalf("the consolidation before the attribution: %v %+v", err, e)
	}
	if _, err := u.module.PreviewConsolCostApportionment(u.ctx, u.attributeCmd("no-attribution", "ops-2", 6)); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("a preview without the part's attribution: %v", err)
	}
	a := u.attribute("taken-back", 6, statementOf("C", 7_692, 0, ""))
	var amounts []int64
	for _, s := range a.Lines[0].Shares {
		amounts = append(amounts, s.Amount.Minor)
	}
	if fmt.Sprint(amounts) != "[46154 30769 15385]" || len(a.Lines[0].Attributions) != 1 || a.Lines[0].Attributions[0].Loss.Minor != 7_692 {
		t.Fatalf("the apportionment with the part attributed: %v %+v", amounts, a.Lines[0].Attributions)
	}
	if c := u.jobProfit("JOB-C"); c.ReroutingLoss.Minor != 7_692 || c.PoolCost.Minor != 23_077 || c.FormerSharesPending.Minor != 0 {
		t.Fatalf("SH-C's job after the attribution: %+v", c)
	}
	var seen int64
	if err := u.fixture.within(t, func(ctx context.Context, e bentopg.Executor) error {
		return e.QueryRow(ctx, `SELECT taken_back FROM cargo_fin.pool_apportionment_share WHERE tenant_id=$1 AND pool_id='P-U' AND shipment_id='SH-C'
            ORDER BY apportionment_no DESC LIMIT 1`, u.tenant).Scan(&seen)
	}); err != nil || seen != 50_000 {
		t.Fatalf("what SH-C's share saw: %v %d", err, seen)
	}

	// past FIN, as the application role writes: what a share saw is never below nothing, and only under the methods that
	// measure the pieces (W/M is the sea's); the control is accepted
	share := func(no, share int, shipment, job, unit string, amount, takenBack int64) string {
		return fmt.Sprintf(`INSERT INTO cargo_fin.pool_apportionment_share (tenant_id,pool_id,apportionment_no,line_no,share_no,shipment_id,job_id,used,quantity,unit,amount_minor,
            local_minor,taken_back) VALUES ($1,'P-U',%d,1,%d,'%s','%s',true,1,'%s',%d,%d,%d)`, no, share, shipment, job, unit, amount, amount, takenBack)
	}
	conserving := func(unit string, takenBack int64) string {
		return rawJoin(rawBump, rawApportionment(3), rawLine(3, "CHARGEABLE", 0, 0), share(3, 1, "SH-A", "JOB-A", unit, 60_000, takenBack),
			share(3, 2, "SH-B", "JOB-B", unit, 40_000, 0))
	}
	for name, sql := range map[string]string{"below nothing": conserving("GRM", -1), "under W/M": conserving("MWM", 5)} {
		if state, constraint := sqlState(u.rawRun(sql)); state != "23514" || constraint != "pool_apportionment_share_taken_back" {
			t.Errorf("%s: state %s, constraint %s", name, state, constraint)
		}
	}
	if err := u.rawRun(conserving("GRM", 5)); err != nil {
		t.Fatalf("the control: %v", err)
	}
}
