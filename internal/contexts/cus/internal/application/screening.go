package application

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	cus "go.idp.xyz/idp-cargo/internal/contexts/cus/internal/domain"
)

// CUS V2.155: screening's use cases (验收标准_阶段7_报关与舱单.md 二十一). The compliance actions are authorized by name
// (the platform decides); a subject is screened as the platform answers it, against the active versions read in the
// same transaction as the run is written.

var ErrUnknownScreening = errors.New("cus application: no such screening list or case")

// ScreeningStore reads and writes screening lists and cases; Lock* hold the row.
type ScreeningStore interface {
	GetList(ctx context.Context, tenant, id string) (*cus.ScreeningList, int64, error)
	LockList(ctx context.Context, tenant, id string) (*cus.ScreeningList, int64, error)
	Lists(ctx context.Context, tenant string) ([]string, error)
	ActiveLists(ctx context.Context, tenant string) ([]cus.ActiveList, error)
	LockActiveRefs(ctx context.Context, tenant string) ([]cus.ListRef, error)
	InsertList(ctx context.Context, l *cus.ScreeningList) error
	SaveList(ctx context.Context, l *cus.ScreeningList, expected int64) (int64, error)
	GetCase(ctx context.Context, tenant, id string) (*cus.ScreeningCase, int64, error)
	LockCase(ctx context.Context, tenant, id string) (*cus.ScreeningCase, int64, error)
	CaseOf(ctx context.Context, tenant, kind, subject string) (string, bool, error)
	CasesOf(ctx context.Context, tenant string, parties, orders []string) ([]string, error)
	// HeldCases are the cases that may be held, each with what tells whether it is and since when, and no more: their runs'
	// times, outcomes and matches, and their decisions
	HeldCases(ctx context.Context, tenant string) ([]*cus.ScreeningCase, error)
	// Entries are a version's entries after a number, those that say text (when it is given), at most limit
	Entries(ctx context.Context, tenant, list string, version, after int, text string, limit int) ([]cus.ListEntry, error)
	// EntryNames are the names of the entries the cases' runs matched
	EntryNames(ctx context.Context, tenant string, cases []string) (map[EntryRef]string, error)
	StaleCases(ctx context.Context, tenant, after string, since time.Time, limit int) ([]string, error)
	ScreenedParties(ctx context.Context, tenant string, parties []string) ([]string, error)
	InsertCase(ctx context.Context, c *cus.ScreeningCase) error
	SaveCase(ctx context.Context, c *cus.ScreeningCase, expected int64) (int64, error)
}

func (d Deps) screeningReady() error {
	if d.Screening == nil || d.ScreeningSources == nil {
		return ErrMissingDependency
	}
	return nil
}

// EntryRef is an entry of a list's version.
type EntryRef struct {
	ListID  string
	Version int
	No      int
}

// screeningCaseID is the case of a subject: stable, from the tenant and the subject.
func screeningCaseID(tenant, kind, subject string) string {
	sum := sha256.Sum256([]byte(tenant + "\x00" + kind + "\x00" + subject))
	return "SC-" + hex.EncodeToString(sum[:])[:24]
}

