package api

import (
	"context"
	"time"
)

// The tenant's verified airline ULD data (V2.119, stage 5): for an airline party and an IATA ULD type, versions of the
// figures the airline's own document gives, each proposed by one person and verified or rejected by another. The figures
// in force are the latest verified version's. Figures and scopes use the reference data's names: MAX_GROSS_KG for ANY,
// MAIN_DECK or LOWER_DECK; TARE_KG for ANY; VOLUME_CM3 and HEIGHT_MM for ANY or CONTOUR_<code>. TenantID and ActorID
// must come from a verified principal.

// ULDFigure is one figure of a version, for a scope.
type ULDFigure struct {
	Figure string
	Scope  string
	Value  int64
}

// ProposeCarrierULDSpec proposes a version of an airline's figures for a ULD type, read on its document. The first
// proposal for the type is made at expected revision 0; a proposal waits while another version waits for its decision.
type ProposeCarrierULDSpec struct {
	CommandID        string
	TenantID         string
	ActorID          string
	PartyID          string
	ULDType          string
	ExpectedRevision int64
	Figures          []ULDFigure
	EvidenceRef      string
	Note             string
}

// VerifyCarrierULDSpec puts the version waiting into force; whoever proposed it does not verify it.
type VerifyCarrierULDSpec struct {
	CommandID        string
	TenantID         string
	ActorID          string
	PartyID          string
	ULDType          string
	ExpectedRevision int64
	Version          int
}

// RejectCarrierULDSpec keeps the version waiting out of force, with a reason; whoever proposed it does not reject it.
type RejectCarrierULDSpec struct {
	CommandID        string
	TenantID         string
	ActorID          string
	PartyID          string
	ULDType          string
	ExpectedRevision int64
	Version          int
	Reason           string
}

// CarrierULDSpecReceipt is what a command did: the data's revision and the version it proposed or decided.
type CarrierULDSpecReceipt struct {
	CommandID   string
	PartyID     string
	ULDType     string
	Version     int
	NewRevision int64
}

// GetCarrierULDSpec reads an airline's data for a ULD type.
type GetCarrierULDSpec struct {
	TenantID string
	ActorID  string
	PartyID  string
	ULDType  string
}

// ListCarrierULDSpecs reads an airline's data for every ULD type it has some for.
type ListCarrierULDSpecs struct {
	TenantID string
	ActorID  string
	PartyID  string
}

// ULDSpecVersion is a version as recorded, with its decision once made (Decision VERIFIED or REJECTED, empty while it
// waits).
type ULDSpecVersion struct {
	Version     int
	Figures     []ULDFigure
	EvidenceRef string
	Note        string
	ProposedBy  string
	ProposedAt  time.Time
	Decision    string
	DecidedBy   string
	DecidedAt   *time.Time
	Reason      string
}

// CarrierULDSpec is an airline's data for a ULD type: every version, the one in force (0: none verified) and the one
// waiting (0: none).
type CarrierULDSpec struct {
	PartyID   string
	ULDType   string
	Revision  int64
	InForce   int
	Pending   int
	Versions  []ULDSpecVersion
	Effective []ULDFigure // the figures in force
}

type CarrierULDSpecCommands interface {
	ProposeCarrierULDSpec(ctx context.Context, cmd ProposeCarrierULDSpec) (CarrierULDSpecReceipt, error)
	VerifyCarrierULDSpec(ctx context.Context, cmd VerifyCarrierULDSpec) (CarrierULDSpecReceipt, error)
	RejectCarrierULDSpec(ctx context.Context, cmd RejectCarrierULDSpec) (CarrierULDSpecReceipt, error)
}

type CarrierULDSpecQueries interface {
	GetCarrierULDSpec(ctx context.Context, q GetCarrierULDSpec) (CarrierULDSpec, error)
	ListCarrierULDSpecs(ctx context.Context, q ListCarrierULDSpecs) ([]CarrierULDSpec, error)
}

// The actions ORG authorizes on the airline ULD data; a rejection is a decision as a verification is.
const (
	ActionProposeCarrierULDSpec = "ProposeCarrierULDSpec"
	ActionVerifyCarrierULDSpec  = "VerifyCarrierULDSpec"
)
