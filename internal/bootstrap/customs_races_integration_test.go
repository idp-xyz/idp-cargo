//go:build integration

package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	comapi "go.idp.xyz/idp-cargo/internal/contexts/com/api"
	cusapi "go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	orgapi "go.idp.xyz/idp-cargo/internal/contexts/org/api"
)

// V2.148 and its review (findings 4, 8): commands of one capability or one shipment racing each other. Capability
// versions written at once follow one another, each recorded at the time it is written, and a loser is a conflict,
// never a fault; of cases opened at once for one shipment one opens; a case racing a suspension either opened while
// the broker was in force (it froze an ACTIVE version) or is refused.
func TestCustomsRacesV2148(t *testing.T) {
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
	tenant := uniqueTenant("cargo-customs-races-")
	seedORG(t, platform, tenant, "party-a", "party-b", "exporter", "broker-1")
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
	for party, id := range map[string][2]string{"exporter": {orgapi.IdentifierCNUSCC, "91350100M000100Y43"}, "broker-1": {orgapi.IdentifierCNCustoms, "3101980001"}} {
		if _, err := orgModule.RecordPartyIdentifier(ctx, orgapi.RecordPartyIdentifier{CommandID: "id-" + party, TenantID: tenant, ActorID: "md-1",
			PartyID: party, ExpectedRevision: revision(party), Type: id[0], Country: "CN", Value: id[1], EvidenceRef: "registry"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := orgModule.ApproveRole(ctx, orgapi.ApproveRole{CommandID: "broker-role", TenantID: tenant, ActorID: "org-officer", LegalEntityID: "LE",
		PartyID: "broker-1", ExpectedRevision: revision("broker-1"), RoleCode: orgapi.RoleCustomsBroker, ValidFrom: at, EvidenceRef: "agreement", OccurredAt: at}); err != nil {
		t.Fatal(err)
	}
	for _, o := range []string{"O-A", "O-B"} {
		if _, err := comModule.SetOrderExportCustoms(ctx, comapi.SetOrderExportCustoms{CommandID: "ec-" + o, TenantID: tenant, ActorID: "cs-1", OrderID: o,
			ExpectedRevision: 3, Arrangement: comapi.CustomsByBroker, BrokerPartyID: "broker-1", OccurredAt: at.Add(8 * time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}

	// eight versions written at once
	const n = 8
	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = cusModule.RecordFilingCapability(ctx, cusapi.RecordFilingCapability{CommandID: fmt.Sprintf("cap-%d", i), TenantID: tenant,
				ActorID: "admin-1", LegalEntityID: "LE", FilingKind: cusapi.KindExportDeclaration, Level: cusapi.LevelL1, Reason: fmt.Sprintf("writer %d", i),
				Brokers: []cusapi.CapabilityBroker{{PartyID: "broker-1", ValidFrom: at, EvidenceRef: "备案回执"}}})
		}()
	}
	wg.Wait()
	written := 0
	for i, err := range errs {
		switch {
		case err == nil:
			written++
		case !errors.Is(err, cusapi.ErrConflict):
			t.Fatalf("writer %d: %v", i, err)
		}
	}
	versions, err := cusModule.ListFilingCapabilityVersions(ctx, cusapi.ListFilingCapabilityVersions{TenantID: tenant, LegalEntityID: "LE",
		FilingKind: cusapi.KindExportDeclaration})
	if err != nil || len(versions) != written || written == 0 {
		t.Fatalf("%d written, versions %+v %v", written, versions, err)
	}
	for i, v := range versions {
		if v.Version != i+1 || (i > 0 && v.RecordedAt.Before(versions[i-1].RecordedAt)) {
			t.Fatalf("versions out of order: %+v", versions)
		}
	}

	// eight cases of SH-A opened at once: one opens
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = cusModule.OpenCustomsCase(ctx, cusapi.OpenCustomsCase{CommandID: fmt.Sprintf("open-%d", i), TenantID: tenant, ActorID: "docs-1",
				CaseID: fmt.Sprintf("CC-A%d", i), ShipmentID: "SH-A", ExporterPartyID: "exporter", OccurredAt: time.Now().UTC()})
		}()
	}
	wg.Wait()
	opened := 0
	for i, err := range errs {
		switch {
		case err == nil:
			opened++
		case !errors.Is(err, cusapi.ErrConflict) || !strings.Contains(err.Error(), "CUS_CASE_EXISTS"):
			t.Fatalf("opening %d: %v", i, err)
		}
	}
	if opened != 1 {
		t.Fatalf("%d cases of SH-A opened", opened)
	}

	// a suspension racing a case of SH-B
	var suspendErr, openErr error
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, suspendErr = cusModule.SuspendFilingCapability(ctx, cusapi.SuspendFilingCapability{CommandID: "suspend", TenantID: tenant, ActorID: "admin-1",
			LegalEntityID: "LE", FilingKind: cusapi.KindExportDeclaration, Reason: "the broker's credit was downgraded"})
	}()
	go func() {
		defer wg.Done()
		_, openErr = cusModule.OpenCustomsCase(ctx, cusapi.OpenCustomsCase{CommandID: "open-B", TenantID: tenant, ActorID: "docs-1", CaseID: "CC-B",
			ShipmentID: "SH-B", ExporterPartyID: "exporter", OccurredAt: time.Now().UTC()})
	}()
	wg.Wait()
	if suspendErr != nil {
		t.Fatal(suspendErr)
	}
	switch {
	case openErr == nil:
		c, err := cusModule.GetCustomsCase(ctx, cusapi.GetCustomsCase{TenantID: tenant, CaseID: "CC-B"})
		if err != nil || c.CapabilityVersion != written {
			t.Fatalf("CC-B froze version %d, not the last ACTIVE one (%d): %v", c.CapabilityVersion, written, err)
		}
	case errors.Is(openErr, cusapi.ErrRejected) && strings.Contains(openErr.Error(), "CUS_BROKER_NOT_IN_CAPABILITY"):
	default:
		t.Fatalf("CC-B beside the suspension: %v", openErr)
	}
}
