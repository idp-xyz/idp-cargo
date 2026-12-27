package domain

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// DOC V2.154, CargoReleaseCase (验收标准_阶段7_报关与舱单.md 六 "V2.152：放货案", 三 5, 二十; the owner's thirty-fifth
// decision 1 and 2; the design's DDD-028 to 032): the release of a house document's cargo at destination, which DOC
// decides. Four conditions are checked, each recorded with its result, its basis and the time; the whole consignment is
// authorized to a destination agent while they pass, and the instruction is sent to it; an authorization is revoked
// with a reason (late once the agent reported the release: what happened is not undone), lapses at its cut-off date,
// and is given again after a new check. DOC records no customs release and never says the cargo was delivered: the
// agent's reports are its facts, kept as evidence.

var releaseID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)

var (
	ErrReleaseBlocked  = errors.New("doc: DOC_RELEASE_BLOCKED: a release condition is not met, or not known")
	ErrReleaseInForce  = errors.New("doc: DOC_RELEASE_IN_FORCE: an authorization of the case is in force; revoke it first")
	ErrNoReleaseActive = errors.New("doc: DOC_NO_RELEASE_IN_FORCE: no authorization of the case is in force")
	ErrReleaseClosed   = errors.New("doc: DOC_RELEASE_CLOSED: the release case is closed")
	ErrInvalidRelease  = errors.New("doc: DOC_INVALID_RELEASE: invalid release case")
)

// The conditions of a release and their results.
const (
	ConditionCustoms         = "CUSTOMS"
	ConditionDocumentControl = "DOCUMENT_CONTROL"
	ConditionCredit          = "CREDIT"
	ConditionScreening       = "SCREENING"

	ResultPassed     = "PASSED"
	ResultFailed     = "FAILED"
	ResultUnknown    = "UNKNOWN"
	ResultNotEnabled = "NOT_ENABLED"
)

// ReleaseConditions are the conditions a check records, in order.
var ReleaseConditions = []string{ConditionCustoms, ConditionDocumentControl, ConditionCredit, ConditionScreening}

// The case's status, its sendings, its reports and its phases (derived).
const (
	ReleaseCaseOpen   = "OPEN"
	ReleaseCaseClosed = "CLOSED"

	SendingInstruction = "INSTRUCTION" // the release instruction to the destination agent
	SendingRevocation  = "REVOCATION"  // the notice that an authorization is revoked

	ReportReleased            = "RELEASED"             // the agent released the cargo
	ReportOriginalSurrendered = "ORIGINAL_SURRENDERED" // an original bill surrendered to the agent at destination

	PhaseBlocked           = "BLOCKED"
	PhaseReady             = "READY"
	PhaseAuthorized        = "AUTHORIZED"
	PhaseConditionsChanged = "CONDITIONS_CHANGED" // authorized, and a later check does not pass: to revoke (十九 2)
	PhaseRevoked           = "REVOKED"
	PhaseExpired           = "EXPIRED"
	PhaseClosed            = "CLOSED"
)

const (
	eventReleaseOpened     = "CargoReleaseCaseOpened.v1"
	eventReleaseChecked    = "CargoReleaseChecked.v1"
	eventReleaseOverride   = "CargoReleaseCreditOverridden.v1"
	eventReleaseAuthorized = "CargoReleaseAuthorized.v1"
	eventReleaseRevoked    = "CargoReleaseRevoked.v1"
	eventReleaseSending    = "CargoReleaseSendingOutcome.v1"
	eventReleaseReported   = "CargoReleaseReported.v1"
	eventReleaseClosed     = "CargoReleaseCaseClosed.v1"
)

// ConditionCheck is one condition's result and what it rests on.
type ConditionCheck struct {
	Condition string
	Result    string
	Basis     string
}

// ReleaseCheck is a check of the four conditions on the document's version then valid.
type ReleaseCheck struct {
	No         int
	Version    int
	Conditions []ConditionCheck
	By         string
	At         time.Time
	EnteredAt  time.Time
}

