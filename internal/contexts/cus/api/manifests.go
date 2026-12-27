package api

import (
	"context"
	"time"
)

// House manifests (V2.152; 验收标准_阶段7_报关与舱单.md 六 V2.151, 十五, 十六).
const (
	ManifestPurposeFile   = "FILE"
	ManifestPurposeDelete = "DELETE"

	ManifestOpen  = "OPEN"
	ManifestEnded = "ENDED"

	// What customs made of a house manifest.
	ManifestNotFiled  = "NOT_FILED"
	ManifestSubmitted = "SUBMITTED"
	ManifestFiled     = "FILED"
	ManifestReturned  = "RETURNED"
	ManifestDeleted   = "DELETED"

	// Its receipts.
	ManifestReceiptAccepted       = "ACCEPTED"
	ManifestReceiptReturned       = "RETURNED"
	ManifestReceiptChangeApproved = "CHANGE_APPROVED"
	ManifestReceiptChangeRefused  = "CHANGE_REFUSED"
	ManifestReceiptDeleted        = "DELETED"
	ReceiptSourceTransmitter      = "TRANSMITTER"

	// Why a house manifest has no time limit (V2.201).
	NoLimitBooking       = "NO_BOOKING"            // no confirmed booking of its consolidation, or in none
	NoLimitCYCutOff      = "NO_CY_CUT_OFF"         // by sea: a booking's first leg has no CY cut-off; people enter it
	NoLimitDeparture     = "NO_DEPARTURE"          // by air: no booking's first leg has its departure
	NoLimitAirNotSet     = "AIR_LIMIT_NOT_SET"     // by air: the tenant set no figure (evt.HouseManifestAirLimit)
	NoLimitAirNotChecked = "AIR_LIMIT_NOT_CHECKED" // by air: the tenant set that there is none
	NoLimitAtHandOver    = "UNKNOWN_AT_HAND_OVER"  // not known when it was handed over first: the latest it could be then holds

	// What is known of the shipment's export declaration (V2.201).
	ExportWithBroker = "WITH_BROKER" // handed over to the broker, no answer of customs recorded
	ExportDeclared   = "DECLARED"    // customs has it: a change or a deletion states its change application

	ActionReconcileHouseManifests = "ReconcileHouseManifests"
	ActionPrepareHouseManifest    = "PrepareHouseManifest"
	ActionHandOverHouseManifest   = "HandOverHouseManifest"
	ActionRecordManifestOutcome   = "RecordManifestOutcome"
	ActionRecordManifestReceipt   = "RecordManifestReceipt"
	ActionVerifyManifestReceipt   = "VerifyManifestReceipt"
	ActionDisputeManifestReceipt  = "DisputeManifestReceipt"
)

// ReconcileHouseManifests brings a house document's manifests to DOC's data now (the thirty-fourth decision 4): a
// manifest opened, or its next version drafted, from the approved or issued version; a deletion drafted (or, never
// handed over, the manifest ended) when the house is cancelled or under another master. The worker runs it on DOC's
// events; a person may too.
type ReconcileHouseManifests struct {
	CommandID  string
	TenantID   string
	ActorID    string
	DocumentID string
	OccurredAt time.Time
}

// PrepareHouseManifest freezes the draft against DOC's data now (CUS_SOURCES_CHANGED when it changed) and its problems
// (CUS_DECLARATION_INCOMPLETE).
type PrepareHouseManifest struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ManifestID       string
	ExpectedRevision int64
	OccurredAt       time.Time
}

// ChangeApplication is a change application (Order 172, articles 30 and 31): its situation, and its evidence.
type ChangeApplication struct {
	Situation      string
	EvidenceRef    string
	EvidenceSHA256 string
}

// HandOverHouseManifest records the latest version handed over to a transmitter the house manifest capability lists
// (then and now), with the PDF's digest and the time limit; refused and recorded BLOCKED otherwise (CUS_FILING_BLOCKED).
// A change or a deletion of a filing handed over, sent after the filing's time limit (the one its first hand-over
// recorded; at the later of OccurredAt and its entry), or once customs has the shipment's export declaration (V2.201),
// states its change application (CUS_CHANGE_APPLICATION_REQUIRED; the owner's decision, 十八 1). While the time limit is not
// known, a hand-over records the latest it could be (DeadlineNoLaterThan), which the filing's limit is not later than
// afterwards.
type HandOverHouseManifest struct {
	CommandID          string
	TenantID           string
	ActorID            string
	ManifestID         string
	ExpectedRevision   int64
	SubmissionID       string
	TransmitterPartyID string
	Change             *ChangeApplication `json:",omitzero"`
	OccurredAt         time.Time
}

