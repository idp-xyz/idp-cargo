package bootstrap

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgxpool"
	airapi "go.idp.xyz/idp-cargo/internal/contexts/air/api"
	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
	comapi "go.idp.xyz/idp-cargo/internal/contexts/com/api"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	seaapi "go.idp.xyz/idp-cargo/internal/contexts/sea/api"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// One-step operations (stage 4, V2.114; the owner's acceptance criteria in 验收标准_阶段4_执行中的异常.md, "做法"). No
// module may call PHY, FUL and AIR or SEA together, so the platform runs an operation that spans them, as it runs a
// customer's onboarding: in a fixed order of steps (PHY, then FUL, then AIR or SEA; for a booking change BOOK, then AIR or
// SEA, then FUL), each committed in its own module under the person's own identity and permissions, which the platform
// checks for every step before it records anything. FUL keeps the operation's record: the request, the steps planned, and
// for each step the command issued (its id and payload, recorded before it is sent) and the module's refusal.
//
// The request's id (Idempotency-Key) is the operation's id. Sent again, the same request finishes the operation: a step
// whose outcome is not recorded is sent again unchanged, so a module that committed it answers its stored receipt and
// does it never twice; a refused step is prepared again (from the modules' state then) as its next attempt; the steps
// planned at the first sending stay the plan. A step refused because its record changed meanwhile is prepared again in the
// same run, stepTries times at most, and a refresh the worker did first is done (V2.189).
// Nothing is rolled back: a refused step stops the operation, which waits on
// FUL's list of operations (STOPPED, with the step and the refusal) until it is sent again or abandoned by whoever asked
// for it. Infrastructure failures (a module unreachable) are answered as they are, and leave the step as issued.

// The modules' commands and queries the operations use.
type (
	OneStepPHY interface {
		AttachHouse(context.Context, phyapi.AttachHouse) (phyapi.Receipt, error)
		AttachSplitHouse(context.Context, phyapi.AttachSplitHouse) (phyapi.Receipt, error) // V2.127
		TransferHouse(context.Context, phyapi.TransferHouse) (phyapi.Receipt, error)
		GetConsolMembership(context.Context, phyapi.GetConsolMembership) (phyapi.ConsolMembership, error)
		GetConsolidation(context.Context, phyapi.GetConsolidation) (phyapi.Consolidation, error)
		// the split of a house (V2.115)
		RefreshHouseIntent(context.Context, phyapi.RefreshHouseIntent) (phyapi.Receipt, error)
		ResolveLoadingDiscrepancy(context.Context, phyapi.ResolveLoadingDiscrepancy) (phyapi.Receipt, error)
		ListOpenDiscrepancies(context.Context, phyapi.ListOpenDiscrepancies) ([]phyapi.OpenDiscrepancy, error)
		ListShipmentCargoLots(context.Context, phyapi.ListShipmentCargoLots) ([]phyapi.CargoLot, error) // V2.128
		GetCargoLot(context.Context, phyapi.GetCargoLot) (phyapi.CargoLot, error)                       // V2.128
		TransferLotPacks(context.Context, phyapi.TransferLotPacks) (phyapi.Receipt, error)              // V2.128
		CheckLotTransfer(context.Context, phyapi.CheckLotTransfer) error                                // V2.128 (八.7d 3)
		GetLoadExecution(context.Context, phyapi.GetLoadExecution) (phyapi.LoadExecution, error)
		GetPhysicalCostBasis(context.Context, phyapi.GetPhysicalCostBasis) (phyapi.PhysicalCostBasis, error)
	}
	OneStepFUL interface {
		fulapi.Commands // the split of a house (V2.115): its part changed, the rest planned and confirmed
		GetShipmentPlanSnapshotV2(context.Context, fulapi.GetShipmentPlanSnapshot) (fulapi.ShipmentPlanSnapshotV2, error)
		fulapi.ConsolAttachmentCommands
		fulapi.CapacityCommands
		fulapi.LoadEvidenceCommands // a re-plan after an offload takes PHY's evidence again (V2.117)
		fulapi.ExecutionQueries
		fulapi.ExecutionOperationCommands
		fulapi.ExecutionOperationQueries
	}
	OneStepAIR interface {
		AssociateHouseWaybill(context.Context, airapi.AssociateHouseWaybill) (airapi.Receipt, error)
		EndHouseWaybillAssociation(context.Context, airapi.EndHouseWaybillAssociation) (airapi.Receipt, error)
		LinkCarrierBooking(context.Context, airapi.LinkCarrierBooking) (airapi.Receipt, error)
		GetAirMovement(context.Context, airapi.GetAirMovement) (airapi.AirMovement, error)
		RefreshHouseWaybillFacts(context.Context, airapi.RefreshHouseWaybillFacts) (airapi.Receipt, error)
		GetHawbSeries(context.Context, airapi.GetHawbSeries) (airapi.HawbSeries, error)            // V2.127's review, M1
		UnlinkCarrierBooking(context.Context, airapi.UnlinkCarrierBooking) (airapi.Receipt, error) // V2.129 (八.6d 1)
		airapi.ConsolidationMovementQueries
	}
	OneStepSEA interface {
		AssociateHouseBill(context.Context, seaapi.AssociateHouseBill) (seaapi.Receipt, error)
		EndHouseBillAssociation(context.Context, seaapi.EndHouseBillAssociation) (seaapi.Receipt, error)
		LinkCarrierBooking(context.Context, seaapi.LinkCarrierBooking) (seaapi.Receipt, error)
		GetOceanMovement(context.Context, seaapi.GetOceanMovement) (seaapi.OceanMovement, error)
		RefreshHouseBillFacts(context.Context, seaapi.RefreshHouseBillFacts) (seaapi.Receipt, error)
		seaapi.ConsolidationMovementQueries
	}
	OneStepBOOK interface {
		RecordCarrierChange(context.Context, bookapi.RecordCarrierChange) (bookapi.Receipt, error)
		GetCarrierBooking(context.Context, bookapi.GetCarrierBooking) (bookapi.CarrierBooking, error)
		WithdrawMAWB(context.Context, bookapi.WithdrawMAWB) (bookapi.Receipt, error) // V2.129 (八.6d 1)
	}
	// OneStepCOM reserves an obligation for the shipment a split makes (V2.115).
	OneStepCOM interface {
		ReserveObligationForFulfillment(context.Context, comapi.ReserveObligationForFulfillment) (comapi.Receipt, error)
	}
)

// OneStepRuns lets one runner at a time run an operation: Hold takes the operation's run lock, or answers that another
// runner holds it.
type OneStepRuns interface {
	Hold(ctx context.Context, tenant, operation string) (RunHeld, error)
}

// RunHeld is a run lock held: Check tells whether it is held still, Release gives it back.
type RunHeld interface {
	Check(ctx context.Context) error
	Release()
}

// OneStep runs one-step operations.
type OneStep struct {
	phy  OneStepPHY
	ful  OneStepFUL
	air  OneStepAIR
	sea  OneStepSEA
	book OneStepBOOK
	com  OneStepCOM
	runs OneStepRuns
}

// NewOneStep composes the modules an operation spans and the run lock.
func NewOneStep(phy OneStepPHY, ful OneStepFUL, air OneStepAIR, sea OneStepSEA, book OneStepBOOK, com OneStepCOM, runs OneStepRuns) (*OneStep, error) {
	if phy == nil || ful == nil || air == nil || sea == nil || book == nil || com == nil || runs == nil {
		return nil, errors.New("bootstrap: one-step operations need PHY, FUL, AIR, SEA, BOOK, COM and the run lock")
	}
	return &OneStep{phy: phy, ful: ful, air: air, sea: sea, book: book, com: com, runs: runs}, nil
}

// RunLocks is the run lock of one-step operations on the platform's database: a session advisory lock on
// cargo_ful.operation_run_key, held on a connection of its own while the operation runs, from a small pool of its own
// (never the modules'), so that a runner that dies gives it back with its connection. FUL's database refuses to abandon
// an operation whose lock is held. A runner waits at most runLockWait for a connection.
type RunLocks struct{ Pool *pgxpool.Pool }

const (
	runLockConns = 8
	runLockWait  = 2 * time.Second
)

// ErrOperationBeingRun answers a request whose operation another runner runs now. Its code is a sentinel's beside the
// conflict (V2.182's review, M9: in the wrapper's text httpapi never read it, and the UI took it for a stale revision).
var ErrOperationBeingRun = fmt.Errorf("%w: %w", fulapi.ErrConflict,
	errors.New("bootstrap: ONE_STEP_RUNNING: the operation is being run; send the request again once it ends"))

// ErrRunLocksBusy answers a request when as many one-step operations as there are run-lock connections run already.
var ErrRunLocksBusy = fmt.Errorf("%w: %w", fulapi.ErrConflict,
	errors.New("bootstrap: ONE_STEP_BUSY: as many one-step operations as the platform runs at once are running; send the request again"))

// ErrOneStepOutcomeUnknown answers a request whose issued step's outcome is not known (a command sent before may have
// been committed): the same request, sent again, finds out (V2.182's review, M9).
var ErrOneStepOutcomeUnknown = errors.New("bootstrap: ONE_STEP_OUTCOME_UNKNOWN: the outcome of a step is not known; send the request again")

// heldRun is a run lock held: Check tells whether its connection still holds it; Release gives it back.
type heldRun struct {
	conn              *pgxpool.Conn
	tenant, operation string
}

func (l RunLocks) Hold(ctx context.Context, tenant, operation string) (RunHeld, error) {
	wait, cancel := context.WithTimeout(ctx, runLockWait)
	defer cancel()
	conn, err := l.Pool.Acquire(wait)
	if err != nil {
		if ctx.Err() == nil && errors.Is(err, context.DeadlineExceeded) {
			return nil, ErrRunLocksBusy
		}
		return nil, err
	}
	var held bool
	if err = conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(cargo_ful.operation_run_key($1, $2))`, tenant, operation).Scan(&held); err != nil || !held {
		conn.Release()
		if err == nil {
			err = ErrOperationBeingRun
		}
		return nil, err
	}
	return &heldRun{conn: conn, tenant: tenant, operation: operation}, nil
}

// Check reads the lock on its connection: a connection lost has lost the lock, and the run stops before its next step.
func (h *heldRun) Check(ctx context.Context) error {
	var held bool
	err := h.conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_locks WHERE locktype = 'advisory' AND pid = pg_backend_pid() AND granted
        AND ((classid::bigint << 32) | objid::bigint) = cargo_ful.operation_run_key($1, $2))`, h.tenant, h.operation).Scan(&held)
	if err == nil && !held {
		err = errors.New("bootstrap: the run lock of the one-step operation was lost; send the request again")
	}
	return err
}

func (h *heldRun) Release() {
	_, _ = h.conn.Exec(context.Background(), `SELECT pg_advisory_unlock(cargo_ful.operation_run_key($1, $2))`, h.tenant, h.operation)
	h.conn.Release()
}

// RunLocks is the platform's run lock of one-step operations.
func (p *Platform) RunLocks() RunLocks { return RunLocks{Pool: p.locks} }

// AttachHouseInOneStep attaches a house to a consolidation: PHY attaches it, FUL records it, and AIR or SEA associates
// its house bill with the consolidation's open movement when there is one (the house keeps its number under the legal
// entity; else HouseBill, or the next of the series when empty).
type AttachHouseInOneStep struct {
	CommandID       string
	TenantID        string
	ActorID         string
	ConsolidationID string
	ShipmentID      string
	HouseBill       string
	OccurredAt      time.Time
}

// ChangeConsolidationInOneStep moves a house to another consolidation of the same mode and route: PHY transfers it
// (with PHY's reason), FUL records it, AIR or SEA ends its house bill's association with the open movement of the
// consolidation it leaves and associates it with the other's, under the same number.
type ChangeConsolidationInOneStep struct {
	CommandID         string
	TenantID          string
	ActorID           string
	ConsolidationID   string
	ToConsolidationID string
	ShipmentID        string
	Reason            string
	ReasonText        string
	OccurredAt        time.Time
}

// FollowBookingChangeInOneStep records the carrier's change of a booking and follows it: BOOK records it (as
// RecordCarrierChange), AIR or SEA links the consolidation's open movement to it again, and FUL links the main carriage of
// every house of the consolidation to it again, on the line it was linked to (or the booking's only line). A departure
// outside a house's window then waits for the customer's answer (V2.110).
type FollowBookingChangeInOneStep struct {
	CommandID  string
	TenantID   string
	ActorID    string
	BookingID  string
	Reason     string
	Answer     bookapi.Answer
	Lines      []bookapi.CapacityLine
	OccurredAt time.Time
}

