// Package http is PHY's inbound HTTP adapter (since V2.107): each route binds the body or the query string to PHY's own
// api command or query, with the tenant and actor of the verified principal, and holds no business rules. PHY
// authorizes its commands itself, before it replays one; the reads are "phy:Read". A consolidation's, a cargo lot's
// and a load execution's ETag is its revision; a house's membership revision is in the body
// (expected_membership_revision), as PHY's commands take it. FUL's reads of a membership and of the verified load
// evidence, and FIN's cost basis, stay in process. After PHY attaches, detaches or transfers a house, or closes a
// stuffing, the client records it in FUL (T6).
package http

import (
	"net/http"

	"go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	"go.idp.xyz/idp-cargo/internal/foundation/httpapi"
)

const bc = "phy"

// Service is what the routes call.
type Service interface {
	api.Commands
	api.PhysicalCommands
	api.BuildUpCommands
	api.LoadPlans
	api.Queries
	api.LotListQueries
	api.ExecutionListQueries
	api.SettingsCommands
	api.SettingsQueries
}

// Kinds maps PHY's error kinds to statuses.
var Kinds = httpapi.Errors{Unauthenticated: api.ErrUnauthenticated, Unauthorized: api.ErrUnauthorized, NotFound: api.ErrNotFound,
	Conflict: api.ErrConflict, IdempotencyConflict: api.ErrIdempotencyConflict, Rejected: api.ErrRejected}