// RecordManifestOutcome records what became of a hand-over with the transmitter. The revision is the manifest's.
type RecordManifestOutcome struct {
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

// RecordManifestReceipt records customs' answer of a house manifest, received at OccurredAt: of a hand-over (L1) or
// of the manifest (L0). A source's message recorded before, not disputed, answers its first receipt, and is refused when
// it says something else (CUS_MESSAGE_RECORDED).
type RecordManifestReceipt struct {
	CommandID      string
	TenantID       string
	ActorID        string
	ManifestID     string
	ReceiptID      string
	SubmissionID   string
	Kind           string
	Source         string
	MessageID      string
	CustomsAt      time.Time
	HouseNumber    string
	EvidenceRef    string
	EvidenceSHA256 string
	Reason         string
	OccurredAt     time.Time
}

// VerifyManifestReceipt and DisputeManifestReceipt check a receipt at the manifest's revision.
type (
	VerifyManifestReceipt struct {
		CommandID        string
		TenantID         string
		ActorID          string
		ManifestID       string
		ReceiptID        string
		ExpectedRevision int64
		OccurredAt       time.Time
	}
	DisputeManifestReceipt struct {
		CommandID        string
		TenantID         string
		ActorID          string
		ManifestID       string
		ReceiptID        string
		ExpectedRevision int64
		Reason           string
		OccurredAt       time.Time
	}
)

// ManifestResult is a house manifest command's result.
type ManifestResult struct {
	CommandID    string
	ManifestID   string
	Version      int    `json:",omitzero"`
	SubmissionID string `json:",omitzero"`
	ReceiptID    string `json:",omitzero"`
	NewRevision  int64
	Manifests    []string `json:",omitzero"` // a reconciliation's: the document's manifests it touched
}

// ManifestParty is a party of a house manifest.
type ManifestParty struct {
	Name    string
	Address string `json:",omitzero"`
	Country string `json:",omitzero"`
	Code    string `json:",omitzero"`
	Phone   string `json:",omitzero"`
	ToOrder string `json:",omitzero"`
}

// ManifestContent is a house manifest version's data.
type ManifestContent struct {
	DocumentKind    string
	Mode            string
	HouseNumber     string
	MasterNumber    string
	Shipper         ManifestParty
	Consignee       ManifestParty
	Notify          *ManifestParty `json:",omitzero"`
	Packs           int64
	PackageType     string `json:",omitzero"`
	GrossKg         string
	Description     string
	PortOfLoading   string
	PortOfDischarge string
	Conveyance      string
	Voyage          string `json:",omitzero"`
	DocumentID      string
	DocumentVersion int
}

// ManifestVersion is a version of a house manifest.
type ManifestVersion struct {
	Version    int
	Purpose    string
	Status     string
	Content    ManifestContent
	Problems   []string `json:",omitzero"`
	Reminders  []string `json:",omitzero"` // what a draft is better with and may be without: the parties' codes (V2.201)
	SHA256     string   `json:",omitzero"`
	Reason     string   `json:",omitzero"`
	DraftedBy  string
	DraftedAt  time.Time
	PreparedBy string    `json:",omitzero"`
	PreparedAt time.Time `json:",omitzero"`
}

// ManifestHandOver is a hand-over of a house manifest version to a transmitter.
type ManifestHandOver struct {
	SubmissionID        string
	Version             int
	TransmitterPartyID  string
	TransmitterCode     string `json:",omitzero"`
	CapabilityVersion   int    `json:",omitzero"`
	Status              string
	PDFSHA256           string             `json:"pdf_sha256,omitzero"`
	BlockReason         string             `json:",omitzero"`
	DeadlineAt          time.Time          `json:",omitzero"`
	DeadlineSource      string             `json:",omitzero"`
	DeadlineNoLaterThan time.Time          `json:",omitzero"` // of a limit not known then, the latest it could be (V2.201)
	Change              *ChangeApplication `json:",omitzero"`
	SentBy              string
	SentAt              time.Time
	Outcomes            []HandOverOutcome
}

// HouseManifest is a house manifest with its versions, hand-overs and receipts.
type HouseManifest struct {
	ManifestID    string
	Revision      int64
	Status        string
	FilingStatus  string
	NeedsUpdate   bool // a draft for the documents staff to prepare and hand over
	ToHandOver    bool // its latest version is not with the transmitter: the time limit still runs (V2.192)
	DocumentID    string
	MasterNumber  string
	ShipmentID    string
	LegalEntityID string
	Level         string
	EndReason     string `json:",omitzero"`
	Versions      []ManifestVersion
	HandOvers     []ManifestHandOver
	Receipts      []CustomsReceipt
	CreatedAt     time.Time
	// GetHouseManifest's: the time limit of its filing (V2.192), as HouseManifestSummary's; past it a change or a deletion
	// states its change application
	DeadlineAt          time.Time `json:",omitzero"`
	DeadlineSource      string    `json:",omitzero"`
	NoDeadline          string    `json:",omitzero"`
	NoDeadlineBookings  []string  `json:",omitzero"`
	DeadlineNoLaterThan time.Time `json:",omitzero"`
	ExportDeclaration   string    `json:",omitzero"` // GetHouseManifest's, of one we file (V2.201): WITH_BROKER, DECLARED, or empty
}

// Queries of house manifests.
type (
	GetHouseManifest             struct{ TenantID, ManifestID string }
	ListHouseManifestsOfDocument struct{ TenantID, DocumentID string }
	ListHouseManifestsToUpdate   struct {
		TenantID string
		Limit    int
	}
	RenderHouseManifestVersion struct {
		TenantID   string
		ManifestID string
		Version    int
	}
	// ListHouseManifestsOfShipments asks for the house manifests of the shipments (at most 100), open or ended
	// (V2.153: tracking's step and cases; the platform's, not routed).
	ListHouseManifestsOfShipments struct {
		TenantID    string
		ShipmentIDs []string
	}
)

// RenderedManifest is a version's house manifest data PDF and its SHA-256.
type RenderedManifest struct {
	ManifestID string
	Version    int
	Template   string
	PDF        []byte
	SHA256     string
}

// ManifestCommands and ManifestQueries are CUS's house manifests (V2.152).
type ManifestCommands interface {
	ReconcileHouseManifests(ctx context.Context, cmd ReconcileHouseManifests) (ManifestResult, error)
	PrepareHouseManifest(ctx context.Context, cmd PrepareHouseManifest) (ManifestResult, error)
	HandOverHouseManifest(ctx context.Context, cmd HandOverHouseManifest) (ManifestResult, error)
	RecordManifestOutcome(ctx context.Context, cmd RecordManifestOutcome) (ManifestResult, error)
	RecordManifestReceipt(ctx context.Context, cmd RecordManifestReceipt) (ManifestResult, error)
	VerifyManifestReceipt(ctx context.Context, cmd VerifyManifestReceipt) (ManifestResult, error)
	DisputeManifestReceipt(ctx context.Context, cmd DisputeManifestReceipt) (ManifestResult, error)
}

type ManifestQueries interface {
	GetHouseManifest(ctx context.Context, q GetHouseManifest) (HouseManifest, error)
	ListHouseManifestsOfDocument(ctx context.Context, q ListHouseManifestsOfDocument) ([]HouseManifest, error)
	ListHouseManifestsToUpdate(ctx context.Context, q ListHouseManifestsToUpdate) ([]HouseManifest, error)
	RenderHouseManifestVersion(ctx context.Context, q RenderHouseManifestVersion) (RenderedManifest, error)
	ListHouseManifestsOfShipments(ctx context.Context, q ListHouseManifestsOfShipments) ([]HouseManifest, error)
}

// ManifestPartyFacts is a party as DOC's house document names it, with the identifiers it froze and, for an address
// of ORG's address book, that address's organization phone (never a person's contact).
type ManifestPartyFacts struct {
	Name        string
	Address     string
	Country     string
	Phone       string
	ToOrder     string
	Identifiers map[string]string
}

// HouseDocumentManifestFacts is what DOC holds of a house document for its manifest: the approved or issued version a
// manifest takes (Version 0: none), or that the document is cancelled.
type HouseDocumentManifestFacts struct {
	DocumentID      string
	Version         int
	SHA256          string
	DocumentKind    string
	Mode            string
	Cancelled       bool
	ShipmentID      string
	LegalEntityID   string
	HouseNumber     string
	MasterNumber    string
	Shipper         ManifestPartyFacts
	Consignee       ManifestPartyFacts
	Notify          *ManifestPartyFacts
	Packs           int64
	PackageType     string
	GrossGrams      int64
	Description     string
	PortOfLoading   string
	PortOfDischarge string
	Conveyance      string
	Voyage          string
}

// ManifestTimeLimit is the time limit of a shipment's house manifest and where it comes from, or why there is none
// (V2.201; 验收标准_阶段12_试点准备.md 九 2, 4): Unknown, of NO_CY_CUT_OFF with the bookings that lack it and what the limit is not
// later than, once known; of UNKNOWN_AT_HAND_OVER, which CUS answers itself, with the latter only.
type ManifestTimeLimit struct {
	At          time.Time
	Source      string
	Unknown     string
	Bookings    []string
	NoLaterThan time.Time
}

// ManifestSources is what the platform reads for house manifests (V2.152): DOC's house document, and the time limit
// of a shipment's manifest (sea: its bookings' CY cut-off less 24 hours, the thirty-fourth decision 3, and since V2.201 never
// their departure; air: none until a tenant's setting, V2.153).
type ManifestSources interface {
	HouseDocumentForManifest(ctx context.Context, tenantID, documentID string) (HouseDocumentManifestFacts, error)
	ManifestDeadline(ctx context.Context, tenantID, shipmentID, mode string) (ManifestTimeLimit, error)
}
