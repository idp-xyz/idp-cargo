package domain

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	ErrInvalidEvidence = errors.New("evt: EVT_EVIDENCE_INVALID: invalid evidence")
	ErrNotEnterable    = errors.New("evt: EVT_MILESTONE_NOT_ENTERABLE: the milestone is not one recorded here for this subject")
	ErrSuperseded      = errors.New("evt: EVT_EVIDENCE_SUPERSEDED: the evidence was corrected or retracted already")
)

const (
	maxID   = 64
	maxText = 200
	maxNote = 1000
)

var sha256Hex = regexp.MustCompile(`^[0-9a-f]{64}$`)

func identifier(s string) bool {
	return s != "" && s == strings.TrimSpace(s) && utf8.RuneCountInString(s) <= maxID && !strings.ContainsAny(s, "\x00\n\r\t")
}

func text(s string, max int) bool {
	return strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= max && !strings.ContainsRune(s, 0)
}

// Document is the document that shows a recorded fact.
type Document struct {
	Source    string
	Reference string
	SHA256    string
}

// Recorded is evidence an operator recorded: a fact of a subject no context holds, with its document. It is immutable;
// Supersedes names the evidence it corrects.
type Recorded struct {
	TenantID    string
	ID          string
	SubjectKind string
	SubjectID   string
	Code        string
	Classifier  string
	EventAt     time.Time
	Document    Document
	Transport   string
	Location    string
	Pieces      int64
	TotalPieces int64
	Note        string
	By          string
	At          time.Time
	EnteredAt   time.Time
	Supersedes  string
	// Rerecords names the retracted evidence that stated the same fact, when this records it again.
	Rerecords string
	// SupersededBy, Retracted and the reason are read from the supersession of this evidence, when there is one.
	SupersededBy    string
	Retracted       bool
	SupersedeReason string
}

// Supersession says recorded evidence no longer stands: corrected by NewID, or retracted (NewID empty).
type Supersession struct {
	TenantID   string
	EvidenceID string
	NewID      string
	Reason     string
	By         string
	At         time.Time
	EnteredAt  time.Time
}

// Subject is what the handler learned of the subject from the other contexts: its template, for a shipment its
// service scope, and whether its consolidation is a co-loader's.
type Subject struct {
	Kind     string
	ID       string
	Template Template
	Scope    string
	CoLoad   bool
	Customs  bool // V2.151: its orders say who files its export declaration
}

// Record validates evidence an operator records of the subject at the business time at. The code is one its template
// lets an operator record: of the subject's level (a shipment may also carry a consolidation's milestone, as its own
// evidence of it), and one that applies to the shipment's service scope.
func Record(tenant string, s Subject, in Recorded, by string, at time.Time) (Recorded, error) {
	e, known := s.Template.Entry(in.Code)
	switch {
	case !identifier(tenant) || !identifier(in.ID) || !identifier(s.ID) || strings.TrimSpace(by) == "" || at.IsZero():
		return Recorded{}, fmt.Errorf("%w: tenant, evidence id, subject and actor", ErrInvalidEvidence)
	case s.Kind != SubjectShipment && s.Kind != SubjectConsolidation:
		return Recorded{}, fmt.Errorf("%w: subject kind %q", ErrInvalidEvidence, s.Kind)
	case !known || !e.Enterable:
		return Recorded{}, fmt.Errorf("%w: %s in %s", ErrNotEnterable, in.Code, s.Template.ID)
	case s.Kind == SubjectConsolidation && e.Level != LevelConsolidation:
		return Recorded{}, fmt.Errorf("%w: %s is a shipment's, recorded on the shipment", ErrNotEnterable, in.Code)
	case !e.OfKind(s.CoLoad):
		return Recorded{}, fmt.Errorf("%w: %s does not apply to a consolidation of this kind (the forwarder's own container, or a co-loader's)", ErrNotEnterable, in.Code)
	case s.Kind == SubjectShipment && !e.Applies(s.Scope, s.CoLoad, s.Customs):
		return Recorded{}, fmt.Errorf("%w: %s does not apply to a shipment whose service is %s", ErrNotEnterable, in.Code, scopeName(s.Scope))
	}
	if in.Classifier == "" {
		in.Classifier = Actual
	}
	switch {
	case in.Classifier != Actual && in.Classifier != Estimated:
		return Recorded{}, fmt.Errorf("%w: classifier %q", ErrInvalidEvidence, in.Classifier)
	case in.EventAt.IsZero():
		return Recorded{}, fmt.Errorf("%w: when the fact happened", ErrInvalidEvidence)
	case in.Classifier == Actual && in.EventAt.After(at):
		return Recorded{}, fmt.Errorf("%w: a fact that happened is not dated after it is recorded", ErrInvalidEvidence)
	case !text(in.Document.Source, maxText) || !text(in.Document.Reference, maxText):
		return Recorded{}, fmt.Errorf("%w: the document that shows it: its source and reference", ErrInvalidEvidence)
	case in.Document.SHA256 != "" && !sha256Hex.MatchString(in.Document.SHA256):
		return Recorded{}, fmt.Errorf("%w: the document's SHA-256 in lower-case hexadecimal", ErrInvalidEvidence)
	case in.Pieces < 0 || in.TotalPieces < 0 || (in.Pieces == 0) != (in.TotalPieces == 0) || in.Pieces > in.TotalPieces:
		return Recorded{}, fmt.Errorf("%w: pieces of a total, both or neither", ErrInvalidEvidence)
	case utf8.RuneCountInString(in.Transport) > maxText || utf8.RuneCountInString(in.Location) > maxText || utf8.RuneCountInString(in.Note) > maxNote:
		return Recorded{}, fmt.Errorf("%w: transport, location or note too long", ErrInvalidEvidence)
	}
	in.TenantID, in.SubjectKind, in.SubjectID, in.By, in.At = tenant, s.Kind, s.ID, by, at.UTC()
	in.EventAt, in.EnteredAt = in.EventAt.UTC(), time.Time{}
	in.SupersededBy, in.Retracted, in.SupersedeReason, in.Rerecords = "", false, "", ""
	return in, nil
}

