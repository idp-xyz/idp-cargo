package bootstrap

import (
	"fmt"
	"testing"

	evtapi "go.idp.xyz/idp-cargo/internal/contexts/evt/api"
)

// V2.190: a scope's refresh covers the events that waited when it began, in its tenant and scope alone, until the next.
func TestTheEventsARefreshCovers(t *testing.T) {
	consol := func(id string) evtapi.WatchedSubject {
		return evtapi.WatchedSubject{Kind: evtapi.SubjectConsolidation, ID: id}
	}
	var c coveredEvents
	if c.covers("T", consol("C-1"), "E-1") {
		t.Fatal("covered before any refresh")
	}
	c.cover("T", consol("C-1"), map[string]bool{"E-1": true, "E-2": true})
	for _, x := range []struct {
		tenant, scope, event string
		want                 bool
	}{{"T", "C-1", "E-1", true}, {"T", "C-1", "E-2", true}, {"T", "C-1", "E-3", false}, {"T", "C-1", "", false}, {"T", "C-2", "E-1", false}, {"U", "C-1", "E-1", false}} {
		if got := c.covers(x.tenant, consol(x.scope), x.event); got != x.want {
			t.Errorf("%+v: %v", x, got)
		}
	}
	if c.covers("T", evtapi.WatchedSubject{Kind: evtapi.SubjectShipment, ID: "C-1"}, "E-1") {
		t.Error("a shipment of the same id")
	}
	c.cover("T", consol("C-1"), map[string]bool{"E-3": true})
	if c.covers("T", consol("C-1"), "E-1") || !c.covers("T", consol("C-1"), "E-3") {
		t.Error("the next refresh replaces what the one before covered")
	}
	c.cover("T", consol("C-1"), nil)
	if c.covers("T", consol("C-1"), "E-3") || len(c.scopes) != 0 {
		t.Error("nothing waited: nothing is kept")
	}
	for i := range maxCovered + 1 {
		c.cover("T", consol(fmt.Sprint("C-", i)), map[string]bool{"E": true})
	}
	if len(c.scopes) != 1 || !c.covers("T", consol(fmt.Sprint("C-", maxCovered)), "E") {
		t.Errorf("what is kept is bounded: %d scopes", len(c.scopes))
	}
}
