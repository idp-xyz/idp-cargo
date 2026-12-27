//go:build integration

package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	cusmodule "go.idp.xyz/idp-cargo/internal/contexts/cus"
	cusapi "go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	orgapi "go.idp.xyz/idp-cargo/internal/contexts/org/api"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
)

// manifestStandIn is DOC and the time limit for the house manifests' tests: the facts of a house document and the
// limit a test sets; CUS's other sources are the platform's.
type manifestStandIn struct {
	*CUSSources
	mu       sync.Mutex
	facts    map[string]cusapi.HouseDocumentManifestFacts
	deadline time.Time
	unknown  cusapi.ManifestTimeLimit // answered while no limit is set
}

func (s *manifestStandIn) HouseDocumentForManifest(_ context.Context, _, id string) (cusapi.HouseDocumentManifestFacts, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.facts[id]
	if !ok {
		return f, fmt.Errorf("%w: %s", cusapi.ErrNotFound, id)
	}
	return f, nil
}

func (s *manifestStandIn) ManifestDeadline(context.Context, string, string, string) (cusapi.ManifestTimeLimit, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.deadline.IsZero() {
		return s.unknown, nil
	}
	return cusapi.ManifestTimeLimit{At: s.deadline, Source: "the test's limit"}, nil
}

// Shipment, Order and Party answer FUL's, COM's and ORG's part of an exporter's customs case of any shipment.
func (s *manifestStandIn) Shipment(_ context.Context, _, id string) (cusapi.ShipmentFacts, error) {
	return cusapi.ShipmentFacts{ShipmentID: id, LegalEntityID: "LE", OrderIDs: []string{"O-1"}}, nil
}

func (s *manifestStandIn) Order(_ context.Context, _, id string) (cusapi.OrderFacts, error) {
	return cusapi.OrderFacts{OrderID: id, Arrangement: "EXPORTER", ShipperPartyID: "broker-1"}, nil
}

func (s *manifestStandIn) Party(ctx context.Context, tenant, id string) (cusapi.PartyFacts, error) {
	p, err := s.CUSSources.Party(ctx, tenant, id)
	if err == nil && id == "broker-1" {
		p.Identifiers = map[string]string{"CN_USCC": "91350100M000100Y43"}
	}
	return p, err
}

func (s *manifestStandIn) set(id string, f cusapi.HouseDocumentManifestFacts) {
	s.mu.Lock()
	s.facts[id] = f
	s.mu.Unlock()
}

func (s *manifestStandIn) limit(at time.Time) { s.mu.Lock(); s.deadline = at; s.mu.Unlock() }

// houseFacts is a house bill's data under a master, version v of DOC's document.
func houseFacts(document string, version int, master string, packs int64) cusapi.HouseDocumentManifestFacts {
	return cusapi.HouseDocumentManifestFacts{DocumentID: document, Version: version, SHA256: strings.Repeat(fmt.Sprint(version%10), 64), DocumentKind: "HBL",
		Mode: "SEA", ShipmentID: "SH-" + document, LegalEntityID: "LE", HouseNumber: "HB-" + document, MasterNumber: master,
		Shipper:   cusapi.ManifestPartyFacts{Name: "SHANGHAI EXAMPLE TRADING", Country: "CN", Phone: "+86 21 5555 0000", Address: "1 Road, Shanghai", Identifiers: map[string]string{"CN_USCC": "91350100M000100Y43"}},
		Consignee: cusapi.ManifestPartyFacts{Name: "HAMBURG IMPORTS GMBH", Country: "DE", Address: "Hamburg", Identifiers: map[string]string{"REGISTRATION": "HRB12345"}},
		Packs:     packs, PackageType: "CT", GrossGrams: 300_000, Description: "LAPTOPS", PortOfLoading: "CNSHA", PortOfDischarge: "DEHAM", Conveyance: "EVER GIVEN",
		Voyage: "0123E"}
}

type manifestWorld struct {
	ctx      context.Context
	tenant   string
	cus      *cusmodule.Module
	docs     *manifestStandIn
	platform *Platform
}

func newManifestWorld(t *testing.T) manifestWorld {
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
	sources, err := NewCUSSources(fulModule, comModule, orgModule, nil)
	if err != nil {
		t.Fatal(err)
	}
	docs := &manifestStandIn{CUSSources: sources, facts: map[string]cusapi.HouseDocumentManifestFacts{}}
	cusModule, err := platform.CUS(docs, allowAll{})
	if err != nil {
		t.Fatal(err)
	}
	tenant := uniqueTenant("cargo-manifests-")
	seedORG(t, platform, tenant, "trans-1", "broker-1")
	at := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Microsecond)
	p, err := orgModule.GetPartyIdentity(ctx, orgapi.GetPartyIdentity{TenantID: tenant, PartyID: "trans-1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = orgModule.RecordPartyIdentifier(ctx, orgapi.RecordPartyIdentifier{CommandID: "id-trans", TenantID: tenant, ActorID: "md-1", PartyID: "trans-1",
		ExpectedRevision: p.Revision, Type: orgapi.IdentifierCNCustoms, Country: "CN", Value: "3101980002", EvidenceRef: "registry"}); err != nil {
		t.Fatal(err)
	}
	if _, err = orgModule.ApproveRole(ctx, orgapi.ApproveRole{CommandID: "trans-role", TenantID: tenant, ActorID: "org-officer", LegalEntityID: "LE",
		PartyID: "trans-1", ExpectedRevision: p.Revision + 1, RoleCode: orgapi.RoleManifestTransmitter, ValidFrom: at, EvidenceRef: "agreement", OccurredAt: at}); err != nil {
		t.Fatal(err)
	}
	if _, err = cusModule.RecordFilingCapability(ctx, cusapi.RecordFilingCapability{CommandID: "cap-hm", TenantID: tenant, ActorID: "admin-1", LegalEntityID: "LE",
		FilingKind: cusapi.KindHouseManifest, Level: cusapi.LevelL1,
		Brokers: []cusapi.CapabilityBroker{{PartyID: "trans-1", ValidFrom: at, EvidenceRef: "舱单传输人备案"}}}); err != nil {
		t.Fatal(err)
	}
	return manifestWorld{ctx: ctx, tenant: tenant, cus: cusModule, docs: docs, platform: platform}
}

