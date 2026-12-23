package server

import (
	"log"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"golang.org/x/net/publicsuffix"
)

var corsRouteMethods = []string{http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}
var corsAllowedHeaders = "Content-Type, Accept, X-Requested-With, Authorization, X-CSRF-Token, X-XSRF-Token, MCP-Protocol-Version, Mcp-Method, Mcp-Name"

const (
	corsLearnedOriginLimit = 256
	corsSampleWindow       = 5 * time.Minute
	corsMinHostSamples     = 3
)

func (s *Server) corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions && !s.hasCORSRoute(r.URL.Path) {
			http.NotFound(w, r)
			return
		}
		origin := strings.TrimSpace(r.Header.Get("Origin"))
		allowed, wildcard, credentials, maxAge := s.corsOriginAllowed(r, origin)
		if origin != "" {
			addVaryHeader(w.Header(), "Origin")
		}
		if allowed {
			if wildcard {
				w.Header().Set("Access-Control-Allow-Origin", "*")
			} else {
				w.Header().Set("Access-Control-Allow-Origin", origin)
			}
			w.Header().Set("Access-Control-Expose-Headers", "Link")
			if credentials && !wildcard {
				w.Header().Set("Access-Control-Allow-Credentials", "true")
			}
		}
		if r.Method == http.MethodOptions {
			if allowed {
				w.Header().Set("Access-Control-Allow-Methods", s.corsMethodsForPath(r.URL.Path))
				w.Header().Set("Access-Control-Allow-Headers", corsAllowedHeaders)
				if maxAge > 0 {
					w.Header().Set("Access-Control-Max-Age", strconv.Itoa(maxAge))
				}
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) hasCORSRoute(path string) bool {
	for _, method := range corsRouteMethods {
		if s.router.Match(chi.NewRouteContext(), method, path) {
			return true
		}
	}
	return false
}

func (s *Server) corsMethodsForPath(path string) string {
	methods := make([]string, 0, len(corsRouteMethods)+1)
	for _, method := range corsRouteMethods {
		if s.router.Match(chi.NewRouteContext(), method, path) {
			methods = append(methods, method)
		}
	}
	methods = append(methods, http.MethodOptions)
	return strings.Join(methods, ", ")
}

func (s *Server) corsOriginAllowed(r *http.Request, origin string) (allowed, wildcard, credentials bool, maxAge int) {
	cfg := s.currentConfig()
	if cfg == nil {
		return origin != "", origin != "", false, 86400
	}
	maxAge = 86400
	policy := strings.TrimSpace(cfg.Web.CORS)
	if policy == "*" {
		return strings.TrimSpace(origin) != "", true, false, maxAge
	}
	if policy == "" {
		return false, false, false, maxAge
	}
	credentials = true
	origins := make([]string, 0, 8)
	for _, configured := range strings.Split(policy, ",") {
		configured = strings.TrimSpace(configured)
		switch strings.ToLower(configured) {
		case "":
			continue
		case "fqdn":
			if resolved := s.detectServerURL(r); resolved != "" {
				if canonical, ok := canonicalOrigin(resolved); ok {
					origins = append(origins, canonical)
				}
			}
		case "remote":
		default:
			if canonical, ok := canonicalOrigin(configured); ok {
				origins = append(origins, canonical)
			}
		}
	}
	for _, domain := range s.configuredDomains() {
		candidate := "https://" + domain
		if canonical, ok := canonicalOrigin(candidate); ok {
			origins = append(origins, canonical)
		}
	}
	s.learnForwardedOrigin(r)
	origins = append(origins, s.learnedCORSOrigins(time.Now())...)
	canonicalRequestOrigin, valid := canonicalOrigin(origin)
	if !valid {
		return false, false, credentials, maxAge
	}
	for _, candidate := range origins {
		if candidate == "*" {
			return true, true, credentials, maxAge
		}
		if canonical, ok := canonicalOrigin(candidate); ok && canonical == canonicalRequestOrigin {
			return true, false, credentials, maxAge
		}
	}
	return false, false, credentials, maxAge
}

func (s *Server) learnForwardedOrigin(r *http.Request) {
	if r == nil || !s.isTrustedPeer(r.RemoteAddr) {
		return
	}
	minSamples := corsMinHostSamples
	sampleWindow := corsSampleWindow
	logChanges := false
	if cfg := s.currentConfig(); cfg != nil {
		settings := cfg.Web.URLDetection
		if !settings.Learning || !settings.LiveReload {
			return
		}
		if settings.MinSamples >= 1 && settings.MinSamples <= 1000 {
			minSamples = settings.MinSamples
		}
		if duration, err := time.ParseDuration(strings.TrimSpace(settings.SampleWindow)); err == nil && duration >= time.Minute && duration <= 24*time.Hour {
			sampleWindow = duration
		}
		logChanges = settings.LogChanges
	}
	configuredDomains := s.configuredDomains()
	if len(configuredDomains) > 1 {
		return
	}
	forwardedHost := firstHeaderValue(r.Header.Get("X-Forwarded-Host"))
	host, valid := normalizeRequestHost(forwardedHost, s.currentConfig() != nil && s.currentConfig().Server.Mode != "production")
	if !valid {
		return
	}
	if len(configuredDomains) == 1 && (host == configuredDomains[0] || !strings.HasSuffix(host, "."+configuredDomains[0])) {
		return
	}
	hostKey := host
	port := ""
	if parsedHost, parsedPort, err := net.SplitHostPort(forwardedHost); err == nil {
		if parsedHost == "" {
			return
		}
		if parsedPort != "" {
			value, err := strconv.Atoi(parsedPort)
			if err != nil || value < 1 || value > 65535 {
				return
			}
			port = strconv.Itoa(value)
		}
	}
	scheme := learnedProxyScheme(r)
	if port != "" && !((scheme == "http" && port == "80") || (scheme == "https" && port == "443")) {
		host += ":" + port
	}
	origin, ok := canonicalOrigin(scheme + "://" + host)
	if !ok {
		return
	}
	now := time.Now()
	s.learnedOriginsMu.Lock()
	defer s.learnedOriginsMu.Unlock()
	if s.proxyHostSamples == nil {
		s.proxyHostSamples = make(map[string][]time.Time)
	}
	if _, exists := s.proxyHostSamples[hostKey]; !exists && len(s.proxyHostSamples) >= corsLearnedOriginLimit {
		var oldestHost string
		var oldestSample time.Time
		for candidate, candidateSamples := range s.proxyHostSamples {
			lastSample := candidateSamples[len(candidateSamples)-1]
			if oldestHost == "" || lastSample.Before(oldestSample) {
				oldestHost, oldestSample = candidate, lastSample
			}
		}
		delete(s.proxyHostSamples, oldestHost)
	}
	samples := s.proxyHostSamples[hostKey]
	validSamples := samples[:0]
	for _, sample := range samples {
		if now.Sub(sample) <= sampleWindow {
			validSamples = append(validSamples, sample)
		}
	}
	validSamples = append(validSamples, now)
	if len(validSamples) > 1000 {
		validSamples = validSamples[len(validSamples)-1000:]
	}
	s.proxyHostSamples[hostKey] = validSamples
	if len(validSamples) < minSamples {
		return
	}
	if s.learnedOrigins == nil {
		s.learnedOrigins = make(map[string]time.Time)
	}
	if _, exists := s.learnedOrigins[origin]; !exists && len(s.learnedOrigins) >= corsLearnedOriginLimit {
		var oldestOrigin string
		var oldestExpiry time.Time
		for candidate, expires := range s.learnedOrigins {
			if oldestOrigin == "" || expires.Before(oldestExpiry) {
				oldestOrigin, oldestExpiry = candidate, expires
			}
		}
		delete(s.learnedOrigins, oldestOrigin)
	}
	_, hadOrigin := s.learnedOrigins[origin]
	s.learnedOrigins[origin] = now
	if !hadOrigin && logChanges {
		log.Printf("INFO learned reverse-proxy origin %s", origin)
	}
}

// GetBaseDomain returns the inferred registrable base for configured or learned hosts.
func (s *Server) GetBaseDomain() string {
	configured := s.configuredDomains()
	if len(configured) > 0 {
		if base, err := publicsuffix.EffectiveTLDPlusOne(configured[0]); err == nil {
			return base
		}
	}
	base, _ := s.learnedDomainBase(time.Now())
	return base
}

// GetWildcardDomain returns an inferred wildcard host, or an empty string when none is known.
func (s *Server) GetWildcardDomain() string {
	base := configuredWildcardBase(s.configuredDomains())
	if base == "" {
		_, base = s.learnedDomainBase(time.Now())
	}
	if base == "" {
		return ""
	}
	return "*." + base
}

func configuredWildcardBase(domains []string) string {
	if len(domains) < 2 {
		return ""
	}
	base := ""
	hasSubdomain := false
	for _, domain := range domains {
		registrable, err := publicsuffix.EffectiveTLDPlusOne(domain)
		if err != nil {
			return ""
		}
		if base == "" {
			base = registrable
		} else if base != registrable {
			return ""
		}
		if domain != registrable {
			hasSubdomain = true
		}
	}
	if !hasSubdomain {
		return ""
	}
	return base
}

func (s *Server) learnedDomainBase(now time.Time) (base, wildcard string) {
	cfg := s.currentConfig()
	minSamples := corsMinHostSamples
	sampleWindow := corsSampleWindow
	if cfg != nil {
		settings := cfg.Web.URLDetection
		if !settings.Learning || !settings.LiveReload {
			return "", ""
		}
		if settings.MinSamples >= 1 && settings.MinSamples <= 1000 {
			minSamples = settings.MinSamples
		}
		if duration, err := time.ParseDuration(strings.TrimSpace(settings.SampleWindow)); err == nil && duration >= time.Minute && duration <= 24*time.Hour {
			sampleWindow = duration
		}
	}
	s.learnedOriginsMu.Lock()
	defer s.learnedOriginsMu.Unlock()
	hostsByBase := make(map[string]map[string]int)
	configured := s.configuredDomains()
	for _, host := range configured {
		registrable, err := publicsuffix.EffectiveTLDPlusOne(host)
		if err != nil {
			continue
		}
		if hostsByBase[registrable] == nil {
			hostsByBase[registrable] = make(map[string]int)
		}
		hostsByBase[registrable][host] = minSamples
	}
	for host, samples := range s.proxyHostSamples {
		if len(configured) > 1 {
			break
		}
		count := 0
		for _, sample := range samples {
			if now.Sub(sample) <= sampleWindow {
				count++
			}
		}
		if count < minSamples {
			continue
		}
		registrable, err := publicsuffix.EffectiveTLDPlusOne(host)
		if err != nil {
			continue
		}
		if hostsByBase[registrable] == nil {
			hostsByBase[registrable] = make(map[string]int)
		}
		hostsByBase[registrable][host] = count
	}
	bestCount := 0
	for candidate, hosts := range hostsByBase {
		countedSubdomain := false
		for host := range hosts {
			if host != candidate {
				countedSubdomain = true
				break
			}
		}
		if len(hosts) > bestCount {
			base, bestCount = candidate, len(hosts)
			if len(hosts) >= 2 && countedSubdomain {
				wildcard = candidate
			} else {
				wildcard = ""
			}
		}
	}
	return base, wildcard
}

func (s *Server) isLearnedOwnHost(host string) bool {
	s.learnedOriginsMu.Lock()
	minSamples := corsMinHostSamples
	sampleWindow := corsSampleWindow
	if cfg := s.currentConfig(); cfg != nil {
		if cfg.Web.URLDetection.MinSamples >= 1 && cfg.Web.URLDetection.MinSamples <= 1000 {
			minSamples = cfg.Web.URLDetection.MinSamples
		}
		if parsed, err := time.ParseDuration(strings.TrimSpace(cfg.Web.URLDetection.SampleWindow)); err == nil && parsed >= time.Minute && parsed <= 24*time.Hour {
			sampleWindow = parsed
		}
	}
	for learnedHost, samples := range s.proxyHostSamples {
		count := 0
		for _, sample := range samples {
			if time.Since(sample) <= sampleWindow {
				count++
			}
		}
		if host == learnedHost && count >= minSamples {
			s.learnedOriginsMu.Unlock()
			return true
		}
	}
	s.learnedOriginsMu.Unlock()
	wildcard := s.GetWildcardDomain()
	base := strings.TrimPrefix(wildcard, "*.")
	return base != "" && strings.HasSuffix(host, "."+base)
}

func (s *Server) isLearnedWildcardOrigin(origin string) bool {
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Hostname() == "" {
		return false
	}
	wildcard := s.GetWildcardDomain()
	base := strings.TrimPrefix(wildcard, "*.")
	host := strings.ToLower(parsed.Hostname())
	if base == "" || !strings.HasSuffix(host, "."+base) {
		return false
	}
	if s.isConfiguredWildcardOrigin(origin, host) {
		return true
	}
	canonicalRequest, ok := canonicalOrigin(origin)
	if !ok {
		return false
	}
	for _, learned := range s.learnedCORSOrigins(time.Now()) {
		learnedURL, err := url.Parse(learned)
		if err != nil || strings.ToLower(learnedURL.Hostname()) == "" ||
			!strings.HasSuffix(strings.ToLower(learnedURL.Hostname()), "."+base) {
			continue
		}
		if canonical, ok := canonicalOrigin(learned); ok && canonical == canonicalRequest {
			return true
		}
		if strings.EqualFold(learnedURL.Scheme, parsed.Scheme) && learnedURL.Port() == parsed.Port() {
			return true
		}
	}
	return false
}

func (s *Server) isConfiguredWildcardOrigin(origin, host string) bool {
	base := configuredWildcardBase(s.configuredDomains())
	if base == "" || !strings.HasSuffix(host, "."+base) {
		return false
	}
	canonical, ok := canonicalOrigin(origin)
	if !ok {
		return false
	}
	for _, proto := range []string{"http", "https"} {
		if expected, ok := canonicalOrigin(proto + "://" + host); ok && expected == canonical {
			return true
		}
	}
	cfg := s.currentConfig()
	if cfg == nil {
		return false
	}
	for _, port := range strings.Split(cfg.Server.Port, ",") {
		port = strings.TrimSpace(port)
		proto := "http"
		if port == "443" || cfg.Server.SSL.Enabled {
			proto = "https"
		}
		if expected, ok := canonicalOrigin(buildURL(proto, host, port)); ok && expected == canonical {
			return true
		}
	}
	return false
}

func proxyScheme(r *http.Request) string {
	scheme := strings.ToLower(firstHeaderValue(r.Header.Get("X-Forwarded-Proto")))
	if scheme == "http" || scheme == "https" {
		return scheme
	}
	if strings.EqualFold(firstHeaderValue(r.Header.Get("X-Forwarded-Ssl")), "on") {
		return "https"
	}
	scheme = strings.ToLower(firstHeaderValue(r.Header.Get("X-Url-Scheme")))
	if scheme == "http" || scheme == "https" {
		return scheme
	}
	if strings.EqualFold(firstHeaderValue(r.Header.Get("Front-End-Https")), "on") {
		return "https"
	}
	if r.TLS != nil {
		return "https"
	}
	return "http"
}

func learnedProxyScheme(r *http.Request) string {
	if r == nil {
		return "https"
	}
	if scheme := strings.ToLower(firstHeaderValue(r.Header.Get("X-Forwarded-Proto"))); scheme == "http" || scheme == "https" {
		return scheme
	}
	if strings.EqualFold(firstHeaderValue(r.Header.Get("X-Forwarded-Ssl")), "on") {
		return "https"
	}
	if scheme := strings.ToLower(firstHeaderValue(r.Header.Get("X-Url-Scheme"))); scheme == "http" || scheme == "https" {
		return scheme
	}
	return "https"
}

func (s *Server) learnedCORSOrigins(_ time.Time) []string {
	s.learnedOriginsMu.Lock()
	defer s.learnedOriginsMu.Unlock()
	origins := make([]string, 0, len(s.learnedOrigins))
	for origin := range s.learnedOrigins {
		origins = append(origins, origin)
	}
	return origins
}

func (s *Server) hasLearnedOrigin(origin string, _ time.Time) bool {
	s.learnedOriginsMu.Lock()
	defer s.learnedOriginsMu.Unlock()
	_, ok := s.learnedOrigins[origin]
	return ok
}

func canonicalOrigin(value string) (string, bool) {
	parsed, err := url.Parse(strings.TrimSpace(value))
	if err != nil || parsed.User != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || (parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", false
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "" {
		return "", false
	}
	port := parsed.Port()
	if (parsed.Scheme == "http" && port == "80") || (parsed.Scheme == "https" && port == "443") {
		port = ""
	}
	if port != "" {
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
		host += ":" + port
	}
	return strings.ToLower(parsed.Scheme) + "://" + host, true
}

func addVaryHeader(header http.Header, value string) {
	for _, existing := range header.Values("Vary") {
		for _, item := range strings.Split(existing, ",") {
			if strings.EqualFold(strings.TrimSpace(item), value) {
				return
			}
		}
	}
	header.Add("Vary", value)
}
