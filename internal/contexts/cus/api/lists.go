package api

import (
	"context"
	"errors"
	"time"
)

// The lists of V2.192 (验收标准_阶段11_界面.md 二十三 1): a page of the tenant's customs cases or house manifests, the latest
// first, each with what the case's and the manifest's own reads say of it.

// ListCustomsCaseSummaries asks for customs cases: of a status (a case's own, as its receipts make it), a filer, a
// broker, a legal entity or shipments (ShipmentIDs: at most 100, separated by commas); those with a receipt waiting to be
// checked (AwaitingCheck), with a filing customs holds or inspects (Held), or not cancelled and without a release in
// force (NotReleased).
type ListCustomsCaseSummaries struct {
	TenantID      string
	Status        string
	Filer         string
	BrokerPartyID string
	LegalEntityID string
	ShipmentIDs   string
	AwaitingCheck bool
	Held          bool
	NotReleased   bool
	After         string
	Limit         int
}

// CustomsCaseSummary is a customs case's row. ReleaseStatus is its release evidence's: RELEASED in force, REVOKED taken
// back, NONE never issued. ReceiptsToCheck counts the receipts that wait for a check, ReceiptsNotMatched those whose
// numbers are not their filing's.
type CustomsCaseSummary struct {
	CaseID             string
	ShipmentID         string
	LegalEntityID      string
	ExporterPartyID    string
	Filer              string
	Level              string
	BrokerPartyID      string
	Status             string
	Held               bool
	ReleaseStatus      string
	ReceiptsToCheck    int
	ReceiptsNotMatched int
	OpenedAt           time.Time
	Revision           int64
}

// CustomsCaseList is a page of cases; Next is the After of the next page, empty on the last.
type CustomsCaseList struct {
	Items []CustomsCaseSummary
	Next  string
}

// ListHouseManifestSummaries asks for house manifests: of a filing status, a master number, a legal entity or shipments
// (ShipmentIDs: at most 100, separated by commas), those with a draft to prepare and hand over (NeedsUpdate), or those with
// a receipt waiting to be checked (AwaitingCheck).
type ListHouseManifestSummaries struct {
	TenantID      string
	FilingStatus  string
	NeedsUpdate   bool
	AwaitingCheck bool
	MasterNumber  string
	LegalEntityID string
	ShipmentIDs   string
	After         string
	Limit         int
	NoTimeLimits  bool `json:"-"` // the caller reads no time limit: none is asked for (the workbench; the recheck of V2.201, L1)
}

// HouseManifestSummary is a house manifest's row. Version and Purpose are its latest version's, Problems what keeps that
// version, a draft, from being prepared. DeadlineAt is the time limit of its filing (FilingLimit): the one its first
// hand-over was made against, else, of an open one we file, the one in force now; none (a zero time) when none is known,
// with why. ReceiptsToCheck counts an open manifest's receipts that wait for another person's check.
type HouseManifestSummary struct {
	ManifestID      string
	DocumentID      string
	HouseNumber     string
	MasterNumber    string
	ShipmentID      string
	LegalEntityID   string
	Level           string
	Status          string
	FilingStatus    string
	NeedsUpdate     bool
	ToHandOver      bool // its latest version is not with the transmitter: the time limit still runs
	Version         int
	Purpose         string
	Problems        int
	ReceiptsToCheck int
	DeadlineAt      time.Time `json:",omitzero"`
	DeadlineSource  string    `json:",omitzero"`
	// of one without a time limit: why, the bookings without their CY cut-off, and what the limit is not later than (V2.201)
	NoDeadline          string    `json:",omitzero"`
	NoDeadlineBookings  []string  `json:",omitzero"`
	DeadlineNoLaterThan time.Time `json:",omitzero"`
	CreatedAt           time.Time
	Revision            int64
}

// HouseManifestList is a page of house manifests; Next is the After of the next page, empty on the last.
type HouseManifestList struct {
	Items []HouseManifestSummary
	Next  string
}

// ListQueries are CUS's lists for people (V2.192), apart from Queries; the routes authorize "cus:Read".
type ListQueries interface {
	ListCustomsCaseSummaries(ctx context.Context, q ListCustomsCaseSummaries) (CustomsCaseList, error)
	ListHouseManifestSummaries(ctx context.Context, q ListHouseManifestSummaries) (HouseManifestList, error)
}

// EvidenceStore answers what the platform's evidence store holds under a storage id: its SHA-256, media type and module
// (V2.192, 二十三 5).
type EvidenceStore interface {
	EvidenceFile(ctx context.Context, tenant, storageID string) (sha256, mediaType, module string, found bool, err error)
}

// ErrEvidenceUnknown refuses an evidence reference that names a file of the evidence store it does not hold for CUS with
// that SHA-256 (V2.192, 二十三 5); it comes wrapped with ErrRejected.
var ErrEvidenceUnknown = errors.New("cus: CUS_EVIDENCE_UNKNOWN: the evidence store holds no such file for CUS with that SHA-256")
