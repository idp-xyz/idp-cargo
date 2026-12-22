// Package api is the contract of CUS (customs coordination, V0.1 since V2.148): a legal entity's filing capability and
// a shipment's customs case. N1 coordinates at L1 at most (design 25 OD-1): CUS prepares data for licensed filers and
// records what they relay; it never files in the tenant's own name. Code outside CUS uses this package only.
package api

import (
	"context"
	"errors"
	"time"
)

var (
	ErrUnauthenticated     = errors.New("cus: unauthenticated")
	ErrUnauthorized        = errors.New("cus: unauthorized")
	ErrNotFound            = errors.New("cus: not found")
	ErrConflict            = errors.New("cus: conflict")
	ErrIdempotencyConflict = errors.New("cus: command id reused with a different payload")
	ErrRejected            = errors.New("cus: rejected")
)

// Filing kinds, capability levels and statuses (design 25 FilingCapability).
const (
	KindExportDeclaration = "EXPORT_DECLARATION" // 出口货物报关单
	KindHouseManifest     = "HOUSE_MANIFEST"     // 分提(运)单 data in the pre-manifest

	LevelL0 = "L0" // the customer (or a broker it chose) files, and gives us its evidence
	LevelL1 = "L1" // we prepare the data and hand it to a licensed filer the capability lists
	LevelL2 = "L2" // filing in the tenant's own name: not offered in N1

	CapabilityActive    = "ACTIVE"
	CapabilitySuspended = "SUSPENDED"
)

// Who files a case's export declaration, and a case's statuses.
const (
	FilerExporter = "EXPORTER" // the customer, at L0
	FilerBroker   = "BROKER"   // a broker we arrange, at L1

	CaseOpen       = "OPEN"
	CaseInProgress = "IN_PROGRESS" // its broker's entrustment is recorded
	CaseCancelled  = "CANCELLED"
)

// Entrustment methods and supporting document types.
const (
	EntrustmentElectronic = "ELECTRONIC" // through the single window (电子委托)
	EntrustmentPaper      = "PAPER"      // a signed entrustment agreement

	DocCommercialInvoice = "COMMERCIAL_INVOICE"
	DocPackingList       = "PACKING_LIST"
	DocSalesContract     = "SALES_CONTRACT"
	DocExportLicence     = "EXPORT_LICENCE"
	DocCertificate       = "CERTIFICATE"
	DocOther             = "OTHER"
)

// The customs identifiers of an exporter (ORG), the ORG role of a broker, and the export customs arrangements of an
// order (COM, the owner's thirty-third decision 1).
const (
	IdentifierCNUSCC    = "CN_USCC"
	IdentifierCNCustoms = "CN_CUSTOMS"
	RoleCustomsBroker   = "CUSTOMS_BROKER"
	// RoleManifestTransmitter is the ORG role a house manifest capability's L1 parties hold (V2.152, the thirty-fourth
	// decision 1); an export declaration capability's hold RoleCustomsBroker.
	RoleManifestTransmitter = "MANIFEST_TRANSMITTER"

	ArrangementBroker   = "BROKER"
	ArrangementExporter = "EXPORTER"
	ArrangementNone     = "NONE"
)

// Actions an Authorizer decides on: "cus:<Action>". ManageFilingCapability is granted by name only.
const (
	ActionManageFilingCapability = "ManageFilingCapability"
	ActionOpenCustomsCase        = "OpenCustomsCase"
	ActionRecordEntrustment      = "RecordEntrustment"
	ActionAddSupportingDocument  = "AddSupportingDocument"
	ActionCancelCustomsCase      = "CancelCustomsCase"
)

// CapabilityBroker is a broker an L1 capability lists: an ORG party in the CUSTOMS_BROKER role for the legal entity,
// whose customs code (CN_CUSTOMS) CUS reads from ORG and freezes; the evidence of its registration as a customs broker
// (报关企业备案) and its validity, open-ended when ValidUntil is zero.
type CapabilityBroker struct {
	PartyID        string
	CustomsCode    string `json:",omitzero"` // answered; not given
	ValidFrom      time.Time
	ValidUntil     time.Time `json:",omitzero"`
	EvidenceRef    string
	EvidenceSHA256 string `json:",omitzero"`
	InForce        bool   `json:",omitzero"` // answered: at the instant asked
}

// RecordFilingCapability records the next version of a legal entity's capability for a kind of filing: L0, or L1
// with the brokers it lists. It is in force from the time CUS records it, never backdated; a version after the first
// states its reason. L2 is refused (N1). TenantID and ActorID must come from a verified principal.
type RecordFilingCapability struct {
	CommandID     string
	TenantID      string
	ActorID       string
	LegalEntityID string
	FilingKind    string
	Level         string
	Brokers       []CapabilityBroker
	Reason        string
}

// SuspendFilingCapability records a version that suspends the capability in force (a registration suspended, a broker's
// credit downgraded): the level in force is L0 until a new version is recorded.
type SuspendFilingCapability struct {
	CommandID     string
	TenantID      string
	ActorID       string
	LegalEntityID string
	FilingKind    string
	Reason        string
}

