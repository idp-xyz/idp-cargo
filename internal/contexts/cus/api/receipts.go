package api

import (
	"context"
	"time"
)

// Customs' receipts, their checks and the release evidence (V2.150; 验收标准_阶段7_报关与舱单.md 六 V2.150, 十一).
const (
	ReceiptAccepted           = "ACCEPTED" // states the declaration's 18-digit number
	ReceiptRejected           = "REJECTED" // with customs' reason
	ReceiptInspection         = "INSPECTION"
	ReceiptHeld               = "HELD"
	ReceiptReleased           = "RELEASED"
	ReceiptCleared            = "CLEARED"
	ReceiptAmendmentApproved  = "AMENDMENT_APPROVED"
	ReceiptAmendmentRefused   = "AMENDMENT_REFUSED" // with customs' reason
	ReceiptWithdrawalApproved = "WITHDRAWAL_APPROVED"

	ReceiptSourceBroker         = "BROKER"          // forwarded by the case's broker
	ReceiptSourceCarrier        = "CARRIER"         // forwarded by the carrier
	ReceiptSourceOfficialUpload = "OFFICIAL_UPLOAD" // customs' own document, uploaded by a person
	ReceiptSourceCustomer       = "CUSTOMER"        // what the customer says: recorded, never verified

	// A receipt's status: its last check.
	ReceiptStatusPending      = "PENDING"      // waiting for a second person
	ReceiptStatusVerified     = "VERIFIED"     // it counts
	ReceiptStatusNotMatched   = "NOT_MATCHED"  // its numbers are not its hand-over's: verified once they are
	ReceiptStatusDisputed     = "DISPUTED"     // it no longer counts
	ReceiptStatusUnverifiable = "UNVERIFIABLE" // the customer's word

	CheckVerified   = "VERIFIED"
	CheckNotMatched = "NOT_MATCHED"
	CheckDisputed   = "DISPUTED"

	// A filing's status (a declaration's last hand-over, or an exporter's case), from the receipts that count.
	FilingStatusSubmitted = "SUBMITTED"
	FilingStatusAccepted  = "ACCEPTED"
	FilingStatusReleased  = "RELEASED"
	FilingStatusCleared   = "CLEARED"
	FilingStatusRejected  = "REJECTED"
	FilingStatusWithdrawn = "WITHDRAWN"

	// A case's status as its receipts make it (V2.150): every declaration released (or cleared), none held.
	CaseReleased = "RELEASED"
	CaseCleared  = "CLEARED"

	// A declaration's status, once handed over (V2.150): its filing's.
	DeclarationStatusAccepted  = "ACCEPTED"
	DeclarationStatusReleased  = "RELEASED"
	DeclarationStatusCleared   = "CLEARED"
	DeclarationStatusRejected  = "REJECTED"
	DeclarationStatusWithdrawn = "WITHDRAWN"

	SubmissionReturned = "RETURNED" // customs rejected the filing or approved its withdrawal: the version is free again
	OutcomeReturned    = "RETURNED"

	ReleaseReleased = "RELEASED"
	ReleaseRevoked  = "REVOKED"
	ReleaseNone     = "NONE"

	ActionRecordCustomsReceipt  = "RecordCustomsReceipt"
	ActionVerifyCustomsReceipt  = "VerifyCustomsReceipt"
	ActionDisputeCustomsReceipt = "DisputeCustomsReceipt"
)

// RecordCustomsReceipt records a receipt received at OccurredAt: of a broker case's hand-over (SubmissionID), or of an
// exporter's case (an official document uploaded, or the customer's word). A case's source and message number name one
// receipt not disputed: the same recorded again is answered with the first, one that says something else is refused
// (CUS_MESSAGE_RECORDED), a disputed one is recorded again. Forwarded receipts whose numbers match their hand-over's count at
// once, except a release, an inspection or a hold, which (as any official document uploaded) wait for a second person.
type RecordCustomsReceipt struct {
	CommandID      string
	TenantID       string
	ActorID        string
	CaseID         string
	ReceiptID      string
	SubmissionID   string
	Kind           string
	Source         string
	MessageID      string
	CustomsAt      time.Time
	UnifiedNo      string
	DeclarationNo  string
	BillNo         string
	EvidenceRef    string
	EvidenceSHA256 string
	Reason         string
	OccurredAt     time.Time
}

// VerifyCustomsReceipt verifies a receipt waiting for it (by another person than who recorded it, when it needs one),
// or one whose numbers did not match and now do. The revision is the receipt's.
type VerifyCustomsReceipt struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ReceiptID        string
	ExpectedRevision int64
	OccurredAt       time.Time
}

