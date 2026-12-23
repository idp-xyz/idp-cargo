package api

import (
	"context"
	"time"

	"go.idp.xyz/idp-cargo/internal/kernel"
)

// PHY V0.2: the physical facts of a consolidation's houses. A cargo lot (CargoWise: the receipt of a house at
// the warehouse) holds what was received, measured and screened of a house at one facility, and the
// differences against FUL's plan; a load execution tenders the houses of an AIR_CONSOL to the airline terminal
// or of a SEA_LCL_COLOAD to the co-loader's CFS, with the carrier's evidence afterwards. Every fact carries its
// evidence; corrections are reversal lines and new versions. Stuffing a container and building up a ULD come
// with load units. TenantID and ActorID must come from a verified principal; OccurredAt lies within the record
// window before PHY records the command (T1).

// Facility is where cargo is received or tendered: the UN/LOCODE of the place and the facility's code there
// (the forwarder's warehouse, a CFS, the airline terminal).
type Facility struct {
	Location kernel.LocationCode
	Code     string
}

// Evidence is the external evidence of a physical fact: its source (a scan device, a CFS tally, the airline
// terminal, the airport security station), the source's reference, when it occurred, and the SHA-256 of the
// raw payload where there is one.
type Evidence struct {
	Source     string
	Reference  string
	SHA256     string
	OccurredAt time.Time
}

// Pack conditions, measurement methods, screening outcomes and discrepancy resolutions.
const (
	ConditionGood    = "GOOD"
	ConditionDamaged = "DAMAGED"
	ConditionWet     = "WET"
	ConditionOpened  = "OPENED"

	MethodScale          = "SCALE"
	MethodDimensioner    = "DIMENSIONER"
	MethodCFSTally       = "CFS_TALLY"
	MethodTerminalWeight = "TERMINAL_WEIGHT"

	ScreeningPassed      = "PASSED"
	ScreeningFailed      = "FAILED"
	ScreeningPending     = "PENDING"
	ScreeningNotRequired = "NOT_REQUIRED"

	ResolvedByReplan   = "FUL_REPLANNED" // FUL's plan now equals what was received (SHORT or OVER)
	ResolvedByAccepted = "ACCEPTED"      // with a reason
	ResolvedByClaim    = "CLAIM_OPENED"  // with the claim's reference
)

// ReceiveCargo opens a cargo lot for a shipment FUL reports PLANNED, with its first receipt line
// (ExpectedRevision 0), or adds a receipt line to the lot while it is receiving. One lot per shipment and
// facility is in force; cargo may arrive before its house is attached.
type ReceiveCargo struct {
	CommandID        string
	TenantID         string
	ActorID          string
	LotID            string
	ShipmentID       string
	Facility         Facility
	ExpectedRevision int64
	Packs            int64
	PackageType      string // UN/ECE Recommendation 21
	Condition        string
	Evidence         Evidence
	OccurredAt       time.Time
}

// PackageGroup is a count of packages of one type and size, in millimetres.
type PackageGroup struct {
	Count       int64
	PackageType string
	LengthMM    int64
	WidthMM     int64
	HeightMM    int64
}

// RecordCargoMeasurement adds a measurement version of the whole lot, in the plan's weight unit and, where the
// plan declares a volume, its volume unit.
type RecordCargoMeasurement struct {
	CommandID        string
	TenantID         string
	ActorID          string
	LotID            string
	ExpectedRevision int64
	GrossWeight      kernel.Quantity
	Volume           kernel.Quantity // zero when not measured
	PackageGroups    []PackageGroup
	Method           string
	Evidence         Evidence
	OccurredAt       time.Time
}

// RecordScreeningResult records the screening result of an AIR lot, as external evidence of the screening
// party (the airport security station; CN-7). A FAILED result holds every tender with live packs of the lot.
type RecordScreeningResult struct {
	CommandID        string
	TenantID         string
	ActorID          string
	LotID            string
	ExpectedRevision int64
	Outcome          string
	Screener         string // the screening party's reference
	Method           string // a method code, such as XRAY or ETD
	Reference        string // the screening certificate or record number
	Evidence         Evidence
	OccurredAt       time.Time
}

// DangerousGoodsItem is a dangerous article on a lot (V2.175): its UN number (UN and four digits), class or division
// (1.4S for division 1.4, compatibility group S), up to three other subsidiary hazards, packing group (I, II, III or
// none) and whether it flies on cargo aircraft only.
type DangerousGoodsItem struct {
	UNNumber          string
	Class             string
	Subsidiary        []string `json:",omitempty"`
	PackingGroup      string   `json:",omitempty"`
	CargoAircraftOnly bool
}

// RecordDangerousGoods records the dangerous goods the warehouse finds marked on a lot's packages, with the shipper's
// declaration (DGD) as evidence, replacing the record in force; no items says the lot holds none (V2.175;
// 验收标准_阶段10 四之二). phy:RecordDangerousGoods is granted by name. A ULD's completion checks the dangerous goods in
// force on its lots (CompleteBuildUp).
type RecordDangerousGoods struct {
	CommandID        string
	TenantID         string
	ActorID          string
	LotID            string
	ExpectedRevision int64
	Items            []DangerousGoodsItem
	Evidence         Evidence
	OccurredAt       time.Time
}

// CompleteReceipt ends receiving against FUL's current LoadIntent v1: short, over and damaged packs and a
// gross weight or volume beyond tolerance (5 % and 10 %) are recorded as discrepancies, never as a change of the
// plan (C4). The lot needs a measurement.
type CompleteReceipt struct {
	CommandID        string
	TenantID         string
	ActorID          string
	LotID            string
	ExpectedRevision int64
	OccurredAt       time.Time
}

// ResolveCargoDiscrepancy resolves an open discrepancy of a lot: FUL_REPLANNED once FUL's plan equals the packs
// received (FUL changed the parts, F1), ACCEPTED with a reason, or CLAIM_OPENED with the claim's reference.
type ResolveCargoDiscrepancy struct {
	CommandID        string
	TenantID         string
	ActorID          string
	LotID            string
	ExpectedRevision int64
	DiscrepancyNo    int
	Resolution       string
	Reference        string
	Reason           string
	OccurredAt       time.Time
}

// RecordConditionChange records a change of condition of packs of an open lot (V2.138; the owner's seventeenth decision D
// and twentieth decision): Packs of the combination From that the lot holds become To, found at FoundAt (where they were
// found so, not where it was caused), with evidence. A condition is GOOD or a combination of DAMAGED, OPENED and WET in
// that order joined by "+" (as "DAMAGED+WET"). A change that takes any anomaly away waits for another person's review
// (ReviewConditionChange); one that only adds anomalies is in effect at once and waits for a claim decision
// (RecordConditionClaim), a to-do that does not block. The receipt's ItemNo is the change's number.
type RecordConditionChange struct {
	CommandID        string
	TenantID         string
	ActorID          string
	LotID            string
	ExpectedRevision int64
	Packs            int64
	From             string
	To               string
	FoundAt          string
	Evidence         Evidence
	OccurredAt       time.Time
	// ExecutionID and LineNo (since V2.140; the owner's twentieth decision, 4) name the load line whose packs on board
	// changed: the line's packs and the lot's move together. It is recorded while the lot is open, whoever holds the
	// cargo; the change shows whether it was found after the execution left our hands (the twenty-second decision, 1).
	// Without them the change takes packs certainly not loaded.
	ExecutionID string `json:",omitempty"`
	LineNo      int    `json:",omitempty"`
}

// ReviewConditionChange confirms, or rejects with a note, a change of condition that takes an anomaly away, by another
// person than the one who recorded it (PHY_CONDITION_REVIEWER); a confirmed change takes effect (V2.138).
type ReviewConditionChange struct {
	CommandID        string
	TenantID         string
	ActorID          string
	LotID            string
	ExpectedRevision int64
	ChangeNo         int
	Confirm          bool
	Note             string `json:",omitempty"`
	OccurredAt       time.Time
}

// RecordConditionClaim records the claim decision on a change of condition in effect that adds an anomaly (V2.138):
// CLAIM with the claim's Reference, or NO_CLAIM with the reason in Note. Its to-do is gone; the decision stays in the
// lot's history.
type RecordConditionClaim struct {
	CommandID        string
	TenantID         string
	ActorID          string
	LotID            string
	ExpectedRevision int64
	ChangeNo         int
	Decision         string
	Reference        string `json:",omitempty"`
	Note             string `json:",omitempty"`
	OccurredAt       time.Time
}

