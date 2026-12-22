package domain

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	ErrInvalidDeclaration = errors.New("cus: invalid export declaration")
	ErrSourcesChanged     = errors.New("cus: CUS_SOURCES_CHANGED: the case, the house document, the order or ORG changed since the draft was saved; save the draft again to take them")
	ErrIncomplete         = errors.New("cus: CUS_DECLARATION_INCOMPLETE: the declaration cannot be prepared")
	ErrHandedOver         = errors.New("cus: CUS_HANDED_OVER: the version is with the broker; it changes only by a rejection or an approved modification")
	ErrNotPrepared        = errors.New("cus: CUS_NOT_PREPARED: only the latest version, prepared, is handed over")
	ErrOutcome            = errors.New("cus: CUS_OUTCOME: the hand-over does not take that outcome")
	ErrCaseNotInProgress  = errors.New("cus: CUS_CASE_NOT_IN_PROGRESS: a declaration is drafted, changed and handed over in a case in progress (its broker entrusted, not cancelled)")
	ErrOutOfOrder         = errors.New("cus: CUS_OUT_OF_ORDER: dated before what it follows")
	ErrVersionReturned    = errors.New("cus: CUS_VERSION_RETURNED: customs returned this version (rejected, or its withdrawal approved); prepare the next one and hand that over")
)

type (
	VersionStatus    string
	SubmissionStatus string
	Outcome          string
)

const (
	VersionDraft      VersionStatus = "DRAFT"
	VersionPrepared   VersionStatus = "PREPARED"
	VersionSuperseded VersionStatus = "SUPERSEDED"

	// A hand-over to the broker (FilingSubmission, channel BROKER): SENT once handed over; then the broker's receipt
	// (ACKNOWLEDGED, never customs' acceptance), a failure, or no answer (UNKNOWN). BLOCKED is a hand-over refused because
	// the capability does not allow the broker then (FilingBlocked).
	SubmissionSent         SubmissionStatus = "SENT"
	SubmissionAcknowledged SubmissionStatus = "ACKNOWLEDGED"
	SubmissionFailed       SubmissionStatus = "FAILED"
	SubmissionUnknown      SubmissionStatus = "UNKNOWN"
	SubmissionBlocked      SubmissionStatus = "BLOCKED"
	// RETURNED (V2.150): customs rejected the filing, or approved its withdrawal, by a verified receipt; the hand-over
	// no longer holds its version, which may be followed by the next and handed over again.
	SubmissionReturned SubmissionStatus = "RETURNED"

	OutcomeAcknowledged Outcome = "ACKNOWLEDGED"
	OutcomeFailed       Outcome = "FAILED"
	OutcomeUnknown      Outcome = "UNKNOWN"
	OutcomeNotReceived  Outcome = "NOT_RECEIVED" // an UNKNOWN hand-over found not received: it failed
	OutcomeReturned     Outcome = "RETURNED"     // written by a verified rejection or withdrawal (V2.150), never by hand

	DeclarationDraft     = "DRAFT"
	DeclarationPrepared  = "PREPARED"
	DeclarationSubmitted = "SUBMITTED"

	EventDeclarationDrafted  = "DeclarationDrafted.v1"
	EventDeclarationRevised  = "DeclarationRevised.v1"
	EventDeclarationPrepared = "DeclarationPrepared.v1"
	EventFilingSubmitted     = "FilingSubmitted.v1"
	EventFilingBlocked       = "FilingBlocked.v1"
	EventSubmissionOutcome   = "FilingSubmissionOutcomeRecorded.v1"
)

// Next answers the status an outcome takes a hand-over to.
func Next(s SubmissionStatus, o Outcome) (SubmissionStatus, bool) {
	switch {
	case s == SubmissionSent && o == OutcomeAcknowledged, s == SubmissionUnknown && o == OutcomeAcknowledged:
		return SubmissionAcknowledged, true
	case s == SubmissionSent && o == OutcomeFailed, s == SubmissionUnknown && o == OutcomeFailed, s == SubmissionUnknown && o == OutcomeNotReceived:
		return SubmissionFailed, true
	case s == SubmissionSent && o == OutcomeUnknown:
		return SubmissionUnknown, true
	}
	return s, false
}

