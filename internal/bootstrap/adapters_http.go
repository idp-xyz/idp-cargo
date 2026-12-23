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

	finapi "go.idp.xyz/idp-cargo/internal/contexts/fin/api"
)

// The ERP and e-invoice providers over HTTP (V2.173; 验收标准_阶段10_收尾余项.md 三): Cargo's own contracts
// (docs/api/erp-adapter.md, docs/api/einvoice-adapter.md), which the chosen provider or the tenant's integration layer
// implements, so that a provider is connected without a change to Cargo. Each request is signed with HMAC-SHA256 of the
// timestamp, the method, the path and the body, each on its own line; the answer's status is final (POSTED or ISSUED,
// REJECTED) or PENDING, which leaves the instruction or the fapiao to the worker's next check. A timeout or a 5xx is no
// answer: the worker sends again, and the contract requires the provider to answer the same id the same way.

// errProviderPending is a provider's PENDING: the worker asks again at its next check.
var errProviderPending = errors.New("the provider has not answered yet (PENDING)")

// HTTPProvider is a provider's base URL and key.
type HTTPProvider struct {
	URL    string // https
	Key    []byte // 32 bytes or more
	Client *http.Client
	Now    func() time.Time
}

// ProviderSignature signs a request: HMAC-SHA256 with the key of "<timestamp>\n<method>\n<path>\n<body>".
func ProviderSignature(key []byte, timestamp, method, path string, body []byte) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(timestamp + "\n" + method + "\n" + path + "\n"))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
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
	req.Header.Set("X-Cargo-Signature", ProviderSignature(h.Key, ts, method, u.EscapedPath(), raw))
	client := h.Client
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	c := *client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return errors.New("the provider redirected: refused") }
	res, err := c.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	out, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return 0, nil, err
	}
	if res.StatusCode >= 500 {
		return res.StatusCode, nil, fmt.Errorf("the provider answered %d", res.StatusCode)
	}
	return res.StatusCode, out, nil
}

// providerAnswer is the contracts' answer.
type providerAnswer struct {
	Status      string `json:"status"`
	Reference   string `json:"reference"`
	Number      string `json:"number"`
	Date        string `json:"date"`
	EvidenceRef string `json:"evidence_ref"`
	Reason      string `json:"reason"`
}

func decodeAnswer(status int, body []byte) (providerAnswer, error) {
	if status != http.StatusOK {
		return providerAnswer{}, fmt.Errorf("the provider answered %d: %s", status, cut(string(body), 200))
	}
	var a providerAnswer
	if err := json.Unmarshal(body, &a); err != nil {
		return providerAnswer{}, fmt.Errorf("the provider's answer: %w", err)
	}
	return a, nil
}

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
		return ERPAnswer{Posted: true, Reference: strings.TrimSpace(a.Reference)}, nil
	case "REJECTED":
		return ERPAnswer{Reason: strings.TrimSpace(a.Reason)}, nil
	case "PENDING":
		return ERPAnswer{}, errProviderPending
	}
	return ERPAnswer{}, fmt.Errorf("the ERP's status %q is not POSTED, REJECTED or PENDING", a.Status)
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
	return EInvoiceAnswer{}, fmt.Errorf("the provider's status %q is not ISSUED, REJECTED or PENDING", a.Status)
}

func (e HTTPEInvoice) Issue(ctx context.Context, tenant string, record finapi.FapiaoRecord) (EInvoiceAnswer, error) {
	status, body, err := e.do(ctx, http.MethodPost, "/fapiao", tenant, struct {
		TenantID string
		Fapiao   finapi.FapiaoRecord
	}{tenant, record})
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
	if status == http.StatusNotFound {
		return EInvoiceAnswer{}, false, nil
	}
	a, err := decodeAnswer(status, body)
	if err != nil {
		return EInvoiceAnswer{}, false, err
	}
	out, err := e.answer(a)
	if errors.Is(err, errProviderPending) {
		return EInvoiceAnswer{}, true, nil // held, not issued yet: the worker waits
	}
	return out, err == nil, err
}

// HTTPProviderFromEnv reads a provider's URL and key: <prefix>_URL (https) and <prefix>_KEY (32 bytes or more).
func HTTPProviderFromEnv(getenv func(string) string, prefix string) (HTTPProvider, error) {
	u, key := strings.TrimSpace(getenv(prefix+"_URL")), getenv(prefix+"_KEY")
	if !strings.HasPrefix(u, "https://") || len(key) < 32 {
		return HTTPProvider{}, fmt.Errorf("%s_URL (https) and %s_KEY (32 bytes or more) are needed", prefix, prefix)
	}
	return HTTPProvider{URL: u, Key: []byte(key)}, nil
}
