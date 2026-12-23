package postgres

import (
	"context"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	sea "go.idp.xyz/idp-cargo/internal/contexts/sea/internal/domain"
)

// SignatoryAccessLog is the log of the reads of VGM signatories.
type SignatoryAccessLog struct{ DB *bentopg.DB }

// Purge deletes at most limit reads of VGM signatories recorded three years ago or more, on the database's clock, the
// oldest first (V2.160; the database refuses a younger one), in the caller's transaction.
func (l SignatoryAccessLog) Purge(ctx context.Context, tenant sea.TenantID, limit int) (int, error) {
	q, err := l.DB.RequireExecutor(ctx)
	if err != nil {
		return 0, err
	}
	// through the function (V2.172 五之一): the application has no SELECT nor DELETE on the log; tenant is the transaction's
	_ = tenant
	var n int
	err = q.QueryRow(ctx, `SELECT cargo_sea.purge_vgm_signatory_access($1)`, limit).Scan(&n)
	return n, err
}