// SplitHouseInOneStep splits a house (V2.115; the owner's "交货前短装" and "交货后甩货改配"): the house keeps the
// pieces that stay (Packs, GrossWeight, Volume of the obligation it plans), and the rest of the obligation becomes the
// shipment NewShipmentID, on the house's route and window, attached to ToConsolidationID when named. In order: FUL changes
// the house's part and confirms its plan; COM reserves the obligation for the new shipment, which FUL creates, plans and
// confirms; PHY refreshes the house in its consolidation and FUL records it; after an offload PHY's open offload
// discrepancies of the house are accepted (Reason); AIR or SEA refreshes the house bill; then PHY, FUL and AIR or SEA
// attach the new shipment to ToConsolidationID. Before the tender (ShortShip) the consolidation is open; after an
// offload (ReplanOffloaded) it is closed and the forwarder has taken the pieces back from the carrier first (PHY's
// RecordCargoUnloaded, OFFLOADED_BY_FORWARDER), or, in a consolidation that plans ULDs (V2.126; 验收标准 八.7b), the
// house keeps at least what is loaded and part or all of the rest moves, with no airline report; the airline's offloads
// are accepted only when something was taken back.
type SplitHouseInOneStep struct {
	CommandID         string
	TenantID          string
	ActorID           string
	ShipmentID        string
	ObligationID      string
	ObligationVersion int64
	Packs             int64
	GrossWeight       kernel.Quantity
	Volume            kernel.Quantity
	NewShipmentID     string
	ToConsolidationID string
	Reason            string
	// RestPacks, RestGrossWeight and RestVolume are the pieces that move, stated when the house plans part of a larger
	// obligation: they are the house's part less what it keeps. When the house plans the whole obligation they are left
	// empty, and the new shipment plans all that the obligation leaves, which is exactly what was cut.
	RestPacks       int64
	RestGrossWeight kernel.Quantity
	RestVolume      kernel.Quantity
	// ToBookingID and ToCapacityLine (V2.127; 验收标准 八.7a) link the new shipment to another booking's line. With
	// ToConsolidationID the house's own (a CLOSED air consolidation that plans ULDs), the new shipment stays in it as a
	// house of its own (PHY's AttachSplitHouse), under the consolidation's master with a house bill of its own.
	ToBookingID    string
	ToCapacityLine int
	// ReceivedPacksMoving (V2.128; 验收标准 八.7c) is how many of the pieces that move were received: they move from the
	// house's lot FromLotID to the new shipment's lot NewLotID at its facility, under the new labels (LabelReference,
	// LabelEvidence), weighed (Weighing) unless all the lot holds moves; the rest are short, which the new shipment
	// expects. In a consolidation that plans ULDs the pieces that move are received ones up to what the lot holds free,
	// the rest short ones up to what the house is short.
	ReceivedPacksMoving int64
	// ReceivedDamaged of the received pieces that move are not in good condition, as ReceivedDamagedCondition (since V2.138
	// a combination the lot holds them in; empty: its only one not good); stated (0 included) when the lot holds such
	// cartons (八.7d 1)
	ReceivedDamaged          *int64
	ReceivedDamagedCondition string
	// ReceivedConditions (since V2.139) are the received pieces that move by combination, GOOD included, adding up to
	// ReceivedPacksMoving; given, they replace ReceivedDamaged and ReceivedDamagedCondition.
	ReceivedConditions  []phyapi.ConditionCount `json:",omitempty"`
	ReceivedPackageType string                  // empty: the lot's first line's
	FromLotID           string
	NewLotID            string
	Weighing            *phyapi.Weighing
	LabelReference      string
	LabelEvidence       phyapi.Evidence
	OccurredAt          time.Time
}

func (o *OneStep) ShortShip(ctx context.Context, r SplitHouseInOneStep) (fulapi.ExecutionOperation, error) {
	return o.split(ctx, r, fulapi.OperationShortShip)
}

func (o *OneStep) ReplanOffloaded(ctx context.Context, r SplitHouseInOneStep) (fulapi.ExecutionOperation, error) {
	return o.split(ctx, r, fulapi.OperationReplanOffloaded)
}