// Live reports whether a hand-over holds its version with the broker: handed over and not failed.
func (s SubmissionStatus) Live() bool {
	return s == SubmissionSent || s == SubmissionAcknowledged || s == SubmissionUnknown
}

// Version is a version of a declaration's content. A draft changes until it is prepared; a prepared version never
// changes, and is superseded once a later version is prepared.
type Version struct {
	No                int
	Status            VersionStatus
	Content           Content
	SHA256            string
	Reason            string
	DraftedBy         string
	DraftedAt         time.Time
	DraftEnteredAt    time.Time
	PreparedBy        string
	PreparedAt        time.Time
	PreparedEnteredAt time.Time
}

// ResultOf is an outcome recorded of a hand-over.
type ResultOf struct {
	No             int
	Outcome        Outcome
	EvidenceRef    string
	EvidenceSHA256 string
	Reason         string
	RecordedBy     string
	RecordedAt     time.Time
	EnteredAt      time.Time
}

// Submission is a hand-over of a prepared version to the case's broker, with the capability version and the broker's
// code it was checked against, and the digest of the PDF handed over.
type Submission struct {
	SubmissionID      string
	Version           int
	BrokerPartyID     string
	BrokerCustomsCode string
	CapabilityVersion int
	Status            SubmissionStatus
	PDFSHA256         string
	BlockReason       string
	SentBy            string
	SentAt            time.Time
	EnteredAt         time.Time
	Outcomes          []ResultOf
}

// DeclarationState is a stored declaration.
type DeclarationState struct {
	TenantID      string
	DeclarationID string
	CaseID        string
	ShipmentID    string
	Versions      []Version
	Submissions   []Submission
	CreatedBy     string
	CreatedAt     time.Time
}

// Declaration is an export declaration's data, prepared by CUS for the case's broker (design 25 ExportDeclaration).
type Declaration struct {
	state          DeclarationState
	storedVersions int
	draftChanged   bool // the stored draft (the last stored version) changed
	preparedNow    int  // the version prepared by this change, 0 if none
	supersededNow  int  // the version superseded by this change, 0 if none
	storedSubs     int
	changedSubs    []int // stored hand-overs whose status changed
	storedOutcomes map[string]int
	pending        []Event
}

func (d *Declaration) event(kind string, at time.Time) Event {
	return Event{Type: kind, At: at.UTC(), TenantID: d.state.TenantID, CaseID: d.state.CaseID, ShipmentID: d.state.ShipmentID,
		DeclarationID: d.state.DeclarationID}
}

func checkReason(reason string, required bool) (string, error) {
	reason = strings.TrimSpace(reason)
	if utf8.RuneCountInString(reason) > maxText || (required && reason == "") {
		return "", fmt.Errorf("%w: a new version states its reason, in at most %d characters", ErrInvalidDeclaration, maxText)
	}
	return reason, nil
}

// maxPacks bounds a line's packs, so that the lines' sum stays far within int64.
const maxPacks = 1_000_000_000

func checkLines(c Content) error {
	if len(c.Lines) > 200 {
		return fmt.Errorf("%w: at most 200 goods lines", ErrInvalidDeclaration)
	}
	for _, l := range c.Lines {
		if l.Packs < 0 || l.Packs > maxPacks {
			return fmt.Errorf("%w: line %d: the packs are 0 to %d", ErrInvalidDeclaration, l.LineNo, maxPacks)
		}
		for _, s := range []string{l.HSCode, l.Name, l.Elements, l.Quantity, l.Unit, l.LegalQuantity, l.LegalUnit, l.GrossKg, l.NetKg, l.UnitPrice,
			l.Total, l.Currency, l.Origin, l.Destination, l.SourceOfGoods} {
			if utf8.RuneCountInString(s) > 500 {
				return fmt.Errorf("%w: line %d: a value is at most 500 characters", ErrInvalidDeclaration, l.LineNo)
			}
		}
	}
	return nil
}

