package bootstrap

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"go.idp.xyz/idp-cargo/internal/foundation/httpapi"
	"go.idp.xyz/idp-cargo/internal/kernel"

	finapi "go.idp.xyz/idp-cargo/internal/contexts/fin/api"
)

// The ERP and e-invoice providers over HTTP (V2.173; 验收标准_阶段10_收尾余项.md 三): Cargo's own contracts
// (docs/api/erp-adapter.md, docs/api/einvoice-adapter.md), which the chosen provider or the tenant's integration layer
// implements, so that a provider is connected without a change to Cargo. Each request is signed with HMAC-SHA256 of the
// timestamp, the method, the full path, the tenant and the body, each on its own line (五之二 M5, L5); the answer's
// status is final (POSTED or ISSUED, REJECTED) or PENDING, which leaves the instruction or the fapiao to the worker's next
// check. A timeout, a 5xx or any answer that is not the contract's is no answer: the worker sends again, and the contract
// requires the provider to answer the same tenant and id the same way. A provider serves one tenant: the worker uses one
// only when it serves one tenant (五之二 H1, ProviderTenant).

// errProviderPending is a provider's PENDING: the worker asks again at its next check.
var errProviderPending = errors.New("the provider has not answered yet (PENDING)")

// HTTPProvider is a provider's base URL and key.
type HTTPProvider struct {
	URL    string // https
	Key    []byte // 32 bytes or more
	Client *http.Client
	Now    func() time.Time
}

// ProviderSignature signs a request: HMAC-SHA256 with the key of "<timestamp>\n<method>\n<path>\n<tenant>\n<body>",
// the path the full escaped path of the request (the base URL's own path included).
func ProviderSignature(key []byte, timestamp, method, path, tenant string, body []byte) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(timestamp + "\n" + method + "\n" + path + "\n" + tenant + "\n"))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// ProviderTenant checks that a worker that uses a provider serves one tenant, named (五之二 H1): a provider's URL and key
// are one tenant's, and its answers are recorded as that tenant's.
func ProviderTenant(only []string) error {
	if len(only) != 1 || strings.HasSuffix(only[0], "*") {
		return errors.New("a provider over HTTP is one tenant's: -tenants names exactly that tenant")
	}
	return nil
}

// do sends a request; it answers the status and the body, an error when there was no answer.
func (h HTTPProvider) do(ctx context.Context, method, path, tenant string, body any) (int, []byte, error) {
	var raw []byte
	if body != nil {
		var err error
		if raw, err = httpapi.Encode(body); err != nil {
			return 0, nil, err
		}
	}
	u, err := url.Parse(strings.TrimRight(h.URL, "/") + path)
	if err != nil {
		return 0, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), bytes.NewReader(raw))
	if err != nil {
		return 0, nil, err
	}
	now := time.Now
	if h.Now != nil {
		now = h.Now
	}
	ts := strconv.FormatInt(now().Unix(), 10)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Cargo-Tenant", tenant)
	req.Header.Set("X-Cargo-Timestamp", ts)
	req.Header.Set("X-Cargo-Signature", ProviderSignature(h.Key, ts, method, u.EscapedPath(), tenant, raw))
	client := h.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	c := *client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return errors.New("the provider redirected: refused") }
	res, err := c.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("%w: %v", errProviderDown, err)
	}
	defer res.Body.Close()
	out, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil { // the headers came and the body stalled: not reached either (the recheck's N3)
		return 0, nil, fmt.Errorf("%w: %v", errProviderDown, err)
	}
	switch res.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusRequestTimeout, http.StatusTooManyRequests:
		// refusing Cargo's key, timing out or limiting the rate: every request of the round would get the same (the
		// recheck's N1; 408 and 429, the second recheck's N7)
		return res.StatusCode, nil, fmt.Errorf("%w: the provider answered %d", errProviderDown, res.StatusCode)
	}
	if res.StatusCode >= 500 {
		return res.StatusCode, nil, fmt.Errorf("%w: the provider answered %d", errProviderDown, res.StatusCode)
	}
	return res.StatusCode, out, nil
}

