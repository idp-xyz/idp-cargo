//go:build integration

package integration

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	bentopg "go.idp.xyz/idp-bento-go/postgres"
	comapi "go.idp.xyz/idp-cargo/internal/contexts/com/api"
	"go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	orgapi "go.idp.xyz/idp-cargo/internal/contexts/org/api"
)

// countries is the registration country of the parties dispatches go to.
var countries = map[string]string{"customer-O-A": "CN", "agent-ny": "US", "agent-hk": "HK", "carrier-cn": "CN"}

func (w *world) GetPartyIdentity(_ context.Context, q orgapi.GetPartyIdentity) (orgapi.PartyIdentity, error) {
	c, ok := countries[q.PartyID]
	if !ok {
		return orgapi.PartyIdentity{}, fmt.Errorf("%w: stub", orgapi.ErrNotFound)
	}
	return orgapi.PartyIdentity{PartyID: q.PartyID, Revision: 1, Status: "ACTIVE", LegalName: "Party " + q.PartyID, CountryCode: c}, nil
}

// GetContactTransferRegister answers from the register state and the reservations the test sets.
// RecordContactTransferOutcome fakes ORG's record of DOC's outcome (V2.159): SENT and UNKNOWN while the keys are held,
// FAILED releasing them.
func (w *world) RecordContactTransferOutcome(_ context.Context, c orgapi.RecordContactTransferOutcome) (orgapi.TransferReceipt, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.outcomes == nil {
		w.outcomes = map[string][]string{}
	}
	got := w.outcomes[c.DispatchID]
	switch {
	case len(got) > 0 && got[len(got)-1] == c.Outcome:
		return orgapi.TransferReceipt{}, nil
	case c.ExpectedOutcomeNo != nil && *c.ExpectedOutcomeNo != len(got):
		return orgapi.TransferReceipt{}, orgapi.ErrConflict
	case c.Outcome == "FAILED":
		delete(w.reserved, c.DispatchID)
	case len(w.reserved[c.DispatchID]) == 0:
		return orgapi.TransferReceipt{}, orgapi.ErrReservationReleased
	}
	w.outcomes[c.DispatchID] = append(got, c.Outcome)
	return orgapi.TransferReceipt{}, nil
}

func (w *world) GetContactTransferOutcome(_ context.Context, q orgapi.GetContactTransferOutcome) (orgapi.ContactTransferOutcome, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	got := w.outcomes[q.DispatchID]
	v := orgapi.ContactTransferOutcome{DispatchID: q.DispatchID, OutcomeNo: len(got), Held: len(w.reserved[q.DispatchID]) > 0}
	if len(got) > 0 {
		v.Outcome = got[len(got)-1]
	}
	return v, nil
}

func (w *world) GetContactTransferRegister(_ context.Context, q orgapi.GetContactTransferRegister) (orgapi.ContactTransferRegister, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	r := orgapi.ContactTransferRegister{Year: 2026, Revision: 3, Persons: 79_000, State: orgapi.TransferOK}
	if w.register != "" {
		r.State = w.register
	}
	if w.safeguard != "" {
		r.Safeguard = &orgapi.TransferSafeguard{SafeguardID: "SG-1", Kind: w.safeguard, Reference: "CAC filing 2026-001"}
	}
	r.DispatchKeys = append([]string(nil), w.reserved[q.DispatchID]...)
	return r, nil
}

// contacts gives O-A's shipper an ORG contact consenting to both, the shipper also as notify party with the same
// contact, and its consignee an order contact consenting to be provided only; the customer is customer-O-A.
func (w *world) contacts(state string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	o := w.orders["O-A"]
	o.CustomerPartyID, o.Contacts = "customer-O-A", comapi.ContactsStatus{State: state}
	if len(o.Parties) == 2 {
		o.Parties = append(o.Parties, view(comapi.PartyNotify, "shipper-O-A", "CN", 1))
	}
	for i, p := range o.Parties {
		o.Parties[i].HasContact = true
		switch p.Role {
		case comapi.PartyShipper, comapi.PartyNotify:
			o.Parties[i].Contact = &comapi.FrozenContact{Source: comapi.FromORG, ORGContactID: "C-SH", ORGVersion: 2,
				Contact: comapi.Contact{Name: "张三", Mobile: "+86 138 0000 0000", Email: "zhang@example.cn"},
				Consent: &comapi.ContactConsent{NoticeVersion: "PI-2026-01", ProvideToOthers: true, CrossBorder: true, Basis: comapi.ConsentSubjectConfirmed,
					EvidenceRef: "consent/C-SH", ORGRevision: 2}}
		case comapi.PartyConsignee:
			o.Parties[i].Contact = &comapi.FrozenContact{Source: comapi.FromOrder, Contact: comapi.Contact{Name: "John Receiver", Phone: "+1 718 555 0100"},
				Consent: &comapi.ContactConsent{NoticeVersion: "PI-2026-01", ProvideToOthers: true, Basis: comapi.ConsentCustomerUndertaking,
					EvidenceRef: "order/O-A"}}
		}
		if state != comapi.ContactsInUse {
			o.Parties[i].Contact = nil
		}
	}
	w.orders["O-A"] = o
}

