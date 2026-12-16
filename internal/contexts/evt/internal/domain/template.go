// Package domain holds EVT's rules: the milestone templates, the evidence an operator records, and the projection of a
// subject's milestones from evidence. It reads no clock and no database.
package domain

// Entry is one milestone of a template. Level says whose it is: a consolidation's entry is inherited by the shipments
// in it. Physical says it happens to the consolidation's loads: a shipment inherits that it happened only while it
// has pieces in them. Enterable says an operator may record evidence of it; DoorOrigin and DoorDestination restrict
// it to shipments whose service starts or ends at a door.
type Entry struct {
	Code            string
	Level           string
	Group           string
	Physical        bool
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
	return Entry{Code: code, Level: LevelShipment, Group: GroupTimeline}
}
func consol(code string) Entry {
	return Entry{Code: code, Level: LevelConsolidation, Group: GroupTimeline}
}

// load is a consolidation's milestone that happens to its loads.
func load(code string) Entry {
	e := consol(code)
	e.Physical = true
	return e
}
func (e Entry) entered() Entry { e.Enterable = true; return e }
func (e Entry) origin() Entry  { e.DoorOrigin = true; return e }
func (e Entry) door() Entry    { e.DoorDestination = true; return e }
func (e Entry) document() Entry {
	e.Group = GroupDocuments
	return e
}

var (
	// AirExportConsol is the air export consolidation's template.
	AirExportConsol = Template{ID: TemplateAirExportConsol, Mode: ModeAir, Entries: []Entry{
		ship(PickedUp).entered().origin(), ship(PlanConfirmed), consol(BookingConfirmed), ship(Received), ship(Screened),
		ship(Attached), load(BuiltUp), load(HandedOver), load(Accepted), load(Manifested), load(Departed),
		load(Arrived), load(ReceivedFromFlight).entered(), ship(DestinationReleased).entered(), ship(ArrivalNotified).entered(),
		ship(Collected).entered(), ship(OutForDelivery).entered().door(), ship(Delivered).entered().door(),
		ship(HouseDocumentIssued).document(), consol(MasterNumberAssigned).document(),
	}}
	// OceanLCLExport is the ocean LCL export's template.
	OceanLCLExport = Template{ID: TemplateOceanLCLExport, Mode: ModeSea, Entries: []Entry{
		ship(PickedUp).entered().origin(), ship(PlanConfirmed), consol(BookingConfirmed), ship(Received), ship(Attached),
		consol(EmptyPickedUp), load(Stuffed), load(Sealed), load(VGMSubmitted), load(GatedIn),
		load(LoadedOnBoard), load(Departed), load(Arrived), load(Devanned).entered(), ship(DestinationReleased).entered(),
		ship(ArrivalNotified).entered(), ship(Collected).entered(), ship(OutForDelivery).entered().door(),
		ship(Delivered).entered().door(), ship(HouseDocumentIssued).document(), consol(MasterNumberAssigned).document(),
	}}
)

// TemplateOf is the template of a transport mode.
func TemplateOf(mode string) (Template, bool) {
	switch mode {
	case ModeAir:
		return AirExportConsol, true
	case ModeSea:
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
	if e.DoorOrigin && scope != DoorToDoor && scope != DoorToPort {
		return false
	}
	if e.DoorDestination && scope != DoorToDoor && scope != PortToDoor {
		return false
	}
	return true
}
