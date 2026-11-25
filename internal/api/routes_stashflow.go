package api

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path"
	"regexp"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/vearutop/statigz"

	"github.com/stashapp/stash/pkg/logger"
	"github.com/stashapp/stash/pkg/utils"
	"github.com/stashapp/stash/ui"
)

const (
	stashFlowEndpoint     = "/stashflow"
	stashFlowUIDirEnv     = "STASHFLOW_UI_DIR"
	stashFlowIndexFile    = "index.html"
	stashFlowManifestFile = "manifest.json"
)

var (
	stashFlowBaseHrefRe     = regexp.MustCompile(`(?i)<base\s+href="[^"]*"\s*/?>`)
	stashFlowManifestLinkRe = regexp.MustCompile(`(?i)<link\b([^>]*\brel=["']manifest["'][^>]*)>`)
)

func resolveStashFlowFS() fs.FS {
	if customDir := strings.TrimSpace(os.Getenv(stashFlowUIDirEnv)); customDir != "" {
		logger.Debugf("Serving StashFlow UI from %s", customDir)
		return osFS(customDir)
	}

	logger.Debug("Serving embedded StashFlow UI")
	return ui.StashFlowUIBox
}

func hasStashFlowIndex(stashFlowFS fs.FS) bool {
	if stashFlowFS == nil {
		return false
	}
	info, err := fs.Stat(stashFlowFS, stashFlowIndexFile)
	return err == nil && !info.IsDir()
}

func mountStashFlowRoutes(r chi.Router) {
	mountStashFlowRoutesWithFS(r, resolveStashFlowFS())
}

func mountStashFlowRoutesWithFS(r chi.Router, stashFlowFS fs.FS) {
	if !hasStashFlowIndex(stashFlowFS) {
		logger.Debug("StashFlow UI build not found; skipping /stashflow routes")
		return
	}

	readDirFS, ok := stashFlowFS.(fs.ReadDirFS)
	if !ok {
		logger.Errorf("StashFlow UI filesystem does not implement fs.ReadDirFS")
		return
	}

	handler := newStashFlowHandler(stashFlowFS, statigz.FileServer(readDirFS))
	r.Handle(stashFlowEndpoint, handler)
	r.Handle(stashFlowEndpoint+"/*", handler)
}

func newStashFlowHandler(stashFlowFS fs.FS, staticServer *statigz.Server) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		prefix := getProxyPrefix(r)

		// Redirect /stashflow to /stashflow/ so relative URLs, service worker
		// scope, and Flutter web history align with <base href=".../stashflow/">.
		if r.URL.Path == stashFlowEndpoint {
			target := prefix + stashFlowEndpoint + "/"
			if r.URL.RawQuery != "" {
				target += "?" + r.URL.RawQuery
			}
			http.Redirect(w, r, target, http.StatusFound)
			return
		}

		subPath := strings.TrimPrefix(r.URL.Path, stashFlowEndpoint)
		cleanPath := path.Clean("/" + subPath)

		if hasHiddenSegment(cleanPath) {
			http.NotFound(w, r)
			return
		}

		if cleanPath == "/" || cleanPath == "/"+stashFlowIndexFile {
			serveStashFlowIndex(w, r, stashFlowFS, prefix)
			return
		}

		if cleanPath == "/"+stashFlowManifestFile {
			serveStashFlowManifest(w, r, stashFlowFS, prefix)
			return
		}

		relPath := strings.TrimPrefix(cleanPath, "/")
		if info, err := fs.Stat(stashFlowFS, relPath); err == nil && !info.IsDir() {
			w.Header().Set("Cache-Control", "no-cache")
			reqCopy := r.Clone(r.Context())
			reqCopy.URL.Path = cleanPath
			staticServer.ServeHTTP(w, reqCopy)
			return
		}

		if path.Ext(cleanPath) == "" {
			serveStashFlowIndex(w, r, stashFlowFS, prefix)
			return
		}

		http.NotFound(w, r)
	})
}

func serveStashFlowIndex(w http.ResponseWriter, r *http.Request, stashFlowFS fs.FS, prefix string) {
	data, err := fs.ReadFile(stashFlowFS, stashFlowIndexFile)
	if err != nil {
		http.NotFound(w, r)
		return
	}

	baseHref := fmt.Sprintf(`<base href="%s%s/">`, prefix, stashFlowEndpoint)
	indexHTML := stashFlowBaseHrefRe.ReplaceAllString(string(data), baseHref)
	indexHTML = stashFlowManifestLinkRe.ReplaceAllStringFunc(indexHTML, func(tag string) string {
		if strings.Contains(strings.ToLower(tag), "crossorigin=") {
			return tag
		}
		return "<link crossorigin=\"use-credentials\"" + tag[len("<link"):]
	})

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	setStashFlowSecurityHeaders(w)
	utils.ServeStaticContent(w, r, []byte(indexHTML))
}

func serveStashFlowManifest(w http.ResponseWriter, r *http.Request, stashFlowFS fs.FS, prefix string) {
	data, err := fs.ReadFile(stashFlowFS, stashFlowManifestFile)
	if err != nil {
		http.NotFound(w, r)
		return
	}

	payload := data
	var manifest map[string]any
	if err := json.Unmarshal(data, &manifest); err == nil {
		scopePath := prefix + stashFlowEndpoint + "/"
		manifest["id"] = scopePath
		manifest["start_url"] = scopePath
		manifest["scope"] = scopePath
		if marshaled, err := json.Marshal(manifest); err == nil {
			payload = marshaled
		}
	}

	w.Header().Set("Content-Type", "application/manifest+json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	utils.ServeStaticContent(w, r, payload)
}

func hasHiddenSegment(cleanPath string) bool {
	for _, seg := range strings.Split(cleanPath, "/") {
		if strings.HasPrefix(seg, ".") {
			return true
		}
	}
	return false
}

func setStashFlowSecurityHeaders(w http.ResponseWriter) {
	// Flutter Web requires WASM execution, blob workers, and CanvasKit/font assets.
	// Kept strictly isolated from setPageSecurityHeaders so the official Stash UI CSP is unchanged.
	cspDirectives := strings.Join([]string{
		"default-src 'self' data: blob: 'unsafe-inline'",
		"connect-src 'self' data: blob: ws: wss: http: https:",
		"img-src data: blob: *",
		"media-src blob: data: *",
		"font-src 'self' data: blob: https://fonts.gstatic.com https://www.gstatic.com",
		"script-src 'self' https://www.gstatic.com 'unsafe-inline' 'unsafe-eval' 'wasm-unsafe-eval' blob:",
		"style-src 'self' 'unsafe-inline'",
		"manifest-src 'self'",
		"worker-src 'self' blob:",
		"object-src 'none'",
	}, "; ") + ";"

	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("Content-Security-Policy", cspDirectives)
}
