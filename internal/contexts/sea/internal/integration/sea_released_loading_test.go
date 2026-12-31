//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"go.idp.xyz/idp-cargo/internal/contexts/sea/api"
)

// V2.202 on PostgreSQL, migration 000018: a carrier's loading report an operator released, having found the container not
// loaded, counts as no loading. The day is conflictDay's: the carrier reports CV-1 (CSQU3054383) loaded at 4, PHY's
// reseal S2 is at 5.

// released is the numbers of the movement's reports that are released, as the movement and as the list of all reports
// answer them, which agree.
func (f *fixture) released(t *testing.T, movement string) string {
	t.Helper()
	var read, listed []string
	for _, c := range f.get(t, movement).CarrierFacts {
		if c.Released {
			read = append(read, fmt.Sprint(c.FactNo))
		}
	}
	l, err := f.module.ListCarrierFactSummaries(context.Background(), api.ListCarrierFactSummaries{TenantID: f.tenant, MovementID: movement})
	if err != nil {
		t.Fatal(err)
	}
	for i := len(l.Items) - 1; i >= 0; i-- { // the latest first
		if l.Items[i].Released {
			listed = append(listed, fmt.Sprint(l.Items[i].FactNo))
		}
	}
	if strings.Join(read, ",") != strings.Join(listed, ",") {
		t.Fatalf("%s: released as read %v, as listed %v", movement, read, listed)
	}
	return strings.Join(read, ",")
}

func (f *fixture) facts(t *testing.T, movement string) api.OceanDocFacts {
	t.Helper()
	facts, err := f.module.GetOceanDocFacts(context.Background(), api.GetOceanDocFacts{TenantID: f.tenant, MovementID: movement})
	if err != nil {
		t.Fatal(err)
	}
	return facts
}

// The facts published after the release state no on-board date, of the container or of the movement; the next report of a
// loading returns the FINAL movement to OPEN and dates them.
func TestAReleasedLoadingDatesNothingOnBoardOnPostgres(t *testing.T) {
	f := newReworkFixture(t)
	f.conflictDay(t)
	if got := f.released(t, "OM-1"); got != "" {
		t.Fatalf("before the release: %s", got)
	}
	ok(t)(f.accept("acc-1", f.visit(t, "CV-1").Revision, "still at the CFS", 8))
	if got := f.released(t, "OM-1"); got != "1" {
		t.Fatalf("released: %s", got)
	}
	if r := f.visit(t, "CV-1").Releases; len(r) != 1 || r[0].MovementID != "OM-1" {
		t.Fatalf("the release: %+v", r)
	}
	ok(t)(f.finalize("fin-1", 9))
	if facts := f.facts(t, "OM-1"); facts.Version != 1 || !facts.OnBoardAt.IsZero() || len(facts.Containers) != 1 || !facts.Containers[0].OnBoardAt.IsZero() {
		t.Fatalf("published: %+v", facts)
	}
	ok(t)(f.carrierFact("load-again", "OM-1", f.get(t, "OM-1").Revision, api.CarrierLoaded, "CSQU3054383", "", "LD-10", 10, 10))
	if m := f.get(t, "OM-1"); m.State != api.StateOpen {
		t.Fatalf("a loading reported on facts that state none leaves the movement %s", m.State)
	}
	ok(t)(f.finalize("fin-2", 11))
	if facts := f.facts(t, "OM-1"); facts.Version != 2 || !facts.OnBoardAt.Equal(f.hours(10)) || !facts.Containers[0].OnBoardAt.Equal(f.hours(10)) {
		t.Fatalf("published again: %+v", facts)
	}
	if got := f.released(t, "OM-1"); got != "1" {
		t.Fatalf("released, at the end: %s", got)
	}
}

