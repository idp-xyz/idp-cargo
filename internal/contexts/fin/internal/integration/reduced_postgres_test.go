//go:build integration

package integration

import (
	"errors"
	"testing"

	"go.idp.xyz/idp-cargo/internal/contexts/fin/api"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
)

// V2.113 on PostgreSQL: the world of the former share (CNY 1,000.00 by CHARGEABLE over SH-A 300 kg, SH-B 200 kg and
// SH-C 150 kg: 461.54 / 307.69 / 230.77), but the airline offloads 1 of SH-C's 3 cartons and PHY cuts SH-C to the 2
// that flew (100 kg; ops-7). The part of SH-C's share that left, 230.77 × 50 / 150 = 76.92, is pending finance's
// attribution; attributed as SH-C's re-routing loss, SH-C's job bears its new share and the loss, and the line's cost
// is conserved.
func TestThePartOfACutHouseIsAttributedOnPostgres(t *testing.T) {
	u := formerWorld(t)
	u.changeBasis(func(b *phyapi.PhysicalCostBasis) {
		b.Revision = 8
		b.Houses[2] = ownHouse(u.fixture, "SH-C", 2, 33, 400_000, 2, 100, 400_000)
		b.Houses[2].Reduced = &phyapi.HouseReduced{TakenBackPacks: 1, ReducedBy: "ops-7", ReducedAt: u.hours(5)}
	})
	if _, err := u.module.PreviewConsolCostApportionment(u.ctx, u.attributeCmd("no-attribution", "ops-2", 6)); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("a preview without the part's attribution: %v", err)
	}
	a := u.attribute("cut", 6, statementOf("C", 7_692, 0, ""))
	var sum int64
	var shareC int64
	for _, s := range a.Lines[0].Shares {
		sum += s.Amount.Minor
		if s.ShipmentID == "SH-C" {
			shareC = s.Amount.Minor
		}
	}
	if len(a.Lines[0].Attributions) != 1 || a.Lines[0].Attributions[0].ShipmentID != "SH-C" || a.Lines[0].Attributions[0].Loss.Minor != 7_692 ||
		sum+7_692 != 100_000 || shareC == 0 {
		t.Fatalf("the apportionment with the part attributed: %+v", a.Lines[0])
	}
	if c := u.jobProfit("JOB-C"); c.ReroutingLoss.Minor != 7_692 || c.PoolCost.Minor != shareC+7_692 {
		t.Fatalf("SH-C's job: %+v", c)
	}
}