// CloseCargoLot closes a received lot without open discrepancies once every received pack is loaded, or the
// packs not loaded are accounted for by FUL: its plan of the shipment equals what was loaded, or the shipment
// is cancelled and nothing of it is loaded.
type CloseCargoLot struct {
	CommandID        string
	TenantID         string
	ActorID          string
	LotID            string
	ExpectedRevision int64
	OccurredAt       time.Time
}

// Load execution kinds: a TENDER of loose cargo or of a co-load's houses, or the STUFFING of a planned container
// (PHY V0.3), whose closing evidence is the container's seal (source EvidenceSeal, the seal number as reference).
const (
	ExecutionTender   = "TENDER"
	ExecutionStuffing = "STUFFING"
	ExecutionBuildUp  = "BUILD_UP" // V2.122: the build-up of a planned ULD; handed over whole from V2.123

	EvidenceSeal = "SEAL"
)

// Load execution states.
const (
	ExecutionOpen    = "OPEN"
	ExecutionLoading = "LOADING"
	ExecutionOnHold  = "ON_HOLD"
	ExecutionClosed  = "CLOSED"
	// ExecutionRework is a sealed STUFFING opened for rework (OpenStuffingForRework): the same execution, its seal
	// broken and kept in its reworks, unloaded by whole houses (UnloadHouseForRework) until it is sealed again with a
	// new seal (CloseLoadExecution: CLOSED) or, with no live packs, given up (CancelLoadExecution: CANCELLED). The unit
	// is IN_USE while its stuffing is in REWORK.
	ExecutionRework = "REWORK"
	// ExecutionCancelled is a stuffing given up with no live packs (CancelLoadExecution), terminal and kept as history.
	ExecutionCancelled = "CANCELLED"
)

// Reversal reasons, hold reasons and carrier facts.
const (
	ReversalUnstuffed            = "UNSTUFFED"
	ReversalOffloadedByForwarder = "OFFLOADED_BY_FORWARDER"
	ReversalMisloaded            = "MISLOADED"

	HoldScreeningFailed = "SECURITY_SCREENING_FAILED" // placed by PHY on a FAILED screening result
	HoldDGQuery         = "DG_QUERY"
	HoldCustoms         = "CUSTOMS_HOLD"
	HoldOverweight      = "OVERWEIGHT"
	HoldDamage          = "DAMAGE"

	CarrierAccepted      = "ACCEPTED"
	CarrierManifested    = "MANIFESTED"
	CarrierDeparted      = "DEPARTED"
	CarrierOffloaded     = "OFFLOADED"
	CarrierArrived       = "ARRIVED"
	CarrierLoadedOnBoard = "LOADED_ON_BOARD"

	LoadConflict  = "LOAD_CONFLICT" // more pieces than tendered
	LoadOffloaded = "OFFLOADED"     // the carrier offloaded pieces
)

// OpenLoadExecution opens a load execution at a facility of the consolidation's origin:
//   - a TENDER of an AIR_CONSOL or SEA_LCL_COLOAD consolidation, OPEN or CLOSED, at the airline terminal or the
//     co-loader's CFS; it names no load unit;
//   - the STUFFING of a planned container (LoadUnitNo) of a CLOSED SEA_LCL_OWN consolidation, at the forwarder's
//     CFS (PHY V0.3). A unit has at most one stuffing that is not cancelled (CancelLoadExecution gives up an
//     empty one);
//     its cargo is checked against the unit's limits as it is stuffed: a
//     line taking the container, its tare and cargo, over the default maximum gross, or its cargo over the capacity,
//     is recorded and holds the execution (OVERWEIGHT), which a release with its evidence (such as the plate)
//     lifts. Weights are in GRM, KGM or TNE and volumes in CMQ, DMQ, LTR or MTQ.
type OpenLoadExecution struct {
	CommandID       string
	TenantID        string
	ActorID         string
	ExecutionID     string
	ConsolidationID string
	Kind            string // ExecutionTender, ExecutionStuffing or ExecutionBuildUp (V2.122)
	Facility        Facility
	LoadUnitNo      int // the planned container a STUFFING fills, the planned ULD a BUILD_UP fills
	OccurredAt      time.Time
}

// StartLoading starts loading an OPEN execution.
type StartLoading struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ExecutionID      string
	ExpectedRevision int64
	OccurredAt       time.Time
}

// RecordCargoLoaded records packs of a lot tendered under the house's live membership in the execution's
// consolidation. The lot's live loaded packs never exceed its received packs, nor the house's its planned packs
// (CONSERVATION_VIOLATION). GrossWeight and Volume are measured for the line, or zero to apportion them from the
// lot's latest measurement. Packs of a lot whose screening FAILED are recorded and hold the execution.
type RecordCargoLoaded struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ExecutionID      string
	ExpectedRevision int64
	LotID            string
	Packs            int64
	GrossWeight      kernel.Quantity
	Volume           kernel.Quantity
	Evidence         Evidence
	OccurredAt       time.Time
	// Condition (since V2.139; the owner's seventeenth decision C) is the combination the packs are in: named when the lot
	// holds packs in two or more, else the lot's one; within what the lot holds free in it.
	Condition string `json:",omitempty"`
}

// StateLoadLineCondition gives a line loaded before V2.139 the combinations its packs on board are in, once (V2.139; the
// owner's twentieth decision, 3): a lot holding packs in two or more takes no transfer while its loaded packs state none
// (PHY_CONDITION_UNSTATED). Condition states all of them in one combination; Conditions (since V2.140; the twenty-first
// decision, 1) state them by combination, adding up to the line's packs on board. Each stays within what the lot holds
// in that combination. A wrong statement is corrected (CorrectLoadLineCondition).
type StateLoadLineCondition struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ExecutionID      string
	ExpectedRevision int64
	LineNo           int
	Condition        string           `json:",omitempty"`
	Conditions       []ConditionCount `json:",omitempty"`
	OccurredAt       time.Time
}

// CorrectLoadLineCondition corrects what a load line that states its combinations holds (V2.140; the owner's twenty-first
// decision, 2): Packs of the line recorded as From are To, for the Reason given. The lot's counts do not move. It takes
// effect once another person confirmed it (ReviewLoadLineCorrection); the receipt's ItemNo is the correction's number.
type CorrectLoadLineCondition struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ExecutionID      string
	ExpectedRevision int64
	LineNo           int
	Packs            int64
	From             string
	To               string
	Reason           string
	OccurredAt       time.Time
}

// ReviewLoadLineCorrection confirms, or rejects with a note, a correction of what a load line holds, by another person
// than the one who recorded it (PHY_CONDITION_REVIEWER) (V2.140).
type ReviewLoadLineCorrection struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ExecutionID      string
	ExpectedRevision int64
	CorrectionNo     int
	Confirm          bool
	Note             string
	OccurredAt       time.Time
}

// RecordCargoUnloaded reverses packs of a load line, while loading or on hold; the line stays.
type RecordCargoUnloaded struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ExecutionID      string
	ExpectedRevision int64
	LineNo           int
	Packs            int64
	Reason           string
	Evidence         Evidence
	// GrossWeight (V2.122) is the unloaded packs' weight as weighed, in the line's unit: packs unloaded from a ULD need it,
	// unless they are the whole of a line weighed by itself; the whole of a line closes with its weight within PHY's
	// weighing tolerance. Not given for a tender or a stuffing.
	GrossWeight kernel.Quantity `json:",omitzero"`
	// Conditions (since V2.140) name how many of the packs unloaded are in each combination: a part of a line that holds
	// two or more needs them; the whole line, or packs of a line in one combination, do not.
	Conditions []ConditionCount `json:",omitempty"`
	OccurredAt time.Time
}

// PlaceLoadExecutionOnHold holds an execution: DG_QUERY, CUSTOMS_HOLD, OVERWEIGHT or DAMAGE, with evidence.
type PlaceLoadExecutionOnHold struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ExecutionID      string
	ExpectedRevision int64
	Reason           string
	Text             string
	Evidence         Evidence
	OccurredAt       time.Time
}

// ReleaseLoadExecutionHold releases a hold with evidence; a screening hold once the lot's latest screening is
// PASSED or NOT_REQUIRED, or its packs are unloaded. Releasing the last hold resumes loading.
type ReleaseLoadExecutionHold struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ExecutionID      string
	ExpectedRevision int64
	HoldNo           int
	Evidence         Evidence
	OccurredAt       time.Time
}

// CloseLoadExecution closes a loading execution with the tender receipt of the airline terminal or the
// co-loader's CFS.
type CloseLoadExecution struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ExecutionID      string
	ExpectedRevision int64
	Evidence         Evidence
	OccurredAt       time.Time
}

