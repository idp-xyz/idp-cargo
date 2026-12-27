package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// settingsRefusal is as internal/foundation/settings' kinds are: the code is its whole text.
type settingsRefusal string

func (k settingsRefusal) Error() string { return string(k) }

// The business code of a refusal is its first sentinel's, after "<context>: " or, since V2.181, "<context>
// application: "; a wrapper's text is never read, and a sentinel without a code has none.
func TestTheBusinessCodeIsTheSentinels(t *testing.T) {
	rejected := errors.New("rate: rejected by business rules")
	for name, c := range map[string]struct {
		err  error
		want string
	}{
		"a domain sentinel":              {fmt.Errorf("%w: %w", rejected, fmt.Errorf("%w: line 2", errors.New("com: COM_INVALID_ORDER: invalid customer order"))), "COM_INVALID_ORDER"},
		"an application sentinel":        {fmt.Errorf("%w: %w", rejected, errors.New("rate application: RATE_PARTY_ROLE: ORG does not confirm the party")), "RATE_PARTY_ROLE"},
		"no code":                        {fmt.Errorf("%w: %w", rejected, errors.New("com: concurrent revision conflict")), ""},
		"a code a wrapper quotes":        {fmt.Errorf("com: COM_INVALID_ORDER: sent %w", rejected), ""},
		"a settings refusal's kind":      {fmt.Errorf("%w: %w", errors.New("fin: rejected by business rules"), fmt.Errorf("%w: %w: change set c-1 was proposed by u-1", errors.New("settings: refused"), settingsRefusal("SETTINGS_SAME_ACTOR"))), "SETTINGS_SAME_ACTOR"},
		"a settings code a wrapper adds": {fmt.Errorf("SETTINGS_SAME_ACTOR: %w", rejected), ""},
		"another layer than application": {errors.New("rate adapter: RATE_X_Y: what"), ""},
	} {
		if got := codeOf(c.err); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// A 403 names the rule that decided when the refusal has a code of its own, and never its text; one without stays FORBIDDEN
// (V2.195's review, L10).
func TestAForbiddenNamesItsRule(t *testing.T) {
	unauthorized := errors.New("sea: unauthorized")
	for want, err := range map[string]error{
		"SEA_NOT_SUPERVISOR": fmt.Errorf("%w: %w: ask u-7", unauthorized, errors.New("sea: SEA_NOT_SUPERVISOR: the release needs a supervisor")),
		"FORBIDDEN":          fmt.Errorf("%w: ask u-7", unauthorized),
	} {
		w := httptest.NewRecorder()
		Fail(w, httptest.NewRequest(http.MethodPost, "/v1/x", nil), Errors{Unauthorized: unauthorized}, err)
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"code":"`+want+`"`) || strings.Contains(w.Body.String(), "u-7") {
			t.Errorf("%s: %d %s", want, w.Code, w.Body.String())
		}
	}
}
