// Package http is FUL's inbound HTTP adapter (since V2.107): each route binds the body or the query string to FUL's own
// api command or query, with the tenant and actor of the verified principal, and holds no business rules. FUL
// authorizes its commands itself, before it replays one; the read of a shipment is "ful:Read". A shipment's ETag is
// its revision. The operation plans, evidence currency, load intent, cost driver and the first plan snapshot stay the
// other contexts' reads in process.
package http

import (
	"net/http"

	"go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	"go.idp.xyz/idp-cargo/internal/foundation/httpapi"
)

const bc = "ful"

// Service is what the routes call.
type Service interface {
	api.Commands
	api.ConsolAttachmentCommands
	api.LoadEvidenceCommands
	api.CapacityCommands
	api.Queries
	api.ShipmentListQueries
	api.ExecutionOperationListQueries
	api.ExecutionQueries
	api.ExecutionOperationCommands
	api.ExecutionOperationQueries
}

// Kinds maps FUL's error kinds to statuses.
var Kinds = httpapi.Errors{Unauthenticated: api.ErrUnauthenticated, Unauthorized: api.ErrUnauthorized, NotFound: api.ErrNotFound,
	Conflict: api.ErrConflict, IdempotencyConflict: api.ErrIdempotencyConflict, Rejected: api.ErrRejected}

// Register registers FUL's routes.
func Register(r *httpapi.Routes, s Service) {
	k := Kinds
	op := func(method, path, calls, action, summary string) httpapi.Op {
		return httpapi.Op{Method: method, Path: path, Context: bc, Calls: calls, Action: action, Summary: summary}
	}
	create := op("POST", "/v1/shipments", "CreateShipmentFromObligation", api.ActionCreateShipmentFromObligation, "Create a shipment from a reserved obligation")
	create.Status = http.StatusCreated
	httpapi.Command(r, k, create, s.CreateShipmentFromObligation)
	httpapi.Query(r, k, op("GET", "/v1/shipments", "ListShipments", "", "List the shipments, the newest first, a page at a time, each with its latest plan (V2.181)"), s.ListShipments)
	httpapi.Query(r, k, op("GET", "/v1/shipments/{shipment_id}", "GetShipmentPlanSnapshotV2", "", "A shipment: its plan, parts and consolidation"), s.GetShipmentPlanSnapshotV2)
	httpapi.Command(r, k, op("POST", "/v1/shipments/{shipment_id}/obligations", "AddObligationToShipment", api.ActionAddObligationToShipment, "Add a reserved obligation"), s.AddObligationToShipment)
	httpapi.Command(r, k, op("POST", "/v1/shipments/{shipment_id}/obligations/release", "ReleaseObligationFromShipment", api.ActionReleaseObligationFromShipment, "Release an obligation (then release COM's reservation)"), s.ReleaseObligationFromShipment)
	httpapi.Command(r, k, op("POST", "/v1/shipments/{shipment_id}/parts", "ChangeShipmentPart", api.ActionChangeShipmentPart, "Change the part of an obligation the shipment plans"), s.ChangeShipmentPart)
	httpapi.Command(r, k, op("POST", "/v1/shipments/{shipment_id}/plan", "AmendShipmentPlan", api.ActionAmendShipmentPlan, "Amend the plan: mode, route, window"), s.AmendShipmentPlan)
	httpapi.Command(r, k, op("POST", "/v1/shipments/{shipment_id}/confirm", "ConfirmShipmentPlan", api.ActionConfirmShipmentPlan, "Confirm the plan"), s.ConfirmShipmentPlan)
	httpapi.Command(r, k, op("POST", "/v1/shipments/{shipment_id}/cancel", "CancelShipment", api.ActionCancelShipment, "Cancel the shipment"), s.CancelShipment)
	httpapi.Command(r, k, op("POST", "/v1/shipments/{shipment_id}/consol-attachments", "RecordConsolAttachment", api.ActionRecordConsolAttachment, "Record PHY's attachment to a consolidation (after PHY attached it)"), s.RecordConsolAttachment)
	httpapi.Command(r, k, op("POST", "/v1/shipments/{shipment_id}/consol-detachments", "RecordConsolDetachment", api.ActionRecordConsolDetachment, "Record PHY's detachment (after PHY detached or transferred it)"), s.RecordConsolDetachment)
	httpapi.Command(r, k, op("POST", "/v1/shipments/{shipment_id}/load-evidence", "RecordVerifiedLoadEvidence", api.ActionRecordVerifiedLoadEvidence, "Take PHY's latest verified load evidence"), s.RecordVerifiedLoadEvidence)
	// V2.110: the main carriage's capacity and the customer's answer to a departure outside the window.
	httpapi.Command(r, k, op("POST", "/v1/shipments/{shipment_id}/capacity-links", "LinkCarrierCapacity", api.ActionLinkCarrierCapacity, "Link the main carriage to BOOK's capacity of its consolidation (again after a carrier's change)"), s.LinkCarrierCapacity)
	httpapi.Command(r, k, op("POST", "/v1/shipments/{shipment_id}/date-answers", "RecordCustomerDateAnswer", api.ActionRecordCustomerDateAnswer, "Record the customer's answer to a departure outside the window"), s.RecordCustomerDateAnswer)
	httpapi.Query(r, k, op("GET", "/v1/shipments/{shipment_id}/execution", "GetShipmentExecution", "", "A shipment's execution next to its plan: capacity links, the customer's answers, departed packs"), s.GetShipmentExecution)
	// one-step operations (V2.114): the platform runs them (POST /v1/operations/...); FUL answers their records and
	// whoever asked for one, or a supervisor granted by name on their behalf (V2.116), abandons it
	httpapi.Query(r, k, op("GET", "/v1/operations/{operation_id}", "GetExecutionOperation", "", "A one-step operation's record: its steps and where it stopped"), s.GetExecutionOperation)
	httpapi.Query(r, k, op("GET", "/v1/operations", "ListExecutionOperations", "", "One-step operations, of a state, consolidation or shipment (the stopped ones are to-dos)"), s.ListExecutionOperations)
	httpapi.Query(r, k, op("GET", "/v1/operation-summaries", "ListExecutionOperationSummaries", "", "The tenant's one-step operations, the latest asked first, a page at a time (V2.189): of a kind, a state or the ones not finished, asked by a person, on a consolidation, booking or shipment"), s.ListExecutionOperationSummaries)
	httpapi.Command(r, k, op("POST", "/v1/operations/{operation_id}/abandon", "AbandonExecutionOperation", api.ActionAbandonExecutionOperation, "Abandon a one-step operation that is not done and not being sent, with a reason (whoever asked for it, or on their behalf someone granted ful:AbandonOthersExecutionOperation by name)"), s.AbandonExecutionOperation)
	httpapi.Query(r, k, op("GET", "/v1/date-changes-awaiting-customer", "ListDateChangesAwaitingCustomer", "", "Shipments whose departure lies outside the window the customer agreed to"), s.ListDateChangesAwaitingCustomer)
	// V2.111: pieces the airline offloaded, until they depart on a later flight or are re-planned.
	httpapi.Query(r, k, op("GET", "/v1/pieces-awaiting-flight", "ListPiecesAwaitingFlight", "", "Shipments with pieces offloaded and not departed since"), s.ListPiecesAwaitingFlight)
}
