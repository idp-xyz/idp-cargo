package kernel

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// A person's name, phone and e-mail as a personal data request looks for them (V2.172; 验收标准_阶段10 二 1, 五之一
// 修正四): the same in every context, so that a request finds a person wherever a context keeps them. Each is first folded
// (Fold: full-width letters, digits and signs become ASCII, the ideographic and no-break spaces a space). A name is
// then compared in lower case with its blanks collapsed; an e-mail in lower case; a phone by its digits before any
// extension, without leading zeros, of seven digits or more, matching another when they are the same or the shorter ends
// the longer one by at most three digits more (a country code: +86 138..., 0086 138... and 138... match). Each context
// compares its stored values the same way in SQL (NormalizedNameSQL and the like), on a UTF-8 database with a Unicode
// locale (the pilot runbook).

// The fold's table: full-width ASCII (U+FF01 to U+FF5E) to ASCII; the ideographic space and the no-break spaces to a
// space. The same table folds in SQL (translate), so that Go and the database compare alike.
var foldFrom, foldTo = func() (string, string) {
	var from, to strings.Builder
	for r := rune(0xFF01); r <= 0xFF5E; r++ {
		from.WriteRune(r)
		to.WriteRune(r - 0xFEE0)
	}
	for _, r := range []rune{0x3000, 0x00A0, 0x2007, 0x202F} {
		from.WriteRune(r)
		to.WriteRune(' ')
	}
	return from.String(), to.String()
}()

var folder = func() *strings.Replacer {
	from, to := []rune(foldFrom), []rune(foldTo)
	pairs := make([]string, 0, 2*len(from))
	for i := range from {
		pairs = append(pairs, string(from[i]), string(to[i]))
	}
	return strings.NewReplacer(pairs...)
}()

// Fold answers s with full-width letters, digits and signs as ASCII and the ideographic and no-break spaces as spaces.
func Fold(s string) string { return folder.Replace(s) }

// FoldSQL is Fold of a SQL expression c.
func FoldSQL(c string) string {
	return "translate(" + c + ", '" + strings.ReplaceAll(foldFrom, "'", "''") + "', '" + strings.ReplaceAll(foldTo, "'", "''") + "')"
}

// NormalizeName answers a name's comparable form.
func NormalizeName(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(Fold(s))), " ")
}

// phoneExtension cuts a phone at its extension: 转, 分机, ext, an x before digits (not the x of "Fax"), #, a comma or a
// semicolon.
var phoneExtension = regexp.MustCompile(`(转|分机|ext|x[ .:]?[0-9]|#|,|;).*$`)

// NormalizePhone answers a phone's digits before any extension, without leading zeros; under seven digits, none.
func NormalizePhone(s string) string {
	s = phoneExtension.ReplaceAllString(strings.ToLower(Fold(s)), "")
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	d := strings.TrimLeft(b.String(), "0")
	if len(d) < 7 {
		return ""
	}
	return d
}

// PhonesMatch reports whether two normalized phones are the same number: equal, or the shorter ends the longer one,
// which has at most three digits more (its country code).
func PhonesMatch(a, b string) bool {
	if len(a) > len(b) {
		a, b = b, a
	}
	return a != "" && len(a) >= 7 && len(b)-len(a) <= 3 && strings.HasSuffix(b, a)
}

// NormalizeEmail answers an e-mail's comparable form; one without an @, none.
func NormalizeEmail(s string) string {
	s = strings.ToLower(strings.TrimFunc(Fold(s), unicode.IsSpace))
	if !strings.Contains(s, "@") {
		return ""
	}
	return s
}

// The SQL of the same forms, for a column c (PostgreSQL, a UTF-8 database with a Unicode locale, whose lower() folds
// letters past ASCII as Go does).
func NormalizedNameSQL(c string) string {
	return "lower(regexp_replace(regexp_replace(" + FoldSQL(c) + ", '\\s+', ' ', 'g'), '^ | $', '', 'g'))"
}
func NormalizedPhoneSQL(c string) string {
	return "ltrim(regexp_replace(regexp_replace(lower(" + FoldSQL(c) + "), '(转|分机|ext|x[ .:]?[0-9]|#|,|;).*$', ''), '[^0-9]', '', 'g'), '0')"
}
func NormalizedEmailSQL(c string) string {
	return "lower(regexp_replace(" + FoldSQL(c) + ", '^\\s+|\\s+$', '', 'g'))"
}