// DisputeCustomsReceipt marks a receipt disputed, with the reason: it no longer counts, and what it moved follows
// (the release evidence is revoked when the case is no longer released). One that returned its hand-over is not.
type DisputeCustomsReceipt struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ReceiptID        string
	ExpectedRevision int64
	Reason           string
	OccurredAt       time.Time
}

// CustomsReceiptResult is a receipt command's result: the receipt (the first one, when the message was recorded
// before and is not disputed), its status and revision, and the release evidence's version in force after it (0: none).
type CustomsReceiptResult struct {
	CommandID      string
	CaseID         string
	ReceiptID      string
	Status         string
	NewRevision    int64
	ReleaseVersion int    `json:",omitzero"`
	ReleaseStatus  string `json:",omitzero"`
}

// ReceiptCheck is a check of a receipt.
type ReceiptCheck struct {
	No      int
	Outcome string
	Reason  string `json:",omitzero"`
	By      string
	At      time.Time
}

// CustomsReceipt is a receipt with its checks.
type CustomsReceipt struct {
	ReceiptID      string
	Revision       int64
	Status         string
	CaseID         string
	DeclarationID  string `json:",omitzero"`
	SubmissionID   string `json:",omitzero"`
	Kind           string
	Source         string
	MessageID      string
	CustomsAt      time.Time
	UnifiedNo      string `json:",omitzero"`
	DeclarationNo  string `json:",omitzero"`
	BillNo         string `json:",omitzero"`
	EvidenceRef    string `json:",omitzero"`
	EvidenceSHA256 string `json:",omitzero"`
	Reason         string `json:",omitzero"`
	RecordedBy     string
	ReceivedAt     time.Time
	Checks         []ReceiptCheck
}

// Filing is what the receipts that count make of a declaration's last hand-over, or of an exporter's case.
type Filing struct {
	SubmissionID  string `json:",omitzero"`
	Status        string
	Held          bool
	HeldBy        string `json:",omitzero"` // the hold or inspection not lifted
	DeclarationNo string `json:",omitzero"`
	UnifiedNo     string `json:",omitzero"`
	ReleasedBy    string `json:",omitzero"`
	Amendment     string `json:",omitzero"` // the last answer to an amendment
}

// ReleaseVersion is a version of a shipment's release evidence.
type ReleaseVersion struct {
	Version            int
	Status             string
	CaseID             string
	Level              string
	ReceiptIDs         []string
	SubmissionID       string `json:",omitzero"` // a revoked version's: the hand-over that took it back
	Sources            []string
	DeclarationNumbers []string
	Reason             string `json:",omitzero"`
	IssuedBy           string
	IssuedAt           time.Time
}

// CustomsRelease is a shipment's customs release evidence: the version in force (Status NONE when there is none, or
// REVOKED when the last was taken back) and every version.
type CustomsRelease struct {
	ShipmentID string
	CaseID     string `json:",omitzero"`
	Status     string
	Version    int    `json:",omitzero"`
	Level      string `json:",omitzero"`
	Versions   []ReleaseVersion
}

// Queries of receipts: a case's receipts with its filing state; a receipt; a shipment's release evidence.
type (
	ListCustomsReceipts struct{ TenantID, CaseID string }
	GetCustomsReceipt   struct{ TenantID, ReceiptID string }
	GetCustomsRelease   struct{ TenantID, ShipmentID string }
)

// CaseReceipts is a case's receipts, its status as they make it and its release evidence's version in force.
type CaseReceipts struct {
	CaseID     string
	Status     string
	Held       bool
	Filings    []Filing `json:",omitzero"` // an exporter's case's: one per declaration number (V2.150, 十二 2)
	Receipts   []CustomsReceipt
	ReleaseNow CustomsRelease
}

// ReceiptCommands and ReceiptQueries are CUS's receipts (V2.150).
type ReceiptCommands interface {
	RecordCustomsReceipt(ctx context.Context, cmd RecordCustomsReceipt) (CustomsReceiptResult, error)
	VerifyCustomsReceipt(ctx context.Context, cmd VerifyCustomsReceipt) (CustomsReceiptResult, error)
	DisputeCustomsReceipt(ctx context.Context, cmd DisputeCustomsReceipt) (CustomsReceiptResult, error)
}

type ReceiptQueries interface {
	ListCustomsReceipts(ctx context.Context, q ListCustomsReceipts) (CaseReceipts, error)
	GetCustomsReceipt(ctx context.Context, q GetCustomsReceipt) (CustomsReceipt, error)
	GetCustomsRelease(ctx context.Context, q GetCustomsRelease) (CustomsRelease, error)
}
