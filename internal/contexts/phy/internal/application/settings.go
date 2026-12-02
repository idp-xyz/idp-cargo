package application

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	bentorepo "go.idp.xyz/idp-bento-go/repository"
	phy "go.idp.xyz/idp-cargo/internal/contexts/phy/internal/domain"
	"go.idp.xyz/idp-cargo/internal/foundation/settings"
)

// PHY's settings (V2.120), as SEA's (V2.100) run in SEA: the commands take the tenant's settings lock first, before they
// look for their own receipt (a second copy of a command that waited for the first answers its receipt, as a replay
// does), and read the whole ledger, because what a change set means depends on the others in force. They read PHY's
// clock only once they hold the lock, so that commands are stamped in the order they commit, and commit the rows and the
// receipt in one transaction. They record the system's time (T1), never a business time. They publish no event: no
// other context follows PHY's settings, and the ledger's rows are their record.

// Actions of the settings, granted by name only (the composition root): proposing and cancelling a change, approving one.
const (
	ActionConfigureSettings Action = "ConfigureSettings"
	ActionApproveSettings   Action = "ApproveSettings"
)

// SettingsStore keeps the change sets of PHY's settings: a proposal with its entries, an approval and a cancellation,
// each a row of its own that is only inserted. Lock and LockShared take the tenant's settings lock until the
// transaction ends: a settings command takes it exclusively, a check that reads the settings in shared mode. Load reads
// the ledger in a write transaction and Read in a query's snapshot.
type SettingsStore interface {
	Lock(ctx context.Context, tenant phy.TenantID) error
	LockShared(ctx context.Context, tenant phy.TenantID) error
	Load(ctx context.Context, tenant phy.TenantID) (*settings.Ledger, error)
	Read(ctx context.Context, tenant phy.TenantID) (*settings.Ledger, error)
	InsertChange(ctx context.Context, tenant phy.TenantID, c settings.ChangeSet) error
	InsertApproval(ctx context.Context, tenant phy.TenantID, id string, a settings.Approval) error
	InsertCancellation(ctx context.Context, tenant phy.TenantID, id string, c settings.Cancellation) error
}

// phyWords says the shared ledger's refusals in PHY's words: the ledger names FIN's commands and clock in the ways out it
// gives. The refusal keeps its kinds.
type phyWords struct{ err error }

var phyReplacer = strings.NewReplacer("CancelFinSettingsChange", "CancelPhySettingsChange", "ListFinSettingsChanges", "ListPhySettingsChanges",
	"FIN's clock", "PHY's clock", "FIN's own call", "PHY's own call")

func (e phyWords) Error() string { return phyReplacer.Replace(e.err.Error()) }
func (e phyWords) Unwrap() error { return e.err }

// inPhyWords puts a refusal of the ledger into PHY's words; any other error is as it was.
func inPhyWords(err error) error {
	if err != nil && errors.Is(err, settings.ErrRefused) {
		return phyWords{err}
	}
	return err
}

// SettingsCommand is a settings command as asked: who asks, under which command id, for which change set, and the
// payload as sent (hashed for the replay).
type SettingsCommand struct {
	Scope     Scope
	CommandID string
	ChangeID  string
	Action    Action
	Payload   any
}

// settingsBegin checks a settings command, authorizes it and answers its stored receipt if it was committed already.
func (d Deps) settingsBegin(ctx context.Context, c SettingsCommand) (hash string, stored Receipt, replayed bool, err error) {
	if err = ctx.Err(); err != nil {
		return "", Receipt{}, false, err
	}
	if d.Tx == nil || d.Settings == nil || d.Receipts == nil || d.Auth == nil || d.Clock == nil {
		return "", Receipt{}, false, ErrMissingDependency
	}
	if c.Scope.TenantID == "" || strings.TrimSpace(c.Scope.ActorID) == "" || c.CommandID == "" {
		return "", Receipt{}, false, ErrUnauthenticated
	}
	if scoped, ok := d.Tx.(interface{ TenantScope() string }); ok && scoped.TenantScope() != string(c.Scope.TenantID) {
		return "", Receipt{}, false, ErrUnauthorized
	}
	if err = d.Auth.RequireConsolidationAction(ctx, c.Scope, c.Action, phy.ConsolidationID(c.ChangeID)); err != nil {
		return "", Receipt{}, false, fmt.Errorf("%w: %v", ErrUnauthorized, err)
	}
	if hash, err = requestHash(c.Payload); err != nil {
		return "", Receipt{}, false, err
	}
	stored, replayed, err = d.replay(ctx, c.Scope.TenantID, c.CommandID, hash)
	return hash, stored, replayed, err
}

