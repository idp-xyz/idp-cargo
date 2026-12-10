package domain

import (
	"errors"
	"strings"
	"testing"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// emptiedPMC is scenario 1 with PMC 1 taken back whole (its houses' cartons off it) and its line of CNY 2,400.00
// apportioned at nothing to be allocated, with a line of the whole consolidation and one of the loose cargo beside it.
func emptiedPMC(t *testing.T) (*ConsolCostPool, CostBasis) {
	t.Helper()
	b := scenario1()
	for i := range b.Houses[:2] {
		b.Houses[i].ULDs = nil
	}
	b.Houses[0].LoadedPacks, b.Houses[0].LoadedGrossWeight, b.Houses[0].LoadedVolume = 0, kernel.Quantity{}, kernel.Quantity{}
	b.Houses[1].LoadedPacks, b.Houses[1].LoadedGrossWeight, b.Houses[1].LoadedVolume = 2, kg(100), cmq(300_000)
	b.ULDUnits[0].Status, b.ULDUnits[0].ExecutionState = "IN_USE", "LOADING"
	for i, packs := range []int64{8, 6} {
		b.Houses[i].UnitTakeBacks = []UnitTakeBackFacts{{UnitNo: 1, Packs: packs, GrossWeight: kg(packs * 50), TakenBy: []string{"ops-1"}, LastAt: hour(3)}}
	}
	p := pool(t, b)
	recordIn(t, p, "AIRFREIGHT", cny(240_000), MethodChargeable, LineScope{UnitNo: 1})
	recordIn(t, p, "THC", cny(50_000), MethodGrossWeight, LineScope{})
	defaults := RuleSettings{F8: F8DefaultToRemaining, F3: F3OnlyWhenAmountMoves}
	if err := apportion(p, ApportionInput{Jobs: huJobs(), LineNos: []int{1}, Settings: defaults}, b, "acct-1", hour(4)); err != nil {
		t.Fatal(err)
	}
	return p, b
}

// The owner's nineteenth decision, M2 (V2.137): a release that keeps 八.8 needs a second finance user; any other is
// released directly, and is not asked for.
func TestAReleaseOfAnEmptiedULDsLineIsAskedForAndConfirmedByAnother(t *testing.T) {
	p, b := emptiedPMC(t)
	if !p.ReleaseNeedsConfirmation(1, b) || p.ReleaseNeedsConfirmation(2, b) {
		t.Fatal("which release needs a second person")
	}
	// the line of the whole consolidation is released directly, and not asked for
	if _, err := p.RequestRelease(2, 1, "the terminal waived it", "", b, "acct-1", hour(5)); !errors.Is(err, ErrInvalid) ||
		!strings.Contains(err.Error(), "release it directly") {
		t.Fatalf("a request that needs no confirmation: %v", err)
	}
	if err := p.Release(2, 1, "the terminal waived it", "", b, "acct-1", hour(5)); err != nil {
		t.Fatal(err)
	}
	// cargo back on the PMC: its line is released directly too
	withCargo := scenario1()
	if p.ReleaseNeedsConfirmation(1, withCargo) {
		t.Fatal("a PMC with cargo")
	}
	// asked for once; another request at the same version is refused
	if _, err := p.RequestRelease(1, 1, "", "", b, "acct-1", hour(5)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a request with no reason: %v", err)
	}
	if _, err := p.RequestRelease(1, 2, "x", "", b, "acct-1", hour(5)); !errors.Is(err, ErrCostVersion) {
		t.Fatalf("a request at a stale version: %v", err)
	}
	if no, err := p.RequestRelease(1, 1, "the carrier did not fly the PMC", "MU notice 7", b, "acct-1", hour(5)); err != nil || no != 1 {
		t.Fatalf("the request: %d %v", no, err)
	}
	if _, err := p.RequestRelease(1, 1, "again", "", b, "acct-3", hour(5)); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "already") {
		t.Fatalf("asked for twice: %v", err)
	}
	// the line revised meanwhile: the request is stale, no longer listed, and confirming it is refused; it is asked for again
	if err := p.ReviseCostInScope(1, 1, LineScope{UnitNo: 1}, SideInput{Amount: cny(200_000)}, "the carrier's part credit", policy(t), "acct-2", hour(6)); err != nil {
		t.Fatal(err)
	}
	for _, i := range p.PendingItems(b) {
		if i.Kind == pendingReleaseToConfirm {
			t.Fatalf("a stale request listed: %+v", i)
		}
	}
	if _, err := p.ConfirmRelease(1, "acct-2", hour(6)); !errors.Is(err, ErrCostVersion) || !strings.Contains(err.Error(), "ask for its release again") {
		t.Fatalf("a stale request confirmed: %v", err)
	}
	no, err := p.RequestRelease(1, 2, "the carrier did not fly the PMC", "MU notice 7", b, "acct-1", hour(6))
	if err != nil || no != 2 {
		t.Fatalf("asked for again: %d %v", no, err)
	}
	if _, err := p.ConfirmRelease(3, "acct-2", hour(6)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("no such request: %v", err)
	}
	if v, err := p.ConfirmRelease(2, "acct-2", hour(7)); err != nil || v != 3 {
		t.Fatalf("confirmed: %d %v", v, err)
	}
	if v := p.State().Lines[0].Versions[2]; v.ReleaseRequestNo != 2 || v.CreditVoucher != "MU notice 7" || v.By != "acct-2" || v.ChangeType != ChangeCancellation {
		t.Fatalf("the release: %+v", v)
	}
	if _, err := p.ConfirmRelease(2, "acct-3", hour(7)); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("confirmed twice: %v", err)
	}
	// a request open when the carrier's final invoice closes its line is no longer listed (its confirmation would be refused)
	q, b2 := emptiedPMC(t)
	if _, err := q.RequestRelease(1, 1, "the carrier did not fly the PMC", "", b2, "acct-1", hour(5)); err != nil {
		t.Fatal(err)
	}
	q.Matched(map[int]Consumption{1: {Amount: 240_000, Local: 240_000, Final: true}})
	for _, i := range q.PendingItems(b2) {
		if i.Kind == pendingReleaseToConfirm {
			t.Fatalf("a request of a closed line listed: %+v", i)
		}
	}
	if _, err := q.ConfirmRelease(1, "acct-2", hour(6)); !errors.Is(err, ErrAccrualClosed) {
		t.Fatalf("confirmed on a closed line: %v", err)
	}
	requests, confirmed := p.AddedReleaseRequests()
	if len(requests) != 2 || len(confirmed) != 0 {
		t.Fatalf("what is written: %+v %+v", requests, confirmed)
	}
}
