package evt

import (
	"reflect"
	"testing"

	"go.idp.xyz/idp-cargo/internal/contexts/evt/api"
	"go.idp.xyz/idp-cargo/internal/contexts/evt/internal/application"
	"go.idp.xyz/idp-cargo/internal/contexts/evt/internal/domain"
)

// The domain states EVT's terms itself (it imports the standard library and the kernel only); they are the api's.
func TestTheDomainsTermsAreTheAPIs(t *testing.T) {
	for _, pair := range [][2]string{
		{api.SubjectShipment, domain.SubjectShipment},
		{api.SubjectConsolidation, domain.SubjectConsolidation},
		{api.ModeAir, domain.ModeAir},
		{api.ModeSea, domain.ModeSea},
		{api.TemplateAirExportConsol, domain.TemplateAirExportConsol},
		{api.TemplateOceanLCLExport, domain.TemplateOceanLCLExport},
		{api.DoorToDoor, domain.DoorToDoor},
		{api.DoorToPort, domain.DoorToPort},
		{api.PortToDoor, domain.PortToDoor},
		{api.PortToPort, domain.PortToPort},
		{api.PickedUp, domain.PickedUp},
		{api.PlanConfirmed, domain.PlanConfirmed},
		{api.BookingConfirmed, domain.BookingConfirmed},
		{api.Received, domain.Received},
		{api.Screened, domain.Screened},
		{api.Attached, domain.Attached},
		{api.BuiltUp, domain.BuiltUp},
		{api.HandedOver, domain.HandedOver},
		{api.Accepted, domain.Accepted},
		{api.Manifested, domain.Manifested},
		{api.EmptyPickedUp, domain.EmptyPickedUp},
		{api.Stuffed, domain.Stuffed},
		{api.Sealed, domain.Sealed},
		{api.VGMSubmitted, domain.VGMSubmitted},
		{api.GatedIn, domain.GatedIn},
		{api.LoadedOnBoard, domain.LoadedOnBoard},
		{api.Departed, domain.Departed},
		{api.Arrived, domain.Arrived},
		{api.ReceivedFromFlight, domain.ReceivedFromFlight},
		{api.Devanned, domain.Devanned},
		{api.DestinationReleased, domain.DestinationReleased},
		{api.ArrivalNotified, domain.ArrivalNotified},
		{api.Collected, domain.Collected},
		{api.OutForDelivery, domain.OutForDelivery},
		{api.Delivered, domain.Delivered},
		{api.HouseDocumentIssued, domain.HouseDocumentIssued},
		{api.MasterNumberAssigned, domain.MasterNumberAssigned},
		{api.CustomsAccepted, domain.CustomsAccepted},
		{api.CustomsReleased, domain.CustomsReleased},
		{api.HouseManifestAccepted, domain.HouseManifestAccepted},
		{api.Planned, domain.Planned},
		{api.Estimated, domain.Estimated},
		{api.Actual, domain.Actual},
		{api.StatusPending, domain.StatusPending},
		{api.StatusEstimated, domain.StatusEstimated},
		{api.StatusAchieved, domain.StatusAchieved},
		{api.StatusPartiallyAchieved, domain.StatusPartiallyAchieved},
		{api.StatusNotApplicable, domain.StatusNotApplicable},
		{api.LevelShipment, domain.LevelShipment},
		{api.LevelConsolidation, domain.LevelConsolidation},
		{api.GroupTimeline, domain.GroupTimeline},
		{api.GroupDocuments, domain.GroupDocuments},
		{api.Direct, domain.Direct},
		{api.Inherited, domain.Inherited},
		{api.OriginContext, domain.OriginContext},
		{api.OriginOperator, domain.OriginOperator},
		{api.CaseOffload, domain.CaseOffload},
		{api.CaseCapacityChange, domain.CaseCapacityChange},
		{api.CaseEvidenceConflict, domain.CaseEvidenceConflict},
		{api.CaseDeadline, domain.CaseDeadline},
		{api.CaseCustomsHold, domain.CaseCustomsHold},
		{api.CaseDeclarationRejected, domain.CaseDeclarationRejected},
		{api.CaseManifestReturned, domain.CaseManifestReturned},
		{api.CaseManifestDeadline, domain.CaseManifestDeadline},
		{api.CaseOverdue, domain.CaseOverdue},
		{api.CaseBookingUnanswered, domain.CaseBookingUnanswered},
		{api.SeverityLow, domain.SeverityLow},
		{api.SeverityMedium, domain.SeverityMedium},
		{api.SeverityHigh, domain.SeverityHigh},
		{api.CasePending, domain.CasePending},
		{api.CaseInProgress, domain.CaseInProgress},
		{api.CaseResolved, domain.CaseResolved},
		{api.CaseCancelled, domain.CaseCancelled},
		{api.EventOpened, domain.EventOpened},
		{api.EventTaken, domain.EventTaken},
		{api.EventAssigned, domain.EventAssigned},
		{api.EventNoted, domain.EventNoted},
		{api.EventSeverityRaised, domain.EventSeverityRaised},
		{api.EventResolved, domain.EventResolved},
		{api.EventCancelled, domain.EventCancelled},
		{api.EventDuePassed, domain.EventDuePassed},
	} {
		if pair[0] != pair[1] {
			t.Errorf("the api says %q, the domain %q", pair[0], pair[1])
		}
	}
	// every field of the domain's view types is carried to the api's
	fields := func(v any) (out []string) {
		for i := range reflect.TypeOf(v).NumField() {
			out = append(out, reflect.TypeOf(v).Field(i).Name+" "+reflect.TypeOf(v).Field(i).Type.Kind().String())
		}
		return out
	}
	if a, d := fields(api.Milestone{}), fields(domain.Milestone{}); !reflect.DeepEqual(a, d) {
		t.Errorf("Milestone: api %v, domain %v", a, d)
	}
	if a, d := fields(api.Evidence{}), fields(domain.Evidence{}); !reflect.DeepEqual(a, d) {
		t.Errorf("Evidence: api %v, domain %v", a, d)
	}
	full := domain.Milestone{Code: "C", Sequence: 3, Group: "G", Level: "L", Status: "S", Derivation: "D", Enterable: true, Pieces: 4, TotalPieces: 6, Conflict: true,
		Evidence: []domain.Evidence{{Code: "C", Origin: "O", Source: "S", Reference: "R", Classifier: "K", Transport: "T", Location: "P", Pieces: 4, TotalPieces: 6,
			EvidenceID: "E", By: "B", DocumentSHA: "H", Note: "N", ConsolidationID: "X", SupersededBy: "Y", SupersedeReason: "Z", Retracted: true}}}
	got := application.Milestones([]domain.Milestone{full})
	if len(got) != 1 || reflect.ValueOf(got[0]).NumField() != reflect.ValueOf(full).NumField() {
		t.Fatalf("the mapping: %+v", got)
	}
	for i := range reflect.ValueOf(full).NumField() {
		name := reflect.TypeOf(full).Field(i).Name
		a, d := reflect.ValueOf(got[0]).FieldByName(name), reflect.ValueOf(full).Field(i)
		if name == "Evidence" {
			for j := range d.Index(0).NumField() {
				f := d.Index(0).Type().Field(j).Name
				if !reflect.DeepEqual(a.Index(0).FieldByName(f).Interface(), d.Index(0).Field(j).Interface()) {
					t.Errorf("Evidence.%s is not carried", f)
				}
			}
			continue
		}
		if !reflect.DeepEqual(a.Interface(), d.Interface()) {
			t.Errorf("Milestone.%s is not carried", name)
		}
	}
}