// Register registers PHY's routes.
func Register(r *httpapi.Routes, s Service) {
	k := Kinds
	cmd := func(path, calls, summary string) httpapi.Op {
		return httpapi.Op{Method: "POST", Path: path, Context: bc, Calls: calls, Action: calls, Summary: summary}
	}
	read := func(path, calls, summary string) httpapi.Op {
		return httpapi.Op{Method: "GET", Path: path, Context: bc, Calls: calls, Summary: summary}
	}
	created := func(o httpapi.Op) httpapi.Op { o.Status = http.StatusCreated; return o }
	const c, h = "/v1/consolidations/{consolidation_id}", "/v1/consolidations/{consolidation_id}/houses/{shipment_id}"
	const lot, x = "/v1/cargo-lots/{lot_id}", "/v1/load-executions/{execution_id}"

	// consolidations
	httpapi.Command(r, k, created(cmd("/v1/consolidations", "CreateConsolidation", "Create a consolidation")), s.CreateConsolidation)
	httpapi.Query(r, k, read("/v1/consolidations", "ListOpenConsolidations", "Open consolidations, for attaching houses (origin and destination as CNSHA or IATA:PVG)"), s.ListOpenConsolidations)
	httpapi.Query(r, k, read(c, "GetConsolidation", "A consolidation: its houses, load units and status"), s.GetConsolidation)
	httpapi.Query(r, k, read("/v1/shipments/{shipment_id}/consol-membership", "GetConsolMembership",
		"A shipment's membership: its live entry and every entry before it, attached, transferred or refreshed (V2.117)"), s.GetConsolMembership)
	httpapi.Command(r, k, cmd(c+"/amend", "AmendConsolidation", "Amend the route, departure or cut-off"), s.AmendConsolidation)
	httpapi.Command(r, k, cmd(c+"/close", "CloseConsolidation", "Close it to new houses"), s.CloseConsolidation)
	httpapi.Command(r, k, cmd(c+"/reopen", "ReopenConsolidation", "Reopen it"), s.ReopenConsolidation)
	httpapi.Command(r, k, cmd(c+"/cancel", "CancelConsolidation", "Cancel it"), s.CancelConsolidation)
	httpapi.Command(r, k, cmd(c+"/reconcile", "ReconcileConsolidation", "Reconcile it once its executions are closed"), s.ReconcileConsolidation)
	httpapi.Command(r, k, cmd(c+"/reopen-reconciliation", "ReopenReconciliation",
		"Reopen its reconciliation, with a reason: RECONCILED back to CLOSED, to be reconciled again (V2.133)"), s.ReopenReconciliation)
	httpapi.Command(r, k, cmd(c+"/load-units", "PlanLoadUnit", "Plan a load unit (a container, a ULD)"), s.PlanLoadUnit)
	httpapi.Command(r, k, cmd(c+"/load-units/{unit_no}/remove", "RemovePlannedLoadUnit", "Remove a planned load unit"), s.RemovePlannedLoadUnit)
	httpapi.Command(r, k, cmd(c+"/houses", "AttachHouse", "Attach a house (then record it in FUL)"), s.AttachHouse)
	split := cmd(c+"/houses/split", "AttachSplitHouse",
		"Attach a shipment split from a house of a CLOSED consolidation that plans ULDs, for the packs its refresh gave up (V2.127): phy:AttachHouse")
	split.Action = api.ActionAttachHouse // the permission PHY checks (V2.196: the contract named the command)
	httpapi.Command(r, k, split, s.AttachSplitHouse)
	httpapi.Command(r, k, cmd(h+"/detach", "DetachHouse", "Detach a house (then record it in FUL)"), s.DetachHouse)
	httpapi.Command(r, k, cmd(h+"/transfer", "TransferHouse", "Transfer a house to another consolidation (then record it in FUL)"), s.TransferHouse)
	httpapi.Command(r, k, cmd(h+"/refresh", "RefreshHouseIntent", "Refresh a house's intent from FUL's latest plan"), s.RefreshHouseIntent)
	httpapi.Command(r, k, cmd(h+"/end-cancelled", "EndMembershipForCancelledShipment", "End the membership of a shipment FUL cancelled"), s.EndMembershipForCancelledShipment)

	// cargo lots: receiving at the warehouse
	httpapi.Command(r, k, cmd(lot+"/receipts", "ReceiveCargo", "Receive cargo into a lot (If-Match \"0\" for a new lot)"), s.ReceiveCargo)
	httpapi.Query(r, k, read(lot, "GetCargoLot", "A cargo lot: received, measured, screened, discrepancies"), s.GetCargoLot)
	httpapi.Query(r, k, read("/v1/cargo-lot-summaries", "ListCargoLots", "List the cargo lots, the newest first, a page at a time (V2.184)"), s.ListCargoLots)
	httpapi.Query(r, k, read("/v1/load-execution-summaries", "ListLoadExecutionSummaries", "List the load executions, the newest first, a page at a time (V2.185)"), s.ListLoadExecutionSummaries)
	httpapi.Query(r, k, read("/v1/carrier-evidence-summaries", "ListCarrierEvidenceSummaries", "List the carrier's evidence on the load executions, the latest recorded first, a page at a time (V2.187)"), s.ListCarrierEvidenceSummaries)
	httpapi.Query(r, k, read("/v1/shipments/{shipment_id}/cargo-lots", "ListShipmentCargoLots", "A shipment's cargo lots (V2.128)"),
		s.ListShipmentCargoLots)
	httpapi.Command(r, k, cmd(lot+"/measurements", "RecordCargoMeasurement", "Record the measured weight and volume"), s.RecordCargoMeasurement)
	httpapi.Command(r, k, cmd(lot+"/screenings", "RecordScreeningResult", "Record a security screening result"), s.RecordScreeningResult)
	dg := cmd(lot+"/dangerous-goods", "RecordDangerousGoods", "Record the dangerous goods found on the lot, with the shipper's declaration")
	dg.Named = true // phy:RecordDangerousGoods, granted by name only (the review's L4)
	httpapi.Command(r, k, dg, s.RecordDangerousGoods)
	httpapi.Command(r, k, cmd(lot+"/complete", "CompleteReceipt", "Complete the receipt"), s.CompleteReceipt)
	httpapi.Command(r, k, cmd(lot+"/discrepancies/{discrepancy_no}/resolve", "ResolveCargoDiscrepancy", "Resolve a receiving discrepancy"), s.ResolveCargoDiscrepancy)
	httpapi.Command(r, k, cmd(lot+"/condition-changes", "RecordConditionChange", "Record a change of condition of packs"), s.RecordConditionChange)
	httpapi.Command(r, k, cmd(lot+"/condition-changes/{change_no}/review", "ReviewConditionChange",
		"Confirm or reject a change of condition that takes an anomaly away (another person)"), s.ReviewConditionChange)
	httpapi.Command(r, k, cmd(lot+"/condition-changes/{change_no}/claim", "RecordConditionClaim", "Record the claim decision on a change of condition"),
		s.RecordConditionClaim)
	httpapi.Command(r, k, cmd(lot+"/transfers", "TransferLotPacks",
		"Move received packs not loaded to a new lot of another shipment, weighed unless the whole lot moves (V2.128)"), s.TransferLotPacks)
	httpapi.Command(r, k, cmd(lot+"/close", "CloseCargoLot", "Close the lot once all its packs are loaded"), s.CloseCargoLot)

	// load executions: stuffing a container, building a ULD
	httpapi.Command(r, k, created(cmd("/v1/load-executions", "OpenLoadExecution", "Open a stuffing or build-up of a load unit")), s.OpenLoadExecution)
	httpapi.Query(r, k, read(x, "GetLoadExecution", "A load execution: its lines, holds, seal and evidence"), s.GetLoadExecution)
	httpapi.Query(r, k, read("/v1/load-executions", "ListLoadExecutions", "The load executions of a consolidation (V2.143)"), s.ListLoadExecutions)
	httpapi.Command(r, k, cmd(x+"/start", "StartLoading", "Start loading"), s.StartLoading)
	httpapi.Command(r, k, cmd(x+"/loaded", "RecordCargoLoaded", "Record packs of a lot loaded"), s.RecordCargoLoaded)
	httpapi.Command(r, k, cmd(x+"/unloaded", "RecordCargoUnloaded", "Record packs of a line unloaded"), s.RecordCargoUnloaded)
	httpapi.Command(r, k, cmd(x+"/lines/{line_no}/condition", "StateLoadLineCondition",
		"State the combinations of a line loaded before V2.139 (its lot takes no transfer until then)"), s.StateLoadLineCondition)
	httpapi.Command(r, k, cmd(x+"/lines/{line_no}/corrections", "CorrectLoadLineCondition",
		"Correct the combination a line's packs are recorded in (another person reviews it)"), s.CorrectLoadLineCondition)
	httpapi.Command(r, k, cmd(x+"/corrections/{correction_no}/review", "ReviewLoadLineCorrection",
		"Confirm or reject a correction of a line's combinations, by another person"), s.ReviewLoadLineCorrection)
	httpapi.Command(r, k, cmd(x+"/holds", "PlaceLoadExecutionOnHold", "Place it on hold"), s.PlaceLoadExecutionOnHold)
	httpapi.Command(r, k, cmd(x+"/holds/{hold_no}/release", "ReleaseLoadExecutionHold", "Release a hold"), s.ReleaseLoadExecutionHold)
	httpapi.Command(r, k, cmd(x+"/close", "CloseLoadExecution", "Close it: the container sealed, the ULD built (then FUL takes the evidence)"), s.CloseLoadExecution)
	httpapi.Command(r, k, cmd(x+"/cancel", "CancelLoadExecution", "Cancel it"), s.CancelLoadExecution)
	httpapi.Command(r, k, cmd(x+"/rework", "OpenStuffingForRework", "Open a sealed container for rework, with a reason"), s.OpenStuffingForRework)
	httpapi.Command(r, k, cmd(x+"/rework/unload", "UnloadHouseForRework", "Unload a whole house in a rework"), s.UnloadHouseForRework)
	httpapi.Command(r, k, cmd(x+"/carrier-evidence", "RecordCarrierLoadEvidence", "Record the carrier's evidence of the load"), s.RecordCarrierLoadEvidence)
	httpapi.Command(r, k, cmd(x+"/discrepancies/{discrepancy_no}/resolve", "ResolveLoadingDiscrepancy", "Resolve a loading discrepancy"), s.ResolveLoadingDiscrepancy)
	// a ULD's build-up (V2.122): opened as a load execution of kind BUILD_UP on a planned ULD, loaded as above, closed by its
	// completion (or refused with every reason it stays a draft)
	act := func(path, calls, action, summary string) httpapi.Op {
		o := cmd(path, calls, summary)
		o.Action = action
		return o
	}
	httpapi.Command(r, k, act(x+"/build-up/uld", "RecordBuildUpULD", api.ActionRecordBuildUp,
		"Record the ULD being built: its number, owner, tare, nets, straps and dunnage, a marked maximum gross"), s.RecordBuildUpULD)
	httpapi.Command(r, k, act(x+"/build-up/checks", "RecordServiceabilityCheck", api.ActionRecordBuildUp,
		"Record the ULD's serviceability check, with its evidence"), s.RecordServiceabilityCheck)
	httpapi.Command(r, k, act(x+"/build-up/weighings", "WeighBuildUp", api.ActionRecordBuildUp,
		"Record a weighing of the built ULD (a weight discrepancy beyond PHY's tolerance)"), s.WeighBuildUp)
	httpapi.Command(r, k, act(x+"/build-up/weighings/{weighing_no}/accept", "AcceptBuildUpWeighing", api.ActionAcceptBuildUpWeighing,
		"Accept the latest weighing's weight discrepancy with a reason"), s.AcceptBuildUpWeighing)
	httpapi.Command(r, k, act(x+"/build-up/complete", "CompleteBuildUp", api.ActionCompleteBuildUp,
		"Complete the build-up: the contour, position, seal and tag; refused with every reason it stays a draft"), s.CompleteBuildUp)
	httpapi.Command(r, k, act(x+"/build-up/reopen", "ReopenBuildUp", api.ActionReopenBuildUp,
		"Reopen a completed ULD not handed over, to rework it; weighed and completed again"), s.ReopenBuildUp)
	httpapi.Command(r, k, act(x+"/build-up/unloads/{reversal_no}/accept", "AcceptUnloadWeighing", api.ActionAcceptBuildUpWeighing,
		"Accept the weighing discrepancy of a line unloaded from the ULD, with a reason"), s.AcceptUnloadWeighing)
	// a booking's load plan (V2.123): what blocks it and what deserves attention; its confirmation
	httpapi.Query(r, k, read(c+"/load-plans/{booking_id}", "GetBookingLoadPlan",
		"A booking's load plan: its ULDs, houses and occupancy against what it confirms; what blocks it; its latest confirmation"), s.GetBookingLoadPlan)
	httpapi.Command(r, k, act(c+"/load-plans/{booking_id}/confirm", "ConfirmBookingLoadPlan", api.ActionConfirmLoadPlan,
		"Confirm a booking's load plan; refused with every reason that blocks it"), s.ConfirmBookingLoadPlan)
	httpapi.Command(r, k, act(c+"/load-units/{unit_no}/assign", "AssignULD", "PlanLoadUnit",
		"Assign a planned ULD to a line of its booking's capacity in force, after the airline changed the booking"), s.AssignULD)
	httpapi.Command(r, k, act(x+"/build-up/hand-over", "HandOverULD", api.ActionHandOverULD,
		"Hand a completed ULD to the airline, its booking's load plan confirmed as it stands"), s.HandOverULD)
	// after the hand-over (V2.125): a ULD returned whole; the airline's re-weighing of a ULD it holds and its acceptance
	httpapi.Command(r, k, act(x+"/build-up/take-back", "TakeBackULD", api.ActionTakeBackULD,
		"Record a ULD handed over and returned whole; it is reopened, weighed and completed again before it is handed over again"), s.TakeBackULD)
	httpapi.Command(r, k, act(x+"/build-up/reweighings", "RecordULDReweighing", api.ActionRecordBuildUp,
		"Record the airline's re-weighing of a ULD it holds; it becomes the ULD's effective weight"), s.RecordULDReweighing)
	httpapi.Command(r, k, act(x+"/build-up/reweighings/{reweighing_no}/accept", "AcceptULDReweighing", api.ActionAcceptBuildUpWeighing,
		"Accept a re-weighing's variance with a reason"), s.AcceptULDReweighing)
	httpapi.Query(r, k, read("/v1/discrepancies", "ListOpenDiscrepancies", "Open discrepancies of a consolidation or a shipment"), s.ListOpenDiscrepancies)

	// PHY's settings (V2.120): the tolerances of its weighing checks; proposing, cancelling and approving by name only
	setting := func(path, calls, action, summary string) httpapi.Op {
		o := cmd(path, calls, summary)
		o.Action, o.Named = action, true
		return o
	}
	const change = "/v1/phy-settings-changes/{change_id}"
	httpapi.Command(r, k, created(setting("/v1/phy-settings-changes", "ProposePhySettingsChange", api.ActionConfigureSettings,
		"Propose a change of PHY's tolerances: phy:ConfigureSettings by name")), s.ProposePhySettingsChange)
	httpapi.Query(r, k, read("/v1/phy-settings-changes", "ListPhySettingsChanges", "The changes of PHY's settings"), s.ListPhySettingsChanges)
	httpapi.Command(r, k, setting(change+"/approve", "ApprovePhySettingsChange", api.ActionApproveSettings,
		"Approve it (not by its proposer): phy:ApproveSettings by name"), s.ApprovePhySettingsChange)
	httpapi.Command(r, k, setting(change+"/refuse", "RefusePhySettingsChange", api.ActionApproveSettings, "Refuse it: phy:ApproveSettings by name"),
		s.RefusePhySettingsChange)
	httpapi.Command(r, k, setting(change+"/cancel", "CancelPhySettingsChange", api.ActionConfigureSettings,
		"Cancel it before it is in force: phy:ConfigureSettings or phy:ApproveSettings by name"), s.CancelPhySettingsChange)
	httpapi.Query(r, k, read("/v1/phy-settings", "GetPhySettings", "PHY's settings in force"), s.GetPhySettings)
	httpapi.Query(r, k, read("/v1/phy-settings-catalogue", "GetPhySettingsCatalogue", "The catalogue of PHY's settings"), s.GetPhySettingsCatalogue)
}
