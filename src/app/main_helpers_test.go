package app

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mattn/go-isatty"
)

func TestUtilityHelpers(t *testing.T) {
	if !resolveColor(" YES ") || resolveColor("no") {
		t.Fatal("explicit color setting was ignored")
	}
	t.Setenv("NO_COLOR", "")
	if got, want := resolveColor("auto"), isatty.IsTerminal(os.Stdout.Fd()); got != want {
		t.Fatalf("empty NO_COLOR resolved color to %v, want TTY detection result %v", got, want)
	}
	if err := ensureRuntimeDir(""); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "nested", "runtime")
	if err := ensureRuntimeDir(dir); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Fatalf("runtime directory: %v", err)
	}
	for input, want := range map[string]string{"": "/", "/": "/", "///": "/", "api": "/api", "/api/": "/api", " api/v1/// ": "/api/v1"} {
		if got := normalizeBaseURL(input); got != want {
			t.Errorf("normalizeBaseURL(%q) = %q, want %q", input, got, want)
		}
	}
	for input, want := range map[string]string{"prod": "production", " production ": "production", "DEV": "development", "unknown": ""} {
		if got := resolveMode(input); got != want {
			t.Errorf("resolveMode(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestCheckHealthSuccessfulServer(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/server/healthz" {
			t.Errorf("path = %q", r.URL.Path)
		}
		w.WriteHeader(http.StatusOK)
	})}
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(func() { _ = server.Close() })
	_, port, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	if err := checkHealth(port); err != nil {
		t.Fatal(err)
	}
}

func TestStartupURLsUseOnlyResolvedDisplayHost(t *testing.T) {
	urls := startupURLs("example.test", "80,443", false)
	if len(urls) != 2 || urls[0] != "http://example.test" || urls[1] != "https://example.test" {
		t.Fatalf("startupURLs() = %#v", urls)
	}
	for _, value := range urls {
		if strings.Contains(value, "localhost") || strings.Contains(value, "127.0.0.1") {
			t.Errorf("startup URL contains a loopback host: %s", value)
		}
	}
	if got := startupURLs("2001:db8::1", "8443", true); len(got) != 1 || got[0] != "https://[2001:db8::1]:8443" {
		t.Fatalf("startupURLs() did not bracket an IPv6 listener address: %#v", got)
	}
	if got := startupURLs("", "64000", false); len(got) != 0 {
		t.Fatalf("unresolved startup host produced URLs: %#v", got)
	}
}

func TestResolveStartupFQDNUsesDomainEnvironment(t *testing.T) {
	got, invalid, changed := resolveStartupFQDNFromInputs(" , https://API.Example.test:8443/path, www.example.test", "node.example.test", "", nil, true)
	if got != "api.example.test" {
		t.Fatalf("resolveStartupFQDNFromInputs() = %q, want normalized primary DOMAIN entry", got)
	}
	if len(invalid) != 0 {
		t.Fatalf("invalid values = %#v, want none", invalid)
	}
	if len(changed) != 1 || changed[0] != "https://API.Example.test:8443/path=api.example.test" {
		t.Fatalf("changed values = %#v", changed)
	}
}

func TestResolveStartupFQDNRejectsInputIPsButKeepsDetectedPublicIPFallback(t *testing.T) {
	_, publicIP, err := net.ParseCIDR("8.8.4.4/32")
	if err != nil {
		t.Fatal(err)
	}
	got, invalid, _ := resolveStartupFQDNFromInputs("8.8.8.8", "192.168.1.20", "router.local", []net.Addr{publicIP}, false)
	if got != "8.8.4.4" {
		t.Fatalf("resolved FQDN = %q, want detected public interface IP", got)
	}
	if len(invalid) != 3 {
		t.Fatalf("invalid input values = %#v, want DOMAIN, HOSTNAME, and HOSTNAME environment value", invalid)
	}
}

func TestResolveStartupFQDNAcceptsDevelopmentNamesOnlyInDevelopment(t *testing.T) {
	if got, _, _ := resolveStartupFQDNFromInputs("app.gitignore", "", "", nil, true); got != "app.gitignore" {
		t.Fatalf("development FQDN = %q, want app.gitignore", got)
	}
	if got, invalid, _ := resolveStartupFQDNFromInputs("app.gitignore", "", "", nil, false); got != "" || len(invalid) != 1 {
		t.Fatalf("production FQDN = %q, invalid = %#v; want empty and rejected input", got, invalid)
	}
}

func TestResolveStartupFQDNSkipsDevelopmentLocalhost(t *testing.T) {
	got, invalid, _ := resolveStartupFQDNFromInputs("localhost,api.example.com", "node.example.com", "", nil, true)
	if got != "api.example.com" || len(invalid) != 0 {
		t.Fatalf("resolved FQDN = %q, invalid = %#v; want public domain and no invalid entries", got, invalid)
	}
}
