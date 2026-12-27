package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// House manifests (V2.152; 验收标准_阶段7_报关与舱单.md 六 V2.151, 三 4, 十五, 十六): one per house document and the
// master it is under, its versions taken from DOC's approved or issued house document as it stands, never written by
// hand; filed (or deleted) by a hand-over to the transmitter the house manifest capability lists (L1), or by someone
// else (L0: only the receipts are recorded); customs' receipts checked as a declaration's (V2.150).

type (
	ManifestPurpose string
	ManifestStatus  string
)

const (
	PurposeFile   ManifestPurpose = "FILE"   // the house manifest's data, filed or changed
	PurposeDelete ManifestPurpose = "DELETE" // a deletion: the house cancelled, or it left its master

	ManifestOpen  ManifestStatus = "OPEN"
	ManifestEnded ManifestStatus = "ENDED" // deleted by customs, or its house gone before it was ever handed over

	// The receipts of a house manifest.
	ManifestAccepted       ReceiptKind = "ACCEPTED"
	ManifestReturned       ReceiptKind = "RETURNED" // with customs' reason
	ManifestChangeApproved ReceiptKind = "CHANGE_APPROVED"
	ManifestChangeRefused  ReceiptKind = "CHANGE_REFUSED" // with customs' reason
	ManifestDeleted        ReceiptKind = "DELETED"

	SourceTransmitter ReceiptSource = "TRANSMITTER" // forwarded by the transmitter

	// What customs made of a house manifest, from its receipts that count.
	ManifestNotFiled  = "NOT_FILED"
	ManifestSubmitted = "SUBMITTED"
	ManifestFiled     = "FILED"
	ManifestRejected  = "RETURNED"
	ManifestRemoved   = "DELETED"

	EventManifestDrafted         = "HouseManifestDrafted.v1"
	EventManifestPrepared        = "HouseManifestPrepared.v1"
	EventManifestSubmitted       = "HouseManifestSubmitted.v1"
	EventManifestBlocked         = "HouseManifestBlocked.v1"
	EventManifestOutcome         = "HouseManifestOutcomeRecorded.v1"
	EventManifestReceiptRecorded = "HouseManifestReceiptRecorded.v1"
	EventManifestReceiptVerified = "HouseManifestReceiptVerified.v1"
	EventManifestReceiptDisputed = "HouseManifestReceiptDisputed.v1"
	EventManifestEnded           = "HouseManifestEnded.v1"
	EventManifestTakenOver       = "HouseManifestTakenOver.v1" // L0 become ours to file (L1)
)

var (
	ErrInvalidManifest   = errors.New("cus: CUS_MANIFEST_INVALID: invalid house manifest")
	ErrManifestEnded     = errors.New("cus: CUS_MANIFEST_ENDED: the house manifest ended (deleted by customs, or its house gone before it was filed)")
	ErrChangeApplication = errors.New("cus: CUS_CHANGE_APPLICATION_REQUIRED: after the time limit, or once the goods are declared for export, a change or a deletion of a house manifest handed over states the change application (Order 172, articles 30 and 31): its situation, evidence and digest")
	ErrManifestPending   = errors.New("cus: CUS_MANIFEST_PENDING: a hand-over waits for the transmitter's or customs' answer")
	ErrManifestL0        = errors.New("cus: CUS_MANIFEST_L0: the house manifest capability is L0: someone else files it; only its receipts are recorded")

	manifestKinds   = []ReceiptKind{ManifestAccepted, ManifestReturned, ManifestChangeApproved, ManifestChangeRefused, ManifestDeleted}
	manifestSources = []ReceiptSource{SourceTransmitter, SourceCarrier, SourceOfficialUpload}
)

// ManifestParty is a party of a house manifest as DOC's house document names it: its code in the manifest's format
// (a Chinese enterprise's unified social credit code; a foreign one's 9999 and its registration code: GAC announcement
// 2017 No. 56, repealed on 2019-11-15; announcement 2019 No. 144 and the message description of No. 171 no longer have the
// parties' codes, so that one is given when known and not required, V2.201), and for the shipper its organization's phone at that address (never a
// person's contact). A consignee to order has no party: its text, and a notify party then.
type ManifestParty struct {
	Name    string `json:"name"`
	Address string `json:"address,omitempty"`
	Country string `json:"country,omitempty"`
	Code    string `json:"code,omitempty"`
	Phone   string `json:"phone,omitempty"`
	ToOrder string `json:"to_order,omitempty"`
}

// ManifestContent is a house manifest's data, taken whole from DOC's house document version.
type ManifestContent struct {
	DocumentKind    string         `json:"document_kind"`
	Mode            string         `json:"mode"`
	HouseNumber     string         `json:"house_number"`
	MasterNumber    string         `json:"master_number"`
	Shipper         ManifestParty  `json:"shipper"`
	Consignee       ManifestParty  `json:"consignee"`
	Notify          *ManifestParty `json:"notify,omitempty"`
	Packs           int64          `json:"packs"`
	PackageType     string         `json:"package_type,omitempty"`
	GrossGrams      int64          `json:"gross_grams"`
	Description     string         `json:"description"`
	PortOfLoading   string         `json:"port_of_loading"`
	PortOfDischarge string         `json:"port_of_discharge"`
	Conveyance      string         `json:"conveyance"`
	Voyage          string         `json:"voyage,omitempty"`
	Document        DocRef         `json:"document"`
}

// Digest is the SHA-256 of the content's JSON.
func (c ManifestContent) Digest() string {
	blob, _ := json.Marshal(c)
	sum := sha256.Sum256(blob)
	return hex.EncodeToString(sum[:])
}

// PartyCode writes a party's code in the manifest's format: a Chinese party's unified social credit code; a foreign
// party's "9999" and its registration code (GAC announcement 2017 No. 56's form, repealed: the codes are optional).
func PartyCode(country string, ids map[string]string) string {
	if strings.EqualFold(country, "CN") {
		if v := ids[IdentifierUSCC]; uscc.MatchString(v) {
			return v
		}
		return ""
	}
	if v := strings.TrimSpace(ids["REGISTRATION"]); v != "" {
		return "9999" + v
	}
	return ""
}