// DraftDeclaration starts a declaration of a case in progress (its broker entrusted), its version 1 a draft.
func DraftDeclaration(c *Case, id string, content Content, by string, at, entered time.Time) (*Declaration, error) {
	st := c.State()
	if st.Status != CaseInProgress {
		return nil, ErrCaseNotInProgress
	}
	if !identifier.MatchString(id) || blank(by) || at.IsZero() || entered.IsZero() {
		return nil, fmt.Errorf("%w: a declaration id is 1 to 64 letters, digits and . _ : -; who drafted it, and when", ErrInvalidDeclaration)
	}
	if err := checkLines(content); err != nil {
		return nil, err
	}
	d := &Declaration{state: DeclarationState{TenantID: st.TenantID, DeclarationID: id, CaseID: st.CaseID, ShipmentID: st.ShipmentID,
		CreatedBy: by, CreatedAt: at.UTC(),
		Versions: []Version{{No: 1, Status: VersionDraft, Content: content, DraftedBy: by, DraftedAt: at.UTC(), DraftEnteredAt: entered.UTC()}}},
		storedOutcomes: map[string]int{}}
	ev := d.event(EventDeclarationDrafted, at)
	ev.Version = 1
	d.pending = append(d.pending, ev)
	return d, nil
}

// RestoreDeclaration rebuilds a stored declaration.
func RestoreDeclaration(s DeclarationState) (*Declaration, error) {
	if len(s.Versions) == 0 {
		return nil, fmt.Errorf("%w: no version", ErrInvalidDeclaration)
	}
	prepared := 0
	for i, v := range s.Versions {
		switch {
		case v.No != i+1, i > 0 && blank(v.Reason):
			return nil, fmt.Errorf("%w: version %d", ErrInvalidDeclaration, i+1)
		case v.Status == VersionDraft && i != len(s.Versions)-1:
			return nil, fmt.Errorf("%w: a draft before version %d", ErrInvalidDeclaration, len(s.Versions))
		case v.Status == VersionPrepared:
			prepared++
		}
	}
	if prepared > 1 {
		return nil, fmt.Errorf("%w: %d versions prepared", ErrInvalidDeclaration, prepared)
	}
	s.Versions, s.Submissions = slices.Clone(s.Versions), slices.Clone(s.Submissions)
	d := &Declaration{state: s, storedVersions: len(s.Versions), storedSubs: len(s.Submissions), storedOutcomes: map[string]int{}}
	for i := range s.Submissions {
		d.state.Submissions[i].Outcomes = slices.Clone(s.Submissions[i].Outcomes)
		d.storedOutcomes[s.Submissions[i].SubmissionID] = len(s.Submissions[i].Outcomes)
	}
	return d, nil
}

// State returns a copy of the declaration.
func (d *Declaration) State() DeclarationState {
	s := d.state
	s.Versions, s.Submissions = slices.Clone(s.Versions), slices.Clone(s.Submissions)
	return s
}

// InCase checks that the declaration's case, read in the command's transaction, is in progress: a declaration changes
// and is handed over only then (a cancelled case's never).
func (d *Declaration) InCase(c *Case) error {
	if st := c.State(); st.CaseID != d.state.CaseID || st.Status != CaseInProgress {
		return ErrCaseNotInProgress
	}
	return nil
}

// Latest is the declaration's last version.
func (d *Declaration) Latest() Version { return d.state.Versions[len(d.state.Versions)-1] }

// Live answers the hand-over holding the latest version with the broker, if any.
func (d *Declaration) Live() (Submission, bool) {
	for _, s := range d.state.Submissions {
		if s.Status.Live() {
			return s, true
		}
	}
	return Submission{}, false
}

