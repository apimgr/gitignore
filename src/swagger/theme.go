package swagger

import (
	"fmt"
	"strings"

	"github.com/apimgr/gitignore/src/common/theme"
)

// ThemeCSS renders the Swagger UI theme from the shared project color palettes.
func ThemeCSS() string {
	var css strings.Builder
	writePalette := func(selector string, palette theme.ThemePalette) {
		fmt.Fprintf(&css, `%s .swagger-ui { background: %s; color: %s; }
%s .swagger-ui .topbar { background: %s; }
%s .swagger-ui .info .title, %s .swagger-ui .opblock-tag { color: %s; }
%s .swagger-ui a[href] { color: %s; }
%s .swagger-ui .opblock.opblock-get { background: color-mix(in srgb, %s 10%%, transparent); border-color: %s; }
%s .swagger-ui .opblock.opblock-post { background: color-mix(in srgb, %s 10%%, transparent); border-color: %s; }
%s .swagger-ui .opblock.opblock-put { background: color-mix(in srgb, %s 10%%, transparent); border-color: %s; }
%s .swagger-ui .opblock.opblock-delete { background: color-mix(in srgb, %s 10%%, transparent); border-color: %s; }
%s .swagger-ui input, %s .swagger-ui textarea, %s .swagger-ui select { background: %s; color: %s; border-color: %s; }
%s .swagger-ui .btn { background: %s; color: var(--color-on-primary); }
%s .swagger-ui a[href], %s .swagger-ui button, %s .swagger-ui .btn, %s .swagger-ui .opblock-tag { min-inline-size: var(--tap-target); min-block-size: var(--tap-target); }
%s .swagger-ui a[href] { display: inline-flex; align-items: center; overflow-wrap: anywhere; }
%s .swagger-ui button, %s .swagger-ui .btn, %s .swagger-ui .opblock-tag { display: inline-flex; align-items: center; justify-content: center; }
`, selector, palette.Background, palette.Foreground,
			selector, palette.SurfaceAlt,
			selector, selector, palette.Foreground,
			selector, palette.Info,
			selector, palette.Info, palette.Info,
			selector, palette.Success, palette.Success,
			selector, palette.Warning, palette.Warning,
			selector, palette.Error, palette.Error,
			selector, selector, selector, palette.Surface, palette.Foreground, palette.Border,
			selector, palette.Primary,
			selector, selector, selector, selector,
			selector,
			selector, selector, selector)
	}
	writePalette("html.theme-dark", theme.ThemePaletteDark)
	writePalette("html.theme-light", theme.ThemePaletteLight)
	writePalette("html.theme-auto", theme.ThemePaletteDark)
	css.WriteString(`@media (prefers-color-scheme: light) {
`)
	writePalette("html.theme-auto", theme.ThemePaletteLight)
	css.WriteString("}\n")
	css.WriteString(`.swagger-ui * { color: var(--color-text) !important; }
.swagger-ui .opblock-summary-method,
.swagger-ui .opblock.opblock-get .opblock-summary-method,
.swagger-ui .opblock.opblock-post .opblock-summary-method,
.swagger-ui .opblock.opblock-put .opblock-summary-method,
.swagger-ui .opblock.opblock-delete .opblock-summary-method,
.swagger-ui .opblock.opblock-patch .opblock-summary-method,
.swagger-ui .opblock.opblock-options .opblock-summary-method,
.swagger-ui .opblock.opblock-head .opblock-summary-method { background: var(--color-primary) !important; color: var(--color-on-primary) !important; }
.swagger-ui .btn,
.swagger-ui .btn * { background: var(--color-primary); color: var(--color-on-primary) !important; }
.swagger-ui pre { background: var(--color-bg-secondary) !important; }
.swagger-ui .version-stamp pre { background: var(--color-bg-card) !important; }
.swagger-ui .version-stamp { background: var(--color-bg-card) !important; }
.swagger-ui .servers-title { background: var(--color-bg-secondary) !important; }
.swagger-ui .model-box { background: var(--color-bg-card) !important; }
`)
	return css.String()
}
