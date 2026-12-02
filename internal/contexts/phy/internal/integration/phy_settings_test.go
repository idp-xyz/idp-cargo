//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/phy/api"
)

// PHY's settings (V2.120, migration 000011): the tolerances of its weighing checks, proposed, approved by another
// person when they loosen, by version; receiving reads the tolerances in force.

func bp(n int64) *int64 { return &n }

func (f *fixture) proposeSettings(id, by string, entries ...api.PhySettingEntry) (api.PhySettingsReceipt, error) {
	return f.module.ProposePhySettingsChange(context.Background(), api.ProposePhySettingsChange{CommandID: "propose-" + id, TenantID: f.tenant, ActorID: by,
		ChangeID: id, Entries: entries, Reason: "the warehouse's scales"})
}

func weightTolerance(n int64) api.PhySettingEntry {
	return api.PhySettingEntry{ScopeKind: "TENANT", Key: "phy.P1", Value: "PERCENT", Param: bp(n)}
}

// receiveWeighed receives a house's 6 cartons as a lot, weighs it, screens it and completes the receipt, and answers
// whether a weight variance was recorded.
func (f *fixture) receiveWeighed(t *testing.T, lot, shipment string, weight int64, at time.Time) bool {
	t.Helper()
	ctx := context.Background()
	ok(t, 1)(f.module.ReceiveCargo(ctx, f.receive("rcv-"+lot, lot, shipment, 0, 6, api.ConditionGood, at)))
	ok(t, 2)(f.module.RecordCargoMeasurement(ctx, api.RecordCargoMeasurement{CommandID: "measure-" + lot, TenantID: f.tenant, ActorID: "ops-1", LotID: lot,
		ExpectedRevision: 1, GrossWeight: kgm(weight), Method: api.MethodScale, Evidence: evidence("measure-"+lot, at), OccurredAt: at}))
	ok(t, 3)(f.module.RecordScreeningResult(ctx, api.RecordScreeningResult{CommandID: "screen-" + lot, TenantID: f.tenant, ActorID: "ops-1", LotID: lot,
		ExpectedRevision: 2, Outcome: api.ScreeningPassed, Screener: "PVG security station", Method: "XRAY", Reference: "SC-" + lot,
		Evidence: api.Evidence{Source: "PVG-SECURITY", Reference: "SC-" + lot, OccurredAt: at}, OccurredAt: at}))
	ok(t, 4)(f.module.CompleteReceipt(ctx, api.CompleteReceipt{CommandID: "complete-" + lot, TenantID: f.tenant, ActorID: "ops-1", LotID: lot,
		ExpectedRevision: 3, OccurredAt: at.Add(time.Minute)}))
	open, err := f.module.ListOpenDiscrepancies(ctx, api.ListOpenDiscrepancies{TenantID: f.tenant, ShipmentID: shipment})
	if err != nil {
		t.Fatal(err)
	}
	return slices.ContainsFunc(open, func(d api.OpenDiscrepancy) bool { return d.LotID == lot && d.Kind == "WEIGHT_VARIANCE" })
}