// Status is DRAFT while the latest version is a draft, SUBMITTED while a hand-over holds it, PREPARED otherwise.
func (d *Declaration) Status() string {
	switch {
	case d.Latest().Status == VersionDraft:
		return DeclarationDraft
	}
	if _, live := d.Live(); live {
		return DeclarationSubmitted
	}
	return DeclarationPrepared
}

// SaveDraft saves the draft's content; when the latest version is prepared and no hand-over holds it, it starts the
// next version, which states its reason.
func (d *Declaration) SaveDraft(content Content, reason, by string, at, entered time.Time) error {
	if blank(by) || at.IsZero() || entered.IsZero() {
		return fmt.Errorf("%w: who saved the draft, and when", ErrInvalidDeclaration)
	}
	if err := checkLines(content); err != nil {
		return err
	}
	last := len(d.state.Versions) - 1
	if d.state.Versions[last].Status == VersionDraft {
		v := &d.state.Versions[last]
		v.Content, v.DraftedBy, v.DraftedAt, v.DraftEnteredAt = content, by, at.UTC(), entered.UTC()
		if v.No > 1 && strings.TrimSpace(reason) != "" {
			r, err := checkReason(reason, true)
			if err != nil {
				return err
			}
			v.Reason = r
		}
		if last < d.storedVersions {
			d.draftChanged = true
		}
		ev := d.event(EventDeclarationRevised, at)
		ev.Version = v.No
		d.pending = append(d.pending, ev)
		return nil
	}
	if _, live := d.Live(); live {
		return ErrHandedOver
	}
	if prev := d.state.Versions[last]; at.Before(prev.PreparedAt) {
		return fmt.Errorf("%w: version %d was prepared at %s", ErrOutOfOrder, prev.No, prev.PreparedAt.Format(time.RFC3339))
	}
	r, err := checkReason(reason, true)
	if err != nil {
		return err
	}
	no := len(d.state.Versions) + 1
	d.state.Versions = append(d.state.Versions, Version{No: no, Status: VersionDraft, Content: content, Reason: r, DraftedBy: by, DraftedAt: at.UTC(),
		DraftEnteredAt: entered.UTC()})
	ev := d.event(EventDeclarationRevised, at)
	ev.Version = no
	d.pending = append(d.pending, ev)
	return nil
}

// Prepare freezes the draft, given the content composed afresh from the facts now: what the facts changed since the
// draft was saved refuses it (ErrSourcesChanged), as do the content's problems (ErrIncomplete). The version prepared
// before is superseded.
func (d *Declaration) Prepare(fresh Content, by string, at, entered time.Time) ([]Change, []string, error) {
	last := len(d.state.Versions) - 1
	v := &d.state.Versions[last]
	if v.Status != VersionDraft {
		return nil, nil, fmt.Errorf("%w: CUS_NO_DRAFT: the latest version is prepared already", ErrInvalidDeclaration)
	}
	if blank(by) || at.IsZero() || entered.IsZero() {
		return nil, nil, fmt.Errorf("%w: who prepared the version, and when", ErrInvalidDeclaration)
	}
	if at.Before(v.DraftedAt) {
		return nil, nil, fmt.Errorf("%w: the draft was saved at %s", ErrOutOfOrder, v.DraftedAt.Format(time.RFC3339))
	}
	if changes := Changes(v.Content, fresh); len(changes) > 0 {
		return changes, nil, ErrSourcesChanged
	}
	if problems := Problems(v.Content); len(problems) > 0 {
		return nil, problems, ErrIncomplete
	}
	for i := range d.state.Versions[:last] {
		if d.state.Versions[i].Status == VersionPrepared {
			d.state.Versions[i].Status = VersionSuperseded
			d.supersededNow = d.state.Versions[i].No
		}
	}
	v.Status, v.SHA256, v.PreparedBy, v.PreparedAt, v.PreparedEnteredAt = VersionPrepared, v.Content.Digest(), by, at.UTC(), entered.UTC()
	d.preparedNow = v.No
	if last < d.storedVersions {
		d.draftChanged = true
	}
	ev := d.event(EventDeclarationPrepared, at)
	ev.Version = v.No
	d.pending = append(d.pending, ev)
	return nil, nil, nil
}

