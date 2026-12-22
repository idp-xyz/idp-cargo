package api

import "context"

// PurgeAccessLog is the platform's three-year purge (V2.160; 验收标准_阶段8 八; not a route): at most Limit (500) reads of
// personal data logged three years ago or more, on the database's clock.
type PurgeAccessLog struct {
	TenantID string
	Limit    int
}

// SignatoryAccessPurge is SEA's part of the purge (V2.160): the reads of VGM signatories logged.
type SignatoryAccessPurge interface {
	PurgeSignatoryAccessLog(ctx context.Context, q PurgeAccessLog) (int, error)
}
