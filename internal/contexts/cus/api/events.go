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
}
