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
	tag, err := q.Exec(ctx, `DELETE FROM cargo_sea.vgm_signatory_access WHERE tenant_id=$1 AND access_id IN (SELECT access_id FROM cargo_sea.vgm_signatory_access
      WHERE tenant_id=$1 AND recorded_at < now() - interval '3 years' ORDER BY recorded_at LIMIT $2)`, string(tenant), limit)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}
