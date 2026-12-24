// Package http is EVT's inbound HTTP adapter (V2.143): each route binds the body or the query string to EVT's own api
// command or query, with the tenant and actor of the verified principal, and holds no business rules. EVT authorizes
// its commands itself (a command id sent again is answered as before to its tenant, as the other contexts do: the
// request's hash covers the actor); the reads are "evt:Read".
package http

import (
	"net/http"

	"go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	"go.idp.xyz/idp-cargo/internal/foundation/httpapi"
)

const bc = "evt"

// Service is what the routes call.
type Service interface {
	api.Commands
	api.Queries
	api.CaseCommands
	api.CaseQueries
	api.CaseListQueries
	api.SettingsCommands
	api.SettingsQueries
}

// Kinds maps EVT's error kinds to statuses.
var Kinds = httpapi.Errors{Unauthenticated: api.ErrUnauthenticated, Unauthorized: api.ErrUnauthorized, NotFound: api.ErrNotFound,
	Conflict: api.ErrConflict, IdempotencyConflict: api.ErrIdempotencyConflict, Rejected: api.ErrRejected}

// Register registers EVT's routes.
func Register(r *httpapi.Routes, s Service) {
	k := Kinds
	cmd := func(path, calls, summary string) httpapi.Op {
		return httpapi.Op{Method: "POST", Path: path, Context: bc, Calls: calls, Action: calls, Summary: summary}
	}
	read := func(path, calls, summary string) httpapi.Op {
		return httpapi.Op{Method: "GET", Path: path, Context: bc, Calls: calls, Summary: summary}
	}
	record := cmd("/v1/evidence", "RecordEvidence", "Record a fact of a shipment or a consolidation that no other part of the system holds, with its document")
	record.Status = http.StatusCreated
	httpapi.Command(r, k, record, s.RecordEvidence)
	httpapi.Command(r, k, cmd("/v1/evidence/{evidence_id}/supersession", "SupersedeEvidence", "Correct or retract recorded evidence, with the reason"),
		s.SupersedeEvidence)
	httpapi.Query(r, k, read("/v1/evidence", "ListEvidence", "Everything recorded here of a subject, superseded evidence included"), s.ListEvidence)
	httpapi.Query(r, k, read("/v1/shipments/{shipment_id}/milestones", "GetShipmentMilestones",
		"A shipment's milestones: planned, estimated and actual, with the evidence"), s.GetShipmentMilestones)
	httpapi.Query(r, k, read("/v1/consolidations/{consolidation_id}/milestones", "GetConsolidationMilestones",
		"A consolidation's milestones: planned, estimated and actual, with the evidence"), s.GetConsolidationMilestones)

	// exception cases (V2.144): opened and resolved by the platform's refresh, handled here
	const c = "/v1/exception-cases/{case_id}"
	httpapi.Query(r, k, read("/v1/exception-case-summaries", "ListExceptionCaseSummaries", "List the exception cases, the latest opened first, a page at a time (V2.188)"), s.ListExceptionCaseSummaries)
	httpapi.Query(r, k, read("/v1/exception-cases", "ListExceptionCases",
		"The exception cases of a consolidation or a shipment: open ones unless all, of a role, the latest opened first"), s.ListExceptionCases)
	httpapi.Query(r, k, read(c, "GetExceptionCase", "An exception case: what it is of, its severity and status, who holds it, its events"),
		s.GetExceptionCase)
	httpapi.Command(r, k, cmd(c+"/take", "TakeCase", "Take a case; from another holder, with the reason"), s.TakeCase)
	httpapi.Command(r, k, cmd(c+"/assign", "AssignCase", "Assign a case to another person, with the reason"), s.AssignCase)
	httpapi.Command(r, k, cmd(c+"/notes", "NoteCase", "Note the handling of a case"), s.NoteCase)
	httpapi.Command(r, k, cmd(c+"/cancel", "CancelCase", "Cancel a case raised in error, with the reason"), s.CancelCase)

	// EVT's settings (V2.145): the numbers of the time checks and the handling limits; proposing, cancelling and
	// approving by name only
	setting := func(path, calls, action, summary string) httpapi.Op {
		o := cmd(path, calls, summary)
		o.Action, o.Named = action, true
		return o
	}
	const change = "/v1/evt-settings-changes/{change_id}"
	propose := setting("/v1/evt-settings-changes", "ProposeEvtSettingsChange", api.ActionConfigureSettings,
		"Propose a change of EVT's leads, tolerances and handling limits: evt:ConfigureSettings by name")
	propose.Status = http.StatusCreated
	httpapi.Command(r, k, propose, s.ProposeEvtSettingsChange)
	httpapi.Query(r, k, read("/v1/evt-settings-changes", "ListEvtSettingsChanges", "The changes of EVT's settings"), s.ListEvtSettingsChanges)
	httpapi.Command(r, k, setting(change+"/approve", "ApproveEvtSettingsChange", api.ActionApproveSettings,
		"Approve it (not by its proposer): evt:ApproveSettings by name"), s.ApproveEvtSettingsChange)
	httpapi.Command(r, k, setting(change+"/refuse", "RefuseEvtSettingsChange", api.ActionApproveSettings, "Refuse it: evt:ApproveSettings by name"),
		s.RefuseEvtSettingsChange)
	httpapi.Command(r, k, setting(change+"/cancel", "CancelEvtSettingsChange", api.ActionConfigureSettings,
		"Cancel it before it is in force: evt:ConfigureSettings or evt:ApproveSettings by name"), s.CancelEvtSettingsChange)
	httpapi.Query(r, k, read("/v1/evt-settings", "GetEvtSettings", "EVT's settings in force"), s.GetEvtSettings)
	httpapi.Query(r, k, read("/v1/evt-settings-catalogue", "GetEvtSettingsCatalogue", "The catalogue of EVT's settings"), s.GetEvtSettingsCatalogue)
}
