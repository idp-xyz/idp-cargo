package doc

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	"go.idp.xyz/idp-cargo/internal/contexts/doc/internal/adapters/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/doc/internal/domain"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
	"go.idp.xyz/idp-cargo/internal/foundation/paging"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

var (
	listKinds  = map[string]bool{api.KindHAWB: true, api.KindMAWB: true, api.KindHBL: true, api.KindHouseSeaWaybill: true}
	listStates = map[string]bool{"DRAFT": true, "APPROVED": true, "ISSUED": true, "AMENDING": true, "SURRENDERED": true, "CANCELLED": true}
	listPhases = map[string]bool{domain.PhaseBlocked: true, domain.PhaseReady: true, domain.PhaseAuthorized: true, domain.PhaseConditionsChanged: true,
		domain.PhaseRevoked: true, domain.PhaseExpired: true, domain.PhaseClosed: true}
	issuePlaces = regexp.MustCompile(`^[A-Z]{2}[A-Z2-9]{3}$`)
)

func pageOf(limit int) (int, error) {
	if limit < 0 || limit > 200 {
		return 0, fmt.Errorf("%w: a page is 1 to 200 rows", api.ErrRejected)
	}
	if limit == 0 {
		return 50, nil
	}
	return limit, nil
}

// ListDocumentSummaries answers a page of the tenant's transport documents, the newest first (V2.186); the route
// authorizes "doc:Read".
func (m *Module) ListDocumentSummaries(ctx context.Context, q api.ListDocumentSummaries) (api.DocumentList, error) {
	switch {
	case q.TenantID == "":
		return api.DocumentList{}, api.ErrUnauthenticated
	case q.Kind != "" && !listKinds[q.Kind]:
		return api.DocumentList{}, fmt.Errorf("%w: kind %q is HAWB, MAWB, HBL or HOUSE_SEA_WAYBILL", api.ErrRejected, q.Kind)
	case q.State != "" && !listStates[q.State]:
		return api.DocumentList{}, fmt.Errorf("%w: state %q is not a document's", api.ErrRejected, q.State)
	case len(q.ConsolidationID) > 128 || len(q.ShipmentID) > 128 || len(q.LegalEntityID) > 128 || len(q.After) > 128 || len(q.NumberStartsWith) > 32:
		return api.DocumentList{}, fmt.Errorf("%w: an id is at most 128 characters, a number 32", api.ErrRejected)
	}
	limit, err := pageOf(q.Limit)
	if err != nil {
		return api.DocumentList{}, err
	}
	var rows []postgres.DocumentRowRecord
	err = (bento.TenantTransactor{DB: m.db, Tenant: q.TenantID}).WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		rows, err = postgres.Listing{DB: m.db}.Documents(txCtx, q.TenantID, postgres.DocumentFilter{Kind: q.Kind, State: q.State, Consolidation: q.ConsolidationID,
			Shipment: q.ShipmentID, LegalEntity: q.LegalEntityID, NumberPrefix: q.NumberStartsWith}, q.After, limit+1)
		return err
	})
	if err != nil {
		return api.DocumentList{}, classify(err)
	}
	out := api.DocumentList{Items: []api.DocumentRow{}}
	for i, r := range rows {
		if i == limit {
			out.Next = rows[limit-1].DocumentID
			break
		}
		out.Items = append(out.Items, api.DocumentRow{DocumentID: r.DocumentID, Kind: r.Kind, State: r.State, Number: r.Number, MovementID: r.MovementID,
			ConsolidationID: r.ConsolidationID, ShipmentID: r.ShipmentID, LegalEntityID: r.LegalEntityID, CurrentVersion: r.CurrentVersion,
			LatestVersion: r.LatestVersion, LatestStatus: r.LatestStatus, Revision: r.Revision, CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC()})
	}
	return out, nil
}

// ListIssuanceAuthorities answers a page of the tenant's issuance authorities, the latest recorded first (V2.186); the
// route authorizes "doc:Read". InForce keeps those valid at DOC's clock and not withdrawn by then.
func (m *Module) ListIssuanceAuthorities(ctx context.Context, q api.ListIssuanceAuthorities) (api.IssuanceAuthorityList, error) {
	switch {
	case q.TenantID == "":
		return api.IssuanceAuthorityList{}, api.ErrUnauthenticated
	case q.Kind != "" && !listKinds[q.Kind]:
		return api.IssuanceAuthorityList{}, fmt.Errorf("%w: kind %q is HAWB, MAWB, HBL or HOUSE_SEA_WAYBILL", api.ErrRejected, q.Kind)
	case q.IssuePlace != "" && !issuePlaces.MatchString(q.IssuePlace):
		return api.IssuanceAuthorityList{}, fmt.Errorf("%w: an issue place is a UN/LOCODE such as CNSHA", api.ErrRejected)
	case len(q.LegalEntityID) > 128 || len(q.After) > 128:
		return api.IssuanceAuthorityList{}, fmt.Errorf("%w: an id is at most 128 characters", api.ErrRejected)
	}
	limit, err := pageOf(q.Limit)
	if err != nil {
		return api.IssuanceAuthorityList{}, err
	}
	f := postgres.AuthorityFilter{LegalEntity: q.LegalEntityID, Kind: q.Kind, IssuePlace: q.IssuePlace}
	if q.InForce {
		f.InForceAt = m.clock.Now()
	}
	var rows []postgres.AuthorityRowRecord
	err = (bento.TenantTransactor{DB: m.db, Tenant: q.TenantID}).WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		rows, err = postgres.Listing{DB: m.db}.Authorities(txCtx, q.TenantID, f, q.After, limit+1)
		return err
	})
	if err != nil {
		return api.IssuanceAuthorityList{}, classify(err)
	}
	out := api.IssuanceAuthorityList{Items: []api.IssuanceAuthority{}}
	for i, r := range rows {
		if i == limit {
			out.Next = rows[limit-1].AuthorityID
			break
		}
		a := api.IssuanceAuthority{AuthorityID: r.AuthorityID, Revision: r.Revision, LegalEntityID: r.LegalEntityID, Kind: r.Kind, IssuePlace: r.IssuePlace,
			AirlinePartyID: r.AirlinePartyID, Qualification: r.Qualification, Validity: kernel.ValidityInterval{From: r.ValidFrom.UTC()},
			EvidenceRef: r.EvidenceRef, RecordedBy: r.RecordedBy, RecordedAt: r.RecordedAt.UTC(), WithdrawnBy: r.WithdrawnBy, WithdrawReason: r.WithdrawReason}
		if r.ValidUntil != nil {
			a.Validity.Until = r.ValidUntil.UTC()
		}
		if r.WithdrawnAt != nil {
			a.WithdrawnAt = r.WithdrawnAt.UTC()
		}
		out.Items = append(out.Items, a)
	}
	return out, nil
}

