package api

import (
	"context"
	"time"
)

// Declaration statuses, version statuses, hand-over statuses and outcomes (V2.149, design 25 ExportDeclaration and
// FilingSubmission, channel BROKER).
const (
	DeclarationStatusDraft     = "DRAFT"     // the latest version is a draft
	DeclarationStatusPrepared  = "PREPARED"  // the latest version is prepared and no hand-over holds it
	DeclarationStatusSubmitted = "SUBMITTED" // a hand-over holds it with the broker

	VersionDraft      = "DRAFT"
	VersionPrepared   = "PREPARED"
	VersionSuperseded = "SUPERSEDED"

	SubmissionSent         = "SENT"
	SubmissionAcknowledged = "ACKNOWLEDGED" // the broker received it: never customs' acceptance
	SubmissionFailed       = "FAILED"
	SubmissionUnknown      = "UNKNOWN"
	SubmissionBlocked      = "BLOCKED" // refused: the capability did not allow the broker then (FilingBlocked)

	OutcomeAcknowledged = "ACKNOWLEDGED"
	OutcomeFailed       = "FAILED"
	OutcomeUnknown      = "UNKNOWN"
	OutcomeNotReceived  = "NOT_RECEIVED" // of a hand-over with no answer: the broker did not receive it

	ActionDraftExportDeclaration    = "DraftExportDeclaration"
	ActionSaveDeclarationDraft      = "SaveDeclarationDraft"
	ActionPrepareDeclarationVersion = "PrepareDeclarationVersion"
	ActionHandOverDeclaration       = "HandOverDeclaration"
	ActionRecordHandOverOutcome     = "RecordHandOverOutcome"

	// Where a value comes from.
	SourceCase     = "CASE"
	SourceORG      = "ORG"
	SourceCOM      = "COM"
	SourceDOC      = "DOC"
	SourceOperator = "OPERATOR"
	SourceDefault  = "DEFAULT"
)

// GoodsLine is a goods line, from the customer's invoice and packing list: weights in kilograms with up to three
// decimals, the unit price with up to four, the total with up to two, countries as ISO 3166 alpha-2.
type GoodsLine struct {
	LineNo        int `json:",omitzero"` // answered: the lines are numbered in the order given
	HSCode        string
	Name          string
	Elements      string
	Quantity      string
	Unit          string
	LegalQuantity string
	LegalUnit     string
	Packs         int64
	GrossKg       string
	NetKg         string
	UnitPrice     string
	Total         string
	Currency      string
	Origin        string
	Destination   string
	SourceOfGoods string
}

// DeclarationData is what the operator gives: the fields only they know, overrides of fields with a source (empty keeps
// the source's value), and the goods lines. The rest CUS takes from the case, ORG, the order and the house document.
type DeclarationData struct {
	CustomsOfExit        string
	TradeMode            string
	TradeCountry         string
	DestinationCountry   string
	NetKg                string
	Currency             string
	TotalAmount          string
	Freight              string
	Insurance            string
	Marks                string
	ProductionUnitCode   string
	ProductionUnitName   string
	OverseasConsignee    string
	OverseasConsigneeAEO string
	TransactionMode      string
	PackageType          string // when the house document's cargo lines differ, or to correct it
	Lines                []GoodsLine
}

// DraftExportDeclaration starts a declaration of a case in progress (its broker's entrustment recorded): version 1, a
// draft, from the facts and the data.
type DraftExportDeclaration struct {
	CommandID     string
	TenantID      string
	ActorID       string
	CaseID        string
	DeclarationID string
	Data          DeclarationData
	OccurredAt    time.Time
}

// SaveDeclarationDraft saves the draft with the data and the facts read again; when the latest version is prepared and
// no hand-over holds it, it starts the next version, which states its reason.
type SaveDeclarationDraft struct {
	CommandID        string
	TenantID         string
	ActorID          string
	DeclarationID    string
	ExpectedRevision int64
	Data             DeclarationData
	Reason           string
	OccurredAt       time.Time
}

// PrepareDeclarationVersion freezes the draft: refused when the facts changed since it was saved (CUS_SOURCES_CHANGED,
// with what changed) or when it is incomplete (CUS_DECLARATION_INCOMPLETE, with the problems).
type PrepareDeclarationVersion struct {
	CommandID        string
	TenantID         string
	ActorID          string
	DeclarationID    string
	ExpectedRevision int64
	OccurredAt       time.Time
}