// CancelLoadExecution gives up a stuffing that holds no live packs: a STUFFING that is OPEN, LOADING or ON_HOLD with
// nothing loaded, or with every loaded pack unloaded again. The reason is required (500 characters) and the business
// time is not before the execution's last change. The execution becomes CANCELLED: terminal, it keeps its lines,
// reversals and holds as history and takes no further command, and it records who gave it up, when and why
// (LoadExecution). A hold still placed ends with it. The container is PLANNED again: it can take a new stuffing (a new
// execution id) or be removed with RemovePlannedLoadUnit. A stuffing with live packs, a sealed one and a tender are
// refused (ErrRejected); a tender is closed with its receipt, a sealed container stays sealed. The event is
// LoadExecutionCancelled.v1, which carries the load unit; its reason, free text, stays out of it. Authorised as the
// other load execution commands are, on the execution's consolidation (ActionCancelLoadExecution).
type CancelLoadExecution struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ExecutionID      string
	ExpectedRevision int64
	Reason           string
	OccurredAt       time.Time
}

// OpenStuffingForRework opens a sealed container for rework, before the consolidation departs (V2.85, the first step of
// "a house leaves a sealed container"). The execution is a STUFFING in state CLOSED of a CLOSED consolidation (not
// RECONCILED or CANCELLED), no carrier evidence has been recorded on it (the cargo has then left the forwarder's hands)
// and no loading discrepancy is open on it. The reason is required (500 characters) and the business time is not before
// the execution's last change. The execution becomes REWORK, the same execution and never a new one on the unit: its
// seal is broken and kept as history in the execution's Reworks with who asked for the rework (the actor of this
// command), when and why; the execution carries no close facts while it is in REWORK. In REWORK nothing is accepted but
// UnloadHouseForRework, CloseLoadExecution with a new seal, and CancelLoadExecution once no packs are left: no load,
// start, hold, carrier evidence or discrepancy, and no RecordCargoUnloaded. The consolidation is not reopened,
// reconciled or cancelled meanwhile. The event is LoadExecutionReworkOpened.v1, which carries the load unit as its
// item; the reason, free text, stays out of it. The receipt's ItemNo is the number of the rework. Authorised as the
// other load execution commands are, on the execution's consolidation (ActionOpenStuffingForRework). Nothing reads the
// rework yet but PHY's own views: FUL, SEA, DOC and FIN do not know the state, which the README says of each.
type OpenStuffingForRework struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ExecutionID      string
	ExpectedRevision int64
	Reason           string
	OccurredAt       time.Time
}

// UnloadHouseForRework unloads one whole house from a container in REWORK, in one command: every live line of the house
// in this execution is reversed completely, each as a reversal with the reason UNSTUFFED and the evidence of the
// warehouse's confirmation (Evidence), dated OccurredAt, the business date of the unloading. The house must have live
// packs in this execution and in no other execution of the consolidation: a house loaded in more than one container is
// partial unloading, which is refused. A lot of the house that is CLOSED is opened again first (back to RECEIVED, and
// the lot records who, when and the execution and rework that caused it; no other command reopens a lot), which refuses
// a lot while the shipment has another lot in force at its facility. The events are CargoLotReopened.v1 for each lot
// opened again and CargoUnloaded.v1 for each reversal. The house stays attached to the consolidation with nothing
// loaded: it leaves in a later step. Until then the consolidation cannot reconcile (the house's loaded packs are fewer
// than its plan) and FIN reads the house at the stage PLANNED, with no unit entry. The receipt's ItemNo is the number
// of lines reversed.
type UnloadHouseForRework struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ExecutionID      string
	ExpectedRevision int64
	ShipmentID       string
	Evidence         Evidence
	OccurredAt       time.Time
}

// RecordCarrierLoadEvidence records the carrier's status of a closed tender's pieces (OD-4: entered by hand in
// N1), of the master or of one house (ShipmentID), on a flight or voyage. A source reference recorded already
// with the same content is accepted again without change; with other content it is rejected. More pieces than
// tendered are recorded and raise a LOAD_CONFLICT discrepancy; offloaded pieces an OFFLOADED discrepancy.
type RecordCarrierLoadEvidence struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ExecutionID      string
	ExpectedRevision int64
	Fact             string
	ShipmentID       string // empty for the master
	Pieces           int64
	GrossWeight      kernel.Quantity // zero when the carrier gave none
	Transport        string          // flight or voyage; an air flight with its date as IATA writes it, such as MU5101/02DEC (V2.111)
	Evidence         Evidence
	OccurredAt       time.Time
}

// ResolveLoadingDiscrepancy resolves an open loading discrepancy: ACCEPTED with a reason or CLAIM_OPENED with
// the claim's reference.
type ResolveLoadingDiscrepancy struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ExecutionID      string
	ExpectedRevision int64
	DiscrepancyNo    int
	Resolution       string
	Reference        string
	Reason           string
	OccurredAt       time.Time
}

// ReconcileConsolidation reconciles a CLOSED consolidation on its physical facts: FUL reports every live house
// PLANNED at the plan version PHY froze and allocated to the consolidation, and its live loaded packs equal the
// plan (a difference went to another shipment through FUL and the house was refreshed, F1); no load execution
// is open and no discrepancy of the houses' lots or of the executions is open. A reconciled consolidation never
// changes again.
type ReconcileConsolidation struct {
	CommandID        string
	TenantID         string
	ActorID          string
	ConsolidationID  string
	ExpectedRevision int64
	OccurredAt       time.Time
}

// PhysicalCommands is PHY's command entry point for cargo lots and load executions.
type PhysicalCommands interface {
	ReceiveCargo(ctx context.Context, cmd ReceiveCargo) (Receipt, error)
	RecordCargoMeasurement(ctx context.Context, cmd RecordCargoMeasurement) (Receipt, error)
	RecordScreeningResult(ctx context.Context, cmd RecordScreeningResult) (Receipt, error)
	RecordDangerousGoods(ctx context.Context, cmd RecordDangerousGoods) (Receipt, error) // V2.175
	CompleteReceipt(ctx context.Context, cmd CompleteReceipt) (Receipt, error)
	ResolveCargoDiscrepancy(ctx context.Context, cmd ResolveCargoDiscrepancy) (Receipt, error)
	RecordConditionChange(ctx context.Context, cmd RecordConditionChange) (Receipt, error)
	ReviewConditionChange(ctx context.Context, cmd ReviewConditionChange) (Receipt, error)
	RecordConditionClaim(ctx context.Context, cmd RecordConditionClaim) (Receipt, error)
	CloseCargoLot(ctx context.Context, cmd CloseCargoLot) (Receipt, error)
	TransferLotPacks(ctx context.Context, cmd TransferLotPacks) (Receipt, error) // V2.128
	CheckLotTransfer(ctx context.Context, q CheckLotTransfer) error              // V2.128 (八.7d 3)
	OpenLoadExecution(ctx context.Context, cmd OpenLoadExecution) (Receipt, error)
	StartLoading(ctx context.Context, cmd StartLoading) (Receipt, error)
	RecordCargoLoaded(ctx context.Context, cmd RecordCargoLoaded) (Receipt, error)
	RecordCargoUnloaded(ctx context.Context, cmd RecordCargoUnloaded) (Receipt, error)
	StateLoadLineCondition(ctx context.Context, cmd StateLoadLineCondition) (Receipt, error)
	CorrectLoadLineCondition(ctx context.Context, cmd CorrectLoadLineCondition) (Receipt, error) // (V2.140)
	ReviewLoadLineCorrection(ctx context.Context, cmd ReviewLoadLineCorrection) (Receipt, error) // (V2.140)
	PlaceLoadExecutionOnHold(ctx context.Context, cmd PlaceLoadExecutionOnHold) (Receipt, error)
	ReleaseLoadExecutionHold(ctx context.Context, cmd ReleaseLoadExecutionHold) (Receipt, error)
	CloseLoadExecution(ctx context.Context, cmd CloseLoadExecution) (Receipt, error)
	CancelLoadExecution(ctx context.Context, cmd CancelLoadExecution) (Receipt, error)
	OpenStuffingForRework(ctx context.Context, cmd OpenStuffingForRework) (Receipt, error)
	UnloadHouseForRework(ctx context.Context, cmd UnloadHouseForRework) (Receipt, error)
	RecordCarrierLoadEvidence(ctx context.Context, cmd RecordCarrierLoadEvidence) (Receipt, error)
	ResolveLoadingDiscrepancy(ctx context.Context, cmd ResolveLoadingDiscrepancy) (Receipt, error)
}

