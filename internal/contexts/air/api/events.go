package api

// Source is the event source of every AIR integration event.
const Source = "idp-cargo.air"

// Published event types. Movement events have the movement as subject; series events the legal entity.
const (
	AirMovementOpened            = "AirMovementOpened.v1"
	FlightSegmentsLinked         = "FlightSegmentsLinked.v1"
	CarrierBookingUnlinked       = "CarrierBookingUnlinked.v1" // V2.129
	MawbAssigned                 = "MawbAssigned.v1"
	MawbVoided                   = "MawbVoided.v1"
	HouseWaybillAssociated       = "HouseWaybillAssociated.v1"
	HouseWaybillFactsRefreshed   = "HouseWaybillFactsRefreshed.v1"
	HouseWaybillAssociationEnded = "HouseWaybillAssociationEnded.v1"
	AirMovementCancelled         = "AirMovementCancelled.v1"
	HawbSeriesRegistered         = "HawbSeriesRegistered.v1"
	// AirDocFactsFinalized: the movement's facts were finalized for DOC as version FactsVersion of AirDocFacts v1;
	// DOC reads it with GetAirDocFacts.
	AirDocFactsFinalized = "AirDocFactsFinalized.v1"
	// AirDocFactsSuperseded: a change returned the FINAL movement to OPEN; version FactsVersion is superseded and DOC
	// marks documents built on it stale. The next finalization publishes the next version.
	AirDocFactsSuperseded = "AirDocFactsSuperseded.v1"
)

// EventPayload is the JSON payload of every AIR event: identifiers only, never MAWB or HAWB numbers, names or
// quantities (rule C3); consumers read numbers through queries.
type EventPayload struct {
	TenantID        string `json:"tenant_id"`
	SubjectID       string `json:"subject_id"`
	ConsolidationID string `json:"consolidation_id,omitempty"`
	ShipmentID      string `json:"shipment_id,omitempty"`
	EntryNo         int    `json:"entry_no,omitempty"`
	BookingID       string `json:"booking_id,omitempty"`
	CapacityVersion int    `json:"capacity_version,omitempty"`
	Reason          string `json:"reason,omitempty"`
	FactsVersion    int    `json:"facts_version,omitempty"`
}
