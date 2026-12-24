package doc

import (
	"context"
	"fmt"
	"regexp"

	"go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	"go.idp.xyz/idp-cargo/internal/contexts/doc/internal/adapters/postgres"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

var (
	listKinds   = map[string]bool{api.KindHAWB: true, api.KindMAWB: true, api.KindHBL: true, api.KindHouseSeaWaybill: true}
	listStates  = map[string]bool{"DRAFT": true, "APPROVED": true, "ISSUED": true, "AMENDING": true, "SURRENDERED": true, "CANCELLED": true}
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
