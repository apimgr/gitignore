package banner

import (
	"strings"
	"testing"
	"time"
)

func testBannerConfig() BannerConfig {
	return BannerConfig{
		AppName: "gitignore", Version: "1.2.3", AppMode: "production",
		URLs: []string{"https://example.test:8443"}, GlobalIP: "203.0.113.8", Port: "8080",
		RunUser: "gitignore", RunGroup: "gitignore", TorURL: "http://example.onion",
		I2PURL: "http://example.b32.i2p", SMTPAddress: "mail.example.test", SMTPPort: 2525,
		AdminToken: "0123456789abcdef0123456789abcdef", StartupTime: time.Date(2026, 12, 20, 14, 0, 0, 0, time.FixedZone("EST", -5*60*60)),
		EmojiEnabled: true,
	}
}

func TestBannerLinesUseRequiredOrderAndValues(t *testing.T) {
	lines := bannerLines(testBannerConfig())
	joined := make([]string, 0, len(lines))
	for _, item := range lines {
		joined = append(joined, item.text)
	}
	got := strings.Join(joined, "\n")
	want := []string{
		"gitignore: 1.2.3",
		"mode: production",
		"running as: gitignore gitignore",
		"listening on: 203.0.113.8:8080",
		"http://example.onion",
		"http://example.b32.i2p",
		"smtp: mail.example.test:2525",
		"https://example.test:8443",
		"token: 0123456789abcdef0123456789abcdef (shown once)",
		"started on December 20, 2026 at 14:00:00 EST",
	}
	position := -1
	for _, value := range want {
		next := strings.Index(got[position+1:], value)
		if next < 0 {
			t.Fatalf("banner lines missing or out of order: %s", got)
		}
		position += next + 1
	}
}

func TestBannerLayouts(t *testing.T) {
	cfg := testBannerConfig()
	for _, test := range []struct {
		name        string
		columns     int
		wantIcon    bool
		wantBox     bool
		wantVersion bool
	}{
		{name: "small", columns: 39},
		{name: "medium", columns: 40, wantVersion: true},
		{name: "large", columns: 60, wantIcon: true, wantVersion: true},
		{name: "x-large", columns: 120, wantIcon: true, wantBox: true, wantVersion: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			output := renderStartupBanner(cfg, test.columns, true, "", "xterm")
			if strings.Contains(output, "╭") != test.wantBox {
				t.Errorf("box = %t, want %t: %q", strings.Contains(output, "╭"), test.wantBox, output)
			}
			if strings.Contains(output, "🚀") != test.wantIcon {
				t.Errorf("icon = %t, want %t: %q", strings.Contains(output, "🚀"), test.wantIcon, output)
			}
			if strings.Contains(output, "1.2.3") != test.wantVersion {
				t.Errorf("version = %t, want %t: %q", strings.Contains(output, "1.2.3"), test.wantVersion, output)
			}
			if test.name == "small" && (!strings.Contains(output, "gitignore https://example.test:8443") || !strings.Contains(output, cfg.AdminToken) || strings.Contains(output, "token:")) {
				t.Errorf("small layout should show name, first URL and raw token only: %q", output)
			}
		})
	}
}

func TestPlainBannerRemovesIconsAndBox(t *testing.T) {
	cfg := testBannerConfig()
	for _, test := range []struct {
		name    string
		tty     bool
		noColor string
		term    string
	}{
		{name: "not a tty", tty: false},
		{name: "NO_COLOR", tty: true, noColor: "1"},
		{name: "dumb terminal", tty: true, term: "dumb"},
	} {
		t.Run(test.name, func(t *testing.T) {
			output := renderStartupBanner(cfg, 120, test.tty, test.noColor, test.term)
			if strings.Contains(output, "🚀") || strings.Contains(output, "╭") {
				t.Errorf("plain output has decoration: %q", output)
			}
			if !strings.Contains(output, "gitignore: 1.2.3") || !strings.Contains(output, "running as: gitignore gitignore") {
				t.Errorf("plain output lacks required lines: %q", output)
			}
		})
	}
}

func TestBannerOmitsUnknownPublicAddressAndOptionalValues(t *testing.T) {
	cfg := testBannerConfig()
	cfg.GlobalIP = ""
	cfg.TorURL = ""
	cfg.I2PURL = ""
	cfg.SMTPAddress = ""
	cfg.AdminToken = ""
	lines := bannerLines(cfg)
	for _, item := range lines {
		if strings.HasPrefix(item.text, "listening on:") || strings.HasPrefix(item.text, "http://") || strings.HasPrefix(item.text, "smtp:") || strings.HasPrefix(item.text, "token:") {
			t.Errorf("unexpected optional banner line %q", item.text)
		}
	}
}

func TestDebugModeIsAppendedToModeLine(t *testing.T) {
	cfg := testBannerConfig()
	cfg.AppMode = "development"
	cfg.Debug = true
	lines := bannerLines(cfg)
	if lines[1].text != "mode: development [debugging]" {
		t.Fatalf("debug mode line = %q", lines[1].text)
	}
}
