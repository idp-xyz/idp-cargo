package http

import (
	"errors"
	"fmt"
	"io/fs"
	nethttp "net/http"
	"os"
	"path"
	"strings"

	"go.idp.xyz/idp-cargo/internal/foundation/httpapi"
)

// The web UI (V2.178, 验收标准_阶段11_界面.md 九 1): cargo-api serves the built single-page application from a directory,
// on the API's own origin, so that the browser needs no CORS. A file is served as it is; a path the UI routes in the
// browser (no extension, no file) answers index.html; a path with an extension and no file is a 404. The directory is
// opened as an os.Root, so that neither ".." nor a symbolic link leaves it, and a name with a hidden segment is never
// served. index.html is revalidated on every load; the hashed files under assets/ are kept a year.

// uiCSP is the UI pages' content security policy: everything from this origin only, the identity platform's origin
// added to connect-src for the login's token requests.
func uiCSP(connect []string) string {
	var src strings.Builder
	src.WriteString("'self'")
	for _, c := range connect {
		if c = strings.TrimSpace(c); c != "" {
			src.WriteString(" " + c)
		}
	}
	// style-src allows inline styles: idp-ui's Radix components inject <style> elements (V2.178's review, L1)
	return "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; font-src 'self'; connect-src " + src.String() +
		"; object-src 'none'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'"
}

// uiHandler serves the UI's directory.
func uiHandler(dir string, connect []string) (nethttp.Handler, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("http: the UI directory: %w", err)
	}
	if info, err := root.Stat("index.html"); err != nil || info.IsDir() {
		return nil, fmt.Errorf("http: the UI directory %s has no index.html", dir)
	}
	files, csp := root.FS(), uiCSP(connect)
	return nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
		if r.Method != nethttp.MethodGet && r.Method != nethttp.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			httpapi.WriteProblem(w, r, nethttp.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "")
			return
		}
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name == "" {
			name = "index.html"
		}
		hidden := false
		for seg := range strings.SplitSeq(name, "/") {
			hidden = hidden || strings.HasPrefix(seg, ".")
		}
		info, err := fs.Stat(files, name)
		switch {
		case hidden || !fs.ValidPath(name):
			httpapi.WriteProblem(w, r, nethttp.StatusNotFound, "NOT_FOUND", "no such resource")
			return
		case err == nil && !info.IsDir():
		case staticExt[strings.ToLower(path.Ext(name))] || strings.HasPrefix(name, "assets/") || (err != nil && !errors.Is(err, fs.ErrNotExist)):
			httpapi.WriteProblem(w, r, nethttp.StatusNotFound, "NOT_FOUND", "no such resource")
			return
		default: // a route the UI takes in the browser
			name = "index.html"
		}
		f, err := files.Open(name)
		if err != nil {
			httpapi.WriteProblem(w, r, nethttp.StatusNotFound, "NOT_FOUND", "no such resource")
			return
		}
		defer f.Close()
		info, err = f.Stat()
		content, seeks := f.(interface {
			Read([]byte) (int, error)
			Seek(int64, int) (int64, error)
		})
		if err != nil || !seeks {
			httpapi.WriteProblem(w, r, nethttp.StatusInternalServerError, "INTERNAL", "")
			return
		}
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		if strings.HasPrefix(name, "assets/") {
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			h.Set("Cache-Control", "no-cache")
		}
		nethttp.ServeContent(w, r, name, info.ModTime(), content)
	}), nil
}

// staticExt are the extensions of the UI's own files: a missing one is a 404, while any other path without a file is
// a route the UI takes in the browser, a dot in it or not (/parties/acme.cn; V2.178's review, L5).
var staticExt = map[string]bool{".js": true, ".mjs": true, ".css": true, ".map": true, ".html": true, ".json": true, ".txt": true, ".xml": true,
	".webmanifest": true, ".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".svg": true, ".ico": true, ".webp": true, ".avif": true,
	".woff": true, ".woff2": true, ".ttf": true, ".otf": true, ".wasm": true, ".pdf": true}

// secured sets the headers every answer carries (V2.178, 九 2): no MIME sniffing, no referrer, never in a frame.
func secured(next nethttp.Handler) nethttp.Handler {
	return nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}

// docsCSP lets the development page /docs load Swagger UI from unpkg (V2.178, 九 3: the page is served only for
// development).
const docsCSP = "default-src 'self'; script-src 'self' 'unsafe-inline' https://unpkg.com; style-src 'self' 'unsafe-inline' https://unpkg.com; " +
	"img-src 'self' data: https:; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'"
