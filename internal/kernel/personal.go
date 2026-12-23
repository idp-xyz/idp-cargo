package kernel

import (
	"strings"
	"unicode"
)

// A person's name, phone and e-mail as a personal data request looks for them (V2.172; 验收标准_阶段10 二 1): the
// same in every context, so that a request finds a person wherever a context keeps them. A name is compared in lower
// case with its blanks collapsed; a phone by its digits; an e-mail in lower case. Each context compares its stored
// values the same way in SQL (NormalizedNameSQL and the like).

// NormalizeName answers a name's comparable form.
func NormalizeName(s string) string {
	return strings.Join(strings.Fields(strings.ToLower(s)), " ")
}

// NormalizePhone answers a phone's digits; under five digits, none (too short to name anyone).
func NormalizePhone(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	if b.Len() < 5 {
		return ""
	}
	return b.String()
}

// NormalizeEmail answers an e-mail's comparable form; without "@", none.
func NormalizeEmail(s string) string {
	s = strings.ToLower(strings.TrimFunc(s, unicode.IsSpace))
	if !strings.Contains(s, "@") {
		return ""
	}
	return s
}

// The SQL of the same forms, for a column c (PostgreSQL).
func NormalizedNameSQL(c string) string {
	return "lower(regexp_replace(btrim(" + c + "), '\\s+', ' ', 'g'))"
}
func NormalizedPhoneSQL(c string) string { return "regexp_replace(" + c + ", '[^0-9]', '', 'g')" }
func NormalizedEmailSQL(c string) string { return "lower(btrim(" + c + "))" }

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
type PersonalDataHit struct {
	Context  string
	Kind     string
	Subject  string
	Item     string   `json:",omitempty"`
	Versions []int64  `json:",omitempty"`
	Matched  []string // which of name, phone, mobile, email matched
}
