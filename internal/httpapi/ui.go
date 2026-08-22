package httpapi

// ui.go serves the single embedded operations page. The page itself is a
// plain HTML file with inlined CSS and JavaScript and no build step, so
// embedding it is a matter of shipping one file rather than a bundler
// output tree. It has no forms and issues no request beyond the polling
// GETs described in api.go, matching the read-only contract of the rest
// of this package.

import (
	"embed"
	"io/fs"
	"net/http"
)

// assetsFS embeds the static page shipped alongside the binary. Using
// go:embed here means the binary is self-contained: there is no separate
// asset directory that has to be deployed, versioned or found on disk
// next to the executable at runtime.
//
//go:embed assets
var assetsFS embed.FS

// indexPage is the embedded path of the operations page relative to the
// module root, i.e. the path go:embed sees rather than a URL path.
const indexPage = "assets/index.html"

// assetsRootPrefix is the URL prefix under which the raw embedded tree is
// served. It exists mainly so a future asset (a favicon, a stylesheet)
// can be added to assets/ without a code change; today it only ever
// serves index.html again.
const assetsRootPrefix = "/ui/"

// registerUI wires "/" and "/ui/" to the embedded page and returns the
// route strings New should fold into Server.routes.
//
// go 1.22's http.FileServerFS is not available on the go.mod language
// version this module targets, so the embedded tree is exposed the older
// way: fs.Sub narrows embed.FS down to the assets subdirectory, and
// http.FS + http.FileServer turn that into a http.Handler.
func (s *Server) registerUI() []string {
	sub, err := fs.Sub(assetsFS, "assets")
	if err != nil {
		// assets is embedded at compile time by go:embed, so a failure
		// here can only mean the embed directive itself is broken - a
		// build-time programmer error, not something a request can
		// trigger or a caller can recover from.
		panic("httpapi: embedded assets are unreadable: " + err.Error())
	}

	fileServer := http.FileServer(http.FS(sub))
	uiHandler := http.StripPrefix(assetsRootPrefix, fileServer)

	s.mux.HandleFunc(assetsRootPrefix, guard(func(w http.ResponseWriter, r *http.Request) {
		noStore(w)
		uiHandler.ServeHTTP(w, r)
	}))
	s.mux.HandleFunc("/", guard(s.handleIndex))
	s.mux.HandleFunc(robotsPath, guard(s.handleRobots))

	return []string{"GET /", "GET " + assetsRootPrefix, "GET " + robotsPath}
}

// noStore tells clients and any intermediate cache never to keep this
// response around. The embedded page changes only when the binary is
// redeployed, so a stale cached copy would show an operator numbers from
// a version of logspine that is no longer even running.
func noStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
}

// handleIndex serves the embedded page for any path not claimed by a more
// specific pattern, so the single-page app answers at "/" as well as at
// any deep link a bookmark might point to.
func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	data, err := assetsFS.ReadFile(indexPage)
	if err != nil {
		// Unreachable once the embedded file exists, which go:embed
		// guarantees at compile time; kept as a safety net rather than
		// a documented failure mode.
		http.Error(w, "operations page is unavailable", http.StatusInternalServerError)
		return
	}
	noStore(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(data)
}

// robotsPath is served with a blanket disallow: this page is a diagnostics
// surface for operators, not content any crawler has a reason to index.
const robotsPath = "/robots.txt"

// robotsBody is the fixed response body for robotsPath.
const robotsBody = "User-agent: *\nDisallow: /\n"

// handleRobots serves robotsBody verbatim; there is nothing per-request
// to compute, so unlike the JSON handlers it needs no view type at all.
func (s *Server) handleRobots(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Write([]byte(robotsBody))
}
