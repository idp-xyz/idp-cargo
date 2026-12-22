package domain

import (
	"errors"
	"testing"
	"time"
)

// V2.148 (the owner's thirty-third decision 1): an order records who files the export declaration, as versions with a
// reason after the first, until it is cancelled; only BROKER names a broker; a transport document's lock does not hold it.
func TestExportCustomsOfTheOrder(t *testing.T) {
	o, err := RecordOrder(draft(palletLine), 0, recordAt, recordAt)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := o.ExportCustoms(); ok {
		t.Fatal("a new order records no arrangement")
	}
	later := recordAt.Add(time.Hour)
	for name, c := range map[string]ExportCustoms{
		"an unknown arrangement":         {Arrangement: "SELF"},
		"a broker named with EXPORTER":   {Arrangement: CustomsByExporter, BrokerPartyID: "B-1"},
		"a broker named with NONE":       {Arrangement: CustomsNone, BrokerPartyID: "B-1"},
		"a broker with spaces around it": {Arrangement: CustomsByBroker, BrokerPartyID: " B-1"},
		"the arrangement in lower case":  {Arrangement: "broker"},
	} {
		if err := o.SetExportCustoms(c, "", "cs-1", later, later); !errors.Is(err, ErrInvalidChange) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := o.SetExportCustoms(ExportCustoms{Arrangement: CustomsByBroker}, "", "cs-1", later, later); err != nil {
		t.Fatalf("the first version, no broker named yet, no reason: %v", err)
	}
	if err := o.SetExportCustoms(ExportCustoms{Arrangement: CustomsByBroker, BrokerPartyID: "B-1"}, "", "cs-1", later, later); !errors.Is(err, ErrInvalidChange) {
		t.Fatalf("a second version without a reason: %v", err)
	}
	if err := o.SetExportCustoms(ExportCustoms{Arrangement: CustomsByBroker}, "again", "cs-1", later, later); !errors.Is(err, ErrInvalidChange) {
		t.Fatalf("a version that changes nothing: %v", err)
	}
	if err := o.LockParties("DOC-1", "docs-1", later, later); err != nil {
		t.Fatal(err)
	}
	if err := o.SetExportCustoms(ExportCustoms{Arrangement: CustomsByBroker, BrokerPartyID: "B-1"}, "the broker is chosen", "cs-1", later, later); err != nil {
		t.Fatalf("a change while a document holds the parties locked: %v", err)
	}
	v, ok := o.ExportCustoms()
	if !ok || v.Version != 2 || v.BrokerPartyID != "B-1" || v.Reason != "the broker is chosen" || len(o.AddedExportCustoms()) != 2 {
		t.Fatalf("current = %+v %v, added %d", v, ok, len(o.AddedExportCustoms()))
	}
	if got := eventList(o); got != "[CustomerOrderRecorded.v1 OrderExportCustomsSet.v1 OrderPartiesLocked.v1 OrderExportCustomsSet.v1]" {
		t.Fatalf("events = %s", got)
	}
	o.Acknowledge()
	if len(o.AddedExportCustoms()) != 0 {
		t.Fatal("acknowledged versions are not added again")
	}

	restored, err := RestoreOrder(o.State())
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := restored.ExportCustoms(); !ok || v.Version != 2 || len(restored.AddedExportCustoms()) != 0 {
		t.Fatalf("restored = %+v %v", v, ok)
	}
	bad := o.State()
	bad.ExportCustomsVersions[1].Reason = ""
	if _, err := RestoreOrder(bad); !errors.Is(err, ErrInvalidOrder) {
		t.Fatalf("a stored second version without its reason: %v", err)
	}

	if err := o.Cancel("cs-1", later, 36); err != nil {
		t.Fatal(err)
	}
	if err := o.SetExportCustoms(ExportCustoms{Arrangement: CustomsNone}, "no longer needed", "cs-1", later, later); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("a change of a cancelled order: %v", err)
	}
}
