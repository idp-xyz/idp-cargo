package domain

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

type (
	Filer      string
	CaseStatus string
)

const (
	FilerExporter Filer = "EXPORTER"
	FilerBroker   Filer = "BROKER"

	CaseOpen       CaseStatus = "OPEN"
	CaseInProgress CaseStatus = "IN_PROGRESS"
	CaseCancelled  CaseStatus = "CANCELLED"

	IdentifierUSCC    = "CN_USCC"
	IdentifierCustoms = "CN_CUSTOMS"
)

// Event types, as package api publishes them.
const (
	EventCapabilityRecorded  = "FilingCapabilityRecorded.v1"
	EventCaseOpened          = "CustomsCaseOpened.v1"
	EventEntrustmentRecorded = "CustomsEntrustmentRecorded.v1"
	EventDocumentAdded       = "SupportingDocumentAdded.v1"
	EventCaseCancelled       = "CustomsCaseCancelled.v1"
)

var (
	uscc        = regexp.MustCompile(`^[0-9A-HJ-NPQRTUWXY]{2}[0-9]{6}[0-9A-HJ-NPQRTUWXY]{10}$`)
	identifier  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)
	methods     = []string{"ELECTRONIC", "PAPER"}
	docTypes    = []string{"COMMERCIAL_INVOICE", "PACKING_LIST", "SALES_CONTRACT", "EXPORT_LICENCE", "CERTIFICATE", "OTHER"}
	dateOnlyFmt = "2006-01-02"
)

// Exporter is the exporter a case freezes: an ORG party at a revision and the identifier a declaration carries.
type Exporter struct {
	PartyID        string
	PartyRevision  int64
	IdentifierType string
	Identifier     string
}

// ExporterIdentifier picks the identifier a declaration carries for the exporter: its unified social credit code,
// else its customs code (filling rules, GAC announcement 2019 No. 18); found is false when it has neither in a valid form.
func ExporterIdentifier(ids map[string]string) (kind, value string, found bool) {
	if v := ids[IdentifierUSCC]; uscc.MatchString(v) {
		return IdentifierUSCC, v, true
	}
	if v := ids[IdentifierCustoms]; customsCode.MatchString(v) {
		return IdentifierCustoms, v, true
	}
	return "", "", false
}

// Entrustment is a version of the exporter's entrustment of the case's broker.
type Entrustment struct {
	Version        int
	Method         string
	Reference      string
	EvidenceSHA256 string
	From, Until    time.Time
	Reason         string
	RecordedBy     string
	RecordedAt     time.Time
	EnteredAt      time.Time
}

// Document is a version of a supporting document.
type Document struct {
	DocumentID     string
	Version        int
	Type           string
	Reference      string
	IssuedOn       string // 2006-01-02, or empty
	Authority      string
	EvidenceRef    string
	EvidenceSHA256 string
	Reason         string
	RecordedBy     string
	RecordedAt     time.Time
	EnteredAt      time.Time
}

// CaseState is a stored case, for persistence and reads.
type CaseState struct {
	TenantID          string
	CaseID            string
	ShipmentID        string
	LegalEntityID     string
	OrderIDs          []string
	Exporter          Exporter
	Filer             Filer
	Level             Level
	CapabilityVersion int
	BrokerPartyID     string
	BrokerCustomsCode string
	Status            CaseStatus
	OpenedBy          string
	OpenedAt          time.Time
	EnteredAt         time.Time
	Entrustments      []Entrustment
	Documents         []Document
	CancelReason      string
	CancelledBy       string
	CancelledAt       time.Time
}

