//go:build integration

package integration

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// V2.187 (验收标准_阶段11_界面.md 十八 1, 11): the carrier's evidence on the tenant's load executions, the latest recorded
// first, a page at a time, narrowed by fact, consolidation, shipment, the start of the flight and the day recorded since;
// each row has its execution's kind and consolidation, the pieces, the flight and the evidence; another tenant's never
// show; bad filters are refused.
func TestTheCarrierEvidenceListOnPostgres(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	f.create(t, "C-1")
	if _, err := f.module.AttachHouse(ctx, f.attach("attach-1", "C-1", "SH-1", 0)); err != nil {
		t.Fatal(err)
	}
	f.ful.allocate("SH-1", "C-1")
	ok(t, 2)(f.module.CloseConsolidation(ctx, f.closeCmd("close", "C-1", 1)))
	at := f.at.Add(3 * time.Hour)
	ok(t, 1)(f.module.ReceiveCargo(ctx, f.receive("rcv-1", "L-1", "SH-1", 0, 6, api.ConditionGood, at)))
	ok(t, 2)(f.module.RecordCargoMeasurement(ctx, api.RecordCargoMeasurement{CommandID: "measure-1", TenantID: f.tenant, ActorID: "ops-1", LotID: "L-1",
		ExpectedRevision: 1, GrossWeight: kgm(300), Volume: kernel.Quantity{Unit: "MTQ", Amount: 2}, Method: api.MethodScale,
		PackageGroups: []api.PackageGroup{{Count: 6, PackageType: "CT", LengthMM: 600, WidthMM: 400, HeightMM: 400}}, Evidence: evidence("measure-1", at), OccurredAt: at}))
	ok(t, 3)(f.module.CompleteReceipt(ctx, api.CompleteReceipt{CommandID: "complete-1", TenantID: f.tenant, ActorID: "ops-1", LotID: "L-1",
		ExpectedRevision: 2, OccurredAt: at.Add(10 * time.Minute)}))
	tendered := at.Add(time.Hour)
	f.tender(t, "X-1", "C-1", tendered)
	ok(t, 3)(f.module.RecordCargoLoaded(ctx, f.load("load-1", "X-1", 2, "L-1", 6, tendered)))
	ok(t, 4)(f.module.CloseLoadExecution(ctx, api.CloseLoadExecution{CommandID: "tender-receipt", TenantID: f.tenant, ActorID: "ops-1", ExecutionID: "X-1",
		ExpectedRevision: 3, Evidence: api.Evidence{Source: "PVG-TERMINAL", Reference: "RCV-1", OccurredAt: tendered}, OccurredAt: tendered}))
	accepted := f.carrierReport("fsu-rcs", "X-1", 4, api.CarrierAccepted, 6, "MU587/02DEC", tendered.Add(time.Hour))
	accepted.ShipmentID = "SH-1"
	ok(t, 5)(f.module.RecordCarrierLoadEvidence(ctx, accepted))
	ok(t, 6)(f.module.RecordCarrierLoadEvidence(ctx, f.carrierReport("fsu-man", "X-1", 5, api.CarrierManifested, 6, "MU587/02DEC", tendered.Add(2*time.Hour))))
	facts := func(q api.ListCarrierEvidenceSummaries) []string {
		t.Helper()
		q.TenantID = f.tenant
		l, err := f.module.ListCarrierEvidenceSummaries(ctx, q)
		if err != nil {
			t.Fatalf("%+v: %v", q, err)
		}
		var out []string
		for _, s := range l.Items {
			out = append(out, s.Fact)
		}
		return append(out, "next:"+l.Next)
	}
	tomorrow := time.Now().UTC().Add(48 * time.Hour).Format("2006-01-02")
	for name, c := range map[string]struct {
		q    api.ListCarrierEvidenceSummaries
		want []string
	}{
		"all":            {api.ListCarrierEvidenceSummaries{}, []string{"MANIFESTED", "ACCEPTED", "next:"}},
		"a page":         {api.ListCarrierEvidenceSummaries{Limit: 1}, []string{"MANIFESTED", "next:X-1#2"}},
		"the next page":  {api.ListCarrierEvidenceSummaries{Limit: 1, After: "X-1#2"}, []string{"ACCEPTED", "next:"}},
		"fact":           {api.ListCarrierEvidenceSummaries{Fact: api.CarrierAccepted}, []string{"ACCEPTED", "next:"}},
		"consolidation":  {api.ListCarrierEvidenceSummaries{ConsolidationID: "C-1"}, []string{"MANIFESTED", "ACCEPTED", "next:"}},
		"another consol": {api.ListCarrierEvidenceSummaries{ConsolidationID: "C-2"}, []string{"next:"}},
		"shipment":       {api.ListCarrierEvidenceSummaries{ShipmentID: "SH-1"}, []string{"ACCEPTED", "next:"}},
		"flight":         {api.ListCarrierEvidenceSummaries{TransportStartsWith: "mu587"}, []string{"MANIFESTED", "ACCEPTED", "next:"}},
		"no wildcard":    {api.ListCarrierEvidenceSummaries{TransportStartsWith: "MU_"}, []string{"next:"}},
		"since tomorrow": {api.ListCarrierEvidenceSummaries{RecordedSince: tomorrow}, []string{"next:"}},
		"since long ago": {api.ListCarrierEvidenceSummaries{RecordedSince: "2020-01-01"}, []string{"MANIFESTED", "ACCEPTED", "next:"}},
	} {
		if got := facts(c.q); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
	l, err := f.module.ListCarrierEvidenceSummaries(ctx, api.ListCarrierEvidenceSummaries{TenantID: f.tenant, Fact: api.CarrierAccepted})
	if err != nil || len(l.Items) != 1 {
		t.Fatalf("%+v %v", l, err)
	}
	if r := l.Items[0]; r.ExecutionID != "X-1" || r.EvidenceNo != 1 || r.Kind != "TENDER" || r.ConsolidationID != "C-1" || r.ShipmentID != "SH-1" || r.Pieces != 6 ||
		r.Transport != "MU587/02DEC" || r.Evidence.Source != "MU-CARGO" || r.Evidence.Reference != "fsu-rcs" || r.RecordedBy != "ops-1" || r.RecordedAt.IsZero() {
		t.Errorf("the row: %+v", r)
	}
	if l, err := f.module.ListCarrierEvidenceSummaries(ctx, api.ListCarrierEvidenceSummaries{TenantID: f.tenant + "-other"}); err != nil || len(l.Items) != 0 {
		t.Errorf("another tenant: %+v %v", l, err)
	}
	for _, bad := range []api.ListCarrierEvidenceSummaries{{TenantID: f.tenant, Fact: "LANDED"}, {TenantID: f.tenant, After: "X-1"},
		{TenantID: f.tenant, RecordedSince: "24/12/2026"}, {TenantID: f.tenant, Limit: 201}} {
		if _, err := f.module.ListCarrierEvidenceSummaries(ctx, bad); !errors.Is(err, api.ErrRejected) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}
