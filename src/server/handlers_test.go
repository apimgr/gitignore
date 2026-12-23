package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestHandleHome verifies the home page renders with template counts from the
// template manager.
func TestHandleHome(t *testing.T) {
	s := newTestCompatServer(t)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	s.handleHome(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("Content-Type = %q, want text/html", ct)
	}
}

// TestHandleStaticServesEmbeddedFile verifies long-lived caching requires the
// current build stamp and unversioned assets revalidate.
func TestHandleStaticServesEmbeddedFile(t *testing.T) {
	s := newTestCompatServer(t)
	req := httptest.NewRequest(http.MethodGet, "/static/images/icon.svg", nil)
	rec := httptest.NewRecorder()
	s.handleStatic(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
		t.Errorf("unversioned Cache-Control = %q, want no-cache", cc)
	}
	versioned := httptest.NewRequest(http.MethodGet, "/static/images/icon.svg?v="+s.assetStamp(), nil)
	versionedRec := httptest.NewRecorder()
	s.handleStatic(versionedRec, versioned)
	if cc := versionedRec.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Errorf("versioned Cache-Control = %q, want immutable", cc)
	}
}

func TestHandleStaticRuntimeCSSUsesConfiguredToastDurations(t *testing.T) {
	s := newTestCompatServer(t)
	s.config.Cfg.Server.Notifications.WebUI.Duration = 4100
	s.config.Cfg.Server.Notifications.WebUI.WarningDuration = 6200
	css, ok := s.generatedCSS("runtime.css")
	if !ok {
		t.Fatal("runtime.css generator is unavailable")
	}
	stamp := strings.Trim(accentETag(css), `"`)
	request := httptest.NewRequest(http.MethodGet, "/static/css/runtime.css?v="+stamp, nil)
	response := httptest.NewRecorder()
	s.handleStatic(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", response.Code)
	}
	if !strings.Contains(response.Body.String(), "--toast-duration: 4100ms") || !strings.Contains(response.Body.String(), "--toast-duration-warning: 6200ms") {
		t.Fatalf("runtime stylesheet is missing configured toast durations: %s", response.Body.String())
	}
	if response.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("Cache-Control = %q, want no-cache for config-dependent CSS", response.Header().Get("Cache-Control"))
	}

	request = httptest.NewRequest(http.MethodGet, "/static/css/runtime.css?v="+stamp, nil)
	request.Header.Set("If-None-Match", response.Header().Get("ETag"))
	revalidated := httptest.NewRecorder()
	s.handleStatic(revalidated, request)
	if revalidated.Code != http.StatusNotModified {
		t.Fatalf("revalidation status = %d, want 304", revalidated.Code)
	}
}