// HandOver records the latest version, prepared and held by no hand-over, handed over to the broker the capability
// allows (checked by the caller under the capability's lock), with the digest of the PDF.
func (d *Declaration) HandOver(id string, b Broker, capability int, pdfSHA256, by string, at, entered time.Time) error {
	if err := d.handable(id, by, at, entered); err != nil {
		return err
	}
	if !digest.MatchString(pdfSHA256) || b.PartyID == "" || !customsCode.MatchString(b.CustomsCode) || capability <= 0 {
		return fmt.Errorf("%w: a hand-over names the broker, the capability version and the PDF's digest", ErrInvalidDeclaration)
	}
	d.state.Submissions = append(d.state.Submissions, Submission{SubmissionID: id, Version: d.Latest().No, BrokerPartyID: b.PartyID,
		BrokerCustomsCode: b.CustomsCode, CapabilityVersion: capability, Status: SubmissionSent, PDFSHA256: pdfSHA256, SentBy: by, SentAt: at.UTC(),
		EnteredAt: entered.UTC()})
	ev := d.event(EventFilingSubmitted, at)
	ev.Version, ev.SubmissionID = d.Latest().No, id
	d.pending = append(d.pending, ev)
	return nil
}

// Block records a hand-over refused because the capability does not allow the case's broker then (FilingBlocked).
func (d *Declaration) Block(id, broker, reason, by string, at, entered time.Time) error {
	if err := d.handable(id, by, at, entered); err != nil {
		return err
	}
	reason = strings.TrimSpace(reason)
	if reason == "" || broker == "" {
		return fmt.Errorf("%w: a blocked hand-over names the broker and why", ErrInvalidDeclaration)
	}
	if utf8.RuneCountInString(reason) > 1000 {
		reason = string([]rune(reason)[:1000])
	}
	d.state.Submissions = append(d.state.Submissions, Submission{SubmissionID: id, Version: d.Latest().No, BrokerPartyID: broker,
		Status: SubmissionBlocked, BlockReason: reason, SentBy: by, SentAt: at.UTC(), EnteredAt: entered.UTC()})
	ev := d.event(EventFilingBlocked, at)
	ev.Version, ev.SubmissionID = d.Latest().No, id
	d.pending = append(d.pending, ev)
	return nil
}

func (d *Declaration) handable(id, by string, at, entered time.Time) error {
	if !identifier.MatchString(id) || blank(by) || at.IsZero() || entered.IsZero() {
		return fmt.Errorf("%w: a hand-over id is 1 to 64 letters, digits and . _ : -; who handed it over, and when", ErrInvalidDeclaration)
	}
	if d.Latest().Status != VersionPrepared {
		return ErrNotPrepared
	}
	if s, live := d.Live(); live {
		return fmt.Errorf("%w: hand-over %s is %s", ErrHandedOver, s.SubmissionID, s.Status)
	}
	latest := d.Latest().No
	if slices.ContainsFunc(d.state.Submissions, func(s Submission) bool { return s.Version == latest && s.Status == SubmissionReturned }) {
		return ErrVersionReturned // 六 V2.150 3: 退单（出新版本再交）; the review of V2.150, 10
	}
	if slices.ContainsFunc(d.state.Submissions, func(s Submission) bool { return s.SubmissionID == id }) {
		return fmt.Errorf("%w: hand-over %s exists", ErrInvalidDeclaration, id)
	}
	if latest := d.Latest(); at.Before(latest.PreparedAt) {
		return fmt.Errorf("%w: version %d was prepared at %s", ErrOutOfOrder, latest.No, latest.PreparedAt.Format(time.RFC3339))
	}
	for _, s := range d.state.Submissions { // after the earlier hand-overs and what became of them
		last := s.SentAt
		for _, o := range s.Outcomes {
			if o.RecordedAt.After(last) {
				last = o.RecordedAt
			}
		}
		if at.Before(last) {
			return fmt.Errorf("%w: hand-over %s was recorded at %s", ErrOutOfOrder, s.SubmissionID, last.Format(time.RFC3339))
		}
	}
	return nil
}

