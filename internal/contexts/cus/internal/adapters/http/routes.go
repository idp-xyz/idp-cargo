// Package http is CUS's inbound HTTP adapter (V2.148): each route binds the body or the query string to CUS's own api
// command or query, with the tenant and actor of the verified principal, and holds no business rules. CUS authorizes
// its commands itself; the reads are "cus:Read". Recording or suspending a filing capability is
// "cus:ManageFilingCapability", granted by name only.
package http

import (
	"net/http"

	"go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	"go.idp.xyz/idp-cargo/internal/foundation/httpapi"
)

const bc = "cus"

// Service is what the routes call.
type Service interface {
	api.Commands
	api.Queries
	api.DeclarationCommands
	api.DeclarationQueries
	api.ReceiptCommands
	api.ReceiptQueries
	api.ManifestCommands
	api.ManifestQueries
	api.ScreeningCommands
	api.ScreeningQueries
	api.ScreeningGateCommands
	api.ScreeningGateQueries
	api.ListQueries
}

// Kinds maps CUS's error kinds to statuses.
var Kinds = httpapi.Errors{Unauthenticated: api.ErrUnauthenticated, Unauthorized: api.ErrUnauthorized, NotFound: api.ErrNotFound,
	Conflict: api.ErrConflict, IdempotencyConflict: api.ErrIdempotencyConflict, Rejected: api.ErrRejected}