func (o *OneStep) split(ctx context.Context, r SplitHouseInOneStep, kind string) (fulapi.ExecutionOperation, error) {
	if r.NewShipmentID == "" || r.NewShipmentID == r.ShipmentID || strings.TrimSpace(r.Reason) == "" || utf8.RuneCountInString(r.Reason) > 500 {
		return fulapi.ExecutionOperation{}, fmt.Errorf("%w: the new shipment's id, other than the house's, and the reason (at most 500 characters)", ErrOneStepRequest)
	}
	// the consolidation the house leaves: the record's once the operation exists, else the house's now
	from := ""
	if rec, err := o.ful.GetExecutionOperation(ctx, fulapi.GetExecutionOperation{TenantID: r.TenantID, OperationID: r.CommandID}); err == nil {
		from = rec.ConsolidationID
	} else if !errors.Is(err, fulapi.ErrNotFound) {
		return fulapi.ExecutionOperation{}, err
	}
	if from == "" {
		m, err := o.phy.GetConsolMembership(ctx, phyapi.GetConsolMembership{TenantID: r.TenantID, ShipmentID: r.ShipmentID})
		if err != nil {
			return fulapi.ExecutionOperation{}, err
		}
		if from = m.Consolidation.ConsolidationID; !m.Live || from == "" {
			return fulapi.ExecutionOperation{}, fmt.Errorf("%w: house %s is in no consolidation", ErrOneStepRequest, r.ShipmentID)
		}
	}
	part, err := canonical(struct {
		Packs                       int64
		GrossWeight, Volume         kernel.Quantity
		RestPacks                   int64
		RestGrossWeight, RestVolume kernel.Quantity
	}{r.Packs, r.GrossWeight, r.Volume, r.RestPacks, r.RestGrossWeight, r.RestVolume})
	if err != nil {
		return fulapi.ExecutionOperation{}, err
	}
	op := operation{id: r.CommandID, tenant: r.TenantID, actor: r.ActorID, at: r.OccurredAt, kind: kind, request: r,
		sha:           requestSHA(kind, r.ShipmentID, r.ObligationID, fmt.Sprint(r.ObligationVersion), part, r.NewShipmentID, r.ToConsolidationID, r.Reason),
		consolidation: from, to: r.ToConsolidationID, toBooking: r.ToBookingID, shipments: []string{r.ShipmentID, r.NewShipmentID}}
	if r.ToConsolidationID == from { // V2.127: split within the consolidation; FUL records a target only when it is another
		op.to = ""
	}
	if r.ToBookingID != "" || r.ToCapacityLine != 0 { // V2.127: part of the request, as old requests hash as before
		op.sha = requestSHA(kind, r.ShipmentID, r.ObligationID, fmt.Sprint(r.ObligationVersion), part, r.NewShipmentID, r.ToConsolidationID, r.Reason,
			r.ToBookingID, fmt.Sprint(r.ToCapacityLine))
	}
	if r.ReceivedPacksMoving != 0 { // V2.128: part of the request, as old requests hash as before
		lot, err := canonical(struct {
			Received               int64
			Damaged                *int64
			DamagedAs, PackageType string
			From, To, Label        string
			Weighing               *phyapi.Weighing
			Evidence               phyapi.Evidence
			Conditions             []phyapi.ConditionCount `json:",omitempty"` // since V2.139
		}{r.ReceivedPacksMoving, r.ReceivedDamaged, r.ReceivedDamagedCondition, r.ReceivedPackageType, r.FromLotID, r.NewLotID, r.LabelReference, r.Weighing, r.LabelEvidence,
			r.ReceivedConditions})
		if err != nil {
			return fulapi.ExecutionOperation{}, err
		}
		op.sha = requestSHA(kind, op.sha, lot)
	}
	op.plan = func(ctx context.Context) ([]fulapi.OperationStepPlan, []string, error) {
		mode, err := o.mode(ctx, r.TenantID, from)
		if err != nil {
			return nil, nil, err
		}
		offULDs, takenBack, err := o.splittable(ctx, r, kind, from)
		if err != nil {
			return nil, nil, err
		}
		steps := []fulapi.OperationStepPlan{{Module: "FUL", Command: "ChangeShipmentPart", Subject: r.ShipmentID},
			{Module: "FUL", Command: "ConfirmShipmentPlan", Subject: r.ShipmentID}, {Module: "COM", Command: "ReserveObligationForFulfillment", Subject: r.NewShipmentID},
			{Module: "FUL", Command: "CreateShipmentFromObligation", Subject: r.NewShipmentID}, {Module: "FUL", Command: "AmendShipmentPlan", Subject: r.NewShipmentID},
			{Module: "FUL", Command: "ConfirmShipmentPlan", Subject: r.NewShipmentID}, {Module: "PHY", Command: "RefreshHouseIntent", Subject: r.ShipmentID},
			{Module: "FUL", Command: "RecordConsolAttachment", Subject: r.ShipmentID}}
		if r.ReceivedPacksMoving > 0 { // V2.128: the received cartons move to the new shipment's lot once FUL plans it
			steps = slices.Insert(steps, 6, fulapi.OperationStepPlan{Module: "PHY", Command: "TransferLotPacks", Subject: r.FromLotID})
		}
		if kind == fulapi.OperationReplanOffloaded {
			open, err := o.phy.ListOpenDiscrepancies(ctx, phyapi.ListOpenDiscrepancies{TenantID: r.TenantID, ConsolidationID: from, ShipmentID: r.ShipmentID, Limit: 50})
			if err != nil {
				return nil, nil, err
			}
			for _, d := range open {
				if offULDs && !takenBack {
					break // nothing taken back: the airline's offloads stay open (V2.126's review of the rework, M4)
				}
				subject := fmt.Sprintf("%s/%d", d.ExecutionID, d.DiscrepancyNo)
				if d.Kind == phyapi.LoadOffloaded && len(subject) > 128 {
					return nil, nil, fmt.Errorf("%w: load execution %s's id is too long for a step's subject", ErrOneStepRequest, d.ExecutionID)
				}
				if d.Kind == phyapi.LoadOffloaded {
					steps = append(steps, fulapi.OperationStepPlan{Module: "PHY", Command: "ResolveLoadingDiscrepancy", Subject: subject})
				}
			}
			if steps[len(steps)-1].Command != "ResolveLoadingDiscrepancy" && !offULDs {
				// a consolidation that plans ULDs (V2.126, 八.7b) re-plans what is not loaded, with no airline offload report
				return nil, nil, fmt.Errorf("%w: house %s has no open offload in %s", ErrOneStepRequest, r.ShipmentID, from)
			}
			// FUL, holding the evidence of the tender, takes PHY's evidence again (the pieces taken back no longer
			// loaded), so that AIR's house bill is refreshed to what flew (V2.117)
			x, err := o.ful.GetShipmentExecution(ctx, fulapi.GetShipmentExecution{TenantID: r.TenantID, ShipmentID: r.ShipmentID})
			if err != nil {
				return nil, nil, err
			}
			if x.EvidenceVersion > 0 {
				steps = append(steps, fulapi.OperationStepPlan{Module: "FUL", Command: "RecordVerifiedLoadEvidence", Subject: r.ShipmentID})
			}
		}
		movement, err := o.movement(ctx, mode, r.TenantID, from)
		if err != nil {
			return nil, nil, err
		}
		if associated, err := o.associated(ctx, mode, r.TenantID, movement, r.ShipmentID); err != nil {
			return nil, nil, err
		} else if associated && mode == "SEA" {
			steps = append(steps, fulapi.OperationStepPlan{Module: "SEA", Command: "RefreshHouseBillFacts", Subject: movement})
		} else if associated {
			steps = append(steps, fulapi.OperationStepPlan{Module: "AIR", Command: "RefreshHouseWaybillFacts", Subject: movement})
		}
		if r.ToConsolidationID == "" {
			return steps, nil, nil
		}
		if other, err := o.mode(ctx, r.TenantID, r.ToConsolidationID); err != nil {
			return nil, nil, err
		} else if other != mode {
			return nil, nil, fmt.Errorf("%w: consolidation %s is %s, %s %s", ErrOneStepRequest, r.ToConsolidationID, other, from, mode)
		}
		attach, subject := "AttachHouse", r.NewShipmentID
		if r.ToConsolidationID == from {
			// V2.127: it stays in the consolidation, on another booking, split from the entry the refresh of this
			// operation ends: the house's live entry now, named in the step's subject (八.6b 1; the plan is made once)
			m, err := o.phy.GetConsolMembership(ctx, phyapi.GetConsolMembership{TenantID: r.TenantID, ShipmentID: r.ShipmentID})
			if err != nil {
				return nil, nil, err
			}
			if !m.Live || m.Entry.ConsolidationID != from {
				return nil, nil, fmt.Errorf("%w: house %s is not live in %s", ErrOneStepRequest, r.ShipmentID, from)
			}
			attach, subject = "AttachSplitHouse", fmt.Sprintf("%s/%d", r.NewShipmentID, m.Entry.EntryNo)
			if len(subject) > 128 {
				return nil, nil, fmt.Errorf("%w: shipment %s's id is too long for a step's subject", ErrOneStepRequest, r.NewShipmentID)
			}
		}
		steps = append(steps, fulapi.OperationStepPlan{Module: "PHY", Command: attach, Subject: subject},
			fulapi.OperationStepPlan{Module: "FUL", Command: "RecordConsolAttachment", Subject: r.NewShipmentID})
		if r.ToBookingID != "" {
			steps = append(steps, fulapi.OperationStepPlan{Module: "FUL", Command: "LinkCarrierCapacity", Subject: r.NewShipmentID})
		}
		if to, err := o.movement(ctx, mode, r.TenantID, r.ToConsolidationID); err != nil {
			return nil, nil, err
		} else if to != "" {
			steps = append(steps, associate(mode, to))
		}
		return steps, nil, nil
	}
	op.prepare = func(ctx context.Context, s fulapi.OperationStepPlan, id string) (any, error) {
		switch s.Command {
		case "ChangeShipmentPart":
			rev, err := o.shipmentRevision(ctx, r.TenantID, r.ShipmentID)
			return fulapi.ChangeShipmentPart{CommandID: id, TenantID: r.TenantID, ActorID: r.ActorID, ShipmentID: r.ShipmentID, ExpectedRevision: rev,
				ObligationID: r.ObligationID, ObligationVersion: r.ObligationVersion, Packs: r.Packs, GrossWeight: r.GrossWeight, Volume: r.Volume, Reason: r.Reason,
				OccurredAt: r.OccurredAt}, err
		case "ConfirmShipmentPlan":
			rev, err := o.shipmentRevision(ctx, r.TenantID, s.Subject)
			return fulapi.ConfirmShipmentPlan{CommandID: id, TenantID: r.TenantID, ActorID: r.ActorID, ShipmentID: s.Subject, ExpectedRevision: rev,
				OccurredAt: r.OccurredAt}, err
		case "ReserveObligationForFulfillment":
			return comapi.ReserveObligationForFulfillment{CommandID: id, TenantID: r.TenantID, ActorID: r.ActorID, ObligationID: r.ObligationID,
				ObligationVersion: r.ObligationVersion, ShipmentID: r.NewShipmentID, OccurredAt: r.OccurredAt}, nil
		case "CreateShipmentFromObligation": // the pieces that move: as stated, or all that the obligation leaves
			return fulapi.CreateShipmentFromObligation{CommandID: id, TenantID: r.TenantID, ActorID: r.ActorID, ShipmentID: r.NewShipmentID,
				ObligationID: r.ObligationID, ObligationVersion: r.ObligationVersion, Packs: r.RestPacks, GrossWeight: r.RestGrossWeight, Volume: r.RestVolume,
				OccurredAt: r.OccurredAt}, nil
		case "AmendShipmentPlan": // the rest on the house's route and window
			p, perr := o.ful.GetShipmentPlanSnapshotV2(ctx, fulapi.GetShipmentPlanSnapshot{TenantID: r.TenantID, ShipmentID: r.ShipmentID})
			rev, err := o.shipmentRevision(ctx, r.TenantID, r.NewShipmentID)
			return fulapi.AmendShipmentPlan{CommandID: id, TenantID: r.TenantID, ActorID: r.ActorID, ShipmentID: r.NewShipmentID, ExpectedRevision: rev,
				TransportMode: p.TransportMode, ContainerMode: p.ContainerMode, Origin: p.Origin, Destination: p.Destination, DepartureWindow: p.DepartureWindow,
				Reason: r.Reason, OccurredAt: r.OccurredAt}, errors.Join(perr, err)
		case "RefreshHouseIntent":
			rev, err := o.membershipRevision(ctx, r.TenantID, r.ShipmentID)
			return phyapi.RefreshHouseIntent{CommandID: id, TenantID: r.TenantID, ActorID: r.ActorID, ConsolidationID: from, ShipmentID: r.ShipmentID,
				ExpectedMembershipRevision: rev, OccurredAt: r.OccurredAt}, err
		case "RecordConsolAttachment":
			consolidation := from
			if s.Subject == r.NewShipmentID {
				consolidation = r.ToConsolidationID
			}
			rev, err := o.shipmentRevision(ctx, r.TenantID, s.Subject)
			return fulapi.RecordConsolAttachment{CommandID: id, TenantID: r.TenantID, ActorID: r.ActorID, ShipmentID: s.Subject, ExpectedRevision: rev,
				ConsolidationID: consolidation, OccurredAt: r.OccurredAt}, err
		case "ResolveLoadingDiscrepancy":
			cut := strings.LastIndex(s.Subject, "/")
			execution, no := s.Subject[:max(cut, 0)], s.Subject[cut+1:]
			n, cerr := strconv.Atoi(no)
			x, err := o.phy.GetLoadExecution(ctx, phyapi.GetLoadExecution{TenantID: r.TenantID, ExecutionID: execution})
			cmd := phyapi.ResolveLoadingDiscrepancy{CommandID: id, TenantID: r.TenantID, ActorID: r.ActorID, ExecutionID: execution, ExpectedRevision: x.Revision,
				DiscrepancyNo: n, Resolution: phyapi.ResolvedByAccepted, Reason: r.Reason, OccurredAt: r.OccurredAt}
			for _, d := range x.Discrepancies {
				if err == nil && cerr == nil && d.DiscrepancyNo == n && d.Resolution != "" {
					return cmd, errStepDone // resolved meanwhile: nothing left to do
				}
			}
			return cmd, errors.Join(cerr, err)
		case "RecordVerifiedLoadEvidence":
			rev, err := o.shipmentRevision(ctx, r.TenantID, r.ShipmentID)
			return fulapi.RecordVerifiedLoadEvidence{CommandID: id, TenantID: r.TenantID, ActorID: r.ActorID, ShipmentID: r.ShipmentID, ExpectedRevision: rev,
				OccurredAt: r.OccurredAt}, err
		case "RefreshHouseWaybillFacts":
			rev, err := o.movementRevision(ctx, "AIR", r.TenantID, s.Subject)
			return airapi.RefreshHouseWaybillFacts{CommandID: id, TenantID: r.TenantID, ActorID: r.ActorID, MovementID: s.Subject, ExpectedRevision: rev,
				ShipmentID: r.ShipmentID, OccurredAt: r.OccurredAt}, err
		case "RefreshHouseBillFacts":
			rev, err := o.movementRevision(ctx, "SEA", r.TenantID, s.Subject)
			return seaapi.RefreshHouseBillFacts{CommandID: id, TenantID: r.TenantID, ActorID: r.ActorID, MovementID: s.Subject, ExpectedRevision: rev,
				ShipmentID: r.ShipmentID, OccurredAt: r.OccurredAt}, err
		case "AttachHouse":
			rev, err := o.membershipRevision(ctx, r.TenantID, r.NewShipmentID)
			return phyapi.AttachHouse{CommandID: id, TenantID: r.TenantID, ActorID: r.ActorID, ConsolidationID: r.ToConsolidationID, ShipmentID: r.NewShipmentID,
				ExpectedMembershipRevision: rev, OccurredAt: r.OccurredAt}, err
		case "TransferLotPacks":
			lot, err := o.phy.GetCargoLot(ctx, phyapi.GetCargoLot{TenantID: r.TenantID, LotID: r.FromLotID})
			return phyapi.TransferLotPacks{CommandID: id, TenantID: r.TenantID, ActorID: r.ActorID, LotID: r.FromLotID, ExpectedRevision: lot.Revision,
				ToLotID: r.NewLotID, ToShipmentID: r.NewShipmentID, Packs: r.ReceivedPacksMoving, DamagedPacks: r.ReceivedDamaged,
				DamagedCondition: r.ReceivedDamagedCondition, Conditions: r.ReceivedConditions,
				PackageType: r.ReceivedPackageType, Weighing: r.Weighing, LabelReference: r.LabelReference,
				Evidence: r.LabelEvidence, OperationID: r.CommandID, OccurredAt: r.OccurredAt}, err // the operation's id is the request's (V2.141, LT-5)
		case "AttachSplitHouse":
			rev, err := o.membershipRevision(ctx, r.TenantID, r.NewShipmentID)
			cut := strings.LastIndex(s.Subject, "/")
			no, perr := strconv.Atoi(s.Subject[cut+1:])
			if cut < 0 || perr != nil {
				return nil, fmt.Errorf("%w: step subject %q names no entry", ErrOneStepRequest, s.Subject)
			}
			return phyapi.AttachSplitHouse{CommandID: id, TenantID: r.TenantID, ActorID: r.ActorID, ConsolidationID: from, ShipmentID: r.NewShipmentID,
				FromShipmentID: r.ShipmentID, FromEntryNo: no, ExpectedMembershipRevision: rev, OccurredAt: r.OccurredAt}, err
		case "LinkCarrierCapacity":
			rev, err := o.shipmentRevision(ctx, r.TenantID, r.NewShipmentID)
			return fulapi.LinkCarrierCapacity{CommandID: id, TenantID: r.TenantID, ActorID: r.ActorID, ShipmentID: r.NewShipmentID, ExpectedRevision: rev,
				BookingID: r.ToBookingID, Line: r.ToCapacityLine, OccurredAt: r.OccurredAt}, err
		}
		return o.associateCommand(ctx, s, id, r.TenantID, r.ActorID, r.NewShipmentID, "", r.OccurredAt)
	}
	return o.run(ctx, op)
}

// errStepDone says a step was found done while it was prepared (a discrepancy resolved meanwhile): it is recorded done.
var errStepDone = errors.New("bootstrap: the step is done already")

// addsUp is whether what stays and what moves are the whole; a whole not given has neither.
func addsUp(kept, rest, whole kernel.Quantity) bool {
	if whole.Amount == 0 {
		return kept.Amount == 0 && rest.Amount == 0
	}
	sum, err := kept.Add(rest)
	return err == nil && sum == whole
}

func quantities(qs ...kernel.Quantity) string {
	var out []string
	for _, q := range qs {
		if q.Amount != 0 {
			out = append(out, fmt.Sprintf("%d %s", q.Amount, q.Unit))
		}
	}
	return strings.Join(out, ", ")
}

