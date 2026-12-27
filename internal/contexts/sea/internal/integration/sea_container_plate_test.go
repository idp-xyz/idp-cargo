//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/sea/api"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

func (f *fixture) correctPlate(t *testing.T, command string, tare, maxGross int64, hours int) (api.Receipt, error) {
	t.Helper()
	return f.module.CorrectContainerPlate(context.Background(), api.CorrectContainerPlate{CommandID: command, TenantID: f.tenant, ActorID: "ops-2", VisitID: "CV-1",
		ExpectedRevision: f.visit(t, "CV-1").Revision, TareKg: tare, MaxGrossKg: maxGross, PlateSource: api.PlateCSC, Reason: "the plate was misread: " + command,
		OccurredAt: f.hours(hours)})
}

func (f *fixture) assertMass(t *testing.T, command string, kgm int64, hours int) (api.Receipt, error) {
	t.Helper()
	return f.module.AssertVgm(context.Background(), api.AssertVgm{CommandID: command, TenantID: f.tenant, ActorID: "ops-1", VisitID: "CV-1",
		ExpectedRevision: f.visit(t, "CV-1").Revision, Mass: kernel.Quantity{Unit: "KGM", Amount: kgm}, Method: api.VgmMethod1, ResponsiblePartyID: "LE",
		ResponsiblePartyRevision: 1, DeterminedAt: f.hours(hours), Signatory: "Ada Lovelace", OccurredAt: f.hours(hours)})
}

func (f *fixture) pendingOf(t *testing.T, movement string) string {
	t.Helper()
	items, err := f.module.GetPendingItems(context.Background(), api.GetPendingItems{TenantID: f.tenant, MovementID: movement})
	if err != nil {
		t.Fatal(err)
	}
	return pendingKinds(items)
}

// A container's plate is corrected with a reason (V2.198): a VGM is held against the plate as it is now; one that fits
// leaves a FINAL movement FINAL, one that does not returns it to OPEN with a pending item, until another VGM or another
// correction settles it. The published facts of before stay as they were published.
func TestAContainersPlateIsCorrectedOnPostgres(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.publishOwnFacts(t) // 2200 kg on a plate of 2200/30480

	first, err := f.correctPlate(t, "plate-1", 2150, 30000, 5)
	if err != nil || first.VisitID != "CV-1" || first.NewRevision != 5 {
		t.Fatalf("corrected: %+v %v", first, err)
	}
	if again, err := f.module.CorrectContainerPlate(ctx, api.CorrectContainerPlate{CommandID: "plate-1", TenantID: f.tenant, ActorID: "ops-2", VisitID: "CV-1",
		ExpectedRevision: 4, TareKg: 2150, MaxGrossKg: 30000, PlateSource: api.PlateCSC, Reason: "the plate was misread: plate-1", OccurredAt: f.hours(5)}); err != nil || again != first {
		t.Fatalf("replayed: %+v %v", again, err)
	}
	v := f.visit(t, "CV-1")
	if v.TareKg != 2150 || v.MaxGrossKg != 30000 || len(v.PlateCorrections) != 1 || v.Status != api.VisitVGM || len(v.Assertions) != 1 {
		t.Fatalf("read back: %+v", v)
	}
	if c := v.PlateCorrections[0]; c.CorrectionNo != 1 || c.FromTareKg != 2200 || c.FromMaxGrossKg != 30480 || c.FromSource != api.PlateCSC || c.ToTareKg != 2150 ||
		c.ToMaxGrossKg != 30000 || c.RecordedBy != "ops-2" || !c.RecordedAt.Equal(f.hours(5)) || !strings.Contains(c.Reason, "misread") {
		t.Fatalf("the correction: %+v", c)
	}
	if m := f.get(t, "OM-1"); m.State != api.StateFinal {
		t.Fatalf("a plate the VGM fits reopened the movement: %s", m.State)
	}
	types := strings.Join(f.outboxTypes(t), ",")
	if !strings.Contains(types, "ContainerPlateCorrected.v1") {
		t.Fatalf("events: %s", types)
	}
	for name, tc := range map[string]struct{ tare, max int64 }{
		"the plate recorded already":    {2150, 30000},
		"a tare over the maximum gross": {30000, 2150},
		"no maximum gross":              {2150, 0},
	} {
		if _, err := f.correctPlate(t, "refused "+name, tc.tare, tc.max, 6); !errors.Is(err, api.ErrRejected) {
			t.Errorf("%s: %v", name, err)
		}
	}

	// the right plate's tare is over the mass stated: the movement reopens and says so
	if _, err = f.correctPlate(t, "plate-2", 2300, 30480, 6); err != nil {
		t.Fatal(err)
	}
	m := f.get(t, "OM-1")
	facts, err := f.module.GetOceanDocFacts(ctx, api.GetOceanDocFacts{TenantID: f.tenant, MovementID: "OM-1", Version: 1})
	if err != nil || m.State != api.StateOpen || facts.Status != api.DocFactsSuperseded || f.pendingOf(t, "OM-1") != "VGM_OUTSIDE_PLATE" {
		t.Fatalf("the VGM outside the plate: movement %s, facts %s, pending %s, %v", m.State, facts.Status, f.pendingOf(t, "OM-1"), err)
	}
	finalize := func(command string, hours int) error {
		_, err := f.module.FinalizeOceanDocFacts(ctx, api.FinalizeOceanDocFacts{CommandID: command, TenantID: f.tenant, ActorID: "ops-1", MovementID: "OM-1",
			ExpectedRevision: f.get(t, "OM-1").Revision, OccurredAt: f.hours(hours)})
		return err
	}
	if err = finalize("fin-refused", 7); !errors.Is(err, api.ErrRejected) || !strings.Contains(err.Error(), "2200 kg is below the tare of 2300 kg") {
		t.Fatalf("finalized with a VGM below the tare: %v", err)
	}
	if _, err = f.assertMass(t, "vgm-low", 2299, 7); !errors.Is(err, api.ErrRejected) || !strings.Contains(err.Error(), "SEA_VGM_OUTSIDE_PLATE") {
		t.Fatalf("a VGM below the corrected tare: %v", err)
	}
	if _, err = f.assertMass(t, "vgm-high", 30481, 7); !errors.Is(err, api.ErrRejected) || !strings.Contains(err.Error(), "over the maximum gross of 30480 kg") {
		t.Fatalf("a VGM over the maximum gross: %v", err)
	}
	if _, err = f.assertMass(t, "vgm-2", 30480, 7); err != nil {
		t.Fatalf("a VGM equal to the maximum gross: %v", err)
	}
	if got := f.pendingOf(t, "OM-1"); got != "" {
		t.Fatalf("pending: %s", got)
	}
	if err = finalize("fin-2", 8); err != nil {
		t.Fatalf("finalized again: %v", err)
	}
	if v = f.visit(t, "CV-1"); len(v.PlateCorrections) != 2 || v.PlateCorrections[0].CorrectionNo != 2 || v.Assertions[1].MassGrams != 2_200_000 {
		t.Fatalf("read back: %+v", v)
	}
}

