//go:build integration

package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	airapi "go.idp.xyz/idp-cargo/internal/contexts/air/api"
	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
	comapi "go.idp.xyz/idp-cargo/internal/contexts/com/api"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// The one-step operations of stage 4 (V2.114) with every context, on PostgreSQL. Three air consolidations from PVG to
// JFK, each booked with MU and with its open movement: C-1 (AM-1) departs 6 hours after the houses' windows open, C-2
// (AM-2) 12 hours after, C-3 (AM-3) 60 hours after, outside the 48-hour windows. SH-A and SH-B are in C-1 with their HAWBs
// and their main carriage linked to BK-1; SH-C is planned. The operator ops-1 holds every permission of the steps.

type oneStepDay struct {
	*offloadDay
	ops     context.Context // ops-1's identity
	modules OneStepModules
}

// OneStepModules are the modules a test runs the operations on; a test wraps one to make it refuse or lose an answer.
type OneStepModules struct {
	PHY OneStepPHY
	FUL OneStepFUL
	AIR OneStepAIR
	SEA OneStepSEA
}

func newOneStepDay(t *testing.T, prefix string) *oneStepDay {
	t.Helper()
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
	fulModule, phyModule, err := platform.FULAndPHY(comModule, allowAll{}, allowAll{})
	if err != nil {
		t.Fatal(err)
	}
	bookModule, err := platform.BOOK(orgModule, allowAll{})
	if err != nil {
		t.Fatal(err)
	}
	airModule, err := platform.AIR(bookModule, fulModule, allowAll{})
	if err != nil {
		t.Fatal(err)
	}
	seaModule, err := platform.SEA(bookModule, fulModule, allowAll{})
	if err != nil {
		t.Fatal(err)
	}
	tenant := uniqueTenant(prefix)
	seedORG(t, platform, tenant, "party-a", "party-b", "party-c", "airline-mu")
	at := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Microsecond)
	d := &oneStepDay{offloadDay: &offloadDay{t: t, ctx: ctx, platform: platform, tenant: tenant, at: at, departs: at.Add(72 * time.Hour), com: comModule,
		ful: fulModule, phy: phyModule, book: bookModule, air: airModule}}
	d.contexts = slice{org: orgModule, rate: rateModule, com: comModule, ful: fulModule, tenant: tenant, at: at, departs: d.departs}
	d.modules = OneStepModules{PHY: phyModule, FUL: fulModule, AIR: airModule, SEA: seaModule}
	d.ops = identity.WithPrincipal(ctx, identity.Principal{TenantID: tenant, ActorID: "ops-1", Permissions: []string{"phy:*", "ful:*", "air:*", "sea:*", "book:*", "com:*"}})

	for _, s := range []struct{ party, suffix string }{{"party-a", "A"}, {"party-b", "B"}, {"party-c", "C"}} {
		d.contexts.planAir(t, s.party, s.suffix)
	}
	d.consolidation("C-1", d.departs.Add(6*time.Hour), 8)
	d.consolidation("C-2", d.departs.Add(12*time.Hour), 8)
	d.consolidation("C-3", d.departs.Add(60*time.Hour), 8)
	for _, s := range []string{"SH-A", "SH-B"} {
		d.must(phyModule.AttachHouse(ctx, phyapi.AttachHouse{CommandID: "attach-" + s, TenantID: tenant, ActorID: "ops-1", ConsolidationID: "C-1",
			ShipmentID: s, OccurredAt: d.hours(9)}))
		record(t, ctx, fulModule, tenant, "ful-attach-"+s, s, "C-1", 3, d.hours(9))
	}
	d.contexts.airline(t)
	for _, b := range []struct {
		booking, consolidation, mawb, movement string
		etd                                    time.Time
	}{{"BK-1", "C-1", "781-12345675", "AM-1", d.departs.Add(6 * time.Hour)}, {"BK-2", "C-2", "781-23456786", "AM-2", d.departs.Add(12 * time.Hour)},
		{"BK-3", "C-3", "781-34567890", "AM-3", d.departs.Add(60 * time.Hour)}} {
		d.contexts.bookAir(t, bookModule, b.booking, b.consolidation, b.mawb, b.etd)
		if _, err = airModule.OpenAirMovement(ctx, airapi.OpenAirMovement{CommandID: "open-" + b.movement, TenantID: tenant, ActorID: "ops-1",
			MovementID: b.movement, ConsolidationID: b.consolidation, BookingID: b.booking, OccurredAt: d.hours(12)}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = airModule.RegisterHawbSeries(ctx, airapi.RegisterHawbSeries{CommandID: "series", TenantID: tenant, ActorID: "ops-1", LegalEntityID: "LE",
		Template: "SHA{seq:7}", FirstNumber: 1, OccurredAt: d.hours(12)}); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"SH-A", "SH-B"} {
		d.associate("AM-1", s, 13)
		x := d.fulExecution(s)
		if _, err = fulModule.LinkCarrierCapacity(ctx, fulapi.LinkCarrierCapacity{CommandID: "link-" + s, TenantID: tenant, ActorID: "ops-1", ShipmentID: s,
			ExpectedRevision: x.Revision, BookingID: "BK-1", Line: 1, OccurredAt: d.hours(13)}); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

// runner is the operations over the day's modules.
func (d *oneStepDay) runner() *OneStep {
	d.t.Helper()
	o, err := NewOneStep(d.modules.PHY, d.modules.FUL, d.modules.AIR, d.modules.SEA, d.book, d.com, d.platform.RunLocks())
	if err != nil {
		d.t.Fatal(err)
	}
	return o
}

func (d *oneStepDay) change(id, shipment, from, to string, h int) (fulapi.ExecutionOperation, error) {
	return d.runner().ChangeConsolidation(d.ops, ChangeConsolidationInOneStep{CommandID: id, TenantID: d.tenant, ActorID: "ops-1", ConsolidationID: from,
		ToConsolidationID: to, ShipmentID: shipment, Reason: phyapi.ReasonSpaceShortage, ReasonText: "the carrier cut the capacity", OccurredAt: d.hours(h)})
}

// house is the movement's live house of a shipment, if any.
func (d *oneStepDay) house(movement, shipment string) (airapi.House, bool) {
	d.t.Helper()
	m, err := d.air.GetAirMovement(d.ctx, airapi.GetAirMovement{TenantID: d.tenant, MovementID: movement})
	if err != nil {
		d.t.Fatal(err)
	}
	for _, h := range m.Houses {
		if h.ShipmentID == shipment {
			return h, true
		}
	}
	return airapi.House{}, false
}

func (d *oneStepDay) live(shipment string) string {
	d.t.Helper()
	m, err := d.phy.GetConsolMembership(d.ctx, phyapi.GetConsolMembership{TenantID: d.tenant, ShipmentID: shipment})
	if err != nil {
		d.t.Fatal(err)
	}
	if !m.Live {
		return ""
	}
	return m.Consolidation.ConsolidationID
}

func steps(o fulapi.ExecutionOperation) string {
	var out []string
	for _, s := range o.Steps {
		out = append(out, s.Module+":"+s.Command+":"+s.State)
	}
	return strings.Join(out, " ")
}

// refusingFUL refuses FUL's step of recording an attachment as often as asked, as a busy FUL would.
type refusingFUL struct {
	OneStepFUL
	refuse int
}

func (f *refusingFUL) RecordConsolAttachment(ctx context.Context, c fulapi.RecordConsolAttachment) (fulapi.Receipt, error) {
	if f.refuse > 0 {
		f.refuse--
		return fulapi.Receipt{}, fmt.Errorf("%w: test: the shipment changed meanwhile", fulapi.ErrConflict)
	}
	return f.OneStepFUL.RecordConsolAttachment(ctx, c)
}

// unreachableAIR does not reach AIR to end an association; conflictingAIR answers it with a conflict, as AIR would once
// the movement changed meanwhile; replayRefusingAIR answers an association with an idempotency refusal.
type unreachableAIR struct{ OneStepAIR }

func (a *unreachableAIR) EndHouseWaybillAssociation(context.Context, airapi.EndHouseWaybillAssociation) (airapi.Receipt, error) {
	return airapi.Receipt{}, errors.New("test: AIR is unreachable")
}

type conflictingAIR struct{ OneStepAIR }

func (a *conflictingAIR) EndHouseWaybillAssociation(context.Context, airapi.EndHouseWaybillAssociation) (airapi.Receipt, error) {
	return airapi.Receipt{}, fmt.Errorf("%w: test: the movement changed meanwhile", airapi.ErrConflict)
}

type replayRefusingAIR struct{ OneStepAIR }

func (a *replayRefusingAIR) AssociateHouseWaybill(context.Context, airapi.AssociateHouseWaybill) (airapi.Receipt, error) {
	return airapi.Receipt{}, fmt.Errorf("%w: test: another payload under the command id", airapi.ErrIdempotencyConflict)
}

// countingPHY counts PHY's transfers.
type countingPHY struct {
	OneStepPHY
	transfers int
}

func (p *countingPHY) TransferHouse(ctx context.Context, c phyapi.TransferHouse) (phyapi.Receipt, error) {
	p.transfers++
	return p.OneStepPHY.TransferHouse(ctx, c)
}

// losingAIR associates a house and loses the answer as often as asked, as a dropped connection would.
type losingAIR struct {
	OneStepAIR
	lose int
}

func (a *losingAIR) AssociateHouseWaybill(ctx context.Context, c airapi.AssociateHouseWaybill) (airapi.Receipt, error) {
	r, err := a.OneStepAIR.AssociateHouseWaybill(ctx, c)
	if err == nil && a.lose > 0 {
		a.lose--
		return airapi.Receipt{}, errors.New("test: the answer was lost")
	}
	return r, err
}

func TestOneStepOperationsWithEveryContext(t *testing.T) {
	d := newOneStepDay(t, "one-step")
	ctx := d.ctx

	// attach: PHY, FUL, then AIR draws SH-C's HAWB on AM-2
	o, err := d.runner().AttachHouse(d.ops, AttachHouseInOneStep{CommandID: "OP-ATTACH-C", TenantID: d.tenant, ActorID: "ops-1", ConsolidationID: "C-2",
		ShipmentID: "SH-C", OccurredAt: d.hours(14)})
	if err != nil || o.State != fulapi.OperationDone || steps(o) != "PHY:AttachHouse:DONE FUL:RecordConsolAttachment:DONE AIR:AssociateHouseWaybill:DONE" {
		t.Fatalf("attach: %v %s %+v", err, steps(o), o)
	}
	if h, ok := d.house("AM-2", "SH-C"); !ok || h.HAWB == "" || d.live("SH-C") != "C-2" || d.fulExecution("SH-C").ConsolidationID != "C-2" {
		t.Fatalf("SH-C after the attach: %+v %v", h, ok)
	}

	// change of consolidation: SH-B from C-1 to C-2, its HAWB kept
	before, _ := d.house("AM-1", "SH-B")
	if o, err = d.change("OP-MOVE-B", "SH-B", "C-1", "C-2", 15); err != nil || o.State != fulapi.OperationDone ||
		steps(o) != "PHY:TransferHouse:DONE FUL:RecordConsolAttachment:DONE AIR:EndHouseWaybillAssociation:DONE AIR:AssociateHouseWaybill:DONE" {
		t.Fatalf("change: %v %s %q", err, steps(o), o.Steps[0].Refusal)
	}
	if h, ok := d.house("AM-2", "SH-B"); !ok || h.HAWB != before.HAWB || d.live("SH-B") != "C-2" || d.fulExecution("SH-B").ConsolidationID != "C-2" {
		t.Fatalf("SH-B after the change: %+v %v, its HAWB before %s", h, ok, before.HAWB)
	}
	if _, still := d.house("AM-1", "SH-B"); still {
		t.Fatal("SH-B still on AM-1")
	}

	// FUL refuses the second step as often as a run tries it (V2.189): the operation stops there, on the list; sent again, it finishes without PHY's step twice
	phy := &countingPHY{OneStepPHY: d.modules.PHY}
	d.modules.PHY, d.modules.FUL = phy, &refusingFUL{OneStepFUL: d.modules.FUL, refuse: stepTries}
	if o, err = d.change("OP-MOVE-C", "SH-C", "C-2", "C-1", 16); err != nil || o.State != fulapi.OperationStopped || o.NextStep != 2 ||
		o.Steps[0].State != fulapi.StepDone || o.Steps[1].State != fulapi.StepRefused || !strings.Contains(o.Steps[1].Refusal, "the shipment changed meanwhile") {
		t.Fatalf("stopped at the second step: %v %s %+v", err, steps(o), o)
	}
	if stopped, err := d.ful.ListExecutionOperations(ctx, fulapi.ListExecutionOperations{TenantID: d.tenant, State: fulapi.OperationStopped}); err != nil ||
		len(stopped) != 1 || stopped[0].OperationID != "OP-MOVE-C" || stopped[0].NextStep != 2 {
		t.Fatalf("the stopped operations: %v %+v", err, stopped)
	}
	air := d.modules.AIR
	d.modules.FUL = d.ful
	// AIR unreachable on the third step: it stays issued
	d.modules.AIR = &unreachableAIR{OneStepAIR: air}
	if _, err = d.change("OP-MOVE-C", "SH-C", "C-2", "C-1", 17); err == nil || !strings.Contains(err.Error(), "unreachable") {
		t.Fatalf("AIR unreachable: %v", err)
	}
	if o = d.operation("OP-MOVE-C"); o.State != fulapi.OperationRunning || o.NextStep != 3 || o.Steps[2].State != fulapi.StepIssued || o.Steps[1].Attempt != stepTries+1 {
		t.Fatalf("issued, its outcome not recorded: %s %+v", steps(o), o)
	}
	// sent again, AIR answers a conflict: it did not commit the command (no other runner, receipts looked up first), so the
	// step is refused and the next sending prepares its next attempt
	d.modules.AIR = &conflictingAIR{OneStepAIR: air}
	if o, err = d.change("OP-MOVE-C", "SH-C", "C-2", "C-1", 17); err != nil || o.State != fulapi.OperationStopped || o.Steps[2].State != fulapi.StepRefused {
		t.Fatalf("a conflict on the step sent again: %v %s", err, steps(o))
	}
	// the next attempt done, the last step's answer lost: it stays issued; an idempotency answer to it leaves its outcome open
	d.modules.AIR = &losingAIR{OneStepAIR: air, lose: 1}
	if _, err = d.change("OP-MOVE-C", "SH-C", "C-2", "C-1", 17); err == nil || !strings.Contains(err.Error(), "the answer was lost") {
		t.Fatalf("the answer of the last step lost: %v", err)
	}
	if o = d.operation("OP-MOVE-C"); o.NextStep != 4 || o.Steps[2].Attempt != stepTries+1 || o.Steps[3].State != fulapi.StepIssued {
		t.Fatalf("the last step issued: %s", steps(o))
	}
	d.modules.AIR = &replayRefusingAIR{OneStepAIR: air}
	if _, err = d.change("OP-MOVE-C", "SH-C", "C-2", "C-1", 17); !errors.Is(err, fulapi.ErrConflict) || !strings.Contains(err.Error(), "is not known") {
		t.Fatalf("an answer that leaves the outcome open: %v", err)
	}
	if o = d.operation("OP-MOVE-C"); o.Steps[3].State != fulapi.StepIssued || o.Steps[3].Attempt != 1 {
		t.Fatalf("still issued: %s", steps(o))
	}
	// one runner at a time, and only whoever asked for the operation sends it again
	d.modules.AIR = air
	held, err := d.platform.RunLocks().Hold(ctx, d.tenant, "OP-MOVE-C")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = d.change("OP-MOVE-C", "SH-C", "C-2", "C-1", 18); !errors.Is(err, ErrOperationBeingRun) || !errors.Is(err, fulapi.ErrConflict) {
		t.Fatalf("while another runner runs it: %v", err)
	}
	held.Release()
	other := identity.WithPrincipal(ctx, identity.Principal{TenantID: d.tenant, ActorID: "ops-2", Permissions: []string{"phy:*", "ful:*", "air:*", "sea:*", "book:*"}})
	if _, err = d.runner().ChangeConsolidation(other, ChangeConsolidationInOneStep{CommandID: "OP-MOVE-C", TenantID: d.tenant, ActorID: "ops-2", ConsolidationID: "C-2",
		ToConsolidationID: "C-1", ShipmentID: "SH-C", Reason: phyapi.ReasonSpaceShortage, ReasonText: "the carrier cut the capacity", OccurredAt: d.hours(18)}); !errors.Is(err, fulapi.ErrUnauthorized) {
		t.Fatalf("sent again by someone else: %v", err)
	}
	if o, err = d.change("OP-MOVE-C", "SH-C", "C-2", "C-1", 18); err != nil || o.State != fulapi.OperationDone || phy.transfers != 1 {
		t.Fatalf("sent again: %v %s, PHY transferred %d times", err, steps(o), phy.transfers)
	}
	if h, ok := d.house("AM-1", "SH-C"); !ok || d.live("SH-C") != "C-1" {
		t.Fatalf("SH-C after the change finished: %+v %v", h, ok)
	}
	if _, err = d.change("OP-MOVE-C", "SH-C", "C-1", "C-2", 19); !errors.Is(err, fulapi.ErrIdempotencyConflict) {
		t.Fatalf("another request under the operation's id: %v", err)
	}

	// a person without AIR's permission is refused before anything is recorded
	clerk := identity.WithPrincipal(ctx, identity.Principal{TenantID: d.tenant, ActorID: "clerk-1", Permissions: []string{"phy:*", "ful:*"}})
	if _, err = d.runner().ChangeConsolidation(clerk, ChangeConsolidationInOneStep{CommandID: "OP-CLERK", TenantID: d.tenant, ActorID: "clerk-1",
		ConsolidationID: "C-1", ToConsolidationID: "C-2", ShipmentID: "SH-A", Reason: phyapi.ReasonSpaceShortage, OccurredAt: d.hours(19)}); !errors.Is(err, fulapi.ErrUnauthorized) {
		t.Fatalf("a person without AIR's permission: %v", err)
	}
	if _, err = d.ful.GetExecutionOperation(ctx, fulapi.GetExecutionOperation{TenantID: d.tenant, OperationID: "OP-CLERK"}); !errors.Is(err, fulapi.ErrNotFound) {
		t.Fatalf("recorded although refused: %v", err)
	}

	// the carrier delays BK-1's flight by two days and a half: BOOK, AIR, then FUL for the houses on AM-1 (SH-A and SH-C), and
	// AIR refreshes them on the booking's new version (V2.129; 八.6d 2),
	// whose departure is now outside their windows (a final movement is found as an open one: documents_integration_test)
	later := d.departs.Add(60 * time.Hour)
	kg := kernel.Quantity{Unit: "KGM", Amount: 1000}
	if o, err = d.runner().FollowBookingChange(d.ops, FollowBookingChangeInOneStep{CommandID: "OP-DELAY", TenantID: d.tenant, ActorID: "ops-1", BookingID: "BK-1",
		Reason: bookapi.CapacityScheduleChange, Answer: bookapi.Answer{Channel: bookapi.ChannelEmail, Evidence: bookapi.Evidence{SHA256: strings.Repeat("5b", 32),
			StorageID: "mail/delay.eml", MediaType: "message/rfc822", CapturedAt: d.hours(20)}},
		Lines: []bookapi.CapacityLine{{Capacity: bookapi.Capacity{Pieces: 20, GrossWeight: kg}, Legs: []bookapi.ConfirmedLeg{{Loading: iataCode("PVG"),
			Discharge: iataCode("JFK"), Flight: "MU587", ETD: later, ETA: later.Add(14 * time.Hour)}}}}, OccurredAt: d.hours(20)}); err != nil ||
		o.State != fulapi.OperationDone || steps(o) != "BOOK:RecordCarrierChange:DONE AIR:LinkCarrierBooking:DONE FUL:LinkCarrierCapacity:DONE "+
		"FUL:LinkCarrierCapacity:DONE AIR:RefreshHouseWaybillFacts:DONE AIR:RefreshHouseWaybillFacts:DONE" { // AIR takes each house's line (V2.129)
		t.Fatalf("the booking change: %v %s %+v", err, steps(o), o)
	}
	waiting, err := d.ful.ListDateChangesAwaitingCustomer(ctx, fulapi.ListDateChangesAwaitingCustomer{TenantID: d.tenant})
	if err != nil || len(waiting) != 2 {
		t.Fatalf("the houses waiting for their customers' answers: %v %+v", err, waiting)
	}

	// SH-A to C-3, which departs then: PHY refuses it outside the window, and admits it once the customer accepted the date
	if o, err = d.change("OP-MOVE-A", "SH-A", "C-1", "C-3", 21); err != nil || o.State != fulapi.OperationStopped || o.NextStep != 1 ||
		!strings.Contains(o.Steps[0].Refusal, "window") {
		t.Fatalf("outside the window: %v %s %+v", err, steps(o), o.Steps[0])
	}
	x := d.fulExecution("SH-A")
	if _, err = d.ful.RecordCustomerDateAnswer(ctx, fulapi.RecordCustomerDateAnswer{CommandID: "answer-A", TenantID: d.tenant, ActorID: "cs-1", ShipmentID: "SH-A",
		ExpectedRevision: x.Revision, LinkNo: x.Links[len(x.Links)-1].LinkNo, Answer: fulapi.AnswerAccepted, EvidenceRef: "mail/accept.eml",
		OccurredAt: d.hours(22)}); err != nil {
		t.Fatal(err)
	}
	if o, err = d.change("OP-MOVE-A", "SH-A", "C-1", "C-3", 23); err != nil || o.State != fulapi.OperationDone || o.Steps[0].Attempt != 2 || d.live("SH-A") != "C-3" {
		t.Fatalf("admitted by the window the customer agreed to: %v %s", err, steps(o))
	}

	// a stopped operation abandoned by whoever asked for it, once no runner runs it
	d.modules.FUL = &refusingFUL{OneStepFUL: d.ful, refuse: stepTries}
	if o, err = d.change("OP-MOVE-C2", "SH-C", "C-1", "C-2", 24); err != nil || o.State != fulapi.OperationStopped {
		t.Fatalf("stopped: %v %s", err, steps(o))
	}
	abandon := func(command string) error {
		_, err := d.ful.AbandonExecutionOperation(ctx, fulapi.AbandonExecutionOperation{CommandID: command, TenantID: d.tenant, ActorID: "ops-1",
			OperationID: "OP-MOVE-C2", ExpectedRevision: o.Revision, Reason: "SH-C stays on C-1: the customer asked", OccurredAt: d.hours(25)})
		return err
	}
	if held, err = d.platform.RunLocks().Hold(ctx, d.tenant, "OP-MOVE-C2"); err != nil {
		t.Fatal(err)
	}
	if err = abandon("abandon-0"); !errors.Is(err, fulapi.ErrConflict) {
		t.Fatalf("abandoned while a runner runs it: %v", err)
	}
	held.Release()
	if err = abandon("abandon-1"); err != nil {
		t.Fatal(err)
	}
	if o = d.operation("OP-MOVE-C2"); o.State != fulapi.OperationAbandoned || d.live("SH-C") != "C-2" {
		t.Fatalf("abandoned, PHY's transfer kept: %s %+v", steps(o), o)
	}
}

// V2.189 (验收标准_阶段11_界面.md 二十 2): a stopped operation is gone on with from the request FUL keeps, from the step it
// waits at and only by whoever asked for it; an issued step is sent again as it was; a done one is answered as it is, and
// one that keeps no request is refused.
func TestAStoppedOperationIsGoneOnWithFromTheRequestItKeepsWithEveryContext(t *testing.T) {
	d := newOneStepDay(t, "one-step-resume")
	resume := func(id string, h int) (fulapi.ExecutionOperation, error) {
		return d.runner().Resume(d.ops, ResumeOperationInOneStep{CommandID: fmt.Sprintf("resume-%s-%d", id, h), TenantID: d.tenant, ActorID: "ops-1", OperationID: id,
			OccurredAt: d.hours(h)})
	}
	phy, air := &countingPHY{OneStepPHY: d.modules.PHY}, d.modules.AIR
	d.modules.PHY, d.modules.FUL = phy, &refusingFUL{OneStepFUL: d.ful, refuse: stepTries}
	o, err := d.change("OP-MOVE-B", "SH-B", "C-1", "C-2", 15)
	if err != nil || o.State != fulapi.OperationStopped || o.NextStep != 2 || !strings.Contains(o.Request, `"ToConsolidationID": "C-2"`) {
		t.Fatalf("stopped at the second step: %v %s %+v", err, steps(o), o)
	}
	d.modules.FUL = d.ful
	other := identity.WithPrincipal(d.ctx, identity.Principal{TenantID: d.tenant, ActorID: "ops-2", Permissions: []string{"phy:*", "ful:*", "air:*", "sea:*", "book:*"}})
	if _, err = d.runner().Resume(other, ResumeOperationInOneStep{CommandID: "resume-other", TenantID: d.tenant, ActorID: "ops-2", OperationID: "OP-MOVE-B",
		OccurredAt: d.hours(16)}); !errors.Is(err, fulapi.ErrUnauthorized) {
		t.Fatalf("gone on with by someone else: %v", err)
	}
	if _, err = resume("OP-404", 16); !errors.Is(err, fulapi.ErrNotFound) {
		t.Fatalf("an operation there is not: %v", err)
	}
	held, err := d.platform.RunLocks().Hold(d.ctx, d.tenant, "OP-MOVE-B")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = resume("OP-MOVE-B", 16); !errors.Is(err, ErrOperationBeingRun) {
		t.Fatalf("while another runner runs it: %v", err)
	}
	held.Release()
	// AIR unreachable: the third step stays issued, and the next resume sends the same command again
	d.modules.AIR = &unreachableAIR{OneStepAIR: air}
	if _, err = resume("OP-MOVE-B", 16); err == nil || !strings.Contains(err.Error(), "unreachable") {
		t.Fatalf("AIR unreachable: %v", err)
	}
	issued := d.operation("OP-MOVE-B")
	if issued.State != fulapi.OperationRunning || issued.NextStep != 3 || issued.Steps[2].State != fulapi.StepIssued {
		t.Fatalf("issued, its outcome not recorded: %s", steps(issued))
	}
	d.modules.AIR = air
	if o, err = resume("OP-MOVE-B", 17); err != nil || o.State != fulapi.OperationDone || phy.transfers != 1 || o.Steps[2].Attempt != 1 ||
		o.Steps[2].CommandID != issued.Steps[2].CommandID || o.Request != issued.Request || o.RequestSHA256 != issued.RequestSHA256 {
		t.Fatalf("gone on with: %v %s, PHY transferred %d times", err, steps(o), phy.transfers)
	}
	if h, ok := d.house("AM-2", "SH-B"); !ok || h.HAWB == "" || d.live("SH-B") != "C-2" || d.fulExecution("SH-B").ConsolidationID != "C-2" {
		t.Fatalf("SH-B after the change finished: %+v %v", h, ok)
	}
	if again, err := resume("OP-MOVE-B", 18); err != nil || again.State != fulapi.OperationDone || again.Revision != o.Revision || phy.transfers != 1 {
		t.Fatalf("a done operation gone on with: %v %+v", err, again)
	}

	// an attach with a house bill of the person's own, and a short-shipment, stopped where FUL records the attachment
	d.modules.FUL = &refusingFUL{OneStepFUL: d.ful, refuse: stepTries}
	if o, err = d.runner().AttachHouse(d.ops, AttachHouseInOneStep{CommandID: "OP-ATTACH-C", TenantID: d.tenant, ActorID: "ops-1", ConsolidationID: "C-2",
		ShipmentID: "SH-C", OccurredAt: d.hours(18)}); err != nil || o.State != fulapi.OperationStopped {
		t.Fatalf("the attach stopped: %v %s", err, steps(o))
	}
	if o, err = resume("OP-ATTACH-C", 19); err != nil || o.State != fulapi.OperationDone || d.live("SH-C") != "C-2" {
		t.Fatalf("the attach gone on with: %v %s", err, steps(o))
	}
	kg := func(n int64) kernel.Quantity { return kernel.Quantity{Unit: "KGM", Amount: n} }
	d.modules.FUL = &refusingFUL{OneStepFUL: d.ful, refuse: stepTries}
	if o, err = d.runner().ShortShip(d.ops, SplitHouseInOneStep{CommandID: "OP-SHORT-A", TenantID: d.tenant, ActorID: "ops-1", ShipmentID: "SH-A", ObligationID: "OB-A",
		ObligationVersion: 1, Packs: 4, GrossWeight: kg(200), NewShipmentID: "SH-A2", ToConsolidationID: "C-2", Reason: "the shipper delivers 2 cartons late",
		OccurredAt: d.hours(20)}); err != nil || o.State != fulapi.OperationStopped || o.NextStep != 8 {
		t.Fatalf("the short-shipment stopped: %v %s", err, steps(o))
	}
	if o, err = resume("OP-SHORT-A", 21); err != nil || o.State != fulapi.OperationDone || d.plan("SH-A").Packs != 4 || d.plan("SH-A2").Packs != 2 || d.live("SH-A2") != "C-2" {
		t.Fatalf("the short-shipment gone on with: %v %s", err, steps(o))
	}
	// the carrier's change of a booking, AIR not reached on its second step
	later := d.departs.Add(20 * time.Hour)
	d.modules.AIR = &unlinkedAIR{OneStepAIR: air}
	if _, err = d.runner().FollowBookingChange(d.ops, FollowBookingChangeInOneStep{CommandID: "OP-DELAY", TenantID: d.tenant, ActorID: "ops-1", BookingID: "BK-1",
		Reason: bookapi.CapacityScheduleChange, Answer: bookapi.Answer{Channel: bookapi.ChannelEmail, Evidence: bookapi.Evidence{SHA256: strings.Repeat("5b", 32),
			StorageID: "mail/delay.eml", MediaType: "message/rfc822", CapturedAt: d.hours(22)}},
		Lines: []bookapi.CapacityLine{{Capacity: bookapi.Capacity{Pieces: 20, GrossWeight: kg(1000)}, Legs: []bookapi.ConfirmedLeg{{Loading: iataCode("PVG"),
			Discharge: iataCode("JFK"), Flight: "MU587", ETD: later, ETA: later.Add(14 * time.Hour)}}}}, OccurredAt: d.hours(22)}); err == nil {
		t.Fatal("AIR reached")
	}
	d.modules.AIR = air
	if o, err = resume("OP-DELAY", 23); err != nil || o.State != fulapi.OperationDone {
		t.Fatalf("the booking change gone on with: %v %s", err, steps(o))
	}
}

// unlinkedAIR does not reach AIR to link a booking's change.
type unlinkedAIR struct{ OneStepAIR }

func (a *unlinkedAIR) LinkCarrierBooking(context.Context, airapi.LinkCarrierBooking) (airapi.Receipt, error) {
	return airapi.Receipt{}, errors.New("test: AIR is unreachable")
}

func (d *oneStepDay) operation(id string) fulapi.ExecutionOperation {
	d.t.Helper()
	o, err := d.ful.GetExecutionOperation(d.ctx, fulapi.GetExecutionOperation{TenantID: d.tenant, OperationID: id})
	if err != nil {
		d.t.Fatal(err)
	}
	return o
}

// The operations through cargo-api, with HS256 tokens: the request's Idempotency-Key is the operation; the answer is
// its record; FUL lists and answers the records; a done operation is not abandoned.
func TestOneStepOperationsThroughTheAPI(t *testing.T) {
	d := newOneStepDay(t, "one-step-api")
	cfg := APIConfig{TokenKey: []byte("api-test-key-of-thirty-two-bytes!!"), TokenIssuer: "idp-cargo-test", TokenAudience: "idp-cargo-api",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), MarginFloorBP: 2000}
	h, err := d.platform.API(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	c := apiClient{t: t, srv: srv}
	token, err := MintDevToken(cfg, d.tenant, "ops-1", []string{"phy:*", "ful:*", "air:*", "sea:*", "book:*"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	clerk, err := MintDevToken(cfg, d.tenant, "clerk-1", []string{"ful:*"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	body := `{"consolidation_id":"C-1","to_consolidation_id":"C-2","shipment_id":"SH-B","reason":"SPACE_SHORTAGE","occurred_at":"` +
		d.hours(14).Format(time.RFC3339) + `"}`
	c.expect("an unknown consolidation", c.do("POST", "/v1/operations/attach-house", token, `{"consolidation_id":"C-404","shipment_id":"SH-C","occurred_at":"`+
		d.hours(14).Format(time.RFC3339)+`"}`, "Idempotency-Key", "OP-HTTP-404"), 404, "NOT_FOUND")
	c.expect("a person without PHY's and AIR's permissions", c.do("POST", "/v1/operations/change-consolidation", clerk, body, "Idempotency-Key", "OP-HTTP-0"),
		403, "FORBIDDEN")
	done := c.do("POST", "/v1/operations/change-consolidation", token, body, "Idempotency-Key", "OP-HTTP-1")
	if done.status != 200 || done.body["state"] != fulapi.OperationDone || done.body["operation_id"] != "OP-HTTP-1" {
		t.Fatalf("the change: %d %v", done.status, done.body)
	}
	if again := c.do("POST", "/v1/operations/change-consolidation", token, body, "Idempotency-Key", "OP-HTTP-1"); again.status != 200 ||
		again.body["state"] != fulapi.OperationDone || again.body["revision"] != done.body["revision"] {
		t.Fatalf("sent again: %d %v", again.status, again.body)
	}
	got := c.do("GET", "/v1/operations/OP-HTTP-1", token, "")
	if steps, _ := got.body["steps"].([]any); got.status != 200 || len(steps) != 4 {
		t.Fatalf("its record: %d %v", got.status, got.body)
	}
	list := c.do("GET", "/v1/operations?state=DONE&shipment_id=SH-B", token, "")
	if items, _ := list.body["items"].([]any); list.status != 200 || len(items) != 1 {
		t.Fatalf("the done operations of SH-B: %d %v", list.status, list.body)
	}
	// V2.189: the list, and a resume; a done one is answered as it is, another person is refused
	mine := c.do("GET", "/v1/operation-summaries?mine=true&state=DONE", token, "")
	if items, _ := mine.body["items"].([]any); mine.status != 200 || len(items) != 1 || dig(items[0], "operation_id") != "OP-HTTP-1" || dig(items[0], "resumable") != false {
		t.Fatalf("the list: %d %v", mine.status, mine.body)
	}
	outsider, err := MintDevToken(cfg, d.tenant, "wh-1", []string{"phy:*"}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	c.expect("the list without ful:Read", c.do("GET", "/v1/operation-summaries", outsider, ""), 403, "FORBIDDEN")
	at := `{"occurred_at":"` + d.hours(15).Format(time.RFC3339) + `"}`
	if again := c.do("POST", "/v1/operations/OP-HTTP-1/resume", token, at, "Idempotency-Key", "resume-1"); again.status != 200 || again.body["state"] != fulapi.OperationDone ||
		again.body["revision"] != done.body["revision"] {
		t.Fatalf("a done operation gone on with: %d %v", again.status, again.body)
	}
	c.expect("another person's gone on with", c.do("POST", "/v1/operations/OP-HTTP-1/resume", clerk, at, "Idempotency-Key", "resume-2"), 403, "")
	c.expect("one there is not", c.do("POST", "/v1/operations/OP-404/resume", token, at, "Idempotency-Key", "resume-3"), 404, "")
	c.expect("a done operation abandoned", c.do("POST", "/v1/operations/OP-HTTP-1/abandon", token, `{"reason":"x","occurred_at":"`+
		d.hours(15).Format(time.RFC3339)+`"}`, "Idempotency-Key", "abandon-1", "If-Match", fmt.Sprintf(`"%v"`, done.body["revision"])), 422, "")
}

// A house short-shipped before the tender in one step (V2.115): SH-B in C-1 keeps 4 of its 6 cartons (200 of 300 kg), the
// other 2 become SH-B2 on SH-B's route and window, attached to C-2 with a HAWB of its own on AM-2.
func TestAHouseIsShortShippedInOneStepWithEveryContext(t *testing.T) {
	d := newOneStepDay(t, "one-step-short")
	kg := func(n int64) kernel.Quantity { return kernel.Quantity{Unit: "KGM", Amount: n} }
	short := func(id string, packs, rest int64, to string) error {
		_, err := d.runner().ShortShip(d.ops, SplitHouseInOneStep{CommandID: id, TenantID: d.tenant, ActorID: "ops-1", ShipmentID: "SH-B", ObligationID: "OB-B",
			ObligationVersion: 1, Packs: packs, GrossWeight: kg(200), NewShipmentID: "SH-B2", ToConsolidationID: to, Reason: "late", RestPacks: rest,
			OccurredAt: d.hours(14)})
		return err
	}
	// refused before anything is recorded: the pieces that move miscounted, all of them kept, the rest sent to a closed
	// consolidation, a new shipment that exists
	for name, err := range map[string]error{"miscounted": short("R-1", 4, 3, "C-2"), "all kept": short("R-2", 6, 0, "C-2"), "an existing shipment": func() error {
		_, err := d.runner().ShortShip(d.ops, SplitHouseInOneStep{CommandID: "R-3", TenantID: d.tenant, ActorID: "ops-1", ShipmentID: "SH-B", ObligationID: "OB-B",
			ObligationVersion: 1, Packs: 4, GrossWeight: kg(200), NewShipmentID: "SH-A", ToConsolidationID: "C-2", Reason: "late", OccurredAt: d.hours(14)})
		return err
	}()} {
		if !errors.Is(err, ErrOneStepRequest) {
			t.Errorf("%s: %v", name, err)
		}
	}
	o, err := d.runner().ShortShip(d.ops, SplitHouseInOneStep{CommandID: "OP-SHORT-B", TenantID: d.tenant, ActorID: "ops-1", ShipmentID: "SH-B",
		ObligationID: "OB-B", ObligationVersion: 1, Packs: 4, GrossWeight: kg(200), NewShipmentID: "SH-B2", ToConsolidationID: "C-2",
		Reason: "the shipper delivers 2 cartons late", OccurredAt: d.hours(14)})
	want := "FUL:ChangeShipmentPart:DONE FUL:ConfirmShipmentPlan:DONE COM:ReserveObligationForFulfillment:DONE FUL:CreateShipmentFromObligation:DONE " +
		"FUL:AmendShipmentPlan:DONE FUL:ConfirmShipmentPlan:DONE PHY:RefreshHouseIntent:DONE FUL:RecordConsolAttachment:DONE AIR:RefreshHouseWaybillFacts:DONE " +
		"PHY:AttachHouse:DONE FUL:RecordConsolAttachment:DONE AIR:AssociateHouseWaybill:DONE"
	if err != nil || o.State != fulapi.OperationDone || steps(o) != want {
		t.Fatalf("the short-shipment: %v %s %+v", err, steps(o), o)
	}
	b, b2 := d.plan("SH-B"), d.plan("SH-B2")
	if b.Packs != 4 || b.GrossWeight != kg(200) || b2.Packs != 2 || b2.GrossWeight != kg(100) || b2.DepartureWindow != b.DepartureWindow {
		t.Fatalf("the plans: SH-B %+v, SH-B2 %+v", b, b2)
	}
	if h, ok := d.house("AM-1", "SH-B"); !ok || h.Pieces != 4 || d.live("SH-B") != "C-1" {
		t.Fatalf("SH-B on AM-1: %+v %v", h, ok)
	}
	if h, ok := d.house("AM-2", "SH-B2"); !ok || h.HAWB == "" || h.Pieces != 2 || d.live("SH-B2") != "C-2" || d.fulExecution("SH-B2").ConsolidationID != "C-2" {
		t.Fatalf("SH-B2 on AM-2: %+v %v", h, ok)
	}
}

// V2.141 (LT-5), with every context: SH-B's 6 cartons are received and weighed at 300 kg, and the house is short-shipped
// in one step with 2 of them moving to SH-B2's lot, weighed at 100 kg. The transfer is the operation's own step: PHY
// asks FUL for the operation the command names, finds its cut of SH-B and its new shipment done and this command issued
// for the lot, and records the operation on the transfer; the new lot's line says the transfer took part of what the
// source held (LT-3). A transfer of the same lot sent past the operation, naming it, is refused: the operation is done.
func TestReceivedCartonsMoveWithAShortShipmentInOneStepWithEveryContext(t *testing.T) {
	d := newOneStepDay(t, "one-step-short-received")
	kg := func(n int64) kernel.Quantity { return kernel.Quantity{Unit: "KGM", Amount: n} }
	d.must(d.phy.ReceiveCargo(d.ctx, phyapi.ReceiveCargo{CommandID: "rcv-L-B", TenantID: d.tenant, ActorID: "wh-1", LotID: "L-B", ShipmentID: "SH-B",
		Facility: d.origin(), Packs: 6, PackageType: "CT", Condition: phyapi.ConditionGood, Evidence: d.evidence("WMS", "GRN-B", 13), OccurredAt: d.hours(13)}))
	d.must(d.phy.RecordCargoMeasurement(d.ctx, phyapi.RecordCargoMeasurement{CommandID: "weigh-L-B", TenantID: d.tenant, ActorID: "wh-1", LotID: "L-B",
		ExpectedRevision: 1, GrossWeight: kg(300), Method: phyapi.MethodScale, Evidence: d.evidence("SCALE-3", "W-L-B", 13), OccurredAt: d.hours(13)}))
	o, err := d.runner().ShortShip(d.ops, SplitHouseInOneStep{CommandID: "OP-SHORT-RCV", TenantID: d.tenant, ActorID: "ops-1", ShipmentID: "SH-B",
		ObligationID: "OB-B", ObligationVersion: 1, Packs: 4, GrossWeight: kg(200), NewShipmentID: "SH-B2", ToConsolidationID: "C-2",
		Reason: "2 cartons go on the next flight", ReceivedPacksMoving: 2, FromLotID: "L-B", NewLotID: "L-B2", LabelReference: "LBL-SH-B2",
		LabelEvidence: d.evidence("WMS", "RELABEL-B2", 14), Weighing: &phyapi.Weighing{GrossWeight: kg(100), Method: phyapi.MethodScale,
			Evidence: d.evidence("SCALE-3", "W-L-B2", 14)}, OccurredAt: d.hours(14)})
	if err != nil || o.State != fulapi.OperationDone || !strings.Contains(steps(o), "PHY:TransferLotPacks:DONE PHY:RefreshHouseIntent:DONE") {
		t.Fatalf("the short-shipment with received cartons: %v %s", err, steps(o))
	}
	src, err := d.phy.GetCargoLot(d.ctx, phyapi.GetCargoLot{TenantID: d.tenant, LotID: "L-B"})
	if err != nil || len(src.Transfers) != 1 || src.Transfers[0].OperationID != "OP-SHORT-RCV" || src.Transfers[0].Packs != 2 || src.HeldPacks != 4 {
		t.Fatalf("the source lot names the operation of its transfer: %+v %v", src, err)
	}
	dst, err := d.phy.GetCargoLot(d.ctx, phyapi.GetCargoLot{TenantID: d.tenant, LotID: "L-B2"})
	if err != nil || dst.ShipmentID != "SH-B2" || dst.HeldPacks != 2 || len(dst.Lines) != 1 || dst.Lines[0].TransferWhole == nil || *dst.Lines[0].TransferWhole ||
		dst.Measurements[0].GrossWeight != kg(100) {
		t.Fatalf("the new lot: %+v %v", dst, err)
	}
	// past the operation: another transfer of the lot naming it
	_, err = d.phy.TransferLotPacks(d.ctx, phyapi.TransferLotPacks{CommandID: "past-the-operation", TenantID: d.tenant, ActorID: "ops-1", LotID: "L-B",
		ExpectedRevision: src.Revision, ToLotID: "L-B3", ToShipmentID: "SH-B2", Packs: 1, LabelReference: "LBL-X",
		Weighing: &phyapi.Weighing{GrossWeight: kg(50), Method: phyapi.MethodScale, Evidence: d.evidence("SCALE-3", "W-X", 15)},
		Evidence: d.evidence("WMS", "RELABEL-X", 15), OperationID: "OP-SHORT-RCV", OccurredAt: d.hours(15)})
	if !errors.Is(err, phyapi.ErrRejected) || !strings.Contains(err.Error(), "operation OP-SHORT-RCV: it is DONE") {
		t.Fatalf("a second transfer naming the operation, past it: %v", err)
	}
	_, err = d.phy.TransferLotPacks(d.ctx, phyapi.TransferLotPacks{CommandID: "no-operation", TenantID: d.tenant, ActorID: "ops-1", LotID: "L-B",
		ExpectedRevision: src.Revision, ToLotID: "L-B3", ToShipmentID: "SH-B2", Packs: 1, LabelReference: "LBL-X",
		Weighing: &phyapi.Weighing{GrossWeight: kg(50), Method: phyapi.MethodScale, Evidence: d.evidence("SCALE-3", "W-X", 15)},
		Evidence: d.evidence("WMS", "RELABEL-X", 15), OccurredAt: d.hours(15)})
	if !errors.Is(err, phyapi.ErrRejected) || !strings.Contains(err.Error(), "names the re-plan operation") {
		t.Fatalf("a transfer that names no operation: %v", err)
	}
}

// followedFUL has the worker handle each plan FUL confirms before the operation goes on, as a worker faster than the
// operation does.
type followedFUL struct {
	OneStepFUL
	follow func(shipment string, at time.Time)
}

func (f *followedFUL) ConfirmShipmentPlan(ctx context.Context, c fulapi.ConfirmShipmentPlan) (fulapi.Receipt, error) {
	r, err := f.OneStepFUL.ConfirmShipmentPlan(ctx, c)
	if err == nil {
		f.follow(c.ShipmentID, c.OccurredAt)
	}
	return r, err
}

// V2.189 (验收标准_阶段11_界面.md 二十之二 10): the worker follows the plan an operation changes and refreshes PHY's entry
// and AIR's house before the operation's own steps get there. It does so at the event's business time, so that the
// operation's later steps on the same movement are not before its last change; the operation's refreshes, finding
// nothing new, are done; and a step that meets a conflict once is prepared again in the same run.
func TestAnOperationAndTheWorkerFollowingItDoNotStopEachOtherWithEveryContext(t *testing.T) {
	d := newOneStepDay(t, "one-step-followed")
	kg := func(n int64) kernel.Quantity { return kernel.Quantity{Unit: "KGM", Amount: n} }
	worker, err := d.platform.CaseWorker(slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	events := 0
	d.modules.FUL = &followedFUL{OneStepFUL: &refusingFUL{OneStepFUL: d.ful, refuse: 1}, follow: func(shipment string, at time.Time) {
		events++
		e := fulEvent(fmt.Sprintf("E-FOLLOWED-%d", events), fulapi.ShipmentPlanConfirmed, shipment)
		e.Scope, e.OccurredAt = d.tenant, at
		if err := worker.subscribe(d.ctx, e); err != nil {
			t.Fatal(err)
		}
	}}
	o, err := d.runner().ShortShip(d.ops, SplitHouseInOneStep{CommandID: "OP-FOLLOWED", TenantID: d.tenant, ActorID: "ops-1", ShipmentID: "SH-B",
		ObligationID: "OB-B", ObligationVersion: 1, Packs: 4, GrossWeight: kg(200), NewShipmentID: "SH-B2", ToConsolidationID: "C-1",
		Reason: "the shipper delivers 2 cartons late", OccurredAt: d.hours(14)})
	if !errors.Is(err, ErrOneStepRequest) { // the rest cannot stay in the same open consolidation
		t.Fatalf("to its own consolidation: %v %s", err, steps(o))
	}
	o, err = d.runner().ShortShip(d.ops, SplitHouseInOneStep{CommandID: "OP-FOLLOWED", TenantID: d.tenant, ActorID: "ops-1", ShipmentID: "SH-B",
		ObligationID: "OB-B", ObligationVersion: 1, Packs: 4, GrossWeight: kg(200), NewShipmentID: "SH-B2", ToConsolidationID: "C-2",
		Reason: "the shipper delivers 2 cartons late", OccurredAt: d.hours(14)})
	if err != nil || o.State != fulapi.OperationDone || events != 2 {
		t.Fatalf("followed by the worker: %v %s, %d events", err, steps(o), events)
	}
	tries := map[string]int{}
	for _, s := range o.Steps {
		tries[s.Module+":"+s.Command] += int(s.Attempt)
	}
	if tries["PHY:RefreshHouseIntent"] != 1 || tries["AIR:RefreshHouseWaybillFacts"] != 1 || tries["FUL:RecordConsolAttachment"] != 3 {
		t.Fatalf("the attempts: %v", tries)
	}
	if h, ok := d.house("AM-1", "SH-B"); !ok || h.Pieces != 4 {
		t.Fatalf("SH-B on AM-1: %+v %v", h, ok)
	}
	// the same movement takes a change dated as the operation: the worker did not date its refresh later
	if o, err = d.change("OP-AFTER", "SH-A", "C-1", "C-2", 14); err != nil || o.State != fulapi.OperationDone {
		t.Fatalf("the next operation at the same time: %v %s %+v", err, steps(o), o.Steps)
	}
	var rows []string
	if err = inboxRows(d.platform, d.tenant, &rows); err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if !strings.Contains(r, " DONE ") {
			t.Errorf("the inbox: %s", r)
		}
	}
	if len(rows) != 4 {
		t.Errorf("the inbox: %v", rows)
	}
}

// refusingCOM refuses to reserve an obligation as often as asked.
type refusingCOM struct {
	OneStepCOM
	refuse int
}

func (c *refusingCOM) ReserveObligationForFulfillment(ctx context.Context, r comapi.ReserveObligationForFulfillment) (comapi.Receipt, error) {
	if c.refuse > 0 {
		c.refuse--
		return comapi.Receipt{}, fmt.Errorf("%w: test: the order is on hold", comapi.ErrRejected)
	}
	return c.OneStepCOM.ReserveObligationForFulfillment(ctx, r)
}

// V2.189's recheck, N1: received cartons move with a short-shipment although the worker refreshed PHY's entry to the cut
// before the transfer: within one run; and, the operation stopped in between, after the house's plan was changed and
// followed once more before it goes on, or the house was taken out and attached again (R2, V2.190). The transfer is
// measured against the entry before the operation's own cut.
func TestReceivedCartonsMoveAlthoughTheWorkerFollowedTheCutFirstWithEveryContext(t *testing.T) {
	kg := func(n int64) kernel.Quantity { return kernel.Quantity{Unit: "KGM", Amount: n} }
	const again = "attached again in between"
	for name, refuse := range map[string]int{"in one run": 0, "stopped in between": 1, again: 1} {
		t.Run(name, func(t *testing.T) {
			d := newOneStepDay(t, "one-step-followed-rcv")
			d.must(d.phy.ReceiveCargo(d.ctx, phyapi.ReceiveCargo{CommandID: "rcv-L-B", TenantID: d.tenant, ActorID: "wh-1", LotID: "L-B", ShipmentID: "SH-B",
				Facility: d.origin(), Packs: 6, PackageType: "CT", Condition: phyapi.ConditionGood, Evidence: d.evidence("WMS", "GRN-B", 13), OccurredAt: d.hours(13)}))
			d.must(d.phy.RecordCargoMeasurement(d.ctx, phyapi.RecordCargoMeasurement{CommandID: "weigh-L-B", TenantID: d.tenant, ActorID: "wh-1", LotID: "L-B",
				ExpectedRevision: 1, GrossWeight: kg(300), Method: phyapi.MethodScale, Evidence: d.evidence("SCALE-3", "W-L-B", 13), OccurredAt: d.hours(13)}))
			worker, err := d.platform.CaseWorker(slog.New(slog.NewTextHandler(io.Discard, nil)))
			if err != nil {
				t.Fatal(err)
			}
			events := 0
			ful := &followedFUL{OneStepFUL: d.ful, follow: func(shipment string, at time.Time) {
				events++
				e := fulEvent(fmt.Sprintf("E-FOLLOWED-%d", events), fulapi.ShipmentPlanConfirmed, shipment)
				e.Scope, e.OccurredAt = d.tenant, at
				if err := worker.subscribe(d.ctx, e); err != nil {
					t.Fatal(err)
				}
			}}
			run, err := NewOneStep(d.phy, ful, d.modules.AIR, d.modules.SEA, d.book, &refusingCOM{OneStepCOM: d.com, refuse: refuse}, d.platform.RunLocks())
			if err != nil {
				t.Fatal(err)
			}
			member := func() phyapi.ConsolMembership {
				t.Helper()
				m, err := d.phy.GetConsolMembership(d.ctx, phyapi.GetConsolMembership{TenantID: d.tenant, ShipmentID: "SH-B"})
				if err != nil {
					t.Fatal(err)
				}
				return m
			}
			entry := func() phyapi.MembershipEntry { return member().Entry }
			split := func() (fulapi.ExecutionOperation, error) {
				return run.ShortShip(d.ops, SplitHouseInOneStep{CommandID: "OP-RCV", TenantID: d.tenant, ActorID: "ops-1", ShipmentID: "SH-B",
					ObligationID: "OB-B", ObligationVersion: 1, Packs: 4, GrossWeight: kg(200), NewShipmentID: "SH-B2", ToConsolidationID: "C-2",
					Reason: "2 cartons go on the next flight", ReceivedPacksMoving: 2, FromLotID: "L-B", NewLotID: "L-B2", LabelReference: "LBL-SH-B2",
					LabelEvidence: d.evidence("WMS", "RELABEL-B2", 14), Weighing: &phyapi.Weighing{GrossWeight: kg(100), Method: phyapi.MethodScale,
						Evidence: d.evidence("SCALE-3", "W-L-B2", 14)}, OccurredAt: d.hours(14)})
			}
			o, err := split()
			if refuse > 0 {
				if err != nil || o.State != fulapi.OperationStopped || o.Steps[o.NextStep-1].Module != "COM" || entry().EntryNo != 2 {
					t.Fatalf("stopped after the cut, which the worker followed: %v %s, entry %d", err, steps(o), entry().EntryNo)
				}
			}
			switch {
			case name == again:
				d.must(d.phy.DetachHouse(d.ctx, phyapi.DetachHouse{CommandID: "out-B", TenantID: d.tenant, ActorID: "ops-2", ConsolidationID: "C-1", ShipmentID: "SH-B",
					ExpectedMembershipRevision: member().Revision, Reason: "WRONG_CONSOL", OccurredAt: d.hours(14)}))
				d.must(d.phy.AttachHouse(d.ctx, phyapi.AttachHouse{CommandID: "in-B", TenantID: d.tenant, ActorID: "ops-2", ConsolidationID: "C-1", ShipmentID: "SH-B",
					ExpectedMembershipRevision: member().Revision, OccurredAt: d.hours(14)}))
				o, err = split()
			case refuse > 0:
				p := d.plan("SH-B")
				if _, err = d.ful.AmendShipmentPlan(d.ctx, fulapi.AmendShipmentPlan{CommandID: "window-B", TenantID: d.tenant, ActorID: "planner-1", ShipmentID: "SH-B",
					ExpectedRevision: p.Revision, TransportMode: fulapi.ModeAir, Origin: iataCode("PVG"), Destination: iataCode("JFK"),
					DepartureWindow: kernel.ValidityInterval{From: d.departs, Until: d.departs.Add(60 * time.Hour)}, Reason: "the consignee waits longer",
					OccurredAt: d.hours(14)}); err != nil {
					t.Fatal(err)
				}
				if _, err = ful.ConfirmShipmentPlan(d.ctx, fulapi.ConfirmShipmentPlan{CommandID: "window-B-confirm", TenantID: d.tenant, ActorID: "planner-2",
					ShipmentID: "SH-B", ExpectedRevision: p.Revision + 1, OccurredAt: d.hours(14)}); err != nil {
					t.Fatal(err)
				}
				if entry().EntryNo != 3 {
					t.Fatalf("the worker followed the second change: entry %d", entry().EntryNo)
				}
				o, err = split()
			}
			if err != nil || o.State != fulapi.OperationDone || !strings.Contains(steps(o), "PHY:TransferLotPacks:DONE PHY:RefreshHouseIntent:DONE") {
				t.Fatalf("the short-shipment with received cartons: %v %s %+v", err, steps(o), o.Steps)
			}
			for lot, want := range map[string]int64{"L-B": 4, "L-B2": 2} {
				if l, err := d.phy.GetCargoLot(d.ctx, phyapi.GetCargoLot{TenantID: d.tenant, LotID: lot}); err != nil || l.HeldPacks != want {
					t.Errorf("lot %s: %+v %v, want %d packs", lot, l, err, want)
				}
			}
			if h, ok := d.house("AM-2", "SH-B2"); !ok || h.Pieces != 2 {
				t.Errorf("SH-B2 on AM-2: %+v %v", h, ok)
			}
		})
	}
}

func (d *oneStepDay) plan(shipment string) fulapi.ShipmentPlanSnapshotV2 {
	d.t.Helper()
	p, err := d.ful.GetShipmentPlanSnapshotV2(d.ctx, fulapi.GetShipmentPlanSnapshot{TenantID: d.tenant, ShipmentID: shipment})
	if err != nil {
		d.t.Fatal(err)
	}
	return p
}

// The owner's scenario 2 in one step (V2.115): the airline offloads 2 of SH-A's 6 cartons from C-1's flight and the
// forwarder takes them back from the terminal; the re-plan cuts SH-A to the 4 that flew, PHY refreshes it in the closed
// C-1 and the offload is accepted, AIR's HAWB of SH-A is refreshed to 4 pieces, and the rest, SH-A2, goes to C-2 on
// another master with a HAWB of its own. C-1 then reconciles.
func TestTheOffloadedPiecesAreReplannedInOneStepWithEveryContext(t *testing.T) {
	d := newOffloadDay(t, "one-step-replan-")
	ctx, tenant := d.ctx, d.tenant
	kg := func(n int64) kernel.Quantity { return kernel.Quantity{Unit: "KGM", Amount: n} }
	seaModule, err := d.platform.SEA(d.book, d.ful, allowAll{})
	if err != nil {
		t.Fatal(err)
	}
	run, err := NewOneStep(d.phy, d.ful, d.air, seaModule, d.book, d.com, d.platform.RunLocks())
	if err != nil {
		t.Fatal(err)
	}
	ops := identity.WithPrincipal(ctx, identity.Principal{TenantID: tenant, ActorID: "ops-1", Permissions: []string{"phy:*", "ful:*", "air:*", "sea:*", "book:*", "com:*"}})
	d.consolidation("C-2", d.departs.Add(30*time.Hour), 21)
	d.contexts.bookAir(t, d.book, "BK-2", "C-2", "781-23456786", d.departs.Add(30*time.Hour))
	if _, err = d.air.OpenAirMovement(ctx, airapi.OpenAirMovement{CommandID: "open-AM-2", TenantID: tenant, ActorID: "ops-1", MovementID: "AM-2",
		ConsolidationID: "C-2", BookingID: "BK-2", OccurredAt: d.hours(21)}); err != nil {
		t.Fatal(err)
	}
	replan := func(h int) (fulapi.ExecutionOperation, error) {
		return run.ReplanOffloaded(ops, SplitHouseInOneStep{CommandID: "OP-REPLAN-A", TenantID: tenant, ActorID: "ops-1", ShipmentID: "SH-A", ObligationID: "OB-A",
			ObligationVersion: 1, Packs: 4, GrossWeight: kg(200), NewShipmentID: "SH-A2", ToConsolidationID: "C-2",
			Reason: "2 cartons offloaded by the airline; re-planned on another master", OccurredAt: d.hours(h)})
	}
	// the pieces not taken back yet: refused before anything is recorded
	if _, err := replan(22); !errors.Is(err, ErrOneStepRequest) || !strings.Contains(err.Error(), "record the take-back first") {
		t.Fatalf("before the take-back: %v", err)
	}
	if _, err := d.ful.GetExecutionOperation(ctx, fulapi.GetExecutionOperation{TenantID: tenant, OperationID: "OP-REPLAN-A"}); !errors.Is(err, fulapi.ErrNotFound) {
		t.Fatalf("recorded although refused: %v", err)
	}
	var lineA int
	for _, l := range d.execution("X-1").Lines {
		if l.ShipmentID == "SH-A" {
			lineA = l.LineNo
		}
	}
	d.must(d.phy.RecordCargoUnloaded(ctx, phyapi.RecordCargoUnloaded{CommandID: "take-back", TenantID: tenant, ActorID: "wh-1", ExecutionID: "X-1",
		ExpectedRevision: d.execution("X-1").Revision, LineNo: lineA, Packs: 2, Reason: phyapi.ReversalOffloadedByForwarder,
		Evidence: d.evidence("PVG-EASTERN", "RELEASE-2CT", 23), OccurredAt: d.hours(23)}))
	o, err := replan(24)
	if err != nil || o.State != fulapi.OperationDone {
		t.Fatalf("the re-plan: %v %s", err, steps(o))
	}
	if h, ok := d.house("AM-1", "SH-A"); !ok || h.Pieces != 4 {
		t.Fatalf("SH-A's HAWB on AM-1: %+v %v", h, ok)
	}
	if h, ok := d.house("AM-2", "SH-A2"); !ok || h.HAWB == "" || h.Pieces != 2 {
		t.Fatalf("SH-A2 on AM-2: %+v %v", h, ok)
	}
	if open, err := d.phy.ListOpenDiscrepancies(ctx, phyapi.ListOpenDiscrepancies{TenantID: tenant, ConsolidationID: "C-1"}); err != nil || len(open) != 0 {
		t.Fatalf("C-1's open discrepancies: %v %+v", err, open)
	}
	c, err := d.phy.GetConsolidation(ctx, phyapi.GetConsolidation{TenantID: tenant, ConsolidationID: "C-1"})
	if err != nil {
		t.Fatal(err)
	}
	d.must(d.phy.ReconcileConsolidation(ctx, phyapi.ReconcileConsolidation{CommandID: "reconcile", TenantID: tenant, ActorID: "ops-1", ConsolidationID: "C-1",
		ExpectedRevision: c.Revision, OccurredAt: d.hours(25)}))
}

func (d *offloadDay) house(movement, shipment string) (airapi.House, bool) {
	d.t.Helper()
	m, err := d.air.GetAirMovement(d.ctx, airapi.GetAirMovement{TenantID: d.tenant, MovementID: movement})
	if err != nil {
		d.t.Fatal(err)
	}
	for _, h := range m.Houses {
		if h.ShipmentID == shipment {
			return h, true
		}
	}
	return airapi.House{}, false
}