// A HAWB copied to the ordering party as a draft, then issued and dispatched to the destination agent abroad with
// only the consenting contact, sent once ORG holds the reservation; the register's block; a copy refused once a contact
// is gone; the provision records; and what the database refuses past DOC.
func TestDocumentDispatchOnPostgres(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.w.reserved, f.w.crossNow = map[string][]string{}, true
	f.authority(t, "AUTH-H", api.KindHAWB, "", 0)
	f.w.finalize(1, true, 318_000)
	f.w.order("O-A", 1)
	f.w.contacts(comapi.ContactsInUse)
	if _, err := f.module.DraftTransportDocument(ctx, api.DraftTransportDocument{CommandID: "draft-h1", TenantID: f.tenant, ActorID: "doc-1", DocumentID: "DOC-H1",
		Kind: api.KindHAWB, MovementID: "AM-1", ShipmentID: "SH-A", PaymentIndicator: api.PaymentPrepaid, OccurredAt: f.hours(1)}); err != nil {
		t.Fatal(err)
	}
	preview, err := f.module.RenderDocumentVersion(ctx, api.RenderDocumentVersion{TenantID: f.tenant, DocumentID: "DOC-H1"})
	if err != nil || preview.Status != api.VersionDraft || preview.Template != api.TemplateAWB || !bytes.HasPrefix(preview.PDF, []byte("%PDF-1.4")) ||
		!bytes.Contains(preview.PDF, []byte("(DRAFT - NOT VALID)")) || bytes.Contains(preview.PDF, []byte("<5F204E09>")) || len(preview.SHA256) != 64 {
		t.Fatalf("draft preview: %+v %v", preview.Status, err)
	}
	prepare := func(command, dispatch, recipient, role string, version int, h int) (api.Receipt, error) {
		return f.module.PrepareDocumentDispatch(ctx, api.PrepareDocumentDispatch{CommandID: command, TenantID: f.tenant, ActorID: "doc-1", DispatchID: dispatch,
			DocumentID: "DOC-H1", Version: version, RecipientParty: recipient, RecipientRole: role, Channel: api.ChannelEmailPDF, OccurredAt: f.hours(h)})
	}
	if _, err = prepare("dsp-draft-agent", "DSP-0", "agent-ny", api.RecipientDestinationAgent, 0, 2); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("a draft to the agent: %v", err)
	}
	if _, err = prepare("dsp-fake-customer", "DSP-0", "agent-ny", api.RecipientOrderingParty, 0, 2); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("the agent claiming to be the ordering party: %v", err)
	}
	r, err := prepare("dsp-draft", "DSP-1", "customer-O-A", api.RecipientOrderingParty, 0, 2)
	if err != nil || r.DocumentID != "DSP-1" || r.Version != 1 || r.NewRevision != 1 {
		t.Fatalf("a draft to the ordering party: %+v %v", r, err)
	}
	if again, err := prepare("dsp-draft", "DSP-1", "customer-O-A", api.RecipientOrderingParty, 0, 2); err != nil || again != r {
		t.Fatalf("replay: %+v %v", again, err)
	}
	// to the ordering party: the consignee's contact it gave on the order comes back; the shipper's ORG contact is
	// provided to it, with consent
	d1, err := f.module.GetDispatch(ctx, api.GetDispatch{TenantID: f.tenant, DispatchID: "DSP-1"})
	if err != nil || d1.State != api.DispatchPrepared || d1.VersionStatus != api.VersionDraft || len(d1.Contacts) != 3 ||
		d1.Contacts[0].Classification != api.ContactProvision || d1.Contacts[0].LegalPath != api.PathConsent || d1.Contacts[0].Status != api.ContactIncluded ||
		d1.Contacts[0].Key != "ORG:shipper-O-A:C-SH" || d1.Contacts[0].Source != "ORG" || d1.Contacts[0].PartyID != "shipper-O-A" ||
		d1.Contacts[1].Key != "COM:O-A:CONSIGNEE:1" || d1.Contacts[1].Classification != api.ContactNotProvided || d1.Contacts[1].Source != "ORDER" ||
		d1.Contacts[2].Key != d1.Contacts[0].Key || d1.Contacts[2].PartyRole != comapi.PartyNotify || len(d1.CrossBorderKeys) != 0 ||
		d1.Recipient.Country != "CN" || d1.OrderingParty != "customer-O-A" {
		t.Fatalf("draft dispatch: %+v %v", d1, err)
	}
	copy1, err := f.module.GetDispatchCopy(ctx, api.GetDispatchCopy{TenantID: f.tenant, ActorID: "doc-1", DispatchID: "DSP-1"})
	if err != nil || !bytes.Contains(copy1.PDF, []byte("<5F204E09>")) || !bytes.Contains(copy1.PDF, []byte("(CONSIGNEE: John Receiver, +1 718 555 0100)")) ||
		!bytes.Contains(copy1.PDF, []byte("(DRAFT - NOT VALID)")) {
		t.Fatalf("the ordering party's copy has every contact: %v", err)
	}

	// approve and issue; the draft copy still renders as it was sent
	if _, err = f.module.ApproveTransportDocument(ctx, api.ApproveTransportDocument{CommandID: "approve-h1", TenantID: f.tenant, ActorID: "doc-2", DocumentID: "DOC-H1",
		ExpectedRevision: 1, OccurredAt: f.hours(3)}); err != nil {
		t.Fatal(err)
	}
	f.w.order("O-A", 1, "DOC-H1")
	f.w.contacts(comapi.ContactsInUse)
	if _, err = f.module.IssueTransportDocument(ctx, api.IssueTransportDocument{CommandID: "issue-h1", TenantID: f.tenant, ActorID: "doc-2", DocumentID: "DOC-H1",
		ExpectedRevision: 2, CreditOverrideReason: "FIN not in service", OccurredAt: f.hours(4)}); err != nil {
		t.Fatal(err)
	}
	if again, err := f.module.GetDispatchCopy(ctx, api.GetDispatchCopy{TenantID: f.tenant, ActorID: "doc-1", DispatchID: "DSP-1"}); err != nil ||
		!bytes.Equal(again.PDF, copy1.PDF) {
		t.Fatalf("the draft copy after issue: %v", err)
	}
	if r, err = prepare("dsp-agent", "DSP-2", "agent-ny", api.RecipientDestinationAgent, 0, 5); err != nil || r.Version != 1 {
		t.Fatalf("issued copy to the agent: %+v %v", r, err)
	}
	d2, err := f.module.GetDispatch(ctx, api.GetDispatch{TenantID: f.tenant, DispatchID: "DSP-2"})
	if err != nil || d2.VersionStatus != api.VersionIssued || d2.Recipient.Country != "US" || d2.Contacts[0].Classification != api.ContactCrossBorder ||
		d2.Contacts[0].LegalPath != api.PathThresholdExempt || d2.Contacts[0].Status != api.ContactIncluded || d2.Contacts[0].Consent == nil ||
		d2.Contacts[0].Consent.ORGRevision != 3 || d2.Contacts[0].Consent.NoticeVersion != "PI-2026-02" || d2.Contacts[1].Status != api.ContactOmitted ||
		d2.Contacts[1].OmitReason != api.OmitNoTransferConsent || d2.Contacts[2].Status != api.ContactIncluded ||
		!slices.Equal(d2.CrossBorderKeys, []string{"ORG:shipper-O-A:C-SH"}) || d2.RegisterYear != 2026 || d2.RegisterState != orgapi.TransferOK {
		t.Fatalf("agent dispatch: %+v %v", d2, err)
	}
	if _, err = f.module.GetDispatchCopy(ctx, api.GetDispatchCopy{TenantID: f.tenant, ActorID: "doc-1", DispatchID: "DSP-2"}); !errors.Is(err, api.ErrRejected) ||
		!strings.Contains(err.Error(), "DOC_TRANSFER_NOT_RESERVED") {
		t.Fatalf("a copy abroad before ORG holds its contacts: %v", err)
	}
	outcome := func(command, dispatch, outcome, reference string, revision int64, h int) (api.Receipt, error) {
		return f.module.RecordDispatchOutcome(ctx, api.RecordDispatchOutcome{CommandID: command, TenantID: f.tenant, ActorID: "doc-1", DispatchID: dispatch,
			ExpectedRevision: revision, Outcome: outcome, Reference: reference, OccurredAt: f.hours(h)})
	}
	if _, err = outcome("sent-early", "DSP-2", api.DispatchSent, "smtp:250 2.0.0 queued", 1, 6); !errors.Is(err, api.ErrRejected) ||
		!strings.Contains(err.Error(), "DOC_TRANSFER_NOT_RESERVED") {
		t.Fatalf("sent before ORG holds the reservation: %v", err)
	}
	f.w.mu.Lock()
	f.w.reserved["DSP-2"] = []string{"ORG:shipper-O-A:C-SH"}
	f.w.mu.Unlock()
	copy2, err := f.module.GetDispatchCopy(ctx, api.GetDispatchCopy{TenantID: f.tenant, ActorID: "doc-1", DispatchID: "DSP-2"})
	if err != nil || bytes.Count(copy2.PDF, []byte("<5F204E09>")) != 2 || bytes.Contains(copy2.PDF, []byte("John Receiver")) ||
		bytes.Contains(copy2.PDF, []byte("NOT VALID")) || copy2.Dispatch.CopySHA256 != d2.CopySHA256 {
		t.Fatalf("the agent's copy carries the consenting contact, as shipper and notify party, only: %v", err)
	}
	// the recheck's N1: ORG holds UNKNOWN from an attempt whose DOC write failed; the retry converges
	f.w.mu.Lock()
	f.w.outcomes = map[string][]string{"DSP-2": {"UNKNOWN"}}
	f.w.mu.Unlock()
	if _, err = outcome("unknown-2", "DSP-2", api.DispatchUnknown, "", 1, 6); err != nil {
		t.Fatal(err)
	}
	// V2.159 (验收标准_阶段8 七 3): the platform's list of the dispatches whose outcome is not known since before a time
	unknown := func(before time.Time) []string {
		t.Helper()
		found, err := f.module.ListDispatchesOutcomeUnknown(ctx, api.ListDispatchesOutcomeUnknown{TenantID: f.tenant, Before: before})
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, d := range found {
			ids = append(ids, d.DispatchID)
		}
		return ids
	}
	// on DOC's clock (七之二 4), not the business time the client gave
	if got := unknown(time.Now().Add(time.Minute)); !slices.Equal(got, []string{"DSP-2"}) {
		t.Fatalf("not known since a minute ahead: %v", got)
	}
	if got := unknown(time.Now().Add(-time.Hour)); len(got) != 0 {
		t.Fatalf("not known since an hour ago: %v", got)
	}
	if got := f.w.outcomes["DSP-2"]; !slices.Equal(got, []string{"UNKNOWN"}) {
		t.Fatalf("ORG's UNKNOWN once: %v", got)
	}
	if r, err = outcome("sent-2", "DSP-2", api.DispatchSent, "smtp:250 2.0.0 queued", 2, 7); err != nil || r.NewRevision != 3 {
		t.Fatalf("sent: %+v %v", r, err)
	}
	if got := f.w.outcomes["DSP-2"]; !slices.Equal(got, []string{"UNKNOWN", "SENT"}) {
		t.Fatalf("DOC told ORG SENT first (七之二 2), decided on its UNKNOWN: %v", got)
	}
	if got := unknown(f.hours(48)); len(got) != 0 {
		t.Fatalf("sent at last: %v", got)
	}
	if _, err = outcome("failed-2", "DSP-2", api.DispatchFailed, "bounce", 3, 8); !errors.Is(err, api.ErrRejected) {
		t.Fatalf("an outcome after sent: %v", err)
	}

	// the person withdraws consent to go abroad in ORG after the order: no copy is made again, the next leaves them off
	f.w.mu.Lock()
	f.w.crossNow = false
	f.w.mu.Unlock()
	if _, err = f.module.GetDispatchCopy(ctx, api.GetDispatchCopy{TenantID: f.tenant, ActorID: "doc-1", DispatchID: "DSP-2"}); !errors.Is(err, api.ErrRejected) ||
		!strings.Contains(err.Error(), "DOC_COPY_CHANGED") {
		t.Fatalf("a copy after the consent was withdrawn: %v", err)
	}
	if _, err = prepare("dsp-withdrawn", "DSP-7", "agent-ny", api.RecipientDestinationAgent, 0, 8); err != nil {
		t.Fatal(err)
	}
	if d7, _ := f.module.GetDispatch(ctx, api.GetDispatch{TenantID: f.tenant, DispatchID: "DSP-7"}); d7.Contacts[0].OmitReason != api.OmitNoTransferConsent ||
		d7.Contacts[2].OmitReason != api.OmitNoTransferConsent || len(d7.CrossBorderKeys) != 0 {
		t.Fatalf("a withdrawn consent: %+v", d7.Contacts)
	}
	f.w.mu.Lock()
	f.w.crossNow = true
	f.w.mu.Unlock()

	// the register blocked: nobody's contact goes abroad; a carrier in China still gets the consenting contacts
	f.w.mu.Lock()
	f.w.register = orgapi.TransferBlocked
	f.w.mu.Unlock()
	if _, err = prepare("dsp-blocked", "DSP-3", "agent-hk", api.RecipientDestinationAgent, 0, 9); !errors.Is(err, api.ErrRejected) ||
		!strings.Contains(err.Error(), "DOC_TRANSFER_BLOCKED") {
		t.Fatalf("Hong Kong while the register is blocked: %v", err)
	}
	if _, err = prepare("dsp-carrier", "DSP-4", "carrier-cn", api.RecipientCarrier, 1, 9); err != nil {
		t.Fatal(err)
	}
	d4, _ := f.module.GetDispatch(ctx, api.GetDispatch{TenantID: f.tenant, DispatchID: "DSP-4"})
	if d4.Contacts[0].Classification != api.ContactProvision || d4.Contacts[0].LegalPath != api.PathConsent || d4.Contacts[1].Status != api.ContactIncluded ||
		d4.RegisterState != orgapi.TransferBlocked {
		t.Fatalf("carrier dispatch: %+v", d4.Contacts)
	}
	if _, err = outcome("failed-4", "DSP-4", api.DispatchFailed, "smtp:550 5.1.1 unknown mailbox", 1, 10); err != nil {
		t.Fatalf("failed: %v", err)
	}
	f.w.mu.Lock()
	f.w.register, f.w.safeguard = orgapi.TransferOK, orgapi.SafeguardStandardContract
	f.w.mu.Unlock()
	if _, err = prepare("dsp-hk", "DSP-5", "agent-hk", api.RecipientDestinationAgent, 0, 11); err != nil {
		t.Fatal(err)
	}
	if d5, _ := f.module.GetDispatch(ctx, api.GetDispatch{TenantID: f.tenant, DispatchID: "DSP-5"}); d5.Contacts[0].LegalPath != api.PathStandardContract {
		t.Fatalf("under the tenant's standard contract: %+v", d5.Contacts[0])
	}

	// the order closed: its contacts are restricted, the copies can no longer be made
	f.w.contacts(comapi.ContactsRestricted)
	if _, err = f.module.GetDispatchCopy(ctx, api.GetDispatchCopy{TenantID: f.tenant, ActorID: "doc-1", DispatchID: "DSP-2"}); !errors.Is(err, api.ErrRejected) ||
		!strings.Contains(err.Error(), "DOC_COPY_CHANGED") {
		t.Fatalf("a copy after the contacts were restricted: %v", err)
	}
	if _, err = prepare("dsp-closed", "DSP-6", "agent-ny", api.RecipientDestinationAgent, 0, 12); err != nil {
		t.Fatal(err)
	}
	if d6, _ := f.module.GetDispatch(ctx, api.GetDispatch{TenantID: f.tenant, DispatchID: "DSP-6"}); d6.Contacts[0].OmitReason != api.OmitErased ||
		d6.Contacts[0].Key != "COM:O-A:SHIPPER:1" || len(d6.CrossBorderKeys) != 0 {
		t.Fatalf("contacts of a closed order are left off: %+v", d6.Contacts)
	}

	// lists and the provision records
	if list, err := f.module.ListDocumentDispatches(ctx, api.ListDocumentDispatches{TenantID: f.tenant, DocumentID: "DOC-H1"}); err != nil || len(list) != 6 {
		t.Fatalf("dispatches of DOC-H1: %d %v", len(list), err)
	}
	period := api.ListContactProvisions{TenantID: f.tenant, ActorID: "intruder", From: f.hours(0), Until: f.hours(24)}
	if _, err = f.module.ListContactProvisions(ctx, period); !errors.Is(err, api.ErrUnauthorized) {
		t.Fatalf("provision records to someone not allowed: %v", err)
	}
	period.ActorID = "privacy-officer"
	if got, err := f.module.ListContactProvisions(ctx, period); err != nil || len(got) != 6 || got[1].DispatchID != "DSP-2" || got[1].State != api.DispatchSent {
		t.Fatalf("provision records: %v", err)
	}
	want := []string{"IssuanceAuthorityRecorded", "TransportDocumentDrafted", "DocumentDispatchPrepared", "TransportDocumentApproved", "TransportDocumentIssued",
		"DocumentDispatchPrepared", "DocumentDispatchOutcomeUnknown", "DocumentDispatched", "DocumentDispatchPrepared", "DocumentDispatchPrepared",
		"DocumentDispatchFailed",
		"DocumentDispatchPrepared", "DocumentDispatchPrepared"}
	if got := f.outboxTypes(t); !slices.Equal(got, want) {
		t.Fatalf("outbox %v", got)
	}

	// no name, phone or e-mail in DOC's tables or events
	var leaks int
	if err = f.within(t, func(ctx context.Context, e bentopg.Executor) error {
		return e.QueryRow(ctx, `SELECT (SELECT count(*) FROM cargo_doc.document_dispatch x WHERE x.tenant_id=$1 AND to_jsonb(x)::text ~ '张三|John|5550100|example')
            + (SELECT count(*) FROM cargo_doc.dispatch_contact c WHERE c.tenant_id=$1 AND to_jsonb(c)::text ~ '张三|John|5550100|example')
            + (SELECT count(*) FROM bento.outbox o WHERE o.scope=$1 AND o.payload::text ~ '张三|John|5550100|example')`, f.tenant).Scan(&leaks)
	}); err != nil || leaks != 0 {
		t.Fatalf("personal data in DOC's records: %d %v", leaks, err)
	}

	// past DOC on the application role
	for name, tc := range map[string]struct {
		sql   string
		state string
		check string // the constraint that refuses it, when it matters which
	}{
		"contact rewritten": {`UPDATE cargo_doc.dispatch_contact SET status='INCLUDED',omit_reason=NULL WHERE tenant_id=$1 AND dispatch_id='DSP-2' AND contact_no=2`, "42501|23001", ""},
		"outcome rewritten": {`UPDATE cargo_doc.dispatch_outcome SET outcome='FAILED' WHERE tenant_id=$1`, "42501|23001", ""},
		"recipient changed": {`UPDATE cargo_doc.document_dispatch SET recipient_party_id='agent-hk' WHERE tenant_id=$1 AND dispatch_id='DSP-6'`, "42501|23001", ""},
		"sent reopened":     {`UPDATE cargo_doc.document_dispatch SET state='PREPARED' WHERE tenant_id=$1 AND dispatch_id='DSP-2'`, "23001", ""},
		"state behind DOC":  {`UPDATE cargo_doc.document_dispatch SET state='SENT' WHERE tenant_id=$1 AND dispatch_id='DSP-6'`, "23514", "document_dispatch_consistent"},
		"contact added late": {`INSERT INTO cargo_doc.dispatch_contact (tenant_id,dispatch_id,contact_no,contact_key,party_role,order_id,source,classification,legal_path,status,
            omit_reason) VALUES ($1,'DSP-6',9,'ORG:p:C-X','SHIPPER','O-A','ORG','CROSS_BORDER','NONE','OMITTED','ERASED')`, "23514", "dispatch_records_with_dispatch"},
		"abroad without consent": {`INSERT INTO cargo_doc.dispatch_contact (tenant_id,dispatch_id,contact_no,contact_key,party_role,order_id,source,classification,legal_path,status)
            VALUES ($1,'DSP-6',9,'ORG:p:C-X','SHIPPER','O-A','ORG','CROSS_BORDER','CONSENT_WITH_THRESHOLD_EXEMPTION','INCLUDED')`, "23514", "dispatch_contact_path"},
		"draft to the agent": {`INSERT INTO cargo_doc.document_dispatch (tenant_id,dispatch_id,document_id,version_no,kind,version_status,recipient_party_id,recipient_country,
            recipient_role,channel,copy_sha256,template,register_year,register_state,state,prepared_by,prepared_at,entered_at) VALUES ($1,'DSP-X','DOC-H1',1,'HAWB',
            'DRAFT','agent-ny','US','DESTINATION_AGENT','EMAIL_PDF',repeat('a',64),'IDP-AWB-V1',2026,'OK','PREPARED','x',now(),now())`, "23514", "document_dispatch_draft"},
		"a draft to an unknown ordering party": {`INSERT INTO cargo_doc.document_dispatch (tenant_id,dispatch_id,document_id,version_no,kind,version_status,
            recipient_party_id,recipient_country,recipient_role,channel,copy_sha256,template,register_year,register_state,state,prepared_by,prepared_at,entered_at)
            VALUES ($1,'DSP-X','DOC-H1',1,'HAWB','DRAFT','agent-ny','US','ORDERING_PARTY','EMAIL_PDF',repeat('a',64),'IDP-AWB-V1',2026,'OK','PREPARED','x',now(),
            now())`, "23514", "document_dispatch_ordering_party"},
		"provided abroad as if in China": {`WITH x AS (INSERT INTO cargo_doc.document_dispatch (tenant_id,dispatch_id,document_id,version_no,kind,version_status,
            recipient_party_id,recipient_country,recipient_role,channel,copy_sha256,template,register_year,register_state,state,prepared_by,prepared_at,entered_at)
            VALUES ($1,'DSP-Y','DOC-H1',1,'HAWB','ISSUED','agent-ny','US','DESTINATION_AGENT','EMAIL_PDF',repeat('a',64),'IDP-AWB-V1',2026,'OK','PREPARED','x',
            now(),now()) RETURNING tenant_id) INSERT INTO cargo_doc.dispatch_contact (tenant_id,dispatch_id,contact_no,contact_key,party_role,order_id,source,
            classification,legal_path,status,consent_provide_to_others,consent_cross_border) SELECT tenant_id,'DSP-Y',1,'ORG:p:C-X','SHIPPER','O-A','ORG',
            'PROVISION','CONSENT','INCLUDED',true,false FROM x`, "23514", "document_dispatch_consistent"},
		"dispatch deleted": {`DELETE FROM cargo_doc.document_dispatch WHERE tenant_id=$1 AND dispatch_id='DSP-6'`, "42501|23001", ""},
	} {
		err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
			_, err := e.Exec(ctx, tc.sql, f.tenant)
			return err
		})
		var pgErr *pgconn.PgError
		if state := sqlState(err); state == "" || !strings.Contains(tc.state, state) || tc.check != "" && (!errors.As(err, &pgErr) || pgErr.ConstraintName != tc.check) {
			t.Errorf("%s: %v (state %s), want %s %s", name, err, state, tc.state, tc.check)
		}
		t.Logf("%s refused: %v", name, err)
	}
	purgeDispatchContacts(t, f) // V2.160
}

