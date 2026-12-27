//go:build integration

package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
	"go.idp.xyz/idp-cargo/internal/kernel"

	comapi "go.idp.xyz/idp-cargo/internal/contexts/com/api"
	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	orgapi "go.idp.xyz/idp-cargo/internal/contexts/org/api"
	rateapi "go.idp.xyz/idp-cargo/internal/contexts/rate/api"
	seaapi "go.idp.xyz/idp-cargo/internal/contexts/sea/api"
)

type noSEA struct{}

func (noSEA) FindPersonalData(context.Context, seaapi.FindPersonalData) ([]kernel.PersonalDataHit, error) {
	return nil, nil
}
func (noSEA) ReadVgmSignatory(context.Context, seaapi.ReadVgmSignatory) (seaapi.VgmSignatory, error) {
	return seaapi.VgmSignatory{}, nil
}

type docKeys struct{ keys []string }

func (d *docKeys) FindPersonalData(_ context.Context, q docapi.FindPersonalData) ([]kernel.PersonalDataHit, error) {
	d.keys = q.ContactKeys
	return []kernel.PersonalDataHit{{Context: "DOC", Kind: "DISPATCH_CONTACT", Subject: "DSP-1", Matched: []string{"contact"}, Keys: q.ContactKeys[:1]}}, nil
}

