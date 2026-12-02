package application

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	bentorepo "go.idp.xyz/idp-bento-go/repository"
	org "go.idp.xyz/idp-cargo/internal/contexts/org/internal/domain"
)

// The tenant's verified airline ULD data (V2.119): a version proposed by one person and verified or rejected by
// another. Each command is one revision of the airline's data for a ULD type, committed with its command receipt in one
// ORG transaction; the first proposal starts the data at revision 1 (expected revision 0).

const (
	ActionProposeCarrierULDSpec = "ProposeCarrierULDSpec"
	ActionVerifyCarrierULDSpec  = "VerifyCarrierULDSpec"

	ResultCarrierULDSpec = "CarrierULDSpec"
)

// The kinds of command on an airline's ULD data.
const (
	ULDSpecPropose = "PROPOSE"
	ULDSpecVerify  = "VERIFY"
	ULDSpecReject  = "REJECT"
)

// CarrierULDSpecStore keeps an airline's ULD data. Load locks the data's row (none yet: nil, 0) until the transaction
// ends; Save writes what is new at the next revision.
type CarrierULDSpecStore interface {
	Load(ctx context.Context, tenant org.TenantID, party org.PartyID, uldType string) (*org.CarrierULDSpec, int64, error)
	Read(ctx context.Context, tenant org.TenantID, party org.PartyID, uldType string) (*org.CarrierULDSpec, int64, error)
	List(ctx context.Context, tenant org.TenantID, party org.PartyID) ([]*org.CarrierULDSpec, []int64, error)
	Save(ctx context.Context, s *org.CarrierULDSpec, expected int64) (int64, error)
}

// CarrierULDSpecCommand is a proposal, a verification or a rejection as asked.
type CarrierULDSpecCommand struct {
	CommandID        string
	Scope            Scope
	Kind             string
	PartyID          org.PartyID
	ULDType          string
	ExpectedRevision int64
	Figures          []org.ULDFigure // PROPOSE
	EvidenceRef      string          // PROPOSE
	Note             string          // PROPOSE
	Version          int             // VERIFY, REJECT
	Reason           string          // REJECT
}

// CarrierULDSpecs runs the commands and queries of the airline ULD data.
type CarrierULDSpecs struct {
	Tx       TxRunner
	Store    CarrierULDSpecStore
	Parties  PartyReader
	Auth     PartyAuthorization
	Receipts Receipts
	Clock    Clock
}

