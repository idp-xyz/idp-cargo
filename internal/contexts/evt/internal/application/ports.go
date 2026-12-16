// Package application runs EVT's use cases. Business rules stay in domain; this package orders the steps: replay check,
// authorization, what the other contexts hold of the subject, asked outside any EVT transaction (rule T3), and one
// transaction for the evidence, its Outbox events and the command receipt (rule T2).
package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	evt "go.idp.xyz/idp-cargo/internal/contexts/evt/internal/domain"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

var (
	ErrUnauthenticated     = errors.New("evt application: unauthenticated")
	ErrUnauthorized        = errors.New("evt application: unauthorized")
	ErrIdempotencyConflict = errors.New("evt application: command id reused with a different payload")
	ErrMissingDependency   = errors.New("evt application: required dependency missing")
	ErrInvalidQuery        = errors.New("evt application: invalid query")
	ErrUnknownSubject      = errors.New("evt application: EVT_SUBJECT_UNKNOWN: no context knows the shipment or consolidation")
	ErrUnknownEvidence     = errors.New("evt application: no such evidence")
	ErrNoTemplate          = errors.New("evt application: EVT_NO_TEMPLATE: no milestone template for the subject's transport mode")
	ErrRecordedBefore      = errors.New("evt application: EVT_EVIDENCE_RECORDED_BEFORE: the same fact was recorded before and corrected or retracted since")
	ErrDuplicateID         = errors.New("evt application: the evidence id is taken")
	ErrRecordedMeanwhile   = errors.New("evt application: the same fact was recorded by another command meanwhile; send the command again to be answered with it")
)

// Scope is the verified caller of a command.
type Scope struct {
	TenantID string
	ActorID  string
}

// Receipt is a committed command's result.
type Receipt struct {
	CommandID   string
	EvidenceID  string
	RequestHash string
}

type TxRunner interface {
	WithinTransaction(context.Context, func(context.Context) error) error
}

// EvidenceStore reads and writes recorded evidence. Evidence is insert-only: Insert and Supersede fail with
// ErrDuplicateID or evt.ErrSuperseded when the row is there already.
type EvidenceStore interface {
	Get(ctx context.Context, tenant, id string) (evt.Recorded, bool, error)
	ByDedupKey(ctx context.Context, tenant, key string) (evt.Recorded, bool, error)
	OfSubject(ctx context.Context, tenant, kind, subject string) ([]evt.Recorded, error)
	Insert(ctx context.Context, r evt.Recorded) error
	Supersede(ctx context.Context, s evt.Supersession) error
}

type Receipts interface {
	Find(ctx context.Context, tenant, id string) (Receipt, bool, error)
	Save(ctx context.Context, tenant string, r Receipt) error
}

// Event is an EVT integration event before its envelope.
type Event struct {
	Type          string
	TenantID      string
	SubjectKind   string
	SubjectID     string
	EvidenceID    string
	Code          string
	NewEvidenceID string
	At            time.Time
}

type IntegrationOutbox interface {
	EnqueueEVTEvent(context.Context, Event) error
}

type Authorization interface {
	RequireEvidenceAction(ctx context.Context, s Scope, action, subjectKind, subjectID string) error
}

// Clock tells the time EVT records a command (T1).
type Clock interface{ Now() time.Time }

// Deps are the ports EVT's commands and queries use.
type Deps struct {
	Tx       TxRunner
	Evidence EvidenceStore
	Receipts Receipts
	Outbox   IntegrationOutbox
	Auth     Authorization
	Clock    Clock
	Window   kernel.RecordWindow
	Sources  api.Sources
}

func (d Deps) check(ctx context.Context, s Scope, commandID string, at time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if d.Tx == nil || d.Evidence == nil || d.Receipts == nil || d.Outbox == nil || d.Auth == nil || d.Clock == nil || d.Sources == nil {
		return ErrMissingDependency
	}
	if s.TenantID == "" || strings.TrimSpace(s.ActorID) == "" || commandID == "" || at.IsZero() {
		return ErrUnauthenticated
	}
	if scoped, ok := d.Tx.(interface{ TenantScope() string }); ok && scoped.TenantScope() != s.TenantID {
		return ErrUnauthorized
	}
	return nil
}