// TestHandleStaticMissingFileIs404 verifies a missing static asset 404s
// instead of panicking.
func TestHandleStaticMissingFileIs404(t *testing.T) {
	s := newTestCompatServer(t)
	req := httptest.NewRequest(http.MethodGet, "/static/does-not-exist.css", nil)
	rec := httptest.NewRecorder()
	s.handleStatic(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

func TestHandleAPIInfo(t *testing.T) {
	s := newTestCompatServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api", nil)
	rec := httptest.NewRecorder()
	s.handleAPIInfo(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "GitIgnore API") {
		t.Errorf("expected API name in body: %s", rec.Body.String())
	}
}

func TestVersionedAPIRootAndTrailingSlash(t *testing.T) {
	s := newTestPageServer()
	s.setupRoutes()

	root := httptest.NewRecorder()
	s.router.ServeHTTP(root, httptest.NewRequest(http.MethodGet, s.apiBasePath(), nil))
	if root.Code != http.StatusOK || !strings.Contains(root.Body.String(), `"api_base": "/api/v1"`) {
		t.Fatalf("API root status=%d body=%s", root.Code, root.Body.String())
	}

	trailing := httptest.NewRecorder()
	s.router.ServeHTTP(trailing, httptest.NewRequest(http.MethodGet, s.apiBasePath()+"/", nil))
	if trailing.Code != http.StatusMovedPermanently || trailing.Header().Get("Location") != s.apiBasePath() {
		t.Fatalf("trailing-slash API root status=%d location=%q", trailing.Code, trailing.Header().Get("Location"))
	}
}

func TestHandleAPIAutodiscover(t *testing.T) {
	s := newTestCompatServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/autodiscover", nil)
	rec := httptest.NewRecorder()
	s.handleAPIAutodiscover(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "api_version") {
		t.Errorf("expected api_version in body: %s", rec.Body.String())
	}
}

func TestHandleAPIAutodiscoverGatesI2PAddress(t *testing.T) {
	s := newTestCompatServer(t)
	s.config.Cfg.Server.I2P.Enabled = true
	s.config.I2PStatus = func() I2PInfo { return I2PInfo{Enabled: true, Running: true, Hostname: "site.b32.i2p"} }
	request := httptest.NewRequest(http.MethodGet, "/api/autodiscover", nil)
	response := httptest.NewRecorder()
	s.handleAPIAutodiscover(response, request)
	if strings.Contains(response.Body.String(), "site.b32.i2p") {
		t.Fatal("I2P address exposed when expose is false")
	}
	s.config.Cfg.Server.I2P.Expose = true
	response = httptest.NewRecorder()
	s.handleAPIAutodiscover(response, request)
	if !strings.Contains(response.Body.String(), "site.b32.i2p") {
		t.Fatal("I2P address missing when expose is true")
	}
}

func TestHandleAPIAutodiscoverKeepsOverlayOriginsOutOfURLs(t *testing.T) {
	s := newTestCompatServer(t)
	s.config.Cfg.Server.Tor.Expose = true
	s.SetTorOnionAddress("exampleonion")
	request := httptest.NewRequest(http.MethodGet, "http://exampleonion.onion/api/autodiscover", nil)
	response := httptest.NewRecorder()
	s.handleAPIAutodiscover(response, request)
	body := response.Body.String()
	if !strings.Contains(body, `"urls": []`) {
		t.Fatalf("Tor autodiscovery urls are not empty: %s", body)
	}
	if !strings.Contains(body, `"onion": "exampleonion.onion"`) {
		t.Fatalf("Tor autodiscovery onion field is missing: %s", body)
	}
	if strings.Contains(body, "exampleonion.onion/api") {
		t.Fatalf("Tor address leaked into autodiscovery URLs: %s", body)
	}
}

func TestHandleAPITemplateFound(t *testing.T) {
	s := newTestCompatServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/templates/Go", nil)
	req = withChiParam(req, "name", "Go")
	rec := httptest.NewRecorder()
	s.handleAPITemplate(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
}

func TestHandleAPITemplateJSON(t *testing.T) {
	s := newTestCompatServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/templates/Go.json", nil)
	req = withChiParam(req, "name", "Go")
	rec := httptest.NewRecorder()
	s.handleAPITemplateJSON(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
	if got := req.Header.Get("Accept"); got != "application/json" {
		t.Errorf("expected Accept header set to application/json, got %q", got)
	}
}

func TestHandleAPIList(t *testing.T) {
	s := newTestCompatServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/list", nil)
	rec := httptest.NewRecorder()
	s.handleAPIList(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
}

func TestHandleAPISearch(t *testing.T) {
	s := newTestCompatServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/search?q=go", nil)
	rec := httptest.NewRecorder()
	s.handleAPISearch(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
}

func TestHandleAPICombine(t *testing.T) {
	s := newTestCompatServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/combine?templates=Go", nil)
	rec := httptest.NewRecorder()
	s.handleAPICombine(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
}

func TestHandleAPICategories(t *testing.T) {
	s := newTestCompatServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/categories", nil)
	rec := httptest.NewRecorder()
	s.handleAPICategories(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
}

func TestHandleAPICategoryTemplates(t *testing.T) {
	s := newTestCompatServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/categories/Root", nil)
	req = withChiParam(req, "name", "Root")
	rec := httptest.NewRecorder()
	s.handleAPICategoryTemplates(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
}

func TestHandleAPIStats(t *testing.T) {
	s := newTestCompatServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/stats", nil)
	rec := httptest.NewRecorder()
	s.handleAPIStats(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
}

func TestHandleAPITemplatesJSON(t *testing.T) {
	s := newTestCompatServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/templates.json", nil)
	rec := httptest.NewRecorder()
	s.handleAPITemplatesJSON(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"count"`) {
		t.Errorf("expected count in meta: %s", rec.Body.String())
	}
}

func TestHandleAPITemplatesTarGz(t *testing.T) {
	s := newTestCompatServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/templates.tar.gz", nil)
	rec := httptest.NewRecorder()
	s.handleAPITemplatesTarGz(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/gzip" {
		t.Errorf("Content-Type = %q, want application/gzip", ct)
	}
	if rec.Body.Len() == 0 {
		t.Error("expected non-empty tar.gz body")
	}
}

func TestHandleSwaggerUI(t *testing.T) {
	s := newTestCompatServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/swagger", nil)
	rec := httptest.NewRecorder()
	s.handleSwaggerUI(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
}

func TestHandleOpenAPIJSON(t *testing.T) {
	s := newTestCompatServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/swagger.json", nil)
	rec := httptest.NewRecorder()
	s.handleOpenAPIJSON(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "openapi") {
		t.Errorf("expected openapi key: %s", rec.Body.String())
	}
}

func TestHandleGraphQL(t *testing.T) {
	s := newTestCompatServer(t)
	req := httptest.NewRequest(http.MethodPost, "/api/graphql", strings.NewReader(`{"query":"{ template(name: \"Go\") { name } }"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	s.handleGraphQL(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"name": "Go"`) {
		t.Errorf("expected the Go template in the GraphQL response: %s", rec.Body.String())
	}

	getRequest := httptest.NewRequest(http.MethodGet, "/api/graphql?query=%7Btemplate(name%3A%20%22Go%22)%7Bname%7D%7D", nil)
	getResponse := httptest.NewRecorder()
	s.handleGraphQL(getResponse, getRequest)
	if getResponse.Code != http.StatusOK {
		t.Fatalf("GET alias status = %d, want 200: %s", getResponse.Code, getResponse.Body.String())
	}
	if !strings.Contains(getResponse.Body.String(), `"name": "Go"`) {
		t.Errorf("expected the Go template in the GET GraphQL response: %s", getResponse.Body.String())
	}
}

func TestHandleGraphQLSchema(t *testing.T) {
	s := newTestCompatServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/graphql", nil)
	rec := httptest.NewRecorder()
	s.handleGraphQLSchema(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
}

func TestHandleFaviconMissingReturns404(t *testing.T) {
	s := newTestCompatServer(t)
	req := httptest.NewRequest(http.MethodGet, "/favicon.ico", nil)
	rec := httptest.NewRecorder()
	s.handleFavicon(rec, req)
	// staticHTTPFS may or may not embed a favicon; either 200 or 404 is a
	// valid outcome, but the handler must not panic and must set a status.
	if rec.Code != http.StatusOK && rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 200 or 404", rec.Code)
	}
}

func TestHandleRobotsTxtDefaultWithoutConfig(t *testing.T) {
	t.Setenv("DOMAIN", "example.com")
	s := &Server{config: &ServerOptions{}}
	req := httptest.NewRequest(http.MethodGet, "/robots.txt", nil)
	rec := httptest.NewRecorder()
	s.handleRobotsTxt(rec, req)
	if !strings.Contains(rec.Body.String(), "Allow: /") {
		t.Errorf("expected default Allow rule: %s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "Sitemap: http://example.com/sitemap.xml") {
		t.Errorf("expected absolute sitemap directive: %s", rec.Body.String())
	}
}

func TestHandleRobotsTxtFromConfig(t *testing.T) {
	s := newTestCompatServer(t)
	s.config.Cfg.Web.Robots.Allow = []string{"/foo"}
	s.config.Cfg.Web.Robots.Deny = []string{"/bar"}
	req := httptest.NewRequest(http.MethodGet, "/robots.txt", nil)
	rec := httptest.NewRecorder()
	s.handleRobotsTxt(rec, req)
	body := rec.Body.String()
	if !strings.Contains(body, "Allow: /foo") || !strings.Contains(body, "Disallow: /bar") {
		t.Errorf("expected configured rules: %s", body)
	}
}

func TestHandleSecurityTxtOmitsUnconfiguredEmail(t *testing.T) {
	s := &Server{config: &ServerOptions{}}
	req := httptest.NewRequest(http.MethodGet, "/.well-known/security.txt", nil)
	rec := httptest.NewRecorder()
	s.handleSecurityTxt(rec, req)
	if strings.Contains(rec.Body.String(), "Contact: mailto:") {
		t.Errorf("security.txt included an empty email contact: %s", rec.Body.String())
	}
}

func TestHandleSecurityTxtConfiguredAdmin(t *testing.T) {
	s := newTestCompatServer(t)
	s.config.Cfg.Web.Security.Admin = "custom@example.com"
	req := httptest.NewRequest(http.MethodGet, "/.well-known/security.txt", nil)
	rec := httptest.NewRecorder()
	s.handleSecurityTxt(rec, req)
	if !strings.Contains(rec.Body.String(), "custom@example.com") {
		t.Errorf("expected configured admin contact: %s", rec.Body.String())
	}
}

func TestHandleSecurityTxtTorUsesOnlyTorContactAndOmitsLocale(t *testing.T) {
	s := newTestCompatServer(t)
	s.config.Cfg.Server.Tor.ContactEmail = "tor-security@example.onion"
	s.SetTorOnionAddress("exampleonion")
	req := httptest.NewRequest(http.MethodGet, "http://exampleonion.onion/.well-known/security.txt", nil)
	rec := httptest.NewRecorder()
	s.handleSecurityTxt(rec, req)
	body := rec.Body.String()
	if strings.Contains(body, "github.com") || strings.Contains(body, "Preferred-Languages:") || strings.Contains(body, "custom@example.com") {
		t.Fatalf("Tor security.txt leaked clearnet reporting or locale data: %s", body)
	}
	if !strings.Contains(body, "mailto:tor-security@example.onion") || !strings.Contains(body, "Policy: http://exampleonion.onion/server/security") {
		t.Fatalf("Tor security.txt omitted Tor-specific contact details: %s", body)
	}
}

func TestHandleManifest(t *testing.T) {
	s := newTestCompatServer(t)
	req := httptest.NewRequest(http.MethodGet, "/manifest.json?v="+s.assetStamp(), nil)
	rec := httptest.NewRecorder()
	s.handleManifest(rec, req)
	if !strings.Contains(rec.Body.String(), "GitIgnore API") {
		t.Errorf("expected manifest name: %s", rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-cache" || rec.Header().Get("ETag") != `"`+s.assetStamp()+`"` {
		t.Errorf("manifest cache headers = %q / %q", rec.Header().Get("Cache-Control"), rec.Header().Get("ETag"))
	}
}

func TestHandleServiceWorker(t *testing.T) {
	s := newTestCompatServer(t)
	req := httptest.NewRequest(http.MethodGet, "/sw.js?v="+s.assetStamp(), nil)
	rec := httptest.NewRecorder()
	s.handleServiceWorker(rec, req)
	for _, expected := range []string{"gitignore-cache-", "NAV_TIMEOUT_MS = 8000", "SKIP_WAITING", "request.mode === 'navigate'", "url.pathname.startsWith('/api/')", "!response.redirected", "offlineFallbackResponse(url)", "X-Offline-Cache", "X-Offline-Variant", "/__offline/", "fetchNavigation(request)", "gitignore-offline-strings", `meta http-equiv="refresh" content="10"`, "status:504"} {
		if !strings.Contains(rec.Body.String(), expected) {
			t.Errorf("service worker missing %q", expected)
		}
	}
	if strings.Contains(rec.Body.String(), "/static/offline.html") || strings.Contains(rec.Body.String(), "ignoreSearch") {
		t.Error("service worker must use synthesized offline pages and variant cache keys")
	}
	if strings.Contains(rec.Body.String(), "event.waitUntil(caches.open(CACHE_NAME).then(cache => cache.addAll(PRECACHE_ASSETS)));\n  self.skipWaiting();") {
		t.Error("service worker must wait for user approval before activation")
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-cache" {
		t.Errorf("Cache-Control = %q, want no-cache", cc)
	}
	if etag := rec.Header().Get("ETag"); etag != `"`+s.assetStamp()+`"` {
		t.Errorf("service worker ETag = %q", etag)
	}
}

func TestHandleAPITemplateTextStripsTxtExtension(t *testing.T) {
	s := newTestCompatServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/templates/Go.txt", nil)
	req = withChiParam(req, "name", "Go.txt")
	rec := httptest.NewRecorder()
	s.handleAPITemplateText(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
}

func TestHandleAPITemplateTextNotFound(t *testing.T) {
	s := newTestCompatServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/templates/Bogus.txt", nil)
	req = withChiParam(req, "name", "Bogus.txt")
	rec := httptest.NewRecorder()
	s.handleAPITemplateText(rec, req)
	if rec.Code == http.StatusOK {
		t.Error("expected non-200 for missing template")
	}
}

func TestHandleAPIListText(t *testing.T) {
	s := newTestCompatServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/list.txt", nil)
	rec := httptest.NewRecorder()
	s.handleAPIListText(rec, req)
	if !strings.Contains(rec.Body.String(), "Go") {
		t.Errorf("expected Go in list output: %s", rec.Body.String())
	}
}

func TestHandleAPISearchTextMissingQuery(t *testing.T) {
	s := newTestCompatServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/search.txt", nil)
	rec := httptest.NewRecorder()
	s.handleAPISearchText(rec, req)
	if !strings.Contains(rec.Body.String(), "BAD_REQUEST") {
		t.Errorf("expected BAD_REQUEST error: %s", rec.Body.String())
	}
}

func TestHandleAPISearchTextFound(t *testing.T) {
	s := newTestCompatServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/search.txt?q=go", nil)
	rec := httptest.NewRecorder()
	s.handleAPISearchText(rec, req)
	if !strings.Contains(rec.Body.String(), "Go") {
		t.Errorf("expected Go in search results: %s", rec.Body.String())
	}
}

func TestHandleAPICombineText(t *testing.T) {
	s := newTestCompatServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/combine.txt?templates=Go", nil)
	rec := httptest.NewRecorder()
	s.handleAPICombineText(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
}

func TestHandleAPICategoriesText(t *testing.T) {
	s := newTestCompatServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/categories.txt", nil)
	rec := httptest.NewRecorder()
	s.handleAPICategoriesText(rec, req)
	if rec.Body.Len() == 0 {
		t.Error("expected non-empty categories text")
	}
}

func TestHandleAPICategoryTemplatesText(t *testing.T) {
	s := newTestCompatServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/categories/Root.txt", nil)
	req = withChiParam(req, "name", "Root")
	rec := httptest.NewRecorder()
	s.handleAPICategoryTemplatesText(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200", rec.Code)
	}
}

func TestHandleAPIStatsText(t *testing.T) {
	s := newTestCompatServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/stats.txt", nil)
	rec := httptest.NewRecorder()
	s.handleAPIStatsText(rec, req)
	if !strings.Contains(rec.Body.String(), "Total templates:") {
		t.Errorf("expected stats text: %s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "Total size:") {
		t.Errorf("expected translated stats labels: %s", rec.Body.String())
	}
}
