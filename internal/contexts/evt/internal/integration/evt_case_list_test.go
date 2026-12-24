//go:build integration

package integration

import (
	"context"
	"errors"
	"slices"
	"testing"

	"go.idp.xyz/idp-cargo/internal/contexts/evt/api"
)

// V2.188 (验收标准_阶段11_界面.md 十九 1, 10): the exception case list on Postgres answers a tenant's cases, the latest opened
// first, a page at a time, narrowed by kind, status (open), severity, role, holder, consolidation and shipment; each row's
// status, holder and severity are the case's own (as GetExceptionCase gives them); another tenant's never show; bad
// filters are refused.
func TestTheExceptionCaseListOnPostgres(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	r := f.reconcile(t, api.SubjectConsolidation, "C-1", offloadTrigger(true), changeTrigger(api.SeverityMedium))
	if len(r.Opened) != 2 {
		t.Fatalf("opened: %+v", r)
	}
	offload, change := r.Opened[0], r.Opened[1]
	if f.caseOf(t, offload).Kind != api.CaseOffload {
		offload, change = change, offload
	}
	// otto takes the offload and assigns it to mia; the change is cancelled as raised in error
	if _, err := f.module.TakeCase(ctx, api.TakeCase{CommandID: "take-1", TenantID: f.tenant, ActorID: "otto", CaseID: offload, ExpectedRevision: 1, OccurredAt: f.hours(22)}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.module.AssignCase(ctx, api.AssignCase{CommandID: "assign-1", TenantID: f.tenant, ActorID: "otto", CaseID: offload, ExpectedRevision: 2,
		Assignee: "mia", Reason: "mia books the next flight", OccurredAt: f.hours(22)}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.module.CancelCase(ctx, api.CancelCase{CommandID: "cancel-1", TenantID: f.tenant, ActorID: "otto", CaseID: change, ExpectedRevision: 1,
		Reason: "the carrier withdrew the change", OccurredAt: f.hours(22)}); err != nil {
		t.Fatal(err)
	}
	ids := func(q api.ListExceptionCaseSummaries) []string {
		t.Helper()
		q.TenantID = f.tenant
		l, err := f.module.ListExceptionCaseSummaries(ctx, q)
		if err != nil {
			t.Fatalf("%+v: %v", q, err)
		}
		var out []string
		for _, s := range l.Items {
			out = append(out, s.Kind)
		}
		return append(out, "next:"+l.Next)
	}
	// the change and the offload were opened together: the order between them is by case id, descending
	both := []string{api.CaseOffload, api.CaseCapacityChange}
	if change > offload {
		both = []string{api.CaseCapacityChange, api.CaseOffload}
	}
	for name, c := range map[string]struct {
		q    api.ListExceptionCaseSummaries
		want []string
	}{
		"all":           {api.ListExceptionCaseSummaries{}, append(slices.Clone(both), "next:")},
		"open":          {api.ListExceptionCaseSummaries{Open: true}, []string{api.CaseOffload, "next:"}},
		"cancelled":     {api.ListExceptionCaseSummaries{Status: api.CaseCancelled}, []string{api.CaseCapacityChange, "next:"}},
		"in progress":   {api.ListExceptionCaseSummaries{Status: api.CaseInProgress}, []string{api.CaseOffload, "next:"}},
		"kind":          {api.ListExceptionCaseSummaries{Kind: api.CaseOffload}, []string{api.CaseOffload, "next:"}},
		"high":          {api.ListExceptionCaseSummaries{Severity: api.SeverityHigh}, []string{api.CaseOffload, "next:"}},
		"ops":           {api.ListExceptionCaseSummaries{Role: "ops"}, append(slices.Clone(both), "next:")},
		"warehouse":     {api.ListExceptionCaseSummaries{Role: "warehouse"}, []string{"next:"}},
		"mia's":         {api.ListExceptionCaseSummaries{Mine: true, ActorID: "mia"}, []string{api.CaseOffload, "next:"}},
		"otto's":        {api.ListExceptionCaseSummaries{Mine: true, ActorID: "otto"}, []string{"next:"}},
		"consolidation": {api.ListExceptionCaseSummaries{ConsolidationID: "C-1"}, append(slices.Clone(both), "next:")},
		"shipment":      {api.ListExceptionCaseSummaries{ShipmentID: "SH-1"}, append(slices.Clone(both), "next:")},
		"another":       {api.ListExceptionCaseSummaries{ShipmentID: "SH-9"}, []string{"next:"}},
		"a page":        {api.ListExceptionCaseSummaries{Limit: 1}, []string{both[0], "next:" + map[bool]string{true: change, false: offload}[change > offload]}},
	} {
		if got := ids(c.q); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	first := map[bool]string{true: change, false: offload}[change > offload]
	if got := ids(api.ListExceptionCaseSummaries{Limit: 1, After: first}); !slices.Equal(got, []string{both[1], "next:"}) {
		t.Errorf("the next page: %v", got)
	}
	l, err := f.module.ListExceptionCaseSummaries(ctx, api.ListExceptionCaseSummaries{TenantID: f.tenant, Kind: api.CaseOffload})
	if err != nil || len(l.Items) != 1 {
		t.Fatalf("%+v %v", l, err)
	}
	k := f.caseOf(t, offload)
	if row := l.Items[0]; row.CaseID != offload || row.Status != k.Status || row.Assignee != k.Assignee || row.Assignee != "mia" || row.Severity != k.Severity ||
		row.Revision != k.Revision || row.ConsolidationID != "C-1" || row.SubjectKind != api.SubjectConsolidation || row.Why != k.Why || row.Where != k.Where ||
		!row.OpenedAt.Equal(k.OpenedAt) {
		t.Errorf("the row %+v against the case %+v", row, k)
	}
	if l, err := f.module.ListExceptionCaseSummaries(ctx, api.ListExceptionCaseSummaries{TenantID: f.tenant + "-other"}); err != nil || len(l.Items) != 0 {
		t.Errorf("another tenant: %+v %v", l, err)
	}
	for _, bad := range []api.ListExceptionCaseSummaries{{TenantID: f.tenant, Kind: "LOST"}, {TenantID: f.tenant, Status: "OPEN"}, {TenantID: f.tenant, Severity: "URGENT"},
		{TenantID: f.tenant, Limit: 201}} {
		if _, err := f.module.ListExceptionCaseSummaries(ctx, bad); !errors.Is(err, api.ErrRejected) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}
