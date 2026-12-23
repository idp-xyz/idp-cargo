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

// 验收标准_阶段10 三 (V2.173) and 五之二 (its review): the ERP and e-invoice contracts as the worker calls them: each
// request signed with the key over its full path and its tenant; POSTED or ISSUED, REJECTED with its reason (cut at 1000
// characters), PENDING left to the next check, also when the status is asked; a 5xx, a redirect, an unknown status, a
// reference past 256 characters or a 404 without the contract's UNKNOWN is no answer, and says no body; answers trimmed;
// the fapiao sent without FIN's own fields; the configuration needs an https URL with a host and no query and a key of 32
// bytes or more without blanks; a provider is one tenant's.
func TestTheProvidersContracts(t *testing.T) {
	key := []byte(strings.Repeat("k", 32))
	answers := map[string]string{}
	var seen []string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if ProviderSignature(key, r.Header.Get("X-Cargo-Timestamp"), r.Method, r.URL.EscapedPath(), r.Header.Get("X-Cargo-Tenant"), body) != r.Header.Get("X-Cargo-Signature") ||
			r.Header.Get("X-Cargo-Tenant") != "T1" || !strings.HasPrefix(r.URL.Path, "/cargo/") {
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
			id = strings.TrimPrefix(r.URL.Path, "/cargo/fapiao/")
		}
		if strings.Contains(string(body), "requested_by") || strings.Contains(string(body), "revision") {
			http.Error(w, "FIN's own fields sent", http.StatusBadRequest)
			return
		}
		seen = append(seen, r.Method+" "+r.URL.Path+" "+id)
		a, ok := answers[id]
		switch {
		case !ok && r.Method == http.MethodGet && id == "FP-ROUTER":
			http.NotFound(w, r) // a router's 404, not the contract's
		case !ok && r.Method == http.MethodGet:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"status":"UNKNOWN"}`)
		case a == "429":
			http.Error(w, "slow down", http.StatusTooManyRequests)
		case a == "400":
			http.Error(w, `{"echo":"buyer phone 13800138000"}`, http.StatusBadRequest)
		case a == "500":
			http.Error(w, "down", http.StatusBadGateway)
		case a == "redirect":
			http.Redirect(w, r, "http://elsewhere.test/", http.StatusFound)
		default:
			_, _ = io.WriteString(w, a)
		}
	}))
	defer srv.Close()
	p := HTTPProvider{URL: srv.URL + "/cargo", Key: key, Client: srv.Client()}
	erp := HTTPERP{p}
	ctx := context.Background()
	answers["PI-1"] = `{"status":"POSTED","reference":"V-2026-0001"}`
	answers["PI-2"] = `{"status":"REJECTED","reason":"account 6001 closed"}`
	answers["PI-3"] = `{"status":"PENDING"}`
	answers["PI-4"] = "500"
	answers["PI-5"] = `{"status":"MAYBE"}`
	answers["PI-6"] = "redirect"
	answers["PI-7"] = `{"status":" POSTED ","reference":"` + strings.Repeat("V", 257) + `"}`
	answers["PI-8"] = `{"status":"REJECTED","reason":"` + strings.Repeat("r", 1200) + `"}`
	answers["PI-9"] = "400"
	answers["PI-10"] = "429"
	for id, want := range map[string]struct {
		posted   bool
		ref, why string
		err      error
		anyError bool
	}{
		"PI-1": {posted: true, ref: "V-2026-0001"}, "PI-2": {why: "account 6001 closed"}, "PI-3": {err: errProviderPending},
		"PI-4": {anyError: true}, "PI-5": {anyError: true}, "PI-6": {anyError: true}, "PI-7": {anyError: true}, "PI-9": {anyError: true}, "PI-10": {anyError: true},
		"PI-8": {why: strings.Repeat("r", 999) + "…"},
	} {
		got, err := erp.Post(ctx, "T1", finapi.PostingInstruction{InstructionID: id})
		switch {
		case want.err != nil && !errors.Is(err, want.err), want.anyError && err == nil, !want.anyError && want.err == nil && err != nil:
			t.Errorf("%s: %+v %v", id, got, err)
		case err == nil && (got.Posted != want.posted || got.Reference != want.ref || got.Reason != want.why):
			t.Errorf("%s: %+v", id, got)
		case want.anyError && ((!errors.Is(err, errProviderDown) && !errors.Is(err, errProviderAnswer)) || strings.Contains(err.Error(), "13800138000")):
			t.Errorf("%s: no answer, without the body: %v", id, err)
		case (id == "PI-4" || id == "PI-10") && !errors.Is(err, errProviderDown), (id == "PI-5" || id == "PI-7" || id == "PI-9") && !errors.Is(err, errProviderAnswer):
			t.Errorf("%s: a provider down stops the round, an answer out of the contract does not: %v", id, err)
		}
	}
	if _, err := (HTTPERP{HTTPProvider{URL: srv.URL, Key: []byte(strings.Repeat("x", 32)), Client: srv.Client()}}).Post(ctx, "T1", finapi.PostingInstruction{InstructionID: "PI-1"}); err == nil {
		t.Fatal("a request signed with another key answered")
	}

	inv := HTTPEInvoice{p}
	answers["FP-1"] = `{"status":"ISSUED","number":" 26312000000000000001 ","date":"2026-12-23 ","evidence_ref":" vendor:FP-1"}`
	answers["FP-2"] = `{"status":"PENDING"}`
	if got, err := inv.Issue(ctx, "T1", finapi.FapiaoRecord{FapiaoID: "FP-1", RequestedBy: "finn", Revision: 3}); err != nil || !got.Issued ||
		got.Number != "26312000000000000001" || got.Date != "2026-12-23" || got.EvidenceRef != "vendor:FP-1" {
		t.Fatalf("an issued fapiao: %+v %v", got, err)
	}
	if _, err := inv.Issue(ctx, "T1", finapi.FapiaoRecord{FapiaoID: "FP-2"}); !errors.Is(err, errProviderPending) {
		t.Fatalf("a pending fapiao: %v", err)
	}
	if got, found, err := inv.Status(ctx, "T1", finapi.FapiaoRecord{FapiaoID: "FP-1"}); err != nil || !found || !got.Issued {
		t.Fatalf("the status of an issued fapiao: %+v %v %v", got, found, err)
	}
	if got, _, err := inv.Status(ctx, "T1", finapi.FapiaoRecord{FapiaoID: "FP-2"}); !errors.Is(err, errProviderPending) || got.Issued {
		t.Fatalf("the status of a pending fapiao: %+v %v", got, err)
	}
	if _, found, err := inv.Status(ctx, "T1", finapi.FapiaoRecord{FapiaoID: "FP-9"}); err != nil || found {
		t.Fatalf("a fapiao the provider does not hold: %v %v", found, err)
	}
	if _, found, err := inv.Status(ctx, "T1", finapi.FapiaoRecord{FapiaoID: "FP-ROUTER"}); !errors.Is(err, errProviderAnswer) || found {
		t.Fatalf("a router's 404: %v %v", found, err)
	}
	if !strings.Contains(strings.Join(seen, "|"), "GET /cargo/fapiao/FP-1 FP-1") {
		t.Fatalf("the requests: %v", seen)
	}

	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if _, err := HTTPProviderFromEnv(env(map[string]string{"IDP_CARGO_ERP_URL": "http://erp.test", "IDP_CARGO_ERP_KEY": strings.Repeat("k", 32)}), "IDP_CARGO_ERP"); err == nil {
		t.Fatal("an http URL")
	}
	if _, err := HTTPProviderFromEnv(env(map[string]string{"IDP_CARGO_ERP_URL": "https://erp.test", "IDP_CARGO_ERP_KEY": "short"}), "IDP_CARGO_ERP"); err == nil {
		t.Fatal("a short key")
	}
	for _, bad := range []map[string]string{
		{"IDP_CARGO_ERP_URL": "https://", "IDP_CARGO_ERP_KEY": strings.Repeat("k", 32)},
		{"IDP_CARGO_ERP_URL": "https://erp.test/api?code=abc", "IDP_CARGO_ERP_KEY": strings.Repeat("k", 32)},
		{"IDP_CARGO_ERP_URL": "https://user:pw@erp.test", "IDP_CARGO_ERP_KEY": strings.Repeat("k", 32)},
		{"IDP_CARGO_ERP_URL": "https://erp.test", "IDP_CARGO_ERP_KEY": strings.Repeat("k", 32) + "\n"},
		{"IDP_CARGO_ERP_URL": "https://erp.test/api#", "IDP_CARGO_ERP_KEY": strings.Repeat("k", 32)},
	} {
		if _, err := HTTPProviderFromEnv(env(bad), "IDP_CARGO_ERP"); err == nil {
			t.Fatalf("accepted: %q", bad)
		}
	}
	if got, err := HTTPProviderFromEnv(env(map[string]string{"IDP_CARGO_ERP_URL": "https://erp.test/cargo", "IDP_CARGO_ERP_KEY": strings.Repeat("k", 32)}), "IDP_CARGO_ERP"); err != nil || got.URL != "https://erp.test/cargo" {
		t.Fatalf("the configuration: %+v %v", got, err)
	}
	for only, ok := range map[string]bool{"T1": true, "": false, "T1,T2": false, "pilot-*": false} {
		var list []string
		if only != "" {
			list = strings.Split(only, ",")
		}
		if err := ProviderTenant(list); (err == nil) != ok {
			t.Errorf("a provider for -tenants %q: %v", only, err)
		}
	}
}