// OpenCustomsCase opens the customs case of a shipment (OD-7), at most one not cancelled. Filer, BrokerPartyID and
// ExporterPartyID may be left empty to take them from the shipment's orders: their export customs arrangement (BROKER
// or EXPORTER; NONE is refused), the broker they name and their shipper. Given, they must agree with what the orders
// record. The exporter must hold a unified social credit code or a customs code in ORG; a broker must be listed by the
// export declaration capability in force at OccurredAt, which the case freezes with the broker's customs code.
type OpenCustomsCase struct {
	CommandID       string
	TenantID        string
	ActorID         string
	CaseID          string
	ShipmentID      string
	Filer           string
	BrokerPartyID   string
	ExporterPartyID string
	OccurredAt      time.Time
}

// RecordEntrustment records the exporter's entrustment of the case's broker (a version after the first states its
// reason); the case moves to IN_PROGRESS. A case the exporter files has none.
type RecordEntrustment struct {
	CommandID        string
	TenantID         string
	ActorID          string
	CaseID           string
	ExpectedRevision int64
	Method           string
	Reference        string
	EvidenceSHA256   string
	ValidFrom        time.Time
	ValidUntil       time.Time
	Reason           string
	OccurredAt       time.Time
}

// AddSupportingDocument records a supporting document of the case, or the next version of one (DocumentID), which
// states its reason: what it is, its number, issue date and authority, and where the file is kept with its digest.
type AddSupportingDocument struct {
	CommandID        string
	TenantID         string
	ActorID          string
	CaseID           string
	ExpectedRevision int64
	DocumentID       string
	DocumentType     string
	Reference        string
	IssuedOn         string // a date, 2006-01-02; empty when the document has none
	IssuingAuthority string
	EvidenceRef      string
	EvidenceSHA256   string
	Reason           string
	OccurredAt       time.Time
}

// CancelCustomsCase cancels a case that is open or in progress, with its reason.
type CancelCustomsCase struct {
	CommandID        string
	TenantID         string
	ActorID          string
	CaseID           string
	ExpectedRevision int64
	Reason           string
	OccurredAt       time.Time
}

// Receipt is a committed command's result: the capability version written, or the case and its revision.
type Receipt struct {
	CommandID     string
	LegalEntityID string `json:",omitzero"`
	FilingKind    string `json:",omitzero"`
	Version       int    `json:",omitzero"`
	CaseID        string `json:",omitzero"`
	NewRevision   int64  `json:",omitzero"`
}

// Commands is CUS's entry point. Errors: ErrRejected for a rule broken (with a CUS_ code where one applies),
// ErrConflict for a stale revision or a shipment that has a case, ErrNotFound for an unknown case, shipment or order.
type Commands interface {
	RecordFilingCapability(ctx context.Context, cmd RecordFilingCapability) (Receipt, error)
	SuspendFilingCapability(ctx context.Context, cmd SuspendFilingCapability) (Receipt, error)
	OpenCustomsCase(ctx context.Context, cmd OpenCustomsCase) (Receipt, error)
	RecordEntrustment(ctx context.Context, cmd RecordEntrustment) (Receipt, error)
	AddSupportingDocument(ctx context.Context, cmd AddSupportingDocument) (Receipt, error)
	CancelCustomsCase(ctx context.Context, cmd CancelCustomsCase) (Receipt, error)
}

// GetFilingCapability asks for the capability of a legal entity and kind in force at At (now when zero): the version
// recorded last at or before it, and the level it gives then. A version that is suspended, or an L1 version none of
// whose brokers is valid then, gives L0; so does no version at all (Version 0), fail closed.
type GetFilingCapability struct {
	TenantID      string
	LegalEntityID string
	FilingKind    string
	At            time.Time
}

// FilingCapability is a capability version as GetFilingCapability answers it at an instant.
type FilingCapability struct {
	LegalEntityID string
	FilingKind    string
	At            time.Time
	LevelInForce  string
	Version       int
	Status        string `json:",omitzero"`
	Level         string `json:",omitzero"`
	Brokers       []CapabilityBroker
	Reason        string    `json:",omitzero"`
	RecordedBy    string    `json:",omitzero"`
	RecordedAt    time.Time `json:",omitzero"`
}

// ListFilingCapabilityVersions asks for every version of a capability, oldest first.
type ListFilingCapabilityVersions struct {
	TenantID      string
	LegalEntityID string
	FilingKind    string
}

// GetCustomsCase asks for a case; FindCustomsCaseOfShipment for the case of a shipment that is not cancelled.
type GetCustomsCase struct {
	TenantID string
	CaseID   string
}

type FindCustomsCaseOfShipment struct {
	TenantID   string
	ShipmentID string
}

// ListCustomsCasesOfShipments asks which of the shipments (at most 100) have a case that is not cancelled.
type ListCustomsCasesOfShipments struct {
	TenantID    string
	ShipmentIDs []string
}