// ReceiptLine is one immutable receipt of packs into a lot.
type ReceiptLine struct {
	LineNo      int
	Packs       int64
	PackageType string
	Condition   string
	Evidence    Evidence
	ReceivedAt  time.Time // business time
	EnteredAt   time.Time // when PHY recorded it (T1)
	// TransferFromLotID and TransferNo name the source lot and its transfer out when the line is the transfer that
	// opened the lot (V2.128), not a physical receipt.
	TransferFromLotID string `json:",omitempty"`
	TransferNo        int    `json:",omitempty"`
	// TransferWhole (since V2.141; LT-3), on a transfer's line, says whether the transfer took all the source lot then
	// held: only then may the lot carry the source's measure (CARRIED). Nil on a physical receipt.
	TransferWhole *bool `json:",omitempty"`
}

// LotTransfer is a transfer of packs out of a lot to the lot of another shipment (V2.128; 验收标准 八.7c), with the
// reference of the new labels.
type LotTransfer struct {
	TransferNo       int
	ToLotID          string
	ToShipmentID     string
	Packs            int64
	DamagedPacks     int64            `json:",omitempty"`
	DamagedCondition string           `json:",omitempty"`
	Conditions       []ConditionCount `json:",omitempty"` // since V2.139: the packs that moved by combination
	PackageType      string
	LabelReference   string
	Evidence         Evidence
	TransferredAt    time.Time
	EnteredAt        time.Time
	// OperationID (since V2.141; LT-5) is the re-plan operation the transfer was a step of; empty for a transfer made before.
	OperationID string `json:",omitempty"`
}

// Weighing is the weighing of the cartons a transfer moves.
type Weighing struct {
	GrossWeight   kernel.Quantity
	Volume        kernel.Quantity // zero when not measured
	PackageGroups []PackageGroup
	Method        string
	Evidence      Evidence
}

// TransferLotPacks moves received packs of a lot that are not loaded to a new lot ToLotID of another shipment FUL plans,
// at the same facility (V2.128; 验收标准 八.7c): a re-plan's received cartons are not received again. The cartons are
// weighed (Weighing) unless all the lot holds moves, which carries its measure; the source lot's measure of what stays
// is derived from the two weighings. The new lot inherits the source's latest screening, whatever its outcome.
//
// Since V2.141 (LT-5) a transfer names the re-plan operation it is a step of, OperationID: FUL's record of that
// one-step operation must show its step that cut this lot's house done, its step that created ToShipmentID done, and
// its transfer step of this lot issued for this command. The packs that move are within what ToShipmentID plans, which
// is what that operation cut. An operation has one transfer. A transfer that names none, or one that does not answer
// so, is ErrRejected.
type TransferLotPacks struct {
	CommandID        string
	TenantID         string
	ActorID          string
	LotID            string // the source lot
	ExpectedRevision int64
	ToLotID          string
	ToShipmentID     string
	Packs            int64
	// DamagedPacks of the cartons that move are not in good condition, as DamagedCondition: since V2.138 a combination the
	// lot holds them in (a transfer changes no condition), empty for the lot's only one not good. It must be stated (0
	// included) when the lot holds cartons not in good condition (八.7d 1). It moves the cartons not good of one
	// combination; Conditions (since V2.139) moves any.
	DamagedPacks     *int64
	DamagedCondition string
	// Conditions (since V2.139; the V2.138 review, M1) are how many of the packs that move are in each combination, GOOD
	// included, adding up to Packs, each within what the lot holds not loaded in it; given, they replace DamagedPacks and
	// DamagedCondition, and the new lot takes a receipt line per combination.
	Conditions     []ConditionCount `json:",omitempty"`
	PackageType    string           // empty: the type of the lot's first line
	Weighing       *Weighing
	LabelReference string
	Evidence       Evidence
	OperationID    string // since V2.141
	OccurredAt     time.Time
}

// CheckLotTransfer asks whether a transfer the one-step is about to make would be accepted, by the same rule, without
// writing it (V2.128; 验收标准 八.7d 3): with the new shipment's plan (ToPlanPacks of ObligationID) and the source
// shipment's after the cut (SourcePlanPacks) the one-step will make. A refusal is ErrRejected with the reason.
type CheckLotTransfer struct {
	TenantID         string
	ActorID          string
	LotID            string
	ToLotID          string
	ToShipmentID     string
	ToPlanPacks      int64
	SourcePlanPacks  int64
	ObligationID     string
	Packs            int64
	DamagedPacks     *int64
	DamagedCondition string
	Conditions       []ConditionCount `json:",omitempty"` // since V2.139, as TransferLotPacks
	PackageType      string
	Weighing         *Weighing
	LabelReference   string
	Evidence         Evidence
	OccurredAt       time.Time
}

// Measurement is one immutable measurement version of a lot.
type Measurement struct {
	Version       int
	GrossWeight   kernel.Quantity
	Volume        kernel.Quantity
	PackageGroups []PackageGroup
	Method        string // DERIVED and CARRIED after a transfer (V2.128)
	Evidence      Evidence
	MeasuredAt    time.Time
	EnteredAt     time.Time
	TransferNo    int `json:",omitempty"` // a DERIVED measurement's transfer out
	// ReceiptLines (since V2.142) is how many of the lot's receipt lines the measurement is of: those it had then. When
	// the lot has received more lines since its latest measurement (CargoLot.MeasuredBeforeReceipt), no pack of it is
	// loaded by share until it is measured again (PHY_LOT_MEASURED_BEFORE_RECEIPT); packs weighed for themselves are.
	ReceiptLines int
}

// Screening is an immutable screening result.
type Screening struct {
	ResultNo   int
	Outcome    string
	Screener   string
	Method     string
	Reference  string
	Evidence   Evidence
	RecordedAt time.Time
	EnteredAt  time.Time
	// InheritedFromLotID and InheritedFromNo name the source lot's screening a lot opened by a transfer carries (V2.128).
	InheritedFromLotID string `json:",omitempty"`
	InheritedFromNo    int    `json:",omitempty"`
}

// LotReopen records that a closed lot was opened again by the unloading of its house from a container in rework
// (UnloadHouseForRework): the stuffing's execution and the number of its rework, the first reversal of the lot's packs
// in that unloading, the closing it undid (who closed the lot and when) and who reopened it and when (ReopenedAt is the
// business time of the unloading). A lot is reopened by nothing else; CargoLotReopened.v1 is its event.
type LotReopen struct {
	ReopenNo    int
	ExecutionID string
	ReworkNo    int
	ReversalNo  int
	ClosedBy    string
	ClosedAt    time.Time
	ReopenedBy  string
	ReopenedAt  time.Time
	EnteredAt   time.Time
}

// Discrepancy is a difference against the plan found at receipt: SHORT, OVER, DAMAGED (packs, unit PCS),
// WEIGHT_VARIANCE or VOLUME_VARIANCE (in the quantity's unit); Resolution is empty while open.
type Discrepancy struct {
	DiscrepancyNo int
	Kind          string
	Expected      int64
	Observed      int64
	Unit          string
	RaisedAt      time.Time
	Resolution    string
	Reference     string
	Reason        string
	ResolvedAt    time.Time
}

// CargoLot is a house's cargo at a facility: what was received, measured and screened, the plan it was
// compared with, its discrepancies, and its live loaded packs across every load execution.
type CargoLot struct {
	TenantID            string
	LotID               string
	Revision            int64
	ShipmentID          string
	Facility            Facility
	Mode                string
	State               string // RECEIVING, RECEIVED, CLOSED
	ExpectedFULRevision int64
	ExpectedPlanVersion int
	ExpectedPacks       int64
	ExpectedGrossWeight kernel.Quantity
	ExpectedVolume      kernel.Quantity
	ReceivedPacks       int64 // its receipt lines', a transfer in included
	HeldPacks           int64 // what it holds: received less transferred out (V2.128)
	// MeasuredBeforeReceipt (since V2.142) says the lot received packs after its latest measurement: it is to be measured
	// again before any of its packs is loaded by share, or moved to another lot (unless all it holds moves, weighed).
	// Until then packs weighed for themselves are loaded, and the lines on board keep what they carry.
	MeasuredBeforeReceipt bool `json:",omitempty"`
	LoadedPacks           int64
	Screening             string // the latest outcome; empty when none was recorded
	Lines                 []ReceiptLine
	Measurements          []Measurement
	Screenings            []Screening
	Discrepancies         []Discrepancy
	CompletedAt           time.Time
	ClosedAt              time.Time
	Reopens               []LotReopen   // each time the lot was closed and opened again, in order
	Transfers             []LotTransfer // packs transferred out, in order (V2.128)
	// Conditions are the packs it holds by condition combination, the changes in effect counted (V2.138); their sum is
	// HeldPacks.
	Conditions []ConditionCount `json:",omitempty"`
	// ConditionChanges are the changes of condition recorded on its packs, in order (V2.138).
	ConditionChanges []ConditionChange `json:",omitempty"`
	// DangerousGoods are the dangerous goods in force on the lot; DangerousGoodsRecords every record of them, in order
	// (V2.175).
	DangerousGoods        []DangerousGoodsItem   `json:",omitempty"`
	DangerousGoodsRecords []DangerousGoodsRecord `json:",omitempty"`
}