// 验收标准_阶段7_报关与舱单.md 六 V2.151 1-4 (V2.152 here) with 十五 and 十六: a house manifest opened from DOC's approved
// house bill, prepared and handed over to the transmitter, filed; changed by DOC, after the time limit with its change
// application; returned; deleted when the house bill is cancelled; one never handed over ended; a hand-over blocked;
// each database rule written by hand.
func TestHouseManifestsV2152(t *testing.T) {
	w := newManifestWorld(t)
	ctx, tenant, m := w.ctx, w.tenant, w.cus
	now := func() time.Time { return time.Now().UTC() }
	refused := func(err error, code string) bool {
		return errors.Is(err, cusapi.ErrRejected) && strings.Contains(err.Error(), code)
	}
	reconcile := func(command, document string) cusapi.ManifestResult {
		t.Helper()
		r, err := m.ReconcileHouseManifests(ctx, cusapi.ReconcileHouseManifests{CommandID: command, TenantID: tenant, ActorID: "worker", DocumentID: document,
			OccurredAt: now()})
		if err != nil {
			t.Fatalf("reconcile %s: %v", command, err)
		}
		return r
	}
	get := func(id string) cusapi.HouseManifest {
		t.Helper()
		x, err := m.GetHouseManifest(ctx, cusapi.GetHouseManifest{TenantID: tenant, ManifestID: id})
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	prepare := func(command, id string) error {
		_, err := m.PrepareHouseManifest(ctx, cusapi.PrepareHouseManifest{CommandID: command, TenantID: tenant, ActorID: "docs-2", ManifestID: id,
			ExpectedRevision: get(id).Revision, OccurredAt: now()})
		return err
	}
	handOverWith := func(command, id, submission, transmitter string, change *cusapi.ChangeApplication) error {
		_, err := m.HandOverHouseManifest(ctx, cusapi.HandOverHouseManifest{CommandID: command, TenantID: tenant, ActorID: "docs-1", ManifestID: id,
			ExpectedRevision: get(id).Revision, SubmissionID: submission, TransmitterPartyID: transmitter, Change: change, OccurredAt: now()})
		return err
	}
	handOver := func(command, id, submission, transmitter string) error {
		return handOverWith(command, id, submission, transmitter, nil)
	}
	receipt := func(command, id, submission, kind, house string) (cusapi.ManifestResult, error) {
		r := cusapi.RecordManifestReceipt{CommandID: command, TenantID: tenant, ActorID: "docs-1", ManifestID: id, ReceiptID: "R-" + command,
			SubmissionID: submission, Kind: kind, Source: cusapi.ReceiptSourceTransmitter, MessageID: "M-" + command, CustomsAt: now(), HouseNumber: house,
			EvidenceRef: "transmitter mail", EvidenceSHA256: strings.Repeat("ef", 32), OccurredAt: now()}
		if kind == cusapi.ManifestReceiptReturned {
			r.Reason = "收货人代码有误"
		}
		return m.RecordManifestReceipt(ctx, r)
	}

	// DOC's house bill not approved yet: nothing; approved: a manifest opened, its first version a draft
	w.docs.set("HBL-1", cusapi.HouseDocumentManifestFacts{DocumentID: "HBL-1", DocumentKind: "HBL", Mode: "SEA", ShipmentID: "SH-1", LegalEntityID: "LE"})
	if r := reconcile("rec-0", "HBL-1"); len(r.Manifests) != 0 || r.ManifestID != "" {
		t.Fatalf("a house bill not approved: %+v", r)
	}
	w.docs.set("HBL-1", houseFacts("HBL-1", 1, "MB-1", 6))
	w.docs.limit(now().Add(-time.Hour)) // the filing late already: no change application for the first filing
	r := reconcile("rec-1", "HBL-1")
	if len(r.Manifests) != 1 {
		t.Fatalf("opened: %+v", r)
	}
	id := r.Manifests[0]
	x := get(id)
	if x.Level != cusapi.LevelL1 || x.Status != cusapi.ManifestOpen || !x.NeedsUpdate || x.Versions[0].Content.Consignee.Code != "9999HRB12345" ||
		x.Versions[0].Content.Shipper.Phone == "" || len(x.Versions[0].Problems) != 0 || x.FilingStatus != cusapi.ManifestNotFiled {
		t.Fatalf("the manifest: %+v", x)
	}
	if row := manifestListHolds(t, ctx, m, tenant)[id]; row.DeadlineSource != "the test's limit" || !row.DeadlineAt.Before(now()) { // V2.192: the limit in force
		t.Fatalf("its row: %+v", row)
	}
	if again := reconcile("rec-1b", "HBL-1"); len(again.Manifests) != 0 {
		t.Fatalf("the same data again: %+v", again)
	}
	todo, err := m.ListHouseManifestsToUpdate(ctx, cusapi.ListHouseManifestsToUpdate{TenantID: tenant})
	if err != nil || len(todo) != 1 || todo[0].ManifestID != id {
		t.Fatalf("the to-do: %d %v", len(todo), err)
	}
	// prepared and handed over; a second hand-over waits; filed by customs' acceptance
	if err = prepare("prep-1", id); err != nil {
		t.Fatal(err)
	}
	if row := manifestListHolds(t, ctx, m, tenant)[id]; row.DeadlineSource != "the test's limit" || row.NeedsUpdate || !row.ToHandOver { // V2.192: it runs until the hand-over (二十三之三)
		t.Fatalf("its row, prepared: %+v", row)
	}
	if err = handOver("hand-1", id, "HMS-1", "trans-1"); err != nil {
		t.Fatal(err)
	}
	x = get(id)
	pdf, err := m.RenderHouseManifestVersion(ctx, cusapi.RenderHouseManifestVersion{TenantID: tenant, ManifestID: id, Version: 1})
	if err != nil || x.HandOvers[0].PDFSHA256 != pdf.SHA256 || x.HandOvers[0].TransmitterCode != "3101980002" || x.HandOvers[0].DeadlineSource != "the test's limit" ||
		x.FilingStatus != cusapi.ManifestSubmitted || pdf.Template != "IDP-CUS-HM-V1" {
		t.Fatalf("handed over: %+v %v", x.HandOvers, err)
	}
	manifestListHolds(t, ctx, m, tenant) // V2.192
	if err = handOver("hand-x", id, "HMS-X", "trans-1"); !refused(err, "CUS_MANIFEST_PENDING") {
		t.Fatalf("a second hand-over while one waits: %v", err)
	}
	if _, err = receipt("acc-1", id, "HMS-1", cusapi.ManifestReceiptAccepted, "HB-HBL-1"); err != nil {
		t.Fatal(err)
	}
	if x = get(id); x.FilingStatus != cusapi.ManifestFiled || x.ToHandOver {
		t.Fatalf("filed: %s, to hand over %t", x.FilingStatus, x.ToHandOver)
	}
	if _, err = m.RecordManifestOutcome(ctx, cusapi.RecordManifestOutcome{CommandID: "failed-1", TenantID: tenant, ActorID: "docs-1", SubmissionID: "HMS-1",
		ExpectedRevision: x.Revision, Outcome: cusapi.OutcomeFailed, EvidenceRef: "x", Reason: "x", OccurredAt: now()}); !refused(err, "CUS_ANSWERED_BY_CUSTOMS") {
		t.Fatalf("a hand-over customs answered failed: %v", err)
	}
	manifestListHolds(t, ctx, m, tenant) // V2.192
	// DOC amends the house bill after the time limit: the next version prepared, and handed over with its change
	// application (the owner's decision, 十八 1), the filing's limit kept though the house's limit is later now
	w.docs.set("HBL-1", houseFacts("HBL-1", 2, "MB-1", 7))
	w.docs.limit(now().Add(48 * time.Hour))
	reconcile("rec-2", "HBL-1")
	if x = get(id); len(x.Versions) != 2 || x.Versions[1].Status != "DRAFT" || x.Versions[1].Content.Packs != 7 || !strings.Contains(x.Versions[1].Reason, "version 2") {
		t.Fatalf("the next version: %+v", x.Versions)
	}
	if row := manifestListHolds(t, ctx, m, tenant)[id]; !row.NeedsUpdate || !row.DeadlineAt.Before(now()) { // V2.192: the first filing's limit, kept
		t.Fatalf("its row: %+v", row)
	}
	if err = prepare("prep-2", id); err != nil {
		t.Fatal(err)
	}
	if row := manifestListHolds(t, ctx, m, tenant)[id]; row.FilingStatus != cusapi.ManifestFiled || row.NeedsUpdate || !row.ToHandOver { // V2.192: a filed one with its change prepared
		t.Fatalf("its row, the change prepared: %+v", row)
	}
	if err = handOver("hand-2-late", id, "HMS-L", "trans-1"); !refused(err, "CUS_CHANGE_APPLICATION_REQUIRED") {
		t.Fatalf("a change after the filing's limit without its application: %v", err)
	}
	app := &cusapi.ChangeApplication{Situation: "第 31 条：件数更正", EvidenceRef: "变更申请表.pdf", EvidenceSHA256: strings.Repeat("ab", 32)}
	w.docs.set("HBL-1", houseFacts("HBL-1", 3, "MB-1", 8))
	if err = handOverWith("hand-stale", id, "HMS-S", "trans-1", app); !refused(err, "CUS_SOURCES_CHANGED") {
		t.Fatalf("handed over against DOC's old data: %v", err)
	}
	w.docs.set("HBL-1", houseFacts("HBL-1", 2, "MB-1", 7))
	if err = handOverWith("hand-2", id, "HMS-2", "trans-1", app); err != nil {
		t.Fatal(err)
	}
	if x = get(id); x.HandOvers[1].Change == nil || x.HandOvers[1].Change.Situation != app.Situation || !x.HandOvers[1].DeadlineAt.After(now()) {
		t.Fatalf("the hand-over with its application: %+v", x.HandOvers[1])
	}
	manifestListHolds(t, ctx, m, tenant) // V2.192
	if _, err = receipt("ret-2", id, "HMS-2", cusapi.ManifestReceiptReturned, "HB-HBL-1"); err != nil {
		t.Fatal(err)
	}
	if x = get(id); x.FilingStatus != cusapi.ManifestReturned || x.HandOvers[1].Status != cusapi.SubmissionReturned {
		t.Fatalf("returned: %+v", x.HandOvers)
	}
	manifestListHolds(t, ctx, m, tenant) // V2.192
	if err = handOverWith("hand-again", id, "HMS-A", "trans-1", app); !refused(err, "CUS_VERSION_RETURNED") {
		t.Fatalf("the returned version again: %v", err)
	}
	// DOC refreshes the house bill back to a draft: no version approved, not cancelled: the manifest is left alone (H3)
	w.docs.set("HBL-1", cusapi.HouseDocumentManifestFacts{DocumentID: "HBL-1", DocumentKind: "HBL", Mode: "SEA", ShipmentID: "SH-1", LegalEntityID: "LE"})
	if r := reconcile("rec-draft", "HBL-1"); len(r.Manifests) != 0 {
		t.Fatalf("a house bill back to a draft changed its manifest: %+v", r)
	}
	if x = get(id); x.Status != cusapi.ManifestOpen || len(x.Versions) != 2 {
		t.Fatalf("left alone: %s, %d versions", x.Status, len(x.Versions))
	}
	// the house bill cancelled: a deletion drafted, prepared, handed over with its application; customs deletes it: ended
	w.docs.set("HBL-1", cusapi.HouseDocumentManifestFacts{DocumentID: "HBL-1", Version: 2, DocumentKind: "HBL", Mode: "SEA", ShipmentID: "SH-1", LegalEntityID: "LE",
		Cancelled: true})
	reconcile("rec-3", "HBL-1")
	if x = get(id); x.Versions[2].Purpose != cusapi.ManifestPurposeDelete {
		t.Fatalf("the deletion drafted: %+v", x.Versions[2])
	}
	manifestListHolds(t, ctx, m, tenant) // V2.192
	if err = prepare("prep-3", id); err != nil {
		t.Fatal(err)
	}
	if err = handOver("hand-3-late", id, "HMS-3", "trans-1"); !refused(err, "CUS_CHANGE_APPLICATION_REQUIRED") {
		t.Fatalf("a deletion after the filing's limit without its application: %v", err)
	}
	if err = handOverWith("hand-3", id, "HMS-3", "trans-1", app); err != nil {
		t.Fatal(err)
	}
	manifestListHolds(t, ctx, m, tenant) // V2.192
	if _, err = receipt("del-3", id, "HMS-3", cusapi.ManifestReceiptDeleted, "HB-HBL-1"); err != nil {
		t.Fatal(err)
	}
	if x = get(id); x.Status != cusapi.ManifestEnded || x.FilingStatus != cusapi.ManifestDeleted {
		t.Fatalf("deleted: %s %s", x.Status, x.FilingStatus)
	}
	manifestListHolds(t, ctx, m, tenant) // V2.192
	// another house bill, cancelled before it was handed over: ended; a third, its hand-over blocked
	w.docs.set("HBL-2", houseFacts("HBL-2", 1, "MB-1", 2))
	id2 := reconcile("rec-4", "HBL-2").Manifests[0]
	w.docs.set("HBL-2", cusapi.HouseDocumentManifestFacts{DocumentID: "HBL-2", Version: 1, DocumentKind: "HBL", Mode: "SEA", ShipmentID: "SH-2", LegalEntityID: "LE",
		Cancelled: true})
	reconcile("rec-5", "HBL-2")
	if x = get(id2); x.Status != cusapi.ManifestEnded || !strings.Contains(x.EndReason, "cancelled") {
		t.Fatalf("ended before it was filed: %+v", x)
	}
	manifestListHolds(t, ctx, m, tenant) // V2.192
	w.docs.set("HBL-3", houseFacts("HBL-3", 1, "MB-1", 3))
	w.docs.limit(time.Time{})
	id3 := reconcile("rec-6", "HBL-3").Manifests[0]
	if err = prepare("prep-6", id3); err != nil {
		t.Fatal(err)
	}
	if err = handOver("hand-blocked", id3, "HMS-B", "broker-1"); !refused(err, "CUS_FILING_BLOCKED") {
		t.Fatalf("a hand-over to a party the capability does not list: %v", err)
	}
	if x = get(id3); len(x.HandOvers) != 1 || x.HandOvers[0].Status != cusapi.SubmissionBlocked {
		t.Fatalf("blocked: %+v", x.HandOvers)
	}

	if rows := manifestListHolds(t, ctx, m, tenant); len(rows) != 3 || rows[id3].DeadlineSource != "" || !rows[id3].DeadlineAt.IsZero() { // V2.192: no limit known
		t.Fatalf("the rows: %+v", rows)
	}
	w.docs.limit(now().Add(time.Hour))
	if row := manifestListHolds(t, ctx, m, tenant)[id3]; row.DeadlineSource != "the test's limit" { // V2.192: a blocked hand-over recorded none that holds
		t.Fatalf("the row of the blocked one: %+v", row)
	}
	w.docs.limit(time.Time{})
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
				if _, err = e.Exec(txCtx, strings.ReplaceAll(sql, "$ID3", id3), tenant); err != nil {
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
	sha := strings.Repeat("ab", 32)
	const hm = `INSERT INTO cargo_cus.house_manifest (tenant_id,manifest_id,document_id,master_number,shipment_id,legal_entity_id,level,status,created_by,created_at,
        entered_at,updated_at) VALUES `
	const mv = `INSERT INTO cargo_cus.manifest_version (tenant_id,manifest_id,version,purpose,status,content,reason,drafted_by,drafted_at,draft_entered_at) VALUES `
	const ms = `INSERT INTO cargo_cus.manifest_submission (tenant_id,submission_id,manifest_id,version,transmitter_party_id,transmitter_code,capability_version,status,
        pdf_sha256,block_reason,deadline_at,deadline_source,sent_by,sent_at,entered_at) VALUES `
	const mr = `INSERT INTO cargo_cus.manifest_receipt (tenant_id,receipt_id,manifest_id,submission_id,kind,source,message_id,customs_at,house_number,
        evidence_reference,evidence_sha256,reason,recorded_by,received_at,entered_at) VALUES `
	const mc = `INSERT INTO cargo_cus.manifest_receipt_check (tenant_id,receipt_id,check_no,outcome,reason,checked_by,checked_at,entered_at) VALUES `
	const mo = `INSERT INTO cargo_cus.manifest_submission_outcome (tenant_id,submission_id,outcome_no,outcome,evidence_reference,reason,recorded_by,recorded_at,
        entered_at) VALUES `
	open := hm + `($1,'HM-X','DOC-X','MB-X','SH-X','LE','L1','OPEN','x',now(),now(),now())`
	first := mv + `($1,'HM-X',1,'FILE','DRAFT','{}',NULL,'x',now(),now())`
	prepared := `UPDATE cargo_cus.manifest_version SET status='PREPARED', sha256='` + sha + `', prepared_by='x', prepared_at=now(), prepared_entered_at=now()
        WHERE tenant_id=$1 AND manifest_id='HM-X' AND version=1`
	raw("a manifest opened ended", "23514 house_manifest_change", hm+`($1,'HM-X','DOC-X','MB-X','SH-X','LE','L1','ENDED','x',now(),now(),now())`)
	raw("a manifest without its first version", "23514 house_manifest_ended", open)
	raw("two open manifests of a house under a master", "23505 house_manifest_one_open", open, first,
		hm+`($1,'HM-Y','DOC-X','MB-X','SH-X','LE','L1','OPEN','x',now(),now(),now())`)
	raw("a manifest's house changed", "42501 ", `UPDATE cargo_cus.house_manifest SET document_id='DOC-Z', revision=revision+1 WHERE tenant_id=$1 AND manifest_id='$ID3'`)
	raw("a manifest ended while handed over", "23514 house_manifest_ended", open, first, prepared,
		ms+`($1,'HMS-X','HM-X',1,'trans-1','3101980002',1,'SENT','`+sha+`',NULL,NULL,NULL,'x',now(),now())`,
		`UPDATE cargo_cus.house_manifest SET status='ENDED', end_reason='x', revision=revision+1 WHERE tenant_id=$1 AND manifest_id='HM-X'`)
	raw("a first version to delete", "23514 manifest_version_next", open, mv+`($1,'HM-X',1,'DELETE','DRAFT','{}',NULL,'x',now(),now())`)
	raw("a version after a draft", "23514 manifest_version_next", open, first, mv+`($1,'HM-X',2,'FILE','DRAFT','{}','x','x',now(),now())`)
	raw("a later version without its reason", "23514 manifest_version_reason", open, first, prepared, mv+`($1,'HM-X',2,'FILE','DRAFT','{}',NULL,'x',now(),now())`)
	raw("a version prepared without its digest", "23514 manifest_version_prepared", open, first,
		`UPDATE cargo_cus.manifest_version SET status='PREPARED', prepared_by='x', prepared_at=now(), prepared_entered_at=now() WHERE tenant_id=$1 AND manifest_id='HM-X'`)
	raw("a prepared version changed", "23514 manifest_version_frozen", `UPDATE cargo_cus.manifest_version SET content='{"x":1}' WHERE tenant_id=$1 AND manifest_id='$ID3'`)
	// the review of V2.152: what the hand-over states, the first version, the level, a version returned, an end
	filed := []string{open, first, prepared, ms + `($1,'HMS-X','HM-X',1,'trans-1','3101980002',1,'SENT','` + sha + `',NULL,now() - interval '1 hour','x','x',now(),now())`,
		mr + `($1,'R-X','HM-X','HMS-X','ACCEPTED','TRANSMITTER','m-x',now(),'HB','x','` + sha + `',NULL,'x',now(),now())`,
		mc + `($1,'R-X',1,'VERIFIED',NULL,'x',now(),now())`,
		mv + `($1,'HM-X',2,'FILE','DRAFT','{}','x','x',now(),now())`,
		`UPDATE cargo_cus.manifest_version SET status='SUPERSEDED' WHERE tenant_id=$1 AND manifest_id='HM-X' AND version=1`,
		`UPDATE cargo_cus.manifest_version SET status='PREPARED', sha256='` + sha + `', prepared_by='x', prepared_at=now(), prepared_entered_at=now()
         WHERE tenant_id=$1 AND manifest_id='HM-X' AND version=2`}
	const withChange = `INSERT INTO cargo_cus.manifest_submission (tenant_id,submission_id,manifest_id,version,transmitter_party_id,transmitter_code,capability_version,
        status,pdf_sha256,deadline_at,deadline_source,change_situation,change_evidence_reference,change_evidence_sha256,sent_by,sent_at,entered_at) VALUES `
	raw("a change after the filing's limit without its application", "23514 manifest_submission_change_application", append(slices.Clone(filed),
		ms+`($1,'HMS-Y','HM-X',2,'trans-1','3101980002',1,'SENT','`+sha+`',NULL,now() + interval '2 days','x','x',now(),now())`)...)
	raw("a change application half stated", "23514 manifest_submission_change", append(slices.Clone(filed),
		withChange+`($1,'HMS-Y','HM-X',2,'trans-1','3101980002',1,'SENT','`+sha+`',NULL,NULL,'第 31 条',NULL,NULL,'x',now(),now())`)...)
	raw("the first version made a deletion", "23514 manifest_version_first_files", open, first,
		`UPDATE cargo_cus.manifest_version SET purpose='DELETE' WHERE tenant_id=$1 AND manifest_id='HM-X' AND version=1`)
	raw("an L0 manifest with a receipt made ours", "23514 house_manifest_change", hm+`($1,'HM-X','DOC-X','MB-X','SH-X','LE','L0','OPEN','x',now(),now(),now())`, first,
		mr+`($1,'R-X','HM-X',NULL,'ACCEPTED','TRANSMITTER','m-x',now(),'HB','x','`+sha+`',NULL,'x',now(),now())`,
		`UPDATE cargo_cus.house_manifest SET level='L1', revision=revision+1 WHERE tenant_id=$1 AND manifest_id='HM-X'`)
	raw("a version whose return counts sent again before its outcome", "23514 manifest_submission_of_version", open, first, prepared,
		ms+`($1,'HMS-X','HM-X',1,'trans-1','3101980002',1,'SENT','`+sha+`',NULL,NULL,NULL,'x',now(),now())`,
		mr+`($1,'R-X','HM-X','HMS-X','RETURNED','TRANSMITTER','m-x',now(),'HB','x','`+sha+`','收货人代码有误','x',now(),now())`,
		mc+`($1,'R-X',1,'VERIFIED',NULL,'x',now(),now())`,
		ms+`($1,'HMS-Y','HM-X',1,'trans-1','3101980002',1,'SENT','`+sha+`',NULL,NULL,NULL,'x',now(),now())`)
	raw("ended by customs' deletion of a filing", "23514 house_manifest_ended", open, first, prepared,
		ms+`($1,'HMS-X','HM-X',1,'trans-1','3101980002',1,'SENT','`+sha+`',NULL,NULL,NULL,'x',now(),now())`,
		mr+`($1,'R-X','HM-X','HMS-X','DELETED','TRANSMITTER','m-x',now(),'HB','x','`+sha+`',NULL,'x',now(),now())`,
		mc+`($1,'R-X',1,'VERIFIED',NULL,'x',now(),now())`,
		`UPDATE cargo_cus.house_manifest SET status='ENDED', end_reason='deleted by customs: receipt R-X', revision=revision+1 WHERE tenant_id=$1 AND manifest_id='HM-X'`)
	raw("a prepared version superseded with none later", "23514 manifest_versions_ordered",
		`UPDATE cargo_cus.manifest_version SET status='SUPERSEDED' WHERE tenant_id=$1 AND manifest_id='$ID3'`)
	raw("a hand-over of a draft", "23514 manifest_submission_of_version", open, first,
		ms+`($1,'HMS-X','HM-X',1,'trans-1','3101980002',1,'SENT','`+sha+`',NULL,NULL,NULL,'x',now(),now())`)
	raw("a hand-over of an L0 manifest", "23514 manifest_submission_of_version", hm+`($1,'HM-X','DOC-X','MB-X','SH-X','LE','L0','OPEN','x',now(),now(),now())`,
		first, prepared, ms+`($1,'HMS-X','HM-X',1,'trans-1','3101980002',1,'SENT','`+sha+`',NULL,NULL,NULL,'x',now(),now())`)
	raw("a hand-over dated before its version was prepared", "23514 manifest_submission_time", open, first, prepared,
		ms+`($1,'HMS-X','HM-X',1,'trans-1','3101980002',1,'SENT','`+sha+`',NULL,NULL,NULL,'x',now() - interval '1 day',now())`)
	raw("a hand-over to a party the capability does not list", "23514 manifest_submission_transmitter_in_force", open, first, prepared,
		ms+`($1,'HMS-X','HM-X',1,'broker-1','3101980001',1,'SENT','`+sha+`',NULL,NULL,NULL,'x',now(),now())`)
	raw("a hand-over named blocked without why", "23514 manifest_submission_blocked", open, first, prepared,
		ms+`($1,'HMS-X','HM-X',1,'trans-1',NULL,NULL,'BLOCKED',NULL,NULL,NULL,NULL,'x',now(),now())`)
	raw("two hand-overs waiting", "23514 manifest_submission_pending", open, first, prepared,
		ms+`($1,'HMS-X','HM-X',1,'trans-1','3101980002',1,'SENT','`+sha+`',NULL,NULL,NULL,'x',now(),now())`,
		ms+`($1,'HMS-Y','HM-X',1,'trans-1','3101980002',1,'SENT','`+sha+`',NULL,NULL,NULL,'x',now(),now())`)
	raw("what a hand-over names changed", "42501 ", `UPDATE cargo_cus.manifest_submission SET pdf_sha256='`+sha+`' WHERE tenant_id=$1`)
	raw("an outcome that skips one", "23514 manifest_outcome_next", mo+`($1,'HMS-1',5,'ACKNOWLEDGED','x',NULL,'x',now(),now())`)
	raw("a hand-over customs answered failed", "23514 manifest_outcome_answered", `UPDATE cargo_cus.manifest_submission SET status='FAILED' WHERE tenant_id=$1 AND submission_id='HMS-1'`,
		mo+`($1,'HMS-1',1,'FAILED','x','x','x',now(),now())`)
	raw("a hand-over returned with no return", "23514 manifest_outcome_returned", open, first, prepared,
		ms+`($1,'HMS-X','HM-X',1,'trans-1','3101980002',1,'SENT','`+sha+`',NULL,NULL,NULL,'x',now(),now())`,
		mo+`($1,'HMS-X',1,'RETURNED','R-acc-1',NULL,'x',now(),now())`)
	raw("a hand-over's status without its outcome", "23514 manifest_submission_outcomes", open, first, prepared,
		ms+`($1,'HMS-X','HM-X',1,'trans-1','3101980002',1,'SENT','`+sha+`',NULL,NULL,NULL,'x',now(),now())`,
		`UPDATE cargo_cus.manifest_submission SET status='ACKNOWLEDGED' WHERE tenant_id=$1 AND submission_id='HMS-X'`)
	raw("a receipt of an ended manifest", "23514 manifest_receipt_of_manifest",
		mr+`($1,'R-X','`+id+`','HMS-3','ACCEPTED','TRANSMITTER','m-x',now(),'HB','x','`+sha+`',NULL,'x',now(),now())`)
	raw("a receipt of a blocked hand-over", "23514 manifest_receipt_of_manifest",
		mr+`($1,'R-X','$ID3','HMS-B','ACCEPTED','TRANSMITTER','m-x',now(),'HB','x','`+sha+`',NULL,'x',now(),now())`)
	raw("a return without its reason", "23514 manifest_receipt_reason", open, first, prepared,
		ms+`($1,'HMS-X','HM-X',1,'trans-1','3101980002',1,'SENT','`+sha+`',NULL,NULL,NULL,'x',now(),now())`,
		mr+`($1,'R-X','HM-X','HMS-X','RETURNED','TRANSMITTER','m-x',now(),'HB','x','`+sha+`',NULL,'x',now(),now())`)
	withReceipt := []string{open, first, prepared, ms + `($1,'HMS-X','HM-X',1,'trans-1','3101980002',1,'SENT','` + sha + `',NULL,NULL,NULL,'x',now(),now())`}
	acc := mr + `($1,'R-X','HM-X','HMS-X','ACCEPTED','OFFICIAL_UPLOAD','m-x',now(),'HB','x','` + sha + `',NULL,'docs-1',now(),now())`
	raw("a receipt received before customs' time", "23514 manifest_receipt_time", append(withReceipt,
		mr+`($1,'R-X','HM-X','HMS-X','ACCEPTED','TRANSMITTER','m-x',now() + interval '1 hour','HB','x','`+sha+`',NULL,'x',now(),now())`)...)
	raw("a message recorded twice", "23505 manifest_receipt_message", append(withReceipt, acc,
		mr+`($1,'R-Y','HM-X','HMS-X','ACCEPTED','OFFICIAL_UPLOAD','m-x',now(),'HB','x','`+sha+`',NULL,'docs-1',now(),now())`)...)
	raw("a check that skips one", "23514 manifest_receipt_check_next", append(withReceipt, acc, mc+`($1,'R-X',2,'VERIFIED',NULL,'docs-2',now(),now())`)...)
	raw("customs' document verified by who uploaded it", "23514 manifest_receipt_check_second_person", append(withReceipt, acc,
		mc+`($1,'R-X',1,'VERIFIED',NULL,'docs-1',now(),now())`)...)
	raw("a verification after a verification", "23514 manifest_receipt_check_order", mc+`($1,'R-acc-1',2,'VERIFIED',NULL,'docs-2',now(),now())`)
	raw("a dispute without its reason", "23514 manifest_receipt_check_reason", mc+`($1,'R-acc-1',2,'DISPUTED',NULL,'docs-2',now(),now())`)
	raw("the return that returned a hand-over disputed", "23514 manifest_receipt_check_acted_on", mc+`($1,'R-ret-2',2,'DISPUTED','x','docs-2',now(),now())`)
	raw("a receipt changed", "42501 ", `UPDATE cargo_cus.manifest_receipt SET reason='x' WHERE tenant_id=$1`)
	raw("a check removed", "42501 ", `DELETE FROM cargo_cus.manifest_receipt_check WHERE tenant_id=$1`)
	if dsn := os.Getenv("IDP_CARGO_MIGRATOR_DSN"); dsn != "" {
		conn, err := pgx.Connect(ctx, dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close(ctx)
		for change, want := range map[string]string{
			`UPDATE cargo_cus.manifest_receipt SET reason='x' WHERE tenant_id=$1`:                    "cus_immutable",
			`DELETE FROM cargo_cus.manifest_receipt_check WHERE tenant_id=$1`:                        "cus_immutable",
			`UPDATE cargo_cus.manifest_submission_outcome SET reason='x' WHERE tenant_id=$1`:         "cus_immutable",
			`DELETE FROM cargo_cus.manifest_version WHERE tenant_id=$1`:                              "cus_immutable",
			`UPDATE cargo_cus.manifest_submission SET pdf_sha256='` + sha + `' WHERE tenant_id=$1`:   "manifest_submission_frozen",
			`UPDATE cargo_cus.house_manifest SET level='L0', revision=revision+1 WHERE tenant_id=$1`: "house_manifest_change",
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

// V2.201 (验收标准_阶段12_试点准备.md 九 2, 3): once customs has the shipment's export declaration, a change of the filed house manifest
// is handed over with its change application before the time limit too, by the domain's rule and by the database's; a time
// limit not known is not recorded, and past the latest it can be asks for the application as well.
func TestHouseManifestOfDeclaredGoodsV2201(t *testing.T) {
	w := newManifestWorld(t)
	ctx, tenant, m := w.ctx, w.tenant, w.cus
	now := func() time.Time { return time.Now().UTC() }
	must := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	get := func(id string) cusapi.HouseManifest {
		t.Helper()
		x, err := m.GetHouseManifest(ctx, cusapi.GetHouseManifest{TenantID: tenant, ManifestID: id})
		must("get", err)
		return x
	}
	hand := func(id, submission string, change *cusapi.ChangeApplication) error {
		_, err := m.HandOverHouseManifest(ctx, cusapi.HandOverHouseManifest{CommandID: "hand-" + submission, TenantID: tenant, ActorID: "docs-1", ManifestID: id,
			ExpectedRevision: get(id).Revision, SubmissionID: submission, TransmitterPartyID: "trans-1", Change: change, OccurredAt: now()})
		return err
	}
	// version v of the house bill, reconciled and prepared
	issue := func(document string, version int) string {
		t.Helper()
		w.docs.set(document, houseFacts(document, version, "MB-"+document, int64(5+version)))
		r, err := m.ReconcileHouseManifests(ctx, cusapi.ReconcileHouseManifests{CommandID: fmt.Sprintf("rec-%s-%d", document, version), TenantID: tenant, ActorID: "worker",
			DocumentID: document, OccurredAt: now()})
		if err != nil || len(r.Manifests) != 1 {
			t.Fatalf("reconcile %s: %+v %v", document, r, err)
		}
		id := r.Manifests[0]
		_, err = m.PrepareHouseManifest(ctx, cusapi.PrepareHouseManifest{CommandID: fmt.Sprintf("prep-%s-%d", document, version), TenantID: tenant, ActorID: "docs-2",
			ManifestID: id, ExpectedRevision: get(id).Revision, OccurredAt: now()})
		must("prepare", err)
		return id
	}
	accept := func(id, submission, house string) {
		t.Helper()
		_, err := m.RecordManifestReceipt(ctx, cusapi.RecordManifestReceipt{CommandID: "acc-" + submission, TenantID: tenant, ActorID: "docs-1", ManifestID: id,
			ReceiptID: "R-" + submission, SubmissionID: submission, Kind: cusapi.ManifestReceiptAccepted, Source: cusapi.ReceiptSourceTransmitter,
			MessageID: "M-" + submission, CustomsAt: now(), HouseNumber: house, EvidenceRef: "transmitter mail", EvidenceSHA256: strings.Repeat("ef", 32), OccurredAt: now()})
		must("accept", err)
	}
	refused := func(err error, says string) bool {
		return errors.Is(err, cusapi.ErrRejected) && strings.Contains(err.Error(), "CUS_CHANGE_APPLICATION_REQUIRED") && strings.Contains(err.Error(), says)
	}
	raw := func(id, submission string, version int) error {
		fixture, err := w.platform.newDB()
		must("the fixture's database", err)
		return (bento.TenantTransactor{DB: fixture, Tenant: tenant}).WithinTransaction(ctx, func(txCtx context.Context) error {
			e, err := fixture.RequireExecutor(txCtx)
			if err != nil {
				return err
			}
			if _, err = e.Exec(txCtx, `INSERT INTO cargo_cus.manifest_submission (tenant_id,submission_id,manifest_id,version,transmitter_party_id,transmitter_code,
                capability_version,status,pdf_sha256,sent_by,sent_at,entered_at) VALUES ($1,$2,$3,$4,'trans-1','3101980002',1,'SENT',$5,'x',now(),now())`,
				tenant, submission, id, version, strings.Repeat("ab", 32)); err != nil {
				return err
			}
			return errors.New("inserted")
		})
	}
	constraint := func(err error) string {
		var pg *pgconn.PgError
		if errors.As(err, &pg) {
			return pg.ConstraintName
		}
		return fmt.Sprint(err)
	}
	app := &cusapi.ChangeApplication{Situation: "第 30 条：已经申报", EvidenceRef: "变更申请表.pdf", EvidenceSHA256: strings.Repeat("ab", 32)}
	w.docs.limit(now().Add(48 * time.Hour))

	id := issue("HBL-D", 1)
	_, err := m.OpenCustomsCase(ctx, cusapi.OpenCustomsCase{CommandID: "open", TenantID: tenant, ActorID: "docs-1", CaseID: "CC-D", ShipmentID: "SH-HBL-D",
		ExporterPartyID: "broker-1", OccurredAt: now()})
	must("open the case", err)
	receive := func(id, kind, source, number string) {
		t.Helper()
		r := cusapi.RecordCustomsReceipt{CommandID: "receipt-" + id, TenantID: tenant, ActorID: "docs-1", CaseID: "CC-D", ReceiptID: id, Kind: kind, Source: source,
			MessageID: "M-" + id, CustomsAt: now(), DeclarationNo: number, OccurredAt: now()}
		if source == cusapi.ReceiptSourceOfficialUpload {
			r.EvidenceRef, r.EvidenceSHA256 = id+".pdf", strings.Repeat("ef", 32)
		}
		if kind == cusapi.ReceiptRejected {
			r.Reason = "申报要素不全"
		}
		_, err := m.RecordCustomsReceipt(ctx, r)
		must("receipt "+id, err)
	}
	if x := get(id); x.ExportDeclaration != "" {
		t.Fatalf("nothing declared: %q", x.ExportDeclaration)
	}
	receive("W-1", cusapi.ReceiptReleased, "CUSTOMER", "") // the customer's word
	if x := get(id); x.ExportDeclaration != cusapi.ExportDeclared {
		t.Fatalf("the customer's word: %q", x.ExportDeclaration)
	}
	must("a first filing of declared goods", hand(id, "HD-1", nil))
	accept(id, "HD-1", "HB-HBL-D")
	issue("HBL-D", 2)
	if err = hand(id, "HD-2", nil); !refused(err, "export declaration") {
		t.Fatalf("a change of declared goods before the limit: %v", err)
	}
	if got := constraint(raw(id, "HD-RAW", 2)); got != "manifest_submission_change_application" {
		t.Fatalf("the same by hand: %s", got)
	}
	// customs rejected the declaration, a second person verified it: declared no more; the database agrees
	receive("W-2", cusapi.ReceiptRejected, cusapi.ReceiptSourceOfficialUpload, "220120261000000001")
	if got := constraint(raw(id, "HD-RAW", 2)); got != "manifest_submission_change_application" {
		t.Fatalf("by hand, the rejection not verified: %s", got)
	}
	_, err = m.VerifyCustomsReceipt(ctx, cusapi.VerifyCustomsReceipt{CommandID: "verify", TenantID: tenant, ActorID: "docs-2", ReceiptID: "W-2", ExpectedRevision: 1,
		OccurredAt: now()})
	must("verify", err)
	if x := get(id); x.ExportDeclaration != "" {
		t.Fatalf("rejected: %q", x.ExportDeclaration)
	}
	if got := constraint(raw(id, "HD-RAW", 2)); got != "inserted" {
		t.Fatalf("by hand, rejected: %s", got)
	}
	receive("W-3", cusapi.ReceiptReleased, cusapi.ReceiptSourceOfficialUpload, "220120261000000002") // filed again, not verified yet
	if err = hand(id, "HD-3", nil); !refused(err, "export declaration") {
		t.Fatalf("declared again under another number: %v", err)
	}
	must("with its application", hand(id, "HD-4", app))

	// a time limit not known: the hand-over records the latest it can be, apart; past it a change states its application
	w.docs.limit(time.Time{})
	w.docs.mu.Lock()
	w.docs.unknown = cusapi.ManifestTimeLimit{Unknown: cusapi.NoLimitCYCutOff, Bookings: []string{"BK-1"}, NoLaterThan: now().Add(time.Hour)}
	w.docs.mu.Unlock()
	id2 := issue("HBL-E", 1)
	if row := manifestListHolds(t, ctx, m, tenant)[id2]; row.NoDeadline != cusapi.NoLimitCYCutOff || strings.Join(row.NoDeadlineBookings, ",") != "BK-1" ||
		row.DeadlineNoLaterThan.IsZero() || !row.DeadlineAt.IsZero() {
		t.Fatalf("the row of one without its limit: %+v", row)
	}
	must("handed over without a known limit", hand(id2, "HE-1", nil))
	if h := get(id2).HandOvers[0]; !h.DeadlineAt.IsZero() || h.DeadlineSource != "" || h.DeadlineNoLaterThan.IsZero() {
		t.Fatalf("a limit recorded: %+v", h)
	}
	// with the transmitter it is said to be unknown all the same, and why (the review of V2.201, M2)
	if x, row := get(id2), manifestListHolds(t, ctx, m, tenant)[id2]; x.NoDeadline != cusapi.NoLimitCYCutOff || len(x.NoDeadlineBookings) != 1 ||
		x.DeadlineNoLaterThan.IsZero() || row.ToHandOver || row.NoDeadline != x.NoDeadline {
		t.Fatalf("with the transmitter: %+v %+v", x, row)
	}
	accept(id2, "HE-1", "HB-HBL-E")
	issue("HBL-E", 2)
	w.docs.mu.Lock()
	w.docs.unknown.NoLaterThan = now().Add(-time.Minute)
	w.docs.mu.Unlock()
	if err = hand(id2, "HE-2", nil); !refused(err, "not known") {
		t.Fatalf("a change past the latest the limit can be: %v", err)
	}
	must("with its application", hand(id2, "HE-3", app))

	// the house moves to another master after the hand-over, or to none: the filing's limit is not later than the latest it
	// could be then (十八 1; the review of V2.201, M1); the database holds the same
	latest := now().Add(2 * time.Second).Truncate(time.Microsecond)
	set := func(x cusapi.ManifestTimeLimit) {
		w.docs.mu.Lock()
		w.docs.unknown = x
		w.docs.mu.Unlock()
	}
	set(cusapi.ManifestTimeLimit{Unknown: cusapi.NoLimitCYCutOff, Bookings: []string{"BK-1"}, NoLaterThan: latest})
	id3 := issue("HBL-F", 1)
	must("handed over in time", hand(id3, "HF-1", nil))
	accept(id3, "HF-1", "HB-HBL-F")
	issue("HBL-F", 2)
	set(cusapi.ManifestTimeLimit{Unknown: cusapi.NoLimitBooking})
	if x := get(id3); x.NoDeadline != cusapi.NoLimitAtHandOver || !x.DeadlineNoLaterThan.Equal(latest) {
		t.Fatalf("its booking gone: %q %s", x.NoDeadline, x.DeadlineNoLaterThan)
	}
	time.Sleep(time.Until(latest) + 50*time.Millisecond)
	if err = hand(id3, "HF-2", nil); !refused(err, "not known") {
		t.Fatalf("a change after the latest the limit could be, its booking gone: %v", err)
	}
	if got := constraint(raw(id3, "HF-RAW", 2)); got != "manifest_submission_change_application" {
		t.Fatalf("the same by hand: %s", got)
	}
	w.docs.limit(now().Add(48 * time.Hour)) // under another master, whose cut-off is known and later
	if x := get(id3); x.NoDeadline != cusapi.NoLimitAtHandOver || !x.DeadlineAt.IsZero() || !x.DeadlineNoLaterThan.Equal(latest) {
		t.Fatalf("under another master: %+v", x)
	}
	if err = hand(id3, "HF-3", nil); !refused(err, "not known") {
		t.Fatalf("a change under another master's later limit: %v", err)
	}
	must("with its application", hand(id3, "HF-4", app))
	if h := get(id3).HandOvers; !h[len(h)-1].DeadlineNoLaterThan.IsZero() || h[len(h)-1].DeadlineAt.IsZero() {
		t.Fatalf("the limit of then, recorded: %+v", h[len(h)-1])
	}
	if x := get(id3); x.NoDeadline != cusapi.NoLimitAtHandOver || !x.DeadlineNoLaterThan.Equal(latest) { // the other master's is not this filing's
		t.Fatalf("after the change: %+v", x)
	}
	accept(id3, "HF-4", "HB-HBL-F")
	issue("HBL-F", 3)
	if got := constraint(raw(id3, "HF-RAW", 3)); got != "manifest_submission_change_application" {
		t.Fatalf("by hand, the other master's later limit recorded meanwhile: %s", got)
	}
}

// V2.152: reconciliations of one house bill racing open one manifest; hand-overs of one manifest racing hand one over;
// the others conflict, never a fault.
func TestHouseManifestRacesV2152(t *testing.T) {
	w := newManifestWorld(t)
	ctx, tenant, m := w.ctx, w.tenant, w.cus
	now := func() time.Time { return time.Now().UTC() }
	w.docs.set("HBL-R", houseFacts("HBL-R", 1, "MB-R", 6))
	const n = 6
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = m.ReconcileHouseManifests(ctx, cusapi.ReconcileHouseManifests{CommandID: fmt.Sprintf("rec-%d", i), TenantID: tenant, ActorID: "worker",
				DocumentID: "HBL-R", OccurredAt: now()})
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil && !errors.Is(err, cusapi.ErrConflict) {
			t.Fatalf("reconciliation %d: %v", i, err)
		}
	}
	list, err := m.ListHouseManifestsOfDocument(ctx, cusapi.ListHouseManifestsOfDocument{TenantID: tenant, DocumentID: "HBL-R"})
	if err != nil || len(list) != 1 {
		t.Fatalf("%d manifests: %v", len(list), err)
	}
	id := list[0].ManifestID
	if _, err = m.PrepareHouseManifest(ctx, cusapi.PrepareHouseManifest{CommandID: "prep", TenantID: tenant, ActorID: "docs-2", ManifestID: id, ExpectedRevision: 1,
		OccurredAt: now()}); err != nil {
		t.Fatal(err)
	}
	handed := 0
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = m.HandOverHouseManifest(ctx, cusapi.HandOverHouseManifest{CommandID: fmt.Sprintf("hand-%d", i), TenantID: tenant, ActorID: "docs-1",
				ManifestID: id, ExpectedRevision: 2, SubmissionID: fmt.Sprintf("HMS-%d", i), TransmitterPartyID: "trans-1", OccurredAt: now()})
		}()
	}
	wg.Wait()
	for i, err := range errs {
		switch {
		case err == nil:
			handed++
		case !errors.Is(err, cusapi.ErrConflict):
			t.Fatalf("hand-over %d: %v", i, err)
		}
	}
	x, err := m.GetHouseManifest(ctx, cusapi.GetHouseManifest{TenantID: tenant, ManifestID: id})
	if handed != 1 || err != nil || len(x.HandOvers) != 1 {
		t.Fatalf("%d handed over: %+v %v", handed, x.HandOvers, err)
	}
}

// The owner's decision (十八 2): a house manifest opened while the house manifest capability was L0 becomes ours when
// the house document is reconciled after the capability gives L1, and waits for the documents staff.
func TestHouseManifestTakenOverV2152(t *testing.T) {
	w := newManifestWorld(t)
	ctx, tenant, m := w.ctx, w.tenant, w.cus
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	if _, err := m.RecordFilingCapability(ctx, cusapi.RecordFilingCapability{CommandID: "cap-l0", TenantID: tenant, ActorID: "admin-1", LegalEntityID: "LE",
		FilingKind: cusapi.KindHouseManifest, Level: cusapi.LevelL0, Reason: "the transmitter's agreement lapsed"}); err != nil {
		t.Fatal(err)
	}
	w.docs.set("HBL-T", houseFacts("HBL-T", 1, "MB-T", 4))
	r, err := m.ReconcileHouseManifests(ctx, cusapi.ReconcileHouseManifests{CommandID: "rec-1", TenantID: tenant, ActorID: "worker", DocumentID: "HBL-T",
		OccurredAt: time.Now().UTC()})
	if err != nil || len(r.Manifests) != 1 {
		t.Fatalf("opened: %+v %v", r, err)
	}
	id := r.Manifests[0]
	if x, _ := m.GetHouseManifest(ctx, cusapi.GetHouseManifest{TenantID: tenant, ManifestID: id}); x.Level != cusapi.LevelL0 || x.NeedsUpdate {
		t.Fatalf("L0: %+v", x)
	}
	manifestListHolds(t, ctx, m, tenant) // V2.192
	if _, err = m.RecordFilingCapability(ctx, cusapi.RecordFilingCapability{CommandID: "cap-l1", TenantID: tenant, ActorID: "admin-1", LegalEntityID: "LE",
		FilingKind: cusapi.KindHouseManifest, Level: cusapi.LevelL1, Reason: "the agreement renewed",
		Brokers: []cusapi.CapabilityBroker{{PartyID: "trans-1", ValidFrom: at, EvidenceRef: "舱单传输人备案"}}}); err != nil {
		t.Fatal(err)
	}
	if r, err = m.ReconcileHouseManifests(ctx, cusapi.ReconcileHouseManifests{CommandID: "rec-2", TenantID: tenant, ActorID: "worker", DocumentID: "HBL-T",
		OccurredAt: time.Now().UTC()}); err != nil || len(r.Manifests) != 1 {
		t.Fatalf("taken over: %+v %v", r, err)
	}
	x, err := m.GetHouseManifest(ctx, cusapi.GetHouseManifest{TenantID: tenant, ManifestID: id})
	if err != nil || x.Level != cusapi.LevelL1 || !x.NeedsUpdate {
		t.Fatalf("ours to file: %+v %v", x, err)
	}
	manifestListHolds(t, ctx, m, tenant) // V2.192
	todo, err := m.ListHouseManifestsToUpdate(ctx, cusapi.ListHouseManifestsToUpdate{TenantID: tenant})
	if err != nil || len(todo) != 1 || todo[0].ManifestID != id {
		t.Fatalf("the to-do: %d %v", len(todo), err)
	}
}