// ImportScreeningList records a version of a list, creating the list the first time.
func (d Deps) ImportScreeningList(ctx context.Context, cmd api.ImportScreeningList) (Receipt, error) {
	if err := d.screeningReady(); err != nil {
		return Receipt{}, err
	}
	s := Scope{cmd.TenantID, cmd.ActorID}
	hash, stored, replayed, err := d.begin(ctx, s, cmd.CommandID, cmd)
	if err != nil || replayed {
		return stored, err
	}
	at := cmd.OccurredAt.UTC()
	entered, err := d.entered(ctx, s, api.ActionImportScreeningList, cmd.ListID, at)
	if err != nil {
		return Receipt{}, err
	}
	v := cus.ListVersion{SourceURL: strings.TrimSpace(cmd.SourceURL), RetrievedAt: cmd.RetrievedAt, SHA256: strings.ToLower(cmd.SHA256)}
	for _, e := range cmd.Entries {
		v.Entries = append(v.Entries, cus.ListEntry{Name: e.Name, Aliases: e.Aliases, Identifiers: e.Identifiers, Country: e.Country, Raw: e.Raw})
	}
	return d.commit(ctx, s, cmd.CommandID, hash, func(txCtx context.Context) (Receipt, []cus.Event, error) {
		l, revision, err := d.Screening.LockList(txCtx, cmd.TenantID, cmd.ListID)
		created := errors.Is(err, ErrUnknownScreening)
		if created {
			if l, err = cus.NewScreeningList(cmd.TenantID, cmd.ListID, cus.ListKind(cmd.Kind), cmd.Title, cmd.ActorID, at); err != nil {
				return Receipt{}, nil, err
			}
		} else if err != nil {
			return Receipt{}, nil, err
		} else if string(l.State().Kind) != cmd.Kind {
			return Receipt{}, nil, fmt.Errorf("%w: list %s is a %s list", cus.ErrInvalidScreening, cmd.ListID, l.State().Kind)
		}
		if err = l.Import(v, cmd.ActorID, at, entered); err != nil {
			return Receipt{}, nil, err
		}
		if created {
			err, revision = d.Screening.InsertList(txCtx, l), 1
		} else {
			revision, err = d.Screening.SaveList(txCtx, l, revision)
		}
		if err != nil {
			return Receipt{}, nil, err
		}
		st := l.State()
		return Receipt{Kind: "ScreeningList", ScreeningID: cmd.ListID, Version: st.Versions[len(st.Versions)-1].No, Revision: revision}, l.Events(), nil
	})
}

// VerifyScreeningList makes an imported version active.
func (d Deps) VerifyScreeningList(ctx context.Context, cmd api.VerifyScreeningList) (Receipt, error) {
	if err := d.screeningReady(); err != nil {
		return Receipt{}, err
	}
	s := Scope{cmd.TenantID, cmd.ActorID}
	hash, stored, replayed, err := d.begin(ctx, s, cmd.CommandID, cmd)
	if err != nil || replayed {
		return stored, err
	}
	at := cmd.OccurredAt.UTC()
	if _, err = d.entered(ctx, s, api.ActionVerifyScreeningList, cmd.ListID, at); err != nil {
		return Receipt{}, err
	}
	return d.commit(ctx, s, cmd.CommandID, hash, func(txCtx context.Context) (Receipt, []cus.Event, error) {
		l, revision, err := d.Screening.LockList(txCtx, cmd.TenantID, cmd.ListID)
		if err != nil {
			return Receipt{}, nil, err
		}
		if err = l.Verify(cmd.Version, cmd.ActorID, at); err != nil {
			return Receipt{}, nil, err
		}
		if revision, err = d.Screening.SaveList(txCtx, l, revision); err != nil {
			return Receipt{}, nil, err
		}
		return Receipt{Kind: "ScreeningList", ScreeningID: cmd.ListID, Version: cmd.Version, Revision: revision}, l.Events(), nil
	})
}

// screen screens subjects as the platform answered them against the active lists; one transaction, one receipt.
// listCache keeps the active lists, folded, for the screens of one batch while their versions stay the same (the recheck
// of V2.155, C3).
type listCache struct {
	refs  []cus.ListRef
	lists []cus.ActiveList
}