// Event carries identifiers only; the Outbox adapter maps it to a Bento envelope.
type Event struct {
	Type            string
	At              time.Time
	TenantID        string
	LegalEntityID   string
	Kind            Kind
	Version         int
	CaseID          string
	ShipmentID      string
	DocumentID      string
	DocumentVersion int
	DeclarationID   string // a declaration's events (V2.149): Version is the declaration version
	SubmissionID    string
	Outcome         string
	ReceiptID       string // a receipt's events (V2.150); a release evidence version's: Version is the evidence's version
	ReceiptKind     string
	ManifestID      string // a house manifest's events (V2.152): Version is the manifest version
	// screening's events (V2.155) name the list or the case only, never a name or an identifier (二十一 6)
	ScreeningListID string
	ScreeningCaseID string
	ScreeningGate   bool // the screening gate's (V2.156): Version is the gate's version
}

// CapabilityEvent is the event of a capability version.
func CapabilityEvent(v CapabilityVersion) Event {
	return Event{Type: EventCapabilityRecorded, At: v.RecordedAt, TenantID: v.TenantID, LegalEntityID: v.LegalEntityID, Kind: v.Kind, Version: v.Version}
}

// Case is the customs case of a shipment (design 25 CustomsCase, OD-7): a coordination container, never a filing.
type Case struct {
	state              CaseState
	storedEntrustments int
	storedDocuments    int
	pending            []Event
}

// CaseDraft is what a case opens with. The caller resolved the exporter and, for a broker, read under the capability's
// lock at the database's time Checked: the export declaration capability in force at Then(business time, Checked)
// (Capability, which the case freezes) and the one in force at Checked (Current, the last version).
type CaseDraft struct {
	TenantID, CaseID, ShipmentID, LegalEntityID string
	OrderIDs                                    []string
	Exporter                                    Exporter
	Filer                                       Filer
	Capability                                  *CapabilityVersion
	Current                                     *CapabilityVersion
	Checked                                     time.Time
	BrokerPartyID                               string
	OpenedBy                                    string
}

// Then is the moment a broker's case is checked at for its business time: the business time, or the moment it is
// checked when the business time is still ahead of it (what will be in force then is not known yet).
func Then(at, checked time.Time) time.Time {
	if checked.Before(at) {
		return checked
	}
	return at
}

// OpenCase opens a case at the business time at, recorded at entered. A broker files at L1 when the capability in
// force at Then(at, Checked) lists it as valid then, and the capability in force at Checked lists it as valid at
// Checked: a suspension or change recorded before the case is checked is never bypassed by an earlier business time
// (fail closed), and one recorded after it never contradicts what it froze. The exporter files at L0.
func OpenCase(d CaseDraft, at, entered time.Time) (*Case, error) {
	s := CaseState{TenantID: d.TenantID, CaseID: d.CaseID, ShipmentID: d.ShipmentID, LegalEntityID: d.LegalEntityID, Exporter: d.Exporter,
		Filer: d.Filer, Status: CaseOpen, OpenedBy: d.OpenedBy, OpenedAt: at.UTC(), EnteredAt: entered.UTC()}
	s.OrderIDs = slices.Clone(d.OrderIDs)
	slices.Sort(s.OrderIDs)
	s.OrderIDs = slices.Compact(s.OrderIDs)
	switch d.Filer {
	case FilerExporter:
		if d.BrokerPartyID != "" {
			return nil, fmt.Errorf("%w: CUS_FILER_MISMATCH: the exporter files this case; it names no broker", ErrInvalidCase)
		}
		s.Level = L0
	case FilerBroker:
		if blank(d.BrokerPartyID) {
			return nil, fmt.Errorf("%w: CUS_NO_BROKER: name the broker who files, or name it on the order", ErrInvalidCase)
		}
		if d.Capability == nil || d.Capability.Kind != ExportDeclaration || d.Capability.LegalEntityID != d.LegalEntityID {
			return nil, fmt.Errorf("%w: CUS_BROKER_NOT_IN_CAPABILITY: legal entity %s has no export declaration capability in force at L1", ErrInvalidCase, d.LegalEntityID)
		}
		if d.Checked.IsZero() {
			return nil, fmt.Errorf("%w: CUS_BROKER_NOT_IN_CAPABILITY: the moment the capability was read is not known", ErrInvalidCase)
		}
		then := Then(at, d.Checked)
		b, ok := d.Capability.BrokerAt(d.BrokerPartyID, then)
		if !ok {
			return nil, fmt.Errorf("%w: CUS_BROKER_NOT_IN_CAPABILITY: broker %s is not listed as valid by the export declaration capability in force at the case's time (version %d, %s)",
				ErrInvalidCase, d.BrokerPartyID, d.Capability.Version, d.Capability.LevelAt(then))
		}
		if d.Current == nil {
			return nil, fmt.Errorf("%w: CUS_BROKER_NOT_IN_CAPABILITY: the capability in force now is not known", ErrInvalidCase)
		}
		if _, ok := d.Current.BrokerAt(d.BrokerPartyID, d.Checked); !ok || d.Current.Kind != ExportDeclaration || d.Current.LegalEntityID != d.LegalEntityID {
			return nil, fmt.Errorf("%w: CUS_BROKER_NOT_IN_CAPABILITY: broker %s is not listed as valid by the export declaration capability in force now (version %d, %s)",
				ErrInvalidCase, d.BrokerPartyID, d.Current.Version, d.Current.LevelAt(d.Checked))
		}
		s.Level, s.CapabilityVersion, s.BrokerPartyID, s.BrokerCustomsCode = L1, d.Capability.Version, b.PartyID, b.CustomsCode
	default:
		return nil, fmt.Errorf("%w: the filer is EXPORTER or BROKER", ErrInvalidCase)
	}
	if err := s.checkOpened(); err != nil {
		return nil, err
	}
	c := &Case{state: s}
	c.pending = append(c.pending, c.event(EventCaseOpened, at))
	return c, nil
}

