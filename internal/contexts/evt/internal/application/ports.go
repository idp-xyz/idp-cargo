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
	ErrRecordedBefore      = errors.New("evt application: EVT_EVIDENCE_RECORDED_BEFORE: the same fact was recorded before and corrected since: the correction stands")
	ErrDuplicateID         = errors.New("evt application: the evidence id is taken")
	ErrRecordedAlready     = errors.New("evt application: EVT_EVIDENCE_RECORDED_ALREADY: the fact as corrected is recorded already")
	ErrRecordedOtherwise   = errors.New("evt application: EVT_EVIDENCE_RECORDED_OTHERWISE: the same fact is recorded already and states something else; correct that evidence")
	ErrWrittenMeanwhile    = errors.New("evt application: another command wrote the same meanwhile; send the command again to be answered with it")
)

// Scope is the verified caller of a command.
type Scope struct {
	TenantID string
	ActorID  string
}

// Receipt is a committed command's result: the evidence written, or the case changed and its revision after it.
type Receipt struct {
	CommandID   string
	EvidenceID  string
	CaseID      string
	Revision    int
	RequestHash string
	// a settings command's (V2.145): the change set, its records (Revision) and the settings version an approval made
	SettingsChangeID string
	SettingsVersion  int
}

type TxRunner interface {
	WithinTransaction(context.Context, func(context.Context) error) error
}

// EvidenceStore reads and writes recorded evidence. Evidence is insert-only: Insert and Supersede fail with
// ErrDuplicateID or evt.ErrSuperseded when the row is there already.
type EvidenceStore interface {
	Get(ctx context.Context, tenant, id string) (evt.Recorded, bool, error)
	Stating(ctx context.Context, r evt.Recorded) ([]evt.Recorded, error)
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
	EventNo       int // of a case's event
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
	Cases    CaseStore     // the exception cases' commands only
	Settings SettingsStore // EVT's settings (V2.145): its commands, and the handling limits of the cases opened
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
	return d.recorded(at)
}

// recorded answers the time EVT records a command at, if its business time lies within the record window before.
func (d Deps) recorded(at time.Time) (time.Time, error) {
	now := d.Clock.Now().UTC().Truncate(time.Microsecond)
	if err := d.Window.Check(at, now); err != nil {
		return time.Time{}, fmt.Errorf("%w: business time %s, recorded %s", err, at.Format(time.RFC3339), now.Format(time.RFC3339))
	}
	return now, nil
}

// subject asks the other contexts for the subject: its template, for a shipment its service scope, and whether its
// consolidation is a co-loader's.
func (d Deps) subject(ctx context.Context, tenant, kind, id string) (evt.Subject, error) {
	if kind != api.SubjectShipment && kind != api.SubjectConsolidation {
		return evt.Subject{}, fmt.Errorf("%w: subject kind %q", evt.ErrInvalidEvidence, kind)
	}
	p, err := d.Sources.SubjectProfile(ctx, tenant, kind, id)
	if err != nil {
		return evt.Subject{}, unknown(err, kind, id)
	}
	t, ok := evt.TemplateOf(p.Mode)
	if !ok {
		return evt.Subject{}, fmt.Errorf("%w: %s %s is %q", ErrNoTemplate, kind, id, p.Mode)
	}
	return evt.Subject{Kind: kind, ID: id, Template: t, Scope: p.ServiceScope, CoLoad: p.CoLoad, Customs: p.ExportCustoms}, nil
}

func unknown(err error, kind, id string) error {
	if errors.Is(err, api.ErrNotFound) {
		return fmt.Errorf("%w: %s %s", ErrUnknownSubject, kind, id)
	}
	return err
}

// commit writes within one transaction, unless a concurrent replay stored the receipt meanwhile.
func (d Deps) commit(ctx context.Context, s Scope, commandID, hash string, write func(context.Context) (string, []Event, error),
	shape ...func(*Receipt)) (Receipt, error) {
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
		for _, f := range shape {
			f(&result)
		}
		return d.Receipts.Save(txCtx, s.TenantID, result)
	})
	return result, err
}

// replaced reports whether evidence that does not stand has evidence standing in its place: its correction, or the
// correction of that. Retracted evidence, and evidence whose corrections ended in a retraction, has none.
func (d Deps) replaced(ctx context.Context, r evt.Recorded) (bool, error) {
	for range 1000 {
		if r.SupersededBy == "" {
			return r.Stands(), nil
		}
		next, found, err := d.Evidence.Get(ctx, r.TenantID, r.SupersededBy)
		if err != nil || !found {
			return false, err
		}
		r = next
	}
	return true, nil
}

// Record records evidence of a subject. The same fact recorded before is answered with the evidence recorded first
// when it states the same, and nothing is written but the receipt; when it states otherwise the entry is refused: that
// evidence is to be corrected. When the evidence of the fact was corrected the entry is refused too: the correction
// stands. When it was retracted, or its corrections were, the fact is recorded anew (the owner's twenty-seventh
// decision, 4).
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
		before, err := d.Evidence.Stating(txCtx, rec)
		if err != nil {
			return "", nil, err
		}
		for _, b := range before { // evidence of the fact that stands: it is the answer, or it states otherwise
			switch {
			case b.Stands() && !b.StatesAs(rec):
				return "", nil, fmt.Errorf("%w: evidence %s", ErrRecordedOtherwise, b.ID)
			case b.Stands():
				return b.ID, nil, nil
			}
		}
		followed := map[string]bool{}
		for _, b := range before {
			followed[b.Rerecords] = true
			if replaced, err := d.replaced(txCtx, b); err != nil {
				return "", nil, err
			} else if replaced {
				return "", nil, fmt.Errorf("%w: evidence %s (%s)", ErrRecordedBefore, b.ID, b.SupersedeReason)
			}
		}
		for _, b := range before { // recorded anew: it follows the last record of the fact that was evidence of its own
			if !followed[b.ID] && b.Supersedes == "" {
				rec.Rerecords = b.ID
			}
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
	// a correction's event time is not held to the record window: evidence recorded in time is corrected whenever the
	// mistake is found (the owner's twenty-seventh decision, 4)
	sup.EnteredAt = now
	return d.commit(ctx, s, c.CommandID, hash, func(txCtx context.Context) (string, []Event, error) {
		result := old.ID
		// the evidence as it is now: another command may have superseded it since it was read
		if current, found, err := d.Evidence.Get(txCtx, c.TenantID, old.ID); err != nil {
			return "", nil, err
		} else if !found || !current.Stands() {
			return "", nil, fmt.Errorf("%w: %s", evt.ErrSuperseded, old.ID)
		}
		if rec != nil {
			// a correction that states what other evidence already says would leave the fact recorded twice
			stating, err := d.Evidence.Stating(txCtx, *rec)
			if err != nil {
				return "", nil, err
			}
			for _, b := range stating {
				switch {
				case b.Supersedes == old.ID: // another command corrected the evidence meanwhile, committing after the read above
					return "", nil, fmt.Errorf("%w: %s", evt.ErrSuperseded, old.ID)
				case b.Stands() && b.ID != old.ID:
					return "", nil, fmt.Errorf("%w: evidence %s; retract %s instead", ErrRecordedAlready, b.ID, old.ID)
				}
			}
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
