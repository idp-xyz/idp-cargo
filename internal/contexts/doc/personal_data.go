package doc

import (
	"context"
	"fmt"

	"go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// FindPersonalData answers the dispatches whose contacts name one of the contact keys a personal data request found
// (V2.172; 验收标准_阶段10 二 1): the dispatch and the keys; a dispatch whose contacts were purged after three years is
// not found.
func (m *Module) FindPersonalData(ctx context.Context, q api.FindPersonalData) ([]kernel.PersonalDataHit, error) {
	if err := m.auth.AuthorizeDocAction(ctx, q.TenantID, q.ActorID, api.ActionFindPersonalData, ""); err != nil {
		return nil, fmt.Errorf("%w: %v", api.ErrUnauthorized, err)
	}
	out := []kernel.PersonalDataHit{}
	keys := q.ContactKeys
	if len(keys) == 0 {
		return out, nil
	}
	err := bento.TenantTransactor{DB: m.db, Tenant: q.TenantID}.WithinTransaction(ctx, func(txCtx context.Context) error {
		e, err := m.db.RequireExecutor(txCtx)
		if err != nil {
			return err
		}
		rows, err := e.Query(txCtx, `SELECT dispatch_id, array_agg(DISTINCT contact_key ORDER BY contact_key) FROM cargo_doc.dispatch_contact
          WHERE tenant_id=$1 AND contact_key = ANY($2) GROUP BY dispatch_id ORDER BY dispatch_id LIMIT $3`, q.TenantID, keys, kernel.PersonalDataLimit+1)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var h kernel.PersonalDataHit
			if err = rows.Scan(&h.Subject, &h.Keys); err != nil {
				return err
			}
			h.Context, h.Kind, h.Matched = "DOC", "DISPATCH_CONTACT", []string{"contact"} // the dispatch named a contact found
			out = append(out, h)
		}
		return rows.Err()
	})
	return out, classify(err)
}