func (s CaseState) checkOpened() error {
	switch {
	case blank(s.TenantID) || !identifier.MatchString(s.CaseID):
		return fmt.Errorf("%w: a case id is 1 to 64 letters, digits and . _ : -", ErrInvalidCase)
	case blank(s.ShipmentID) || len(s.ShipmentID) > 128 || blank(s.LegalEntityID) || len(s.LegalEntityID) > 128:
		return fmt.Errorf("%w: a case names its shipment and legal entity", ErrInvalidCase)
	case len(s.OrderIDs) == 0 || slices.ContainsFunc(s.OrderIDs, blank):
		return fmt.Errorf("%w: CUS_SHIPMENT_NO_ORDER: the shipment plans no order", ErrInvalidCase)
	case blank(s.Exporter.PartyID) || s.Exporter.PartyRevision <= 0:
		return fmt.Errorf("%w: a case names its exporter", ErrInvalidCase)
	case blank(s.OpenedBy) || s.OpenedAt.IsZero() || s.EnteredAt.IsZero():
		return fmt.Errorf("%w: who opened the case, and when", ErrInvalidCase)
	}
	if k, v, ok := ExporterIdentifier(map[string]string{s.Exporter.IdentifierType: s.Exporter.Identifier}); !ok || k != s.Exporter.IdentifierType || v != s.Exporter.Identifier {
		return fmt.Errorf("%w: CUS_EXPORTER_NO_CODE: exporter %s has no unified social credit code or customs code in ORG", ErrInvalidCase, s.Exporter.PartyID)
	}
	switch {
	case s.Filer == FilerExporter && s.Level == L0 && s.CapabilityVersion == 0 && s.BrokerPartyID == "" && s.BrokerCustomsCode == "":
	case s.Filer == FilerBroker && s.Level == L1 && s.CapabilityVersion > 0 && s.BrokerPartyID != "" && customsCode.MatchString(s.BrokerCustomsCode):
	default:
		return fmt.Errorf("%w: the exporter files at L0, a broker of the capability at L1", ErrInvalidCase)
	}
	return nil
}

