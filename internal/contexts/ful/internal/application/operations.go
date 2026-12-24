package application

import (
	"context"
	"errors"
	"fmt"
	"time"

	bentorepo "go.idp.xyz/idp-bento-go/repository"
	ful "go.idp.xyz/idp-cargo/internal/contexts/ful/internal/domain"
)

// One-step operations (V2.114): FUL keeps the record the platform writes of each (see domain/operation.go). Only the
// platform starts one and records its steps (RecordExecutionOperation, granted by name with the platform's mark);
// whoever asked for one may abandon it. Each command commits the record, its Outbox events and the command receipt in
// one transaction (T2).

// OperationStore loads and writes the records of one-step operations. Load locks one for a command; Read does not.
type OperationStore interface {
	Load(context.Context, ful.TenantID, ful.OperationID) (*ful.Operation, int64, error)
	Read(context.Context, ful.TenantID, ful.OperationID) (*ful.Operation, int64, error)
	Insert(context.Context, *ful.Operation) (int64, error)
	Save(context.Context, *ful.Operation, int64) (int64, error)
	List(ctx context.Context, tenant ful.TenantID, state, consolidation, shipment string, after ful.OperationID, limit int) ([]ful.OperationID, error)
}

type StartOperationCommand struct {
	CommandID   string
	Scope       Scope
	OperationID ful.OperationID
	Request     ful.OperationRequest
	OccurredAt  time.Time
}

// StartOperation records a new operation; for one already recorded under the id it checks that the request is the same
// and answers the record as it is (the platform resends a request to finish it).
func (d Deps) StartOperation(ctx context.Context, c StartOperationCommand) (Receipt, error) {
	hash, entered, stored, replayed, err := d.beginOperation(ctx, c.Scope, c.CommandID, c.OccurredAt, c)
	if err != nil || replayed {
		return stored, err
	}
	return d.writeOperation(ctx, c.Scope, c.CommandID, hash, func(txCtx context.Context) (*ful.Operation, int64, error) {
		if o, revision, err := d.Operations.Load(txCtx, c.Scope.TenantID, c.OperationID); err == nil {
			return o, revision, o.Same(c.Request.Kind, c.Request.RequestSHA256)
		} else if !errors.Is(err, bentorepo.ErrNotFound) {
			return nil, 0, err
		}
		o, err := ful.StartOperation(c.Scope.TenantID, c.OperationID, c.Request, c.Scope.ActorID, c.OccurredAt)
		if err != nil {
			return nil, 0, err
		}
		o.Stamp(entered)
		revision, err := d.Operations.Insert(txCtx, o)
		return o, revision, err
	})
}

type OperationStepCommand struct {
	CommandID        string
	Scope            Scope
	OperationID      ful.OperationID
	ExpectedRevision int64
	StepNo           int
	// Issue: the command the platform sends for the step, as sent; else the outcome: Refusal, or done when empty.
	Issue         bool
	StepCommandID string
	Payload       string
	Refusal       string
	Again         bool `json:",omitempty"` // since V2.189: the refused step's next attempt follows at once
	OccurredAt    time.Time
}

// RecordOperationStep records the command issued for the next step, for the actor, or the module's outcome of it.
func (d Deps) RecordOperationStep(ctx context.Context, c OperationStepCommand) (Receipt, error) {
	hash, entered, stored, replayed, err := d.beginOperation(ctx, c.Scope, c.CommandID, c.OccurredAt, c)
	if err != nil || replayed {
		return stored, err
	}
	return d.changeOperation(ctx, c.Scope, c.CommandID, hash, entered, c.OperationID, c.ExpectedRevision, func(o *ful.Operation) error {
		switch {
		case c.Issue:
			return o.Issue(c.StepNo, c.StepCommandID, c.Payload, c.Scope.ActorID, c.OccurredAt)
		case c.Refusal != "":
			return o.Refuse(c.StepNo, c.Refusal, c.Again, c.OccurredAt)
		}
		return o.Complete(c.StepNo, c.OccurredAt)
	})
}

type AbandonOperationCommand struct {
	CommandID        string
	Scope            Scope
	OperationID      ful.OperationID
	ExpectedRevision int64
	Reason           string
	OccurredAt       time.Time
}

// AbandonOperation gives an operation up, with a reason, by whoever asked for it, or on behalf by someone who also holds
// the permission to abandon others' operations (by name; the owner's decision of 2026-12-02).
func (d Deps) AbandonOperation(ctx context.Context, c AbandonOperationCommand) (Receipt, error) {
	hash, entered, stored, replayed, err := d.begin(ctx, c.Scope, c.CommandID, c.OccurredAt, c)
	if err != nil || replayed {
		return stored, err
	}
	if d.Operations == nil {
		return Receipt{}, ErrMissingDependency
	}
	if err = d.authorize(ctx, c.Scope, ActionAbandonExecutionOperation, ful.ShipmentID(c.OperationID)); err != nil {
		return Receipt{}, err
	}
	o, _, err := d.ReadOperation(ctx, c.Scope.TenantID, c.OperationID)
	if err != nil {
		return Receipt{}, err
	}
	onBehalf := o.State().RequestedBy != c.Scope.ActorID
	if onBehalf {
		if err = d.authorize(ctx, c.Scope, ActionAbandonOthersExecutionOperation, ful.ShipmentID(c.OperationID)); err != nil {
			return Receipt{}, err
		}
	}
	return d.changeOperation(ctx, c.Scope, c.CommandID, hash, entered, c.OperationID, c.ExpectedRevision, func(o *ful.Operation) error {
		if onBehalf != (o.State().RequestedBy != c.Scope.ActorID) {
			return ful.ErrConflict
		}
		return o.Abandon(c.Reason, c.Scope.ActorID, onBehalf, c.OccurredAt)
	})
}