// RecordOutcome records what became of a hand-over: the broker's receipt, a failure, no answer, or, of one with no
// answer, that the broker did not receive it. A receipt or a failure names its evidence; a failure or not received
// states its reason.
func (d *Declaration) RecordOutcome(id string, o Outcome, evidenceRef, evidenceSHA, reason, by string, at, entered time.Time) error {
	i := slices.IndexFunc(d.state.Submissions, func(s Submission) bool { return s.SubmissionID == id })
	if i < 0 {
		return fmt.Errorf("%w: no hand-over %s", ErrInvalidDeclaration, id)
	}
	s := &d.state.Submissions[i]
	next, ok := Next(s.Status, o)
	if !ok {
		return fmt.Errorf("%w: a hand-over %s does not take %s", ErrOutcome, s.Status, o)
	}
	evidenceRef, reason = strings.TrimSpace(evidenceRef), strings.TrimSpace(reason)
	switch {
	case blank(by) || at.IsZero() || entered.IsZero():
		return fmt.Errorf("%w: who recorded the outcome, and when", ErrInvalidDeclaration)
	case (o == OutcomeAcknowledged || o == OutcomeFailed || o == OutcomeNotReceived) && evidenceRef == "":
		return fmt.Errorf("%w: the outcome names its evidence (the broker's receipt or reply)", ErrInvalidDeclaration)
	case (o == OutcomeFailed || o == OutcomeNotReceived) && reason == "":
		return fmt.Errorf("%w: a failure states its reason", ErrInvalidDeclaration)
	case evidenceSHA != "" && !digest.MatchString(evidenceSHA), utf8.RuneCountInString(evidenceRef) > 200, utf8.RuneCountInString(reason) > maxText:
		return fmt.Errorf("%w: the evidence is named in at most 200 characters, its digest 64 lower-case hex characters", ErrInvalidDeclaration)
	case at.Before(s.SentAt):
		return fmt.Errorf("%w: an outcome is not dated before the hand-over", ErrInvalidDeclaration)
	}
	s.Outcomes = append(s.Outcomes, ResultOf{No: len(s.Outcomes) + 1, Outcome: o, EvidenceRef: evidenceRef, EvidenceSHA256: evidenceSHA, Reason: reason,
		RecordedBy: by, RecordedAt: at.UTC(), EnteredAt: entered.UTC()})
	s.Status = next
	if i < d.storedSubs && !slices.Contains(d.changedSubs, i) {
		d.changedSubs = append(d.changedSubs, i)
	}
	ev := d.event(EventSubmissionOutcome, at)
	ev.Version, ev.SubmissionID, ev.Outcome = s.Version, id, string(o)
	d.pending = append(d.pending, ev)
	return nil
}

// Return records a hand-over returned by customs (V2.150): the receipt that returned it, a rejection or a withdrawal,
// verified. A hand-over the broker may hold (sent, acknowledged, no answer) is returned.
func (d *Declaration) Return(id, receiptID, kind, by string, at, entered time.Time) error {
	i := slices.IndexFunc(d.state.Submissions, func(s Submission) bool { return s.SubmissionID == id })
	switch {
	case i < 0:
		return fmt.Errorf("%w: no hand-over %s", ErrInvalidDeclaration, id)
	case !d.state.Submissions[i].Status.Live():
		return fmt.Errorf("%w: a hand-over %s is not returned", ErrOutcome, d.state.Submissions[i].Status)
	case blank(receiptID) || blank(by) || at.IsZero() || entered.IsZero():
		return fmt.Errorf("%w: the receipt that returned the hand-over, who and when", ErrInvalidDeclaration)
	case at.Before(d.state.Submissions[i].SentAt):
		return fmt.Errorf("%w: a hand-over is not returned before it was sent", ErrOutOfOrder)
	}
	s := &d.state.Submissions[i]
	s.Outcomes = append(s.Outcomes, ResultOf{No: len(s.Outcomes) + 1, Outcome: OutcomeReturned, EvidenceRef: receiptID, Reason: "customs " + kind,
		RecordedBy: by, RecordedAt: at.UTC(), EnteredAt: entered.UTC()})
	s.Status = SubmissionReturned
	if i < d.storedSubs && !slices.Contains(d.changedSubs, i) {
		d.changedSubs = append(d.changedSubs, i)
	}
	ev := d.event(EventSubmissionOutcome, at)
	ev.Version, ev.SubmissionID, ev.Outcome = s.Version, id, string(OutcomeReturned)
	d.pending = append(d.pending, ev)
	return nil
}

