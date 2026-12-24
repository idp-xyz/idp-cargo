package bootstrap

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// A walk drives cargo-api over HTTP alone, as people of the job roles would (stage 3's acceptance 4 and stage 4's, the
// owner's acceptance criteria in 验收标准_阶段4_执行中的异常.md): every step is a request with a role's token; nothing is
// written to the database and no module is called in process. The stage 4 scenarios are walks (walk_stage4.go): the
// acceptance tests run them against a test server, and the trial environment (tools/demo/trial.sh stage4) runs the same
// walks against its server, so that what the owner tries is what the tests check.
//
// A walk stops at the first request that fails and remembers the failure (Err); the checks of the owner's figures are
// recorded as they hold or not (Failed), and told on Out as a person reads them.

// M is a JSON object of a request body.
type M = map[string]any

// Walk is one walk of a tenant through the API.
type Walk struct {
	Base   string    // the API's root URL
	Tenant string    // the tenant every token is minted for
	At     time.Time // the walk's start in business time; its steps are hours after it
	Mint   func(person string, roles []string) (string, error)
	Client *http.Client
	Out    io.Writer // the checks as they are made, for a person to read; nil: none
	Keys   string    // the prefix of the walk's Idempotency-Keys
	// Settle (V2.166) has the worker handle what the walk's tenant has done so far: its events through the subscriptions,
	// and its schedule; nil, the walk waits for a worker that serves its tenant (the trial's), up to settleWait.
	Settle func()

	movement map[string]string // the service scope a house's order states, by house (V2.143); none: the order states none
	transit  []string          // C-A1's flights through a transit point, as [first flight, the point's IATA code, onward flight] (V2.147); none: direct

	n      int
	err    error
	tokens map[string]string
	failed []string
}

// Err is the first request that failed, if any.
func (w *Walk) Err() error { return w.err }

// Failed are the checks that did not hold.
func (w *Walk) Failed() []string { return w.failed }

// Done is the walk's outcome: its first failed request, or the checks that did not hold.
func (w *Walk) Done() error {
	switch {
	case w.err != nil:
		return w.err
	case len(w.failed) > 0:
		return fmt.Errorf("walk: %d checks did not hold: %s", len(w.failed), strings.Join(w.failed, "; "))
	}
	return nil
}

// fail stops the walk at its first failure.
func (w *Walk) fail(err error) {
	if w.err == nil {
		w.err = err
	}
}

func (w *Walk) say(format string, a ...any) {
	if w.Out != nil {
		fmt.Fprintf(w.Out, format+"\n", a...)
	}
}

// check records one of the owner's acceptance points: it holds, or what was seen instead.
func (w *Walk) check(point string, ok bool, seen string, a ...any) {
	if w.err != nil {
		return
	}
	if ok {
		w.say("  ✓ %s", point)
		return
	}
	got := fmt.Sprintf(seen, a...)
	w.failed = append(w.failed, point+": "+got)
	w.say("  ✗ %s: %s", point, got)
}

// as is the token of a person holding the roles' default permissions.
func (w *Walk) as(person string, roles ...string) string {
	key := person + "/" + strings.Join(roles, ",")
	if tok, ok := w.tokens[key]; ok {
		return tok
	}
	if w.tokens == nil {
		w.tokens = map[string]string{}
	}
	tok, err := w.Mint(person, roles)
	if err != nil {
		w.fail(fmt.Errorf("walk: a token for %s: %w", person, err))
		return ""
	}
	w.tokens[key] = tok
	return tok
}

// hours is the business time h hours after the walk's start, in RFC 3339.
func (w *Walk) hours(h int) string {
	return w.At.Add(time.Duration(h) * time.Hour).Format(time.RFC3339)
}

// answer is an API response.
type answer struct {
	status int
	etag   string
	body   map[string]any
}

