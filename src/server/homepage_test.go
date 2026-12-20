package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

func newTestHomepageServer(t *testing.T) *Server {
	t.Helper()
	server := newTestCompatServer(t)
	server.router = chi.NewRouter()
	server.setupRoutes()
	return server
}

func TestHomepageAPIReturnsLocalizedFallbackData(t *testing.T) {
	server := newTestHomepageServer(t)
	request := httptest.NewRequest("GET", server.apiBasePath()+"/homepage", nil)
	response := httptest.NewRecorder()
	server.router.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d: %s", response.Code, http.StatusOK, response.Body.String())
	}
	var result struct {
		OK   bool         `json:"ok"`
		Data homepageData `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode homepage response: %v", err)
	}
	if !result.OK {
		t.Fatal("homepage response ok = false, want true")
	}
	if result.Data.Title != "Browse .gitignore templates" {
		t.Errorf("title = %q, want the documented homepage title", result.Data.Title)
	}
	if result.Data.Description == "" {
		t.Error("description is empty")
	}
	if result.Data.Badge != nil || result.Data.LeadComponent != nil {
		t.Errorf("omitted optional values = (%v, %v), want null", result.Data.Badge, result.Data.LeadComponent)
	}
	if result.Data.Actions == nil || result.Data.Stats == nil || result.Data.Sections == nil {
		t.Errorf("empty collections must be arrays: actions=%v stats=%v sections=%v", result.Data.Actions, result.Data.Stats, result.Data.Sections)
	}
}

func TestHomepageHTMLUsesAPIHomepageData(t *testing.T) {
	server := newTestHomepageServer(t)
	apiResponse := httptest.NewRecorder()
	server.router.ServeHTTP(apiResponse, httptest.NewRequest("GET", server.apiBasePath()+"/homepage", nil))
	var result struct {
		Data homepageData `json:"data"`
	}
	if err := json.Unmarshal(apiResponse.Body.Bytes(), &result); err != nil {
		t.Fatalf("decode homepage response: %v", err)
	}

	pageResponse := httptest.NewRecorder()
	server.router.ServeHTTP(pageResponse, httptest.NewRequest("GET", "/", nil))
	if pageResponse.Code != http.StatusOK {
		t.Fatalf("homepage page status = %d, want %d", pageResponse.Code, http.StatusOK)
	}
	if !strings.Contains(pageResponse.Body.String(), result.Data.Title) || !strings.Contains(pageResponse.Body.String(), result.Data.Description) {
		t.Errorf("homepage HTML does not contain the API title and description: %s", pageResponse.Body.String())
	}
	if strings.Count(pageResponse.Body.String(), "<main") != 1 || strings.EqualFold(result.Data.Title, "gitignore") {
		t.Errorf("homepage has nested main content or repeats the brand in its title: %q", result.Data.Title)
	}
}

func TestHomepageOfflineCacheMetadataRequiresAnonymousPublicResponse(t *testing.T) {
	server := newTestHomepageServer(t)
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	response := httptest.NewRecorder()
	server.router.ServeHTTP(response, request)
	if response.Header().Get("X-Offline-Cache") != "public" {
		t.Fatalf("anonymous public header = %q, want public", response.Header().Get("X-Offline-Cache"))
	}
	if response.Header().Get("Vary") != "Cookie, Accept-Language" {
		t.Errorf("Vary = %q", response.Header().Get("Vary"))
	}
	variant := response.Header().Get("X-Offline-Variant")
	if variant == "" || !strings.Contains(response.Body.String(), `name="offline-variant" content="`+variant+`"`) {
		t.Errorf("variant header/meta mismatch: %q", variant)
	}

	request = httptest.NewRequest(http.MethodGet, "/", nil)
	request.AddCookie(&http.Cookie{Name: flashCookieName, Value: "notice"})
	response = httptest.NewRecorder()
	server.router.ServeHTTP(response, request)
	if response.Header().Get("X-Offline-Cache") != "" || response.Header().Get("X-Offline-Variant") != "" {
		t.Errorf("flash response must not be offline cached: %q / %q", response.Header().Get("X-Offline-Cache"), response.Header().Get("X-Offline-Variant"))
	}
}
