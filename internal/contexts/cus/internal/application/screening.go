package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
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
	InsertList(ctx context.Context, l *cus.ScreeningList) error
	SaveList(ctx context.Context, l *cus.ScreeningList, expected int64) (int64, error)
	GetCase(ctx context.Context, tenant, id string) (*cus.ScreeningCase, int64, error)
	LockCase(ctx context.Context, tenant, id string) (*cus.ScreeningCase, int64, error)
	CaseOf(ctx context.Context, tenant, kind, subject string) (string, bool, error)
	CasesOf(ctx context.Context, tenant string, parties, orders []string) ([]string, error)
	HeldCases(ctx context.Context, tenant string, limit int) ([]string, error)
	RecentOrders(ctx context.Context, tenant string, since time.Time) ([]string, error)
	InsertCase(ctx context.Context, c *cus.ScreeningCase) error
	SaveCase(ctx context.Context, c *cus.ScreeningCase, expected int64) (int64, error)
}

func (d Deps) screeningReady() error {
	if d.Screening == nil || d.ScreeningSources == nil {
		return ErrMissingDependency
	}
	return nil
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
func (d Deps) screen(ctx context.Context, s Scope, commandID, hash, reason string, at, entered time.Time, subjects []api.ScreeningSubjectFacts) (Receipt, error) {
	return d.commit(ctx, s, commandID, hash, func(txCtx context.Context) (Receipt, []cus.Event, error) {
		lists, err := d.Screening.ActiveLists(txCtx, s.TenantID)
		if err != nil {
			return Receipt{}, nil, err
		}
		var touched []string
		var events []cus.Event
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
			ran, err := c.Screen(subject, append([]cus.ActiveList(nil), lists...), reason, s.ActorID, at, entered)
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
	return d.screen(ctx, s, cmd.CommandID, hash, cmd.Reason, at, entered, []api.ScreeningSubjectFacts{f})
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
	return d.screen(ctx, s, cmd.CommandID, hash, cmd.Reason, at, entered, fs)
}

// RescreenAll screens again every trading party in force and the addresses of the orders screened in the last 120 days
// (a list's new version, 二十一 3).
func (d Deps) RescreenAll(ctx context.Context, cmd api.RescreenAll) (Receipt, error) {
	if err := d.screeningReady(); err != nil {
		return Receipt{}, err
	}
	s := Scope{cmd.TenantID, cmd.ActorID}
	hash, stored, replayed, err := d.begin(ctx, s, cmd.CommandID, cmd)
	if err != nil || replayed {
		return stored, err
	}
	at := cmd.OccurredAt.UTC()
	entered, err := d.entered(ctx, s, api.ActionScreenSubjects, "all", at)
	if err != nil {
		return Receipt{}, err
	}
	var subjects []api.ScreeningSubjectFacts
	for after := ""; ; {
		ids, next, err := d.ScreeningSources.TradingParties(ctx, cmd.TenantID, after, 200)
		if err != nil {
			return Receipt{}, err
		}
		for _, id := range ids {
			f, err := d.ScreeningSources.PartyForScreening(ctx, cmd.TenantID, id)
			if errors.Is(err, api.ErrNotFound) {
				continue
			}
			if err != nil {
				return Receipt{}, err
			}
			subjects = append(subjects, f)
		}
		if next == "" {
			break
		}
		after = next
	}
	var orders []string
	if err = d.Tx.WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		orders, err = d.Screening.RecentOrders(txCtx, cmd.TenantID, at.AddDate(0, 0, -api.ScreeningRescreenWindowDays))
		return err
	}); err != nil {
		return Receipt{}, err
	}
	for _, o := range orders {
		fs, err := d.ScreeningSources.OrderAddressesForScreening(ctx, cmd.TenantID, o)
		if errors.Is(err, api.ErrNotFound) {
			continue
		}
		if err != nil {
			return Receipt{}, err
		}
		subjects = append(subjects, fs...)
	}
	return d.screen(ctx, s, cmd.CommandID, hash, cmd.Reason, at, entered, subjects)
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