// A plate corrected of a container on board (V2.198), by its own event or by the carrier's report alone: its VGM is stated
// no more, so the movement stays FINAL and the item only warns. At the terminal and not loaded, the movement reopens.
func TestThePlateOfAContainerOnBoardLeavesTheMovementFinalOnPostgres(t *testing.T) {
	for name, tc := range map[string]struct {
		load           func(*fixture) (api.Receipt, error) // nil: gated in only
		status, state  string
		pending, words string
	}{
		"gated in":        {nil, api.VisitGatedIn, api.StateOpen, "VGM_OUTSIDE_PLATE", "taken back out of the terminal"},
		"its own loading": {func(f *fixture) (api.Receipt, error) { return f.containerFact(t, api.EventLoaded, "LD-1", 7) }, api.VisitLoaded, api.StateFinal, "LOADED_VGM_OUTSIDE_PLATE (warning)", "tell the carrier"},
		"the carrier's report by its number": {func(f *fixture) (api.Receipt, error) {
			return f.carrierFact("load-fact", "OM-1", f.get(t, "OM-1").Revision, api.CarrierLoaded, "CSQU3054383", "", "LD-9", 7, 7)
		}, api.VisitGatedIn, api.StateFinal, "LOADED_VGM_OUTSIDE_PLATE (warning)", "tell the carrier"},
		"the carrier's report by the master bill": {func(f *fixture) (api.Receipt, error) {
			return f.carrierFact("load-fact", "OM-1", f.get(t, "OM-1").Revision, api.CarrierLoaded, "", "MAEU123456789", "LD-9", 7, 7)
		}, api.VisitGatedIn, api.StateFinal, "LOADED_VGM_OUTSIDE_PLATE (warning)", "tell the carrier"},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			f := newFixture(t)
			f.publishOwnFacts(t) // 2200 kg on a plate of 2200/30480
			if _, err := f.containerFact(t, api.EventGateIn, "GIN-1", 6); err != nil {
				t.Fatal(err)
			}
			finalize := func(command string, hours int) {
				t.Helper()
				if _, err := f.module.FinalizeOceanDocFacts(ctx, api.FinalizeOceanDocFacts{CommandID: command, TenantID: f.tenant, ActorID: "ops-1", MovementID: "OM-1",
					ExpectedRevision: f.get(t, "OM-1").Revision, OccurredAt: f.hours(hours)}); err != nil {
					t.Fatal(err)
				}
			}
			if tc.load != nil { // the on-board date returns the movement to OPEN: published again
				if _, err := tc.load(f); err != nil {
					t.Fatal(err)
				}
				finalize("fin-loaded", 8)
			}
			if _, err := f.correctPlate(t, "plate", 2300, 30480, 9); err != nil {
				t.Fatal(err)
			}
			items, err := f.module.GetPendingItems(ctx, api.GetPendingItems{TenantID: f.tenant, MovementID: "OM-1"})
			if err != nil || pendingKinds(items) != tc.pending || !strings.Contains(items[0].Message, tc.words) {
				t.Fatalf("pending: %+v %v", items, err)
			}
			if m, v := f.get(t, "OM-1"), f.visit(t, "CV-1"); m.State != tc.state || v.Status != tc.status || v.TareKg != 2300 {
				t.Fatalf("movement %s, visit %s, tare %d", m.State, v.Status, v.TareKg)
			}
		})
	}
}