// errProviderDown is a provider not reached, timing out (or 408), limiting the rate (429), failing (5xx) or refusing
// Cargo's key (401, 403): the worker
// stops its round for the tenant and sends again at the next check (五之二 M4). errProviderAnswer is one answer out of
// the contract (another status, a body not its JSON, an unknown status, a reference too long): that one instruction or
// fapiao waits, sent again at the next check and shown on the to-do list, and the round goes on (the recheck's N1).
var (
	errProviderDown   = errors.New("the provider gave no answer")
	errProviderAnswer = errors.New("the provider's answer is out of the contract")
)

// providerAnswer is the contracts' answer.
type providerAnswer struct {
	Status      string `json:"status"`
	Reference   string `json:"reference"`
	Number      string `json:"number"`
	Date        string `json:"date"`
	EvidenceRef string `json:"evidence_ref"`
	Reason      string `json:"reason"`
}

// decodeAnswer reads a 200's answer. Another status, or a body that is not the contract's, is no answer; the error says
// the status only, never the body, which may echo the request's personal data (五之二 L3).
func decodeAnswer(status int, body []byte) (providerAnswer, error) {
	if status != http.StatusOK {
		return providerAnswer{}, fmt.Errorf("%w: the provider answered %d", errProviderAnswer, status)
	}
	var a providerAnswer
	if err := json.Unmarshal(body, &a); err != nil {
		return providerAnswer{}, fmt.Errorf("%w: the provider's answer is not the contract's JSON", errProviderAnswer)
	}
	a.Status, a.Reference, a.Number, a.Date, a.EvidenceRef = strings.TrimSpace(a.Status), strings.TrimSpace(a.Reference), strings.TrimSpace(a.Number),
		strings.TrimSpace(a.Date), strings.TrimSpace(a.EvidenceRef) // 五之二 L4
	return a, nil
}

// The ERP's answer as FIN keeps it (fin/000031): a reference of 256 characters at most, a reason of 1000 (五之二 M2).
const (
	maxERPReference = 256
	maxERPReason    = 1000
)

// HTTPERP is the ERP over HTTP: POST {URL}/postings.
type HTTPERP struct{ HTTPProvider }

func (e HTTPERP) Post(ctx context.Context, tenant string, in finapi.PostingInstruction) (ERPAnswer, error) {
	status, body, err := e.do(ctx, http.MethodPost, "/postings", tenant, struct {
		TenantID    string
		Instruction finapi.PostingInstruction
	}{tenant, in})
	if err != nil {
		return ERPAnswer{}, err
	}
	a, err := decodeAnswer(status, body)
	if err != nil {
		return ERPAnswer{}, err
	}
	switch a.Status {
	case "POSTED":
		if len([]rune(a.Reference)) > maxERPReference {
			// not recorded cut: a voucher number cut is another voucher's; the instruction stays SENT, on the to-do list
			return ERPAnswer{}, fmt.Errorf("%w: the ERP's reference is longer than %d characters", errProviderAnswer, maxERPReference)
		}
		return ERPAnswer{Posted: true, Reference: a.Reference}, nil
	case "REJECTED":
		reason := strings.TrimSpace(a.Reason)
		if r := []rune(reason); len(r) > maxERPReason {
			reason = string(r[:maxERPReason-1]) + "…"
		}
		return ERPAnswer{Reason: reason}, nil
	case "PENDING":
		return ERPAnswer{}, errProviderPending
	}
	return ERPAnswer{}, fmt.Errorf("%w: the ERP's status is not POSTED, REJECTED or PENDING", errProviderAnswer)
}

// HTTPEInvoice is the e-invoice provider over HTTP: POST {URL}/fapiao, GET {URL}/fapiao/{fapiao_id}.
type HTTPEInvoice struct{ HTTPProvider }

