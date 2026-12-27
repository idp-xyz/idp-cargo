package domain

import (
	"cmp"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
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
	ErrInvalidScreening = errors.New("cus: CUS_INVALID_SCREENING: invalid screening")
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
	maxLowMatches          = 20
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

// The matching (二十一 4; corrected after the review, 二十四 2: the owner's thirty-seventh decision 2).

//go:embed opencc_tscharacters.txt
var tsCharacters string

// simplified maps a traditional Chinese character to its simplified form (OpenCC's table, opencc_LICENSE.txt).
var simplified = func() map[rune]rune {
	m := map[rune]rune{}
	for _, line := range strings.Split(tsCharacters, "\n") {
		if r := []rune(line); len(r) == 2 && !strings.HasPrefix(line, "#") {
			m[r[0]] = r[1]
		}
	}
	return m
}()

var suffixes = []string{"股份有限公司", "有限责任公司", "责任有限公司", "有限公司", "股份公司", "集团", "公司", "LIMITED", "LTD", "LTDA", "COMPANY", "CO",
	"INCORPORATED", "INC", "CORPORATION", "CORP", "GMBH", "AG", "KG", "KGAA", "LLC", "LLP", "LP", "PLC", "SA", "SAS", "SARL", "SRL", "SL", "SPA", "SE",
	"BV", "NV", "PTE", "PVT", "KK", "OY", "AB", "AS", "ASA", "APS", "JSC", "PJSC", "OJSC", "CJSC", "OAO", "ZAO", "OOO", "TOO", "SDN", "BHD", "TBK", "CIA"}

// stopWords are the words too common in company names to make a LOW match by themselves.
var stopWords = []string{"THE", "AND", "OF", "FOR", "DE", "DES", "DU", "LA", "LE", "DI", "DEL", "ET", "INTERNATIONAL", "INTL", "GROUP", "HOLDING",
	"HOLDINGS", "TRADING", "TRADE", "TRADERS", "TECHNOLOGY", "TECHNOLOGIES", "TECH", "INDUSTRIAL", "INDUSTRY", "INDUSTRIES", "LOGISTICS", "SHIPPING",
	"IMPORT", "EXPORT", "ENTERPRISE", "ENTERPRISES", "SERVICE", "SERVICES", "DEVELOPMENT", "MANUFACTURING", "ELECTRONIC", "ELECTRONICS", "SYSTEM",
	"SYSTEMS", "SOLUTIONS", "GLOBAL", "GENERAL", "NEW", "CENTER", "CENTRE", "RESEARCH", "INSTITUTE", "UNIVERSITY", "ENGINEERING", "EQUIPMENT",
	"MACHINERY", "PRODUCTS", "MATERIALS", "SCIENCE", "SCIENCES", "CHINA", "CHINESE", "HONG", "KONG", "SHANGHAI", "SHENZHEN", "BEIJING", "GUANGZHOU",
	"AMERICA", "AMERICAN", "EUROPE", "ASIA", "PACIFIC", "NATIONAL", "INVESTMENT", "MANAGEMENT", "AVIATION", "ENERGY", "INFORMATION", "NETWORK"}

// commonChinese are two-character words too common in company names: a four-character run of two of them makes no
// LOW match.
var commonChinese = []string{"国际", "贸易", "科技", "技术", "电子", "实业", "发展", "进出", "出口", "进口", "物流", "工业", "集团", "控股", "投资", "管理",
	"服务", "制造", "设备", "机械", "材料", "工程", "研究", "中国", "深圳", "上海", "北京", "广州", "香港", "有限", "股份", "公司", "责任", "中心", "大学",
	"学院", "信息", "网络", "能源", "智能", "系统", "航空", "电气", "通信", "供应", "链管"}

// latinBase maps the letters with accents of Latin-1 and Latin Extended-A to their base letters, in upper case (the
// domain takes no dependency beyond the standard library and the kernel, §07: no Unicode normalization package).
var latinBase = func() map[rune]string {
	m := map[rune]string{}
	for base, letters := range map[string]string{
		"A": "ÀÁÂÃÄÅàáâãäåĀāĂăĄą", "AE": "Ææ", "C": "ÇçĆćĈĉĊċČč", "D": "ÐðĎďĐđ", "E": "ÈÉÊËèéêëĒēĔĕĖėĘęĚě", "G": "ĜĝĞğĠġĢģ",
		"H": "ĤĥĦħ", "I": "ÌÍÎÏìíîïĨĩĪīĬĭĮįİı", "IJ": "Ĳĳ", "J": "Ĵĵ", "K": "Ķķĸ", "L": "ĹĺĻļĽľĿŀŁł", "N": "ÑñŃńŅņŇňŉŊŋ",
		"O": "ÒÓÔÕÖØòóôõöøŌōŎŏŐő", "OE": "Œœ", "R": "ŔŕŖŗŘř", "S": "ŚśŜŝŞşŠšſ", "SS": "ß", "T": "ŢţŤťŦŧ", "TH": "Þþ",
		"U": "ÙÚÛÜùúûüŨũŪūŬŭŮůŰűŲų", "W": "Ŵŵ", "Y": "ÝýÿŶŷŸ", "Z": "ŹźŻżŽž",
	} {
		for _, r := range letters {
			m[r] = base
		}
	}
	return m
}()

// NormalizeName folds a name for matching: full-width forms as half-width, the accents of Latin letters dropped (a
// combining mark, or a precomposed letter), traditional Chinese characters simplified, upper case, "&" read as AND, a
// dotted abbreviation joined ("S.A." as SA), spaces collapsed.
func NormalizeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Mn, r):
			continue
		case r == '&':
			b.WriteString(" AND ")
			continue
		case r == '\u3000':
			r = ' '
		case r >= '\uff01' && r <= '\uff5e':
			r -= 0xfee0
		}
		if base, ok := latinBase[r]; ok {
			b.WriteString(base)
			continue
		}
		if t, ok := simplified[r]; ok {
			r = t
		}
		b.WriteRune(unicode.ToUpper(r))
	}
	words := strings.Fields(b.String())
	for i, w := range words {
		words[i] = joinDotted(w)
	}
	return strings.Join(words, " ")
}