// beginOperation is begin for the platform's own record: it also needs the record's store and the platform's permission.
func (d Deps) beginOperation(ctx context.Context, s Scope, commandID string, occurredAt time.Time, command any) (string, time.Time, Receipt, bool, error) {
	hash, entered, stored, replayed, err := d.begin(ctx, s, commandID, occurredAt, command)
	if err != nil || replayed {
		return hash, entered, stored, replayed, err
	}
	if d.Operations == nil {
		return "", time.Time{}, Receipt{}, false, ErrMissingDependency
	}
	if err = d.authorize(ctx, s, ActionRecordExecutionOperation, ""); err != nil {
		return "", time.Time{}, Receipt{}, false, err
	}
	return hash, entered, stored, false, nil
}

func (d Deps) changeOperation(ctx context.Context, s Scope, commandID, hash string, entered time.Time, id ful.OperationID, expected int64,
	apply func(*ful.Operation) error) (Receipt, error) {
	return d.writeOperation(ctx, s, commandID, hash, func(txCtx context.Context) (*ful.Operation, int64, error) {
		o, revision, err := d.Operations.Load(txCtx, s.TenantID, id)
		if err != nil {
			return nil, 0, err
		}
		if revision != expected {
			return nil, 0, ful.ErrConflict
		}
		if err = apply(o); err != nil {
			return nil, 0, err
		}
		o.Stamp(entered)
		newRevision, err := d.Operations.Save(txCtx, o, revision)
		return o, newRevision, err
	})
}

// writeOperation commits mutate's operation, its Outbox events and the command receipt in one transaction. A receipt
// stored meanwhile by a concurrent replay wins.
func (d Deps) writeOperation(ctx context.Context, s Scope, commandID, hash string, mutate func(context.Context) (*ful.Operation, int64, error)) (Receipt, error) {
	var result Receipt
	var changed *ful.Operation
	err := d.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		r, ok, err := d.Receipts.Find(txCtx, s.TenantID, commandID)
		if err != nil {
			return err
		}
		if ok {
			if r.RequestHash != hash {
				return ErrIdempotencyConflict
			}
			result = r
			return nil
		}
		o, revision, err := mutate(txCtx)
		if err != nil {
			return err
		}
		for _, e := range o.Pending() {
			if err = d.Outbox.EnqueueFULEvent(txCtx, e); err != nil {
				return err
			}
		}
		result = Receipt{CommandID: commandID, OperationID: o.ID(), NewRevision: revision, RequestHash: hash}
		if err = d.Receipts.Save(txCtx, s.TenantID, result); err != nil {
			return err
		}
		changed = o
		return nil
	})
	if err != nil {
		return Receipt{}, err
	}
	if changed != nil {
		changed.Acknowledge()
	}
	return result, nil
}

// ReadOperation reads an operation's record.
func (d Deps) ReadOperation(ctx context.Context, tenant ful.TenantID, id ful.OperationID) (*ful.Operation, int64, error) {
	if d.Operations == nil || d.Tx == nil {
		return nil, 0, ErrMissingDependency
	}
	var o *ful.Operation
	var revision int64
	err := d.Tx.WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		o, revision, err = d.Operations.Read(txCtx, tenant, id)
		return err
	})
	return o, revision, err
}

// ListOperations lists operations' records by id after the given one, at most limit (1 to 100).
func (d Deps) ListOperations(ctx context.Context, tenant ful.TenantID, state, consolidation, shipment string, after ful.OperationID, limit int) ([]*ful.Operation, []int64, error) {
	if d.Operations == nil || d.Tx == nil {
		return nil, nil, ErrMissingDependency
	}
	if limit < 1 || limit > 100 {
		return nil, nil, fmt.Errorf("%w: limit %d (1 to 100)", ErrInvalidQuery, limit)
	}
	var out []*ful.Operation
	var revisions []int64
	err := d.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		ids, err := d.Operations.List(txCtx, tenant, state, consolidation, shipment, after, limit)
		if err != nil {
			return err
		}
		for _, id := range ids {
			o, revision, err := d.Operations.Read(txCtx, tenant, id)
			if err != nil {
				return err
			}
			out, revisions = append(out, o), append(revisions, revision)
		}
		return nil
	})
	return out, revisions, err
}