// splittable checks, before anything is recorded, what a split needs (V2.115 review): the house plans the obligation at
// the version, keeps fewer of its pieces but some, and the pieces that move are stated when it plans part of a larger
// obligation; the new shipment is unknown to FUL; before the tender the consolidation is open, after an offload it is
// a closed air consolidation where the pieces were taken back from the carrier, or (V2.126; 验收标准 八.7b) one that plans
// ULDs, where what is not loaded may be re-planned, and the house's loaded pieces are what it keeps; the consolidation
// the rest goes to is open. It answers whether the consolidation plans ULDs (no airline offload report is then needed).
func (o *OneStep) splittable(ctx context.Context, r SplitHouseInOneStep, kind, from string) (offULDs, takenBack bool, err error) {
	p, err := o.ful.GetShipmentPlanSnapshotV2(ctx, fulapi.GetShipmentPlanSnapshot{TenantID: r.TenantID, ShipmentID: r.ShipmentID})
	if err != nil {
		return false, false, err
	}
	i := slices.IndexFunc(p.Parts, func(x fulapi.PlannedPart) bool {
		return x.ObligationID == r.ObligationID && x.ObligationVersion == r.ObligationVersion
	})
	if i < 0 {
		return false, false, fmt.Errorf("%w: house %s does not plan obligation %s at version %d", ErrOneStepRequest, r.ShipmentID, r.ObligationID, r.ObligationVersion)
	}
	plannedPart := p.Parts[i]
	moving := plannedPart.Packs - r.Packs
	// PHY's live entry of the house plans the same obligation version, which its refresh and the split's attach read; a
	// newer version FUL plans and PHY has not been refreshed with stops half-way otherwise (V2.134, SP-C4)
	ms, err := o.phy.GetConsolMembership(ctx, phyapi.GetConsolMembership{TenantID: r.TenantID, ShipmentID: r.ShipmentID})
	if err != nil {
		return false, false, err
	}
	if !ms.Live || !slices.ContainsFunc(ms.Entry.Parts, func(x phyapi.EntryPart) bool {
		return x.ObligationID == r.ObligationID && x.ObligationVersion == int64(r.ObligationVersion)
	}) {
		return false, false, fmt.Errorf("%w: PHY's entry of house %s does not plan obligation %s at version %d: refresh the house first", ErrOneStepRequest,
			r.ShipmentID, r.ObligationID, r.ObligationVersion)
	}
	switch {
	case r.Packs <= 0 || moving <= 0:
		return false, false, fmt.Errorf("%w: house %s keeps some of its %d pieces of %s, and fewer", ErrOneStepRequest, r.ShipmentID, plannedPart.Packs, r.ObligationID)
	case r.RestPacks != 0 && r.RestPacks != moving:
		return false, false, fmt.Errorf("%w: the pieces that move are the house's %d less the %d it keeps", ErrOneStepRequest, plannedPart.Packs, r.Packs)
	case r.RestPacks != 0 && (!addsUp(r.GrossWeight, r.RestGrossWeight, plannedPart.GrossWeight) || !addsUp(r.Volume, r.RestVolume, plannedPart.Volume)):
		return false, false, fmt.Errorf("%w: what house %s keeps of %s and what moves add up to the part's weight and volume: %s", ErrOneStepRequest,
			r.ShipmentID, r.ObligationID, quantities(plannedPart.GrossWeight, plannedPart.Volume)) // V2.189's review, L5
	case r.RestPacks == 0 && plannedPart.Packs != plannedPart.ObligationPacks:
		return false, false, fmt.Errorf("%w: house %s plans %d of the %d pieces of %s: state the pieces that move", ErrOneStepRequest, r.ShipmentID, plannedPart.Packs,
			plannedPart.ObligationPacks, r.ObligationID)
	}
	if _, err := o.ful.GetShipmentPlanSnapshotV2(ctx, fulapi.GetShipmentPlanSnapshot{TenantID: r.TenantID, ShipmentID: r.NewShipmentID}); err == nil {
		return false, false, fmt.Errorf("%w: shipment %s exists already", ErrOneStepRequest, r.NewShipmentID)
	} else if !errors.Is(err, fulapi.ErrNotFound) {
		return false, false, err
	}
	c, err := o.phy.GetConsolidation(ctx, phyapi.GetConsolidation{TenantID: r.TenantID, ConsolidationID: from})
	if err != nil {
		return false, false, err
	}
	// a consolidation that plans ULDs, for a short-shipment as for a re-plan after an offload (八.7d 3; the review of
	// V2.128, H3): the pieces that move are checked against the house's lots
	for _, u := range c.LoadUnits {
		offULDs = offULDs || u.Kind == phyapi.LoadUnitULD
	}
	switch {
	case kind == fulapi.OperationShortShip && c.State != phyapi.StateOpen:
		return false, false, fmt.Errorf("%w: consolidation %s is %s: a short-shipment is before the tender, while it is open", ErrOneStepRequest, from, c.State)
	case kind == fulapi.OperationReplanOffloaded && (c.Kind != phyapi.KindAirConsol || c.State != phyapi.StateClosed):
		return false, false, fmt.Errorf("%w: consolidation %s is %s %s: a re-plan after an offload is of a closed air consolidation", ErrOneStepRequest, from, c.Kind, c.State)
	case kind == fulapi.OperationReplanOffloaded:
		basis, err := o.phy.GetPhysicalCostBasis(ctx, phyapi.GetPhysicalCostBasis{TenantID: r.TenantID, ConsolidationID: from})
		if err != nil {
			return false, false, err
		}
		h := slices.IndexFunc(basis.Houses, func(x phyapi.HouseCostBasis) bool { return x.ShipmentID == r.ShipmentID })
		// a consolidation that plans ULDs (V2.126; 验收标准 八.7b): what is not loaded may be re-planned, whatever it went
		// through, with no airline report; its weighings off the ULDs settled first (the review of V2.126, M2)
		if h >= 0 && basis.Houses[h].OffULDWeighingOpen {
			return false, false, fmt.Errorf("%w: a weighing of house %s's packs off a ULD is a discrepancy not accepted: accept it first", ErrOneStepRequest,
				r.ShipmentID)
		}
		// not dated before the house's latest unload there, which PHY's refresh refuses after FUL's first steps (V2.134, RP-L10)
		if h >= 0 && offULDs && r.OccurredAt.Before(basis.Houses[h].LastUnloadedAt) {
			return false, false, fmt.Errorf("%w: the re-plan is dated before house %s's latest unload in %s, %s", ErrOneStepRequest, r.ShipmentID, from,
				basis.Houses[h].LastUnloadedAt.Format(time.RFC3339))
		}
		if h < 0 || basis.Houses[h].TakenBack == nil && !offULDs {
			return false, false, fmt.Errorf("%w: no pieces of house %s were taken back from the carrier: record the take-back first", ErrOneStepRequest, r.ShipmentID)
		}
		// a consolidation that plans ULDs keeps at least what is loaded (八.7b 2; the review of the rework, M3)
		if loaded, keeps := basis.Houses[h].LoadedPacks, p.Packs-moving; !offULDs && loaded != keeps || offULDs && loaded > keeps {
			return false, false, fmt.Errorf("%w: house %s has %d pieces loaded, and would keep %d", ErrOneStepRequest, r.ShipmentID, loaded, keeps)
		}
		takenBack = basis.Houses[h].TakenBack != nil
	}
	switch {
	case r.ToConsolidationID == from && (kind != fulapi.OperationReplanOffloaded || !offULDs || r.ToBookingID == "" || r.ToCapacityLine < 1):
		// (a short-shipment of an open one attaches the rest elsewhere: the check of the corrections, N2)
		// V2.127 (八.7a): split within the consolidation, to another booking's line, only in one that plans ULDs
		return false, false, fmt.Errorf("%w: the rest stays in %s only on another booking's line of a consolidation that plans ULDs", ErrOneStepRequest, from)
	case r.ToBookingID != "" && r.ToCapacityLine < 1:
		return false, false, fmt.Errorf("%w: the line of booking %s the rest is linked to", ErrOneStepRequest, r.ToBookingID)
	case r.ToBookingID != "" && r.ToConsolidationID == "":
		// the review of V2.127, L1: a booking is linked only to a rest attached to its consolidation
		return false, false, fmt.Errorf("%w: booking %s is named with no consolidation for the rest", ErrOneStepRequest, r.ToBookingID)
	}
	if r.ToBookingID != "" { // 验收标准 八.6b 4: what BOOK and AIR would refuse half-way is refused before anything is recorded
		if err := o.splitTargetReady(ctx, r, from); err != nil {
			return false, false, err
		}
	}
	if r.ToConsolidationID != "" && r.ToConsolidationID != from {
		to, err := o.phy.GetConsolidation(ctx, phyapi.GetConsolidation{TenantID: r.TenantID, ConsolidationID: r.ToConsolidationID})
		if err != nil {
			return false, false, err
		}
		if to.State != phyapi.StateOpen {
			return false, false, fmt.Errorf("%w: consolidation %s is %s: the rest goes to an open consolidation", ErrOneStepRequest, r.ToConsolidationID, to.State)
		}
	}
	if err := o.lotsMovable(ctx, r, offULDs, moving); err != nil {
		return false, false, err
	}
	return offULDs, takenBack, nil
}

// lotsMovable checks the pieces that move against the house's lots (V2.128; 验收标准 八.7c 2): the received ones are held
// free (not loaded) by the lot named, which is the house's and not closed, and weighed unless all it holds moves; the
// rest are short ones, no more than the house plans beyond what its lots hold. In a consolidation that plans ULDs it
// always applies; elsewhere (stage 3 and 4) only when received pieces are named.
func (o *OneStep) lotsMovable(ctx context.Context, r SplitHouseInOneStep, offULDs bool, moving int64) error {
	if !offULDs && r.ReceivedPacksMoving == 0 {
		return nil
	}
	if r.ReceivedPacksMoving < 0 || r.ReceivedPacksMoving > moving {
		return fmt.Errorf("%w: %d of the %d pieces that move are received", ErrOneStepRequest, r.ReceivedPacksMoving, moving)
	}
	lots, err := o.phy.ListShipmentCargoLots(ctx, phyapi.ListShipmentCargoLots{TenantID: r.TenantID, ShipmentID: r.ShipmentID})
	if err != nil {
		return err
	}
	p, err := o.ful.GetShipmentPlanSnapshotV2(ctx, fulapi.GetShipmentPlanSnapshot{TenantID: r.TenantID, ShipmentID: r.ShipmentID})
	if err != nil {
		return err
	}
	var held int64
	for _, l := range lots {
		held += l.HeldPacks
	}
	if short := max(p.Packs-held, 0); moving-r.ReceivedPacksMoving > short {
		return fmt.Errorf("%w: %d of the pieces that move are short, house %s is short of %d: name the received ones and their lot", ErrOneStepRequest,
			moving-r.ReceivedPacksMoving, r.ShipmentID, short)
	}
	if r.ReceivedPacksMoving == 0 {
		return nil
	}
	if i := slices.IndexFunc(lots, func(l phyapi.CargoLot) bool { return l.LotID == r.FromLotID }); i < 0 {
		return fmt.Errorf("%w: lot %s is no lot of house %s", ErrOneStepRequest, r.FromLotID, r.ShipmentID)
	}
	// the transfer itself is checked by PHY's own rule, on the plans this operation will make (八.7d 3): the new
	// shipment plans the pieces that move of the obligation, the house the rest
	err = o.phy.CheckLotTransfer(ctx, phyapi.CheckLotTransfer{TenantID: r.TenantID, ActorID: r.ActorID, LotID: r.FromLotID, ToLotID: r.NewLotID,
		ToShipmentID: r.NewShipmentID, ToPlanPacks: moving, SourcePlanPacks: p.Packs - moving, ObligationID: r.ObligationID, Packs: r.ReceivedPacksMoving,
		DamagedPacks: r.ReceivedDamaged, DamagedCondition: r.ReceivedDamagedCondition, Conditions: r.ReceivedConditions, PackageType: r.ReceivedPackageType,
		Weighing: r.Weighing, LabelReference: r.LabelReference, Evidence: r.LabelEvidence,
		OccurredAt: r.OccurredAt})
	if errors.Is(err, phyapi.ErrRejected) {
		return fmt.Errorf("%w: %w", err, ErrOneStepRequest) // PHY's code first: the API names it (V2.182's recheck, N1)
	}
	return err
}

// splitTargetReady checks the booking the rest is linked to (V2.127's review, M1 and M2; 八.6b 2 and 4): a booking of
// the target consolidation, CONFIRMED or CHANGE_REQUESTED, with the line named. Within the house's own consolidation it
// is another booking than the house's, holding the consolidation's MAWB, which AIR's movement there has (open, its legal
// entity with a HAWB series), so that the rest flies on capacity booked under the master it is manifested under.
func (o *OneStep) splitTargetReady(ctx context.Context, r SplitHouseInOneStep, from string) error {
	b, err := o.book.GetCarrierBooking(ctx, bookapi.GetCarrierBooking{TenantID: r.TenantID, BookingID: r.ToBookingID})
	if err != nil {
		return err
	}
	line := false
	for _, l := range b.Capacity.Lines {
		line = line || l.Line == r.ToCapacityLine
	}
	switch {
	case b.ConsumerKind != bookapi.ConsumerConsolidation || b.ConsumerID != r.ToConsolidationID:
		return fmt.Errorf("%w: booking %s is not consolidation %s's", ErrOneStepRequest, r.ToBookingID, r.ToConsolidationID)
	case b.Status != bookapi.StatusConfirmed && b.Status != bookapi.StatusChangeRequested:
		return fmt.Errorf("%w: booking %s is %s, not confirmed", ErrOneStepRequest, r.ToBookingID, b.Status)
	case !line:
		return fmt.Errorf("%w: booking %s has no line %d in force", ErrOneStepRequest, r.ToBookingID, r.ToCapacityLine)
	}
	if r.ToConsolidationID != from { // another consolidation's master, when it has one, links the booking (the review of V2.129, L3)
		m, err := o.air.FindAirMovementByConsolidation(ctx, airapi.FindAirMovementByConsolidation{TenantID: r.TenantID, ConsolidationID: r.ToConsolidationID})
		switch {
		case errors.Is(err, airapi.ErrNotFound):
			return nil
		case err != nil:
			return err
		case !slices.Contains(m.Bookings, r.ToBookingID):
			return fmt.Errorf("%w: air movement %s does not link booking %s: link it first", ErrOneStepRequest, m.MovementID, r.ToBookingID)
		}
		return linkedInForce(m, b)
	}
	x, err := o.ful.GetShipmentExecution(ctx, fulapi.GetShipmentExecution{TenantID: r.TenantID, ShipmentID: r.ShipmentID})
	if err != nil {
		return err
	}
	if n := len(x.Links); n > 0 && x.Links[n-1].BookingID == r.ToBookingID {
		return fmt.Errorf("%w: house %s is on booking %s already: the rest goes to another booking", ErrOneStepRequest, r.ShipmentID, r.ToBookingID)
	}
	m, err := o.air.FindAirMovementByConsolidation(ctx, airapi.FindAirMovementByConsolidation{TenantID: r.TenantID, ConsolidationID: from})
	if err != nil {
		return err
	}
	switch {
	case m.State == airapi.StateCancelled: // a FINAL one AIR opens again for the new house (the check of the corrections, C2)
		return fmt.Errorf("%w: air movement %s is %s", ErrOneStepRequest, m.MovementID, m.State)
	case m.MAWB == "" || b.MAWBNumber != m.MAWB:
		return fmt.Errorf("%w: booking %s does not hold %s's MAWB %s", ErrOneStepRequest, r.ToBookingID, from, m.MAWB)
	case !slices.Contains(m.Bookings, r.ToBookingID): // V2.129: AIR flies the house on the booking's line
		return fmt.Errorf("%w: air movement %s does not link booking %s: link it first", ErrOneStepRequest, m.MovementID, r.ToBookingID)
	}
	if err := linkedInForce(m, b); err != nil {
		return err
	}
	if _, err = o.air.GetHawbSeries(ctx, airapi.GetHawbSeries{TenantID: r.TenantID, LegalEntityID: m.OperatingLegalEntityID}); err != nil {
		return fmt.Errorf("%w: %w: legal entity %s has no HAWB series", err, ErrOneStepRequest, m.OperatingLegalEntityID) // AIR's code first (N1)
	}
	return nil
}