// HandOverDeclaration records the latest version, prepared, handed over to the case's broker, with the digest of the
// declaration data PDF. The broker must be one the export declaration capability lists as valid at the hand-over's
// time and now; otherwise the hand-over is refused (CUS_FILING_BLOCKED) and recorded BLOCKED.
type HandOverDeclaration struct {
	CommandID        string
	TenantID         string
	ActorID          string
	DeclarationID    string
	ExpectedRevision int64
	SubmissionID     string
	OccurredAt       time.Time
}

// RecordHandOverOutcome records what became of a hand-over: ACKNOWLEDGED (the broker's receipt, with its evidence),
// FAILED (with evidence and reason), UNKNOWN (no answer), or NOT_RECEIVED (of an UNKNOWN one, with the evidence and
// reason). The revision is the declaration's.
type RecordHandOverOutcome struct {
	CommandID        string
	TenantID         string
	ActorID          string
	SubmissionID     string
	ExpectedRevision int64
	Outcome          string
	EvidenceRef      string
	EvidenceSHA256   string
	Reason           string
	OccurredAt       time.Time
}

// DeclarationReceipt is a declaration command's result.
type DeclarationReceipt struct {
	CommandID     string
	DeclarationID string
	Version       int
	SubmissionID  string `json:",omitzero"`
	NewRevision   int64
}

// Field is a header value with its source.
type Field struct {
	Value  string
	Source string `json:",omitzero"`
}

// DeclarationHeader is a declaration version's header.
type DeclarationHeader struct {
	ExporterCode         Field
	ExporterName         Field
	ProductionUnitCode   Field
	ProductionUnitName   Field
	DeclaringUnitCode    Field
	DeclaringUnitName    Field
	OverseasConsignee    Field
	OverseasConsigneeAEO Field
	CustomsOfExit        Field
	TransportMode        Field
	Conveyance           Field
	Voyage               Field
	BillNumber           Field
	TradeMode            Field
	TradeCountry         Field
	DestinationCountry   Field
	PortOfLoading        Field
	PortOfDischarge      Field
	Packs                Field
	PackageType          Field
	GrossKg              Field
	NetKg                Field
	TransactionMode      Field
	Incoterms            Field
	Currency             Field
	TotalAmount          Field
	Freight              Field
	Insurance            Field
	Marks                Field
}

// SourceDocument is the house document version the DOC values come from.
type SourceDocument struct {
	DocumentID string
	Version    int
	SHA256     string
}

// Change is a difference from the version before: a key (header.<field>.value or .source, line.<n>.<field>,
// document.<field>) and its values.
type Change struct {
	Field string
	From  string
	To    string
}

// DeclarationVersion is a version with its content, and, after the first, what changed from the one before.
type DeclarationVersion struct {
	DeclarationID string
	Version       int
	Status        string
	SHA256        string `json:",omitzero"`
	Reason        string `json:",omitzero"`
	Header        DeclarationHeader
	Lines         []GoodsLine
	Document      SourceDocument
	Changes       []Change
	Problems      []string // a draft's: what keeps it from being prepared now
	DraftedBy     string
	DraftedAt     time.Time
	PreparedBy    string    `json:",omitzero"`
	PreparedAt    time.Time `json:",omitzero"`
}

// HandOverOutcome is an outcome recorded of a hand-over.
type HandOverOutcome struct {
	No             int
	Outcome        string
	EvidenceRef    string `json:",omitzero"`
	EvidenceSHA256 string `json:",omitzero"`
	Reason         string `json:",omitzero"`
	RecordedBy     string
	RecordedAt     time.Time
}

// HandOver is a hand-over of a version to the broker.
type HandOver struct {
	SubmissionID      string
	Version           int
	Channel           string
	BrokerPartyID     string
	BrokerCustomsCode string `json:",omitzero"`
	CapabilityVersion int    `json:",omitzero"`
	Status            string
	PDFSHA256         string `json:"pdf_sha256,omitzero"`
	BlockReason       string `json:",omitzero"`
	SentBy            string
	SentAt            time.Time
	Outcomes          []HandOverOutcome
}

