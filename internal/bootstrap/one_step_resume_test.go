package bootstrap

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// keptFUL holds one operation's record, kept from the request a run started with.
type keptFUL struct {
	*splitFUL
	kept *fulapi.ExecutionOperation
}

func (f *keptFUL) GetExecutionOperation(ctx context.Context, q fulapi.GetExecutionOperation) (fulapi.ExecutionOperation, error) {
	if f.kept == nil || f.kept.OperationID != q.OperationID {
		return fulapi.ExecutionOperation{}, fulapi.ErrNotFound
	}
	return *f.kept, nil
}

// V2.189 (二十 2): the request kept, read back, is the request asked: every kind's SHA-256 is the record's, so that run
// takes the resume for the same operation. A record that says otherwise, or keeps no request, is refused.
func TestTheRequestAnOperationKeepsIsTheOneAsked(t *testing.T) {
	o, split, book := splitOneStep()
	ful := &keptFUL{splitFUL: split}
	o.ful = ful
	book.changed = time.Now().Add(-time.Hour)
	at := time.Now().Add(-30 * time.Minute)
	damaged := int64(1)
	kg := kernel.Quantity{Unit: "KGM", Amount: 120}
	evidence := phyapi.Evidence{Source: "WMS", Reference: "RELABEL-1", OccurredAt: at.In(time.FixedZone("CST", 8*3600))}
	received := splitRequest("OP-RECEIVED", "C-L1", "BK-L2", 1)
	received.GrossWeight, received.Volume, received.RestPacks = kg, kernel.Quantity{Unit: "DMQ", Amount: 700}, 1
	received.RestGrossWeight, received.RestVolume = kernel.Quantity{Unit: "KGM", Amount: 80}, kernel.Quantity{Unit: "DMQ", Amount: 300}
	received.ReceivedPacksMoving, received.ReceivedDamaged, received.ReceivedDamagedCondition, received.ReceivedPackageType = 1, &damaged, "WET", "CT"
	received.ReceivedConditions = []phyapi.ConditionCount{{Condition: "WET", Packs: 1}}
	received.FromLotID, received.NewLotID, received.LabelReference, received.LabelEvidence = "L-HL2", "L-HL2-2", "LBL-2", evidence
	received.Weighing = &phyapi.Weighing{GrossWeight: kg, Method: "SCALE", Evidence: evidence}
	for name, run := range map[string]func() error{
		"replan": func() error {
			_, err := o.ReplanOffloaded(splitCtx(), splitRequest("OP-REPLAN", "C-L1", "BK-L2", 1))
			return err
		},
		"a split with received cartons": func() error {
			phy := o.phy.(*splitPHY)
			phy.lots = []phyapi.CargoLot{{LotID: "L-HL2", ShipmentID: "HL2", State: "RECEIVED", HeldPacks: 4, LoadedPacks: 3}}
			defer func() { phy.lots = nil }()
			_, err := o.ReplanOffloaded(splitCtx(), received)
			return err
		},
		"release": func() error {
			_, err := o.ReleaseBooking(splitCtx(), ReleaseBookingInOneStep{CommandID: "OP-RELEASE", TenantID: "T", ActorID: "ops", BookingID: "BK-L3", Reason: "it leaves <the> master",
				OccurredAt: at})
			return err
		},
		"booking change": func() error {
			_, err := o.FollowBookingChange(splitCtx(), FollowBookingChangeInOneStep{CommandID: "OP-CHANGE", TenantID: "T", ActorID: "ops", BookingID: "BK-L1",
				Reason: bookapi.CapacityScheduleChange, Answer: bookapi.Answer{Channel: bookapi.ChannelEmail, Evidence: bookapi.Evidence{SHA256: strings.Repeat("5b", 32),
					StorageID: "mail/x.eml", MediaType: "message/rfc822", CapturedAt: evidence.OccurredAt}},
				Lines: []bookapi.CapacityLine{{Capacity: bookapi.Capacity{Pieces: 20, GrossWeight: kg}, Legs: []bookapi.ConfirmedLeg{{Flight: "MU587",
					ETD: evidence.OccurredAt, ETA: at.Add(14 * time.Hour)}}}}, OccurredAt: at})
			return err
		},
	} {
		ful.kept, split.started = nil, nil
		if err := run(); !errors.Is(err, errSplitPlanned) || split.started == nil {
			t.Fatalf("%s: not planned: %v", name, err)
		}
		c := *split.started
		if !strings.HasPrefix(c.Request, "{") {
			t.Fatalf("%s: the request kept: %q", name, c.Request)
		}
		record := fulapi.ExecutionOperation{OperationID: c.OperationID, Kind: c.Kind, State: fulapi.OperationStopped, RequestSHA256: c.RequestSHA256, Request: c.Request,
			RequestedBy: "ops", ConsolidationID: c.ConsolidationID} // no step left, so that a run taken for the same operation answers the record
		resume := func(actor string) error {
			_, err := o.Resume(splitCtx(), ResumeOperationInOneStep{CommandID: "R-1", TenantID: "T", ActorID: actor, OperationID: c.OperationID, OccurredAt: time.Now()})
			return err
		}
		ful.kept = &record
		if err := resume("ops"); err != nil {
			t.Errorf("%s: gone on with: %v", name, err)
		}
		if err := resume("someone"); !errors.Is(err, fulapi.ErrUnauthorized) {
			t.Errorf("%s: by someone else: %v", name, err)
		}
		record.RequestSHA256 = strings.Repeat("0", 64)
		if err := resume("ops"); !errors.Is(err, fulapi.ErrIdempotencyConflict) {
			t.Errorf("%s: a record of another request: %v", name, err)
		}
		record.Request = ""
		if err := resume("ops"); !errors.Is(err, ErrOneStepNoRequest) {
			t.Errorf("%s: no request kept: %v", name, err)
		}
	}
}