// Clear reports whether every condition passed, or is not enabled.
func (c ReleaseCheck) Clear() bool {
	return !slices.ContainsFunc(c.Conditions, func(x ConditionCheck) bool { return x.Result != ResultPassed && x.Result != ResultNotEnabled })
}

// Problems names the conditions that do not pass, with their basis.
func (c ReleaseCheck) Problems() []string {
	var out []string
	for _, x := range c.Conditions {
		if x.Result != ResultPassed && x.Result != ResultNotEnabled {
			out = append(out, fmt.Sprintf("%s %s: %s", x.Condition, x.Result, x.Basis))
		}
	}
	return out
}

// ReleaseCreditOverride is the release of the credit condition while FIN has no decision, by an actor allowed to (OD-3).
type ReleaseCreditOverride struct {
	No        int
	Reason    string
	By        string
	At        time.Time
	EnteredAt time.Time
}

// ReleaseRevocation is an authorization's revocation; Late when the agent had reported the release.
type ReleaseRevocation struct {
	Reason    string
	Late      bool
	By        string
	At        time.Time
	EnteredAt time.Time
}

// ReleaseAuthorization is the authorization of the whole consignment to a destination agent, on a check.
type ReleaseAuthorization struct {
	No           int
	CheckNo      int
	AgentPartyID string
	ReleaseTo    string
	ValidUntil   time.Time // zero: none
	By           string
	At           time.Time
	EnteredAt    time.Time
	Revocation   *ReleaseRevocation
}

// InForce reports whether the authorization holds at a time: given by then, not revoked, before its cut-off (the
// review of V2.154, H2).
func (a ReleaseAuthorization) InForce(at time.Time) bool {
	return a.Revocation == nil && !at.Before(a.At) && (a.ValidUntil.IsZero() || at.Before(a.ValidUntil))
}

// SendingOutcome is what became of a sending.
type SendingOutcome struct {
	No        int
	Outcome   string
	Reference string
	By        string
	At        time.Time
	EnteredAt time.Time
}

// ReleaseSending is the instruction or the revocation notice sent to the destination agent, as DOC's dispatches are:
// its recipient, channel, template and PDF digest; PREPARED until its outcome (SENT and FAILED final; UNKNOWN followed
// by SENT or FAILED). It names organizations only, no person's contact.
type ReleaseSending struct {
	No               int
	Kind             string
	AuthorizationNo  int
	RecipientPartyID string
	Channel          string
	Template         string
	PDFSHA256        string
	Status           string
	Outcomes         []SendingOutcome
	By               string
	At               time.Time
	EnteredAt        time.Time
}

// AgentReport is the agent's report recorded with its evidence: the cargo released (to whom, when), or an original bill
// surrendered at destination.
type AgentReport struct {
	No              int
	Kind            string
	AuthorizationNo int
	OriginalSerial  int
	DeliveredTo     string
	ReportedAt      time.Time
	EvidenceRef     string
	EvidenceSHA256  string
	By              string
	At              time.Time
	EnteredAt       time.Time
}

// ReleaseFacts is the house document a case is opened for, as DOC holds it.
type ReleaseFacts struct {
	DocumentID    DocumentID
	Kind          Kind
	ShipmentID    string
	LegalEntityID string
	ReleaseType   string
	OriginalCount int
}

// ReleaseCaseState is a stored release case.
type ReleaseCaseState struct {
	TenantID       TenantID
	CaseID         string
	DocumentID     DocumentID
	Kind           Kind
	ShipmentID     string
	LegalEntityID  string
	ReleaseType    string
	OriginalCount  int
	Status         string
	CloseReason    string
	ClosedBy       string
	ClosedAt       time.Time
	OpenedBy       string
	OpenedAt       time.Time
	EnteredAt      time.Time
	Checks         []ReleaseCheck
	Overrides      []ReleaseCreditOverride
	Authorizations []ReleaseAuthorization
	Sendings       []ReleaseSending
	Reports        []AgentReport
}