// linkedInForce checks that the movement's current flights of the booking are of its capacity version in force, as AIR
// checks when the house is associated on the booking's line (V2.134, MS-SP): a change of the booking not followed yet
// is followed first.
func linkedInForce(m airapi.AirMovement, b bookapi.CarrierBooking) error {
	linked := 0
	for _, s := range m.Flights {
		if s.BookingID == b.BookingID && s.Current && s.CapacityVersion > linked {
			linked = s.CapacityVersion
		}
	}
	if linked != b.Capacity.Version {
		return fmt.Errorf("%w: air movement %s links booking %s at capacity version %d, BOOK's in force is %d: follow the booking change first",
			ErrOneStepRequest, m.MovementID, b.BookingID, linked, b.Capacity.Version)
	}
	return nil
}

// ErrOneStepRequest is the refusal of a one-step request before anything is recorded: something it names is missing or
// of another mode, or the person lacks the permission of one of its steps.
var ErrOneStepRequest = errors.New("bootstrap: ONE_STEP_REQUEST: the one-step request does not fit")

// operation is what a run needs of a request: its kind, subject and SHA-256, and how the platform plans its steps.
type operation struct {
	id, tenant, actor string
	at                time.Time
	kind              string
	sha               string
	request           any // as asked, kept to go on with it (V2.189)
	consolidation     string
	to                string
	booking           string
	toBooking         string // a split's target booking (V2.136, SP-L2)
	shipments         []string
	// plan plans the steps at the first sending, and for a booking change the shipments it acts on (nil: shipments)
	plan    func(context.Context) ([]fulapi.OperationStepPlan, []string, error)
	prepare func(context.Context, fulapi.OperationStepPlan, string) (any, error)
}

func (o *OneStep) AttachHouse(ctx context.Context, r AttachHouseInOneStep) (fulapi.ExecutionOperation, error) {
	op := operation{id: r.CommandID, tenant: r.TenantID, actor: r.ActorID, at: r.OccurredAt, kind: fulapi.OperationAttach, request: r,
		sha: requestSHA(fulapi.OperationAttach, r.ConsolidationID, r.ShipmentID, r.HouseBill), consolidation: r.ConsolidationID, shipments: []string{r.ShipmentID}}
	op.plan = func(ctx context.Context) ([]fulapi.OperationStepPlan, []string, error) {
		mode, err := o.mode(ctx, r.TenantID, r.ConsolidationID)
		if err != nil {
			return nil, nil, err
		}
		steps := []fulapi.OperationStepPlan{{Module: "PHY", Command: "AttachHouse", Subject: r.ShipmentID}, {Module: "FUL", Command: "RecordConsolAttachment", Subject: r.ShipmentID}}
		if movement, err := o.movement(ctx, mode, r.TenantID, r.ConsolidationID); err != nil {
			return nil, nil, err
		} else if movement != "" {
			steps = append(steps, associate(mode, movement))
		}
		return steps, nil, nil
	}
	op.prepare = func(ctx context.Context, s fulapi.OperationStepPlan, id string) (any, error) {
		switch s.Command {
		case "AttachHouse":
			rev, err := o.membershipRevision(ctx, r.TenantID, r.ShipmentID)
			return phyapi.AttachHouse{CommandID: id, TenantID: r.TenantID, ActorID: r.ActorID, ConsolidationID: r.ConsolidationID, ShipmentID: r.ShipmentID,
				ExpectedMembershipRevision: rev, OccurredAt: r.OccurredAt}, err
		case "RecordConsolAttachment":
			rev, err := o.shipmentRevision(ctx, r.TenantID, r.ShipmentID)
			return fulapi.RecordConsolAttachment{CommandID: id, TenantID: r.TenantID, ActorID: r.ActorID, ShipmentID: r.ShipmentID, ExpectedRevision: rev,
				ConsolidationID: r.ConsolidationID, OccurredAt: r.OccurredAt}, err
		}
		return o.associateCommand(ctx, s, id, r.TenantID, r.ActorID, r.ShipmentID, r.HouseBill, r.OccurredAt)
	}
	return o.run(ctx, op)
}

func (o *OneStep) ChangeConsolidation(ctx context.Context, r ChangeConsolidationInOneStep) (fulapi.ExecutionOperation, error) {
	op := operation{id: r.CommandID, tenant: r.TenantID, actor: r.ActorID, at: r.OccurredAt, kind: fulapi.OperationChangeConsolidation, request: r,
		sha:           requestSHA(fulapi.OperationChangeConsolidation, r.ConsolidationID, r.ToConsolidationID, r.ShipmentID, r.Reason, r.ReasonText),
		consolidation: r.ConsolidationID, to: r.ToConsolidationID, shipments: []string{r.ShipmentID}}
	op.plan = func(ctx context.Context) ([]fulapi.OperationStepPlan, []string, error) {
		mode, err := o.mode(ctx, r.TenantID, r.ConsolidationID)
		if err != nil {
			return nil, nil, err
		}
		if other, err := o.mode(ctx, r.TenantID, r.ToConsolidationID); err != nil {
			return nil, nil, err
		} else if other != mode {
			return nil, nil, fmt.Errorf("%w: consolidation %s is %s, %s %s", ErrOneStepRequest, r.ToConsolidationID, other, r.ConsolidationID, mode)
		}
		steps := []fulapi.OperationStepPlan{{Module: "PHY", Command: "TransferHouse", Subject: r.ShipmentID}, {Module: "FUL", Command: "RecordConsolAttachment", Subject: r.ShipmentID}}
		from, err := o.movement(ctx, mode, r.TenantID, r.ConsolidationID)
		if err != nil {
			return nil, nil, err
		}
		if associated, err := o.associated(ctx, mode, r.TenantID, from, r.ShipmentID); err != nil {
			return nil, nil, err
		} else if associated {
			end := fulapi.OperationStepPlan{Module: "AIR", Command: "EndHouseWaybillAssociation", Subject: from}
			if mode == "SEA" {
				end = fulapi.OperationStepPlan{Module: "SEA", Command: "EndHouseBillAssociation", Subject: from}
			}
			steps = append(steps, end)
		}
		if to, err := o.movement(ctx, mode, r.TenantID, r.ToConsolidationID); err != nil {
			return nil, nil, err
		} else if to != "" {
			steps = append(steps, associate(mode, to))
		}
		return steps, nil, nil
	}
	op.prepare = func(ctx context.Context, s fulapi.OperationStepPlan, id string) (any, error) {
		switch s.Command {
		case "TransferHouse":
			rev, err := o.membershipRevision(ctx, r.TenantID, r.ShipmentID)
			return phyapi.TransferHouse{CommandID: id, TenantID: r.TenantID, ActorID: r.ActorID, ConsolidationID: r.ConsolidationID,
				ToConsolidationID: r.ToConsolidationID, ShipmentID: r.ShipmentID, ExpectedMembershipRevision: rev, Reason: r.Reason, ReasonText: r.ReasonText,
				OccurredAt: r.OccurredAt}, err
		case "RecordConsolAttachment":
			rev, err := o.shipmentRevision(ctx, r.TenantID, r.ShipmentID)
			return fulapi.RecordConsolAttachment{CommandID: id, TenantID: r.TenantID, ActorID: r.ActorID, ShipmentID: r.ShipmentID, ExpectedRevision: rev,
				ConsolidationID: r.ToConsolidationID, OccurredAt: r.OccurredAt}, err
		case "EndHouseWaybillAssociation":
			rev, err := o.movementRevision(ctx, "AIR", r.TenantID, s.Subject)
			return airapi.EndHouseWaybillAssociation{CommandID: id, TenantID: r.TenantID, ActorID: r.ActorID, MovementID: s.Subject, ExpectedRevision: rev,
				ShipmentID: r.ShipmentID, OccurredAt: r.OccurredAt}, err
		case "EndHouseBillAssociation":
			rev, err := o.movementRevision(ctx, "SEA", r.TenantID, s.Subject)
			return seaapi.EndHouseBillAssociation{CommandID: id, TenantID: r.TenantID, ActorID: r.ActorID, MovementID: s.Subject, ExpectedRevision: rev,
				ShipmentID: r.ShipmentID, OccurredAt: r.OccurredAt}, err
		}
		return o.associateCommand(ctx, s, id, r.TenantID, r.ActorID, r.ShipmentID, "", r.OccurredAt)
	}
	return o.run(ctx, op)
}

// ReleaseBookingInOneStep releases a booking from its consolidation's master (V2.129; 验收标准 八.6d 1): AIR takes it off the
// movement, refused while a house is on it, then BOOK withdraws its MAWB number, which other bookings of the consolidation
// still hold. A booking alone keeps its MAWB. The withdrawal is reached only so; the booking may then move or change route
// on its own.
type ReleaseBookingInOneStep struct {
	CommandID  string
	TenantID   string
	ActorID    string
	BookingID  string
	Reason     string
	OccurredAt time.Time
}

func (o *OneStep) ReleaseBooking(ctx context.Context, r ReleaseBookingInOneStep) (fulapi.ExecutionOperation, error) {
	if strings.TrimSpace(r.Reason) == "" || utf8.RuneCountInString(r.Reason) > 500 {
		return fulapi.ExecutionOperation{}, fmt.Errorf("%w: the reason (at most 500 characters)", ErrOneStepRequest)
	}
	op := operation{id: r.CommandID, tenant: r.TenantID, actor: r.ActorID, at: r.OccurredAt, kind: fulapi.OperationReleaseBooking, request: r,
		sha: requestSHA(fulapi.OperationReleaseBooking, r.BookingID, r.Reason), booking: r.BookingID}
	b, err := o.book.GetCarrierBooking(ctx, bookapi.GetCarrierBooking{TenantID: r.TenantID, BookingID: r.BookingID})
	if err != nil {
		return fulapi.ExecutionOperation{}, err
	}
	op.consolidation = b.ConsumerID
	op.plan = func(ctx context.Context) ([]fulapi.OperationStepPlan, []string, error) {
		switch {
		case b.MAWBNumber == "" || len(b.MAWBSharedWith) == 0:
			return nil, nil, fmt.Errorf("%w: booking %s holds MAWB %q alone: a booking alone keeps it", ErrOneStepRequest, r.BookingID, b.MAWBNumber)
		case b.Status != bookapi.StatusConfirmed && b.Status != bookapi.StatusChangeRequested: // what BOOK's withdrawal takes (N3)
			return nil, nil, fmt.Errorf("%w: booking %s is %s", ErrOneStepRequest, r.BookingID, b.Status)
		case r.OccurredAt.Before(b.LastChangedAt): // BOOK refuses the withdrawal so at its step (V2.134, MS-RT)
			return nil, nil, fmt.Errorf("%w: the release is dated before booking %s's latest change, %s", ErrOneStepRequest, r.BookingID,
				b.LastChangedAt.Format(time.RFC3339))
		}
		var steps []fulapi.OperationStepPlan
		m, err := o.air.FindAirMovementByConsolidation(ctx, airapi.FindAirMovementByConsolidation{TenantID: r.TenantID, ConsolidationID: b.ConsumerID})
		switch {
		case errors.Is(err, airapi.ErrNotFound):
		case err != nil:
			return nil, nil, err
		case m.BookingID == r.BookingID: // the MAWB's own booking stays on its master (N3)
			return nil, nil, fmt.Errorf("%w: booking %s gave air movement %s its MAWB", ErrOneStepRequest, r.BookingID, m.MovementID)
		case slices.Contains(m.Bookings, r.BookingID):
			for _, h := range m.Houses {
				if h.BookingID == r.BookingID {
					return nil, nil, fmt.Errorf("%w: house %s flies on booking %s: link it to another booking first", ErrOneStepRequest, h.ShipmentID,
						r.BookingID)
				}
			}
			steps = append(steps, fulapi.OperationStepPlan{Module: "AIR", Command: "UnlinkCarrierBooking", Subject: m.MovementID})
		}
		return append(steps, fulapi.OperationStepPlan{Module: "BOOK", Command: "WithdrawMAWB", Subject: r.BookingID}), nil, nil
	}
	op.prepare = func(ctx context.Context, s fulapi.OperationStepPlan, id string) (any, error) {
		if s.Command == "UnlinkCarrierBooking" {
			rev, err := o.movementRevision(ctx, "AIR", r.TenantID, s.Subject)
			return airapi.UnlinkCarrierBooking{CommandID: id, TenantID: r.TenantID, ActorID: r.ActorID, MovementID: s.Subject, ExpectedRevision: rev,
				BookingID: r.BookingID, Reason: r.Reason, OccurredAt: r.OccurredAt}, err
		}
		b, err := o.book.GetCarrierBooking(ctx, bookapi.GetCarrierBooking{TenantID: r.TenantID, BookingID: r.BookingID})
		return bookapi.WithdrawMAWB{CommandID: id, TenantID: r.TenantID, ActorID: r.ActorID, BookingID: r.BookingID, ExpectedRevision: b.Revision,
			Reason: r.Reason, OccurredAt: r.OccurredAt}, err
	}
	return o.run(ctx, op)
}