// Register registers CUS's routes.
func Register(r *httpapi.Routes, s Service) {
	k := Kinds
	cmd := func(path, calls, action, summary string) httpapi.Op {
		return httpapi.Op{Method: "POST", Path: path, Context: bc, Calls: calls, Action: action, Summary: summary}
	}
	read := func(path, calls, summary string) httpapi.Op {
		return httpapi.Op{Method: "GET", Path: path, Context: bc, Calls: calls, Summary: summary}
	}
	named := func(o httpapi.Op) httpapi.Op { o.Named = true; return o }
	// screening's reads: the compliance staff's, by name only (the owner's thirty-seventh decision 4)
	screening := func(path, calls, summary string) httpapi.Op {
		return httpapi.Op{Method: "GET", Path: path, Context: bc, Calls: calls, Action: api.ActionReadScreening, Named: true, Summary: summary}
	}
	created := func(o httpapi.Op) httpapi.Op { o.Status = http.StatusCreated; return o }

	httpapi.Command(r, k, named(cmd("/v1/filing-capabilities", "RecordFilingCapability", api.ActionManageFilingCapability,
		"Record a legal entity's filing capability for a kind of filing: L0, or L1 with its customs brokers (by name only)")), s.RecordFilingCapability)
	httpapi.Command(r, k, named(cmd("/v1/filing-capabilities/suspend", "SuspendFilingCapability", api.ActionManageFilingCapability,
		"Suspend a filing capability: L0 until a new version (by name only)")), s.SuspendFilingCapability)
	httpapi.Query(r, k, read("/v1/filing-capabilities", "GetFilingCapability", "The capability in force at an instant and the level it gives"), s.GetFilingCapability)
	httpapi.Query(r, k, read("/v1/filing-capabilities/versions", "ListFilingCapabilityVersions", "Every version of a capability"), s.ListFilingCapabilityVersions)

	httpapi.Command(r, k, created(cmd("/v1/customs-cases", "OpenCustomsCase", api.ActionOpenCustomsCase,
		"Open a shipment's customs case: who exports and who files, from the orders unless given")), s.OpenCustomsCase)
	httpapi.Query(r, k, read("/v1/customs-case-summaries", "ListCustomsCaseSummaries",
		"List the customs cases, the latest opened first, a page at a time (V2.192)"), s.ListCustomsCaseSummaries)
	httpapi.Query(r, k, read("/v1/customs-cases/{case_id}", "GetCustomsCase", "A customs case: what it froze, entrustments, documents, status"), s.GetCustomsCase)
	httpapi.Command(r, k, cmd("/v1/customs-cases/{case_id}/entrustments", "RecordEntrustment", api.ActionRecordEntrustment,
		"Record the exporter's entrustment of the broker"), s.RecordEntrustment)
	httpapi.Command(r, k, cmd("/v1/customs-cases/{case_id}/documents", "AddSupportingDocument", api.ActionAddSupportingDocument,
		"Record a supporting document, or its next version"), s.AddSupportingDocument)
	httpapi.Command(r, k, cmd("/v1/customs-cases/{case_id}/cancel", "CancelCustomsCase", api.ActionCancelCustomsCase, "Cancel a customs case"),
		s.CancelCustomsCase)
	httpapi.Query(r, k, read("/v1/shipments/{shipment_id}/customs-case", "FindCustomsCaseOfShipment", "A shipment's customs case that is not cancelled"),
		s.FindCustomsCaseOfShipment)

	// V2.149: export declaration data, prepared for the case's broker and handed over to it
	const decl = "/v1/export-declarations/{declaration_id}"
	httpapi.Command(r, k, created(cmd("/v1/customs-cases/{case_id}/declarations", "DraftExportDeclaration", api.ActionDraftExportDeclaration,
		"Draft a declaration of a case in progress: the facts from the case, ORG, the order and the house document, the rest and the goods lines given")),
		s.DraftExportDeclaration)
	httpapi.Query(r, k, read("/v1/customs-cases/{case_id}/declarations", "ListDeclarationsOfCase", "A case's declarations"), s.ListDeclarationsOfCase)
	httpapi.Command(r, k, cmd(decl+"/draft", "SaveDeclarationDraft", api.ActionSaveDeclarationDraft,
		"Save the draft with the facts read again, or start the next version (with its reason)"), s.SaveDeclarationDraft)
	httpapi.Command(r, k, cmd(decl+"/prepare", "PrepareDeclarationVersion", api.ActionPrepareDeclarationVersion,
		"Prepare the draft: refused when the facts changed or it is incomplete"), s.PrepareDeclarationVersion)
	httpapi.Command(r, k, created(cmd(decl+"/hand-overs", "HandOverDeclaration", api.ActionHandOverDeclaration,
		"Record the latest version handed over to the case's broker, with the PDF's digest; blocked when the capability does not allow it")),
		s.HandOverDeclaration)
	httpapi.Command(r, k, cmd("/v1/hand-overs/{submission_id}/outcomes", "RecordHandOverOutcome", api.ActionRecordHandOverOutcome,
		"Record what became of a hand-over: the broker's receipt, a failure, no answer, not received"), s.RecordHandOverOutcome)
	httpapi.Query(r, k, read(decl, "GetExportDeclaration", "A declaration: its versions and hand-overs"), s.GetExportDeclaration)
	httpapi.Query(r, k, read(decl+"/versions/{version}", "GetDeclarationVersion",
		"A version (0: the latest): its content with each value's source, its changes from the one before, a draft's problems"), s.GetDeclarationVersion)
	httpapi.Query(r, k, read(decl+"/versions/{version}/pdf", "RenderDeclarationVersion", "A version as the declaration data PDF handed to the broker (base64)"),
		s.RenderDeclarationVersion)

	// V2.150: customs' receipts, their checks and the release evidence
	const receipt = "/v1/customs-receipts/{receipt_id}"
	httpapi.Command(r, k, created(cmd("/v1/customs-cases/{case_id}/receipts", "RecordCustomsReceipt", api.ActionRecordCustomsReceipt,
		"Record customs' receipt of a hand-over (an exporter's case: of the case); a source's message recorded before, not disputed, answers its first receipt, and is refused when it says something else")),
		s.RecordCustomsReceipt)
	httpapi.Query(r, k, read("/v1/customs-cases/{case_id}/receipts", "ListCustomsReceipts",
		"A case's receipts with their checks, its status as they make it and its release evidence"), s.ListCustomsReceipts)
	httpapi.Query(r, k, read(receipt, "GetCustomsReceipt", "A receipt with its checks"), s.GetCustomsReceipt)
	httpapi.Command(r, k, cmd(receipt+"/verification", "VerifyCustomsReceipt", api.ActionVerifyCustomsReceipt,
		"Verify a receipt: by another person than who recorded it for a release, an inspection, a hold or an official document"), s.VerifyCustomsReceipt)
	httpapi.Command(r, k, cmd(receipt+"/dispute", "DisputeCustomsReceipt", api.ActionDisputeCustomsReceipt,
		"Mark a receipt disputed, with the reason: it no longer counts"), s.DisputeCustomsReceipt)
	httpapi.Query(r, k, read("/v1/shipments/{shipment_id}/customs-release", "GetCustomsRelease",
		"A shipment's customs release evidence: the version in force and every version"), s.GetCustomsRelease)

	// V2.152: house manifests
	const hm = "/v1/house-manifests/{manifest_id}"
	httpapi.Command(r, k, cmd("/v1/documents/{document_id}/house-manifests/reconcile", "ReconcileHouseManifests", api.ActionReconcileHouseManifests,
		"Bring a house document's manifests to DOC's data now: open one, draft its next version, or draft a deletion (the worker runs it on DOC's events)"),
		s.ReconcileHouseManifests)
	httpapi.Query(r, k, read("/v1/documents/{document_id}/house-manifests", "ListHouseManifestsOfDocument", "A house document's manifests"),
		s.ListHouseManifestsOfDocument)
	httpapi.Query(r, k, read("/v1/house-manifest-summaries", "ListHouseManifestSummaries",
		"List the house manifests, the latest opened first, a page at a time (V2.192)"), s.ListHouseManifestSummaries)
	httpapi.Query(r, k, read("/v1/house-manifests/to-update", "ListHouseManifestsToUpdate", "The house manifests with a draft to prepare and hand over"),
		s.ListHouseManifestsToUpdate)
	httpapi.Query(r, k, read(hm, "GetHouseManifest", "A house manifest: its versions, hand-overs and receipts"), s.GetHouseManifest)
	httpapi.Command(r, k, cmd(hm+"/prepare", "PrepareHouseManifest", api.ActionPrepareHouseManifest,
		"Prepare the draft against DOC's data now; after the time limit, a change or a deletion states its change application"), s.PrepareHouseManifest)
	httpapi.Command(r, k, created(cmd(hm+"/hand-overs", "HandOverHouseManifest", api.ActionHandOverHouseManifest,
		"Record the latest version handed over to a transmitter the house manifest capability lists, with the PDF's digest and the time limit")),
		s.HandOverHouseManifest)
	httpapi.Command(r, k, cmd("/v1/manifest-hand-overs/{submission_id}/outcomes", "RecordManifestOutcome", api.ActionRecordManifestOutcome,
		"Record what became of a hand-over with the transmitter"), s.RecordManifestOutcome)
	httpapi.Command(r, k, created(cmd(hm+"/receipts", "RecordManifestReceipt", api.ActionRecordManifestReceipt,
		"Record customs' receipt of a house manifest; a source's message recorded before, not disputed, answers its first receipt, and is refused when it says something else")), s.RecordManifestReceipt)
	httpapi.Command(r, k, cmd(hm+"/receipts/{receipt_id}/verification", "VerifyManifestReceipt", api.ActionVerifyManifestReceipt,
		"Verify a receipt: an official document by another person than who recorded it"), s.VerifyManifestReceipt)
	httpapi.Command(r, k, cmd(hm+"/receipts/{receipt_id}/dispute", "DisputeManifestReceipt", api.ActionDisputeManifestReceipt,
		"Mark a receipt disputed, with the reason"), s.DisputeManifestReceipt)
	httpapi.Query(r, k, read(hm+"/versions/{version}/pdf", "RenderHouseManifestVersion", "A version as the house manifest data PDF (base64)"),
		s.RenderHouseManifestVersion)

	// screening (V2.155): the compliance staff's lists and decisions, granted by name only
	const sl, sc = "/v1/screening-lists/{list_id}", "/v1/screening-cases/{case_id}"
	importList := named(cmd("/v1/screening-lists/{list_id}/versions", "ImportScreeningList", api.ActionImportScreeningList,
		"Import a version of a list, with its source, digest and entries: up to 16 MiB (V2.196)"))
	importList.MaxBody = 16 << 20
	httpapi.Command(r, k, importList, s.ImportScreeningList)
	httpapi.Command(r, k, named(cmd(sl+"/versions/{version}/verify", "VerifyScreeningList", api.ActionVerifyScreeningList,
		"Make the imported version active, by another compliance person")), s.VerifyScreeningList)
	httpapi.Query(r, k, screening("/v1/screening-lists", "ListScreeningLists", "The tenant's lists"), s.ListScreeningLists)
	httpapi.Query(r, k, screening(sl, "GetScreeningList", "A list with its versions"), s.GetScreeningList)
	httpapi.Query(r, k, screening(sl+"/versions/{version}/entries", "ListScreeningEntries",
		"The entries of a version, a page at a time, to check against its source (V2.196)"), s.ListScreeningEntries)
	httpapi.Command(r, k, cmd("/v1/parties/{party_id}/screening", "ScreenParty", api.ActionScreenSubjects, "Screen an ORG party now (the worker does on ORG's events)"),
		s.ScreenParty)
	httpapi.Command(r, k, cmd("/v1/orders/{order_id}/screening", "ScreenOrder", api.ActionScreenSubjects, "Screen the addresses an order overrides"), s.ScreenOrder)
	httpapi.Command(r, k, cmd("/v1/screening/rescreen", "RescreenAll", api.ActionScreenSubjects,
		"Screen a batch of what is not screened against the lists' active versions: the stale cases, then a page of the trading parties never "+
			"screened; call again with next while more (the worker does on a list's new version and at each sweep)"), s.RescreenAll)
	httpapi.Query(r, k, screening("/v1/screening-cases/held", "ListScreeningHolds", "The cases held, pending review or confirmed, the longest held first, the confirmed last: the compliance staff's list"),
		s.ListScreeningHolds)
	httpapi.Query(r, k, screening(sc, "GetScreeningCase", "A subject's case: its runs, matches and decisions"), s.GetScreeningCase)
	httpapi.Command(r, k, named(cmd(sc+"/release", "ReleaseScreeningHold", api.ActionReleaseScreeningHold,
		"Release the hold with its reason and basis (not by the run's operator; nothing after a confirmed hit)")), s.ReleaseScreeningHold)
	httpapi.Command(r, k, named(cmd(sc+"/review", "ReviewScreeningRelease", api.ActionReviewScreeningHold,
		"Review a HIGH match's release, by another compliance person (not the run's operator)")), s.ReviewScreeningRelease)
	httpapi.Command(r, k, named(cmd(sc+"/confirm", "ConfirmScreeningHit", api.ActionConfirmScreeningHit,
		"Confirm the hit with its report, or why none is needed: final while its entry is listed")), s.ConfirmScreeningHit)

	// the screening gate (V2.156): enabled or disabled by the compliance staff, by name only
	httpapi.Command(r, k, named(cmd("/v1/screening-gate", "SetScreeningGate", api.ActionManageScreeningGate,
		"Enable the tenant's screening gate (the subjects are screened again), or disable it with its reason")), s.SetScreeningGate)
	httpapi.Query(r, k, read("/v1/screening-gate", "GetScreeningGate", "The tenant's screening gate: enabled or not, its versions"), s.GetScreeningGate)
}
