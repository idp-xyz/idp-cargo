//go:build integration

package bootstrap

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	orgapi "go.idp.xyz/idp-cargo/internal/contexts/org/api"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
)

// 验收标准_阶段8 七 (V2.159), on ORG's register: the worker records DOC's SENT, after which the client's release is
// refused; the schedule's job, 30 days on, expires the reservations of a dispatch DOC holds PREPARED and of one DOC does
// not know, and leaves the one sent. Recording an outcome is the worker's alone: "org:*" does not grant it. (DOC's
// dispatches are faked; DOC's own tests cover its reads.)
func TestORGSettlesTheReservationsV2159(t *testing.T) {
	p := openPlatform(t)
	m, err := p.contexts(margins{})
	if err != nil {
		t.Fatal(err)
	}
	w, err := p.CaseWorker(slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	tenant := uniqueTenant("transfers-")
	docs := identity.WithPrincipal(context.Background(), identity.Principal{TenantID: tenant, ActorID: "doc-1",
		Permissions: []string{"org:" + orgapi.ActionReserveContactTransfers, "org:" + orgapi.ActionReleaseContactTransfers, "org:*"}})
	now := time.Now().UTC()
	for i, d := range []string{"D-SENT", "D-PREP", "D-GONE"} {
		if _, err = m.org.ReserveContactTransfers(docs, orgapi.ReserveContactTransfers{CommandID: "r-" + d, TenantID: tenant, ActorID: "doc-1", DispatchID: d,
			ContactKeys: []string{"ORG:p:" + string(rune('a'+i))}, OccurredAt: now}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = m.org.RecordContactTransferOutcome(docs, orgapi.RecordContactTransferOutcome{CommandID: "o-x", TenantID: tenant, ActorID: "doc-1",
		DispatchID: "D-PREP", Outcome: orgapi.TransferFailed, OccurredAt: now}); !errors.Is(err, orgapi.ErrUnauthorized) {
		t.Fatalf("an outcome by a person who holds org:*: %v", err)
	}
	fake := &settled{doc: map[string]string{"D-SENT": docapi.DispatchSent, "D-PREP": docapi.DispatchPrepared}}
	w.subscriptions = []subscription{subscribeTransferOutcomes(fake, m.org, func() time.Time { return w.now() })}
	w.dispatches = fake
	sent := dispatchEvent("E-SENT", docapi.DocumentDispatched, "D-SENT")
	sent.Scope = tenant
	if err = w.subscribe(context.Background(), sent); err != nil {
		t.Fatal(err)
	}
	var rows []string
	if err = inboxRows(p, tenant, &rows); err != nil || len(rows) != 1 || rows[0] != "org.transfer-outcome E-SENT D-SENT DONE 1" {
		t.Fatalf("the inbox: %v %v", rows, err)
	}
	if _, err = m.org.ReleaseContactTransfers(docs, orgapi.ReleaseContactTransfers{CommandID: "rel-sent", TenantID: tenant, ActorID: "doc-1",
		DispatchID: "D-SENT", OccurredAt: now}); !errors.Is(err, orgapi.ErrDispatchTransferred) {
		t.Fatalf("the client's release of a dispatch sent: %v", err)
	}
	w.expireTransfers(context.Background(), tenant)
	if v, _ := m.org.GetContactTransferOutcome(docs, orgapi.GetContactTransferOutcome{TenantID: tenant, DispatchID: "D-PREP"}); !v.Held || v.Outcome != "" {
		t.Fatalf("a dispatch prepared today is left: %+v", v)
	}
	w.now = func() time.Time { return now.Add(31 * 24 * time.Hour) }
	w.expireTransfers(context.Background(), tenant)
	for d, want := range map[string]orgapi.ContactTransferOutcome{"D-SENT": {Held: true, Outcome: orgapi.TransferSent, OutcomeNo: 1},
		"D-PREP": {Outcome: orgapi.TransferExpired, OutcomeNo: 1}, "D-GONE": {Outcome: orgapi.TransferExpired, OutcomeNo: 1}} {
		v, err := m.org.GetContactTransferOutcome(docs, orgapi.GetContactTransferOutcome{TenantID: tenant, DispatchID: d})
		if err != nil || v.Held != want.Held || v.Outcome != want.Outcome || v.OutcomeNo != want.OutcomeNo {
			t.Errorf("%s after 31 days: %+v %v, want %+v", d, v, err, want)
		}
	}
	register, err := m.org.GetContactTransferRegister(docs, orgapi.GetContactTransferRegister{TenantID: tenant})
	if err != nil || register.Persons != 1 {
		t.Fatalf("the persons counted: %+v %v", register, err)
	}
}
