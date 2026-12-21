package bootstrap

import (
	"fmt"
	"testing"

	"go.idp.xyz/idp-bento-go/eventing"
	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
)

// 验收标准 V2.145 2 (V2.146): what each module's event refreshes.
func TestWhatAnEventRefreshes(t *testing.T) {
	for name, c := range map[string]struct {
		source, typ, payload, want string
	}{
		"a PHY event of a consolidation":         {"idp-cargo.phy", "LoadingDiscrepancyRecorded.v1", `{"subject_id":"X-1","consolidation_id":"C-1","shipment_id":"SH-1"}`, "[{CONSOLIDATION C-1}]"},
		"a house moved between consolidations":   {"idp-cargo.phy", "HouseTransferred.v1", `{"consolidation_id":"C-2","from_consolidation_id":"C-1","shipment_id":"SH-1"}`, "[{CONSOLIDATION C-2} {CONSOLIDATION C-1}]"},
		"a PHY event of a lot, no consolidation": {"idp-cargo.phy", "CargoReceived.v1", `{"subject_id":"L-1","consolidation_id":"","shipment_id":"SH-1"}`, "[{SHIPMENT SH-1}]"},
		"a FUL event of a shipment":              {"idp-cargo.ful", "ShipmentPlanConfirmed.v1", `{"subject_id":"SH-1"}`, "[{SHIPMENT SH-1}]"},
		"a FUL event naming its consolidation":   {"idp-cargo.ful", "CapacityLinked.v1", `{"subject_id":"SH-1","consolidation_id":"C-1"}`, "[{CONSOLIDATION C-1}]"},
		"a BOOK event":                           {"idp-cargo.book", "CarrierConfirmed.v1", `{"booking_id":"BK-1","consumer_id":"C-1"}`, "[{CONSOLIDATION C-1}]"},
		"a BOOK event of no consolidation":       {"idp-cargo.book", "BookingDrafted.v1", `{"booking_id":"BK-1"}`, "[]"},
		"a SEA event":                            {"idp-cargo.sea", "CarrierFactRecorded.v1", `{"subject_id":"OM-1","consolidation_id":"C-1","movement_id":"OM-1"}`, "[{CONSOLIDATION C-1}]"},
		"an AIR event":                           {"idp-cargo.air", "AirMovementCreated.v1", `{"subject_id":"AM-1","consolidation_id":"C-1"}`, "[{CONSOLIDATION C-1}]"},
		"a DOC event of a house bill":            {"idp-cargo.doc", "DocumentIssued.v1", `{"subject_id":"D-1","shipment_id":"SH-1"}`, "[{SHIPMENT SH-1}]"},
		"EVT's evidence":                         {"idp-cargo.evt", evtapi.EvidenceRecorded, `{"subject_kind":"SHIPMENT","subject_id":"SH-1","evidence_id":"E-1"}`, "[{SHIPMENT SH-1}]"},
		"EVT's own case event: no loop":          {"idp-cargo.evt", evtapi.ExceptionCaseOpened, `{"subject_kind":"CASE","subject_id":"EC-1"}`, "[]"},
		"a FIN event: no trigger reads FIN":      {"idp-cargo.fin", "DebitNoteIssued.v1", `{"consolidation_id":"C-1"}`, "[]"},
		"a payload that is not JSON":             {"idp-cargo.phy", "X.v1", `not json`, "[]"},
	} {
		got := casesOf(eventing.Envelope{Source: c.source, Type: eventing.EventType(c.typ), Payload: []byte(c.payload)})
		if s := fmt.Sprint(got); s != c.want && !(c.want == "[]" && len(got) == 0) {
			t.Errorf("%s: %s, want %s", name, s, c.want)
		}
	}
}
