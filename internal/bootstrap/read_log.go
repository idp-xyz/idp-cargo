package bootstrap

import (
	"context"
	"crypto/rand"
	"encoding/hex"

	bentopg "go.idp.xyz/idp-bento-go/postgres"
	"go.idp.xyz/idp-cargo/internal/foundation/bento"
)

// The log of large reads (V2.168; 验收标准_阶段9_试点前.md 三 3): a read of 100 items or more, who read it, which route and
// how many, in the platform's read log, kept three years and purged with the personal data.

// largeRead is how many items make a read the log keeps.
const largeRead = 100

// ReadLog is the platform's read log.
type ReadLog struct{ DB *bentopg.DB }

// Record logs a large read; the database stamps the time.
func (l ReadLog) Record(ctx context.Context, tenant, actor, route string, items int) error {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return err
	}
	return bento.TenantTransactor{DB: l.DB, Tenant: tenant}.WithinTransaction(ctx, func(txCtx context.Context) error {
		e, err := l.DB.RequireExecutor(txCtx)
		if err != nil {
			return err
		}
		_, err = e.Exec(txCtx, `INSERT INTO cargo_platform.read_log (tenant_id,read_id,actor_id,route,item_count,read_at) VALUES ($1,$2,$3,$4,$5,now())`,
			tenant, "RL-"+hex.EncodeToString(b), actor, route, items)
		return err
	})
}

// Purge deletes a batch of the tenant's reads logged more than three years ago, answering how many.
func (l ReadLog) Purge(ctx context.Context, tenant string, limit int) (int, error) {
	var n int
	err := bento.TenantTransactor{DB: l.DB, Tenant: tenant}.WithinTransaction(ctx, func(txCtx context.Context) error {
		e, err := l.DB.RequireExecutor(txCtx)
		if err != nil {
			return err
		}
		tag, err := e.Exec(txCtx, `DELETE FROM cargo_platform.read_log WHERE tenant_id=$1 AND read_id IN (SELECT read_id FROM cargo_platform.read_log
          WHERE tenant_id=$1 AND read_at < now() - interval '3 years' ORDER BY read_at LIMIT $2)`, tenant, limit)
		n = int(tag.RowsAffected())
		return err
	})
	return n, err
}
