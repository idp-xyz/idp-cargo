package http

import (
	"context"
	"log/slog"
	nethttp "net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.idp.xyz/idp-cargo/internal/foundation/httpapi"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
)

// The log of large reads (V2.168; 验收标准_阶段9_试点前.md 三 3 and 三之二): every successful GET answer of /v1 in JSON,
// counted as it is written, without keeping it: the elements of all its arrays, at any depth, so that a list one level
// down or a legacy route's answer counts as well as a query's. An answer of ReadsFrom items or more is handed, once it
// is written, to a queue of 1000 that one goroutine drains on its own timeout; a full queue puts the read in the error
// log instead, so that none is lost without a trace.

// ReadLogFunc logs a large read: the tenant, the actor, the route's pattern and how many items.
type ReadLogFunc func(ctx context.Context, tenant, actor, route string, items int)

type largeRead struct {
	tenant, actor, route, correlation string
	items                             int
}

type readLogger struct {
	from      int
	log       ReadLogFunc
	logger    *slog.Logger
	queue     chan largeRead
	mu        sync.Mutex // guards closed against the queue's closing
	closed    bool
	abandoned atomic.Bool // Close ran out of time: what is left goes to the error log
	done      chan struct{}
	// exemptPaths are left out of the log: a path, or a prefix ending in "/" (V2.178)
	exemptPaths []string
}

func newReadLogger(from int, log ReadLogFunc, logger *slog.Logger, queue int) *readLogger {
	if from < 1 { // the review's L5: an empty answer is no read to log
		from = 1
	}
	l := &readLogger{from: from, log: log, logger: logger, queue: make(chan largeRead, queue), done: make(chan struct{})}
	go l.drain()
	return l
}

func (l *readLogger) drain() {
	defer close(l.done)
	for r := range l.queue {
		if l.abandoned.Load() {
			l.errorLog(context.Background(), "the server stopped before the read log was written: a large read is logged here only", r)
			continue
		}
		ctx, cancel := context.WithTimeout(httpapi.WithCorrelationID(context.Background(), r.correlation), 5*time.Second)
		l.log(ctx, r.tenant, r.actor, r.route, r.items)
		cancel()
	}
}

func (l *readLogger) errorLog(ctx context.Context, msg string, r largeRead) {
	if l.logger != nil {
		l.logger.ErrorContext(ctx, msg, "tenant_id", r.tenant, "actor_id", r.actor, "route", r.route, "items", r.items, "correlation_id", r.correlation)
	}
}

// enqueue hands a read to the drain; a full queue, or a closed one, puts it in the error log.
func (l *readLogger) enqueue(ctx context.Context, r largeRead) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		l.errorLog(ctx, "the read log is closed: a large read is logged here only", r)
		return
	}
	select {
	case l.queue <- r:
	default:
		l.errorLog(ctx, "the read log's queue is full: a large read is logged here only", r)
	}
}

// Close stops taking reads and waits for the queued ones to be written (the recheck's N1); when ctx ends first, those
// left go to the error log. The server calls it after its own shutdown, before the database closes.
func (l *readLogger) Close(ctx context.Context) {
	l.mu.Lock()
	if !l.closed {
		l.closed = true
		close(l.queue)
	}
	l.mu.Unlock()
	select {
	case <-l.done:
	case <-ctx.Done():
		l.abandoned.Store(true)
		<-l.done // the read being written ends within its own 5 seconds
	}
}

// counted counts the items of a GET's successful JSON answer and hands a large read to the queue once it is written.
// exempt reports whether a path is one of the reads the log leaves out (V2.178's review, M3): the UI's own reads of
// no one's personal data (who am I, the enumerations, the reference data), whose arrays are not personal records.
func (l *readLogger) exempt(path string) bool {
	for _, p := range l.exemptPaths {
		if path == p || (strings.HasSuffix(p, "/") && strings.HasPrefix(path, p)) {
			return true
		}
	}
	return false
}

func (l *readLogger) counted(next nethttp.Handler) nethttp.Handler {
	return nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
		p, ok := identity.PrincipalFrom(r.Context())
		if r.Method != nethttp.MethodGet || !ok || l.exempt(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		c := &countingWriter{ResponseWriter: w}
		next.ServeHTTP(c, r)
		if !c.json || c.items.n < l.from {
			return
		}
		route := r.Pattern // set by the mux on this request (routed hands it on as it is)
		if route == "" {
			route = r.Method + " " + r.URL.Path
		}
		l.enqueue(r.Context(), largeRead{tenant: p.TenantID, actor: p.ActorID, route: route, items: c.items.n, correlation: httpapi.CorrelationID(r.Context())})
	})
}

// countingWriter counts a 200 JSON answer's array elements as it passes.
type countingWriter struct {
	nethttp.ResponseWriter
	wrote bool
	json  bool
	items arrayCounter
}

func (c *countingWriter) WriteHeader(code int) {
	if !c.wrote {
		c.wrote = true
		c.json = code == nethttp.StatusOK && strings.HasPrefix(c.Header().Get("Content-Type"), "application/json")
	}
	c.ResponseWriter.WriteHeader(code)
}

func (c *countingWriter) Write(b []byte) (int, error) {
	if !c.wrote {
		c.WriteHeader(nethttp.StatusOK)
	}
	if c.json {
		c.items.feed(b)
	}
	return c.ResponseWriter.Write(b)
}

// Unwrap lets http.NewResponseController reach the writer underneath (the recheck's N2).
func (c *countingWriter) Unwrap() nethttp.ResponseWriter { return c.ResponseWriter }

func (c *countingWriter) Flush() {
	if f, ok := c.ResponseWriter.(nethttp.Flusher); ok {
		f.Flush()
	}
}

// arrayCounter counts the elements of every array of a JSON text fed to it in pieces: an element starts at the first
// character of a value after "[" or ",", strings skipped with their escapes.
type arrayCounter struct {
	n        int
	stack    []byte // '[' or '{' per open container
	inString bool
	escaped  bool
	expect   bool // an array's next value may start
}

func (a *arrayCounter) feed(b []byte) {
	for _, ch := range b {
		if a.inString {
			switch {
			case a.escaped:
				a.escaped = false
			case ch == '\\':
				a.escaped = true
			case ch == '"':
				a.inString = false
			}
			continue
		}
		switch ch {
		case ' ', '\t', '\n', '\r':
			continue
		case ']', '}':
			if len(a.stack) > 0 {
				a.stack = a.stack[:len(a.stack)-1]
			}
			a.expect = false
			continue
		case ',':
			a.expect = len(a.stack) > 0 && a.stack[len(a.stack)-1] == '['
			continue
		case ':':
			continue
		}
		if a.expect { // a value starts inside an array
			a.n++
			a.expect = false
		}
		switch ch {
		case '[':
			a.stack = append(a.stack, '[')
			a.expect = true
		case '{':
			a.stack = append(a.stack, '{')
		case '"':
			a.inString = true
		}
	}
}
