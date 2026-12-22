package api

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// ApproveRole asks ORG to approve a partner role for a business party. TenantID and ActorID must come
// from a verified principal, never from a request body.
type ApproveRole struct {
	CommandID        string
	TenantID         string
	ActorID          string
	LegalEntityID    string
	PartyID          string
	ExpectedRevision int64
	RoleCode         string
	ValidFrom        time.Time
	ValidUntil       time.Time // zero means open-ended
	EvidenceRef      string
	OccurredAt       time.Time
}

// Receipt confirms a committed command. Replaying the same command returns the same receipt.
type Receipt struct {
	CommandID   string
	PartyID     string
	NewRevision int64
}

// Commands is ORG's command entry point.
type Commands interface {
	ApproveRole(ctx context.Context, cmd ApproveRole) (Receipt, error)
}

// Authorizer decides whether a verified actor may approve a role, or perform a party action: one of the
// address book commands or reading a party's contacts (the Action constants). The identity and policy layer
// supplies it.
type Authorizer interface {
	AuthorizeRoleApproval(ctx context.Context, tenantID, actorID, partyID, roleCode string) error
	AuthorizePartyAction(ctx context.Context, tenantID, actorID, action, partyID string) error
}

// Error kinds returned by Commands and Queries, wrapped around the original cause. Transports map
// these, not the causes, to their status codes.
var (
	ErrUnauthenticated     = errors.New("org: unauthenticated")
	ErrUnauthorized        = errors.New("org: unauthorized")
	ErrNotFound            = errors.New("org: not found")
	ErrConflict            = errors.New("org: revision conflict")
	ErrIdempotencyConflict = errors.New("org: command id reused with a different payload")
	ErrRejected            = errors.New("org: rejected by business rules")
)

// The register's refusals the platform tells apart (V2.159): an outcome of a dispatch that reserved nothing, and the
// release of a dispatch recorded SENT or UNKNOWN. Both are ErrRejected.
var (
	ErrDispatchNotReserved = fmt.Errorf("%w: ORG_DISPATCH_NOT_RESERVED", ErrRejected)
	ErrDispatchTransferred = fmt.Errorf("%w: ORG_DISPATCH_TRANSFERRED", ErrRejected)
	// ErrReservationReleased: SENT or UNKNOWN of a dispatch whose reservation was released (七之二 1)
	ErrReservationReleased = fmt.Errorf("%w: ORG_RESERVATION_RELEASED", ErrRejected)
)
