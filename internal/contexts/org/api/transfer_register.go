package api

import (
	"context"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// ContactTransferRegister v1 (ORG V0.7; decision N1-DOC OD-4 A, privacy decision P5): the tenant's count of the
// distinct persons whose contact details DOC and BOOK transfer abroad in a calendar year (China time), with the
// warning from 80,000 persons and the block from 100,000 without a standard contract or certification in force.
// Keys identify persons without personal data: ORG:<party>:<contact id> for an ORG contact, or COM:<order>:<role>:<version>
// for a contact frozen on an order. The API client reserves a dispatch's cross-border contacts here before sending
// (T6): the reservation is the atomic gate; a failed dispatch's reservation is released.

// Register states.
const (
	TransferOK      = "OK"
	TransferWarning = "WARNING"
	TransferBlocked = "BLOCKED"
)

// Safeguard kinds that lift the block (PIPL art. 38).
const (
	SafeguardStandardContract = "STANDARD_CONTRACT"
	SafeguardCertification    = "CERTIFICATION"
)

// Actions an Authorizer decides on (AuthorizePartyAction); the subject is the dispatch or the safeguard.
const (
	ActionReserveContactTransfers = "ReserveContactTransfers"
	ActionReleaseContactTransfers = "ReleaseContactTransfers"
	ActionRecordTransferSafeguard = "RecordTransferSafeguard"
	// ActionRecordContactTransferOutcome records DOC's outcome of a dispatch (V2.159): by name only, the worker's.
	ActionRecordContactTransferOutcome = "RecordContactTransferOutcome"
)

// The outcomes of a dispatch the register records (V2.159; 验收标准_阶段8_费用余下与后台作业.md 七): DOC's, or EXPIRED
// for a dispatch left PREPARED 30 days. After SENT or UNKNOWN the reservation is not released.
const (
	TransferSent    = "SENT"
	TransferUnknown = "UNKNOWN"
	TransferFailed  = "FAILED"
	TransferExpired = "EXPIRED"
)

// ContactTransfersReserved, ContactTransfersReleased and TransferSafeguardRecorded name the register year as
// contact-transfer-register:<year> (or :safeguards), the dispatch or safeguard as the entry and the persons counted
// as the entry version; never a key.
const (
	ContactTransfersReserved       = "ContactTransfersReserved.v1"
	ContactTransfersReleased       = "ContactTransfersReleased.v1"
	TransferSafeguardRecorded      = "TransferSafeguardRecorded.v1"
	ContactTransferOutcomeRecorded = "ContactTransferOutcomeRecorded.v1" // V2.159
)

// RecordContactTransferOutcome records DOC's outcome of a dispatch the register holds, or EXPIRED (V2.159).
type RecordContactTransferOutcome struct {
	CommandID  string
	TenantID   string
	ActorID    string
	DispatchID string
	Outcome    string
	// ExpectedOutcomeNo is the latest outcome number the caller decided on (0: none yet); nil: whichever. Another is
	// ErrConflict (七之二 1)
	ExpectedOutcomeNo *int
	OccurredAt        time.Time
}

// ReserveContactTransfers counts a dispatch's cross-border contact keys in the register of the year ORG records it
// in (China time), with the safeguard in force then; a key counted already that year is not counted again. Refused (ErrRejected) when the persons would reach
// 100,000 without a safeguard in force, or 1,000,000 at all, and when the dispatch holds a reservation already.
type ReserveContactTransfers struct {
	CommandID   string
	TenantID    string
	ActorID     string
	DispatchID  string
	ContactKeys []string
	OccurredAt  time.Time
}

// ReleaseContactTransfers releases the reservation of a dispatch that was not sent.
type ReleaseContactTransfers struct {
	CommandID  string
	TenantID   string
	ActorID    string
	DispatchID string
	OccurredAt time.Time
}

// RecordTransferSafeguard records a standard contract filed or a certification obtained, with its reference,
// validity and evidence.
type RecordTransferSafeguard struct {
	CommandID   string
	TenantID    string
	ActorID     string
	SafeguardID string
	Kind        string
	Reference   string
	Validity    kernel.ValidityInterval
	EvidenceRef string
	OccurredAt  time.Time
}

// TransferReceipt confirms a register command: the year, the persons counted after it and the state.
type TransferReceipt struct {
	CommandID   string
	Year        int
	Persons     int64
	State       string
	NewRevision int64
}

// GetContactTransferRegister asks for a year's register (0: the current year); DispatchID, if given, asks which
// keys that dispatch holds in force, in whichever year they count.
type GetContactTransferRegister struct {
	TenantID   string
	Year       int
	DispatchID string
}

// TransferSafeguard is a safeguard in force.
type TransferSafeguard struct {
	SafeguardID string
	Kind        string
	Reference   string
	Validity    kernel.ValidityInterval
}

// ContactTransferRegister is a year's register.
type ContactTransferRegister struct {
	Year         int
	Revision     int64
	Persons      int64
	State        string
	Safeguard    *TransferSafeguard
	DispatchKeys []string
	PurgedKeys   int64 `json:",omitempty"` // the year's keys the three-year purge removed (V2.160)
}

// PurgePersonalData is the platform's three-year purge (V2.160; 验收标准_阶段8 八; not a route): at most Limit rows
// recorded, or entered, three years ago or more, on the database's clock.
type PurgePersonalData struct {
	TenantID string
	Limit    int
}

// RegisterPurge says what a purge of the register removed: the year (0: nothing was due) and its keys.
type RegisterPurge struct {
	Year int
	Keys int
}

// PersonalDataPurge is ORG's part of the purge (V2.160): the reads of contacts logged, and the register's contact keys.
type PersonalDataPurge interface {
	PurgeContactAccessLog(ctx context.Context, q PurgePersonalData) (int, error)
	PurgeTransferRegister(ctx context.Context, q PurgePersonalData) (RegisterPurge, error)
}

type ContactTransferRegisterCommands interface {
	ReserveContactTransfers(ctx context.Context, cmd ReserveContactTransfers) (TransferReceipt, error)
	ReleaseContactTransfers(ctx context.Context, cmd ReleaseContactTransfers) (TransferReceipt, error)
	RecordTransferSafeguard(ctx context.Context, cmd RecordTransferSafeguard) (TransferReceipt, error)
}

// ContactTransferOutcome is what the register holds of a dispatch (V2.159): the year it reserved in (0: never), when
// ORG entered the reservation, whether its keys are in force, and its latest outcome ("" when none).
type ContactTransferOutcome struct {
	DispatchID string
	Year       int
	EnteredAt  time.Time
	Held       bool
	Outcome    string
	OutcomeNo  int
}

// GetContactTransferOutcome asks what the register holds of a dispatch.
type GetContactTransferOutcome struct {
	TenantID   string
	DispatchID string
}

// ListHeldContactTransfers asks for the dispatches ORG entered before EnteredBefore whose keys are in force and whose
// latest outcome is neither SENT nor UNKNOWN, oldest first, at most Limit (500).
type ListHeldContactTransfers struct {
	TenantID      string
	EnteredBefore time.Time
	Limit         int
}

// ContactTransferOutcomes is the platform's (not a route; V2.159): the worker records DOC's outcomes, and expires the
// reservations of dispatches left unsent. Recording FAILED or EXPIRED releases the dispatch's reservation in the same
// transaction; after SENT or UNKNOWN it is not released.
type ContactTransferOutcomes interface {
	RecordContactTransferOutcome(ctx context.Context, cmd RecordContactTransferOutcome) (TransferReceipt, error)
	GetContactTransferOutcome(ctx context.Context, q GetContactTransferOutcome) (ContactTransferOutcome, error)
	ListHeldContactTransfers(ctx context.Context, q ListHeldContactTransfers) ([]ContactTransferOutcome, error)
}

type ContactTransferRegisterQueries interface {
	GetContactTransferRegister(ctx context.Context, q GetContactTransferRegister) (ContactTransferRegister, error)
}