func (o *OneStep) FollowBookingChange(ctx context.Context, r FollowBookingChangeInOneStep) (fulapi.ExecutionOperation, error) {
	change, err := canonical(struct {
		Reason string
		Answer bookapi.Answer
		Lines  []bookapi.CapacityLine
	}{r.Reason, r.Answer, r.Lines})
	if err != nil {
		return fulapi.ExecutionOperation{}, err
	}
	op := operation{id: r.CommandID, tenant: r.TenantID, actor: r.ActorID, at: r.OccurredAt, kind: fulapi.OperationBookingChange, request: r,
		sha: requestSHA(fulapi.OperationBookingChange, r.BookingID, change), booking: r.BookingID}
	b, err := o.book.GetCarrierBooking(ctx, bookapi.GetCarrierBooking{TenantID: r.TenantID, BookingID: r.BookingID})
	if err != nil {
		return fulapi.ExecutionOperation{}, err
	}
	op.consolidation = b.ConsumerID
	// the houses carried on the booking: the live houses of the consolidation's movement linked to it, and the houses whose
	// main carriage is linked to the booking now; never a house on another booking. Each is linked again on the line it was
	// linked to, else the movement's line (SEA), else the change's only line; a house with none is refused while planning.
	movementLine := 0
	op.plan = func(ctx context.Context) ([]fulapi.OperationStepPlan, []string, error) {
		steps := []fulapi.OperationStepPlan{{Module: "BOOK", Command: "RecordCarrierChange", Subject: r.BookingID}}
		if op.consolidation == "" {
			return steps, nil, nil
		}
		mode, err := o.mode(ctx, r.TenantID, op.consolidation)
		if err != nil {
			return nil, nil, err
		}
		movement, err := o.movement(ctx, mode, r.TenantID, op.consolidation)
		if err != nil {
			return nil, nil, err
		}
		var houses []string
		airLinked := false
		if movement != "" {
			booking, line, live, err := o.movementOf(ctx, mode, r.TenantID, movement)
			if err != nil {
				return nil, nil, err
			}
			linked := booking == r.BookingID
			if !linked && mode == "AIR" { // another booking the master links under its MAWB (V2.129; 八.6a)
				mv, err := o.air.GetAirMovement(ctx, airapi.GetAirMovement{TenantID: r.TenantID, MovementID: movement})
				if err != nil {
					return nil, nil, err
				}
				linked = slices.Contains(mv.Bookings, r.BookingID)
			}
			airLinked = linked
			if linked {
				steps, movementLine = append(steps, fulapi.OperationStepPlan{Module: mode, Command: "LinkCarrierBooking", Subject: movement}), line
				// a movement house goes with the booking unless its main carriage is on another booking of this
				// consolidation (a split, V2.127; the review's M3); one linked in another consolidation it moved from
				// goes with it (the check of the corrections, C3)
				for _, h := range live {
					x, err := o.ful.GetShipmentExecution(ctx, fulapi.GetShipmentExecution{TenantID: r.TenantID, ShipmentID: h})
					if err != nil {
						return nil, nil, err
					}
					n := len(x.Links)
					if n > 0 && x.Links[n-1].ConsolidationID == op.consolidation && x.Links[n-1].BookingID == r.BookingID ||
						booking == r.BookingID && (n == 0 || x.Links[n-1].ConsolidationID != op.consolidation) { // unlinked houses fly the MAWB's booking
						houses = append(houses, h)
					}
				}
			}
		}
		c, err := o.phy.GetConsolidation(ctx, phyapi.GetConsolidation{TenantID: r.TenantID, ConsolidationID: op.consolidation})
		if err != nil {
			return nil, nil, err
		}
		for _, m := range c.Members {
			x, err := o.ful.GetShipmentExecution(ctx, fulapi.GetShipmentExecution{TenantID: r.TenantID, ShipmentID: m.ShipmentID})
			if err != nil {
				return nil, nil, err
			}
			if n := len(x.Links); n > 0 && x.Links[n-1].BookingID == r.BookingID && !slices.Contains(houses, m.ShipmentID) {
				houses = append(houses, m.ShipmentID)
			}
		}
		for _, s := range houses {
			x, err := o.ful.GetShipmentExecution(ctx, fulapi.GetShipmentExecution{TenantID: r.TenantID, ShipmentID: s})
			if err != nil {
				return nil, nil, err
			}
			switch line := lineOf(x, r.BookingID, movementLine, len(r.Lines)); {
			case line == 0:
				return nil, nil, fmt.Errorf("%w: house %s has no line on booking %s: link it to its line first", ErrOneStepRequest, s, r.BookingID)
			case line > len(r.Lines): // FUL refuses it after BOOK and AIR ran (V2.134, MS-FB)
				return nil, nil, fmt.Errorf("%w: house %s is on line %d of booking %s, which the new version (%d lines) drops: link the house to one of its "+
					"lines first", ErrOneStepRequest, s, line, r.BookingID, len(r.Lines))
			}
			steps = append(steps, fulapi.OperationStepPlan{Module: "FUL", Command: "LinkCarrierCapacity", Subject: s})
		}
		if mode == "AIR" && airLinked { // AIR takes each house's new line (V2.129; 八.6d 2: a house by booking, version and line)
			mv, err := o.air.GetAirMovement(ctx, airapi.GetAirMovement{TenantID: r.TenantID, MovementID: movement})
			if err != nil {
				return nil, nil, err
			}
			for _, h := range mv.Houses {
				if !slices.Contains(houses, h.ShipmentID) {
					continue
				}
				subject := movement + "/" + h.ShipmentID
				if len(subject) > 128 {
					return nil, nil, fmt.Errorf("%w: movement %s and house %s are too long for a step's subject", ErrOneStepRequest, movement, h.ShipmentID)
				}
				steps = append(steps, fulapi.OperationStepPlan{Module: "AIR", Command: "RefreshHouseWaybillFacts", Subject: subject})
			}
		}
		return steps, houses, nil
	}
	op.prepare = func(ctx context.Context, s fulapi.OperationStepPlan, id string) (any, error) {
		switch {
		case s.Command == "RecordCarrierChange":
			b, err := o.book.GetCarrierBooking(ctx, bookapi.GetCarrierBooking{TenantID: r.TenantID, BookingID: r.BookingID})
			return bookapi.RecordCarrierChange{CommandID: id, TenantID: r.TenantID, ActorID: r.ActorID, BookingID: r.BookingID, ExpectedRevision: b.Revision,
				Reason: r.Reason, Answer: r.Answer, Lines: r.Lines, OccurredAt: r.OccurredAt}, err
		case s.Command == "LinkCarrierBooking" && s.Module == "AIR":
			rev, err := o.movementRevision(ctx, "AIR", r.TenantID, s.Subject)
			return airapi.LinkCarrierBooking{CommandID: id, TenantID: r.TenantID, ActorID: r.ActorID, MovementID: s.Subject, ExpectedRevision: rev,
				BookingID: r.BookingID, OccurredAt: r.OccurredAt}, err
		case s.Command == "RefreshHouseWaybillFacts": // movement/house (V2.129)
			movement, house, _ := strings.Cut(s.Subject, "/")
			rev, err := o.movementRevision(ctx, "AIR", r.TenantID, movement)
			return airapi.RefreshHouseWaybillFacts{CommandID: id, TenantID: r.TenantID, ActorID: r.ActorID, MovementID: movement, ExpectedRevision: rev,
				ShipmentID: house, OccurredAt: r.OccurredAt}, err
		case s.Command == "LinkCarrierBooking":
			rev, err := o.movementRevision(ctx, "SEA", r.TenantID, s.Subject)
			return seaapi.LinkCarrierBooking{CommandID: id, TenantID: r.TenantID, ActorID: r.ActorID, MovementID: s.Subject, ExpectedRevision: rev,
				OccurredAt: r.OccurredAt}, err
		}
		x, err := o.ful.GetShipmentExecution(ctx, fulapi.GetShipmentExecution{TenantID: r.TenantID, ShipmentID: s.Subject})
		if movementLine == 0 { // a later sending: the movement's line, as the plan read it
			if movement, ferr := o.movement(ctx, "SEA", r.TenantID, op.consolidation); ferr == nil && movement != "" {
				if booking, line, _, merr := o.movementOf(ctx, "SEA", r.TenantID, movement); merr == nil && booking == r.BookingID {
					movementLine = line
				}
			}
		}
		return fulapi.LinkCarrierCapacity{CommandID: id, TenantID: r.TenantID, ActorID: r.ActorID, ShipmentID: s.Subject, ExpectedRevision: x.Revision,
			BookingID: r.BookingID, Line: lineOf(x, r.BookingID, movementLine, len(r.Lines)), OccurredAt: r.OccurredAt}, err
	}
	return o.run(ctx, op)
}

// ErrOneStepNoRequest is the refusal to go on with an operation recorded before V2.189, which keeps no request.
var ErrOneStepNoRequest = errors.New("bootstrap: ONE_STEP_NO_REQUEST: the operation keeps no request; send the same request again, or abandon it")

// ResumeOperationInOneStep goes on with an operation from the request FUL keeps (V2.189; 验收标准_阶段11_界面.md 二十 2).
// OccurredAt is the time of going on: the steps not done yet carry it, as when the request is sent again at that time.
// CommandID names the resume alone; the operation keeps its own id, so a resume sent twice finishes it once.
type ResumeOperationInOneStep struct {
	CommandID   string
	TenantID    string
	ActorID     string
	OperationID string
	OccurredAt  time.Time
}

// Resume sends the request an operation keeps again, as whoever asked for it (run refuses anyone else): it goes on from
// the step it waits at, on the same path, under the same lock and the same check of its SHA-256 as the request itself. An
// operation finished or abandoned meanwhile is answered as it is.
func (o *OneStep) Resume(ctx context.Context, r ResumeOperationInOneStep) (fulapi.ExecutionOperation, error) {
	if !textOK(r.CommandID) || !textOK(r.TenantID) || !textOK(r.ActorID) || !textOK(r.OperationID) || r.OccurredAt.IsZero() {
		return fulapi.ExecutionOperation{}, fmt.Errorf("%w: the operation, the request id (Idempotency-Key), who asks and occurred_at", ErrOneStepRequest)
	}
	rec, err := o.ful.GetExecutionOperation(ctx, fulapi.GetExecutionOperation{TenantID: r.TenantID, OperationID: r.OperationID})
	switch {
	case err != nil:
		return fulapi.ExecutionOperation{}, err
	case rec.RequestedBy != r.ActorID: // before anything of the operation is answered
		return fulapi.ExecutionOperation{}, notTheRequester(rec)
	case rec.State == fulapi.OperationDone || rec.State == fulapi.OperationAbandoned:
		return rec, nil
	case rec.Request == "":
		return fulapi.ExecutionOperation{}, fmt.Errorf("%w: %s", ErrOneStepNoRequest, rec.OperationID)
	}
	read := func(request any) error {
		if err := json.Unmarshal([]byte(rec.Request), request); err != nil {
			return fmt.Errorf("the request operation %s keeps: %w", rec.OperationID, err)
		}
		return nil
	}
	switch rec.Kind {
	case fulapi.OperationAttach:
		var q AttachHouseInOneStep
		if err = read(&q); err != nil {
			return fulapi.ExecutionOperation{}, err
		}
		q.CommandID, q.TenantID, q.ActorID, q.OccurredAt = rec.OperationID, r.TenantID, r.ActorID, r.OccurredAt
		return o.AttachHouse(ctx, q)
	case fulapi.OperationChangeConsolidation:
		var q ChangeConsolidationInOneStep
		if err = read(&q); err != nil {
			return fulapi.ExecutionOperation{}, err
		}
		q.CommandID, q.TenantID, q.ActorID, q.OccurredAt = rec.OperationID, r.TenantID, r.ActorID, r.OccurredAt
		return o.ChangeConsolidation(ctx, q)
	case fulapi.OperationBookingChange:
		var q FollowBookingChangeInOneStep
		if err = read(&q); err != nil {
			return fulapi.ExecutionOperation{}, err
		}
		q.CommandID, q.TenantID, q.ActorID, q.OccurredAt = rec.OperationID, r.TenantID, r.ActorID, r.OccurredAt
		return o.FollowBookingChange(ctx, q)
	case fulapi.OperationReleaseBooking:
		var q ReleaseBookingInOneStep
		if err = read(&q); err != nil {
			return fulapi.ExecutionOperation{}, err
		}
		q.CommandID, q.TenantID, q.ActorID, q.OccurredAt = rec.OperationID, r.TenantID, r.ActorID, r.OccurredAt
		return o.ReleaseBooking(ctx, q)
	case fulapi.OperationShortShip, fulapi.OperationReplanOffloaded:
		var q SplitHouseInOneStep
		if err = read(&q); err != nil {
			return fulapi.ExecutionOperation{}, err
		}
		q.CommandID, q.TenantID, q.ActorID, q.OccurredAt = rec.OperationID, r.TenantID, r.ActorID, r.OccurredAt
		return o.split(ctx, q, rec.Kind)
	}
	return fulapi.ExecutionOperation{}, fmt.Errorf("bootstrap: operation %s is of a kind the platform does not run: %s", rec.OperationID, rec.Kind)
}

