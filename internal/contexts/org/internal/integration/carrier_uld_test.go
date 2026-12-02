//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	orgmodule "go.idp.xyz/idp-cargo/internal/contexts/org"
	"go.idp.xyz/idp-cargo/internal/contexts/org/api"
	org "go.idp.xyz/idp-cargo/internal/contexts/org/internal/domain"
	scope "go.idp.xyz/idp-cargo/internal/foundation/bento"
)

var pmcFigures = []api.ULDFigure{{Figure: "MAX_GROSS_KG", Scope: "MAIN_DECK", Value: 6804}, {Figure: "MAX_GROSS_KG", Scope: "LOWER_DECK", Value: 5035},
	{Figure: "TARE_KG", Scope: "ANY", Value: 120}, {Figure: "HEIGHT_MM", Scope: "CONTOUR_Q7", Value: 2997}}

// uldWorld is a tenant with an airline (an active party with its IATA designator) and a party that is not one.
func uldWorld(t *testing.T) (*orgmodule.Module, *bentopg.DB, string) {
	t.Helper()
	db, _ := testDB(t)
	tenant := org.TenantID("cargo-uld-" + uniqueSuffix())
	seed(t, db, tenant, "air-mu")
	seed(t, db, tenant, "shipper")
	module, err := orgmodule.New(db, testAuthorizer{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = module.RecordPartyIdentifier(context.Background(), api.RecordPartyIdentifier{CommandID: "iata", TenantID: string(tenant),
		ActorID: "test-clerk", PartyID: "air-mu", ExpectedRevision: 1, Type: api.IdentifierIATAAirline, Country: "ZZ", Value: "MU",
		EvidenceRef: "IATA airline coding directory"}); err != nil {
		t.Fatal(err)
	}
	return module, db, string(tenant)
}

func TestCarrierULDSpecThroughModule(t *testing.T) {
	ctx := context.Background()
	module, _, tenant := uldWorld(t)
	propose := api.ProposeCarrierULDSpec{CommandID: "p-1", TenantID: tenant, ActorID: "test-clerk", PartyID: "air-mu", ULDType: "PMC",
		Figures: pmcFigures, EvidenceRef: "MU ULD manual rev 12, p. 4"}
	receipt, err := module.ProposeCarrierULDSpec(ctx, propose)
	if err != nil || receipt.Version != 1 || receipt.NewRevision != 1 || receipt.ULDType != "PMC" {
		t.Fatalf("propose: %+v %v", receipt, err)
	}
	if replay, err := module.ProposeCarrierULDSpec(ctx, propose); err != nil || replay != receipt {
		t.Fatalf("replay: %+v %v", replay, err)
	}
	verify := api.VerifyCarrierULDSpec{CommandID: "v-1", TenantID: tenant, ActorID: "test-approved", PartyID: "air-mu", ULDType: "PMC", ExpectedRevision: 1, Version: 1}
	tampered, second, notAirline, own, stale, intruder, early := propose, propose, propose, verify, verify, verify, verify
	tampered.EvidenceRef = "another manual"
	second.CommandID, second.ExpectedRevision = "p-2", 1
	notAirline.CommandID, notAirline.PartyID = "p-3", "shipper"
	own.CommandID, own.ActorID = "v-own", "test-clerk"
	stale.CommandID, stale.ExpectedRevision = "v-stale", 0
	intruder.CommandID, intruder.ActorID = "v-intruder", "intruder"
	early.CommandID, early.Version = "v-early", 2
	for name, err := range map[string]error{
		"payload changed under the same command id": wantErr(module.ProposeCarrierULDSpec(ctx, tampered)),
		"a second version while one waits":          wantErr(module.ProposeCarrierULDSpec(ctx, second)),
		"a party that is not an airline":            wantErr(module.ProposeCarrierULDSpec(ctx, notAirline)),
		"the proposer verifies":                     wantErr(module.VerifyCarrierULDSpec(ctx, own)),
		"a stale revision":                          wantErr(module.VerifyCarrierULDSpec(ctx, stale)),
		"an actor without the permission":           wantErr(module.VerifyCarrierULDSpec(ctx, intruder)),
		"a version that does not wait":              wantErr(module.VerifyCarrierULDSpec(ctx, early)),
	} {
		want := map[string]error{"payload changed under the same command id": api.ErrIdempotencyConflict, "a second version while one waits": api.ErrConflict,
			"a party that is not an airline": api.ErrRejected, "the proposer verifies": api.ErrRejected, "a stale revision": api.ErrConflict,
			"an actor without the permission": api.ErrUnauthorized, "a version that does not wait": api.ErrConflict}[name]
		if !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", name, err, want)
		}
	}
	if receipt, err = module.VerifyCarrierULDSpec(ctx, verify); err != nil || receipt.NewRevision != 2 || receipt.Version != 1 {
		t.Fatalf("verify: %+v %v", receipt, err)
	}
	changed := append([]api.ULDFigure(nil), pmcFigures...)
	changed[0].Value = 6033
	if _, err = module.ProposeCarrierULDSpec(ctx, api.ProposeCarrierULDSpec{CommandID: "p-4", TenantID: tenant, ActorID: "test-approved", PartyID: "air-mu",
		ULDType: "PMC", ExpectedRevision: 2, Figures: changed, EvidenceRef: "MU notice 2026-12", Note: "B738F main deck"}); err != nil {
		t.Fatal(err)
	}
	if receipt, err = module.RejectCarrierULDSpec(ctx, api.RejectCarrierULDSpec{CommandID: "r-1", TenantID: tenant, ActorID: "test-clerk", PartyID: "air-mu",
		ULDType: "PMC", ExpectedRevision: 3, Version: 2, Reason: "the notice is for another aircraft"}); err != nil || receipt.NewRevision != 4 {
		t.Fatalf("reject: %+v %v", receipt, err)
	}
	spec, err := module.GetCarrierULDSpec(ctx, api.GetCarrierULDSpec{TenantID: tenant, PartyID: "air-mu", ULDType: "PMC"})
	if err != nil || spec.Revision != 4 || spec.InForce != 1 || spec.Pending != 0 || len(spec.Versions) != 2 || mainDeck(spec.Effective) != 6804 {
		t.Fatalf("get: %+v %v", spec, err)
	}
	if v := spec.Versions[1]; v.Decision != "REJECTED" || v.Reason == "" || v.DecidedBy != "test-clerk" || v.DecidedAt == nil || v.Note != "B738F main deck" ||
		v.ProposedBy != "test-approved" || len(v.Figures) != 4 {
		t.Fatalf("the rejected version: %+v", v)
	}
	if v := spec.Versions[0]; v.Decision != "VERIFIED" || v.Reason != "" || v.DecidedBy != "test-approved" || v.ProposedBy != "test-clerk" {
		t.Fatalf("the verified version: %+v", v)
	}
	list, err := module.ListCarrierULDSpecs(ctx, api.ListCarrierULDSpecs{TenantID: tenant, PartyID: "air-mu"})
	if err != nil || len(list) != 1 || list[0].ULDType != "PMC" {
		t.Fatalf("list: %+v %v", list, err)
	}
	if _, err = module.GetCarrierULDSpec(ctx, api.GetCarrierULDSpec{TenantID: tenant, PartyID: "air-mu", ULDType: "AKE"}); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("no data for AKE: %v", err)
	}
	if _, err = module.GetCarrierULDSpec(ctx, api.GetCarrierULDSpec{TenantID: tenant, PartyID: "air-mu", ULDType: "pmc"}); !errors.Is(err, api.ErrRejected) {
		t.Errorf("a type that is not one: %v", err)
	}
	if _, err = module.ListCarrierULDSpecs(ctx, api.ListCarrierULDSpecs{TenantID: tenant + "-other", PartyID: "air-mu"}); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("another tenant does not find the party: %v", err)
	}
	if _, err = module.ListCarrierULDSpecs(ctx, api.ListCarrierULDSpecs{TenantID: tenant, PartyID: "nobody"}); !errors.Is(err, api.ErrNotFound) {
		t.Errorf("a party that is not there: %v", err)
	}
	if list, err = module.ListCarrierULDSpecs(ctx, api.ListCarrierULDSpecs{TenantID: tenant, PartyID: "shipper"}); err != nil || len(list) != 0 {
		t.Errorf("a party with no data: %+v %v", list, err)
	}

	// a version proposed while the party was an airline is not verified once its designator is retired; it may be rejected
	if _, err = module.ProposeCarrierULDSpec(ctx, api.ProposeCarrierULDSpec{CommandID: "p-ake", TenantID: tenant, ActorID: "test-clerk", PartyID: "air-mu",
		ULDType: "AKE", Figures: []api.ULDFigure{{Figure: "TARE_KG", Scope: "ANY", Value: 70}}, EvidenceRef: "MU ULD manual, p. 2"}); err != nil {
		t.Fatal(err)
	}
	if _, err = module.RetirePartyIdentifier(ctx, api.RetirePartyIdentifier{CommandID: "retire", TenantID: string(tenant), ActorID: "test-clerk", PartyID: "air-mu",
		ExpectedRevision: 2, Type: api.IdentifierIATAAirline, Country: "ZZ", Reason: "recorded on the wrong party"}); err != nil {
		t.Fatal(err)
	}
	if _, err = module.VerifyCarrierULDSpec(ctx, api.VerifyCarrierULDSpec{CommandID: "v-ake", TenantID: tenant, ActorID: "test-approved", PartyID: "air-mu",
		ULDType: "AKE", ExpectedRevision: 1, Version: 1}); !errors.Is(err, api.ErrRejected) {
		t.Errorf("a verification once the designator is retired: %v", err)
	}
	if _, err = module.RejectCarrierULDSpec(ctx, api.RejectCarrierULDSpec{CommandID: "r-ake", TenantID: tenant, ActorID: "test-approved", PartyID: "air-mu",
		ULDType: "AKE", ExpectedRevision: 1, Version: 1, Reason: "not an airline"}); err != nil {
		t.Errorf("a rejection once the designator is retired: %v", err)
	}
}