// joinDotted joins a word of single letters each followed by a dot ("S.A.", "L.L.C", "U.S.A."); others stay.
func joinDotted(w string) string {
	rs := []rune(w)
	var out []rune
	for i := 0; i < len(rs); i++ {
		if !unicode.IsLetter(rs[i]) {
			return w
		}
		out = append(out, rs[i])
		if i+1 < len(rs) {
			if rs[i+1] != '.' {
				return w
			}
			i++
		}
	}
	if len(out) < 2 {
		return w
	}
	return string(out)
}

// foldedName is a name folded once for matching (the recheck of V2.155, C3: a list version's entries are folded once per
// screening, not at each comparison): its normalized form, its core words (past suffixes), the stripped form (core
// joined, Chinese suffixes removed) and the Chinese characters of that.
type foldedName struct {
	norm     string
	core     []string
	stripped string
	han      []rune
}

func fold(s string) foldedName {
	n := NormalizeName(s)
	words := strings.FieldsFunc(n, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	for changed := true; changed && len(words) > 0; {
		changed = false
		if last := words[len(words)-1]; slices.Contains(suffixes, last) || last == "AND" {
			words, changed = words[:len(words)-1], true
		}
	}
	if len(words) > 1 && words[0] == "THE" {
		words = words[1:]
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
	return foldedName{norm: n, core: words, stripped: joined, han: []rune(chinese(joined))}
}

// coreWords are a name's words without its company suffixes, a trailing AND (of "& Co") and a leading THE.
func coreWords(s string) []string { return fold(s).core }

// strippedName removes the company suffixes and the punctuation and spaces of a normalized name.
func strippedName(s string) string { return fold(s).stripped }

func isLatin(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return r > unicode.MaxASCII })
}

