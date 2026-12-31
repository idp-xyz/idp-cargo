package api

import (
	"context"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// SEA V0.2 (sea freight part 1e-i): container visits. A container visit is one use of one container for one ocean
// movement: the container assigned to a planned load unit of the consolidation, the seals applied to it, and the
// record that it is stuffed and sealed, the verified gross mass submitted for it, and the carrier's or the terminal's
// facts about it. OceanDocFacts come later.

// AssignContainer assigns a container to a planned load unit of an OPEN movement of the consolidator's own
// container (SEA_LCL_OWN): its ISO 6346 number (owner code, category, serial and check digit, validated), its
// size-type and, when known, its own tare and maximum gross from the CSC plate or the carrier. A container has one
// live visit in the tenant, and a load unit of a movement one live container. LoadUnitNo is the number PHY gave
// the planned unit; SEA does not ask PHY for it, and RecordStuffingDone checks it against what FUL relays. The
// assignment is dated not before the movement was opened; the visit then has its own history.
// ContainerRoll is one move of a container to another movement of its consolidation (since V2.105).
type ContainerRoll struct {
	RollNo         int
	FromMovementID string
	ToMovementID   string
	Reason         string
	By             string
	At             time.Time
}

// RollContainerToMovement moves a sealed container that is not loaded (STUFFED, VGM_SUBMITTED or GATED_IN) to another
// movement of its consolidation (since V2.105): the carrier rolled it to a later vessel. Open that movement first, on
// the new booking or on the line of the same booking that names the later vessel. The container keeps its number, its
// seals, its VGM, its stuffing and its events; every house loaded in it moves with it, keeping its HBL and the facts
// SEA froze: its entry ends ROLLED_WITH_CONTAINER in the one movement and starts so in the other. A house loaded in this
// container and another cannot sail in two movements and is refused, naming it. Both movements return to OPEN when
// FINAL, and are finalized again each on its own. A container the carrier reported loaded is refused until an operator
// finds that it was not and releases the report (AcceptCarrierLoadingConflict, since V2.202). ExpectedRevision is the
// visit's.
type RollContainerToMovement struct {
	CommandID        string
	TenantID         string
	ActorID          string
	VisitID          string
	ExpectedRevision int64
	ToMovementID     string
	Reason           string
	OccurredAt       time.Time
}

// PlateCorrection is one correction of a container's tare and maximum gross mass, or their first record (since V2.198):
// From is what was recorded before, 0 and empty when they were not known.
type PlateCorrection struct {
	CorrectionNo   int
	FromTareKg     int64
	FromMaxGrossKg int64
	FromSource     string
	ToTareKg       int64
	ToMaxGrossKg   int64
	ToSource       string
	Reason         string
	RecordedBy     string
	RecordedAt     time.Time
}

// CorrectContainerPlate puts right the tare and the maximum gross mass recorded for a container, or records them when
// they were not known at the assignment, with a reason (since V2.198). A VGM is held against them. A VGM asserted before
// stays as it was stated; when it does not fit the corrected plate, that is a pending item of the movement
// (VGM_OUTSIDE_PLATE), and a FINAL movement returns to OPEN, until another is asserted or the plate is corrected again.
// Of a container loaded on board it is a warning only.
type CorrectContainerPlate struct {
	CommandID        string
	TenantID         string
	ActorID          string
	VisitID          string
	ExpectedRevision int64
	TareKg           int64
	MaxGrossKg       int64  // over the tare
	PlateSource      string // PlateCSC or PlateCarrier
	Reason           string
	OccurredAt       time.Time
}

type AssignContainer struct {
	CommandID       string
	TenantID        string
	ActorID         string
	VisitID         string
	MovementID      string
	LoadUnitNo      int
	ContainerNumber string // such as CSQU3054383; trimmed and written in capital letters
	SizeType        string // ISO 6346 size-type, such as 22G1
	TareKg          int64  // 0 when the plate is not known yet
	MaxGrossKg      int64
	PlateSource     string // PlateCSC or PlateCarrier, with the plate data
	OccurredAt      time.Time
}

// RecordContainerSeal records a seal applied to the container: its number, the party that applied it (the
// carrier, the shipper or customs), when, and the source it was read from. A further seal replaces the current
// one, which stays as history (a customs inspection reseals).
type RecordContainerSeal struct {
	CommandID        string
	TenantID         string
	ActorID          string
	VisitID          string
	ExpectedRevision int64
	Number           string // capital letters and digits with single spaces, hyphens or slashes inside, 35 at most
	Party            string // SealCarrier, SealShipper or SealCustoms
	AppliedAt        time.Time
	Source           string
	OccurredAt       time.Time
}

// AcceptCarrierLoadingConflict releases the conflict between SEA's records and a carrier's loading report at a reseal
// (V2.89): the pending item GATED_IN_BEFORE_RESEAL that is raised only because the carrier reported a loading (naming
// the container, or naming none while it is the movement's only live container) dated before PHY sealed the container
// again, while the container's own events show neither a loading nor a stay at the terminal then. The operator, having
// checked that the container was not loaded, states a Reason (at most 500 characters, required), which is kept with who
// and when; the item then reads as a warning. The release covers that report against that seal of PHY's and nothing
// else: sealed again, or reported again, it conflicts anew. It is accepted while the
// movement is OPEN, on a container that has such an item; an item raised by the container's own loading or by its
// gate-in with no return cannot be released this way. The receipt names the release (ReleaseNo).
//
// Since V2.202 a released report counts as no loading (OceanCarrierFact.Released): the facts published next do not date
// the container or the movement on board by it, the container may roll to another movement (RollContainerToMovement),
// and it achieves no milestone. The facts published before stay as they are. A container loaded after all is dated by
// its own loading or by another report of the carrier's.
//
// Since V2.100 the release reads SEA's settings of the movement's legal entity (S1, in one transaction, under the
// tenant's settings lock in shared mode): under SUPERVISOR_ONLY the actor needs the permission
// SuperviseCarrierConflicts as well, granted by name only, and without it the release is refused (ErrUnauthorized) with
// the way out, that a supervisor releases it; under WITH_REASON, the standard, nothing more is asked. The release
// records the settings version and the value of S1 it was decided under (CarrierConflictRelease), and a release made
// before a change of S1 keeps its validity. The final declaration (FinalizeOceanDocFacts) is held back by an unreleased
// conflict under both values; it reads no settings.
type AcceptCarrierLoadingConflict struct {
	CommandID        string
	TenantID         string
	ActorID          string
	VisitID          string
	ExpectedRevision int64
	Reason           string
	OccurredAt       time.Time
}

// RecordStuffingDone records that an assigned container is stuffed and sealed. A seal must be recorded, and the
// movement's live houses must carry, as FUL relays it from PHY (OD-2), one sealed stuffing of the visit's load
// unit; refresh the houses first when FUL has newer evidence. The visit keeps PHY's stuffing and becomes STUFFED:
// its container is then named in the houses' per-container breakdown. It is dated not before PHY sealed.
//
// PHY keeps the seal it closed the stuffing with as it was keyed, and the size-type of the unit it planned; neither
// is corrected there once the container is sealed. When that seal is none of the visit's seals (compared by
// letters and digits alone, whatever the case and the separators) or that size-type is not the visit's, the command
// is refused unless it states a DifferenceReason, which the visit keeps. A container assigned to the wrong unit is
// released and assigned again instead. Without a difference a reason is refused.
type RecordStuffingDone struct {
	CommandID        string
	TenantID         string
	ActorID          string
	VisitID          string
	ExpectedRevision int64
	DifferenceReason string // only when PHY's seal or size-type differs from the container's (500 characters)
	OccurredAt       time.Time
}

// ReleaseContainer gives an assigned container back unused, with a reason; its number and its load unit are free
// for another visit. A stuffed container is not released.
type ReleaseContainer struct {
	CommandID        string
	TenantID         string
	ActorID          string
	VisitID          string
	ExpectedRevision int64
	Reason           string
	OccurredAt       time.Time
}

// AssertVgm states the verified gross mass of a stuffed container (SOLAS): the mass, method 1 (the packed container
// weighed) or method 2 (cargo, packing and tare), the responsible party — the shipper named on the master bill,
// which for the consolidator's own container is the forwarder — and the authorised signatory's name. The mass is a
// positive weight and, where the plate is known, not below its tare nor over its maximum gross (V2.198). It is not the cargo's net weight and not a sum
// of declared weights. The business time is the submission. After the current voyage's VGM cut-off it needs a late
// reason; without a cut-off, or while still before it, a reason is refused. A further assertion while one is already
// submitted supersedes it. The name is personal data: it is stored apart, a visit never carries it, and a read states
// a restricted purpose (ReadVgmSignatory).
type AssertVgm struct {
	CommandID                string
	TenantID                 string
	ActorID                  string
	VisitID                  string
	ExpectedRevision         int64
	Mass                     kernel.Quantity // grams, kilograms or tonnes
	Method                   string          // VgmMethod1 or VgmMethod2
	ResponsiblePartyID       string
	ResponsiblePartyRevision int64
	DeterminedAt             time.Time
	LateReason               string
	Signatory                string // the authorised person's name, 100 characters at most
	OccurredAt               time.Time
}

// RecordContainerEvent records a carrier or terminal fact about the container: the empty container released or picked
// up, its arrival at the CFS, its gate-in, its return from the terminal, its loading on board, or a roll to another
// vessel. It never moves a house. A container is gated in only once its verified gross mass is submitted, and loaded
// only once it is gated in. GATE_OUT_TERMINAL is the full container taken back out of the terminal to the forwarder's
// warehouse: it is accepted only while the container is gated in, returns the visit to VGM_SUBMITTED and is refused on
// a loaded container (handled outside the system).
// Stuffing is recorded by RecordStuffingDone. The source reference is recorded once: the same message again returns
// the same event and leaves the revision, and the same reference with other content is refused. Location is the
// UN/LOCODE where the fact happened. HappenedAt is when it happened; OccurredAt is when it is recorded. A loading
// that changes the on-board date the movement's published facts state returns a FINAL movement to OPEN.
type RecordContainerEvent struct {
	CommandID        string
	TenantID         string
	ActorID          string
	VisitID          string
	ExpectedRevision int64
	Kind             string
	Location         kernel.LocationCode
	HappenedAt       time.Time
	Source           string
	Reference        string
	OccurredAt       time.Time
}

// RecordVgmResponse records the carrier's answer to the latest assertion, once: accepted or rejected, with the
// source the answer was read from, not before the assertion was submitted. The visit stays VGM_SUBMITTED. Accepting
// it leaves a FINAL movement FINAL; rejecting it returns that movement to OPEN.
type RecordVgmResponse struct {
	CommandID        string
	TenantID         string
	ActorID          string
	VisitID          string
	ExpectedRevision int64
	Response         string // VgmAccepted or VgmRejected
	Source           string
	OccurredAt       time.Time
}

// VisitCommands is SEA's command entry point for container visits. Their receipts name the visit (VisitID) and,
// for a seal, its number in the visit's history (SealNo), for a verified gross mass the assertion's version
// (AssertionNo).
type VisitCommands interface {
	AssignContainer(ctx context.Context, cmd AssignContainer) (Receipt, error)
	RecordContainerSeal(ctx context.Context, cmd RecordContainerSeal) (Receipt, error)
	RecordStuffingDone(ctx context.Context, cmd RecordStuffingDone) (Receipt, error)
	ReleaseContainer(ctx context.Context, cmd ReleaseContainer) (Receipt, error)
	AssertVgm(ctx context.Context, cmd AssertVgm) (Receipt, error)
	RecordVgmResponse(ctx context.Context, cmd RecordVgmResponse) (Receipt, error)
	RecordContainerEvent(ctx context.Context, cmd RecordContainerEvent) (Receipt, error)
	AcceptCarrierLoadingConflict(ctx context.Context, cmd AcceptCarrierLoadingConflict) (Receipt, error)
	// RollContainerToMovement moves a sealed container that is not on board to another movement of its consolidation
	// (V2.105; in the interface since V2.108).
	RollContainerToMovement(ctx context.Context, cmd RollContainerToMovement) (Receipt, error)
	CorrectContainerPlate(ctx context.Context, cmd CorrectContainerPlate) (Receipt, error)
}

// Actions of container visits; the subject is the visit.
const (
	ActionAssignContainer              = "AssignContainer"
	ActionRollContainerToMovement      = "RollContainerToMovement"
	ActionCorrectContainerPlate        = "CorrectContainerPlate"
	ActionRecordContainerSeal          = "RecordContainerSeal"
	ActionRecordStuffingDone           = "RecordStuffingDone"
	ActionReleaseContainer             = "ReleaseContainer"
	ActionAssertVgm                    = "AssertVgm"
	ActionRecordVgmResponse            = "RecordVgmResponse"
	ActionRecordContainerEvent         = "RecordContainerEvent"
	ActionAcceptCarrierLoadingConflict = "AcceptCarrierLoadingConflict"
	ActionReadVgmSignatory             = "ReadVgmSignatory"
	ActionFindPersonalData             = "FindPersonalData" // where a person signed, for a personal data request (V2.172): by name
	ActionReadVgmSignatoryLog          = "ReadVgmSignatoryAccess"
)

// Visit states, seal parties and plate sources.
const (
	VisitAssigned = "ASSIGNED"
	VisitStuffed  = "STUFFED"
	VisitVGM      = "VGM_SUBMITTED"
	VisitGatedIn  = "GATED_IN"
	VisitLoaded   = "LOADED"
	VisitReleased = "RELEASED"

	EventEmptyReleased = "EMPTY_RELEASED"
	EventEmptyPickedUp = "EMPTY_PICKED_UP"
	EventArrivedAtCFS  = "ARRIVED_AT_CFS"
	EventGateIn        = "GATE_IN_TERMINAL"
	EventGateOut       = "GATE_OUT_TERMINAL"
	EventLoaded        = "LOADED_ON_BOARD"
	EventRolled        = "ROLLED"

	VgmMethod1 = "METHOD_1" // the packed container was weighed
	VgmMethod2 = "METHOD_2" // cargo, packing and tare were summed

	VgmAccepted = "ACCEPTED"
	VgmRejected = "REJECTED"

	SealCarrier = "CARRIER"
	SealShipper = "SHIPPER"
	SealCustoms = "CUSTOMS"

	PlateCSC     = "CSC_PLATE"
	PlateCarrier = "CARRIER"
)

// ContainerSeal is a seal of a container visit.
type ContainerSeal struct {
	SealNo     int
	Number     string
	Party      string
	AppliedAt  time.Time
	Source     string
	RecordedBy string
	RecordedAt time.Time
}

// CarrierConflictRelease is an operator's release of a conflict with a carrier's loading report: the report (its fact
// number on the movement MovementID, which the container may have left since), PHY's seal and when it was sealed, the
// reason, who and when.
type CarrierConflictRelease struct {
	ReleaseNo   int
	MovementID  string // since V2.202
	FactNo      int
	PHYSeal     string
	PHYSealedAt time.Time
	Reason      string
	RecordedBy  string
	RecordedAt  time.Time
	// SettingsVersion is the version of SEA's settings the release was decided under and S1 the value of S1 it gave
	// (S1SupervisorOnly or S1WithReason); 0 and empty for a release made before V2.100.
	SettingsVersion int
	S1              string
}

// ContainerVisit is a container visit with its seals, latest first.
type ContainerVisit struct {
	TenantID        string
	VisitID         string
	Revision        int64
	MovementID      string
	ConsolidationID string
	LoadUnitNo      int
	ContainerNumber string
	SizeType        string
	TareKg          int64 // 0 when not recorded
	MaxGrossKg      int64
	PlateSource     string
	Status          string
	SealNumber      string // the current seal; empty before one is recorded
	SealParty       string
	Seals           []ContainerSeal
	Assertions      []VgmAssertion           // latest first; none carries the signatory's name
	Events          []ContainerEvent         // latest first
	Releases        []CarrierConflictRelease // latest first
	// Rolls are the container's moves to another movement of its consolidation (since V2.105), latest first: who, when,
	// why, from which movement to which. MovementID is the movement it is in now.
	Rolls []ContainerRoll
	// PlateCorrections are the corrections of the tare and the maximum gross (since V2.198), latest first; TareKg,
	// MaxGrossKg and PlateSource are what holds now.
	PlateCorrections []PlateCorrection
	ExecutionID      string // PHY's stuffing of the unit, once STUFFED
	// DifferenceReason is why the container was taken as stuffed although PHY's seal or size-type differed.
	DifferenceReason string
	StuffedAt        time.Time
	ReleaseReason    string
	ReleasedAt       time.Time
	AssignedBy       string
	AssignedAt       time.Time
	// LastChangeAt is the business time of the container's last change: no seal is followed onto it at an earlier one
	// (V2.191). For the callers in this process; no route answers it.
	LastChangeAt time.Time `json:"-"`
}

// Queries of container visits.
type (
	GetContainerVisit struct{ TenantID, VisitID string }
	// ListContainerVisits lists a movement's visits in the order they were assigned, released ones included.
	ListContainerVisits struct{ TenantID, MovementID string }
	// FindLiveContainerVisit asks which live visit holds a container number in the tenant.
	FindLiveContainerVisit struct{ TenantID, ContainerNumber string }
)

// VisitQueries is SEA's read side for container visits. An unknown visit, or a number without a live visit,
// yields ErrNotFound.
type VisitQueries interface {
	GetContainerVisit(ctx context.Context, q GetContainerVisit) (ContainerVisit, error)
	ListContainerVisits(ctx context.Context, q ListContainerVisits) ([]ContainerVisit, error)
	FindLiveContainerVisit(ctx context.Context, q FindLiveContainerVisit) (ContainerVisit, error)
}

// Published event types of container visits; their subject is the visit, and they name its movement.
// ContainerEventRecorded carries the kind of the event as its reason: ContainerEventStuffed in V0.2.
const (
	ContainerAssigned      = "ContainerAssigned.v1"
	SealRecorded           = "SealRecorded.v1"
	ContainerEventRecorded = "ContainerEventRecorded.v1"
	ContainerReleased      = "ContainerReleased.v1"
	// CarrierLoadingConflictReleased names the release (release_no) of a conflict with a carrier's loading report.
	CarrierLoadingConflictReleased = "CarrierLoadingConflictReleased.v1"
	ContainerPlateCorrected        = "ContainerPlateCorrected.v1" // the plate and the reason are read on the visit (V2.198)
	VgmAsserted                    = "VgmAsserted.v1"
	VgmResponseRecorded            = "VgmResponseRecorded.v1"

	ContainerEventStuffed = "STUFFED"
)

// ContainerEvent is a carrier or terminal fact about a container visit. Latest first on the visit.
type ContainerEvent struct {
	EventNo    int
	Kind       string
	Location   kernel.LocationCode
	HappenedAt time.Time
	Source     string
	Reference  string
	RecordedBy string
	RecordedAt time.Time
}

// VgmAssertion is one version of a container's verified gross mass. It has no signatory: that name is read, and
// logged, through ReadVgmSignatory.
type VgmAssertion struct {
	Version                  int
	MassGrams                int64
	Method                   string
	ResponsiblePartyID       string
	ResponsiblePartyRevision int64
	DeterminedAt             time.Time
	SubmittedAt              time.Time
	LateReason               string
	RecordedBy               string
	RecordedAt               time.Time
	Response                 string
	ResponseSource           string
	RespondedAt              time.Time
	ResponseBy               string
}

// ReadVgmSignatory reads the authorised person's name for one assertion. Purpose is a customs audit, a legal claim
// or the person's own request (kernel.PurposeCustomsAudit, PurposeLegalClaim, PurposeDataSubjectRequest). The read
// is logged with the actor and the purpose, and the log is kept three years.
type ReadVgmSignatory struct {
	TenantID string
	ActorID  string
	VisitID  string
	Version  int
	Purpose  string
}

// VgmSignatory is the name. It is not part of a container visit.
type VgmSignatory struct{ Name string }

// ReadVgmSignatoryAccess lists the logged reads of one assertion, newest first. An entry has no name.
type ReadVgmSignatoryAccess struct {
	TenantID string
	ActorID  string
	VisitID  string
	Version  int
}

// VgmSignatoryAccess is one logged read.
type VgmSignatoryAccess struct {
	AccessID   string
	ActorID    string
	Purpose    string
	RecordedAt time.Time
}

// VgmQueries reads a signatory's name, which is logged, and the log of those reads.
type VgmQueries interface {
	ReadVgmSignatory(ctx context.Context, q ReadVgmSignatory) (VgmSignatory, error)
	ReadVgmSignatoryAccess(ctx context.Context, q ReadVgmSignatoryAccess) ([]VgmSignatoryAccess, error)
}

// FindPersonalData asks where a person signed VGM assertions, by the names (normalized) a personal data request gives
// (V2.172); phones and e-mails are not kept with a signatory.
type FindPersonalData struct {
	TenantID string
	ActorID  string
	Values   kernel.PersonalDataValues
}

// PersonalDataQueries is SEA's side of personal data requests (V2.172).
type PersonalDataQueries interface {
	FindPersonalData(ctx context.Context, q FindPersonalData) ([]kernel.PersonalDataHit, error)
}