// ManifestProblems lists what keeps a house manifest's data from being prepared.
func ManifestProblems(c ManifestContent) []string {
	var out []string
	missing := func(name, v string) {
		if strings.TrimSpace(v) == "" {
			out = append(out, name+" is missing")
		}
	}
	missing("house_number", c.HouseNumber)
	missing("master_number", c.MasterNumber)
	missing("shipper.name", c.Shipper.Name)
	missing("shipper.phone", c.Shipper.Phone)
	if c.Consignee.ToOrder != "" {
		if c.Notify == nil || strings.TrimSpace(c.Notify.Name) == "" {
			out = append(out, "a consignee to order takes a notify party")
		}
	} else {
		missing("consignee.name", c.Consignee.Name)
	}
	if c.Packs <= 0 {
		out = append(out, "packs is missing")
	}
	if c.GrossGrams <= 0 {
		out = append(out, "gross weight is missing")
	}
	missing("description", c.Description)
	missing("port_of_loading", c.PortOfLoading)
	missing("port_of_discharge", c.PortOfDischarge)
	missing("conveyance", c.Conveyance)
	return out
}

// ManifestReminders lists what a house manifest's data may be without and is better with: the shipper's and the
// consignee's codes, which customs no longer asks for (V2.201; 验收标准_阶段12_试点准备.md 九 1). They keep nothing from being
// prepared.
func ManifestReminders(c ManifestContent) []string {
	var out []string
	for _, p := range []struct {
		name  string
		party ManifestParty
	}{{"shipper.code", c.Shipper}, {"consignee.code", c.Consignee}} {
		if p.party.ToOrder == "" && strings.TrimSpace(p.party.Name) != "" && strings.TrimSpace(p.party.Code) == "" {
			out = append(out, p.name+" is not given")
		}
	}
	return out
}

// manifestChanges lists the fields where two contents differ, by their JSON keys.
func manifestChanges(a, b ManifestContent) []string {
	flat := func(c ManifestContent) map[string]string {
		blob, _ := json.Marshal(c)
		var m map[string]any
		_ = json.Unmarshal(blob, &m)
		out := map[string]string{}
		var walk func(prefix string, v any)
		walk = func(prefix string, v any) {
			if o, ok := v.(map[string]any); ok {
				for k, x := range o {
					walk(strings.TrimPrefix(prefix+"."+k, "."), x)
				}
				return
			}
			out[prefix] = fmt.Sprint(v)
		}
		walk("", m)
		return out
	}
	fa, fb := flat(a), flat(b)
	var out []string
	for k, v := range fa {
		if fb[k] != v {
			out = append(out, fmt.Sprintf("%s: %q -> %q", k, v, fb[k]))
		}
	}
	for k, v := range fb {
		if _, ok := fa[k]; !ok {
			out = append(out, fmt.Sprintf("%s: \"\" -> %q", k, v))
		}
	}
	sort.Strings(out)
	return out
}

// ChangeApplication is the change application a change or a deletion after the time limit, or once the goods are declared,
// states (Order 172, articles 30 and 31): the situation, as text, and its evidence.
type ChangeApplication struct {
	Situation      string
	EvidenceRef    string
	EvidenceSHA256 string
}

// Deadline is the time limit of a house manifest's filing and where it comes from; zero At: none. NoLaterThan is, of a
// limit not known, what it is not later than, when that much is known (V2.201: a booking without its CY cut-off sails at a
// known time). One of the two at most is set.
type Deadline struct {
	At          time.Time
	Source      string
	NoLaterThan time.Time
}

// past reports whether the limit passed before at: known, or not known and passed whatever it is.
func (d Deadline) past(at time.Time) bool {
	limit := d.At
	if limit.IsZero() {
		limit = d.NoLaterThan
	}
	return !limit.IsZero() && at.After(limit)
}

// maxDeadlineSource is how long a recorded time limit's source may be (cus/000004).
const maxDeadlineSource = 300

// recorded is a time limit as a hand-over records it: its source clipped to what the database holds (a booking id and a
// settings change id may be long; the recheck of V2.153, N1).
func recorded(d Deadline) Deadline {
	if d.At.IsZero() {
		return Deadline{NoLaterThan: d.NoLaterThan.UTC()}
	}
	return Deadline{At: d.At.UTC(), Source: clip(d.Source, maxDeadlineSource)}
}

// ManifestVersion is a version of a house manifest: a draft taken from DOC, prepared and frozen, superseded by the next.
type ManifestVersion struct {
	No                int
	Purpose           ManifestPurpose
	Status            VersionStatus
	Content           ManifestContent
	SHA256            string
	Reason            string
	DraftedBy         string
	DraftedAt         time.Time
	DraftEnteredAt    time.Time
	PreparedBy        string
	PreparedAt        time.Time
	PreparedEnteredAt time.Time
}

// ManifestSubmission is a hand-over of a version to the transmitter, with the time limit in force then and, for a
// change or a deletion after the filing's time limit or of declared goods, its change application (the owner's decision,
// 十八 1; V2.201).
type ManifestSubmission struct {
	Submission
	Deadline Deadline
	Change   *ChangeApplication
}

// ManifestState is a stored house manifest.
type ManifestState struct {
	TenantID      string
	ManifestID    string
	DocumentID    string
	ShipmentID    string
	LegalEntityID string
	Level         Level
	Status        ManifestStatus
	EndReason     string
	Versions      []ManifestVersion
	Submissions   []ManifestSubmission
	Receipts      []CustomsReceipt
	CreatedBy     string
	CreatedAt     time.Time
}

// Manifest is a house document's manifest under one master.
type Manifest struct {
	state          ManifestState
	storedVersions int
	draftChanged   bool
	supersededNow  int
	storedSubs     int
	changedSubs    []int
	storedOutcomes map[string]int
	storedReceipts int
	storedChecks   map[string]int
	ended          bool
	pending        []Event
}