// DangerousGoodsRecord is a record of a lot's dangerous goods (V2.175): its number, the items (none: the lot holds none),
// the shipper's declaration, who recorded it and when.
type DangerousGoodsRecord struct {
	RecordNo   int
	Items      []DangerousGoodsItem
	Evidence   Evidence
	RecordedBy string
	RecordedAt time.Time
}

// ConditionCount is how many packs a lot holds in one condition combination (V2.138).
type ConditionCount struct {
	Condition string
	Packs     int64
}

// ConditionChange is a change of condition of a lot's packs (V2.138). State is IN_EFFECT, AWAITING_REVIEW or REJECTED;
// AwaitingClaim is set while a change in effect that adds an anomaly waits for its claim decision.
type ConditionChange struct {
	ChangeNo       int
	Packs          int64
	From           string
	To             string
	FoundAt        string
	Evidence       Evidence
	RecordedBy     string
	RecordedAt     time.Time
	State          string
	ReviewedBy     string    `json:",omitempty"`
	ReviewedAt     time.Time `json:",omitempty"`
	ReviewNote     string    `json:",omitempty"`
	AwaitingClaim  bool      `json:",omitempty"`
	ClaimDecision  string    `json:",omitempty"`
	ClaimReference string    `json:",omitempty"`
	ClaimNote      string    `json:",omitempty"`
	ClaimBy        string    `json:",omitempty"`
	ClaimAt        time.Time `json:",omitempty"`
	// A change of packs on board (since V2.140) names their load line; FoundAfterHandOver says whether it was found once
	// the execution had left our hands (the ULD handed over, the container sealed, the tender received).
	ExecutionID        string `json:",omitempty"`
	LineNo             int    `json:",omitempty"`
	FoundAfterHandOver *bool  `json:",omitempty"`
}

// The states of a change of condition (V2.138).
const (
	ConditionChangeInEffect       = "IN_EFFECT"
	ConditionChangeAwaitingReview = "AWAITING_REVIEW"
	ConditionChangeRejected       = "REJECTED"
)

// LoadLine is one line of a lot's packs tendered under a house's membership entry. Packs, GrossWeight, Volume and
// MeasurementNo are what it was loaded with and never change. LivePacks, LiveGrossWeight and LiveVolume are what it
// carries now: the one figure every reader takes (a ULD's expected gross and its weighing, the load plan, the cost
// basis, the packing list, the limits).
//
// Since V2.141 a line apportioned from its lot's measure takes its share when it is loaded and again only when what is
// known of its lot's weight changes: the lot is measured again, a transfer out of the lot derives its measure, or packs
// of the lot are loaded weighed for themselves. Allotments are those re-apportionments, in order, the last in force;
// none for a line still at what it was loaded with. Another execution's unload, take-back or load by share, and a
// receipt of more packs, do not change a line.
type LoadLine struct {
	LineNo        int
	ShipmentID    string
	LotID         string
	EntryNo       int
	Packs         int64
	GrossWeight   kernel.Quantity
	Volume        kernel.Quantity
	Basis         string // MEASURED or APPORTIONED
	MeasurementNo int    // the lot's measurement version apportioned from when it was loaded
	// Allotments (since V2.141): see above.
	Allotments []LineAllotment `json:",omitempty"`
	// Condition (since V2.139) is the combination its packs on board are in, when they are in one; Conditions (since
	// V2.140) are its packs on board by combination. Both empty for an older line none was stated for.
	Condition  string           `json:",omitempty"`
	Conditions []ConditionCount `json:",omitempty"`
	// ConditionStatedBy and ConditionStatedAt are who stated an older line's combination, and when (V2.139)
	ConditionStatedBy string     `json:",omitempty"`
	ConditionStatedAt *time.Time `json:",omitempty"`
	LivePacks         int64
	LiveGrossWeight   kernel.Quantity
	LiveVolume        kernel.Quantity
	Evidence          Evidence
	LoadedAt          time.Time
	EnteredAt         time.Time
}

// Causes of a line's re-apportionment (V2.141).
const (
	AllotmentOfMeasurement = "MEASUREMENT"  // its lot measured again, or a transfer out of it deriving its measure
	AllotmentOfWeighedLine = "WEIGHED_LINE" // packs of its lot loaded weighed for themselves
)

// LineAllotment is one re-apportionment of a load line (V2.141): the measurement version of its lot it took its share
// of, why, and the weight and volume of its packs on board then.
type LineAllotment struct {
	AllotmentNo   int
	MeasurementNo int
	Cause         string
	GrossWeight   kernel.Quantity
	Volume        kernel.Quantity `json:",omitzero"`
	AllottedAt    time.Time
	EnteredAt     time.Time
}

// Reversal reverses packs of a load line.
type Reversal struct {
	ReversalNo  int
	LineNo      int
	Packs       int64
	GrossWeight kernel.Quantity
	Volume      kernel.Quantity
	Weighed     kernel.Quantity `json:",omitzero"` // a ULD's unloaded packs as weighed (V2.122)
	// Weighing is the whole of a ULD's line unloaded, weighed against the weight it carried (V2.122): nil when not
	Weighing *UnloadWeighing `json:",omitempty"`
	// Conditions (since V2.140) are the packs it took off its line by combination; none for a line that states none.
	Conditions []ConditionCount `json:",omitempty"`
	Reason     string
	Evidence   Evidence
	ReversedAt time.Time
	EnteredAt  time.Time
}

// LineCorrection is a correction of what a load line holds by combination (V2.140): AWAITING_REVIEW, IN_EFFECT once
// another person confirmed it, or REJECTED.
type LineCorrection struct {
	CorrectionNo int
	LineNo       int
	Packs        int64
	From         string
	To           string
	Reason       string
	RecordedBy   string
	RecordedAt   time.Time
	State        string
	ReviewedBy   string    `json:",omitempty"`
	ReviewedAt   time.Time `json:",omitempty"`
	ReviewNote   string    `json:",omitempty"`
}

// Hold is a hold placed on an execution, and its release.
type Hold struct {
	HoldNo          int
	Reason          string
	LotID           string // the lot that failed screening
	Text            string
	Evidence        Evidence
	PlacedAt        time.Time
	Released        bool
	ReleaseEvidence Evidence
	ReleasedAt      time.Time
}

// CarrierEvidence is the carrier's status of tendered pieces, of the master or of one house.
type CarrierEvidence struct {
	EvidenceNo  int
	Fact        string
	ShipmentID  string // empty for the master
	Pieces      int64
	GrossWeight kernel.Quantity
	Transport   string
	Evidence    Evidence
	RecordedAt  time.Time
	EnteredAt   time.Time
}

// LoadingDiscrepancy is a difference the carrier's evidence shows against the tender; Resolution is empty
// while open.
type LoadingDiscrepancy struct {
	DiscrepancyNo int
	Kind          string // LoadConflict or LoadOffloaded
	EvidenceNo    int
	ShipmentID    string // empty for the master
	Expected      int64  // pieces tendered
	Observed      int64
	RaisedAt      time.Time
	Resolution    string
	Reference     string
	Reason        string
	ResolvedAt    time.Time
}

// Rework is one rework of a sealed stuffing, and with the broken seals of all of them the history of the seals the
// execution carried: who asked for it, when (AskedAt is the business time) and why, the seal that was broken (the whole
// close evidence, with who sealed the container and when), and how it ended: End is empty while the rework is open,
// SEALED when the container was sealed again (EndedBy, EndedAt, NewSealReference) or GIVEN_UP when the stuffing was
// given up with no packs left (EndedBy, EndedAt). FIN will require that whoever confirms an apportionment held back for
// a rework is not AskedBy.
type Rework struct {
	ReworkNo         int
	Reason           string
	AskedBy          string
	AskedAt          time.Time
	AskedEnteredAt   time.Time
	BrokenSeal       Evidence
	BrokenSealedBy   string
	BrokenSealedAt   time.Time
	End              string // empty, ReworkSealed or ReworkGivenUp
	EndedBy          string
	EndedAt          time.Time
	NewSealReference string
}

