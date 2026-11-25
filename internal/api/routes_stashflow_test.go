package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

func newTestStashFlowRouter(stashFlowFS fstest.MapFS) http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.StripSlashes)

	r.Get("/graphql", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"data":{"version":"ok"}}`))
	})

	mountStashFlowRoutesWithFS(r, stashFlowFS)

	// Official Stash UI catch-all simulation
	r.HandleFunc("/*", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("<html>official-stash-ui</html>"))
	})

	return r
}

func TestStashFlowRoutes(t *testing.T) {
	mockFS := fstest.MapFS{
		"index.html": &fstest.MapFile{
			Data: []byte(`<!DOCTYPE html><html><head><base href="/StashFlow/"><title>StashFlow</title><link rel="manifest" href="manifest.json"></head><body><script src="flutter_bootstrap.js"></script></body></html>`),
		},
		"manifest.json": &fstest.MapFile{
			Data: []byte(`{"name":"StashFlow","short_name":"StashFlow","start_url":".","display":"standalone"}`),
		},
		"flutter_bootstrap.js": &fstest.MapFile{
			Data: []byte(`console.log("stashflow");`),
		},
		"canvaskit/canvaskit.wasm": &fstest.MapFile{
			Data: []byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00},
		},
		".gitkeep": &fstest.MapFile{
			Data: []byte(``),
		},
	}

	router := newTestStashFlowRouter(mockFS)

	t.Run("redirects /stashflow to /stashflow/ preserving query and proxy prefix", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/stashflow?tab=scenes", nil)
		req.Header.Set("X-Forwarded-Prefix", "/proxy")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusFound {
			t.Fatalf("expected 302, got %d", rec.Code)
		}
		if loc := rec.Header().Get("Location"); loc != "/proxy/stashflow/?tab=scenes" {
			t.Fatalf("expected redirect to /proxy/stashflow/?tab=scenes, got %q", loc)
		}
	})

	t.Run("serves rewritten index.html at /stashflow/", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/stashflow/", nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
		body := rec.Body.String()
		if !strings.Contains(body, `<base href="/stashflow/">`) {
			t.Fatalf("expected rewritten base href, got %q", body)
		}
		if !strings.Contains(body, `<link crossorigin="use-credentials" rel="manifest" href="manifest.json">`) {
			t.Fatalf("expected manifest link with crossorigin=\"use-credentials\", got %q", body)
		}
		if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "'wasm-unsafe-eval'") {
			t.Fatalf("expected wasm-unsafe-eval in CSP, got %q", csp)
		}
	})

	t.Run("serves scoped manifest.json with application/manifest+json content type", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/stashflow/manifest.json", nil)
		req.Header.Set("X-Forwarded-Prefix", "/my-stash")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/manifest+json") {
			t.Fatalf("expected application/manifest+json content type, got %q", ct)
		}

		var manifest map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &manifest); err != nil {
			t.Fatalf("failed to parse manifest json: %v", err)
		}
		for _, field := range []string{"id", "start_url", "scope"} {
			if got := manifest[field]; got != "/my-stash/stashflow/" {
				t.Fatalf("expected manifest %s=/my-stash/stashflow/, got %v", field, got)
			}
		}
		if manifest["name"] != "StashFlow" {
			t.Fatalf("expected manifest name preserved, got %v", manifest["name"])
		}
	})

	t.Run("rewrites base href with X-Forwarded-Prefix", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/stashflow/index.html", nil)
		req.Header.Set("X-Forwarded-Prefix", "/my-stash/")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), `<base href="/my-stash/stashflow/">`) {
			t.Fatalf("expected proxy-prefixed base href, got %q", rec.Body.String())
		}
	})

	t.Run("serves static js and wasm assets", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/stashflow/flutter_bootstrap.js", nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 for js, got %d", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), `console.log("stashflow")`) {
			t.Fatalf("unexpected js body: %q", rec.Body.String())
		}

		wasmReq := httptest.NewRequest(http.MethodGet, "/stashflow/canvaskit/canvaskit.wasm", nil)
		wasmRec := httptest.NewRecorder()
		router.ServeHTTP(wasmRec, wasmReq)

		if wasmRec.Code != http.StatusOK {
			t.Fatalf("expected 200 for wasm, got %d", wasmRec.Code)
		}
		if ct := wasmRec.Header().Get("Content-Type"); !strings.Contains(ct, "application/wasm") {
			t.Fatalf("expected application/wasm content type, got %q", ct)
		}
	})

	t.Run("serves index.html for SPA fallback routes without extension", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/stashflow/scenes/42", nil)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 for SPA route, got %d", rec.Code)
		}
		if !strings.Contains(rec.Body.String(), `<base href="/stashflow/">`) {
			t.Fatalf("expected StashFlow index.html for SPA route, got %q", rec.Body.String())
		}
	})

	t.Run("returns 404 for missing assets with extensions and hidden dotfiles", func(t *testing.T) {
		for _, p := range []string{"/stashflow/missing.js", "/stashflow/.gitkeep", "/stashflow/sub/.hidden"} {
			req := httptest.NewRequest(http.MethodGet, p, nil)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			if rec.Code != http.StatusNotFound {
				t.Fatalf("expected 404 for %s, got %d", p, rec.Code)
			}
		}
	})

	t.Run("does not affect official UI or backend endpoints", func(t *testing.T) {
		for _, tc := range []struct {
			path string
			want string
		}{
			{"/", "official-stash-ui"},
			{"/scenes", "official-stash-ui"},
			{"/graphql", `{"data":{"version":"ok"}}`},
		} {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("expected 200 for %s, got %d", tc.path, rec.Code)
			}
			if !strings.Contains(rec.Body.String(), tc.want) {
				t.Fatalf("expected %q for %s, got %q", tc.want, tc.path, rec.Body.String())
			}
		}
	})
}

func TestStashFlowRoutesDisabledWhenMissingBuild(t *testing.T) {
	emptyFS := fstest.MapFS{
		".gitkeep": &fstest.MapFile{Data: nil},
	}

	router := newTestStashFlowRouter(emptyFS)

	req := httptest.NewRequest(http.MethodGet, "/stashflow/", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "official-stash-ui") {
		t.Fatalf("expected fallback to official UI when StashFlow build is absent, got %d %q", rec.Code, rec.Body.String())
	}
}
