package sea

import (
	"context"
	"fmt"

	"go.idp.xyz/idp-cargo/internal/contexts/sea/api"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
	"go.idp.xyz/idp-cargo/internal/kernel"
)

// FindPersonalData answers where a person signed VGM assertions, by the names a personal data request gives (V2.172;
// 验收标准_阶段10 二 1): each container visit and the versions signed, each logged as a read for the person's own
// request (cargo_sea.find_vgm_signatories); where, never the name.
func (m *Module) FindPersonalData(ctx context.Context, q api.FindPersonalData) ([]kernel.PersonalDataHit, error) {
	if err := m.auth.AuthorizeSeaAction(ctx, q.TenantID, q.ActorID, api.ActionFindPersonalData, ""); err != nil {
		return nil, fmt.Errorf("%w: %v", api.ErrUnauthorized, err)
	}
	out := []kernel.PersonalDataHit{}
	names := q.Values.Names
	if len(names) == 0 {
		return out, nil
	}
	if len(names) > 20 {
		names = names[:20]
	}
	byVisit := map[string]int{}
	err := bento.TenantTransactor{DB: m.db, Tenant: q.TenantID}.WithinTransaction(ctx, func(txCtx context.Context) error {
		e, err := m.db.RequireExecutor(txCtx)
		if err != nil {
			return err
		}
		rows, err := e.Query(txCtx, `SELECT found_visit, found_version FROM cargo_sea.find_vgm_signatories($1, $2)`, names, q.ActorID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var visit string
			var version int64
			if err = rows.Scan(&visit, &version); err != nil {
				return err
			}
			i, ok := byVisit[visit]
			if !ok {
				i = len(out)
				byVisit[visit] = i
				out = append(out, kernel.PersonalDataHit{Context: "SEA", Kind: "VGM_SIGNATORY", Subject: visit, Matched: []string{"name"}})
			}
			out[i].Versions = append(out[i].Versions, version)
		}
		return rows.Err()
	})
	return out, classify(err)
}