// How a rework ended.
const (
	ReworkSealed  = "SEALED"
	ReworkGivenUp = "GIVEN_UP"
)

// LoadExecution is a tender of a consolidation's houses with its lines, reversals, holds, the carrier's
// evidence and the discrepancies it raised. TenderedPacks are its live packs.
type LoadExecution struct {
	TenantID        string
	ExecutionID     string
	Revision        int64
	ConsolidationID string
	Kind            string
	Mode            string
	Facility        Facility
	LoadUnitNo      int // the container a STUFFING fills (PHY V0.3)
	State           string
	TenderedPacks   int64 // a tender's or stuffing's live packs; a build-up's none: its packs are staged until handed over (V2.124)
	OpenedAt        time.Time
	StartedAt       time.Time
	ClosedAt        time.Time
	CloseEvidence   Evidence
	// CancelledBy, CancelledAt and CancelReason say who gave up a CANCELLED stuffing, when and why; empty otherwise.
	CancelledBy  string
	CancelledAt  time.Time
	CancelReason string
	// Reworks are the reworks of a stuffing, in order; a stuffing in REWORK has its last one open and no close facts.
	Reworks         []Rework
	Lines           []LoadLine
	Reversals       []Reversal
	Corrections     []LineCorrection `json:",omitempty"` // (V2.140)
	Holds           []Hold
	CarrierEvidence []CarrierEvidence
	Discrepancies   []LoadingDiscrepancy
	// BuildUp is a BUILD_UP's records (V2.122), nil for another kind.
	BuildUp *BuildUp `json:",omitempty"`
}

// GetCargoLot asks for a cargo lot.
type GetCargoLot struct {
	TenantID string
	LotID    string
}

// ListShipmentCargoLots asks for a shipment's cargo lots, closed ones included, by lot id (V2.128).
type ListShipmentCargoLots struct {
	TenantID   string
	ShipmentID string
}

// GetLoadExecution asks for a load execution.
type GetLoadExecution struct {
	TenantID    string
	ExecutionID string
}

// ListLoadExecutions asks for the load executions of a consolidation (since V2.143), cancelled ones included, by
// execution id. A consolidation with none, or one PHY does not know, yields none.
type ListLoadExecutions struct {
	TenantID        string
	ConsolidationID string
}

// ListOpenDiscrepancies asks for open discrepancies of cargo lots and load executions, as a work list: of one
// consolidation (its executions and the lots of its live houses), of one shipment (since V2.132 with an offload the
// carrier reported for the master of an execution that carries it, which names no house), or of the tenant. Limit is 1
// to 200; zero means 50.
type ListOpenDiscrepancies struct {
	TenantID        string
	ConsolidationID string
	ShipmentID      string
	Limit           int
}

// OpenDiscrepancy is a row of ListOpenDiscrepancies: of a cargo lot (LotID) or of a load execution
// (ExecutionID, with its consolidation).
type OpenDiscrepancy struct {
	LotID           string
	ExecutionID     string
	ConsolidationID string
	ShipmentID      string // empty for a master's loading discrepancy
	DiscrepancyNo   int
	Kind            string
	Expected        int64
	Observed        int64
	Unit            string
	RaisedAt        time.Time
}

// GetPhysicalLoadEvidence asks for a shipment's physical facts (PhysicalLoadEvidence v1).
type GetPhysicalLoadEvidence struct {
	TenantID   string
	ShipmentID string
}

// LotEvidence is what PhysicalLoadEvidence v1 tells of one of the shipment's lots: received packs, whether
// receipt was completed, the latest measurement version and screening result, loaded packs and open
// discrepancies.
type LotEvidence struct {
	LotID             string
	Revision          int64
	Facility          Facility
	State             string
	Completed         bool
	ReceivedPacks     int64
	LoadedPacks       int64
	Measurement       Measurement // zero Version when none
	Screening         Screening   // zero ResultNo when none
	OpenDiscrepancies []Discrepancy
}

// TenderEvidence is what PhysicalLoadEvidence v1 tells of a load execution with lines of the shipment: the shipment's
// lines (with their reversals applied); its live packs with their gross weight and volume, lines measured for
// themselves as measured and apportioned lines at their lot's latest measurement (so a terminal weight taken after the
// tender counts; weights and volumes in different units are converted to grams and cubic centimetres before they are
// added, since V2.84; since V2.82 a lot loaded in more than one execution is measured over all of them, so the figures
// of a lot's executions add up to its measure, see below); the pieces of the shipment the carrier's evidence shows
// departed, arrived and offloaded (its own reports, or the master's when they cover the tender); the tender receipt,
// the carrier's evidence of the master and of the shipment, and their open discrepancies. A container's figure for a
// lot is its part of the lot's measure as the lot is loaded now: it can change after the container is sealed, when
// another container loads or unloads packs of the lot, when packs of the lot are measured for themselves elsewhere, or
// when the lot is measured again (a lot of 6 packs at 301 kg with 5 packs in a sealed container reads 250 kg there, and
// 251 kg once a second container takes the sixth pack). The digest of the packing list changes with it. The digest is
// there for a reader that keeps it (none does yet: the step that holds an apportionment back while a container is
// reworked will). FIN's close comparison today notices a moved figure because the house's recorded quantity differs
// from the one PHY's basis gives now, and asks for a new apportionment.
type TenderEvidence struct {
	ExecutionID     string
	Revision        int64
	ConsolidationID string
	Kind            string
	State           string
	Facility        Facility
	LoadUnitNo      int    // the container of a STUFFING (PHY V0.3), whose seal is the closing evidence
	LoadUnitType    string // its ISO 6346 size-type (PHY V0.3)
	LoadedPacks     int64
	GrossWeight     kernel.Quantity
	Volume          kernel.Quantity
	Departed        int64
	Arrived         int64
	Offloaded       int64
	// Flights (V2.111) are the shipment's departed, arrived and offloaded pieces on each flight or voyage, in the order
	// first reported; Departed, Arrived and Offloaded are their sums. A flight is its transport as reported, an air flight
	// with its date (MU587/02DEC). Offloaded counts offloads per flight: the same pieces offloaded from two flights count
	// twice (V2.124).
	Flights       []FlightPieces
	Lines         []LoadLine
	ClosedAt      time.Time
	CloseEvidence Evidence
	HandedOverAt  time.Time `json:",omitzero"` // a BUILD_UP's hand-over to the airline (V2.124); zero before it
	// ULD is a handed-over BUILD_UP's ULD as the master takes it (V2.130; 验收标准 八.6, 八.6c 1); nil otherwise.
	ULD               *TenderULD `json:",omitempty"`
	Reworks           []Rework   // of a stuffing, with the broken seals; a stuffing in REWORK has no close evidence
	CarrierEvidence   []CarrierEvidence
	OpenDiscrepancies []LoadingDiscrepancy
}

// TenderULD is a completed ULD (V2.130; 八.6e): its number, type and owner, its tare and nets, the gross weighed with them
// and the cargo weight in force (the latest re-weighing, else the completion's weighing), its chargeable weight on that
// weighing (the gross less the deducted tare and the nets), whether that weighing covers its content (no packs came off
// after it, no re-weighing's variance open), and its live pieces of every house. Absent while the ULD is being built,
// reopened or reworked.
type TenderULD struct {
	Number       string
	Type         string
	Owner        string
	TareKg       int64
	NetsKg       int64
	GrossKg      int64
	CargoKg      int64
	ChargeableKg int64
	WeightCovers bool
	Pieces       int64
	CompletionNo int
	ReweighingNo int `json:",omitempty"`
}

// FlightPieces are a shipment's pieces on one flight or voyage of a tender, as the carrier's evidence shows them.
type FlightPieces struct {
	Transport string
	Departed  int64
	Arrived   int64
	Offloaded int64
}

// PhysicalLoadEvidence is PhysicalLoadEvidence v1 (relationship 8, PHY -> FUL): a shipment's verified physical
// facts. FUL updates its fulfilment projection only from these and re-plans parts (F1) after a short receipt,
// shut-out or offload; it never writes them back. A shipment PHY holds nothing of yields empty lists.
type PhysicalLoadEvidence struct {
	TenantID      string
	ShipmentID    string
	ReceivedPacks int64
	LoadedPacks   int64
	Lots          []LotEvidence
	Tenders       []TenderEvidence
}