// RestoreCase rebuilds a stored case.
func RestoreCase(s CaseState) (*Case, error) {
	if err := s.checkOpened(); err != nil {
		return nil, err
	}
	s.OrderIDs = slices.Clone(s.OrderIDs)
	s.Entrustments, s.Documents = slices.Clone(s.Entrustments), slices.Clone(s.Documents)
	for i, e := range s.Entrustments {
		if e.Version != i+1 || (i > 0 && blank(e.Reason)) {
			return nil, fmt.Errorf("%w: entrustment version %d", ErrInvalidCase, i+1)
		}
	}
	next := map[string]int{}
	for _, d := range s.Documents {
		next[d.DocumentID]++
		if d.Version != next[d.DocumentID] || (d.Version > 1 && blank(d.Reason)) {
			return nil, fmt.Errorf("%w: document %s version %d", ErrInvalidCase, d.DocumentID, d.Version)
		}
	}
	switch s.Status {
	case CaseOpen, CaseCancelled:
	case CaseInProgress:
		if len(s.Entrustments) == 0 {
			return nil, fmt.Errorf("%w: a case in progress has its entrustment", ErrInvalidCase)
		}
	default:
		return nil, fmt.Errorf("%w: status %q", ErrInvalidCase, s.Status)
	}
	return &Case{state: s, storedEntrustments: len(s.Entrustments), storedDocuments: len(s.Documents)}, nil
}

// State returns a copy of the case.
func (c *Case) State() CaseState {
	s := c.state
	s.OrderIDs = slices.Clone(s.OrderIDs)
	s.Entrustments, s.Documents = slices.Clone(s.Entrustments), slices.Clone(s.Documents)
	return s
}

func (c *Case) open() error {
	if c.state.Status == CaseCancelled {
		return ErrCaseClosed
	}
	return nil
}

// RecordEntrustment records the next version of the broker's entrustment; the case moves to IN_PROGRESS.
func (c *Case) RecordEntrustment(e Entrustment, by string, at, entered time.Time) error {
	if err := c.open(); err != nil {
		return err
	}
	if c.state.Filer != FilerBroker {
		return ErrNoEntrustment
	}
	e.Reference, e.Reason = strings.TrimSpace(e.Reference), strings.TrimSpace(e.Reason)
	n := len(c.state.Entrustments)
	switch {
	case !slices.Contains(methods, e.Method):
		return fmt.Errorf("%w: the entrustment is ELECTRONIC or PAPER", ErrInvalidCase)
	case e.Reference == "" || utf8.RuneCountInString(e.Reference) > 200:
		return fmt.Errorf("%w: the entrustment's reference is 1 to 200 characters", ErrInvalidCase)
	case e.EvidenceSHA256 != "" && !digest.MatchString(e.EvidenceSHA256):
		return fmt.Errorf("%w: the evidence digest is 64 lower-case hex characters", ErrInvalidCase)
	case e.From.IsZero() || (!e.Until.IsZero() && !e.Until.After(e.From)):
		return fmt.Errorf("%w: the entrustment's validity starts, and ends after it starts", ErrInvalidCase)
	case utf8.RuneCountInString(e.Reason) > maxText || (n > 0 && e.Reason == ""):
		return fmt.Errorf("%w: a new entrustment states its reason", ErrInvalidCase)
	case blank(by) || at.IsZero() || entered.IsZero():
		return fmt.Errorf("%w: who recorded the entrustment, and when", ErrInvalidCase)
	}
	e.Version, e.RecordedBy, e.RecordedAt, e.EnteredAt = n+1, by, at.UTC(), entered.UTC()
	e.From, e.Until = e.From.UTC(), e.Until.UTC()
	c.state.Entrustments = append(c.state.Entrustments, e)
	c.state.Status = CaseInProgress
	ev := c.event(EventEntrustmentRecorded, at)
	ev.Version = e.Version
	c.pending = append(c.pending, ev)
	return nil
}