// writeSettings runs a settings command in one transaction: the tenant's lock, then the receipt, then mutate with the
// time read under the lock, then the receipt saved.
func (d Deps) writeSettings(ctx context.Context, c SettingsCommand, hash string, mutate func(context.Context, *settings.Ledger, time.Time) (Receipt, error)) (Receipt, error) {
	var result Receipt
	err := d.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		if err := d.Settings.Lock(txCtx, c.Scope.TenantID); err != nil {
			return err
		}
		r, ok, err := d.Receipts.Find(txCtx, c.Scope.TenantID, c.CommandID)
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
		ledger, err := d.Settings.Load(txCtx, c.Scope.TenantID)
		if err != nil {
			return err
		}
		receipt, err := mutate(txCtx, ledger, d.Clock.Now().UTC().Truncate(time.Microsecond))
		if err != nil {
			return inPhyWords(err)
		}
		receipt.CommandID, receipt.RequestHash, receipt.SettingsChangeID = c.CommandID, hash, c.ChangeID
		if err = d.Receipts.Save(txCtx, c.Scope.TenantID, receipt); err != nil {
			return err
		}
		result = receipt
		return nil
	})
	return result, err
}

func (d Deps) settingsCommand(ctx context.Context, c SettingsCommand, mutate func(context.Context, *settings.Ledger, time.Time) (Receipt, error)) (Receipt, error) {
	hash, stored, replayed, err := d.settingsBegin(ctx, c)
	if err != nil || replayed {
		return stored, err
	}
	return d.writeSettings(ctx, c, hash, mutate)
}

// ProposeSettings proposes a change set of the entries named; one that only tightens or keeps is approved at once. The
// receipt's revision is the records the change set has: its proposal, and its approval when it only tightens.
func (d Deps) ProposeSettings(ctx context.Context, c SettingsCommand, entries []settings.Entry, reason string, effective time.Time) (Receipt, error) {
	return d.settingsCommand(ctx, c, func(txCtx context.Context, ledger *settings.Ledger, now time.Time) (Receipt, error) {
		cs, err := ledger.Propose(PhySettingsCatalogue(), settings.Proposal{ID: c.ChangeID, Entries: entries, Reason: reason, By: c.Scope.ActorID, At: now,
			Effective: effective})
		if err != nil {
			return Receipt{}, err
		}
		if err = d.Settings.InsertChange(txCtx, c.Scope.TenantID, cs); err != nil {
			return Receipt{}, err
		}
		r := Receipt{NewRevision: 1}
		if cs.Approval != nil {
			r.NewRevision, r.SettingsVersion = 2, cs.Approval.Version
		}
		return r, nil
	})
}

// ApproveSettings approves a change set that waits for a second person: the approver is not its proposer.
func (d Deps) ApproveSettings(ctx context.Context, c SettingsCommand) (Receipt, error) {
	return d.settingsCommand(ctx, c, func(txCtx context.Context, ledger *settings.Ledger, now time.Time) (Receipt, error) {
		a, err := ledger.Approve(PhySettingsCatalogue(), c.ChangeID, c.Scope.ActorID, now)
		if err != nil {
			return Receipt{}, err
		}
		if err = d.Settings.InsertApproval(txCtx, c.Scope.TenantID, c.ChangeID, a); err != nil {
			return Receipt{}, err
		}
		return Receipt{NewRevision: 2, SettingsVersion: a.Version}, nil
	})
}

// CancelSettings cancels a change set that is not in force yet, with a reason; role is the permission the canceller acts
// under (CONFIGURER or APPROVER).
func (d Deps) CancelSettings(ctx context.Context, c SettingsCommand, reason, role string) (Receipt, error) {
	return d.settingsCommand(ctx, c, func(txCtx context.Context, ledger *settings.Ledger, now time.Time) (Receipt, error) {
		cs, ok := ledger.Find(c.ChangeID)
		if !ok {
			return Receipt{}, unknownChange(c.ChangeID)
		}
		x, err := ledger.Cancel(PhySettingsCatalogue(), c.ChangeID, c.Scope.ActorID, reason, now)
		if err != nil {
			return Receipt{}, err
		}
		x.Role = role
		if err = d.Settings.InsertCancellation(txCtx, c.Scope.TenantID, c.ChangeID, x); err != nil {
			return Receipt{}, err
		}
		revision := int64(2)
		if cs.Approval != nil {
			revision = 3
		}
		return Receipt{NewRevision: revision}, nil
	})
}

