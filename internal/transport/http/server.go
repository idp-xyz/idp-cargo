// Package http is Cargo's inbound HTTP server: routing on the standard library's ServeMux and the middleware every
// request passes, outermost first: a correlation id (X-Correlation-ID, taken when well-formed, else generated),
// recovery from a panic as a 500 problem, an access log, and authentication of the bearer token into the principal
// the contexts' adapters and authorizers read. The contexts register their routes (RegisterHTTP); /healthz and
// /readyz need no token. Errors are RFC 9457 problems (foundation/httpapi).
package http

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"net"
	nethttp "net/http"
	"regexp"
	"strings"
	"time"

	"go.idp.xyz/idp-cargo/internal/foundation/httpapi"
	"go.idp.xyz/idp-cargo/internal/foundation/identity"
)

// Registrar is a context that registers its routes in the route table (httpapi.Routes), of which the OpenAPI document
// is made.
type Registrar interface {
	RegisterHTTP(r *httpapi.Routes)
}

// Table answers the route table of the registrars without serving it: for the OpenAPI document and its test. The
// registrars may be modules that were not opened (a typed nil): registering calls none of their methods.
func Table(registrars ...Registrar) []httpapi.Op {
	r := httpapi.NewRoutes(nil, nil)
	for _, reg := range registrars {
		reg.RegisterHTTP(r)
	}
	return r.Ops()
}

// Config is what the handler needs: the token verifier, a logger, and Ready for /readyz (the database answering, and the
// identity platform's keys read, V2.197).
// OpenAPI, when set, is the document served at /docs/openapi.json, with a page at /docs that shows it and lets a
// reader try the routes with a token of their own (since V2.109); neither needs a token.
type Config struct {
	Verifier identity.Verifier
	Logger   *slog.Logger
	Ready    func(context.Context) error
	OpenAPI  []byte
	// RateLimit (V2.168) limits each tenant and actor, and each tenant; zero, none
	RateLimit RateLimit
	// Now is the limits' clock; nil, the system's
	Now func() time.Time
	// ReadLog (V2.168, 验收标准_阶段9 三之二) hears each GET answering at least ReadsFrom items (1 at least), after the
	// answer is written, from a queue; nil, none
	ReadLog   ReadLogFunc
	ReadsFrom int
	// ReadLogExempt (V2.178's review, M3) are GET paths (or prefixes ending in "/") the read log leaves out: the UI's
	// reads of no one's personal data
	ReadLogExempt []string
	// Inbound (V2.170) is the carriers' receiving end, POST /v1/inbound/{connection_id}/messages: signed by the
	// connection's key, without a bearer token; nil, none
	Inbound nethttp.Handler
	// UIDir (V2.178) is the built web UI's directory, served outside /v1 on the API's origin; empty, none. UIConnect
	// are the origins its pages may connect to besides this one (the identity platform's).
	UIDir     string
	UIConnect []string
	// Docs (V2.178) serves the Swagger page at /docs, which loads its assets from unpkg: for development only.
	// /docs/openapi.json is served whenever OpenAPI is set.
	Docs bool
	// Open (V2.178) are routes outside /v1 that need no token, by pattern: GET /ui-config, and POST /dev/sessions with
	// development tokens.
	Open map[string]nethttp.Handler
}

