// Package domain holds EVT's rules: the milestone templates, the evidence an operator records, and the projection of a
// subject's milestones from evidence. It reads no clock and no database.
package domain

import "go.idp.xyz/idp-cargo/internal/contexts/evt/api"

// Entry is one milestone of a template. Level says whose it is: a consolidation's entry is inherited by the shipments
// in it. Enterable says an operator may record evidence of it; DoorOrigin and DoorDestination restrict it to shipments
// whose service starts or ends at a door.
type Entry struct {
	Code            string
	Level           string
	Group           string
	Enterable       bool
	DoorOrigin      bool
	DoorDestination bool
}

// Template is the ordered milestones of a kind of movement (验收标准_阶段6_跟踪与里程碑.md 四).
type Template struct {
	ID      string
	Mode    string
	Entries []Entry
}

func ship(code string) Entry {
	return Entry{Code: code, Level: api.LevelShipment, Group: api.GroupTimeline}
}
func consol(code string) Entry {
	return Entry{Code: code, Level: api.LevelConsolidation, Group: api.GroupTimeline}
}
func (e Entry) entered() Entry { e.Enterable = true; return e }
func (e Entry) origin() Entry  { e.DoorOrigin = true; return e }
func (e Entry) door() Entry    { e.DoorDestination = true; return e }
func (e Entry) document() Entry {
	e.Group = api.GroupDocuments
	return e
}

var (
	// AirExportConsol is the air export consolidation's template.
	AirExportConsol = Template{ID: api.TemplateAirExportConsol, Mode: api.ModeAir, Entries: []Entry{
		ship(api.PickedUp).entered().origin(), ship(api.PlanConfirmed), consol(api.BookingConfirmed), ship(api.Received), ship(api.Screened),
		ship(api.Attached), consol(api.BuiltUp), consol(api.HandedOver), consol(api.Accepted), consol(api.Manifested), consol(api.Departed),
		consol(api.Arrived), consol(api.ReceivedFromFlight).entered(), ship(api.DestinationReleased).entered(), ship(api.ArrivalNotified).entered(),
		ship(api.Collected).entered(), ship(api.OutForDelivery).entered().door(), ship(api.Delivered).entered().door(),
		ship(api.HouseDocumentIssued).document(), consol(api.MasterNumberAssigned).document(),
	}}
	// OceanLCLExport is the ocean LCL export's template.
	OceanLCLExport = Template{ID: api.TemplateOceanLCLExport, Mode: api.ModeSea, Entries: []Entry{
		ship(api.PickedUp).entered().origin(), ship(api.PlanConfirmed), consol(api.BookingConfirmed), ship(api.Received), ship(api.Attached),
		consol(api.EmptyPickedUp).entered(), consol(api.Stuffed), consol(api.Sealed), consol(api.VGMSubmitted), consol(api.GatedIn).entered(),
		consol(api.LoadedOnBoard), consol(api.Departed), consol(api.Arrived), consol(api.Devanned).entered(), ship(api.DestinationReleased).entered(),
		ship(api.ArrivalNotified).entered(), ship(api.Collected).entered(), ship(api.OutForDelivery).entered().door(),
		ship(api.Delivered).entered().door(), ship(api.HouseDocumentIssued).document(), consol(api.MasterNumberAssigned).document(),
	}}
)

// TemplateOf is the template of a transport mode.
func TemplateOf(mode string) (Template, bool) {
	switch mode {
	case api.ModeAir:
		return AirExportConsol, true
	case api.ModeSea:
		return OceanLCLExport, true
	}
	return Template{}, false
}

// Entry finds a milestone of the template.
func (t Template) Entry(code string) (Entry, bool) {
	for _, e := range t.Entries {
		if e.Code == code {
			return e, true
		}
	}
	return Entry{}, false
}

// Applies reports whether the entry is a milestone of a shipment with the service scope: a door at the origin for
// PICKED_UP, a door at the destination for the delivery. A scope not stated is a port at both ends.
func (e Entry) Applies(scope string) bool {
	if e.DoorOrigin && scope != api.DoorToDoor && scope != api.DoorToPort {
		return false
	}
	if e.DoorDestination && scope != api.DoorToDoor && scope != api.PortToDoor {
		return false
	}
	return true
}
