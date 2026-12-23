package com

import (
	"context"
	"fmt"
	"slices"

	"go.idp.xyz/idp-cargo/internal/contexts/com/api"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// FindPersonalData answers the order contacts that hold, in any version of a role, one of the values (V2.172;
// 验收标准_阶段10 二 1): restricted ones included, erased ones aside; where, never the values. Each hit names the contact
// keys DOC knows its dispatches by (五之一 修正一, the review's M3): each version's own and, for a version taken from ORG,
// its ORG contact's, so that dispatches are found after ORG erased the contact. At most kernel.PersonalDataLimit hits,
// and one more when there are more.
func (m *Module) FindPersonalData(ctx context.Context, q api.FindPersonalData) ([]kernel.PersonalDataHit, error) {
	if err := m.auth.AuthorizeOrderAction(ctx, q.TenantID, q.ActorID, api.ActionFindPersonalData, ""); err != nil {
		return nil, fmt.Errorf("%w: %v", api.ErrUnauthorized, err)
	}
	out := []kernel.PersonalDataHit{}
	if q.Values.Empty() {
		return out, nil
	}
	names, phones, emails := orEmpty(q.Values.Names), orEmpty(q.Values.Phones), orEmpty(q.Values.Emails)
	err := bento.TenantTransactor{DB: m.db, Tenant: q.TenantID}.WithinTransaction(ctx, func(txCtx context.Context) error {
		e, err := m.db.RequireExecutor(txCtx)
		if err != nil {
			return err
		}
		// each value normalized once a row (the review's recheck N3; OFFSET 0 keeps the planner from inlining it at each use)
		name, phone, mobile, email := `n.name = ANY($2)`, kernel.PhoneMatchSQL("n.phone", "$3"), kernel.PhoneMatchSQL("n.mobile", "$3"), `n.email = ANY($4)`
		rows, err := e.Query(txCtx, `SELECT c.order_id, c.role, array_agg(DISTINCT c.version ORDER BY c.version),
            bool_or(`+name+`), bool_or(`+phone+`), bool_or(`+mobile+`), bool_or(`+email+`),
            coalesce(array_agg(p.party_id ORDER BY c.version) FILTER (WHERE c.source = 'ORG' AND p.party_id IS NOT NULL), '{}'),
            coalesce(array_agg(c.org_contact_id ORDER BY c.version) FILTER (WHERE c.source = 'ORG' AND p.party_id IS NOT NULL), '{}')
          FROM cargo_com.order_party_contact c
          CROSS JOIN LATERAL (SELECT `+kernel.NormalizedNameSQL("c.name")+` AS name, `+kernel.NormalizedPhoneSQL("c.phone")+` AS phone,
            `+kernel.NormalizedPhoneSQL("c.mobile")+` AS mobile, `+kernel.NormalizedEmailSQL("c.email")+` AS email OFFSET 0) n
          LEFT JOIN cargo_com.order_party p ON p.tenant_id = c.tenant_id AND p.order_id = c.order_id AND p.role = c.role AND p.version = c.version
          WHERE c.tenant_id=$1 AND NOT c.erased AND (`+name+` OR `+phone+` OR `+mobile+` OR `+email+`)
          GROUP BY c.order_id, c.role ORDER BY c.order_id, c.role LIMIT $5`, q.TenantID, names, phones, emails, kernel.PersonalDataLimit+1)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var h kernel.PersonalDataHit
			var parties, contacts []string
			flags := make([]*bool, 4)
			if err = rows.Scan(&h.Subject, &h.Item, &h.Versions, &flags[0], &flags[1], &flags[2], &flags[3], &parties, &contacts); err != nil {
				return err
			}
			h.Context, h.Kind = "COM", "ORDER_CONTACT"
			for i, f := range flags {
				if f != nil && *f {
					h.Matched = append(h.Matched, []string{"name", "phone", "mobile", "email"}[i])
				}
			}
			for _, v := range h.Versions {
				h.Keys = append(h.Keys, kernel.OrderContactKey(h.Subject, h.Item, v))
			}
			for i := range min(len(parties), len(contacts)) { // aligned, version by version
				if k := kernel.ORGContactKey(parties[i], contacts[i]); !slices.Contains(h.Keys, k) {
					h.Keys = append(h.Keys, k)
				}
			}
			out = append(out, h)
		}
		return rows.Err()
	})
	return out, classify(err)
}

// ReadPersonalData reads, for the person's own request, the versions of an order's role a hit found, erased ones aside,
// and logs the read (五之一 修正一): restricted when the order's contacts are kept under retention, whose reads for the
// person's own request are allowed. Authorized as FindPersonalData, by name.
func (m *Module) ReadPersonalData(ctx context.Context, q api.ReadPersonalData) ([]kernel.PersonalDataItem, error) {
	if err := m.auth.AuthorizeOrderAction(ctx, q.TenantID, q.ActorID, api.ActionFindPersonalData, ""); err != nil {
		return nil, fmt.Errorf("%w: %v", api.ErrUnauthorized, err)
	}
	out := []kernel.PersonalDataItem{}
	versions := q.Versions
	if versions == nil {
		versions = []int64{}
	}
	err := bento.TenantTransactor{DB: m.db, Tenant: q.TenantID}.WithinTransaction(ctx, func(txCtx context.Context) error {
		e, err := m.db.RequireExecutor(txCtx)
		if err != nil {
			return err
		}
		rows, err := e.Query(txCtx, `SELECT version, name, coalesce(phone,''), coalesce(mobile,''), coalesce(email,''), source
          FROM cargo_com.order_party_contact WHERE tenant_id=$1 AND order_id=$2 AND role=$3 AND version = ANY($4) AND NOT erased ORDER BY version`,
			q.TenantID, q.OrderID, q.Role, versions)
		if err != nil {
			return err
		}
		for rows.Next() {
			var it kernel.PersonalDataItem
			var name, phone, mobile, email, source string
			if err = rows.Scan(&it.Version, &name, &phone, &mobile, &email, &source); err != nil {
				rows.Close()
				return err
			}
			it.Values = map[string]any{"name": name, "phone": phone, "mobile": mobile, "email": email, "role": q.Role, "source": source}
			out = append(out, it)
		}
		rows.Close()
		if err = rows.Err(); err != nil || len(out) == 0 {
			return err
		}
		var restricted bool
		if err = e.QueryRow(txCtx, `SELECT EXISTS (SELECT 1 FROM cargo_com.order_contact_retention WHERE tenant_id=$1 AND order_id=$2)`, q.TenantID, q.OrderID).
			Scan(&restricted); err != nil {
			return err
		}
		action := "ReadOrderContacts"
		if restricted {
			action = "ReadRestrictedOrderContacts"
		}
		_, err = e.Exec(txCtx, `INSERT INTO cargo_com.order_contact_access (tenant_id,order_id,actor_id,action,restricted,purpose,contacts)
          VALUES ($1,$2,$3,$4,$5,'DATA_SUBJECT_REQUEST',$6)`, q.TenantID, q.OrderID, q.ActorID, action, restricted, len(out))
		return err
	})
	return out, classify(err)
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