// begin checks a command and returns its stored receipt if it was committed already; otherwise it returns the hash of
// the request.
func (d Deps) begin(ctx context.Context, s Scope, commandID string, at time.Time, payload any) (hash string, stored Receipt, replayed bool, err error) {
	if err = d.check(ctx, s, commandID, at); err != nil {
		return "", Receipt{}, false, err
	}
	blob, err := json.Marshal(payload)
	if err != nil {
		return "", Receipt{}, false, err
	}
	sum := sha256.Sum256(blob)
	hash = hex.EncodeToString(sum[:])
	err = d.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		r, ok, err := d.Receipts.Find(txCtx, s.TenantID, commandID)
		if err != nil || !ok {
			return err
		}
		if r.RequestHash != hash {
			return ErrIdempotencyConflict
		}
		stored, replayed = r, true
		return nil
	})
	return hash, stored, replayed, err
}

// entered authorizes the command and returns the time EVT records it, if its business time lies within the record
// window before (T1).
func (d Deps) entered(ctx context.Context, s Scope, action, kind, subject string, at time.Time) (time.Time, error) {
	if err := d.Auth.RequireEvidenceAction(ctx, s, action, kind, subject); err != nil {
		return time.Time{}, fmt.Errorf("%w: %v", ErrUnauthorized, err)
	}
	now := d.Clock.Now().UTC().Truncate(time.Microsecond)
	if err := d.Window.Check(at, now); err != nil {
		return time.Time{}, fmt.Errorf("%w: business time %s, recorded %s", err, at.Format(time.RFC3339), now.Format(time.RFC3339))
	}
	return now, nil
}

// subject asks the other contexts for the subject: its template and, for a shipment, its service scope.
func (d Deps) subject(ctx context.Context, tenant, kind, id string) (evt.Subject, error) {
	var mode, scope string
	switch kind {
	case api.SubjectShipment:
		f, err := d.Sources.ShipmentFacts(ctx, tenant, id)
		if err != nil {
			return evt.Subject{}, unknown(err, kind, id)
		}
		mode, scope = f.Mode, f.ServiceScope
	case api.SubjectConsolidation:
		f, err := d.Sources.ConsolidationFacts(ctx, tenant, id)
		if err != nil {
			return evt.Subject{}, unknown(err, kind, id)
		}
		mode = f.Mode
	default:
		return evt.Subject{}, fmt.Errorf("%w: subject kind %q", evt.ErrInvalidEvidence, kind)
	}
	t, ok := evt.TemplateOf(mode)
	if !ok {
		return evt.Subject{}, fmt.Errorf("%w: %s %s is %q", ErrNoTemplate, kind, id, mode)
	}
	return evt.Subject{Kind: kind, ID: id, Template: t, Scope: scope}, nil
}

func unknown(err error, kind, id string) error {
	if errors.Is(err, api.ErrNotFound) {
		return fmt.Errorf("%w: %s %s", ErrUnknownSubject, kind, id)
	}
	return err
}

// commit writes within one transaction, unless a concurrent replay stored the receipt meanwhile.
func (d Deps) commit(ctx context.Context, s Scope, commandID, hash string, write func(context.Context) (string, []Event, error)) (Receipt, error) {
	var result Receipt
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
		id, events, err := write(txCtx)
		if err != nil {
			return err
		}
		for _, e := range events {
			if err = d.Outbox.EnqueueEVTEvent(txCtx, e); err != nil {
				return err
			}
		}
		result = Receipt{CommandID: commandID, EvidenceID: id, RequestHash: hash}
		return d.Receipts.Save(txCtx, s.TenantID, result)
	})
	return result, err
}

