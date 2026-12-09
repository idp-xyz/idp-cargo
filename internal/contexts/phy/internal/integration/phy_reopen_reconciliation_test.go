//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"go.idp.xyz/idp-cargo/internal/contexts/phy/api"
)

// V2.133 (验收标准_阶段5之后_重开对账): a RECONCILED consolidation has its reconciliation reopened with a reason, back to
// CLOSED; what a CLOSED one allows is allowed again, and it is reconciled again with the same checks.

func (f *fixture) reopenReconciliation(command, consolidation string, expected int64, reason string, at time.Time) api.ReopenReconciliation {
	return api.ReopenReconciliation{CommandID: command, TenantID: f.tenant, ActorID: "ops-2", ConsolidationID: consolidation,
		ExpectedRevision: expected, Reason: reason, OccurredAt: at}
}

func (f *fixture) reopenedList(t *testing.T, q api.ListReopenedReconciliations) []api.ReopenedReconciliation {
	t.Helper()
	q.TenantID = f.tenant
	list, err := f.module.ListReopenedReconciliations(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func (f *fixture) changes(t *testing.T, consolidation string) string {
	t.Helper()
	var out []string
	for _, v := range f.consolidation(t, consolidation).Versions {
		out = append(out, v.Change)
	}
	return strings.Join(out, " ")
}

// TestAReconciliationIsReopenedForAULDTheAirlineReturnsOnPostgres: the air consolidation of two PMCs handed over is
// reconciled; the airline offloads the first PMC and returns it, which a RECONCILED consolidation does not take back.
// Its reconciliation is reopened: the reopen is listed as the operator's to-do; the PMC is taken back, a carton comes
// off it and goes loose, the PMC is weighed, completed and handed over again; the next reconciliation checks what the
// first did (refused while the loose tender is open), and once it passes the to-do is gone (R1, R3, R5, R7).
func TestAReconciliationIsReopenedForAULDTheAirlineReturnsOnPostgres(t *testing.T) {
	ctx := context.Background()
	f, at := handedOverPMCs(t)
	reconciled := at.Add(time.Minute)
	ok(t, 5)(f.module.ReconcileConsolidation(ctx, api.ReconcileConsolidation{CommandID: "reconcile-1", TenantID: f.tenant, ActorID: "ops-1",
		ConsolidationID: "C-1", ExpectedRevision: 4, OccurredAt: reconciled}))
	ok(t, 9)(f.module.RecordCarrierLoadEvidence(ctx, f.carrierReport("fsu-ofld", "X-B1", 8, api.CarrierOffloaded, 6, "MU587/02DEC", reconciled)))
	back := at.Add(time.Hour)
	take := api.TakeBackULD{CommandID: "take-1", TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-B1", ExpectedRevision: 9,
		Reason: "the flight is cancelled; the PMC comes back", Evidence: api.Evidence{Source: "PVG-TERMINAL", Reference: "RET-1", OccurredAt: back},
		OccurredAt: back}
	_, err := f.module.TakeBackULD(ctx, take)
	f.refusedCommand(t, "a PMC of a RECONCILED consolidation taken back", err, api.ErrRejected, "RECONCILED")
	if l := f.reopenedList(t, api.ListReopenedReconciliations{}); len(l) != 0 {
		t.Fatalf("listed before a reopen: %+v", l)
	}

	// refused: no reason, a stale revision, dated before the reconciliation; nothing changes
	for name, cmd := range map[string]api.ReopenReconciliation{
		"no reason":             f.reopenReconciliation("reopen-x1", "C-1", 5, "  ", back),
		"a stale revision":      f.reopenReconciliation("reopen-x2", "C-1", 4, "the PMC comes back", back),
		"before reconciliation": f.reopenReconciliation("reopen-x3", "C-1", 5, "the PMC comes back", at),
	} {
		if _, err := f.module.ReopenReconciliation(ctx, cmd); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if c := f.consolidation(t, "C-1"); c.State != api.StateReconciled || c.Revision != 5 {
		t.Fatalf("a refused reopen changed it: %s %d", c.State, c.Revision)
	}
	reopen := f.reopenReconciliation("reopen-1", "C-1", 5, "the flight is cancelled; the PMC comes back", back)
	r := ok(t, 6)(f.module.ReopenReconciliation(ctx, reopen))
	if again, err := f.module.ReopenReconciliation(ctx, reopen); err != nil || again != r {
		t.Fatalf("replay = %+v, %v; want %+v", again, err, r)
	}
	c := f.consolidation(t, "C-1")
	v := c.Versions[len(c.Versions)-1]
	if c.State != api.StateClosed || v.Change != "RECONCILIATION_REOPENED" || v.State != api.StateClosed || v.Reason != reopen.Reason ||
		!v.WrittenAt.Equal(back) {
		t.Fatalf("reopened: %s %+v", c.State, v)
	}
	if n := f.outboxCount(t, api.ConsolidationReconciliationReopened); n != 1 {
		t.Fatalf("the reopen published %d times", n)
	}
	if _, err := f.module.ReopenReconciliation(ctx, f.reopenReconciliation("reopen-2", "C-1", 6, "again", back)); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("a CLOSED consolidation's reconciliation reopened: %v", err)
	}
	for name, q := range map[string]api.ListReopenedReconciliations{"the tenant": {}, "C-1": {ConsolidationID: "C-1"}, "SH-1": {ShipmentID: "SH-1"}} {
		l := f.reopenedList(t, q)
		if len(l) != 1 || l[0].ConsolidationID != "C-1" || l[0].State != api.StateClosed || l[0].Version != v.Version || l[0].Reason != reopen.Reason ||
			l[0].ReopenedBy != "ops-2" || !l[0].ReopenedAt.Equal(back) {
			t.Errorf("listed for %s: %+v", name, l)
		}
	}
	for name, q := range map[string]api.ListReopenedReconciliations{"C-9": {ConsolidationID: "C-9"}, "SH-9": {ShipmentID: "SH-9"}} {
		if l := f.reopenedList(t, q); len(l) != 0 {
			t.Errorf("listed for %s: %+v", name, l)
		}
	}

	// CLOSED again: the PMC is taken back, a carton comes off it, it is weighed, completed and handed over again
	take.CommandID = "take-2"
	ok(t, 10)(f.module.TakeBackULD(ctx, take))
	ok(t, 11)(f.module.RecordCargoUnloaded(ctx, api.RecordCargoUnloaded{CommandID: "off-1", TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-B1",
		ExpectedRevision: 10, LineNo: 1, Packs: 1, Reason: "OFFLOADED_BY_FORWARDER", GrossWeight: kgm(50), Evidence: evidence("off-1", back), OccurredAt: back}))
	again := back.Add(time.Hour)
	ok(t, 12)(f.module.WeighBuildUp(ctx, api.WeighBuildUp{CommandID: "weigh-again", TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-B1",
		ExpectedRevision: 11, GrossKg: 375, Scale: "WH-1 platform scale", Ticket: evidence("weigh-again", again), OccurredAt: again}))
	complete := f.completeULD("complete-again", "X-B1", 12)
	complete.Tag.OccurredAt, complete.OccurredAt = again, again
	ok(t, 13)(f.module.CompleteBuildUp(ctx, complete))
	f.tender(t, "X-T", "C-1", again) // the carton taken back goes loose
	ok(t, 3)(f.module.RecordCargoLoaded(ctx, f.load("load-x-t", "X-T", 2, "L-1", 1, again)))
	if _, err := f.module.ConfirmBookingLoadPlan(ctx, f.confirmPlan("confirm-2", again)); err != nil {
		t.Fatal(err)
	}

	// the next reconciliation checks what the first did: the loose tender open and the PMC completed, not handed over,
	// which counts as open until it is; then the PMC alone (the review of V2.133, L1)
	revision := f.consolidation(t, "C-1").Revision
	later := again.Add(time.Hour)
	_, err = f.module.ReconcileConsolidation(ctx, api.ReconcileConsolidation{CommandID: "reconcile-2", TenantID: f.tenant, ActorID: "ops-1",
		ConsolidationID: "C-1", ExpectedRevision: revision, OccurredAt: later})
	f.refusedCommand(t, "reconciled again with the loose tender open", err, api.ErrRejected, "2 load executions not closed")
	ok(t, 4)(f.module.CloseLoadExecution(ctx, api.CloseLoadExecution{CommandID: "close-x-t", TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-T",
		ExpectedRevision: 3, Evidence: api.Evidence{Source: "PVG-TERMINAL", Reference: "JJD-1", OccurredAt: later}, OccurredAt: later}))
	open, err := f.module.ListOpenDiscrepancies(ctx, api.ListOpenDiscrepancies{TenantID: f.tenant, ConsolidationID: "C-1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range open { // the airline's offload of the PMC before it came back
		x := f.execution(t, d.ExecutionID)
		if _, err := f.module.ResolveLoadingDiscrepancy(ctx, api.ResolveLoadingDiscrepancy{CommandID: fmt.Sprintf("resolve-%s-%d", d.ExecutionID, d.DiscrepancyNo),
			TenantID: f.tenant, ActorID: "ops-1", ExecutionID: d.ExecutionID, ExpectedRevision: x.Revision, DiscrepancyNo: d.DiscrepancyNo,
			Resolution: api.ResolvedByAccepted, Reason: "the PMC came back and flies on the next flight", OccurredAt: later}); err != nil {
			t.Fatalf("resolve %+v: %v", d, err)
		}
	}
	_, err = f.module.ReconcileConsolidation(ctx, api.ReconcileConsolidation{CommandID: "reconcile-2b", TenantID: f.tenant, ActorID: "ops-1",
		ConsolidationID: "C-1", ExpectedRevision: revision, OccurredAt: later})
	f.refusedCommand(t, "reconciled again with the PMC not handed over", err, api.ErrRejected, "1 load executions not closed, 0 discrepancies open")
	pmc := f.execution(t, "X-B1")
	if len(pmc.BuildUp.HandOvers) != 1 {
		t.Fatalf("the PMC's hand-overs before the second: %+v", pmc.BuildUp.HandOvers)
	}
	if _, err := f.module.HandOverULD(ctx, f.handOver("hand-again", "X-B1", pmc.Revision, later)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.module.ReconcileConsolidation(ctx, api.ReconcileConsolidation{CommandID: "reconcile-3", TenantID: f.tenant, ActorID: "ops-1",
		ConsolidationID: "C-1", ExpectedRevision: revision, OccurredAt: later}); err != nil {
		t.Fatalf("reconciled again: %v", err)
	}
	if got := f.changes(t, "C-1"); !strings.HasSuffix(got, "RECONCILED RECONCILIATION_REOPENED RECONCILED") {
		t.Fatalf("the history: %s", got)
	}
	if l := f.reopenedList(t, api.ListReopenedReconciliations{}); len(l) != 0 {
		t.Fatalf("listed once reconciled again: %+v", l)
	}
}

// TestASeaReconciliationIsReopenedForARework: a sea consolidation reconciled with its container sealed takes no rework;
// its reconciliation reopened, the container is opened for rework and sealed again, and the consolidation is reconciled
// again (R6).
func TestASeaReconciliationIsReopenedForARework(t *testing.T) {
	ctx := context.Background()
	f := reworkDay(t)
	f.stuffedAndSealed(t)
	ok(t, 4)(f.module.CloseCargoLot(ctx, api.CloseCargoLot{CommandID: "close-lot-H02", TenantID: f.tenant, ActorID: "ops-1", LotID: "L-H02",
		ExpectedRevision: 3, OccurredAt: f.hoursIn(5)}))
	ok(t, 5)(f.module.ReconcileConsolidation(ctx, api.ReconcileConsolidation{CommandID: "reconcile", TenantID: f.tenant, ActorID: "ops-1",
		ConsolidationID: "C-S", ExpectedRevision: 4, OccurredAt: f.hoursIn(6)}))
	_, err := f.module.OpenStuffingForRework(ctx, f.openRework("rework-1", "X-1", 6, "a carton is damaged", "ops-asker", f.hoursIn(7)))
	f.refusedCommand(t, "a rework of a RECONCILED consolidation", err, api.ErrRejected, "the consolidation is RECONCILED")
	ok(t, 6)(f.module.ReopenReconciliation(ctx, f.reopenReconciliation("reopen-s", "C-S", 5, "a carton is damaged; the container is reworked",
		f.hoursIn(6).Add(30*time.Minute))))
	ok(t, 7)(f.module.OpenStuffingForRework(ctx, f.openRework("rework-2", "X-1", 6, "a carton is damaged", "ops-asker", f.hoursIn(7))))
	f.reseal(t, 7)
	ok(t, 7)(f.module.ReconcileConsolidation(ctx, api.ReconcileConsolidation{CommandID: "reconcile-again", TenantID: f.tenant, ActorID: "ops-1",
		ConsolidationID: "C-S", ExpectedRevision: 6, OccurredAt: f.hoursIn(9)}))
	if got := f.changes(t, "C-S"); !strings.HasSuffix(got, "RECONCILED RECONCILIATION_REOPENED RECONCILED") {
		t.Fatalf("the history: %s", got)
	}
}

// TestReopenReconciliationDatabaseRules writes the reopen past PHY: a RECONCILED root changes only back to CLOSED, by a
// version RECONCILIATION_REOPENED that leaves it CLOSED, with a reason, following a RECONCILED version; then as PHY
// writes it (R2).
func TestReopenReconciliationDatabaseRules(t *testing.T) {
	ctx := context.Background()
	f, at := handedOverPMCs(t)
	ok(t, 5)(f.module.ReconcileConsolidation(ctx, api.ReconcileConsolidation{CommandID: "reconcile-1", TenantID: f.tenant, ActorID: "ops-1",
		ConsolidationID: "C-1", ExpectedRevision: 4, OccurredAt: at.Add(time.Minute)}))
	root := func(state string) string {
		return fmt.Sprintf(`UPDATE cargo_phy.consolidation SET state='%s',current_version=current_version+1,revision=revision+1,updated_at=now()
          WHERE tenant_id=$1 AND consolidation_id='C-1'`, state)
	}
	version := func(change, state, reason string) string {
		return fmt.Sprintf(`INSERT INTO cargo_phy.consolidation_version (tenant_id,consolidation_id,version_no,change,state,origin_code,destination_code,
          origin_iata,destination_iata,location_edition,planned_departure,house_cut_off,reason,written_by,written_at,entered_at)
          SELECT tenant_id,consolidation_id,version_no+1,'%s','%s',origin_code,destination_code,origin_iata,destination_iata,location_edition,
            planned_departure,house_cut_off,%s,'raw-1',written_at+interval '1 hour',now()
          FROM cargo_phy.consolidation_version WHERE tenant_id=$1 AND consolidation_id='C-1' ORDER BY version_no DESC LIMIT 1`, change, state, reason)
	}
	f.refused(t, "a RECONCILED root reopened to OPEN", "23001", "once reconciled only back to CLOSED", root("OPEN"), version("REOPENED", "OPEN", "'raw'"))
	f.refused(t, "a RECONCILED root changed in place", "23001", "once reconciled only back to CLOSED",
		`UPDATE cargo_phy.consolidation SET revision=revision+1 WHERE tenant_id=$1 AND consolidation_id='C-1'`)
	f.refused(t, "a RECONCILED root back to CLOSED with no version", "23514", "consolidation_current_version", root("CLOSED"))
	f.refused(t, "a RECONCILED root back to CLOSED by a close", "23514", "does not follow", root("CLOSED"), version("CLOSED", "CLOSED", "NULL"))
	f.refused(t, "a reopen that leaves it OPEN", "23514", "consolidation_version_state", root("CLOSED"),
		version("RECONCILIATION_REOPENED", "OPEN", "'raw'"))
	f.refused(t, "a reopen without its reason", "23514", "consolidation_version_reason", root("CLOSED"),
		version("RECONCILIATION_REOPENED", "CLOSED", "NULL"))
	// the review of V2.133, H1: versions written without their root are checked against it at commit
	f.refused(t, "a reopen version alone, the root left RECONCILED", "23514", "consolidation_current_version",
		version("RECONCILIATION_REOPENED", "CLOSED", "'raw'"))
	f.refused(t, "a reopen, an amendment and a reconciliation, the root left RECONCILED", "23514", "consolidation_current_version",
		version("RECONCILIATION_REOPENED", "CLOSED", "'raw'"), version("AMENDED", "CLOSED", "'raw'"), version("RECONCILED", "RECONCILED", "NULL"))
	if c := f.consolidation(t, "C-1"); c.State != api.StateReconciled || c.Revision != 5 {
		t.Fatalf("a refused write changed it: %s %d", c.State, c.Revision)
	}
	// the review's L5: a CANCELLED root still never changes
	f.create(t, "C-X")
	ok(t, 2)(f.module.CancelConsolidation(ctx, api.CancelConsolidation{CommandID: "cancel-x", TenantID: f.tenant, ActorID: "ops-1", ConsolidationID: "C-X",
		ExpectedRevision: 1, Reason: "no cargo", OccurredAt: f.at.Add(time.Hour)}))
	f.refused(t, "a CANCELLED root changed", "23001", "never once cancelled",
		`UPDATE cargo_phy.consolidation SET revision=revision+1 WHERE tenant_id=$1 AND consolidation_id='C-X'`)
	f.refused(t, "a CANCELLED root back to CLOSED", "23001", "never once cancelled",
		`UPDATE cargo_phy.consolidation SET state='CLOSED',current_version=current_version+1,revision=revision+1 WHERE tenant_id=$1 AND consolidation_id='C-X'`)
	// written as PHY writes it; then a second reopen follows no reconciliation
	if err := f.rawTx(t, root("CLOSED"), version("RECONCILIATION_REOPENED", "CLOSED", "'raw'")); err != nil {
		t.Fatalf("the reopen as PHY writes it: %v", err)
	}
	f.refused(t, "a reopen of a CLOSED consolidation", "23514", "does not follow", root("CLOSED"), version("RECONCILIATION_REOPENED", "CLOSED", "'raw'"))
	if c := f.consolidation(t, "C-1"); c.State != api.StateClosed || c.Versions[len(c.Versions)-1].Change != "RECONCILIATION_REOPENED" {
		t.Fatalf("written raw: %s %+v", c.State, c.Versions[len(c.Versions)-1])
	}
}

// TestTwoReopensOfOneReconciliation: two reopens of the same RECONCILED consolidation on one revision: one is written,
// the other conflicts, and the consolidation has one reopen (R9).
func TestTwoReopensOfOneReconciliation(t *testing.T) {
	ctx := context.Background()
	f, at := handedOverPMCs(t)
	ok(t, 5)(f.module.ReconcileConsolidation(ctx, api.ReconcileConsolidation{CommandID: "reconcile-1", TenantID: f.tenant, ActorID: "ops-1",
		ConsolidationID: "C-1", ExpectedRevision: 4, OccurredAt: at.Add(time.Minute)}))
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = f.module.ReopenReconciliation(ctx, f.reopenReconciliation(fmt.Sprintf("reopen-%d", i), "C-1", 5, fmt.Sprintf("reason %d", i),
				at.Add(time.Hour)))
		}()
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) {
		t.Fatalf("two reopens on one revision: %v", errs)
	}
	for _, err := range errs {
		if err != nil && !errors.Is(err, api.ErrConflict) && !errors.Is(err, api.ErrRejected) {
			t.Fatalf("the reopen that lost: %v", err)
		}
	}
	if got := f.changes(t, "C-1"); strings.Count(got, "RECONCILIATION_REOPENED") != 1 {
		t.Fatalf("the history: %s", got)
	}
	if n := f.outboxCount(t, api.ConsolidationReconciliationReopened); n != 1 {
		t.Fatalf("published %d times", n)
	}
}

// V2.135 (the review of V2.133, L4): the reconciliation's rules run when its version is written; a raw transaction that
// writes the version while the root is still CLOSED, takes a ULD back, and only then sets the root RECONCILED is refused
// at commit (consolidation_reconciled_at_commit). Written without the take-back, it commits.
func TestAReconciliationIsCheckedAgainAtCommit(t *testing.T) {
	f, _ := handedOverPMCs(t)
	version := `INSERT INTO cargo_phy.consolidation_version (tenant_id,consolidation_id,version_no,change,state,origin_code,destination_code,origin_iata,
        destination_iata,location_edition,planned_departure,house_cut_off,reason,written_by,written_at,entered_at)
        SELECT tenant_id,consolidation_id,version_no+1,'RECONCILED','RECONCILED',origin_code,destination_code,origin_iata,destination_iata,
          location_edition,planned_departure,house_cut_off,NULL,'raw-1',now(),now() FROM cargo_phy.consolidation_version
        WHERE tenant_id=$1 AND consolidation_id='C-1' ORDER BY version_no DESC LIMIT 1`
	takeBack := `INSERT INTO cargo_phy.build_up_takeback (tenant_id,execution_id,completion_no,reason,evidence_source,evidence_reference,
        evidence_occurred_at,taken_back_by,taken_back_at,entered_at) VALUES ($1,'X-B1',1,'returned','PVG-TERMINAL','RET',now(),'ops-1',now(),now())`
	reopen := `INSERT INTO cargo_phy.build_up_reopen (tenant_id,execution_id,completion_no,reason,reopened_by,reopened_at,entered_at,tag_reference,
        tag_sha256,tag_occurred_at,closed_by,closed_at,closed_entered_at) SELECT tenant_id,execution_id,1,'returned','ops-1',now(),now(),
        close_evidence_reference,close_evidence_sha256,close_evidence_occurred_at,closed_by,closed_at,closed_entered_at FROM cargo_phy.load_execution
        WHERE tenant_id=$1 AND execution_id='X-B1'`
	toLoading := `UPDATE cargo_phy.load_execution SET state='LOADING',closed_by=NULL,closed_at=NULL,closed_entered_at=NULL,close_evidence_source=NULL,
        close_evidence_reference=NULL,close_evidence_sha256=NULL,close_evidence_occurred_at=NULL WHERE tenant_id=$1 AND execution_id='X-B1'`
	root := `UPDATE cargo_phy.consolidation SET state='RECONCILED',current_version=current_version+1,revision=revision+1,updated_at=now()
        WHERE tenant_id=$1 AND consolidation_id='C-1'`
	f.refused(t, "a ULD taken back between the reconciliation's version and its root", "23514", "consolidation_reconciled_at_commit",
		version, takeBack, reopen, toLoading, root)
	if err := f.rawTx(t, version, root); err != nil {
		t.Fatalf("the reconciliation written version first (PHY writes the root first; both are checked at commit): %v", err)
	}
}
