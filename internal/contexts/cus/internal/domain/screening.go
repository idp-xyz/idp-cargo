package domain

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// CUS V2.155, screening (验收标准_阶段7_报关与舱单.md 六 "V2.153：筛查", 三 6, 二十一; the owner's thirty-third decision 7
// and 8, thirty-fifth 3 and 4). A tenant's lists, each in versions imported by a compliance person and made active by
// another; a case for each trading party and for each address an order overrides, screened against the active
// versions; matches HIGH (the normalized name, an alias or an identifier equal), MEDIUM (equal once company suffixes
// and punctuation are removed) or LOW (a word or four Chinese characters in common); a MEDIUM or HIGH match of a Chinese
// list holds the subject, a foreign list's or a LOW one only hints. A compliance person releases a hold (not the
// order's operator; a HIGH match also needs another compliance person's review) or confirms the hit, recording its
// report to the authorities or why none is needed. Versions, runs, matches and decisions are immutable.

var (
	ErrInvalidScreening = errors.New("cus: invalid screening")
	ErrNotHeld          = errors.New("cus: CUS_NOT_HELD: the subject's latest screening does not hold it, or it is decided")
	ErrSameCompliance   = errors.New("cus: CUS_SECOND_COMPLIANCE: a HIGH match's release is reviewed by another compliance person")
	ErrOwnOperator      = errors.New("cus: CUS_OPERATOR_RELEASE: the order's own operator does not release its screening")
)

// ListKind is the kind of a list: a Chinese list holds, a foreign one only hints (三 6).
type ListKind string

const (
	ListCNExportControl      ListKind = "CN_EXPORT_CONTROL"       // 出口管制管控名单
	ListCNExportControlWatch ListKind = "CN_EXPORT_CONTROL_WATCH" // 出口管制关注名单
	ListCNUnreliableEntity   ListKind = "CN_UNRELIABLE_ENTITY"    // 不可靠实体清单
	ListCNCountermeasure     ListKind = "CN_COUNTERMEASURE"       // 反制清单
	ListUS                   ListKind = "US_LIST"
	ListEU                   ListKind = "EU_LIST"
)

// ListKinds are the kinds known.
var ListKinds = []ListKind{ListCNExportControl, ListCNExportControlWatch, ListCNUnreliableEntity, ListCNCountermeasure, ListUS, ListEU}

// Holds reports whether a match of the kind's list may hold a subject.
func (k ListKind) Holds() bool { return strings.HasPrefix(string(k), "CN_") }

// Statuses of a list version, levels and outcomes of a screening, kinds of subject and of decision.
const (
	ListImported   = "IMPORTED"
	ListActive     = "ACTIVE"
	ListSuperseded = "SUPERSEDED"

	MatchHigh   = "HIGH"
	MatchMedium = "MEDIUM"
	MatchLow    = "LOW"

	OutcomeClear = "CLEAR"
	OutcomeHint  = "HINT"
	OutcomeHeld  = "HELD"

	SubjectParty        = "PARTY"
	SubjectOrderAddress = "ORDER_ADDRESS"

	DecisionRelease = "RELEASE"
	DecisionReview  = "REVIEW"
	DecisionConfirm = "CONFIRM"

	ReportMade        = "REPORTED"
	ReportNotRequired = "NOT_REQUIRED"

	// a case's status
	ScreeningClear         = "CLEAR"
	ScreeningHint          = "HINT"
	ScreeningHeld          = "HELD"
	ScreeningPendingReview = "PENDING_REVIEW"
	ScreeningReleased      = "RELEASED"
	ScreeningConfirmed     = "CONFIRMED_HIT"
)

const (
	EventListImported      = "ScreeningListVersionImported.v1"
	EventListVerified      = "ScreeningListVersionVerified.v1"
	EventScreened          = "PartyScreened.v1"
	EventScreeningDecided  = "ScreeningDecided.v1"
	maxScreeningText       = 500
	maxEntries             = 20000
	screeningIdentifierLen = 64
)