// purgeDispatchContacts: 验收标准_阶段8_费用余下与后台作业.md 八 (V2.160). Nothing is purged before three years; the
// database refuses a purge record of a younger dispatch, a contact deleted without its dispatch's purge, and a purge that
// leaves some of them. DSP-1 and DSP-2 made four years old (as the migrator, past the triggers): a batch of one purges the
// older's three contacts, which the dispatch then reports; no copy and no outcome after; the next batch the other.
func purgeDispatchContacts(t *testing.T, f *fixture) {
	t.Helper()
	ctx := context.Background()
	purge := func(limit int) api.PurgeResult {
		t.Helper()
		r, err := f.module.PurgeDispatchContacts(ctx, api.PurgeDispatchContacts{TenantID: f.tenant, Limit: limit})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := purge(10); r != (api.PurgeResult{}) {
		t.Fatalf("purged before three years: %+v", r)
	}
	raw := func(name, check string, statements ...string) {
		t.Helper()
		err := f.within(t, func(ctx context.Context, e bentopg.Executor) error {
			for _, sql := range statements {
				if _, err := e.Exec(ctx, sql, f.tenant); err != nil {
					return err
				}
			}
			return nil
		})
		var pgErr *pgconn.PgError
		code := check == "" || check == "42501" // a code, not a constraint: "" the trigger's 23001
		if !errors.As(err, &pgErr) || (!code && pgErr.ConstraintName != check) || (check == "" && pgErr.Code != "23001") || (check == "42501" && pgErr.Code != check) {
			t.Errorf("%s: %v, want %s", name, err, check)
		}
	}
	const record = `INSERT INTO cargo_doc.dispatch_contacts_purge (tenant_id,dispatch_id,contacts,purged_at) VALUES ($1,'DSP-1',0,now())`
	raw("a purge of a dispatch entered today", "dispatch_contacts_purge_due", record)
	raw("a contact deleted without its purge", "", `DELETE FROM cargo_doc.dispatch_contact WHERE tenant_id=$1 AND dispatch_id='DSP-1'`)
	// DSP-1's outcome not known: on the documents team's list until its contacts are purged (the review's M1)
	d1, err := f.module.GetDispatch(ctx, api.GetDispatch{TenantID: f.tenant, DispatchID: "DSP-1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.module.RecordDispatchOutcome(ctx, api.RecordDispatchOutcome{CommandID: "unknown-1", TenantID: f.tenant, ActorID: "doc-1", DispatchID: "DSP-1",
		ExpectedRevision: d1.Revision, Outcome: api.DispatchUnknown, OccurredAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	unknown := func() bool {
		t.Helper()
		found, err := f.module.ListDispatchesOutcomeUnknown(ctx, api.ListDispatchesOutcomeUnknown{TenantID: f.tenant, Before: time.Now().Add(time.Minute)})
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(found, func(d api.DocumentDispatch) bool { return d.DispatchID == "DSP-1" })
	}
	if !unknown() {
		t.Fatal("DSP-1 not known: listed")
	}
	dsn := os.Getenv("IDP_CARGO_MIGRATOR_DSN")
	if dsn == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("IDP_CARGO_MIGRATOR_DSN required in CI; skipping forbidden")
		}
		t.Log("IDP_CARGO_MIGRATOR_DSN not set: the purge of dispatches four years old is not tried")
		return
	}
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `SET LOCAL session_replication_role = replica`); err == nil {
		_, err = tx.Exec(ctx, `UPDATE cargo_doc.document_dispatch SET entered_at = entered_at - interval '4 years' - CASE dispatch_id WHEN 'DSP-1' THEN interval '1 day'
            ELSE interval '0' END WHERE tenant_id=$1 AND dispatch_id IN ('DSP-1','DSP-2')`, f.tenant)
	}
	if err = errors.Join(err, tx.Commit(ctx)); err != nil {
		t.Fatalf("dispatches four years old: %v", err)
	}
	raw("a purge leaving a contact", "dispatch_contacts_purged", record,
		`DELETE FROM cargo_doc.dispatch_contact WHERE tenant_id=$1 AND dispatch_id='DSP-1' AND contact_no=1`)
	if r := purge(1); r != (api.PurgeResult{Subjects: 1, Rows: 3}) {
		t.Fatalf("the oldest dispatch's contacts: %+v", r)
	}
	if unknown() {
		t.Fatal("DSP-1 purged: no longer listed (M1)")
	}
	raw("a contact added after the purge", "dispatch_purged_kept", `INSERT INTO cargo_doc.dispatch_contact (tenant_id,dispatch_id,contact_no,contact_key,party_role,
        order_id,source,classification,legal_path,status) VALUES ($1,'DSP-1',9,'ORG:p:C-9','SHIPPER','O-A','ORG','NOT_PROVIDED','NONE','INCLUDED')`)
	d, err := f.module.GetDispatch(ctx, api.GetDispatch{TenantID: f.tenant, DispatchID: "DSP-1"})
	if err != nil || d.ContactsPurgedAt == nil || d.ContactsPurged != 3 || len(d.Contacts) != 0 || len(d.CrossBorderKeys) != 0 || d.CopySHA256 == "" {
		t.Fatalf("DSP-1 after the purge: %+v %v", d, err)
	}
	if _, err = f.module.GetDispatchCopy(ctx, api.GetDispatchCopy{TenantID: f.tenant, ActorID: "doc-1", DispatchID: "DSP-1"}); !errors.Is(err, api.ErrRejected) ||
		!strings.Contains(err.Error(), "DOC_CONTACTS_PURGED") {
		t.Fatalf("a copy after the purge: %v", err)
	}
	if _, err = f.module.RecordDispatchOutcome(ctx, api.RecordDispatchOutcome{CommandID: "late-outcome", TenantID: f.tenant, ActorID: "doc-1", DispatchID: "DSP-1",
		ExpectedRevision: d.Revision, Outcome: api.DispatchFailed, Reference: "bounce", OccurredAt: time.Now()}); !errors.Is(err, api.ErrRejected) ||
		!strings.Contains(err.Error(), "DOC_CONTACTS_PURGED") {
		t.Fatalf("an outcome after the purge: %v", err)
	}
	raw("a purge record changed (no grant)", "42501", `UPDATE cargo_doc.dispatch_contacts_purge SET contacts=9 WHERE tenant_id=$1 AND dispatch_id='DSP-1'`)
	if r := purge(10); r.Subjects != 1 || r.Rows == 0 {
		t.Fatalf("the other: %+v", r)
	}
	if r := purge(10); r != (api.PurgeResult{}) {
		t.Fatalf("nothing left: %+v", r)
	}
}