// ReleaseCase is the aggregate (CargoReleaseCase).
type ReleaseCase struct {
	state ReleaseCaseState
	// what was stored when loaded: the store writes what follows
	stored     releaseStored
	revoked    []int // authorizations revoked since loaded
	sendStatus []int // stored sendings whose status changed
	pending    []Event
}

type releaseStored struct {
	checks, overrides, authorizations, sendings, reports int
	outcomes                                             map[int]int
	closed                                               bool
}

// ReleaseChanged tells the store what to write: the records added and the statuses changed.
type ReleaseChanged struct {
	Checks         []ReleaseCheck
	Overrides      []ReleaseCreditOverride
	Authorizations []ReleaseAuthorization
	Revoked        []ReleaseAuthorization // stored, revoked since
	Sendings       []ReleaseSending
	SendingStatus  []ReleaseSending // stored, whose status changed
	Outcomes       map[int][]SendingOutcome
	Reports        []AgentReport
	Closed         bool
}

func (r *ReleaseCase) record(kind string, at time.Time, no int) {
	st := r.state
	r.pending = append(r.pending, Event{Type: kind, At: at.UTC(), TenantID: st.TenantID, DocumentID: st.CaseID, Kind: string(st.Kind), Version: no,
		ShipmentID: st.ShipmentID, DocumentRef: string(st.DocumentID)})
}

func (r *ReleaseCase) lastAt() time.Time {
	st := r.state
	last := st.OpenedAt
	for _, c := range st.Checks {
		last = later(last, c.At)
	}
	for _, o := range st.Overrides {
		last = later(last, o.At)
	}
	for _, a := range st.Authorizations {
		last = later(last, a.At)
		if a.Revocation != nil {
			last = later(last, a.Revocation.At)
		}
	}
	for _, s := range st.Sendings {
		last = later(last, s.At)
		for _, o := range s.Outcomes {
			last = later(last, o.At)
		}
	}
	for _, p := range st.Reports {
		last = later(last, p.At)
	}
	return last
}

func (r *ReleaseCase) acting(by string, at, entered time.Time) error {
	switch {
	case r.state.Status == ReleaseCaseClosed:
		return ErrReleaseClosed
	case blank(by) || by != strings.TrimSpace(by) || at.IsZero() || entered.IsZero():
		return fmt.Errorf("%w: who and when", ErrInvalidRelease)
	case at.Before(r.lastAt()):
		return fmt.Errorf("%w: dated before the case's last record, %s", ErrInvalidRelease, r.lastAt().Format(time.RFC3339))
	}
	return nil
}

func validCheck(c ReleaseCheck) error {
	if len(c.Conditions) != len(ReleaseConditions) || c.Version < 1 {
		return fmt.Errorf("%w: a check records the four conditions on a version", ErrInvalidRelease)
	}
	for i, x := range c.Conditions {
		switch {
		case x.Condition != ReleaseConditions[i]:
			return fmt.Errorf("%w: condition %d is %s, not %s", ErrInvalidRelease, i+1, ReleaseConditions[i], x.Condition)
		case !slices.Contains([]string{ResultPassed, ResultFailed, ResultUnknown, ResultNotEnabled}, x.Result):
			return fmt.Errorf("%w: result %q", ErrInvalidRelease, x.Result)
		case !text(x.Basis):
			return fmt.Errorf("%w: %s states its basis", ErrInvalidRelease, x.Condition)
		}
	}
	return nil
}

func (r *ReleaseCase) addCheck(c ReleaseCheck, by string, at, entered time.Time) (ReleaseCheck, error) {
	if err := validCheck(c); err != nil {
		return ReleaseCheck{}, err
	}
	c.No, c.By, c.At, c.EnteredAt = len(r.state.Checks)+1, by, at.UTC(), entered.UTC()
	c.Conditions = slices.Clone(c.Conditions)
	r.state.Checks = append(r.state.Checks, c)
	r.record(eventReleaseChecked, at, c.No)
	return c, nil
}