func (e HTTPEInvoice) answer(a providerAnswer) (EInvoiceAnswer, error) {
	switch a.Status {
	case "ISSUED":
		return EInvoiceAnswer{Issued: true, Number: a.Number, Date: a.Date, EvidenceRef: a.EvidenceRef}, nil
	case "REJECTED":
		return EInvoiceAnswer{Reason: strings.TrimSpace(a.Reason)}, nil
	case "PENDING":
		return EInvoiceAnswer{}, errProviderPending
	}
	return EInvoiceAnswer{}, fmt.Errorf("%w: the provider's status is not ISSUED, REJECTED or PENDING", errProviderAnswer)
}

// providerFapiao is what the provider is sent of a fapiao record: what a fapiao is issued from, not FIN's own record of
// who asked and when (五之二 L5).
type providerFapiao struct {
	FapiaoID       string
	LegalEntityID  string
	DebtorPartyID  string
	Type           string
	BuyerTitle     string
	TaxpayerNumber string
	BuyerAddress   string
	BuyerPhone     string
	BankName       string
	BankAccount    string
	Gross          kernel.Money
	VAT            kernel.Money
	Lines          []finapi.FapiaoLine
	Notes          []finapi.FapiaoCoveredNote
}

func fapiaoOf(r finapi.FapiaoRecord) providerFapiao {
	return providerFapiao{FapiaoID: r.FapiaoID, LegalEntityID: r.LegalEntityID, DebtorPartyID: r.DebtorPartyID, Type: r.Type, BuyerTitle: r.BuyerTitle,
		TaxpayerNumber: r.TaxpayerNumber, BuyerAddress: r.BuyerAddress, BuyerPhone: r.BuyerPhone, BankName: r.BankName, BankAccount: r.BankAccount,
		Gross: r.Gross, VAT: r.VAT, Lines: r.Lines, Notes: r.Notes}
}

func (e HTTPEInvoice) Issue(ctx context.Context, tenant string, record finapi.FapiaoRecord) (EInvoiceAnswer, error) {
	status, body, err := e.do(ctx, http.MethodPost, "/fapiao", tenant, struct {
		TenantID string
		Fapiao   providerFapiao
	}{tenant, fapiaoOf(record)})
	if err != nil {
		return EInvoiceAnswer{}, err
	}
	a, err := decodeAnswer(status, body)
	if err != nil {
		return EInvoiceAnswer{}, err
	}
	return e.answer(a)
}

func (e HTTPEInvoice) Status(ctx context.Context, tenant string, record finapi.FapiaoRecord) (EInvoiceAnswer, bool, error) {
	status, body, err := e.do(ctx, http.MethodGet, "/fapiao/"+url.PathEscape(record.FapiaoID), tenant, nil)
	if err != nil {
		return EInvoiceAnswer{}, false, err
	}
	if status == http.StatusNotFound { // the contract's 404 says UNKNOWN; a router's 404 is no answer (五之二 M1)
		var a providerAnswer
		if json.Unmarshal(body, &a) != nil || strings.TrimSpace(a.Status) != "UNKNOWN" {
			return EInvoiceAnswer{}, false, fmt.Errorf("%w: a 404 without the contract's UNKNOWN", errProviderAnswer)
		}
		return EInvoiceAnswer{}, false, nil
	}
	a, err := decodeAnswer(status, body)
	if err != nil {
		return EInvoiceAnswer{}, false, err
	}
	out, err := e.answer(a) // PENDING is errProviderPending: the delivery stays failed and asks again (五之二 M1)
	return out, err == nil, err
}

// HTTPProviderFromEnv reads a provider's URL and key: <prefix>_URL, an https URL with a host and no query, fragment or
// user; <prefix>_KEY, 32 bytes or more, used as its literal bytes, without blanks at either end (五之二 L2).
func HTTPProviderFromEnv(getenv func(string) string, prefix string) (HTTPProvider, error) {
	raw, key := strings.TrimSpace(getenv(prefix+"_URL")), getenv(prefix+"_KEY")
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil || strings.ContainsAny(raw, "?#") ||
		len(key) < 32 || strings.TrimSpace(key) != key {
		return HTTPProvider{}, fmt.Errorf("%s_URL (https, a host, no query) and %s_KEY (32 bytes or more, no blanks at either end) are needed", prefix, prefix)
	}
	return HTTPProvider{URL: raw, Key: []byte(key)}, nil
}