func (w *Walk) do(method, path, tok, key, ifMatch string, body any) answer {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			w.fail(err)
			return answer{}
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, strings.TrimRight(w.Base, "/")+path, reader)
	if err != nil {
		w.fail(err)
		return answer{}
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		req.Header.Set("Idempotency-Key", key)
	}
	if ifMatch != "" {
		req.Header.Set("If-Match", ifMatch)
	}
	client := w.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		w.fail(fmt.Errorf("walk: %s %s: %w", method, path, err))
		return answer{}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		w.fail(err)
		return answer{}
	}
	out := answer{status: resp.StatusCode, etag: resp.Header.Get("ETag"), body: map[string]any{}}
	if len(raw) > 0 {
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			w.fail(fmt.Errorf("walk: %s %s: %d %s", method, path, resp.StatusCode, raw))
			return out
		}
		if m, ok := v.(map[string]any); ok {
			out.body = m
		} else {
			out.body = map[string]any{"items": v}
		}
	}
	return out
}

// get reads a resource; the walk stops unless it is there.
func (w *Walk) get(tok, path string) map[string]any {
	if w.err != nil {
		return map[string]any{}
	}
	r := w.do("GET", path, tok, "", "", nil)
	if w.err == nil && r.status != 200 {
		w.fail(fmt.Errorf("walk: GET %s: %d %v", path, r.status, r.body))
	}
	return r.body
}

// status reads a resource and answers its status only (a read refused is no failure of the walk).
func (w *Walk) status(tok, path string) int {
	if w.err != nil {
		return 0
	}
	return w.do("GET", path, tok, "", "", nil).status
}

// etag reads a resource's ETag.
func (w *Walk) etag(tok, path string) string {
	if w.err != nil {
		return ""
	}
	r := w.do("GET", path, tok, "", "", nil)
	if w.err == nil && (r.status != 200 || r.etag == "") {
		w.fail(fmt.Errorf("walk: GET %s: %d %v", path, r.status, r.body))
	}
	return r.etag
}

func (w *Walk) key() string {
	w.n++
	return fmt.Sprintf("%s%d", w.Keys, w.n)
}

// send sends a command with the key given and answers whatever the API answers; ifMatch "GET <path>" sends the ETag
// that path reads now.
func (w *Walk) send(tok, path, ifMatch, key string, body M) answer {
	if w.err != nil {
		return answer{body: map[string]any{}}
	}
	if rest, ok := strings.CutPrefix(ifMatch, "GET "); ok {
		ifMatch = w.etag(tok, rest)
	}
	return w.do("POST", path, tok, key, ifMatch, body)
}

// walkRetries is how many times a write whose version is read fresh is sent again after a 409 (V2.174; 验收标准_阶段10
// 四 2): the live worker may write the same object between the read and the write (the trial's stage 8 walk, V2.170).
const walkRetries = 3

// post sends a command with a fresh key; the walk stops unless it succeeds. A write whose version is read fresh
// ("GET <path>") that meets a 409 reads the version again and is sent again, at most walkRetries times.
func (w *Walk) post(tok, path, ifMatch string, body M) map[string]any {
	r := w.send(tok, path, ifMatch, w.key(), body)
	retried := false
	for retry := 1; retry <= walkRetries && w.err == nil && r.status == http.StatusConflict && strings.HasPrefix(ifMatch, "GET "); retry++ {
		w.say("  （%s 碰到版本冲突，重读版本号再写，第 %d 次）", path, retry)
		r = w.send(tok, path, ifMatch, w.key(), body)
		retried = true
	}
	// a refresh the live worker made between the read and the write leaves nothing to refresh (V2.181's evidence: the
	// stage 8 walk's HA2 refresh met the worker's own): the write the walk wanted is there
	if detail, _ := r.body["detail"].(string); w.err == nil && retried && r.status == http.StatusUnprocessableEntity && strings.Contains(detail, "_NOTHING_TO_REFRESH") {
		w.say("  （工作进程已经刷新过，不用再写）")
		return r.body
	}
	if w.err == nil && r.status != 200 && r.status != 201 {
		w.fail(fmt.Errorf("walk: POST %s: %d %v", path, r.status, r.body))
	}
	return r.body
}

// refused sends a command that is to be refused with the status, and answers the refusal; the walk stops otherwise.
func (w *Walk) refused(what, tok, path, ifMatch string, body M, status int) map[string]any {
	r := w.send(tok, path, ifMatch, w.key(), body)
	if w.err == nil && r.status != status {
		w.fail(fmt.Errorf("walk: %s: POST %s answered %d %v, not %d", what, path, r.status, r.body, status))
	}
	return r.body
}

