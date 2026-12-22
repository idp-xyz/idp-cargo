package api

// Source is the event source of CUS.
const Source = "idp-cargo.cus"

// Event types (design 25 events, the part of V2.148). Payloads carry identifiers only: never a party's name, code or
// contact, never a document's content.
const (
	FilingCapabilityRecorded   = "FilingCapabilityRecorded.v1"   // a capability version, suspensions included
	CustomsCaseOpened          = "CustomsCaseOpened.v1"          // names the shipment
	CustomsEntrustmentRecorded = "CustomsEntrustmentRecorded.v1" // names the entrustment version
	SupportingDocumentAdded    = "SupportingDocumentAdded.v1"    // names the document and its version
	CustomsCaseCancelled       = "CustomsCaseCancelled.v1"

	// V2.149: a declaration's versions and hand-overs to the broker
	DeclarationDrafted              = "DeclarationDrafted.v1"
	DeclarationRevised              = "DeclarationRevised.v1" // a draft saved, or the next version started
	DeclarationPrepared             = "DeclarationPrepared.v1"
	FilingSubmitted                 = "FilingSubmitted.v1"                 // handed over to the broker: never a filing with customs
	FilingBlocked                   = "FilingBlocked.v1"                   // refused: the capability does not allow the broker then
	FilingSubmissionOutcomeRecorded = "FilingSubmissionOutcomeRecorded.v1" // the broker's receipt, a failure, no answer, not received; RETURNED

	// V2.150: customs' receipts and the release evidence
	CustomsReceiptRecorded = "CustomsReceiptRecorded.v1" // names the receipt, its kind and its hand-over
	CustomsReceiptVerified = "CustomsReceiptVerified.v1"
	CustomsReceiptDisputed = "CustomsReceiptDisputed.v1"
	CustomsReleaseIssued   = "CustomsReleaseIssued.v1"  // a shipment's release evidence: Version is its version
	CustomsReleaseRevoked  = "CustomsReleaseRevoked.v1" // names the receipt that took it back
)

// EventPayload is the JSON payload of every CUS event. A capability's events name the legal entity, the kind and the
// version; a case's name the case, its shipment and, for an entrustment or a document, what was written.
type EventPayload struct {
	TenantID        string `json:"tenant_id"`
	LegalEntityID   string `json:"legal_entity_id,omitempty"`
	FilingKind      string `json:"filing_kind,omitempty"`
	Version         int    `json:"version,omitempty"`
	CaseID          string `json:"case_id,omitempty"`
	ShipmentID      string `json:"shipment_id,omitempty"`
	DocumentID      string `json:"document_id,omitempty"`
	DocumentVersion int    `json:"document_version,omitempty"`
	// a declaration's events (V2.149): Version is the declaration version; a hand-over's name it and its outcome
	DeclarationID string `json:"declaration_id,omitempty"`
	SubmissionID  string `json:"submission_id,omitempty"`
	Outcome       string `json:"outcome,omitempty"`
	// a receipt's events (V2.150) name it and its kind; a release evidence version's, the receipt that moved it
	ReceiptID   string `json:"receipt_id,omitempty"`
	ReceiptKind string `json:"receipt_kind,omitempty"`
	// a house manifest's events (V2.152) name it; FilingKind is HOUSE_MANIFEST and Version the manifest version
	ManifestID string `json:"manifest_id,omitempty"`
	// screening's events (V2.155) name the list (Version its version) or the case (Version the run or decision), never a
	// name or an identifier
	ScreeningListID string `json:"screening_list_id,omitempty"`
	ScreeningCaseID string `json:"screening_case_id,omitempty"`
}
