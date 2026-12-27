//go:build integration

package bootstrap

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	comapi "go.idp.xyz/idp-cargo/internal/contexts/com/api"
	cusmodule "go.idp.xyz/idp-cargo/internal/contexts/cus"
	cusapi "go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	docmodule "go.idp.xyz/idp-cargo/internal/contexts/doc"
	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
)

// The lists of V2.192 (验收标准_阶段11_界面.md 二十三 1): in SQL a filter only narrows and the domain decides, so what each
// filter answers is held to the whole list filtered here, in every state the tests of the cases, the manifests and the
// releases drive them through.

// allPages reads a list in pages of size: every page but the last is full and names the next.
func allPages[T any](t *testing.T, size int, page func(after string, limit int) ([]T, string, error)) []T {
	t.Helper()
	all := []T{}
	for after, n := "", 0; ; n++ {
		rows, next, err := page(after, size)
		if err != nil || rows == nil || n > 500 || next != "" && len(rows) != size {
			t.Fatalf("page %d after %q: %d rows, next %q: %v", n, after, len(rows), next, err)
		}
		all = append(all, rows...)
		if next == "" {
			return all
		}
		after = next
	}
}

func kept[T any](rows []T, keep func(T) bool) []T {
	out := []T{}
	for _, r := range rows {
		if keep(r) {
			out = append(out, r)
		}
	}
	return out
}

// caseListHolds holds every filter of the customs cases' list to the whole list, and the whole list to each case's own
// reads; it answers the rows by case.
func caseListHolds(t *testing.T, ctx context.Context, m *cusmodule.Module, tenant string) map[string]cusapi.CustomsCaseSummary {
	t.Helper()
	list := func(q cusapi.ListCustomsCaseSummaries, size int) []cusapi.CustomsCaseSummary {
		t.Helper()
		return allPages(t, size, func(after string, limit int) ([]cusapi.CustomsCaseSummary, string, error) {
			q.TenantID, q.After, q.Limit = tenant, after, limit
			l, err := m.ListCustomsCaseSummaries(ctx, q)
			return l.Items, l.Next, err
		})
	}
	all := list(cusapi.ListCustomsCaseSummaries{}, 200)
	if !slices.IsSortedFunc(all, func(a, b cusapi.CustomsCaseSummary) int {
		return -2*a.OpenedAt.Compare(b.OpenedAt) - strings.Compare(a.CaseID, b.CaseID)
	}) {
		t.Fatalf("not the latest opened first: %+v", all)
	}
	rows := map[string]cusapi.CustomsCaseSummary{}
	for _, r := range all {
		rows[r.CaseID] = r
		c, err := m.GetCustomsCase(ctx, cusapi.GetCustomsCase{TenantID: tenant, CaseID: r.CaseID})
		if err != nil {
			t.Fatal(err)
		}
		l, err := m.ListCustomsReceipts(ctx, cusapi.ListCustomsReceipts{TenantID: tenant, CaseID: r.CaseID})
		if err != nil {
			t.Fatal(err)
		}
		want := cusapi.CustomsCaseSummary{CaseID: c.CaseID, ShipmentID: c.ShipmentID, LegalEntityID: c.LegalEntityID, ExporterPartyID: c.Exporter.PartyID,
			Filer: c.Filer, Level: c.Level, BrokerPartyID: c.BrokerPartyID, Status: c.Status, Held: c.Held, ReleaseStatus: cusapi.ReleaseNone, OpenedAt: c.OpenedAt,
			Revision: c.Revision}
		if n := len(l.ReleaseNow.Versions); n > 0 && l.ReleaseNow.Versions[n-1].CaseID == c.CaseID {
			want.ReleaseStatus = l.ReleaseNow.Status
		}
		for _, x := range l.Receipts {
			switch x.Status {
			case cusapi.ReceiptStatusPending:
				want.ReceiptsToCheck++
			case cusapi.ReceiptStatusNotMatched:
				want.ReceiptsNotMatched++
			}
		}
		if !reflect.DeepEqual(r, want) {
			t.Fatalf("the row of %s: %+v\nits own reads: %+v", r.CaseID, r, want)
		}
	}
	same := func(name string, q cusapi.ListCustomsCaseSummaries, keep func(cusapi.CustomsCaseSummary) bool) {
		t.Helper()
		want := kept(all, keep)
		for _, size := range []int{1, 200} {
			if got := list(q, size); !reflect.DeepEqual(got, want) {
				t.Fatalf("%s by %d: %+v\nwant %+v", name, size, got, want)
			}
		}
	}
	live := func(r cusapi.CustomsCaseSummary) bool {
		return r.Status != cusapi.CaseCancelled && r.ReleaseStatus != cusapi.ReleaseReleased
	}
	for _, status := range []string{cusapi.CaseOpen, cusapi.CaseInProgress, cusapi.CaseReleased, cusapi.CaseCleared, cusapi.CaseCancelled} {
		same(status, cusapi.ListCustomsCaseSummaries{Status: status}, func(r cusapi.CustomsCaseSummary) bool { return r.Status == status })
		same(status+" not released", cusapi.ListCustomsCaseSummaries{Status: status, NotReleased: true},
			func(r cusapi.CustomsCaseSummary) bool { return r.Status == status && live(r) })
	}
	same("held", cusapi.ListCustomsCaseSummaries{Held: true}, func(r cusapi.CustomsCaseSummary) bool { return r.Held })
	same("to check", cusapi.ListCustomsCaseSummaries{AwaitingCheck: true}, func(r cusapi.CustomsCaseSummary) bool { return r.ReceiptsToCheck > 0 })
	same("not released", cusapi.ListCustomsCaseSummaries{NotReleased: true}, live)
	same("a filer's", cusapi.ListCustomsCaseSummaries{Filer: cusapi.FilerExporter}, func(r cusapi.CustomsCaseSummary) bool { return r.Filer == cusapi.FilerExporter })
	same("a broker's", cusapi.ListCustomsCaseSummaries{BrokerPartyID: "broker-1", LegalEntityID: "LE"},
		func(r cusapi.CustomsCaseSummary) bool { return r.BrokerPartyID == "broker-1" })
	same("another legal entity's", cusapi.ListCustomsCaseSummaries{LegalEntityID: "LE-9"}, func(cusapi.CustomsCaseSummary) bool { return false })
	same("two shipments'", cusapi.ListCustomsCaseSummaries{ShipmentIDs: "SH-B,SH-9"}, func(r cusapi.CustomsCaseSummary) bool { return r.ShipmentID == "SH-B" })
	return rows
}

