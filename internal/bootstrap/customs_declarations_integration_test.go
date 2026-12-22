//go:build integration

package bootstrap

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	comapi "go.idp.xyz/idp-cargo/internal/contexts/com/api"
	cusmodule "go.idp.xyz/idp-cargo/internal/contexts/cus"
	cusapi "go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	orgapi "go.idp.xyz/idp-cargo/internal/contexts/org/api"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
)

// houseStandIn is DOC for the declarations' tests: SH-A's HAWB, whose flight a test may change.
type houseStandIn struct {
	mu     sync.Mutex
	flight string
}

func (h *houseStandIn) ListDocumentsForShipment(_ context.Context, q docapi.ListDocumentsForShipment) ([]docapi.DocumentSummary, error) {
	if q.ShipmentID != "SH-A" {
		return nil, nil
	}
	return []docapi.DocumentSummary{{DocumentID: "DOC-HAWB-A", Kind: docapi.KindHAWB, State: docapi.StateDraft, LatestVersion: 1}}, nil
}

func (h *houseStandIn) GetDocumentVersion(_ context.Context, q docapi.GetDocumentVersion) (docapi.DocumentVersion, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	etd := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	return docapi.DocumentVersion{DocumentID: q.DocumentID, Version: 1, Status: docapi.VersionDraft, SHA256: strings.Repeat("0a", 32),
		Doc: docapi.DocumentContent{Kind: docapi.KindHAWB, Number: "SHA0000001", MAWB: "781-12345675", Origin: docapi.Airport{Code: "CNPVG", IATA: "PVG"},
			Destination: docapi.Airport{Code: "USJFK", IATA: "JFK"},
			Flights:     []docapi.Flight{{Flight: h.flight, ETD: etd}},
			Consignee:   docapi.Party{PartyID: "consignee-us", LegalName: "New York Consignee Inc", EnglishName: "NEW YORK CONSIGNEE INC", CountryCode: "US"},
			Cargo:       docapi.Cargo{Pieces: 6, GrossGrams: 300_000, Lines: []docapi.CargoLine{{Pieces: 6, PackageType: "CT", GrossGrams: 300_000}}}}}, nil
}

func (h *houseStandIn) set(flight string) { h.mu.Lock(); h.flight = flight; h.mu.Unlock() }

// declarationWorld is TestCustomsDeclarationsV2149's world: SH-A planned, O-A's export declaration by broker-1, the
// export declaration capability of LE listing broker-1, the case CC-A in progress.
type declarationWorld struct {
	ctx      context.Context
	tenant   string
	at       time.Time
	cus      *cusmodule.Module
	house    *houseStandIn
	platform *Platform
	contexts slice // V2.150: to plan another shipment
	com      comapi.ExportCustomsCommands
}