func (d Deps) screen(ctx context.Context, s Scope, commandID, hash, reason string, at, entered time.Time, subjects []api.ScreeningSubjectFacts,
	cache *listCache) (Receipt, error) {
	return d.commit(ctx, s, commandID, hash, func(txCtx context.Context) (Receipt, []cus.Event, error) {
		refs, err := d.Screening.LockActiveRefs(txCtx, s.TenantID)
		if err != nil {
			return Receipt{}, nil, err
		}
		var lists []cus.ActiveList
		if cache != nil && cache.lists != nil && slices.Equal(cache.refs, refs) {
			lists = cache.lists
		} else {
			if lists, err = d.Screening.ActiveLists(txCtx, s.TenantID); err != nil {
				return Receipt{}, nil, err
			}
			cus.PrepareLists(lists)
			if cache != nil {
				cache.refs, cache.lists = refs, lists
			}
		}
		var touched []string
		var events []cus.Event
		// the cases locked in their ids' order: two screens of the same parties in another order do not deadlock (the
		// second recheck of V2.155)
		subjects = slices.Clone(subjects)
		slices.SortFunc(subjects, func(a, b api.ScreeningSubjectFacts) int {
			return strings.Compare(screeningCaseID(s.TenantID, a.Kind, a.ID), screeningCaseID(s.TenantID, b.Kind, b.ID))
		})
		for _, f := range subjects {
			subject := cus.ScreeningSubject{Kind: f.Kind, ID: f.ID, OrderID: f.OrderID, Operator: f.Operator, Name: f.Name, Aliases: f.Aliases,
				Identifiers: f.Identifiers, Country: f.Country}
			id, found, err := d.Screening.CaseOf(txCtx, s.TenantID, f.Kind, f.ID)
			if err != nil {
				return Receipt{}, nil, err
			}
			var c *cus.ScreeningCase
			var revision int64
			if found {
				if c, revision, err = d.Screening.LockCase(txCtx, s.TenantID, id); err != nil {
					return Receipt{}, nil, err
				}
			} else {
				id = screeningCaseID(s.TenantID, f.Kind, f.ID)
				if c, err = cus.NewScreeningCase(s.TenantID, id, subject, at); err != nil {
					return Receipt{}, nil, err
				}
			}
			runAt := at // not before the case's last run (a screen dated ahead within the record window; the review of V2.155, H1)
			if last, ok := c.Latest(); ok && last.At.After(runAt) {
				runAt = last.At
			}
			ran, err := c.Screen(subject, append([]cus.ActiveList(nil), lists...), reason, s.ActorID, runAt, entered)
			if err != nil {
				return Receipt{}, nil, err
			}
			if !ran {
				continue
			}
			if found {
				_, err = d.Screening.SaveCase(txCtx, c, revision)
			} else {
				err = d.Screening.InsertCase(txCtx, c)
			}
			if err != nil {
				return Receipt{}, nil, err
			}
			touched, events = append(touched, id), append(events, c.Events()...)
		}
		return Receipt{Kind: "ScreeningCase", ScreeningID: strings.Join(touched, ",")}, events, nil
	})
}

// ScreenParty screens an ORG party as it stands.
func (d Deps) ScreenParty(ctx context.Context, cmd api.ScreenParty) (Receipt, error) {
	if err := d.screeningReady(); err != nil {
		return Receipt{}, err
	}
	s := Scope{cmd.TenantID, cmd.ActorID}
	hash, stored, replayed, err := d.begin(ctx, s, cmd.CommandID, cmd)
	if err != nil || replayed {
		return stored, err
	}
	at := cmd.OccurredAt.UTC()
	entered, err := d.entered(ctx, s, api.ActionScreenSubjects, cmd.PartyID, at)
	if err != nil {
		return Receipt{}, err
	}
	f, err := d.ScreeningSources.PartyForScreening(ctx, cmd.TenantID, cmd.PartyID)
	if err != nil {
		return Receipt{}, err
	}
	return d.screen(ctx, s, cmd.CommandID, hash, cmd.Reason, at, entered, []api.ScreeningSubjectFacts{f}, nil)
}

