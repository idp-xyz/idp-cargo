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

// FindPersonalData answers the contacts that hold, in any version, one of the values: where, never the values. A hit's
// item is the contact's key (kernel.ORGContactKey), not its id, which may itself be an e-mail or a name (五之一 修正一).
// It answers at most kernel.PersonalDataLimit hits and one more when there are more.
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
		// each value normalized once a row (the review's recheck N3; OFFSET 0 keeps the planner from inlining it at each use)
		name, phone, mobile, email := `n.name = ANY($2)`, kernel.PhoneMatchSQL("n.phone", "$3"), kernel.PhoneMatchSQL("n.mobile", "$3"), `n.email = ANY($4)`
		rows, err := e.Query(txCtx, `SELECT v.party_id, v.contact_id, array_agg(DISTINCT v.version ORDER BY v.version),
            bool_or(`+name+`), bool_or(`+phone+`), bool_or(`+mobile+`), bool_or(`+email+`)
          FROM cargo_org.party_contact_version v
          CROSS JOIN LATERAL (SELECT `+kernel.NormalizedNameSQL("v.name")+` AS name, `+kernel.NormalizedPhoneSQL("v.phone")+` AS phone,
            `+kernel.NormalizedPhoneSQL("v.mobile")+` AS mobile, `+kernel.NormalizedEmailSQL("v.email")+` AS email OFFSET 0) n
          WHERE v.tenant_id=$1 AND NOT v.erased AND (`+name+` OR `+phone+` OR `+mobile+` OR `+email+`)
          GROUP BY v.party_id, v.contact_id ORDER BY v.party_id, v.contact_id LIMIT $5`, q.TenantID, nonNil(q.Values.Names), nonNil(q.Values.Phones),
			nonNil(q.Values.Emails), kernel.PersonalDataLimit+1)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var h kernel.PersonalDataHit
			var contact string
			var name, phone, mobile, email *bool
			if err = rows.Scan(&h.Subject, &contact, &h.Versions, &name, &phone, &mobile, &email); err != nil {
				return err
			}
			h.Context, h.Kind, h.Item, h.Matched = "ORG", "PARTY_CONTACT", kernel.ORGContactKey(h.Subject, contact), matched(name, phone, mobile, email)
			h.Keys = []string{h.Item}
			out = append(out, h)
		}
		return rows.Err()
	})
	return out, classify(err)
}

// ReadPersonalData reads, for the person's own request, the versions of the contact a hit found (its party, its key,
// its versions), erased ones aside, and logs the read of that contact alone (五之一 修正一: the copy reads what was found,
// no more). It is authorized as FindPersonalData, by name.
func (m *Module) ReadPersonalData(ctx context.Context, q api.ReadPersonalData) ([]kernel.PersonalDataItem, error) {
	if err := m.auth.AuthorizePartyAction(ctx, q.TenantID, q.ActorID, api.ActionFindPersonalData, ""); err != nil {
		return nil, fmt.Errorf("%w: %v", api.ErrUnauthorized, err)
	}
	out := []kernel.PersonalDataItem{}
	err := bento.TenantTransactor{DB: m.db, Tenant: q.TenantID}.WithinTransaction(ctx, func(txCtx context.Context) error {
		e, err := m.db.RequireExecutor(txCtx)
		if err != nil {
			return err
		}
		rows, err := e.Query(txCtx, `SELECT DISTINCT contact_id FROM cargo_org.party_contact_version WHERE tenant_id=$1 AND party_id=$2`, q.TenantID, q.PartyID)
		if err != nil {
			return err
		}
		contact := ""
		for rows.Next() {
			var id string
			if err = rows.Scan(&id); err != nil {
				rows.Close()
				return err
			}
			if kernel.ORGContactKey(q.PartyID, id) == q.ContactKey {
				contact = id
			}
		}
		rows.Close()
		if err = rows.Err(); err != nil || contact == "" {
			return err
		}
		rows, err = e.Query(txCtx, `SELECT version, name, coalesce(phone,''), coalesce(mobile,''), coalesce(email,''), purposes, status
          FROM cargo_org.party_contact_version WHERE tenant_id=$1 AND party_id=$2 AND contact_id=$3 AND version = ANY($4) AND NOT erased ORDER BY version`,
			q.TenantID, q.PartyID, contact, nonNil64(q.Versions))
		if err != nil {
			return err
		}
		for rows.Next() {
			var it kernel.PersonalDataItem
			var name, phone, mobile, email, status string
			var purposes []string
			if err = rows.Scan(&it.Version, &name, &phone, &mobile, &email, &purposes, &status); err != nil {
				rows.Close()
				return err
			}
			it.Values = map[string]any{"name": name, "phone": phone, "mobile": mobile, "email": email, "purposes": purposes, "status": status}
			out = append(out, it)
		}
		rows.Close()
		if err = rows.Err(); err != nil || len(out) == 0 {
			return err
		}
		_, err = e.Exec(txCtx, `INSERT INTO cargo_org.party_contact_access (tenant_id,party_id,actor_id,action,purpose,contact_ids)
          VALUES ($1,$2,$3,'ReadPartyContacts','DATA_SUBJECT_REQUEST',$4)`, q.TenantID, q.PartyID, q.ActorID, []string{contact})
		return err
	})
	return out, classify(err)
}

func nonNil64(s []int64) []int64 {
	if s == nil {
		return []int64{}
	}
	return s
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