// Pending returns the events not yet written.
func (d *Declaration) Pending() []Event { return slices.Clone(d.pending) }

// Changed tells the store what to write: the versions added, whether the stored draft changed, the version superseded,
// the hand-overs added, the stored hand-overs whose status changed, and per hand-over the outcomes added.
func (d *Declaration) Changed() (added []Version, draft *Version, superseded int, subs []Submission, changed []Submission, outcomes map[string][]ResultOf) {
	added = slices.Clone(d.state.Versions[d.storedVersions:])
	if d.draftChanged {
		v := d.state.Versions[d.storedVersions-1]
		draft = &v
	}
	subs = slices.Clone(d.state.Submissions[d.storedSubs:])
	for _, i := range d.changedSubs {
		changed = append(changed, d.state.Submissions[i])
	}
	outcomes = map[string][]ResultOf{}
	for i, s := range d.state.Submissions {
		from := 0
		if i < d.storedSubs {
			from = d.storedOutcomes[s.SubmissionID]
		}
		if len(s.Outcomes) > from {
			outcomes[s.SubmissionID] = slices.Clone(s.Outcomes[from:])
		}
	}
	return added, draft, d.supersededNow, subs, changed, outcomes
}

// BrokerInForce answers the broker a case's filing may go to at the business time at, checked at the database's time
// checked: the capability in force at Then(at, checked) lists it as valid then, and the one in force at checked lists it
// as valid at checked (the rule a case opens by, re-checked at every hand-over: design 25 CapabilityRef).
func BrokerInForce(then, current *CapabilityVersion, entity, broker string, at, checked time.Time) (Broker, error) {
	return PartyInForce(ExportDeclaration, then, current, entity, broker, at, checked)
}

// PartyInForce is BrokerInForce for a kind of filing: a house manifest's transmitter (V2.152) by the house manifest
// capability, as a declaration's broker by the export declaration capability.
func PartyInForce(kind Kind, then, current *CapabilityVersion, entity, party string, at, checked time.Time) (Broker, error) {
	name := map[Kind]string{ExportDeclaration: "export declaration", HouseManifest: "house manifest"}[kind]
	if checked.IsZero() || then == nil || current == nil || then.Kind != kind || current.Kind != kind ||
		then.LegalEntityID != entity || current.LegalEntityID != entity {
		return Broker{}, fmt.Errorf("CUS_BROKER_NOT_IN_CAPABILITY: legal entity %s has no %s capability in force at L1", entity, name)
	}
	when := Then(at, checked)
	b, ok := then.BrokerAt(party, when)
	if !ok {
		return Broker{}, fmt.Errorf("CUS_BROKER_NOT_IN_CAPABILITY: %s is not listed as valid by the %s capability in force at the filing's time (version %d, %s)",
			party, name, then.Version, then.LevelAt(when))
	}
	if _, ok := current.BrokerAt(party, checked); !ok {
		return Broker{}, fmt.Errorf("CUS_BROKER_NOT_IN_CAPABILITY: %s is not listed as valid by the %s capability in force now (version %d, %s)",
			party, name, current.Version, current.LevelAt(checked))
	}
	return b, nil
}
