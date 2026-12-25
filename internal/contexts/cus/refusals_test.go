package cus

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"go.idp.xyz/idp-cargo/internal/contexts/cus/api"
	cushttp "go.idp.xyz/idp-cargo/internal/contexts/cus/internal/adapters/http"
	"go.idp.xyz/idp-cargo/internal/contexts/cus/internal/application"
	"go.idp.xyz/idp-cargo/internal/contexts/cus/internal/domain"
	"go.idp.xyz/idp-cargo/internal/foundation/httpapi"
)

// A refusal's own code reaches the API (V2.192): before it, the code stood in the text only and the answer named
// BUSINESS_RULE_VIOLATION, or the kind's own code.
func TestARefusalAnswersItsOwnCode(t *testing.T) {
	for _, tc := range []struct {
		kind error
		code string
	}{
		{application.ErrRefused, "CUS_NOT_A_BROKER"},
		{domain.ErrInvalidCase, "CUS_BROKER_NOT_IN_CAPABILITY"},
		{domain.ErrInvalidManifest, "CUS_NO_DRAFT"}, // the kind has a code, CUS_MANIFEST_INVALID: the refusal's own comes first
	} {
		err := wrap(domain.Refuse(tc.kind, tc.code, "party %s", "p-1"))
		if !errors.Is(err, tc.kind) || !errors.Is(err, api.ErrRejected) {
			t.Fatalf("%s: %v is neither its kind nor a rejection", tc.code, err)
		}
		w := httptest.NewRecorder()
		httpapi.Fail(w, httptest.NewRequest(http.MethodPost, "/v1/customs-cases", nil), cushttp.Kinds, err)
		var p struct{ Code, Detail string }
		if e := json.Unmarshal(w.Body.Bytes(), &p); e != nil || w.Code != http.StatusUnprocessableEntity || p.Code != tc.code || p.Detail != "cus: rejected: cus: "+tc.code+": party p-1" {
			t.Errorf("%d %+v %v, want %s", w.Code, p, e, tc.code)
		}
	}
}
