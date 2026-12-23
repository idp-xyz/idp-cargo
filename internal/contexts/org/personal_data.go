package org

import (
	"context"
	"fmt"

	"go.idp.xyz/idp-cargo/internal/contexts/org/api"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// Personal data requests (V2.172; 验收标准_阶段10 二 1, 2): where ORG keeps a person's contact details, found by the
// name, phone or e-mail a request names, in any version of a contact, erased ones aside; and the contacts of parties
// archived for 36 months that ORG still keeps.

// FindPersonalData answers the contacts that hold, in any version, one of the values: where, never the values.
func (m *Module) FindPersonalData(ctx context.Context, q api.FindPersonalData) ([]kernel.PersonalDataHit, error) {
	if err := m.auth.AuthorizePartyAction(ctx, q.TenantID, q.ActorID, api.ActionFindPersonalData, ""); err != nil {
		return nil, fmt.Errorf("%w: %v", api.ErrUnauthorized, err)
	}
	out := []kernel.PersonalDataHit{}
	if q.Values.Empty() {
		return out, nil
	}
	err := bento.TenantTransactor{DB: m.db, Tenant: q.TenantID}.WithinTransaction(ctx, func(txCtx context.Context) error {
		e, err := m.db.RequireExecutor(txCtx)
		if err != nil {
			return err
		}
		rows, err := e.Query(txCtx, `SELECT party_id, contact_id, array_agg(DISTINCT version ORDER BY version),
            bool_or(`+kernel.NormalizedNameSQL("name")+` = ANY($2)), bool_or(`+kernel.NormalizedPhoneSQL("phone")+` = ANY($3)),
            bool_or(`+kernel.NormalizedPhoneSQL("mobile")+` = ANY($3)), bool_or(`+kernel.NormalizedEmailSQL("email")+` = ANY($4))
          FROM cargo_org.party_contact_version WHERE tenant_id=$1 AND NOT erased
            AND (`+kernel.NormalizedNameSQL("name")+` = ANY($2) OR `+kernel.NormalizedPhoneSQL("phone")+` = ANY($3)
              OR `+kernel.NormalizedPhoneSQL("mobile")+` = ANY($3) OR `+kernel.NormalizedEmailSQL("email")+` = ANY($4))
          GROUP BY party_id, contact_id ORDER BY party_id, contact_id LIMIT 500`, q.TenantID, nonNil(q.Values.Names), nonNil(q.Values.Phones), nonNil(q.Values.Emails))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var h kernel.PersonalDataHit
			var name, phone, mobile, email *bool
			if err = rows.Scan(&h.Subject, &h.Item, &h.Versions, &name, &phone, &mobile, &email); err != nil {
				return err
			}
			h.Context, h.Kind, h.Matched = "ORG", "PARTY_CONTACT", matched(name, phone, mobile, email)
			out = append(out, h)
		}
		return rows.Err()
	})
	return out, classify(err)
}

// ListLongArchivedContacts answers the parties archived before the cutoff whose contacts ORG still keeps (not erased),
// with when each was archived (its last change: an archived party takes none) and how many contacts it keeps.
func (m *Module) ListLongArchivedContacts(ctx context.Context, q api.ListLongArchivedContacts) ([]api.ArchivedPartyContacts, error) {
	if err := m.auth.AuthorizePartyAction(ctx, q.TenantID, q.ActorID, api.ActionReadPartyContacts, ""); err != nil {
		return nil, fmt.Errorf("%w: %v", api.ErrUnauthorized, err)
	}
	limit := q.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	out := []api.ArchivedPartyContacts{}
	err := bento.TenantTransactor{DB: m.db, Tenant: q.TenantID}.WithinTransaction(ctx, func(txCtx context.Context) error {
		e, err := m.db.RequireExecutor(txCtx)
		if err != nil {
			return err
		}
		rows, err := e.Query(txCtx, `SELECT p.party_id, p.updated_at, count(c.contact_id)
          FROM cargo_org.business_party p JOIN cargo_org.party_contact c ON c.tenant_id=p.tenant_id AND c.party_id=p.party_id AND c.status<>'ERASED'
          WHERE p.tenant_id=$1 AND p.status='ARCHIVED' AND p.updated_at < $2
          GROUP BY p.party_id, p.updated_at ORDER BY p.updated_at, p.party_id LIMIT $3`, q.TenantID, q.Before, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var a api.ArchivedPartyContacts
			if err = rows.Scan(&a.PartyID, &a.ArchivedAt, &a.Contacts); err != nil {
				return err
			}
			a.ArchivedAt = a.ArchivedAt.UTC()
			out = append(out, a)
		}
		return rows.Err()
	})
	return out, classify(err)
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// matched names the fields that matched.
func matched(flags ...*bool) []string {
	names := []string{"name", "phone", "mobile", "email"}
	var out []string
	for i, f := range flags {
		if f != nil && *f && i < len(names) {
			out = append(out, names[i])
		}
	}
	return out
}
