package api

import (
	"context"
	"time"
)

// DOC V2.154, the cargo release case (验收标准_阶段7_报关与舱单.md 六 "V2.152：放货案", 三 5, 二十; the owner's thirty-fifth
// decision 1 and 2; the design's DDD-028 to 032). A house document's release at destination, decided by DOC: four
// conditions checked (CUSTOMS, DOCUMENT_CONTROL, CREDIT, SCREENING), each with its result, basis and time; the whole
// consignment authorized by the documentation staff to a destination agent (an ORG party with the overseas agent role)
// while they pass, the release instruction sent to the agent as DOC's dispatches are (organizations only, no person's
// contact); revoked with a reason, late once the agent reported the release; lapsing at its cut-off date; checked and
// authorized again. DOC records no customs release and never says the cargo was delivered.

// Condition names, results, phases, sendings and reports of a release case.
const (
	ConditionCustoms         = "CUSTOMS"
	ConditionDocumentControl = "DOCUMENT_CONTROL"
	ConditionCredit          = "CREDIT"
	ConditionScreening       = "SCREENING"

	ResultPassed     = "PASSED"
	ResultFailed     = "FAILED"
	ResultUnknown    = "UNKNOWN"
	ResultNotEnabled = "NOT_ENABLED"

	ReleasePhaseBlocked           = "BLOCKED"
	ReleasePhaseReady             = "READY"
	ReleasePhaseAuthorized        = "AUTHORIZED"
	ReleasePhaseConditionsChanged = "CONDITIONS_CHANGED"
	ReleasePhaseRevoked           = "REVOKED"
	ReleasePhaseExpired           = "EXPIRED"
	ReleasePhaseClosed            = "CLOSED"

	SendingInstruction = "INSTRUCTION"
	SendingRevocation  = "REVOCATION"

	ReportReleased            = "RELEASED"
	ReportOriginalSurrendered = "ORIGINAL_SURRENDERED"

	// TemplateReleaseInstruction and TemplateReleaseRevocation are the PDFs sent to the agent.
	TemplateReleaseInstruction = "IDP-REL-V1"
	TemplateReleaseRevocation  = "IDP-REL-REVOKE-V1"
)

// Actions on release cases. ActionOverrideCreditCheck (the issue's) overrides the credit condition while FIN has no
// decision; ActionReviewCargoReleases is the worker's review on the shipment's events.
const (
	ActionOpenCargoRelease          = "OpenCargoRelease"
	ActionCheckCargoRelease         = "CheckCargoRelease"
	ActionAuthorizeCargoRelease     = "AuthorizeCargoRelease"
	ActionRevokeCargoRelease        = "RevokeCargoRelease"
	ActionRecordCargoReleaseSending = "RecordCargoReleaseSending"
	ActionRecordCargoReleaseReport  = "RecordCargoReleaseReport"
	ActionCloseCargoRelease         = "CloseCargoRelease"
	ActionReviewCargoReleases       = "ReviewCargoReleases"
)

// Events of release cases: subject_id is the case, document_id the house document, version the record's number.
const (
	CargoReleaseCaseOpened       = "CargoReleaseCaseOpened.v1"
	CargoReleaseChecked          = "CargoReleaseChecked.v1"
	CargoReleaseCreditOverridden = "CargoReleaseCreditOverridden.v1"
	CargoReleaseAuthorized       = "CargoReleaseAuthorized.v1"
	CargoReleaseRevoked          = "CargoReleaseRevoked.v1"
	CargoReleaseSendingOutcome   = "CargoReleaseSendingOutcome.v1"
	CargoReleaseReported         = "CargoReleaseReported.v1"
	CargoReleaseCaseClosed       = "CargoReleaseCaseClosed.v1"
)

// OpenCargoRelease opens the release case of an issued house document with its first check (DOC_RELEASE_CASE_EXISTS
// while another is open).
type OpenCargoRelease struct {
	CommandID  string
	TenantID   string
	ActorID    string
	CaseID     string
	DocumentID string
	OccurredAt time.Time
}

// CheckCargoRelease checks the four conditions again, at the case's revision.
type CheckCargoRelease struct {
	CommandID        string
	TenantID         string
	ActorID          string
	CaseID           string
	ExpectedRevision int64
	OccurredAt       time.Time
}

// OverrideCargoReleaseCredit releases the credit condition while FIN has no decision, with its reason (the actor needs
// OverrideCreditCheck, as for an issue; a hold is never overridden).
type OverrideCargoReleaseCredit struct {
	CommandID        string
	TenantID         string
	ActorID          string
	CaseID           string
	ExpectedRevision int64
	Reason           string
	OccurredAt       time.Time
}

