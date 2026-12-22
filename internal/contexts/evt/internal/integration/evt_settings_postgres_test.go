//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/evt/api"
)

// EVT's settings (V2.145, migration 000003): the leads, tolerances and handling limits of the time checks, none preset,
// proposed, approved by another person when they loosen, by version; a case opened takes the handling limit in force.

func minutes(n int64) *int64 { return &n }

func (f *fixture) proposeSettings(id, by string, entries ...api.EvtSettingEntry) (api.EvtSettingsReceipt, error) {
	return f.module.ProposeEvtSettingsChange(context.Background(), api.ProposeEvtSettingsChange{CommandID: "propose-" + id, TenantID: f.tenant, ActorID: by,
		ChangeID: id, Entries: entries, Reason: "the operators' agreed timings"})
}

func setting(key, value string, n int64) api.EvtSettingEntry {
	e := api.EvtSettingEntry{ScopeKind: "TENANT", Key: key, Value: value}
	if n > 0 {
		e.Param = minutes(n)
	}
	return e
}

func TestEvtSettingsAndHandlingLimitsOnPostgres(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	settings, err := f.module.GetEvtSettings(ctx, api.GetEvtSettings{TenantID: f.tenant})
	if err != nil || settings.Version != 0 || len(settings.Items) != 31 {
		t.Fatalf("the defaults: %+v %v", settings, err)
	}
	for _, it := range settings.Items { // nothing preset: every item is "not set"
		if !it.Default || it.Param != nil || (it.Value != api.SettingNotChecked && it.Value != api.SettingNone) {
			t.Errorf("preset: %+v", it)
		}
	}
	// a limit set, a lead set: tightenings, approved on the spot; the same command again answers its receipt
	tight, err := f.proposeSettings("TIGHT", "sup", setting(api.SettingLimitOffload, api.SettingWithin, 1), setting(api.SettingLeadVGM, api.SettingAhead, 120))
	if err != nil || tight.SettingsVersion != 1 || tight.NewRevision != 2 || tight.ChangeID != "TIGHT" {
		t.Fatalf("a tightening: %+v %v", tight, err)
	}
	if replay, err := f.proposeSettings("TIGHT", "sup", setting(api.SettingLimitOffload, api.SettingWithin, 1), setting(api.SettingLeadVGM, api.SettingAhead, 120)); err != nil || replay != tight {
		t.Fatalf("replay: %+v %v", replay, err)
	}
	if _, err = f.proposeSettings("TIGHT", "sup", setting(api.SettingLimitOffload, api.SettingWithin, 2)); !errors.Is(err, api.ErrIdempotencyConflict) {
		t.Fatalf("another payload under the same command: %v", err)
	}
	// a shorter lead warns later: it loosens and waits for another person
	shorter, err := f.proposeSettings("SHORTER", "sup", setting(api.SettingLeadVGM, api.SettingAhead, 60))
	if err != nil || shorter.SettingsVersion != 0 || shorter.NewRevision != 1 {
		t.Fatalf("a shorter lead: %+v %v", shorter, err)
	}
	// a longer lead warns earlier: approved on the spot
	if longer, err := f.proposeSettings("LONGER", "sup", setting(api.SettingLeadVGM, api.SettingAhead, 180)); err != nil || longer.SettingsVersion != 2 {
		t.Fatalf("a longer lead: %+v %v", longer, err)
	}
	approve := func(command, by, change string) (api.EvtSettingsReceipt, error) {
		return f.module.ApproveEvtSettingsChange(ctx, api.ApproveEvtSettingsChange{CommandID: command, TenantID: f.tenant, ActorID: by, ChangeID: change})
	}
	if _, err = approve("approve-own", "sup", "SHORTER"); !errors.Is(err, api.ErrRejected) || !strings.Contains(err.Error(), "SETTINGS_SAME_ACTOR") {
		t.Fatalf("the proposer approves: %v", err)
	}
	if _, err = f.module.RefuseEvtSettingsChange(ctx, api.RefuseEvtSettingsChange{CommandID: "refuse", TenantID: f.tenant, ActorID: "admin", ChangeID: "SHORTER",
		Reason: "an hour is too short to send the VGM"}); err != nil {
		t.Fatalf("refused: %v", err)
	}
	changes, err := f.module.ListEvtSettingsChanges(ctx, api.ListEvtSettingsChanges{TenantID: f.tenant})
	if err != nil || len(changes) != 3 || changes[1].Status != api.SettingsRefused || !changes[1].Loosening || changes[2].Loosening {
		t.Fatalf("the changes: %+v %v", changes, err)
	}
	// out of range, not a scope of EVT's, a value of another item
	for name, e := range map[string]api.EvtSettingEntry{
		"a legal entity":           {ScopeKind: "LEGAL_ENTITY", ScopeID: "LE", Key: api.SettingLimitOffload, Value: api.SettingNone},
		"thirty days and a minute": setting(api.SettingLimitOffload, api.SettingWithin, 43_201),
		"a lead of no time":        {ScopeKind: "TENANT", Key: api.SettingLeadVGM, Value: api.SettingAhead, Param: minutes(0)},
		"a lead on a tolerance":    setting(api.SettingOverdueAirDeparted, api.SettingAhead, 60),
	} {
		if _, err = f.proposeSettings("BAD-"+strings.ReplaceAll(name, " ", "-"), "sup", e); !errors.Is(err, api.ErrRejected) {
			t.Errorf("%s: %v", name, err)
		}
	}
	catalogue, err := f.module.GetEvtSettingsCatalogue(ctx, api.GetEvtSettingsCatalogue{TenantID: f.tenant})
	if err != nil || len(catalogue.Items) != 31 || catalogue.Items[0].Default != api.SettingNotChecked || catalogue.Items[0].Values[0].ParamUnit != "minutes" ||
		catalogue.Items[0].Values[0].ParamMax != 43_200 || catalogue.Items[0].DefaultParam != nil {
		t.Fatalf("the catalogue: %+v %v", catalogue, err)
	}

	// an offload case opened now takes the one minute in force: due a minute after its opening; a reconciliation two
	// minutes on marks it once, and a conflict case (no limit set for its kind) is not marked
	now := time.Now().UTC().Truncate(time.Microsecond)
	reconcile := func(at time.Time, triggers ...api.Trigger) api.Reconciled {
		t.Helper()
		out, err := f.module.ReconcileCases(ctx, api.ReconcileCases{TenantID: f.tenant, ActorID: "platform", ScopeKind: api.SubjectConsolidation, ScopeID: "C-1",
			Triggers: triggers, OccurredAt: at})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	offload := api.Trigger{Key: "PHY:X-1:1", Kind: api.CaseOffload, Severity: api.SeverityHigh, Role: "ops", SubjectKind: api.SubjectConsolidation, SubjectID: "C-1",
		ConsolidationID: "C-1", Why: "the airline carried 8 of 10 pieces", Where: "PHY", Since: now, Active: true}
	conflict := api.Trigger{Key: "EVT:CONSOLIDATION:C-1:DEPARTED:on MU587", Kind: api.CaseEvidenceConflict, Severity: api.SeverityLow, Role: "ops",
		SubjectKind: api.SubjectConsolidation, SubjectID: "C-1", ConsolidationID: "C-1", Why: "two departures", Where: "EVT", Since: now, Active: true}
	opened := reconcile(now, offload, conflict)
	if len(opened.Opened) != 2 {
		t.Fatalf("opened: %+v", opened)
	}
	k := f.caseOf(t, opened.Opened[0])
	if k.Kind != api.CaseOffload {
		k = f.caseOf(t, opened.Opened[1])
	}
	if k.DueAt == nil || !k.DueAt.Equal(now.Add(time.Minute)) || k.DuePassed {
		t.Fatalf("due a minute after its opening: %+v", k)
	}
	if out := reconcile(now.Add(30*time.Second), offload, conflict); len(out.Due) != 0 {
		t.Fatalf("marked before it is due: %+v", out)
	}
	out := reconcile(now.Add(2*time.Minute), offload, conflict)
	if fmt.Sprint(out.Due) != fmt.Sprint([]string{k.CaseID}) {
		t.Fatalf("marked when due: %+v", out)
	}
	if k = f.caseOf(t, k.CaseID); !k.DuePassed || k.Events[len(k.Events)-1].Kind != api.EventDuePassed || !k.Events[len(k.Events)-1].At.Equal(now.Add(time.Minute)) {
		t.Fatalf("its mark, at its due time: %+v", k)
	}
	if out := reconcile(now.Add(3*time.Minute), offload, conflict); len(out.Due) != 0 {
		t.Fatalf("marked twice: %+v", out)
	}
	// the limit changed later changes no open case
	if _, err := f.proposeSettings("LIMIT-10", "sup", setting(api.SettingLimitOffload, api.SettingWithin, 10)); err != nil {
		t.Fatal(err)
	}
	if again := f.caseOf(t, k.CaseID); !again.DueAt.Equal(*k.DueAt) {
		t.Fatalf("an open case's due time moved: %+v", again)
	}
}

// What the database refuses of EVT's settings past EVT's commands, on the application role, each by its constraint.
func TestEvtSettingsDatabaseRules(t *testing.T) {
	f := newFixture(t)
	if _, err := f.proposeSettings("T1", "sup", setting(api.SettingLeadVGM, api.SettingAhead, 120), setting(api.SettingLimitOffload, api.SettingWithin, 300)); err != nil {
		t.Fatal(err) // tightenings, version 1
	}
	if _, err := f.proposeSettings("L1", "sup", setting(api.SettingLimitOffload, api.SettingWithin, 600)); err != nil { // loosening, waits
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
		return fmt.Sprintf(`INSERT INTO cargo_evt.settings_change (tenant_id,change_id,reason,proposed_by,proposed_at,effective_at,loosening)
          VALUES ($1,'%s','a reason','sup',now(),now(),%v)`, id, loosening)
	}
	entry := func(id string, no int, kind, key, value, param string) string {
		return fmt.Sprintf(`INSERT INTO cargo_evt.settings_change_entry (tenant_id,change_id,entry_no,scope_kind,scope_id,item_key,value_id,param)
          VALUES ($1,'%s',%d,'%s','','%s','%s',%s)`, id, no, kind, key, value, param)
	}
	approval := func(id, by string, auto bool) string {
		at := "now()"
		if auto {
			at = "proposed_at"
		}
		return fmt.Sprintf(`INSERT INTO cargo_evt.settings_approval (tenant_id,change_id,proposed_by,proposed_at,effective_at,loosening,approved_by,approved_at,
            version_no,in_force_at,auto)
          SELECT tenant_id,change_id,proposed_by,proposed_at,effective_at,loosening,'%s',%s,
            (SELECT coalesce(max(version_no),0)+1 FROM cargo_evt.settings_approval WHERE tenant_id=$1),greatest(effective_at,%s),%v
          FROM cargo_evt.settings_change WHERE tenant_id=$1 AND change_id='%s'`, by, at, at, auto, id)
	}
	const vgm, limit, departed = api.SettingLeadVGM, api.SettingLimitOffload, api.SettingOverdueAirDeparted
	for name, tc := range map[string]struct {
		stmts []string
		want  string
	}{
		"a legal entity's entry":                 {[]string{change("R1", false), entry("R1", 1, "LEGAL_ENTITY", limit, "NONE", "NULL")}, "23514 settings_entry_scope"},
		"a value the item does not have":         {[]string{change("R1", false), entry("R1", 1, "TENANT", limit, "AHEAD", "NULL")}, "23514 settings_entry_value_known"},
		"an item of PHY's":                       {[]string{change("R1", false), entry("R1", 1, "TENANT", "phy.P1", "EXACT", "NULL")}, "23514 settings_entry_value_known"},
		"a figure on NONE":                       {[]string{change("R1", true), entry("R1", 1, "TENANT", limit, "NONE", "100")}, "23514 settings_entry_param"},
		"WITHIN without its figure":              {[]string{change("R1", false), entry("R1", 1, "TENANT", limit, "WITHIN", "NULL")}, "23514 settings_entry_param"},
		"thirty days and a minute":               {[]string{change("R1", true), entry("R1", 1, "TENANT", limit, "WITHIN", "43201")}, "23514 settings_entry_param"},
		"a lead of no time":                      {[]string{change("R1", true), entry("R1", 1, "TENANT", vgm, "AHEAD", "0")}, "23514 settings_entry_param"},
		"a shorter lead stored as not loosening": {[]string{change("R1", false), entry("R1", 1, "TENANT", vgm, "AHEAD", "60")}, "23514 settings_change_loosening_flag"},
		"a longer lead stored as loosening":      {[]string{change("R1", true), entry("R1", 1, "TENANT", vgm, "AHEAD", "240")}, "23514 settings_change_loosening_flag"},
		"a longer limit stored as not loosening": {[]string{change("R1", false), entry("R1", 1, "TENANT", limit, "WITHIN", "400")}, "23514 settings_change_loosening_flag"},
		"a shorter limit stored as loosening":    {[]string{change("R1", true), entry("R1", 1, "TENANT", limit, "WITHIN", "200")}, "23514 settings_change_loosening_flag"},
		"only when missed, stored as not loosening": {[]string{change("R1", false), entry("R1", 1, "TENANT", vgm, "WHEN_MISSED", "NULL")},
			"23514 settings_change_loosening_flag"},
		"a check begun, stored as loosening": {[]string{change("R1", true), entry("R1", 1, "TENANT", departed, "AFTER", "60")}, "23514 settings_change_loosening_flag"},
		"an automatic approval of a shorter lead": {[]string{change("R1", false), entry("R1", 1, "TENANT", vgm, "AHEAD", "30"), approval("R1", "sup", true)},
			"23514 settings_approval_loosening"},
		"an approval by the proposer":           {[]string{approval("L1", "sup", false)}, "23514 settings_approval_other_actor"},
		"an entry written after its change set": {[]string{entry("L1", 2, "TENANT", departed, "AFTER", "60")}, "23514 settings_entry_with_change"},
		"a change set without entries":          {[]string{change("R1", false)}, "23514 settings_change_entries"},
		"a version skipped": {[]string{change("R1", false), entry("R1", 1, "TENANT", departed, "AFTER", "60"),
			strings.Replace(approval("R1", "sup", true), "(SELECT coalesce(max(version_no),0)+1 FROM cargo_evt.settings_approval WHERE tenant_id=$1)", "9", 1)},
			"23514 settings_versions_consistent"},
		"an entry after the change set's approval": {[]string{change("R1", false), entry("R1", 1, "TENANT", departed, "AFTER", "60"),
			approval("R1", "sup", true), entry("R1", 2, "TENANT", limit, "NONE", "NULL")}, "23514 settings_entry_before_approval"},
		"the flag checked early, then a loosening entry": {[]string{"SET CONSTRAINTS cargo_evt.settings_change_loosening_flag IMMEDIATE", change("R1", false),
			entry("R1", 1, "TENANT", limit, "NONE", "NULL")}, "23514 settings_change_loosening_flag"},
		"the numbering checked early, then a gap": {[]string{change("R1", false), entry("R1", 1, "TENANT", departed, "AFTER", "60"),
			"SET CONSTRAINTS cargo_evt.settings_change_entries IMMEDIATE", entry("R1", 3, "TENANT", limit, "WITHIN", "100")}, "23514 settings_change_entries"},
		"a cancellation of a change set in force": {[]string{`INSERT INTO cargo_evt.settings_cancellation (tenant_id,change_id,cancelled_by,cancelled_at,reason)
            VALUES ($1,'T1','sup',now(),'too late')`}, "23514 settings_cancellation_in_force"},
		// V2.153's items (evt/000006): the air limit has no WHEN_MISSED; a limit begun tightens; their figures
		"the air limit only once missed": {[]string{change("R1", false), entry("R1", 1, "TENANT", api.SettingHouseManifestAirLimit, "WHEN_MISSED", "NULL")},
			"23514 settings_entry_value_known"},
		"an air limit begun, stored as loosening": {[]string{change("R1", true), entry("R1", 1, "TENANT", api.SettingHouseManifestAirLimit, "AHEAD", "240")},
			"23514 settings_change_loosening_flag"},
		"a house manifest lead of no time": {[]string{change("R1", true), entry("R1", 1, "TENANT", api.SettingLeadHouseManifest, "AHEAD", "0")},
			"23514 settings_entry_param"},
		"a return case's limit without its figure": {[]string{change("R1", false), entry("R1", 1, "TENANT", api.SettingLimitManifestReturned, "WITHIN", "NULL")},
			"23514 settings_entry_param"},
		// the rules phy/000011 had no raw test of, in EVT's copy (the review of V2.145, L1)
		"an item twice in one change set": {[]string{change("R1", false), entry("R1", 1, "TENANT", departed, "AFTER", "60"), entry("R1", 2, "TENANT", departed, "AFTER", "30")},
			"23505 settings_entry_once"},
		"a proposal an hour ahead of the database's clock": {[]string{strings.Replace(change("R1", false), "now(),now()", "now() + interval '1 hour',now() + interval '1 hour'", 1),
			entry("R1", 1, "TENANT", departed, "AFTER", "60")}, "23514 settings_time_window"},
		"a proposal before the tenant's latest": {[]string{strings.Replace(change("R1", false), "now(),now()", "now() - interval '50 seconds',now()", 1),
			entry("R1", 1, "TENANT", departed, "AFTER", "60")}, "23514 settings_time_monotone"},
		"an effective time before the proposal": {[]string{strings.Replace(change("R1", false), "now(),now()", "now(),now() - interval '1 hour'", 1)},
			"23514 settings_change_effective"},
		"an effective time a year and two days on": {[]string{strings.Replace(change("R1", false), "now(),now()", "now(),now() + interval '368 days'", 1)},
			"23514 settings_change_effective_limit"},
		"an automatic approval written after its change set": {[]string{approval("L1", "sup", true)}, "23514 settings_approval_with_change"},
		"an approval of a cancelled change set": {[]string{`INSERT INTO cargo_evt.settings_cancellation (tenant_id,change_id,cancelled_by,cancelled_at,reason)
            VALUES ($1,'L1','sup',now(),'not needed')`, approval("L1", "admin", false)}, "23514 settings_approval_cancelled"},
		"a refusal of an approved change set": {[]string{`INSERT INTO cargo_evt.settings_cancellation (tenant_id,change_id,cancelled_by,cancelled_at,reason,kind,cancelled_role)
            VALUES ($1,'T1','admin',now(),'no','REFUSED','APPROVER')`}, "23514 settings_refusal_approved"},
		"a refusal by a configurer": {[]string{`INSERT INTO cargo_evt.settings_cancellation (tenant_id,change_id,cancelled_by,cancelled_at,reason,kind,cancelled_role)
            VALUES ($1,'L1','sup',now(),'no','REFUSED','CONFIGURER')`}, "23514 settings_refusal_by_approver"},
		"a cancellation before the proposal": {[]string{`INSERT INTO cargo_evt.settings_cancellation (tenant_id,change_id,cancelled_by,cancelled_at,reason)
            VALUES ($1,'L1','sup',now() - interval '1 day','too early')`}, "23514 settings_cancellation_after_proposal"},
		"an approval before the proposal": {[]string{strings.Replace(approval("L1", "admin", false), "'admin',now(),", "'admin',now() - interval '1 day',", 1)},
			"23514 settings_approval_after_proposal"},
		"another tenant's change set": {[]string{`INSERT INTO cargo_evt.settings_change (tenant_id,change_id,reason,proposed_by,proposed_at,effective_at,loosening)
          VALUES ($1 || '-other','X','r','sup',now(),now(),false)`}, "42501"},
	} {
		got := refused(run(tc.stmts...))
		if got != tc.want && !(tc.want == "42501" && strings.HasPrefix(got, "42501")) {
			t.Errorf("%s: refused as %q, want %q", name, got, tc.want)
		}
	}
	// written as EVT writes it: a longer lead with its automatic approval, and another person's approval of L1
	if err := run(change("OK1", false), entry("OK1", 1, "TENANT", vgm, "AHEAD", "180"), approval("OK1", "sup", true)); err != nil {
		t.Errorf("a tightening written as EVT writes it: %v", err)
	}
	if err := run(approval("L1", "admin", false)); err != nil {
		t.Errorf("another person's approval: %v", err)
	}
	for _, table := range []string{"settings_change", "settings_change_entry", "settings_approval", "settings_cancellation"} {
		for _, stmt := range []string{`UPDATE cargo_evt.` + table + ` SET tenant_id = tenant_id WHERE tenant_id = $1`, `DELETE FROM cargo_evt.` + table + ` WHERE tenant_id = $1`} {
			if got := refused(run(stmt)); !strings.HasPrefix(got, "23001") && !strings.HasPrefix(got, "42501") {
				t.Errorf("%s: refused as %q", stmt, got)
			}
		}
		var enabled, forced bool
		if err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
			return e.QueryRow(ctx, `SELECT c.relrowsecurity, c.relforcerowsecurity FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
                WHERE n.nspname = 'cargo_evt' AND c.relname = $1`, table).Scan(&enabled, &forced)
		}); err != nil || !enabled || !forced {
			t.Errorf("%s: row security enabled %v, forced %v, %v", table, enabled, forced, err)
		}
	}
	got, err := f.module.GetEvtSettings(context.Background(), api.GetEvtSettings{TenantID: f.tenant})
	byKey := map[string]api.EvtSetting{}
	for _, it := range got.Items {
		byKey[it.Key] = it
	}
	if err != nil || got.Version != 3 || *byKey[vgm].Param != 180 || *byKey[limit].Param != 600 {
		t.Fatalf("what the accepted writes put in force: %+v %v", got, err)
	}
}