// notTheRequester refuses to go on with an operation for anyone but whoever asked for it.
func notTheRequester(rec fulapi.ExecutionOperation) error {
	return fmt.Errorf("%w: %w: only %s, who asked for operation %s, sends it again", fulapi.ErrUnauthorized, ErrOneStepRequest, rec.RequestedBy, rec.OperationID)
}

// run starts the operation's record, or reads it when the request was sent before, and takes its steps in order until
// every one is done or a module refuses one.
func (o *OneStep) run(ctx context.Context, op operation) (fulapi.ExecutionOperation, error) {
	if !textOK(op.id) || !textOK(op.tenant) || !textOK(op.actor) || op.at.IsZero() {
		return fulapi.ExecutionOperation{}, fmt.Errorf("%w: the request id (Idempotency-Key), who asks and occurred_at", ErrOneStepRequest)
	}
	// only whoever asked for an operation sends it again (checked before the lock, which nobody else then holds)
	if rec, err := o.ful.GetExecutionOperation(ctx, fulapi.GetExecutionOperation{TenantID: op.tenant, OperationID: op.id}); err == nil && rec.RequestedBy != op.actor {
		return fulapi.ExecutionOperation{}, notTheRequester(rec)
	}
	// one runner at a time: another sending of the request while this one runs is answered 409, and FUL's database does not
	// let the operation be abandoned meanwhile
	held, err := o.runs.Hold(ctx, op.tenant, op.id)
	if err != nil {
		return fulapi.ExecutionOperation{}, err
	}
	defer held.Release()
	record := platformPrincipal(ctx, op.tenant, op.actor, "ful:"+fulapi.ActionRecordExecutionOperation)
	rec, err := o.ful.GetExecutionOperation(ctx, fulapi.GetExecutionOperation{TenantID: op.tenant, OperationID: op.id})
	switch {
	case err == nil && rec.RequestedBy != op.actor:
		return fulapi.ExecutionOperation{}, notTheRequester(rec)
	case err == nil && (rec.Kind != op.kind || rec.RequestSHA256 != op.sha):
		return fulapi.ExecutionOperation{}, fmt.Errorf("%w: %w: operation %s was asked with another request", fulapi.ErrIdempotencyConflict, ErrOneStepRequest, op.id)
	case err != nil && !errors.Is(err, fulapi.ErrNotFound):
		return fulapi.ExecutionOperation{}, err
	case err != nil:
		steps, shipments, err := op.plan(ctx)
		if err != nil {
			return fulapi.ExecutionOperation{}, err
		}
		if shipments != nil {
			op.shipments = shipments
		}
		for _, s := range steps { // the person's own permission for every step, before anything is recorded
			if err := identity.Authorize(ctx, strings.ToLower(s.Module), op.tenant, op.actor, s.Command); err != nil {
				return fulapi.ExecutionOperation{}, fmt.Errorf("%w: %w: %s:%s", fulapi.ErrUnauthorized, ErrOneStepRequest, strings.ToLower(s.Module), s.Command)
			}
		}
		request, err := json.Marshal(op.request)
		if err != nil {
			return fulapi.ExecutionOperation{}, err
		}
		if _, err = o.ful.StartExecutionOperation(record, fulapi.StartExecutionOperation{CommandID: o.commandID(op, "start"), TenantID: op.tenant,
			ActorID: op.actor, OperationID: op.id, Kind: op.kind, RequestSHA256: op.sha, Request: string(request), ConsolidationID: op.consolidation, ToConsolidationID: op.to, ToBookingID: op.toBooking,
			BookingID: op.booking, Shipments: op.shipments, Steps: steps, OccurredAt: op.at}); err != nil {
			return fulapi.ExecutionOperation{}, err
		}
	}
	tries := 0 // of the step the operation waits at, in this run
	for {
		if rec, err = o.ful.GetExecutionOperation(ctx, fulapi.GetExecutionOperation{TenantID: op.tenant, OperationID: op.id}); err != nil {
			return fulapi.ExecutionOperation{}, err
		}
		if rec.State == fulapi.OperationDone || rec.State == fulapi.OperationAbandoned || rec.NextStep == 0 {
			return rec, nil
		}
		if err := held.Check(ctx); err != nil { // a run whose lock was lost stops before its next step
			return fulapi.ExecutionOperation{}, err
		}
		step := rec.Steps[rec.NextStep-1]
		at := recordTime(rec, op.at)
		id, payload := step.CommandID, step.Payload
		resent := step.State == fulapi.StepIssued // issued by an earlier sending whose outcome was not recorded
		var unread error
		already := false
		if !resent { // a planned step, or a refused one's next attempt: prepared from the modules' state now
			id = o.commandID(op, fmt.Sprintf("%d-%d", step.No, step.Attempt+1))
			cmd, err := op.prepare(ctx, fulapi.OperationStepPlan{Module: step.Module, Command: step.Command, Subject: step.Subject}, id)
			if err != nil && !refusal(err) {
				return fulapi.ExecutionOperation{}, err
			}
			done := errors.Is(err, errStepDone)
			if done {
				err = nil
			}
			unread = err // a module refused the read the step is prepared from: the step is recorded refused, not sent
			blob, err := json.Marshal(cmd)
			if err != nil {
				return fulapi.ExecutionOperation{}, err
			}
			payload = string(blob)
			r, err := o.ful.IssueOperationStep(record, fulapi.IssueOperationStep{CommandID: o.commandID(op, fmt.Sprintf("%d-%d-issue", step.No, step.Attempt+1)),
				TenantID: op.tenant, ActorID: op.actor, OperationID: op.id, ExpectedRevision: rec.Revision, StepNo: step.No, StepCommandID: id,
				Payload: payload, OccurredAt: at})
			if err != nil {
				return fulapi.ExecutionOperation{}, err
			}
			rec.Revision, step.Attempt, already = r.NewRevision, step.Attempt+1, done
		}
		err := unread
		if err == nil && !already { // a step found done while it was prepared is recorded done, not sent
			err = o.send(ctx, step, payload)
		}
		if nothingToRefresh(err) {
			err = nil // the worker follows the same change and refreshed the record first (V2.189): the step is done
		}
		switch {
		case err != nil && !refusal(err):
			return fulapi.ExecutionOperation{}, err // the step stays issued: the same request sends it again
		case err != nil && resent && unknownOutcome(err):
			// a command sent before may have been committed by the module: an answer that is no business refusal of it (a
			// conflict, a replay refused, a permission) leaves its outcome unknown, so it stays issued
			return fulapi.ExecutionOperation{}, fmt.Errorf("%w: %w: the outcome of step %d (%s %s) is not known: %w", fulapi.ErrConflict, ErrOneStepOutcomeUnknown,
				step.No, step.Module, step.Command, err)
		}
		outcome := fulapi.RecordOperationStepOutcome{CommandID: o.commandID(op, fmt.Sprintf("%d-%d-outcome", step.No, step.Attempt)), TenantID: op.tenant,
			ActorID: op.actor, OperationID: op.id, ExpectedRevision: rec.Revision, StepNo: step.No, OccurredAt: at}
		if tries++; err != nil {
			outcome.Refusal, outcome.Again = refusalText(step, err), changedMeanwhile(err) && tries < stepTries
		}
		if _, err := o.ful.RecordOperationStepOutcome(record, outcome); err != nil {
			return fulapi.ExecutionOperation{}, err
		}
		if outcome.Refusal == "" {
			tries = 0
		} else if !outcome.Again {
			return o.ful.GetExecutionOperation(ctx, fulapi.GetExecutionOperation{TenantID: op.tenant, OperationID: op.id})
		}
	}
}

// send sends a step's command, as recorded, to its module under the person's identity.
func (o *OneStep) send(ctx context.Context, s fulapi.ExecutionOperationStep, payload string) error {
	call := func(cmd any, do func() error) error {
		if err := json.Unmarshal([]byte(payload), cmd); err != nil {
			return err
		}
		return do()
	}
	switch s.Module + ":" + s.Command {
	case "PHY:AttachHouse":
		var c phyapi.AttachHouse
		return call(&c, func() error { _, err := o.phy.AttachHouse(ctx, c); return err })
	case "PHY:TransferLotPacks": // V2.128
		var c phyapi.TransferLotPacks
		return call(&c, func() error { _, err := o.phy.TransferLotPacks(ctx, c); return err })
	case "PHY:AttachSplitHouse": // V2.127
		var c phyapi.AttachSplitHouse
		return call(&c, func() error { _, err := o.phy.AttachSplitHouse(ctx, c); return err })
	case "PHY:TransferHouse":
		var c phyapi.TransferHouse
		return call(&c, func() error { _, err := o.phy.TransferHouse(ctx, c); return err })
	case "FUL:RecordConsolAttachment":
		var c fulapi.RecordConsolAttachment
		return call(&c, func() error { _, err := o.ful.RecordConsolAttachment(ctx, c); return err })
	case "FUL:LinkCarrierCapacity":
		var c fulapi.LinkCarrierCapacity
		return call(&c, func() error { _, err := o.ful.LinkCarrierCapacity(ctx, c); return err })
	case "AIR:AssociateHouseWaybill":
		var c airapi.AssociateHouseWaybill
		return call(&c, func() error { _, err := o.air.AssociateHouseWaybill(ctx, c); return err })
	case "AIR:EndHouseWaybillAssociation":
		var c airapi.EndHouseWaybillAssociation
		return call(&c, func() error { _, err := o.air.EndHouseWaybillAssociation(ctx, c); return err })
	case "AIR:LinkCarrierBooking":
		var c airapi.LinkCarrierBooking
		return call(&c, func() error { _, err := o.air.LinkCarrierBooking(ctx, c); return err })
	case "SEA:AssociateHouseBill":
		var c seaapi.AssociateHouseBill
		return call(&c, func() error { _, err := o.sea.AssociateHouseBill(ctx, c); return err })
	case "SEA:EndHouseBillAssociation":
		var c seaapi.EndHouseBillAssociation
		return call(&c, func() error { _, err := o.sea.EndHouseBillAssociation(ctx, c); return err })
	case "SEA:LinkCarrierBooking":
		var c seaapi.LinkCarrierBooking
		return call(&c, func() error { _, err := o.sea.LinkCarrierBooking(ctx, c); return err })
	case "AIR:UnlinkCarrierBooking": // V2.129
		var c airapi.UnlinkCarrierBooking
		return call(&c, func() error { _, err := o.air.UnlinkCarrierBooking(ctx, c); return err })
	case "BOOK:WithdrawMAWB": // V2.129
		var c bookapi.WithdrawMAWB
		return call(&c, func() error { _, err := o.book.WithdrawMAWB(ctx, c); return err })
	case "BOOK:RecordCarrierChange":
		var c bookapi.RecordCarrierChange
		return call(&c, func() error { _, err := o.book.RecordCarrierChange(ctx, c); return err })
	case "FUL:ChangeShipmentPart":
		var c fulapi.ChangeShipmentPart
		return call(&c, func() error { _, err := o.ful.ChangeShipmentPart(ctx, c); return err })
	case "FUL:ConfirmShipmentPlan":
		var c fulapi.ConfirmShipmentPlan
		return call(&c, func() error { _, err := o.ful.ConfirmShipmentPlan(ctx, c); return err })
	case "FUL:CreateShipmentFromObligation":
		var c fulapi.CreateShipmentFromObligation
		return call(&c, func() error { _, err := o.ful.CreateShipmentFromObligation(ctx, c); return err })
	case "FUL:AmendShipmentPlan":
		var c fulapi.AmendShipmentPlan
		return call(&c, func() error { _, err := o.ful.AmendShipmentPlan(ctx, c); return err })
	case "FUL:RecordVerifiedLoadEvidence":
		var c fulapi.RecordVerifiedLoadEvidence
		return call(&c, func() error { _, err := o.ful.RecordVerifiedLoadEvidence(ctx, c); return err })
	case "COM:ReserveObligationForFulfillment":
		var c comapi.ReserveObligationForFulfillment
		return call(&c, func() error { _, err := o.com.ReserveObligationForFulfillment(ctx, c); return err })
	case "PHY:RefreshHouseIntent":
		var c phyapi.RefreshHouseIntent
		return call(&c, func() error { _, err := o.phy.RefreshHouseIntent(ctx, c); return err })
	case "PHY:ResolveLoadingDiscrepancy":
		var c phyapi.ResolveLoadingDiscrepancy
		return call(&c, func() error { _, err := o.phy.ResolveLoadingDiscrepancy(ctx, c); return err })
	case "AIR:RefreshHouseWaybillFacts":
		var c airapi.RefreshHouseWaybillFacts
		return call(&c, func() error { _, err := o.air.RefreshHouseWaybillFacts(ctx, c); return err })
	case "SEA:RefreshHouseBillFacts":
		var c seaapi.RefreshHouseBillFacts
		return call(&c, func() error { _, err := o.sea.RefreshHouseBillFacts(ctx, c); return err })
	}
	return fmt.Errorf("bootstrap: no one-step command %s:%s", s.Module, s.Command)
}