// AuthorizeCargoRelease checks the conditions and, when they pass, authorizes the whole consignment to the destination
// agent (an ORG party with the overseas agent role in force for the legal entity) until ValidUntil if given, released
// to the named consignee (or, for a document issued as originals, to ReleaseTo, the holder of an original), with the
// release instruction prepared for the agent over the channel (DOC_RELEASE_BLOCKED, DOC_RELEASE_IN_FORCE).
type AuthorizeCargoRelease struct {
	CommandID        string
	TenantID         string
	ActorID          string
	CaseID           string
	ExpectedRevision int64
	AgentPartyID     string
	ReleaseTo        string `json:",omitzero"`
	ValidUntil       *time.Time
	Channel          string
	OccurredAt       time.Time
}

// RevokeCargoRelease revokes the authorization in force with its reason, the notice prepared for the agent over the
// channel; late when the agent had reported the release (DOC_NO_RELEASE_IN_FORCE).
type RevokeCargoRelease struct {
	CommandID        string
	TenantID         string
	ActorID          string
	CaseID           string
	ExpectedRevision int64
	Reason           string
	Channel          string
	OccurredAt       time.Time
}

// RecordCargoReleaseSending records what became of a sending: SENT (with the channel's reference), FAILED or UNKNOWN.
type RecordCargoReleaseSending struct {
	CommandID        string
	TenantID         string
	ActorID          string
	CaseID           string
	ExpectedRevision int64
	SendingNo        int
	Outcome          string
	Reference        string `json:",omitzero"`
	OccurredAt       time.Time
}

// RecordCargoReleaseReport records the agent's report with its evidence: RELEASED (to whom, at the agent's time) or
// ORIGINAL_SURRENDERED (the original's serial).
type RecordCargoReleaseReport struct {
	CommandID        string
	TenantID         string
	ActorID          string
	CaseID           string
	ExpectedRevision int64
	Kind             string
	AuthorizationNo  int    `json:",omitzero"` // RELEASED: the authorization the agent released under; none, the latest
	OriginalSerial   int    `json:",omitzero"`
	DeliveredTo      string `json:",omitzero"`
	ReportedAt       time.Time
	EvidenceRef      string
	EvidenceSHA256   string
	OccurredAt       time.Time
}

// CloseCargoRelease closes the case with its reason while no authorization is in force.
type CloseCargoRelease struct {
	CommandID        string
	TenantID         string
	ActorID          string
	CaseID           string
	ExpectedRevision int64
	Reason           string
	OccurredAt       time.Time
}

// ReviewCargoReleases checks again the open cases of a shipment whose authorization is in force, recording a check
// when it no longer passes (the case's conditions changed, 十九 2), and closes the cases of a cancelled document that
// have none in force. The worker's, on the shipment's events; no shipment: the tenant's authorized cases (on FIN's
// credit events), at most 200.
type ReviewCargoReleases struct {
	CommandID  string
	TenantID   string
	ActorID    string
	ShipmentID string
	OccurredAt time.Time
}

// ReleaseResult answers a release command: the case, its revision and phase; the cases a review touched.
type ReleaseResult struct {
	CommandID string
	CaseID    string
	Revision  int64
	Phase     string
	Cases     []string `json:",omitzero"`
}

// ReleaseCondition is a condition's result and what it rests on.
type ReleaseCondition struct {
	Condition string
	Result    string
	Basis     string
}

// ReleaseCheckView is a check of the four conditions.
type ReleaseCheckView struct {
	No         int
	Version    int
	Conditions []ReleaseCondition
	By         string
	At         time.Time
}

// ReleaseAuthorizationView is an authorization, with its revocation.
type ReleaseAuthorizationView struct {
	No           int
	CheckNo      int
	AgentPartyID string
	ReleaseTo    string
	ValidUntil   time.Time `json:",omitzero"`
	By           string
	At           time.Time
	RevokedAt    time.Time `json:",omitzero"`
	RevokedBy    string    `json:",omitzero"`
	RevokeReason string    `json:",omitzero"`
	Late         bool      `json:",omitzero"`
}

// ReleaseSendingView is a sending to the agent with its outcomes.
type ReleaseSendingView struct {
	No               int
	Kind             string
	AuthorizationNo  int
	RecipientPartyID string
	Channel          string
	Template         string
	PDFSHA256        string `json:"pdf_sha256"`
	Status           string
	By               string
	At               time.Time
	Outcomes         []DispatchOutcome
}