// containerFact records an event of the container CV-1 at the port of loading.
func (f *fixture) containerFact(t *testing.T, kind, reference string, hours int) (api.Receipt, error) {
	t.Helper()
	return f.module.RecordContainerEvent(context.Background(), api.RecordContainerEvent{CommandID: "event-" + reference, TenantID: f.tenant, ActorID: "ops-1", VisitID: "CV-1",
		ExpectedRevision: f.visit(t, "CV-1").Revision, Kind: kind, Location: unlocode("CNSHG"), HappenedAt: f.hours(hours), Source: "terminal", Reference: reference,
		OccurredAt: f.hours(hours)})
}

// The database's rules of a corrected plate (sea/000017), each by a raw write on the application role.
func TestTheDatabaseKeepsTheRulesOfAPlateCorrectionOnPostgres(t *testing.T) {
	f := newFixture(t)
	f.stuffOwnContainer(t)
	run := func(sql ...string) error {
		return f.within(t, func(ctx context.Context, e bentopg.Executor) error {
			for _, s := range sql {
				if _, err := e.Exec(ctx, s, f.tenant); err != nil {
					return err
				}
			}
			return nil
		})
	}
	correction := func(no int, from, to string) string {
		return fmt.Sprintf(`INSERT INTO cargo_sea.container_plate_correction (tenant_id,visit_id,correction_no,from_tare_kg,from_max_gross_kg,from_source,
          to_tare_kg,to_max_gross_kg,to_source,after_assertion,reason,recorded_by,recorded_at,entered_at) VALUES ($1,'CV-1',%d,%s,%s,77,'misread','x',now(),now())`, no, from, to)
	}
	plate := func(set string) string {
		return `UPDATE cargo_sea.container_visit SET ` + set + `, revision=revision+1 WHERE tenant_id=$1 AND visit_id='CV-1'`
	}
	vgm := func(version int, grams int64) string {
		return fmt.Sprintf(`WITH v AS (UPDATE cargo_sea.container_visit SET revision=revision+1 WHERE tenant_id=$1 AND visit_id='CV-1' RETURNING visit_id),
          a AS (INSERT INTO cargo_sea.vgm_assertion (tenant_id,visit_id,version,mass_grams,method,responsible_party_id,responsible_party_revision,
            determined_at,submitted_at,recorded_by,recorded_at,entered_at)
            SELECT $1,visit_id,%[1]d,%[2]d,'METHOD_1','LE',1,'%[3]s','%[3]s','x','%[3]s',now() FROM v RETURNING visit_id, version)
          INSERT INTO cargo_sea.vgm_signatory (tenant_id,visit_id,version,name) SELECT $1,visit_id,version,'Pat' FROM a`, version, grams, f.hours(5).Format("2006-01-02T15:04:05Z07:00"))
	}
	const was, right = `2200,30480,'CSC_PLATE'`, `2300,32500,'CSC_PLATE'`
	const set = `tare_kg=2300, max_gross_kg=32500, plate_source='CSC_PLATE'`
	const carriers = `2200,30480,'CARRIER'` // the same weights, from another source
	for name, tc := range map[string]struct {
		sql        []string
		state, say string
	}{
		"a plate changed without its correction":        {[]string{plate(set)}, "23001", "its plate changes only with its correction"},
		"another plate than the correction gives":       {[]string{correction(1, was, right), plate(`tare_kg=2301, max_gross_kg=32500, plate_source='CSC_PLATE'`)}, "23001", "its plate changes only with its correction"},
		"a plate and the status at once":                {[]string{correction(1, was, right), plate(set + `, status='GATED_IN'`)}, "23001", ""},
		"a correction without the change":               {[]string{correction(1, was, right)}, "23514", "container_plate_correction_applied"},
		"a correction from another plate":               {[]string{correction(1, `2100,30480,'CSC_PLATE'`, right)}, "23514", "container_plate_correction_next"},
		"a correction that is not the next":             {[]string{correction(2, was, right)}, "23514", "container_plate_correction_next"},
		"a correction that changes nothing":             {[]string{correction(1, was, was)}, "23514", "container_plate_correction_changes"},
		"a tare over the maximum gross":                 {[]string{correction(1, was, `32500,2300,'CSC_PLATE'`)}, "23514", "container_plate_correction_to"},
		"a source the plate does not have":              {[]string{correction(1, was, `2300,32500,'GUESS'`)}, "23514", "container_plate_correction_to"},
		"a VGM over the maximum gross":                  {[]string{vgm(2, 30_480_001)}, "23514", "over the maximum gross"},
		"a VGM a gram below the tare, never correct ":   {[]string{vgm(2, 2_199_999)}, "23514", "not below the tare"},
		"one below the tare, then a correction":         {[]string{vgm(2, 2_199_999), correction(1, was, carriers), plate(`plate_source='CARRIER'`)}, "23514", "below the tare of the container's plate"},
		"a correction, then one below the tare":         {[]string{correction(1, was, carriers), plate(`plate_source='CARRIER'`), vgm(2, 2_199_999)}, "23514", "not below the tare"},
		"one over the maximum gross, then a correction": {[]string{vgm(2, 30_480_001), correction(1, was, carriers), plate(`plate_source='CARRIER'`)}, "23514", "over the maximum gross"},
	} {
		err := run(tc.sql...)
		if sqlState(err) != tc.state || (tc.say != "" && !strings.Contains(refusal(err), tc.say) && !strings.Contains(err.Error(), tc.say)) {
			t.Errorf("%s: %v (state %s, %s), want %s %s", name, err, sqlState(err), refusal(err), tc.state, tc.say)
		}
	}
	// written right, the plate changes; the 2200 kg stated before stays, and the database sets how many there were
	if err := run(correction(1, was, right), plate(set)); err != nil {
		t.Fatalf("a correction with its plate: %v", err)
	}
	var after int
	if err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
		return e.QueryRow(ctx, `SELECT after_assertion FROM cargo_sea.container_plate_correction WHERE tenant_id=$1`, f.tenant).Scan(&after)
	}); err != nil || after != 1 {
		t.Fatalf("assertions before the correction: %d %v", after, err)
	}
	// later ones are held against the corrected plate, at once and at every later write
	if err := run(vgm(2, 2_299_999)); sqlState(err) != "23514" || !strings.Contains(err.Error(), "not below the tare") {
		t.Fatalf("a later VGM below the corrected tare: %v", err)
	}
	if err := run(vgm(2, 32_500_000)); err != nil {
		t.Fatalf("a VGM equal to the corrected maximum gross: %v", err)
	}
	if v := f.visit(t, "CV-1"); v.TareKg != 2300 || len(v.PlateCorrections) != 1 || len(v.Assertions) != 2 {
		t.Fatalf("read back: %+v", v)
	}
	for name, sql := range map[string]string{
		"changed": `UPDATE cargo_sea.container_plate_correction SET reason='other' WHERE tenant_id=$1`,
		"deleted": `DELETE FROM cargo_sea.container_plate_correction WHERE tenant_id=$1`,
	} {
		if err := run(sql); sqlState(err) != "42501" {
			t.Errorf("a correction %s: %v", name, err)
		}
	}
	if migrator := f.migrator(t); migrator != nil {
		if _, err := migrator.Exec(context.Background(), `UPDATE cargo_sea.container_plate_correction SET reason='other' WHERE tenant_id=$1`, f.tenant); sqlState(err) != "23001" {
			t.Errorf("a correction changed by the migrator: %v", err)
		}
	}
}