// ScreenOrder screens the addresses an order overrides.
func (d Deps) ScreenOrder(ctx context.Context, cmd api.ScreenOrder) (Receipt, error) {
	if err := d.screeningReady(); err != nil {
		return Receipt{}, err
	}
	s := Scope{cmd.TenantID, cmd.ActorID}
	hash, stored, replayed, err := d.begin(ctx, s, cmd.CommandID, cmd)
	if err != nil || replayed {
		return stored, err
	}
	at := cmd.OccurredAt.UTC()
	entered, err := d.entered(ctx, s, api.ActionScreenSubjects, cmd.OrderID, at)
	if err != nil {
		return Receipt{}, err
	}
	fs, err := d.ScreeningSources.OrderAddressesForScreening(ctx, cmd.TenantID, cmd.OrderID)
	if err != nil {
		return Receipt{}, err
	}
	// the parties the order names too (二十四 1: a notify party has no ORG role to be screened by)
	parties, err := d.ScreeningSources.OrderPartiesForScreening(ctx, cmd.TenantID, cmd.OrderID)
	if err != nil {
		return Receipt{}, err
	}
	for _, id := range parties {
		f, err := d.ScreeningSources.PartyForScreening(ctx, cmd.TenantID, id)
		if errors.Is(err, api.ErrNotFound) {
			continue
		}
		if err != nil {
			return Receipt{}, err
		}
		fs = append(fs, f)
	}
	return d.screen(ctx, s, cmd.CommandID, hash, cmd.Reason, at, entered, fs, nil)
}

// RescreenAll screens a batch of what is not screened against the lists' active versions (二十四 1; the review of V2.155,
// H1, M4): first the cases whose latest run read other versions (a party's; an order address's first screened in the
// last 120 days), screened again on the facts that run recorded; then, from after, a page of ORG's trading parties never
// screened. Each subject under a command of its own (the batch's and the subject), in a transaction of its own: one
// failing leaves the others screened; the first failure is answered with what was done.
func (d Deps) RescreenAll(ctx context.Context, cmd api.RescreenAll) (Receipt, string, bool, error) {
	if err := d.screeningReady(); err != nil {
		return Receipt{}, "", false, err
	}
	s := Scope{cmd.TenantID, cmd.ActorID}
	if err := d.check(ctx, s, cmd.CommandID); err != nil {
		return Receipt{}, "", false, err
	}
	at := d.now()
	if !cmd.OccurredAt.IsZero() {
		at = cmd.OccurredAt.UTC()
	}
	entered, err := d.entered(ctx, s, api.ActionScreenSubjects, "all", at)
	if err != nil {
		return Receipt{}, "", false, err
	}
	limit := cmd.Limit
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	reason := cmp.Or(strings.TrimSpace(cmd.Reason), "a rescreen")
	// within half the time the caller gives (the relay's, for an event), the rest left for the next batch (the recheck of
	// V2.155, C3)
	deadline, timed := ctx.Deadline()
	budget := time.Until(deadline)
	late := func() bool { return timed && time.Until(deadline) < budget/2 }
	var cache listCache
	var done []string
	var failed error
	one := func(key string, f api.ScreeningSubjectFacts) {
		id := cmd.CommandID + ":" + key
		hash, _, replayed, err := d.begin(ctx, s, id, struct{ Batch, Subject, Reason string }{cmd.CommandID, key, reason})
		if err == nil && !replayed {
			var r Receipt
			if r, err = d.screen(ctx, s, id, hash, reason, at, entered, []api.ScreeningSubjectFacts{f}, &cache); err == nil && r.ScreeningID != "" {
				done = append(done, r.ScreeningID)
			}
		}
		if err != nil && failed == nil {
			failed = fmt.Errorf("screening %s: %w", key, err)
		}
	}
	var stale []*cus.ScreeningCase
	if err = d.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		ids, err := d.Screening.StaleCases(txCtx, cmd.TenantID, "", at.AddDate(0, 0, -api.ScreeningRescreenWindowDays), limit)
		if err != nil {
			return err
		}
		for _, id := range ids {
			c, _, err := d.Screening.GetCase(txCtx, cmd.TenantID, id)
			if err != nil {
				return err
			}
			stale = append(stale, c)
		}
		return nil
	}); err != nil {
		return Receipt{}, "", false, err
	}
	stopped := false
	for _, c := range stale {
		if late() {
			stopped = true
			break
		}
		sub := c.State().Subject
		one(sub.Kind+":"+sub.ID, api.ScreeningSubjectFacts{Kind: sub.Kind, ID: sub.ID, OrderID: sub.OrderID, Operator: sub.Operator, Name: sub.Name,
			Aliases: sub.Aliases, Identifiers: sub.Identifiers, Country: sub.Country})
	}
	more, next := len(stale) == limit || stopped, cmd.After
	if left := limit - len(stale); left > 0 && !stopped {
		ids, page, err := d.ScreeningSources.TradingParties(ctx, cmd.TenantID, cmd.After, left)
		if err != nil {
			return Receipt{}, "", false, err
		}
		var screened []string
		if err = d.Tx.WithinTransaction(ctx, func(txCtx context.Context) (err error) {
			screened, err = d.Screening.ScreenedParties(txCtx, cmd.TenantID, ids)
			return err
		}); err != nil {
			return Receipt{}, "", false, err
		}
		for i, id := range ids {
			if late() { // the rest of the page again, from the last party done
				if i > 0 {
					page = ids[i-1]
				} else {
					page = cmd.After
				}
				more = true
				break
			}
			if slices.Contains(screened, id) {
				continue
			}
			f, err := d.ScreeningSources.PartyForScreening(ctx, cmd.TenantID, id)
			if errors.Is(err, api.ErrNotFound) {
				continue
			}
			if err != nil {
				return Receipt{}, "", false, err
			}
			one(cus.SubjectParty+":"+id, f)
		}
		next, more = page, more || page != ""
	}
	return Receipt{Kind: "ScreeningCase", ScreeningID: strings.Join(done, ",")}, next, more, failed
}