// OpenReleaseCase opens a house document's release case with its first check. The document is issued (its originals
// surrendered at origin, or not); the caller holds that it has no other open case.
func OpenReleaseCase(tenant TenantID, id string, f ReleaseFacts, check ReleaseCheck, by string, at, entered time.Time) (*ReleaseCase, error) {
	switch {
	case tenant == "" || !releaseID.MatchString(id) || f.DocumentID == "" || !f.Kind.House() || blank(f.ShipmentID) || blank(f.LegalEntityID):
		return nil, fmt.Errorf("%w: tenant, id (1 to 64 letters, digits and . _ : -), a house document, its shipment and legal entity", ErrInvalidRelease)
	case !slices.Contains([]string{ReleaseConsigneeNamed, ReleaseExpress, ReleaseOriginals, ReleaseSeaWaybill}, f.ReleaseType):
		return nil, fmt.Errorf("%w: release type %q", ErrInvalidRelease, f.ReleaseType)
	case f.ReleaseType == ReleaseOriginals && (f.OriginalCount < 1 || f.OriginalCount > 9):
		return nil, fmt.Errorf("%w: a document issued as originals has 1 to 9", ErrInvalidRelease)
	case blank(by) || at.IsZero() || entered.IsZero():
		return nil, fmt.Errorf("%w: who and when", ErrInvalidRelease)
	}
	r := &ReleaseCase{state: ReleaseCaseState{TenantID: tenant, CaseID: id, DocumentID: f.DocumentID, Kind: f.Kind, ShipmentID: f.ShipmentID,
		LegalEntityID: f.LegalEntityID, ReleaseType: f.ReleaseType, OriginalCount: f.OriginalCount, Status: ReleaseCaseOpen, OpenedBy: by,
		OpenedAt: at.UTC(), EnteredAt: entered.UTC()}, stored: releaseStored{outcomes: map[int]int{}}}
	r.record(eventReleaseOpened, at, 0)
	if _, err := r.addCheck(check, by, at, entered); err != nil {
		return nil, err
	}
	return r, nil
}

// RestoreReleaseCase assembles a stored release case.
func RestoreReleaseCase(s ReleaseCaseState) (*ReleaseCase, error) {
	if s.CaseID == "" || len(s.Checks) == 0 {
		return nil, fmt.Errorf("%w: case %q without its first check", ErrInvalidRelease, s.CaseID)
	}
	s.Checks, s.Overrides, s.Authorizations = slices.Clone(s.Checks), slices.Clone(s.Overrides), slices.Clone(s.Authorizations)
	s.Sendings, s.Reports = slices.Clone(s.Sendings), slices.Clone(s.Reports)
	r := &ReleaseCase{state: s, stored: releaseStored{checks: len(s.Checks), overrides: len(s.Overrides), authorizations: len(s.Authorizations),
		sendings: len(s.Sendings), reports: len(s.Reports), outcomes: map[int]int{}, closed: s.Status == ReleaseCaseClosed}}
	for i := range s.Sendings {
		r.state.Sendings[i].Outcomes = slices.Clone(s.Sendings[i].Outcomes)
		r.stored.outcomes[s.Sendings[i].No] = len(s.Sendings[i].Outcomes)
	}
	return r, nil
}

// State returns a copy of the case.
func (r *ReleaseCase) State() ReleaseCaseState {
	s := r.state
	s.Checks, s.Overrides, s.Authorizations = slices.Clone(s.Checks), slices.Clone(s.Overrides), slices.Clone(s.Authorizations)
	s.Sendings, s.Reports = slices.Clone(s.Sendings), slices.Clone(s.Reports)
	return s
}

// Latest is the latest check.
func (r *ReleaseCase) Latest() ReleaseCheck { return r.state.Checks[len(r.state.Checks)-1] }

// lastAuthorization is the latest authorization, if any.
func (r *ReleaseCase) lastAuthorization() (*ReleaseAuthorization, bool) {
	if len(r.state.Authorizations) == 0 {
		return nil, false
	}
	return &r.state.Authorizations[len(r.state.Authorizations)-1], true
}

