//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/ful/api"
)

// V2.189 (验收标准_阶段11_界面.md 二十 1, 3): the request an operation keeps, and the list of the tenant's one-step
// operations: the latest asked first, a page at a time, each with the step it waits at and whether it may be gone on with.
func TestTheOneStepOperationListOnPostgres(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	start := func(id, actor, kind, from, to, booking string, h int, shipments ...string) {
		t.Helper()
		steps := []api.OperationStepPlan{{Module: "PHY", Command: "AttachHouse", Subject: "SH-1"}, {Module: "FUL", Command: "RecordConsolAttachment", Subject: "SH-1"}}
		if _, err := f.module.StartExecutionOperation(ctx, api.StartExecutionOperation{CommandID: id + "-start", TenantID: f.tenant, ActorID: actor, OperationID: id,
			Kind: kind, RequestSHA256: shaA, Request: `{"ShipmentID": "SH-1", "OccurredAt": "2026-12-24T08:00:00Z"}`, ConsolidationID: from, ToConsolidationID: to,
			BookingID: booking, Shipments: shipments, Steps: steps, OccurredAt: f.at.Add(time.Duration(h) * time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	step := func(id string, no int, refusal string) {
		t.Helper()
		at := f.at.Add(10 * time.Hour)
		if _, err := f.module.IssueOperationStep(ctx, api.IssueOperationStep{CommandID: fmt.Sprintf("%s-i%d", id, no), TenantID: f.tenant, ActorID: "ops-1", OperationID: id,
			ExpectedRevision: f.operation(t, id).Revision, StepNo: no, StepCommandID: fmt.Sprintf("%s-%d", id, no), Payload: "{}", OccurredAt: at}); err != nil {
			t.Fatal(err)
		}
		if refusal == "-" {
			return
		}
		if _, err := f.module.RecordOperationStepOutcome(ctx, api.RecordOperationStepOutcome{CommandID: fmt.Sprintf("%s-o%d", id, no), TenantID: f.tenant, ActorID: "ops-1",
			OperationID: id, ExpectedRevision: f.operation(t, id).Revision, StepNo: no, Refusal: refusal, OccurredAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	start("OP-DONE", "ops-1", api.OperationAttach, "C-1", "", "", 1, "SH-1")
	step("OP-DONE", 1, "")
	step("OP-DONE", 2, "")
	start("OP-STOPPED", "ops-1", api.OperationChangeConsolidation, "C-1", "C-2", "", 2, "SH-1")
	step("OP-STOPPED", 1, "")
	step("OP-STOPPED", 2, "ful: FUL_SHIPMENT_CHANGED: the shipment changed")
	start("OP-ISSUED", "ops-2", api.OperationBookingChange, "C-3", "", "BK-1", 3, "SH-3", "SH-2")
	step("OP-ISSUED", 1, "-")
	start("OP-SAME-1", "ops-2", api.OperationAttach, "C-4", "", "", 4, "SH-4") // two asked at one time: by their ids
	start("OP-SAME-2", "ops-2", api.OperationAttach, "C-4", "", "", 4, "SH-5")
	if err := f.within(t, func(ctx context.Context, e bentopg.Executor) error { // one recorded before V2.189 keeps no request
		if _, err := e.Exec(ctx, `INSERT INTO cargo_ful.execution_operation (tenant_id,operation_id,kind,request_sha256,requested_by,requested_at,entered_at,
              consolidation_id,state) VALUES ($1,'OP-OLD','ATTACH','`+shaA+`','ops-1',$2,$2,'C-1','RUNNING')`, f.tenant, f.at); err != nil {
			return err
		}
		_, err := e.Exec(ctx, `INSERT INTO cargo_ful.execution_operation_step (tenant_id,operation_id,step_no,module,command,subject,state,attempt,changed_at,entered_at)
              VALUES ($1,'OP-OLD',1,'PHY','AttachHouse','SH-1','PLANNED',0,$2,$2)`, f.tenant, f.at)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	if got := f.operation(t, "OP-STOPPED").Request; !strings.Contains(got, `"ShipmentID": "SH-1"`) || f.operation(t, "OP-OLD").Request != "" {
		t.Fatalf("the requests kept: %q, %q", got, f.operation(t, "OP-OLD").Request)
	}
	list := func(q api.ListExecutionOperationSummaries) (string, api.ExecutionOperationList) {
		t.Helper()
		q.TenantID = f.tenant
		page, err := f.module.ListExecutionOperationSummaries(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, x := range page.Items {
			ids = append(ids, strings.TrimPrefix(x.OperationID, "OP-"))
		}
		return strings.Join(ids, " "), page
	}
	for name, tc := range map[string]struct {
		q    api.ListExecutionOperationSummaries
		want string
	}{
		"all":                            {api.ListExecutionOperationSummaries{}, "SAME-2 SAME-1 ISSUED STOPPED DONE OLD"},
		"not finished":                   {api.ListExecutionOperationSummaries{Open: true}, "SAME-2 SAME-1 ISSUED STOPPED OLD"},
		"stopped":                        {api.ListExecutionOperationSummaries{State: api.OperationStopped}, "STOPPED"},
		"of a kind":                      {api.ListExecutionOperationSummaries{Kind: api.OperationAttach}, "SAME-2 SAME-1 DONE OLD"},
		"the reader's own":               {api.ListExecutionOperationSummaries{Mine: true, ActorID: "ops-1"}, "STOPPED DONE OLD"},
		"another person's":               {api.ListExecutionOperationSummaries{RequestedBy: "ops-2", ActorID: "ops-1"}, "SAME-2 SAME-1 ISSUED"},
		"on the consolidation it leaves": {api.ListExecutionOperationSummaries{ConsolidationID: "C-1"}, "STOPPED DONE OLD"},
		"on the one it goes to":          {api.ListExecutionOperationSummaries{ConsolidationID: "C-2"}, "STOPPED"},
		"on a booking":                   {api.ListExecutionOperationSummaries{BookingID: "BK-1"}, "ISSUED"},
		"on a shipment":                  {api.ListExecutionOperationSummaries{ShipmentID: "SH-3"}, "ISSUED"},
		"none":                           {api.ListExecutionOperationSummaries{ShipmentID: "SH-404"}, ""},
	} {
		if got, _ := list(tc.q); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
	// page by page, across the two asked at one time
	var pages []string
	for after := ""; ; {
		got, page := list(api.ListExecutionOperationSummaries{Limit: 1, After: after})
		pages = append(pages, got)
		if after = page.Next; after == "" {
			break
		}
	}
	if got := strings.Join(pages, " "); got != "SAME-2 SAME-1 ISSUED STOPPED DONE OLD" {
		t.Errorf("page by page: %s", got)
	}
	_, all := list(api.ListExecutionOperationSummaries{})
	rows := map[string]api.ExecutionOperationSummary{}
	for _, x := range all.Items {
		rows[x.OperationID] = x
	}
	if x := rows["OP-STOPPED"]; x.Steps != 2 || x.StepsDone != 1 || x.StepNo != 2 || x.StepModule != "FUL" || x.StepCommand != "RecordConsolAttachment" ||
		x.StepSubject != "SH-1" || x.StepState != api.StepRefused || !strings.Contains(x.Refusal, "FUL_SHIPMENT_CHANGED") || !x.Resumable || x.ToConsolidationID != "C-2" ||
		!x.ChangedAt.Equal(f.at.Add(10*time.Hour)) || !x.RequestedAt.Equal(f.at.Add(2*time.Hour)) || x.Revision != f.operation(t, "OP-STOPPED").Revision {
		t.Errorf("the stopped one: %+v", x)
	}
	if x := rows["OP-DONE"]; x.State != api.OperationDone || x.StepsDone != 2 || x.StepNo != 0 || x.Resumable {
		t.Errorf("the done one: %+v", x)
	}
	if x := rows["OP-ISSUED"]; x.StepState != api.StepIssued || strings.Join(x.Shipments, " ") != "SH-2 SH-3" || x.BookingID != "BK-1" || !x.Resumable {
		t.Errorf("the issued one: %+v", x)
	}
	if x := rows["OP-OLD"]; x.State != api.OperationRunning || x.Resumable {
		t.Errorf("one recorded before V2.189: %+v", x)
	}

	// refused, and another tenant's
	for name, q := range map[string]api.ListExecutionOperationSummaries{
		"a kind unknown": {Kind: "X"}, "a state unknown": {State: "X"}, "201 rows": {Limit: 201}, "mine and another's": {Mine: true, ActorID: "ops-1", RequestedBy: "ops-2"},
		"an id too long": {ShipmentID: strings.Repeat("x", 129)},
	} {
		q.TenantID = f.tenant
		if _, err := f.module.ListExecutionOperationSummaries(ctx, q); !errors.Is(err, api.ErrRejected) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := f.module.ListExecutionOperationSummaries(ctx, api.ListExecutionOperationSummaries{TenantID: f.tenant, Mine: true}); !errors.Is(err, api.ErrUnauthenticated) {
		t.Errorf("mine of nobody: %v", err)
	}
	if other, err := f.module.ListExecutionOperationSummaries(ctx, api.ListExecutionOperationSummaries{TenantID: f.tenant + "-other"}); err != nil || len(other.Items) != 0 {
		t.Errorf("another tenant: %v %+v", err, other)
	}
}