// manifestListHolds is caseListHolds for the house manifests.
func manifestListHolds(t *testing.T, ctx context.Context, m *cusmodule.Module, tenant string) map[string]cusapi.HouseManifestSummary {
	t.Helper()
	list := func(q cusapi.ListHouseManifestSummaries, size int) []cusapi.HouseManifestSummary {
		t.Helper()
		return allPages(t, size, func(after string, limit int) ([]cusapi.HouseManifestSummary, string, error) {
			q.TenantID, q.After, q.Limit = tenant, after, limit
			l, err := m.ListHouseManifestSummaries(ctx, q)
			return l.Items, l.Next, err
		})
	}
	all := list(cusapi.ListHouseManifestSummaries{}, 200)
	if !slices.IsSortedFunc(all, func(a, b cusapi.HouseManifestSummary) int {
		return -2*a.CreatedAt.Compare(b.CreatedAt) - strings.Compare(a.ManifestID, b.ManifestID)
	}) {
		t.Fatalf("not the latest opened first: %+v", all)
	}
	rows := map[string]cusapi.HouseManifestSummary{}
	for _, r := range all {
		rows[r.ManifestID] = r
		x, err := m.GetHouseManifest(ctx, cusapi.GetHouseManifest{TenantID: tenant, ManifestID: r.ManifestID})
		if err != nil {
			t.Fatal(err)
		}
		last := x.Versions[len(x.Versions)-1]
		want := cusapi.HouseManifestSummary{ManifestID: x.ManifestID, DocumentID: x.DocumentID, HouseNumber: last.Content.HouseNumber,
			MasterNumber: x.Versions[0].Content.MasterNumber, ShipmentID: x.ShipmentID, LegalEntityID: x.LegalEntityID, Level: x.Level, Status: x.Status,
			FilingStatus: x.FilingStatus, NeedsUpdate: x.NeedsUpdate, ToHandOver: x.ToHandOver, Version: last.Version, Purpose: last.Purpose, Problems: len(last.Problems),
			DeadlineAt: x.DeadlineAt, DeadlineSource: x.DeadlineSource, NoDeadline: x.NoDeadline, NoDeadlineBookings: x.NoDeadlineBookings,
			DeadlineNoLaterThan: x.DeadlineNoLaterThan, CreatedAt: x.CreatedAt, Revision: x.Revision}
		for _, y := range x.Receipts {
			if x.Status == cusapi.ManifestOpen && y.Status == cusapi.ReceiptStatusPending {
				want.ReceiptsToCheck++
			}
		}
		if !reflect.DeepEqual(r, want) {
			t.Fatalf("the row of %s: %+v\nits own read: %+v", r.ManifestID, r, want)
		}
	}
	same := func(name string, q cusapi.ListHouseManifestSummaries, keep func(cusapi.HouseManifestSummary) bool) {
		t.Helper()
		want := kept(all, keep)
		for _, size := range []int{1, 200} {
			if got := list(q, size); !reflect.DeepEqual(got, want) {
				t.Fatalf("%s by %d: %+v\nwant %+v", name, size, got, want)
			}
		}
	}
	for _, status := range []string{cusapi.ManifestNotFiled, cusapi.ManifestSubmitted, cusapi.ManifestFiled, cusapi.ManifestReturned, cusapi.ManifestDeleted} {
		same(status, cusapi.ListHouseManifestSummaries{FilingStatus: status}, func(r cusapi.HouseManifestSummary) bool { return r.FilingStatus == status })
		same(status+" to update", cusapi.ListHouseManifestSummaries{FilingStatus: status, NeedsUpdate: true},
			func(r cusapi.HouseManifestSummary) bool { return r.FilingStatus == status && r.NeedsUpdate })
	}
	same("to update", cusapi.ListHouseManifestSummaries{NeedsUpdate: true}, func(r cusapi.HouseManifestSummary) bool { return r.NeedsUpdate })
	for _, r := range list(cusapi.ListHouseManifestSummaries{NoTimeLimits: true}, 200) { // the workbench's
		if !r.DeadlineAt.IsZero() || r.NoDeadline != "" || !r.DeadlineNoLaterThan.IsZero() {
			t.Fatalf("a time limit nobody asked for: %+v", r)
		}
	}
	same("to check", cusapi.ListHouseManifestSummaries{AwaitingCheck: true}, func(r cusapi.HouseManifestSummary) bool { return r.ReceiptsToCheck > 0 })
	same("a master's", cusapi.ListHouseManifestSummaries{MasterNumber: "MB-1", LegalEntityID: "LE"},
		func(r cusapi.HouseManifestSummary) bool { return r.MasterNumber == "MB-1" })
	same("another legal entity's", cusapi.ListHouseManifestSummaries{LegalEntityID: "LE-9"}, func(cusapi.HouseManifestSummary) bool { return false })
	same("two shipments'", cusapi.ListHouseManifestSummaries{ShipmentIDs: "SH-HBL-2,SH-9"},
		func(r cusapi.HouseManifestSummary) bool { return r.ShipmentID == "SH-HBL-2" })
	return rows
}