// The parts of request bodies.
func loc(code string) M    { return M{"scheme": "UNLOCODE", "code": code} }
func iataAt(code string) M { return M{"scheme": "IATA", "code": code} }
func jcny(minor int64) M   { return M{"currency": "CNY", "minor": minor} }
func kgm(amount int64) M   { return M{"unit": "KGM", "amount": amount} }
func evidenceAt(source, ref, at string) M {
	return M{"source": source, "reference": ref, "occurred_at": at}
}

// dig reads a value in a JSON answer by its keys and indexes.
func dig(v any, path ...any) any {
	for _, p := range path {
		switch k := p.(type) {
		case string:
			m, _ := v.(map[string]any)
			v = m[k]
		case int:
			s, _ := v.([]any)
			if k >= len(s) {
				return nil
			}
			v = s[k]
		}
	}
	return v
}

// minor reads an amount's minor units in a JSON answer (zero when there is none).
func minor(v any, path ...any) int64 {
	f, _ := dig(v, append(path, "minor")...).(float64)
	return int64(f)
}

// number reads a JSON number.
func number(v any, path ...any) int64 {
	f, _ := dig(v, path...).(float64)
	return int64(f)
}

// items reads a JSON list.
func items(v any, path ...any) []any {
	s, _ := dig(v, path...).([]any)
	return s
}

// mail answers the evidence reference of an e-mail with the carrier about name, captured at the hour (V2.161;
// 验收标准_阶段8 九 7): uploaded first, a small e-mail of its own, when the API has an evidence store; without one, a
// reference recorded as given, as before.
func (w *Walk) mail(name string, hour int) M { return w.upload("BOOK", name, hour) }

// seaMail is mail for SEA: a master bill's file, which SEA checks against the evidence store as BOOK does its answers
// (V2.183's review, M3).
func (w *Walk) seaMail(name string, hour int) M { return w.upload("SEA", name, hour) }

// upload is mail for a module's evidence.
func (w *Walk) upload(module, name string, hour int) M {
	fallback := M{"sha256": fmt.Sprintf("%x", sha256.Sum256([]byte(name))), "storage_id": "mail/" + name + ".eml", "media_type": "message/rfc822",
		"captured_at": w.hours(hour)}
	if w.err != nil {
		return fallback
	}
	body := "From: bookings@carrier.example\r\nTo: ops@forwarder.example\r\nDate: " + w.At.Add(time.Duration(hour)*time.Hour).Format(time.RFC1123Z) +
		"\r\nSubject: " + name + "\r\n\r\n" + name + " for tenant " + w.Tenant + ".\r\n"
	req, err := http.NewRequest("POST", strings.TrimRight(w.Base, "/")+"/v1/evidence-files?module="+module, strings.NewReader(body))
	if err != nil {
		w.fail(err)
		return fallback
	}
	req.Header.Set("Authorization", "Bearer "+w.as("otto", "ops"))
	req.Header.Set("Content-Type", "message/rfc822")
	client := w.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		w.fail(fmt.Errorf("walk: upload %s: %w", name, err))
		return fallback
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusServiceUnavailable {
		return fallback
	}
	var f struct {
		StorageID string `json:"storage_id"`
		SHA256    string `json:"sha256"`
		MediaType string `json:"media_type"`
	}
	if err = json.NewDecoder(resp.Body).Decode(&f); err != nil || resp.StatusCode != http.StatusCreated {
		w.fail(fmt.Errorf("walk: upload %s: %d %v", name, resp.StatusCode, err))
		return fallback
	}
	return M{"sha256": f.SHA256, "storage_id": f.StorageID, "media_type": f.MediaType, "captured_at": w.hours(hour)}
}

// settleWait is how long a walk without Settle waits for the worker (the trial's checks every 30 seconds).
const settleWait = 150 * time.Second

// settled waits until done answers true: it has the worker settle the tenant first (Settle), or, without Settle, asks
// again every 3 seconds until settleWait. It answers the last answer.
func (w *Walk) settled(done func() bool) bool {
	if w.err != nil {
		return false
	}
	if w.Settle != nil {
		for range 3 {
			w.Settle()
			if done() {
				return true
			}
		}
		return done()
	}
	for until := time.Now().Add(settleWait); time.Now().Before(until); time.Sleep(3 * time.Second) {
		if done() {
			return true
		}
	}
	return done()
}