func TestPhySettingsAndReceivingOnPostgres(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.create(t, "C-1")
	for i, shipment := range []string{"SH-1", "SH-2", "SH-3"} {
		if _, err := f.module.AttachHouse(ctx, f.attach(fmt.Sprint("attach-", i), "C-1", shipment, 0)); err != nil {
			t.Fatal(err)
		}
		f.ful.allocate(shipment, "C-1")
	}
	at := f.at.Add(3 * time.Hour)
	// the defaults: 312 kg against the plan's 300 kg is 4%, within 5%
	if f.receiveWeighed(t, "L-1", "SH-1", 312, at) {
		t.Fatal("4% is a variance under the default 5%")
	}
	settings, err := f.module.GetPhySettings(ctx, api.GetPhySettings{TenantID: f.tenant})
	if err != nil || settings.Version != 0 || len(settings.Items) != 4 || *settings.Items[0].Param != 500 || !settings.Items[0].Default {
		t.Fatalf("the defaults: %+v %v", settings, err)
	}
	// 3% tightens: approved on the spot, version 1; the same command again answers its receipt
	tight, err := f.proposeSettings("TIGHT", "sup", weightTolerance(300))
	if err != nil || tight.SettingsVersion != 1 || tight.NewRevision != 2 || tight.ChangeID != "TIGHT" {
		t.Fatalf("a tightening: %+v %v", tight, err)
	}
	if replay, err := f.proposeSettings("TIGHT", "sup", weightTolerance(300)); err != nil || replay != tight {
		t.Fatalf("replay: %+v %v", replay, err)
	}
	if _, err = f.proposeSettings("TIGHT", "sup", weightTolerance(200)); !errors.Is(err, api.ErrIdempotencyConflict) {
		t.Fatalf("another payload under the same command: %v", err)
	}
	if f.receiveWeighed(t, "L-2", "SH-2", 312, at) == false {
		t.Fatal("4% is no variance under 3%")
	}
	// 8% loosens: it waits for another person, its proposer may not approve it
	loose, err := f.proposeSettings("LOOSE", "sup", weightTolerance(800))
	if err != nil || loose.SettingsVersion != 0 || loose.NewRevision != 1 {
		t.Fatalf("a loosening: %+v %v", loose, err)
	}
	approve := func(command, by string) (api.PhySettingsReceipt, error) {
		return f.module.ApprovePhySettingsChange(ctx, api.ApprovePhySettingsChange{CommandID: command, TenantID: f.tenant, ActorID: by, ChangeID: "LOOSE"})
	}
	if _, err = approve("approve-own", "sup"); !errors.Is(err, api.ErrRejected) || !strings.Contains(err.Error(), "SETTINGS_SAME_ACTOR") {
		t.Fatalf("the proposer approves: %v", err)
	}
	if r, err := approve("approve", "admin"); err != nil || r.SettingsVersion != 2 {
		t.Fatalf("approve: %+v %v", r, err)
	}
	if f.receiveWeighed(t, "L-3", "SH-3", 312, at) {
		t.Fatal("4% is a variance under 8%")
	}
	settings, err = f.module.GetPhySettings(ctx, api.GetPhySettings{TenantID: f.tenant})
	if err != nil || settings.Version != 2 || *settings.Items[0].Param != 800 || settings.Items[0].Default || settings.Items[0].ChangeID != "LOOSE" {
		t.Fatalf("in force: %+v %v", settings, err)
	}
	changes, err := f.module.ListPhySettingsChanges(ctx, api.ListPhySettingsChanges{TenantID: f.tenant})
	if err != nil || len(changes) != 2 || changes[0].Status != api.SettingsInForce || !changes[1].Loosening || changes[1].ApprovedBy != "admin" ||
		*changes[1].Entries[0].Param != 800 {
		t.Fatalf("the changes: %+v %v", changes, err)
	}
	// a legal entity is no scope of PHY's; a figure out of range is refused
	for name, e := range map[string]api.PhySettingEntry{
		"a legal entity":  {ScopeKind: "LEGAL_ENTITY", ScopeID: "LE", Key: "phy.P1", Value: "EXACT"},
		"above 100%":      weightTolerance(10_001),
		"a floor of 0 kg": {ScopeKind: "TENANT", Key: "phy.P4", Value: "KILOGRAMS", Param: bp(0)},
	} {
		if _, err = f.proposeSettings("BAD-"+strings.ReplaceAll(name, " ", "-"), "sup", e); !errors.Is(err, api.ErrRejected) {
			t.Errorf("%s: %v", name, err)
		}
	}
	catalogue, err := f.module.GetPhySettingsCatalogue(ctx, api.GetPhySettingsCatalogue{TenantID: f.tenant})
	if err != nil || len(catalogue.Items) != 4 || *catalogue.Items[2].DefaultParam != 200 || catalogue.Items[3].Values[1].ParamUnit != "kilograms" {
		t.Fatalf("the catalogue: %+v %v", catalogue, err)
	}
}

