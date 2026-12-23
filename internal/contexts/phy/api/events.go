package api

// Source is the event source of every PHY integration event.
const Source = "idp-cargo.phy"

// Published event types. Consolidation events have the consolidation as subject; house events the shipment,
// so that a house's attach, transfer and detach stay in order; cargo lot events the lot; load execution events
// the execution.
const (
	ConsolidationCreated    = "ConsolidationCreated.v1"
	ConsolidationAmended    = "ConsolidationAmended.v1"
	ConsolidationClosed     = "ConsolidationClosed.v1"
	ConsolidationReopened   = "ConsolidationReopened.v1"
	ConsolidationCancelled  = "ConsolidationCancelled.v1"
	ConsolidationReconciled = "ConsolidationReconciled.v1"
	// ConsolidationReconciliationReopened: a RECONCILED consolidation is CLOSED again, to be reconciled again (V2.133).
	ConsolidationReconciliationReopened = "ConsolidationReconciliationReopened.v1"
	LoadUnitPlanned                     = "LoadUnitPlanned.v1"
	LoadUnitRemoved                     = "LoadUnitRemoved.v1"
	HouseAttached                       = "HouseAttached.v1"
	HouseDetached                       = "HouseDetached.v1"
	HouseTransferred                    = "HouseTransferred.v1"
	HouseIntentRefreshed                = "HouseIntentRefreshed.v1"

	CargoReceived               = "CargoReceived.v1"
	CargoMeasured               = "CargoMeasured.v1"
	ScreeningResultRecorded     = "ScreeningResultRecorded.v1"
	DangerousGoodsRecorded      = "DangerousGoodsRecorded.v1" // V2.175: the item is the record
	CargoReceiptCompleted       = "CargoReceiptCompleted.v1"
	CargoDiscrepancyRecorded    = "CargoDiscrepancyRecorded.v1"
	CargoDiscrepancyResolved    = "CargoDiscrepancyResolved.v1"
	CargoLotClosed              = "CargoLotClosed.v1"
	LoadExecutionOpened         = "LoadExecutionOpened.v1"
	LoadingStarted              = "LoadingStarted.v1"
	CargoLoaded                 = "CargoLoaded.v1"
	CargoUnloaded               = "CargoUnloaded.v1"
	LoadExecutionHeld           = "LoadExecutionHeld.v1"
	LoadExecutionHoldReleased   = "LoadExecutionHoldReleased.v1"
	LoadExecutionResumed        = "LoadExecutionResumed.v1"
	LoadExecutionClosed         = "LoadExecutionClosed.v1"
	LoadExecutionCancelled      = "LoadExecutionCancelled.v1"
	LoadExecutionReworkOpened   = "LoadExecutionReworkOpened.v1"
	CargoLotReopened            = "CargoLotReopened.v1"
	CargoLotPacksTransferred    = "CargoLotPacksTransferred.v1" // V2.128: packs moved to a lot of another shipment
	CargoConditionChanged       = "CargoConditionChanged.v1"    // V2.138: a change of condition of a lot's packs in effect
	CarrierLoadEvidenceRecorded = "CarrierLoadEvidenceRecorded.v1"
	LoadingDiscrepancyRecorded  = "LoadingDiscrepancyRecorded.v1"
	LoadingDiscrepancyResolved  = "LoadingDiscrepancyResolved.v1"
	// a build-up's records (V2.122): the item is the ULD record, check or weighing; a weighing beyond the tolerance has
	// the reason WEIGHT_DISCREPANCY, a failed check FAILED; the completion is LoadExecutionClosed
	BuildUpULDRecorded          = "BuildUpULDRecorded.v1"
	ServiceabilityCheckRecorded = "ServiceabilityCheckRecorded.v1"
	BuildUpWeighed              = "BuildUpWeighed.v1"
	BuildUpWeighingAccepted     = "BuildUpWeighingAccepted.v1"
	BuildUpReopened             = "BuildUpReopened.v1"        // the item is the completion reopened
	UnloadWeighingAccepted      = "UnloadWeighingAccepted.v1" // the item is the reversal
	// a booking's load plan confirmed (V2.123): the subject is the consolidation, the item the confirmation's number and
	// the reason the booking
	LoadPlanConfirmed     = "LoadPlanConfirmed.v1"
	LoadUnitAssigned      = "LoadUnitAssigned.v1"      // a ULD assigned to a line of its booking: the item is the unit, the reason the booking
	ULDHandedOver         = "ULDHandedOver.v1"         // the item is the load unit (V2.124)
	ULDTakenBack          = "ULDTakenBack.v1"          // the item is the completion whose hand-over it ended (V2.125)
	ULDReweighed          = "ULDReweighed.v1"          // the item is the re-weighing (V2.125)
	ULDReweighingAccepted = "ULDReweighingAccepted.v1" // the item is the re-weighing (V2.125)
)

// EventPayload is the JSON payload of every PHY event: identifiers only, never names, addresses, contacts, goods
// descriptions, master and house numbers or carrier message bodies (rule C3, privacy assessment V1.2). Consolidation
// events carry the consolidation version, and load unit events the unit as the item; house events the membership entry,
// the consolidation the house is in or left, the one it came from on a transfer, and the reason code. Cargo lot events
// carry the lot, its shipment and the item (receipt line, measurement version, screening result or discrepancy); load
// execution events the execution, its consolidation, the shipment and lot a line or hold is about, the item (line,
// reversal, hold, carrier evidence or discrepancy; for the opening or the cancellation of a stuffing and for its being
// opened for rework, its load unit) and a reason, hold, fact, kind or resolution code.
type EventPayload struct {
	TenantID            string `json:"tenant_id"`
	SubjectID           string `json:"subject_id"`
	ConsolidationID     string `json:"consolidation_id"`
	Version             int    `json:"version,omitempty"`
	ShipmentID          string `json:"shipment_id,omitempty"`
	EntryNo             int    `json:"entry_no,omitempty"`
	FromConsolidationID string `json:"from_consolidation_id,omitempty"`
	Reason              string `json:"reason,omitempty"`
	LotID               string `json:"lot_id,omitempty"`
	ExecutionID         string `json:"execution_id,omitempty"`
	ItemNo              int    `json:"item_no,omitempty"`
}