// Handle runs a command. The same command again answers its receipt; another command under the same id is refused.
func (h CarrierULDSpecs) Handle(ctx context.Context, c CarrierULDSpecCommand) (Receipt, error) {
	if err := ctx.Err(); err != nil {
		return Receipt{}, err
	}
	if h.Tx == nil || h.Store == nil || h.Parties == nil || h.Auth == nil || h.Receipts == nil || h.Clock == nil {
		return Receipt{}, ErrMissingDependency
	}
	if c.Scope.TenantID == "" || strings.TrimSpace(c.Scope.ActorID) == "" || c.CommandID == "" {
		return Receipt{}, ErrUnauthenticated
	}
	if scoped, ok := h.Tx.(interface{ TenantScope() string }); ok && scoped.TenantScope() != string(c.Scope.TenantID) {
		return Receipt{}, ErrUnauthorized
	}
	action := ActionVerifyCarrierULDSpec
	switch {
	case c.Kind == ULDSpecPropose:
		action = ActionProposeCarrierULDSpec
	case c.Kind != ULDSpecVerify && c.Kind != ULDSpecReject:
		return Receipt{}, fmt.Errorf("%w: kind %q", ErrInvalidCommand, c.Kind)
	}
	if c.PartyID == "" || c.ExpectedRevision < 0 {
		return Receipt{}, fmt.Errorf("%w: party %q, expected revision %d", ErrInvalidCommand, c.PartyID, c.ExpectedRevision)
	}
	if err := h.Auth.RequirePartyAction(ctx, c.Scope, action, c.PartyID); err != nil {
		return Receipt{}, fmt.Errorf("%w: %v", ErrUnauthorized, err)
	}
	hash, err := requestHash(c)
	if err != nil {
		return Receipt{}, err
	}
	var result Receipt
	err = h.Tx.WithinTransaction(ctx, func(txCtx context.Context) error {
		previous, found, err := h.Receipts.Find(txCtx, c.Scope.TenantID, c.CommandID)
		if err != nil {
			return err
		}
		if found {
			if previous.RequestHash != hash {
				return ErrIdempotencyConflict
			}
			result = previous
			return nil
		}
		spec, revision, err := h.Store.Load(txCtx, c.Scope.TenantID, c.PartyID, c.ULDType)
		if err != nil {
			return err
		}
		if revision != c.ExpectedRevision {
			return fmt.Errorf("%w: the ULD data of %s for %s is at revision %d, not %d", org.ErrConflict, c.ULDType, c.PartyID, revision, c.ExpectedRevision)
		}
		now := h.Clock.Now().UTC().Truncate(time.Microsecond)
		version := c.Version
		// a proposal and a verification are of an airline still (a rejection keeps a version out of force, whatever the party)
		if c.Kind != ULDSpecReject {
			if err := h.airline(txCtx, c.Scope.TenantID, c.PartyID); err != nil {
				return err
			}
		}
		switch c.Kind {
		case ULDSpecPropose:
			if spec == nil {
				if spec, err = org.NewCarrierULDSpec(c.Scope.TenantID, c.PartyID, c.ULDType); err != nil {
					return err
				}
			}
			if version, err = spec.Propose(c.Figures, c.EvidenceRef, c.Note, c.Scope.ActorID, now); err != nil {
				return err
			}
		case ULDSpecVerify, ULDSpecReject:
			if spec == nil {
				return fmt.Errorf("%w: no ULD data of %s for %s", bentorepo.ErrNotFound, c.ULDType, c.PartyID)
			}
			if c.Kind == ULDSpecVerify {
				err = spec.Verify(c.Version, c.Scope.ActorID, now)
			} else {
				err = spec.Reject(c.Version, c.Reason, c.Scope.ActorID, now)
			}
			if err != nil {
				return err
			}
		}
		newRevision, err := h.Store.Save(txCtx, spec, revision)
		if err != nil {
			return err
		}
		result = Receipt{CommandID: c.CommandID, ResultType: ResultCarrierULDSpec, PartyID: c.PartyID, NewRevision: newRevision, EntryID: c.ULDType,
			EntryVersion: int64(version), RequestHash: hash}
		return h.Receipts.Save(txCtx, c.Scope.TenantID, result)
	})
	if err != nil {
		return Receipt{}, err
	}
	return result, nil
}

// airline checks that the party is an active airline with its IATA designator.
func (h CarrierULDSpecs) airline(ctx context.Context, tenant org.TenantID, id org.PartyID) error {
	party, _, err := h.Parties.Read(ctx, tenant, id)
	if errors.Is(err, bentorepo.ErrNotFound) {
		return fmt.Errorf("%w: party %s", org.ErrNotAnAirline, id)
	}
	if err != nil {
		return err
	}
	if designator, ok := party.Identifier(org.IdentifierIATAAirline, "ZZ"); party.Status() != org.PartyActive || !ok || designator.None {
		return fmt.Errorf("%w: party %s is %s", org.ErrNotAnAirline, id, party.Status())
	}
	return nil
}

// Get reads an airline's data for a ULD type.
func (h CarrierULDSpecs) Get(ctx context.Context, tenant org.TenantID, party org.PartyID, uldType string) (*org.CarrierULDSpec, int64, error) {
	if h.Tx == nil || h.Store == nil {
		return nil, 0, ErrMissingDependency
	}
	var spec *org.CarrierULDSpec
	var revision int64
	err := h.Tx.WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		spec, revision, err = h.Store.Read(txCtx, tenant, party, uldType)
		return err
	})
	if err == nil && spec == nil {
		err = fmt.Errorf("%w: no ULD data of %s for %s", bentorepo.ErrNotFound, uldType, party)
	}
	return spec, revision, err
}

// List reads an airline's data for every ULD type it has some for; a party that is not the tenant's is not found.
func (h CarrierULDSpecs) List(ctx context.Context, tenant org.TenantID, party org.PartyID) ([]*org.CarrierULDSpec, []int64, error) {
	if h.Tx == nil || h.Store == nil || h.Parties == nil {
		return nil, nil, ErrMissingDependency
	}
	var specs []*org.CarrierULDSpec
	var revisions []int64
	err := h.Tx.WithinTransaction(ctx, func(txCtx context.Context) (err error) {
		if specs, revisions, err = h.Store.List(txCtx, tenant, party); err != nil || len(specs) > 0 {
			return err
		}
		_, _, err = h.Parties.Read(txCtx, tenant, party)
		return err
	})
	return specs, revisions, err
}
