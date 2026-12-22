// Package domain holds EVT's rules: the milestone templates, the evidence an operator records, and the projection of a
// subject's milestones from evidence. It reads no clock and no database.
package domain

// Entry is one milestone of a template. Level says whose it is: a consolidation's entry is inherited by the shipments
// in it. Physical says it happens to the consolidation's loads: a shipment inherits that it happened only while it
// has pieces in them. Enterable says an operator may record evidence of it; DoorOrigin and DoorDestination restrict
// it to shipments whose service starts or ends at a door. OwnContainer restricts it to a consolidation in the
// forwarder's own container, CoLoad to a co-loader's (the owner's twenty-seventh decision, 1): a co-load has no empty
// container, stuffing, seal, VGM or gate-in of the forwarder's, and has the tender to the co-loader's CFS.
type Entry struct {
	Code            string
	Level           string
	Group           string
	Physical        bool
	Enterable       bool
	DoorOrigin      bool
	DoorDestination bool
	OwnContainer    bool
	CoLoad          bool
	// Customs restricts it to a shipment whose orders say who files its export declaration (V2.151).
	Customs bool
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
func (e Entry) own() Entry     { e.OwnContainer = true; return e }
func (e Entry) coLoad() Entry  { e.CoLoad = true; return e }
func (e Entry) customs() Entry { e.Customs = true; return e }
func (e Entry) document() Entry {
	e.Group = GroupDocuments
	return e
}
func (e Entry) finance() Entry {
	e.Group = GroupFinance
	return e
}

var (
	// AirExportConsol is the air export consolidation's template.
	AirExportConsol = Template{ID: TemplateAirExportConsol, Mode: ModeAir, Entries: []Entry{
		ship(PickedUp).entered().origin(), ship(PlanConfirmed), consol(BookingConfirmed), ship(Received), ship(Screened),
		ship(Attached), ship(CustomsAccepted).customs(), ship(CustomsReleased).customs(), load(BuiltUp), load(HandedOver), load(Accepted), load(Manifested), load(Departed),
		load(Arrived), load(ReceivedFromFlight).entered(), ship(DestinationReleased).entered(), ship(ArrivalNotified).entered(),
		ship(Collected).entered(), ship(OutForDelivery).entered().door(), ship(Delivered).entered().door(),
		ship(HouseDocumentIssued).document(), ship(HouseManifestAccepted).document(), consol(MasterNumberAssigned).document(),
		ship(ChargesSettled).finance(), // V2.164
	}}
	// OceanLCLExport is the ocean LCL export's template.
	OceanLCLExport = Template{ID: TemplateOceanLCLExport, Mode: ModeSea, Entries: []Entry{
		ship(PickedUp).entered().origin(), ship(PlanConfirmed), consol(BookingConfirmed), ship(Received), ship(Attached),
		ship(CustomsAccepted).customs(), ship(CustomsReleased).customs(), load(HandedOver).coLoad(), consol(EmptyPickedUp).own(), load(Stuffed).own(), load(Sealed).own(), load(VGMSubmitted).own(), load(GatedIn).own(),
		load(LoadedOnBoard), load(Departed), load(Arrived), load(Devanned).entered(), ship(DestinationReleased).entered(),
		ship(ArrivalNotified).entered(), ship(Collected).entered(), ship(OutForDelivery).entered().door(),
		ship(Delivered).entered().door(), ship(HouseDocumentIssued).document(), ship(HouseManifestAccepted).document(),
		consol(MasterNumberAssigned).document(), ship(ChargesSettled).finance(), // V2.164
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

// Applies reports whether the entry is a milestone of a shipment with the service scope, in a consolidation of the
// kind, with or without export customs: a door at the origin for PICKED_UP, a door at the destination for the delivery
// (a scope not stated is a port at both ends); the forwarder's own container, or a co-loader's; the customs steps when
// its orders say who files its export declaration.
func (e Entry) Applies(scope string, coLoad, customs bool) bool {
	if e.Customs && !customs {
		return false
	}
	if e.DoorOrigin && scope != DoorToDoor && scope != DoorToPort {
		return false
	}
	if e.DoorDestination && scope != DoorToDoor && scope != PortToDoor {
		return false
	}
	return e.OfKind(coLoad)
}

// OfKind reports whether the entry is a milestone of a consolidation of the kind.
func (e Entry) OfKind(coLoad bool) bool {
	return !(e.OwnContainer && coLoad) && !(e.CoLoad && !coLoad)
}