// shipmentsOf splits a list's shipment ids: 1 to 100, separated by commas; none does not narrow the list.
func shipmentsOf(ids string) ([]string, error) {
	if ids == "" {
		return nil, nil
	}
	out := strings.Split(ids, ",")
	if len(out) > 100 || slices.ContainsFunc(out, func(id string) bool { return id == "" || len(id) > 128 }) {
		return nil, fmt.Errorf("%w: shipment_ids is 1 to 100 shipments' ids, separated by commas", api.ErrRejected)
	}
	return out, nil
}

// ListCargoReleaseSummaries answers a page of the tenant's cargo release cases, the latest opened first (V2.192); the
// route authorizes "doc:Read". A case's phase is its own at DOC's clock (ReleaseCase.Phase): the database only narrows.
func (m *Module) ListCargoReleaseSummaries(ctx context.Context, q api.ListCargoReleaseSummaries) (api.CargoReleaseList, error) {
	switch {
	case q.TenantID == "":
		return api.CargoReleaseList{}, api.ErrUnauthenticated
	case q.Phase != "" && !listPhases[q.Phase]:
		return api.CargoReleaseList{}, fmt.Errorf("%w: phase %q is not a release case's", api.ErrRejected, q.Phase)
	case len(q.DocumentID) > 128 || len(q.LegalEntityID) > 128 || len(q.AgentPartyID) > 128 || len(q.After) > 128:
		return api.CargoReleaseList{}, fmt.Errorf("%w: an id is at most 128 characters", api.ErrRejected)
	}
	limit, err := pageOf(q.Limit)
	if err != nil {
		return api.CargoReleaseList{}, err
	}
	shipments, err := shipmentsOf(q.ShipmentIDs)
	if err != nil {
		return api.CargoReleaseList{}, err
	}
	now, list, cases := m.clock.Now(), postgres.Listing{DB: m.db}, postgres.ReleaseStore{DB: m.db}
	f := postgres.ReleaseFilter{Phase: q.Phase, Document: q.DocumentID, LegalEntity: q.LegalEntityID, Agent: q.AgentPartyID, Shipments: shipments}
	var out api.CargoReleaseList
	err = (bento.TenantTransactor{DB: m.db, Tenant: q.TenantID, Snapshot: true}).WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		out.Items, out.Next, err = paging.Collect(q.After, limit, func(after string, limit int) ([]string, error) {
			return list.Releases(txCtx, q.TenantID, f, now, after, limit)
		}, func(id string) (api.CargoReleaseSummary, bool, error) {
			x, revision, err := cases.Read(txCtx, domain.TenantID(q.TenantID), id)
			if err != nil || q.Phase != "" && x.Phase(now) != q.Phase {
				return api.CargoReleaseSummary{}, false, err
			}
			number, err := list.Number(txCtx, q.TenantID, string(x.State().DocumentID))
			return releaseRow(releaseView(x, revision, now), number), true, err
		})
		return err
	})
	if err != nil {
		return api.CargoReleaseList{}, classify(err)
	}
	return out, nil
}

func releaseRow(c api.CargoRelease, number string) api.CargoReleaseSummary {
	out := api.CargoReleaseSummary{CaseID: c.CaseID, DocumentID: c.DocumentID, DocumentNumber: number, Kind: c.Kind, ShipmentID: c.ShipmentID,
		LegalEntityID: c.LegalEntityID, ReleaseType: c.ReleaseType, Phase: c.Phase, OpenedAt: c.OpenedAt, Revision: c.Revision}
	if n := len(c.Checks); n > 0 {
		out.Conditions, out.CheckedAt = c.Checks[n-1].Conditions, c.Checks[n-1].At
	}
	if n := len(c.Authorizations); n > 0 {
		a := c.Authorizations[n-1]
		out.AgentPartyID, out.ValidUntil, out.RevokedAt, out.LateRevocation = a.AgentPartyID, a.ValidUntil, a.RevokedAt, a.Late
		for _, r := range c.Reports {
			if r.Kind == api.ReportReleased && r.AuthorizationNo == a.No {
				out.ReportedAt = r.ReportedAt
			}
		}
	}
	return out
}