// The container rolls once the report is released, and not before. Its release stays the old movement's: that report
// stays released there, and the new movement's report 1, of the same container against the same seal, is another, which
// counts until it is released on its own. A release written before V2.202, with no movement, reads the same.
func TestAContainerRollsOnceItsLoadingIsReleasedOnPostgres(t *testing.T) {
	f := newReworkFixture(t)
	f.conflictDay(t)
	f.w.booking("BK-2", "C-1", "EVER GLORY", "", "0130W", 1, f.hours(240))
	ok(t)(f.open("OM-2", "C-1", "BK-2"))
	before := f.visit(t, "CV-1")
	if _, err := f.roll(t, "roll-0", "CV-1", "OM-2", "rolled", 8); !errors.Is(err, api.ErrRejected) || !strings.Contains(err.Error(), "AcceptCarrierLoadingConflict") {
		t.Fatalf("not released: %v", err)
	}
	if got := f.visit(t, "CV-1"); got.Revision != before.Revision || got.MovementID != "OM-1" {
		t.Fatalf("a refused roll wrote: %+v", got)
	}
	ok(t)(f.accept("acc-1", before.Revision, "still at the CFS", 8))
	ok(t)(f.roll(t, "roll-1", "CV-1", "OM-2", "shut out", 9))
	if got := f.visit(t, "CV-1"); got.MovementID != "OM-2" || len(got.Releases) != 1 || got.Releases[0].MovementID != "OM-1" {
		t.Fatalf("rolled: %+v", got)
	}
	ok(t)(f.carrierFact("load-om2", "OM-2", f.get(t, "OM-2").Revision, api.CarrierLoaded, "CSQU3054383", "", "LD-20", 4, 10))
	same := func(when string) {
		t.Helper()
		if one, two, r := f.released(t, "OM-1"), f.released(t, "OM-2"), f.visit(t, "CV-1").Releases; one != "1" || two != "" || len(r) != 1 || r[0].MovementID != "OM-1" {
			t.Fatalf("%s: released on OM-1 %q, on OM-2 %q, by %+v", when, one, two, r)
		}
	}
	same("as written")
	// as the version before wrote it: the row names no movement, and the visit has rolled since
	conn := f.migrator(t)
	if conn != nil {
		tx, err := conn.Begin(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		for _, sql := range []string{`SET LOCAL session_replication_role = replica`, `UPDATE cargo_sea.carrier_conflict_release SET movement_id = NULL WHERE tenant_id = '` + f.tenant + `'`} {
			if _, err = tx.Exec(context.Background(), sql); err != nil {
				t.Fatal(err)
			}
		}
		if err = tx.Commit(context.Background()); err != nil {
			t.Fatal(err)
		}
		same("written before V2.202")
	} else {
		t.Log("IDP_CARGO_MIGRATOR_DSN is not set: a release written before V2.202 is not tried here")
	}
	ok(t)(f.accept("acc-2", f.visit(t, "CV-1").Revision, "not loaded there either", 11))
	if one, two, r := f.released(t, "OM-1"), f.released(t, "OM-2"), f.visit(t, "CV-1").Releases; one != "1" || two != "1" || len(r) != 2 ||
		r[0].MovementID != "OM-2" || r[1].MovementID != "OM-1" || r[0].FactNo != 1 || r[1].PHYSeal != r[0].PHYSeal || !r[1].PHYSealedAt.Equal(r[0].PHYSealedAt) { // the latest first
		t.Fatalf("released on both: %q, %q, %+v", one, two, r)
	}
}

// What the database adds: a writer that names no movement has it filled in, a release names its visit's movement, and
// one report is released once against one seal on it.
func TestTheDatabaseKeepsAReleaseToItsMovementOnPostgres(t *testing.T) {
	f := newReworkFixture(t)
	f.day(t)
	ok(t)(f.carrierFact("load-fact", "OM-1", f.get(t, "OM-1").Revision, api.CarrierLoaded, "CSQU3054383", "", "LD-9", 4, 4))
	named := func(no int, movement string) string {
		s := strings.Replace(rawRelease("CV-1", no, 1), "(tenant_id,", "(movement_id,tenant_id,", 1)
		return strings.Replace(s, "VALUES (", "VALUES ('"+movement+"',", 1)
	}
	if err := f.rawTx(t, named(1, "OM-9"), stepVisit("CV-1")); sqlState(err) != "23514" || !strings.Contains(refusal(err), "names the movement its visit is in") {
		t.Fatalf("another movement: %v (%s)", err, refusal(err))
	}
	if err := f.rawTx(t, rawRelease("CV-1", 1, 1), stepVisit("CV-1")); err != nil {
		t.Fatalf("no movement named: %v", err)
	}
	if r := f.visit(t, "CV-1").Releases; len(r) != 1 || r[0].MovementID != "OM-1" {
		t.Fatalf("filled in: %+v", r)
	}
	if err := f.rawTx(t, named(2, "OM-1"), stepVisit("CV-1")); sqlState(err) != "23505" || !strings.Contains(refusal(err), "carrier_conflict_release_once") {
		t.Fatalf("the same report against the same seal twice: %v", err)
	}
}

// The movement of a release written before V2.202, by the visit's rolls (the review of V2.202, L2, L5): several rolls, one
// of them back, and a release of the same business time as a roll, told apart by the time of entry. Beside such a row the
// key sees no second release of the same report against the same seal; the check at commit does (L1).
func TestTheMovementOfAReleaseWrittenBeforeOnPostgres(t *testing.T) {
	ctx := context.Background()
	f := newReworkFixture(t)
	f.day(t)
	ok(t)(f.carrierFact("load-fact", "OM-1", f.get(t, "OM-1").Revision, api.CarrierLoaded, "CSQU3054383", "", "LD-9", 4, 4))
	conn := f.migrator(t)
	if conn == nil {
		t.Skip("IDP_CARGO_MIGRATOR_DSN is not set")
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	exec := func(sql string) {
		t.Helper()
		if _, err := tx.Exec(ctx, sql, f.tenant); err != nil {
			t.Fatal(err)
		}
	}
	at := func(hour, entered int) string {
		return fmt.Sprintf("timestamptz '2026-01-01T00:00:00Z' + interval '%d hours', timestamptz '2026-01-01T00:00:00Z' + interval '%d minutes'", hour, entered)
	}
	if _, err = tx.Exec(ctx, `SET LOCAL session_replication_role = replica`); err != nil {
		t.Fatal(err)
	}
	// OM-1 to OM-2 at 10, back at 20, to OM-3 at 30, and to where the visit is (OM-1) at 40; entered by clocks that disagree
	for i, r := range [][3]any{{"OM-1", "OM-2", at(10, 100)}, {"OM-2", "OM-1", at(20, 50)}, {"OM-1", "OM-3", at(30, 300)}, {"OM-3", "OM-1", at(40, 400)}} {
		exec(fmt.Sprintf(`INSERT INTO cargo_sea.container_visit_roll (tenant_id,visit_id,roll_no,from_movement_id,to_movement_id,reason,recorded_by,recorded_at,entered_at)
            VALUES ($1,'CV-1',%d,'%s','%s','rolled','x',%s)`, i+1, r[0], r[1], r[2]))
	}
	want := map[int]string{}
	for i, r := range []struct {
		when string
		want string
	}{{at(5, 200), "OM-1"}, {at(15, 10), "OM-2"}, {at(25, 60), "OM-1"}, {at(30, 299), "OM-1"}, {at(30, 301), "OM-3"}, {at(45, 1), "OM-1"}} {
		want[i+1] = r.want
		exec(fmt.Sprintf(`INSERT INTO cargo_sea.carrier_conflict_release (tenant_id,visit_id,release_no,fact_no,phy_seal,phy_sealed_at,reason,recorded_by,recorded_at,entered_at)
            VALUES ($1,'CV-1',%d,%d,'S2',now(),'checked','x',%s)`, i+1, i+1, r.when))
	}
	rows, err := tx.Query(ctx, `SELECT r.release_no, r.movement_id IS NULL, cargo_sea.release_movement(r) FROM cargo_sea.carrier_conflict_release r WHERE r.tenant_id=$1`, f.tenant)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for rows.Next() {
		var no int
		var unnamed bool
		var movement string
		if err = rows.Scan(&no, &unnamed, &movement); err != nil {
			t.Fatal(err)
		}
		if seen++; !unnamed || movement != want[no] {
			t.Errorf("release %d: of %s, want %s (names none: %v)", no, movement, want[no], unnamed)
		}
	}
	if rows.Err() != nil || seen != len(want) {
		t.Fatalf("%d releases read: %v", seen, rows.Err())
	}
	if err = tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	// a release of before, and the same report and seal again
	if err = f.rawTx(t, rawRelease("CV-1", 1, 1), stepVisit("CV-1")); err != nil {
		t.Fatal(err)
	}
	if tx, err = conn.Begin(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `SET LOCAL session_replication_role = replica`); err != nil {
		t.Fatal(err)
	}
	exec(`UPDATE cargo_sea.carrier_conflict_release SET movement_id = NULL WHERE tenant_id = $1`)
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err = f.rawTx(t, rawRelease("CV-1", 2, 1), stepVisit("CV-1")); sqlState(err) != "23514" || !strings.Contains(refusal(err), "released once against a seal") {
		t.Fatalf("the same report against the same seal, beside a row of before: %v (%s)", err, refusal(err))
	}
	if err = f.rawTx(t, rawRelease("CV-1", 2, 1, "seal='S3'"), stepVisit("CV-1")); err != nil {
		t.Fatalf("against another seal: %v", err)
	}
}

// Facts finalized before V2.202 state the date of a report released since (the review of V2.202, M2): the movement is
// FINAL, and the true loading, later than that date, reopens it. The database's checks at commit agree.
func TestATrueLoadingReopensFactsDatedByAReleasedReportOnPostgres(t *testing.T) {
	ctx := context.Background()
	f := newReworkFixture(t)
	f.day(t)
	ok(t)(f.carrierFact("load-fact", "OM-1", f.get(t, "OM-1").Revision, api.CarrierLoaded, "CSQU3054383", "", "LD-9", 4, 4))
	ok(t)(f.finalize("fin-1", 5))
	conn := f.migrator(t)
	if conn == nil {
		t.Skip("IDP_CARGO_MIGRATOR_DSN is not set")
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err = tx.Exec(ctx, `SET LOCAL session_replication_role = replica`); err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, rawRelease("CV-1", 1, 1), f.tenant); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if m, facts := f.get(t, "OM-1"), f.facts(t, "OM-1"); m.State != api.StateFinal || f.released(t, "OM-1") != "1" || !facts.Containers[0].OnBoardAt.Equal(f.hours(4)) {
		t.Fatalf("as the version before left it: %s, %+v", m.State, facts)
	}
	ok(t)(f.carrierFact("load-true", "OM-1", f.get(t, "OM-1").Revision, api.CarrierLoaded, "CSQU3054383", "", "LD-10", 10, 10))
	if m := f.get(t, "OM-1"); m.State != api.StateOpen {
		t.Fatalf("the true loading leaves the movement %s", m.State)
	}
	ok(t)(f.finalize("fin-2", 11))
	if facts := f.facts(t, "OM-1"); facts.Version != 2 || !facts.OnBoardAt.Equal(f.hours(10)) || !facts.Containers[0].OnBoardAt.Equal(f.hours(10)) {
		t.Fatalf("published again: %+v", facts)
	}
}
