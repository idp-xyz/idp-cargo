package bootstrap

import (
	"context"
	"strings"
	"testing"

	cusapi "go.idp.xyz/idp-cargo/internal/contexts/cus/api"
)

type heldCases struct {
	WorkbenchCUS
	rows []cusapi.ScreeningCase
}

func (h heldCases) ListScreeningHolds(context.Context, cusapi.ListScreeningHolds) ([]cusapi.ScreeningCase, error) {
	return h.rows, nil
}

// The review of V2.196, L9: the operator told that a party is held is told apart one whose hit is confirmed, which nobody
// releases; the compliance staff have a to-do of those to decide alone.
func TestAConfirmedHitIsNothingToWaitFor(t *testing.T) {
	w := &Workbench{cus: heldCases{rows: []cusapi.ScreeningCase{
		{CaseID: "SC-1", SubjectKind: "PARTY", SubjectID: "P-1", Status: cusapi.ScreeningHeld},
		{CaseID: "SC-2", SubjectKind: "PARTY", SubjectID: "P-2", Status: cusapi.ScreeningPendingReview},
		{CaseID: "SC-3", SubjectKind: "PARTY", SubjectID: "P-3", Status: cusapi.ScreeningConfirmed},
	}}}
	var got []string
	w.screeningToDos(w.reading(context.Background(), "T", "otto"), ListToDos{TenantID: "T"}, nil, func(d ToDo) { got = append(got, d.Kind+" "+d.Subject) })
	want := "SCREENING_HOLD_HINT P-1, SCREENING_HOLD SC-1, SCREENING_HOLD_HINT P-2, SCREENING_HOLD SC-2, SCREENING_HIT_HINT P-3"
	if s := strings.Join(got, ", "); s != want {
		t.Errorf("%s\nwant %s", s, want)
	}
}