// 验收标准_阶段10 二 1 (V2.172) and 五之一 (its review): a personal data request finds the person in ORG's contacts and
// COM's order contacts by the name, phone or e-mail given (in any case, spacing or width; a phone with or without its
// country code), asks DOC for the dispatches of the contacts found by their keys, keeps the hits (a contact by its key)
// and never the values; the copy reads exactly the versions found of the hits the staff confirm, through ORG's and COM's
// reads for the person's own request, which log those reads alone; a contact changed since to another person is not in
// the copy; notes and the close under the request's lock; the same key asking something else is refused; an archived
// party's contact is erased from the 36-month prompt; only org:HandlePersonalDataRequests, by name.
func TestAPersonalDataRequestWithORGAndCOM(t *testing.T) {
	ctx := context.Background()
	platform := openPlatform(t)
	orgModule, err := platform.ORG(privacyAuthorizer{})
	if err != nil {
		t.Fatal(err)
	}
	rateModule, err := platform.RATE(orgModule, allowAll{}, marginFloor(2000))
	if err != nil {
		t.Fatal(err)
	}
	comModule, err := platform.COM(orgModule, rateModule, privacyAuthorizer{})
	if err != nil {
		t.Fatal(err)
	}
	tenant := uniqueTenant("cargo-pdr-")
	seedORG(t, platform, tenant, "customer", "shipper-co", "consignee-co")
	at := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Microsecond)
	for party, role := range map[string]string{"customer": "CUSTOMER", "shipper-co": "SHIPPER", "consignee-co": "CONSIGNEE"} {
		if _, err = orgModule.ApproveRole(ctx, orgapi.ApproveRole{CommandID: "role-" + party, TenantID: tenant, ActorID: "org-officer",
			LegalEntityID: "LE", PartyID: party, ExpectedRevision: 1, RoleCode: role, ValidFrom: at, EvidenceRef: role + "-agreement", OccurredAt: at}); err != nil {
			t.Fatal(err)
		}
	}
	for _, party := range []string{"shipper-co", "consignee-co"} {
		if _, err = orgModule.AddPartyAddress(ctx, orgapi.AddPartyAddress{CommandID: "addr-" + party, TenantID: tenant, ActorID: "org-officer",
			PartyID: party, AddressID: party + "-HQ", Address: orgapi.Address{ShortCode: "HQ", Purposes: []string{orgapi.AddressOffice}, Name: "Fixture HQ",
				Lines: []string{"1 HQ Road"}, City: "Shanghai", CountryCode: "CN"}, DefaultFor: []string{orgapi.AddressOffice}}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = orgModule.AddPartyContact(ctx, orgapi.AddPartyContact{CommandID: "contact-shipper", TenantID: tenant, ActorID: "org-officer",
		PartyID: "shipper-co", ExpectedRevision: 1, ContactID: "S-DOCS", Contact: orgapi.Contact{Purposes: []string{orgapi.ContactDocuments}, Name: "Test Person A",
			Email: "docs-a@example.test"}, DefaultFor: []string{orgapi.ContactDocuments}}); err != nil {
		t.Fatal(err)
	}
	if _, err = rateModule.CreateQuote(ctx, rateapi.CreateQuote{CommandID: "quote", TenantID: tenant, ActorID: "sales-1", QuoteID: "Q-1", LegalEntityID: "LE",
		CustomerPartyID: "customer", Currency: "USD", Lines: []rateapi.QuoteLine{{ChargeCode: "AIR_FREIGHT", Sell: usd(100_000), Cost: usd(50_000)}},
		Validity: kernel.ValidityInterval{From: at, Until: at.Add(14 * 24 * time.Hour)}, OccurredAt: at.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if _, err = rateModule.AcceptQuote(ctx, rateapi.AcceptQuote{CommandID: "accept", TenantID: tenant, ActorID: "sales-1", QuoteID: "Q-1",
		ExpectedRevision: 1, EvidenceKind: rateapi.EvidenceEmail, EvidenceRef: "mail", OccurredAt: at.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if _, err = comModule.RecordCustomerOrder(ctx, comapi.RecordCustomerOrder{CommandID: "record", TenantID: tenant, ActorID: "cs-1", OrderID: "O-1",
		QuoteID: "Q-1", CustomerPartyID: "customer", OccurredAt: at.Add(2 * time.Hour), Transport: comapi.Transport{Mode: comapi.ModeSea, Movement: comapi.PortToPort},
		Lines:   []comapi.OrderLine{{Description: "Pallets of machine parts", Packs: 10, PackageType: "PX", GrossWeight: kernel.Quantity{Unit: "KGM", Amount: 500}}},
		Parties: []comapi.OrderParty{{Role: comapi.PartyShipper, PartyID: "shipper-co"}, {Role: comapi.PartyConsignee, PartyID: "consignee-co"}}}); err != nil {
		t.Fatal(err)
	}
	site := comapi.ContactConsent{NoticeVersion: "PI-RULES-2026.1", ProvideToOthers: true, Basis: comapi.ConsentSubjectConfirmed, EvidenceRef: "signed notice N-7"}
	if _, err = comModule.SetOrderParty(ctx, comapi.SetOrderParty{CommandID: "consignee-contact", TenantID: tenant, ActorID: "cs-1", OrderID: "O-1",
		ExpectedRevision: 1, Reason: "site contact for the delivery", OccurredAt: at.Add(3 * time.Hour),
		Party: comapi.OrderParty{Role: comapi.PartyConsignee, PartyID: "consignee-co", Contact: comapi.ContactChoice{Use: comapi.ContactOverride,
			Override: &comapi.Contact{Name: "Test Person B", Phone: "+49 40 5555 0002"}, Consent: &site, Reason: "the site manager receives the goods"}}}); err != nil {
		t.Fatal(err)
	}

	// the shipper's documents contact is another person now: version 2 of S-DOCS (the review's H1)
	if _, err = orgModule.ChangePartyContact(ctx, orgapi.ChangePartyContact{CommandID: "contact-change", TenantID: tenant, ActorID: "org-officer",
		PartyID: "shipper-co", ExpectedRevision: 2, ContactID: "S-DOCS", Contact: orgapi.Contact{Purposes: []string{orgapi.ContactDocuments}, Name: "Test Person C",
			Email: "docs-c@example.test"}, Reason: "Person A left"}); err != nil {
		t.Fatal(err)
	}

	db, err := platform.newDB()
	if err != nil {
		t.Fatal(err)
	}
	docs := &docKeys{}
	p := &PersonalData{DB: db, ORG: orgModule, COM: comModule, SEA: noSEA{}, DOC: docs}
	dpo := identity.WithPrincipal(ctx, identity.Principal{TenantID: tenant, ActorID: "dpo", Permissions: []string{"org:" + ActionHandlePersonalDataRequests}})
	dpo2 := identity.WithPrincipal(ctx, identity.Principal{TenantID: tenant, ActorID: "dpo-2", Permissions: []string{"org:" + ActionHandlePersonalDataRequests}})
	wild := identity.WithPrincipal(ctx, identity.Principal{TenantID: tenant, ActorID: "dpo", Permissions: []string{"org:*"}})
	open := OpenPersonalDataRequest{CommandID: "pdr-1", TenantID: tenant, ActorID: "dpo", Kind: RequestAccess, RequesterReference: "TICKET-77",
		Name: "  test   PERSON a ", Email: "nobody@example.test"}
	if _, err = p.Open(wild, open); !errors.Is(err, orgapi.ErrUnauthorized) {
		t.Fatalf("a request with org:*: %v", err)
	}
	r, err := p.Open(dpo, open)
	key := kernel.ORGContactKey("shipper-co", "S-DOCS")
	// the ORG contact's first version, the same person frozen as the order's shipper contact, and the dispatch naming them
	if err != nil || r.Status != RequestOpen || len(r.Hits) != 3 || r.Hits[0].No != 1 || r.Hits[0].Context != "ORG" || r.Hits[0].Subject != "shipper-co" ||
		r.Hits[0].Item != key || fmt.Sprint(r.Hits[0].Versions) != "[1]" || strings.Join(r.Hits[0].Matched, ",") != "name" || r.Hits[1].Context != "COM" ||
		r.Hits[1].Item != comapi.PartyShipper || r.Hits[2].Context != "DOC" || r.Hits[2].No != 3 || strings.Join(r.LookedFor, ",") != "name,email" ||
		fmt.Sprint(r.ToCheck) != "[1 2]" || len(r.Incomplete) != 0 {
		t.Fatalf("the request: %+v %v", r, err)
	}
	if strings.Join(docs.keys, ",") != key+","+kernel.OrderContactKey("O-1", comapi.PartyShipper, 1) {
		t.Fatalf("DOC asked for: %v", docs.keys)
	}
	if again, err := p.Open(dpo, open); err != nil || again.RequestID != r.RequestID {
		t.Fatalf("the same command again: %+v %v", again, err)
	}
	other := open
	other.Name = "Test Person B"
	if _, err = p.Open(dpo, other); !errors.Is(err, orgapi.ErrIdempotencyConflict) {
		t.Fatalf("the same key for another person: %v", err)
	}
	other = open
	other.Phone = "+49 40 5555 0002"
	if _, err = p.Open(dpo, other); !errors.Is(err, orgapi.ErrIdempotencyConflict) {
		t.Fatalf("the same key with another field: %v", err)
	}
	b, err := p.Open(dpo, OpenPersonalDataRequest{CommandID: "pdr-2", TenantID: tenant, ActorID: "dpo", Kind: RequestDeletion, RequesterReference: "TICKET-78",
		Phone: "040 5555-0002"}) // without the country code, with the trunk 0
	if err != nil || len(b.Hits) != 2 || b.Hits[0].Context != "COM" || b.Hits[0].Subject != "O-1" || b.Hits[0].Item != comapi.PartyConsignee || // and DOC's stand-in
		strings.Join(b.Hits[0].Matched, ",") != "phone" || fmt.Sprint(b.ToCheck) != "[1]" {
		t.Fatalf("by the phone: %+v %v", b, err)
	}
	if _, err = p.Open(dpo, OpenPersonalDataRequest{CommandID: "pdr-3", TenantID: tenant, ActorID: "dpo", Kind: RequestAccess, RequesterReference: "T", Phone: "123456"}); !errors.Is(err, orgapi.ErrRejected) {
		t.Fatalf("nothing to look for: %v", err)
	}

	// the copy: only the hits confirmed, exactly the versions found, read for the person's own request and logged
	for _, hits := range [][]int{nil, {9}, {1, 1}} {
		if _, err = p.Copy(dpo, CopyPersonalData{CommandID: "copy-0", TenantID: tenant, ActorID: "dpo", RequestID: r.RequestID, Hits: hits}); !errors.Is(err, orgapi.ErrRejected) {
			t.Fatalf("a copy of hits %v: %v", hits, err)
		}
	}
	since := time.Now().Add(-time.Minute)
	copyA, err := p.Copy(dpo, CopyPersonalData{CommandID: "copy-1", TenantID: tenant, ActorID: "dpo", RequestID: r.RequestID, Hits: []int{1, 2, 3}})
	if err != nil || len(copyA.Items) != 3 || len(copyA.Items[0].Versions) != 1 || copyA.Items[0].Versions[0].Version != 1 ||
		copyA.Items[0].Versions[0].Values["name"] != "Test Person A" || copyA.Items[0].Versions[0].Values["email"] != "docs-a@example.test" ||
		len(copyA.Items[1].Versions) != 1 || copyA.Items[1].Versions[0].Values["name"] != "Test Person A" || copyA.Items[2].Versions != nil || copyA.Items[2].Note == "" {
		t.Fatalf("the copy: %+v %v", copyA, err)
	}
	if strings.Contains(fmt.Sprint(copyA), "Test Person C") || strings.Contains(fmt.Sprint(copyA), "docs-c@") {
		t.Fatalf("the copy holds the person who has the contact now: %+v", copyA)
	}
	copyB, err := p.Copy(dpo, CopyPersonalData{CommandID: "copy-2", TenantID: tenant, ActorID: "dpo", RequestID: b.RequestID, Hits: []int{1}})
	if err != nil || len(copyB.Items) != 1 || len(copyB.Items[0].Versions) != 1 || copyB.Items[0].Versions[0].Values["phone"] != "+49 40 5555 0002" {
		t.Fatalf("the order contact's copy: %+v %v", copyB, err)
	}
	reads, err := orgModule.ListContactAccess(ctx, orgapi.ListContactAccess{TenantID: tenant, ActorID: "dpo", PartyID: "shipper-co", ReadBy: "dpo", Limit: 10,
		Since: since, Until: time.Now().Add(time.Hour)})
	if err != nil || len(reads) != 1 || reads[0].ActorID != "dpo" || reads[0].Purpose != kernel.PurposeDataSubjectRequest || strings.Join(reads[0].ContactIDs, ",") != "S-DOCS" {
		t.Fatalf("ORG's log of the copy's read: %+v %v", reads, err)
	}
	// notes, two at once under the request's lock (the review's L1); the close; the request's own record
	errs := make(chan error, 2)
	for i := range 2 {
		go func() {
			_, err := p.Note(dpo, NotePersonalDataRequest{CommandID: fmt.Sprintf("note-%d", i), TenantID: tenant, ActorID: "dpo", RequestID: b.RequestID,
				Note: fmt.Sprintf("step %d done", i)})
			errs <- err
		}()
	}
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatalf("two notes at once: %v", err)
		}
	}
	// the same note sent again, its answer lost: noted once; the same key for another note, or by another person, is refused
	// (the review of V2.196, M1). The same copy sent again: read again, noted once.
	note0 := NotePersonalDataRequest{CommandID: "note-0", TenantID: tenant, ActorID: "dpo", RequestID: b.RequestID, Note: "step 0 done"}
	if again, err := p.Note(dpo, note0); err != nil || len(again.Events) != 4 {
		t.Fatalf("the same note again: %+v %v", again, err)
	}
	another := note0
	another.Note = "something else"
	if _, err := p.Note(dpo, another); !errors.Is(err, orgapi.ErrIdempotencyConflict) {
		t.Fatalf("another note under the same key: %v", err)
	}
	others := note0
	others.ActorID = "dpo-2"
	if _, err := p.Note(dpo2, others); !errors.Is(err, orgapi.ErrIdempotencyConflict) {
		t.Fatalf("another person's note under the same key: %v", err)
	}
	// one new command sent twice at once: one line
	for range 2 {
		go func() {
			_, err := p.Copy(dpo, CopyPersonalData{CommandID: "copy-3", TenantID: tenant, ActorID: "dpo", RequestID: b.RequestID, Hits: []int{1}})
			errs <- err
		}()
	}
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatalf("the same copy twice at once: %v", err)
		}
	}
	if copied, err := p.Copy(dpo, CopyPersonalData{CommandID: "copy-2", TenantID: tenant, ActorID: "dpo", RequestID: b.RequestID, Hits: []int{1}}); err != nil || len(copied.Items) != 1 {
		t.Fatalf("the same copy again: %+v %v", copied, err)
	}
	if now, err := p.Get(dpo, GetPersonalDataRequest{TenantID: tenant, ActorID: "dpo", RequestID: b.RequestID}); err != nil || len(now.Events) != 5 {
		t.Fatalf("the same copy noted twice: %+v %v", now.Events, err)
	}
	closed, err := p.Close(dpo, ClosePersonalDataRequest{CommandID: "close-1", TenantID: tenant, ActorID: "dpo", RequestID: b.RequestID, Outcome: "erased; the requester told"})
	if err != nil || closed.Status != RequestClosed || len(closed.Events) != 6 || closed.Events[1].Kind != "COPIED" || closed.Events[1].Note != "a copy of hits 1" ||
		closed.Events[2].Kind != "NOTED" || closed.Events[4].Kind != "COPIED" || closed.Events[5].Kind != "CLOSED" || closed.ClosedAt == nil {
		t.Fatalf("the closed request: %+v %v", closed, err)
	}
	if again, err := p.Close(dpo, ClosePersonalDataRequest{CommandID: "close-1", TenantID: tenant, ActorID: "dpo", RequestID: b.RequestID, Outcome: "erased; the requester told"}); err != nil || len(again.Events) != 6 {
		t.Fatalf("the same close again: %+v %v", again, err)
	}
	if again, err := p.Note(dpo, note0); err != nil || again.Status != RequestClosed || len(again.Events) != 6 {
		t.Fatalf("the same note after the close: %+v %v", again, err)
	}
	if _, err = p.Note(dpo, NotePersonalDataRequest{CommandID: "note-9", TenantID: tenant, ActorID: "dpo", RequestID: b.RequestID, Note: "late"}); !errors.Is(err, orgapi.ErrRejected) {
		t.Fatalf("a note on a closed request: %v", err)
	}
	list, err := p.List(dpo, ListPersonalDataRequests{TenantID: tenant, ActorID: "dpo", Status: RequestAnswered})
	if err != nil || len(list) != 1 || list[0].RequestID != r.RequestID {
		t.Fatalf("the answered requests: %+v %v", list, err)
	}
	pdrRawWrites(t, tenant, r.RequestID, b.RequestID)

	// 二 2: a party archived 37 months ago whose contact ORG keeps is listed for the privacy staff; one archived lately is not
	if dsn := os.Getenv("IDP_CARGO_MIGRATOR_DSN"); dsn != "" {
		conn, err := pgx.Connect(ctx, dsn)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close(ctx)
		for party, age := range map[string]string{"shipper-co": "37 months", "consignee-co": "1 month"} {
			if _, err = conn.Exec(ctx, `UPDATE cargo_org.business_party SET status='ARCHIVED', updated_at=now()-$3::interval WHERE tenant_id=$1 AND party_id=$2`,
				tenant, party, age); err != nil {
				t.Fatal(err)
			}
		}
		old, err := orgModule.ListLongArchivedContacts(ctx, orgapi.ListLongArchivedContacts{TenantID: tenant, ActorID: "dpo", Before: time.Now().AddDate(-3, 0, 0)})
		if err != nil || len(old) != 1 || old[0].PartyID != "shipper-co" || old[0].Contacts != 1 || time.Since(old[0].ArchivedAt) < 36*30*24*time.Hour {
			t.Fatalf("the long archived parties: %+v %v", old, err)
		}
		// the prompt is acted on: the archived party's contact is erased (the review's H2), and the prompt is gone
		if _, err = orgModule.ErasePartyContact(ctx, orgapi.ErasePartyContact{CommandID: "erase-archived", TenantID: tenant, ActorID: "org-officer",
			PartyID: "shipper-co", ExpectedRevision: 3, ContactID: "S-DOCS", Reason: "archived 36 months (privacy assessment D6)"}); err != nil {
			t.Fatalf("the erasure of an archived party's contact: %v", err)
		}
		if _, err = orgModule.AddPartyContact(ctx, orgapi.AddPartyContact{CommandID: "add-archived", TenantID: tenant, ActorID: "org-officer",
			PartyID: "consignee-co", ExpectedRevision: 1, ContactID: "X", Contact: orgapi.Contact{Purposes: []string{orgapi.ContactDocuments}, Name: "N",
				Email: "n@example.test"}}); err == nil {
			t.Fatal("any other change of an archived party's address book is refused")
		}
		if old, err = orgModule.ListLongArchivedContacts(ctx, orgapi.ListLongArchivedContacts{TenantID: tenant, ActorID: "dpo", Before: time.Now().AddDate(-3, 0, 0)}); err != nil || len(old) != 0 {
			t.Fatalf("the prompt after the erasure: %+v %v", old, err)
		}
	}
}

// pdrRawWrites are the request tables' rules past the application, as the migrator.
func pdrRawWrites(t *testing.T, tenant, request, closed string) {
	t.Helper()
	dsn := os.Getenv("IDP_CARGO_MIGRATOR_DSN")
	if dsn == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("IDP_CARGO_MIGRATOR_DSN required in CI")
		}
		return
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	q := func(s string) string {
		return strings.NewReplacer("$T", "'"+tenant+"'", "$R", "'"+request+"'", "$C", "'"+closed+"'").Replace(s)
	}
	for _, c := range []struct{ name, sql, constraint string }{
		{"the hits rewritten", `UPDATE cargo_platform.personal_data_request SET hits='[]' WHERE tenant_id=$T AND request_id=$R`, "personal_data_request_kept"},
		{"answered back to open", `UPDATE cargo_platform.personal_data_request SET status='OPEN' WHERE tenant_id=$T AND request_id=$R`, "personal_data_request_kept"},
		{"a request deleted", `DELETE FROM cargo_platform.personal_data_request WHERE tenant_id=$T AND request_id=$R`, "personal_data_request_kept"},
		{"a request written answered", `INSERT INTO cargo_platform.personal_data_request (tenant_id,request_id,kind,requester_reference,looked_for,hits,status,opened_by,opened_at)
            VALUES ($T,'PDR-` + strings.Repeat("0", 32) + `','ACCESS','T','{name}','[]','ANSWERED','dpo',now())`, "personal_data_request_opens"},
		{"closed without an outcome", `UPDATE cargo_platform.personal_data_request SET status='CLOSED', closed_by='dpo', closed_at=now() WHERE tenant_id=$T AND request_id=$R`,
			"personal_data_request_closed"},
		{"an event changed", `UPDATE cargo_platform.personal_data_request_event SET note='x' WHERE tenant_id=$T AND request_id=$R`, "personal_data_request_event_kept"},
		{"an event after the close", `INSERT INTO cargo_platform.personal_data_request_event (tenant_id,request_id,event_no,kind,actor_id,at)
            SELECT $T,$C,max(event_no)+1,'NOTED','dpo',now() FROM cargo_platform.personal_data_request_event WHERE tenant_id=$T AND request_id=$C`,
			"personal_data_request_event_closed"},
		{"the incomplete contexts rewritten", `UPDATE cargo_platform.personal_data_request SET incomplete='{ORG}' WHERE tenant_id=$T AND request_id=$R`, "personal_data_request_kept"},
		{"an event out of order", `INSERT INTO cargo_platform.personal_data_request_event (tenant_id,request_id,event_no,kind,actor_id,at) VALUES ($T,$R,9,'NOTED','dpo',now())`,
			"personal_data_request_event_numbered"},
		{"a command noted twice", `INSERT INTO cargo_platform.personal_data_request_event (tenant_id,request_id,event_no,kind,actor_id,at,command_id)
            SELECT $T,$R,max(event_no)+1,'NOTED','dpo',now(),max(command_id) FROM cargo_platform.personal_data_request_event WHERE tenant_id=$T AND request_id=$R`,
			"personal_data_request_event_command"},
	} {
		_, err := conn.Exec(ctx, q(c.sql))
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.ConstraintName != c.constraint {
			t.Errorf("%s: %v, want %s", c.name, err, c.constraint)
		}
	}
}

