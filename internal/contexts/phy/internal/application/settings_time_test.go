package application

import (
	"context"
	"testing"
	"time"

	phy "go.idp.xyz/idp-cargo/internal/contexts/phy/internal/domain"
	"go.idp.xyz/idp-cargo/internal/foundation/settings"
)

// ledgerStore answers one ledger and records whether the shared lock was taken before the ledger was read.
type ledgerStore struct {
	ledger     *settings.Ledger
	locked     bool
	readLocked bool
}

func (s *ledgerStore) Lock(context.Context, phy.TenantID) error       { return nil }
func (s *ledgerStore) LockShared(context.Context, phy.TenantID) error { s.locked = true; return nil }
func (s *ledgerStore) Load(context.Context, phy.TenantID) (*settings.Ledger, error) {
	s.readLocked = s.locked
	return s.ledger, nil
}
func (s *ledgerStore) Read(context.Context, phy.TenantID) (*settings.Ledger, error) {
	return s.ledger, nil
}
func (s *ledgerStore) InsertChange(context.Context, phy.TenantID, settings.ChangeSet) error {
	return nil
}
func (s *ledgerStore) InsertApproval(context.Context, phy.TenantID, string, settings.Approval) error {
	return nil
}
func (s *ledgerStore) InsertCancellation(context.Context, phy.TenantID, string, settings.Cancellation) error {
	return nil
}

type fixedClock struct{ at time.Time }

func (c fixedClock) Now() time.Time { return c.at }

// The tolerances a check applies are the ones in force at the time it is recorded at: the clock read under the shared
// lock, never earlier than the command's start nor than the latest time the ledger records (the review of V2.120).
func TestTolerancesAreThoseInForceAtTheTimeRecorded(t *testing.T) {
	t0 := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	exact := settings.Entry{Scope: settings.TenantScope, Key: SettingP1, Value: ValueExact}
	cs, err := settings.NewLedger(nil).Propose(PhySettingsCatalogue(), settings.Proposal{ID: "C-1", Entries: []settings.Entry{exact}, Reason: "why",
		By: "sup", At: t0.Add(50 * time.Millisecond)})
	if err != nil || cs.Approval == nil {
		t.Fatal(cs, err)
	}
	store := &ledgerStore{ledger: settings.NewLedger([]settings.ChangeSet{cs})}
	for name, tc := range map[string]struct {
		clock, notBefore, want time.Time
		version                int
	}{
		"the clock after the change":  {t0.Add(60 * time.Millisecond), t0, t0.Add(60 * time.Millisecond), 1},
		"the clock behind the change": {t0.Add(10 * time.Millisecond), t0, t0.Add(50 * time.Millisecond), 1},
		"the clock behind the start":  {t0.Add(-time.Second), t0.Add(70 * time.Millisecond), t0.Add(70 * time.Millisecond), 1},
	} {
		store.locked, store.readLocked = false, false
		tol, at, err := Deps{Settings: store, Clock: fixedClock{tc.clock}}.TolerancesNow(context.Background(), "T", tc.notBefore)
		if err != nil || !at.Equal(tc.want) || tol.Version != tc.version || tol.ReceivingWeight != 0 || !store.readLocked {
			t.Errorf("%s: %+v at %s, %v (read under the lock: %v)", name, tol, at, err, store.readLocked)
		}
	}
	// before the change, the defaults
	empty := &ledgerStore{ledger: settings.NewLedger(nil)}
	if tol, at, err := (Deps{Settings: empty, Clock: fixedClock{t0}}).TolerancesNow(context.Background(), "T", t0); err != nil || !at.Equal(t0) ||
		tol.Version != 0 || tol.ReceivingWeight != 500 {
		t.Fatalf("the defaults: %+v %s %v", tol, at, err)
	}
}
