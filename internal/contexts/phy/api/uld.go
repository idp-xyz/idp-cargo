package api

import "context"

// ULDLimitSource answers the limits a ULD load unit of an air consolidation is planned under (V2.121): the reference
// data's figures of the type in the current equipment edition, the booking's per-ULD limits of the consolidation's
// capacity in force (the entry of the type, and of the deck and contour asked for when given) and the tenant's verified
// data of that booking's airline. PHY may depend on neither BOOK nor ORG; the composition root answers it. A type the
// reference data does not know, and several entries the deck and contour do not tell apart, are refused (ErrRejected).
type ULDLimitSource interface {
	ResolveULDLimits(ctx context.Context, q ResolveULDLimits) (PlannedULD, error)
}

// ResolveULDLimits asks for a ULD's limits.
type ResolveULDLimits struct {
	TenantID        string
	ConsolidationID string
	ULDType         string
	Deck            string
	Contour         string
}
