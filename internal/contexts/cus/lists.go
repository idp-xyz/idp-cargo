package cus

import (
	"context"
	"fmt"
	"slices"

	"go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	"go.idp.xyz/idp-cargo/internal/contexts/cus/internal/application"
	"go.idp.xyz/idp-cargo/internal/contexts/cus/internal/domain"
)

var _ api.ListQueries = (*Module)(nil)

var (
	caseStatuses     = []string{string(domain.CaseOpen), string(domain.CaseInProgress), string(domain.CaseReleased), string(domain.CaseCleared), string(domain.CaseCancelled)}
	caseFilers       = []string{string(domain.FilerExporter), string(domain.FilerBroker)}
	manifestStatuses = []string{domain.ManifestNotFiled, domain.ManifestSubmitted, domain.ManifestFiled, domain.ManifestRejected, domain.ManifestRemoved}
)

// choice is a filter's value and the ones it may have.
type choice struct {
	value string
	of    []string
}

// pageOf refuses a list's malformed filter: a value not among the ones it may have is refused, not answered with nothing.
func pageOf(tenant string, limit int, shipmentIDs string, ids []string, choices ...choice) (rows int, shipments []string, err error) {
	if tenant == "" {
		return 0, nil, api.ErrUnauthenticated
	}
	if limit < 0 || limit > 200 {
		return 0, nil, fmt.Errorf("%w: a page is 1 to 200 rows", api.ErrRejected)
	}
	if slices.ContainsFunc(ids, func(s string) bool { return len(s) > 128 }) {
		return 0, nil, fmt.Errorf("%w: an id is at most 128 characters", api.ErrRejected)
	}
	shipments, ok := application.ShipmentsOf(shipmentIDs)
	if !ok {
		return 0, nil, fmt.Errorf("%w: shipment_ids is 1 to 100 shipments' ids, separated by commas", api.ErrRejected)
	}
	for _, c := range choices {
		if c.value != "" && !slices.Contains(c.of, c.value) {
			return 0, nil, fmt.Errorf("%w: %q is not one of %v", api.ErrRejected, c.value, c.of)
		}
	}
	if limit == 0 {
		limit = 50
	}
	return limit, shipments, nil
}

// ListCustomsCaseSummaries answers a page of the tenant's customs cases, the latest opened first (V2.192); the route
// authorizes "cus:Read".
func (m *Module) ListCustomsCaseSummaries(ctx context.Context, q api.ListCustomsCaseSummaries) (api.CustomsCaseList, error) {
	limit, shipments, err := pageOf(q.TenantID, q.Limit, q.ShipmentIDs, []string{q.BrokerPartyID, q.LegalEntityID, q.After},
		choice{q.Status, caseStatuses}, choice{q.Filer, caseFilers})
	if err != nil {
		return api.CustomsCaseList{}, err
	}
	rows, next, err := m.queries(q.TenantID).CaseSummaries(ctx, q.TenantID, application.CaseFilter{Status: q.Status, Filer: q.Filer, Broker: q.BrokerPartyID,
		LegalEntity: q.LegalEntityID, Shipments: shipments, AwaitingCheck: q.AwaitingCheck, Held: q.Held, NotReleased: q.NotReleased}, q.After, limit)
	if err != nil {
		return api.CustomsCaseList{}, wrap(err)
	}
	out := api.CustomsCaseList{Items: []api.CustomsCaseSummary{}, Next: next}
	for _, r := range rows {
		c := r.Case
		release := api.ReleaseNone
		switch {
		case r.Released:
			release = api.ReleaseReleased
		case r.Issued:
			release = api.ReleaseRevoked
		}
		out.Items = append(out.Items, api.CustomsCaseSummary{CaseID: c.CaseID, ShipmentID: c.ShipmentID, LegalEntityID: c.LegalEntityID,
			ExporterPartyID: c.Exporter.PartyID, Filer: string(c.Filer), Level: string(c.Level), BrokerPartyID: c.BrokerPartyID, Status: string(r.Status),
			Held: r.Held, ReleaseStatus: release, ReceiptsToCheck: r.ToCheck, ReceiptsNotMatched: r.NotMatched, OpenedAt: c.OpenedAt, Revision: r.Revision})
	}
	return out, nil
}

// ListHouseManifestSummaries answers a page of the tenant's house manifests, the latest opened first (V2.192); the route
// authorizes "cus:Read".
func (m *Module) ListHouseManifestSummaries(ctx context.Context, q api.ListHouseManifestSummaries) (api.HouseManifestList, error) {
	limit, shipments, err := pageOf(q.TenantID, q.Limit, q.ShipmentIDs, []string{q.MasterNumber, q.LegalEntityID, q.After},
		choice{q.FilingStatus, manifestStatuses})
	if err != nil {
		return api.HouseManifestList{}, err
	}
	rows, next, err := m.queries(q.TenantID).ManifestSummaries(ctx, q.TenantID, application.ManifestFilter{FilingStatus: q.FilingStatus,
		MasterNumber: q.MasterNumber, LegalEntity: q.LegalEntityID, Shipments: shipments, NeedsUpdate: q.NeedsUpdate, AwaitingCheck: q.AwaitingCheck}, q.After, limit)
	if err != nil {
		return api.HouseManifestList{}, wrap(err)
	}
	out := api.HouseManifestList{Items: []api.HouseManifestSummary{}, Next: next}
	for _, r := range rows {
		var due api.ManifestTimeLimit
		if !q.NoTimeLimits {
			if due, err = application.ManifestLimit(ctx, m.manifest, r.Manifest); err != nil {
				return api.HouseManifestList{}, wrap(err)
			}
		}
		st, v := r.Manifest.State(), r.Manifest.Latest()
		x := api.HouseManifestSummary{ManifestID: st.ManifestID, DocumentID: st.DocumentID, HouseNumber: v.Content.HouseNumber,
			MasterNumber: st.Versions[0].Content.MasterNumber, ShipmentID: st.ShipmentID, LegalEntityID: st.LegalEntityID, Level: string(st.Level),
			Status: string(st.Status), FilingStatus: r.Manifest.FilingStatus(), NeedsUpdate: r.Manifest.NeedsUpdate(), ToHandOver: r.Manifest.ToHandOver(), Version: v.No, Purpose: string(v.Purpose),
			ReceiptsToCheck: r.Manifest.ToCheck(), DeadlineAt: due.At, DeadlineSource: due.Source, NoDeadline: due.Unknown, NoDeadlineBookings: due.Bookings,
			DeadlineNoLaterThan: due.NoLaterThan, CreatedAt: st.CreatedAt, Revision: r.Revision}
		if v.Purpose == domain.PurposeFile && v.Status == domain.VersionDraft {
			x.Problems = len(domain.ManifestProblems(v.Content))
		}
		out.Items = append(out.Items, x)
	}
	return out, nil
}
