package urlutil

import (
	"reflect"
	"testing"
)

func TestNormalizeDomainEntry(t *testing.T) {
	for _, test := range []struct {
		name  string
		value string
		want  string
		valid bool
	}{
		{name: "URL with path and port", value: "https://MyApp.com:8443/path?q=1#top", want: "myapp.com", valid: true},
		{name: "bare name with trailing dot", value: " API.Example.COM. ", want: "api.example.com", valid: true},
		{name: "unsupported scheme", value: "ftp://example.com", valid: false},
		{name: "userinfo", value: "https://user@example.com", valid: false},
		{name: "empty host", value: "https:///path", valid: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, valid := NormalizeDomainEntry(test.value)
			if got != test.want || valid != test.valid {
				t.Fatalf("NormalizeDomainEntry(%q) = %q, %v; want %q, %v", test.value, got, valid, test.want, test.valid)
			}
		})
	}
}

func TestNormalizeHostNameModeRules(t *testing.T) {
	for _, test := range []struct {
		name        string
		host        string
		development bool
		want        string
		valid       bool
	}{
		{name: "production public name", host: "API.Example.com", want: "api.example.com", valid: true},
		{name: "production multi-label suffix", host: "api.example.co.uk", want: "api.example.co.uk", valid: true},
		{name: "production rejects public IP", host: "8.8.8.8"},
		{name: "production rejects private IP", host: "192.168.1.1"},
		{name: "production rejects development suffix", host: "app.test"},
		{name: "production rejects private suffix", host: "router.home.arpa"},
		{name: "production rejects localhost", host: "localhost"},
		{name: "development accepts localhost", host: "localhost", development: true, want: "localhost", valid: true},
		{name: "development accepts test suffix", host: "app.test", development: true, want: "app.test", valid: true},
		{name: "development accepts project suffix", host: "app.gitignore", development: true, want: "app.gitignore", valid: true},
		{name: "development rejects IP", host: "8.8.8.8", development: true},
		{name: "both reject single label", host: "myhost", development: true},
		{name: "both reject overlay input", host: "service.onion", development: true},
		{name: "both reject malformed label", host: "bad_name.example.com", development: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, valid := NormalizeHostName(test.host, test.development)
			if got != test.want || valid != test.valid {
				t.Fatalf("NormalizeHostName(%q, %v) = %q, %v; want %q, %v", test.host, test.development, got, valid, test.want, test.valid)
			}
		})
	}
}

func TestNormalizeDomainEntries(t *testing.T) {
	names, invalid, changed := NormalizeDomainEntries(" https://Example.com:443/ ,8.8.8.8,example.com,ftp://bad.example", false)
	if want := []string{"example.com"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("names = %#v, want %#v", names, want)
	}
	if want := []string{"8.8.8.8", "ftp://bad.example"}; !reflect.DeepEqual(invalid, want) {
		t.Fatalf("invalid = %#v, want %#v", invalid, want)
	}
	if len(changed) != 1 || changed[0] != "https://Example.com:443/=example.com" {
		t.Fatalf("changed = %#v", changed)
	}
}
