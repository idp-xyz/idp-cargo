package bootstrap

import (
	"strings"
	"testing"

	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
	seaapi "go.idp.xyz/idp-cargo/internal/contexts/sea/api"
)

// 验收标准_阶段9 五之二 2, 3 (V2.170): DCSA's events and Cargo's air statuses read into what Cargo does with them: the
// actual equipment and transport events the table names converted, the others recorded only, the unreadable ones
// waiting with why.
func TestTheInboundFormats(t *testing.T) {
	const call = `"transportCall":{"UNLocationCode":"CNSHG","carrierExportVoyageNumber":"0123W","vessel":{"vesselName":"EVER GIVEN"}}`
	dcsa := `[
	 {"eventType":"EQUIPMENT","eventClassifierCode":"ACT","eventDateTime":"2026-12-20T08:00:00Z","equipmentEventTypeCode":"GTIN","equipmentReference":"CSQU3054383","emptyIndicatorCode":"LADEN","eventLocation":{"UNLocationCode":"CNSHG"}},
	 {"eventType":"EQUIPMENT","eventClassifierCode":"ACT","eventDateTime":"2026-12-20T09:00:00Z","equipmentEventTypeCode":"LOAD","equipmentReference":"csqu3054383",` + call + `},
	 {"eventType":"EQUIPMENT","eventClassifierCode":"ACT","eventDateTime":"2026-12-20T09:00:00Z","equipmentEventTypeCode":"PICK","equipmentReference":"CSQU3054383","emptyIndicatorCode":"LADEN","eventLocation":{"UNLocationCode":"CNSHG"}},
	 {"eventType":"EQUIPMENT","eventClassifierCode":"ACT","eventDateTime":"2026-12-20T09:00:00Z","equipmentEventTypeCode":"PICK","equipmentReference":"CSQU3054383","emptyIndicatorCode":"EMPTY","eventLocation":{"UNLocationCode":"CNSHG"}},
	 {"eventType":"EQUIPMENT","eventClassifierCode":"EST","eventDateTime":"2026-12-21T09:00:00Z","equipmentEventTypeCode":"DISC","equipmentReference":"CSQU3054383"},
	 {"eventType":"EQUIPMENT","eventClassifierCode":"ACT","eventDateTime":"2026-12-20T09:00:00Z","equipmentEventTypeCode":"GTIN","equipmentReference":"CSQU3054384","emptyIndicatorCode":"LADEN","eventLocation":{"UNLocationCode":"CNSHG"}},
	 {"eventType":"EQUIPMENT","eventClassifierCode":"ACT","eventDateTime":"2026-12-20T09:00:00Z","equipmentEventTypeCode":"DISC","equipmentReference":"CSQU3054383"},
	 {"eventType":"TRANSPORT","eventClassifierCode":"ACT","eventDateTime":"2026-12-20T12:00:00Z","transportEventTypeCode":"DEPA",` + call + `,
	  "documentReferences":[{"documentReferenceType":"BKG","documentReferenceValue":"B1"},{"documentReferenceType":"TRD","documentReferenceValue":"linu2611000457"},{"documentReferenceType":"TRD","documentReferenceValue":"LINU2611000458"},{"documentReferenceType":"TRD","documentReferenceValue":"LINU2611000457"}]},
	 {"eventType":"TRANSPORT","eventClassifierCode":"ACT","eventDateTime":"2026-12-20T12:00:00Z","transportEventTypeCode":"ARRI",` + call + `},
	 {"eventType":"SHIPMENT","eventClassifierCode":"ACT","eventDateTime":"2026-12-20T12:00:00Z","shipmentEventTypeCode":"CONF"},
	 {"eventType":"WEATHER","eventClassifierCode":"ACT","eventDateTime":"2026-12-20T12:00:00Z"},
	 {"eventType":"EQUIPMENT","eventClassifierCode":"ACT","eventDateTime":"2026-12-20T09:00:00Z","equipmentEventTypeCode":"GTIN","equipmentReference":"CSQU3054383","emptyIndicatorCode":"EMPTY","eventLocation":{"UNLocationCode":"USLAX"}},
	 {"eventType":"EQUIPMENT","eventClassifierCode":"act","eventDateTime":"2026-12-20T09:00:00Z","equipmentEventTypeCode":"GTIN","equipmentReference":"CSQU3054383"},
	 {},
	 null,
	 {"eventType":"EQUIPMENT","eventClassifierCode":"ACT","eventDateTime":"2026-12-28T09:00:00Z","equipmentEventTypeCode":"DISC","equipmentReference":"CSQU3054383",
	  "transportCall":{"UNLocationCode":"USLAX","carrierExportVoyageNumber":"0123W","carrierImportVoyageNumber":"0123E","vessel":{"vesselName":"EVER GIVEN"}}},
	 {"eventType":"TRANSPORT","eventClassifierCode":"ACT","eventDateTime":"2026-12-20T12:00:00Z","transportEventTypeCode":"DEPA",
	  "documentReferences":[{"documentReferenceType":"TRD","documentReferenceValue":"LINU2611000459"}]},
	 {"eventType":"EQUIPMENT","eventClassifierCode":"ACT","eventDateTime":"2026-12-20T09:00:00Z","equipmentEventTypeCode":"STUF","equipmentReference":"CSQU3054383"},
	 {"eventType":"EQUIPMENT","eventClassifierCode":"ACT","eventDateTime":"2026-12-20T09:00:00Z","equipmentEventTypeCode":"GTOT","equipmentReference":"CSQU3054383","eventLocation":{"UNLocationCode":"CNSHG"}},
	 {"eventType":"EQUIPMENT","eventClassifierCode":"ACT","eventDateTime":"2026-12-28T09:00:00Z","equipmentEventTypeCode":"DISC","equipmentReference":"CSQU3054383",
	  "transportCall":{"UNLocationCode":"USLAX","carrierExportVoyageNumber":"0123W","vessel":{"vesselName":"EVER GIVEN"}}}
	]`
	items, err := parseInbound(FormatDCSA, []byte(dcsa))
	if err != nil {
		t.Fatal(err)
	}
	type want struct{ do, kind, ref, why string }
	wants := []want{
		{itemVisitEvent, seaapi.EventGateIn, "CSQU3054383", ""},
		{itemCarrierFact, seaapi.CarrierLoaded, "CSQU3054383", ""},
		{"", "", "", "a laden container picked up"},
		{itemVisitEvent, seaapi.EventEmptyPickedUp, "CSQU3054383", ""},
		{"", "", "", "only actual events (ACT)"},
		{"", "", "", "not a container number of ISO 6346"},
		{"", "", "", "names no vessel or voyage"},
		{itemCarrierFact, seaapi.CarrierDeparted, "LINU2611000457", ""},
		{itemCarrierFact, seaapi.CarrierDeparted, "LINU2611000458", ""},
		{"", "", "", `transport event "ARRI"`},
		{"", "", "", "booking channel"},
		{"", "", "", `eventType "WEATHER"`},
		{"", "", "", "an empty container's gate event"},
		{"", "", "", `eventClassifierCode "act"`},
		{"", "", "", `eventType ""`},
		{"", "", "", `eventType ""`},
		{itemCarrierFact, seaapi.CarrierDischarged, "CSQU3054383", ""},
		{"", "", "", "names no vessel or voyage"},
		{"", "", "", `equipment event "STUF"`},
		{"", "", "", `emptyIndicatorCode "" is not EMPTY or LADEN`},
		{itemCarrierFact, seaapi.CarrierDischarged, "CSQU3054383", ""},
	}
	if len(items) != len(wants) {
		t.Fatalf("%d items: %+v", len(items), items)
	}
	for i, w := range wants {
		it := items[i]
		ref := it.Container + it.Bill
		why := it.Recorded + it.Invalid
		if it.Do != w.do || it.Kind != w.kind || w.do != "" && ref != w.ref || !strings.Contains(why, w.why) || w.do != "" && why != "" {
			t.Errorf("item %d: %+v, want %+v", i+1, it, w)
		}
	}
	if items[1].Vessel != "EVER GIVEN" || items[1].Voyage != "0123W" || items[0].Location != "CNSHG" || items[0].Port != portLoading || !strings.HasPrefix(items[7].Summary, "#8 ") {
		t.Errorf("the details: %+v / %+v", items[0], items[1])
	}
	if items[16].Voyage != "0123E" || items[20].Voyage != "0123W" { // a discharge is of its import voyage (L2), else of the one given (五之四 2)
		t.Errorf("the discharges' voyages: %+v / %+v", items[16], items[20])
	}
	if odd, _ := parseInbound(FormatDCSA, []byte(`{"eventType":"SHIPMENT","eventClassifierCode":"ACT","eventDateTime":"2026-12-20T12:00:00Z","shipmentEventTypeCode":"x\u0000y"}`)); strings.ContainsRune(odd[0].Summary, 0) {
		t.Errorf("a NUL kept: %q", odd[0].Summary)
	}

	air := `[{"awb":"781-12345675","status":"DEP","at":"2026-12-20T08:00:00Z","airport":"PVG","flight":"MU587/20DEC","pieces":10,"weight_kg":120.4},
	 {"awb":"781-12345675","status":"RCF","at":"2026-12-21T08:00:00Z","airport":"LAX","flight":"MU587/20DEC","pieces":10},
	 {"awb":"781-12345670","status":"DEP","at":"2026-12-20T08:00:00Z","flight":"MU587/20DEC","pieces":10},
	 {"awb":"781-12345675","status":"XYZ","at":"2026-12-20T08:00:00Z","flight":"MU587/20DEC","pieces":10},
	 {"awb":"781-12345675","status":"ARR","at":"2026-12-20T08:00:00Z","pieces":10},
	 {"awb":"781-12345675","status":"MAN","at":"2026-12-20T08:00:00Z","flight":"MU587/20DEC","pieces":10,"shipper":"x"},
	 {"awb":"781-12345675","status":"FOW","at":"2026-12-20T08:00:00Z","flight":"MU587/20DEC","pieces":10}]`
	if items, err = parseInbound(FormatAirStatus, []byte(air)); err != nil {
		t.Fatal(err)
	}
	if it := items[0]; it.Do != itemAirEvidence || it.Kind != phyapi.CarrierDeparted || it.WeightKg != 120 || it.Pieces != 10 || it.Flight != "MU587/20DEC" {
		t.Errorf("a departure: %+v", it)
	}
	if it := items[1]; it.Do != itemEVTEvidence || it.Kind != "RECEIVED_FROM_FLIGHT" || it.Location != "LAX" { // 五之三 7
		t.Errorf("a received from flight: %+v", it)
	}
	for i, why := range map[int]string{2: "check digit", 3: `"XYZ" is not an FSU status`, 4: "its pieces and the flight", 5: "unknown field", 6: "status FOW: no command in Cargo takes it"} {
		if got := items[i].Recorded + items[i].Invalid; items[i].Do != "" || !strings.Contains(got, why) {
			t.Errorf("status %d: %+v, want %q", i+1, items[i], why)
		}
	}
	for name, body := range map[string]string{"empty": " ", "not JSON": "<FSU/14>", "no event": "[]", "a number": "7"} {
		if _, err = parseInbound(FormatAirStatus, []byte(body)); err == nil {
			t.Errorf("%s: read", name)
		}
	}
	if got := Signature([]byte(strings.Repeat("k", 32)), "1766217600", "M-1", []byte(`{}`)); !strings.HasPrefix(got, "sha256=") || len(got) != 71 ||
		got == Signature([]byte(strings.Repeat("k", 32)), "1766217601", "M-1", []byte(`{}`)) {
		t.Errorf("the signature: %s", got)
	}
}
