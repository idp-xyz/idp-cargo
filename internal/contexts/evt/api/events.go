package api

// Source is the event source of every EVT integration event.
const Source = "idp-cargo.evt"

// Published event types; all of a subject share its partition.
const (
	EvidenceRecorded   = "EvidenceRecorded.v1"
	EvidenceSuperseded = "EvidenceSuperseded.v1" // a correction or a retraction; NewEvidenceID names the correction
)

// EventPayload is the JSON payload of every EVT event: identifiers only (rule C3).
type EventPayload struct {
	TenantID      string `json:"tenant_id"`
	SubjectKind   string `json:"subject_kind"`
	SubjectID     string `json:"subject_id"`
	EvidenceID    string `json:"evidence_id"`
	Code          string `json:"code"`
	NewEvidenceID string `json:"new_evidence_id,omitempty"`
}
