//go:build integration

package integration

import (
	"context"
	"errors"
	"slices"
	"testing"

	"go.idp.xyz/idp-cargo/internal/contexts/doc/api"
)

// V2.186 (验收标准_阶段11_界面.md 十七 1, 2): the document list on Postgres answers a tenant's own documents, the newest
// first, a page at a time, narrowed by kind, state, consolidation, shipment, legal entity and the start of the number;
// each row has its versions and the latest version's status; the authority list answers the tenant's authorities, the
// latest recorded first, narrowed by kind and place, and those in force; another tenant's never show; bad filters are
// refused.
func TestTheDocumentListsOnPostgres(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.authority(t, "AUTH-H", api.KindHAWB, "", 0)
	f.authority(t, "AUTH-M", api.KindMAWB, "airline-mu", 1)
	f.w.finalize(1, true, 318_000)
	f.w.order("O-A", 1)
	f.w.order("O-B", 1)
	draft := func(command, id, shipment string, h int) {
		t.Helper()
		if _, err := f.module.DraftTransportDocument(ctx, api.DraftTransportDocument{CommandID: command, TenantID: f.tenant, ActorID: "doc-1", DocumentID: id,
			Kind: api.KindHAWB, MovementID: "AM-1", ShipmentID: shipment, PaymentIndicator: api.PaymentPrepaid, OccurredAt: f.hours(h)}); err != nil {
			t.Fatalf("%s: %v", command, err)
		}
	}
	draft("draft-a", "DOC-A", "SH-A", 1)
	draft("draft-b", "DOC-B", "SH-B", 2)
	if _, err := f.module.ApproveTransportDocument(ctx, api.ApproveTransportDocument{CommandID: "approve-b", TenantID: f.tenant, ActorID: "doc-2",
		DocumentID: "DOC-B", ExpectedRevision: 1, OccurredAt: f.hours(3)}); err != nil {
		t.Fatal(err)
	}
	ids := func(q api.ListDocumentSummaries) []string {
		t.Helper()
		q.TenantID = f.tenant
		l, err := f.module.ListDocumentSummaries(ctx, q)
		if err != nil {
			t.Fatalf("%+v: %v", q, err)
		}
		var out []string
		for _, s := range l.Items {
			out = append(out, s.DocumentID)
		}
		return append(out, "next:"+l.Next)
	}
	for name, c := range map[string]struct {
		q    api.ListDocumentSummaries
		want []string
	}{
		"all":            {api.ListDocumentSummaries{}, []string{"DOC-B", "DOC-A", "next:"}},
		"a page":         {api.ListDocumentSummaries{Limit: 1}, []string{"DOC-B", "next:DOC-B"}},
		"the next page":  {api.ListDocumentSummaries{Limit: 1, After: "DOC-B"}, []string{"DOC-A", "next:"}},
		"kind":           {api.ListDocumentSummaries{Kind: api.KindHAWB, ConsolidationID: "C-1"}, []string{"DOC-B", "DOC-A", "next:"}},
		"MAWB":           {api.ListDocumentSummaries{Kind: api.KindMAWB}, []string{"next:"}},
		"approved":       {api.ListDocumentSummaries{State: "APPROVED"}, []string{"DOC-B", "next:"}},
		"shipment":       {api.ListDocumentSummaries{ShipmentID: "SH-A"}, []string{"DOC-A", "next:"}},
		"legal entity":   {api.ListDocumentSummaries{LegalEntityID: "LE-2"}, []string{"next:"}},
		"number prefix":  {api.ListDocumentSummaries{NumberStartsWith: "SHA0000002"}, []string{"DOC-B", "next:"}},
		"no wildcard":    {api.ListDocumentSummaries{NumberStartsWith: "SHA_"}, []string{"next:"}},
		"another consol": {api.ListDocumentSummaries{ConsolidationID: "C-2"}, []string{"next:"}},
	} {
		if got := ids(c.q); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	l, err := f.module.ListDocumentSummaries(ctx, api.ListDocumentSummaries{TenantID: f.tenant})
	if err != nil || len(l.Items) != 2 {
		t.Fatalf("%+v %v", l, err)
	}
	b, a := l.Items[0], l.Items[1]
	if a.Kind != api.KindHAWB || a.State != "DRAFT" || a.Number != "SHA0000001" || a.MovementID != "AM-1" || a.ConsolidationID != "C-1" || a.ShipmentID != "SH-A" ||
		a.LegalEntityID != "LE" || a.CurrentVersion != 0 || a.LatestVersion != 1 || a.LatestStatus != "DRAFT" || a.Revision != 1 ||
		b.State != "APPROVED" || b.LatestStatus != "APPROVED" || b.Revision != 2 {
		t.Errorf("rows: %+v / %+v", a, b)
	}
	if _, err := f.module.CancelTransportDocument(ctx, api.CancelTransportDocument{CommandID: "cancel-a", TenantID: f.tenant, ActorID: "doc-1",
		DocumentID: "DOC-A", ExpectedRevision: 1, Reason: "drawn on the wrong house", OccurredAt: f.hours(4)}); err != nil {
		t.Fatal(err)
	}
	// a draft cancelled: its version is DISCARDED, as DOC's own status says (V2.186's review, L2)
	if l, err := f.module.ListDocumentSummaries(ctx, api.ListDocumentSummaries{TenantID: f.tenant, State: "CANCELLED"}); err != nil || len(l.Items) != 1 ||
		l.Items[0].LatestStatus != "DISCARDED" || l.Items[0].CurrentVersion != 0 {
		t.Errorf("cancelled: %+v %v", l, err)
	}
	if d := f.get(t, "DOC-A"); d.Versions[0].Status != api.VersionDiscarded {
		t.Errorf("DOC's own status of the cancelled draft: %+v", d.Versions[0])
	}
	if l, err := f.module.ListDocumentSummaries(ctx, api.ListDocumentSummaries{TenantID: f.tenant + "-other"}); err != nil || len(l.Items) != 0 {
		t.Errorf("another tenant: %+v %v", l, err)
	}
	for _, bad := range []api.ListDocumentSummaries{{TenantID: f.tenant, Kind: "AWB"}, {TenantID: f.tenant, State: "LOST"}, {TenantID: f.tenant, Limit: 201}} {
		if _, err := f.module.ListDocumentSummaries(ctx, bad); !errors.Is(err, api.ErrRejected) {
			t.Errorf("%+v: %v", bad, err)
		}
	}

	// the authorities: the latest recorded first; AUTH-M withdrawn is no longer in force
	auths := func(q api.ListIssuanceAuthorities) []string {
		t.Helper()
		q.TenantID = f.tenant
		l, err := f.module.ListIssuanceAuthorities(ctx, q)
		if err != nil {
			t.Fatalf("%+v: %v", q, err)
		}
		var out []string
		for _, s := range l.Items {
			out = append(out, s.AuthorityID)
		}
		return append(out, "next:"+l.Next)
	}
	if got := auths(api.ListIssuanceAuthorities{}); !slices.Equal(got, []string{"AUTH-M", "AUTH-H", "next:"}) {
		t.Errorf("all authorities: %v", got)
	}
	if got := auths(api.ListIssuanceAuthorities{Limit: 1}); !slices.Equal(got, []string{"AUTH-M", "next:AUTH-M"}) {
		t.Errorf("a page: %v", got)
	}
	if got := auths(api.ListIssuanceAuthorities{Limit: 1, After: "AUTH-M"}); !slices.Equal(got, []string{"AUTH-H", "next:"}) {
		t.Errorf("the next page: %v", got)
	}
	if got := auths(api.ListIssuanceAuthorities{Kind: api.KindMAWB, LegalEntityID: "LE", IssuePlace: "CNPVG"}); !slices.Equal(got, []string{"AUTH-M", "next:"}) {
		t.Errorf("MAWB at PVG: %v", got)
	}
	if got := auths(api.ListIssuanceAuthorities{IssuePlace: "CNSHA"}); !slices.Equal(got, []string{"next:"}) {
		t.Errorf("another place: %v", got)
	}
	if _, err := f.module.WithdrawIssuanceAuthority(ctx, api.WithdrawIssuanceAuthority{CommandID: "withdraw-m", TenantID: f.tenant, ActorID: "legal-1",
		AuthorityID: "AUTH-M", ExpectedRevision: 1, Reason: "agency ended", OccurredAt: f.hours(5)}); err != nil {
		t.Fatal(err)
	}
	if got := auths(api.ListIssuanceAuthorities{InForce: true}); !slices.Equal(got, []string{"AUTH-H", "next:"}) {
		t.Errorf("in force: %v", got)
	}
	al, err := f.module.ListIssuanceAuthorities(ctx, api.ListIssuanceAuthorities{TenantID: f.tenant})
	if err != nil || len(al.Items) != 2 || al.Items[0].WithdrawReason != "agency ended" || al.Items[0].WithdrawnAt.IsZero() || al.Items[0].AirlinePartyID != "airline-mu" ||
		al.Items[1].Qualification != "HAWB qualification" || !al.Items[1].Validity.Until.IsZero() || al.Items[1].Revision != 1 {
		t.Errorf("authority rows: %+v %v", al, err)
	}
	if l, err := f.module.ListIssuanceAuthorities(ctx, api.ListIssuanceAuthorities{TenantID: f.tenant + "-other"}); err != nil || len(l.Items) != 0 {
		t.Errorf("another tenant's authorities: %+v %v", l, err)
	}
	for _, bad := range []api.ListIssuanceAuthorities{{TenantID: f.tenant, Kind: "AWB"}, {TenantID: f.tenant, IssuePlace: "Shanghai"}, {TenantID: f.tenant, Limit: -1}} {
		if _, err := f.module.ListIssuanceAuthorities(ctx, bad); !errors.Is(err, api.ErrRejected) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}