func associate(mode, movement string) fulapi.OperationStepPlan {
	if mode == "SEA" {
		return fulapi.OperationStepPlan{Module: "SEA", Command: "AssociateHouseBill", Subject: movement}
	}
	return fulapi.OperationStepPlan{Module: "AIR", Command: "AssociateHouseWaybill", Subject: movement}
}

func (o *OneStep) associateCommand(ctx context.Context, s fulapi.OperationStepPlan, id, tenant, actor, shipment, number string, at time.Time) (any, error) {
	if s.Module == "SEA" {
		rev, err := o.movementRevision(ctx, "SEA", tenant, s.Subject)
		return seaapi.AssociateHouseBill{CommandID: id, TenantID: tenant, ActorID: actor, MovementID: s.Subject, ExpectedRevision: rev, ShipmentID: shipment,
			HBL: number, OccurredAt: at}, err
	}
	rev, err := o.movementRevision(ctx, "AIR", tenant, s.Subject)
	return airapi.AssociateHouseWaybill{CommandID: id, TenantID: tenant, ActorID: actor, MovementID: s.Subject, ExpectedRevision: rev, ShipmentID: shipment,
		HAWB: number, OccurredAt: at}, err
}

// mode is a consolidation's mode, AIR or SEA.
func (o *OneStep) mode(ctx context.Context, tenant, consolidation string) (string, error) {
	c, err := o.phy.GetConsolidation(ctx, phyapi.GetConsolidation{TenantID: tenant, ConsolidationID: consolidation})
	if err != nil {
		return "", err
	}
	if c.Mode != "AIR" && c.Mode != "SEA" {
		return "", fmt.Errorf("%w: consolidation %s is %s", ErrOneStepRequest, consolidation, c.Mode)
	}
	return c.Mode, nil
}

// movement is the consolidation's open movement in AIR or SEA; empty when it has none.
func (o *OneStep) movement(ctx context.Context, mode, tenant, consolidation string) (string, error) {
	var id string
	var err error
	if mode == "SEA" {
		var m seaapi.OceanMovement
		m, err = o.sea.FindOceanMovementByConsolidation(ctx, seaapi.FindOceanMovementByConsolidation{TenantID: tenant, ConsolidationID: consolidation})
		id = m.MovementID
		if errors.Is(err, seaapi.ErrNotFound) {
			return "", nil
		}
	} else {
		var m airapi.AirMovement
		m, err = o.air.FindAirMovementByConsolidation(ctx, airapi.FindAirMovementByConsolidation{TenantID: tenant, ConsolidationID: consolidation})
		id = m.MovementID
		if errors.Is(err, airapi.ErrNotFound) {
			return "", nil
		}
	}
	return id, err
}

// movementOf is the booking a movement is linked to, its line (SEA's; 0 for AIR) and its live houses.
func (o *OneStep) movementOf(ctx context.Context, mode, tenant, movement string) (string, int, []string, error) {
	var houses []string
	if mode == "SEA" {
		m, err := o.sea.GetOceanMovement(ctx, seaapi.GetOceanMovement{TenantID: tenant, MovementID: movement})
		for _, h := range m.Houses {
			houses = append(houses, h.ShipmentID)
		}
		return m.BookingID, m.BookingLine, houses, err
	}
	m, err := o.air.GetAirMovement(ctx, airapi.GetAirMovement{TenantID: tenant, MovementID: movement})
	for _, h := range m.Houses {
		houses = append(houses, h.ShipmentID)
	}
	return m.BookingID, 0, houses, err
}

// lineOf is the booking's line a house is linked again on: the line its main carriage was linked to on the booking, else
// the movement's line, else the change's only line; 0 when none.
func lineOf(x fulapi.ShipmentExecution, booking string, movementLine, lines int) int {
	line := 0
	for _, l := range x.Links {
		if l.BookingID == booking {
			line = l.Line
		}
	}
	switch {
	case line > 0:
		return line
	case movementLine > 0:
		return movementLine
	case lines == 1:
		return 1
	}
	return 0
}

// associated is whether the movement holds the house live.
func (o *OneStep) associated(ctx context.Context, mode, tenant, movement, shipment string) (bool, error) {
	if movement == "" {
		return false, nil
	}
	if mode == "SEA" {
		m, err := o.sea.GetOceanMovement(ctx, seaapi.GetOceanMovement{TenantID: tenant, MovementID: movement})
		for _, h := range m.Houses {
			if h.ShipmentID == shipment {
				return true, err
			}
		}
		return false, err
	}
	m, err := o.air.GetAirMovement(ctx, airapi.GetAirMovement{TenantID: tenant, MovementID: movement})
	for _, h := range m.Houses {
		if h.ShipmentID == shipment {
			return true, err
		}
	}
	return false, err
}

func (o *OneStep) movementRevision(ctx context.Context, mode, tenant, movement string) (int64, error) {
	if mode == "SEA" {
		m, err := o.sea.GetOceanMovement(ctx, seaapi.GetOceanMovement{TenantID: tenant, MovementID: movement})
		return m.Revision, err
	}
	m, err := o.air.GetAirMovement(ctx, airapi.GetAirMovement{TenantID: tenant, MovementID: movement})
	return m.Revision, err
}

func (o *OneStep) membershipRevision(ctx context.Context, tenant, shipment string) (int64, error) {
	m, err := o.phy.GetConsolMembership(ctx, phyapi.GetConsolMembership{TenantID: tenant, ShipmentID: shipment})
	if errors.Is(err, phyapi.ErrNotFound) {
		return 0, nil
	}
	return m.Revision, err
}

func (o *OneStep) shipmentRevision(ctx context.Context, tenant, shipment string) (int64, error) {
	x, err := o.ful.GetShipmentExecution(ctx, fulapi.GetShipmentExecution{TenantID: tenant, ShipmentID: shipment})
	return x.Revision, err
}

// commandID is the id of a command the operation issues: derived from the tenant and the operation's id, and what it is
// for, so that the same request issues the same ids.
func (o *OneStep) commandID(op operation, what string) string {
	sum := sha256.Sum256([]byte(op.tenant + "\x00" + op.id))
	return "op-" + hex.EncodeToString(sum[:12]) + "-" + what
}

// canonical is a value's JSON with every time in UTC: the same instant written with another offset is the same request.
func canonical(v any) (string, error) {
	blob, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	d := json.NewDecoder(strings.NewReader(string(blob)))
	d.UseNumber()
	var x any
	if err = d.Decode(&x); err != nil {
		return "", err
	}
	var utc func(any) any
	utc = func(x any) any {
		switch v := x.(type) {
		case map[string]any:
			for k := range v {
				v[k] = utc(v[k])
			}
		case []any:
			for i := range v {
				v[i] = utc(v[i])
			}
		case string:
			if t, err := time.Parse(time.RFC3339Nano, v); err == nil {
				return t.UTC().Format(time.RFC3339Nano)
			}
		}
		return x
	}
	blob, err = json.Marshal(utc(x))
	return string(blob), err
}

// requestSHA is the SHA-256 of what a request asks, without who asks, its id or its time: the same request sent again
// by anyone is the same operation.
func requestSHA(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

// recordTime is the time the record's change states: the request's, or the record's latest change when that is later
// (a request sent again with an earlier time).
func recordTime(rec fulapi.ExecutionOperation, at time.Time) time.Time {
	last := rec.RequestedAt
	for _, s := range rec.Steps {
		if s.ChangedAt.After(last) {
			last = s.ChangedAt
		}
	}
	if last.After(at) {
		return last
	}
	return at
}

// refusal is whether a module's error is its answer to the step (it refused the command: invalid, in conflict, not
// found, not allowed), as against a failure to reach it.
func refusal(err error) bool {
	for _, kind := range []error{
		phyapi.ErrRejected, phyapi.ErrConflict, phyapi.ErrNotFound, phyapi.ErrUnauthorized, phyapi.ErrUnauthenticated, phyapi.ErrIdempotencyConflict,
		fulapi.ErrRejected, fulapi.ErrConflict, fulapi.ErrNotFound, fulapi.ErrUnauthorized, fulapi.ErrUnauthenticated, fulapi.ErrIdempotencyConflict,
		airapi.ErrRejected, airapi.ErrConflict, airapi.ErrNotFound, airapi.ErrUnauthorized, airapi.ErrUnauthenticated, airapi.ErrIdempotencyConflict,
		seaapi.ErrRejected, seaapi.ErrConflict, seaapi.ErrNotFound, seaapi.ErrUnauthorized, seaapi.ErrUnauthenticated, seaapi.ErrIdempotencyConflict,
		bookapi.ErrRejected, bookapi.ErrConflict, bookapi.ErrNotFound, bookapi.ErrUnauthorized, bookapi.ErrUnauthenticated, bookapi.ErrIdempotencyConflict,
		comapi.ErrRejected, comapi.ErrConflict, comapi.ErrNotFound, comapi.ErrUnauthorized, comapi.ErrUnauthenticated, comapi.ErrIdempotencyConflict,
		ErrOneStepRequest,
	} {
		if errors.Is(err, kind) {
			return true
		}
	}
	return false
}

// stepTries is how many times a run prepares and sends a step that meets a conflict before the operation stops (V2.189).
const stepTries = 3

// changedMeanwhile is whether a module refused a step because its record changed between the step's reading and its
// command: most often the worker, following the plan the operation itself changed. The run reads again and sends the
// step's next attempt instead of leaving it to the person (V2.189).
func changedMeanwhile(err error) bool {
	for _, kind := range []error{phyapi.ErrConflict, fulapi.ErrConflict, airapi.ErrConflict, seaapi.ErrConflict, bookapi.ErrConflict, comapi.ErrConflict} {
		if errors.Is(err, kind) {
			return true
		}
	}
	return false
}

// unknownOutcome is whether a module's answer to a command sent again leaves open that the module committed it before.
// No other runner sends it meanwhile (the run lock), and every module looks the command's receipt up before it checks the
// revision or the business rules, so a conflict, a rejection or a not-found answers a command the module did not commit:
// it is the step's refusal, and the next sending prepares the next attempt. What stays open: an idempotency refusal (a
// receipt under the id with another payload), and SEA's permission answers, which SEA gives before it looks its receipt up.
func unknownOutcome(err error) bool {
	for _, kind := range []error{
		phyapi.ErrIdempotencyConflict, fulapi.ErrIdempotencyConflict, airapi.ErrIdempotencyConflict, seaapi.ErrIdempotencyConflict, bookapi.ErrIdempotencyConflict,
		comapi.ErrIdempotencyConflict,
		seaapi.ErrUnauthorized, seaapi.ErrUnauthenticated,
	} {
		if errors.Is(err, kind) {
			return true
		}
	}
	return false
}

// refusalText is the refusal as the record keeps it: the module, its command and the module's message, at most 500
// characters.
func refusalText(s fulapi.ExecutionOperationStep, err error) string {
	text := fmt.Sprintf("%s %s: %v", s.Module, s.Command, err)
	if utf8.RuneCountInString(text) > 500 {
		text = string([]rune(text)[:497]) + "..."
	}
	return text
}

func textOK(s string) bool { return strings.TrimSpace(s) == s && s != "" && len(s) <= 128 }