func manifestReason(reason string) (string, error) {
	reason = strings.TrimSpace(reason)
	if reason == "" || utf8.RuneCountInString(reason) > maxText {
		return "", fmt.Errorf("%w: a later version states its reason, in at most %d characters", ErrInvalidManifest, maxText)
	}
	return reason, nil
}

// NewManifest starts a house document's manifest under its master: its first version a draft of DOC's data.
func NewManifest(tenant, id, documentID, shipment, entity string, level Level, content ManifestContent, by string, at, entered time.Time) (*Manifest, error) {
	switch {
	case blank(tenant) || !identifier.MatchString(id) || blank(documentID) || blank(shipment) || blank(entity):
		return nil, fmt.Errorf("%w: tenant, id, house document, shipment and legal entity", ErrInvalidManifest)
	case level != L0 && level != L1:
		return nil, fmt.Errorf("%w: level %q", ErrInvalidManifest, level)
	case blank(by) || at.IsZero() || entered.IsZero():
		return nil, fmt.Errorf("%w: who drafted it, and when", ErrInvalidManifest)
	}
	m := &Manifest{state: ManifestState{TenantID: tenant, ManifestID: id, DocumentID: documentID, ShipmentID: shipment, LegalEntityID: entity,
		Level: level, Status: ManifestOpen, CreatedBy: by, CreatedAt: at.UTC(),
		Versions: []ManifestVersion{{No: 1, Purpose: PurposeFile, Status: VersionDraft, Content: content, DraftedBy: by, DraftedAt: at.UTC(),
			DraftEnteredAt: entered.UTC()}}}, storedOutcomes: map[string]int{}, storedChecks: map[string]int{}}
	m.event(EventManifestDrafted, at, 1, "", nil)
	return m, nil
}

// RestoreManifest assembles a stored house manifest.
func RestoreManifest(s ManifestState) (*Manifest, error) {
	if len(s.Versions) == 0 {
		return nil, fmt.Errorf("%w: no version", ErrInvalidManifest)
	}
	s.Versions, s.Submissions, s.Receipts = slices.Clone(s.Versions), slices.Clone(s.Submissions), slices.Clone(s.Receipts)
	m := &Manifest{state: s, storedVersions: len(s.Versions), storedSubs: len(s.Submissions), storedOutcomes: map[string]int{},
		storedReceipts: len(s.Receipts), storedChecks: map[string]int{}}
	for i := range s.Submissions {
		m.state.Submissions[i].Outcomes = slices.Clone(s.Submissions[i].Outcomes)
		m.storedOutcomes[s.Submissions[i].SubmissionID] = len(s.Submissions[i].Outcomes)
	}
	for i := range s.Receipts {
		m.state.Receipts[i].Checks = slices.Clone(s.Receipts[i].Checks)
		m.storedChecks[s.Receipts[i].ReceiptID] = len(s.Receipts[i].Checks)
	}
	return m, nil
}

// State returns a copy of the house manifest.
func (m *Manifest) State() ManifestState {
	s := m.state
	s.Versions, s.Submissions, s.Receipts = slices.Clone(s.Versions), slices.Clone(s.Submissions), slices.Clone(s.Receipts)
	return s
}

// Latest is the latest version.
func (m *Manifest) Latest() ManifestVersion { return m.state.Versions[len(m.state.Versions)-1] }

func (m *Manifest) open() error {
	if m.state.Status == ManifestEnded {
		return ErrManifestEnded
	}
	return nil
}

func (m *Manifest) event(kind string, at time.Time, version int, submission string, r *CustomsReceipt) {
	e := Event{Type: kind, At: at.UTC(), TenantID: m.state.TenantID, LegalEntityID: m.state.LegalEntityID, Kind: HouseManifest, ShipmentID: m.state.ShipmentID,
		DocumentID: m.state.DocumentID, ManifestID: m.state.ManifestID, Version: version, SubmissionID: submission}
	if r != nil {
		e.ReceiptID, e.ReceiptKind = r.ReceiptID, string(r.Kind)
	}
	m.pending = append(m.pending, e)
}

// answered reports whether customs answered a hand-over: a receipt of it counts.
func (m *Manifest) answered(sub string) bool {
	return slices.ContainsFunc(m.state.Receipts, func(r CustomsReceipt) bool { return r.SubmissionID == sub && r.Counts() })
}

// Pending answers the hand-over that waits for the transmitter's or customs' answer: handed over and not failed,
// blocked or returned, with no receipt of it that counts.
func (m *Manifest) Pending() (ManifestSubmission, bool) {
	for _, s := range m.state.Submissions {
		if s.Status.Live() && !m.answered(s.SubmissionID) {
			return s, true
		}
	}
	return ManifestSubmission{}, false
}

// handedOver reports whether a version of the purpose was ever handed over (not blocked, not failed).
func (m *Manifest) handedOver(purpose ManifestPurpose) bool {
	for _, s := range m.state.Submissions {
		if s.Status != SubmissionBlocked && s.Status != SubmissionFailed && m.state.Versions[s.Version-1].Purpose == purpose {
			return true
		}
	}
	return false
}