// commonWord reports whether two names share, past their suffixes, a Latin word of three letters or more that is not a
// common one, or four Chinese characters in a row that are not two common words.
func commonWord(a, b string) bool { return common(fold(a), fold(b)) }

func common(a, b foldedName) bool {
	for _, x := range a.core {
		if isLatin(x) && len(x) >= 3 && !slices.Contains(stopWords, x) && slices.Contains(b.core, x) {
			return true
		}
	}
	cb := string(b.han)
	for i := 0; i+4 <= len(a.han); i++ {
		if w := string(a.han[i : i+4]); strings.Contains(cb, w) && !(slices.Contains(commonChinese, string(a.han[i:i+2])) &&
			slices.Contains(commonChinese, string(a.han[i+2:i+4]))) {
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

// placeholders are what is typed where an identifier is not known.
var placeholders = []string{"NA", "NONE", "NIL", "NULL", "UNKNOWN", "TBA", "TBC", "TBD"}

// normalizedID folds an identifier: past a label ("USCC: 914…"), letters and digits in upper case; "" when it is too
// short to tell (under 5), a placeholder, or one character repeated.
func normalizedID(s string) string {
	if i := strings.LastIndexAny(s, ":："); i >= 0 {
		s = s[i+len(string([]rune(s[i:])[0])):]
	}
	n := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToUpper(r)
		}
		return -1
	}, NormalizeName(s))
	if utf8.RuneCountInString(n) < 5 || slices.Contains(placeholders, n) || strings.Count(n, n[:1]) == len(n) {
		return ""
	}
	return n
}

// EntityKey names an entry by what it says (its list, normalized name and identifiers), not by its place in the file:
// a release and a confirmation follow it from one version to the next (the review of V2.155, M1).
func EntityKey(listID string, e ListEntry) string { return prepareEntry(listID, e).key }

// preparedEntry is an entry folded once: its name and aliases, its identifiers normalized, its EntityKey.
type preparedEntry struct {
	entry ListEntry
	names []foldedName // the name, then the aliases
	ids   []string
	key   string
}

func prepareEntry(listID string, e ListEntry) preparedEntry {
	p := preparedEntry{entry: e, names: []foldedName{fold(e.Name)}}
	for _, a := range e.Aliases {
		p.names = append(p.names, fold(a))
	}
	for _, x := range e.Identifiers {
		if n := normalizedID(x); n != "" {
			p.ids = append(p.ids, n)
		}
	}
	ids := slices.Clone(p.ids)
	slices.Sort(ids)
	sum := sha256.Sum256([]byte(p.names[0].norm + "\x00" + strings.Join(slices.Compact(ids), "\x00")))
	p.key = listID + "/" + hex.EncodeToString(sum[:8])
	return p
}

// PrepareLists folds the entries of the active lists once, for every subject screened against them.
func PrepareLists(lists []ActiveList) {
	for i := range lists {
		if lists[i].prepared == nil {
			lists[i].prepared = make([]preparedEntry, len(lists[i].Version.Entries))
			for j, e := range lists[i].Version.Entries {
				lists[i].prepared[j] = prepareEntry(lists[i].ListID, e)
			}
		}
	}
}

// MatchEntry matches a subject's names and identifiers against an entry: its level, and what matched; none: false.
func MatchEntry(names, identifiers []string, e ListEntry) (string, string, bool) {
	var fs []foldedName
	for _, n := range names {
		fs = append(fs, fold(n))
	}
	var ids []string
	for _, id := range identifiers {
		ids = append(ids, normalizedID(id))
	}
	return match(fs, ids, prepareEntry("", e))
}

