package com

import (
	"context"

	"go.idp.xyz/idp-cargo/internal/contexts/com/api"
	"go.idp.xyz/idp-cargo/internal/contexts/com/internal/adapters/postgres"
	"go.idp.xyz/idp-cargo/internal/contexts/com/internal/application"
	"go.idp.xyz/idp-cargo/internal/contexts/com/internal/domain"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
)

// PurgeContactAccessLog is the platform's (V2.160): at most Limit (500) reads logged three years ago or more, in one transaction.
func (m *Module) PurgeContactAccessLog(ctx context.Context, q api.PurgeAccessLog) (int, error) {
	if q.TenantID == "" {
		return 0, classify(application.ErrUnauthenticated)
	}
	limit := q.Limit
	if limit <= 0 || limit > 500 {
		limit = 500
	}
	var n int
	err := (bento.TenantTransactor{DB: m.db, Tenant: q.TenantID}).WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		n, err = postgres.ContactAccessLog{DB: m.db}.Purge(txCtx, domain.TenantID(q.TenantID), limit)
		return err
	})
	if err != nil {
		return 0, classify(err)
	}
	return n, nil
}