// decideScreening runs a decision on a case at its revision.
func (d Deps) decideScreening(ctx context.Context, cmd any, s Scope, commandID, action, id string, expected int64, at time.Time,
	apply func(c *cus.ScreeningCase, entered time.Time) error) (Receipt, error) {
	if err := d.screeningReady(); err != nil {
		return Receipt{}, err
	}
	hash, stored, replayed, err := d.begin(ctx, s, commandID, cmd)
	if err != nil || replayed {
		return stored, err
	}
	entered, err := d.entered(ctx, s, action, id, at)
	if err != nil {
		return Receipt{}, err
	}
	return d.commit(ctx, s, commandID, hash, func(txCtx context.Context) (Receipt, []cus.Event, error) {
		c, revision, err := d.Screening.LockCase(txCtx, s.TenantID, id)
		if err != nil {
			return Receipt{}, nil, err
		}
		if revision != expected {
			return Receipt{}, nil, fmt.Errorf("%w: screening case %s is at revision %d, not %d", ErrRevision, id, revision, expected)
		}
		if err = apply(c, entered); err != nil {
			return Receipt{}, nil, err
		}
		if revision, err = d.Screening.SaveCase(txCtx, c, revision); err != nil {
			return Receipt{}, nil, err
		}
		return Receipt{Kind: "ScreeningCase", ScreeningID: id, Revision: revision}, c.Events(), nil
	})
}

func (d Deps) ReleaseScreeningHold(ctx context.Context, cmd api.ReleaseScreeningHold) (Receipt, error) {
	at := cmd.OccurredAt.UTC()
	return d.decideScreening(ctx, cmd, Scope{cmd.TenantID, cmd.ActorID}, cmd.CommandID, api.ActionReleaseScreeningHold, cmd.CaseID, cmd.ExpectedRevision, at,
		func(c *cus.ScreeningCase, entered time.Time) error {
			return c.Release(cmd.Reason, cmd.Basis, cmd.ActorID, at, entered)
		})
}

func (d Deps) ReviewScreeningRelease(ctx context.Context, cmd api.ReviewScreeningRelease) (Receipt, error) {
	at := cmd.OccurredAt.UTC()
	return d.decideScreening(ctx, cmd, Scope{cmd.TenantID, cmd.ActorID}, cmd.CommandID, api.ActionReviewScreeningHold, cmd.CaseID, cmd.ExpectedRevision, at,
		func(c *cus.ScreeningCase, entered time.Time) error {
			return c.Review(cmd.Reason, cmd.ActorID, at, entered)
		})
}