// 二 1 (V2.172): SEA answers where a person signed VGM assertions, by the name in any case and spacing, and logs each as
// a read for the person's own request; a name never signed finds nothing.
func TestSEAFindsWhereAPersonSigned(t *testing.T) {
	d := newReworkDay(t, "pdr-sea-")
	d.stuffedWithTheFirstSeal()
	hits, err := d.sea.FindPersonalData(d.ctx, seaapi.FindPersonalData{TenantID: d.tenant, ActorID: "dpo", Values: kernel.NewPersonalDataValues([]string{" ADA "}, nil, nil)})
	if err != nil || len(hits) != 1 || hits[0].Subject != "CV-1" || len(hits[0].Versions) != 1 || hits[0].Versions[0] != 1 || hits[0].Kind != "VGM_SIGNATORY" {
		t.Fatalf("Ada's signatures: %+v %v", hits, err)
	}
	log, err := d.sea.ReadVgmSignatoryAccess(d.ctx, seaapi.ReadVgmSignatoryAccess{TenantID: d.tenant, ActorID: "dpo", VisitID: "CV-1", Version: 1})
	if err != nil || len(log) != 1 || log[0].Purpose != string(kernel.PurposeDataSubjectRequest) || log[0].ActorID != "dpo" {
		t.Fatalf("the search logged: %+v %v", log, err)
	}
	if none, err := d.sea.FindPersonalData(d.ctx, seaapi.FindPersonalData{TenantID: d.tenant, ActorID: "dpo", Values: kernel.NewPersonalDataValues([]string{"Bob"}, nil, nil)}); err != nil || len(none) != 0 {
		t.Fatalf("a name never signed: %+v %v", none, err)
	}
}