// InForce answers the authorization in force at a time.
func (r *ReleaseCase) InForce(at time.Time) (ReleaseAuthorization, bool) {
	if a, ok := r.lastAuthorization(); ok && a.InForce(at) && r.state.Status == ReleaseCaseOpen {
		return *a, true
	}
	return ReleaseAuthorization{}, false
}

// Used reports whether the agent reported the release under an authorization: it is spent (二十二 1).
func (r *ReleaseCase) Used(no int) bool {
	return slices.ContainsFunc(r.state.Reports, func(p AgentReport) bool { return p.Kind == ReportReleased && p.AuthorizationNo == no })
}

// Live answers the authorization in force at a time that the agent has not used yet: the one the review watches.
func (r *ReleaseCase) Live(at time.Time) (ReleaseAuthorization, bool) {
	if a, ok := r.InForce(at); ok && !r.Used(a.No) {
		return a, true
	}
	return ReleaseAuthorization{}, false
}

// LateRevocation reports whether an authorization's revocation came after the agent's release: recorded so when it was
// revoked, or a release reported since that the agent made before it (the review of V2.154, M4).
func (r *ReleaseCase) LateRevocation(a ReleaseAuthorization) bool {
	if a.Revocation == nil {
		return false
	}
	return a.Revocation.Late || slices.ContainsFunc(r.state.Reports, func(p AgentReport) bool {
		return p.Kind == ReportReleased && p.AuthorizationNo == a.No && !p.ReportedAt.After(a.Revocation.At)
	})
}

// CreditOverridden answers the latest credit override, if any.
func (r *ReleaseCase) CreditOverridden() (ReleaseCreditOverride, bool) {
	if len(r.state.Overrides) == 0 {
		return ReleaseCreditOverride{}, false
	}
	return r.state.Overrides[len(r.state.Overrides)-1], true
}

// SurrenderedAtDestination is the serials of originals the agent reported surrendered at destination.
func (r *ReleaseCase) SurrenderedAtDestination() []int {
	var out []int
	for _, p := range r.state.Reports {
		if p.Kind == ReportOriginalSurrendered {
			out = append(out, p.OriginalSerial)
		}
	}
	return out
}

// Phase is where the case stands at a time: closed; authorized (or its conditions changed since, by a later check that
// does not pass); revoked or expired until a later check; else ready or blocked by the latest check.
func (r *ReleaseCase) Phase(at time.Time) string {
	if r.state.Status == ReleaseCaseClosed {
		return PhaseClosed
	}
	latest := r.Latest()
	if a, ok := r.lastAuthorization(); ok {
		switch {
		case a.InForce(at) && !r.Used(a.No) && latest.No > a.CheckNo && !latest.Clear():
			return PhaseConditionsChanged
		case a.InForce(at):
			return PhaseAuthorized
		case a.Revocation != nil && !latest.At.After(a.Revocation.At):
			return PhaseRevoked
		case a.Revocation == nil && !latest.At.After(a.ValidUntil):
			return PhaseExpired
		}
	}
	if latest.Clear() {
		return PhaseReady
	}
	return PhaseBlocked
}

// Check records a check: a new one by a person (after a revocation or an expiry, to authorize again), or the worker's
// review of an authorization in force, which shows its conditions changed when it does not pass (十九 2).
func (r *ReleaseCase) Check(c ReleaseCheck, by string, at, entered time.Time) error {
	if err := r.acting(by, at, entered); err != nil {
		return err
	}
	_, err := r.addCheck(c, by, at, entered)
	return err
}

