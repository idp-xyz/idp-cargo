//go:build integration

package bootstrap

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	comapi "go.idp.xyz/idp-cargo/internal/contexts/com/api"
	cusapi "go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	orgapi "go.idp.xyz/idp-cargo/internal/contexts/org/api"
	rateapi "go.idp.xyz/idp-cargo/internal/contexts/rate/api"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

func (allowAll) AuthorizeCustomsAction(context.Context, string, string, string, string) error {
	return nil
}

// 验收标准_阶段7_报关与舱单.md 六 V2.148 with the real ORG, RATE, COM, FUL and CUS: the broker role, the order's export
// customs arrangement, the filing capability by versions in force from the time recorded, the to-do of a shipment
// waiting for its case, a case filed by a broker (entrusted, documents) and one by the exporter, and each database rule
// written by hand.
func TestCustomsCasesV2148(t *testing.T) {
	ctx := context.Background()
	platform := openPlatform(t)
	orgModule, err := platform.ORG(allowAll{})
	if err != nil {
		t.Fatal(err)
	}
	rateModule, err := platform.RATE(orgModule, allowAll{}, marginFloor(2000))
	if err != nil {
		t.Fatal(err)
	}
	comModule, err := platform.COM(orgModule, rateModule, allowAll{})
	if err != nil {
		t.Fatal(err)
	}
	fulModule, _, err := platform.FULAndPHY(comModule, allowAll{}, allowAll{})
	if err != nil {
		t.Fatal(err)
	}
	sources, err := NewCUSSources(fulModule, comModule, orgModule, nil)
	if err != nil {
		t.Fatal(err)
	}
	cusModule, err := platform.CUS(sources, allowAll{})
	if err != nil {
		t.Fatal(err)
	}
	tenant := uniqueTenant("cargo-customs-")
	seedORG(t, platform, tenant, "party-a", "party-b", "party-c", "exporter", "broker-1", "broker-2", "not-broker")
	at := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Microsecond)
	contexts := slice{org: orgModule, rate: rateModule, com: comModule, ful: fulModule, tenant: tenant, at: at, departs: at.Add(72 * time.Hour)}
	contexts.planAir(t, "party-a", "A")
	contexts.planAir(t, "party-b", "B")

	revision := func(party string) int64 {
		p, err := orgModule.GetPartyIdentity(ctx, orgapi.GetPartyIdentity{TenantID: tenant, PartyID: party})
		if err != nil {
			t.Fatal(err)
		}
		return p.Revision
	}
	identifier := func(party, kind, value string) {
		if _, err := orgModule.RecordPartyIdentifier(ctx, orgapi.RecordPartyIdentifier{CommandID: "id-" + party + kind, TenantID: tenant, ActorID: "md-1",
			PartyID: party, ExpectedRevision: revision(party), Type: kind, Country: "CN", Value: value, EvidenceRef: "national enterprise credit system"}); err != nil {
			t.Fatalf("%s %s: %v", party, kind, err)
		}
	}
	identifier("exporter", orgapi.IdentifierCNUSCC, "91350100M000100Y43")
	identifier("broker-1", orgapi.IdentifierCNCustoms, "3101980001")
	identifier("not-broker", orgapi.IdentifierCNCustoms, "3101980002")
	for _, party := range []string{"broker-1", "broker-2"} {
		if _, err := orgModule.ApproveRole(ctx, orgapi.ApproveRole{CommandID: "broker-role-" + party, TenantID: tenant, ActorID: "org-officer",
			LegalEntityID: "LE", PartyID: party, ExpectedRevision: revision(party), RoleCode: orgapi.RoleCustomsBroker, ValidFrom: at,
			EvidenceRef: "customs brokerage agreement", OccurredAt: at}); err != nil {
			t.Fatalf("the broker role of %s: %v", party, err)
		}
	}

	// COM: who files the order's export declaration; a broker it names is one ORG confirms
	export := func(command, order string, expected int64, arrangement, broker, reason string) error {
		_, err := comModule.SetOrderExportCustoms(ctx, comapi.SetOrderExportCustoms{CommandID: command, TenantID: tenant, ActorID: "cs-1", OrderID: order,
			ExpectedRevision: expected, Arrangement: arrangement, BrokerPartyID: broker, Reason: reason, OccurredAt: at.Add(8 * time.Hour)})
		return err
	}
	if err = export("ec-A-not-broker", "O-A", 3, comapi.CustomsByBroker, "not-broker", ""); !errors.Is(err, comapi.ErrRejected) {
		t.Fatalf("a broker ORG does not confirm: %v", err)
	}
	if err = export("ec-A-exporter-broker", "O-A", 3, comapi.CustomsByExporter, "broker-1", ""); !errors.Is(err, comapi.ErrRejected) {
		t.Fatalf("a broker named with EXPORTER: %v", err)
	}
	if err = export("ec-A", "O-A", 3, comapi.CustomsByBroker, "broker-1", ""); err != nil {
		t.Fatal(err)
	}
	if err = export("ec-B", "O-B", 3, comapi.CustomsNone, "", ""); err != nil {
		t.Fatal(err)
	}
	if o, err := comModule.GetCustomerOrder(ctx, comapi.GetCustomerOrder{TenantID: tenant, OrderID: "O-A"}); err != nil || o.ExportCustoms == nil ||
		o.ExportCustoms.Arrangement != comapi.CustomsByBroker || o.ExportCustoms.BrokerPartyID != "broker-1" || o.ExportCustoms.Version != 1 {
		t.Fatalf("O-A's arrangement: %+v %v", o.ExportCustoms, err)
	}

	// CUS: the filing capability, from the time it is recorded
	capability := func(command, level, reason string, brokers ...cusapi.CapabilityBroker) error {
		_, err := cusModule.RecordFilingCapability(ctx, cusapi.RecordFilingCapability{CommandID: command, TenantID: tenant, ActorID: "admin-1",
			LegalEntityID: "LE", FilingKind: cusapi.KindExportDeclaration, Level: level, Brokers: brokers, Reason: reason})
		return err
	}
	registered := func(party string) cusapi.CapabilityBroker {
		return cusapi.CapabilityBroker{PartyID: party, ValidFrom: at, EvidenceRef: "报关企业备案回执 " + party,
			EvidenceSHA256: strings.Repeat("ab", 32)}
	}
	if err = capability("cap-l2", cusapi.LevelL2, ""); !errors.Is(err, cusapi.ErrRejected) || !strings.Contains(err.Error(), "CUS_L2_NOT_OFFERED") {
		t.Fatalf("L2: %v", err)
	}
	if err = capability("cap-no-code", cusapi.LevelL1, "", registered("broker-2")); !errors.Is(err, cusapi.ErrRejected) ||
		!strings.Contains(err.Error(), "CUS_BROKER_NO_CUSTOMS_CODE") {
		t.Fatalf("a broker without its customs code in ORG: %v", err)
	}
	if err = capability("cap-not-broker", cusapi.LevelL1, "", registered("not-broker")); !errors.Is(err, cusapi.ErrRejected) ||
		!strings.Contains(err.Error(), "CUS_NOT_A_BROKER") {
		t.Fatalf("a party not in the broker role: %v", err)
	}
	before := time.Now().UTC()
	if err = capability("cap-1", cusapi.LevelL1, "", registered("broker-1")); err != nil {
		t.Fatal(err)
	}
	afterCapability := time.Now().UTC()
	got, err := cusModule.GetFilingCapability(ctx, cusapi.GetFilingCapability{TenantID: tenant, LegalEntityID: "LE", FilingKind: cusapi.KindExportDeclaration})
	if err != nil || got.LevelInForce != cusapi.LevelL1 || got.Version != 1 || len(got.Brokers) != 1 || got.Brokers[0].CustomsCode != "3101980001" ||
		!got.Brokers[0].InForce {
		t.Fatalf("the capability in force: %+v %v", got, err)
	}
	if got, err = cusModule.GetFilingCapability(ctx, cusapi.GetFilingCapability{TenantID: tenant, LegalEntityID: "LE", FilingKind: cusapi.KindExportDeclaration,
		At: before.Add(-time.Minute)}); err != nil || got.Version != 0 || got.LevelInForce != cusapi.LevelL0 {
		t.Fatalf("before it was recorded, none is in force (L0): %+v %v", got, err)
	}
	if got, err = cusModule.GetFilingCapability(ctx, cusapi.GetFilingCapability{TenantID: tenant, LegalEntityID: "LE", FilingKind: cusapi.KindHouseManifest}); err != nil ||
		got.LevelInForce != cusapi.LevelL0 {
		t.Fatalf("no house manifest capability is L0: %+v %v", got, err)
	}

	// the to-do of a shipment waiting for its case: SH-A (BROKER); SH-B's order needs none
	toDos := func() []ToDo {
		w := (&Workbench{}).WithCustoms(cusModule, comModule, fulModule)
		var items []ToDo
		w.customsToDos(w.reading(ctx, tenant, "docs-1"), ListToDos{TenantID: tenant}, nil, func(t ToDo) { items = append(items, t) })
		return items
	}
	if items := toDos(); len(items) != 1 || items[0].ShipmentID != "SH-A" || items[0].Kind != ToDoMissingCustomsCase || items[0].Module != "CUS" ||
		items[0].Role != RoleDocs {
		t.Fatalf("to-dos = %+v", items)
	}

	openAt := func(at time.Time, command, caseID, shipment, filer, broker, exporter string) error {
		_, err := cusModule.OpenCustomsCase(ctx, cusapi.OpenCustomsCase{CommandID: command, TenantID: tenant, ActorID: "docs-1", CaseID: caseID,
			ShipmentID: shipment, Filer: filer, BrokerPartyID: broker, ExporterPartyID: exporter, OccurredAt: at})
		return err
	}
	open := func(command, caseID, shipment, filer, broker, exporter string) error {
		return openAt(time.Now().UTC(), command, caseID, shipment, filer, broker, exporter)
	}
	if err = open("open-B", "CC-B", "SH-B", "", "", "exporter"); !errors.Is(err, cusapi.ErrRejected) || !strings.Contains(err.Error(), "CUS_NO_DECLARATION") {
		t.Fatalf("a shipment whose order needs no declaration: %v", err)
	}
	if err = open("open-A-noexp", "CC-A", "SH-A", "", "", ""); !errors.Is(err, cusapi.ErrRejected) || !strings.Contains(err.Error(), "CUS_NO_EXPORTER") {
		t.Fatalf("no exporter named and no shipper on the order: %v", err)
	}
	if err = open("open-A-exporter", "CC-A", "SH-A", cusapi.FilerExporter, "", "exporter"); !errors.Is(err, cusapi.ErrRejected) ||
		!strings.Contains(err.Error(), "CUS_FILER_MISMATCH") {
		t.Fatalf("a filer the order does not record: %v", err)
	}
	if err = open("open-A-party", "CC-A", "SH-A", "", "", "party-a"); !errors.Is(err, cusapi.ErrRejected) || !strings.Contains(err.Error(), "CUS_EXPORTER_NO_CODE") {
		t.Fatalf("an exporter without a customs identifier: %v", err)
	}
	if err = open("open-X", "CC-X", "SH-NONE", "", "", "exporter"); !errors.Is(err, cusapi.ErrNotFound) {
		t.Fatalf("an unknown shipment: %v", err)
	}
	// recheck finding 4(b): dated four minutes ahead, the case is checked at the moment it is written
	if err = openAt(time.Now().UTC().Add(4*time.Minute), "open-A", "CC-A", "SH-A", "", "", "exporter"); err != nil {
		t.Fatal(err)
	}
	if err = open("open-A-again", "CC-A2", "SH-A", "", "", "exporter"); !errors.Is(err, cusapi.ErrConflict) || !strings.Contains(err.Error(), "CUS_CASE_EXISTS") {
		t.Fatalf("a second case of the shipment: %v", err)
	}
	c, err := cusModule.FindCustomsCaseOfShipment(ctx, cusapi.FindCustomsCaseOfShipment{TenantID: tenant, ShipmentID: "SH-A"})
	if err != nil || c.CaseID != "CC-A" || c.Status != cusapi.CaseOpen || c.Filer != cusapi.FilerBroker || c.Level != cusapi.LevelL1 ||
		c.CapabilityVersion != 1 || c.BrokerPartyID != "broker-1" || c.BrokerCustomsCode != "3101980001" || c.Exporter.Identifier != "91350100M000100Y43" ||
		c.Exporter.IdentifierType != cusapi.IdentifierCNUSCC || strings.Join(c.OrderIDs, ",") != "O-A" || c.LegalEntityID != "LE" {
		t.Fatalf("SH-A's case: %+v %v", c, err)
	}
	if items := toDos(); len(items) != 0 {
		t.Fatalf("to-dos once the case is open: %+v", items)
	}

	now := func() time.Time { return time.Now().UTC() }
	if _, err = cusModule.RecordEntrustment(ctx, cusapi.RecordEntrustment{CommandID: "entrust-stale", TenantID: tenant, ActorID: "docs-1", CaseID: "CC-A",
		ExpectedRevision: 9, Method: cusapi.EntrustmentElectronic, Reference: "E-1", ValidFrom: at, OccurredAt: now()}); !errors.Is(err, cusapi.ErrConflict) {
		t.Fatalf("a stale revision: %v", err)
	}
	if _, err = cusModule.RecordEntrustment(ctx, cusapi.RecordEntrustment{CommandID: "entrust", TenantID: tenant, ActorID: "docs-1", CaseID: "CC-A",
		ExpectedRevision: 1, Method: cusapi.EntrustmentElectronic, Reference: "单一窗口电子委托 E-1", ValidFrom: at, OccurredAt: now()}); err != nil {
		t.Fatal(err)
	}
	for i, d := range []cusapi.AddSupportingDocument{
		{DocumentID: "INV", DocumentType: cusapi.DocCommercialInvoice, Reference: "INV-001", IssuedOn: "2026-12-19", EvidenceRef: "dms://inv-001"},
		{DocumentID: "INV", DocumentType: cusapi.DocCommercialInvoice, Reference: "INV-001A", EvidenceRef: "dms://inv-001a", Reason: "reissued"},
		{DocumentID: "PL", DocumentType: cusapi.DocPackingList, Reference: "PL-001", EvidenceRef: "dms://pl-001"},
	} {
		d.CommandID, d.TenantID, d.ActorID, d.CaseID, d.ExpectedRevision, d.OccurredAt = "doc-"+string(rune('a'+i)), tenant, "docs-1", "CC-A", int64(2+i), now()
		if _, err = cusModule.AddSupportingDocument(ctx, d); err != nil {
			t.Fatalf("document %d: %v", i, err)
		}
	}
	c, err = cusModule.GetCustomsCase(ctx, cusapi.GetCustomsCase{TenantID: tenant, CaseID: "CC-A"})
	if err != nil || c.Status != cusapi.CaseInProgress || c.Revision != 5 || len(c.Entrustments) != 1 || len(c.Documents) != 3 ||
		c.Documents[1].Version != 2 || c.Documents[1].Reason != "reissued" || c.Documents[0].IssuedOn != "2026-12-19" {
		t.Fatalf("CC-A: %+v %v", c, err)
	}
	// review finding 3: a version dated before the one it follows (a clock behind, a late entry) leaves the case readable
	if _, err = cusModule.AddSupportingDocument(ctx, cusapi.AddSupportingDocument{CommandID: "doc-earlier", TenantID: tenant, ActorID: "docs-2", CaseID: "CC-A",
		ExpectedRevision: 5, DocumentID: "INV", DocumentType: cusapi.DocCommercialInvoice, Reference: "INV-001B", EvidenceRef: "dms://inv-001b",
		Reason: "the copy the broker holds", OccurredAt: now().Add(-2 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if c, err = cusModule.GetCustomsCase(ctx, cusapi.GetCustomsCase{TenantID: tenant, CaseID: "CC-A"}); err != nil || len(c.Documents) != 4 ||
		c.Documents[2].DocumentID != "INV" || c.Documents[2].Version != 3 || c.Revision != 6 {
		t.Fatalf("CC-A with a document version dated earlier: %+v %v", c, err)
	}

	// suspended: the broker is no longer in force; a case already open keeps what it froze
	if _, err = cusModule.SuspendFilingCapability(ctx, cusapi.SuspendFilingCapability{CommandID: "suspend", TenantID: tenant, ActorID: "admin-1",
		LegalEntityID: "LE", FilingKind: cusapi.KindExportDeclaration, Reason: "the broker's credit was downgraded"}); err != nil {
		t.Fatal(err)
	}
	if err = export("ec-B-broker", "O-B", 4, comapi.CustomsByBroker, "broker-1", "the customer asks us to file"); err != nil {
		t.Fatal(err)
	}
	if err = open("open-B-suspended", "CC-B", "SH-B", "", "", "exporter"); !errors.Is(err, cusapi.ErrRejected) ||
		!strings.Contains(err.Error(), "CUS_BROKER_NOT_IN_CAPABILITY") {
		t.Fatalf("a broker of a suspended capability: %v", err)
	}
	// review finding 4: dated before the suspension, entered after it: the capability in force now refuses it
	if err = openAt(afterCapability, "open-B-backdated", "CC-B", "SH-B", "", "", "exporter"); !errors.Is(err, cusapi.ErrRejected) ||
		!strings.Contains(err.Error(), "in force now") {
		t.Fatalf("a case dated before the suspension: %v", err)
	}
	if err = export("ec-B-exporter", "O-B", 5, comapi.CustomsByExporter, "", "the customer files it after all"); err != nil {
		t.Fatal(err)
	}
	if err = open("open-B", "CC-B", "SH-B", "", "", "exporter"); err != nil {
		t.Fatal(err)
	}
	if c, err = cusModule.GetCustomsCase(ctx, cusapi.GetCustomsCase{TenantID: tenant, CaseID: "CC-B"}); err != nil || c.Level != cusapi.LevelL0 ||
		c.Filer != cusapi.FilerExporter || c.BrokerPartyID != "" {
		t.Fatalf("CC-B: %+v %v", c, err)
	}
	if _, err = cusModule.RecordEntrustment(ctx, cusapi.RecordEntrustment{CommandID: "entrust-B", TenantID: tenant, ActorID: "docs-1", CaseID: "CC-B",
		ExpectedRevision: 1, Method: cusapi.EntrustmentPaper, Reference: "W-1", ValidFrom: at, OccurredAt: now()}); !errors.Is(err, cusapi.ErrRejected) ||
		!strings.Contains(err.Error(), "CUS_NO_ENTRUSTMENT") {
		t.Fatalf("an entrustment of an exporter's case: %v", err)
	}
	if _, err = cusModule.CancelCustomsCase(ctx, cusapi.CancelCustomsCase{CommandID: "cancel-B", TenantID: tenant, ActorID: "docs-1", CaseID: "CC-B",
		ExpectedRevision: 1, Reason: "opened on the wrong shipment", OccurredAt: now()}); err != nil {
		t.Fatal(err)
	}
	if err = open("open-B-taken", "CC-A", "SH-B", "", "", "exporter"); !errors.Is(err, cusapi.ErrConflict) || !strings.Contains(err.Error(), "CUS_CASE_ID_TAKEN") {
		t.Fatalf("a case id another shipment's case has: %v", err)
	}
	if err = open("open-B-again", "CC-B2", "SH-B", "", "", "exporter"); err != nil {
		t.Fatalf("a new case once the first is cancelled: %v", err)
	}
	versions, err := cusModule.ListFilingCapabilityVersions(ctx, cusapi.ListFilingCapabilityVersions{TenantID: tenant, LegalEntityID: "LE",
		FilingKind: cusapi.KindExportDeclaration})
	if err != nil || len(versions) != 2 || versions[1].Status != cusapi.CapabilitySuspended || versions[1].LevelInForce != cusapi.LevelL0 {
		t.Fatalf("versions: %+v %v", versions, err)
	}

	// replays answer as before; the same command id with another payload is refused
	if r, err := cusModule.CancelCustomsCase(ctx, cusapi.CancelCustomsCase{CommandID: "cancel-B", TenantID: tenant, ActorID: "docs-1", CaseID: "CC-B",
		ExpectedRevision: 1, Reason: "opened on the wrong shipment", OccurredAt: time.Time{}}); !errors.Is(err, cusapi.ErrIdempotencyConflict) {
		t.Fatalf("a command id sent again with another payload: %+v %v", r, err)
	}

	// each database rule, written by hand
	fixture, err := platform.newDB()
	if err != nil {
		t.Fatal(err)
	}
	// raw writes as the application role; it answers the SQLSTATE and the constraint the database names.
	raw := func(name, want string, statements ...string) {
		t.Helper()
		err := (bento.TenantTransactor{DB: fixture, Tenant: tenant}).WithinTransaction(ctx, func(txCtx context.Context) error {
			e, err := fixture.RequireExecutor(txCtx)
			if err != nil {
				return err
			}
			for _, sql := range statements {
				if _, err = e.Exec(txCtx, sql, tenant); err != nil {
					return err
				}
			}
			return nil
		})
		var pg *pgconn.PgError
		if !errors.As(err, &pg) || pg.Code+" "+pg.ConstraintName != want {
			t.Errorf("%s: %v, want %q", name, err, want)
		}
	}
	const version = `INSERT INTO cargo_cus.filing_capability_version (tenant_id,legal_entity_id,filing_kind,version,status,level,reason,recorded_by,recorded_at) VALUES `
	const brokerRow = `INSERT INTO cargo_cus.filing_capability_broker (tenant_id,legal_entity_id,filing_kind,version,party_id,customs_code,valid_from,evidence_reference) VALUES `
	raw("L2", "23514 filing_capability_level", version+`($1,'LE2','EXPORT_DECLARATION',1,'ACTIVE','L2',NULL,'x',now())`)
	raw("a version that skips one", "23514 filing_capability_next", version+`($1,'LE','EXPORT_DECLARATION',5,'ACTIVE','L0','x','x',now())`)
	raw("a version recorded before the last", "23514 filing_capability_next", version+`($1,'LE','EXPORT_DECLARATION',3,'ACTIVE','L0','x','x',now() - interval '1 day')`)
	raw("a second version without a reason", "23514 filing_capability_reason", version+`($1,'LE','EXPORT_DECLARATION',3,'ACTIVE','L0',NULL,'x',now())`)
	raw("L1 without a broker", "23514 filing_capability_brokers", version+`($1,'LE3','EXPORT_DECLARATION',1,'ACTIVE','L1',NULL,'x',now())`)
	raw("L0 with a broker", "23514 filing_capability_brokers", version+`($1,'LE3','EXPORT_DECLARATION',1,'ACTIVE','L0',NULL,'x',now())`,
		brokerRow+`($1,'LE3','EXPORT_DECLARATION',1,'broker-1','3101980001',now(),'x')`)
	raw("a broker code not of the form", "23514 filing_capability_broker_code", version+`($1,'LE3','EXPORT_DECLARATION',1,'ACTIVE','L1',NULL,'x',now())`,
		brokerRow+`($1,'LE3','EXPORT_DECLARATION',1,'broker-1','31019',now(),'x')`)
	raw("a version changed", "42501 ", `UPDATE cargo_cus.filing_capability_version SET reason='y' WHERE tenant_id=$1`)
	raw("a broker removed", "42501 ", `DELETE FROM cargo_cus.filing_capability_broker WHERE tenant_id=$1`)
	const caseRow = `INSERT INTO cargo_cus.customs_case (tenant_id,case_id,shipment_id,legal_entity_id,exporter_party_id,exporter_party_revision,exporter_identifier_type,
        exporter_identifier,filer,level,capability_version,broker_party_id,broker_customs_code,status,opened_by,opened_at,entered_at,updated_at) VALUES `
	raw("a second case of the shipment", "23505 customs_case_one_per_shipment",
		caseRow+`($1,'CC-A9','SH-A','LE','exporter',1,'CN_USCC','91350100M000100Y43','EXPORTER','L0',NULL,NULL,NULL,'OPEN','x',now(),now(),now())`)
	raw("the exporter filing at L1", "23514 customs_case_filer",
		caseRow+`($1,'CC-Z','SH-Z','LE','exporter',1,'CN_USCC','91350100M000100Y43','EXPORTER','L1',NULL,NULL,NULL,'OPEN','x',now(),now(),now())`)
	raw("a broker of a superseded version", "23514 customs_case_broker_in_force",
		caseRow+`($1,'CC-Z','SH-Z','LE','exporter',1,'CN_USCC','91350100M000100Y43','BROKER','L1',1,'broker-1','3101980001','OPEN','x',now(),now(),now())`)
	raw("a broker of a suspended version", "23514 customs_case_broker_in_force",
		caseRow+`($1,'CC-Z','SH-Z','LE','exporter',1,'CN_USCC','91350100M000100Y43','BROKER','L1',2,'broker-1','3101980001','OPEN','x',now(),now(),now())`)
	fresh := func(entity string) []string { // an ACTIVE L1 version of a legal entity of its own, listing broker-1 from yesterday
		return []string{version + `($1,'` + entity + `','EXPORT_DECLARATION',1,'ACTIVE','L1',NULL,'x',now())`,
			brokerRow + `($1,'` + entity + `','EXPORT_DECLARATION',1,'broker-1','3101980001',now() - interval '1 day','x')`}
	}
	raw("a broker past its validity", "23514 customs_case_broker_in_force",
		version+`($1,'LE5','EXPORT_DECLARATION',1,'ACTIVE','L1',NULL,'x',now())`,
		`INSERT INTO cargo_cus.filing_capability_broker (tenant_id,legal_entity_id,filing_kind,version,party_id,customs_code,valid_from,valid_until,evidence_reference)
         VALUES ($1,'LE5','EXPORT_DECLARATION',1,'broker-1','3101980001',now() - interval '2 days',now() - interval '1 day','x')`,
		caseRow+`($1,'CC-Z','SH-Z','LE5','exporter',1,'CN_USCC','91350100M000100Y43','BROKER','L1',1,'broker-1','3101980001','OPEN','x',now(),now(),now())`)
	raw("a broker frozen with another code", "23503 customs_case_broker_of_capability", append(fresh("LE6"),
		caseRow+`($1,'CC-Z','SH-Z','LE6','exporter',1,'CN_USCC','91350100M000100Y43','BROKER','L1',1,'broker-1','3101980009','OPEN','x',now(),now(),now())`)...)
	raw("a case opened in progress", "23514 customs_case_opened",
		caseRow+`($1,'CC-Z','SH-Z','LE','exporter',1,'CN_USCC','91350100M000100Y43','EXPORTER','L0',NULL,NULL,NULL,'IN_PROGRESS','x',now(),now(),now())`)
	raw("a case opened at revision 2", "23514 customs_case_opened",
		`INSERT INTO cargo_cus.customs_case (tenant_id,case_id,shipment_id,legal_entity_id,exporter_party_id,exporter_party_revision,exporter_identifier_type,
         exporter_identifier,filer,level,status,opened_by,opened_at,entered_at,updated_at,revision) VALUES ($1,'CC-Z','SH-Z','LE','exporter',1,'CN_USCC',
         '91350100M000100Y43','EXPORTER','L0','OPEN','x',now(),now(),now(),2)`)
	raw("an entrustment that leaves the case open", "23514 case_entrustment_moves_case", append(fresh("LE7"),
		caseRow+`($1,'CC-Q','SH-Q','LE7','exporter',1,'CN_USCC','91350100M000100Y43','BROKER','L1',1,'broker-1','3101980001','OPEN','x',now(),now(),now())`,
		`INSERT INTO cargo_cus.customs_case_order (tenant_id,case_id,order_id) VALUES ($1,'CC-Q','O-Q')`,
		`INSERT INTO cargo_cus.case_entrustment (tenant_id,case_id,version,method,reference,valid_from,reason,recorded_by,recorded_at,entered_at)
         VALUES ($1,'CC-Q',1,'PAPER','W',now(),NULL,'x',now(),now())`)...)
	raw("an order added to an open case", "23514 customs_case_order_with_case", `INSERT INTO cargo_cus.customs_case_order (tenant_id,case_id,order_id) VALUES ($1,'CC-A','O-X')`)
	raw("a broker added to a committed version", "23514 filing_capability_broker_with_version",
		brokerRow+`($1,'LE','EXPORT_DECLARATION',1,'not-broker','3101980002',now(),'x')`)
	raw("a version dated in the past", "23514 filing_capability_time", version+`($1,'LE8','EXPORT_DECLARATION',1,'ACTIVE','L0',NULL,'x',now() - interval '1 day')`)
	raw("a version dated ahead", "23514 filing_capability_time", version+`($1,'LE8','EXPORT_DECLARATION',1,'ACTIVE','L0',NULL,'x',now() + interval '1 hour')`)
	raw("a cancellation rewritten", "23514 customs_case_cancelled",
		`UPDATE cargo_cus.customs_case SET cancel_reason='x', cancelled_by='y', revision=revision+1 WHERE tenant_id=$1 AND case_id='CC-B'`)
	raw("an exporter code not of the form", "23514 customs_case_exporter_identifier",
		caseRow+`($1,'CC-Z','SH-Z','LE','exporter',1,'CN_USCC','91350100M000100Y4','EXPORTER','L0',NULL,NULL,NULL,'OPEN','x',now(),now(),now())`)
	raw("a case back to OPEN", "23514 customs_case_transition", `UPDATE cargo_cus.customs_case SET status='OPEN', revision=revision+1 WHERE tenant_id=$1 AND case_id='CC-A'`)
	raw("a cancelled case reopened", "23514 customs_case_cancelled",
		`UPDATE cargo_cus.customs_case SET status='OPEN', cancel_reason=NULL, cancelled_by=NULL, cancelled_at=NULL, revision=revision+1 WHERE tenant_id=$1 AND case_id='CC-B'`)
	raw("what a case froze changed", "42501 ", `UPDATE cargo_cus.customs_case SET exporter_party_id='party-a', revision=revision+1 WHERE tenant_id=$1 AND case_id='CC-A'`)
	raw("a case written without its revision", "23514 customs_case_revision", `UPDATE cargo_cus.customs_case SET updated_at=now() WHERE tenant_id=$1 AND case_id='CC-A'`)
	raw("a case in progress without its entrustment", "23514 customs_case_entrusted",
		`UPDATE cargo_cus.customs_case SET status='IN_PROGRESS', revision=revision+1 WHERE tenant_id=$1 AND case_id='CC-B2'`)
	raw("a case deleted", "42501 ", `DELETE FROM cargo_cus.customs_case WHERE tenant_id=$1 AND case_id='CC-B'`)
	const entrustment = `INSERT INTO cargo_cus.case_entrustment (tenant_id,case_id,version,method,reference,valid_from,reason,recorded_by,recorded_at,entered_at) VALUES `
	raw("an entrustment of the exporter's case", "23514 case_entrustment_broker", entrustment+`($1,'CC-B2',1,'PAPER','W',now(),NULL,'x',now(),now())`)
	raw("an entrustment that skips a version", "23514 customs_case_next_version", entrustment+`($1,'CC-A',3,'PAPER','W',now(),'x','x',now(),now())`)
	raw("a second entrustment without its reason", "23514 case_entrustment_reason", entrustment+`($1,'CC-A',2,'PAPER','W',now(),NULL,'x',now(),now())`)
	const document = `INSERT INTO cargo_cus.case_supporting_document (tenant_id,case_id,document_id,version,document_type,reference,evidence_reference,reason,
        recorded_by,recorded_at,entered_at) VALUES `
	raw("a document of a cancelled case", "23001 customs_case_open", document+`($1,'CC-B','INV',1,'COMMERCIAL_INVOICE','x','x',NULL,'x',now(),now())`)
	raw("a document version without its reason", "23514 case_supporting_document_reason", document+`($1,'CC-A','PL',2,'PACKING_LIST','x','x',NULL,'x',now(),now())`)
	raw("a document version that skips one", "23514 customs_case_next_version", document+`($1,'CC-A','PL',3,'PACKING_LIST','x','x','x','x',now(),now())`)
	raw("a document changed", "42501 ", `UPDATE cargo_cus.case_supporting_document SET reference='y' WHERE tenant_id=$1`)
	raw("an entrustment removed", "42501 ", `DELETE FROM cargo_cus.case_entrustment WHERE tenant_id=$1`)
	raw("a case's orders changed", "42501 ", `UPDATE cargo_cus.customs_case_order SET order_id='O-X' WHERE tenant_id=$1`)
	const arrangement = `INSERT INTO cargo_com.order_export_customs (tenant_id,order_id,version,arrangement,broker_party_id,reason,changed_by,changed_at,entered_at) VALUES `
	raw("a broker named with EXPORTER", "23514 order_export_customs_broker", arrangement+`($1,'O-A',2,'EXPORTER','broker-1','x','x',now(),now())`)
	raw("a second arrangement without its reason", "23514 order_export_customs_reason", arrangement+`($1,'O-A',2,'NONE',NULL,NULL,'x',now(),now())`)
	raw("an arrangement that skips a version", "23514 order_export_customs_next", arrangement+`($1,'O-A',3,'NONE',NULL,'x','x',now(),now())`)
	raw("an arrangement changed", "42501 ", `UPDATE cargo_com.order_export_customs SET arrangement='NONE' WHERE tenant_id=$1`)
	raw("a row of another tenant", "42501 ", `INSERT INTO cargo_cus.command_receipt (tenant_id,command_id,request_sha256,result_type,result_id,result_revision)
        VALUES ($1 || '-other','c',repeat('a',64),'Case','CC-A',1)`)
	// recheck finding A: the checks refuse a transaction that reads at an earlier snapshot (REPEATABLE READ)
	if dsn := os.Getenv("IDP_CARGO_POSTGRES_DSN"); dsn != "" {
		conn, err := pgx.Connect(ctx, dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close(ctx)
		for name, statement := range map[string]string{
			"a case":               caseRow + `($1,'CC-RR','SH-RR','LE','exporter',1,'CN_USCC','91350100M000100Y43','EXPORTER','L0',NULL,NULL,NULL,'OPEN','x',now(),now(),now())`,
			"a capability version": version + `($1,'LE-RR','EXPORT_DECLARATION',1,'ACTIVE','L0',NULL,'x',now())`,
			"a document":           document + `($1,'CC-A','RR',1,'OTHER','x','x',NULL,'x',now(),now())`,
		} {
			tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = tx.Exec(ctx, `SELECT set_config('app.tenant_id',$1,true)`, tenant); err == nil {
				_, err = tx.Exec(ctx, statement, tenant)
			}
			_ = tx.Rollback(ctx)
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.ConstraintName != "cus_read_committed" {
				t.Errorf("%s at REPEATABLE READ: %v, want cus_read_committed", name, err)
			}
		}
	} else {
		t.Error("IDP_CARGO_POSTGRES_DSN is not set: the READ COMMITTED guard is not tested")
	}
	// the migrator, which holds every right on the tables: the rows are kept and what a case froze stays all the same
	if dsn := os.Getenv("IDP_CARGO_MIGRATOR_DSN"); dsn != "" {
		conn, err := pgx.Connect(ctx, dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close(ctx)
		for change, want := range map[string]string{
			`UPDATE cargo_cus.filing_capability_version SET reason='y' WHERE tenant_id=$1`:                                             "cus_immutable",
			`DELETE FROM cargo_cus.filing_capability_broker WHERE tenant_id=$1`:                                                        "cus_immutable",
			`UPDATE cargo_cus.customs_case SET exporter_party_id='party-a', revision=revision+1 WHERE tenant_id=$1 AND case_id='CC-A'`: "customs_case_frozen",
			`DELETE FROM cargo_cus.customs_case WHERE tenant_id=$1 AND case_id='CC-B'`:                                                 "cus_immutable",
			`UPDATE cargo_cus.case_supporting_document SET reference='y' WHERE tenant_id=$1`:                                           "cus_immutable",
			`DELETE FROM cargo_cus.case_entrustment WHERE tenant_id=$1`:                                                                "cus_immutable",
			`UPDATE cargo_cus.customs_case_order SET order_id='O-X' WHERE tenant_id=$1`:                                                "cus_immutable",
			`UPDATE cargo_com.order_export_customs SET arrangement='NONE' WHERE tenant_id=$1`:                                          "order_export_customs_immutable",
		} {
			tx, err := conn.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = tx.Exec(ctx, `SELECT set_config('app.tenant_id',$1,true)`, tenant); err == nil {
				_, err = tx.Exec(ctx, change, tenant)
			}
			_ = tx.Rollback(ctx)
			var pg *pgconn.PgError
			if !errors.As(err, &pg) || pg.ConstraintName != want {
				t.Errorf("the migrator's %q: %v, want %s", change[:50], err, want)
			}
		}
	} else {
		t.Error("IDP_CARGO_MIGRATOR_DSN is not set: the triggers behind the grants are not tested")
	}
	contexts.recordOrderOnly(t, "party-c", "C")
	if _, err = comModule.CancelCustomerOrder(ctx, comapi.CancelCustomerOrder{CommandID: "cancel-C", TenantID: tenant, ActorID: "cs-1", OrderID: "O-C",
		ExpectedRevision: 1, OccurredAt: at.Add(9 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err = export("ec-C", "O-C", 2, comapi.CustomsNone, "", ""); !errors.Is(err, comapi.ErrRejected) {
		t.Fatalf("the arrangement of a cancelled order: %v", err)
	}
	raw("an arrangement of a cancelled order", "23001 order_export_customs_order_open", arrangement+`($1,'O-C',1,'NONE',NULL,NULL,'x',now(),now())`)
}

// recordOrderOnly records the order O-<suffix> of a customer party on an accepted quote, with no obligation: one that
// can still be cancelled.
func (s slice) recordOrderOnly(t *testing.T, party, suffix string) {
	t.Helper()
	ctx, tenant, at := context.Background(), s.tenant, s.at
	if _, err := s.org.ApproveRole(ctx, orgapi.ApproveRole{CommandID: "role-" + suffix, TenantID: tenant, ActorID: "org-officer", LegalEntityID: "LE",
		PartyID: party, ExpectedRevision: 1, RoleCode: "CUSTOMER", ValidFrom: at, EvidenceRef: "contract", OccurredAt: at}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.rate.CreateQuote(ctx, rateapi.CreateQuote{CommandID: "quote-" + suffix, TenantID: tenant, ActorID: "sales-1", QuoteID: "Q-" + suffix,
		LegalEntityID: "LE", CustomerPartyID: party, Currency: "USD", Lines: []rateapi.QuoteLine{{ChargeCode: "AIR_FREIGHT", Sell: usd(100_000), Cost: usd(50_000)}},
		Validity: kernel.ValidityInterval{From: at, Until: at.Add(14 * 24 * time.Hour)}, OccurredAt: at.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.rate.AcceptQuote(ctx, rateapi.AcceptQuote{CommandID: "accept-" + suffix, TenantID: tenant, ActorID: "sales-1", QuoteID: "Q-" + suffix,
		ExpectedRevision: 1, EvidenceKind: rateapi.EvidenceEmail, EvidenceRef: "mail", OccurredAt: at.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.com.RecordCustomerOrder(ctx, comapi.RecordCustomerOrder{CommandID: "order-" + suffix, TenantID: tenant, ActorID: "cs-1", OrderID: "O-" + suffix,
		QuoteID: "Q-" + suffix, CustomerPartyID: party, OccurredAt: at.Add(2 * time.Hour),
		Lines: []comapi.OrderLine{{Description: "Cartons", Packs: 6, PackageType: "CT", GrossWeight: kernel.Quantity{Unit: "KGM", Amount: 300}}}}); err != nil {
		t.Fatal(err)
	}
}