// What the database refuses past PHY's commands on the application role, each by its constraint.
func TestPhySettingsDatabaseRules(t *testing.T) {
	f := newFixture(t)
	if _, err := f.proposeSettings("T1", "sup", weightTolerance(300)); err != nil { // tightening, version 1
		t.Fatal(err)
	}
	if _, err := f.proposeSettings("L1", "sup", weightTolerance(900)); err != nil { // loosening, waits
		t.Fatal(err)
	}
	run := func(stmts ...string) error {
		return f.within(t, func(ctx context.Context, e bentopg.Executor) error {
			for _, s := range stmts {
				var args []any
				if strings.Contains(s, "$1") {
					args = append(args, f.tenant)
				}
				if _, err := e.Exec(ctx, s, args...); err != nil {
					return err
				}
			}
			return nil
		})
	}
	refused := func(err error) string {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			return strings.TrimSpace(pgErr.Code + " " + pgErr.ConstraintName)
		}
		return ""
	}
	change := func(id string, loosening bool) string {
		return fmt.Sprintf(`INSERT INTO cargo_phy.settings_change (tenant_id,change_id,reason,proposed_by,proposed_at,effective_at,loosening)
          VALUES ($1,'%s','a reason','sup',now(),now(),%v)`, id, loosening)
	}
	entry := func(id string, no int, kind, key, value, param string) string {
		return fmt.Sprintf(`INSERT INTO cargo_phy.settings_change_entry (tenant_id,change_id,entry_no,scope_kind,scope_id,item_key,value_id,param)
          VALUES ($1,'%s',%d,'%s','','%s','%s',%s)`, id, no, kind, key, value, param)
	}
	// an automatic approval is at its proposal; another person's now
	approval := func(id, by string, auto bool) string {
		at := "now()"
		if auto {
			at = "proposed_at"
		}
		return fmt.Sprintf(`INSERT INTO cargo_phy.settings_approval (tenant_id,change_id,proposed_by,proposed_at,effective_at,loosening,approved_by,approved_at,
            version_no,in_force_at,auto)
          SELECT tenant_id,change_id,proposed_by,proposed_at,effective_at,loosening,'%s',%s,
            (SELECT coalesce(max(version_no),0)+1 FROM cargo_phy.settings_approval WHERE tenant_id=$1),greatest(effective_at,%s),%v
          FROM cargo_phy.settings_change WHERE tenant_id=$1 AND change_id='%s'`, by, at, at, auto, id)
	}
	for name, tc := range map[string]struct {
		stmts []string
		want  string
	}{
		"a legal entity's entry":                {[]string{change("R1", false), entry("R1", 1, "LEGAL_ENTITY", "phy.P1", "EXACT", "NULL")}, "23514 settings_entry_scope"},
		"a value the item does not have":        {[]string{change("R1", false), entry("R1", 1, "TENANT", "phy.P1", "KILOGRAMS", "NULL")}, "23514 settings_entry_value_known"},
		"an item of SEA's":                      {[]string{change("R1", false), entry("R1", 1, "TENANT", "sea.S1", "WITH_REASON", "NULL")}, "23514 settings_entry_value_known"},
		"a figure on EXACT":                     {[]string{change("R1", false), entry("R1", 1, "TENANT", "phy.P1", "EXACT", "100")}, "23514 settings_entry_param"},
		"PERCENT without its figure":            {[]string{change("R1", false), entry("R1", 1, "TENANT", "phy.P1", "PERCENT", "NULL")}, "23514 settings_entry_param"},
		"a percentage above 100%":               {[]string{change("R1", true), entry("R1", 1, "TENANT", "phy.P2", "PERCENT", "10001")}, "23514 settings_entry_param"},
		"a figure of 0":                         {[]string{change("R1", false), entry("R1", 1, "TENANT", "phy.P3", "PERCENT", "0")}, "23514 settings_entry_param"},
		"a floor above 1,000 kg":                {[]string{change("R1", true), entry("R1", 1, "TENANT", "phy.P4", "KILOGRAMS", "1001")}, "23514 settings_entry_param"},
		"a raise stored as not loosening":       {[]string{change("R1", false), entry("R1", 1, "TENANT", "phy.P1", "PERCENT", "400")}, "23514 settings_change_loosening_flag"},
		"a raise of the default, not loosening": {[]string{change("R1", false), entry("R1", 1, "TENANT", "phy.P3", "PERCENT", "201")}, "23514 settings_change_loosening_flag"},
		"a lowering stored as loosening":        {[]string{change("R1", true), entry("R1", 1, "TENANT", "phy.P1", "PERCENT", "200")}, "23514 settings_change_loosening_flag"},
		"EXACT stored as loosening":             {[]string{change("R1", true), entry("R1", 1, "TENANT", "phy.P2", "EXACT", "NULL")}, "23514 settings_change_loosening_flag"},
		"an automatic approval of a raise": {[]string{change("R1", false), entry("R1", 1, "TENANT", "phy.P4", "KILOGRAMS", "6"), approval("R1", "sup", true)},
			"23514 settings_approval_loosening"},
		"an approval by the proposer":           {[]string{approval("L1", "sup", false)}, "23514 settings_approval_other_actor"},
		"an entry written after its change set": {[]string{entry("L1", 2, "TENANT", "phy.P2", "EXACT", "NULL")}, "23514 settings_entry_with_change"},
		"a change set without entries":          {[]string{change("R1", false)}, "23514 settings_change_entries"},
		"a version skipped": {[]string{change("R1", false), entry("R1", 1, "TENANT", "phy.P2", "EXACT", "NULL"),
			strings.Replace(approval("R1", "sup", true), "(SELECT coalesce(max(version_no),0)+1 FROM cargo_phy.settings_approval WHERE tenant_id=$1)", "9", 1)},
			"23514 settings_versions_consistent"},
		// the checks are not escaped by writing the entries after a deferred check was run early (the review of V2.120)
		"an entry after the change set's approval": {[]string{change("R1", false), entry("R1", 1, "TENANT", "phy.P2", "EXACT", "NULL"),
			approval("R1", "sup", true), entry("R1", 2, "TENANT", "phy.P1", "PERCENT", "10000")}, "23514 settings_entry_before_approval"},
		"the flag checked early, then the approval before the entry": {[]string{"SET CONSTRAINTS cargo_phy.settings_change_loosening_flag IMMEDIATE", change("R1", false),
			approval("R1", "sup", true), entry("R1", 1, "TENANT", "phy.P1", "PERCENT", "10000")}, "23514 settings_entry_before_approval"},
		"the flag checked early, then a loosening entry": {[]string{"SET CONSTRAINTS cargo_phy.settings_change_loosening_flag IMMEDIATE", change("R1", false),
			entry("R1", 1, "TENANT", "phy.P1", "PERCENT", "10000")}, "23514 settings_change_loosening_flag"},
		"the numbering checked early, then a gap": {[]string{change("R1", false), entry("R1", 1, "TENANT", "phy.P2", "EXACT", "NULL"),
			"SET CONSTRAINTS cargo_phy.settings_change_entries IMMEDIATE", entry("R1", 3, "TENANT", "phy.P3", "EXACT", "NULL")}, "23514 settings_change_entries"},
		"a receipt of a consolidation with a settings version": {[]string{`INSERT INTO cargo_phy.command_receipt (tenant_id,command_id,request_sha256,result_type,result_id,
            result_revision,result_consolidation_id,result_settings_version) VALUES ($1,'x',repeat('a',64),'Consolidation','C-1',1,'C-1',3)`},
			"23514 command_receipt_settings_of_settings"},
		"another tenant's change set": {[]string{`INSERT INTO cargo_phy.settings_change (tenant_id,change_id,reason,proposed_by,proposed_at,effective_at,loosening)
          VALUES ($1 || '-other','X','r','sup',now(),now(),false)`}, "42501"},
	} {
		got := refused(run(tc.stmts...))
		if got != tc.want && !(tc.want == "42501" && strings.HasPrefix(got, "42501")) {
			t.Errorf("%s: refused as %q, want %q", name, got, tc.want)
		}
	}
	// written as PHY writes it: a lowering of the floor with its automatic approval, and another person's approval of L1
	if err := run(change("OK1", false), entry("OK1", 1, "TENANT", "phy.P4", "KILOGRAMS", "4"), approval("OK1", "sup", true)); err != nil {
		t.Errorf("a tightening written as PHY writes it: %v", err)
	}
	if err := run(approval("L1", "admin", false)); err != nil {
		t.Errorf("another person's approval: %v", err)
	}
	for _, table := range []string{"settings_change", "settings_change_entry", "settings_approval", "settings_cancellation"} {
		for _, stmt := range []string{`UPDATE cargo_phy.` + table + ` SET tenant_id = tenant_id WHERE tenant_id = $1`, `DELETE FROM cargo_phy.` + table + ` WHERE tenant_id = $1`} {
			if got := refused(run(stmt)); !strings.HasPrefix(got, "23001") && !strings.HasPrefix(got, "42501") {
				t.Errorf("%s: refused as %q", stmt, got)
			}
		}
		var enabled, forced bool
		if err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
			return e.QueryRow(ctx, `SELECT c.relrowsecurity, c.relforcerowsecurity FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
                WHERE n.nspname = 'cargo_phy' AND c.relname = $1`, table).Scan(&enabled, &forced)
		}); err != nil || !enabled || !forced {
			t.Errorf("%s: row security enabled %v, forced %v, %v", table, enabled, forced, err)
		}
	}
	got, err := f.module.GetPhySettings(context.Background(), api.GetPhySettings{TenantID: f.tenant})
	if err != nil || got.Version != 3 || *got.Items[0].Param != 900 || *got.Items[3].Param != 4 {
		t.Fatalf("what the accepted writes put in force: %+v %v", got, err)
	}
}