func newDeclarationWorld(t *testing.T) declarationWorld {
	t.Helper()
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
	house := &houseStandIn{flight: "MU587"}
	sources, err := NewCUSSources(fulModule, comModule, orgModule, house)
	if err != nil {
		t.Fatal(err)
	}
	cusModule, err := platform.CUS(sources, allowAll{})
	if err != nil {
		t.Fatal(err)
	}
	tenant := uniqueTenant("cargo-declarations-")
	seedORG(t, platform, tenant, "party-a", "party-b", "exporter", "broker-1")
	at := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Microsecond)
	contexts := slice{org: orgModule, rate: rateModule, com: comModule, ful: fulModule, tenant: tenant, at: at, departs: at.Add(72 * time.Hour)}
	contexts.planAir(t, "party-a", "A")
	revision := func(party string) int64 {
		p, err := orgModule.GetPartyIdentity(ctx, orgapi.GetPartyIdentity{TenantID: tenant, PartyID: party})
		if err != nil {
			t.Fatal(err)
		}
		return p.Revision
	}
	for party, id := range map[string][2]string{"exporter": {orgapi.IdentifierCNUSCC, "91350100M000100Y43"}, "broker-1": {orgapi.IdentifierCNCustoms, "3101980001"}} {
		if _, err := orgModule.RecordPartyIdentifier(ctx, orgapi.RecordPartyIdentifier{CommandID: "id-" + party, TenantID: tenant, ActorID: "md-1", PartyID: party,
			ExpectedRevision: revision(party), Type: id[0], Country: "CN", Value: id[1], EvidenceRef: "registry"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := orgModule.ApproveRole(ctx, orgapi.ApproveRole{CommandID: "broker-role", TenantID: tenant, ActorID: "org-officer", LegalEntityID: "LE",
		PartyID: "broker-1", ExpectedRevision: revision("broker-1"), RoleCode: orgapi.RoleCustomsBroker, ValidFrom: at, EvidenceRef: "agreement", OccurredAt: at}); err != nil {
		t.Fatal(err)
	}
	if _, err := comModule.SetOrderExportCustoms(ctx, comapi.SetOrderExportCustoms{CommandID: "ec-A", TenantID: tenant, ActorID: "cs-1", OrderID: "O-A",
		ExpectedRevision: 3, Arrangement: comapi.CustomsByBroker, BrokerPartyID: "broker-1", OccurredAt: at.Add(8 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	w := declarationWorld{ctx: ctx, tenant: tenant, at: at, cus: cusModule, house: house, platform: platform, contexts: contexts, com: comModule}
	w.capability(t, "cap-1", "")
	if _, err := cusModule.OpenCustomsCase(ctx, cusapi.OpenCustomsCase{CommandID: "open-A", TenantID: tenant, ActorID: "docs-1", CaseID: "CC-A", ShipmentID: "SH-A",
		ExporterPartyID: "exporter", OccurredAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if _, err := cusModule.RecordEntrustment(ctx, cusapi.RecordEntrustment{CommandID: "entrust-A", TenantID: tenant, ActorID: "docs-1", CaseID: "CC-A",
		ExpectedRevision: 1, Method: cusapi.EntrustmentElectronic, Reference: "E-1", ValidFrom: at, OccurredAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	return w
}

func (w declarationWorld) capability(t *testing.T, command, reason string) {
	t.Helper()
	if _, err := w.cus.RecordFilingCapability(w.ctx, cusapi.RecordFilingCapability{CommandID: command, TenantID: w.tenant, ActorID: "admin-1", LegalEntityID: "LE",
		FilingKind: cusapi.KindExportDeclaration, Level: cusapi.LevelL1, Reason: reason,
		Brokers: []cusapi.CapabilityBroker{{PartyID: "broker-1", ValidFrom: w.at, EvidenceRef: "备案回执"}}}); err != nil {
		t.Fatal(err)
	}
}

// laptops is the data of the 6 cartons, 300 kg, of SH-A: two goods lines.
func laptops(total string) cusapi.DeclarationData {
	return cusapi.DeclarationData{CustomsOfExit: "2233", TradeMode: "0110", TradeCountry: "US", DestinationCountry: "US", NetKg: "270", Currency: "USD", TransactionMode: "FOB",
		TotalAmount: total, Lines: []cusapi.GoodsLine{
			{HSCode: "8471300000", Name: "笔记本电脑", Elements: "1|0|便携式", Quantity: "40", Unit: "台", LegalQuantity: "40", LegalUnit: "台", Packs: 4,
				GrossKg: "200", NetKg: "180", UnitPrice: "200", Total: "8000", Currency: "USD", Origin: "CN", Destination: "US", SourceOfGoods: "31159"},
			{HSCode: "8504401400", Name: "电源适配器", Elements: "1|0|笔记本用", Quantity: "40", Unit: "个", LegalQuantity: "40", LegalUnit: "个", Packs: 2,
				GrossKg: "100", NetKg: "90", UnitPrice: "100", Total: "4000", Currency: "USD", Origin: "CN", Destination: "US", SourceOfGoods: "31159"}}}
}

// 验收标准_阶段7_报关与舱单.md 六 V2.149 (and 九) with the real ORG, RATE, COM, FUL and CUS and a stand-in for DOC: a
// declaration drafted with the facts and their sources, saved, refused while incomplete or when its facts changed,
// prepared and frozen; handed over with the PDF's digest, one hand-over at a time, UNKNOWN until found not received,
// a new version with its reason, handed over again and received; a hand-over blocked while the capability is
// suspended; replays; each database rule written by hand.
func TestCustomsDeclarationsV2149(t *testing.T) {
	w := newDeclarationWorld(t)
	ctx, tenant, m := w.ctx, w.tenant, w.cus
	now := func() time.Time { return time.Now().UTC() }

	if _, err := m.DraftExportDeclaration(ctx, cusapi.DraftExportDeclaration{CommandID: "draft", TenantID: tenant, ActorID: "docs-1", CaseID: "CC-A",
		DeclarationID: "DECL-A", Data: cusapi.DeclarationData{CustomsOfExit: "2233"}, OccurredAt: now()}); err != nil {
		t.Fatal(err)
	}
	v, err := m.GetDeclarationVersion(ctx, cusapi.GetDeclarationVersion{TenantID: tenant, DeclarationID: "DECL-A"})
	h := v.Header
	if err != nil || v.Status != cusapi.VersionDraft || h.BillNumber != (cusapi.Field{Value: "781-12345675_SHA0000001", Source: cusapi.SourceDOC}) ||
		h.ExporterCode != (cusapi.Field{Value: "91350100M000100Y43", Source: cusapi.SourceCase}) || h.ExporterName.Source != cusapi.SourceORG ||
		h.DeclaringUnitCode.Value != "3101980001" || h.Conveyance.Value != "MU587" || h.Voyage.Value != "2026-12-24" || h.Packs.Value != "6" ||
		h.GrossKg.Value != "300" || h.PackageType.Value != "CT" || h.OverseasConsignee.Value != "NEW YORK CONSIGNEE INC" || h.PortOfLoading.Value != "CNPVG" ||
		h.Marks != (cusapi.Field{Value: "N/M", Source: cusapi.SourceDefault}) || len(v.Problems) == 0 || v.Document.DocumentID != "DOC-HAWB-A" {
		t.Fatalf("the draft: %+v %v", v, err)
	}
	prepare := func(command string, revision int64) error {
		_, err := m.PrepareDeclarationVersion(ctx, cusapi.PrepareDeclarationVersion{CommandID: command, TenantID: tenant, ActorID: "docs-2", DeclarationID: "DECL-A",
			ExpectedRevision: revision, OccurredAt: now()})
		return err
	}
	if err = prepare("prepare-incomplete", 1); !errors.Is(err, cusapi.ErrRejected) || !strings.Contains(err.Error(), "CUS_DECLARATION_INCOMPLETE") ||
		!strings.Contains(err.Error(), "trade_mode is missing") {
		t.Fatalf("an incomplete draft prepared: %v", err)
	}
	save := func(command string, revision int64, data cusapi.DeclarationData, reason string) error {
		_, err := m.SaveDeclarationDraft(ctx, cusapi.SaveDeclarationDraft{CommandID: command, TenantID: tenant, ActorID: "docs-1", DeclarationID: "DECL-A",
			ExpectedRevision: revision, Data: data, Reason: reason, OccurredAt: now()})
		return err
	}
	if err = save("save-1", 1, laptops("12000"), ""); err != nil {
		t.Fatal(err)
	}
	w.house.set("MU589")
	if err = prepare("prepare-changed", 2); !errors.Is(err, cusapi.ErrRejected) || !strings.Contains(err.Error(), "CUS_SOURCES_CHANGED") ||
		!strings.Contains(err.Error(), `header.conveyance.value: "MU587" -> "MU589"`) {
		t.Fatalf("prepared after the flight changed: %v", err)
	}
	if err = save("save-2", 2, laptops("12000"), ""); err != nil {
		t.Fatal(err)
	}
	if err = prepare("prepare-1", 3); err != nil {
		t.Fatal(err)
	}
	v, _ = m.GetDeclarationVersion(ctx, cusapi.GetDeclarationVersion{TenantID: tenant, DeclarationID: "DECL-A", Version: 1})
	if v.Status != cusapi.VersionPrepared || len(v.SHA256) != 64 || v.Header.Conveyance.Value != "MU589" || len(v.Problems) != 0 {
		t.Fatalf("v1 prepared: %+v", v)
	}

	// the hand-over: the PDF the broker gets, its digest recorded
	pdf, err := m.RenderDeclarationVersion(ctx, cusapi.RenderDeclarationVersion{TenantID: tenant, DeclarationID: "DECL-A", Version: 1})
	again, _ := m.RenderDeclarationVersion(ctx, cusapi.RenderDeclarationVersion{TenantID: tenant, DeclarationID: "DECL-A", Version: 1})
	sum := sha256.Sum256(pdf.PDF)
	if err != nil || !strings.HasPrefix(string(pdf.PDF), "%PDF-1.4") || pdf.SHA256 != hex.EncodeToString(sum[:]) || again.SHA256 != pdf.SHA256 ||
		pdf.Template != "IDP-CUS-DECL-V1" {
		t.Fatalf("the PDF: %s %s %v", pdf.SHA256, again.SHA256, err)
	}
	handOver := func(command, id string, revision int64) error {
		_, err := m.HandOverDeclaration(ctx, cusapi.HandOverDeclaration{CommandID: command, TenantID: tenant, ActorID: "docs-1", DeclarationID: "DECL-A",
			ExpectedRevision: revision, SubmissionID: id, OccurredAt: now()})
		return err
	}
	outcome := func(command, id string, revision int64, o, evidence, reason string) error {
		_, err := m.RecordHandOverOutcome(ctx, cusapi.RecordHandOverOutcome{CommandID: command, TenantID: tenant, ActorID: "docs-1", SubmissionID: id,
			ExpectedRevision: revision, Outcome: o, EvidenceRef: evidence, Reason: reason, OccurredAt: now()})
		return err
	}
	if _, err = m.HandOverDeclaration(ctx, cusapi.HandOverDeclaration{CommandID: "hand-early", TenantID: tenant, ActorID: "docs-1", DeclarationID: "DECL-A",
		ExpectedRevision: 4, SubmissionID: "HO-E", OccurredAt: now().Add(-time.Hour)}); !errors.Is(err, cusapi.ErrRejected) ||
		!strings.Contains(err.Error(), "CUS_OUT_OF_ORDER") {
		t.Fatalf("a hand-over dated before its version was prepared: %v", err)
	}
	if err = handOver("hand-1", "HO-1", 4); err != nil {
		t.Fatal(err)
	}
	d, _ := m.GetExportDeclaration(ctx, cusapi.GetExportDeclaration{TenantID: tenant, DeclarationID: "DECL-A"})
	if d.Status != cusapi.DeclarationStatusSubmitted || len(d.HandOvers) != 1 || d.HandOvers[0].PDFSHA256 != pdf.SHA256 ||
		d.HandOvers[0].BrokerCustomsCode != "3101980001" || d.HandOvers[0].CapabilityVersion != 1 || d.HandOvers[0].Status != cusapi.SubmissionSent {
		t.Fatalf("handed over: %+v", d)
	}
	if err = handOver("hand-again", "HO-X", 5); !errors.Is(err, cusapi.ErrRejected) || !strings.Contains(err.Error(), "CUS_HANDED_OVER") {
		t.Fatalf("a second hand-over: %v", err)
	}
	if err = save("save-handed", 5, laptops("12000"), "a correction"); !errors.Is(err, cusapi.ErrRejected) || !strings.Contains(err.Error(), "CUS_HANDED_OVER") {
		t.Fatalf("a new version while handed over: %v", err)
	}
	if err = outcome("unknown", "HO-1", 5, cusapi.OutcomeUnknown, "", ""); err != nil {
		t.Fatal(err)
	}
	if err = handOver("hand-unknown", "HO-X", 6); !errors.Is(err, cusapi.ErrRejected) {
		t.Fatalf("a hand-over while the first is UNKNOWN: %v", err)
	}
	if err = outcome("not-received", "HO-1", 6, cusapi.OutcomeNotReceived, "the broker's mail of 10:20", "the broker has no such mail"); err != nil {
		t.Fatal(err)
	}
	if err = save("save-v2", 7, laptops("12000.00"), "the total as the invoice writes it"); err != nil {
		t.Fatal(err)
	}
	if err = prepare("prepare-2", 8); err != nil {
		t.Fatal(err)
	}
	if later, err := m.RenderDeclarationVersion(ctx, cusapi.RenderDeclarationVersion{TenantID: tenant, DeclarationID: "DECL-A", Version: 1}); err != nil ||
		later.SHA256 != pdf.SHA256 || later.Status != cusapi.VersionSuperseded {
		t.Fatalf("v1's PDF once v2 is prepared: %s, handed over %s: %v", later.SHA256, pdf.SHA256, err)
	}
	v, _ = m.GetDeclarationVersion(ctx, cusapi.GetDeclarationVersion{TenantID: tenant, DeclarationID: "DECL-A", Version: 2})
	if v.Status != cusapi.VersionPrepared || v.Reason != "the total as the invoice writes it" || len(v.Changes) != 1 ||
		v.Changes[0] != (cusapi.Change{Field: "header.total_amount.value", From: "12000", To: "12000.00"}) {
		t.Fatalf("v2 and its changes: %+v", v)
	}

	// blocked while the capability is suspended; handed over once it is recorded again; received
	if _, err = m.SuspendFilingCapability(ctx, cusapi.SuspendFilingCapability{CommandID: "suspend", TenantID: tenant, ActorID: "admin-1", LegalEntityID: "LE",
		FilingKind: cusapi.KindExportDeclaration, Reason: "the broker's credit was downgraded"}); err != nil {
		t.Fatal(err)
	}
	blockedCmd := cusapi.HandOverDeclaration{CommandID: "hand-blocked", TenantID: tenant, ActorID: "docs-1", DeclarationID: "DECL-A", ExpectedRevision: 9,
		SubmissionID: "HO-2", OccurredAt: now()}
	for _, what := range []string{"a hand-over while suspended", "the same command sent again"} {
		if _, err = m.HandOverDeclaration(ctx, blockedCmd); !errors.Is(err, cusapi.ErrRejected) || !strings.Contains(err.Error(), "CUS_FILING_BLOCKED") {
			t.Fatalf("%s: %v", what, err)
		}
	}
	w.capability(t, "cap-again", "the downgrade was lifted")
	if err = handOver("hand-2", "HO-3", 10); err != nil {
		t.Fatal(err)
	}
	if err = outcome("received", "HO-3", 11, cusapi.OutcomeAcknowledged, "the broker's receipt R-88", ""); err != nil {
		t.Fatal(err)
	}
	d, _ = m.GetExportDeclaration(ctx, cusapi.GetExportDeclaration{TenantID: tenant, DeclarationID: "DECL-A"})
	statuses := []string{}
	for _, x := range d.HandOvers {
		statuses = append(statuses, x.SubmissionID+" "+x.Status)
	}
	if d.Status != cusapi.DeclarationStatusSubmitted || d.Revision != 12 || strings.Join(statuses, ", ") != "HO-1 FAILED, HO-2 BLOCKED, HO-3 ACKNOWLEDGED" ||
		!strings.Contains(d.HandOvers[1].BlockReason, "CUS_BROKER_NOT_IN_CAPABILITY") || d.HandOvers[2].CapabilityVersion != 3 {
		t.Fatalf("the hand-overs: %+v", d)
	}
	if list, err := m.ListDeclarationsOfCase(ctx, cusapi.ListDeclarationsOfCase{TenantID: tenant, CaseID: "CC-A"}); err != nil || len(list) != 1 {
		t.Fatalf("the case's declarations: %+v %v", list, err)
	}
	if err = save("save-received", 12, laptops("12000"), "a correction"); !errors.Is(err, cusapi.ErrRejected) || !strings.Contains(err.Error(), "CUS_HANDED_OVER") {
		t.Fatalf("a new version once received: %v", err)
	}

	// each database rule, written by hand
	fixture, err := w.platform.newDB()
	if err != nil {
		t.Fatal(err)
	}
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
	const decl = `INSERT INTO cargo_cus.export_declaration (tenant_id,declaration_id,case_id,shipment_id,created_by,created_at,entered_at,updated_at) VALUES `
	const version = `INSERT INTO cargo_cus.declaration_version (tenant_id,declaration_id,version,status,content,reason,drafted_by,drafted_at,draft_entered_at) VALUES `
	const sub = `INSERT INTO cargo_cus.filing_submission (tenant_id,submission_id,declaration_id,version,broker_party_id,broker_customs_code,capability_version,
        status,pdf_sha256,block_reason,sent_by,sent_at,entered_at) VALUES `
	sha := strings.Repeat("ab", 32)
	raw("a declaration of another shipment than its case's", "23514 export_declaration_of_case", decl+`($1,'D-Z','CC-A','SH-Z','x',now(),now(),now())`)
	raw("a declaration's case changed", "42501 ", `UPDATE cargo_cus.export_declaration SET case_id='CC-B', revision=revision+1 WHERE tenant_id=$1`)
	raw("a declaration written without its revision", "23514 export_declaration_revision", `UPDATE cargo_cus.export_declaration SET updated_at=now() WHERE tenant_id=$1`)
	raw("a prepared version's content changed", "23514 declaration_version_frozen",
		`UPDATE cargo_cus.declaration_version SET content='{"x":1}' WHERE tenant_id=$1 AND version=2`)
	raw("a superseded version prepared again", "23514 declaration_version_frozen",
		`UPDATE cargo_cus.declaration_version SET status='PREPARED' WHERE tenant_id=$1 AND version=1`)
	raw("a version added while handed over", "23514 declaration_version_next", version+`($1,'DECL-A',3,'DRAFT','{}','x','x',now(),now())`)
	raw("a version added as prepared", "23514 declaration_version_next",
		decl+`($1,'D-Y','CC-A','SH-A','x',now(),now(),now())`, version+`($1,'D-Y',1,'PREPARED','{}',NULL,'x',now(),now())`)
	raw("a version without a reason", "23514 declaration_version_reason",
		decl+`($1,'D-Y','CC-A','SH-A','x',now(),now(),now())`, version+`($1,'D-Y',1,'DRAFT','{}',NULL,'x',now(),now())`,
		`UPDATE cargo_cus.declaration_version SET status='PREPARED', sha256='`+sha+`', prepared_by='x', prepared_at=now(), prepared_entered_at=now() WHERE tenant_id=$1 AND declaration_id='D-Y'`,
		version+`($1,'D-Y',2,'DRAFT','{}',NULL,'x',now(),now())`)
	raw("a version prepared without its digest", "23514 declaration_version_prepared",
		decl+`($1,'D-Y','CC-A','SH-A','x',now(),now(),now())`, version+`($1,'D-Y',1,'DRAFT','{}',NULL,'x',now(),now())`,
		`UPDATE cargo_cus.declaration_version SET status='PREPARED' WHERE tenant_id=$1 AND declaration_id='D-Y'`)
	raw("a hand-over of a draft", "23514 filing_submission_of_version",
		decl+`($1,'D-Y','CC-A','SH-A','x',now(),now(),now())`, version+`($1,'D-Y',1,'DRAFT','{}',NULL,'x',now(),now())`,
		sub+`($1,'HO-Y','D-Y',1,'broker-1','3101980001',3,'SENT','`+sha+`',NULL,'x',now(),now())`)
	raw("a hand-over of a superseded version", "23514 filing_submission_of_version",
		sub+`($1,'HO-Y','DECL-A',1,'broker-1','3101980001',3,'SENT','`+sha+`',NULL,'x',now(),now())`)
	raw("a hand-over to another broker", "23514 filing_submission_of_version",
		sub+`($1,'HO-Y','DECL-A',2,'broker-2','3101980002',3,'SENT','`+sha+`',NULL,'x',now(),now())`)
	raw("a second live hand-over", "23505 filing_submission_one_live", sub+`($1,'HO-Y','DECL-A',2,'broker-1','3101980001',3,'SENT','`+sha+`',NULL,'x',now(),now())`)
	raw("a hand-over against a superseded capability", "23514 filing_submission_broker_in_force",
		`INSERT INTO cargo_cus.submission_outcome (tenant_id,submission_id,outcome_no,outcome,evidence_reference,reason,recorded_by,recorded_at,entered_at)
         VALUES ($1,'HO-3',2,'FAILED','x','x','x',now(),now())`, `UPDATE cargo_cus.filing_submission SET status='FAILED' WHERE tenant_id=$1 AND submission_id='HO-3'`,
		sub+`($1,'HO-Y','DECL-A',2,'broker-1','3101980001',1,'SENT','`+sha+`',NULL,'x',now(),now())`)
	raw("a hand-over named blocked without why", "23514 filing_submission_blocked", sub+`($1,'HO-Y','DECL-A',2,'broker-1',NULL,NULL,'BLOCKED',NULL,NULL,'x',now(),now())`)
	raw("a hand-over's status without its outcome", "23514 filing_submission_outcomes",
		`UPDATE cargo_cus.filing_submission SET status='FAILED' WHERE tenant_id=$1 AND submission_id='HO-3'`)
	raw("an outcome a received hand-over does not take", "23514 filing_submission_outcomes",
		`INSERT INTO cargo_cus.submission_outcome (tenant_id,submission_id,outcome_no,outcome,recorded_by,recorded_at,entered_at) VALUES ($1,'HO-3',2,'UNKNOWN','x',now(),now())`,
		`UPDATE cargo_cus.filing_submission SET status='UNKNOWN' WHERE tenant_id=$1 AND submission_id='HO-3'`)
	raw("an outcome that skips one", "23514 submission_outcome_next",
		`INSERT INTO cargo_cus.submission_outcome (tenant_id,submission_id,outcome_no,outcome,recorded_by,recorded_at,entered_at) VALUES ($1,'HO-3',3,'UNKNOWN','x',now(),now())`)
	raw("a receipt without its evidence", "23514 submission_outcome_evidence",
		`INSERT INTO cargo_cus.submission_outcome (tenant_id,submission_id,outcome_no,outcome,recorded_by,recorded_at,entered_at) VALUES ($1,'HO-3',2,'ACKNOWLEDGED','x',now(),now())`)
	raw("a failure without its reason", "23514 submission_outcome_reason",
		`INSERT INTO cargo_cus.submission_outcome (tenant_id,submission_id,outcome_no,outcome,evidence_reference,recorded_by,recorded_at,entered_at) VALUES ($1,'HO-3',2,'FAILED','x','x',now(),now())`)
	raw("a prepared version superseded with none later prepared", "23514 declaration_versions_ordered",
		`UPDATE cargo_cus.declaration_version SET status='SUPERSEDED' WHERE tenant_id=$1 AND declaration_id='DECL-A' AND version=2`)
	raw("a declaration without its first version", "23514 export_declaration_versions", decl+`($1,'D-Q','CC-A','SH-A','x',now(),now(),now())`)
	raw("a draft prepared before it was drafted", "23514 declaration_version_draft",
		decl+`($1,'D-Y','CC-A','SH-A','x',now(),now(),now())`, version+`($1,'D-Y',1,'DRAFT','{}',NULL,'x',now(),now())`,
		`UPDATE cargo_cus.declaration_version SET status='PREPARED', sha256='`+sha+`', prepared_by='x', prepared_at=now() - interval '1 day', prepared_entered_at=now()
         WHERE tenant_id=$1 AND declaration_id='D-Y'`)
	raw("a hand-over dated before its version was prepared", "23514 filing_submission_time",
		sub+`($1,'HO-Y','DECL-A',2,'broker-1','3101980001',3,'SENT','`+sha+`',NULL,'x',now() - interval '10 days',now())`)
	// recheck of V2.149, N4: the clauses no other direct write reaches
	prepared := []string{decl + `($1,'D-Y','CC-A','SH-A','x',now(),now(),now())`, version + `($1,'D-Y',1,'DRAFT','{}',NULL,'x',now(),now())`,
		`UPDATE cargo_cus.declaration_version SET status='PREPARED', sha256='` + sha + `', prepared_by='x', prepared_at=now(), prepared_entered_at=now()
         WHERE tenant_id=$1 AND declaration_id='D-Y'`}
	raw("the next version dated before the last was prepared", "23514 declaration_version_next",
		append(prepared, version+`($1,'D-Y',2,'DRAFT','{}','x','x',now() - interval '1 day',now())`)...)
	raw("a hand-over dated before what became of an earlier one", "23514 filing_submission_time", append(prepared,
		sub+`($1,'HO-Y1','D-Y',1,'broker-1','3101980001',3,'SENT','`+sha+`',NULL,'x',now(),now())`,
		`INSERT INTO cargo_cus.submission_outcome (tenant_id,submission_id,outcome_no,outcome,evidence_reference,reason,recorded_by,recorded_at,entered_at)
         VALUES ($1,'HO-Y1',1,'FAILED','x','x','x',now() + interval '1 hour',now())`,
		`UPDATE cargo_cus.filing_submission SET status='FAILED' WHERE tenant_id=$1 AND submission_id='HO-Y1'`,
		sub+`($1,'HO-Y2','D-Y',1,'broker-1','3101980001',3,'SENT','`+sha+`',NULL,'x',now(),now())`)...)
	raw("what a hand-over names changed", "42501 ", `UPDATE cargo_cus.filing_submission SET pdf_sha256='`+strings.Repeat("cd", 32)+`' WHERE tenant_id=$1`)
	raw("an outcome changed", "42501 ", `UPDATE cargo_cus.submission_outcome SET reason='x' WHERE tenant_id=$1`)
	raw("a version removed", "42501 ", `DELETE FROM cargo_cus.declaration_version WHERE tenant_id=$1`)
	if dsn := os.Getenv("IDP_CARGO_MIGRATOR_DSN"); dsn != "" {
		conn, err := pgx.Connect(ctx, dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close(ctx)
		for change, want := range map[string]string{
			`UPDATE cargo_cus.filing_submission SET pdf_sha256='` + strings.Repeat("cd", 32) + `' WHERE tenant_id=$1`: "filing_submission_frozen",
			`UPDATE cargo_cus.submission_outcome SET reason='x' WHERE tenant_id=$1`:                                   "cus_immutable",
			`DELETE FROM cargo_cus.declaration_version WHERE tenant_id=$1`:                                            "cus_immutable",
			`DELETE FROM cargo_cus.filing_submission WHERE tenant_id=$1`:                                              "cus_immutable",
			`DELETE FROM cargo_cus.export_declaration WHERE tenant_id=$1`:                                             "cus_immutable",
			`UPDATE cargo_cus.export_declaration SET case_id='CC-B', revision=revision+1 WHERE tenant_id=$1`:          "export_declaration_revision",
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
}

// V2.149: hand-overs of one declaration racing: one is handed over, the others are refused or conflict, never a fault.
func TestCustomsHandOverRacesV2149(t *testing.T) {
	w := newDeclarationWorld(t)
	ctx, tenant, m := w.ctx, w.tenant, w.cus
	now := func() time.Time { return time.Now().UTC() }
	if _, err := m.DraftExportDeclaration(ctx, cusapi.DraftExportDeclaration{CommandID: "draft", TenantID: tenant, ActorID: "docs-1", CaseID: "CC-A",
		DeclarationID: "DECL-A", Data: laptops("12000"), OccurredAt: now()}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.PrepareDeclarationVersion(ctx, cusapi.PrepareDeclarationVersion{CommandID: "prepare", TenantID: tenant, ActorID: "docs-2", DeclarationID: "DECL-A",
		ExpectedRevision: 1, OccurredAt: now()}); err != nil {
		t.Fatal(err)
	}
	const n = 6
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = m.HandOverDeclaration(ctx, cusapi.HandOverDeclaration{CommandID: fmt.Sprintf("hand-%d", i), TenantID: tenant, ActorID: "docs-1",
				DeclarationID: "DECL-A", ExpectedRevision: 2, SubmissionID: fmt.Sprintf("HO-%d", i), OccurredAt: now()})
		}()
	}
	wg.Wait()
	handed := 0
	for i, err := range errs {
		switch {
		case err == nil:
			handed++
		case !errors.Is(err, cusapi.ErrConflict):
			t.Fatalf("hand-over %d: %v", i, err)
		}
	}
	d, err := m.GetExportDeclaration(ctx, cusapi.GetExportDeclaration{TenantID: tenant, DeclarationID: "DECL-A"})
	if handed != 1 || err != nil || len(d.HandOvers) != 1 || d.Revision != 3 {
		t.Fatalf("%d handed over: %+v %v", handed, d, err)
	}

	// review of V2.149, M1: a cancelled case's declarations are no longer saved, prepared or handed over
	if _, err = m.DraftExportDeclaration(ctx, cusapi.DraftExportDeclaration{CommandID: "draft-B", TenantID: tenant, ActorID: "docs-1", CaseID: "CC-A",
		DeclarationID: "DECL-B", Data: laptops("12000"), OccurredAt: now()}); err != nil {
		t.Fatal(err)
	}
	c, err := m.GetCustomsCase(ctx, cusapi.GetCustomsCase{TenantID: tenant, CaseID: "CC-A"})
	if err != nil {
		t.Fatal(err)
	}
	// V2.150: a case handed over is not cancelled; once the hand-over failed, it is
	if _, err = m.CancelCustomsCase(ctx, cusapi.CancelCustomsCase{CommandID: "cancel-filed", TenantID: tenant, ActorID: "docs-1", CaseID: "CC-A",
		ExpectedRevision: c.Revision, Reason: "the customer files it itself", OccurredAt: now()}); !errors.Is(err, cusapi.ErrRejected) ||
		!strings.Contains(err.Error(), "CUS_CASE_FILED") {
		t.Fatalf("a case handed over cancelled: %v", err)
	}
	if _, err = m.RecordHandOverOutcome(ctx, cusapi.RecordHandOverOutcome{CommandID: "failed", TenantID: tenant, ActorID: "docs-1",
		SubmissionID: d.HandOvers[0].SubmissionID, ExpectedRevision: 3, Outcome: cusapi.OutcomeFailed, EvidenceRef: "the broker's portal",
		Reason: "rejected by the broker's system", OccurredAt: now()}); err != nil {
		t.Fatal(err)
	}
	if _, err = m.CancelCustomsCase(ctx, cusapi.CancelCustomsCase{CommandID: "cancel-A", TenantID: tenant, ActorID: "docs-1", CaseID: "CC-A",
		ExpectedRevision: c.Revision, Reason: "the customer files it itself", OccurredAt: now()}); err != nil {
		t.Fatal(err)
	}
	if _, err = m.SaveDeclarationDraft(ctx, cusapi.SaveDeclarationDraft{CommandID: "save-B", TenantID: tenant, ActorID: "docs-1", DeclarationID: "DECL-B",
		ExpectedRevision: 1, Data: laptops("12000"), OccurredAt: now()}); !errors.Is(err, cusapi.ErrRejected) || !strings.Contains(err.Error(), "CUS_CASE_NOT_IN_PROGRESS") {
		t.Fatalf("a draft of a cancelled case saved: %v", err)
	}
	if _, err = m.PrepareDeclarationVersion(ctx, cusapi.PrepareDeclarationVersion{CommandID: "prepare-B", TenantID: tenant, ActorID: "docs-2",
		DeclarationID: "DECL-B", ExpectedRevision: 1, OccurredAt: now()}); !errors.Is(err, cusapi.ErrRejected) || !strings.Contains(err.Error(), "CUS_CASE_NOT_IN_PROGRESS") {
		t.Fatalf("a draft of a cancelled case prepared: %v", err)
	}
	fixture, err := w.platform.newDB()
	if err != nil {
		t.Fatal(err)
	}
	err = (bento.TenantTransactor{DB: fixture, Tenant: tenant}).WithinTransaction(ctx, func(txCtx context.Context) error {
		e, err := fixture.RequireExecutor(txCtx)
		if err == nil {
			_, err = e.Exec(txCtx, `UPDATE cargo_cus.declaration_version SET content='{"x":1}' WHERE tenant_id=$1 AND declaration_id='DECL-B'`, tenant)
		}
		return err
	})
	var pg *pgconn.PgError
	if !errors.As(err, &pg) || pg.ConstraintName != "declaration_version_draft" {
		t.Fatalf("a draft of a cancelled case written by hand: %v", err)
	}
}
