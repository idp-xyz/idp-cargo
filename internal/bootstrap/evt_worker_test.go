package bootstrap

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-bento-go/eventing"
	airapi "go.idp.xyz/idp-cargo/internal/contexts/air/api"
	bookapi "go.idp.xyz/idp-cargo/internal/contexts/book/api"
	docapi "go.idp.xyz/idp-cargo/internal/contexts/doc/api"
	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	seaapi "go.idp.xyz/idp-cargo/internal/contexts/sea/api"
)

// 验收标准 V2.145 2 (V2.146): what each module's event names, with the modules' own event types and payloads.
func TestWhatAnEventRefreshes(t *testing.T) {
	long := strings.Repeat("C", 129)
	for name, c := range map[string]struct {
		source, typ, payload, want, booking string
	}{
		"PHY: a discrepancy of a load":             {phyapi.Source, phyapi.LoadingDiscrepancyRecorded, `{"subject_id":"X-1","consolidation_id":"C-1","shipment_id":"SH-1","execution_id":"X-1"}`, "[{CONSOLIDATION C-1} {SHIPMENT SH-1}]", ""},
		"PHY: a house detached names both":         {phyapi.Source, phyapi.HouseDetached, `{"subject_id":"C-1","consolidation_id":"C-1","shipment_id":"SH-1"}`, "[{CONSOLIDATION C-1} {SHIPMENT SH-1}]", ""},
		"PHY: a house transferred names both ends": {phyapi.Source, phyapi.HouseTransferred, `{"consolidation_id":"C-2","from_consolidation_id":"C-1","shipment_id":"SH-1"}`, "[{CONSOLIDATION C-2} {CONSOLIDATION C-1} {SHIPMENT SH-1}]", ""},
		"PHY: a lot received, no consolidation":    {phyapi.Source, phyapi.CargoReceived, `{"subject_id":"L-1","consolidation_id":"","shipment_id":"SH-1","lot_id":"L-1"}`, "[{SHIPMENT SH-1}]", ""},
		"FUL: a shipment's plan":                   {fulapi.Source, "ShipmentPlanConfirmed.v1", `{"subject_id":"SH-1"}`, "[{SHIPMENT SH-1}]", ""},
		"FUL: a shipment's link to a booking":      {fulapi.Source, "ShipmentCapacityLinked.v1", `{"subject_id":"SH-1","consolidation_id":"C-1","link_no":2}`, "[{CONSOLIDATION C-1} {SHIPMENT SH-1}]", ""},
		"FUL: an operation's, not a shipment":      {fulapi.Source, "ExecutionOperationDone.v1", `{"subject_id":"OP-1"}`, "[]", ""},
		"BOOK: allocated names its consolidation":  {bookapi.Source, "BookingCapacityAllocated.v1", `{"booking_id":"BK-1","consumer_id":"C-1"}`, "[{CONSOLIDATION C-1}]", ""},
		"BOOK: a reschedule names the booking":     {bookapi.Source, "BookingCapacityChanged.v1", `{"booking_id":"BK-1"}`, "[]", "BK-1"},
		"BOOK: confirmed names the booking":        {bookapi.Source, "BookingConfirmed.v1", `{"booking_id":"BK-1"}`, "[]", "BK-1"},
		"SEA: a carrier's report":                  {seaapi.Source, "OceanCarrierFactRecorded.v1", `{"subject_id":"OM-1","consolidation_id":"C-1","movement_id":"OM-1"}`, "[{CONSOLIDATION C-1}]", ""},
		"SEA: such a report released (V2.202)":     {seaapi.Source, seaapi.CarrierLoadingConflictReleased, `{"subject_id":"CV-1","consolidation_id":"C-1","movement_id":"OM-1","release_no":1}`, "[{CONSOLIDATION C-1}]", ""},
		"AIR: a movement":                          {airapi.Source, "AirMovementCreated.v1", `{"subject_id":"AM-1","consolidation_id":"C-1","booking_id":"BK-1"}`, "[{CONSOLIDATION C-1}]", ""},
		"DOC: a house document is the house's":     {docapi.Source, "TransportDocumentIssued.v1", `{"subject_id":"D-1","shipment_id":"SH-1","consolidation_id":"C-1"}`, "[{SHIPMENT SH-1}]", ""},
		"DOC: a master document":                   {docapi.Source, "TransportDocumentIssued.v1", `{"subject_id":"D-2","consolidation_id":"C-1"}`, "[{CONSOLIDATION C-1}]", ""},
		"CUS: a house manifest's receipt (V2.153)": {"idp-cargo.cus", "HouseManifestReceiptRecorded.v1", `{"filing_kind":"HOUSE_MANIFEST","shipment_id":"SH-1","manifest_id":"HM-1","receipt_id":"R-1"}`, "[{SHIPMENT SH-1}]", ""},
		"EVT: evidence":                            {evtapi.Source, evtapi.EvidenceRecorded, `{"subject_kind":"SHIPMENT","subject_id":"SH-1","evidence_id":"E-1"}`, "[{SHIPMENT SH-1}]", ""},
		"EVT: its own case event, no loop":         {evtapi.Source, evtapi.ExceptionCaseOpened, `{"subject_kind":"CASE","subject_id":"EC-1"}`, "[]", ""},
		"FIN: no trigger reads FIN":                {"idp-cargo.fin", "DebitNoteIssued.v1", `{"consolidation_id":"C-1"}`, "[]", ""},
		"an id EVT cannot hold":                    {phyapi.Source, phyapi.CargoReceived, `{"consolidation_id":"` + long + `","shipment_id":"SH-1"}`, "[{SHIPMENT SH-1}]", ""},
		"a payload that is not JSON":               {phyapi.Source, "X.v1", `not json`, "[]", ""},
	} {
		got, booking := casesOf(eventing.Envelope{Source: c.source, Type: eventing.EventType(c.typ), Payload: []byte(c.payload)})
		if s := fmt.Sprint(got); (s != c.want && !(c.want == "[]" && len(got) == 0)) || booking != c.booking {
			t.Errorf("%s: %s %q, want %s %q", name, s, booking, c.want, c.booking)
		}
	}
}

// The review of V2.146 (H1): the refresh runs before the webhook, and the webhook's rejection cannot skip it.
func TestTheRefreshRunsBeforeTheWebhook(t *testing.T) {
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) }))
	t.Cleanup(sink.Close)
	var order []string
	refresh := eventing.PublisherFunc(func(context.Context, eventing.Envelope) error { order = append(order, "refresh"); return nil })
	p := publishers(RelayConfig{SinkURL: sink.URL, Publishers: []eventing.Publisher{refresh}})
	at := time.Now().UTC()
	envelope := eventing.Envelope{SpecVersion: eventing.SpecVersionV1, ID: "e-1", Source: "s", Type: "T.v1", Version: 1, Scope: "t", Subject: "x",
		PartitionKey: "t:x", OccurredAt: at, RecordedAt: at, ContentType: eventing.JSONContentType, Payload: []byte(`{}`)}
	err := p.Publish(context.Background(), envelope)
	if err == nil || fmt.Sprint(order) != "[refresh]" {
		t.Fatalf("the webhook rejected, the refresh run first: %v %v", err, order)
	}
	if only := publishers(RelayConfig{Publishers: []eventing.Publisher{refresh}}); only.Publish(context.Background(), envelope) != nil {
		t.Fatal("no sink: the refresh alone")
	}
}