func match(names []foldedName, ids []string, e preparedEntry) (string, string, bool) {
	for _, n := range ids {
		if n != "" && slices.Contains(e.ids, n) {
			return MatchHigh, "identifier", true
		}
	}
	level, on := "", ""
	for _, n := range names {
		if n.norm == "" {
			continue
		}
		for i, x := range e.names {
			what := "name"
			if i > 0 {
				what = "alias"
			}
			switch {
			case n.norm == x.norm:
				return MatchHigh, what, true
			case level != MatchMedium && n.stripped != "" && n.stripped == x.stripped:
				level, on = MatchMedium, what
			case level == "" && common(n, x):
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
	Entity  string // EntityKey: the entry by what it says
	Level   string
	Holds   bool
	On      string
}

// key is what a release covers: the entry (by what it says) and the level.
func (m ScreenedMatch) key() string { return m.Entity + "/" + m.Level }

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
	ListID   string
	Kind     ListKind
	Version  ListVersion
	prepared []preparedEntry // PrepareLists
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
	for _, l := range lists {
		run.Lists = append(run.Lists, ListRef{ListID: l.ListID, Kind: l.Kind, Version: l.Version.No})
	}
	// the same subject against the same versions records nothing: checked before any matching (the recheck of V2.155, C3)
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
	PrepareLists(lists)
	var names []foldedName
	for _, n := range append([]string{run.Name}, run.Aliases...) {
		names = append(names, fold(n))
	}
	var ids []string
	for _, id := range run.Identifiers {
		ids = append(ids, normalizedID(id))
	}
	// a confirmed entry still listed holds at the level it was confirmed at, whatever the subject's names now (the
	// owner's thirty-seventh decision 1; the recheck of V2.155, C1): only its delisting ends the confirmation
	confirmed := c.confirmedLevels()
	lows := 0
	for _, l := range lists {
		for _, e := range l.prepared {
			level, on, ok := match(names, ids, e)
			if lv, was := confirmed[e.key]; was && (!ok || levelRank(level) < levelRank(lv)) {
				level, on, ok = lv, "confirmed", true
			}
			if !ok {
				continue
			}
			if level == MatchLow {
				if lows >= maxLowMatches { // the review of V2.155, M2: at most 20 LOW matches recorded
					continue
				}
				lows++
			}
			m := ScreenedMatch{No: len(run.Matches) + 1, ListID: l.ListID, Kind: l.Kind, Version: l.Version.No, EntryNo: e.entry.No, Entity: e.key,
				Level: level, On: on, Holds: l.Kind.Holds() && level != MatchLow}
			run.Matches = append(run.Matches, m)
			switch {
			case m.Holds:
				run.Outcome = OutcomeHeld
			case run.Outcome == OutcomeClear:
				run.Outcome = OutcomeHint
			}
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

// confirmed answers the entries (by what they say) of the holding matches of the runs a compliance person confirmed, and
// the last such run: a confirmed hit is final (the owner's thirty-seventh decision 1).
func (c *ScreeningCase) confirmed() (entities []string, last int) {
	for _, d := range c.state.Decisions {
		if d.Kind != DecisionConfirm {
			continue
		}
		last = max(last, d.RunNo)
		for _, m := range c.state.Runs[d.RunNo-1].Matches {
			if m.Holds && !slices.Contains(entities, m.Entity) {
				entities = append(entities, m.Entity)
			}
		}
	}
	return entities, last
}

// confirmedLevels answers the confirmed entries (by what they say) with the level each held at when confirmed.
func (c *ScreeningCase) confirmedLevels() map[string]string {
	out := map[string]string{}
	for _, d := range c.state.Decisions {
		if d.Kind != DecisionConfirm {
			continue
		}
		for _, m := range c.state.Runs[d.RunNo-1].Matches {
			if m.Holds && levelRank(m.Level) > levelRank(out[m.Entity]) {
				out[m.Entity] = m.Level
			}
		}
	}
	return out
}

func levelRank(level string) int {
	return map[string]int{MatchLow: 1, MatchMedium: 2, MatchHigh: 3}[level]
}

// released reports whether a run's hold is released: released (and reviewed by another, for a HIGH match), or its
// holding matches all released on an earlier run since the last confirmation (none is carried past it).
//
// Only the earlier runs released by a decision of their own are looked at: one released by an earlier run matched no more
// than that run, so what it would release the earlier run does. (The recheck of V2.196, N1: asking each earlier run in
// its turn doubled the work with every run, and every new version of a list adds one to every case.)
func (c *ScreeningCase) released(r ScreeningRun, after int) (bool, bool) {
	if ok, pending, own := c.ownRelease(r); own {
		return ok, pending
	}
	keys, _ := holding(r)
	for _, earlier := range c.state.Runs[after : r.No-1] {
		if earlier.Outcome != OutcomeHeld {
			continue
		}
		if ok, _, _ := c.ownRelease(earlier); ok {
			was, _ := holding(earlier)
			if !slices.ContainsFunc(keys, func(k string) bool { return !slices.Contains(was, k) }) {
				return true, false
			}
		}
	}
	return false, false
}

// ownRelease reports whether a run has a release of its own, and whether that is effective or waits for its review.
func (c *ScreeningCase) ownRelease(r ScreeningRun) (ok, pending, own bool) {
	ds := c.decisionsOf(r.No)
	by := ""
	for _, d := range ds {
		if d.Kind == DecisionRelease {
			by, own = d.By, true
		}
	}
	if !own {
		return false, false, false
	}
	_, high := holding(r)
	reviewed := slices.ContainsFunc(ds, func(d ScreeningDecision) bool { return d.Kind == DecisionReview && d.By != by })
	return !high || reviewed, high && !reviewed, true
}

// Status is where the case stands: a confirmed hit while an entry it confirmed matches again; else its latest run's
// outcome, unless held: released, pending review or held.
func (c *ScreeningCase) Status() string {
	r, ok := c.Latest()
	if !ok {
		return ScreeningClear
	}
	entities, last := c.confirmed()
	if slices.ContainsFunc(r.Matches, func(m ScreenedMatch) bool { return slices.Contains(entities, m.Entity) }) {
		return ScreeningConfirmed
	}
	if r.Outcome != OutcomeHeld {
		return r.Outcome
	}
	switch ok, pending := c.released(r, last); {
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

// HeldSince is when the present hold began: the first of the runs, up to the latest, after each of which the subject stayed
// held (the review of V2.196, M2: a list's new version screens it again, and it waits no less for that); zero when it is
// not held.
func (c *ScreeningCase) HeldSince() time.Time {
	var since time.Time
	for n := len(c.state.Runs); n > 0; n-- {
		// the case as it stood when run n was the latest, with the decisions taken on it and before it
		then := ScreeningCase{state: ScreeningCaseState{Runs: c.state.Runs[:n]}}
		for _, d := range c.state.Decisions {
			if d.RunNo <= n {
				then.state.Decisions = append(then.state.Decisions, d)
			}
		}
		if !then.Holds() {
			break
		}
		since = c.state.Runs[n-1].At
	}
	return since
}

// LongestHeld are the ids of the cases held, at most limit: those to decide (held, or waiting for a review) before the
// confirmed hits, which stay for good; in each, the longest held first.
func LongestHeld(cases []*ScreeningCase, limit int) []string {
	type held struct {
		id        string
		confirmed bool
		since     time.Time
	}
	var hs []held
	for _, c := range cases {
		if c.Holds() {
			hs = append(hs, held{c.state.CaseID, c.Status() == ScreeningConfirmed, c.HeldSince()})
		}
	}
	slices.SortFunc(hs, func(a, b held) int {
		if a.confirmed != b.confirmed {
			if b.confirmed {
				return -1
			}
			return 1
		}
		return cmp.Or(a.since.Compare(b.since), strings.Compare(a.id, b.id))
	})
	ids := []string{}
	for _, h := range hs[:min(limit, len(hs))] {
		ids = append(ids, h.id)
	}
	return ids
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
	if c.state.Subject.Operator != "" && strings.TrimSpace(by) == c.state.Subject.Operator {
		return ErrOwnOperator
	}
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
