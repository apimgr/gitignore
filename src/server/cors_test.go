package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/apimgr/gitignore/src/config"
)

func TestCORSMiddlewareHonorsConfiguredOriginAndCredentials(t *testing.T) {
	t.Setenv("DOMAIN", "")
	cfg := config.DefaultConfig()
	cfg.Web.CORS = "https://client.example.com"
	s := New(&ServerOptions{Cfg: cfg})
	request := httptest.NewRequest(http.MethodGet, "/api/v1/list", nil)
	request.Header.Set("Origin", "https://client.example.com")
	recorder := httptest.NewRecorder()
	s.corsMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })).ServeHTTP(recorder, request)
	if got := recorder.Header().Get("Access-Control-Allow-Origin"); got != "https://client.example.com" {
		t.Fatalf("allow-origin = %q", got)
	}
	if got := recorder.Header().Get("Access-Control-Allow-Credentials"); got != "true" {
		t.Fatalf("allow-credentials = %q, want true", got)
	}
}

func TestCORSMiddlewareWildcardOmitsCredentials(t *testing.T) {
	t.Setenv("DOMAIN", "configured.example")
	cfg := config.DefaultConfig()
	cfg.Web.CORS = "*"
	s := New(&ServerOptions{Cfg: cfg})
	request := httptest.NewRequest(http.MethodGet, "/api/v1/list", nil)
	request.Header.Set("Origin", "https://client.example")
	recorder := httptest.NewRecorder()
	s.corsMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })).ServeHTTP(recorder, request)
	if got := recorder.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Fatalf("allow-origin = %q, want wildcard", got)
	}
	if got := recorder.Header().Get("Access-Control-Allow-Credentials"); got != "" {
		t.Fatalf("allow-credentials = %q, want omitted for wildcard", got)
	}
	if got := len(s.learnedCORSOrigins(time.Now())); got != 0 {
		t.Errorf("wildcard CORS learned %d proxy origins, want none", got)
	}
}

func TestCORSMiddlewareExplicitEmptyOriginDisablesCORSHeaders(t *testing.T) {
	t.Setenv("DOMAIN", "enabled.example.com")
	cfg := config.DefaultConfig()
	cfg.Web.CORS = ""
	s := New(&ServerOptions{Cfg: cfg})
	request := httptest.NewRequest(http.MethodOptions, "/api/v1/list", nil)
	request.Header.Set("Origin", "https://client.example")
	recorder := httptest.NewRecorder()
	s.corsMiddleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { t.Fatal("preflight reached next handler") })).ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("preflight status = %d, want 204", recorder.Code)
	}
	for name := range recorder.Header() {
		if strings.HasPrefix(strings.ToLower(name), "access-control-") {
			t.Errorf("disabled CORS emitted %s", name)
		}
	}
}

func TestCORSPreflightMethodsMatchRouteIncludingHead(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Web.CORS = "https://client.example.com"
	s := New(&ServerOptions{Cfg: cfg})
	request := httptest.NewRequest(http.MethodOptions, "/api/v1/server/graphql", nil)
	request.Header.Set("Origin", "https://client.example.com")
	recorder := httptest.NewRecorder()
	s.router.ServeHTTP(recorder, request)
	if got, want := recorder.Header().Get("Access-Control-Allow-Methods"), "GET, HEAD, POST, OPTIONS"; got != want {
		t.Fatalf("allow-methods = %q, want %q", got, want)
	}
}

func TestCORSPreflightUnknownRouteReturnsNotFoundWithoutHeaders(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Web.CORS = "*"
	s := New(&ServerOptions{Cfg: cfg})
	request := httptest.NewRequest(http.MethodOptions, "/missing-route", nil)
	request.Header.Set("Origin", "https://client.example.com")
	recorder := httptest.NewRecorder()
	s.router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("preflight status = %d, want 404", recorder.Code)
	}
	for name := range recorder.Header() {
		if strings.HasPrefix(strings.ToLower(name), "access-control-") {
			t.Errorf("unknown route emitted %s", name)
		}
	}
}