func wantErr[T any](_ T, err error) error { return err }

// mainDeck is the main-deck maximum gross among figures (read back by figure and scope).
func mainDeck(figures []api.ULDFigure) int64 {
	for _, f := range figures {
		if f.Figure == "MAX_GROSS_KG" && f.Scope == "MAIN_DECK" {
			return f.Value
		}
	}
	return 0
}

// TestCarrierULDSpecFirstProposalsRace proposes the first version of one type eight times at once: one starts the
// data, the others find it started.
func TestCarrierULDSpecFirstProposalsRace(t *testing.T) {
	module, _, tenant := uldWorld(t)
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = module.ProposeCarrierULDSpec(context.Background(), api.ProposeCarrierULDSpec{CommandID: fmt.Sprintf("race-%d", i), TenantID: tenant,
				ActorID: "test-clerk", PartyID: "air-mu", ULDType: "AKE", Figures: []api.ULDFigure{{Figure: "TARE_KG", Scope: "ANY", Value: 70}},
				EvidenceRef: fmt.Sprintf("MU ULD manual, copy %d", i)})
		}()
	}
	wg.Wait()
	won := 0
	for _, err := range errs {
		switch {
		case err == nil:
			won++
		case !errors.Is(err, api.ErrConflict):
			t.Errorf("a losing proposal: %v", err)
		}
	}
	spec, err := module.GetCarrierULDSpec(context.Background(), api.GetCarrierULDSpec{TenantID: tenant, PartyID: "air-mu", ULDType: "AKE"})
	if won != 1 || err != nil || len(spec.Versions) != 1 || spec.Revision != 1 {
		t.Fatalf("%d won; %+v %v", won, spec, err)
	}

	// one command id sent at once for four types: one commits it, the others find it committed meanwhile
	types := []string{"PAG", "PLA", "PMC", "AKH"}
	for i, uld := range types {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = module.ProposeCarrierULDSpec(context.Background(), api.ProposeCarrierULDSpec{CommandID: "one-id", TenantID: tenant,
				ActorID: "test-clerk", PartyID: "air-mu", ULDType: uld, Figures: []api.ULDFigure{{Figure: "TARE_KG", Scope: "ANY", Value: 100}},
				EvidenceRef: "MU ULD manual"})
		}()
	}
	wg.Wait()
	won = 0
	for _, err := range errs[:len(types)] {
		switch {
		case err == nil:
			won++
		case !errors.Is(err, api.ErrConflict) && !errors.Is(err, api.ErrIdempotencyConflict):
			t.Errorf("a losing command: %v", err)
		}
	}
	list, err := module.ListCarrierULDSpecs(context.Background(), api.ListCarrierULDSpecs{TenantID: tenant, PartyID: "air-mu"})
	if won != 1 || err != nil || len(list) != 2 {
		t.Fatalf("one command id: %d won; %d types %v", won, len(list), err)
	}
}

