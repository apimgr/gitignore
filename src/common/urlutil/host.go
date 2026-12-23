package urlutil

import (
	"net/netip"
	"net/url"
	"strings"

	"golang.org/x/net/idna"
	"golang.org/x/net/publicsuffix"
)

var developmentTLDs = map[string]struct{}{
	"localhost": {}, "test": {}, "example": {}, "invalid": {}, "local": {},
	"lan": {}, "internal": {}, "home": {}, "localdomain": {}, "intranet": {},
	"corp": {}, "private": {},
}

// NormalizeDomainEntry extracts and canonicalizes the hostname from one DOMAIN entry.
func NormalizeDomainEntry(value string) (string, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", false
	}
	var parsed *url.URL
	var err error
	if strings.Contains(value, "://") {
		parsed, err = url.Parse(value)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return "", false
		}
	} else {
		parsed, err = url.Parse("//" + value)
		if err != nil {
			return "", false
		}
	}
	if parsed.User != nil {
		return "", false
	}
	host := strings.TrimSuffix(strings.TrimSpace(parsed.Hostname()), ".")
	if host == "" {
		return "", false
	}
	ascii, err := idna.Lookup.ToASCII(host)
	if err != nil || ascii == "" || len(ascii) > 253 {
		return "", false
	}
	return strings.ToLower(ascii), true
}

// NormalizeHostName canonicalizes and validates one hostname input for the selected mode.
func NormalizeHostName(value string, development bool) (string, bool) {
	host := strings.TrimSpace(value)
	if host == "" || strings.ContainsAny(host, "/:@[]?#") {
		return "", false
	}
	host = strings.TrimSuffix(host, ".")
	ascii, err := idna.Lookup.ToASCII(host)
	if err != nil || ascii == "" || len(ascii) > 253 {
		return "", false
	}
	ascii = strings.ToLower(ascii)
	if address, err := netip.ParseAddr(ascii); err == nil && address.IsValid() {
		return "", false
	}
	if ascii == "localhost" {
		if development {
			return ascii, true
		}
		return "", false
	}
	if !strings.Contains(ascii, ".") || strings.HasSuffix(ascii, ".onion") || strings.HasSuffix(ascii, ".i2p") || strings.HasSuffix(ascii, ".exit") {
		return "", false
	}
	for _, label := range strings.Split(ascii, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return "", false
		}
		for _, char := range label {
			if (char < 'a' || char > 'z') && (char < '0' || char > '9') && char != '-' {
				return "", false
			}
		}
	}
	suffix, icann := publicsuffix.PublicSuffix(ascii)
	_, internal := developmentTLDs[suffix]
	internal = internal || strings.HasSuffix(ascii, ".home.arpa")
	if internal && !development {
		return "", false
	}
	if !development && !icann {
		return "", false
	}
	if _, err := publicsuffix.EffectiveTLDPlusOne(ascii); err != nil {
		return "", false
	}
	return ascii, true
}

// NormalizeDomainEntries returns distinct valid DOMAIN names and records rejected or changed entries.
func NormalizeDomainEntries(value string, development bool) (names, invalid, changed []string) {
	seen := make(map[string]struct{})
	for _, entry := range strings.Split(value, ",") {
		original := strings.TrimSpace(entry)
		if original == "" {
			continue
		}
		normalized, ok := NormalizeDomainEntry(original)
		if ok {
			normalized, ok = NormalizeHostName(normalized, development)
		}
		if !ok {
			invalid = append(invalid, original)
			continue
		}
		if original != normalized {
			changed = append(changed, original+"="+normalized)
		}
		if _, exists := seen[normalized]; exists {
			continue
		}
		seen[normalized] = struct{}{}
		names = append(names, normalized)
	}
	return names, invalid, changed
}