// CaseOfShipment is a row of ListCustomsCasesOfShipments.
type CaseOfShipment struct {
	ShipmentID string
	CaseID     string
	Status     string // the stored status (OPEN, IN_PROGRESS): RELEASED and CLEARED are GetCustomsCase's, from the receipts
}

// Exporter is the exporter (境内发货人) a case froze: the ORG party, its revision, and the identifier the declaration
// will carry (the unified social credit code, else the customs code).
type Exporter struct {
	PartyID        string
	PartyRevision  int64
	IdentifierType string
	Identifier     string
}

// Entrustment is a version of a case's entrustment.
type Entrustment struct {
	Version        int
	Method         string
	Reference      string
	EvidenceSHA256 string `json:",omitzero"`
	ValidFrom      time.Time
	ValidUntil     time.Time `json:",omitzero"`
	Reason         string    `json:",omitzero"`
	RecordedBy     string
	RecordedAt     time.Time
}

// SupportingDocument is a version of a supporting document.
type SupportingDocument struct {
	DocumentID       string
	Version          int
	DocumentType     string
	Reference        string
	IssuedOn         string `json:",omitzero"`
	IssuingAuthority string `json:",omitzero"`
	EvidenceRef      string
	EvidenceSHA256   string `json:",omitzero"`
	Reason           string `json:",omitzero"`
	RecordedBy       string
	RecordedAt       time.Time
}

// CustomsCase is a case as GetCustomsCase answers it: what it froze, its entrustments and documents (every version,
// oldest first), its status.
type CustomsCase struct {
	CaseID   string
	Revision int64
	// Status is OPEN, IN_PROGRESS or CANCELLED, or what its receipts make it (V2.150): RELEASED when every declaration
	// (an exporter's case: the case itself) is released and none held, CLEARED when every one is cleared.
	Status            string
	Held              bool `json:",omitzero"` // a declaration held (an inspection or a hold not lifted)
	ShipmentID        string
	LegalEntityID     string
	OrderIDs          []string
	Exporter          Exporter
	Filer             string
	Level             string
	CapabilityVersion int    `json:",omitzero"`
	BrokerPartyID     string `json:",omitzero"`
	BrokerCustomsCode string `json:",omitzero"`
	Entrustments      []Entrustment
	Documents         []SupportingDocument
	OpenedBy          string
	OpenedAt          time.Time
	CancelReason      string    `json:",omitzero"`
	CancelledBy       string    `json:",omitzero"`
	CancelledAt       time.Time `json:",omitzero"`
}

// Queries is CUS's read side.
type Queries interface {
	GetFilingCapability(ctx context.Context, q GetFilingCapability) (FilingCapability, error)
	ListFilingCapabilityVersions(ctx context.Context, q ListFilingCapabilityVersions) ([]FilingCapability, error)
	GetCustomsCase(ctx context.Context, q GetCustomsCase) (CustomsCase, error)
	FindCustomsCaseOfShipment(ctx context.Context, q FindCustomsCaseOfShipment) (CustomsCase, error)
	ListCustomsCasesOfShipments(ctx context.Context, q ListCustomsCasesOfShipments) ([]CaseOfShipment, error)
}

// Authorizer decides whether an actor may run a CUS command on a subject (a case, or a legal entity's capability).
type Authorizer interface {
	AuthorizeCustomsAction(ctx context.Context, tenant, actor, action, subject string) error
}

// ShipmentFacts is what FUL holds of a shipment: its legal entity, its status and the orders of the obligations it plans.
type ShipmentFacts struct {
	ShipmentID    string
	LegalEntityID string
	Cancelled     bool
	OrderIDs      []string
}

// OrderFacts is what COM holds of an order: its export customs arrangement ("" while it records none) and the broker it
// names, and its shipper's ORG party ("" when none).
type OrderFacts struct {
	OrderID        string
	Arrangement    string
	BrokerPartyID  string
	ShipperPartyID string
}

// PartyFacts is what ORG holds of a party: its revision, whether it is active, and its identifiers by type.
type PartyFacts struct {
	PartyID     string
	Revision    int64
	Active      bool
	Identifiers map[string]string
}

// Sources is what the other contexts hold, which the platform reads for CUS (CUS imports no other context). Each
// answers ErrNotFound for what does not exist.
type Sources interface {
	Shipment(ctx context.Context, tenant, shipmentID string) (ShipmentFacts, error)
	Order(ctx context.Context, tenant, orderID string) (OrderFacts, error)
	Party(ctx context.Context, tenant, partyID string) (PartyFacts, error)
	// HoldsRole reports whether ORG has the party in the role for the legal entity at the instant.
	HoldsRole(ctx context.Context, tenant, partyID, role, legalEntityID string, at time.Time) (bool, error)
	// LegalEntity reports whether ORG knows the legal entity as the tenant's own, verified.
	LegalEntity(ctx context.Context, tenant, legalEntityID string) (bool, error)
}