// AddDocument records a supporting document, or the next version of one, which states its reason.
func (c *Case) AddDocument(d Document, by string, at, entered time.Time) error {
	if err := c.open(); err != nil {
		return err
	}
	d.Reference, d.Authority, d.EvidenceRef, d.Reason = strings.TrimSpace(d.Reference), strings.TrimSpace(d.Authority), strings.TrimSpace(d.EvidenceRef), strings.TrimSpace(d.Reason)
	last := 0
	for _, x := range c.state.Documents {
		if x.DocumentID == d.DocumentID {
			last = x.Version
		}
	}
	switch {
	case !identifier.MatchString(d.DocumentID):
		return fmt.Errorf("%w: a document id is 1 to 64 letters, digits and . _ : -", ErrInvalidCase)
	case !slices.Contains(docTypes, d.Type):
		return fmt.Errorf("%w: the document type is one of %v", ErrInvalidCase, docTypes)
	case d.Reference == "" || utf8.RuneCountInString(d.Reference) > 200:
		return fmt.Errorf("%w: the document's number is 1 to 200 characters", ErrInvalidCase)
	case d.EvidenceRef == "" || utf8.RuneCountInString(d.EvidenceRef) > 200 || utf8.RuneCountInString(d.Authority) > 200:
		return fmt.Errorf("%w: where the document is kept is named, in at most 200 characters", ErrInvalidCase)
	case d.EvidenceSHA256 != "" && !digest.MatchString(d.EvidenceSHA256):
		return fmt.Errorf("%w: the evidence digest is 64 lower-case hex characters", ErrInvalidCase)
	case utf8.RuneCountInString(d.Reason) > maxText || (last > 0 && d.Reason == ""):
		return fmt.Errorf("%w: a new version of a document states its reason", ErrInvalidCase)
	case blank(by) || at.IsZero() || entered.IsZero():
		return fmt.Errorf("%w: who recorded the document, and when", ErrInvalidCase)
	}
	if d.IssuedOn != "" {
		if _, err := time.Parse(dateOnlyFmt, d.IssuedOn); err != nil {
			return fmt.Errorf("%w: the issue date is a date, 2006-01-02", ErrInvalidCase)
		}
	}
	d.Version, d.RecordedBy, d.RecordedAt, d.EnteredAt = last+1, by, at.UTC(), entered.UTC()
	c.state.Documents = append(c.state.Documents, d)
	ev := c.event(EventDocumentAdded, at)
	ev.DocumentID, ev.DocumentVersion = d.DocumentID, d.Version
	c.pending = append(c.pending, ev)
	return nil
}

// Cancel cancels a case that is open or in progress, with its reason.
func (c *Case) Cancel(reason, by string, at time.Time) error {
	if err := c.open(); err != nil {
		return err
	}
	reason = strings.TrimSpace(reason)
	if reason == "" || utf8.RuneCountInString(reason) > maxText || blank(by) || at.IsZero() {
		return fmt.Errorf("%w: a cancellation states its reason", ErrInvalidCase)
	}
	c.state.Status, c.state.CancelReason, c.state.CancelledBy, c.state.CancelledAt = CaseCancelled, reason, by, at.UTC()
	c.pending = append(c.pending, c.event(EventCaseCancelled, at))
	return nil
}

func (c *Case) event(kind string, at time.Time) Event {
	return Event{Type: kind, At: at.UTC(), TenantID: c.state.TenantID, CaseID: c.state.CaseID, ShipmentID: c.state.ShipmentID}
}

// Pending returns the events not yet written; AddedEntrustments and AddedDocuments the versions not yet written.
func (c *Case) Pending() []Event { return slices.Clone(c.pending) }

func (c *Case) AddedEntrustments() []Entrustment {
	return slices.Clone(c.state.Entrustments[c.storedEntrustments:])
}

func (c *Case) AddedDocuments() []Document {
	return slices.Clone(c.state.Documents[c.storedDocuments:])
}

// Acknowledge is called once the transaction holding the case and its events commits.
func (c *Case) Acknowledge() {
	c.pending, c.storedEntrustments, c.storedDocuments = nil, len(c.state.Entrustments), len(c.state.Documents)
}
