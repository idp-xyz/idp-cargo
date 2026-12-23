package bootstrap

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	finapi "go.idp.xyz/idp-cargo/internal/contexts/fin/api"
)

// 验收标准_阶段10 三 (V2.173): the ERP and e-invoice contracts as the worker calls them: each request signed with the
// key, the tenant named; POSTED or ISSUED, REJECTED with its reason, PENDING left to the next check; a 5xx, a redirect or
// an unknown status is no answer; a fapiao the provider does not hold is not found; the configuration needs https and
// a key of 32 bytes or more.
func TestTheProvidersContracts(t *testing.T) {
	key := []byte(strings.Repeat("k", 32))
	answers := map[string]string{}
	var seen []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if ProviderSignature(key, r.Header.Get("X-Cargo-Timestamp"), r.Method, r.URL.EscapedPath(), body) != r.Header.Get("X-Cargo-Signature") ||
			r.Header.Get("X-Cargo-Tenant") != "T1" {
			http.Error(w, "unsigned", http.StatusUnauthorized)
			return
		}
		var in struct {
			Instruction struct {
				InstructionID string `json:"instruction_id"`
			} `json:"instruction"`
			Fapiao struct {
				FapiaoID string `json:"fapiao_id"`
			} `json:"fapiao"`
		}
		_ = json.Unmarshal(body, &in)
		id := in.Instruction.InstructionID + in.Fapiao.FapiaoID
		if r.Method == http.MethodGet {
			id = strings.TrimPrefix(r.URL.Path, "/fapiao/")
		}
		seen = append(seen, r.Method+" "+r.URL.Path+" "+id)
		a, ok := answers[id]
		switch {
		case !ok && r.Method == http.MethodGet:
			http.NotFound(w, r)
		case a == "500":
			http.Error(w, "down", http.StatusBadGateway)
		case a == "redirect":
			http.Redirect(w, r, "http://elsewhere.test/", http.StatusFound)
		default:
			_, _ = io.WriteString(w, a)
		}
	}))
	defer srv.Close()
	p := HTTPProvider{URL: srv.URL, Key: key, Client: srv.Client()}
	erp := HTTPERP{p}
	ctx := context.Background()
	answers["PI-1"] = `{"status":"POSTED","reference":"V-2026-0001"}`
	answers["PI-2"] = `{"status":"REJECTED","reason":"account 6001 closed"}`
	answers["PI-3"] = `{"status":"PENDING"}`
	answers["PI-4"] = "500"
	answers["PI-5"] = `{"status":"MAYBE"}`
	answers["PI-6"] = "redirect"
	for id, want := range map[string]struct {
		posted   bool
		ref, why string
		err      error
		anyError bool
	}{
		"PI-1": {posted: true, ref: "V-2026-0001"}, "PI-2": {why: "account 6001 closed"}, "PI-3": {err: errProviderPending},
		"PI-4": {anyError: true}, "PI-5": {anyError: true}, "PI-6": {anyError: true},
	} {
		got, err := erp.Post(ctx, "T1", finapi.PostingInstruction{InstructionID: id})
		switch {
		case want.err != nil && !errors.Is(err, want.err), want.anyError && err == nil, !want.anyError && want.err == nil && err != nil:
			t.Errorf("%s: %+v %v", id, got, err)
		case err == nil && (got.Posted != want.posted || got.Reference != want.ref || got.Reason != want.why):
			t.Errorf("%s: %+v", id, got)
		}
	}
	if _, err := (HTTPERP{HTTPProvider{URL: srv.URL, Key: []byte(strings.Repeat("x", 32)), Client: srv.Client()}}).Post(ctx, "T1", finapi.PostingInstruction{InstructionID: "PI-1"}); err == nil {
		t.Fatal("a request signed with another key answered")
	}

	inv := HTTPEInvoice{p}
	answers["FP-1"] = `{"status":"ISSUED","number":"26312000000000000001","date":"2026-12-23","evidence_ref":"vendor:FP-1"}`
	answers["FP-2"] = `{"status":"PENDING"}`
	if got, err := inv.Issue(ctx, "T1", finapi.FapiaoRecord{FapiaoID: "FP-1"}); err != nil || !got.Issued || got.Number != "26312000000000000001" || got.Date != "2026-12-23" {
		t.Fatalf("an issued fapiao: %+v %v", got, err)
	}
	if _, err := inv.Issue(ctx, "T1", finapi.FapiaoRecord{FapiaoID: "FP-2"}); !errors.Is(err, errProviderPending) {
		t.Fatalf("a pending fapiao: %v", err)
	}
	if got, found, err := inv.Status(ctx, "T1", finapi.FapiaoRecord{FapiaoID: "FP-1"}); err != nil || !found || !got.Issued {
		t.Fatalf("the status of an issued fapiao: %+v %v %v", got, found, err)
	}
	if got, found, err := inv.Status(ctx, "T1", finapi.FapiaoRecord{FapiaoID: "FP-2"}); err != nil || !found || got.Issued {
		t.Fatalf("the status of a pending fapiao: %+v %v %v", got, found, err)
	}
	if _, found, err := inv.Status(ctx, "T1", finapi.FapiaoRecord{FapiaoID: "FP-9"}); err != nil || found {
		t.Fatalf("a fapiao the provider does not hold: %v %v", found, err)
	}
	if !strings.Contains(strings.Join(seen, "|"), "GET /fapiao/FP-1 FP-1") {
		t.Fatalf("the requests: %v", seen)
	}

	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if _, err := HTTPProviderFromEnv(env(map[string]string{"IDP_CARGO_ERP_URL": "http://erp.test", "IDP_CARGO_ERP_KEY": strings.Repeat("k", 32)}), "IDP_CARGO_ERP"); err == nil {
		t.Fatal("an http URL")
	}
	if _, err := HTTPProviderFromEnv(env(map[string]string{"IDP_CARGO_ERP_URL": "https://erp.test", "IDP_CARGO_ERP_KEY": "short"}), "IDP_CARGO_ERP"); err == nil {
		t.Fatal("a short key")
	}
	if got, err := HTTPProviderFromEnv(env(map[string]string{"IDP_CARGO_ERP_URL": "https://erp.test", "IDP_CARGO_ERP_KEY": strings.Repeat("k", 32)}), "IDP_CARGO_ERP"); err != nil || got.URL != "https://erp.test" {
		t.Fatalf("the configuration: %+v %v", got, err)
	}
}
