//go:build integration

package bootstrap

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
)

// countedRefreshes counts the refreshes of consolidations that reach EVT, and fails as many as asked; after a failure
// the next view of a house fails too, once: the refresh that asks for it goes on without the cut-offs.
type countedRefreshes struct {
	ExceptionCasesEVT
	of    map[string]int
	fail  int
	blind int
}

func (c *countedRefreshes) GetShipmentMilestones(ctx context.Context, q evtapi.GetShipmentMilestones) (evtapi.MilestoneView, error) {
	if c.blind > 0 {
		c.blind--
		return evtapi.MilestoneView{}, errors.New("test: the house could not be read")
	}
	return c.ExceptionCasesEVT.GetShipmentMilestones(ctx, q)
}

func (c *countedRefreshes) ReconcileCases(ctx context.Context, r evtapi.ReconcileCases) (evtapi.Reconciled, error) {
	if r.ScopeKind == evtapi.SubjectConsolidation {
		c.of[r.ScopeID]++
		if c.fail > 0 {
			c.fail--
			c.blind = 1
			return evtapi.Reconciled{}, errors.New("test: the database is away")
		}
	}
	return c.ExceptionCasesEVT.ReconcileCases(ctx, r)
}

// unseen leaves an event out of those that wait: it was committed after they were read.
type unseen struct {
	waitingEvents
	event string
}

func (u unseen) Waiting(ctx context.Context, tenant string) ([]string, error) {
	ids, err := u.waitingEvents.Waiting(ctx, tenant)
	return slices.DeleteFunc(ids, func(id string) bool { return id == u.event }), err
}

// V2.190 (验收标准_阶段11_界面.md 二十一 4): with a backlog a consolidation is refreshed once for all of its events that
// waited; an event committed after the refresh began is refreshed, and a refresh that failed, or that left the cut-offs
// unjudged (the review, L9), covers nothing. Every event is recorded, and the case the events call for is open.
func TestABacklogRefreshesAConsolidationOnce(t *testing.T) {
	ctx := context.Background()
	p := openPlatform(t)
	cfg := APIConfig{TokenKey: []byte("api-test-key-of-thirty-two-bytes!!"), TokenIssuer: "idp-cargo-test", TokenAudience: "idp-cargo-api",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), MarginFloorBP: 2000}
	h, err := p.API(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	tenant := uniqueTenant("backlog-")
	var out strings.Builder
	w := &Walk{Base: srv.URL, Tenant: tenant, At: time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Second), Out: &out, Keys: "backlog-",
		Mint: func(person string, roles []string) (string, error) {
			perms, err := RolePermissions(roles, nil)
			if err != nil {
				return "", err
			}
			return MintDevToken(cfg, tenant, person, perms, 24*time.Hour)
		}}
	w.airWorld(true, airHouses[:2]...)
	w.dayOne()
	if err := w.Done(); err != nil {
		t.Log(out.String())
		t.Fatal(err)
	}
	worker, err := p.CaseWorker(slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	counted := &countedRefreshes{ExceptionCasesEVT: worker.cases.evt, of: map[string]int{}, fail: 1}
	worker.cases.evt = counted
	events := outboxOf(t, p, tenant)
	worker.backlog = unseen{worker.backlog, string(events[len(events)-1].ID)}
	bearing := 0
	for _, e := range events {
		if err := worker.Publish(ctx, e); err != nil {
			t.Fatalf("event %s %s: %v", e.Source, e.Type, err)
		}
		subjects, err := worker.subjectsOf(worker.as(ctx, tenant), e)
		if err != nil {
			t.Fatal(err)
		}
		if len(subjects) == 0 {
			continue
		}
		bearing++
		if done, err := worker.evt.EventRefreshed(ctx, evtapi.EventRefreshed{TenantID: tenant, EventID: string(e.ID)}); err != nil || !done {
			t.Errorf("event %s %s is not recorded: %v", e.Source, e.Type, err)
		}
	}
	// the refresh that failed, the one that could not judge the cut-offs, the one that covers what waited, and the last
	// event's own
	if got := counted.of["C-A1"]; got != 4 || counted.blind != 0 || bearing < 20 {
		t.Errorf("C-A1 was refreshed %d times for %d events that name subjects", got, bearing)
	}
	cases, err := worker.evt.ListExceptionCases(ctx, evtapi.ListExceptionCases{TenantID: tenant, ConsolidationID: "C-A1", All: true})
	if err != nil || len(cases) != 1 || cases[0].Kind != evtapi.CaseOffload {
		t.Errorf("the offload's case: %+v %v", cases, err)
	}
}
