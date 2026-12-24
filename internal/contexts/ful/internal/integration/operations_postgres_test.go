//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/ful/api"
)

// One-step operations' records on PostgreSQL (V2.114): the platform starts one, issues its steps in order, records the
// modules' outcomes; a refused step stops it and its next attempt runs it again; whoever asked for it abandons one that is
// not done. Then what the database refuses past FUL, each rule by its name.

const shaA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func (f *fixture) startOperation(t *testing.T, id, actor string, steps int) {
	t.Helper()
	plan := []api.OperationStepPlan{{Module: "PHY", Command: "TransferHouse", Subject: "SH-1"}, {Module: "FUL", Command: "RecordConsolAttachment", Subject: "SH-1"},
		{Module: "AIR", Command: "AssociateHouseWaybill", Subject: "M-2"}}
	if _, err := f.module.StartExecutionOperation(context.Background(), api.StartExecutionOperation{CommandID: id + "-start", TenantID: f.tenant, ActorID: actor,
		OperationID: id, Kind: api.OperationChangeConsolidation, RequestSHA256: shaA, Request: `{"ShipmentID":"SH-1"}`, ConsolidationID: "C-1", ToConsolidationID: "C-2",
		Shipments: []string{"SH-1"}, Steps: plan[:steps], OccurredAt: f.at}); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) operation(t *testing.T, id string) api.ExecutionOperation {
	t.Helper()
	o, err := f.module.GetExecutionOperation(context.Background(), api.GetExecutionOperation{TenantID: f.tenant, OperationID: id})
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestAOneStepOperationIsRecordedStepByStepOnPostgres(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.startOperation(t, "OP-1", "ops-1", 3)
	o := f.operation(t, "OP-1")
	if o.State != api.OperationRunning || o.NextStep != 1 || len(o.Steps) != 3 || o.Steps[2].State != api.StepPlanned || o.RequestedBy != "ops-1" ||
		o.ToConsolidationID != "C-2" || len(o.Shipments) != 1 {
		t.Fatalf("started: %+v", o)
	}
	issue := func(cmd string, step int, stepCommand string) error {
		_, err := f.module.IssueOperationStep(ctx, api.IssueOperationStep{CommandID: cmd, TenantID: f.tenant, ActorID: "ops-1", OperationID: "OP-1",
			ExpectedRevision: f.operation(t, "OP-1").Revision, StepNo: step, StepCommandID: stepCommand, Payload: `{"CommandID":"` + stepCommand + `"}`,
			OccurredAt: f.at})
		return err
	}
	outcome := func(cmd string, step int, refusal string) error {
		_, err := f.module.RecordOperationStepOutcome(ctx, api.RecordOperationStepOutcome{CommandID: cmd, TenantID: f.tenant, ActorID: "ops-1",
			OperationID: "OP-1", ExpectedRevision: f.operation(t, "OP-1").Revision, StepNo: step, Refusal: refusal, OccurredAt: f.at})
		return err
	}
	if err := issue("i-2", 2, "s-2"); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("step 2 before step 1: %v", err)
	}
	for _, err := range []error{issue("i-1", 1, "s-1"), outcome("o-1", 1, ""), issue("i-2", 2, "s-2"), outcome("o-2", 2, "FUL RecordConsolAttachment: no live entry in C-2")} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if o = f.operation(t, "OP-1"); o.State != api.OperationStopped || o.NextStep != 2 || o.Steps[1].State != api.StepRefused || o.Steps[1].Attempt != 1 ||
		!strings.Contains(o.Steps[1].Refusal, "no live entry") || o.Steps[0].Payload != `{"CommandID": "s-1"}` {
		t.Fatalf("stopped at step 2: %+v", o)
	}
	if stopped, err := f.module.ListExecutionOperations(ctx, api.ListExecutionOperations{TenantID: f.tenant, State: api.OperationStopped, ConsolidationID: "C-2"}); err != nil ||
		len(stopped) != 1 || stopped[0].OperationID != "OP-1" {
		t.Fatalf("the stopped operations of C-2: %v %+v", err, stopped)
	}
	if err := issue("i-2b", 2, "s-2"); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("the next attempt under the same command id: %v", err)
	}
	for _, err := range []error{issue("i-2b", 2, "s-2b"), outcome("o-2b", 2, ""), issue("i-3", 3, "s-3")} {
		if err != nil {
			t.Fatal(err)
		}
	}
	last := api.RecordOperationStepOutcome{CommandID: "o-3", TenantID: f.tenant, ActorID: "ops-1", OperationID: "OP-1",
		ExpectedRevision: f.operation(t, "OP-1").Revision, StepNo: 3, OccurredAt: f.at}
	first, err := f.module.RecordOperationStepOutcome(ctx, last)
	if err != nil {
		t.Fatal(err)
	}
	if o = f.operation(t, "OP-1"); o.State != api.OperationDone || o.NextStep != 0 || o.Steps[1].Attempt != 2 || o.Steps[1].Refusal != "" {
		t.Fatalf("done: %+v", o)
	}
	if again, err := f.module.RecordOperationStepOutcome(ctx, last); err != nil || again != first {
		t.Fatalf("a command sent again is answered from its receipt: %v %+v %+v", err, again, first)
	}
	if _, err := f.module.AbandonExecutionOperation(ctx, api.AbandonExecutionOperation{CommandID: "ab-1", TenantID: f.tenant, ActorID: "ops-1", OperationID: "OP-1",
		ExpectedRevision: o.Revision, Reason: "not needed", OccurredAt: f.at}); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("a done operation abandoned: %v", err)
	}
	// the same operation id: the same request is answered as recorded, another is refused
	if again, err := f.module.StartExecutionOperation(ctx, api.StartExecutionOperation{CommandID: "OP-1-again", TenantID: f.tenant, ActorID: "ops-2",
		OperationID: "OP-1", Kind: api.OperationChangeConsolidation, RequestSHA256: shaA, Request: `{"ShipmentID":"SH-1"}`, ConsolidationID: "C-1", ToConsolidationID: "C-2",
		Shipments: []string{"SH-1"}, Steps: []api.OperationStepPlan{{Module: "PHY", Command: "TransferHouse", Subject: "SH-1"}}, OccurredAt: f.at}); err != nil ||
		again.NewRevision != f.operation(t, "OP-1").Revision || f.operation(t, "OP-1").State != api.OperationDone {
		t.Fatalf("the same request sent again is answered as recorded: %v %+v", err, again)
	}
	if _, err := f.module.StartExecutionOperation(ctx, api.StartExecutionOperation{CommandID: "OP-1-other", TenantID: f.tenant, ActorID: "ops-1", OperationID: "OP-1",
		Kind: api.OperationAttach, RequestSHA256: shaA, Request: `{"ShipmentID":"SH-1"}`, ConsolidationID: "C-1", Shipments: []string{"SH-1"},
		Steps: []api.OperationStepPlan{{Module: "PHY", Command: "AttachHouse", Subject: "SH-1"}}, OccurredAt: f.at}); !errors.Is(err, api.ErrIdempotencyConflict) {
		t.Fatalf("another request under the id: %v", err)
	}

	// a booking released by its consolidation: the operation names the booking alone
	if _, err := f.module.StartExecutionOperation(ctx, api.StartExecutionOperation{CommandID: "OP-3-start", TenantID: f.tenant, ActorID: "ops-1", OperationID: "OP-3",
		Kind: api.OperationBookingChange, RequestSHA256: shaA, Request: `{"ShipmentID":"SH-1"}`, BookingID: "BK-1", Steps: []api.OperationStepPlan{{Module: "BOOK", Command: "RecordCarrierChange",
			Subject: "BK-1"}}, OccurredAt: f.at}); err != nil {
		t.Fatalf("a booking change without a consolidation: %v", err)
	}

	// abandoned by whoever asked for it, with a reason, once no runner holds it
	f.startOperation(t, "OP-2", "ops-1", 2)
	if err := f.within(t, func(txCtx context.Context, e bentopg.Executor) error {
		if _, err := e.Exec(txCtx, `SELECT pg_advisory_xact_lock(cargo_ful.operation_run_key($1, 'OP-2'))`, f.tenant); err != nil {
			return err
		}
		if err := abandonOP2(f, "ab-running", "ops-1"); !errors.Is(err, api.ErrConflict) {
			return fmt.Errorf("abandoned while a runner holds it: %v", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	abandon := func(cmd, actor string) error { return abandonOP2(f, cmd, actor) }
	if err := abandon("ab-2", "intruder"); !errors.Is(err, api.ErrUnauthorized) {
		t.Fatalf("abandoned by someone the authorizer refuses: %v", err)
	}
	if err := abandon("ab-3", "ops-1"); err != nil {
		t.Fatal(err)
	}
	if o = f.operation(t, "OP-2"); o.State != api.OperationAbandoned || o.AbandonedBy != "ops-1" || o.AbandonReason == "" || o.AbandonedOnBehalf {
		t.Fatalf("abandoned: %+v", o)
	}
	// someone else, whom the authorizer allows to abandon others' operations, abandons on behalf (since V2.116)
	f.startOperation(t, "OP-4", "ops-1", 2)
	if _, err := f.module.AbandonExecutionOperation(ctx, api.AbandonExecutionOperation{CommandID: "ab-4", TenantID: f.tenant, ActorID: "lead-1", OperationID: "OP-4",
		ExpectedRevision: f.operation(t, "OP-4").Revision, Reason: "ops-1 is away; the customer cancelled the move", OccurredAt: f.at}); err != nil {
		t.Fatal(err)
	}
	if o = f.operation(t, "OP-4"); o.State != api.OperationAbandoned || o.AbandonedBy != "lead-1" || !o.AbandonedOnBehalf {
		t.Fatalf("abandoned on behalf: %+v", o)
	}
}

func TestOneStepOperationRecordsPastFULOnPostgres(t *testing.T) {
	f := newFixture(t)
	f.startOperation(t, "OP-1", "ops-1", 2)
	op := func(id, kind string) string {
		return `INSERT INTO cargo_ful.execution_operation (tenant_id,operation_id,kind,request_sha256,requested_by,requested_at,entered_at,consolidation_id,state)
          VALUES ($1,'` + id + `','` + kind + `','` + shaA + `','ops-1',now(),now(),'C-1','RUNNING')`
	}
	step := func(id string, no int, state string, attempt int) string {
		cmd, payload, issued, refusal := "NULL", "NULL", "NULL, NULL", "NULL"
		if attempt > 0 {
			cmd, payload, issued = "'c-"+id+"'", "'{}'", "'ops-1', now()"
		}
		if state == "REFUSED" {
			refusal = "'no'"
		}
		return `INSERT INTO cargo_ful.execution_operation_step (tenant_id,operation_id,step_no,module,command,subject,state,attempt,command_id,payload,issued_by,
          issued_at,refusal,changed_at,entered_at) VALUES ($1,'` + id + `',` + strconv.Itoa(no) + `,'PHY','AttachHouse','SH-1','` + state + `',` +
			strconv.Itoa(attempt) + `,` + cmd + `,` + payload + `,` + issued + `,` + refusal + `,now(),now())`
	}
	set := func(id string, no int, columns string) string {
		return `UPDATE cargo_ful.execution_operation_step SET ` + columns + ` WHERE tenant_id=$1 AND operation_id='` + id + `' AND step_no=` + strconv.Itoa(no)
	}
	const issue = `state='ISSUED',attempt=1,command_id='c-1',payload='{}',issued_by='ops-1',issued_at=now()`
	for _, tc := range []struct {
		why, constraint, state string
		sqls                   []string
	}{
		{"a change of consolidation names the other one", "execution_operation_subject", "23514", []string{op("R-1", "CHANGE_CONSOLIDATION")}},
		{"an abandoned operation names who abandoned it", "execution_operation_abandoned", "23514",
			[]string{`UPDATE cargo_ful.execution_operation SET state='ABANDONED',revision=revision+1 WHERE tenant_id=$1 AND operation_id='OP-1'`}},
		{"only whoever asked for it abandons it", "execution_operation_abandoned", "23514",
			[]string{`UPDATE cargo_ful.execution_operation SET state='ABANDONED',abandoned_by='ops-9',abandon_reason='x',abandoned_at=now(),abandon_entered_at=now(),
              revision=revision+1 WHERE tenant_id=$1 AND operation_id='OP-1'`}},
		{"someone abandons it on behalf with no name (since V2.116)", "execution_operation_abandoned", "23514",
			[]string{`UPDATE cargo_ful.execution_operation SET state='ABANDONED',abandoned_by=' ',abandon_reason='x',abandoned_at=now(),abandon_entered_at=now(),
              abandoned_on_behalf=true,revision=revision+1 WHERE tenant_id=$1 AND operation_id='OP-1'`}},
		{"an operation not abandoned is said abandoned on behalf (since V2.116)", "execution_operation_abandoned", "23514",
			[]string{`UPDATE cargo_ful.execution_operation SET abandoned_on_behalf=true,revision=revision+1 WHERE tenant_id=$1 AND operation_id='OP-1'`}},
		{"whoever asked for it abandons it in their own name (since V2.116)", "execution_operation_abandoned", "23514",
			[]string{`UPDATE cargo_ful.execution_operation SET state='ABANDONED',abandoned_by='ops-1',abandon_reason='x',abandoned_at=now(),abandon_entered_at=now(),
              abandoned_on_behalf=true,revision=revision+1 WHERE tenant_id=$1 AND operation_id='OP-1'`}},
		{"an attach naming a target booking (V2.136)", "execution_operation_to_booking", "23514",
			[]string{`INSERT INTO cargo_ful.execution_operation (tenant_id,operation_id,kind,request_sha256,requested_by,requested_at,entered_at,consolidation_id,
              state,to_booking_id) VALUES ($1,'R-9','ATTACH','` + shaA + `','ops-1',now(),now(),'C-1','RUNNING','BK-2')`}},
		{"a target booking named later (V2.136): the application may not write the column", "", "42501",
			[]string{`UPDATE cargo_ful.execution_operation SET to_booking_id='BK-2',revision=revision+1 WHERE tenant_id=$1 AND operation_id='OP-1'`}},
		{"a request that is no JSON object (V2.189)", "execution_operation_request", "23514",
			[]string{`INSERT INTO cargo_ful.execution_operation (tenant_id,operation_id,kind,request_sha256,requested_by,requested_at,entered_at,consolidation_id,
              state,request) VALUES ($1,'R-13','ATTACH','` + shaA + `','ops-1',now(),now(),'C-1','RUNNING','["SH-1"]')`}},
		{"the request changed later (V2.189): the application may not write the column", "", "42501",
			[]string{`UPDATE cargo_ful.execution_operation SET request='{}',revision=revision+1 WHERE tenant_id=$1 AND operation_id='OP-1'`}},
		{"its revision moves by one", "execution_operation_frozen", "23514",
			[]string{`UPDATE cargo_ful.execution_operation SET revision=revision+2 WHERE tenant_id=$1 AND operation_id='OP-1'`}},
		{"what was asked is not the application's to change", "", "42501",
			[]string{`UPDATE cargo_ful.execution_operation SET kind='ATTACH',to_consolidation_id=NULL WHERE tenant_id=$1 AND operation_id='OP-1'`}},
		{"an operation is not the application's to delete", "", "42501", []string{`DELETE FROM cargo_ful.execution_operation WHERE tenant_id=$1 AND operation_id='OP-1'`}},
		{"a step's fields follow its state", "execution_operation_step_fields", "23514", []string{set("OP-1", 1, `state='ISSUED',attempt=1`)}},
		{"a step is planned with its operation", "execution_operation_step_change", "23514", []string{step("OP-1", 3, "PLANNED", 0)}},
		{"a step is planned before it is issued", "execution_operation_step_change", "23514", []string{op("R-4", "ATTACH"), step("R-4", 1, "ISSUED", 1)}},
		{"a step is issued before it is done", "execution_operation_step_change", "23514", []string{set("OP-1", 1, `state='DONE'`)}},
		{"a refused step is issued again under another command", "execution_operation_step_change", "23514",
			[]string{set("OP-1", 1, issue), set("OP-1", 1, `state='REFUSED',refusal='no'`), set("OP-1", 1, `state='ISSUED',attempt=2,refusal=NULL`)}},
		{"a step is issued only after the steps before it are done", "execution_operation_step_order", "23514",
			[]string{set("OP-1", 2, issue)}},
		{"a step is not the application's to delete", "", "42501",
			[]string{`DELETE FROM cargo_ful.execution_operation_step WHERE tenant_id=$1 AND operation_id='OP-1' AND step_no=2`}},
		{"a refused step stops its operation", "execution_operation_state_matches_steps", "23514",
			[]string{set("OP-1", 1, issue), set("OP-1", 1, `state='REFUSED',refusal='no'`)}},
		{"an operation has its steps", "execution_operation_state_matches_steps", "23514", []string{op("R-5", "ATTACH")}},
		{"the shipments are written with the operation", "execution_operation_shipment_with_operation", "23514",
			[]string{`INSERT INTO cargo_ful.execution_operation_shipment (tenant_id,operation_id,shipment_id) VALUES ($1,'OP-1','SH-9')`}},
		{"a change of consolidation names the one it leaves", "execution_operation_subject", "23514",
			[]string{`INSERT INTO cargo_ful.execution_operation (tenant_id,operation_id,kind,request_sha256,requested_by,requested_at,entered_at,to_consolidation_id,
              booking_id,state) VALUES ($1,'R-7','CHANGE_CONSOLIDATION','` + shaA + `','ops-1',now(),now(),'C-2','BK-1','RUNNING')`}},
		{"an attach names no other consolidation (since V2.115 a split may)", "execution_operation_subject", "23514",
			[]string{`INSERT INTO cargo_ful.execution_operation (tenant_id,operation_id,kind,request_sha256,requested_by,requested_at,entered_at,consolidation_id,
              to_consolidation_id,state) VALUES ($1,'R-8','ATTACH','` + shaA + `','ops-1',now(),now(),'C-1','C-2','RUNNING')`}},
		{"a split names no other consolidation than another one", "execution_operation_subject", "23514",
			[]string{`INSERT INTO cargo_ful.execution_operation (tenant_id,operation_id,kind,request_sha256,requested_by,requested_at,entered_at,consolidation_id,
              to_consolidation_id,state) VALUES ($1,'R-10','REPLAN_OFFLOADED','` + shaA + `','ops-1',now(),now(),'C-1','C-1','RUNNING')`}},
		{"an operation is done when its steps are", "execution_operation_state_matches_steps", "23514",
			[]string{`UPDATE cargo_ful.execution_operation SET state='DONE',revision=revision+1 WHERE tenant_id=$1 AND operation_id='OP-1'`}},
	} {
		err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
			for _, sql := range tc.sqls {
				if _, err := e.Exec(ctx, sql, f.tenant); err != nil {
					return err
				}
			}
			return nil
		})
		var pgErr *pgconn.PgError
		if sqlState(err) != tc.state || (tc.constraint != "" && (!errors.As(err, &pgErr) || pgErr.ConstraintName != tc.constraint)) {
			t.Errorf("%s: %v, want %s %s", tc.why, err, tc.state, tc.constraint)
		}
	}
	// the controls: an operation written with its steps, its first step issued and done, are taken; a short-shipment (V2.115)
	// names the consolidation the rest goes to and has a step of COM's
	if err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
		for _, sql := range []string{op("R-6", "ATTACH"), step("R-6", 1, "PLANNED", 0), set("R-6", 1, issue), set("R-6", 1, `state='DONE'`),
			`INSERT INTO cargo_ful.execution_operation (tenant_id,operation_id,kind,request_sha256,requested_by,requested_at,entered_at,consolidation_id,
              to_consolidation_id,state) VALUES ($1,'R-9','SHORT_SHIP','` + shaA + `','ops-1',now(),now(),'C-1','C-2','RUNNING')`,
			`INSERT INTO cargo_ful.execution_operation_step (tenant_id,operation_id,step_no,module,command,subject,state,attempt,changed_at,entered_at)
              VALUES ($1,'R-9',1,'COM','ReserveObligationForFulfillment','SH-1B','PLANNED',0,now(),now())`,
			`INSERT INTO cargo_ful.execution_operation (tenant_id,operation_id,kind,request_sha256,requested_by,requested_at,entered_at,consolidation_id,
              state) VALUES ($1,'R-11','REPLAN_OFFLOADED','` + shaA + `','ops-1',now(),now(),'C-1','RUNNING')`,
			op("R-12", "ATTACH"), step("R-12", 1, "PLANNED", 0), // abandoned on behalf by a supervisor (since V2.116)
			`UPDATE cargo_ful.execution_operation SET state='ABANDONED',abandoned_by='lead-1',abandon_reason='ops-1 is away',abandoned_at=now(),
              abandon_entered_at=now(),abandoned_on_behalf=true,revision=revision+1 WHERE tenant_id=$1 AND operation_id='R-12'`,
			`INSERT INTO cargo_ful.execution_operation_step (tenant_id,operation_id,step_no,module,command,subject,state,attempt,changed_at,entered_at)
              VALUES ($1,'R-11',1,'FUL','ChangeShipmentPart','SH-1','PLANNED',0,now(),now())`,
			`UPDATE cargo_ful.execution_operation SET state='DONE',revision=revision+1 WHERE tenant_id=$1 AND operation_id='R-6'`} {
			if _, err := e.Exec(ctx, sql, f.tenant); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatalf("the controls: %v", err)
	}
}

func abandonOP2(f *fixture, cmd, actor string) error {
	o, err := f.module.GetExecutionOperation(context.Background(), api.GetExecutionOperation{TenantID: f.tenant, OperationID: "OP-2"})
	if err != nil {
		return err
	}
	_, err = f.module.AbandonExecutionOperation(context.Background(), api.AbandonExecutionOperation{CommandID: cmd, TenantID: f.tenant, ActorID: actor, OperationID: "OP-2",
		ExpectedRevision: o.Revision, Reason: "the customer cancelled the move", OccurredAt: f.at})
	return err
}
