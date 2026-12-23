package com

import (
	"context"
	"fmt"

	"go.idp.xyz/idp-cargo/internal/contexts/com/api"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// FindPersonalData answers the order contacts that hold, in any version of a role, one of the values (V2.172;
// 验收标准_阶段10 二 1): restricted ones included, erased ones aside; where, never the values.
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
		rows, err := e.Query(txCtx, `SELECT order_id, role, array_agg(DISTINCT version ORDER BY version),
            bool_or(`+kernel.NormalizedNameSQL("name")+` = ANY($2)), bool_or(`+kernel.NormalizedPhoneSQL("phone")+` = ANY($3)),
            bool_or(`+kernel.NormalizedPhoneSQL("mobile")+` = ANY($3)), bool_or(`+kernel.NormalizedEmailSQL("email")+` = ANY($4))
          FROM cargo_com.order_party_contact WHERE tenant_id=$1 AND NOT erased
            AND (`+kernel.NormalizedNameSQL("name")+` = ANY($2) OR `+kernel.NormalizedPhoneSQL("phone")+` = ANY($3)
              OR `+kernel.NormalizedPhoneSQL("mobile")+` = ANY($3) OR `+kernel.NormalizedEmailSQL("email")+` = ANY($4))
          GROUP BY order_id, role ORDER BY order_id, role LIMIT 500`, q.TenantID, names, phones, emails)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var h kernel.PersonalDataHit
			flags := make([]*bool, 4)
			if err = rows.Scan(&h.Subject, &h.Item, &h.Versions, &flags[0], &flags[1], &flags[2], &flags[3]); err != nil {
				return err
			}
			h.Context, h.Kind = "COM", "ORDER_CONTACT"
			for i, f := range flags {
				if f != nil && *f {
					h.Matched = append(h.Matched, []string{"name", "phone", "mobile", "email"}[i])
				}
			}
			out = append(out, h)
		}
		return rows.Err()
	})
	return out, classify(err)
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}
