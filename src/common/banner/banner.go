package banner

import (
	"fmt"
	"net"
	"os"
	"os/user"
	"runtime"
	"strings"
	"time"
	"unicode"

	"github.com/apimgr/gitignore/src/common/i18n"
	"github.com/apimgr/gitignore/src/common/logging"
	"github.com/apimgr/gitignore/src/common/terminal"
	"golang.org/x/term"
	"golang.org/x/text/width"
)

// BannerConfig contains the public startup details used by the shared banner.
type BannerConfig struct {
	AppName      string
	Version      string
	AppMode      string
	Debug        bool
	URLs         []string
	GlobalIP     string
	Port         string
	RunUser      string
	RunGroup     string
	TorURL       string
	I2PURL       string
	SMTPAddress  string
	SMTPPort     int
	AdminToken   string
	StartupTime  time.Time
	Lang         string
	EmojiEnabled bool
	ColorEnabled bool
	Plain        bool
}

// Config preserves the original call shape for existing package users.
type Config struct {
	AppName string
	Version string
	Mode    string
	URLs    []string
}

type line struct {
	icon string
	text string
}

// PrintStartup adapts the legacy config to the shared banner renderer.
func PrintStartup(cfg Config) {
	PrintStartupBanner(BannerConfig{
		AppName: cfg.AppName, Version: cfg.Version, AppMode: cfg.Mode,
		URLs: cfg.URLs, EmojiEnabled: true,
	})
}

// PrintStartupBanner writes one responsive startup banner using terminal width only.
func PrintStartupBanner(cfg BannerConfig) {
	width, _, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil || width < 1 {
		width = 80
	}
	text := renderStartupBanner(cfg, width, term.IsTerminal(int(os.Stdout.Fd())), os.Getenv("NO_COLOR"), os.Getenv("TERM"))
	logging.ConsoleMu.Lock()
	defer logging.ConsoleMu.Unlock()
	_, _ = os.Stdout.Write([]byte(text))
}

func renderStartupBanner(cfg BannerConfig, columns int, tty bool, noColor, termName string) string {
	if columns < 1 {
		columns = 80
	}
	mode := terminal.ModeForWidth(columns)
	plain := cfg.Plain || !tty || noColor != "" || termName == "dumb" || !cfg.EmojiEnabled
	color := cfg.ColorEnabled && tty && noColor == ""

	if mode == terminal.SizeModeMicro {
		return renderSmall(cfg, columns, color)
	}

	lines := bannerLines(cfg)
	if mode >= terminal.SizeModeStandard && !plain {
		boxed := renderBox(lines, color)
		if maxLineWidth(boxed) <= columns {
			return boxed
		}
	}
	return renderLines(lines, mode >= terminal.SizeModeCompact && !plain, color)
}

func bannerLines(cfg BannerConfig) []line {
	name := strings.TrimSpace(cfg.AppName)
	if name == "" {
		name = "Server"
	}
	mode := strings.TrimSpace(cfg.AppMode)
	if mode == "" {
		mode = "production"
	}
	if cfg.Debug && !strings.Contains(mode, "[debugging]") {
		mode += " [debugging]"
	}
	lang := cfg.Lang
	t := func(key string) string { return i18n.Translate(lang, key) }
	userName, groupName := cfg.RunUser, cfg.RunGroup
	if userName == "" {
		userName, groupName = currentIdentity()
	}
	started := cfg.StartupTime
	if started.IsZero() {
		started = time.Now()
	}

	lines := []line{
		{icon: "🚀", text: name + ": " + cfg.Version},
		{icon: modeIcon(mode), text: t("cli.running_in_mode_label") + ": " + mode},
		{icon: "👤", text: t("cli.banner_running_as_label") + ": " + strings.TrimSpace(userName+" "+groupName)},
	}
	if cfg.GlobalIP != "" && cfg.Port != "" {
		lines = append(lines, line{icon: "📡", text: t("cli.banner_listening_label") + ": " + net.JoinHostPort(strings.Trim(cfg.GlobalIP, "[]"), cfg.Port)})
	}
	if cfg.TorURL != "" {
		lines = append(lines, line{icon: "🧅", text: cfg.TorURL})
	}
	if cfg.I2PURL != "" {
		lines = append(lines, line{icon: "🔗", text: cfg.I2PURL})
	}
	if cfg.SMTPAddress != "" && cfg.SMTPPort > 0 {
		lines = append(lines, line{icon: "📧", text: t("cli.banner_smtp_label") + ": " + net.JoinHostPort(strings.Trim(cfg.SMTPAddress, "[]"), fmt.Sprint(cfg.SMTPPort))})
	}
	for _, rawURL := range cfg.URLs {
		if strings.TrimSpace(rawURL) != "" {
			lines = append(lines, line{icon: "🌐", text: rawURL})
		}
	}
	if cfg.AdminToken != "" {
		lines = append(lines, line{icon: "🔑", text: t("cli.banner_admin_token_label") + ": " + cfg.AdminToken + " (" + t("cli.banner_shown_once") + ")"})
	}
	lines = append(lines, line{icon: "✅", text: t("cli.banner_started_label") + " " + i18n.FormatTimeInZone(started, lang, started.Location())})
	return lines
}

