package domain

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func airShipment(scope string) Subject {
	return Subject{Kind: SubjectShipment, ID: "SH-1", Template: AirExportConsol, Scope: scope}
}

func released(h int) Recorded {
	return Recorded{ID: "E-1", Code: DestinationReleased, EventAt: hours(h), Document: Document{Source: "agent e-mail", Reference: "MAIL-1"}}
}

// 验收标准 V2.143, 5: what an operator may record, of which subject.
func TestRecordedEvidence(t *testing.T) {
	at := hours(50)
	got, err := Record("T", airShipment(PortToDoor), released(48), "ops-1", at)
	if err != nil || got.Classifier != Actual || got.SubjectKind != SubjectShipment || got.SubjectID != "SH-1" || got.By != "ops-1" ||
		!got.At.Equal(at) || got.TenantID != "T" {
		t.Fatalf("a release at the destination as the agent reported it: %+v %v", got, err)
	}
	// a shipment's own evidence of a consolidation's milestone that is recorded here
	rcf := released(48)
	rcf.Code = ReceivedFromFlight
	if _, err = Record("T", airShipment(""), rcf, "ops-1", at); err != nil {
		t.Fatalf("a receipt from the flight recorded for the house: %v", err)
	}
	consolidation := Subject{Kind: SubjectConsolidation, ID: "C-1", Template: AirExportConsol}
	if _, err = Record("T", consolidation, rcf, "ops-1", at); err != nil {
		t.Fatalf("and for the consolidation: %v", err)
	}
	for name, tc := range map[string]struct {
		subject Subject
		change  func(*Recorded)
		want    error
	}{
		"a milestone another context holds":         {airShipment(""), func(r *Recorded) { r.Code = Departed }, ErrNotEnterable},
		"a milestone of the other template":         {airShipment(""), func(r *Recorded) { r.Code = GatedIn }, ErrNotEnterable},
		"an unknown milestone":                      {airShipment(""), func(r *Recorded) { r.Code = "LANDED" }, ErrNotEnterable},
		"a shipment's milestone on a consolidation": {consolidation, func(*Recorded) {}, ErrNotEnterable},
		"a delivery, the service ending at a port":  {airShipment(DoorToPort), func(r *Recorded) { r.Code = Delivered }, ErrNotEnterable},
		"a pick-up, the service starting at a port": {airShipment(PortToDoor), func(r *Recorded) { r.Code = PickedUp }, ErrNotEnterable},
		"a fact dated after it is recorded":         {airShipment(""), func(r *Recorded) { r.EventAt = at.Add(time.Minute) }, ErrInvalidEvidence},
		"no time":                                   {airShipment(""), func(r *Recorded) { r.EventAt = time.Time{} }, ErrInvalidEvidence},
		"no document":                               {airShipment(""), func(r *Recorded) { r.Document.Reference = " " }, ErrInvalidEvidence},
		"no source of the document":                 {airShipment(""), func(r *Recorded) { r.Document.Source = "" }, ErrInvalidEvidence},
		"a digest that is not one":                  {airShipment(""), func(r *Recorded) { r.Document.SHA256 = "ABC" }, ErrInvalidEvidence},
		"pieces with no total":                      {airShipment(""), func(r *Recorded) { r.Pieces = 2 }, ErrInvalidEvidence},
		"more pieces than the total":                {airShipment(""), func(r *Recorded) { r.Pieces, r.TotalPieces = 7, 6 }, ErrInvalidEvidence},
		"a classifier that is neither":              {airShipment(""), func(r *Recorded) { r.Classifier = Planned }, ErrInvalidEvidence},
		"no evidence id":                            {airShipment(""), func(r *Recorded) { r.ID = "" }, ErrInvalidEvidence},
		"a subject kind that is neither":            {Subject{Kind: "BOOKING", ID: "B-1", Template: AirExportConsol}, func(*Recorded) {}, ErrInvalidEvidence},
	} {
		r := released(48)
		tc.change(&r)
		if _, err := Record("T", tc.subject, r, "ops-1", at); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	// an estimate may lie ahead
	ahead := released(60)
	ahead.Classifier, ahead.Code = Estimated, Collected
	if _, err = Record("T", airShipment(""), ahead, "ops-1", at); err != nil {
		t.Fatalf("an estimate of a pick-up ahead: %v", err)
	}
	// the same fact entered again is the same fact; another time, document or milestone is another
	a, _ := Record("T", airShipment(""), released(48), "ops-1", at)
	b := released(48)
	b.ID, b.Note = "E-2", "entered again"
	again, _ := Record("T", airShipment(""), b, "ops-2", at.Add(time.Hour))
	other := released(47)
	later, _ := Record("T", airShipment(""), other, "ops-1", at)
	if !a.SameFact(again) || !a.StatesAs(again) || a.SameFact(later) {
		t.Fatalf("the same fact entered again, and another: %+v %+v %+v", a, again, later)
	}
	// the same document and time with other pieces is the same fact, stated otherwise
	c := released(48)
	c.Code, c.Pieces, c.TotalPieces = Delivered, 4, 6
	four, _ := Record("T", airShipment(PortToDoor), c, "ops-1", at)
	c.Pieces = 6
	six, err := Record("T", airShipment(PortToDoor), c, "ops-1", at)
	if err != nil || !four.SameFact(six) || four.StatesAs(six) || !four.Stands() {
		t.Fatalf("4 of 6 and 6 of 6 by one document: %+v %+v %v", four, six, err)
	}
	// a correction that states what other evidence states is of the same fact
	fix := six
	fix.Supersedes = "E-1"
	if !six.SameFact(fix) {
		t.Fatal("a correction that states the same is another fact")
	}
}

// The owner's twenty-seventh decision, 1: a co-loader's consolidation has no container of the forwarder's. The empty
// pick-up, the stuffing, the seal, the VGM and the gate-in do not apply to it, the tender to the co-loader's CFS does;
// in the forwarder's own container it is the other way round.
func TestACoLoadersConsolidation(t *testing.T) {
	container := []string{EmptyPickedUp, Stuffed, Sealed, VGMSubmitted, GatedIn}
	for _, coLoad := range []bool{false, true} {
		for _, ms := range [][]Milestone{ProjectConsolidation(OceanLCLExport, coLoad, nil), ProjectShipment(OceanLCLExport, Of{CoLoad: coLoad}, nil, nil)} {
			for _, code := range container {
				if m := find(t, ms, code); (m.Status == StatusNotApplicable) != coLoad {
					t.Errorf("co-load %v: %s is %s", coLoad, code, m.Status)
				}
			}
			if m := find(t, ms, HandedOver); (m.Status == StatusNotApplicable) == coLoad {
				t.Errorf("co-load %v: handed over is %s", coLoad, m.Status)
			}
			if m := find(t, ms, Departed); m.Status != StatusPending {
				t.Errorf("co-load %v: departed is %s", coLoad, m.Status)
			}
		}
	}
	if len(ProjectConsolidation(OceanLCLExport, true, nil)) != 12 || len(ProjectShipment(OceanLCLExport, Of{}, nil, nil)) != 26 {
		t.Error("the ocean template has 26 entries (CHARGES_SETTLED since V2.164), 12 of them the consolidation's")
	}
	// the tender to the co-loader's CFS and the co-loader's report, of a house on that tender
	own := []Item{fact("PHY", HandedOver, 30).of(6, 6), fact("SEA", Departed, 60).of(6, 6)}
	ms := ProjectShipment(OceanLCLExport, Of{CoLoad: true, Counted: []string{HandedOver, Departed}}, own, nil)
	if a, b := find(t, ms, HandedOver), find(t, ms, Departed); !is(a, StatusAchieved, Direct, hours(30)) || !is(b, StatusAchieved, Direct, hours(60)) {
		t.Fatalf("a house in a co-load: %+v %+v", a, b)
	}
	// nothing is recorded of a milestone that does not apply to the kind
	dev := Recorded{ID: "E-1", Code: Devanned, EventAt: hours(90), Document: Document{Source: "agent e-mail", Reference: "M-1"}}
	coload := Subject{Kind: SubjectConsolidation, ID: "C-9", Template: OceanLCLExport, CoLoad: true}
	if _, err := Record("T", coload, dev, "ops-1", hours(91)); err != nil {
		t.Fatalf("unpacked at the destination, of a co-load: %v", err)
	}
	air := Subject{Kind: SubjectConsolidation, ID: "C-1", Template: AirExportConsol}
	rcf := Recorded{ID: "E-2", Code: ReceivedFromFlight, EventAt: hours(90), Document: Document{Source: "airline", Reference: "RCF"}}
	if _, err := Record("T", air, rcf, "ops-1", hours(91)); err != nil {
		t.Fatalf("received from the flight: %v", err)
	}
}

// 验收标准 V2.143, 6: evidence is corrected or retracted by a new record that names it, once.
func TestEvidenceIsSupersededNotChanged(t *testing.T) {
	at := hours(50)
	s := airShipment(PortToDoor)
	old, _ := Record("T", s, released(48), "ops-1", at)
	fix := Recorded{EventAt: hours(46), Document: Document{Source: "agent e-mail", Reference: "MAIL-2"}, Code: Delivered, Classifier: Estimated}
	rec, sup, err := Supersede(old, s, "E-2", &fix, "the agent wrote the wrong day", "ops-2", at.Add(time.Hour))
	if err != nil || rec == nil || rec.ID != "E-2" || rec.Supersedes != "E-1" || rec.Code != DestinationReleased || rec.Classifier != Actual ||
		!rec.EventAt.Equal(hours(46)) || sup.EvidenceID != "E-1" || sup.NewID != "E-2" || sup.By != "ops-2" {
		t.Fatalf("a correction keeps the milestone and the classifier: %+v %+v %v", rec, sup, err)
	}
	rec, sup, err = Supersede(old, s, "", nil, "it was another shipment's", "ops-2", at.Add(time.Hour))
	if err != nil || rec != nil || sup.NewID != "" || sup.Reason == "" {
		t.Fatalf("a retraction: %+v %+v %v", rec, sup, err)
	}
	gone := old
	gone.SupersededBy = "E-2"
	if _, _, err = Supersede(gone, s, "E-3", &fix, "again", "ops-2", at.Add(2*time.Hour)); !errors.Is(err, ErrSuperseded) {
		t.Fatalf("superseded twice: %v", err)
	}
	gone = old
	gone.Retracted = true
	if _, _, err = Supersede(gone, s, "", nil, "again", "ops-2", at.Add(2*time.Hour)); !errors.Is(err, ErrSuperseded) {
		t.Fatalf("retracted twice: %v", err)
	}
	for name, try := range map[string]func() error{
		"no reason":               func() error { _, _, err := Supersede(old, s, "", nil, " ", "ops-2", at.Add(time.Hour)); return err },
		"dated before":            func() error { _, _, err := Supersede(old, s, "", nil, "x", "ops-2", at.Add(-time.Hour)); return err },
		"a retraction with an id": func() error { _, _, err := Supersede(old, s, "E-9", nil, "x", "ops-2", at.Add(time.Hour)); return err },
		"its own id":              func() error { _, _, err := Supersede(old, s, "E-1", &fix, "x", "ops-2", at.Add(time.Hour)); return err },
		"a correction with no document": func() error {
			bad := fix
			bad.Document = Document{}
			_, _, err := Supersede(old, s, "E-2", &bad, "x", "ops-2", at.Add(time.Hour))
			return err
		},
	} {
		if err := try(); !errors.Is(err, ErrInvalidEvidence) || strings.Contains(err.Error(), "%!") {
			t.Errorf("%s: %v", name, err)
		}
	}
}