func scopeName(scope string) string {
	if scope == "" {
		return "not stated (a port at both ends)"
	}
	return scope
}

// Supersede corrects evidence (correction is how it should read: it keeps the subject, the code and the classifier, and
// takes newID) or, with correction nil, retracts it. Evidence is superseded once.
func Supersede(old Recorded, s Subject, newID string, correction *Recorded, reason, by string, at time.Time) (*Recorded, Supersession, error) {
	switch {
	case old.SupersededBy != "" || old.Retracted:
		return nil, Supersession{}, fmt.Errorf("%w: %s", ErrSuperseded, old.ID)
	case !text(reason, maxNote) || strings.TrimSpace(by) == "" || at.IsZero():
		return nil, Supersession{}, fmt.Errorf("%w: a correction or retraction states why, by whom and when", ErrInvalidEvidence)
	case at.Before(old.At):
		return nil, Supersession{}, fmt.Errorf("%w: dated before the evidence it supersedes", ErrInvalidEvidence)
	}
	out := Supersession{TenantID: old.TenantID, EvidenceID: old.ID, Reason: reason, By: by, At: at.UTC()}
	if correction == nil {
		if newID != "" {
			return nil, Supersession{}, fmt.Errorf("%w: a retraction names no new evidence", ErrInvalidEvidence)
		}
		return nil, out, nil
	}
	if newID == old.ID {
		return nil, Supersession{}, fmt.Errorf("%w: the correction takes an id of its own", ErrInvalidEvidence)
	}
	c := *correction
	c.ID, c.Code, c.Classifier, c.Supersedes = newID, old.Code, old.Classifier, old.ID
	rec, err := Record(old.TenantID, s, c, by, at)
	if err != nil {
		return nil, Supersession{}, err
	}
	rec.Supersedes = old.ID
	out.NewID = rec.ID
	return &rec, out, nil
}

// SameFact reports whether two records are of one fact: the same subject, milestone, classifier, document and event
// time, however often it is entered, as evidence of its own or as the correction of other evidence.
func (r Recorded) SameFact(o Recorded) bool {
	return r.SubjectKind == o.SubjectKind && r.SubjectID == o.SubjectID && r.Code == o.Code && r.Classifier == o.Classifier &&
		r.Document.Source == o.Document.Source && r.Document.Reference == o.Document.Reference && r.EventAt.Equal(o.EventAt)
}

// StatesAs reports whether two records of one fact state the same of it: the pieces, the transport, the place and
// the document's digest. The note is the recorder's own.
func (r Recorded) StatesAs(o Recorded) bool {
	return r.Pieces == o.Pieces && r.TotalPieces == o.TotalPieces && r.Transport == o.Transport && r.Location == o.Location && r.Document.SHA256 == o.Document.SHA256
}

// Stands reports whether the evidence was neither corrected nor retracted.
func (r Recorded) Stands() bool { return r.SupersededBy == "" && !r.Retracted }
