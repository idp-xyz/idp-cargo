package http

import (
	"context"
	"log/slog"
	nethttp "net/http"
	"strings"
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
	from   int
	log    ReadLogFunc
	logger *slog.Logger
	queue  chan largeRead
}

func newReadLogger(from int, log ReadLogFunc, logger *slog.Logger, queue int) *readLogger {
	if from < 1 { // the review's L5: an empty answer is no read to log
		from = 1
	}
	l := &readLogger{from: from, log: log, logger: logger, queue: make(chan largeRead, queue)}
	go l.drain()
	return l
}

func (l *readLogger) drain() {
	for r := range l.queue {
		ctx, cancel := context.WithTimeout(httpapi.WithCorrelationID(context.Background(), r.correlation), 5*time.Second)
		l.log(ctx, r.tenant, r.actor, r.route, r.items)
		cancel()
	}
}

// counted counts the items of a GET's successful JSON answer and hands a large read to the queue once it is written.
func (l *readLogger) counted(next nethttp.Handler) nethttp.Handler {
	return nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
		p, ok := identity.PrincipalFrom(r.Context())
		if r.Method != nethttp.MethodGet || !ok {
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
		read := largeRead{tenant: p.TenantID, actor: p.ActorID, route: route, items: c.items.n, correlation: httpapi.CorrelationID(r.Context())}
		select {
		case l.queue <- read:
		default:
			if l.logger != nil {
				l.logger.ErrorContext(r.Context(), "the read log's queue is full: a large read is logged here only", "tenant_id", read.tenant,
					"actor_id", read.actor, "route", read.route, "items", read.items, "correlation_id", read.correlation)
			}
		}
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