// docsPage shows the OpenAPI document with Swagger UI, loaded from unpkg at a fixed version; "Authorize" takes a bearer
// token, and "Try it out" sends a request to this server.
const docsPage = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>IDP Cargo API</title>
<link rel="stylesheet" href="https://unpkg.com/swagger-ui-dist@5.17.14/swagger-ui.css">
<style>body{margin:0;background:#fff}</style></head>
<body><div id="api"></div>
<script src="https://unpkg.com/swagger-ui-dist@5.17.14/swagger-ui-bundle.js" crossorigin></script>
<script>window.ui = SwaggerUIBundle({url: "/docs/openapi.json", dom_id: "#api", persistAuthorization: true, tryItOutEnabled: true,
  displayRequestDuration: true, docExpansion: "none", filter: true});</script>
</body></html>
`

// NewHandler builds the handler with every registrar's routes.
func NewHandler(cfg Config, registrars ...Registrar) (nethttp.Handler, error) {
	if cfg.Verifier == nil || cfg.Logger == nil || cfg.Ready == nil {
		return nil, errors.New("http: the handler needs a verifier, a logger and a readiness check")
	}
	api := nethttp.NewServeMux()
	routes := httpapi.NewRoutes(api, principals{})
	for _, r := range registrars {
		r.RegisterHTTP(routes)
	}
	open := nethttp.NewServeMux()
	open.HandleFunc("GET /healthz", func(w nethttp.ResponseWriter, _ *nethttp.Request) {
		httpapi.WriteJSON(w, nethttp.StatusOK, map[string]string{"status": "ok"})
	})
	open.HandleFunc("GET /readyz", func(w nethttp.ResponseWriter, r *nethttp.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := cfg.Ready(ctx); err != nil {
			cfg.Logger.WarnContext(r.Context(), "not ready", "error", err)
			httpapi.WriteProblem(w, r, nethttp.StatusServiceUnavailable, "UNAVAILABLE", "")
			return
		}
		httpapi.WriteJSON(w, nethttp.StatusOK, map[string]string{"status": "ready"})
	})
	if cfg.OpenAPI != nil {
		if cfg.Docs {
			open.HandleFunc("GET /docs", func(w nethttp.ResponseWriter, _ *nethttp.Request) {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.Header().Set("Content-Security-Policy", docsCSP)
				_, _ = w.Write([]byte(docsPage))
			})
		}
		open.HandleFunc("GET /docs/openapi.json", func(w nethttp.ResponseWriter, _ *nethttp.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(cfg.OpenAPI)
		})
	}
	v1 := routed(api)
	var reads *readLogger
	if cfg.ReadLog != nil {
		reads = newReadLogger(cfg.ReadsFrom, cfg.ReadLog, cfg.Logger, 1000)
		reads.exemptPaths = cfg.ReadLogExempt
		v1 = reads.counted(v1)
	}
	open.Handle("/v1/", authenticate(cfg.Verifier, cfg.Logger, limited(cfg.RateLimit, cfg.Now, v1)))
	if cfg.Inbound != nil {
		open.Handle("POST /v1/inbound/{connection_id}/messages", cfg.Inbound)
	}
	for pattern, h := range cfg.Open {
		open.Handle(pattern, h)
	}
	// the paths kept for the API's own pages: never the UI's, a 404 unless a route above takes them (V2.178's review, M4)
	for _, reserved := range []string{"/docs", "/docs/", "/dev", "/dev/"} { // not the other paths' subtrees (the recheck's N3)
		open.Handle(reserved, routed(nethttp.NewServeMux()))
	}
	if cfg.UIDir != "" {
		ui, err := uiHandler(cfg.UIDir, cfg.UIConnect)
		if err != nil {
			return nil, err
		}
		open.Handle("/", ui)
	} else {
		open.Handle("/", routed(nethttp.NewServeMux()))
	}
	return &Handler{Handler: correlate(secured(logRequests(cfg.Logger, recoverPanic(cfg.Logger, open)))), reads: reads}, nil
}

// Handler is the server's handler; Close writes the large reads still queued (V2.168), after the server's shutdown and
// before its database closes.
type Handler struct {
	nethttp.Handler
	reads *readLogger
}

// Close writes the queued reads, or puts them in the error log when ctx ends first.
func (h *Handler) Close(ctx context.Context) {
	if h.reads != nil {
		h.reads.Close(ctx)
	}
}

// principals is the routes' Caller: the verified principal authenticate put on the context.
type principals struct{}

func (principals) Who(ctx context.Context) (string, string, bool) {
	p, ok := identity.PrincipalFrom(ctx)
	return p.TenantID, p.ActorID, ok
}

func (principals) Allowed(ctx context.Context, bc, action string, named bool) bool {
	p, ok := identity.PrincipalFrom(ctx)
	if !ok {
		return false
	}
	if named {
		return identity.AllowedNamed(p, bc, action)
	}
	return identity.Allowed(p, bc, action)
}

var correlationPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{8,64}$`)

// correlate takes a well-formed X-Correlation-ID or makes one, puts it on the context and echoes it.
func correlate(next nethttp.Handler) nethttp.Handler {
	return nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
		id := r.Header.Get("X-Correlation-ID")
		if !correlationPattern.MatchString(id) {
			var b [16]byte
			_, _ = rand.Read(b[:])
			id = hex.EncodeToString(b[:])
		}
		w.Header().Set("X-Correlation-ID", id)
		next.ServeHTTP(w, r.WithContext(httpapi.WithCorrelationID(r.Context(), id)))
	})
}

// status remembers the status a handler wrote.
type status struct {
	nethttp.ResponseWriter
	code    int
	written bool
}

func (s *status) WriteHeader(code int) {
	if !s.written {
		s.code, s.written = code, true
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *status) Write(b []byte) (int, error) {
	if !s.written {
		s.code, s.written = nethttp.StatusOK, true
	}
	return s.ResponseWriter.Write(b)
}

func (s *status) Unwrap() nethttp.ResponseWriter { return s.ResponseWriter }

// Flush passes a flush through to the connection (a handler streaming its response).
func (s *status) Flush() {
	if !s.written {
		s.code, s.written = nethttp.StatusOK, true
	}
	_ = nethttp.NewResponseController(s.ResponseWriter).Flush()
}

// recoverPanic turns a panic into a logged 500 problem. When the handler had written already, the connection is
// aborted instead, so that the client sees a broken response, never a truncated one that looks complete.
func recoverPanic(logger *slog.Logger, next nethttp.Handler) nethttp.Handler {
	return nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
		sw := &status{ResponseWriter: w}
		defer func() {
			v := recover()
			if v == nil {
				return
			}
			if v != nethttp.ErrAbortHandler {
				logger.ErrorContext(r.Context(), "panic", "correlation_id", httpapi.CorrelationID(r.Context()), "path", r.URL.Path, "panic", v)
			}
			if v == nethttp.ErrAbortHandler || sw.written {
				panic(nethttp.ErrAbortHandler)
			}
			httpapi.WriteProblem(sw, r, nethttp.StatusInternalServerError, "INTERNAL", "")
		}()
		next.ServeHTTP(sw, r)
	})
}

