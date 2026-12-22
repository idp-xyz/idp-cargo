package http

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	nethttp "net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"go.idp.xyz/idp-cargo/internal/foundation/identity"
)

// 验收标准_阶段9 三之二 (V2.168's review, M3): the elements of every array of an answer, at any depth, strings skipped
// with their escapes, however the answer is cut into writes.
func TestAnAnswersArraysAreCounted(t *testing.T) {
	for text, want := range map[string]int{
		`[]`: 0, `{}`: 0, `[1,2,3]`: 3, `{"a":[1,2],"b":{"c":[{"d":[1]},{}]}}`: 5, `[[1,2],[3]]`: 5,
		`{"s":"[1,2,3]","t":["a\"],[","b"]}`: 2, `[true, false, null, -1.5e3, "x"]`: 5, ` [ { "k" : [ ] } , 7 ] `: 2,
	} {
		for _, cut := range []int{1, 2, 7, len(text)} {
			var a arrayCounter
			for i := 0; i < len(text); i += cut {
				a.feed([]byte(text[i:min(i+cut, len(text))]))
			}
			if a.n != want {
				t.Errorf("%s cut by %d: %d, want %d", text, cut, a.n, want)
			}
		}
	}
}

// 三之二 1 and 2 (M2, L3, L5): a GET's successful JSON answer of the threshold or more is logged with the route's
// pattern, whatever handler wrote it, after it is written; a slow log never holds the answer, a full queue goes to the
// error log; smaller answers, other methods and failures are not logged.
func TestLargeReadsAreLoggedAfterTheAnswer(t *testing.T) {
	type logged struct {
		tenant, actor, route string
		items                int
	}
	var mu sync.Mutex
	var seen []logged
	release := make(chan struct{})
	slow := func(_ context.Context, tenant, actor, route string, items int) {
		<-release
		mu.Lock()
		seen = append(seen, logged{tenant, actor, route, items})
		mu.Unlock()
	}
	var errs bytes.Buffer
	l := newReadLogger(3, slow, slog.New(slog.NewJSONHandler(&errs, nil)), 1) // a small queue, to see it full
	mux := nethttp.NewServeMux()
	mux.HandleFunc("GET /v1/legacy/{id}/lines", func(w nethttp.ResponseWriter, r *nethttp.Request) { // a handler of its own, writing in pieces
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"lines":[{"n":1},`))
		_, _ = w.Write([]byte(`{"n":2},{"n":3}],"total":3}`))
	})
	mux.HandleFunc("GET /v1/small", func(w nethttp.ResponseWriter, _ *nethttp.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]int{1, 2})
	})
	mux.HandleFunc("GET /v1/failing", func(w nethttp.ResponseWriter, _ *nethttp.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(nethttp.StatusNotFound)
		_, _ = w.Write([]byte(`{"errors":[1,2,3,4]}`))
	})
	mux.HandleFunc("POST /v1/legacy/{id}/lines", func(w nethttp.ResponseWriter, _ *nethttp.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[1,2,3,4]`))
	})
	h := l.counted(routed(mux))
	call := func(method, path string) time.Duration {
		r := httptest.NewRequest(method, path, nil)
		r = r.WithContext(identity.WithPrincipal(context.Background(), identity.Principal{TenantID: "T1", ActorID: "alice"}))
		began := time.Now()
		h.ServeHTTP(httptest.NewRecorder(), r)
		return time.Since(began)
	}
	for _, path := range []string{"/v1/small", "/v1/failing"} {
		call("GET", path)
	}
	call("POST", "/v1/legacy/7/lines")
	if took := call("GET", "/v1/legacy/7/lines"); took > time.Second { // taken by the drain, which waits on the slow log
		t.Fatalf("a slow log held the answer %s", took)
	}
	for deadline := time.Now().Add(5 * time.Second); len(l.queue) > 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the drain took nothing")
		}
	}
	call("GET", "/v1/legacy/8/lines") // queued behind the slow one
	call("GET", "/v1/legacy/9/lines") // the queue is full
	if !strings.Contains(errs.String(), "the read log's queue is full") || !strings.Contains(errs.String(), `"items":3`) {
		t.Fatalf("a full queue: %s", errs.String())
	}
	close(release)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		mu.Lock()
		n := len(seen)
		mu.Unlock()
		if n == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the reads logged: %+v", seen)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if seen[0] != (logged{"T1", "alice", "GET /v1/legacy/{id}/lines", 3}) {
		t.Fatalf("the read logged: %+v", seen[0])
	}
	if newReadLogger(0, slow, nil, 1).from != 1 {
		t.Fatal("a threshold of 0")
	}
}