// OverrideCredit records the credit condition released while FIN has no decision, with its reason (the caller holds the
// actor's permission, OD-3); later checks count it.
func (r *ReleaseCase) OverrideCredit(reason, by string, at, entered time.Time) error {
	if err := r.acting(by, at, entered); err != nil {
		return err
	}
	if !text(reason) {
		return fmt.Errorf("%w: a credit override states its reason", ErrInvalidRelease)
	}
	no := len(r.state.Overrides) + 1
	r.state.Overrides = append(r.state.Overrides, ReleaseCreditOverride{No: no, Reason: strings.TrimSpace(reason), By: by, At: at.UTC(), EnteredAt: entered.UTC()})
	r.record(eventReleaseOverride, at, no)
	return nil
}

func validSending(s ReleaseSending) error {
	switch {
	case blank(s.RecipientPartyID) || !validChannel(s.Channel) || blank(s.Template) || !hexDigest.MatchString(s.PDFSHA256):
		return fmt.Errorf("%w: a sending names its recipient, channel, template and the PDF's digest", ErrInvalidRelease)
	}
	return nil
}

func (r *ReleaseCase) addSending(kind string, authorization int, s ReleaseSending, by string, at, entered time.Time) error {
	if err := validSending(s); err != nil {
		return err
	}
	s.No, s.Kind, s.AuthorizationNo, s.Status, s.Outcomes = len(r.state.Sendings)+1, kind, authorization, DispatchPrepared, nil
	s.By, s.At, s.EnteredAt = by, at.UTC(), entered.UTC()
	r.state.Sendings = append(r.state.Sendings, s)
	return nil
}

// Authorize records the check made with the authorization and, when it passes and no authorization is in force, the
// whole consignment authorized to the destination agent (whose role the caller checked), released to releaseTo, until
// validUntil if given, with the release instruction prepared for the agent (DDD-031: not a delivery).
func (r *ReleaseCase) Authorize(c ReleaseCheck, agent, releaseTo string, validUntil time.Time, instruction ReleaseSending, by string, at,
	entered time.Time) error {
	if err := r.acting(by, at, entered); err != nil {
		return err
	}
	if _, ok := r.InForce(at); ok {
		return ErrReleaseInForce
	}
	if _, ok := r.InForce(entered); ok { // nor at its entry: a backdated one does not overlap (the recheck of V2.154, N1)
		return ErrReleaseInForce
	}
	switch {
	case blank(agent) || !text(releaseTo):
		return fmt.Errorf("%w: an authorization names the destination agent and to whom it releases", ErrInvalidRelease)
	case !validUntil.IsZero() && (!validUntil.After(at) || !validUntil.After(entered)):
		return fmt.Errorf("%w: the cut-off date is after the authorization and its entry", ErrInvalidRelease)
	case instruction.RecipientPartyID != agent:
		return fmt.Errorf("%w: the instruction goes to the destination agent", ErrInvalidRelease)
	}
	check, err := r.addCheck(c, by, at, entered)
	if err != nil {
		return err
	}
	if !check.Clear() {
		return fmt.Errorf("%w: %s", ErrReleaseBlocked, strings.Join(check.Problems(), "; "))
	}
	no := len(r.state.Authorizations) + 1
	r.state.Authorizations = append(r.state.Authorizations, ReleaseAuthorization{No: no, CheckNo: check.No, AgentPartyID: agent,
		ReleaseTo: strings.TrimSpace(releaseTo), ValidUntil: validUntil.UTC(), By: by, At: at.UTC(), EnteredAt: entered.UTC()})
	if err = r.addSending(SendingInstruction, no, instruction, by, at, entered); err != nil {
		return err
	}
	r.record(eventReleaseAuthorized, at, no)
	return nil
}