// ReleaseReportView is an agent's report.
type ReleaseReportView struct {
	No              int
	Kind            string
	AuthorizationNo int    `json:",omitzero"`
	OriginalSerial  int    `json:",omitzero"`
	DeliveredTo     string `json:",omitzero"`
	ReportedAt      time.Time
	EvidenceRef     string
	EvidenceSHA256  string
	By              string
	At              time.Time
}

// ReleaseOverrideView is a credit override.
type ReleaseOverrideView struct {
	No     int
	Reason string
	By     string
	At     time.Time
}

// CargoRelease is a release case.
type CargoRelease struct {
	CaseID         string
	Revision       int64
	Phase          string
	DocumentID     string
	Kind           string
	ShipmentID     string
	LegalEntityID  string
	ReleaseType    string
	OriginalCount  int `json:",omitzero"`
	Status         string
	CloseReason    string `json:",omitzero"`
	OpenedBy       string
	OpenedAt       time.Time
	Checks         []ReleaseCheckView
	Overrides      []ReleaseOverrideView
	Authorizations []ReleaseAuthorizationView
	Sendings       []ReleaseSendingView
	Reports        []ReleaseReportView
}

// Queries of release cases.
type (
	GetCargoRelease              struct{ TenantID, CaseID string }
	ListCargoReleasesOfDocument  struct{ TenantID, DocumentID string }
	ListCargoReleasesOfShipments struct {
		TenantID    string
		ShipmentIDs []string
	}
	// ListCargoReleasesToRevoke lists the open cases whose conditions changed under an authorization in force (the
	// documentation staff's to-do).
	ListCargoReleasesToRevoke struct {
		TenantID string
		Limit    int
	}
	RenderCargoReleaseSending struct {
		TenantID  string
		CaseID    string
		SendingNo int
	}
)

// RenderedRelease is a sending's PDF with its template and SHA-256.
type RenderedRelease struct {
	CaseID    string
	SendingNo int
	Template  string
	PDF       []byte
	SHA256    string
}

// ReleaseCommands and ReleaseQueries are DOC's release cases.
type ReleaseCommands interface {
	OpenCargoRelease(ctx context.Context, cmd OpenCargoRelease) (ReleaseResult, error)
	CheckCargoRelease(ctx context.Context, cmd CheckCargoRelease) (ReleaseResult, error)
	OverrideCargoReleaseCredit(ctx context.Context, cmd OverrideCargoReleaseCredit) (ReleaseResult, error)
	AuthorizeCargoRelease(ctx context.Context, cmd AuthorizeCargoRelease) (ReleaseResult, error)
	RevokeCargoRelease(ctx context.Context, cmd RevokeCargoRelease) (ReleaseResult, error)
	RecordCargoReleaseSending(ctx context.Context, cmd RecordCargoReleaseSending) (ReleaseResult, error)
	RecordCargoReleaseReport(ctx context.Context, cmd RecordCargoReleaseReport) (ReleaseResult, error)
	CloseCargoRelease(ctx context.Context, cmd CloseCargoRelease) (ReleaseResult, error)
	ReviewCargoReleases(ctx context.Context, cmd ReviewCargoReleases) (ReleaseResult, error)
}

type ReleaseQueries interface {
	GetCargoRelease(ctx context.Context, q GetCargoRelease) (CargoRelease, error)
	ListCargoReleasesOfDocument(ctx context.Context, q ListCargoReleasesOfDocument) ([]CargoRelease, error)
	ListCargoReleasesOfShipments(ctx context.Context, q ListCargoReleasesOfShipments) ([]CargoRelease, error)
	ListCargoReleasesToRevoke(ctx context.Context, q ListCargoReleasesToRevoke) ([]CargoRelease, error)
	RenderCargoReleaseSending(ctx context.Context, q RenderCargoReleaseSending) (RenderedRelease, error)
}

// ReleaseSources is what the platform answers DOC of a shipment's release: the customs condition from CUS's release
// evidence and the orders' export customs arrangement; nil, UNKNOWN.
type ReleaseSources interface {
	CustomsRelease(ctx context.Context, tenantID, shipmentID string, at time.Time) (result, basis string, err error)
}

// ScreeningGateSource is CUS's screening gate as the platform answers DOC (V2.156): whether the orders' trading parties
// and the addresses entered on them, and the parties given, let the work go on. Not enabled lets everything go;
// enabled, blocked describes each party or address that blocks and its case.
type ScreeningGateSource interface {
	ScreeningClearance(ctx context.Context, tenantID string, orderIDs, partyIDs []string, at time.Time) (enabled bool, blocked []string, err error)
}
