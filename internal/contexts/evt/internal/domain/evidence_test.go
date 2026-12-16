package domain

import (
	"errors"
	"strings"
	"testing"
	"time"

	"go.idp.xyz/idp-cargo/internal/contexts/evt/api"
)

func airShipment(scope string) Subject {
	return Subject{Kind: api.SubjectShipment, ID: "SH-1", Template: AirExportConsol, Scope: scope}
}

func released(h int) Recorded {
	return Recorded{ID: "E-1", Code: api.DestinationReleased, EventAt: hours(h), Document: Document{Source: "agent e-mail", Reference: "MAIL-1"}}
}

// 验收标准 V2.143, 5: what an operator may record, of which subject.
func TestRecordedEvidence(t *testing.T) {
	at := hours(50)
	got, err := Record("T", airShipment(api.PortToDoor), released(48), "ops-1", at)
	if err != nil || got.Classifier != api.Actual || got.SubjectKind != api.SubjectShipment || got.SubjectID != "SH-1" || got.By != "ops-1" ||
		!got.At.Equal(at) || got.TenantID != "T" {
		t.Fatalf("a release at the destination as the agent reported it: %+v %v", got, err)
	}
	// a shipment's own evidence of a consolidation's milestone that is recorded here
	rcf := released(48)
	rcf.Code = api.ReceivedFromFlight
	if _, err = Record("T", airShipment(""), rcf, "ops-1", at); err != nil {
		t.Fatalf("a receipt from the flight recorded for the house: %v", err)
	}
	consolidation := Subject{Kind: api.SubjectConsolidation, ID: "C-1", Template: AirExportConsol}
	if _, err = Record("T", consolidation, rcf, "ops-1", at); err != nil {
		t.Fatalf("and for the consolidation: %v", err)
	}
	for name, tc := range map[string]struct {
		subject Subject
		change  func(*Recorded)
		want    error
	}{
		"a milestone another context holds":         {airShipment(""), func(r *Recorded) { r.Code = api.Departed }, ErrNotEnterable},
		"a milestone of the other template":         {airShipment(""), func(r *Recorded) { r.Code = api.GatedIn }, ErrNotEnterable},
		"an unknown milestone":                      {airShipment(""), func(r *Recorded) { r.Code = "LANDED" }, ErrNotEnterable},
		"a shipment's milestone on a consolidation": {consolidation, func(*Recorded) {}, ErrNotEnterable},
		"a delivery, the service ending at a port":  {airShipment(api.DoorToPort), func(r *Recorded) { r.Code = api.Delivered }, ErrNotEnterable},
		"a pick-up, the service starting at a port": {airShipment(api.PortToDoor), func(r *Recorded) { r.Code = api.PickedUp }, ErrNotEnterable},
		"a fact dated after it is recorded":         {airShipment(""), func(r *Recorded) { r.EventAt = at.Add(time.Minute) }, ErrInvalidEvidence},
		"no time":                                   {airShipment(""), func(r *Recorded) { r.EventAt = time.Time{} }, ErrInvalidEvidence},
		"no document":                               {airShipment(""), func(r *Recorded) { r.Document.Reference = " " }, ErrInvalidEvidence},
		"no source of the document":                 {airShipment(""), func(r *Recorded) { r.Document.Source = "" }, ErrInvalidEvidence},
		"a digest that is not one":                  {airShipment(""), func(r *Recorded) { r.Document.SHA256 = "ABC" }, ErrInvalidEvidence},
		"pieces with no total":                      {airShipment(""), func(r *Recorded) { r.Pieces = 2 }, ErrInvalidEvidence},
		"more pieces than the total":                {airShipment(""), func(r *Recorded) { r.Pieces, r.TotalPieces = 7, 6 }, ErrInvalidEvidence},
		"a classifier that is neither":              {airShipment(""), func(r *Recorded) { r.Classifier = api.Planned }, ErrInvalidEvidence},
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
	ahead.Classifier, ahead.Code = api.Estimated, api.Collected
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
	if a.DedupKey() != again.DedupKey() || a.DedupKey() == later.DedupKey() || len(a.DedupKey()) != 64 {
		t.Fatalf("the keys: %s %s %s", a.DedupKey(), again.DedupKey(), later.DedupKey())
	}
}

// 验收标准 V2.143, 6: evidence is corrected or retracted by a new record that names it, once.
func TestEvidenceIsSupersededNotChanged(t *testing.T) {
	at := hours(50)
	s := airShipment(api.PortToDoor)
	old, _ := Record("T", s, released(48), "ops-1", at)
	fix := Recorded{EventAt: hours(46), Document: Document{Source: "agent e-mail", Reference: "MAIL-2"}, Code: api.Delivered, Classifier: api.Estimated}
	rec, sup, err := Supersede(old, s, "E-2", &fix, "the agent wrote the wrong day", "ops-2", at.Add(time.Hour))
	if err != nil || rec == nil || rec.ID != "E-2" || rec.Supersedes != "E-1" || rec.Code != api.DestinationReleased || rec.Classifier != api.Actual ||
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