// releaseListHolds is caseListHolds for the cargo release cases, whose phases move with the clock.
func releaseListHolds(t *testing.T, ctx context.Context, m *docmodule.Module, tenant string) map[string]docapi.CargoReleaseSummary {
	t.Helper()
	list := func(q docapi.ListCargoReleaseSummaries, size int) []docapi.CargoReleaseSummary {
		t.Helper()
		return allPages(t, size, func(after string, limit int) ([]docapi.CargoReleaseSummary, string, error) {
			q.TenantID, q.After, q.Limit = tenant, after, limit
			l, err := m.ListCargoReleaseSummaries(ctx, q)
			return l.Items, l.Next, err
		})
	}
	all := list(docapi.ListCargoReleaseSummaries{}, 200)
	if !slices.IsSortedFunc(all, func(a, b docapi.CargoReleaseSummary) int {
		return -2*a.OpenedAt.Compare(b.OpenedAt) - strings.Compare(a.CaseID, b.CaseID)
	}) {
		t.Fatalf("not the latest opened first: %+v", all)
	}
	rows := map[string]docapi.CargoReleaseSummary{}
	for _, r := range all {
		rows[r.CaseID] = r
		c, err := m.GetCargoRelease(ctx, docapi.GetCargoRelease{TenantID: tenant, CaseID: r.CaseID})
		if err != nil {
			t.Fatal(err)
		}
		d, err := m.GetTransportDocument(ctx, docapi.GetTransportDocument{TenantID: tenant, DocumentID: c.DocumentID})
		if err != nil {
			t.Fatal(err)
		}
		check := c.Checks[len(c.Checks)-1]
		want := docapi.CargoReleaseSummary{CaseID: c.CaseID, DocumentID: c.DocumentID, DocumentNumber: d.Number, Kind: c.Kind, ShipmentID: c.ShipmentID,
			LegalEntityID: c.LegalEntityID, ReleaseType: c.ReleaseType, Phase: c.Phase, Conditions: check.Conditions, CheckedAt: check.At, OpenedAt: c.OpenedAt,
			Revision: c.Revision}
		if n := len(c.Authorizations); n > 0 {
			a := c.Authorizations[n-1]
			want.AgentPartyID, want.ValidUntil, want.RevokedAt, want.LateRevocation = a.AgentPartyID, a.ValidUntil, a.RevokedAt, a.Late
			for _, p := range c.Reports {
				if p.Kind == docapi.ReportReleased && p.AuthorizationNo == a.No {
					want.ReportedAt = p.ReportedAt
				}
			}
		}
		if d.Number == "" || !reflect.DeepEqual(r, want) {
			t.Fatalf("the row of %s: %+v\nits own read: %+v", r.CaseID, r, want)
		}
	}
	same := func(name string, q docapi.ListCargoReleaseSummaries, keep func(docapi.CargoReleaseSummary) bool) {
		t.Helper()
		want := kept(all, keep)
		for _, size := range []int{1, 200} {
			if got := list(q, size); !reflect.DeepEqual(got, want) {
				t.Fatalf("%s by %d: %+v\nwant %+v", name, size, got, want)
			}
		}
	}
	for _, phase := range []string{docapi.ReleasePhaseBlocked, docapi.ReleasePhaseReady, docapi.ReleasePhaseAuthorized, docapi.ReleasePhaseConditionsChanged,
		docapi.ReleasePhaseRevoked, docapi.ReleasePhaseExpired, docapi.ReleasePhaseClosed} {
		same(phase, docapi.ListCargoReleaseSummaries{Phase: phase}, func(r docapi.CargoReleaseSummary) bool { return r.Phase == phase })
	}
	same("a bill's", docapi.ListCargoReleaseSummaries{DocumentID: "DOC-HBL-H01"}, func(r docapi.CargoReleaseSummary) bool { return r.DocumentID == "DOC-HBL-H01" })
	same("an agent's", docapi.ListCargoReleaseSummaries{AgentPartyID: "agent-de", LegalEntityID: "LE"},
		func(r docapi.CargoReleaseSummary) bool { return r.AgentPartyID == "agent-de" })
	same("another legal entity's", docapi.ListCargoReleaseSummaries{LegalEntityID: "LE-9"}, func(docapi.CargoReleaseSummary) bool { return false })
	same("two shipments'", docapi.ListCargoReleaseSummaries{ShipmentIDs: "SH-H02,SH-9"}, func(r docapi.CargoReleaseSummary) bool { return r.ShipmentID == "SH-H02" })
	return rows
}