// Revoke revokes the authorization in force with its reason, the notice prepared for the agent; late when the agent
// reported the release since the authorization (DDD-032: recorded, nothing undone).
func (r *ReleaseCase) Revoke(reason string, notice ReleaseSending, by string, at, entered time.Time) error {
	if err := r.acting(by, at, entered); err != nil {
		return err
	}
	a, ok := r.lastAuthorization()
	if !ok || !a.InForce(at) {
		return ErrNoReleaseActive
	}
	if !text(reason) {
		return fmt.Errorf("%w: a revocation states its reason", ErrInvalidRelease)
	}
	if notice.RecipientPartyID != a.AgentPartyID {
		return fmt.Errorf("%w: the notice goes to the authorization's agent", ErrInvalidRelease)
	}
	late := slices.ContainsFunc(r.state.Reports, func(p AgentReport) bool { return p.Kind == ReportReleased && p.AuthorizationNo == a.No })
	a.Revocation = &ReleaseRevocation{Reason: strings.TrimSpace(reason), Late: late, By: by, At: at.UTC(), EnteredAt: entered.UTC()}
	if a.No <= r.stored.authorizations {
		r.revoked = append(r.revoked, a.No)
	}
	if err := r.addSending(SendingRevocation, a.No, notice, by, at, entered); err != nil {
		return err
	}
	r.record(eventReleaseRevoked, at, a.No)
	return nil
}

// RecordSendingOutcome records what became of a sending: SENT, FAILED or UNKNOWN; UNKNOWN is followed by SENT or
// FAILED; nothing follows SENT or FAILED.
func (r *ReleaseCase) RecordSendingOutcome(no int, outcome, reference, by string, at, entered time.Time) error {
	if err := r.acting(by, at, entered); err != nil && !errors.Is(err, ErrReleaseClosed) {
		return err
	}
	i := slices.IndexFunc(r.state.Sendings, func(s ReleaseSending) bool { return s.No == no })
	if i < 0 {
		return fmt.Errorf("%w: no sending %d", ErrInvalidRelease, no)
	}
	s := &r.state.Sendings[i]
	next := map[string][]string{DispatchPrepared: {DispatchSent, DispatchFailed, DispatchUnknown}, DispatchUnknown: {DispatchSent, DispatchFailed}}
	switch {
	case !slices.Contains(next[s.Status], outcome):
		return fmt.Errorf("%w: sending %d is %s and does not become %s", ErrInvalidTransition, no, s.Status, outcome)
	case outcome == DispatchSent && blank(reference):
		return fmt.Errorf("%w: a sending recorded SENT names the channel's reference", ErrInvalidRelease)
	case blank(by) || at.IsZero() || entered.IsZero() || at.Before(s.At):
		return fmt.Errorf("%w: who and when, not before the sending was prepared", ErrInvalidRelease)
	}
	s.Outcomes = append(s.Outcomes, SendingOutcome{No: len(s.Outcomes) + 1, Outcome: outcome, Reference: strings.TrimSpace(reference), By: by,
		At: at.UTC(), EnteredAt: entered.UTC()})
	s.Status = outcome
	if i < r.stored.sendings && !slices.Contains(r.sendStatus, i) {
		r.sendStatus = append(r.sendStatus, i)
	}
	r.record(eventReleaseSending, at, no)
	return nil
}