// Draft drafts DOC's data now for the purpose: the draft in place takes it; else the next version, with its reason.
// Answers whether anything changed (the same draft is left alone).
func (m *Manifest) Draft(content ManifestContent, purpose ManifestPurpose, reason, by string, at, entered time.Time) (bool, error) {
	if err := m.open(); err != nil {
		return false, err
	}
	if purpose != PurposeFile && purpose != PurposeDelete {
		return false, fmt.Errorf("%w: purpose %q", ErrInvalidManifest, purpose)
	}
	if blank(by) || at.IsZero() || entered.IsZero() {
		return false, fmt.Errorf("%w: who drafted it, and when", ErrInvalidManifest)
	}
	last := len(m.state.Versions) - 1
	v := &m.state.Versions[last]
	if v.Status == VersionDraft {
		if v.Purpose == purpose && v.Content.Digest() == content.Digest() {
			return false, nil
		}
		v.Content, v.Purpose, v.DraftedBy, v.DraftedAt, v.DraftEnteredAt = content, purpose, by, at.UTC(), entered.UTC()
		if v.No > 1 && strings.TrimSpace(reason) != "" {
			if v.Reason, _ = manifestReason(reason); v.Reason == "" {
				return false, fmt.Errorf("%w: reason", ErrInvalidManifest)
			}
		}
		m.draftChanged = m.draftChanged || last < m.storedVersions
		m.event(EventManifestDrafted, at, v.No, "", nil)
		return true, nil
	}
	if v.Purpose == purpose && v.Content.Digest() == content.Digest() {
		return false, nil
	}
	if at.Before(v.PreparedAt) {
		return false, fmt.Errorf("%w: version %d was prepared at %s", ErrOutOfOrder, v.No, v.PreparedAt.Format(time.RFC3339))
	}
	r, err := manifestReason(reason)
	if err != nil {
		return false, err
	}
	no := len(m.state.Versions) + 1
	m.state.Versions = append(m.state.Versions, ManifestVersion{No: no, Purpose: purpose, Status: VersionDraft, Content: content, Reason: r,
		DraftedBy: by, DraftedAt: at.UTC(), DraftEnteredAt: entered.UTC()})
	m.event(EventManifestDrafted, at, no, "", nil)
	return true, nil
}

// End ends a house manifest never handed over whose house is gone (cancelled, or it left its master).
func (m *Manifest) End(reason, by string, at time.Time) error {
	if err := m.open(); err != nil {
		return err
	}
	if m.handedOver(PurposeFile) {
		return fmt.Errorf("%w: a house manifest handed over is deleted, not ended", ErrInvalidManifest)
	}
	reason = strings.TrimSpace(reason)
	if reason == "" || blank(by) || at.IsZero() {
		return fmt.Errorf("%w: an end states its reason, who and when", ErrInvalidManifest)
	}
	m.state.Status, m.state.EndReason, m.ended = ManifestEnded, clip(reason, maxText), true
	m.event(EventManifestEnded, at, m.Latest().No, "", nil)
	return nil
}

// TakeOver makes an L0 house manifest ours to file (L1) once the capability lets us: while it is open, was never handed
// over and has no receipt (another files it then; the owner's decision, 十八 2). Answers whether it changed.
func (m *Manifest) TakeOver(at time.Time) bool {
	if m.state.Status != ManifestOpen || m.state.Level != L0 || len(m.state.Submissions) > 0 || len(m.state.Receipts) > 0 {
		return false
	}
	m.state.Level = L1
	m.event(EventManifestTakenOver, at, m.Latest().No, "", nil)
	return true
}

// Prepare freezes the draft, given DOC's data now: what changed in DOC since the draft refuses it (ErrSourcesChanged),
// as do its problems (ErrIncomplete) for a filing. The version prepared before is superseded. Whether a change is late
// is the hand-over's (the owner's decision, 十八 1).
func (m *Manifest) Prepare(fresh ManifestContent, by string, at, entered time.Time) ([]string, []string, error) {
	if err := m.open(); err != nil {
		return nil, nil, err
	}
	last := len(m.state.Versions) - 1
	v := &m.state.Versions[last]
	switch {
	case v.Status != VersionDraft:
		return nil, nil, Refuse(ErrInvalidManifest, "CUS_NO_DRAFT", "the latest version is prepared already")
	case blank(by) || at.IsZero() || entered.IsZero():
		return nil, nil, fmt.Errorf("%w: who prepared it, and when", ErrInvalidManifest)
	case at.Before(v.DraftedAt):
		return nil, nil, fmt.Errorf("%w: the draft was drafted at %s", ErrOutOfOrder, v.DraftedAt.Format(time.RFC3339))
	}
	if changes := manifestChanges(v.Content, fresh); len(changes) > 0 {
		return changes, nil, ErrSourcesChanged
	}
	if problems := ManifestProblems(v.Content); v.Purpose == PurposeFile && len(problems) > 0 {
		return nil, problems, ErrIncomplete
	}
	for i := range m.state.Versions[:last] {
		if m.state.Versions[i].Status == VersionPrepared {
			m.state.Versions[i].Status = VersionSuperseded
			m.supersededNow = m.state.Versions[i].No
		}
	}
	v.Status, v.SHA256 = VersionPrepared, v.Content.Digest()
	v.PreparedBy, v.PreparedAt, v.PreparedEnteredAt = by, at.UTC(), entered.UTC()
	m.draftChanged = m.draftChanged || last < m.storedVersions
	m.event(EventManifestPrepared, at, v.No, "", nil)
	return nil, nil, nil
}