func TestCORSMiddlewareLearnsOriginFromTrustedProxy(t *testing.T) {
	t.Setenv("DOMAIN", "")
	cfg := config.DefaultConfig()
	cfg.Web.CORS = "remote"
	cfg.Web.URLDetection.LogChanges = false
	s := New(&ServerOptions{Cfg: cfg})
	s.trustedProxies = buildTrustedProxies("127.0.0.1", nil)
	learn := httptest.NewRequest(http.MethodGet, "/", nil)
	learn.RemoteAddr = "127.0.0.1:54321"
	learn.Header.Set("X-Forwarded-Host", "learned.example.com")
	learn.Header.Set("X-Forwarded-Proto", "https")
	for range corsMinHostSamples {
		_, _, _, _ = s.corsOriginAllowed(learn, "")
	}
	request := httptest.NewRequest(http.MethodGet, "/api/v1/list", nil)
	request.Header.Set("Origin", "https://learned.example.com")
	allowed, _, _, _ := s.corsOriginAllowed(request, request.Header.Get("Origin"))
	if !allowed {
		t.Fatal("trusted proxy origin was not learned")
	}
}

func TestCORSLearnedOriginDefaultsUnknownSchemeToHTTPS(t *testing.T) {
	t.Setenv("DOMAIN", "")
	cfg := config.DefaultConfig()
	cfg.Web.CORS = "remote"
	cfg.Web.URLDetection.LogChanges = false
	s := New(&ServerOptions{Cfg: cfg})
	s.trustedProxies = buildTrustedProxies("127.0.0.1", nil)
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.RemoteAddr = "127.0.0.1:54321"
	request.Header.Set("X-Forwarded-Host", "learned.example.com")
	for range corsMinHostSamples {
		s.learnForwardedOrigin(request)
	}
	if got := s.learnedCORSOrigins(time.Now()); len(got) != 1 || got[0] != "https://learned.example.com" {
		t.Fatalf("learned origins = %v, want [https://learned.example.com]", got)
	}
}

func TestCORSLearnedOriginsAreBounded(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Web.CORS = "remote"
	s := New(&ServerOptions{Cfg: cfg})
	s.trustedProxies = buildTrustedProxies("127.0.0.1", nil)
	for index := 0; index < corsLearnedOriginLimit+20; index++ {
		for range corsMinHostSamples {
			request := httptest.NewRequest(http.MethodGet, "/", nil)
			request.RemoteAddr = "127.0.0.1:54321"
			request.Header.Set("X-Forwarded-Host", fmt.Sprintf("host-%d.example.com", index))
			request.Header.Set("X-Forwarded-Proto", "https")
			s.learnForwardedOrigin(request)
		}
	}
	if got := len(s.learnedCORSOrigins(time.Now())); got > corsLearnedOriginLimit {
		t.Fatalf("learned origin count = %d, limit = %d", got, corsLearnedOriginLimit)
	}
}

func TestURLDetectionInfersWildcardAfterPerHostThreshold(t *testing.T) {
	t.Setenv("DOMAIN", "")
	cfg := config.DefaultConfig()
	cfg.Server.Port = "80"
	s := New(&ServerOptions{Cfg: cfg})
	s.trustedProxies = buildTrustedProxies("127.0.0.1", nil)
	for _, host := range []string{"example.com", "www.example.com"} {
		for range corsMinHostSamples {
			request := httptest.NewRequest(http.MethodGet, "/", nil)
			request.RemoteAddr = "127.0.0.1:54321"
			request.Header.Set("X-Forwarded-Host", host)
			request.Header.Set("X-Forwarded-Proto", "http")
			s.learnForwardedOrigin(request)
		}
	}
	if got := s.GetBaseDomain(); got != "example.com" {
		t.Fatalf("GetBaseDomain() = %q, want example.com", got)
	}
	if got := s.GetWildcardDomain(); got != "*.example.com" {
		t.Fatalf("GetWildcardDomain() = %q, want *.example.com", got)
	}
	request := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	request.Host = "attacker.example.net"
	request.Header.Set("Origin", "http://shop.example.com")
	if !s.validMCPOrigin(request) {
		t.Fatal("inferred wildcard own origin was rejected")
	}
}

func TestURLDetectionConfiguredDomainPlusLearnedSubdomainInfersWildcard(t *testing.T) {
	t.Setenv("DOMAIN", "example.com")
	cfg := config.DefaultConfig()
	s := New(&ServerOptions{Cfg: cfg})
	s.trustedProxies = buildTrustedProxies("127.0.0.1", nil)
	for range corsMinHostSamples {
		request := httptest.NewRequest(http.MethodGet, "/", nil)
		request.RemoteAddr = "127.0.0.1:54321"
		request.Header.Set("X-Forwarded-Host", "www.example.com")
		request.Header.Set("X-Forwarded-Proto", "https")
		s.learnForwardedOrigin(request)
	}
	if got := s.GetWildcardDomain(); got != "*.example.com" {
		t.Fatalf("GetWildcardDomain() = %q, want *.example.com", got)
	}
}
