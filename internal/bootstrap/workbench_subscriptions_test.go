package bootstrap

import (
	"context"
	"slices"
	"testing"
	"time"

	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	seaapi "go.idp.xyz/idp-cargo/internal/contexts/sea/api"
)

// failedInbox fakes the inbox's failures, filtered by subscriber as the store does.
type failedInbox []InboxRow

func (f failedInbox) Failed(_ context.Context, _ string, subscribers []string, _ int) ([]InboxRow, error) {
	var out []InboxRow
	for _, r := range f {
		if slices.Contains(subscribers, r.Subscriber) {
			out = append(out, r)
		}
	}
	return out, nil
}

// 验收标准_阶段8 六之二 5 (V2.158): a failed subscription goes to the role that can act, on the tenant-wide list of a person
// who reads its contexts, with the subject and where to look; not on a shipment's list.
func TestAFailedSubscriptionGoesToWhoCanAct(t *testing.T) {
	at := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	inbox := failedInbox{
		{Subscriber: "phy.house-intent", EventID: "E-1", Source: fulapi.Source, EventType: fulapi.ShipmentPlanAmended, SubjectID: "SH-1", Attempts: 2, LastError: "PHY refused", FirstAt: at},
		{Subscriber: "transport.house-facts", EventID: "E-1", Source: fulapi.Source, EventType: fulapi.ShipmentPlanAmended, SubjectID: "SH-1", Attempts: 1, LastError: "SEA refused", FirstAt: at},
		{Subscriber: "doc.draft", EventID: "E-2", Source: seaapi.Source, EventType: seaapi.OceanDocFactsFinalized, SubjectID: "OM-1", Attempts: 3, LastError: "DOC refused", FirstAt: at},
	}
	w := (&benchWorld{}).bench(t).WithInbox(inbox)
	failed := func(ctx context.Context, q ListToDos) []string {
		t.Helper()
		l, err := w.ListToDos(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, x := range l.Items {
			if x.Kind == ToDoSubscriptionFailed {
				out = append(out, x.Role+" "+x.Subject+" "+x.Where)
			}
		}
		slices.Sort(out)
		return out
	}
	if got, want := failed(benchAs("docs-1", "doc:Read"), ListToDos{TenantID: "T", ActorID: "docs-1"}), []string{"docs OM-1 GET /v1/ocean-movements/OM-1"}; !slices.Equal(got, want) {
		t.Fatalf("documents: %v, want %v", got, want)
	}
	if got, want := failed(benchAs("ops-1", "ful:Read", "phy:Read", "sea:Read"), ListToDos{TenantID: "T", ActorID: "ops-1"}), []string{"ops SH-1 GET /v1/shipments/SH-1",
		"ops SH-1 GET /v1/shipments/SH-1"}; !slices.Equal(got, want) {
		t.Fatalf("operations: %v, want %v", got, want)
	}
	if got := failed(benchAs("cus-1", "cus:Read", "org:Read"), ListToDos{TenantID: "T", ActorID: "cus-1"}); len(got) != 0 {
		t.Fatalf("someone who reads none of their contexts: %v", got)
	}
	if got := failed(benchAs("docs-1", "doc:Read", "ful:Read", "phy:Read"), ListToDos{TenantID: "T", ActorID: "docs-1", ShipmentID: "SH-1"}); len(got) != 0 {
		t.Fatalf("a shipment's list: %v", got)
	}
}