// PhoneMatchSQL is PhonesMatch of n, a phone already normalized (NormalizedPhoneSQL, computed once a row: the review's
// recheck N3), against an array parameter p of normalized phones.
func PhoneMatchSQL(n, p string) string {
	return "EXISTS (SELECT 1 FROM unnest(" + p + "::text[]) AS v(x) WHERE length(" + n + ") >= 7 AND (" + n + " = v.x OR (length(v.x) > length(" + n + ") AND length(v.x) - length(" + n +
		") <= 3 AND right(v.x, length(" + n + ")) = " + n + ") OR (length(" + n + ") > length(v.x) AND length(" + n + ") - length(v.x) <= 3 AND right(" + n +
		", length(v.x)) = v.x)))"
}

// PersonalDataLimit is how many places a context lists for a request; a context answers one more when it has more, and
// the request records that it was cut (修正一).
const PersonalDataLimit = 1000

// HitMore is the kind of a last hit that only says a context had more than it listed (SEA counts its limit in
// signatures, not in visits).
const HitMore = "MORE_NOT_LISTED"

// CutHits answers a context's hits within the limit and whether it had more: more hits than the limit, or a HitMore.
func CutHits(hits []PersonalDataHit) ([]PersonalDataHit, bool) {
	cut := false
	if n := len(hits); n > 0 && hits[n-1].Kind == HitMore {
		hits, cut = hits[:n-1], true
	}
	if len(hits) > PersonalDataLimit {
		hits, cut = hits[:PersonalDataLimit], true
	}
	return hits, cut
}

// PersonalDataValues are what a request looks for, each already normalized; an empty list is not looked for.
type PersonalDataValues struct {
	Names  []string
	Phones []string
	Emails []string
}

// NewPersonalDataValues normalizes what a request names, dropping what normalizes to nothing.
func NewPersonalDataValues(names, phones, emails []string) PersonalDataValues {
	var v PersonalDataValues
	for _, n := range names {
		if n = NormalizeName(n); n != "" {
			v.Names = append(v.Names, n)
		}
	}
	for _, p := range phones {
		if p = NormalizePhone(p); p != "" {
			v.Phones = append(v.Phones, p)
		}
	}
	for _, e := range emails {
		if e = NormalizeEmail(e); e != "" {
			v.Emails = append(v.Emails, e)
		}
	}
	return v
}

// Empty reports whether nothing is looked for.
func (v PersonalDataValues) Empty() bool {
	return len(v.Names) == 0 && len(v.Phones) == 0 && len(v.Emails) == 0
}

// PersonalDataHit is where a context keeps something of the person: the context, the kind of record, its subject (a
// party, an order, a container visit, a dispatch), the item in it (a contact, a role, a version) and the versions that
// hold it.
//
// A hit holds no personal data (修正一): its subject is a business id; its item is a contact's key (ORGContactKey, a hash:
// a contact's id may be an e-mail or a name), a role or nothing; its versions say exactly which versions hold the values;
// Keys are the contact keys DOC names its dispatches by, for the versions found (an order contact's own key and, for one
// taken from ORG, its ORG contact's key). No is the hit's number on the request.
type PersonalDataHit struct {
	No       int `json:",omitempty"`
	Context  string
	Kind     string
	Subject  string
	Item     string   `json:",omitempty"`
	Versions []int64  `json:",omitempty"`
	Matched  []string // which of name, phone, mobile, email matched
	Keys     []string `json:",omitempty"`
}

// ToCheck reports whether the hit matched on the name alone or on a phone alone, the matches that may be another person
// (a common name; a landline that ends a mobile): the privacy staff check it is the person before the copy.
func (h PersonalDataHit) ToCheck() bool {
	for _, m := range h.Matched {
		if m != "name" && m != "phone" && m != "mobile" {
			return false // an e-mail, or a contact a dispatch named
		}
	}
	names := slices.Contains(h.Matched, "name")
	phones := slices.Contains(h.Matched, "phone") || slices.Contains(h.Matched, "mobile")
	return names != phones
}

// PersonalDataItem is the values of one version a context read at a hit, for the person's own request.
type PersonalDataItem struct {
	Version int64
	Values  map[string]any
}