// The customs cases' list through what TestCustomsReceiptsV2150 leaves out: a case opened, cancelled and opened again;
// customs' document of an exporter's case held, disputed and cleared; two declarations, one cleared beside one released.
// Another tenant's cases of the same ids stay out, and a malformed question is refused.
func TestCustomsCaseListV2192(t *testing.T) {
	w := handedOverWorld(t)
	ctx, tenant, m := w.ctx, w.tenant, w.cus
	now := func() time.Time { return time.Now().UTC() }
	must := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	holds := func(want map[string]string) {
		t.Helper()
		got := map[string]string{}
		for id, r := range caseListHolds(t, ctx, m, tenant) {
			got[id] = r.Status + " " + r.ReleaseStatus
			if r.Held {
				got[id] += " held"
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%v, want %v", got, want)
		}
	}
	record := func(r cusapi.RecordCustomsReceipt) {
		t.Helper()
		r.TenantID = tenant
		_, err := m.RecordCustomsReceipt(ctx, r)
		must("record "+r.ReceiptID, err)
	}
	verify := func(id string, revision int64) {
		t.Helper()
		_, err := m.VerifyCustomsReceipt(ctx, cusapi.VerifyCustomsReceipt{CommandID: "verify-" + id, TenantID: tenant, ActorID: "docs-2", ReceiptID: id,
			ExpectedRevision: revision, OccurredAt: now()})
		must("verify "+id, err)
	}
	holds(map[string]string{"CC-A": "IN_PROGRESS NONE"})

	// SH-B, whose exporter files: opened, cancelled, opened again
	w.contexts.planAir(t, "party-b", "B")
	_, err := w.com.SetOrderExportCustoms(ctx, comapi.SetOrderExportCustoms{CommandID: "ec-B", TenantID: tenant, ActorID: "cs-1", OrderID: "O-B",
		ExpectedRevision: 3, Arrangement: comapi.CustomsByExporter, OccurredAt: now()})
	must("the order's arrangement", err)
	open := func(id string) {
		t.Helper()
		_, err := m.OpenCustomsCase(ctx, cusapi.OpenCustomsCase{CommandID: "open-" + id, TenantID: tenant, ActorID: "docs-1", CaseID: id, ShipmentID: "SH-B",
			ExporterPartyID: "exporter", OccurredAt: now()})
		must("open "+id, err)
	}
	open("CC-B")
	holds(map[string]string{"CC-A": "IN_PROGRESS NONE", "CC-B": "OPEN NONE"})
	_, err = m.CancelCustomsCase(ctx, cusapi.CancelCustomsCase{CommandID: "cancel-B", TenantID: tenant, ActorID: "docs-1", CaseID: "CC-B", ExpectedRevision: 1,
		Reason: "opened by mistake", OccurredAt: now()})
	must("cancel", err)
	open("CC-C")
	holds(map[string]string{"CC-A": "IN_PROGRESS NONE", "CC-B": "CANCELLED NONE", "CC-C": "OPEN NONE"})

	// customs' document of the exporter's case: held, the hold disputed, cleared; the customer's word waits for nobody
	slip := func(id, kind string) cusapi.RecordCustomsReceipt {
		return cusapi.RecordCustomsReceipt{CommandID: "rec-" + id, ActorID: "docs-1", CaseID: "CC-C", ReceiptID: id, Kind: kind,
			Source: cusapi.ReceiptSourceOfficialUpload, MessageID: "MSG-" + id, CustomsAt: now(), DeclarationNo: "220120261000054321",
			EvidenceRef: "回执 " + id, EvidenceSHA256: strings.Repeat("ab", 32), OccurredAt: now()}
	}
	word := slip("C-0", cusapi.ReceiptReleased)
	word.Source, word.DeclarationNo = cusapi.ReceiptSourceCustomer, ""
	record(word)
	if r := caseListHolds(t, ctx, m, tenant)["CC-C"]; r.ReceiptsToCheck != 0 || r.Status != cusapi.CaseOpen {
		t.Fatalf("the customer's word: %+v", r)
	}
	record(slip("C-1", cusapi.ReceiptInspection))
	if r := caseListHolds(t, ctx, m, tenant)["CC-C"]; r.ReceiptsToCheck != 1 || r.Held {
		t.Fatalf("an inspection not checked yet: %+v", r)
	}
	verify("C-1", 1)
	holds(map[string]string{"CC-A": "IN_PROGRESS NONE", "CC-B": "CANCELLED NONE", "CC-C": "OPEN NONE held"})
	record(slip("C-2", cusapi.ReceiptCleared))
	verify("C-2", 1)
	holds(map[string]string{"CC-A": "IN_PROGRESS NONE", "CC-B": "CANCELLED NONE", "CC-C": "CLEARED RELEASED"})
	_, err = m.DisputeCustomsReceipt(ctx, cusapi.DisputeCustomsReceipt{CommandID: "dispute-C-2", TenantID: tenant, ActorID: "docs-3", ReceiptID: "C-2",
		ExpectedRevision: 2, Reason: "the slip is of another declaration", OccurredAt: now()})
	must("dispute", err)
	holds(map[string]string{"CC-A": "IN_PROGRESS NONE", "CC-B": "CANCELLED NONE", "CC-C": "OPEN REVOKED held"})

	// CC-A's two declarations: the first cleared, the second handed over, released beside it, cleared too
	b := map[string]string{"CC-B": "CANCELLED NONE", "CC-C": "OPEN REVOKED held"}
	with := func(a string) map[string]string {
		return map[string]string{"CC-A": a, "CC-B": b["CC-B"], "CC-C": b["CC-C"]}
	}
	record(receipt("rec-A-1", "A-1", cusapi.ReceiptCleared, now())) // the broker's word of a clearance counts at once
	holds(with("CLEARED RELEASED"))
	_, err = m.DraftExportDeclaration(ctx, cusapi.DraftExportDeclaration{CommandID: "draft-B", TenantID: tenant, ActorID: "docs-1", CaseID: "CC-A",
		DeclarationID: "DECL-B", Data: laptops("12000"), OccurredAt: now()})
	must("draft the second", err)
	_, err = m.PrepareDeclarationVersion(ctx, cusapi.PrepareDeclarationVersion{CommandID: "prepare-B", TenantID: tenant, ActorID: "docs-2",
		DeclarationID: "DECL-B", ExpectedRevision: 1, OccurredAt: now()})
	must("prepare the second", err)
	holds(with("CLEARED RELEASED"))
	_, err = m.HandOverDeclaration(ctx, cusapi.HandOverDeclaration{CommandID: "hand-B", TenantID: tenant, ActorID: "docs-1", DeclarationID: "DECL-B",
		ExpectedRevision: 2, SubmissionID: "HO-B", OccurredAt: now()})
	must("hand over the second", err)
	holds(with("IN_PROGRESS REVOKED"))
	second := func(id, kind string) cusapi.RecordCustomsReceipt {
		r := receipt("rec-"+id, id, kind, now())
		r.SubmissionID = "HO-B"
		return r
	}
	record(second("A-2", cusapi.ReceiptReleased))
	holds(with("IN_PROGRESS REVOKED"))
	verify("A-2", 1)
	holds(with("RELEASED RELEASED"))
	record(second("A-3", cusapi.ReceiptCleared))
	holds(with("CLEARED RELEASED"))

	// another tenant with the same ids
	other := handedOverWorld(t)
	if rows := caseListHolds(t, ctx, other.cus, other.tenant); len(rows) != 1 || rows["CC-A"].Status != cusapi.CaseInProgress {
		t.Fatalf("another tenant's: %+v", rows)
	}
	holds(with("CLEARED RELEASED"))
	if l, err := other.cus.ListCustomsCaseSummaries(ctx, cusapi.ListCustomsCaseSummaries{TenantID: other.tenant, After: "CC-C"}); err != nil || len(l.Items) != 0 {
		t.Fatalf("after another tenant's case: %+v %v", l, err)
	}

	for name, q := range map[string]cusapi.ListCustomsCaseSummaries{"an unknown status": {Status: "PENDING"}, "an unknown filer": {Filer: "US"}, "a page too long": {Limit: 201},
		"a negative page": {Limit: -1}, "an empty shipment": {ShipmentIDs: "SH-A,"}, "too many shipments": {ShipmentIDs: strings.Repeat("S,", 100) + "S"},
		"an id too long": {BrokerPartyID: strings.Repeat("x", 129)}} {
		q.TenantID = tenant
		if _, err := m.ListCustomsCaseSummaries(ctx, q); !errors.Is(err, cusapi.ErrRejected) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, q := range map[string]cusapi.ListHouseManifestSummaries{"an unknown filing status": {FilingStatus: "OPEN"}, "a page too long": {Limit: 201},
		"an empty shipment": {ShipmentIDs: ","}} {
		q.TenantID = tenant
		if _, err := m.ListHouseManifestSummaries(ctx, q); !errors.Is(err, cusapi.ErrRejected) {
			t.Errorf("the manifests, %s: %v", name, err)
		}
	}
	if _, err := m.ListCustomsCaseSummaries(ctx, cusapi.ListCustomsCaseSummaries{}); !errors.Is(err, cusapi.ErrUnauthenticated) {
		t.Errorf("no tenant: %v", err)
	}
	if _, err := m.ListHouseManifestSummaries(ctx, cusapi.ListHouseManifestSummaries{}); !errors.Is(err, cusapi.ErrUnauthenticated) {
		t.Errorf("no tenant's manifests: %v", err)
	}
}
