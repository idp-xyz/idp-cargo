package bootstrap

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgxpool"
	airapi "go.idp.xyz/idp-cargo/internal/contexts/air/api"
	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	seaapi "go.idp.xyz/idp-cargo/internal/contexts/sea/api"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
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
// planned at the first sending stay the plan. Nothing is rolled back: a refused step stops the operation, which waits on
// FUL's list of operations (STOPPED, with the step and the refusal) until it is sent again or abandoned by whoever asked
// for it. Infrastructure failures (a module unreachable) are answered as they are, and leave the step as issued.

// The modules' commands and queries the operations use.
type (
	OneStepPHY interface {
		AttachHouse(context.Context, phyapi.AttachHouse) (phyapi.Receipt, error)
		TransferHouse(context.Context, phyapi.TransferHouse) (phyapi.Receipt, error)
		GetConsolMembership(context.Context, phyapi.GetConsolMembership) (phyapi.ConsolMembership, error)
		GetConsolidation(context.Context, phyapi.GetConsolidation) (phyapi.Consolidation, error)
	}
	OneStepFUL interface {
		fulapi.ConsolAttachmentCommands
		fulapi.CapacityCommands
		fulapi.ExecutionQueries
		fulapi.ExecutionOperationCommands
		fulapi.ExecutionOperationQueries
	}
	OneStepAIR interface {
		AssociateHouseWaybill(context.Context, airapi.AssociateHouseWaybill) (airapi.Receipt, error)
		EndHouseWaybillAssociation(context.Context, airapi.EndHouseWaybillAssociation) (airapi.Receipt, error)
		LinkCarrierBooking(context.Context, airapi.LinkCarrierBooking) (airapi.Receipt, error)
		GetAirMovement(context.Context, airapi.GetAirMovement) (airapi.AirMovement, error)
		airapi.ConsolidationMovementQueries
	}
	OneStepSEA interface {
		AssociateHouseBill(context.Context, seaapi.AssociateHouseBill) (seaapi.Receipt, error)
		EndHouseBillAssociation(context.Context, seaapi.EndHouseBillAssociation) (seaapi.Receipt, error)
		LinkCarrierBooking(context.Context, seaapi.LinkCarrierBooking) (seaapi.Receipt, error)
		GetOceanMovement(context.Context, seaapi.GetOceanMovement) (seaapi.OceanMovement, error)
		seaapi.ConsolidationMovementQueries
	}
	OneStepBOOK interface {
		RecordCarrierChange(context.Context, bookapi.RecordCarrierChange) (bookapi.Receipt, error)
		GetCarrierBooking(context.Context, bookapi.GetCarrierBooking) (bookapi.CarrierBooking, error)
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
	runs OneStepRuns
}

// NewOneStep composes the modules an operation spans and the run lock.
func NewOneStep(phy OneStepPHY, ful OneStepFUL, air OneStepAIR, sea OneStepSEA, book OneStepBOOK, runs OneStepRuns) (*OneStep, error) {
	if phy == nil || ful == nil || air == nil || sea == nil || book == nil || runs == nil {
		return nil, errors.New("bootstrap: one-step operations need PHY, FUL, AIR, SEA, BOOK and the run lock")
	}
	return &OneStep{phy: phy, ful: ful, air: air, sea: sea, book: book, runs: runs}, nil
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

// ErrOperationBeingRun answers a request whose operation another runner runs now.
var ErrOperationBeingRun = fmt.Errorf("%w: bootstrap: ONE_STEP_RUNNING: the operation is being run; send the request again once it ends", fulapi.ErrConflict)

// ErrRunLocksBusy answers a request when as many one-step operations as there are run-lock connections run already.
var ErrRunLocksBusy = fmt.Errorf("%w: bootstrap: ONE_STEP_BUSY: as many one-step operations as the platform runs at once are running; send the request again",
	fulapi.ErrConflict)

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

// ErrOneStepRequest is the refusal of a one-step request before anything is recorded: something it names is missing or
// of another mode, or the person lacks the permission of one of its steps.
var ErrOneStepRequest = errors.New("bootstrap: ONE_STEP_REQUEST")

// operation is what a run needs of a request: its kind, subject and SHA-256, and how the platform plans its steps.
type operation struct {
	id, tenant, actor string
	at                time.Time
	kind              string
	sha               string
	consolidation     string
	to                string
	booking           string
	shipments         []string
	// plan plans the steps at the first sending, and for a booking change the shipments it acts on (nil: shipments)
	plan    func(context.Context) ([]fulapi.OperationStepPlan, []string, error)
	prepare func(context.Context, fulapi.OperationStepPlan, string) (any, error)
}

func (o *OneStep) AttachHouse(ctx context.Context, r AttachHouseInOneStep) (fulapi.ExecutionOperation, error) {
	op := operation{id: r.CommandID, tenant: r.TenantID, actor: r.ActorID, at: r.OccurredAt, kind: fulapi.OperationAttach,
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
	op := operation{id: r.CommandID, tenant: r.TenantID, actor: r.ActorID, at: r.OccurredAt, kind: fulapi.OperationChangeConsolidation,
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

func (o *OneStep) FollowBookingChange(ctx context.Context, r FollowBookingChangeInOneStep) (fulapi.ExecutionOperation, error) {
	change, err := canonical(struct {
		Reason string
		Answer bookapi.Answer
		Lines  []bookapi.CapacityLine
	}{r.Reason, r.Answer, r.Lines})
	if err != nil {
		return fulapi.ExecutionOperation{}, err
	}
	op := operation{id: r.CommandID, tenant: r.TenantID, actor: r.ActorID, at: r.OccurredAt, kind: fulapi.OperationBookingChange,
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
		if movement != "" {
			booking, line, live, err := o.movementOf(ctx, mode, r.TenantID, movement)
			if err != nil {
				return nil, nil, err
			}
			if booking == r.BookingID {
				steps, houses, movementLine = append(steps, fulapi.OperationStepPlan{Module: mode, Command: "LinkCarrierBooking", Subject: movement}), live, line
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
			if lineOf(x, r.BookingID, movementLine, len(r.Lines)) == 0 {
				return nil, nil, fmt.Errorf("%w: house %s has no line on booking %s: link it to its line first", ErrOneStepRequest, s, r.BookingID)
			}
			steps = append(steps, fulapi.OperationStepPlan{Module: "FUL", Command: "LinkCarrierCapacity", Subject: s})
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
				OccurredAt: r.OccurredAt}, err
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

// run starts the operation's record, or reads it when the request was sent before, and takes its steps in order until
// every one is done or a module refuses one.
func (o *OneStep) run(ctx context.Context, op operation) (fulapi.ExecutionOperation, error) {
	if !textOK(op.id) || !textOK(op.tenant) || !textOK(op.actor) || op.at.IsZero() {
		return fulapi.ExecutionOperation{}, fmt.Errorf("%w: the request id (Idempotency-Key), who asks and occurred_at", ErrOneStepRequest)
	}
	// only whoever asked for an operation sends it again (checked before the lock, which nobody else then holds)
	if rec, err := o.ful.GetExecutionOperation(ctx, fulapi.GetExecutionOperation{TenantID: op.tenant, OperationID: op.id}); err == nil && rec.RequestedBy != op.actor {
		return fulapi.ExecutionOperation{}, fmt.Errorf("%w: %w: only %s, who asked for operation %s, sends it again", fulapi.ErrUnauthorized, ErrOneStepRequest,
			rec.RequestedBy, op.id)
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
		return fulapi.ExecutionOperation{}, fmt.Errorf("%w: %w: only %s, who asked for operation %s, sends it again", fulapi.ErrUnauthorized, ErrOneStepRequest,
			rec.RequestedBy, op.id)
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
		if _, err = o.ful.StartExecutionOperation(record, fulapi.StartExecutionOperation{CommandID: o.commandID(op, "start"), TenantID: op.tenant,
			ActorID: op.actor, OperationID: op.id, Kind: op.kind, RequestSHA256: op.sha, ConsolidationID: op.consolidation, ToConsolidationID: op.to,
			BookingID: op.booking, Shipments: op.shipments, Steps: steps, OccurredAt: op.at}); err != nil {
			return fulapi.ExecutionOperation{}, err
		}
	}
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
		if !resent { // a planned step, or a refused one's next attempt: prepared from the modules' state now
			id = o.commandID(op, fmt.Sprintf("%d-%d", step.No, step.Attempt+1))
			cmd, err := op.prepare(ctx, fulapi.OperationStepPlan{Module: step.Module, Command: step.Command, Subject: step.Subject}, id)
			if err != nil && !refusal(err) {
				return fulapi.ExecutionOperation{}, err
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
			rec.Revision, step.Attempt = r.NewRevision, step.Attempt+1
		}
		err := unread
		if err == nil {
			err = o.send(ctx, step, payload)
		}
		switch {
		case err != nil && !refusal(err):
			return fulapi.ExecutionOperation{}, err // the step stays issued: the same request sends it again
		case err != nil && resent && unknownOutcome(err):
			// a command sent before may have been committed by the module: an answer that is no business refusal of it (a
			// conflict, a replay refused, a permission) leaves its outcome unknown, so it stays issued
			return fulapi.ExecutionOperation{}, fmt.Errorf("%w: %w: the outcome of step %d (%s %s) is not known: %w", fulapi.ErrConflict, ErrOneStepRequest,
				step.No, step.Module, step.Command, err)
		}
		outcome := fulapi.RecordOperationStepOutcome{CommandID: o.commandID(op, fmt.Sprintf("%d-%d-outcome", step.No, step.Attempt)), TenantID: op.tenant,
			ActorID: op.actor, OperationID: op.id, ExpectedRevision: rec.Revision, StepNo: step.No, OccurredAt: at}
		if err != nil {
			outcome.Refusal = refusalText(step, err)
		}
		if _, err := o.ful.RecordOperationStepOutcome(record, outcome); err != nil {
			return fulapi.ExecutionOperation{}, err
		}
		if outcome.Refusal != "" {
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
	case "BOOK:RecordCarrierChange":
		var c bookapi.RecordCarrierChange
		return call(&c, func() error { _, err := o.book.RecordCarrierChange(ctx, c); return err })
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
		ErrOneStepRequest,
	} {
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