var listID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,63}$`)

// ListEntry is an entry of a list version, as the list states it.
type ListEntry struct {
	No          int
	Name        string
	Aliases     []string
	Identifiers []string
	Country     string
	Raw         string
}

// ListVersion is a version of a list: where it came from, its entries; IMPORTED until another compliance person
// verifies it, ACTIVE until the next is, then SUPERSEDED.
type ListVersion struct {
	No          int
	SourceURL   string
	RetrievedAt time.Time
	SHA256      string
	Entries     []ListEntry
	Status      string
	ImportedBy  string
	ImportedAt  time.Time
	EnteredAt   time.Time
	VerifiedBy  string
	VerifiedAt  time.Time
}

// ScreeningListState is a stored list.
type ScreeningListState struct {
	TenantID  string
	ListID    string
	Kind      ListKind
	Title     string
	CreatedBy string
	CreatedAt time.Time
	Versions  []ListVersion
}

// ScreeningList is a tenant's list.
type ScreeningList struct {
	state          ScreeningListState
	storedVersions int
	changed        []int // stored versions whose status changed
	pending        []Event
}

// NewScreeningList starts a list of a kind.
func NewScreeningList(tenant, id string, kind ListKind, title, by string, at time.Time) (*ScreeningList, error) {
	if blank(tenant) || !listID.MatchString(id) || !slices.Contains(ListKinds, kind) || blank(title) || utf8.RuneCountInString(title) > 200 ||
		blank(by) || at.IsZero() {
		return nil, fmt.Errorf("%w: a list names its tenant, id, kind and title", ErrInvalidScreening)
	}
	return &ScreeningList{state: ScreeningListState{TenantID: tenant, ListID: id, Kind: kind, Title: strings.TrimSpace(title), CreatedBy: by,
		CreatedAt: at.UTC()}}, nil
}

// RestoreScreeningList assembles a stored list.
func RestoreScreeningList(s ScreeningListState) *ScreeningList {
	s.Versions = slices.Clone(s.Versions)
	return &ScreeningList{state: s, storedVersions: len(s.Versions)}
}

func (l *ScreeningList) State() ScreeningListState {
	s := l.state
	s.Versions = slices.Clone(s.Versions)
	return s
}

func (l *ScreeningList) event(kind string, at time.Time, version int) {
	l.pending = append(l.pending, Event{Type: kind, At: at.UTC(), TenantID: l.state.TenantID, Version: version, ScreeningListID: l.state.ListID})
}

// Active answers the version in force.
func (l *ScreeningList) Active() (ListVersion, bool) {
	for _, v := range l.state.Versions {
		if v.Status == ListActive {
			return v, true
		}
	}
	return ListVersion{}, false
}

// Import records a version as imported, with its source and entries; one imported version waits at a time.
func (l *ScreeningList) Import(v ListVersion, by string, at, entered time.Time) error {
	switch {
	case slices.ContainsFunc(l.state.Versions, func(x ListVersion) bool { return x.Status == ListImported }):
		return fmt.Errorf("%w: a version of list %s waits for its verification", ErrInvalidScreening, l.state.ListID)
	case !strings.HasPrefix(v.SourceURL, "http://") && !strings.HasPrefix(v.SourceURL, "https://") || utf8.RuneCountInString(v.SourceURL) > 500:
		return fmt.Errorf("%w: a version names the address it was taken from", ErrInvalidScreening)
	case v.RetrievedAt.IsZero() || v.RetrievedAt.After(at) || !digest.MatchString(v.SHA256):
		return fmt.Errorf("%w: when it was taken (not after its import) and the file's digest", ErrInvalidScreening)
	case len(v.Entries) == 0 || len(v.Entries) > maxEntries:
		return fmt.Errorf("%w: 1 to %d entries", ErrInvalidScreening, maxEntries)
	case blank(by) || at.IsZero() || entered.IsZero():
		return fmt.Errorf("%w: who imported it, and when", ErrInvalidScreening)
	}
	for i := range v.Entries {
		e := &v.Entries[i]
		e.No, e.Name, e.Country = i+1, strings.TrimSpace(e.Name), strings.ToUpper(strings.TrimSpace(e.Country))
		if e.Name == "" || utf8.RuneCountInString(e.Name) > maxScreeningText || utf8.RuneCountInString(e.Raw) > 4000 || len(e.Aliases) > 50 ||
			len(e.Identifiers) > 50 {
			return fmt.Errorf("%w: entry %d: its name (1 to %d characters), its text, at most 50 aliases and identifiers", ErrInvalidScreening, i+1,
				maxScreeningText)
		}
		for _, a := range e.Aliases {
			if blank(a) || utf8.RuneCountInString(a) > maxScreeningText {
				return fmt.Errorf("%w: entry %d: an alias", ErrInvalidScreening, i+1)
			}
		}
		for _, id := range e.Identifiers {
			if blank(id) || utf8.RuneCountInString(id) > screeningIdentifierLen {
				return fmt.Errorf("%w: entry %d: an identifier", ErrInvalidScreening, i+1)
			}
		}
	}
	v.No, v.Status, v.ImportedBy, v.ImportedAt, v.EnteredAt = len(l.state.Versions)+1, ListImported, by, at.UTC(), entered.UTC()
	v.RetrievedAt, v.VerifiedBy, v.VerifiedAt = v.RetrievedAt.UTC(), "", time.Time{}
	l.state.Versions = append(l.state.Versions, v)
	l.event(EventListImported, at, v.No)
	return nil
}

// Verify makes the imported version active, by another compliance person than who imported it; the one active before
// is superseded.
func (l *ScreeningList) Verify(no int, by string, at time.Time) error {
	i := slices.IndexFunc(l.state.Versions, func(x ListVersion) bool { return x.No == no })
	switch {
	case i < 0 || l.state.Versions[i].Status != ListImported:
		return fmt.Errorf("%w: version %d of list %s is not waiting for its verification", ErrInvalidScreening, no, l.state.ListID)
	case blank(by) || at.IsZero() || at.Before(l.state.Versions[i].ImportedAt):
		return fmt.Errorf("%w: who verified it, not before its import", ErrInvalidScreening)
	case strings.TrimSpace(by) == l.state.Versions[i].ImportedBy:
		return ErrSecondPerson
	}
	for j := range l.state.Versions {
		if l.state.Versions[j].Status == ListActive {
			l.state.Versions[j].Status = ListSuperseded
			l.mark(j)
		}
	}
	l.state.Versions[i].Status, l.state.Versions[i].VerifiedBy, l.state.Versions[i].VerifiedAt = ListActive, strings.TrimSpace(by), at.UTC()
	l.mark(i)
	l.event(EventListVerified, at, no)
	return nil
}

func (l *ScreeningList) mark(i int) {
	if i < l.storedVersions && !slices.Contains(l.changed, i) {
		l.changed = append(l.changed, i)
	}
}

// ListChanged tells the store what to write: the versions added, and the stored ones whose status changed.
type ListChanged struct {
	Added   []ListVersion
	Changed []ListVersion
}

func (l *ScreeningList) Changed() ListChanged {
	out := ListChanged{Added: slices.Clone(l.state.Versions[l.storedVersions:])}
	for _, i := range l.changed {
		out.Changed = append(out.Changed, l.state.Versions[i])
	}
	return out
}

func (l *ScreeningList) Events() []Event { return slices.Clone(l.pending) }

// The matching (二十一 4).

var suffixes = []string{"股份有限公司", "有限责任公司", "有限公司", "集团", "公司", "LIMITED", "LTD", "COMPANY", "CO", "INCORPORATED", "INC", "CORPORATION",
	"CORP", "GMBH", "AG", "LLC", "PLC", "SA", "SRL", "BV", "NV", "PTE", "PVT", "KK", "SAS", "SPA", "OY", "AB"}

// NormalizeName folds a name for matching: full-width to half-width, upper case, spaces collapsed.
func NormalizeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\u3000':
			r = ' '
		case r >= '\uff01' && r <= '\uff5e':
			r -= 0xfee0
		}
		b.WriteRune(unicode.ToUpper(r))
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// strippedName removes the company suffixes and the punctuation and spaces of a normalized name.
func strippedName(s string) string {
	words := strings.FieldsFunc(NormalizeName(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	for len(words) > 0 && slices.Contains(suffixes, words[len(words)-1]) {
		words = words[:len(words)-1]
	}
	joined := strings.Join(words, "")
	for changed := true; changed; {
		changed = false
		for _, x := range suffixes {
			if utf8.RuneCountInString(x) > 1 && strings.HasSuffix(joined, x) && !isLatin(x) {
				joined, changed = strings.TrimSuffix(joined, x), true
			}
		}
	}
	return joined
}

func isLatin(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return r > unicode.MaxASCII })
}

// commonWord reports whether two names share a Latin word of three letters or more (not a suffix) or four Chinese
// characters in a row.
func commonWord(a, b string) bool {
	wa := strings.FieldsFunc(NormalizeName(a), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	wb := strings.FieldsFunc(NormalizeName(b), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	for _, x := range wa {
		if isLatin(x) && len(x) >= 3 && !slices.Contains(suffixes, x) && slices.Contains(wb, x) {
			return true
		}
	}
	ca, cb := []rune(chinese(a)), chinese(b)
	for i := 0; i+4 <= len(ca); i++ {
		if strings.Contains(cb, string(ca[i:i+4])) {
			return true
		}
	}
	return false
}

func chinese(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Han, r) {
			return r
		}
		return -1
	}, s)
}

func normalizedID(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToUpper(r)
		}
		return -1
	}, NormalizeName(s))
}

// MatchEntry matches a subject's names and identifiers against an entry: its level, and what matched; none: false.
func MatchEntry(names, identifiers []string, e ListEntry) (string, string, bool) {
	for _, id := range identifiers {
		for _, x := range e.Identifiers {
			if n := normalizedID(id); n != "" && n == normalizedID(x) {
				return MatchHigh, "identifier", true
			}
		}
	}
	entryNames := append([]string{e.Name}, e.Aliases...)
	level, on := "", ""
	for _, n := range names {
		if blank(n) {
			continue
		}
		for i, x := range entryNames {
			what := "name"
			if i > 0 {
				what = "alias"
			}
			switch {
			case NormalizeName(n) == NormalizeName(x):
				return MatchHigh, what, true
			case level != MatchMedium && strippedName(n) != "" && strippedName(n) == strippedName(x):
				level, on = MatchMedium, what
			case level == "" && commonWord(n, x):
				level, on = MatchLow, what
			}
		}
	}
	return level, on, level != ""
}

// The screening cases.

// ScreeningSubject is what a case screens: a party as ORG holds it, or an address an order overrides.
type ScreeningSubject struct {
	Kind        string
	ID          string
	OrderID     string
	Operator    string // who may not release it: the order's operator
	Name        string
	Aliases     []string
	Identifiers []string
	Country     string
}

// ListRef is a list version a run screened against.
type ListRef struct {
	ListID  string   `json:"list_id"`
	Kind    ListKind `json:"kind"`
	Version int      `json:"version"`
}

// ScreenedMatch is a match of a run.
type ScreenedMatch struct {
	No      int
	ListID  string
	Kind    ListKind
	Version int
	EntryNo int
	Level   string
	Holds   bool
	On      string
}

// key is what a release covers: the list entry and the level.
func (m ScreenedMatch) key() string { return fmt.Sprintf("%s/%d/%s", m.ListID, m.EntryNo, m.Level) }

// ScreeningRun is a screening of the subject as it stood against the active versions.
type ScreeningRun struct {
	No          int
	Reason      string
	Name        string
	Aliases     []string
	Identifiers []string
	Country     string
	Operator    string // an order's address: who entered it
	Lists       []ListRef
	Matches     []ScreenedMatch
	Outcome     string
	By          string
	At          time.Time
	EnteredAt   time.Time
}

// ScreeningDecision is a compliance person's decision on a run.
type ScreeningDecision struct {
	No           int
	RunNo        int
	Kind         string
	Reason       string
	Basis        string
	Report       string // CONFIRM: REPORTED or NOT_REQUIRED
	ReportDetail string // its reference, or why none is needed
	By           string
	At           time.Time
	EnteredAt    time.Time
}

// ScreeningCaseState is a stored case.
type ScreeningCaseState struct {
	TenantID  string
	CaseID    string
	Subject   ScreeningSubject
	Runs      []ScreeningRun
	Decisions []ScreeningDecision
	CreatedAt time.Time
}

// ScreeningCase is a subject's screening case.
type ScreeningCase struct {
	state       ScreeningCaseState
	storedRuns  int
	storedDecis int
	pending     []Event
}

// NewScreeningCase starts the case of a subject.
func NewScreeningCase(tenant, id string, s ScreeningSubject, at time.Time) (*ScreeningCase, error) {
	if blank(tenant) || !listID.MatchString(id) || (s.Kind != SubjectParty && s.Kind != SubjectOrderAddress) || blank(s.ID) || utf8.RuneCountInString(s.ID) > 200 ||
		(s.Kind == SubjectOrderAddress) == blank(s.OrderID) || at.IsZero() {
		return nil, fmt.Errorf("%w: a case names its subject: a party, or an order's address with its order", ErrInvalidScreening)
	}
	return &ScreeningCase{state: ScreeningCaseState{TenantID: tenant, CaseID: id, Subject: s, CreatedAt: at.UTC()}}, nil
}

// RestoreScreeningCase assembles a stored case.
func RestoreScreeningCase(s ScreeningCaseState) *ScreeningCase {
	s.Runs, s.Decisions = slices.Clone(s.Runs), slices.Clone(s.Decisions)
	return &ScreeningCase{state: s, storedRuns: len(s.Runs), storedDecis: len(s.Decisions)}
}

func (c *ScreeningCase) State() ScreeningCaseState {
	s := c.state
	s.Runs, s.Decisions = slices.Clone(s.Runs), slices.Clone(s.Decisions)
	return s
}

func (c *ScreeningCase) event(kind string, at time.Time, no int) {
	c.pending = append(c.pending, Event{Type: kind, At: at.UTC(), TenantID: c.state.TenantID, Version: no, ScreeningCaseID: c.state.CaseID})
}

func (c *ScreeningCase) Events() []Event { return slices.Clone(c.pending) }

// ActiveList is a list's active version, with its entries, a run screens against.
type ActiveList struct {
	ListID  string
	Kind    ListKind
	Version ListVersion
}

func sameStrings(a, b []string) bool { return slices.Equal(a, b) }

// Screen screens the subject as it stands now against the active lists and records the run when the subject or the
// lists changed since the last run (the same run again records nothing). Answers whether a run was recorded.
func (c *ScreeningCase) Screen(s ScreeningSubject, lists []ActiveList, reason, by string, at, entered time.Time) (bool, error) {
	if blank(reason) || blank(by) || at.IsZero() || entered.IsZero() {
		return false, fmt.Errorf("%w: why the subject is screened, who and when", ErrInvalidScreening)
	}
	if s.Kind != c.state.Subject.Kind || s.ID != c.state.Subject.ID {
		return false, fmt.Errorf("%w: case %s screens %s %s", ErrInvalidScreening, c.state.CaseID, c.state.Subject.Kind, c.state.Subject.ID)
	}
	slices.SortFunc(lists, func(a, b ActiveList) int { return strings.Compare(a.ListID, b.ListID) })
	run := ScreeningRun{Reason: clip(strings.TrimSpace(reason), maxScreeningText), Name: strings.TrimSpace(s.Name), Aliases: slices.Clone(s.Aliases),
		Identifiers: slices.Clone(s.Identifiers), Country: strings.ToUpper(strings.TrimSpace(s.Country)), Operator: strings.TrimSpace(s.Operator), Outcome: OutcomeClear,
		By: by, At: at.UTC(), EnteredAt: entered.UTC()}
	names := append([]string{run.Name}, run.Aliases...)
	for _, l := range lists {
		run.Lists = append(run.Lists, ListRef{ListID: l.ListID, Kind: l.Kind, Version: l.Version.No})
		for _, e := range l.Version.Entries {
			level, on, ok := MatchEntry(names, run.Identifiers, e)
			if !ok {
				continue
			}
			m := ScreenedMatch{No: len(run.Matches) + 1, ListID: l.ListID, Kind: l.Kind, Version: l.Version.No, EntryNo: e.No, Level: level, On: on,
				Holds: l.Kind.Holds() && level != MatchLow}
			run.Matches = append(run.Matches, m)
			switch {
			case m.Holds:
				run.Outcome = OutcomeHeld
			case run.Outcome == OutcomeClear:
				run.Outcome = OutcomeHint
			}
		}
	}
	if n := len(c.state.Runs); n > 0 {
		last := c.state.Runs[n-1]
		if last.Name == run.Name && sameStrings(last.Aliases, run.Aliases) && sameStrings(last.Identifiers, run.Identifiers) && last.Country == run.Country &&
			last.Operator == run.Operator && slices.Equal(last.Lists, run.Lists) {
			return false, nil
		}
		if at.Before(last.At) {
			return false, fmt.Errorf("%w: a run is not dated before the last", ErrInvalidScreening)
		}
	}
	c.state.Subject.Name, c.state.Subject.Aliases, c.state.Subject.Identifiers, c.state.Subject.Country = run.Name, run.Aliases, run.Identifiers, run.Country
	c.state.Subject.Operator = run.Operator
	run.No = len(c.state.Runs) + 1
	c.state.Runs = append(c.state.Runs, run)
	c.event(EventScreened, at, run.No)
	return true, nil
}

// Latest is the latest run.
func (c *ScreeningCase) Latest() (ScreeningRun, bool) {
	if len(c.state.Runs) == 0 {
		return ScreeningRun{}, false
	}
	return c.state.Runs[len(c.state.Runs)-1], true
}

func (c *ScreeningCase) decisionsOf(run int) []ScreeningDecision {
	var out []ScreeningDecision
	for _, d := range c.state.Decisions {
		if d.RunNo == run {
			out = append(out, d)
		}
	}
	return out
}

func holding(r ScreeningRun) (keys []string, high bool) {
	for _, m := range r.Matches {
		if m.Holds {
			keys = append(keys, m.key())
			high = high || m.Level == MatchHigh
		}
	}
	return keys, high
}

// released reports whether a run's hold is released: released (and reviewed by another, for a HIGH match), or its
// holding matches all released on an earlier run.
func (c *ScreeningCase) released(r ScreeningRun) (bool, bool) {
	keys, high := holding(r)
	ds := c.decisionsOf(r.No)
	var rel *ScreeningDecision
	for i := range ds {
		if ds[i].Kind == DecisionRelease {
			rel = &ds[i]
		}
	}
	if rel != nil {
		reviewed := slices.ContainsFunc(ds, func(d ScreeningDecision) bool { return d.Kind == DecisionReview && d.By != rel.By })
		return !high || reviewed, high && !reviewed
	}
	for _, earlier := range c.state.Runs[:r.No-1] {
		if ok, _ := c.released(earlier); ok && earlier.Outcome == OutcomeHeld {
			was, _ := holding(earlier)
			if !slices.ContainsFunc(keys, func(k string) bool { return !slices.Contains(was, k) }) {
				return true, false
			}
		}
	}
	return false, false
}

// Status is where the case stands: its latest run's outcome, unless held: released, pending review, confirmed or held.
func (c *ScreeningCase) Status() string {
	r, ok := c.Latest()
	if !ok {
		return ScreeningClear
	}
	if r.Outcome != OutcomeHeld {
		return r.Outcome
	}
	if slices.ContainsFunc(c.decisionsOf(r.No), func(d ScreeningDecision) bool { return d.Kind == DecisionConfirm }) {
		return ScreeningConfirmed
	}
	switch ok, pending := c.released(r); {
	case ok:
		return ScreeningReleased
	case pending:
		return ScreeningPendingReview
	}
	return ScreeningHeld
}

// Holds reports whether the subject is held: held, pending review, or a confirmed hit.
func (c *ScreeningCase) Holds() bool {
	s := c.Status()
	return s == ScreeningHeld || s == ScreeningPendingReview || s == ScreeningConfirmed
}

func (c *ScreeningCase) decide(d ScreeningDecision, by string, at, entered time.Time) error {
	r, ok := c.Latest()
	if !ok || blank(by) || at.IsZero() || entered.IsZero() || at.Before(r.At) {
		return fmt.Errorf("%w: a decision on the latest run, who and when, not before it", ErrInvalidScreening)
	}
	d.No, d.RunNo, d.By, d.At, d.EnteredAt = len(c.state.Decisions)+1, r.No, strings.TrimSpace(by), at.UTC(), entered.UTC()
	c.state.Decisions = append(c.state.Decisions, d)
	c.event(EventScreeningDecided, at, d.No)
	return nil
}

// Release releases the latest run's hold with its reason and basis, by a compliance person who is not the order's
// operator; a HIGH match then waits for another's review.
func (c *ScreeningCase) Release(reason, basis, by string, at, entered time.Time) error {
	if c.Status() != ScreeningHeld {
		return ErrNotHeld
	}
	switch {
	case !textOK(reason) || !textOK(basis):
		return fmt.Errorf("%w: a release states its reason and its basis", ErrInvalidScreening)
	case c.state.Subject.Operator != "" && strings.TrimSpace(by) == c.state.Subject.Operator:
		return ErrOwnOperator
	}
	return c.decide(ScreeningDecision{Kind: DecisionRelease, Reason: strings.TrimSpace(reason), Basis: strings.TrimSpace(basis)}, by, at, entered)
}

// Review records another compliance person's review of a HIGH match's release.
func (c *ScreeningCase) Review(reason, by string, at, entered time.Time) error {
	if c.Status() != ScreeningPendingReview {
		return ErrNotHeld
	}
	r, _ := c.Latest()
	for _, d := range c.decisionsOf(r.No) {
		if d.Kind == DecisionRelease && d.By == strings.TrimSpace(by) {
			return ErrSameCompliance
		}
	}
	if !textOK(reason) {
		return fmt.Errorf("%w: a review states its reason", ErrInvalidScreening)
	}
	return c.decide(ScreeningDecision{Kind: DecisionReview, Reason: strings.TrimSpace(reason)}, by, at, entered)
}

// Confirm confirms the hit with its report to the authorities, or why none is needed.
func (c *ScreeningCase) Confirm(reason, report, detail, by string, at, entered time.Time) error {
	if s := c.Status(); s != ScreeningHeld && s != ScreeningPendingReview {
		return ErrNotHeld
	}
	if !textOK(reason) || (report != ReportMade && report != ReportNotRequired) || !textOK(detail) {
		return fmt.Errorf("%w: a confirmed hit states its reason, its report (REPORTED with its reference, or NOT_REQUIRED with why)", ErrInvalidScreening)
	}
	return c.decide(ScreeningDecision{Kind: DecisionConfirm, Reason: strings.TrimSpace(reason), Report: report, ReportDetail: strings.TrimSpace(detail)},
		by, at, entered)
}

func textOK(s string) bool { return !blank(s) && utf8.RuneCountInString(s) <= maxScreeningText }

// ScreeningChanged tells the store what to write.
type ScreeningChanged struct {
	Runs      []ScreeningRun
	Decisions []ScreeningDecision
}

func (c *ScreeningCase) Changed() ScreeningChanged {
	return ScreeningChanged{Runs: slices.Clone(c.state.Runs[c.storedRuns:]), Decisions: slices.Clone(c.state.Decisions[c.storedDecis:])}
}