// 二 1 and 2 (V2.172) through the API: the privacy role opens a request (ops is refused), and its to-do list holds the
// requests it has not answered for ten days (none here: the request is new).
func TestPersonalDataRequestsThroughTheAPI(t *testing.T) {
	p := openPlatform(t)
	cfg := APIConfig{TokenKey: []byte("api-test-key-of-thirty-two-bytes!!"), TokenIssuer: "idp-cargo-test", TokenAudience: "idp-cargo-api",
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), MarginFloorBP: 2000}
	h, err := p.API(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	c := apiClient{t: t, srv: srv}
	tenant := uniqueTenant("pdr-api-")
	token := func(actor string, roles ...string) string {
		perms, err := RolePermissions(roles, nil)
		if err != nil {
			t.Fatal(err)
		}
		tok, err := MintDevToken(cfg, tenant, actor, perms, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	privacy, ops := token("pia", "privacy"), token("otto", "ops")
	occurred := fmt.Sprintf(`"occurred_at":%q`, time.Now().UTC().Add(-time.Minute).Format(time.RFC3339))
	body := `{"kind":"ACCESS","requester_reference":"TICKET-1","email":"someone@example.test",` + occurred + `}`
	if r := c.do("POST", "/v1/personal-data-requests", ops, body, "Idempotency-Key", "pdr-1"); r.status != http.StatusForbidden {
		t.Fatalf("ops opens a request: %d %v", r.status, r.body)
	}
	r := c.do("POST", "/v1/personal-data-requests", privacy, body, "Idempotency-Key", "pdr-1")
	id, _ := r.body["request_id"].(string)
	if r.status != http.StatusOK || id == "" || r.body["status"] != RequestOpen {
		t.Fatalf("the privacy role opens a request: %d %v", r.status, r.body)
	}
	if r = c.do("GET", "/v1/personal-data-requests/"+id, privacy, ""); r.status != http.StatusOK || fmt.Sprint(r.body["looked_for"]) != "[email]" {
		t.Fatalf("the request read: %d %v", r.status, r.body)
	}
	if r = c.do("GET", "/v1/personal-data-requests/"+id, ops, ""); r.status != http.StatusForbidden {
		t.Fatalf("ops reads a request: %d", r.status)
	}
	if r = c.do("GET", "/v1/to-dos?role=privacy", privacy, ""); r.status != http.StatusOK {
		t.Fatalf("the privacy role's to-dos: %d %v", r.status, r.body)
	}
}