// RefuseSettings is an approver's refusal of a change set that waits for approval, with a reason.
func (d Deps) RefuseSettings(ctx context.Context, c SettingsCommand, reason string) (Receipt, error) {
	return d.settingsCommand(ctx, c, func(txCtx context.Context, ledger *settings.Ledger, now time.Time) (Receipt, error) {
		x, err := ledger.Refuse(c.ChangeID, c.Scope.ActorID, reason, now)
		if err != nil {
			return Receipt{}, err
		}
		if err = d.Settings.InsertCancellation(txCtx, c.Scope.TenantID, c.ChangeID, x); err != nil {
			return Receipt{}, err
		}
		return Receipt{NewRevision: 2}, nil
	})
}

func unknownChange(id string) error {
	return fmt.Errorf("%w: change set %s; list the tenant's change sets (ListPhySettingsChanges) for the IDs", bentorepo.ErrNotFound, id)
}

// TolerancesNow reads the tolerances for a check PHY records, inside the check's own transaction, and answers the time
// the check is to be recorded at: it takes the tenant's settings lock in shared mode, then reads PHY's clock, so that a
// settings command (which stamps its time under the exclusive lock) committed before the lock was granted is stamped
// before that time and one that waited for the check after it; the time is no earlier than notBefore (the time the
// command began) nor than the latest time the ledger records (a clock behind a change already committed). The check is
// recorded at that time, and the tolerances are the ones in force then (SEA's DecisionSettings). With no settings store
// wired, the defaults are answered, version 0.
func (d Deps) TolerancesNow(ctx context.Context, tenant phy.TenantID, notBefore time.Time) (Tolerances, time.Time, error) {
	cat := PhySettingsCatalogue()
	if d.Settings == nil {
		cfg, _, err := settings.NewLedger(nil).ConfigAt(cat, settings.TenantScope, notBefore)
		return tolerancesOf(cfg, 0), notBefore, err
	}
	if err := d.Settings.LockShared(ctx, tenant); err != nil {
		return Tolerances{}, time.Time{}, err
	}
	at := d.Clock.Now().UTC().Truncate(time.Microsecond)
	if at.Before(notBefore) {
		at = notBefore
	}
	ledger, err := d.Settings.Load(ctx, tenant)
	if err != nil {
		return Tolerances{}, time.Time{}, err
	}
	if latest := ledger.Latest(); latest.After(at) {
		at = latest
	}
	cfg, version, err := ledger.ConfigAt(cat, settings.TenantScope, at)
	if err != nil {
		return Tolerances{}, time.Time{}, inPhyWords(err)
	}
	return tolerancesOf(cfg, version), at, nil
}

// SettingsInForce is the settings at a time, with the version in force.
type SettingsInForce struct {
	At      time.Time
	Version int
	Config  settings.Config
}

// SettingsAt reads what is in force at a time (the time of the read when at is zero), in one snapshot.
func (r Reads) SettingsAt(ctx context.Context, tenant phy.TenantID, at time.Time) (SettingsInForce, error) {
	if r.Settings == nil || r.Clock == nil {
		return SettingsInForce{}, ErrMissingDependency
	}
	if tenant == "" {
		return SettingsInForce{}, ErrInvalidQuery
	}
	if at.IsZero() {
		at = r.Clock.Now().UTC().Truncate(time.Microsecond)
	}
	out := SettingsInForce{At: at}
	err := r.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		ledger, err := r.Settings.Read(txCtx, tenant)
		if err != nil {
			return err
		}
		out.Config, out.Version, err = ledger.ConfigAt(PhySettingsCatalogue(), settings.TenantScope, at)
		return inPhyWords(err)
	})
	return out, err
}

// SettingsChanges reads the change sets of the tenant in the order proposed, with the time they are read at.
func (r Reads) SettingsChanges(ctx context.Context, tenant phy.TenantID) ([]settings.ChangeSet, time.Time, error) {
	if r.Settings == nil || r.Clock == nil {
		return nil, time.Time{}, ErrMissingDependency
	}
	if tenant == "" {
		return nil, time.Time{}, ErrInvalidQuery
	}
	now := r.Clock.Now().UTC().Truncate(time.Microsecond)
	var sets []settings.ChangeSet
	err := r.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		ledger, err := r.Settings.Read(txCtx, tenant)
		if err == nil {
			sets = slices.Clone(ledger.Sets())
		}
		return err
	})
	return sets, now, err
}