func renderSmall(cfg BannerConfig, columns int, color bool) string {
	name := strings.TrimSpace(cfg.AppName)
	if name == "" {
		name = "Server"
	}
	firstURL := ""
	if len(cfg.URLs) > 0 {
		firstURL = strings.TrimSpace(cfg.URLs[0])
	}
	lead := name
	if firstURL != "" {
		combined := name + " " + firstURL
		if displayWidth(combined) <= columns {
			lead = combined
		} else {
			lead += "\n" + firstURL
		}
	}
	if color {
		lead = colorize(lead, "36")
	}
	if cfg.AdminToken != "" {
		lead += "\n" + cfg.AdminToken
	}
	return lead + "\n"
}

func renderLines(lines []line, icons, color bool) string {
	var out strings.Builder
	for _, item := range lines {
		value := item.text
		if icons {
			value = item.icon + " " + value
		}
		if color {
			value = colorize(value, lineColor(item.icon))
		}
		out.WriteString(value)
		out.WriteByte('\n')
	}
	return out.String()
}

func renderBox(lines []line, color bool) string {
	content := make([]string, 0, len(lines))
	longest := 0
	for _, item := range lines {
		value := item.icon + " " + item.text
		content = append(content, value)
		if width := displayWidth(value); width > longest {
			longest = width
		}
	}
	var out strings.Builder
	out.WriteString("╭" + strings.Repeat("─", longest+4) + "╮\n")
	for index, value := range content {
		pad := longest - displayWidth(value)
		if color {
			value = colorize(value, lineColor(lines[index].icon))
		}
		out.WriteString("│  " + value + strings.Repeat(" ", pad+2) + "│\n")
	}
	out.WriteString("╰" + strings.Repeat("─", longest+4) + "╯\n")
	return out.String()
}

func currentIdentity() (string, string) {
	current, err := user.Current()
	if err != nil {
		if runtime.GOOS == "windows" {
			return "unknown", ""
		}
		return fmt.Sprint(os.Getuid()), fmt.Sprint(os.Getgid())
	}
	if runtime.GOOS == "windows" {
		return current.Username, ""
	}
	group, err := user.LookupGroupId(current.Gid)
	if err != nil {
		return current.Username, current.Gid
	}
	return current.Username, group.Name
}

func maxLineWidth(value string) int {
	longest := 0
	for _, line := range strings.Split(value, "\n") {
		if lineWidth := displayWidth(line); lineWidth > longest {
			longest = lineWidth
		}
	}
	return longest
}

func modeIcon(mode string) string {
	if strings.HasPrefix(mode, "development") || strings.HasPrefix(mode, "debug") {
		return "🔧"
	}
	return "🔒"
}

func lineColor(icon string) string {
	switch icon {
	case "🔒", "🔧":
		return "32"
	case "🔑":
		return "33"
	case "✅":
		return "32"
	default:
		return "36"
	}
}

func colorize(value, code string) string {
	return "\x1b[" + code + "m" + value + "\x1b[0m"
}

func displayWidth(value string) int {
	columns := 0
	for _, r := range value {
		if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		kind := width.LookupRune(r).Kind()
		if kind == width.EastAsianWide || kind == width.EastAsianFullwidth {
			columns += 2
		} else {
			columns++
		}
	}
	return columns
}