// logRequests logs each request: method, route, status, duration, correlation id and the principal's tenant and
// actor (ids only; never bodies, tokens or query strings).
func logRequests(logger *slog.Logger, next nethttp.Handler) nethttp.Handler {
	return nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
		start := time.Now()
		sw := &status{ResponseWriter: w}
		var who identity.Principal
		done := false
		defer func() { // also when the response is aborted
			code := sw.code
			switch {
			case !done:
				code = 0 // aborted: no complete response
			case !sw.written:
				code = nethttp.StatusOK
			}
			logger.InfoContext(r.Context(), "request", "method", r.Method, "path", r.URL.Path, "status", code, "duration_ms",
				time.Since(start).Milliseconds(), "correlation_id", httpapi.CorrelationID(r.Context()), "tenant_id", who.TenantID, "actor_id", who.ActorID)
		}()
		next.ServeHTTP(sw, r.WithContext(context.WithValue(r.Context(), seenKey{}, &who)))
		done = true
	})
}

type seenKey struct{}

// authenticate verifies the bearer token into the principal on the context (401 otherwise).
func authenticate(v identity.Verifier, logger *slog.Logger, next nethttp.Handler) nethttp.Handler {
	return nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
		// V2.167 (验收标准_阶段9 二 5, 二之二 L5): each failed authentication logged, a missing token too, with a fixed
		// category, the cause cut short and the request's correlation id; never the token
		failed := func(category, cause string) {
			if logger == nil {
				return
			}
			if len(cause) > 200 {
				cause = cause[:200] + "…"
			}
			logger.WarnContext(r.Context(), "authentication failed", "category", category, "cause", cause, "path", r.URL.Path, "remote", r.RemoteAddr,
				"correlation_id", httpapi.CorrelationID(r.Context()))
		}
		scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" {
			failed("NO_BEARER_TOKEN", "")
			httpapi.WriteProblem(w, r, nethttp.StatusUnauthorized, "UNAUTHENTICATED", "send a bearer token")
			return
		}
		p, err := v.Verify(r.Context(), strings.TrimSpace(token))
		if errors.Is(err, identity.ErrNotReady) { // nothing said of the token: a 401 would sign the person out (V2.197's recheck, R6)
			if logger != nil { // not "authentication failed", which is watched as a sign of an attack
				logger.WarnContext(r.Context(), "no token can be checked yet", "error", err, "path", r.URL.Path, "correlation_id", httpapi.CorrelationID(r.Context()))
			}
			w.Header().Set("Retry-After", "2")
			httpapi.WriteProblem(w, r, nethttp.StatusServiceUnavailable, "UNAVAILABLE", "the identity platform's keys are not read yet")
			return
		}
		if err != nil {
			failed("INVALID_TOKEN", strings.TrimPrefix(err.Error(), identity.ErrInvalidToken.Error()+": "))
			httpapi.WriteProblem(w, r, nethttp.StatusUnauthorized, "UNAUTHENTICATED", "the bearer token is not valid")
			return
		}
		if seen, ok := r.Context().Value(seenKey{}).(*identity.Principal); ok {
			*seen = p
		}
		next.ServeHTTP(w, r.WithContext(identity.WithPrincipal(r.Context(), p)))
	})
}

// routed answers a request no route takes, or takes with another method, with a problem (404 or 405 with Allow)
// instead of the mux's plain text.
func routed(mux *nethttp.ServeMux) nethttp.Handler {
	return nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
		if _, pattern := mux.Handler(r); pattern != "" {
			mux.ServeHTTP(w, r)
			return
		}
		probe := &headerOnly{header: nethttp.Header{}}
		h, _ := mux.Handler(r)
		h.ServeHTTP(probe, r)
		if probe.code == nethttp.StatusMethodNotAllowed {
			w.Header().Set("Allow", probe.header.Get("Allow"))
			httpapi.WriteProblem(w, r, nethttp.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "")
			return
		}
		httpapi.WriteProblem(w, r, nethttp.StatusNotFound, "NOT_FOUND", "no such resource")
	})
}

// headerOnly records what the mux's not-found or method-not-allowed handler writes, and drops its body.
type headerOnly struct {
	header nethttp.Header
	code   int
}

func (h *headerOnly) Header() nethttp.Header      { return h.header }
func (h *headerOnly) Write(b []byte) (int, error) { return len(b), nil }
func (h *headerOnly) WriteHeader(code int)        { h.code = code }

// Server is an http.Server with Cargo's timeouts. Requests run under base: cancelling it cancels the requests in
// flight (and their database work), as a shutdown that ran out of time does.
func Server(addr string, h nethttp.Handler, logger *slog.Logger, base context.Context) *nethttp.Server {
	return &nethttp.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second,
		IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 64 << 10, ErrorLog: slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
		BaseContext: func(net.Listener) context.Context { return base }}
}