// Record records evidence of a subject. The same fact recorded before is answered with the evidence recorded first,
// and nothing is written but the receipt; when that evidence was corrected or retracted since, the entry is refused:
// the correction stands.
func (d Deps) Record(ctx context.Context, c api.RecordEvidence) (Receipt, error) {
	s := Scope{TenantID: c.TenantID, ActorID: c.ActorID}
	hash, stored, replayed, err := d.begin(ctx, s, c.CommandID, c.OccurredAt, c)
	if err != nil || replayed {
		return stored, err
	}
	now, err := d.entered(ctx, s, api.ActionRecordEvidence, c.SubjectKind, c.SubjectID, c.OccurredAt)
	if err != nil {
		return Receipt{}, err
	}
	subject, err := d.subject(ctx, c.TenantID, c.SubjectKind, c.SubjectID)
	if err != nil {
		return Receipt{}, err
	}
	rec, err := evt.Record(c.TenantID, subject, evt.Recorded{ID: c.EvidenceID, Code: c.Code, Classifier: c.Classifier, EventAt: stamp(c.EventAt),
		Document: evt.Document(c.Document), Transport: c.Transport, Location: c.Location, Pieces: c.Pieces, TotalPieces: c.TotalPieces, Note: c.Note},
		c.ActorID, stamp(c.OccurredAt))
	if err != nil {
		return Receipt{}, err
	}
	// a fact that happened is recorded within the record window after it happened (the design's OD-1)
	if rec.Classifier == api.Actual {
		if err = d.Window.Check(rec.EventAt, now); err != nil {
			return Receipt{}, fmt.Errorf("%w: the fact happened %s, recorded %s", err, rec.EventAt.Format(time.RFC3339), now.Format(time.RFC3339))
		}
	}
	rec.EnteredAt = now
	return d.commit(ctx, s, c.CommandID, hash, func(txCtx context.Context) (string, []Event, error) {
		if before, ok, err := d.Evidence.ByDedupKey(txCtx, c.TenantID, rec.DedupKey()); err != nil {
			return "", nil, err
		} else if ok {
			if before.SupersededBy != "" || before.Retracted {
				return "", nil, fmt.Errorf("%w: evidence %s (%s)", ErrRecordedBefore, before.ID, before.SupersedeReason)
			}
			return before.ID, nil, nil
		}
		if err := d.Evidence.Insert(txCtx, rec); err != nil {
			return "", nil, err
		}
		return rec.ID, []Event{{Type: api.EvidenceRecorded, TenantID: c.TenantID, SubjectKind: rec.SubjectKind, SubjectID: rec.SubjectID, EvidenceID: rec.ID,
			Code: rec.Code, At: rec.At}}, nil
	})
}

// Supersede corrects or retracts recorded evidence.
func (d Deps) Supersede(ctx context.Context, c api.SupersedeEvidence) (Receipt, error) {
	s := Scope{TenantID: c.TenantID, ActorID: c.ActorID}
	hash, stored, replayed, err := d.begin(ctx, s, c.CommandID, c.OccurredAt, c)
	if err != nil || replayed {
		return stored, err
	}
	var old evt.Recorded
	found := false
	if err = d.Tx.WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		old, found, err = d.Evidence.Get(txCtx, c.TenantID, c.EvidenceID)
		return err
	}); err != nil {
		return Receipt{}, err
	}
	if !found {
		return Receipt{}, fmt.Errorf("%w: %s", ErrUnknownEvidence, c.EvidenceID)
	}
	now, err := d.entered(ctx, s, api.ActionSupersedeEvidence, old.SubjectKind, old.SubjectID, c.OccurredAt)
	if err != nil {
		return Receipt{}, err
	}
	subject, err := d.subject(ctx, c.TenantID, old.SubjectKind, old.SubjectID)
	if err != nil {
		return Receipt{}, err
	}
	var correction *evt.Recorded
	if c.Correction != nil {
		correction = &evt.Recorded{EventAt: stamp(c.Correction.EventAt), Document: evt.Document(c.Correction.Document), Transport: c.Correction.Transport,
			Location: c.Correction.Location, Pieces: c.Correction.Pieces, TotalPieces: c.Correction.TotalPieces, Note: c.Correction.Note}
	}
	rec, sup, err := evt.Supersede(old, subject, c.NewID, correction, c.Reason, c.ActorID, stamp(c.OccurredAt))
	if err != nil {
		return Receipt{}, err
	}
	if rec != nil && rec.Classifier == api.Actual {
		if err = d.Window.Check(rec.EventAt, now); err != nil {
			return Receipt{}, fmt.Errorf("%w: the fact happened %s, recorded %s", err, rec.EventAt.Format(time.RFC3339), now.Format(time.RFC3339))
		}
	}
	sup.EnteredAt = now
	return d.commit(ctx, s, c.CommandID, hash, func(txCtx context.Context) (string, []Event, error) {
		result := old.ID
		if rec != nil {
			rec.EnteredAt = now
			if err := d.Evidence.Insert(txCtx, *rec); err != nil {
				return "", nil, err
			}
			result = rec.ID
		}
		if err := d.Evidence.Supersede(txCtx, sup); err != nil {
			return "", nil, err
		}
		return result, []Event{{Type: api.EvidenceSuperseded, TenantID: c.TenantID, SubjectKind: old.SubjectKind, SubjectID: old.SubjectID, EvidenceID: old.ID,
			Code: old.Code, NewEvidenceID: sup.NewID, At: sup.At}}, nil
	})
}

// stamp truncates to the microsecond precision of timestamptz.
func stamp(t time.Time) time.Time {
	if t.IsZero() {
		return t
	}
	return t.UTC().Truncate(time.Microsecond)
}