// RecordReport records the agent's report with its evidence: the cargo released, under the latest authorization; or an
// original bill of a document issued as originals surrendered at destination, once per serial.
func (r *ReleaseCase) RecordReport(p AgentReport, by string, at, entered time.Time) error {
	if err := r.acting(by, at, entered); err != nil {
		return err
	}
	switch {
	case blank(p.EvidenceRef) || utf8.RuneCountInString(p.EvidenceRef) > 200 || !hexDigest.MatchString(p.EvidenceSHA256) || p.ReportedAt.IsZero():
		return fmt.Errorf("%w: a report names the agent's time, its evidence and the evidence's digest", ErrInvalidRelease)
	case p.ReportedAt.After(at):
		return fmt.Errorf("%w: the agent's time is not after the report was recorded", ErrInvalidRelease)
	}
	p.OriginalSerial = max(p.OriginalSerial, 0)
	switch p.Kind {
	case ReportReleased:
		// under the authorization named, else the latest: a release the agent made under an earlier one is recorded under
		// it (the review of V2.154, M4)
		a, ok := r.lastAuthorization()
		if p.AuthorizationNo > 0 {
			ok = p.AuthorizationNo <= len(r.state.Authorizations)
			if ok {
				a = &r.state.Authorizations[p.AuthorizationNo-1]
			}
		}
		if !ok || !text(p.DeliveredTo) || p.ReportedAt.Before(a.At) {
			return fmt.Errorf("%w: a release reported is under an authorization of the case, not before it, and names to whom", ErrInvalidRelease)
		}
		if slices.ContainsFunc(r.state.Reports, func(x AgentReport) bool { return x.Kind == ReportReleased && x.AuthorizationNo == a.No }) {
			return fmt.Errorf("%w: the release under authorization %d was reported already", ErrInvalidRelease, a.No)
		}
		p.AuthorizationNo, p.OriginalSerial = a.No, 0
	case ReportOriginalSurrendered:
		switch {
		case r.state.ReleaseType != ReleaseOriginals || p.OriginalSerial < 1 || p.OriginalSerial > r.state.OriginalCount:
			return fmt.Errorf("%w: an original surrendered is one of the document's originals", ErrInvalidRelease)
		case slices.Contains(r.SurrenderedAtDestination(), p.OriginalSerial):
			return fmt.Errorf("%w: original %d was reported surrendered already", ErrInvalidRelease, p.OriginalSerial)
		}
		p.DeliveredTo, p.AuthorizationNo = "", 0
	default:
		return fmt.Errorf("%w: report kind %q", ErrInvalidRelease, p.Kind)
	}
	p.No, p.DeliveredTo, p.EvidenceRef = len(r.state.Reports)+1, strings.TrimSpace(p.DeliveredTo), strings.TrimSpace(p.EvidenceRef)
	p.ReportedAt, p.By, p.At, p.EnteredAt = p.ReportedAt.UTC(), by, at.UTC(), entered.UTC()
	r.state.Reports = append(r.state.Reports, p)
	r.record(eventReleaseReported, at, p.No)
	return nil
}

// Close closes the case with its reason, while no authorization is in force but one the agent used (二十二 1).
func (r *ReleaseCase) Close(reason, by string, at, entered time.Time) error {
	if err := r.acting(by, at, entered); err != nil {
		return err
	}
	if _, ok := r.Live(at); ok {
		return ErrReleaseInForce
	}
	if _, ok := r.Live(entered); ok {
		return ErrReleaseInForce
	}
	if !text(reason) {
		return fmt.Errorf("%w: a closing states its reason", ErrInvalidRelease)
	}
	r.state.Status, r.state.CloseReason, r.state.ClosedBy, r.state.ClosedAt = ReleaseCaseClosed, strings.TrimSpace(reason), by, at.UTC()
	r.record(eventReleaseClosed, at, 0)
	return nil
}

// Changed tells the store what to write.
func (r *ReleaseCase) Changed() ReleaseChanged {
	s, st := r.stored, r.state
	out := ReleaseChanged{Checks: slices.Clone(st.Checks[s.checks:]), Overrides: slices.Clone(st.Overrides[s.overrides:]),
		Authorizations: slices.Clone(st.Authorizations[s.authorizations:]), Sendings: slices.Clone(st.Sendings[s.sendings:]),
		Reports: slices.Clone(st.Reports[s.reports:]), Outcomes: map[int][]SendingOutcome{}, Closed: st.Status == ReleaseCaseClosed && !s.closed}
	for _, no := range r.revoked {
		out.Revoked = append(out.Revoked, st.Authorizations[no-1])
	}
	for _, i := range r.sendStatus {
		out.SendingStatus = append(out.SendingStatus, st.Sendings[i])
	}
	for i, x := range st.Sendings {
		n := 0
		if i < s.sendings {
			n = s.outcomes[x.No]
		}
		if len(x.Outcomes) > n {
			out.Outcomes[x.No] = slices.Clone(x.Outcomes[n:])
		}
	}
	return out
}

// Pending answers the events since loaded; Acknowledge after the transaction committed.
func (r *ReleaseCase) Pending() []Event { return slices.Clone(r.pending) }
func (r *ReleaseCase) Acknowledge()     { r.pending = nil }
