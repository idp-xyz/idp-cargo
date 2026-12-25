package domain

import "fmt"

// refusal is a refusal of a kind with a business code of its own: the API answers the code of the first sentinel that
// names one (httpapi), and never reads a code inside the text a wrapper adds.
type refusal struct{ kind, own error }

func (r refusal) Error() string   { return r.own.Error() }
func (r refusal) Unwrap() []error { return []error{r.own, r.kind} }

type sentinel string

func (s sentinel) Error() string { return string(s) }

// Refuse is a refusal of a kind (what errors.Is reads) with its own code and what it says.
func Refuse(kind error, code, format string, args ...any) error {
	return refusal{kind: kind, own: sentinel("cus: " + code + ": " + fmt.Sprintf(format, args...))}
}