// PhysicalLoadEvidenceQueries is PhysicalLoadEvidence v1, which FUL reads (relationship 8).
type PhysicalLoadEvidenceQueries interface {
	GetPhysicalLoadEvidence(ctx context.Context, q GetPhysicalLoadEvidence) (PhysicalLoadEvidence, error)
}

// PhysicalQueries is PHY's read side for cargo lots and load executions. An unknown lot or execution yields
// ErrNotFound.
type PhysicalQueries interface {
	PhysicalLoadEvidenceQueries
	GetCargoLot(ctx context.Context, q GetCargoLot) (CargoLot, error)
	ListShipmentCargoLots(ctx context.Context, q ListShipmentCargoLots) ([]CargoLot, error) // V2.128
	GetLoadExecution(ctx context.Context, q GetLoadExecution) (LoadExecution, error)
	ListLoadExecutions(ctx context.Context, q ListLoadExecutions) ([]LoadExecution, error) // V2.143
	ListOpenDiscrepancies(ctx context.Context, q ListOpenDiscrepancies) ([]OpenDiscrepancy, error)
}

// GetPhysicalCostBasis asks for a consolidation's cost basis (PhysicalCostBasis v1).
type GetPhysicalCostBasis struct {
	TenantID        string
	ConsolidationID string
}

// HouseCostBasis is one live house of PhysicalCostBasis v1: the scope PHY froze when it attached the house (Packs,
// GrossWeight, Volume) and what its tenders actually loaded (lines measured for themselves as measured, apportioned
// lines at their lot's latest measurement; weights and volumes in mixed units are converted to grams and cubic
// centimetres and added, since V2.84, and a volume not known for a line makes the house's volume read zero). A lot
// loaded in more than one load execution is measured over all of them (since V2.82): its apportioned packs share what
// the lot's measure leaves after the lines measured for themselves, so a house whose packs are all loaded and whose own
// measurements do not exceed its lots' reads the lots' measure. A house nothing was loaded of has zero LoadedPacks and
// a zero LastLoadedAt.
type HouseCostBasis struct {
	ShipmentID         string
	MembershipRevision int64
	Packs              int64
	GrossWeight        kernel.Quantity
	Volume             kernel.Quantity // zero when the shipment declares none
	LoadedPacks        int64
	LoadedGrossWeight  kernel.Quantity
	LoadedVolume       kernel.Quantity
	LastLoadedAt       time.Time // business time of the latest live load line
	// LastUnloadedAt (V2.134) is the business time of the house's latest reversal in the consolidation, for any reason;
	// zero when none. A refresh after an offload is not dated before it, which the one-step re-plan checks first (RP-L10).
	LastUnloadedAt time.Time `json:",omitzero"`
	// UnloadedBy is the rework that last unloaded the house from a container of this consolidation since its latest
	// entry began (V2.95), read in the basis's snapshot with the reversal lines that name the rework of a former house.
	// It is the zero value (ReworkNo 0) when no rework unloaded it. It says nothing of where the house is loaded now: a
	// house unloaded and loaded again in another container has it and has Units. It is part of no digest and does not
	// change Revision.
	UnloadedBy HouseUnloadedBy
	// TakenBack (V2.113) is set, in an air consolidation (the owner's decision covers air), when packs of the house were
	// taken back from the carrier after a tender of the consolidation (the airline offloaded them and the forwarder re-plans them on another master, V2.112), from the
	// moment they are taken back: what left, who took it back, and who cut the house to what flew once that was done.
	// The loaded measures above are already without it. Nil for every other house. It is part of no digest and does not
	// change Revision.
	TakenBack *HouseTakenBack `json:",omitempty"`
	// OffULDWeighingOpen (V2.126) is whether a weighing of the house's packs unloaded from the consolidation's ULDs is a
	// discrepancy not accepted: a re-plan of the house waits for it.
	OffULDWeighingOpen bool `json:",omitempty"`
	// Units is what of the house is loaded in each load unit, in unit order: one entry for every unit whose stuffing
	// holds live packs of the house. A house loaded only by tenders has none.
	Units []HouseUnitLoad
	// UnitTakeBacks (V2.131) are the house's take-backs per execution, in an air consolidation: FIN's lines of one ULD and
	// of the loose cargo read what came off their own scope. Empty when nothing was taken back.
	UnitTakeBacks []HouseUnitTakeBack `json:",omitempty"`
	// LooseLoads (V2.131) are the house's packs in each loose tender of an air consolidation, in execution order.
	LooseLoads []HouseLooseLoad `json:",omitempty"`
}

// HouseTakenBack is what of a live house was taken back from the carrier after the tenders (V2.113): the packs, their
// gross weight in grams (GRM) and their volume in cubic centimetres (CMQ, zero when a volume is not known), measured as
// the house's loaded measures are (the measure as if they had not been taken back less the measure now); who took
// them back (once each, in the order of their first take-back) and when the latest was (its business time); and who
// cut the house to the packs that flew, when (the house's live entry, a refresh after the latest take-back), both
// empty until then.
type HouseTakenBack struct {
	Packs       int64
	GrossWeight kernel.Quantity
	Volume      kernel.Quantity
	TakenBy     []string
	LastAt      time.Time
	CutBy       string
	CutAt       time.Time
}

// HouseUnloadedBy is a rework that unloaded a live house: the stuffing (ExecutionID), its number, the unit of the
// stuffing and who asked for it, the last three empty when the stuffing is not found among the consolidation's.
type HouseUnloadedBy struct {
	ExecutionID string
	ReworkNo    int
	UnitNo      int
	AskedBy     string
}

// HouseUnitLoad is what of a house is loaded in one load unit: the live packs of its lines in the unit's stuffing, with
// their weight and volume measured as the house's totals are. Where the units of measure allow the house's totals to be
// added, the entries of a house loaded only by stuffings sum to its LoadedPacks, LoadedGrossWeight and LoadedVolume.
// Weights and volumes in different units are converted to grams (GRM) and cubic centimetres (CMQ) and added, in an
// entry and in the total, since V2.84: before it the total read zero where the entries' units differed and an entry
// added amounts in different units under one of them (weights) or read zero (volumes). A volume not known for a line
// (no volume measured, or an apportioned line of a lot measured without one) still makes the entry's volume read zero;
// a zero volume cannot tell a lot with no volume from that. A quantity in a unit PHY cannot convert makes the sum a
// quantity in that unit, which a reader that converts refuses. The entries of a house add up to the measure of its lot
// when all the lot's packs are loaded, however they are split over the stuffings (since V2.82): the lot's measure less
// what its lines measured for themselves took is shared over its apportioned packs, and divided over the stuffings by
// the largest remainder, equal remainders going to the lower unit number. Lines measured for themselves are believed:
// when they exceed the lot's measure nothing is left for the other packs and the entries add up to more than the lot. A
// lot part loaded takes a share of its measure rounded down.
type HouseUnitLoad struct {
	UnitNo            int
	ExecutionID       string
	LoadedPacks       int64
	LoadedGrossWeight kernel.Quantity
	LoadedVolume      kernel.Quantity
}

// HouseUnitTakeBack is what of a house was taken back from the carrier off one execution of an air consolidation
// (V2.131; 验收标准 八.8 2, 5): the unit (0 for a loose tender), the execution, the packs and their own weight (GRM) and
// volume (CMQ; zero when a reversal records none), as loaded: never what remains on the unit.
type HouseUnitTakeBack struct {
	UnitNo      int
	ExecutionID string
	Packs       int64
	GrossWeight kernel.Quantity
	Volume      kernel.Quantity
	TakenBy     []string  // who recorded them (八.8a 1)
	LastAt      time.Time // the business time of the latest
}

// HouseLooseLoad is what of a house is loaded in one loose tender of an air consolidation (V2.131; 验收标准 八.8 1, 八.8a 3):
// the tender, its state (only a CLOSED tender has delivered its cargo; one still loading or on hold makes the loose cargo's
// cost wait), and the house's live packs, weight and volume in it.
type HouseLooseLoad struct {
	ExecutionID       string
	State             string
	LoadedPacks       int64
	LoadedGrossWeight kernel.Quantity
	LoadedVolume      kernel.Quantity
}