func (m *Manifest) handable(id, by string, at, entered time.Time) error {
	if err := m.open(); err != nil {
		return err
	}
	switch {
	case m.state.Level != L1:
		return ErrManifestL0
	case !identifier.MatchString(id) || blank(by) || at.IsZero() || entered.IsZero():
		return fmt.Errorf("%w: a hand-over id is 1 to 64 letters, digits and . _ : -; who handed it over, and when", ErrInvalidManifest)
	case m.Latest().Status != VersionPrepared:
		return ErrNotPrepared
	case slices.ContainsFunc(m.state.Submissions, func(s ManifestSubmission) bool { return s.SubmissionID == id }):
		return fmt.Errorf("%w: hand-over %s exists", ErrInvalidManifest, id)
	case slices.ContainsFunc(m.state.Submissions, func(s ManifestSubmission) bool {
		return s.Version == m.Latest().No && s.Status == SubmissionReturned
	}):
		return ErrVersionReturned
	}
	if s, ok := m.Pending(); ok {
		return fmt.Errorf("%w: hand-over %s is %s", ErrManifestPending, s.SubmissionID, s.Status)
	}
	if at.Before(m.Latest().PreparedAt) {
		return fmt.Errorf("%w: version %d was prepared at %s", ErrOutOfOrder, m.Latest().No, m.Latest().PreparedAt.Format(time.RFC3339))
	}
	for _, s := range m.state.Submissions {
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

// FilingLimit is the time limit of the house manifest's filing: the one its first hand-over that recorded one (neither
// blocked nor failed) was handed over against, else now's; the house moving to another master does not move it (the
// review of V2.152, H4; the owner's decision, 十八 1). A hand-over made while the limit was not known recorded the latest it
// could be (V2.201): the limit is not later than that afterwards, whatever becomes of the house or its booking, and one
// that is, of another sailing, is not this filing's (the review of V2.201, M1). cus/000009 holds the same.
func (m *Manifest) FilingLimit(now Deadline) Deadline {
	var latest time.Time
	for _, s := range m.state.Submissions {
		d := s.Deadline
		switch {
		case s.Status == SubmissionBlocked || s.Status == SubmissionFailed:
		case !d.At.IsZero():
			if latest.IsZero() || !d.At.After(latest) {
				return d
			}
		case !d.NoLaterThan.IsZero() && (latest.IsZero() || d.NoLaterThan.Before(latest)):
			latest = d.NoLaterThan
		}
	}
	if latest.IsZero() || !now.At.IsZero() && !now.At.After(latest) {
		return now
	}
	if !now.NoLaterThan.IsZero() && now.NoLaterThan.Before(latest) {
		latest = now.NoLaterThan
	}
	return Deadline{NoLaterThan: latest}
}

// FilingHandedOver reports whether a filing (no deletion) was handed over: what follows it changes it or deletes it.
func (m *Manifest) FilingHandedOver() bool { return m.handedOver(PurposeFile) }

// HandOver records the latest version, prepared, handed over to the transmitter the capability allows (checked by the
// caller), with the PDF's digest and the time limit in force now. A change or a deletion of a filing handed over states its
// change application when it is sent after the filing's time limit (at the later of its time and its entry; Order 172,
// article 31; the owner's decision, 十八 1), or when the goods are declared for export, whatever the time (declared; article
// 30; V2.201).
func (m *Manifest) HandOver(id string, t Broker, capability int, pdfSHA256 string, deadline Deadline, declared bool, change *ChangeApplication, by string,
	at, entered time.Time) error {
	if err := m.handable(id, by, at, entered); err != nil {
		return err
	}
	if !digest.MatchString(pdfSHA256) || t.PartyID == "" || !customsCode.MatchString(t.CustomsCode) || capability <= 0 {
		return fmt.Errorf("%w: a hand-over names the transmitter, the capability version and the PDF's digest", ErrInvalidManifest)
	}
	var stated *ChangeApplication
	if change != nil {
		c := ChangeApplication{Situation: strings.TrimSpace(change.Situation), EvidenceRef: strings.TrimSpace(change.EvidenceRef),
			EvidenceSHA256: change.EvidenceSHA256}
		if c.Situation == "" || c.EvidenceRef == "" || !digest.MatchString(c.EvidenceSHA256) || utf8.RuneCountInString(c.Situation) > maxText ||
			utf8.RuneCountInString(c.EvidenceRef) > 200 {
			return ErrChangeApplication
		}
		stated = &c
	}
	limit, when := m.FilingLimit(deadline), at
	if entered.After(when) {
		when = entered
	}
	if stated == nil && m.handedOver(PurposeFile) {
		switch {
		case declared:
			return fmt.Errorf("%w (customs has the shipment's export declaration)", ErrChangeApplication)
		case limit.past(when) && limit.At.IsZero():
			return fmt.Errorf("%w (the filing's time limit is not known, and passed by %s at the latest)", ErrChangeApplication, limit.NoLaterThan.UTC().Format(time.RFC3339))
		case limit.past(when):
			return fmt.Errorf("%w (the filing's time limit %s: %s)", ErrChangeApplication, limit.At.UTC().Format(time.RFC3339), limit.Source)
		}
	}
	no := m.Latest().No
	m.state.Submissions = append(m.state.Submissions, ManifestSubmission{Submission: Submission{SubmissionID: id, Version: no, BrokerPartyID: t.PartyID,
		BrokerCustomsCode: t.CustomsCode, CapabilityVersion: capability, Status: SubmissionSent, PDFSHA256: pdfSHA256, SentBy: by, SentAt: at.UTC(),
		EnteredAt: entered.UTC()}, Deadline: recorded(deadline), Change: stated})
	m.event(EventManifestSubmitted, at, no, id, nil)
	return nil
}

// Block records a hand-over refused because the capability does not allow the transmitter then.
func (m *Manifest) Block(id, transmitter, reason string, deadline Deadline, by string, at, entered time.Time) error {
	if err := m.handable(id, by, at, entered); err != nil {
		return err
	}
	reason = strings.TrimSpace(reason)
	if reason == "" || transmitter == "" {
		return fmt.Errorf("%w: a blocked hand-over names the transmitter and why", ErrInvalidManifest)
	}
	no := m.Latest().No
	m.state.Submissions = append(m.state.Submissions, ManifestSubmission{Submission: Submission{SubmissionID: id, Version: no, BrokerPartyID: transmitter,
		Status: SubmissionBlocked, BlockReason: clip(reason, 1000), SentBy: by, SentAt: at.UTC(), EnteredAt: entered.UTC()},
		Deadline: recorded(deadline)})
	m.event(EventManifestBlocked, at, no, id, nil)
	return nil
}

func (m *Manifest) submission(id string) int {
	return slices.IndexFunc(m.state.Submissions, func(s ManifestSubmission) bool { return s.SubmissionID == id })
}

func (m *Manifest) changedSub(i int) {
	if i < m.storedSubs && !slices.Contains(m.changedSubs, i) {
		m.changedSubs = append(m.changedSubs, i)
	}
}

// RecordOutcome records what became of a hand-over with the transmitter (as a declaration's, V2.149); one customs
// answered is not failed nor found not received.
func (m *Manifest) RecordOutcome(id string, o Outcome, evidenceRef, evidenceSHA, reason, by string, at, entered time.Time) error {
	i := m.submission(id)
	if i < 0 {
		return fmt.Errorf("%w: no hand-over %s", ErrInvalidManifest, id)
	}
	s := &m.state.Submissions[i]
	next, ok := Next(s.Status, o)
	switch {
	case !ok:
		return fmt.Errorf("%w: a hand-over %s does not take %s", ErrOutcome, s.Status, o)
	case (o == OutcomeFailed || o == OutcomeNotReceived) && slices.ContainsFunc(m.state.Receipts, func(r CustomsReceipt) bool { return r.SubmissionID == id }):
		return ErrAnswered
	case blank(by) || at.IsZero() || entered.IsZero():
		return fmt.Errorf("%w: who recorded the outcome, and when", ErrInvalidManifest)
	case (o == OutcomeAcknowledged || o == OutcomeFailed || o == OutcomeNotReceived) && blank(evidenceRef):
		return fmt.Errorf("%w: the outcome names its evidence", ErrInvalidManifest)
	case (o == OutcomeFailed || o == OutcomeNotReceived) && blank(reason):
		return fmt.Errorf("%w: a failure states its reason", ErrInvalidManifest)
	case evidenceSHA != "" && !digest.MatchString(evidenceSHA), utf8.RuneCountInString(evidenceRef) > 200, utf8.RuneCountInString(reason) > maxText:
		return fmt.Errorf("%w: the evidence in at most 200 characters, its digest 64 lower-case hex characters", ErrInvalidManifest)
	case at.Before(s.SentAt):
		return fmt.Errorf("%w: an outcome is not dated before the hand-over", ErrOutOfOrder)
	}
	s.Outcomes = append(s.Outcomes, ResultOf{No: len(s.Outcomes) + 1, Outcome: o, EvidenceRef: strings.TrimSpace(evidenceRef), EvidenceSHA256: evidenceSHA,
		Reason: strings.TrimSpace(reason), RecordedBy: by, RecordedAt: at.UTC(), EnteredAt: entered.UTC()})
	s.Status = next
	m.changedSub(i)
	m.event(EventManifestOutcome, at, s.Version, id, nil)
	return nil
}

// Receipt answers a receipt of the house manifest.
func (m *Manifest) Receipt(id string) (CustomsReceipt, bool) {
	if i := m.receipt(id); i >= 0 {
		return m.state.Receipts[i], true
	}
	return CustomsReceipt{}, false
}

func (m *Manifest) receipt(id string) int {
	return slices.IndexFunc(m.state.Receipts, func(r CustomsReceipt) bool { return r.ReceiptID == id })
}

// Recorded answers the receipt already recorded of r's message, if any, as a clearance does.
func (m *Manifest) Recorded(r CustomsReceipt) (CustomsReceipt, bool, error) {
	return ofMessage(m.state.Receipts, r)
}

// secondPerson: an official document uploaded is verified by another person than who recorded it.
func manifestSecondPerson(r CustomsReceipt) bool { return r.Source == SourceOfficialUpload }

// mismatches lists what of a receipt's numbers is not its hand-over's: the house number against the version handed
// over (an L0 manifest: its latest version).
func (m *Manifest) mismatches(r CustomsReceipt) []string {
	house := m.Latest().Content.HouseNumber
	if i := m.submission(r.SubmissionID); i >= 0 {
		house = m.state.Versions[m.state.Submissions[i].Version-1].Content.HouseNumber
	}
	if r.BillNo != "" && !sameBill(r.BillNo, house) {
		return []string{fmt.Sprintf("house number %q is not %q, of the version handed over", r.BillNo, house)}
	}
	return nil
}

// RecordReceipt records customs' answer of the house manifest, received at at: of a hand-over (L1), or of the
// manifest (L0, filed by someone else). Forwarded receipts whose house number matches count at once; an official
// document uploaded waits for another person.
func (m *Manifest) RecordReceipt(r CustomsReceipt, at, entered time.Time) error {
	if err := m.open(); err != nil {
		return err
	}
	r = trimmed(r)
	r.CaseID = m.state.ManifestID
	switch {
	case !identifier.MatchString(r.ReceiptID):
		return fmt.Errorf("%w: receipt id %q", ErrInvalidReceipt, r.ReceiptID)
	case !slices.Contains(manifestKinds, r.Kind):
		return fmt.Errorf("%w: kind %q", ErrInvalidReceipt, r.Kind)
	case !slices.Contains(manifestSources, r.Source):
		return fmt.Errorf("%w: source %q", ErrInvalidReceipt, r.Source)
	case blank(r.MessageID) || utf8.RuneCountInString(r.MessageID) > 128 || r.CustomsAt.IsZero() || blank(r.RecordedBy):
		return fmt.Errorf("%w: the message number, customs' time and who records it", ErrInvalidReceipt)
	case (r.Kind == ManifestReturned || r.Kind == ManifestChangeRefused) && r.Reason == "":
		return fmt.Errorf("%w: a return or a refused change states customs' reason", ErrInvalidReceipt)
	case r.EvidenceRef == "" || !digest.MatchString(r.EvidenceSHA256) || r.BillNo == "":
		return fmt.Errorf("%w: a receipt names the house number, its evidence and the file's digest", ErrInvalidReceipt)
	case utf8.RuneCountInString(r.BillNo) > 64, utf8.RuneCountInString(r.EvidenceRef) > 200, utf8.RuneCountInString(r.Reason) > maxText:
		return fmt.Errorf("%w: the house number in at most 64 characters, the evidence in 200, the reason in %d", ErrInvalidReceipt, maxText)
	case at.IsZero() || entered.IsZero():
		return fmt.Errorf("%w: when the receipt was received", ErrInvalidReceipt)
	case m.receipt(r.ReceiptID) >= 0:
		return fmt.Errorf("%w: %s", ErrReceiptIDTaken, r.ReceiptID)
	}
	r.ReceivedAt, r.EnteredAt, r.Checks = at.UTC(), entered.UTC(), nil
	if r.CustomsAt.After(r.ReceivedAt) {
		return fmt.Errorf("%w: a receipt is not received before customs' time on it", ErrOutOfOrder)
	}
	if m.state.Level == L1 {
		i := m.submission(r.SubmissionID)
		if i < 0 || m.state.Submissions[i].Status == SubmissionBlocked || m.state.Submissions[i].Status == SubmissionFailed {
			return fmt.Errorf("%w: hand-over %q of the house manifest, neither blocked nor failed", ErrReceiptSource, r.SubmissionID)
		}
		if r.CustomsAt.Before(m.state.Submissions[i].SentAt) {
			return fmt.Errorf("%w: customs' time on a receipt is not before its hand-over was sent", ErrOutOfOrder)
		}
	} else if r.SubmissionID != "" {
		return fmt.Errorf("%w: an L0 house manifest's receipts name no hand-over", ErrReceiptSource)
	}
	check := ReceiptCheck{No: 1, Outcome: CheckVerified, By: r.RecordedBy, At: r.ReceivedAt, EnteredAt: r.EnteredAt}
	if mm := m.mismatches(r); len(mm) > 0 {
		check.Outcome, check.Reason = CheckNotMatched, clip(strings.Join(mm, "; "), maxCheckText)
		r.Checks = []ReceiptCheck{check}
	} else if !manifestSecondPerson(r) {
		r.Checks = []ReceiptCheck{check}
	}
	m.state.Receipts = append(m.state.Receipts, r)
	m.event(EventManifestReceiptRecorded, at, 0, r.SubmissionID, &r)
	return m.settle(r, r.RecordedBy, at, entered)
}

// VerifyReceipt verifies a receipt waiting for it, or one whose numbers now match; an official document by another
// person than who recorded it.
func (m *Manifest) VerifyReceipt(id, by string, at, entered time.Time) error {
	i := m.receipt(id)
	if i < 0 {
		return fmt.Errorf("%w: no receipt %s", ErrInvalidReceipt, id)
	}
	r := &m.state.Receipts[i]
	switch {
	case r.Status() != ReceiptPending && r.Status() != ReceiptNotMatched:
		return fmt.Errorf("%w: receipt %s is %s", ErrReceiptChecked, id, r.Status())
	case blank(by) || at.IsZero() || entered.IsZero():
		return fmt.Errorf("%w: who verified the receipt, and when", ErrInvalidReceipt)
	case at.Before(r.lastAt()):
		return fmt.Errorf("%w: a check is not dated before the receipt was received or last checked", ErrOutOfOrder)
	}
	if mm := m.mismatches(*r); len(mm) > 0 {
		return fmt.Errorf("%w: %s", ErrNumbersDoNotMatch, strings.Join(mm, "; "))
	}
	if manifestSecondPerson(*r) && strings.TrimSpace(by) == r.RecordedBy {
		return ErrSecondPerson
	}
	r.Checks = append(r.Checks, ReceiptCheck{No: len(r.Checks) + 1, Outcome: CheckVerified, By: strings.TrimSpace(by), At: at.UTC(), EnteredAt: entered.UTC()})
	m.event(EventManifestReceiptVerified, at, 0, r.SubmissionID, r)
	return m.settle(*r, by, at, entered)
}

// DisputeReceipt marks a receipt disputed, with its reason: it no longer counts. One that returned its hand-over or
// ended the house manifest is not.
func (m *Manifest) DisputeReceipt(id, reason, by string, at, entered time.Time) error {
	i := m.receipt(id)
	if i < 0 {
		return fmt.Errorf("%w: no receipt %s", ErrInvalidReceipt, id)
	}
	r := &m.state.Receipts[i]
	reason = strings.TrimSpace(reason)
	switch {
	case r.Status() == ReceiptDisputed:
		return fmt.Errorf("%w: receipt %s is disputed already", ErrReceiptChecked, id)
	case reason == "" || utf8.RuneCountInString(reason) > maxCheckText:
		return fmt.Errorf("%w: a dispute states its reason, in at most %d characters", ErrInvalidReceipt, maxCheckText)
	case blank(by) || at.IsZero() || entered.IsZero():
		return fmt.Errorf("%w: who disputed the receipt, and when", ErrInvalidReceipt)
	case at.Before(r.lastAt()):
		return fmt.Errorf("%w: a check is not dated before the receipt was received or last checked", ErrOutOfOrder)
	case m.actedOn(id):
		return ErrReceiptActedOn
	}
	r.Checks = append(r.Checks, ReceiptCheck{No: len(r.Checks) + 1, Outcome: CheckDisputed, Reason: reason, By: strings.TrimSpace(by), At: at.UTC(),
		EnteredAt: entered.UTC()})
	m.event(EventManifestReceiptDisputed, at, 0, r.SubmissionID, r)
	if r.Kind != ManifestAccepted || r.SubmissionID == "" {
		return nil
	}
	// an acceptance disputed: a return of the hand-over that counts, no longer older than an acceptance, returns it (as
	// V2.150's clearance decides again; the review of V2.152, H2)
	for _, e := range slices.Clone(m.state.Receipts) {
		if e.SubmissionID == r.SubmissionID && e.Kind == ManifestReturned && e.Counts() {
			if err := m.settle(e, by, at, entered); err != nil {
				return err
			}
		}
	}
	return nil
}

// actedOn reports whether a receipt returned its hand-over or ended the house manifest.
func (m *Manifest) actedOn(id string) bool {
	if r, ok := m.Receipt(id); ok && r.Kind == ManifestDeleted && m.state.Status == ManifestEnded {
		return true
	}
	for _, s := range m.state.Submissions {
		for _, o := range s.Outcomes {
			if o.Outcome == OutcomeReturned && o.EvidenceRef == id {
				return true
			}
		}
	}
	return false
}

// settle moves what a receipt that counts says: a return, not older than an acceptance of its hand-over, returns the
// hand-over (the version is filed again by the next); customs' deletion of a deletion ends the house manifest.
func (m *Manifest) settle(r CustomsReceipt, by string, at, entered time.Time) error {
	if !r.Counts() {
		return nil
	}
	i := m.submission(r.SubmissionID)
	switch {
	case r.Kind == ManifestReturned && i >= 0 && m.state.Submissions[i].Status.Live():
		later := slices.ContainsFunc(m.state.Receipts, func(e CustomsReceipt) bool {
			return e.SubmissionID == r.SubmissionID && e.Counts() && e.Kind == ManifestAccepted && e.CustomsAt.After(r.CustomsAt)
		})
		if later {
			return nil
		}
		s := &m.state.Submissions[i]
		s.Outcomes = append(s.Outcomes, ResultOf{No: len(s.Outcomes) + 1, Outcome: OutcomeReturned, EvidenceRef: r.ReceiptID, Reason: "customs RETURNED",
			RecordedBy: strings.TrimSpace(by), RecordedAt: at.UTC(), EnteredAt: entered.UTC()})
		s.Status = SubmissionReturned
		m.changedSub(i)
		m.event(EventManifestOutcome, at, s.Version, s.SubmissionID, nil)
	case r.Kind == ManifestDeleted && m.state.Status == ManifestOpen &&
		(m.state.Level == L0 || i >= 0 && m.state.Versions[m.state.Submissions[i].Version-1].Purpose == PurposeDelete):
		m.state.Status, m.state.EndReason, m.ended = ManifestEnded, "deleted by customs: receipt "+r.ReceiptID, true
		m.event(EventManifestEnded, at, m.Latest().No, r.SubmissionID, &r)
	}
	return nil
}

// FilingStatus answers what customs made of the house manifest, from its receipts that count: deleted, else of its
// latest hand-over (not blocked or failed) filed, returned or submitted; NOT_FILED with none.
func (m *Manifest) FilingStatus() string {
	if m.state.Status == ManifestEnded && strings.HasPrefix(m.state.EndReason, "deleted by customs") {
		return ManifestRemoved
	}
	if m.state.Level == L0 {
		if slices.ContainsFunc(m.state.Receipts, func(r CustomsReceipt) bool { return r.Counts() && r.Kind == ManifestAccepted }) {
			return ManifestFiled
		}
		return ManifestNotFiled
	}
	for i := len(m.state.Submissions) - 1; i >= 0; i-- {
		s := m.state.Submissions[i]
		switch {
		case s.Status == SubmissionBlocked || s.Status == SubmissionFailed:
			continue
		case s.Status == SubmissionReturned:
			return ManifestRejected
		case slices.ContainsFunc(m.state.Receipts, func(r CustomsReceipt) bool {
			return r.SubmissionID == s.SubmissionID && r.Counts() && (r.Kind == ManifestAccepted || r.Kind == ManifestChangeApproved)
		}):
			return ManifestFiled
		}
		return ManifestSubmitted
	}
	return ManifestNotFiled
}

// NeedsUpdate reports whether the house manifest waits for the documents staff: a draft to prepare and hand over (L1).
func (m *Manifest) NeedsUpdate() bool {
	return m.state.Status == ManifestOpen && m.state.Level == L1 && m.Latest().Status == VersionDraft
}

// ToCheck counts the receipts of an open house manifest that wait for another person's check.
func (m *Manifest) ToCheck() int {
	n := 0
	for _, r := range m.state.Receipts {
		if m.state.Status == ManifestOpen && r.Status() == ReceiptPending {
			n++
		}
	}
	return n
}

// ToHandOver reports whether the latest version of an open L1 house manifest is not with the transmitter: a draft, one
// prepared, or one whose hand-overs were blocked, failed or returned. Its filing's time limit still runs.
func (m *Manifest) ToHandOver() bool {
	return m.state.Status == ManifestOpen && m.state.Level == L1 && !slices.ContainsFunc(m.state.Submissions, func(s ManifestSubmission) bool {
		return s.Version == m.Latest().No && s.Status.Live()
	})
}

// Events answers the events not yet written.
func (m *Manifest) Events() []Event { return slices.Clone(m.pending) }

// ManifestChanged tells the store what to write.
type ManifestChanged struct {
	Versions   []ManifestVersion // added
	Draft      *ManifestVersion  // the stored draft, changed (prepared, or taken again)
	Superseded int
	Subs       []ManifestSubmission // added
	SubStatus  []ManifestSubmission // stored, whose status changed
	Outcomes   map[string][]ResultOf
	Receipts   []CustomsReceipt // added, with their checks
	Checks     map[string][]ReceiptCheck
	Ended      bool
}

// Changed tells the store what to write.
func (m *Manifest) Changed() ManifestChanged {
	out := ManifestChanged{Versions: slices.Clone(m.state.Versions[m.storedVersions:]), Superseded: m.supersededNow, Ended: m.ended,
		Subs: slices.Clone(m.state.Submissions[m.storedSubs:]), Outcomes: map[string][]ResultOf{}, Checks: map[string][]ReceiptCheck{},
		Receipts: slices.Clone(m.state.Receipts[m.storedReceipts:])}
	if m.draftChanged && m.storedVersions > 0 {
		v := m.state.Versions[m.storedVersions-1]
		out.Draft = &v
	}
	for _, i := range m.changedSubs {
		out.SubStatus = append(out.SubStatus, m.state.Submissions[i])
	}
	for _, s := range m.state.Submissions {
		if n := m.storedOutcomes[s.SubmissionID]; len(s.Outcomes) > n {
			out.Outcomes[s.SubmissionID] = slices.Clone(s.Outcomes[n:])
		}
	}
	for _, r := range m.state.Receipts[:m.storedReceipts] {
		if n := m.storedChecks[r.ReceiptID]; len(r.Checks) > n {
			out.Checks[r.ReceiptID] = slices.Clone(r.Checks[n:])
		}
	}
	return out
}