func (d Deps) ConfirmScreeningHit(ctx context.Context, cmd api.ConfirmScreeningHit) (Receipt, error) {
	at := cmd.OccurredAt.UTC()
	return d.decideScreening(ctx, cmd, Scope{cmd.TenantID, cmd.ActorID}, cmd.CommandID, api.ActionConfirmScreeningHit, cmd.CaseID, cmd.ExpectedRevision, at,
		func(c *cus.ScreeningCase, entered time.Time) error {
			return c.Confirm(cmd.Reason, cmd.Report, cmd.ReportDetail, cmd.ActorID, at, entered)
		})
}

// ScreeningList reads a list.
func (q Queries) ScreeningList(ctx context.Context, tenant, id string) (*cus.ScreeningList, int64, error) {
	if q.Screening == nil {
		return nil, 0, ErrMissingDependency
	}
	var l *cus.ScreeningList
	var revision int64
	err := q.read(ctx, tenant, func(txCtx context.Context) (err error) {
		l, revision, err = q.Screening.GetList(txCtx, tenant, id)
		return err
	})
	return l, revision, err
}

// ScreeningLists reads the tenant's lists.
func (q Queries) ScreeningLists(ctx context.Context, tenant string) ([]*cus.ScreeningList, []int64, error) {
	if q.Screening == nil {
		return nil, nil, ErrMissingDependency
	}
	var out []*cus.ScreeningList
	var revisions []int64
	err := q.read(ctx, tenant, func(txCtx context.Context) error {
		ids, err := q.Screening.Lists(txCtx, tenant)
		if err != nil {
			return err
		}
		for _, id := range ids {
			l, revision, err := q.Screening.GetList(txCtx, tenant, id)
			if err != nil {
				return err
			}
			out, revisions = append(out, l), append(revisions, revision)
		}
		return nil
	})
	return out, revisions, err
}

// ScreeningCases reads the cases a list names: one, the held ones, or those of parties and orders.
func (q Queries) ScreeningCases(ctx context.Context, tenant string, list func(context.Context, ScreeningStore) ([]string, error)) ([]*cus.ScreeningCase, []int64, error) {
	if q.Screening == nil {
		return nil, nil, ErrMissingDependency
	}
	var out []*cus.ScreeningCase
	var revisions []int64
	err := q.read(ctx, tenant, func(txCtx context.Context) error {
		ids, err := list(txCtx, q.Screening)
		if err != nil {
			return err
		}
		for _, id := range ids {
			c, revision, err := q.Screening.GetCase(txCtx, tenant, id)
			if err != nil {
				return err
			}
			out, revisions = append(out, c), append(revisions, revision)
		}
		return nil
	})
	return out, revisions, err
}

// ScreeningEntryNames reads the names of the entries the cases' runs matched: an entry is never changed, so it may be read
// after the cases.
func (q Queries) ScreeningEntryNames(ctx context.Context, tenant string, cases []string) (map[EntryRef]string, error) {
	if q.Screening == nil {
		return nil, ErrMissingDependency
	}
	var out map[EntryRef]string
	err := q.read(ctx, tenant, func(txCtx context.Context) (err error) {
		out, err = q.Screening.EntryNames(txCtx, tenant, cases)
		return err
	})
	return out, err
}

// ScreeningEntries reads a page of a version's entries, those that say text when it is given.
func (q Queries) ScreeningEntries(ctx context.Context, tenant, list string, version, after int, text string, limit int) ([]cus.ListEntry, error) {
	if q.Screening == nil {
		return nil, ErrMissingDependency
	}
	var out []cus.ListEntry
	err := q.read(ctx, tenant, func(txCtx context.Context) (err error) {
		out, err = q.Screening.Entries(txCtx, tenant, list, version, after, text, limit)
		return err
	})
	return out, err
}