// PhysicalCostBasis is PhysicalCostBasis v1 (PHY -> FIN): the physical facts FIN apportions a consolidation's
// pooled costs over. Houses are the live houses in shipment order; LoadUnits, added in PHY V0.3, the load units
// planned and not removed, in unit order. FIN apportions from these and never writes them back.
type PhysicalCostBasis struct {
	TenantID               string
	ConsolidationID        string
	Revision               int64
	Mode                   string
	Kind                   string
	OperatingLegalEntityID string
	State                  string
	Houses                 []HouseCostBasis
	LoadUnits              []PlannedLoadUnit
	PackingLists           []UnitPackingList // one for every load unit that has a stuffing, in unit order
	// FormerHouses are the houses that left the consolidation, in shipment order (V2.92). GivenUpStuffings are the
	// stuffings of the consolidation that were given up after a rework, in unit order and, for one unit, by stuffing.
	// Neither is part of any digest, and neither changes Revision.
	FormerHouses     []FormerHouse
	GivenUpStuffings []GivenUpStuffing
}

// How a house left a consolidation (FormerHouse.End).
const (
	FormerDetached    = "DETACHED"
	FormerTransferred = "TRANSFERRED"
	FormerCancelled   = "SHIPMENT_CANCELLED"
)

// Where a former house's rework came from (FormerHouse.ReworkFrom).
const (
	ReworkFromEntry    = "ENTRY"    // the membership entry that ended names it (the house left a CLOSED consolidation)
	ReworkFromReversal = "REVERSAL" // the entry names none; the reversal lines of the house say which rework unloaded it
	ReworkFromNone     = "NONE"     // no rework unloaded the house
)

// FormerHouse is a house whose latest membership entry in the consolidation ended by a detach, a transfer or the
// shipment's cancellation: one per house, listed in shipment order, whatever the house's earlier entries were. The
// latest entry decides: a house that left and was attached to the consolidation again is live and not listed, and one
// that left, came back and then had its shipment cancelled is listed as cancelled, with that entry's reason, person and
// times. An entry ended by a refresh is never the latest (the house stays with a new entry).
//
// End is DETACHED, TRANSFERRED or SHIPMENT_CANCELLED; for a transfer TransferredTo is the consolidation the house went
// to. Reason and ReasonText are the operator's (SHIPMENT_CANCELLED for a cancellation, PHY's own). EndedBy is who ended
// the entry, EndedAt the business time and EndedEnteredAt when PHY recorded it.
//
// The rework is the latest rework of a sealed container of the consolidation in which the house was unloaded, as the
// stuffing's Reworks give it (ReworkExecutionID, ReworkNo, ReworkUnitNo and ReworkAskedBy; the stuffing may be sealed
// again or given up). ReworkFrom says where PHY found it: ENTRY when the entry that ended names it (the database
// records it only for an entry ended in a CLOSED consolidation), REVERSAL when the entry names none but the house's
// reversal lines in the consolidation's stuffings carry a rework number (the house left an OPEN consolidation after its
// container was emptied and the consolidation reopened, or its shipment was cancelled), and NONE when no rework
// unloaded the house (shut out before stuffing, or never loaded). A reversal-derived rework is the latest that unloaded
// the house since the entry began (only reversals PHY recorded at or after the start of the house's latest entry count,
// so the reversals of an earlier stay do not), even if the house was loaded again in another stuffing afterwards.
// ReworkUnitNo and ReworkAskedBy are empty when the stuffing is not found among the consolidation's.
type FormerHouse struct {
	ShipmentID        string
	End               string
	TransferredTo     string
	Reason            string
	ReasonText        string
	EndedBy           string
	EndedAt           time.Time
	EndedEnteredAt    time.Time
	ReworkFrom        string
	ReworkExecutionID string
	ReworkNo          int
	ReworkUnitNo      int
	ReworkAskedBy     string
	// UnitTakeBacks (V2.131) are what of the house was taken back per unit before it left, in an air consolidation: a line
	// of a ULD emptied before it was ever apportioned is borne by the houses that left it (验收标准 八.8 3).
	UnitTakeBacks []HouseUnitTakeBack `json:",omitempty"`
}

// GivenUpStuffing is a stuffing of the consolidation in state CANCELLED (given up with no packs left) that has at least
// one rework: its unit, its execution and its reworks as UnitPackingList.Reworks gives them, the last of which ended
// GIVEN_UP and the earlier ones SEALED. A cancelled stuffing has no packing list; this is where its reworks are read.
type GivenUpStuffing struct {
	UnitNo      int
	ExecutionID string
	Reworks     []Rework
}

// UnitPackingList is what one load unit holds as this basis reads it, with a digest of it.
// A container's figure for a lot is its part of the lot's measure as the lot is loaded now: it can change after the
// container is sealed, when another container loads or unloads packs of the lot, when packs of the lot are measured
// for themselves elsewhere, or when the lot is measured again (a lot of 6 packs at 301 kg with 5 packs in a sealed
// container reads 250 kg there, and 251 kg once a second container takes the sixth pack). The digest of the packing
// list changes with it. The digest is there for a reader that keeps it (none does yet: the step that holds an
// apportionment back while a container is reworked will). FIN's close comparison today notices a moved figure because
// the house's recorded quantity differs from the one PHY's basis gives now, and asks for a new apportionment.
//
// Two bases answer the same Digest for a unit exactly when they answer the same stuffing, state and lines for it: a
// reader that kept a digest can tell that anything it would apportion on has changed, whatever changed it (a load, an
// unload, the seal, a lot measured again, more packs received of a lot, a load or unload in another
// container). Digest is the SHA-256, in hexadecimal, of this text: the lines "unit
// <UnitNo>", "execution <ExecutionID>" and "state <ExecutionState>", the strings as Go quoted strings, and then for
// each line in shipment order the line "line <ShipmentID> <LoadedPacks> <weight unit> <weight amount> <volume unit>
// <volume amount>" (strings quoted, numbers in decimal); every line ends with a line feed. A unit with a stuffing and
// no live packs has no lines and still has a digest.
type UnitPackingList struct {
	UnitNo         int
	ExecutionID    string
	ExecutionState string
	Lines          []UnitPackingLine // the houses with live packs in the unit, in shipment order
	Digest         string            // SHA-256, hexadecimal
	// Reworks are the unit's stuffing's reworks, in order: who asked for each, when and why, the seal it broke and how
	// it ended. FIN reads who asked from here. They are not part of the Digest, whose text is unchanged: the digest
	// moves with the state, REWORK while the container is open for rework, and with the lines. It is not a witness of a
	// rework: a rework with nothing unloaded and a reseal leaves the state and the lines as they were, so the digest is
	// the same, and a reader that must know of a rework reads Reworks.
	Reworks []Rework
	// Limits is the unit's cargo by the allotted figures against the unit's default limits. It is not part of the
	// Digest.
	Limits UnitLimitsCheck
}

// UnitLimitsCheck is a unit's cargo, as its packing list reads it, against the default limits of its container type,
// worked out on every read by the rule that places the OVERWEIGHT hold. The hold and this field come from one function,
// so they agree with each other; they do not always equal the sum of the entries published for the unit's houses: a
// house with a line or a lot measure without a volume publishes no volume where the check counts the volume that is
// known, the check converts each line to grams and cubic centimetres and rounds it up where the published figure of a
// house whose lines share one unit is added as it is (a house with lines in different units is converted line by line
// since V2.84, as the check does). A container can be over without a hold: a sealed container takes none, and a person
// may have released the hold. This field shows the state at the time of reading; nothing in the repository reads it
// yet.
type UnitLimitsCheck struct {
	Checked      bool   // false when a measure is in a unit that cannot be converted: Unchecked names it, and the rest is not known
	Unchecked    string // the unit code that was not converted
	CargoGrams   int64
	CargoCubicCm int64
	OverMaxGross bool // the container's tare and the cargo are over its default maximum gross
	OverCapacity bool // the cargo is over its default capacity
}

// UnitPackingLine is what of one house is loaded in a unit: the same figures as the house's HouseUnitLoad for it.
type UnitPackingLine struct {
	ShipmentID        string
	LoadedPacks       int64
	LoadedGrossWeight kernel.Quantity
	LoadedVolume      kernel.Quantity
}

// PhysicalCostBasisQueries is PhysicalCostBasis v1, which FIN reads.
type PhysicalCostBasisQueries interface {
	GetPhysicalCostBasis(ctx context.Context, q GetPhysicalCostBasis) (PhysicalCostBasis, error)
}

// UnloadWeighing is the whole of a ULD's line unloaded weighed against the weight it carried, in grams, with PHY's
// tolerance in force; beyond it a discrepancy (Variance), accepted with a reason (estimated: the line's weight was
// apportioned by pieces).
type UnloadWeighing struct {
	ExpectedGrams   int64
	WeighedGrams    int64
	ToleranceGrams  int64
	SettingsVersion int
	Estimated       bool
	Variance        bool
	AcceptedBy      string
	AcceptedAt      time.Time
	AcceptReason    string
}