// refused is how the database refused a write: its SQLSTATE and constraint, "" when it did not.
func refused(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return strings.TrimSpace(pgErr.Code + " " + pgErr.ConstraintName)
	}
	return ""
}

// refusedAs reports whether a refusal is one of want's alternatives ("|"): a state with its constraint, or a state alone.
func refusedAs(got, want string) bool {
	for _, w := range strings.Split(want, "|") {
		if got != "" && (got == w || !strings.Contains(w, " ") && strings.HasPrefix(got+" ", w+" ")) {
			return true
		}
	}
	return false
}

// TestCarrierULDSpecDatabaseRules writes past ORG on the application role.
func TestCarrierULDSpecDatabaseRules(t *testing.T) {
	ctx := context.Background()
	module, db, tenant := uldWorld(t)
	if _, err := module.ProposeCarrierULDSpec(ctx, api.ProposeCarrierULDSpec{CommandID: "p-1", TenantID: tenant, ActorID: "test-clerk", PartyID: "air-mu",
		ULDType: "PMC", Figures: pmcFigures, EvidenceRef: "MU ULD manual"}); err != nil {
		t.Fatal(err)
	}
	run := func(sqls ...string) error {
		return (scope.TenantTransactor{DB: db, Tenant: tenant}).WithinTransaction(ctx, func(txCtx context.Context) error {
			e, err := db.RequireExecutor(txCtx)
			if err != nil {
				return err
			}
			for _, sql := range sqls {
				if _, err = e.Exec(txCtx, sql, tenant); err != nil {
					return err
				}
			}
			return nil
		})
	}
	decision := func(by, decision, reason, at string) string {
		return `INSERT INTO cargo_org.carrier_uld_spec_decision (tenant_id,party_id,uld_type,version_no,proposed_by,proposed_at,decision,reason,decided_by,decided_at)
          SELECT tenant_id,party_id,uld_type,version_no,proposed_by,proposed_at,'` + decision + `',` + reason + `,'` + by + `',proposed_at + interval '` + at + `'
          FROM cargo_org.carrier_uld_spec_version WHERE tenant_id=$1 AND version_no=1`
	}
	version := func(no int) string {
		return fmt.Sprintf(`INSERT INTO cargo_org.carrier_uld_spec_version (tenant_id,party_id,uld_type,version_no,evidence_ref,proposed_by,proposed_at)
          VALUES ($1,'air-mu','PMC',%d,'manual','test-clerk',now())`, no)
	}
	figureOf := func(no int, figure, scope string, value int) string {
		return fmt.Sprintf(`INSERT INTO cargo_org.carrier_uld_spec_figure (tenant_id,party_id,uld_type,version_no,figure,scope,value)
          VALUES ($1,'air-mu','PMC',%d,'%s','%s',%d)`, no, figure, scope, value)
	}
	figure := func(figure, scope string, value int) string { return figureOf(1, figure, scope, value) }
	const up = `UPDATE cargo_org.carrier_uld_spec SET revision=revision+1 WHERE tenant_id=$1`
	rejected := decision("sup-1", "REJECTED", "'wrong page'", "1 hour")
	for name, tc := range map[string]struct {
		sqls []string
		want string // a state with its constraint, or a state alone; alternatives separated by |
	}{
		"the proposer decides":               {[]string{decision("test-clerk", "VERIFIED", "NULL", "1 hour")}, "23514 carrier_uld_spec_decider"},
		"a decision before its proposal":     {[]string{decision("sup-1", "VERIFIED", "NULL", "-1 hour")}, "23514 carrier_uld_spec_decider"},
		"a rejection without its reason":     {[]string{decision("sup-1", "REJECTED", "NULL", "1 hour")}, "23514 carrier_uld_spec_decision_reason"},
		"a verification with a reason":       {[]string{decision("sup-1", "VERIFIED", "'fine'", "1 hour")}, "23514 carrier_uld_spec_decision_reason"},
		"an unknown decision":                {[]string{decision("sup-1", "ACCEPTED", "NULL", "1 hour")}, "23514 carrier_uld_spec_decision_decision_check"},
		"a version while one waits":          {[]string{version(2), figureOf(2, "TARE_KG", "ANY", 100)}, "23514 carrier_uld_spec_version_pending"},
		"a version that skips":               {[]string{rejected, version(3), figureOf(3, "TARE_KG", "ANY", 100)}, "23514 carrier_uld_spec_version_next"},
		"a version without a figure":         {[]string{up, rejected, version(2)}, "23514 carrier_uld_spec_version_figures"},
		"a figure added to a version later":  {[]string{figure("VOLUME_CM3", "ANY", 100)}, "23514 carrier_uld_spec_figure_with_version"},
		"a figure added once it was decided": {[]string{up, rejected, figure("VOLUME_CM3", "ANY", 100)}, "23514 carrier_uld_spec_figure_with_version"},
		"a decision naming another proposer": {[]string{`INSERT INTO cargo_org.carrier_uld_spec_decision (tenant_id,party_id,uld_type,version_no,proposed_by,proposed_at,
          decision,decided_by,decided_at) SELECT tenant_id,party_id,uld_type,version_no,'sup-1',proposed_at,'VERIFIED','test-clerk',now()
          FROM cargo_org.carrier_uld_spec_version WHERE tenant_id=$1`}, "23503"},
		"a gross limit for a contour": {[]string{figure("MAX_GROSS_KG", "CONTOUR_Q7", 100)}, "23514 carrier_uld_spec_figure_scope"},
		"a tare for a deck":           {[]string{figure("TARE_KG", "MAIN_DECK", 100)}, "23514 carrier_uld_spec_figure_scope"},
		"an unknown figure":           {[]string{figure("MAX_CARGO_KG", "ANY", 100)}, "23514 carrier_uld_spec_figure_scope"},
		"a figure of 0":               {[]string{figure("VOLUME_CM3", "ANY", 0)}, "23514 carrier_uld_spec_figure_value_check"},
		"a padded document":           {[]string{up, rejected, strings.Replace(version(2), "'manual'", "' manual'", 1)}, "23514 carrier_uld_spec_version_evidence_ref_check"},
		"a type that is not one":      {[]string{`INSERT INTO cargo_org.carrier_uld_spec (tenant_id,party_id,uld_type,revision) VALUES ($1,'air-mu','XMC',1)`}, "23514 carrier_uld_spec_uld_type_check"},
		"a party of no one":           {[]string{`INSERT INTO cargo_org.carrier_uld_spec (tenant_id,party_id,uld_type,revision) VALUES ($1,'nobody','AKE',1)`}, "23503"},
		"another tenant's row":        {[]string{`INSERT INTO cargo_org.carrier_uld_spec (tenant_id,party_id,uld_type,revision) VALUES ($1 || '-x','air-mu','AKE',1)`}, "42501|23503"},
		"the revision moved back":     {[]string{`UPDATE cargo_org.carrier_uld_spec SET revision=0 WHERE tenant_id=$1`}, "23514|23001"},
		"the revision kept":           {[]string{`UPDATE cargo_org.carrier_uld_spec SET revision=revision WHERE tenant_id=$1`}, "23001"},
		"the type changed":            {[]string{`UPDATE cargo_org.carrier_uld_spec SET uld_type='PAG', revision=revision+1 WHERE tenant_id=$1`}, "42501|23001"},
		"a version changed":           {[]string{`UPDATE cargo_org.carrier_uld_spec_version SET evidence_ref='other' WHERE tenant_id=$1`}, "42501|23001"},
		"a figure deleted":            {[]string{`DELETE FROM cargo_org.carrier_uld_spec_figure WHERE tenant_id=$1`}, "42501|23001"},
		"the data deleted":            {[]string{`DELETE FROM cargo_org.carrier_uld_spec WHERE tenant_id=$1`}, "42501|23001"},
	} {
		if got := refused(run(tc.sqls...)); !refusedAs(got, tc.want) {
			t.Errorf("%s: refused as %q, want %q", name, got, tc.want)
		}
	}
	// what the database accepts: the revision moving up, a decision by another person, then the next version with its figure
	if err := run(up, rejected, version(2), figureOf(2, "TARE_KG", "ANY", 100)); err != nil {
		t.Fatalf("valid writes: %v", err)
	}
	spec, err := module.GetCarrierULDSpec(ctx, api.GetCarrierULDSpec{TenantID: tenant, PartyID: "air-mu", ULDType: "PMC"})
	if err != nil || spec.InForce != 0 || spec.Pending != 2 || len(spec.Effective) != 0 {
		t.Fatalf("read back: %+v %v", spec, err)
	}
}
