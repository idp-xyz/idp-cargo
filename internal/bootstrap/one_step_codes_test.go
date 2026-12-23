package bootstrap

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	"go.idp.xyz/idp-cargo/internal/foundation/httpapi"
)

// V2.182's review, M9: a one-step operation's own refusals reach the API with their codes, a running or busy operation
// and an unknown outcome as 409s the UI resends, never as VERSION_CONFLICT.
func TestTheOneStepRefusalsNameTheirCodes(t *testing.T) {
	for want, err := range map[string]error{
		"ONE_STEP_RUNNING":         ErrOperationBeingRun,
		"ONE_STEP_BUSY":            ErrRunLocksBusy,
		"ONE_STEP_OUTCOME_UNKNOWN": fmt.Errorf("%w: %w: the outcome of step 2 (AIR X) is not known: %w", fulapi.ErrConflict, ErrOneStepOutcomeUnknown, errors.New("air: x")),
		"ONE_STEP_REQUEST":         fmt.Errorf("%w: booking BK-1 holds MAWB 781-1 alone", ErrOneStepRequest),
	} {
		w := httptest.NewRecorder()
		httpapi.Fail(w, httptest.NewRequest(http.MethodPost, "/v1/operations/x", nil), fulKinds, asFULKind(err)) // as the routes answer it
		if !strings.Contains(w.Body.String(), `"code":"`+want+`"`) {
			t.Errorf("%s: %d %s", want, w.Code, w.Body.String())
		}
		if want != "ONE_STEP_REQUEST" && w.Code != http.StatusConflict {
			t.Errorf("%s: status %d, want 409", want, w.Code)
		}
	}
}