// VersionRow is a version in a declaration's list.
type VersionRow struct {
	Version    int
	Status     string
	SHA256     string `json:",omitzero"`
	Reason     string `json:",omitzero"`
	DraftedBy  string
	DraftedAt  time.Time
	PreparedBy string    `json:",omitzero"`
	PreparedAt time.Time `json:",omitzero"`
}

// ExportDeclaration is a declaration with its versions and hand-overs.
type ExportDeclaration struct {
	DeclarationID string
	Revision      int64
	Status        string
	CaseID        string
	ShipmentID    string
	Versions      []VersionRow
	HandOvers     []HandOver
	// Filing is what the receipts that count make of its last hand-over neither blocked nor failed (V2.150); Status is
	// then that filing's (ACCEPTED, RELEASED, CLEARED; REJECTED or WITHDRAWN until a next version is drafted).
	Filing    *Filing `json:",omitzero"`
	CreatedBy string
	CreatedAt time.Time
}

// Queries of declarations: a declaration; a version (0: the latest) with its changes; a version rendered as the
// declaration data PDF handed to the broker (the same bytes each time); a case's declarations.
type (
	GetExportDeclaration  struct{ TenantID, DeclarationID string }
	GetDeclarationVersion struct {
		TenantID      string
		DeclarationID string
		Version       int
	}
	RenderDeclarationVersion struct {
		TenantID      string
		DeclarationID string
		Version       int
	}
	ListDeclarationsOfCase struct{ TenantID, CaseID string }
)

// RenderedDeclaration is a version's declaration data PDF and its SHA-256.
type RenderedDeclaration struct {
	DeclarationID string
	Version       int
	Status        string
	Template      string
	PDF           []byte
	SHA256        string
}

// DeclarationCommands and DeclarationQueries are CUS's declarations (V2.149).
type DeclarationCommands interface {
	DraftExportDeclaration(ctx context.Context, cmd DraftExportDeclaration) (DeclarationReceipt, error)
	SaveDeclarationDraft(ctx context.Context, cmd SaveDeclarationDraft) (DeclarationReceipt, error)
	PrepareDeclarationVersion(ctx context.Context, cmd PrepareDeclarationVersion) (DeclarationReceipt, error)
	HandOverDeclaration(ctx context.Context, cmd HandOverDeclaration) (DeclarationReceipt, error)
	RecordHandOverOutcome(ctx context.Context, cmd RecordHandOverOutcome) (DeclarationReceipt, error)
}

type DeclarationQueries interface {
	GetExportDeclaration(ctx context.Context, q GetExportDeclaration) (ExportDeclaration, error)
	GetDeclarationVersion(ctx context.Context, q GetDeclarationVersion) (DeclarationVersion, error)
	RenderDeclarationVersion(ctx context.Context, q RenderDeclarationVersion) (RenderedDeclaration, error)
	ListDeclarationsOfCase(ctx context.Context, q ListDeclarationsOfCase) ([]ExportDeclaration, error)
}

// HouseDocumentFacts is what DOC holds of a shipment's house document, the version a declaration's DOC values come
// from (the valid issued one, else the latest): its numbers, carriage, ports, packs, weight and consignee.
type HouseDocumentFacts struct {
	DocumentID      string
	Version         int
	SHA256          string
	Mode            string // AIR or SEA
	HouseNumber     string
	MasterNumber    string
	Conveyance      string // the vessel, or the first flight
	Voyage          string // the voyage, or the first flight's date
	PortOfLoading   string
	PortOfDischarge string
	Packs           int64
	PackageType     string
	GrossGrams      int64
	Consignee       string // the consignee's English name, else its legal name; "" for a consignee to order
	ConsigneeAEO    string
}

// DeclarationSources is what CUS reads for a declaration (V2.149), besides Sources: the house document, the order's
// Incoterms rule and the names of the exporter and the broker.
type DeclarationSources interface {
	HouseDocument(ctx context.Context, tenant, shipmentID string) (HouseDocumentFacts, error)
	Incoterms(ctx context.Context, tenant, orderID string) (string, error)
	PartyName(ctx context.Context, tenant, partyID string) (string, error)
}
