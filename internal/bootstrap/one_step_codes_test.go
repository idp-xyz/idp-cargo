package bootstrap

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	fulapi "go.idp.xyz/idp-cargo/internal/contexts/ful/api"
	phyapi "go.idp.xyz/idp-cargo/internal/contexts/phy/api"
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
		"ONE_STEP_NO_REQUEST":      fmt.Errorf("%w: OP-1", ErrOneStepNoRequest),
		// a module's refusal within the request keeps the module's code (V2.182's recheck, N1)
		"PHY_LOT_CLOSED": fmt.Errorf("%w: %w", fmt.Errorf("%w: %w", phyapi.ErrRejected, errors.New("phy: PHY_LOT_CLOSED: lot L-1 is closed")), ErrOneStepRequest),
	} {
		w := httptest.NewRecorder()
		httpapi.Fail(w, httptest.NewRequest(http.MethodPost, "/v1/operations/x", nil), fulKinds, asFULKind(err)) // as the routes answer it
		if !strings.Contains(w.Body.String(), `"code":"`+want+`"`) {
			t.Errorf("%s: %d %s", want, w.Code, w.Body.String())
		}
		if strings.HasPrefix(want, "ONE_STEP_") && want != "ONE_STEP_REQUEST" && want != "ONE_STEP_NO_REQUEST" && w.Code != http.StatusConflict {
			t.Errorf("%s: status %d, want 409", want, w.Code)
		}
	}
}
